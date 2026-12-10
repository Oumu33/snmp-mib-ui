// schedule.go —— 件7 平台自身备份：计划定时备份 + 保留策略 + 大动作前自动备份 + 备份目录校验。
//
//	调度设置落 seed_meta backup_schedule（JSON；未存时取 server.yaml backup 段缺省，再缺省取内置
//	每 24 小时一份、scheduled/pre_action 各保留最近 1 份）；调度器每 tick 判是否到点（上一份计划备份时刻 + 间隔；从未有计划备份
//	时=调度器启动后 firstDelay；失败后按 retryBackoff 退避，退避不长于间隔），到点即出 kind=scheduled 备份。
//	保留策略：scheduled/pre_action 各留最新 N 份（设置可调）；manual 留最新 3 份、
//	pre_restore 留最新 2 份（2026-12-10 根盘清理裁定：旧口径 manual/pre_restore 永不自动删
//	致整库备份无限攒盘，改有界保留）；待恢复目标行（pending_restore 指向 / status=restored）
//	一律不删。另有孤儿文件清扫：备份目录内无账面记录的备份文件（创建中断/恢复换库回滚账面
//	所致）超 1 小时即删，防文件与账面脱节攒盘。
//	备份目录须独立：不得与平台库同目录、不得落在 MIB 受管库树内（否则 MIB 归档会把备份自己打进去），
//	启动与每次读状态都实测可写（建临时文件再删）。
package backupsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// BackupKindPreAction 大动作前自动备份（件7；部署建单/整单回滚/卸载下线等动作前调用 PreActionBackup）。
const BackupKindPreAction = "pre_action"

// ScheduleMetaKey seed_meta 键：计划备份调度设置（JSON storedSchedule）。
const ScheduleMetaKey = "backup_schedule"

// backupReasonMetaPrefix seed_meta 键前缀：备份触发原因（backup_reason:<id>）。
const backupReasonMetaPrefix = "backup_reason:"

// SchedulerActorName 计划备份的审计操作者名。
const SchedulerActorName = "system:backup-scheduler"

// 件7 审计动作（model 包为多任务共享文件，本包自持常量，值与 model.AuditActionBackup* 同前缀）。
const (
	AuditActionScheduleUpdate = "platform_backup_schedule_update" // 调度设置修改（diff_summary 落 from/to）
	AuditActionBackupPrune    = "platform_backup_prune"           // 保留策略清理旧备份
)

// 调度设置取值边界。
const (
	MinIntervalHours = 1
	MaxIntervalHours = 720
	MinKeep          = 1
	MaxKeepScheduled = 100
	MaxKeepPreAction = 200
	maxReasonRunes   = 200
	// ManualKeep / PreRestoreKeep manual 与 pre_restore 的有界保留份数（2026-12-10 裁定；
	// 不进设置面，防整库备份无限攒盘）。
	ManualKeep     = 3
	PreRestoreKeep = 2
	// orphanMinAge 孤儿文件清扫的最小文件年龄（防误删正在创建中的备份文件）。
	orphanMinAge = time.Hour
)

var (
	// ErrBadSchedule 调度设置越界（api 层 400）。
	ErrBadSchedule = errors.New("调度设置非法")
	// ErrRootSameAsDB 备份目录与平台库同目录（独立存放红线）。
	ErrRootSameAsDB = errors.New("备份目录不得与平台库文件同目录")
	// ErrRootInsideMibs 备份目录落在 MIB 受管库树内（MIB 归档会把备份自身打进去）。
	ErrRootInsideMibs = errors.New("备份目录不得位于 MIB 受管库目录内")
	// ErrPreActionDisabled 大动作前自动备份已按设置关闭（调用方按「跳过」处理，不当失败）。
	ErrPreActionDisabled = errors.New("大动作前自动备份已关闭")
)

// ScheduleSettings 计划备份与大动作前备份设置。
type ScheduleSettings struct {
	Enabled          bool `json:"enabled"`            // 计划定时备份启停
	IntervalHours    int  `json:"interval_hours"`     // 计划备份间隔（小时）
	KeepScheduled    int  `json:"keep_scheduled"`     // 计划备份保留份数（最新 N 份）
	PreActionEnabled bool `json:"pre_action_enabled"` // 大动作前自动备份启停
	KeepPreAction    int  `json:"keep_pre_action"`    // 大动作前备份保留份数（最新 N 份）
}

// DefaultScheduleSettings 内置缺省：每 24 小时一份计划备份、大动作前备份开，
// 各留最近 1 份（2026-12-05 用户亲定口径：备份副本只为验证备份功能本身、
// 无保留价值，单份约 1G 不许在 instance 盘上攒——机制保持可验、副本只留
// 最新 1 份，生成新份即自动清旧份。已存设置优先于缺省。）
func DefaultScheduleSettings() ScheduleSettings {
	return ScheduleSettings{Enabled: true, IntervalHours: 24, KeepScheduled: 1, PreActionEnabled: true, KeepPreAction: 1}
}

// Validate 取值边界校验。
func (st ScheduleSettings) Validate() error {
	if st.IntervalHours < MinIntervalHours || st.IntervalHours > MaxIntervalHours {
		return fmt.Errorf("%w：间隔须在 %d–%d 小时之间，实得 %d", ErrBadSchedule, MinIntervalHours, MaxIntervalHours, st.IntervalHours)
	}
	if st.KeepScheduled < MinKeep || st.KeepScheduled > MaxKeepScheduled {
		return fmt.Errorf("%w：计划备份保留份数须在 %d–%d 之间，实得 %d", ErrBadSchedule, MinKeep, MaxKeepScheduled, st.KeepScheduled)
	}
	if st.KeepPreAction < MinKeep || st.KeepPreAction > MaxKeepPreAction {
		return fmt.Errorf("%w：大动作前备份保留份数须在 %d–%d 之间，实得 %d", ErrBadSchedule, MinKeep, MaxKeepPreAction, st.KeepPreAction)
	}
	return nil
}

// storedSchedule seed_meta 落库形态（设置 + 最后修改人/时刻）。
type storedSchedule struct {
	ScheduleSettings
	UpdatedBy string `json:"updated_by"`
	UpdatedAt int64  `json:"updated_at"`
}

// ScheduleView 生效设置 + 来源（db=库内已存；config_default=未存，取配置/内置缺省）。
type ScheduleView struct {
	Settings  ScheduleSettings `json:"settings"`
	Source    string           `json:"source"`
	UpdatedBy string           `json:"updated_by,omitempty"`
	UpdatedAt int64            `json:"updated_at,omitempty"`
}

// schedState 调度器运行态（进程内；重启清零——上次计划备份时刻以库内 scheduled 行为准）。
type schedState struct {
	mu            sync.Mutex
	running       bool
	ticking       bool
	startedAt     time.Time
	lastAttemptAt time.Time
	lastFailAt    time.Time
	lastErr       string
	firstDelay    time.Duration
	retryBackoff  time.Duration
	wake          chan struct{}
}

// schedHolder 懒初始化（Service 由 New 或字面量装配均可用）。
type schedHolder struct {
	once sync.Once
	p    *schedState
}

const (
	defaultSchedTick    = time.Minute
	defaultFirstDelay   = 5 * time.Minute
	defaultRetryBackoff = 30 * time.Minute
)

func (s *Service) state() *schedState {
	s.sched.once.Do(func() {
		s.sched.p = &schedState{firstDelay: defaultFirstDelay, retryBackoff: defaultRetryBackoff, wake: make(chan struct{}, 1)}
	})
	return s.sched.p
}

func backupReasonMetaKey(id int64) string { return fmt.Sprintf("%s%d", backupReasonMetaPrefix, id) }

// BackupReason 读备份触发原因（无则空串）。
func (s *Service) BackupReason(id int64) string {
	v, has, err := s.DB.GetMeta(backupReasonMetaKey(id))
	if err != nil || !has {
		return ""
	}
	return v
}

func (s *Service) defaults() ScheduleSettings {
	d := s.ScheduleDefaults
	if d.IntervalHours == 0 && d.KeepScheduled == 0 && d.KeepPreAction == 0 {
		return DefaultScheduleSettings()
	}
	return d
}

// GetSchedule 生效调度设置（库内已存优先；缺字段按缺省补齐）。
func (s *Service) GetSchedule() (*ScheduleView, error) {
	def := s.defaults()
	v, has, err := s.DB.GetMeta(ScheduleMetaKey)
	if err != nil {
		return nil, err
	}
	if !has || strings.TrimSpace(v) == "" {
		return &ScheduleView{Settings: def, Source: "config_default"}, nil
	}
	st := storedSchedule{ScheduleSettings: def}
	if err := json.Unmarshal([]byte(v), &st); err != nil {
		return nil, fmt.Errorf("库内调度设置解析失败: %w", err)
	}
	if err := st.ScheduleSettings.Validate(); err != nil {
		return nil, fmt.Errorf("库内调度设置非法: %w", err)
	}
	return &ScheduleView{Settings: st.ScheduleSettings, Source: "db", UpdatedBy: st.UpdatedBy, UpdatedAt: st.UpdatedAt}, nil
}

// SaveSchedule 修改调度设置（校验 → 落 seed_meta → 审计 from/to → 唤醒调度器即时重算）。
func (s *Service) SaveSchedule(next ScheduleSettings, actor repo.AuditActor) (*ScheduleView, error) {
	if err := next.Validate(); err != nil {
		return nil, err
	}
	prev := s.defaults()
	if pv, err := s.GetSchedule(); err == nil {
		prev = pv.Settings
	}
	b, err := json.Marshal(storedSchedule{ScheduleSettings: next, UpdatedBy: actor.Name, UpdatedAt: time.Now().UTC().UnixMilli()})
	if err != nil {
		return nil, err
	}
	if err := s.DB.SetMetaKey(ScheduleMetaKey, string(b)); err != nil {
		return nil, err
	}
	diff, _ := json.Marshal(map[string]any{"from": prev, "to": next})
	var actorID *int64
	if actor.ID != nil {
		v := *actor.ID
		actorID = &v
	}
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actorID, ActorName: actor.Name, Action: AuditActionScheduleUpdate,
		TargetType: model.AuditTargetPlatform, TargetID: "backup_schedule",
		DiffSummary: diff, Detail: diff,
	})
	select {
	case s.state().wake <- struct{}{}:
	default:
	}
	return s.GetSchedule()
}

// RunScheduler 计划备份主循环（ctx 取消即退出；tick<=0 取 1 分钟）。设置修改即时唤醒重算。
func (s *Service) RunScheduler(ctx context.Context, tick time.Duration) {
	if tick <= 0 {
		tick = defaultSchedTick
	}
	st := s.state()
	st.mu.Lock()
	st.running = true
	st.startedAt = time.Now()
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.running = false
		st.mu.Unlock()
	}()
	log.Printf("[backup] 计划备份调度器已启动（检查周期 %s；设置见 GET /api/backup-schedule）", tick)
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-st.wake:
		}
		_, _, _ = s.ScheduleTick(time.Now())
	}
}

// nextDue 下次计划备份到点时刻（见文件头口径）。
func (s *Service) nextDue(set ScheduleSettings) (time.Time, *repo.PlatformBackup, error) {
	st := s.state()
	rows, err := s.DB.ListBackupRowsByKind(model.BackupKindScheduled)
	if err != nil {
		return time.Time{}, nil, err
	}
	interval := time.Duration(set.IntervalHours) * time.Hour
	st.mu.Lock()
	started, lastFail, firstDelay, retry := st.startedAt, st.lastFailAt, st.firstDelay, st.retryBackoff
	st.mu.Unlock()
	var due time.Time
	var last *repo.PlatformBackup
	if len(rows) > 0 {
		last = &rows[0]
		due = time.UnixMilli(rows[0].CreatedAt).Add(interval)
	} else {
		due = started.Add(firstDelay)
	}
	if !lastFail.IsZero() {
		if retry > interval {
			retry = interval
		}
		if r := lastFail.Add(retry); r.After(due) {
			due = r
		}
	}
	return due, last, nil
}

// ScheduleTick 判一次是否到点：到点即出 scheduled 备份并按保留份数清理旧计划备份。
// 返回 (是否执行了备份, 新备份行, 执行错误)。失败记日志 + 审计（result=failed）+ 事件（Create 内落 backup_failed）。
func (s *Service) ScheduleTick(now time.Time) (bool, *repo.PlatformBackup, error) {
	view, err := s.GetSchedule()
	if err != nil {
		log.Printf("[backup] 计划备份：调度设置读取失败（本轮跳过）: %v", err)
		return false, nil, err
	}
	set := view.Settings
	if !set.Enabled {
		return false, nil, nil
	}
	st := s.state()
	st.mu.Lock()
	if st.ticking {
		st.mu.Unlock()
		return false, nil, nil
	}
	st.ticking = true
	st.mu.Unlock()
	defer func() {
		st.mu.Lock()
		st.ticking = false
		st.mu.Unlock()
	}()
	due, _, err := s.nextDue(set)
	if err != nil {
		log.Printf("[backup] 计划备份：上次计划备份时刻读取失败（本轮跳过）: %v", err)
		return false, nil, err
	}
	if now.Before(due) {
		return false, nil, nil
	}
	st.mu.Lock()
	st.lastAttemptAt = now
	st.mu.Unlock()
	actor := repo.AuditActor{Name: SchedulerActorName}
	row, err := s.Create(model.BackupKindScheduled, actor)
	if err != nil {
		st.mu.Lock()
		st.lastFailAt = now
		st.lastErr = err.Error()
		st.mu.Unlock()
		log.Printf("[backup] 计划备份失败（%s 后重试，退避不长于间隔）: %v", st.retryBackoff, err)
		detail, _ := json.Marshal(map[string]any{"kind": model.BackupKindScheduled, "error": err.Error()})
		_ = s.DB.AppendAudit(repo.AuditEntry{
			ActorName: actor.Name, Action: model.AuditActionBackupCreate,
			TargetType: model.AuditTargetPlatform, TargetID: "backup:scheduled",
			Result: model.AuditResultFailed, ErrorClass: "backup_create_failed", Detail: detail,
		})
		return true, nil, err
	}
	st.mu.Lock()
	st.lastFailAt = time.Time{}
	st.lastErr = ""
	st.mu.Unlock()
	log.Printf("[backup] 计划备份完成：#%d %s", row.ID, filepath.Base(row.FilePath))
	if removed, perr := s.Prune(model.BackupKindScheduled, set.KeepScheduled, actor); perr != nil {
		log.Printf("[backup] 计划备份保留清理部分失败（已删 %v）: %v", removed, perr)
	}
	// pre_restore 有界保留 + 孤儿清扫随计划备份一并跑（不在 ArmRestore 内清 pre_restore，
	// 防误删正被武装的恢复目标；pending 保护在此路径生效）。
	if removed, perr := s.Prune(model.BackupKindPreRestore, PreRestoreKeep, actor); perr != nil {
		log.Printf("[backup] pre-restore 保留清理部分失败（已删 %v）: %v", removed, perr)
	}
	if removed, serr := s.SweepOrphans(actor); serr != nil {
		log.Printf("[backup] 孤儿备份文件清扫部分失败（已删 %v）: %v", removed, serr)
	}
	return true, row, nil
}

// PreActionBackup 大动作前自动备份（件7）：部署建单、整单回滚、卸载下线、升级换版等动作执行前调用。
// reason 必填（写明是哪个动作，如「部署建单（install）」「整单回滚 订单#12」），随审计/事件/列表展示；
// 设置关闭时返回 (nil, ErrPreActionDisabled)——调用方按「跳过」处理；其余错误调用方应拦截动作并平铺原因。
// 成功后按 keep_pre_action 清理旧的 pre_action 备份（manual/pre_restore 不动）。
func (s *Service) PreActionBackup(reason string, actor repo.AuditActor) (*repo.PlatformBackup, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, errors.New("大动作前备份必须写明触发原因")
	}
	if utf8.RuneCountInString(reason) > maxReasonRunes {
		reason = string([]rune(reason)[:maxReasonRunes])
	}
	set := s.defaults()
	if v, err := s.GetSchedule(); err == nil {
		set = v.Settings
	} else {
		log.Printf("[backup] 大动作前备份：调度设置读取失败，按缺省执行: %v", err)
	}
	if !set.PreActionEnabled {
		return nil, ErrPreActionDisabled
	}
	row, err := s.createWithReason(BackupKindPreAction, reason, actor)
	if err != nil {
		return nil, err
	}
	if removed, perr := s.Prune(BackupKindPreAction, set.KeepPreAction, repo.AuditActor{Name: SchedulerActorName}); perr != nil {
		log.Printf("[backup] 大动作前备份保留清理部分失败（已删 %v）: %v", removed, perr)
	}
	if removed, serr := s.SweepOrphans(repo.AuditActor{Name: SchedulerActorName}); serr != nil {
		log.Printf("[backup] 孤儿备份文件清扫部分失败（已删 %v）: %v", removed, serr)
	}
	return row, nil
}

// prefixForKind 落盘文件名前缀（uniqueTarget 同口径；保留清理只删前缀对得上的文件，防账面被改误删他文件）。
func prefixForKind(kind string) string {
	switch kind {
	case model.BackupKindScheduled:
		return "scheduled-"
	case BackupKindPreAction:
		return "pre-action-"
	case model.BackupKindPreRestore:
		return "pre-restore-"
	case model.BackupKindManual:
		return "platform-"
	}
	return ""
}

// Prune 保留策略：四类备份均可清理（scheduled/pre_action 按设置份数，manual/pre_restore
// 按 ManualKeep/PreRestoreKeep 有界保留）；留最新 keep 份，其余删文件（库快照 + MIB 归档 +
// 恢复脚本）再删行与触发原因键。待恢复目标（pending_restore 指向或 status=restored）不删。
func (s *Service) Prune(kind string, keep int, actor repo.AuditActor) ([]int64, error) {
	if !validBackupKind(kind) {
		return nil, fmt.Errorf("保留策略拒绝清理未知备份类型 %s", kind)
	}
	if keep < MinKeep {
		keep = MinKeep
	}
	rows, err := s.DB.ListBackupRowsByKind(kind)
	if err != nil {
		return nil, err
	}
	var pendingID int64
	if p, err := s.PendingRestore(); err == nil && p != nil {
		pendingID = p.BackupID
	}
	var removed []int64
	var errs []string
	for i, r := range rows {
		if i < keep {
			continue
		}
		if r.ID == pendingID || r.Status == model.BackupStatusRestored {
			continue
		}
		base := filepath.Base(r.FilePath)
		if !strings.HasPrefix(base, prefixForKind(kind)) || !strings.HasSuffix(base, ".db") {
			errs = append(errs, fmt.Sprintf("#%d 文件名 %s 与类型 %s 不符，拒绝删除", r.ID, base, kind))
			continue
		}
		if err := s.removeBackupFiles(r); err != nil {
			errs = append(errs, fmt.Sprintf("#%d 文件删除失败: %v", r.ID, err))
			continue
		}
		if err := s.DB.DeleteBackupRow(r.ID); err != nil {
			errs = append(errs, fmt.Sprintf("#%d 账面删除失败: %v", r.ID, err))
			continue
		}
		_ = s.DB.DeleteMetaKey(backupReasonMetaKey(r.ID))
		removed = append(removed, r.ID)
	}
	if len(removed) > 0 || len(errs) > 0 {
		detail, _ := json.Marshal(map[string]any{"kind": kind, "keep": keep, "removed_ids": removed, "errors": errs})
		result := model.AuditResultSuccess
		if len(errs) > 0 {
			result = model.AuditResultFailed
		}
		var actorID *int64
		if actor.ID != nil {
			v := *actor.ID
			actorID = &v
		}
		_ = s.DB.AppendAudit(repo.AuditEntry{
			ActorID: actorID, ActorName: actor.Name, Action: AuditActionBackupPrune,
			TargetType: model.AuditTargetPlatform, TargetID: "backup:" + kind,
			Result: result, Detail: detail,
		})
	}
	if len(errs) > 0 {
		return removed, errors.New(strings.Join(errs, "；"))
	}
	return removed, nil
}

// SweepOrphans 孤儿备份文件清扫（2026-12-10 根盘清理裁定）：备份目录内与账面
// （platform_backups 行）对不上的备份文件——创建中断（进程重启打断拷贝）、恢复换库
// 回滚账面等所致——超过 orphanMinAge 即删（防误删正在创建中的文件），审计留痕。
// 只认四类备份文件名前缀与 restore-<id>.sh，其余文件一概不动。
func (s *Service) SweepOrphans(actor repo.AuditActor) ([]string, error) {
	rows, err := s.DB.ListBackupRows()
	if err != nil {
		return nil, err
	}
	recorded := map[string]bool{}
	recordedIDs := map[int64]bool{}
	for _, r := range rows {
		recorded[filepath.Base(r.FilePath)] = true
		recordedIDs[r.ID] = true
	}
	entries, err := os.ReadDir(s.BackupsRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	prefixes := []string{"platform-", "scheduled-", "pre-action-", "pre-restore-"}
	var removed []string
	var errs []string
	now := time.Now()
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		orphan := false
		if strings.HasPrefix(name, "restore-") && strings.HasSuffix(name, ".sh") {
			var id int64
			if _, serr := fmt.Sscanf(name, "restore-%d.sh", &id); serr == nil && !recordedIDs[id] {
				orphan = true
			}
		} else {
			for _, p := range prefixes {
				if !strings.HasPrefix(name, p) {
					continue
				}
				base := name
				for _, suf := range []string{".mib.tar.gz", "-journal"} {
					base = strings.TrimSuffix(base, suf)
				}
				if strings.HasSuffix(base, ".db") && !recorded[base] {
					orphan = true
				}
				break
			}
		}
		if !orphan {
			continue
		}
		info, ierr := e.Info()
		if ierr != nil {
			continue
		}
		if now.Sub(info.ModTime()) < orphanMinAge {
			continue // 可能正在创建中，下轮再扫
		}
		if rerr := os.Remove(filepath.Join(s.BackupsRoot, name)); rerr != nil {
			errs = append(errs, fmt.Sprintf("%s 删除失败: %v", name, rerr))
			continue
		}
		removed = append(removed, name)
	}
	if len(removed) > 0 || len(errs) > 0 {
		detail, _ := json.Marshal(map[string]any{"orphan_files_removed": removed, "errors": errs})
		result := model.AuditResultSuccess
		if len(errs) > 0 {
			result = model.AuditResultFailed
		}
		var actorID *int64
		if actor.ID != nil {
			v := *actor.ID
			actorID = &v
		}
		_ = s.DB.AppendAudit(repo.AuditEntry{
			ActorID: actorID, ActorName: actor.Name, Action: AuditActionBackupPrune,
			TargetType: model.AuditTargetPlatform, TargetID: "backup:orphans",
			Result: result, Detail: detail,
		})
	}
	if len(errs) > 0 {
		return removed, errors.New(strings.Join(errs, "；"))
	}
	return removed, nil
}

// removeBackupFiles 删一份备份的盘上文件（库快照 / MIB 归档 / 恢复脚本；不存在不算错）。
func (s *Service) removeBackupFiles(r repo.PlatformBackup) error {
	for _, f := range []string{
		r.FilePath,
		r.FilePath + ".mib.tar.gz",
		filepath.Join(s.BackupsRoot, fmt.Sprintf("restore-%d.sh", r.ID)),
	} {
		if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// samePath 路径同一（Windows 大小写不敏感）。
func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// within child 是否等于或位于 parent 之内。
func within(child, parent string) bool {
	if samePath(child, parent) {
		return true
	}
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// CheckRoot 备份目录独立性与可写性实测：返回绝对路径；不与平台库同目录、不在 MIB 树内、
// 可建目录且可写（建临时文件再删）。
func (s *Service) CheckRoot() (string, error) {
	root, err := filepath.Abs(s.BackupsRoot)
	if err != nil {
		return s.BackupsRoot, fmt.Errorf("备份目录路径解析失败: %w", err)
	}
	if s.DBPath != "" {
		if dbDir, err := filepath.Abs(filepath.Dir(s.DBPath)); err == nil && samePath(root, dbDir) {
			return root, fmt.Errorf("%w（%s）", ErrRootSameAsDB, root)
		}
	}
	if s.MibsRoot != "" {
		if mibs, err := filepath.Abs(s.MibsRoot); err == nil && within(root, mibs) {
			return root, fmt.Errorf("%w（%s 位于 %s）", ErrRootInsideMibs, root, mibs)
		}
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return root, fmt.Errorf("备份目录不可创建: %w", err)
	}
	f, err := os.CreateTemp(root, ".write-probe-*")
	if err != nil {
		return root, fmt.Errorf("备份目录不可写: %w", err)
	}
	name := f.Name()
	_, werr := f.Write([]byte("ok"))
	cerr := f.Close()
	_ = os.Remove(name)
	if werr != nil {
		return root, fmt.Errorf("备份目录写入失败: %w", werr)
	}
	if cerr != nil {
		return root, fmt.Errorf("备份目录写入失败: %w", cerr)
	}
	return root, nil
}

// ScheduleStatus 设置页展示用：生效设置 + 调度器运行态 + 下次计划时刻 + 备份目录实测 + 一键恢复待生效/上次结果。
type ScheduleStatus struct {
	ScheduleView
	SchedulerRunning bool               `json:"scheduler_running"`
	NextRunAt        *int64             `json:"next_run_at"`
	LastScheduledAt  *int64             `json:"last_scheduled_at"`
	ScheduledCount   int                `json:"scheduled_count"`
	PreActionCount   int                `json:"pre_action_count"`
	LastError        string             `json:"last_error,omitempty"`
	LastErrorAt      *int64             `json:"last_error_at,omitempty"`
	BackupsRoot      string             `json:"backups_root"`
	RootWritable     bool               `json:"root_writable"`
	RootError        string             `json:"root_error,omitempty"`
	DBPath           string             `json:"db_path"`
	SelfRestart      bool               `json:"self_restart_enabled"`
	BootRestore      *BootRestoreMarker `json:"boot_restore_pending"`
	LastBootRestore  *BootRestoreResult `json:"last_boot_restore"`
}

// Status 读调度与目录状态（下次计划时刻只在「启用且调度器在跑」时给出，否则 null——不编造）。
func (s *Service) Status() (*ScheduleStatus, error) {
	view, err := s.GetSchedule()
	if err != nil {
		return nil, err
	}
	out := &ScheduleStatus{ScheduleView: *view, SelfRestart: s.SelfRestart && s.RequestRestart != nil}
	if abs, err := filepath.Abs(s.DBPath); err == nil {
		out.DBPath = abs
	} else {
		out.DBPath = s.DBPath
	}
	root, rerr := s.CheckRoot()
	out.BackupsRoot = root
	out.RootWritable = rerr == nil
	if rerr != nil {
		out.RootError = rerr.Error()
	}
	st := s.state()
	st.mu.Lock()
	out.SchedulerRunning = st.running
	if st.lastErr != "" {
		out.LastError = st.lastErr
		ms := st.lastFailAt.UTC().UnixMilli()
		out.LastErrorAt = &ms
	}
	st.mu.Unlock()
	due, last, err := s.nextDue(view.Settings)
	if err != nil {
		return nil, err
	}
	if last != nil {
		v := last.CreatedAt
		out.LastScheduledAt = &v
	}
	if view.Settings.Enabled && out.SchedulerRunning {
		ms := due.UTC().UnixMilli()
		out.NextRunAt = &ms
	}
	if rows, err := s.DB.ListBackupRowsByKind(model.BackupKindScheduled); err == nil {
		out.ScheduledCount = len(rows)
	}
	if rows, err := s.DB.ListBackupRowsByKind(BackupKindPreAction); err == nil {
		out.PreActionCount = len(rows)
	}
	out.BootRestore, _ = readBootMarker(s.BackupsRoot)
	out.LastBootRestore, _ = readLastBootResult(s.BackupsRoot)
	return out, nil
}

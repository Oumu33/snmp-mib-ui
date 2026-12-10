// schedule_test.go —— 件7 计划备份/保留策略/大动作前备份/备份目录校验/设置持久化单测（零网络）。
package backupsvc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func countAudit(t *testing.T, db *repo.DB, action, result string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND result=?`, action, result).Scan(&n); err != nil {
		t.Fatalf("读审计: %v", err)
	}
	return n
}

func mustSaveSchedule(t *testing.T, s *Service, st ScheduleSettings) {
	t.Helper()
	if _, err := s.SaveSchedule(st, repo.AuditActor{Name: "tester"}); err != nil {
		t.Fatalf("保存调度设置: %v", err)
	}
}

// TestScheduleTickRunsWhenDue 到点触发：首份=调度器启动后 firstDelay；之后=上一份计划备份 + 间隔；
// 到点出 kind=scheduled 备份，保留 1 份时旧计划备份文件与账面一并清理。
func TestScheduleTickRunsWhenDue(t *testing.T) {
	s, db := svcTestNew(t)
	mustSaveSchedule(t, s, ScheduleSettings{Enabled: true, IntervalHours: 24, KeepScheduled: 1, PreActionEnabled: true, KeepPreAction: 20})
	base := time.Now()
	st := s.state()
	st.mu.Lock()
	st.startedAt = base
	st.firstDelay = 5 * time.Minute
	st.mu.Unlock()

	if ran, _, err := s.ScheduleTick(base); ran || err != nil {
		t.Fatalf("启动即刻未到首份时刻，不应执行: ran=%v err=%v", ran, err)
	}
	ran, row1, err := s.ScheduleTick(base.Add(6 * time.Minute))
	if !ran || err != nil || row1 == nil {
		t.Fatalf("首份到点应执行: ran=%v err=%v", ran, err)
	}
	if row1.Kind != model.BackupKindScheduled || !strings.HasPrefix(filepath.Base(row1.FilePath), "scheduled-") {
		t.Fatalf("计划备份 kind/文件名口径不符: %s %s", row1.Kind, row1.FilePath)
	}
	now2 := time.Now()
	if ran, _, _ := s.ScheduleTick(now2.Add(23 * time.Hour)); ran {
		t.Fatal("距上一份计划备份不足间隔，不应执行")
	}
	ran, row2, err := s.ScheduleTick(now2.Add(24*time.Hour + time.Minute))
	if !ran || err != nil || row2 == nil {
		t.Fatalf("间隔到点应执行: ran=%v err=%v", ran, err)
	}
	rows, err := db.ListBackupRowsByKind(model.BackupKindScheduled)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != row2.ID {
		t.Fatalf("保留 1 份：应只剩最新一份 #%d，实得 %+v", row2.ID, rows)
	}
	if _, err := os.Stat(row1.FilePath); !os.IsNotExist(err) {
		t.Fatalf("被清理的旧计划备份文件应已删除: %v", err)
	}
	if countAudit(t, db, AuditActionBackupPrune, model.AuditResultSuccess) != 1 {
		t.Fatal("保留清理应落一条 platform_backup_prune 审计")
	}
}

func TestScheduleDisabledNeverRuns(t *testing.T) {
	s, _ := svcTestNew(t)
	mustSaveSchedule(t, s, ScheduleSettings{Enabled: false, IntervalHours: 1, KeepScheduled: 3, PreActionEnabled: true, KeepPreAction: 20})
	if ran, _, _ := s.ScheduleTick(time.Now().Add(1000 * time.Hour)); ran {
		t.Fatal("计划备份关闭时不应执行")
	}
	stat, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if stat.NextRunAt != nil {
		t.Fatal("关闭（且调度器未运行）时下次计划时刻应为 null，不编造")
	}
}

// TestPruneOnlyScheduledKeepsNewestN 保留策略只删 scheduled 且留最新 N 份；manual/pre_restore 不动、拒绝清理；
// 待恢复目标不删。
func TestPruneOnlyScheduledKeepsNewestN(t *testing.T) {
	s, db := svcTestNew(t)
	actor := repo.AuditActor{Name: "tester"}
	manual, err := s.Create(model.BackupKindManual, actor)
	if err != nil {
		t.Fatal(err)
	}
	pre, err := s.Create(model.BackupKindPreRestore, actor)
	if err != nil {
		t.Fatal(err)
	}
	var sched []*repo.PlatformBackup
	for i := 0; i < 5; i++ {
		b, err := s.Create(model.BackupKindScheduled, repo.AuditActor{Name: SchedulerActorName})
		if err != nil {
			t.Fatalf("第 %d 份计划备份: %v", i, err)
		}
		sched = append(sched, b)
	}
	// 最旧一份计划备份被武装为待恢复目标 → 保留清理必须跳过
	if _, err := s.ArmRestore(sched[0].ID, actor); err != nil {
		t.Fatalf("武装: %v", err)
	}
	removed, err := s.Prune(model.BackupKindScheduled, 2, actor)
	if err != nil {
		t.Fatalf("清理: %v", err)
	}
	want := map[int64]bool{sched[1].ID: true, sched[2].ID: true}
	if len(removed) != 2 || !want[removed[0]] || !want[removed[1]] {
		t.Fatalf("应删 #%d #%d（第 2/3 旧，最旧一份是待恢复目标不删），实删 %v", sched[1].ID, sched[2].ID, removed)
	}
	left, _ := db.ListBackupRowsByKind(model.BackupKindScheduled)
	if len(left) != 3 || left[0].ID != sched[4].ID || left[1].ID != sched[3].ID || left[2].ID != sched[0].ID {
		t.Fatalf("剩余应为最新 2 份 + 待恢复目标: %+v", left)
	}
	for _, b := range []*repo.PlatformBackup{manual, pre} {
		row, err := db.GetBackupRow(b.ID)
		if err != nil || row == nil {
			t.Fatalf("%s 备份 #%d 不得被 scheduled 清理误删: %v", b.Kind, b.ID, err)
		}
		if _, err := os.Stat(b.FilePath); err != nil {
			t.Fatalf("%s 备份文件不得被 scheduled 清理误删: %v", b.Kind, err)
		}
	}
	// 2026-12-10 裁定：manual/pre_restore 改有界保留（不再拒绝清理）；未知类型仍拒绝。
	if removed, err := s.Prune(model.BackupKindManual, 1, actor); err != nil || len(removed) != 0 {
		t.Fatalf("manual 仅 1 份时清理应无删除: removed=%v err=%v", removed, err)
	}
	if removed, err := s.Prune(model.BackupKindPreRestore, 1, actor); err != nil || len(removed) != 1 || removed[0] != pre.ID {
		t.Fatalf("pre_restore 留最新 1 份应删旧份 #%d: removed=%v err=%v", pre.ID, removed, err)
	}
	if _, err := s.Prune("bogus_kind", 1, actor); err == nil {
		t.Fatal("保留策略应拒绝清理未知类型")
	}
}

// TestPreActionBackup PreActionBackup 产生 kind=pre_action 记录（原因随事件/列表）；空原因拒绝；
// 关闭时 ErrPreActionDisabled 且不产行；按 keep_pre_action 清理。
func TestPreActionBackup(t *testing.T) {
	s, db := svcTestNew(t)
	actor := repo.AuditActor{Name: "tester"}
	if _, err := s.PreActionBackup("  ", actor); err == nil {
		t.Fatal("空原因应拒绝")
	}
	b, err := s.PreActionBackup("部署建单（install）", actor)
	if err != nil {
		t.Fatalf("大动作前备份: %v", err)
	}
	if b.Kind != BackupKindPreAction || !strings.HasPrefix(filepath.Base(b.FilePath), "pre-action-") {
		t.Fatalf("kind/文件名口径不符: %s %s", b.Kind, b.FilePath)
	}
	if got := s.BackupReason(b.ID); got != "部署建单（install）" {
		t.Fatalf("触发原因应落库，实得 %q", got)
	}
	evs := listEventsByKind(t, db, "backup_created")
	if len(evs) != 1 || !strings.Contains(evs[0].Detail, "部署建单（install）") || !strings.Contains(evs[0].Title, "kind=pre_action") {
		t.Fatalf("成功事件应含 kind 与原因: %+v", evs)
	}
	mustSaveSchedule(t, s, ScheduleSettings{Enabled: true, IntervalHours: 24, KeepScheduled: 7, PreActionEnabled: true, KeepPreAction: 2})
	for i := 0; i < 2; i++ {
		if _, err := s.PreActionBackup("整单回滚 订单#12", actor); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := db.ListBackupRowsByKind(BackupKindPreAction)
	if len(rows) != 2 {
		t.Fatalf("keep_pre_action=2：应只留 2 份，实得 %d", len(rows))
	}
	if s.BackupReason(b.ID) != "" {
		t.Fatal("被清理的大动作前备份，其原因键应一并删除")
	}
	mustSaveSchedule(t, s, ScheduleSettings{Enabled: true, IntervalHours: 24, KeepScheduled: 7, PreActionEnabled: false, KeepPreAction: 2})
	row, err := s.PreActionBackup("卸载下线", actor)
	if !errors.Is(err, ErrPreActionDisabled) || row != nil {
		t.Fatalf("关闭时应 ErrPreActionDisabled 且无行: row=%v err=%v", row, err)
	}
}

// TestCheckRoot 备份目录：不可写（是普通文件）/ 与库同目录 / 位于 MIB 树内 一律报错；正常目录可写且不留探针文件。
func TestCheckRoot(t *testing.T) {
	s, _ := svcTestNew(t)
	if _, err := s.CheckRoot(); err != nil {
		t.Fatalf("正常备份目录应通过: %v", err)
	}
	entries, _ := os.ReadDir(s.BackupsRoot)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".write-probe-") {
			t.Fatalf("探针文件不得残留: %s", e.Name())
		}
	}
	orig := s.BackupsRoot

	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.BackupsRoot = blocker
	if _, err := s.CheckRoot(); err == nil {
		t.Fatal("备份目录是普通文件（不可建目录/不可写）应报错")
	}
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.RootWritable || st.RootError == "" {
		t.Fatalf("状态应如实报目录不可写: %+v", st)
	}

	s.BackupsRoot = filepath.Dir(s.DBPath)
	if _, err := s.CheckRoot(); !errors.Is(err, ErrRootSameAsDB) {
		t.Fatalf("与库同目录应 ErrRootSameAsDB，实得 %v", err)
	}
	s.BackupsRoot = filepath.Join(s.MibsRoot, "backups")
	if _, err := s.CheckRoot(); !errors.Is(err, ErrRootInsideMibs) {
		t.Fatalf("位于 MIB 树内应 ErrRootInsideMibs，实得 %v", err)
	}
	s.BackupsRoot = orig
}

// TestScheduleSettingsPersist 设置持久化：未存=配置缺省；保存后落 seed_meta，换一个 Service 实例读回一致；
// 越界拒绝且不落库；修改落审计。
func TestScheduleSettingsPersist(t *testing.T) {
	s, db := svcTestNew(t)
	s.ScheduleDefaults = ScheduleSettings{Enabled: true, IntervalHours: 6, KeepScheduled: 4, PreActionEnabled: true, KeepPreAction: 10}
	v, err := s.GetSchedule()
	if err != nil {
		t.Fatal(err)
	}
	if v.Source != "config_default" || v.Settings.IntervalHours != 6 || v.Settings.KeepScheduled != 4 {
		t.Fatalf("未存时应取配置缺省: %+v", v)
	}
	want := ScheduleSettings{Enabled: false, IntervalHours: 12, KeepScheduled: 9, PreActionEnabled: false, KeepPreAction: 30}
	if _, err := s.SaveSchedule(want, repo.AuditActor{Name: "admin"}); err != nil {
		t.Fatal(err)
	}
	s2 := New(db, s.DBPath, s.BackupsRoot)
	v2, err := s2.GetSchedule()
	if err != nil {
		t.Fatal(err)
	}
	if v2.Source != "db" || v2.Settings != want || v2.UpdatedBy != "admin" || v2.UpdatedAt <= 0 {
		t.Fatalf("设置应持久化并可由新实例读回: %+v", v2)
	}
	bad := want
	bad.IntervalHours = 0
	if _, err := s.SaveSchedule(bad, repo.AuditActor{Name: "admin"}); !errors.Is(err, ErrBadSchedule) {
		t.Fatalf("越界应 ErrBadSchedule，实得 %v", err)
	}
	bad = want
	bad.KeepScheduled = MaxKeepScheduled + 1
	if _, err := s.SaveSchedule(bad, repo.AuditActor{Name: "admin"}); !errors.Is(err, ErrBadSchedule) {
		t.Fatalf("保留份数越界应 ErrBadSchedule，实得 %v", err)
	}
	if v3, _ := s2.GetSchedule(); v3.Settings != want {
		t.Fatalf("越界保存不得落库: %+v", v3.Settings)
	}
	if countAudit(t, db, AuditActionScheduleUpdate, model.AuditResultSuccess) != 1 {
		t.Fatal("修改调度设置应落 1 条审计")
	}
}

// TestScheduleTickFailure 计划备份失败：记审计（failed）+ 事件 backup_failed + 状态带最近错误；按退避不立刻重试。
func TestScheduleTickFailure(t *testing.T) {
	s, db := svcTestNew(t)
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.BackupsRoot = blocker
	now := time.Now()
	ran, row, err := s.ScheduleTick(now)
	if !ran || row != nil || err == nil {
		t.Fatalf("备份目录不可用时应执行且失败: ran=%v row=%v err=%v", ran, row, err)
	}
	if countAudit(t, db, model.AuditActionBackupCreate, model.AuditResultFailed) != 1 {
		t.Fatal("计划备份失败应落 1 条 failed 审计")
	}
	if n := len(listEventsByKind(t, db, "backup_failed")); n != 1 {
		t.Fatalf("计划备份失败应落 1 条 backup_failed 事件，实得 %d", n)
	}
	st, err := s.Status()
	if err != nil {
		t.Fatal(err)
	}
	if st.LastError == "" || st.LastErrorAt == nil {
		t.Fatalf("状态应带最近一次失败: %+v", st)
	}
	if ran, _, _ := s.ScheduleTick(now.Add(time.Minute)); ran {
		t.Fatal("失败后应按退避等待，不得每分钟重试")
	}
	if ran, _, _ := s.ScheduleTick(now.Add(defaultRetryBackoff + time.Minute)); !ran {
		t.Fatal("退避期满应重试")
	}
}

// TestDefaultKeepCaps 钉住缺省口径（ 定版 → 2026-12-05 用户亲定）：
// 备份机制保持可验（缺省开），副本无保留价值——scheduled/pre_action 各留
// 最近 1 份，单份约 1G 不许在 instance 盘上攒。
func TestDefaultKeepCaps(t *testing.T) {
	d := DefaultScheduleSettings()
	if !d.Enabled || !d.PreActionEnabled {
		t.Fatalf("备份机制缺省应保持开（可验口径），实得 %+v", d)
	}
	if d.KeepScheduled != 1 {
		t.Fatalf("scheduled 缺省保留应为 1 份，实得 %d", d.KeepScheduled)
	}
	if d.KeepPreAction != 1 {
		t.Fatalf("pre_action 缺省保留应为 1 份，实得 %d", d.KeepPreAction)
	}
}

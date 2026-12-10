// bootrestore.go —— 件7「一键恢复」：武装 + 开机换库（仍是停服换文件口径，不做在线热恢复）。
//
//	一键恢复 = 既有恢复武装（sha256 复核 + 自动 pre-restore 预备份 + 恢复脚本 + pending_restore）
//	再在备份目录写一份开机换库标记 restore-on-boot.json。平台进程下次启动时、打开平台库之前
//	（main 里 repo.Open 之前，此刻进程未持有库文件=停服态）由 ApplyBootRestore 执行换文件：
//	  ① 复核备份 sha256（及 MIB 归档 sha256）② 当前库（含 -wal/-shm）留 .pre-restore-swap 二重保险副本
//	  ③ 备份文件经临时文件 rename 落位、删除 WAL 伴生 ④ 有 MIB 归档则还原 MIB 树（失败则库文件回退）
//	  ⑤ 标记归档为 restore-on-boot.<时刻>.<结果>.json（只执行一次，不会反复换库）、结果写 restore-on-boot.last.json。
//	库打开并迁移后 RecordBootRestore 清待恢复标记、补登记备份目录里账面缺失的备份文件（恢复库是旧快照，
//	快照之后的备份行不在库里——补登记后列表仍能看到「恢复前预备份」，可再一键退回）、落事件与审计。
//	重启本身：开启 backup.self_restart_on_restore 时平台以退出码 75 自退出，交守护进程（交付单元
//	Restart=on-failure）拉起；未开启或无守护进程时须人工重启——平台无法自己把自己拉起来。
package backupsvc

import (
	"archive/tar"
	"compress/gzip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

const (
	bootMarkerName     = "restore-on-boot.json"
	bootLastResultName = "restore-on-boot.last.json"
	// RestoreModeOnBoot 一键恢复口径名（停服换文件的一种：换文件发生在下次启动、开库之前）。
	RestoreModeOnBoot = "swap_file_on_next_boot"
	// RestartExitCode 一键恢复自重启退出码（非 0，交付单元 Restart=on-failure 会拉起）。
	RestartExitCode = 75

	BootStatusApplied        = "applied"
	BootStatusAlreadySwapped = "already_swapped"
	BootStatusFailed         = "failed"

	AuditActionRestoreOnBootArm = "platform_backup_restore_on_boot_arm"
	AuditActionRestoreDisarm    = "platform_backup_restore_disarm"
	AuditActionRestoreApply     = "platform_backup_restore_apply"

	seedChecksumMetaKey = "components_yaml_sha256"
)

// restartDelay 一键恢复自退出前等待（让 HTTP 响应先送达）。
var restartDelay = 1500 * time.Millisecond

var (
	// ErrSeedChecksumMismatch 备份内组件种子校验和与当前不同：恢复后启动会被种子守卫拒绝（SPEC 3.4），一键恢复拦截。
	ErrSeedChecksumMismatch = errors.New("备份内组件种子校验和与当前平台不同")
	// ErrNoPendingRestore 无可撤销的待恢复计划。
	ErrNoPendingRestore = errors.New("当前没有已武装的恢复计划")
)

// BootRestoreMarker 开机换库标记（落备份目录，不落库——换库时库尚未打开）。
type BootRestoreMarker struct {
	BackupID       int64  `json:"backup_id"`
	BackupFile     string `json:"backup_file"`
	SHA256         string `json:"sha256"`
	DBPath         string `json:"db_path"`
	MibArchive     string `json:"mib_archive,omitempty"`
	MibSHA256      string `json:"mib_sha256,omitempty"`
	MibsRoot       string `json:"mibs_root"`
	PreRestoreID   int64  `json:"pre_restore_backup_id"`
	PreRestoreFile string `json:"pre_restore_backup_file"`
	ArmedBy        string `json:"armed_by"`
	ArmedAt        int64  `json:"armed_at"`
}

// BootRestoreResult 开机换库结果（落 restore-on-boot.last.json，并由 RecordBootRestore 落事件/审计）。
type BootRestoreResult struct {
	Marker      BootRestoreMarker `json:"marker"`
	Status      string            `json:"status"`
	Error       string            `json:"error,omitempty"`
	SwapCopy    string            `json:"swap_copy,omitempty"`
	MibRestored bool              `json:"mib_restored"`
	FinishedAt  int64             `json:"finished_at"`
}

// OneClickRestorePlan 一键恢复出参。
type OneClickRestorePlan struct {
	RestorePlan
	OneClickMode     string `json:"one_click_mode"`
	BootMarker       string `json:"boot_marker"`
	RestartRequested bool   `json:"restart_requested"`
	RestartScheduled bool   `json:"restart_scheduled"`
	RestartNote      string `json:"restart_note"`
}

// backupSeedState 只读打开备份文件读组件种子校验和与组件行数（不设 WAL、mode=ro——不改备份文件字节）。
func backupSeedState(path string) (stored string, has bool, comps int, err error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		return "", false, 0, err
	}
	defer db.Close()
	err = db.QueryRow(`SELECT value FROM seed_meta WHERE key=?`, seedChecksumMetaKey).Scan(&stored)
	switch {
	case err == sql.ErrNoRows:
		stored, has, err = "", false, nil
	case err != nil:
		return "", false, 0, err
	default:
		has = true
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM components`).Scan(&comps)
	return stored, has, comps, nil
}

// ArmRestoreOnBoot 一键恢复：种子守卫预判 → 既有恢复武装（ArmRestore）→ 写开机换库标记 → 可选自重启。
func (s *Service) ArmRestoreOnBoot(id int64, actor repo.AuditActor, restartNow bool) (*OneClickRestorePlan, error) {
	row, err := s.DB.GetBackupRow(id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	// 种子守卫预判（零状态变更）：备份内种子校验和与当前不同且备份有组件数据 → 恢复后 seed.Load 会拒绝启动，
	// 自重启会进入拉起失败循环——一键恢复拦截，改走脚本恢复并先执行 seed-accept-checksum。
	if _, statErr := os.Stat(row.FilePath); statErr == nil {
		cur, curHas, _ := s.DB.GetMeta(seedChecksumMetaKey)
		bk, bkHas, comps, serr := backupSeedState(row.FilePath)
		if serr == nil && bkHas && curHas && bk != cur && comps > 0 {
			return nil, fmt.Errorf("%w（备份 %s… ≠ 当前 %s…）：恢复后平台启动会被种子守卫拒绝，一键恢复已拦截；请改用恢复脚本，并在启动前执行 seed-accept-checksum",
				ErrSeedChecksumMismatch, shortSum(bk), shortSum(cur))
		}
	}
	plan, err := s.ArmRestore(id, actor)
	if err != nil {
		return nil, err
	}
	absDB, err := filepath.Abs(s.DBPath)
	if err != nil {
		absDB = s.DBPath
	}
	mibsRoot := s.MibsRoot
	if a, err := filepath.Abs(mibsRoot); err == nil {
		mibsRoot = a
	}
	m := BootRestoreMarker{
		BackupID: plan.BackupID, BackupFile: plan.BackupFile, SHA256: plan.SHA256, DBPath: absDB,
		MibsRoot: mibsRoot, PreRestoreID: plan.PreRestoreID, PreRestoreFile: plan.PreRestoreFile,
		ArmedBy: actor.Name, ArmedAt: time.Now().UTC().UnixMilli(),
	}
	if arch := plan.BackupFile + ".mib.tar.gz"; fileExists(arch) {
		_, sum, err := fileDigest(arch)
		if err != nil {
			return nil, fmt.Errorf("已武装恢复，但 MIB 归档 sha256 实算失败、开机换库标记未写（可用恢复脚本或撤销）: %w", err)
		}
		m.MibArchive, m.MibSHA256 = arch, sum
	}
	markerPath := filepath.Join(s.BackupsRoot, bootMarkerName)
	if err := writeJSONAtomic(markerPath, m); err != nil {
		return nil, fmt.Errorf("已武装恢复，但开机换库标记写入失败（可用恢复脚本或撤销）: %w", err)
	}
	out := &OneClickRestorePlan{RestorePlan: *plan, OneClickMode: RestoreModeOnBoot, BootMarker: markerPath, RestartRequested: restartNow}
	out.Steps = append(append([]string{}, plan.Steps...), "一键恢复：平台下次启动、打开库之前自动完成上述换文件（含 MIB 树），无需手工执行脚本")
	switch {
	case restartNow && s.SelfRestart && s.RequestRestart != nil:
		out.RestartScheduled = true
		out.RestartNote = fmt.Sprintf("平台约 %.1f 秒后以退出码 %d 自退出，由守护进程拉起后自动换库；无守护进程时请人工启动", restartDelay.Seconds(), RestartExitCode)
		fn := s.RequestRestart
		go func() {
			time.Sleep(restartDelay)
			fn()
		}()
	case restartNow:
		out.RestartNote = "未开启自重启（server.yaml backup.self_restart_on_restore=false）：请人工重启平台，启动时自动换库"
	default:
		out.RestartNote = "已武装开机换库：平台下次启动时自动换库，重启时机由你决定"
	}
	var actorID *int64
	if actor.ID != nil {
		v := *actor.ID
		actorID = &v
	}
	detail, _ := json.Marshal(map[string]any{
		"backup_id": m.BackupID, "backup_file": filepath.Base(m.BackupFile), "sha256": m.SHA256,
		"pre_restore_backup_id": m.PreRestoreID, "mib_archive": m.MibArchive != "",
		"restart_requested": restartNow, "restart_scheduled": out.RestartScheduled, "mode": RestoreModeOnBoot,
	})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actorID, ActorName: actor.Name, Action: AuditActionRestoreOnBootArm,
		TargetType: model.AuditTargetPlatform, TargetID: fmt.Sprintf("backup:%d", m.BackupID), Detail: detail,
	})
	return out, nil
}

// DisarmRestore 撤销已武装的恢复（脚本武装与一键恢复通用）：删开机换库标记与恢复脚本、目标行回 verified、
// 清 pending_restore、审计。恢复前预备份保留（安全网，不删）。
func (s *Service) DisarmRestore(actor repo.AuditActor) (*PendingRestore, error) {
	pending, err := s.PendingRestore()
	if err != nil {
		return nil, err
	}
	markerPath := filepath.Join(s.BackupsRoot, bootMarkerName)
	hadMarker := fileExists(markerPath)
	if pending == nil && !hadMarker {
		return nil, ErrNoPendingRestore
	}
	if hadMarker {
		if err := os.Remove(markerPath); err != nil {
			return nil, fmt.Errorf("开机换库标记删除失败（撤销中止，未改库）: %w", err)
		}
	}
	if pending != nil {
		if row, err := s.DB.GetBackupRow(pending.BackupID); err == nil && row != nil && row.Status == model.BackupStatusRestored {
			if err := s.DB.SetBackupRowStatus(row.ID, model.BackupStatusVerified); err != nil {
				return nil, err
			}
		}
		if pending.RestoreScript != "" {
			_ = os.Remove(pending.RestoreScript)
		}
		if err := s.DB.DeleteMetaKey(PendingRestoreMetaKey); err != nil {
			return nil, err
		}
	}
	var actorID *int64
	if actor.ID != nil {
		v := *actor.ID
		actorID = &v
	}
	target := "backup:pending"
	if pending != nil {
		target = fmt.Sprintf("backup:%d", pending.BackupID)
	}
	detail, _ := json.Marshal(map[string]any{"pending": pending, "boot_marker_removed": hadMarker})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actorID, ActorName: actor.Name, Action: AuditActionRestoreDisarm,
		TargetType: model.AuditTargetPlatform, TargetID: target, Detail: detail,
	})
	return pending, nil
}

// ApplyBootRestore 开机换库（main 在 repo.Open 之前调用；无标记返回 nil,nil）。
// 失败时当前库保持原样（已换则回退），标记归档为 failed 不再重试；返回结果供开库后 RecordBootRestore 落痕。
func ApplyBootRestore(backupsRoot, dbPath string) (*BootRestoreResult, error) {
	markerPath := filepath.Join(backupsRoot, bootMarkerName)
	m, err := readBootMarker(backupsRoot)
	if err != nil {
		res := &BootRestoreResult{Status: BootStatusFailed, Error: "开机换库标记解析失败: " + err.Error()}
		finishBootRestore(res, backupsRoot, markerPath)
		return res, errors.New(res.Error)
	}
	if m == nil {
		return nil, nil
	}
	res := &BootRestoreResult{Marker: *m}
	fail := func(e error) (*BootRestoreResult, error) {
		res.Status = BootStatusFailed
		res.Error = e.Error()
		finishBootRestore(res, backupsRoot, markerPath)
		return res, e
	}
	absDB, err := filepath.Abs(dbPath)
	if err != nil {
		return fail(fmt.Errorf("平台库路径解析失败: %w", err))
	}
	if !samePath(absDB, m.DBPath) {
		return fail(fmt.Errorf("标记里的库路径 %s 与当前配置 %s 不符，拒绝换库", m.DBPath, absDB))
	}
	_, sum, err := fileDigest(m.BackupFile)
	if err != nil {
		return fail(fmt.Errorf("备份文件不可读: %w", err))
	}
	if sum != m.SHA256 {
		return fail(fmt.Errorf("%w: 账面 %s vs 实算 %s", ErrSHAMismatch, m.SHA256, sum))
	}
	if m.MibArchive != "" {
		_, msum, err := fileDigest(m.MibArchive)
		if err != nil {
			return fail(fmt.Errorf("MIB 归档不可读: %w", err))
		}
		if msum != m.MibSHA256 {
			return fail(fmt.Errorf("MIB 归档 sha256 不符: 账面 %s vs 实算 %s", m.MibSHA256, msum))
		}
	}
	// 已由恢复脚本换过（当前库即目标备份）→ 不重复换，免得把脚本留的二重保险副本覆盖掉
	if _, cur, err := fileDigest(absDB); err == nil && cur == m.SHA256 {
		res.Status = BootStatusAlreadySwapped
		finishBootRestore(res, backupsRoot, markerPath)
		return res, nil
	}
	// ② 二重保险副本（含 WAL 伴生）
	swap := absDB + ".pre-restore-swap"
	if fileExists(absDB) {
		if err := copyFile(absDB, swap); err != nil {
			return fail(fmt.Errorf("当前库二重保险副本失败（未换库）: %w", err))
		}
	}
	for _, side := range []string{"-wal", "-shm"} {
		if fileExists(absDB + side) {
			if err := copyFile(absDB+side, absDB+side+".pre-restore-swap"); err != nil {
				return fail(fmt.Errorf("当前库 %s 伴生副本失败（未换库）: %w", side, err))
			}
		}
	}
	res.SwapCopy = swap
	// ③ 换文件：先把备份落到同目录临时文件，删 WAL 伴生，再 rename 落位
	tmp := absDB + ".restore-tmp"
	if err := copyFile(m.BackupFile, tmp); err != nil {
		return fail(fmt.Errorf("备份文件复制失败（未换库）: %w", err))
	}
	for _, side := range []string{"-wal", "-shm"} {
		if err := os.Remove(absDB + side); err != nil && !errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(tmp)
			return fail(fmt.Errorf("删除 %s 伴生失败（未换库）: %w", side, err))
		}
	}
	if err := os.Rename(tmp, absDB); err != nil {
		_ = os.Remove(tmp)
		rb := rollbackDBSwap(absDB)
		return fail(fmt.Errorf("备份落位失败: %v%s", err, rb))
	}
	// ④ MIB 树
	if m.MibArchive != "" {
		if err := restoreMibTree(m.MibArchive, m.MibsRoot); err != nil {
			rb := rollbackDBSwap(absDB)
			return fail(fmt.Errorf("MIB 归档还原失败，库文件已回退到换库前: %v%s", err, rb))
		}
		res.MibRestored = true
	}
	res.Status = BootStatusApplied
	finishBootRestore(res, backupsRoot, markerPath)
	return res, nil
}

// rollbackDBSwap 库文件回退到二重保险副本（含 WAL 伴生）；返回附加说明（空=回退成功）。
func rollbackDBSwap(absDB string) string {
	swap := absDB + ".pre-restore-swap"
	if !fileExists(swap) {
		return "；无二重保险副本可回退"
	}
	if err := copyFile(swap, absDB); err != nil {
		return "；回退失败，请手工用 " + swap + " 还原: " + err.Error()
	}
	for _, side := range []string{"-wal", "-shm"} {
		if fileExists(absDB + side + ".pre-restore-swap") {
			if err := copyFile(absDB+side+".pre-restore-swap", absDB+side); err != nil {
				return "；库已回退但 " + side + " 伴生回退失败: " + err.Error()
			}
		}
	}
	return ""
}

// finishBootRestore 标记归档（只执行一次）+ 结果落盘。
func finishBootRestore(res *BootRestoreResult, backupsRoot, markerPath string) {
	res.FinishedAt = time.Now().UTC().UnixMilli()
	status := res.Status
	if status == "" {
		status = BootStatusFailed
	}
	arch := filepath.Join(backupsRoot, fmt.Sprintf("restore-on-boot.%s.%s.json", time.Now().UTC().Format("20060102-150405"), status))
	if err := os.Rename(markerPath, arch); err != nil && !errors.Is(err, os.ErrNotExist) {
		if rerr := os.Remove(markerPath); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			log.Printf("[backup] 开机换库标记无法归档也无法删除（下次启动会再次尝试）: %v / %v", err, rerr)
		}
	}
	if err := writeJSONAtomic(filepath.Join(backupsRoot, bootLastResultName), res); err != nil {
		log.Printf("[backup] 开机换库结果落盘失败: %v", err)
	}
}

// RecordBootRestore 开库并迁移后落痕：成功则清待恢复标记 + 补登记账面缺失的备份文件；成功/失败各落事件与审计。
func (s *Service) RecordBootRestore(res *BootRestoreResult) {
	if res == nil {
		return
	}
	m := res.Marker
	detail, _ := json.Marshal(res)
	ev := repo.PlatformEvent{Source: "backup", RefType: "platform_backup"}
	audit := repo.AuditEntry{
		ActorName: "system:startup", Action: AuditActionRestoreApply,
		TargetType: model.AuditTargetPlatform, TargetID: fmt.Sprintf("backup:%d", m.BackupID), Detail: detail,
	}
	switch res.Status {
	case BootStatusApplied, BootStatusAlreadySwapped:
		if err := s.DB.DeleteMetaKey(PendingRestoreMetaKey); err != nil {
			log.Printf("[backup] 换库后清待恢复标记失败: %v", err)
		}
		n, rerr := s.ReconcileOrphanFiles()
		if rerr != nil {
			log.Printf("[backup] 换库后补登记备份文件部分失败: %v", rerr)
		}
		ev.Kind = "backup_restored"
		ev.Severity = "info"
		ev.Title = fmt.Sprintf("平台已按一键恢复换库：backup #%d（%s）", m.BackupID, filepath.Base(m.BackupFile))
		mib := "维持现态（备份无 MIB 归档）"
		if res.MibRestored {
			mib = "已按归档还原"
		}
		how := "开机自动换库"
		if res.Status == BootStatusAlreadySwapped {
			how = "库文件已由恢复脚本换过，开机仅收尾"
		}
		ev.Detail = fmt.Sprintf("%s；换库前当前库副本 %s；恢复前预备份 %s；MIB 树%s；补登记备份文件 %d 份",
			how, res.SwapCopy, m.PreRestoreFile, mib, n)
	default:
		ev.Kind = "backup_restore_failed"
		ev.Severity = "error"
		ev.Title = fmt.Sprintf("一键恢复开机换库失败：backup #%d", m.BackupID)
		ev.Detail = res.Error + "；当前库保持原样，可在设置页撤销或改用恢复脚本"
		audit.Result = model.AuditResultFailed
		audit.ErrorClass = "restore_apply_failed"
	}
	if m.BackupID > 0 {
		id := m.BackupID
		ev.RefID = &id
	}
	if _, err := s.DB.InsertPlatformEvent(ev); err != nil {
		log.Printf("[backup] 换库事件落库失败: %v", err)
	}
	_ = s.DB.AppendAudit(audit)
}

// kindFromFileName 备份文件名前缀 → 类型（uniqueTarget 同口径）。
func kindFromFileName(name string) string {
	switch {
	case strings.HasPrefix(name, "pre-restore-"):
		return model.BackupKindPreRestore
	case strings.HasPrefix(name, "pre-action-"):
		return BackupKindPreAction
	case strings.HasPrefix(name, "scheduled-"):
		return model.BackupKindScheduled
	case strings.HasPrefix(name, "platform-"):
		return model.BackupKindManual
	}
	return ""
}

// ReconcileOrphanFiles 补登记备份目录里账面缺失的备份文件（sha256/大小实算；时刻取文件名 UTC 时间戳，
// 解析不了取文件修改时间）。只在开机换库成功后调用。
func (s *Service) ReconcileOrphanFiles() (int, error) {
	rows, err := s.DB.ListBackupRows()
	if err != nil {
		return 0, err
	}
	known := map[string]bool{}
	for _, r := range rows {
		known[normPath(r.FilePath)] = true
	}
	entries, err := os.ReadDir(s.BackupsRoot)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".db") {
			continue
		}
		kind := kindFromFileName(name)
		if kind == "" {
			continue
		}
		abs, err := filepath.Abs(filepath.Join(s.BackupsRoot, name))
		if err != nil || known[normPath(abs)] {
			continue
		}
		size, sum, err := fileDigest(abs)
		if err != nil {
			errs = append(errs, name+": "+err.Error())
			continue
		}
		includes := includesJSON
		if fileExists(abs + ".mib.tar.gz") {
			includes = includesJSONMib
		}
		ts := int64(0)
		rest := strings.TrimPrefix(name, prefixForKind(kind))
		if len(rest) >= 15 {
			if t, perr := time.Parse("20060102-150405", rest[:15]); perr == nil {
				ts = t.UTC().UnixMilli()
			}
		}
		if ts == 0 {
			if info, ierr := e.Info(); ierr == nil {
				ts = info.ModTime().UTC().UnixMilli()
			}
		}
		id, err := s.DB.CreateBackupRow(kind, abs, size, sum, includes, model.BackupStatusVerified, nil, ts)
		if err != nil {
			errs = append(errs, name+": "+err.Error())
			continue
		}
		detail, _ := json.Marshal(map[string]any{"backup_id": id, "kind": kind, "file": name, "sha256": sum,
			"size_bytes": size, "reregistered": true, "reason": "一键恢复换库后补登记（恢复库为旧快照，快照后的备份行不在库内）"})
		_ = s.DB.AppendAudit(repo.AuditEntry{
			ActorName: "system:startup", Action: model.AuditActionBackupCreate,
			TargetType: model.AuditTargetPlatform, TargetID: fmt.Sprintf("backup:%d", id), Detail: detail,
		})
		n++
	}
	if len(errs) > 0 {
		return n, errors.New(strings.Join(errs, "；"))
	}
	return n, nil
}

func normPath(p string) string {
	p = filepath.Clean(p)
	if filepath.Separator == '\\' {
		return strings.ToLower(p)
	}
	return p
}

func shortSum(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// readBootMarker 读开机换库标记（不存在返回 nil,nil）。
func readBootMarker(root string) (*BootRestoreMarker, error) {
	b, err := os.ReadFile(filepath.Join(root, bootMarkerName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m BootRestoreMarker
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// readLastBootResult 读上次开机换库结果（无则 nil,nil）。
func readLastBootResult(root string) (*BootRestoreResult, error) {
	b, err := os.ReadFile(filepath.Join(root, bootLastResultName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r BootRestoreResult
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// writeJSONAtomic 临时文件 + rename 落盘。
func writeJSONAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o640); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// copyFile 流式复制（先写 dst.copying 并 fsync，再 rename 覆盖 dst）。
func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".copying"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// restoreMibTree MIB 树还原（脚本第 6 步同口径）：现树换到 <root>.pre-restore-swap，再解归档；
// 解包防目录穿越（条目须落在 root 内，只收普通文件与目录）；失败时删半成品并把原树换回。
func restoreMibTree(archive, root string) error {
	swap := root + ".pre-restore-swap"
	if err := os.RemoveAll(swap); err != nil {
		return err
	}
	hadTree := fileExists(root)
	if hadTree {
		if err := os.Rename(root, swap); err != nil {
			return fmt.Errorf("现 MIB 树换出失败: %w", err)
		}
	}
	undo := func(e error) error {
		_ = os.RemoveAll(root)
		if hadTree {
			if rerr := os.Rename(swap, root); rerr != nil {
				return fmt.Errorf("%v；原 MIB 树换回失败，请手工用 %s 还原: %v", e, swap, rerr)
			}
		}
		return e
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return undo(err)
	}
	if err := extractTarGz(archive, root); err != nil {
		return undo(err)
	}
	return nil
}

func extractTarGz(archive, root string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		target := filepath.Join(absRoot, filepath.FromSlash(hdr.Name))
		if !within(target, absRoot) || (samePath(target, absRoot) && hdr.Typeflag != tar.TypeDir) {
			return fmt.Errorf("归档条目越界: %s", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				out.Close()
				return err
			}
			if err := out.Close(); err != nil {
				return err
			}
		default:
			// 链接/设备等非普通条目不收（archiveMibTree 只打普通文件）
		}
	}
}

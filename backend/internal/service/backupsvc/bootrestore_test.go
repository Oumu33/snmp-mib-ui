// bootrestore_test.go —— 件7 一键恢复（武装 + 开机换库）单测：换库只在「开库之前」发生、只执行一次、
// sha 不符零改动、开库后清待恢复标记并补登记快照后的备份文件、自重启钩子、撤销、种子守卫预判。零网络。
package backupsvc

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func reopenDB(t *testing.T, path string) *repo.DB {
	t.Helper()
	db, err := repo.Open(path)
	if err != nil {
		t.Fatalf("重开库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func TestOneClickRestoreAppliedOnBoot(t *testing.T) {
	s, db := svcTestNew(t)
	actor := repo.AuditActor{Name: "tester"}
	b, err := s.Create(model.BackupKindManual, actor)
	if err != nil {
		t.Fatal(err)
	}
	// 备份之后的写入：恢复后必须消失
	if err := db.SetMetaKey("after_backup_marker", "1"); err != nil {
		t.Fatal(err)
	}
	plan, err := s.ArmRestoreOnBoot(b.ID, actor, false)
	if err != nil {
		t.Fatalf("一键恢复武装: %v", err)
	}
	if plan.OneClickMode != RestoreModeOnBoot || plan.RestartScheduled || plan.PreRestoreID == 0 {
		t.Fatalf("出参口径不符: %+v", plan)
	}
	if _, err := os.Stat(plan.BootMarker); err != nil {
		t.Fatalf("开机换库标记应在盘: %v", err)
	}
	// 武装期间运行中库文件零触碰：仍含备份后写入
	if v, has, _ := db.GetMeta("after_backup_marker"); !has || v != "1" {
		t.Fatal("武装不得在运行中换库")
	}
	// 模拟停服：关库后按 main 的顺序在开库前换库
	db.Close()
	res, err := ApplyBootRestore(s.BackupsRoot, s.DBPath)
	if err != nil || res == nil || res.Status != BootStatusApplied {
		t.Fatalf("开机换库应成功: res=%+v err=%v", res, err)
	}
	if _, err := os.Stat(s.DBPath + ".pre-restore-swap"); err != nil {
		t.Fatalf("换库前当前库应留二重保险副本: %v", err)
	}
	if _, err := os.Stat(plan.BootMarker); !os.IsNotExist(err) {
		t.Fatal("标记应已归档（只执行一次）")
	}
	if again, err := ApplyBootRestore(s.BackupsRoot, s.DBPath); again != nil || err != nil {
		t.Fatalf("第二次启动不得再换库: %+v %v", again, err)
	}
	db2 := reopenDB(t, s.DBPath)
	if _, has, _ := db2.GetMeta("after_backup_marker"); has {
		t.Fatal("恢复后库应回到备份时点（备份后写入消失）")
	}
	s2 := New(db2, s.DBPath, s.BackupsRoot)
	s2.RecordBootRestore(res)
	if p, err := s2.PendingRestore(); err != nil || p != nil {
		t.Fatalf("换库后不得遗留待恢复标记: %+v %v", p, err)
	}
	rows, err := db2.ListBackupRows()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for _, r := range rows {
		seen[filepath.Base(r.FilePath)] = r.Kind
	}
	if seen[filepath.Base(b.FilePath)] != model.BackupKindManual || seen[filepath.Base(plan.PreRestoreFile)] != model.BackupKindPreRestore {
		t.Fatalf("快照后的备份文件应补登记（目标备份 + 恢复前预备份，可再退回）: %v", seen)
	}
	if n := len(listEventsByKind(t, db2, "backup_restored")); n != 1 {
		t.Fatalf("换库成功应落 1 条 backup_restored 事件，实得 %d", n)
	}
	last, err := readLastBootResult(s.BackupsRoot)
	if err != nil || last == nil || last.Status != BootStatusApplied {
		t.Fatalf("上次换库结果应落盘: %+v %v", last, err)
	}
}

func TestBootRestoreSHAMismatchLeavesDBUntouched(t *testing.T) {
	s, db := svcTestNew(t)
	actor := repo.AuditActor{Name: "tester"}
	b, err := s.Create(model.BackupKindManual, actor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArmRestoreOnBoot(b.ID, actor, false); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(b.FilePath, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write([]byte("tamper"))
	f.Close()
	db.Close()
	_, before, err := fileDigest(s.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ApplyBootRestore(s.BackupsRoot, s.DBPath)
	if err == nil || res == nil || res.Status != BootStatusFailed || !errors.Is(err, ErrSHAMismatch) {
		t.Fatalf("备份被改动应换库失败: res=%+v err=%v", res, err)
	}
	if _, after, _ := fileDigest(s.DBPath); after != before {
		t.Fatal("换库失败时当前库文件不得改动")
	}
	if again, _ := ApplyBootRestore(s.BackupsRoot, s.DBPath); again != nil {
		t.Fatal("失败标记已归档，下次启动不得反复尝试")
	}
	db2 := reopenDB(t, s.DBPath)
	s2 := New(db2, s.DBPath, s.BackupsRoot)
	s2.RecordBootRestore(res)
	if n := len(listEventsByKind(t, db2, "backup_restore_failed")); n != 1 {
		t.Fatalf("换库失败应落 1 条 backup_restore_failed 事件，实得 %d", n)
	}
	if p, _ := s2.PendingRestore(); p == nil {
		t.Fatal("换库失败时待恢复状态保留（可撤销或改用脚本）")
	}
}

func TestOneClickRestoreSelfRestartHook(t *testing.T) {
	s, _ := svcTestNew(t)
	actor := repo.AuditActor{Name: "tester"}
	b, err := s.Create(model.BackupKindManual, actor)
	if err != nil {
		t.Fatal(err)
	}
	old := restartDelay
	restartDelay = 0
	defer func() { restartDelay = old }()
	ch := make(chan struct{}, 1)
	s.RequestRestart = func() { ch <- struct{}{} }

	// 未开启自重启：不触发钩子，提示人工重启
	plan, err := s.ArmRestoreOnBoot(b.ID, actor, true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.RestartScheduled {
		t.Fatal("未开启 self_restart 时不得自重启")
	}
	select {
	case <-ch:
		t.Fatal("未开启 self_restart 时钩子不得被调用")
	case <-time.After(100 * time.Millisecond):
	}
	// 开启后：触发钩子
	s.SelfRestart = true
	plan, err = s.ArmRestoreOnBoot(b.ID, actor, true)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.RestartScheduled {
		t.Fatal("开启 self_restart 且 restart_now 时应安排自重启")
	}
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("自重启钩子应被调用")
	}
}

func TestDisarmRestore(t *testing.T) {
	s, db := svcTestNew(t)
	actor := repo.AuditActor{Name: "tester"}
	b, err := s.Create(model.BackupKindManual, actor)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.ArmRestoreOnBoot(b.ID, actor, false)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.DisarmRestore(actor)
	if err != nil || p == nil || p.BackupID != b.ID {
		t.Fatalf("撤销: %+v %v", p, err)
	}
	if _, err := os.Stat(plan.BootMarker); !os.IsNotExist(err) {
		t.Fatal("撤销后开机换库标记应删除")
	}
	if pr, _ := s.PendingRestore(); pr != nil {
		t.Fatal("撤销后不得遗留待恢复状态")
	}
	row, _ := db.GetBackupRow(b.ID)
	if row == nil || row.Status != model.BackupStatusVerified {
		t.Fatalf("撤销后目标备份应回 verified: %+v", row)
	}
	if pre, _ := db.GetBackupRow(plan.PreRestoreID); pre == nil {
		t.Fatal("恢复前预备份是安全网，撤销不删")
	}
	if _, err := s.DisarmRestore(actor); !errors.Is(err, ErrNoPendingRestore) {
		t.Fatalf("无武装时撤销应 ErrNoPendingRestore，实得 %v", err)
	}
}

// TestOneClickSeedChecksumMismatchBlocked 备份内组件种子校验和与当前不同 → 一键恢复拦截且零状态变更
// （否则恢复后 seed.Load 拒绝启动、自重启陷入拉起失败循环）。
func TestOneClickSeedChecksumMismatchBlocked(t *testing.T) {
	s, db := svcTestNew(t)
	actor := repo.AuditActor{Name: "tester"}
	if err := db.SetMetaKey(seedChecksumMetaKey, "bbbbbbbbbbbbbbbbbbbb"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO components(key,name,category,created_at) VALUES('t-comp','T','test',1)`); err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(model.BackupKindManual, actor)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetMetaKey(seedChecksumMetaKey, "aaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ArmRestoreOnBoot(b.ID, actor, true); !errors.Is(err, ErrSeedChecksumMismatch) {
		t.Fatalf("种子校验和不同应拦截，实得 %v", err)
	}
	if p, _ := s.PendingRestore(); p != nil {
		t.Fatal("拦截时不得武装")
	}
	if m, _ := readBootMarker(s.BackupsRoot); m != nil {
		t.Fatal("拦截时不得写开机换库标记")
	}
	if rows, _ := db.ListBackupRowsByKind(model.BackupKindPreRestore); len(rows) != 0 {
		t.Fatal("拦截发生在武装之前，不得产生恢复前预备份")
	}
}

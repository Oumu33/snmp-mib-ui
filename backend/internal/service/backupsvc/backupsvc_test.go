// backupsvc_test.go —— 备份服务层单测（task-fix-backups）：
// VACUUM INTO 快照隔离（备份后写入不出现在备份文件中）/ 主密钥零入库（includes 如实）/
// 出参单文件无 WAL 伴生（停服换文件口径的依赖前提）/ 文件名唯一拒覆盖。
package backupsvc

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func svcTestNew(t *testing.T) (*Service, *repo.DB) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "platform.db")
	db, err := repo.Open(dbPath)
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return New(db, dbPath, filepath.Join(dir, "backups")), db
}

func TestCreateSnapshotIsolation(t *testing.T) {
	s, db := svcTestNew(t)

	b1, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("创建备份: %v", err)
	}
	// 备份后再写入（标记数据语义）
	if _, err := db.Exec(`INSERT INTO platform_backups(kind,file_path,size_bytes,sha256,includes,status,created_at)
	    VALUES('manual','x.db',1,'deadbeef','{}','created',123)`); err != nil {
		t.Fatal(err)
	}
	// 直接打开备份文件（独立于平台库）：只含备份时点数据（0 行），隔离于备份后写入
	snap, err := repo.Open(b1.FilePath)
	if err != nil {
		t.Fatalf("打开备份文件: %v", err)
	}
	defer snap.Close()
	var n int
	if err := snap.QueryRow(`SELECT COUNT(*) FROM platform_backups`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("备份文件应只含备份时点数据（0 行），实得 %d 行", n)
	}
	// 主密钥零入库：备份文件内不含密钥文件特征（FileDoc 键名全文搜无）
	raw, err := os.ReadFile(b1.FilePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{`"key_b64"`, `"fingerprint"`} {
		if bytes.Contains(raw, []byte(marker)) {
			t.Fatalf("备份文件不得含主密钥文件特征 %s（密钥另行保管不打进备份）", marker)
		}
	}
}

func TestCreateSingleFileNoSidecars(t *testing.T) {
	s, _ := svcTestNew(t)
	b, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	// 停服换文件口径：备份文件旁不得有 -wal/-shm 伴生（换文件只动主文件）
	for _, side := range []string{b.FilePath + "-wal", b.FilePath + "-shm"} {
		if _, err := os.Stat(side); err == nil {
			t.Fatalf("备份文件不得有伴生 %s（出参须为 rollback journal 单文件）", side)
		}
	}
}

func TestCreateUniqueNameRefuseOverwrite(t *testing.T) {
	s, _ := svcTestNew(t)
	b1, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := s.Create(model.BackupKindPreRestore, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("同秒连建两份备份（manual→pre_restore）应成功: %v", err)
	}
	if b1.FilePath == b2.FilePath {
		t.Fatal("同秒两份备份文件名必须可区分（VACUUM INTO 禁覆盖语义）")
	}
	if b2.Kind != model.BackupKindPreRestore || filepath.Base(b2.FilePath)[:11] != "pre-restore" {
		t.Fatalf("pre-restore 命名口径不符: %s", b2.FilePath)
	}
}

// TestBackupMibTreeArchive MIB 受管库全树随行归档（change-017 定版 9；change017-leftover-20261104）：
// 有树 → .mib.tar.gz 归档在盘、includes.mib_lib=true；无树 → 无归档、includes.mib_lib=false（不虚报）。
func TestBackupMibTreeArchive(t *testing.T) {
	s, _ := svcTestNew(t)

	// 无 MIB 树：mib_lib=false 如实
	b0, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("无 MIB 树备份: %v", err)
	}
	if strings.Contains(b0.Includes, `"mib_lib":true`) {
		t.Fatalf("无 MIB 树时 includes 不得虚报 mib_lib=true: %s", b0.Includes)
	}
	if _, err := os.Stat(b0.FilePath + ".mib.tar.gz"); !os.IsNotExist(err) {
		t.Fatalf("无 MIB 树不得留归档文件")
	}

	// 造 MIB 树（library/brand/pkg@ver/file + staging/scan/file）
	mibs := filepath.Join(filepath.Dir(s.DBPath), "mibs")
	for _, f := range []string{
		filepath.Join(mibs, "library", "huawei", "TEST-PKG@V1", "TEST-PKG.txt"),
		filepath.Join(mibs, "staging", "run-1", "IF-MIB.txt"),
	} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("mib-body"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b1, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("有 MIB 树备份: %v", err)
	}
	if !strings.Contains(b1.Includes, `"mib_lib":true`) {
		t.Fatalf("有 MIB 树时 includes 应 mib_lib=true: %s", b1.Includes)
	}
	arch := b1.FilePath + ".mib.tar.gz"
	if _, err := os.Stat(arch); err != nil {
		t.Fatalf("MIB 归档应在盘: %v", err)
	}
	// 归档内容抽验：library 相对路径文件在列
	out, err := exec.Command("tar", "-tzf", arch).CombinedOutput()
	if err != nil {
		t.Fatalf("归档可读: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "library/huawei/TEST-PKG@V1/TEST-PKG.txt") {
		t.Fatalf("归档应含 library 相对路径文件: %s", out)
	}
}

// TestRestoreScriptExecHasArchive 恢复脚本执行断言（有归档分支）：
// 参数映射逐字核对 + 实际执行生成脚本（隔离 cwd，stop/start 用 no-op）断言 exit 0、
// 第 6 步走「有归档」分支输出、sha 对比用真归档值、MIB 树按归档还原位。
func TestRestoreScriptExecHasArchive(t *testing.T) {
	s, _ := svcTestNew(t)
	// 造 MIB 树使归档在案
	mibs := filepath.Join(filepath.Dir(s.DBPath), "mibs")
	f := filepath.Join(mibs, "library", "huawei", "TEST-PKG@V1", "TEST-PKG.txt")
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("mib-body"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.ArmRestore(b.ID, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("恢复武装: %v", err)
	}
	// plan.Steps 仍须含第六项核对（出参语义不回退）
	sixth := false
	for _, st := range plan.Steps {
		if strings.Contains(st, "第六项") || strings.Contains(st, "MIB") {
			sixth = true
		}
	}
	if !sixth {
		t.Fatalf("RestorePlan.Steps 应含第六项 MIB 核对: %v", plan.Steps)
	}
	script, err := os.ReadFile(plan.RestoreScript)
	if err != nil {
		t.Fatal(err)
	}
	sc := string(script)
	// 参数映射逐字核对（错位修复的直接守卫）
	if got := paramValue(t, sc, "DB_PATH"); got != s.DBPath {
		t.Fatalf("DB_PATH 映射错位: %s", got)
	}
	if got := paramValue(t, sc, "BACKUP_FILE"); got != b.FilePath {
		t.Fatalf("BACKUP_FILE 映射错位: %s", got)
	}
	if got := paramValue(t, sc, "EXPECT_SHA256"); got != plan.SHA256 {
		t.Fatalf("EXPECT_SHA256 映射错位: %s", got)
	}
	arch := b.FilePath + ".mib.tar.gz"
	if got := paramValue(t, sc, "MIB_ARCHIVE"); got != arch {
		t.Fatalf("MIB_ARCHIVE 映射错位: %s", got)
	}
	// sha 对比用真归档值：脚本内 MIB_SHA256 必须等于在盘归档实算值
	_, realSHA, err := fileDigest(arch)
	if err != nil {
		t.Fatal(err)
	}
	if got := paramValue(t, sc, "MIB_SHA256"); got != realSHA {
		t.Fatalf("MIB_SHA256 映射错位（应=在盘归档实算值）: %s", got)
	}
	if got := paramValue(t, sc, "MIB_ROOT"); got != s.MibsRoot {
		t.Fatalf("MIB_ROOT 映射错位: %s", got)
	}
	// 尾行预备份指引必须指向 pre-restore 预备份文件（错位时打的是 mibs 根）
	if !strings.Contains(sc, "预备份（武装时刻全量）仍在: "+plan.PreRestoreFile) {
		t.Fatalf("尾行预备份指引错位: 应含 %s", plan.PreRestoreFile)
	}
	// 实际执行生成脚本（隔离 cwd；stop/start 用 no-op true）
	code, out := execRestoreScript(t, plan.RestoreScript)
	if code != 0 {
		t.Fatalf("恢复脚本应 exit 0（有归档分支）: exit=%d out=%s", code, out)
	}
	for _, want := range []string{
		"MIB 受管库归档复核与还原位",
		"MIB 受管库已还原位: " + s.MibsRoot,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("第 6 步有归档分支输出缺失 %q: out=%s", want, out)
		}
	}
	// MIB 树按归档还原位：library 文件回到 MibsRoot（旧树换到 .pre-restore-swap）
	after, err := os.ReadFile(f)
	if err != nil {
		t.Fatalf("MIB 树应按归档还原位: %v", err)
	}
	if string(after) != "mib-body" {
		t.Fatalf("还原位后文件内容不符: %q", string(after))
	}
}

// TestRestoreScriptExecNoArchive 恢复脚本执行断言（无归档分支）：
// 无 MIB 树备份武装后执行生成脚本：exit 0 不假中止、第 6 步走「无归档」分支输出、
// MIB 树维持现态（第六项核对按现态对账，不产生任何 MIB 目录副作用）。
func TestRestoreScriptExecNoArchive(t *testing.T) {
	s, _ := svcTestNew(t)
	// 不造 MIB 树：includes.mib_lib=false 如实，本份备份无归档
	b, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.ArmRestore(b.ID, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("恢复武装: %v", err)
	}
	script, err := os.ReadFile(plan.RestoreScript)
	if err != nil {
		t.Fatal(err)
	}
	sc := string(script)
	// 参数映射：无归档形态 MIB_ARCHIVE/MIB_SHA256 必须为空（错位形态会把预备份 db 填进 MIB_ARCHIVE）
	if got := paramValue(t, sc, "MIB_ARCHIVE"); got != "" {
		t.Fatalf("无归档形态 MIB_ARCHIVE 应为空串（错位形态=预备份 db 路径）: %s", got)
	}
	if got := paramValue(t, sc, "MIB_SHA256"); got != "" {
		t.Fatalf("无归档形态 MIB_SHA256 应为空串: %s", got)
	}
	if got := paramValue(t, sc, "MIB_ROOT"); got != s.MibsRoot {
		t.Fatalf("MIB_ROOT 映射错位: %s", got)
	}
	// 实际执行生成脚本：exit 0 不假中止（错位形态此处必 exit 67）
	code, out := execRestoreScript(t, plan.RestoreScript)
	if code != 0 {
		t.Fatalf("恢复脚本应 exit 0（无归档分支不假中止）: exit=%d out=%s", code, out)
	}
	for _, want := range []string{
		"备份无 MIB 归档",
		"MIB 树维持现态",
		"第六项核对按现态对账",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("第 6 步无归档分支输出缺失 %q: out=%s", want, out)
		}
	}
	if strings.Contains(out, "sha256 不符") {
		t.Fatalf("无归档分支不得出现假中止 sha256 不符: out=%s", out)
	}
	// MIB 树维持现态：mibs 目录不被创建、不被改写
	if _, err := os.Stat(s.MibsRoot); !os.IsNotExist(err) {
		t.Fatalf("无归档分支不得触碰 MIB 树（维持现态）: err=%v", err)
	}
}

// paramValue 取生成脚本中 KEY='value' 形态参数值（去单引号）。
func paramValue(t *testing.T, script string, key string) string {
	t.Helper()
	for _, ln := range strings.Split(script, "\n") {
		if strings.HasPrefix(ln, key+"='") && strings.HasSuffix(ln, "'") {
			return strings.TrimSuffix(strings.TrimPrefix(ln, key+"='"), "'")
		}
	}
	t.Fatalf("脚本缺参数行 %s", key)
	return ""
}

// execRestoreScript 隔离执行生成脚本（cmd.Dir=独立空目录；stop/start 用 no-op true）。
func execRestoreScript(t *testing.T, scriptPath string) (int, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "exec-cwd")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", scriptPath, "true", "true")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("脚本执行启动失败: %v", err)
	}
	return code, string(out)
}

// Package backupsvc —— 平台备份/恢复服务（B8 最小闭环，task-fix-backups）：
//
//	创建＝SQLite 在线备份口径（VACUUM INTO 出一致性快照单文件，运行中库零触碰）；
//	主密钥文件不打进备份（DESIGN §16 默认值：密钥单独导出分开保管；includes 只记 key 有无）；
//	恢复＝「停服换文件」口径：接口只校验目标备份 sha256、自动打 pre-restore 预备份、
//	生成恢复脚本并把库置为待恢复状态（seed_meta pending_restore）；具体换文件动作与重启
//	由脚本在停服状态下完成——接口不许在运行中直接覆盖当前库文件。
package backupsvc

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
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

// PendingRestoreMetaKey seed_meta 键：待恢复状态武装标记（恢复库回滚后随库消失，不遗留）。
const PendingRestoreMetaKey = "pending_restore"

// includesJSON 本口径下备份只含平台库（密钥文件与平台配置分开保管不打进备份；DESIGN §3.8 分开标注）。
const includesJSON = `{"db":true,"config":false,"master_key":false}`

// includesJSONMib MIB 受管库全树随行归档在案时的 includes（change-017 定版 9；SPEC 10.6 第②级 includes 增 MIB 类）。
const includesJSONMib = `{"db":true,"config":false,"master_key":false,"mib_lib":true}`

// 错误分类（api 层映射状态码）。
var (
	ErrNotFound    = errors.New("备份记录不存在")
	ErrFileMissing = errors.New("备份文件缺失")
	ErrSHAMismatch = errors.New("备份 sha256 校验不符")
)

// Service 备份/恢复服务（main 装配；api 层共用）。
type Service struct {
	DB          *repo.DB
	DBPath      string // 当前平台库文件路径（配置 database.path 原样；脚本按此换文件）
	BackupsRoot string // 备份落盘根目录（缺省 data/backups）
	MibsRoot    string // MIB 受管库根目录（缺省=库文件同目录的 mibs/，即 data/mibs；可装配后覆写；change-017 定版 9）

	// 件7 计划备份/大动作前备份/一键恢复（schedule.go、bootrestore.go）：
	// ScheduleDefaults 库内未存调度设置时的缺省（main 按 server.yaml backup 段装配；New 给内置缺省）；
	// SelfRestart 一键恢复是否允许平台自退出由守护进程拉起（server.yaml backup.self_restart_on_restore）；
	// RequestRestart 自退出钩子（main 装配；nil=不支持自重启，只能人工重启）。
	ScheduleDefaults ScheduleSettings
	SelfRestart      bool
	RequestRestart   func()
	sched            schedHolder
}

// New 装配（backupsRoot 为空时取 data/backups；MibsRoot 按库文件同目录的 mibs/ 推导，标准布局 data/platform.db + data/mibs）。
func New(db *repo.DB, dbPath, backupsRoot string) *Service {
	if backupsRoot == "" {
		backupsRoot = "data/backups"
	}
	return &Service{DB: db, DBPath: dbPath, BackupsRoot: backupsRoot, MibsRoot: filepath.Join(filepath.Dir(dbPath), "mibs"),
		ScheduleDefaults: DefaultScheduleSettings()}
}

// PendingRestore 待恢复状态（GET /api/backups 出参透出；武装后未换文件期间可见）。
type PendingRestore struct {
	BackupID       int64  `json:"backup_id"`
	BackupFile     string `json:"backup_file"`
	SHA256         string `json:"sha256"`
	PreRestoreID   int64  `json:"pre_restore_backup_id"`
	PreRestoreFile string `json:"pre_restore_backup_file"`
	RestoreScript  string `json:"restore_script"`
	RestoreMode    string `json:"restore_mode"`
	ArmedBy        string `json:"armed_by"`
	ArmedAt        int64  `json:"armed_at"`
}

// RestorePlan 恢复武装结果（接口出参：口径声明 + 脚本用法 + 五步说明）。
type RestorePlan struct {
	RestoreMode    string   `json:"restore_mode"`
	BackupID       int64    `json:"backup_id"`
	BackupFile     string   `json:"backup_file"`
	SHA256         string   `json:"sha256"`
	PreRestoreID   int64    `json:"pre_restore_backup_id"`
	PreRestoreFile string   `json:"pre_restore_backup_file"`
	RestoreScript  string   `json:"restore_script"`
	ScriptUsage    string   `json:"script_usage"`
	Steps          []string `json:"steps"`
	Note           string   `json:"note"`
}

// Create 手动/预备份：执行备份并落站内事件一行（R7 低项收尾，事件产生方接线；
// 成功 backup_created/info、失败 backup_failed/error，口径同 deploy 产生方
// repo.InsertPlatformEvent；事件落库失败只记日志，不改备份执行结果）。
// kind 取 model.BackupKindManual / model.BackupKindPreRestore / model.BackupKindScheduled /
// BackupKindPreAction（件7）；主密钥不打进备份。
func (s *Service) Create(kind string, actor repo.AuditActor) (*repo.PlatformBackup, error) {
	return s.createWithReason(kind, "", actor)
}

// createWithReason 带触发原因的备份（件7：pre_action 的「为什么备份」随审计与事件落库，并记入
// seed_meta backup_reason:<id> 供列表展示；原因为空则不记）。
func (s *Service) createWithReason(kind, reason string, actor repo.AuditActor) (*repo.PlatformBackup, error) {
	row, err := s.create(kind, reason, actor)
	if validBackupKind(kind) {
		s.emitBackupEvent(kind, reason, row, err)
	}
	if err == nil && row != nil && reason != "" {
		if merr := s.DB.SetMetaKey(backupReasonMetaKey(row.ID), reason); merr != nil {
			log.Printf("[backup] 备份 #%d 触发原因落库失败: %v", row.ID, merr)
		}
	}
	// manual 有界保留（2026-12-10 裁定）：手动备份成功后按 ManualKeep 清旧份 + 孤儿清扫，
	// 防整库备份无限攒盘。pre_restore 不在此清（ArmRestore 武装窗口内防误删目标，
	// 随计划备份路径清理，pending 保护生效）。
	if err == nil && row != nil && kind == model.BackupKindManual {
		if removed, perr := s.Prune(model.BackupKindManual, ManualKeep, actor); perr != nil {
			log.Printf("[backup] manual 保留清理部分失败（已删 %v）: %v", removed, perr)
		}
		if removed, serr := s.SweepOrphans(actor); serr != nil {
			log.Printf("[backup] 孤儿备份文件清扫部分失败（已删 %v）: %v", removed, serr)
		}
	}
	return row, err
}

// validBackupKind 本服务可产出的备份类型（件7 增 scheduled/pre_action）。
func validBackupKind(kind string) bool {
	switch kind {
	case model.BackupKindManual, model.BackupKindPreRestore, model.BackupKindScheduled, BackupKindPreAction:
		return true
	}
	return false
}

// emitBackupEvent 备份执行结果落 platform_events 一行（source=backup、
// ref_type=platform_backup、ref_id=备份行号；失败无行号可引则 ref_id 缺省）。
func (s *Service) emitBackupEvent(kind, reason string, row *repo.PlatformBackup, runErr error) {
	ev := repo.PlatformEvent{Source: "backup", RefType: "platform_backup"}
	if runErr != nil {
		ev.Kind = "backup_failed"
		ev.Severity = "error"
		ev.Title = fmt.Sprintf("平台备份失败（kind=%s）", kind)
		ev.Detail = runErr.Error()
		if reason != "" {
			ev.Detail = "触发原因：" + reason + "；" + ev.Detail
		}
	} else {
		ev.Kind = "backup_created"
		ev.Severity = "info"
		ev.Title = fmt.Sprintf("平台备份成功：backup #%d（kind=%s）", row.ID, kind)
		ev.Detail = fmt.Sprintf("文件 %s；大小 %d 字节；sha256 %s；状态 %s",
			filepath.Base(row.FilePath), row.SizeBytes, row.SHA256, row.Status)
		if reason != "" {
			ev.Detail = "触发原因：" + reason + "；" + ev.Detail
		}
		id := row.ID
		ev.RefID = &id
	}
	if _, err := s.DB.InsertPlatformEvent(ev); err != nil {
		log.Printf("[backup] 备份事件 %s 落库失败: %v", ev.Kind, err)
	}
}

// create 备份执行本体：VACUUM INTO 快照 → sha256/大小实算 → 落行（落行即 verified）。
func (s *Service) create(kind, reason string, actor repo.AuditActor) (*repo.PlatformBackup, error) {
	if !validBackupKind(kind) {
		return nil, fmt.Errorf("kind 非法: %s", kind)
	}
	if err := os.MkdirAll(s.BackupsRoot, 0o755); err != nil {
		return nil, fmt.Errorf("创建备份目录: %w", err)
	}
	out, err := s.uniqueTarget(kind)
	if err != nil {
		return nil, err
	}
	// VACUUM INTO：目标文件必须不存在（SQLite 语义）；出参天然 rollback journal 单文件，
	// 换文件口径下无 WAL 伴生依赖。运行中库照常可写（快照一致性由 SQLite 保证）。
	if _, err := s.DB.Exec(`VACUUM INTO ?`, out); err != nil {
		_ = os.Remove(out) // 半成品不留盘
		return nil, fmt.Errorf("在线备份失败: %w", err)
	}
	abs, err := filepath.Abs(out)
	if err != nil {
		abs = out
	}
	size, sum, err := fileDigest(abs)
	if err != nil {
		return nil, err
	}
	// MIB 受管库全树随行归档（change-017 定版 9；SPEC 10.6 第②级 includes 增 MIB 类）：
	// data/mibs 三区树（library/quarantine/staging）tar.gz 归档（相对路径打包）带文件计数，
	// sha256 落行前实算；无 MIB 树（目录缺失或零文件）时 includes.mib_lib=false 如实登记不虚报。
	includes := includesJSON
	if n, aerr := archiveMibTree(s.MibsRoot, out+".mib.tar.gz"); aerr != nil {
		_ = os.Remove(out) // 半成品不留盘
		_ = os.Remove(out + ".mib.tar.gz")
		return nil, fmt.Errorf("MIB 受管库归档失败: %w", aerr)
	} else if n > 0 {
		includes = includesJSONMib
	} else {
		_ = os.Remove(out + ".mib.tar.gz") // 零文件树不留空归档
	}
	now := time.Now().UTC().UnixMilli()
	var actorID *int64
	if actor.ID != nil {
		v := *actor.ID
		actorID = &v
	}
	id, err := s.DB.CreateBackupRow(kind, abs, size, sum, includes, model.BackupStatusVerified, actorID, now)
	if err != nil {
		return nil, err
	}
	row, err := s.DB.GetBackupRow(id)
	if err != nil || row == nil {
		return nil, fmt.Errorf("备份行回读失败: %w", err)
	}
	mibIncluded := includes == includesJSONMib
	detail, _ := json.Marshal(map[string]any{
		"backup_id": id, "kind": kind, "file": filepath.Base(abs),
		"size_bytes": size, "sha256": sum, "key_included": false,
		"mib_lib": mibIncluded, "mib_archive": filepath.Base(abs) + ".mib.tar.gz",
		"reason": reason,
	})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actorID, ActorName: actor.Name, Action: model.AuditActionBackupCreate,
		TargetType: model.AuditTargetPlatform, TargetID: fmt.Sprintf("backup:%d", id),
		Detail: detail,
	})
	return row, nil
}

// List 备份列表 + 待恢复状态（有则透出）。
func (s *Service) List() ([]repo.PlatformBackup, *PendingRestore, error) {
	rows, err := s.DB.ListBackupRows()
	if err != nil {
		return nil, nil, err
	}
	pending, err := s.PendingRestore()
	if err != nil {
		return nil, nil, err
	}
	return rows, pending, nil
}

// PendingRestore 读待恢复状态（未武装返回 nil）。
func (s *Service) PendingRestore() (*PendingRestore, error) {
	v, has, err := s.DB.GetMeta(PendingRestoreMetaKey)
	if err != nil || !has {
		return nil, err
	}
	var p PendingRestore
	if err := json.Unmarshal([]byte(v), &p); err != nil {
		return nil, fmt.Errorf("待恢复标记解析失败: %w", err)
	}
	return &p, nil
}

// ArmRestore 恢复武装（只校验与登记，不碰运行中库文件）：
// ① 目标行存在 ② 备份文件在盘且 sha256 实算相符 ③ 自动 pre-restore 预备份
// ④ 生成恢复脚本 ⑤ 目标行置 restored + seed_meta 置待恢复状态 + 审计。
func (s *Service) ArmRestore(id int64, actor repo.AuditActor) (*RestorePlan, error) {
	row, err := s.DB.GetBackupRow(id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}
	_, sum, err := fileDigest(row.FilePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s", ErrFileMissing, row.FilePath)
	}
	if err != nil {
		return nil, err
	}
	if sum != row.SHA256 {
		return nil, fmt.Errorf("%w: 备份账 %s vs 文件实算 %s", ErrSHAMismatch, row.SHA256, sum)
	}
	// ③ 恢复前自动给当前库再打一份 pre-restore 备份（含武装时刻全部数据；换文件失败时的回退点）
	pre, err := s.Create(model.BackupKindPreRestore, actor)
	if err != nil {
		return nil, fmt.Errorf("pre-restore 预备份失败（恢复中止，未做任何状态变更）: %w", err)
	}
	// ④ 恢复脚本（停服换文件；stop/start 命令由执行方按部署形态传入）
	// MIB 归档随行（change-017 定版 9）：有归档则脚本第 6 步复核 sha256 并还原位；
	// 无归档（includes.mib_lib=false）则脚本明示「MIB 树维持现态」，第六项核对按现态对账。
	mibArchive := row.FilePath + ".mib.tar.gz"
	mibSHA := ""
	if _, err := os.Stat(mibArchive); err == nil {
		_, mibSHA, err = fileDigest(mibArchive)
		if err != nil {
			return nil, fmt.Errorf("MIB 归档 sha256 实算失败: %w", err)
		}
	} else {
		mibArchive = ""
	}
	scriptPath := filepath.Join(s.BackupsRoot, fmt.Sprintf("restore-%d.sh", row.ID))
	script := buildRestoreScript(row.FilePath, sum, pre.FilePath, s.DBPath, mibArchive, mibSHA, s.MibsRoot)
	if err := os.WriteFile(scriptPath, []byte(script), 0o750); err != nil {
		return nil, fmt.Errorf("恢复脚本生成失败: %w", err)
	}
	plan := &RestorePlan{
		RestoreMode:    "stop_service_swap_file",
		BackupID:       row.ID,
		BackupFile:     row.FilePath,
		SHA256:         sum,
		PreRestoreID:   pre.ID,
		PreRestoreFile: pre.FilePath,
		RestoreScript:  scriptPath,
		ScriptUsage:    fmt.Sprintf("sh %s '<stop 平台命令>' '<start 平台命令>'", scriptPath),
		Steps: []string{
			"停服（脚本第 1 步，命令由执行方传入）",
			"脚本实算备份 sha256 并与账面复核",
			"当前库二重保险副本（.pre-restore-swap，含 WAL 伴生文件）",
			"换文件：备份文件落位 " + s.DBPath + "，删除 -wal/-shm 伴生",
			"重启平台后自验（管理员可登录 + /api/health 数据在）",
			// 恢复核对第六项（change-017 定版 9；SPEC 10.6 增补）：MIB 项不过不许报恢复成功
			"MIB 项（第六项核对）：MIB 包条数对账＋任选一包 OID 树可由受管库文件重建；有 MIB 归档时脚本第 6 步复核 sha256 并还原位，无归档时 MIB 树维持现态并按现态对账",
		},
		Note: "停服换文件口径：接口不在运行中覆盖当前库文件；换文件与重启由脚本在停服状态完成。" +
			"主密钥文件不打进备份，须用另行保管的密钥文件配套恢复。",
	}
	// ⑤ 目标行置 restored（换文件后随库回滚，恢复库内该行仍是备份时的 verified）；
	// 待恢复状态入 seed_meta（GET /api/backups 透出）；审计随行。
	if err := s.DB.SetBackupRowStatus(row.ID, model.BackupStatusRestored); err != nil {
		return nil, err
	}
	var actorID *int64
	if actor.ID != nil {
		v := *actor.ID
		actorID = &v
	}
	pending := PendingRestore{
		BackupID: row.ID, BackupFile: row.FilePath, SHA256: sum,
		PreRestoreID: pre.ID, PreRestoreFile: pre.FilePath,
		RestoreScript: scriptPath, RestoreMode: plan.RestoreMode,
		ArmedBy: actor.Name, ArmedAt: time.Now().UTC().UnixMilli(),
	}
	b, err := json.Marshal(pending)
	if err != nil {
		return nil, err
	}
	if err := s.DB.SetMetaKey(PendingRestoreMetaKey, string(b)); err != nil {
		return nil, err
	}
	detail, _ := json.Marshal(map[string]any{
		"backup_id": row.ID, "backup_file": filepath.Base(row.FilePath), "sha256": sum,
		"pre_restore_backup_id": pre.ID, "restore_script": filepath.Base(scriptPath),
		"restore_mode": plan.RestoreMode,
	})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actorID, ActorName: actor.Name, Action: model.AuditActionBackupRestore,
		TargetType: model.AuditTargetPlatform, TargetID: fmt.Sprintf("backup:%d", row.ID),
		Detail: detail,
	})
	return plan, nil
}

// uniqueTarget 落盘文件名：platform-<UTC 时间戳>.db / pre-restore-<UTC 时间戳>.db；
// 同秒碰撞追加毫秒（VACUUM INTO 目标必须不存在，禁覆盖语义）。
func (s *Service) uniqueTarget(kind string) (string, error) {
	base := time.Now().UTC().Format("20060102-150405")
	prefix := "platform"
	switch kind {
	case model.BackupKindPreRestore:
		prefix = "pre-restore"
	case model.BackupKindScheduled:
		prefix = "scheduled"
	case BackupKindPreAction:
		prefix = "pre-action"
	}
	out := filepath.Join(s.BackupsRoot, fmt.Sprintf("%s-%s.db", prefix, base))
	if _, err := os.Stat(out); err == nil {
		out = filepath.Join(s.BackupsRoot, fmt.Sprintf("%s-%s.%03d.db", prefix, base, time.Now().UTC().UnixMilli()%1000))
	}
	// 件7：计划/大动作前备份可能同毫秒连发，追加序号再避让（仍是「只找新名、绝不覆盖」）
	ms := time.Now().UTC().UnixMilli() % 1000
	for i := 1; i < 1000; i++ {
		if _, err := os.Stat(out); err != nil {
			break
		}
		out = filepath.Join(s.BackupsRoot, fmt.Sprintf("%s-%s.%03d-%d.db", prefix, base, ms, i))
	}
	if _, err := os.Stat(out); err == nil {
		return "", fmt.Errorf("备份目标文件已存在（拒绝覆盖）: %s", out)
	}
	return out, nil
}

// fileDigest 文件 sha256（流式）+ 大小；文件缺失以 os.ErrNotExist 包出（调用方分类）。
func fileDigest(path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, "", fmt.Errorf("%w: %s", os.ErrNotExist, path)
		}
		return 0, "", fmt.Errorf("备份文件打开失败: %w", err)
	}
	defer f.Close()
	h := sha256.New()
	var n int64
	buf := make([]byte, 64*1024)
	for {
		c, err := f.Read(buf)
		n += int64(c)
		if c > 0 {
			h.Write(buf[:c])
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, "", fmt.Errorf("备份文件读取失败: %w", err)
		}
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

// buildRestoreScript 恢复脚本（POSIX sh；stop/start 命令由执行方按部署形态以参数传入）。
// 口径：停服 → sha256 复核 → 当前库二重保险副本 → 换文件 → 重启。
// 第 6 步 tar 解包带 --no-same-owner（ 定性）：MIB 受管库是平台数据文件、
// 属主无需保真；不带此旗标时非 root 执行者解包必因 chown 失败整单红（沙箱实证）。
func buildRestoreScript(backupFile, expectSHA, preRestoreFile, dbPath, mibArchive, mibSHA, mibRoot string) string {
	return fmt.Sprintf(`#!/bin/sh
# 平台库恢复脚本（task-fix-backups；由 POST /api/backups/:id/restore 生成）
# 口径＝停服换文件：先停平台服务再换文件，禁在服务运行中覆盖库文件。
# 用法: sh %s '<stop 平台命令>' '<start 平台命令>'
#   例: sh %s 'systemctl stop mibui-platform' 'systemctl start mibui-platform'
# 安全网: 换文件前当前库留二重保险副本；武装时刻一致性预备份=%s
set -eu

DB_PATH='%s'
BACKUP_FILE='%s'
EXPECT_SHA256='%s'
MIB_ARCHIVE='%s'
MIB_SHA256='%s'
MIB_ROOT='%s'

[ $# -eq 2 ] || { echo "用法: $0 '<stop 平台命令>' '<start 平台命令>'" >&2; exit 64; }

echo "[1/5] 停服: $1"
sh -c "$1"

echo "[2/5] 备份文件 sha256 复核（账面 $EXPECT_SHA256）"
ACTUAL="$(sha256sum "$BACKUP_FILE" | cut -d' ' -f1)"
if [ "$ACTUAL" != "$EXPECT_SHA256" ]; then
  echo "sha256 不符: 实算 $ACTUAL —— 中止恢复并重启服务" >&2
  sh -c "$2"
  exit 65
fi

echo "[3/5] 当前库二重保险副本: $DB_PATH.pre-restore-swap"
cp -f "$DB_PATH" "$DB_PATH.pre-restore-swap"
[ -f "$DB_PATH-wal" ] && cp -f "$DB_PATH-wal" "$DB_PATH-wal.pre-restore-swap" || true
[ -f "$DB_PATH-shm" ] && cp -f "$DB_PATH-shm" "$DB_PATH-shm.pre-restore-swap" || true

echo "[4/5] 换文件: $BACKUP_FILE -> $DB_PATH（删 WAL 伴生）"
cp -f "$BACKUP_FILE" "$DB_PATH"
rm -f "$DB_PATH-wal" "$DB_PATH-shm"

echo "[5/5] 重启: $2"
sh -c "$2"

# 第 6 步（change-017 定版 9；恢复核对第六项 MIB 项）
if [ -n "$MIB_ARCHIVE" ] && [ -f "$MIB_ARCHIVE" ]; then
  echo "[6/6] MIB 受管库归档复核与还原位（sha256 账面 $MIB_SHA256）"
  MIB_ACTUAL="$(sha256sum "$MIB_ARCHIVE" | cut -d' ' -f1)"
  if [ "$MIB_ACTUAL" != "$MIB_SHA256" ]; then
    echo "MIB 归档 sha256 不符: 实算 $MIB_ACTUAL —— 中止（MIB 项核对不过不许报恢复成功）" >&2
    exit 67
  fi
  rm -rf "$MIB_ROOT.pre-restore-swap"
  [ -d "$MIB_ROOT" ] && mv "$MIB_ROOT" "$MIB_ROOT.pre-restore-swap"
  mkdir -p "$MIB_ROOT"
  tar --no-same-owner -xzf "$MIB_ARCHIVE" -C "$MIB_ROOT"
  echo "MIB 受管库已还原位: $MIB_ROOT（恢复核对第六项：MIB 包条数对账＋任选一包 OID 树可由受管库文件重建）"
else
  echo "[6/6] 备份无 MIB 归档（includes.mib_lib=false）——MIB 树维持现态；第六项核对按现态对账"
fi

echo "恢复完成。自验: 管理员登录 + GET /api/health；待恢复标记已随库回滚消失。"
echo "预备份（武装时刻全量）仍在: %s"
`, backupFile, backupFile, preRestoreFile, dbPath, backupFile, expectSHA, mibArchive, mibSHA, mibRoot, preRestoreFile)
}

// archiveMibTree MIB 受管库全树 tar.gz 归档（相对 MibsRoot 的相对路径打包；返回归档文件数）。
// 目录缺失或零文件 → (0, nil) 且不留半成品（includes.mib_lib=false 如实登记，不虚报）。
func archiveMibTree(root, outPath string) (int, error) {
	if _, err := os.Stat(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return 0, err
	}
	gw := gzip.NewWriter(f)
	tw := tar.NewWriter(gw)
	count := 0
	werr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = strings.TrimPrefix(filepath.ToSlash(path), filepath.ToSlash(root)+"/")
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		src, err := os.Open(path)
		if err != nil {
			return err
		}
		_, cerr := io.Copy(tw, src)
		src.Close()
		if cerr != nil {
			return cerr
		}
		count++
		return nil
	})
	tw.Close()
	gw.Close()
	f.Close()
	if werr != nil {
		_ = os.Remove(outPath)
		return 0, werr
	}
	if count == 0 {
		_ = os.Remove(outPath)
		return 0, nil
	}
	return count, nil
}

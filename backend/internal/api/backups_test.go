// backups_test.go —— 平台备份/恢复 API 单测（task-fix-backups）。
// 覆盖：创建落盘+落行（key_included=false）/ 列表 viewer 可读 / 恢复武装仅 admin（operator 403）/
// 恢复武装出 pre-restore 备份与脚本 / sha256 篡改 422 拒绝零状态变更 / 文件缺失 409 / 未知 id 404。
// 直接驱动 handler（不经路由中间件——认证闸语义归中间件层）；零真实网络。
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/backupsvc"
)

func backupAPITestServer(t *testing.T) (*Server, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "platform.db")
	db, err := repo.Open(dbPath)
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db, Backups: backupsvc.New(db, dbPath, filepath.Join(dir, "backups"))}
	return s, dir
}

func callBackupAPI(t *testing.T, s *Server, h func(*gin.Context), role, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	// 直驱 handler 无路由器：/api/backups/<id>/restore 形态手工注入 :id 路由参数
	if idx := strings.LastIndex(target, "/restore"); idx >= 0 {
		seg := target[:idx]
		if k := strings.LastIndex(seg, "/"); k >= 0 && seg[k+1:] != ":id" {
			c.Params = gin.Params{{Key: "id", Value: seg[k+1:]}}
		}
	}
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	h(c)
	return w
}

func createDrillBackup(t *testing.T, s *Server) map[string]any {
	t.Helper()
	w := callBackupAPI(t, s, s.handleCreateBackup, model.RoleAdmin, http.MethodPost, "/api/backups", "")
	if w.Code != http.StatusOK {
		t.Fatalf("创建备份: HTTP %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data map[string]any `json:"data"`
		Note string         `json:"note"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("创建出参解析: %v", err)
	}
	if !strings.Contains(resp.Note, "key_included=false") {
		t.Fatalf("创建出参须注明 key_included=false，实得 note=%q", resp.Note)
	}
	return resp.Data
}

func TestBackupCreateListFlow(t *testing.T) {
	s, _ := backupAPITestServer(t)

	row := createDrillBackup(t, s)
	if row["kind"] != model.BackupKindManual || row["status"] != model.BackupStatusVerified {
		t.Fatalf("kind/status=manual/verified 预期，实得 %v/%v", row["kind"], row["status"])
	}
	if row["key_included"] != false {
		t.Fatalf("key_included 须为 false（主密钥不打进备份），实得 %v", row["key_included"])
	}
	// 文件真实在盘且 sha256 与账面一致
	fp, _ := row["file_path"].(string)
	b, err := os.Stat(fp)
	if err != nil {
		t.Fatalf("备份文件应在盘: %v", err)
	}
	if b.Size() != int64(row["size_bytes"].(float64)) {
		t.Fatalf("大小账实不符: %v vs %v", b.Size(), row["size_bytes"])
	}
	sum, err := fileSHA256ForTest(fp)
	if err != nil {
		t.Fatalf("sha256 实算: %v", err)
	}
	if sum != row["sha256"].(string) {
		t.Fatalf("sha256 账实不符")
	}
	if short, _ := row["sha256_short"].(string); len(short) != 8 {
		t.Fatalf("sha256_short 应为前 8 位，实得 %q", short)
	}

	// 列表：viewer 亦可读；行内含创建信息
	w := callBackupAPI(t, s, s.handleListBackups, model.RoleViewer, http.MethodGet, "/api/backups", "")
	if w.Code != http.StatusOK {
		t.Fatalf("列表: HTTP %d %s", w.Code, w.Body.String())
	}
	var list struct {
		Data          []map[string]any `json:"data"`
		Pending       any              `json:"pending_restore"`
		RestorePolicy map[string]any   `json:"restore_policy"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("列表出参解析: %v", err)
	}
	if len(list.Data) != 1 || list.Data[0]["id"] != row["id"] {
		t.Fatalf("列表应含刚建备份 1 行，实得 %d 行", len(list.Data))
	}
	if list.Pending != nil {
		t.Fatalf("未武装时 pending_restore 须为 null")
	}
	if list.RestorePolicy["mode"] != "stop_service_swap_file" {
		t.Fatalf("列表须透出停服换文件口径，实得 %v", list.RestorePolicy["mode"])
	}
}

func TestBackupRestoreArmHappyPath(t *testing.T) {
	s, _ := backupAPITestServer(t)
	row := createDrillBackup(t, s)
	bid := int64(row["id"].(float64))

	w := callBackupAPI(t, s, s.handleRestoreBackup, model.RoleAdmin, http.MethodPost, "/api/backups/1/restore", "")
	if w.Code != http.StatusOK {
		t.Fatalf("恢复武装: HTTP %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			RestoreMode    string   `json:"restore_mode"`
			BackupID       int64    `json:"backup_id"`
			SHA256         string   `json:"sha256"`
			PreRestoreID   int64    `json:"pre_restore_backup_id"`
			PreRestoreFile string   `json:"pre_restore_backup_file"`
			RestoreScript  string   `json:"restore_script"`
			ScriptUsage    string   `json:"script_usage"`
			Steps          []string `json:"steps"`
			Note           string   `json:"note"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("武装出参解析: %v", err)
	}
	p := resp.Data
	if p.RestoreMode != "stop_service_swap_file" || p.BackupID != bid || len(p.Steps) == 0 {
		t.Fatalf("武装出参缺口径要素: %+v", p)
	}
	if !strings.Contains(p.Note, "停服换文件") {
		t.Fatalf("出参须写明停服换文件口径: %q", p.Note)
	}
	if p.PreRestoreID == bid {
		t.Fatalf("pre-restore 预备份应为独立新行")
	}
	// 脚本在盘、含换文件要素
	b, err := os.Stat(p.RestoreScript)
	if err != nil {
		t.Fatalf("恢复脚本应在盘: %v", err)
	}
	if b.Mode().Perm()&0o200 == 0 {
		t.Fatalf("恢复脚本应可执行（0700/0750 系），实得 %v", b.Mode().Perm())
	}
	content, err := os.ReadFile(p.RestoreScript)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"sha256sum", "DB_PATH=", "EXPECT_SHA256='" + p.SHA256 + "'", filepath.Base(p.PreRestoreFile)} {
		if !strings.Contains(string(content), want) {
			t.Fatalf("恢复脚本缺要素 %q", want)
		}
	}
	// 库内：目标行 restored、pre-restore 行 verified、待恢复标记在
	rows, err := s.DB.ListBackupRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("应有 2 行（目标+pre-restore），实得 %d", len(rows))
	}
	byID := map[int64]repo.PlatformBackup{}
	for _, r := range rows {
		byID[r.ID] = r
	}
	if byID[bid].Status != model.BackupStatusRestored {
		t.Fatalf("目标行应置 restored，实得 %s", byID[bid].Status)
	}
	if byID[p.PreRestoreID].Kind != model.BackupKindPreRestore || byID[p.PreRestoreID].Status != model.BackupStatusVerified {
		t.Fatalf("pre-restore 行 kind/status 不符: %+v", byID[p.PreRestoreID])
	}
	pending, err := s.Backups.PendingRestore()
	if err != nil || pending == nil || pending.BackupID != bid {
		t.Fatalf("待恢复标记应已武装: %v %+v", err, pending)
	}
	// 列表透出 pending_restore
	w = callBackupAPI(t, s, s.handleListBackups, model.RoleViewer, http.MethodGet, "/api/backups", "")
	var list struct {
		Pending *backupsvc.PendingRestore `json:"pending_restore"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if list.Pending == nil || list.Pending.BackupID != bid {
		t.Fatalf("列表应透出待恢复状态: %+v", list.Pending)
	}
}

func TestBackupRestoreSHAMismatchRejected(t *testing.T) {
	s, _ := backupAPITestServer(t)
	row := createDrillBackup(t, s)
	fp, _ := row["file_path"].(string)

	// 篡改备份文件（追加一字节 → sha256 必不符）
	f, err := os.OpenFile(fp, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("X"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	w := callBackupAPI(t, s, s.handleRestoreBackup, model.RoleAdmin, http.MethodPost, "/api/backups/1/restore", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("sha256 不符应 422，实得 HTTP %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "sha256_mismatch") {
		t.Fatalf("错误码应 sha256_mismatch: %s", w.Body.String())
	}
	// 零状态变更：无 pre-restore 行、无待恢复标记、目标行仍 verified
	rows, _ := s.DB.ListBackupRows()
	if len(rows) != 1 {
		t.Fatalf("拒绝后不得新增备份行，实得 %d", len(rows))
	}
	if rows[0].Status != model.BackupStatusVerified {
		t.Fatalf("拒绝后目标行不得置 restored，实得 %s", rows[0].Status)
	}
	if pending, _ := s.Backups.PendingRestore(); pending != nil {
		t.Fatalf("拒绝后不得武装待恢复状态")
	}
}

func TestBackupRestoreFileMissingAndUnknownID(t *testing.T) {
	s, _ := backupAPITestServer(t)
	row := createDrillBackup(t, s)
	fp, _ := row["file_path"].(string)
	if err := os.Remove(fp); err != nil {
		t.Fatal(err)
	}
	w := callBackupAPI(t, s, s.handleRestoreBackup, model.RoleAdmin, http.MethodPost, "/api/backups/1/restore", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("文件缺失应 409，实得 HTTP %d", w.Code)
	}

	w = callBackupAPI(t, s, s.handleRestoreBackup, model.RoleAdmin, http.MethodPost, "/api/backups/999/restore", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("未知 id 应 404，实得 HTTP %d", w.Code)
	}
}

func TestBackupRoles(t *testing.T) {
	s, _ := backupAPITestServer(t)
	// 恢复仅 admin：operator 403（viewer 亦 403，双重收口）
	for _, role := range []string{model.RoleOperator, model.RoleViewer} {
		w := callBackupAPI(t, s, s.handleRestoreBackup, role, http.MethodPost, "/api/backups/1/restore", "")
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s 恢复应 403，实得 HTTP %d", role, w.Code)
		}
	}
	// 创建 operator 可用
	w := callBackupAPI(t, s, s.handleCreateBackup, model.RoleOperator, http.MethodPost, "/api/backups", "")
	if w.Code != http.StatusOK {
		t.Fatalf("operator 创建应 200，实得 HTTP %d %s", w.Code, w.Body.String())
	}
}

func fileSHA256ForTest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

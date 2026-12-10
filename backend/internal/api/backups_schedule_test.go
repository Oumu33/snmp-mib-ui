// backups_schedule_test.go —— 件7 API 单测：调度设置读写（viewer 可读 / 仅 admin 可改 / 越界 400）、
// 一键恢复（仅 admin、出开机换库标记）、撤销恢复、列表透出大动作前备份原因、大动作前备份闸（成功放行 /
// 失败 503 拦截 / 未装配放行）。直驱 handler，零真实网络。
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/backupsvc"
)

func TestBackupScheduleGetPut(t *testing.T) {
	s, _ := backupAPITestServer(t)
	w := callBackupAPI(t, s, s.handleGetBackupSchedule, model.RoleViewer, http.MethodGet, "/api/backup-schedule", "")
	if w.Code != http.StatusOK {
		t.Fatalf("viewer 读调度应 200: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Data backupsvc.ScheduleStatus `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Data.Settings.IntervalHours != 24 || got.Data.Source != "config_default" || !got.Data.RootWritable || got.Data.BackupsRoot == "" {
		t.Fatalf("缺省调度/目录实测不符: %+v", got.Data)
	}
	if got.Data.NextRunAt != nil {
		t.Fatal("调度器未运行时下次计划时刻应为 null")
	}

	w = callBackupAPI(t, s, s.handlePutBackupSchedule, model.RoleOperator, http.MethodPut, "/api/backup-schedule", `{"interval_hours":12}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("operator 改调度应 403，实得 %d", w.Code)
	}
	w = callBackupAPI(t, s, s.handlePutBackupSchedule, model.RoleAdmin, http.MethodPut, "/api/backup-schedule", `{"interval_hours":12,"keep_scheduled":3,"enabled":false}`)
	if w.Code != http.StatusOK {
		t.Fatalf("admin 改调度应 200: %d %s", w.Code, w.Body.String())
	}
	v, err := s.Backups.GetSchedule()
	if err != nil || v.Source != "db" || v.Settings.IntervalHours != 12 || v.Settings.KeepScheduled != 3 || v.Settings.Enabled || !v.Settings.PreActionEnabled {
		t.Fatalf("部分更新应合并落库: %+v %v", v, err)
	}
	w = callBackupAPI(t, s, s.handlePutBackupSchedule, model.RoleAdmin, http.MethodPut, "/api/backup-schedule", `{"interval_hours":0}`)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "bad_schedule") {
		t.Fatalf("越界应 400 bad_schedule: %d %s", w.Code, w.Body.String())
	}
}

func TestRestoreOnBootAndDisarmAPI(t *testing.T) {
	s, _ := backupAPITestServer(t)
	row := createDrillBackup(t, s)
	_ = row
	w := callBackupAPI(t, s, s.handleRestoreOnBoot, model.RoleOperator, http.MethodPost, "/api/backups/1/restore-on-boot", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("operator 一键恢复应 403，实得 %d", w.Code)
	}
	w = callBackupAPI(t, s, s.handleRestoreOnBoot, model.RoleAdmin, http.MethodPost, "/api/backups/1/restore-on-boot", "")
	if w.Code != http.StatusOK {
		t.Fatalf("一键恢复应 200: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data backupsvc.OneClickRestorePlan `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Data.OneClickMode != backupsvc.RestoreModeOnBoot || resp.Data.RestartScheduled {
		t.Fatalf("一键恢复出参不符: %+v", resp.Data)
	}
	if _, err := os.Stat(resp.Data.BootMarker); err != nil {
		t.Fatalf("开机换库标记应在盘: %v", err)
	}
	w = callBackupAPI(t, s, s.handleRestoreOnBoot, model.RoleAdmin, http.MethodPost, "/api/backups/999/restore-on-boot", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("未知 id 应 404，实得 %d", w.Code)
	}
	w = callBackupAPI(t, s, s.handleDisarmRestore, model.RoleAdmin, http.MethodDelete, "/api/backup-restore/pending", "")
	if w.Code != http.StatusOK {
		t.Fatalf("撤销应 200: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(resp.Data.BootMarker); !os.IsNotExist(err) {
		t.Fatal("撤销后标记应删除")
	}
	w = callBackupAPI(t, s, s.handleDisarmRestore, model.RoleAdmin, http.MethodDelete, "/api/backup-restore/pending", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("无武装时撤销应 404，实得 %d", w.Code)
	}
}

func TestPreActionBackupGate(t *testing.T) {
	s, _ := backupAPITestServer(t)
	actor := repo.AuditActor{Name: "tester"}

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	if !s.preActionBackupGate(c, "部署建单（install）", actor) {
		t.Fatalf("备份成功应放行: %s", w.Body.String())
	}
	if v, ok := c.Get("pre_action_backup_id"); !ok || v.(int64) <= 0 {
		t.Fatal("放行后上下文应带大动作前备份 id")
	}
	lw := callBackupAPI(t, s, s.handleListBackups, model.RoleViewer, http.MethodGet, "/api/backups", "")
	if !strings.Contains(lw.Body.String(), `"kind":"pre_action"`) || !strings.Contains(lw.Body.String(), "部署建单（install）") {
		t.Fatalf("列表应透出 pre_action 行与触发原因: %s", lw.Body.String())
	}

	// 备份目录不可用 → 503 拦截
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.Backups.BackupsRoot = blocker
	w2 := httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w2)
	if s.preActionBackupGate(c2, "整单回滚 订单#3", actor) {
		t.Fatal("备份失败应拦截")
	}
	if w2.Code != http.StatusServiceUnavailable || !strings.Contains(w2.Body.String(), "pre_action_backup_failed") {
		t.Fatalf("拦截应 503 pre_action_backup_failed: %d %s", w2.Code, w2.Body.String())
	}

	// 未装配备份服务 → 放行（不阻断既有链路与单测）
	s2 := &Server{DB: s.DB}
	w3 := httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(w3)
	if !s2.preActionBackupGate(c3, "卸载下线", actor) {
		t.Fatal("未装配备份服务时应放行")
	}
}

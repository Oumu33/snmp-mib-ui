// audit_test.go —— 审计双口径对齐单测（R7 低项收尾）：
// GET /api/audit 与 GET /api/audit-log 同一 handler 同一响应——路由双登记在位、
// 同参请求返回体一致（generated_at 时刻字段除外）、原 audit-log 角色闸不变。
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func auditTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db}
}

func seedAuditRows(t *testing.T, s *Server) {
	t.Helper()
	rows := []repo.AuditEntry{
		{ActorName: "alice", Action: "host_create", TargetType: "host", TargetID: "1"},
		{ActorName: "bob", Action: "device_update", TargetType: "device", TargetID: "2"},
		{ActorName: "alice", Action: "backup_create", TargetType: "platform", TargetID: "backup:1"},
	}
	for _, r := range rows {
		if err := s.DB.AppendAudit(r); err != nil {
			t.Fatalf("审计夹具: %v", err)
		}
	}
}

func driveListAudit(t *testing.T, s *Server, role, rawURL string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, rawURL, nil)
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	s.handleListAudit(c)
	return w
}

// TestAuditAliasRoutesRegistered 双口径路由双登记：/api/audit 不再落 NoRoute 501 兜底。
func TestAuditAliasRoutesRegistered(t *testing.T) {
	s := auditTestServer(t)
	eng := NewRouter(s)
	got := map[string]bool{}
	for _, rt := range eng.Routes() {
		got[rt.Method+" "+rt.Path] = true
	}
	for _, want := range []string{"GET /api/audit", "GET /api/audit-log", "GET /api/audit-log/export"} {
		if !got[want] {
			t.Fatalf("路由缺失: %s（双口径未对齐）", want)
		}
	}
}

// TestAuditAliasSameBody 同参请求两口径返回体一致（generated_at 为生成时刻、逐请求不同，剔除后比对）。
func TestAuditAliasSameBody(t *testing.T) {
	s := auditTestServer(t)
	seedAuditRows(t, s)

	const q = "?actor=alice&page=1&page_size=10"
	wLog := driveListAudit(t, s, model.RoleAdmin, "/api/audit-log"+q)
	wAlias := driveListAudit(t, s, model.RoleAdmin, "/api/audit"+q)
	if wLog.Code != http.StatusOK || wAlias.Code != http.StatusOK {
		t.Fatalf("两口径应同 200，实得 audit-log=%d audit=%d", wLog.Code, wAlias.Code)
	}
	var a, b map[string]any
	if err := json.Unmarshal(wLog.Body.Bytes(), &a); err != nil {
		t.Fatalf("audit-log 出参非 JSON: %v", err)
	}
	if err := json.Unmarshal(wAlias.Body.Bytes(), &b); err != nil {
		t.Fatalf("audit 出参非 JSON: %v", err)
	}
	delete(a, "generated_at")
	delete(b, "generated_at")
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("两口径返回体不一致:\naudit-log=%v\naudit=%v", a, b)
	}
	if total, _ := a["total"].(float64); total != 2 {
		t.Fatalf("actor=alice 应命中 2 行，实得 total=%v", a["total"])
	}
}

// TestAuditAliasRoleGateUnchanged 别名共用同一角色闸：viewer 403、未登录 401（原 audit-log 行为不变）。
func TestAuditAliasRoleGateUnchanged(t *testing.T) {
	s := auditTestServer(t)
	seedAuditRows(t, s)
	if w := driveListAudit(t, s, model.RoleViewer, "/api/audit"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 查 /api/audit 应 403，实得 %d", w.Code)
	}
	if w := driveListAudit(t, s, "", "/api/audit"); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录查 /api/audit 应 401，实得 %d", w.Code)
	}
	if w := driveListAudit(t, s, model.RoleOperator, "/api/audit"); w.Code != http.StatusOK {
		t.Fatalf("operator 查 /api/audit 应 200，实得 %d", w.Code)
	}
}

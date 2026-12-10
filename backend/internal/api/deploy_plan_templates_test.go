// deploy_plan_templates_test.go —— A3 点亮 API 单测：方案模板四端点（角色闸/版本单调/登记闸 422/软删）
// 直接驱动 handler（不经路由中间件——认证闸语义归中间件层，endpoints_test 同款口径）。
package api

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func dptAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "dpt-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db}
}

func apiStrPtr(s string) *string { return &s }
func apiInt64Ptr(i int64) *int64 { return &i }

func TestHandleDeployPlanTemplateEndpoints(t *testing.T) {
	s := dptAPITestServer(t)

	// 会话缺失 → 401；viewer → 403
	if w := callEndpoint(t, s, s.handleCreateDeployPlanTemplate, "", "POST", "/api/deploy-plan-templates", `{"name":"x"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("无会话应 401: %d", w.Code)
	}
	if w := callEndpoint(t, s, s.handleCreateDeployPlanTemplate, model.RoleViewer, "POST", "/api/deploy-plan-templates", `{"name":"x"}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d", w.Code)
	}
	// 登记闸：自由 shell 文本 step_manifest → 422 零落库
	if w := callEndpoint(t, s, s.handleCreateDeployPlanTemplate, model.RoleAdmin, "POST", "/api/deploy-plan-templates",
		`{"name":"bad","step_manifest":"systemctl restart x"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("自由文本编排应 422: %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_plan_templates`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("422 不应落行: n=%d err=%v", n, err)
	}

	// admin 合法登记 → 201；同名再建 → 版本单调递增
	w := callEndpoint(t, s, s.handleCreateDeployPlanTemplate, model.RoleAdmin, "POST", "/api/deploy-plan-templates",
		`{"name":"edge-rollout","plan_skeleton":"{\"components\":[]}","description":"A3 登记"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("admin 登记应 201: %d %s", w.Code, w.Body.String())
	}
	w = callEndpoint(t, s, s.handleCreateDeployPlanTemplate, model.RoleOperator, "POST", "/api/deploy-plan-templates", `{"name":"edge-rollout"}`)
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"version":2`) {
		t.Fatalf("operator 同名再建应 201 且 v2: %d %s", w.Code, w.Body.String())
	}

	// 清单 → 200 两行
	w = callEndpoint(t, s, s.handleListDeployPlanTemplates, model.RoleViewer, "GET", "/api/deploy-plan-templates", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"total":2`) {
		t.Fatalf("清单应 200 两行: %d %s", w.Code, w.Body.String())
	}

	// 改版 → 200 新版本行
	w = callEndpointParams(t, s, s.handleUpdateDeployPlanTemplate, model.RoleAdmin, "PUT", "/api/deploy-plan-templates/1",
		`{"enabled":1}`, gin.Params{{Key: "id", Value: "1"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"version":3`) {
		t.Fatalf("改版应 200 且 v3: %d %s", w.Code, w.Body.String())
	}

	// 变量账联动（引用对象侧就位后 repo 层联动已单测；此处验证登记行的 ID 真可被引用）
	dpt, err := s.DB.CreateDeployPlanTemplate(repo.DptWriteParams{Name: "link-target"}, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("夹具登记: %v", err)
	}
	v, err := s.DB.CreateVariable(repo.VarWriteParams{Scope: model.TplScopeTarget, RefKind: apiStrPtr("job_template"),
		RefID: apiInt64Ptr(dpt.ID), VarKey: "k1"}, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("job_template 软引用应打通: %v", err)
	}
	if v.RefID != dpt.ID {
		t.Fatalf("引用 ID 不符: %+v", v)
	}

	// 软删 → 200，清单回 2 行
	w = callEndpointParams(t, s, s.handleDeleteDeployPlanTemplate, model.RoleAdmin, "DELETE", "/api/deploy-plan-templates/1",
		"", gin.Params{{Key: "id", Value: "1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("软删应 200: %d %s", w.Code, w.Body.String())
	}
	if w := callEndpoint(t, s, s.handleListDeployPlanTemplates, model.RoleViewer, "GET", "/api/deploy-plan-templates", ""); !strings.Contains(w.Body.String(), `"total":3`) {
		t.Fatalf("软删后清单应余 3 行: %s", w.Body.String())
	}
	// 审计留痕
	var actions int
	if err := s.DB.QueryRow(`SELECT COUNT(DISTINCT action) FROM audit_log WHERE target_type=?`,
		model.AuditTargetJobTemplate).Scan(&actions); err != nil || actions < 3 {
		t.Fatalf("job_template 审计三动作应留痕: n=%d err=%v", actions, err)
	}
}

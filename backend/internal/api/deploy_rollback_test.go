// deploy_rollback_test.go —— 件2/件5 API 单测：路由在位（回滚端点出 501 占位、真 handler 注册）、
// 只读角色 403、订单不存在 404、引擎未装配时 503 如实降级、升级预览入参校验。
package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func TestDeployRollbackRoutesRegistered(t *testing.T) {
	s := auditTestServer(t)
	got := map[string]bool{}
	for _, rt := range NewRouter(s).Routes() {
		got[rt.Method+" "+rt.Path] = true
	}
	for _, want := range []string{"GET /api/deploy-orders/:id/rollback-preview", "POST /api/deploy-orders/:id/rollback",
		"POST /api/deploy-plans/upgrade-preview"} {
		if !got[want] {
			t.Fatalf("路由缺失: %s", want)
		}
	}
	for _, p := range PlaceholderRegistry() {
		if p.Path == "/api/deploy-orders/:id/rollback" {
			t.Fatalf("回滚端点已点亮，不应仍登记 501 占位")
		}
	}
}

func driveRollback(t *testing.T, s *Server, role, method, target, body string, h func(*gin.Context), id string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	if body != "" {
		c.Request.Header.Set("Content-Type", "application/json")
	}
	if id != "" {
		c.Params = gin.Params{{Key: "id", Value: id}}
	}
	c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	h(c)
	return w
}

func TestDeployRollbackRoleAndNotFound(t *testing.T) {
	s := auditTestServer(t)
	// 只读角色 403（预览与建单都拦）
	if w := driveRollback(t, s, model.RoleViewer, http.MethodPost, "/api/deploy-orders/1/rollback", "", s.handleOrderRollback, "1"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 整单回滚应 403: %d", w.Code)
	}
	if w := driveRollback(t, s, model.RoleViewer, http.MethodGet, "/api/deploy-orders/1/rollback-preview", "", s.handleOrderRollbackPreview, "1"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 回滚预览应 403: %d", w.Code)
	}
	if w := driveRollback(t, s, model.RoleViewer, http.MethodPost, "/api/deploy-plans/upgrade-preview", `{}`, s.handleUpgradePreview, ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 升级预览应 403: %d", w.Code)
	}
	// 订单不存在 404（不再 501）
	if w := driveRollback(t, s, model.RoleOperator, http.MethodPost, "/api/deploy-orders/42/rollback", "", s.handleOrderRollback, "42"); w.Code != http.StatusNotFound {
		t.Fatalf("不存在订单应 404: %d %s", w.Code, w.Body.String())
	}
	if w := driveRollback(t, s, model.RoleOperator, http.MethodPost, "/api/deploy-orders/x/rollback", "", s.handleOrderRollback, "x"); w.Code != http.StatusBadRequest {
		t.Fatalf("非法订单号应 400: %d", w.Code)
	}
	// 订单在、引擎未装配 → 503 如实降级（不冒充建单）
	oid, _, err := s.DB.CreateOrder(repo.CreateOrderParams{OrderType: model.OrderTypeUpgrade, PlanHash: "api-rb-1",
		Targets: []byte(`{}`), Steps: []byte(`{"hosts":[]}`), Actor: repo.AuditActor{Name: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	if w := driveRollback(t, s, model.RoleAdmin, http.MethodPost, "/api/deploy-orders/x/rollback", "", s.handleOrderRollback, strconv.FormatInt(oid, 10)); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("引擎未装配应 503: %d", w.Code)
	}
	// 升级预览入参缺失 400
	if w := driveRollback(t, s, model.RoleOperator, http.MethodPost, "/api/deploy-plans/upgrade-preview", `{"component_key":"bb"}`, s.handleUpgradePreview, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("升级预览缺 host_id/version_id 应 400: %d", w.Code)
	}
}

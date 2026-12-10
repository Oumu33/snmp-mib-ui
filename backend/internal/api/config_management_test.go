// config_management_test.go —— 件1 配置管理 API 单测：路由在位（不落 NoRoute 501）、空库清单如实空集
// （计数为 0 不编造）、未纳管实例行健康无记录出 unknown、补纳管引擎未装配 503 如实降级。
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

func TestConfigManagementRoutesRegistered(t *testing.T) {
	s := auditTestServer(t)
	got := map[string]bool{}
	for _, rt := range NewRouter(s).Routes() {
		got[rt.Method+" "+rt.Path] = true
	}
	for _, want := range []string{"GET /api/config-management", "POST /api/config-management/backfill",
		"GET /api/config-targets/:id/versions", "POST /api/config-versions/:id/dispatch", "POST /api/config-versions/:id/rollback"} {
		if !got[want] {
			t.Fatalf("路由缺失: %s", want)
		}
	}
}

func TestConfigManagementListSources(t *testing.T) {
	s := auditTestServer(t)
	call := func() map[string]any {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/config-management", nil)
		s.handleConfigManagement(c)
		if w.Code != http.StatusOK {
			t.Fatalf("清单应 200: %d %s", w.Code, w.Body.String())
		}
		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	out := call()
	if rows, _ := out["data"].([]any); len(rows) != 0 {
		t.Fatalf("空库清单应为空集: %v", out["data"])
	}
	if cnt, _ := out["counts"].(map[string]any); cnt["instances"] != float64(0) || cnt["targets"] != float64(0) {
		t.Fatalf("空库计数应为 0: %v", out["counts"])
	}

	// 一个未纳管实例：出空目标行，健康无记录=unknown
	res, err := s.DB.Exec(`INSERT INTO components(key,name,category,created_at) VALUES('vmauth','vmauth','proxy',1)`)
	if err != nil {
		t.Fatal(err)
	}
	compID, _ := res.LastInsertId()
	res, err = s.DB.Exec(`INSERT INTO hosts(name,mgmt_ip,created_at,updated_at) VALUES('api-host','10.0.0.2',1,1)`)
	if err != nil {
		t.Fatal(err)
	}
	hostID, _ := res.LastInsertId()
	if _, err := s.DB.UpsertInstanceForDeploy(compID, hostID, "na", "mibui-vmauth.service", "", model.InstanceRunning, "/opt/mibui-testbed"); err != nil {
		t.Fatal(err)
	}
	out = call()
	rows, _ := out["data"].([]any)
	if len(rows) != 1 {
		t.Fatalf("应 1 行: %v", out["data"])
	}
	row := rows[0].(map[string]any)
	if row["target_id"] != nil || row["health"] != model.HealthUnknown || row["drift_status"] != "" || row["health_computed_at"] != nil {
		t.Fatalf("未纳管/无健康记录行应如实为空与 unknown: %v", row)
	}
	if cnt, _ := out["counts"].(map[string]any); cnt["unmanaged_instances"] != float64(1) {
		t.Fatalf("未纳管计数应 1: %v", out["counts"])
	}
}

func TestConfigManagementBackfillEngineMissing(t *testing.T) {
	s := auditTestServer(t)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/config-management/backfill", nil)
	c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: model.RoleOperator, ID: 1}})
	s.handleConfigManagementBackfill(c)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("引擎未装配应 503: %d", w.Code)
	}
}

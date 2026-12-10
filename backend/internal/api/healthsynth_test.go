// healthsynth_test.go —— 健康四源合成 API 单测：会话缺失 401 / viewer 403 / admin 触发一轮
// （VM 端点指向封闭本地口=真实不可达 → 全场置灰 grey + 审计留痕）/ 最近结果查询空集 []（禁 null）。
// 直接驱动 handler（不经路由中间件——认证闸语义归中间件层）；VM 不可达走真实连接拒绝，零外网。
package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service"
	"mibui-fusion/backend/internal/service/healthsynth"
)

func healthAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "health-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db, Graph: &service.GraphService{DB: db},
		HealthSynth: &healthsynth.Engine{DB: db, Route: healthsynth.RouteMap{"192.0.2.120:8428": "127.0.0.1:1"}}}
	return s
}

func callSynth(t *testing.T, s *Server, h func(*gin.Context), role, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, nil)
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	h(c)
	return w
}

func TestHandleHealthSynthesisRun(t *testing.T) {
	s := healthAPITestServer(t)

	// 会话缺失 → 401
	if w := callSynth(t, s, s.handleHealthSynthesisRun, "", "POST", "/api/health/synthesis/run"); w.Code != http.StatusUnauthorized {
		t.Fatalf("无会话应 401: %d %s", w.Code, w.Body.String())
	}
	// viewer → 403
	if w := callSynth(t, s, s.handleHealthSynthesisRun, model.RoleViewer, "POST", "/api/health/synthesis/run"); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d %s", w.Code, w.Body.String())
	}

	// admin + 有节点的图 + VM 不可达（封闭口真连拒）→ 200 且全场 grey
	ts := "1700000000000"
	if _, err := s.DB.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
	   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',` + ts + `,` + ts + `)`); err != nil {
		t.Fatalf("种子: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,health_probe,ports,created_at)
	   VALUES(40,'victoria-metrics','victoria-metrics','seed','snmp','standard','restart','{"type":"http_endpoint","endpoint":"/health"}','[{"port":8428,"protocol":"http","exposure":"internal"}]',` + ts + `)`); err != nil {
		t.Fatalf("种子: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	   VALUES(50,40,7,'mibui-victoria-metrics','na','mibui-victoria-metrics.service','running',` + ts + `,` + ts + `)`); err != nil {
		t.Fatalf("种子: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
	   VALUES(60,'component_instance','component_instance:50','victoria-metrics','store',7,` + ts + `,` + ts + `)`); err != nil {
		t.Fatalf("种子: %v", err)
	}
	w := callSynth(t, s, s.handleHealthSynthesisRun, model.RoleAdmin, "POST", "/api/health/synthesis/run")
	if w.Code != http.StatusOK {
		t.Fatalf("admin 触发应 200: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"grey_all":true`) || !strings.Contains(w.Body.String(), `"state":"grey"`) {
		t.Fatalf("VM 不可达应全场置灰: %s", w.Body.String())
	}
	// 审计留痕
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='health_synthesis_run'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("合成运行应留审计 1 行: n=%d err=%v", n, err)
	}
}

func TestHandleHealthSynthesisLastEmpty(t *testing.T) {
	s := healthAPITestServer(t)
	w := callSynth(t, s, s.handleHealthSynthesisLast, model.RoleViewer, "GET", "/api/health/synthesis/last")
	if w.Code != http.StatusOK {
		t.Fatalf("viewer 读最近结果应 200: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"nodes":[]`) {
		t.Fatalf("无记录应空集 [] 禁 null: %s", w.Body.String())
	}
}

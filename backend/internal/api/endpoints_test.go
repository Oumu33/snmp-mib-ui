// endpoints_test.go —— 端点指向 API 单测（endpoints 线）。
// 覆盖：会话缺失 401 / viewer 403 / admin 设指向（预检 fake 可达）/ 格式非法 422 /
// 预检不可达 422 拒且零落库 / 清指向恢复派生 / 解析视图三态（derived/overridden/overridden_deploy）/
// 未知组件 422 / 作用域不符 422 / 审计行（endpoint_set/endpoint_clear）。
// 直接驱动 handler（不经路由中间件——认证闸语义归中间件层）；预检走注入 fake，零真实网络。
package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/endpoints"
)

func endpointAPITestServer(t *testing.T, probeRes endpoints.PrecheckResult) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "endpoints-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	svc := &endpoints.Service{DB: db, Prober: func(_ context.Context, _ string) endpoints.PrecheckResult {
		return probeRes
	}}
	s := &Server{DB: db, EndpointSvc: svc}

	const ts = "1700000000000"
	for _, c := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(40,'victoria-metrics','victoria-metrics','seed','storage','core','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(41,'snmp-exporter','snmp-exporter','seed','collect','standard','restart','[{"port":9116,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(50,40,7,'mibui-victoria-metrics','na','mibui-victoria-metrics.service','running',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(51,41,7,'mibui-snmp-exporter','pull','mibui-snmp-exporter.service','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := s.DB.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return s
}

func callEndpoint(t *testing.T, s *Server, h func(*gin.Context), role, method, target, body string) *httptest.ResponseRecorder {
	return callEndpointParams(t, s, h, role, method, target, body, nil)
}

func callEndpointParams(t *testing.T, s *Server, h func(*gin.Context), role, method, target, body string, params gin.Params) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	h(c)
	return w
}

var epReachable = endpoints.PrecheckResult{Reachable: true, HTTPCode: 200}

func TestHandleSetEndpointGatesAndPath(t *testing.T) {
	s := endpointAPITestServer(t, epReachable)

	// 会话缺失 → 401
	if w := callEndpoint(t, s, s.handleSetEndpoint, "", "PUT", "/api/endpoints", `{"host_id":7,"component_key":"victoria-metrics","endpoint":"192.0.2.143:18428"}`); w.Code != http.StatusUnauthorized {
		t.Fatalf("无会话应 401: %d", w.Code)
	}
	// viewer → 403
	if w := callEndpoint(t, s, s.handleSetEndpoint, model.RoleViewer, "PUT", "/api/endpoints", `{"host_id":7,"component_key":"victoria-metrics","endpoint":"192.0.2.143:18428"}`); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d", w.Code)
	}
	// 未知组件 → 422
	if w := callEndpoint(t, s, s.handleSetEndpoint, model.RoleAdmin, "PUT", "/api/endpoints", `{"host_id":7,"component_key":"no-such","endpoint":"192.0.2.143:18428"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("未知组件应 422: %d %s", w.Code, w.Body.String())
	}
	// 格式非法 → 422（零落库）
	if w := callEndpoint(t, s, s.handleSetEndpoint, model.RoleAdmin, "PUT", "/api/endpoints", `{"host_id":7,"component_key":"victoria-metrics","endpoint":"bad endpoint"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("格式非法应 422: %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM endpoint_pointings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("格式非法不应落行: n=%d err=%v", n, err)
	}

	// admin + 预检可达 → 200 落行 + 审计
	w := callEndpoint(t, s, s.handleSetEndpoint, model.RoleAdmin, "PUT", "/api/endpoints",
		`{"host_id":7,"component_key":"victoria-metrics","endpoint":"192.0.2.143:18428","note":"转发验收"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("admin 设指向应 200: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"created":true`) || !strings.Contains(w.Body.String(), `"reachable":true`) {
		t.Fatalf("回执应含 created/预检: %s", w.Body.String())
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='endpoint_set' AND target_type='endpoint_pointing'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("endpoint_set 审计应 1 行: n=%d err=%v", n, err)
	}

	// 作用域不符（实例 50=victoria-metrics，给 snmp-exporter 的键）→ 422
	if w := callEndpoint(t, s, s.handleSetEndpoint, model.RoleAdmin, "PUT", "/api/endpoints",
		`{"host_id":7,"instance_id":50,"component_key":"snmp-exporter","endpoint":"192.0.2.143:9116"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("作用域不符应 422: %d %s", w.Code, w.Body.String())
	}
}

func TestHandleSetEndpointPrecheckReject(t *testing.T) {
	s := endpointAPITestServer(t, endpoints.PrecheckResult{Reachable: false, ErrKind: "refused", ErrMsg: "连接拒绝（端口无监听）"})
	w := callEndpoint(t, s, s.handleSetEndpoint, model.RoleAdmin, "PUT", "/api/endpoints",
		`{"host_id":7,"component_key":"victoria-metrics","endpoint":"192.0.2.143:19999"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("预检不过应 422: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "endpoint_unreachable") || !strings.Contains(w.Body.String(), "refused") {
		t.Fatalf("结构化原因应显形: %s", w.Body.String())
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM endpoint_pointings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("预检不过不应落行: n=%d", n)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='endpoint_set'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("预检不过不应留 set 审计: n=%d", n)
	}
}

func TestHandleListAndClearEndpoint(t *testing.T) {
	s := endpointAPITestServer(t, epReachable)

	// 派生视图（无覆盖）：VM 行 derived=192.0.2.120:8428、snmp-exporter 行 derived=:9116
	w := callEndpoint(t, s, s.handleListEndpoints, model.RoleAdmin, "GET", "/api/endpoints", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"source":"derived"`) ||
		!strings.Contains(w.Body.String(), `"endpoint":"192.0.2.120:8428"`) ||
		!strings.Contains(w.Body.String(), `"endpoint":"192.0.2.120:9116"`) {
		t.Fatalf("派生视图应两行现口径端点: %d %s", w.Code, w.Body.String())
	}

	// 部署级覆盖（VM 实例 50）→ 视图转 overridden_deploy
	if w := callEndpoint(t, s, s.handleSetEndpoint, model.RoleAdmin, "PUT", "/api/endpoints",
		`{"host_id":7,"instance_id":50,"component_key":"victoria-metrics","endpoint":"192.0.2.143:18428"}`); w.Code != http.StatusOK {
		t.Fatalf("设部署级指向应 200: %d %s", w.Code, w.Body.String())
	}
	w = callEndpoint(t, s, s.handleListEndpoints, model.RoleAdmin, "GET", "/api/endpoints", "")
	if !strings.Contains(w.Body.String(), `"source":"overridden_deploy"`) || !strings.Contains(w.Body.String(), `"endpoint":"192.0.2.143:18428"`) {
		t.Fatalf("视图应显部署级覆盖: %s", w.Body.String())
	}

	// 清指向 → 恢复派生
	var pid, n int64
	if err := s.DB.QueryRow(`SELECT id FROM endpoint_pointings WHERE deleted_at IS NULL`).Scan(&pid); err != nil {
		t.Fatalf("指向行应存在: %v", err)
	}
	if w := callEndpointParams(t, s, s.handleClearEndpoint, model.RoleAdmin, "DELETE", "/api/endpoints/"+strconv.FormatInt(pid, 10), "",
		gin.Params{{Key: "id", Value: strconv.FormatInt(pid, 10)}}); w.Code != http.StatusOK {
		t.Fatalf("清指向应 200: %d %s", w.Code, w.Body.String())
	}
	w = callEndpoint(t, s, s.handleListEndpoints, model.RoleAdmin, "GET", "/api/endpoints", "")
	if !strings.Contains(w.Body.String(), `"source":"derived"`) || strings.Contains(w.Body.String(), "18428") {
		t.Fatalf("清后应恢复默认端点: %s", w.Body.String())
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='endpoint_clear'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("endpoint_clear 审计应 1 行: n=%d err=%v", n, err)
	}
	// 假 id 清除 → 404
	if w := callEndpointParams(t, s, s.handleClearEndpoint, model.RoleAdmin, "DELETE", "/api/endpoints/9999", "",
		gin.Params{{Key: "id", Value: "9999"}}); w.Code != http.StatusNotFound {
		t.Fatalf("假 id 清除应 404: %d %s", w.Code, w.Body.String())
	}
}

func TestHandleEndpointPrecheckOnly(t *testing.T) {
	s := endpointAPITestServer(t, epReachable)
	w := callEndpoint(t, s, s.handleEndpointPrecheck, model.RoleAdmin, "POST", "/api/endpoints/precheck", `{"endpoint":"192.0.2.143:18428"}`)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"format_ok":true`) {
		t.Fatalf("预检口应 200 且 format_ok: %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM endpoint_pointings`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("预检口不应落行: n=%d", n)
	}
	// 格式非法 → 422（预检口同样闸格式）
	if w := callEndpoint(t, s, s.handleEndpointPrecheck, model.RoleAdmin, "POST", "/api/endpoints/precheck", `{"endpoint":"x"}`); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("格式非法预检应 422: %d %s", w.Code, w.Body.String())
	}
}

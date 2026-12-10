// topology_ingest_api_test.go —— 拓扑快照导入 handler 单测（图回填批次）：
// 直接驱动 handleTopologyIngest（不经路由中间件——认证闸语义归中间件层，非本测目标）：
// 会话缺失 401、viewer 角色闸 403、JSON 非法 400、未知宿主 422、命中 200 且出参计数如实、
// data_time=图域最新写入时刻。库为临时库（migrations 真跑），零真实网络。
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
)

func topologyAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "topology-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db, Graph: &service.GraphService{DB: db}, Topo: &service.TopologyService{DB: db}}
}

func callIngest(t *testing.T, s *Server, role string, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("POST", "/api/topology/ingest", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role}})
	}
	s.handleTopologyIngest(c)
	return w
}

func mustExecIngest(t *testing.T, db *repo.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("种子: %v\nSQL: %s", err, q)
	}
}

func TestHandleTopologyIngestGuards(t *testing.T) {
	s := topologyAPITestServer(t)

	// 会话缺失 → 401（禁裸放行）
	w := callIngest(t, s, "", `{"host_id":1}`)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("无会话应 401: %d %s", w.Code, w.Body.String())
	}

	// viewer 角色闸 → 403
	w = callIngest(t, s, model.RoleViewer, `{"host_id":1}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d %s", w.Code, w.Body.String())
	}

	// JSON 非法 → 400 bad_request
	w = callIngest(t, s, model.RoleAdmin, `{not-json`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("JSON 非法应 400: %d %s", w.Code, w.Body.String())
	}

	// 未知宿主 → 422 unknown_host（禁 500 冒充）
	w = callIngest(t, s, model.RoleAdmin, `{"host_id":42,"edges":[]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("未知宿主应 422: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "unknown_host") {
		t.Fatalf("错误码应 unknown_host: %s", w.Body.String())
	}
}

func TestHandleTopologyIngestHappyPath(t *testing.T) {
	s := topologyAPITestServer(t)
	ts := "1700000000000"
	mustExecIngest(t, s.DB, `INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
	   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',`+ts+`,`+ts+`)`)
	mustExecIngest(t, s.DB, `INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at)
	   VALUES(40,'vmagent','vmagent','seed','snmp','standard','restart',`+ts+`)`)
	mustExecIngest(t, s.DB, `INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	   VALUES(50,40,7,'mibui-vmagent.service','na','mibui-vmagent.service','running',`+ts+`,`+ts+`)`)
	mustExecIngest(t, s.DB, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
	   VALUES(60,'component_instance','component_instance:50','vmagent','collect',7,`+ts+`,`+ts+`)`)
	mustExecIngest(t, s.DB, `INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,created_at,updated_at)
	   VALUES(2,'snmpd-target','192.0.2.120','server','incomplete','unknown',`+ts+`,`+ts+`)`)

	body := `{"host_id":7,"batch_id":"api-batch","captured_at":1700000010000,
	  "devices":[{"name":"snmpd-target"}],
	  "edges":[{"src":{"kind":"component_instance","component":"vmagent"},
	           "dst":{"kind":"device","device_name":"snmpd-target"},
	           "relation":"dispatch"}]}`
	w := callIngest(t, s, model.RoleAdmin, body)
	if w.Code != http.StatusOK {
		t.Fatalf("合法快照应 200: %d %s", w.Code, w.Body.String())
	}
	out := decodeJSON(t, w)
	data, ok := out["data"].(map[string]any)
	if !ok {
		t.Fatalf("出参应含 data 对象: %s", w.Body.String())
	}
	if data["edges_confirmed"].(float64) != 1 || data["devices_upserted"].(float64) != 1 {
		t.Fatalf("计数应如实: %+v", data)
	}
	if data["snapshot_id"].(float64) <= 0 {
		t.Fatalf("应返回快照 ID: %+v", data)
	}
	// data_time=图域最新写入（本次导入），非响应生成时刻
	dt, ok := out["data_time"].(float64)
	if !ok || dt <= 0 {
		t.Fatalf("data_time 应为图域写入时刻: %+v", out["data_time"])
	}
	// 库内核对：discovery 边 + 设备节点 + 审计
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM graph_edges WHERE origin='discovery' AND relation='dispatch'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("discovery 边应落库: %v %d", err, n)
	}
	nodeID, err := s.DB.GraphNodeIDByRef("device", "device:2")
	if err != nil || nodeID == 0 {
		t.Fatalf("设备节点应落图: %v %d", err, nodeID)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='topology_ingest'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("审计应留痕: %v %d", err, n)
	}
}

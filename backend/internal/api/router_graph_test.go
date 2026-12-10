// router_graph_test.go —— 链路图 API handler 单测（副线 B 2026-10-30，TASK 验收 7 点名
// 「链路图后端单测已补齐且全绿」）：直接驱动 handleGraph/handleGraphNode/handleGraphEdge——
//
//	handleGraph：view 词表校验（词表外 400）、空集 nodes/edges 序列化一律 []（禁 null）、
//	演示打标整体透出（demo_seeded/demo_note）、data_time 口径；
//	handleGraphNode/handleGraphEdge：ID 非法 400、不存在 404（not_found，禁 500 冒充）、
//	命中 200 且 health_state=unknown（四源未合成禁涂绿）。
//
// 库为临时库（migrations 真跑），零真实网络；不经路由中间件（认证闸语义归中间件层，非本测目标）。
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service"
)

func graphAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "graph-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db, Graph: &service.GraphService{DB: db}}
}

// callHandler 以 gin 测试上下文直驱 handler（params 模拟路由 :id）。
func callHandler(t *testing.T, s *Server, h func(*gin.Context), method, target string, params gin.Params) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, nil)
	c.Params = params
	h(c)
	return w
}

func decodeJSON(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("出参非 JSON: %v\n%s", err, w.Body.String())
	}
	return out
}

// ---- handleGraph ----

func TestHandleGraphViewValidationAndEmptySets(t *testing.T) {
	s := graphAPITestServer(t)

	// 词表外 view → 400 bad_request（禁静默降级）
	w := callHandler(t, s, s.handleGraph, "GET", "/api/graph?view=bogus", nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("词表外 view 应 400: %d %s", w.Code, w.Body.String())
	}
	body := decodeJSON(t, w)
	if body["code"] != "bad_request" {
		t.Fatalf("错误码应 bad_request: %v", body["code"])
	}

	// 空库缺省 view=component → 200，nodes/edges 空集一律 []（禁 null，SPEC 10.1.0）
	w = callHandler(t, s, s.handleGraph, "GET", "/api/graph", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("空库 GET /api/graph 应 200: %d %s", w.Code, w.Body.String())
	}
	body = decodeJSON(t, w)
	// 用 RawMessage 精确断言 [] 而非 null（any 解码会抹平差异）
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("出参解析: %v", err)
	}
	if strings.TrimSpace(string(raw["nodes"])) != "[]" {
		t.Fatalf("空库 nodes 应为 []: %s", raw["nodes"])
	}
	if strings.TrimSpace(string(raw["edges"])) != "[]" {
		t.Fatalf("空库 edges 应为 []: %s", raw["edges"])
	}
	if v, _ := body["available"].(bool); v {
		t.Fatalf("空库 available 应 false")
	}
	if _, ok := body["generated_at"]; !ok {
		t.Fatalf("出参应携 generated_at")
	}

	// 显式合法词表逐个放行（component|topology|overlay）
	for _, view := range []string{"component", "topology", "overlay"} {
		w = callHandler(t, s, s.handleGraph, "GET", "/api/graph?view="+view, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("view=%s 应 200: %d %s", view, w.Code, w.Body.String())
		}
	}
}

func TestHandleGraphDemoMarkingAndDataTime(t *testing.T) {
	s := graphAPITestServer(t)
	ts := "1700000000000"
	if _, err := s.DB.Exec(`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
	   VALUES(1,'host','host:5','[演示] host-a','access',5,` + ts + `,` + ts + `)`); err != nil {
		t.Fatalf("种子节点: %v", err)
	}

	w := callHandler(t, s, s.handleGraph, "GET", "/api/graph", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/graph 应 200: %d", w.Code)
	}
	body := decodeJSON(t, w)
	if v, _ := body["demo_seeded"].(bool); !v {
		t.Fatalf("含演示节点应 demo_seeded=true: %s", w.Body.String())
	}
	if note, _ := body["demo_note"].(string); note == "" {
		t.Fatalf("应携 demo_note: %s", w.Body.String())
	}
	// 节点级演示标记与 unknown 状态（四源未合成禁涂绿——口径透传到出参）
	var raw struct {
		Nodes []struct {
			ID        int64  `json:"id"`
			Demo      bool   `json:"demo"`
			State     string `json:"state"`
			DataTime  *int64 `json:"data_time"`
			Available bool   `json:"-"`
		} `json:"nodes"`
		DataTime *int64 `json:"data_time"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("出参解析: %v", err)
	}
	if len(raw.Nodes) != 1 || !raw.Nodes[0].Demo {
		t.Fatalf("节点应带 demo 标记: %+v", raw.Nodes)
	}
	if raw.Nodes[0].State != "unknown" {
		t.Fatalf("无合成记录节点状态应 unknown: %+v", raw.Nodes[0])
	}
	if raw.DataTime == nil || *raw.DataTime != 1700000000000 {
		t.Fatalf("data_time 应为图域最新写入: %v", raw.DataTime)
	}
}

// ---- handleGraphNode / handleGraphEdge：400 / 404 / 200 口径 ----

func TestHandleGraphNodeStatusCodes(t *testing.T) {
	s := graphAPITestServer(t)

	// ID 非法 → 400 bad_request
	w := callHandler(t, s, s.handleGraphNode, "GET", "/api/graph/nodes/abc", gin.Params{{Key: "id", Value: "abc"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("节点 ID 非法应 400: %d %s", w.Code, w.Body.String())
	}
	body := decodeJSON(t, w)
	if body["code"] != "bad_request" {
		t.Fatalf("错误码应 bad_request: %v", body["code"])
	}

	// 不存在 → 404 not_found（禁 500 冒充；service 返 nil 即 404）
	w = callHandler(t, s, s.handleGraphNode, "GET", "/api/graph/nodes/999", gin.Params{{Key: "id", Value: "999"}})
	if w.Code != http.StatusNotFound {
		t.Fatalf("节点不存在应 404: %d %s", w.Code, w.Body.String())
	}
	body = decodeJSON(t, w)
	if body["code"] != "not_found" {
		t.Fatalf("错误码应 not_found: %v", body["code"])
	}

	// 命中 → 200：demo 标记 + health_state unknown（四源未合成禁涂绿）
	ts := "1700000000000"
	if _, err := s.DB.Exec(`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
	   VALUES(7,'host','host:5','[演示] host-a','access',5,` + ts + `,` + ts + `)`); err != nil {
		t.Fatalf("种子节点: %v", err)
	}
	w = callHandler(t, s, s.handleGraphNode, "GET", "/api/graph/nodes/7", gin.Params{{Key: "id", Value: "7"}})
	if w.Code != http.StatusOK {
		t.Fatalf("节点命中应 200: %d %s", w.Code, w.Body.String())
	}
	body = decodeJSON(t, w)
	if body["demo"] != true {
		t.Fatalf("演示节点下钻应带 demo: %v", body["demo"])
	}
	if body["health_state"] != "unknown" {
		t.Fatalf("下钻 health_state 应 unknown（四源未合成）: %v", body["health_state"])
	}
	sources, ok := body["health_sources"].(map[string]any)
	if !ok || len(sources) != 5 {
		t.Fatalf("下钻应携四源+新鲜度依据: %T", body["health_sources"])
	}
}

func TestHandleGraphEdgeStatusCodes(t *testing.T) {
	s := graphAPITestServer(t)

	// ID 非法 → 400
	w := callHandler(t, s, s.handleGraphEdge, "GET", "/api/graph/edges/xyz", gin.Params{{Key: "id", Value: "xyz"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("边 ID 非法应 400: %d %s", w.Code, w.Body.String())
	}

	// 不存在 → 404 not_found
	w = callHandler(t, s, s.handleGraphEdge, "GET", "/api/graph/edges/999", gin.Params{{Key: "id", Value: "999"}})
	if w.Code != http.StatusNotFound {
		t.Fatalf("边不存在应 404: %d %s", w.Code, w.Body.String())
	}
	if body := decodeJSON(t, w); body["code"] != "not_found" {
		t.Fatalf("错误码应 not_found: %v", body["code"])
	}

	// 命中 → 200：边详情携 primary 判定依据（无绑定=恒显未知口径）
	ts := "1700000000000"
	for _, q := range []string{
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(1,'host','host:5','host-a','access',5,` + ts + `,` + ts + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(11,1,1,'config_ref','deployed_on','unknown',` + ts + `,` + ts + `)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatalf("种子: %v\nSQL: %s", err, q)
		}
	}
	w = callHandler(t, s, s.handleGraphEdge, "GET", "/api/graph/edges/11", gin.Params{{Key: "id", Value: "11"}})
	if w.Code != http.StatusOK {
		t.Fatalf("边命中应 200: %d %s", w.Code, w.Body.String())
	}
	body := decodeJSON(t, w)
	basis, ok := body["primary_basis"].(map[string]any)
	if !ok {
		t.Fatalf("边详情应携 primary_basis: %T", body["primary_basis"])
	}
	if note, _ := basis["note"].(string); !strings.Contains(note, "恒显未知") {
		t.Fatalf("无 primary 绑定应显恒未知口径: %s", note)
	}
}

package api

// edge_series_test.go —— 边指标曲线下钻 handler 单测（DESIGN §4.2 #10 点亮线）。
// 覆盖：A2 抓取边/A1 SNMP 采集边查询派生与点集透传、假 id 404、ID 非法 400、
// 查询语句入参 400（禁前端直传护栏）、窗口非法 400（含点数超限）、VM 不可达 502
// （错误体禁带序列=不冒充）、未核定边类 422 如实拒绝、VM 真实空态 200 如实显形。
// VM 为 httptest 假件（断言收到的查询串）；库为临时库（migrations 真跑），零真实网络。

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service"
)

const edgeSeriesFixTS = "1700000000000"

// fixedNow 钉时刻：to 缺省落点（unix 秒 1700000400）。
var edgeSeriesNow = func() time.Time { return time.Unix(1700000400, 0) }

func edgeSeriesTestServer(t *testing.T, vmURL string) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "edge-series.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db, EdgeSeries: &service.EdgeSeriesService{DB: db, VMBase: vmURL, Now: edgeSeriesNow}}

	// 夹具：主机 127.0.0.1 + 三实例（vmagent/snmp-exporter/victoria-metrics）+ 设备 2 +
	// 图节点 4 + 三条边（scrape/dispatch/remote_write）。端口取注册表 ports JSON。
	for _, c := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(7,'testbed-host','127.0.0.1',22,'root','unknown',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(40,'vmagent','vmagent','seed','collect','standard','restart','[{"port":8429,"protocol":"http","exposure":"t"}]',` + edgeSeriesFixTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(41,'snmp-exporter','snmp-exporter','seed','collect','standard','restart','[{"port":9116,"protocol":"http","exposure":"t"}]',` + edgeSeriesFixTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(42,'victoria-metrics','victoria-metrics','seed','storage','core','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',` + edgeSeriesFixTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(50,40,7,'mibui-vmagent','na','mibui-vmagent.service','running',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(51,41,7,'mibui-snmp-exporter','pull','mibui-snmp-exporter.service','running',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(52,42,7,'mibui-victoria-metrics','na','mibui-victoria-metrics.service','running',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,created_at,updated_at)
		   VALUES(2,'snmpd-target','127.0.0.1','server','incomplete','unknown',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(60,'component_instance','component_instance:50','vmagent','collect',7,` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(61,'component_instance','component_instance:51','snmp-exporter','collect',7,` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(62,'component_instance','component_instance:52','victoria-metrics','storage',7,` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(63,'device','device:2','snmpd-target','collect',7,` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(70,60,61,'discovery','scrape','confirmed',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(71,61,63,'discovery','dispatch','confirmed',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(72,60,62,'discovery','remote_write','confirmed',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
	} {
		if _, err := s.DB.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return s
}

// fakeVM 可断言查询串的 VM 假件。resultJSON 为 /api/v1/query_range 的 data.result 原文。
func fakeVM(t *testing.T, seen *[]string, resultJSON string) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v1/query_range") {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		*seen = append(*seen, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":%s}}`, resultJSON)
	}))
	t.Cleanup(ts.Close)
	return ts
}

var cannedUpResult = `[{"metric":{"__name__":"up","job":"snmp-dev-1-300s","instance":"127.0.0.1:9116","device_id":"2"},
  "values":[[1699999700,"1"],[1700000000,"1"],[1700000300,"0"]]}]`

// A2 抓取边：查询派生（snmp-exporter 载体=设备采集族，按 6.3.2 契约标签 collector_instance
// 圈定该 exporter 名下设备 job——capstone 发现 1 对齐口径）、点集逐点透传、元数据如实。
func TestEdgeSeriesScrapeEdgeHappyPath(t *testing.T) {
	var seen []string
	ts := fakeVM(t, &seen, cannedUpResult)
	s := edgeSeriesTestServer(t, ts.URL)

	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET",
		"/api/graph/edges/70/series?from=1699999700&to=1700000400&step=300",
		gin.Params{{Key: "id", Value: "70"}})
	if w.Code != http.StatusOK {
		t.Fatalf("应 200: %d %s", w.Code, w.Body.String())
	}
	out := decodeJSON(t, w)
	data := out["data"].(map[string]any)
	if data["edge_class"] != "a2_scrape" {
		t.Fatalf("边类应 a2_scrape: %v", data["edge_class"])
	}
	if data["vm_endpoint"] != ts.URL {
		t.Fatalf("vm_endpoint 应为注入端点: %v", data["vm_endpoint"])
	}
	series := data["series"].([]any)
	if len(series) != 3 {
		t.Fatalf("A2 应三条派生信号（primary+2aux）: %d", len(series))
	}
	primary := series[0].(map[string]any)
	if primary["role"] != "primary" || primary["metric_key"] != "up" || primary["verified"] != float64(1) {
		t.Fatalf("primary 元数据应如实: %+v", primary)
	}
	if primary["query"] != `up{collector_instance="51"}` {
		t.Fatalf("查询应按设备采集族契约标签派生（exporter 实例 id=51）: %q", primary["query"])
	}
	if !strings.Contains(primary["note"].(string), "设备采集 job 族") {
		t.Fatalf("primary 注记应显形作业族语义: %q", primary["note"])
	}
	streams := primary["streams"].([]any)
	if len(streams) != 1 {
		t.Fatalf("应命中 1 条序列: %d", len(streams))
	}
	st := streams[0].(map[string]any)
	pts := st["points"].([]any)
	if len(pts) != 3 {
		t.Fatalf("点集应 3 点: %d", len(pts))
	}
	p0 := pts[0].(map[string]any)
	if p0["ts"] != float64(1699999700) || p0["v"] != float64(1) {
		t.Fatalf("首点应逐点透传: %+v", p0)
	}
	p2 := pts[2].(map[string]any)
	if p2["v"] != float64(0) {
		t.Fatalf("up=0 点应如实透传: %+v", p2)
	}
	labels := st["labels"].(map[string]any)
	if labels["instance"] != "127.0.0.1:9116" || labels["job"] != "snmp-dev-1-300s" {
		t.Fatalf("序列标签应透传: %+v", labels)
	}
	// VM 实收查询串核对（三次请求均带同窗参数）
	if len(seen) != 3 {
		t.Fatalf("应发 3 次查询: %d", len(seen))
	}
	for _, q := range seen {
		if !strings.Contains(q, "start=1699999700") || !strings.Contains(q, "end=1700000400") || !strings.Contains(q, "step=300") {
			t.Fatalf("窗口参数应原样传 VM: %q", q)
		}
	}
	if data["series_count"] != float64(3) {
		t.Fatalf("series_count 应 3: %v", data["series_count"])
	}
}

// 缺省窗：to=now（钉时刻）、from=to-1h、step=窗/300。
func TestEdgeSeriesDefaultWindow(t *testing.T) {
	var seen []string
	ts := fakeVM(t, &seen, cannedUpResult)
	s := edgeSeriesTestServer(t, ts.URL)

	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET", "/api/graph/edges/70/series",
		gin.Params{{Key: "id", Value: "70"}})
	if w.Code != http.StatusOK {
		t.Fatalf("应 200: %d %s", w.Code, w.Body.String())
	}
	data := decodeJSON(t, w)["data"].(map[string]any)
	win := data["window"].(map[string]any)
	if win["to"] != float64(1700000400) || win["from"] != float64(1700000400-3600) || win["step_sec"] != float64(12) {
		t.Fatalf("缺省窗应 to=now/from=to-1h/step=12s: %+v", win)
	}
}

// A1 SNMP 采集边：按设备维度派生 up{device_id}（A1-1 复合口径 vmagent 侧，verified=0 随库内绑定口径）。
func TestEdgeSeriesDeviceEdgeDerivation(t *testing.T) {
	var seen []string
	ts := fakeVM(t, &seen, cannedUpResult)
	s := edgeSeriesTestServer(t, ts.URL)

	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET",
		"/api/graph/edges/71/series?from=1699999700&to=1700000400&step=300",
		gin.Params{{Key: "id", Value: "71"}})
	if w.Code != http.StatusOK {
		t.Fatalf("应 200: %d %s", w.Code, w.Body.String())
	}
	data := decodeJSON(t, w)["data"].(map[string]any)
	if data["edge_class"] != "a1_snmp_collect" {
		t.Fatalf("边类应 a1_snmp_collect: %v", data["edge_class"])
	}
	series := data["series"].([]any)
	primary := series[0].(map[string]any)
	if primary["metric_key"] != "a1-1.last_scrape_result" || primary["verified"] != float64(0) {
		t.Fatalf("A1 primary 应 a1-1 待核口径: %+v", primary)
	}
	if primary["query"] != `up{device_id="2"}` {
		t.Fatalf("查询应按设备派生: %q", primary["query"])
	}
	if !strings.Contains(primary["note"].(string), "vmagent 侧单路显形") {
		t.Fatalf("A1-1 注记应如实标复合口径单路: %q", primary["note"])
	}
}

// A2 组件输出族载体（telegraf，注册表 ports=[]——capstone 发现 1 实测点名件：旧口径按
// mgmt_ip+注册表端口派生、无口即 422 且真实 instance=127.0.0.1:9273 必落空态；对齐后按
// R-5 静态标签 component 派生，注册表无口不再阻塞）。
func TestEdgeSeriesScrapeEdgeComponentOutputCarrier(t *testing.T) {
	var seen []string
	ts := fakeVM(t, &seen, `[{"metric":{"__name__":"up","component":"telegraf","instance":"127.0.0.1:9273","job":"telegraf"},
	  "values":[[1700000000,"1"]]}]`)
	s := edgeSeriesTestServer(t, ts.URL)
	// telegraf 组件（注册表无数据面端口）+ 实例 + 节点 + vmagent→telegraf scrape 边。
	for _, c := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(43,'telegraf','telegraf','seed','collect','standard','restart','[]',` + edgeSeriesFixTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(53,43,7,'mibui-telegraf','pull','mibui-telegraf.service','running',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(64,'component_instance','component_instance:53','telegraf','collect',7,` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(73,60,64,'discovery','scrape','confirmed',` + edgeSeriesFixTS + `,` + edgeSeriesFixTS + `)`,
	} {
		if _, err := s.DB.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}

	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET",
		"/api/graph/edges/73/series?from=1699999700&to=1700000400&step=300",
		gin.Params{{Key: "id", Value: "73"}})
	if w.Code != http.StatusOK {
		t.Fatalf("注册表无口应可派生（组件输出族 component 标签）而非 422: %d %s", w.Code, w.Body.String())
	}
	data := decodeJSON(t, w)["data"].(map[string]any)
	series := data["series"].([]any)
	primary := series[0].(map[string]any)
	if primary["query"] != `up{component="telegraf"}` {
		t.Fatalf("查询应按组件输出族静态标签派生: %q", primary["query"])
	}
	if !strings.Contains(primary["note"].(string), "组件输出 job 族") {
		t.Fatalf("primary 注记应显形作业族语义: %q", primary["note"])
	}
	streams := primary["streams"].([]any)
	if len(streams) != 1 {
		t.Fatalf("应命中 1 条序列: %d", len(streams))
	}
	labels := streams[0].(map[string]any)["labels"].(map[string]any)
	if labels["instance"] != "127.0.0.1:9273" {
		t.Fatalf("真实 instance 标签应透传: %+v", labels)
	}
}

// 假 id 404（禁 500 冒充）。
func TestEdgeSeriesFakeID404(t *testing.T) {
	ts := fakeVM(t, &[]string{}, cannedUpResult)
	s := edgeSeriesTestServer(t, ts.URL)
	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET", "/api/graph/edges/999/series",
		gin.Params{{Key: "id", Value: "999"}})
	if w.Code != http.StatusNotFound {
		t.Fatalf("应 404: %d %s", w.Code, w.Body.String())
	}
	if decodeJSON(t, w)["code"] != "not_found" {
		t.Fatalf("code 应 not_found: %s", w.Body.String())
	}
}

// 400 族：ID 非法、查询语句入参（护栏显形）、窗口非法、点数超限。
func TestEdgeSeriesBadRequests(t *testing.T) {
	ts := fakeVM(t, &[]string{}, cannedUpResult)
	s := edgeSeriesTestServer(t, ts.URL)

	cases := []struct {
		name, target, id string
		wantCode         string
	}{
		{"ID非法", "/api/graph/edges/xyz/series", "xyz", "bad_request"},
		{"禁传查询语句", "/api/graph/edges/70/series?query=up%7Binstance%3D%22x%22%7D", "70", "query_forbidden"},
		{"from不早于to", "/api/graph/edges/70/series?from=1700000400&to=1700000400", "70", "window_invalid"},
		{"from晚于to", "/api/graph/edges/70/series?from=1700000500&to=1700000400", "70", "window_invalid"},
		{"step非法", "/api/graph/edges/70/series?from=1&to=100&step=abc", "70", "window_invalid"},
		{"step为零", "/api/graph/edges/70/series?from=1&to=100&step=0", "70", "window_invalid"},
		{"from非正数", "/api/graph/edges/70/series?from=-5&to=100", "70", "window_invalid"},
		{"点数超限", "/api/graph/edges/70/series?from=1&to=12002&step=1", "70", "window_invalid"},
	}
	for _, tc := range cases {
		w := callHandler(t, s, s.handleGraphEdgeSeries, "GET", tc.target,
			gin.Params{{Key: "id", Value: tc.id}})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s 应 400: %d %s", tc.name, w.Code, w.Body.String())
		}
		if got := decodeJSON(t, w)["code"]; got != tc.wantCode {
			t.Fatalf("%s code 应 %s: %v", tc.name, tc.wantCode, got)
		}
	}
}

// VM 不可达 502：诚实错误、错误体禁带任何序列数据（不冒充）。
func TestEdgeSeriesVMUnreachable502(t *testing.T) {
	s := edgeSeriesTestServer(t, "http://127.0.0.1:1") // 关死端口
	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET",
		"/api/graph/edges/70/series?from=1699999700&to=1700000400&step=300",
		gin.Params{{Key: "id", Value: "70"}})
	if w.Code != http.StatusBadGateway {
		t.Fatalf("应 502: %d %s", w.Code, w.Body.String())
	}
	out := decodeJSON(t, w)
	if out["code"] != "vm_unreachable" {
		t.Fatalf("code 应 vm_unreachable: %s", w.Body.String())
	}
	if _, has := out["data"]; has {
		t.Fatalf("VM 不可达禁带 data（不冒充空序列）: %s", w.Body.String())
	}
}

// 未核定边类 422：remote_write（A3-2 来源标签未定型）如实拒绝，不编曲线。
func TestEdgeSeriesUnsupportedClass422(t *testing.T) {
	ts := fakeVM(t, &[]string{}, cannedUpResult)
	s := edgeSeriesTestServer(t, ts.URL)
	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET",
		"/api/graph/edges/72/series?from=1699999700&to=1700000400&step=300",
		gin.Params{{Key: "id", Value: "72"}})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("应 422: %d %s", w.Code, w.Body.String())
	}
	out := decodeJSON(t, w)
	if out["code"] != "edge_series_unsupported" {
		t.Fatalf("code 应 edge_series_unsupported: %s", w.Body.String())
	}
	if !strings.Contains(out["message"].(string), "A3") {
		t.Fatalf("拒绝注记应引 DESIGN §4.6 A3 口径: %v", out["message"])
	}
}

// VM 真实空态：查询成功零序列 → 200 + 空 streams + 如实注记（与「失败冒充空」严格区分）。
func TestEdgeSeriesVMEmptyHonest200(t *testing.T) {
	var seen []string
	ts := fakeVM(t, &seen, `[]`)
	s := edgeSeriesTestServer(t, ts.URL)
	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET",
		"/api/graph/edges/70/series?from=1699999700&to=1700000400&step=300",
		gin.Params{{Key: "id", Value: "70"}})
	if w.Code != http.StatusOK {
		t.Fatalf("应 200（真实空态非失败）: %d %s", w.Code, w.Body.String())
	}
	data := decodeJSON(t, w)["data"].(map[string]any)
	if data["series_count"] != float64(0) {
		t.Fatalf("series_count 应 0: %v", data["series_count"])
	}
	if !strings.Contains(data["note"].(string), "如实空态") {
		t.Fatalf("空态注记应显形: %v", data["note"])
	}
	series := data["series"].([]any)
	for _, it := range series {
		so := it.(map[string]any)
		if len(so["streams"].([]any)) != 0 {
			t.Fatalf("空态 streams 应空: %+v", so)
		}
		if !strings.Contains(so["note"].(string), "真实空态") {
			t.Fatalf("空序列条目应带如实注记: %v", so["note"])
		}
	}
}

// VM 坏响应（HTTP 500）：502 诚实，不降级为空序列。
func TestEdgeSeriesVMHTTP500(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(ts.Close)
	s := edgeSeriesTestServer(t, ts.URL)
	w := callHandler(t, s, s.handleGraphEdgeSeries, "GET",
		"/api/graph/edges/70/series?from=1699999700&to=1700000400&step=300",
		gin.Params{{Key: "id", Value: "70"}})
	if w.Code != http.StatusBadGateway {
		t.Fatalf("应 502: %d %s", w.Code, w.Body.String())
	}
	if _, has := decodeJSON(t, w)["data"]; has {
		t.Fatalf("VM 坏响应禁带 data: %s", w.Body.String())
	}
}

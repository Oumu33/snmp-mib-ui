package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

// pbFakeVM 假数据源：按查询表达式回固定序列（两台设备的接口入流量各一条、接口状态 12 条）。
func pbFakeVM(t *testing.T, seenQueries *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/label/__name__/values"):
			_, _ = w.Write([]byte(`{"status":"success","data":["ifHCInOctets","ifOperStatus","up"]}`))
		case strings.HasPrefix(r.URL.Path, "/api/v1/label/"):
			_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
		case r.URL.Path == "/api/v1/query" || r.URL.Path == "/api/v1/query_range":
			q := r.URL.Query().Get("query")
			*seenQueries = append(*seenQueries, q)
			n := 2
			if strings.Contains(q, "ifOperStatus") {
				n = 12
			}
			res := []map[string]any{}
			for i := 0; i < n; i++ {
				m := map[string]any{"metric": map[string]string{"__name__": "x", "device_id": "1", "if_name": "eth" + string(rune('0'+i%10))}}
				if r.URL.Path == "/api/v1/query" {
					m["value"] = []any{1700000000, "1"}
				} else {
					m["values"] = [][]any{{1700000000, "1"}, {1700000060, "2"}}
				}
				res = append(res, m)
			}
			typ := "vector"
			if r.URL.Path == "/api/v1/query_range" {
				typ = "matrix"
			}
			b, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"resultType": typ, "result": res}})
			_, _ = w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
}

func pbTestServer(t *testing.T, vmURL string) (*Server, int64) {
	t.Helper()
	s := auditTestServer(t)
	ds := &model.Datasource{Name: "vm-test", Kind: model.DatasourceKindVictoriaMetrics, BaseURL: vmURL,
		AuthType: "none", Origin: model.DatasourceOriginManual, Status: model.DatasourceStatusUnknown}
	if err := s.DB.CreateDatasource(ds); err != nil {
		t.Fatalf("建数据源: %v", err)
	}
	for _, q := range []string{
		`INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,created_at,updated_at) VALUES(1,'dev-a','192.0.2.1','switch','incomplete','unknown',1,1)`,
		`INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,created_at,updated_at) VALUES(2,'dev-b','192.0.2.2','switch','incomplete','unknown',1,1)`,
	} {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatalf("种子设备: %v", err)
		}
	}
	return s, ds.ID
}

func pbCall(t *testing.T, h func(*gin.Context), body string) map[string]any {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	h(c)
	if w.Code != http.StatusOK {
		t.Fatalf("应 200，实得 %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// 指标三级树：设备从台账多选；无 MIB 解析时归「未匹配到已导入 MIB」，采集内部指标单列；功能面按名归类。
func TestPanelBuilderTreeTwoDevices(t *testing.T) {
	var qs []string
	vm := pbFakeVM(t, &qs)
	defer vm.Close()
	s, dsID := pbTestServer(t, vm.URL)
	out := pbCall(t, s.handlePanelBuilderTree, `{"datasource_id":`+pbItoa(dsID)+`,"objects":[{"kind":"device","id":1},{"kind":"device","id":2}]}`)
	b, _ := json.Marshal(out)
	str := string(b)
	for _, want := range []string{`"snmp:_unparsed"`, `"snmp:_scrape"`, `"interface"`, `"接口入流量"`, `"has_data":true`} {
		if !strings.Contains(str, want) {
			t.Fatalf("树应含 %s：%s", want, str)
		}
	}
}

// 勾选即出图：两台设备 → 多线同图（timeseries）、rate×8、对象名补进图例、两行标题中英双份；
// 12 条状态序列 → 聚合三件套。PromQL 不外露由前端负责，这里只验平台拼的是数据源真指标。
func TestPanelBuilderComposeTyping(t *testing.T) {
	var qs []string
	vm := pbFakeVM(t, &qs)
	defer vm.Close()
	s, dsID := pbTestServer(t, vm.URL)
	out := pbCall(t, s.handlePanelBuilderCompose, `{"datasource_id":`+pbItoa(dsID)+`,
		"objects":[{"kind":"device","id":1},{"kind":"device","id":2}],
		"picks":[{"source":"snmp","metric":"ifHCInOctets"},{"source":"snmp","metric":"ifOperStatus"}]}`)
	panels := out["data"].(map[string]any)["panels"].([]any)
	if len(panels) != 4 {
		t.Fatalf("流量 1 张（多线）＋状态聚合 3 张，应 4 张，实得 %d", len(panels))
	}
	p0 := panels[0].(map[string]any)
	if p0["viz"] != "timeseries" || p0["layout"] != "multi" || p0["status"] != "ok" {
		t.Fatalf("两对象流量应多线同图: %+v", p0)
	}
	q := p0["promql"].(string)
	if !strings.Contains(q, `rate(ifHCInOctets{device_id=~"1|2"}`) || !strings.Contains(q, "* 8") || !strings.Contains(q, `label_replace(`) {
		t.Fatalf("流量表达式不对: %s", q)
	}
	if p0["semantic_zh"] != "接口入流量" || p0["semantic_en"] != "ifHCInOctets" || p0["object_zh"] != "dev-a、dev-b" {
		t.Fatalf("两行标题中英双份不对: %+v", p0)
	}
	if !strings.Contains(p0["legend"].(string), "{{obj}}") {
		t.Fatalf("多对象图例应按对象名: %v", p0["legend"])
	}
	parts := []string{}
	for _, p := range panels[1:] {
		pm := p.(map[string]any)
		if pm["layout"] != "aggregate" {
			t.Fatalf("12 条状态序列应聚合形态: %+v", pm)
		}
		parts = append(parts, pm["part"].(string)+":"+pm["viz"].(string))
	}
	//  #7：状态量聚合三件套中 TopN 趋势换状态墙（枚举值无 TopN 语义）。
	if strings.Join(parts, ",") != "agg:stat,wall:state-timeline,list:table" {
		t.Fatalf("聚合三件套不对: %v", parts)
	}
}

// 下发输入：用户拖过的 gridPos 原样保留，未定位的顺排补位；标题按语言取；
// 件一·8：多对象标题=语义名裸放，单对象拼「语义名 · 对象名」。
func TestBuilderPanelsForDispatch(t *testing.T) {
	def := []model.PanelDef{
		{Viz: "timeseries", SemanticZh: "接口入流量", SemanticEn: "ifHCInOctets", GridPos: &model.PanelGridPos{X: 6, Y: 3, W: 18, H: 10}},
		{Viz: "gauge", SemanticZh: "CPU", SemanticEn: "CPU", ObjectZh: "dev-a", ObjectEn: "dev-a",
			Objects: []model.PanelObjectRef{{Kind: "device", ID: 1}}},
		{Viz: "timeseries", SemanticZh: "接口入流量", SemanticEn: "ifHCInOctets", ObjectZh: "dev-a、dev-b", ObjectEn: "dev-a, dev-b",
			Objects: []model.PanelObjectRef{{Kind: "device", ID: 1}, {Kind: "device", ID: 2}}},
	}
	bp := builderPanelsForDispatch(def, "zh")
	if bp[0].GridPos.X != 6 || bp[0].GridPos.W != 18 || bp[0].Title != "接口入流量" {
		t.Fatalf("拖过的位置应原样、无对象名退语义名裸放: %+v", bp[0])
	}
	if bp[1].Title != "CPU · dev-a" || bp[1].GridPos.W != 6 || bp[1].GridPos.H != 7 {
		t.Fatalf("单对象标题应拼「语义名 · 对象名」、未定位按默认尺寸补位: %+v", bp[1])
	}
	if bp[2].Title != "接口入流量" {
		t.Fatalf("多对象标题应语义名裸放（对象名归图例与说明）: %+v", bp[2])
	}
	if en := builderPanelsForDispatch(def, "en"); en[1].Title != "CPU · dev-a" || en[2].Title != "ifHCInOctets" {
		t.Fatalf("英文轨同口径: %+v / %+v", en[1], en[2])
	}
	if !isBuilderV2(def) || isBuilderV2([]model.PanelDef{{Title: "old"}}) {
		t.Fatal("改版判定不对（旧构建必须走旧路径）")
	}
}

// 件一·8 裁决③：看板标题/说明带所选对象清单（台账现名）；无对象退回裸名＋空说明。
func TestPanelBuilderDashboardTitles(t *testing.T) {
	var qs []string
	vm := pbFakeVM(t, &qs)
	defer vm.Close()
	s, _ := pbTestServer(t, vm.URL)
	panels := []model.PanelDef{
		{Objects: []model.PanelObjectRef{{Kind: "device", ID: 1}, {Kind: "device", ID: 2}}},
	}
	title, desc := s.builderDashboardTitles("核心交换机组", panels, "zh")
	if title != "核心交换机组（dev-a、dev-b）" || desc != "对象清单：dev-a、dev-b" {
		t.Fatalf("看板标题/说明应带对象清单: %q / %q", title, desc)
	}
	if title, desc = s.builderDashboardTitles("x", nil, "zh"); title != "x" || desc != "" {
		t.Fatalf("无对象应退回裸名＋空说明: %q / %q", title, desc)
	}
}

func pbItoa(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

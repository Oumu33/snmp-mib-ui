package panelgen

import (
	"encoding/json"
	"strings"
	"testing"
)

// 第四包件一：判型先看基数再看性质。
func TestLayoutForCardinality(t *testing.T) {
	cases := map[int]Layout{0: LayoutSingle, 1: LayoutSingle, 2: LayoutMulti, 8: LayoutMulti, 9: LayoutAggregate, 60: LayoutAggregate}
	for n, want := range cases {
		if got := LayoutFor(n); got != want {
			t.Errorf("基数 %d 应 %s，实得 %s", n, want, got)
		}
	}
}

func TestClassifyNature(t *testing.T) {
	cases := []struct {
		m      MetricInfo
		nature Nature
		unit   string
	}{
		{MetricInfo{Name: "ifHCInOctets", Syntax: "Counter64"}, NatureCounter, "bps"},
		{MetricInfo{Name: "ifInErrors", Syntax: "Counter32"}, NatureCounter, "cps"},
		{MetricInfo{Name: "ifOperStatus", Syntax: "INTEGER", Enum: map[int64]string{1: "up", 2: "down"}}, NatureStatus, ""},
		{MetricInfo{Name: "cpmCPUTotal5minRev", Syntax: "Gauge32", MIBUnit: "percent"}, NaturePercent, "percent"},
		{MetricInfo{Name: "hrStorageSize", Syntax: "Integer32"}, NatureCapacity, "short"},
		{MetricInfo{Name: "entSensorValue", Syntax: "Integer32", MIBUnit: "degrees Celsius"}, NatureGauge, "celsius"},
		{MetricInfo{Name: "sysUpTime", Syntax: "TimeTicks"}, NatureGauge, "s"},
		{MetricInfo{Name: "vm_rows_inserted_total"}, NatureCounter, "cps"},
		{MetricInfo{Name: "process_resident_memory_bytes"}, NatureCapacity, "bytes"},
	}
	for _, c := range cases {
		got := Classify(c.m)
		if got.Nature != c.nature {
			t.Errorf("%s 性质应 %s，实得 %s", c.m.Name, c.nature, got.Nature)
		}
		if c.unit != "" && got.Unit != c.unit {
			t.Errorf("%s 单位应 %s，实得 %s", c.m.Name, c.unit, got.Unit)
		}
	}
	if c := Classify(MetricInfo{Name: "ifHCInOctets", Syntax: "Counter64"}); !c.Bits || !c.Counter {
		t.Error("字节计数器应 rate 且 ×8 出 bps")
	}
	if c := Classify(MetricInfo{Name: "sysUpTime", Syntax: "TimeTicks"}); c.ScaleDiv != 100 {
		t.Error("TimeTicks 应 ÷100 得秒")
	}
}

// 阈值口径（黄/红两档）：CPU 70/85、内存 75/90、温度 50/65°C、存储 75/90、接口利用率 70/90、光功率 -12/-8dBm。
func TestThresholds(t *testing.T) {
	cases := []struct {
		m    MetricInfo
		want [2]float64
	}{
		{MetricInfo{Name: "cpuUsagePercent", MIBUnit: "percent"}, [2]float64{70, 85}},
		{MetricInfo{Name: "memUsagePercent", MIBUnit: "percent"}, [2]float64{75, 90}},
		{MetricInfo{Name: "diskUsagePercent", MIBUnit: "percent"}, [2]float64{75, 90}},
		{MetricInfo{Name: "chassisTemperature", MIBUnit: "celsius"}, [2]float64{50, 65}},
		{MetricInfo{Name: "ifUtilizationPercent", MIBUnit: "percent"}, [2]float64{70, 90}},
		{MetricInfo{Name: "opticalRxPower", MIBUnit: "dBm"}, [2]float64{-12, -8}},
	}
	for _, c := range cases {
		ts := Classify(c.m).Thresholds
		if len(ts) != 2 || ts[0].Value != c.want[0] || ts[1].Value != c.want[1] {
			t.Errorf("%s 阈值应 %v，实得 %+v", c.m.Name, c.want, ts)
		}
	}
	if ts := Classify(MetricInfo{Name: "ifInErrors", Syntax: "Counter32"}).Thresholds; len(ts) != 0 {
		t.Errorf("计数器不设阈值，实得 %+v", ts)
	}
}

// 图型自动配：百分比→仪表、计数器→趋势、容量→大数字卡、状态→色块；聚合形态出三张（大数字＋TopN＋清单）。
func TestPartsByLayoutAndNature(t *testing.T) {
	pct := Classified{Nature: NaturePercent}
	if p := Parts(LayoutSingle, pct, "x", nil); len(p) != 1 || p[0].Viz != VizGauge {
		t.Fatalf("单机百分比应仪表: %+v", p)
	}
	if p := Parts(LayoutMulti, pct, "x", nil); len(p) != 1 || p[0].Viz != VizTimeseries {
		t.Fatalf("多对象百分比应多线同图: %+v", p)
	}
	if p := Parts(LayoutSingle, Classified{Nature: NatureCapacity}, "x", nil); p[0].Viz != VizStat {
		t.Fatalf("容量应大数字卡: %+v", p)
	}
	if p := Parts(LayoutSingle, Classified{Nature: NatureStatus}, "x", nil); p[0].Viz != VizState || !p[0].Instant {
		t.Fatalf("状态量应状态色块（即时值）: %+v", p)
	}
	agg := Parts(LayoutAggregate, Classified{Nature: NatureCounter}, `rate(m[4m])`, nil)
	if len(agg) != 3 || agg[0].Viz != VizStat || agg[1].Viz != VizTimeseries || agg[2].Viz != VizTable {
		t.Fatalf("聚合形态应大数字＋TopN＋清单: %+v", agg)
	}
	if !strings.HasPrefix(agg[0].Expr, "sum(") || !strings.HasPrefix(agg[1].Expr, "topk(10,") {
		t.Fatalf("聚合表达式不对: %+v", agg)
	}
	st := Parts(LayoutAggregate, Classified{Nature: NatureStatus}, "s", map[int64]string{1: "up", 2: "down"})
	if !strings.Contains(st[0].Expr, "!= 1") {
		t.Fatalf("状态量聚合应数非正常个数: %s", st[0].Expr)
	}
}

func TestFacetOf(t *testing.T) {
	cases := map[[2]string]string{
		{"ifHCInOctets", "ifXTable"}:         "interface",
		{"hwEntityTemperature", ""}:                "temperature",
		{"hwOpticalRxPower", ""}:             "optic",
		{"fanSpeed", ""}:                     "fan",
		{"psuStatus", ""}:                    "power",
		{"hrProcessorLoad", "hrProcessorTable"}: "cpu",
		{"hrStorageUsed", "hrStorageTable"}:  "memory",
		{"sysUpTime", ""}:                    "system",
		{"go_goroutines", ""}:                "runtime",
		{"whatever", ""}:                     "other",
	}
	for in, want := range cases {
		if got := FacetOf(in[0], in[1]); got != want {
			t.Errorf("%v 功能面应 %s，实得 %s", in, want, got)
		}
	}
}

func TestObjectLineAndSemantic(t *testing.T) {
	if got := ObjectLine([]string{"a", "b"}, "zh", ""); got != "a、b" {
		t.Errorf("zh 对象行: %s", got)
	}
	if got := ObjectLine([]string{"a", "b", "c", "d"}, "en", ""); got != "4 objects" {
		t.Errorf("en 对象行: %s", got)
	}
	m := MetricInfo{Name: "ifHCInOctets", SemanticZh: "接口入流量"}
	if SemanticName(m, "zh") != "接口入流量" || SemanticName(m, "en") != "ifHCInOctets" {
		t.Error("语义名双轨：中文显中文名、英文回退 MIB 原名")
	}
	if SemanticName(MetricInfo{Name: "fooBar"}, "zh") != "fooBar" {
		t.Error("无映射回退 MIB 原名")
	}
}

func TestAutoPlace(t *testing.T) {
	got := AutoPlace([]GridPos{{W: 12, H: 9}, {W: 6, H: 7}, {W: 12, H: 9}})
	if got[0] != (GridPos{0, 0, 12, 9}) || got[1] != (GridPos{12, 0, 6, 7}) || got[2] != (GridPos{0, 9, 12, 9}) {
		t.Fatalf("顺排不对: %+v", got)
	}
}

// 下发看板：gridPos 原样、editable=true、数据源 uid 绑定、状态色块未知灰、
// 看板说明带对象清单（裁决③）、趋势图例带统计列（差距 18 对齐）。
func TestBuildBuilderDashboard(t *testing.T) {
	d := BuildBuilderDashboard("t", "对象清单：sw-1、sw-2", "mibui-build-1", "ds-1", 39, []BuilderPanel{
		{Title: "接口入流量", ObjectLine: "sw-1、sw-2", Viz: VizTimeseries, PromQL: "q1", Unit: "bps", GridPos: GridPos{3, 4, 10, 9}},
		{Title: "CPU", Viz: VizGauge, PromQL: "q2", Unit: "percent", Thresholds: []Threshold{{80, "red"}}, GridPos: GridPos{0, 0, 6, 7}},
		{Title: "接口状态", Viz: VizState, PromQL: "q3", Enum: map[int64]string{1: "up", 2: "down", 7: "lowerLayerDown"}, GridPos: GridPos{0, 9, 12, 7}},
	})
	if d["editable"] != true {
		t.Fatal("下发看板不许锁死（editable=true）")
	}
	if d["description"] != "对象清单：sw-1、sw-2" {
		t.Fatalf("看板说明应带对象清单（裁决③）: %v", d["description"])
	}
	b, _ := json.Marshal(d)
	if !strings.Contains(string(b), `"calcs":["max","min","lastNotNull","mean"]`) {
		t.Fatal("趋势图例应带统计列 最大/最小/当前/平均（基准一.7）")
	}
	if d["editable"] != true {
		t.Fatal("下发看板不许锁死（editable=true）")
	}
	var back struct {
		Panels []struct {
			Type       string         `json:"type"`
			GridPos    GridPos        `json:"gridPos"`
			Datasource map[string]any `json:"datasource"`
			FieldConfig struct {
				Defaults map[string]any `json:"defaults"`
			} `json:"fieldConfig"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if back.Panels[0].GridPos != (GridPos{3, 4, 10, 9}) {
		t.Fatalf("gridPos 应原样下发: %+v", back.Panels[0].GridPos)
	}
	for i, p := range back.Panels {
		if p.Datasource["uid"] != "ds-1" {
			t.Fatalf("第 %d 张数据源 uid 未绑定", i+1)
		}
	}
	if back.Panels[2].Type != "stat" {
		t.Fatalf("状态色块在 Grafana 侧为 stat+值映射，实得 %s", back.Panels[2].Type)
	}
	s := string(b)
	if !strings.Contains(s, `"lowerLayerDown"`) || !strings.Contains(s, "#8c8c99") {
		t.Fatal("状态映射应含登记值，未判定值与缺省色为灰（不涂绿）")
	}
}

//  往返测试（件一·6）：x=0/y=0 面板下发 Grafana 的 gridPos 四字段齐全不缺键
// （compose 缺省位即左上角；下发侧键名按 Grafana 标准 gridPos，与定义 JSON 的 grid_pos 分轨）。
func TestBuildBuilderDashboardGridPosZeroXY(t *testing.T) {
	d := BuildBuilderDashboard("t", "", "mibui-build-1", "ds-1", 39, []BuilderPanel{
		{Title: "左上角", ObjectLine: "sw-1", Viz: VizTimeseries, PromQL: "q1", GridPos: GridPos{0, 0, 12, 9}},
	})
	b, _ := json.Marshal(d)
	var back struct {
		Panels []struct {
			GridPos map[string]int `json:"gridPos"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	gp := back.Panels[0].GridPos
	for _, k := range []string{"x", "y", "w", "h"} {
		if _, ok := gp[k]; !ok {
			t.Fatalf("下发 JSON gridPos 缺 %s 键（D5 同类缺键）: %s", k, b)
		}
	}
	if gp["x"] != 0 || gp["y"] != 0 || gp["w"] != 12 || gp["h"] != 9 {
		t.Fatalf("下发 gridPos 值应原样: %+v", gp)
	}
}

// ---------- 件一·8 下发标题四条（2026-11-27 用户裁决） ----------

// 裁决①②：多对象标题=语义名裸放（对象名不进标题，归图例与说明）；单对象拼「语义名 · 对象名」
// 语义名在前，超长先吃对象名尾；语义名任何情况下不截断（死规则）。
func TestDispatchTitle(t *testing.T) {
	if got := DispatchTitle("接口入流量", "dev-a、dev-b", false); got != "接口入流量" {
		t.Fatalf("多对象标题应只放语义名，实得 %q", got)
	}
	if got := DispatchTitle("接口入流量", "dev-a", true); got != "接口入流量 · dev-a" {
		t.Fatalf("单对象标题应「语义名 · 对象名」，实得 %q", got)
	}
	long := strings.Repeat("x", 100)
	got := DispatchTitle("接口入流量", long, true)
	if runeLen(got) != TitleMaxRunes || !strings.HasPrefix(got, "接口入流量 · ") || !strings.HasSuffix(got, "…") {
		t.Fatalf("超长应先吃对象名尾: %q", got)
	}
	if got := DispatchTitle(long, "dev-a", true); got != long {
		t.Fatalf("语义名超上限应原样整出（永不截断），实得 %q", got)
	}
	if got := DispatchTitle("接口入流量", "", true); got != "接口入流量" {
		t.Fatalf("无对象名应退回语义名，实得 %q", got)
	}
}

// 裁决③：看板标题带对象清单短形、说明带全列清单；超长吃清单尾；无对象退回裸名。
func TestDashboardTitle(t *testing.T) {
	names := []string{"dev-a", "dev-b", "dev-c"}
	if got := DashboardTitle("核心交换机组", names, "zh", "台设备"); got != "核心交换机组（dev-a、dev-b、dev-c）" {
		t.Fatalf("看板标题应带清单: %q", got)
	}
	if got := DashboardTitle("全网设备", []string{"d1", "d2", "d3", "d4"}, "zh", "台设备"); got != "全网设备（4 台设备）" {
		t.Fatalf(">3 个应写「N 台设备」: %q", got)
	}
	if got := DashboardTitle("fleet", []string{"d1", "d2"}, "en", ""); got != "fleet (d1, d2)" {
		t.Fatalf("en 括号口径不对: %q", got)
	}
	if got := DashboardTitle("x", nil, "zh", ""); got != "x" {
		t.Fatalf("无对象退回裸名: %q", got)
	}
	long := strings.Repeat("长", 80)
	if got := DashboardTitle(long, names, "zh", ""); got != long {
		t.Fatalf("构建名超上限应原样整出、清单让位: %q", got)
	}
}

func TestDashboardObjectDesc(t *testing.T) {
	if got := DashboardObjectDesc([]string{"dev-a", "dev-b"}, "zh"); got != "对象清单：dev-a、dev-b" {
		t.Fatalf("zh 说明: %q", got)
	}
	if got := DashboardObjectDesc([]string{"dev-a"}, "en"); got != "Objects: dev-a" {
		t.Fatalf("en 说明: %q", got)
	}
	if got := DashboardObjectDesc(nil, "zh"); got != "" {
		t.Fatalf("无对象说明应空: %q", got)
	}
}

// 样例生成（件一·8 报告实测样例，go test -run TestTitleSamples -v 取输出）。
func TestTitleSamples(t *testing.T) {
	m := MetricInfo{Name: "ifHCInOctets", SemanticZh: "接口入流量", SemanticEn: "Interface in traffic"}
	t.Logf("样例1（裁决①多对象面板标题 zh）: %q", DispatchTitle(SemanticName(m, "zh"), "core-sw-1、core-sw-2、agg-sw-3", false))
	t.Logf("样例1（裁决①多对象面板标题 en）: %q", DispatchTitle(SemanticName(m, "en"), "core-sw-1, core-sw-2, agg-sw-3", false))
	t.Logf("样例2（裁决②单对象面板标题 zh）: %q", DispatchTitle(SemanticName(m, "zh"), "core-sw-1", true))
	t.Logf("样例2（裁决②超长吃对象名尾 zh）: %q", DispatchTitle(SemanticName(m, "zh"), strings.Repeat("edge-branch-", 8), true))
	t.Logf("样例3（裁决③看板标题 zh）:        %q", DashboardTitle("核心交换机组", []string{"core-sw-1", "core-sw-2", "agg-sw-3"}, "zh", "台设备"))
	t.Logf("样例3（裁决③看板标题 en）:        %q", DashboardTitle("Core switching", []string{"core-sw-1", "core-sw-2"}, "en", ""))
	t.Logf("样例3（裁决③看板说明 zh）:        %q", DashboardObjectDesc([]string{"core-sw-1", "core-sw-2", "agg-sw-3"}, "zh"))
	// 裁决④样例：平台预览两行制（对象名＋语义名两行）由 PanelDef.ObjectZh/SemanticZh 承载，
	// 与下发标题分轨——下发标题（DispatchTitle）不回写 Semantic 字段，预览口径零改动。
	names := []string{"core-sw-1", "core-sw-2", "agg-sw-3"}
	t.Logf("样例4（裁决④预览两行制 zh）: 第一行对象名=%q ／ 第二行语义名=%q（下发标题另见样例1/2，预览不改）",
		ObjectLine(names, "zh", "台设备"), SemanticName(m, "zh"))
}

// 清单表单位按列角色分流：单位只许套数值列（Value），标签/ID 列不许带——
// defaults 全局单位会被 Grafana 套到数值型标签列（曾现「10 dbm/32 dbm」）。
func TestBuilderDashboardTableUnitOnlyOnValue(t *testing.T) {
	d := BuildBuilderDashboard("t", "", "mibui-build-x", "ds-1", 39, []BuilderPanel{
		{Title: "清单", Viz: VizTable, PromQL: "q1", Unit: "dBm", GridPos: GridPos{0, 0, 12, 8}},
		{Title: "趋势", Viz: VizTimeseries, PromQL: "q2", Unit: "dBm", GridPos: GridPos{0, 8, 12, 8}},
	})
	b, _ := json.Marshal(d)
	var back struct {
		Panels []struct {
			Type        string `json:"type"`
			FieldConfig struct {
				Defaults  map[string]any   `json:"defaults"`
				Overrides []map[string]any `json:"overrides"`
			} `json:"fieldConfig"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	tbl := back.Panels[0]
	if _, has := tbl.FieldConfig.Defaults["unit"]; has {
		t.Fatal("清单表 defaults 不许带全局单位（会套到标签/ID 列）")
	}
	if len(tbl.FieldConfig.Overrides) != 1 {
		t.Fatalf("清单表应恰一条 byName 单位 override，实得 %d", len(tbl.FieldConfig.Overrides))
	}
	ov := tbl.FieldConfig.Overrides[0]
	m, _ := ov["matcher"].(map[string]any)
	if m["options"] != "Value" {
		t.Fatalf("单位 override 应只命中 Value 列，实得 %v", m["options"])
	}
	props, _ := ov["properties"].([]any)
	if len(props) != 1 {
		t.Fatalf("单位 override 应恰一条属性，实得 %v", props)
	}
	p0, _ := props[0].(map[string]any)
	if p0["id"] != "unit" || p0["value"] != "dBm" {
		t.Fatalf("Value 列单位应为 dBm，实得 %v", p0)
	}
	if back.Panels[1].FieldConfig.Defaults["unit"] != "dBm" {
		t.Fatal("非清单面板 defaults 单位应保留")
	}
}

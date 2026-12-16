package panelgen

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

//  状态集（StateSet）渲染修复：builder v2 链的状态分片与下发 fieldConfig
// 按状态集口径。状态集形态（panelgen.go:53）：状态名在同名标签里、当前状态行值=1、
// 其余状态指示序列值=0——查询须 ==1 过滤；数值枚举映射会把「1」全映射成正常名绿、
// 0 值行落 Grafana 默认绿（ 实测整墙假绿的根源）。
//  着色改由 defaults 层承载（build-15 活图实证 byRegexp 按名 override 按字段名
// 匹配永远命不中、全墙落灰）：墙/状态色块表达式折算枚举值（StateSetWallExpr），
// defaults 值映射按枚举值给 名＋色（stateSetEnumMappings，stateColor 权威），
// 不再发任何 override；清单与异常数两片活验口径逐字不动。

// StateSetAbnormalExpr 定版形态：当前状态（==1）且状态名∉正常名集的对象数。
func TestStateSetAbnormalExpr(t *testing.T) {
	m, ok := Lookup("hh3cDevMFanStatus")
	if !ok || !m.StateSet {
		t.Fatal("hh3cDevMFanStatus 应为登记的状态集条目")
	}
	// 正常态名（active）按名负则过滤：==1 只留当前状态行、!~ 把当前状态≠正常态的对象留下。
	want := `count(hh3cDevMFanStatus{device_id="33",hh3cDevMFanStatus!~"active"} == 1) or vector(0)`
	if got := StateSetAbnormalExpr("hh3cDevMFanStatus", `device_id="33"`, m.Enum); got != want {
		t.Fatalf("状态集异常数形态不符：\n got  %s\n want %s", got, want)
	}
	// 枚举无正常值（hh3cStackTopology chain/ring）：退化为数当前状态行（对象总数），
	// 与普通枚举 count(expr) 兜底同位。
	m2, ok2 := Lookup("hh3cStackTopology")
	if !ok2 || !m2.StateSet {
		t.Fatal("hh3cStackTopology 应为登记的状态集条目")
	}
	want2 := `count(hh3cStackTopology{device_id="33"} == 1) or vector(0)`
	if got := StateSetAbnormalExpr("hh3cStackTopology", `device_id="33"`, m2.Enum); got != want2 {
		t.Fatalf("无正常值状态集异常数形态不符：\n got  %s\n want %s", got, want2)
	}
}

// StateSetParts 三形态路由与表达式（ 改墙/色块表达式）：异常数卡按名现拼；
// 清单逐字沿用 ==1 全量行表达式（活验口径）；墙/状态色块用折算枚举值表达式（wallExpr）。
func TestStateSetParts(t *testing.T) {
	m, _ := Lookup("hh3cDevMFanStatus")
	expr := `label_replace(hh3cDevMFanStatus{device_id="33"} == 1, "obj", "simh3c1", "device_id", "33")`
	wallExpr := StateSetWallExpr(m.Symbol, `device_id="33"`, m.Enum)
	// 单对象：状态色块（即时值），表达式=折算枚举值
	parts := StateSetParts(LayoutSingle, expr, wallExpr, m.Symbol, `device_id="33"`, m.Enum)
	if len(parts) != 1 || parts[0].Viz != VizState || !parts[0].Instant {
		t.Fatalf("单对象状态集应状态色块（即时值）: %+v", parts)
	}
	if parts[0].Expr != wallExpr {
		t.Fatalf("单对象状态色块应取折算枚举值表达式: %s", parts[0].Expr)
	}
	// 多对象（2–8）：状态墙（范围查询），表达式=折算枚举值
	parts = StateSetParts(LayoutMulti, expr, wallExpr, m.Symbol, `device_id="33"`, m.Enum)
	if len(parts) != 1 || parts[0].Viz != VizStateTimeline || parts[0].Instant {
		t.Fatalf("多对象状态集应状态墙（范围查询）: %+v", parts)
	}
	if parts[0].Expr != wallExpr {
		t.Fatalf("多对象状态墙应取折算枚举值表达式: %s", parts[0].Expr)
	}
	// 聚合（>8 对象）：异常数卡＋状态墙＋清单表
	parts = StateSetParts(LayoutAggregate, expr, wallExpr, m.Symbol, `device_id="33"`, m.Enum)
	if len(parts) != 3 ||
		parts[0].Part != "agg" || parts[0].Viz != VizStat ||
		parts[1].Part != "wall" || parts[1].Viz != VizStateTimeline || parts[1].Instant {
		t.Fatalf("聚合状态集应异常数卡＋状态墙＋清单: %+v %+v %+v", parts[0], parts[1], parts[2])
	}
	// 清单逐字沿用 ==1 表达式（活验口径不许动）；墙取折算枚举值表达式
	if parts[2].Expr != expr {
		t.Fatalf("清单应逐字沿用 ==1 表达式（活验口径）: %s", parts[2].Expr)
	}
	if parts[1].Expr != wallExpr {
		t.Fatalf("状态墙应取折算枚举值表达式: %s", parts[1].Expr)
	}
	if parts[0].Expr != `count(hh3cDevMFanStatus{device_id="33",hh3cDevMFanStatus!~"active"} == 1) or vector(0)` {
		t.Fatalf("异常数卡形态不符: %s", parts[0].Expr)
	}
	if parts[2].Viz != VizTable || !parts[2].Instant {
		t.Fatalf("清单应即时表格: %+v", parts[2])
	}
}

// StateSetWallExpr 定版形态：逐登记状态一项精确匹配项——
// `(<sym>{<sel>, <sym>="状态名"} == 1) * <枚举值>`，按枚举值升序、同名去重，or 并集；
// 未登记状态名无项（不生成序列）。折算后 defaults 值映射按枚举值给名色有数可命中。
func TestStateSetWallExpr(t *testing.T) {
	m, ok := Lookup("hh3cDevMFanStatus")
	if !ok || !m.StateSet {
		t.Fatal("hh3cDevMFanStatus 应为登记的状态集条目")
	}
	want := `(hh3cDevMFanStatus{device_id="33",hh3cDevMFanStatus="active"} == 1) * 1` +
		` or (hh3cDevMFanStatus{device_id="33",hh3cDevMFanStatus="deactive"} == 1) * 2` +
		` or (hh3cDevMFanStatus{device_id="33",hh3cDevMFanStatus="not-install"} == 1) * 3` +
		` or (hh3cDevMFanStatus{device_id="33",hh3cDevMFanStatus="unsupport"} == 1) * 4`
	if got := StateSetWallExpr("hh3cDevMFanStatus", `device_id="33"`, m.Enum); got != want {
		t.Fatalf("状态墙折算形态不符：\n got  %s\n want %s", got, want)
	}
	// 枚举值稀疏（hh3cEntityExtErrorStatus 1..5,11,21..91）：项与映射按登记枚举值原样折算
	m2, ok2 := Lookup("hh3cEntityExtErrorStatus")
	if !ok2 || !m2.StateSet {
		t.Fatal("hh3cEntityExtErrorStatus 应为登记的状态集条目")
	}
	got2 := StateSetWallExpr("hh3cEntityExtErrorStatus", `device_id="33"`, m2.Enum)
	if !strings.Contains(got2, `hh3cEntityExtErrorStatus{device_id="33",hh3cEntityExtErrorStatus="normal"} == 1) * 2`) ||
		!strings.Contains(got2, `hh3cEntityExtErrorStatus{device_id="33",hh3cEntityExtErrorStatus="fanError"} == 1) * 41`) ||
		!strings.Contains(got2, `hh3cEntityExtErrorStatus{device_id="33",hh3cEntityExtErrorStatus="notSupported"} == 1) * 1`) {
		t.Fatalf("稀疏枚举应按登记值原样折算: %s", got2)
	}
	// 无正常值的状态集（hh3cStackTopology chain/ring）同机制，不依赖 okEnumValue
	m3, ok3 := Lookup("hh3cStackTopology")
	if !ok3 || !m3.StateSet {
		t.Fatal("hh3cStackTopology 应为登记的状态集条目")
	}
	want3 := `(hh3cStackTopology{device_id="33",hh3cStackTopology="chain"} == 1) * 1` +
		` or (hh3cStackTopology{device_id="33",hh3cStackTopology="ring"} == 1) * 2`
	if got := StateSetWallExpr("hh3cStackTopology", `device_id="33"`, m3.Enum); got != want3 {
		t.Fatalf("无正常值状态集折算形态不符：\n got  %s\n want %s", got, want3)
	}
}

// fieldConfig defaults 层承载着色：状态墙/状态色块值已折算成登记枚举值，
// defaults 值映射按枚举值给 名＋色（stateColor 权威：active 绿/deactive 红/
// not-install·unsupport 灰，与 grafana.go 品牌路 fieldConfigFor 状态集分支同一名色源）；
// 不许再发任何 override（旧 byRegexp 按名 override 按字段名匹配命不中——build-15 活图
// 全灰实证）；fixed 灰兜底保留（未登记值不落 Grafana 默认绿——红线）；不带阈值台阶。
// 非 StateSet 对照：状态墙保持数值枚举映射旧口径逐字不变。
func TestStateSetDashboardFieldConfig(t *testing.T) {
	m, _ := Lookup("hh3cDevMFanStatus")
	d := BuildBuilderDashboard("t", "", "uid1", "ds1", 41, []BuilderPanel{
		{Title: "风扇状态 · 状态墙", Viz: VizStateTimeline, PromQL: StateSetWallExpr(m.Symbol, `device_id="33"`, m.Enum),
			Legend: "{{obj}} {{hh3cDevMFanNum}} {{hh3cDevMFanStatus}}", Enum: m.Enum, StateSet: true},
		{Title: "风扇状态", Viz: VizState, PromQL: StateSetWallExpr(m.Symbol, `device_id="33"`, m.Enum),
			Legend: "{{hh3cDevMFanStatus}}", Enum: m.Enum, StateSet: true},
		// 非 StateSet 对照：状态墙保持数值枚举映射旧口径
		{Title: "接口状态 · 状态墙", Viz: VizStateTimeline, PromQL: "ifOperStatus{x}",
			Legend: "{{ifName}}", Enum: map[int64]string{1: "up", 2: "down"}},
	})
	b, _ := json.Marshal(d)
	var back struct {
		Panels []struct {
			Title       string `json:"title"`
			Type        string `json:"type"`
			FieldConfig struct {
				Defaults  map[string]any   `json:"defaults"`
				Overrides []map[string]any `json:"overrides"`
			} `json:"fieldConfig"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.Panels) != 3 {
		t.Fatalf("应 3 张面板，得 %d", len(back.Panels))
	}
	wall := back.Panels[0]
	card := back.Panels[1]
	ctrl := back.Panels[2]
	if wall.Type != "state-timeline" || ctrl.Type != "state-timeline" || card.Type != "stat" {
		t.Fatalf("面板类型不对: %s / %s / %s", wall.Type, card.Type, ctrl.Type)
	}
	// 下发 target 表达式应为折算枚举值形态（StateSetWallExpr 产物随定义走）
	wallExpr := StateSetWallExpr(m.Symbol, `device_id="33"`, m.Enum)
	if wall.Targets[0].Expr != wallExpr {
		t.Fatalf("状态墙下发表达式应为折算形态: %s", wall.Targets[0].Expr)
	}

	// 状态墙：defaults 值映射按登记枚举值给 名＋色（着色全在 defaults 层），不发 override
	base, _ := wall.FieldConfig.Defaults["mappings"].([]any)
	if len(base) != 1 || base[0].(map[string]any)["type"] != "value" {
		t.Fatalf("状态集状态墙应带单组 value 值映射: %v", wall.FieldConfig.Defaults["mappings"])
	}
	baseOpts := base[0].(map[string]any)["options"].(map[string]any)
	wantOpts := map[string][2]string{
		"1": {"active", "green"},
		"2": {"deactive", "red"},
		"3": {"not-install", "gray"},
		"4": {"unsupport", "gray"},
	}
	if len(baseOpts) != len(wantOpts) {
		t.Fatalf("值映射应逐登记状态一条，得 %d: %v", len(baseOpts), baseOpts)
	}
	for k, wc := range wantOpts {
		o, ok := baseOpts[k].(map[string]any)
		if !ok || o["text"] != wc[0] || o["color"] != wc[1] {
			t.Errorf("值映射 %s 应 名=%s 色=%s: %v", k, wc[0], wc[1], o)
		}
	}
	if _, has := wall.FieldConfig.Defaults["thresholds"]; has {
		t.Fatalf("状态集状态墙不许带阈值台阶（透明兜底会把未登记行吞成不可见）: %v", wall.FieldConfig.Defaults["thresholds"])
	}
	if !reflect.DeepEqual(wall.FieldConfig.Defaults["color"], map[string]any{"mode": "fixed", "fixedColor": "#8c8c99"}) {
		t.Fatalf("状态集状态墙基底应中性灰（映射未命中的兜底，未知不涂绿）: %v", wall.FieldConfig.Defaults["color"])
	}
	if len(wall.FieldConfig.Overrides) != 0 {
		t.Fatalf("状态集状态墙不许带 override（旧 byRegexp 按名着色已废，着色全由 defaults 承载）: %v", wall.FieldConfig.Overrides)
	}
	// 每条登记状态都有数可映射：表达式折算项与映射键一一对应（值=枚举值）
	for _, k := range []string{"1", "2", "3", "4"} {
		if !strings.Contains(wall.Targets[0].Expr, `hh3cDevMFanStatus="`) || !strings.Contains(wall.Targets[0].Expr, ") * "+k) {
			t.Errorf("状态墙表达式应把状态折算到枚举值 %s（映射键可命中）: %s", k, wall.Targets[0].Expr)
		}
	}

	// 状态色块（单对象）：同机制——defaults 值映射按枚举值给名色、无 override
	cardBase, _ := card.FieldConfig.Defaults["mappings"].([]any)
	if len(cardBase) != 1 || cardBase[0].(map[string]any)["type"] != "value" {
		t.Fatalf("状态集状态色块应带按枚举值名色映射: %v", card.FieldConfig.Defaults["mappings"])
	}
	cardOpts := cardBase[0].(map[string]any)["options"].(map[string]any)
	for k, wc := range wantOpts {
		o, ok := cardOpts[k].(map[string]any)
		if !ok || o["text"] != wc[0] || o["color"] != wc[1] {
			t.Errorf("色块值映射 %s 应 名=%s 色=%s: %v", k, wc[0], wc[1], o)
		}
	}
	if len(card.FieldConfig.Overrides) != 0 {
		t.Fatalf("状态集状态色块不许带 override: %v", card.FieldConfig.Overrides)
	}

	// 非 StateSet 对照：状态墙保持数值枚举映射（text=up/down），不带按名 override
	if _, has := ctrl.FieldConfig.Defaults["mappings"]; !has {
		t.Fatal("非状态集状态墙应保留数值枚举映射（旧口径逐字不变）")
	}
	if len(ctrl.FieldConfig.Overrides) != 0 {
		t.Fatalf("非状态集状态墙不应带按名 override: %v", ctrl.FieldConfig.Overrides)
	}
}

// 清单按状态集口径（对象＋状态名，与 grafana.go:311 对齐）：organize 隐 Value/Time/
// 簿记标签、索引列置首、状态列改显「状态」（grafana.go:311 renameByName 同口径）；
// 不按 Value 排序、单位不发 Value override。
// 非 StateSet 清单对照：旧口径逐字不变（Value 保留、按 Value 降序、单位 override）。
func TestStateSetListOrganize(t *testing.T) {
	d := BuildBuilderDashboard("t", "", "uid1", "ds1", 41, []BuilderPanel{
		{Title: "风扇状态 · 清单", Viz: VizTable, PromQL: `hh3cDevMFanStatus{device_id="33"} == 1`,
			Unit: "short", StateSet: true, Symbol: "hh3cDevMFanStatus", IndexLabel: "hh3cDevMFanNum"},
		{Title: "清单", Viz: VizTable, PromQL: "sort_desc(q)", Unit: "dBm"},
	})
	raw, _ := json.Marshal(d)
	var back struct {
		Panels []struct {
			Title           string           `json:"title"`
			Transformations []map[string]any `json:"transformations"`
			Options         map[string]any   `json:"options"`
			FieldConfig     struct {
				Defaults  map[string]any   `json:"defaults"`
				Overrides []map[string]any `json:"overrides"`
			} `json:"fieldConfig"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	ss := back.Panels[0]
	if len(ss.Transformations) != 1 || ss.Transformations[0]["id"] != "organize" {
		t.Fatalf("状态集清单应 organize 变换: %+v", ss.Transformations)
	}
	opts := ss.Transformations[0]["options"].(map[string]any)
	excl := opts["excludeByName"].(map[string]any)
	for _, k := range []string{"__name__", "collector_instance", "device_id", "device_name", "instance", "job", "module", "Time", "Value"} {
		if excl[k] != true {
			t.Errorf("状态集清单应隐 %s", k)
		}
	}
	idx := opts["indexByName"].(map[string]any)
	if idx["hh3cDevMFanNum"] != float64(0) {
		t.Fatalf("索引列 hh3cDevMFanNum 应置首: %v", idx)
	}
	rename := opts["renameByName"].(map[string]any)
	if rename["hh3cDevMFanStatus"] != "状态" {
		t.Fatalf("状态列应改显「状态」（grafana.go:311 同口径）: %v", rename)
	}
	if _, has := ss.Options["sortBy"]; has {
		t.Fatal("状态集清单无 Value 列，不许按 Value 排序")
	}
	if _, has := ss.FieldConfig.Defaults["unit"]; has {
		t.Fatal("状态集清单 defaults 不许带全局单位")
	}
	if len(ss.FieldConfig.Overrides) != 0 {
		t.Fatalf("状态集清单 Value 列被隐藏，不应发单位 override: %v", ss.FieldConfig.Overrides)
	}

	// 非 StateSet 对照：旧口径逐字不变
	plain := back.Panels[1]
	if len(plain.Transformations) != 0 {
		t.Fatalf("非状态集清单不应带 organize 变换: %+v", plain.Transformations)
	}
	if _, has := plain.Options["sortBy"]; !has {
		t.Fatal("非状态集清单应保留按 Value 降序（旧口径）")
	}
	if len(plain.FieldConfig.Overrides) != 1 {
		t.Fatalf("非状态集清单应保留 Value 列单位 override: %v", plain.FieldConfig.Overrides)
	}
	if plain.FieldConfig.Defaults["unit"] != nil {
		t.Fatal("非状态集清单 defaults 单位应已移除（移到 Value override）")
	}
}

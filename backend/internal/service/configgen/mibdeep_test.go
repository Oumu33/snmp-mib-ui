package configgen

import "testing"

// ① 覆盖显形：总数与模块和一致、缺口清单与计数一致。
func TestSemanticCoverageConsistency(t *testing.T) {
	rep := SemanticCoverage()
	if rep.Total.Total == 0 {
		t.Fatal("登记表为空？覆盖报告总数为 0")
	}
	sum := 0
	for _, m := range rep.Modules {
		sum += m.Total
		if m.Covered > m.Total {
			t.Errorf("模块 %s covered>total", m.Module)
		}
	}
	if sum != rep.Total.Total {
		t.Errorf("模块和 %d != 总数 %d", sum, rep.Total.Total)
	}
	gapObjs := rep.Total.Total - rep.Total.Covered
	if len(rep.Gaps) != gapObjs {
		t.Errorf("缺口清单 %d 条 != 未覆盖对象 %d", len(rep.Gaps), gapObjs)
	}
	for _, g := range rep.Gaps {
		if len(g.Missing) == 0 || g.OID == "" || g.Module == "" {
			t.Errorf("缺口条目不完整: %+v", g)
		}
	}
	t.Logf("覆盖: 总%d 已覆盖%d 缺Unit%d 缺Help%d enum缺值%d OctetString%d",
		rep.Total.Total, rep.Total.Covered, rep.Total.MissingUnit,
		rep.Total.MissingHelp, rep.Total.EnumMissingVals, rep.Total.OctetString)
	for _, g := range rep.Gaps {
		t.Logf("gap %s %s %s %v", g.Module, g.Name, g.Type, g.Missing)
	}
}

func TestSemanticMissing(t *testing.T) {
	cases := []struct {
		typ, unit, help string
		ev              map[int]string
		want            int
	}{
		{"gauge", "bps", "x", nil, 0},
		{"gauge", "", "x", nil, 1},
		{"counter", "", "", nil, 2},
		{"enum", "", "x", map[int]string{1: "up"}, 0},
		{"enum", "", "x", nil, 1},
		{"OctetString", "", "x", nil, 0},
		{"OctetString", "", "", nil, 1},
	}
	for _, c := range cases {
		if got := semanticMissing(c.typ, c.unit, c.help, c.ev); len(got) != c.want {
			t.Errorf("semanticMissing(%s,%q,%q)=%v want %d 项", c.typ, c.unit, c.help, got, c.want)
		}
	}
}

// ② 索引解析：ifXTable 单段 ifIndex + lookup 口名 OID。
func TestResolveTableIndexIfX(t *testing.T) {
	res := ResolveTableIndex("1.3.6.1.2.1.31.1.1", []int{3})
	if !res.Resolved || res.TableName != "ifXTable" {
		t.Fatalf("解析失败: %+v", res)
	}
	if len(res.Segments) != 1 || res.Segments[0].Name != "ifIndex" || res.Segments[0].Display != "ifIndex=3" {
		t.Errorf("段解析错: %+v", res.Segments)
	}
	found := false
	for _, u := range res.Segments[0].LookupOIDs {
		if u == "1.3.6.1.2.1.31.1.1.1.1.3" { // ifName.3
			found = true
		}
	}
	if !found {
		t.Errorf("lookup OID 缺 ifName.3: %v", res.Segments[0].LookupOIDs)
	}
}

func TestResolveTableIndexUnknownAndOverflow(t *testing.T) {
	// 未登记表：unknown 显形不猜
	res := ResolveTableIndex("1.3.6.1.4.1.99999.1", []int{1, 2})
	if res.Resolved || len(res.Segments) != 1 || !res.Segments[0].Unknown {
		t.Errorf("未登记表应 unknown: %+v", res)
	}
	// 段数多出：显形不吞
	res = ResolveTableIndex("1.3.6.1.2.1.31.1.1", []int{3, 9})
	if res.Resolved || res.Note == "" {
		t.Errorf("多出段应显形: %+v", res)
	}
	// 段数不足
	res = ResolveTableIndex("1.3.6.1.2.1.31.1.1", []int{})
	if res.Resolved || !res.Segments[0].Unknown {
		t.Errorf("段数不足应 unknown: %+v", res)
	}
}

func TestDecodeOctets(t *testing.T) {
	if got := decodeOctets([]int{0x00, 0x1a, 0x2b, 0x3c, 0x4d, 0x5e}, "PhysAddress"); got != "00:1a:2b:3c:4d:5e" {
		t.Errorf("MAC 解码: %s", got)
	}
	if got := decodeOctets([]int{'G', 'E', '0', '/', '1'}, "OctetString"); got != "GE0/1" {
		t.Errorf("字符串解码: %s", got)
	}
	if got := decodeOctets([]int{1, 2, 300}, "OctetString"); got != "1.2.300" {
		t.Errorf("不可打印原样: %s", got)
	}
}

// ③ 漂移 diff 全类变化。
func TestDiffDrift(t *testing.T) {
	before := []DriftObject{
		{OID: "1.1", Name: "a", Type: "gauge", Unit: "bps"},
		{OID: "1.2", Name: "b", Type: "enum", EnumValues: map[int]string{1: "up"}},
		{OID: "1.3", Name: "c", Type: "counter"},
		{OID: "1.4", Name: "d", Type: "gauge", Unit: "W"},
	}
	after := []DriftObject{
		{OID: "1.1", Name: "a", Type: "counter", Unit: "bps"},                      // type_changed high
		{OID: "1.2", Name: "b", Type: "enum", EnumValues: map[int]string{1: "on"}}, // enum_changed high
		{OID: "1.4", Name: "d2", Type: "gauge", Unit: "kW"},                        // unit+name low
		{OID: "1.5", Name: "e", Type: "gauge"},                                     // added
		// 1.3 removed
	}
	rep := DiffDrift(before, after)
	if rep.Added != 1 || rep.Removed != 1 || rep.TypeChanged != 1 || rep.EnumChanged != 1 ||
		rep.UnitChanged != 1 || rep.NameChanged != 1 || rep.High != 2 {
		t.Errorf("漂移计数错: %+v", rep)
	}
	// 无变化
	if rep2 := DiffDrift(before, before); len(rep2.Changes) != 0 {
		t.Errorf("同清单应零漂移: %+v", rep2)
	}
	// 空对空
	if rep3 := DiffDrift(nil, nil); len(rep3.Changes) != 0 {
		t.Errorf("空清单应零漂移")
	}
}

// ④ 代价预估：标量/表列合并/未知/压力等级。
func TestEstimateSelectionCost(t *testing.T) {
	// 标量 sysUpTime
	rep := EstimateSelectionCost(SelectionCostRequest{OIDs: []string{"1.3.6.1.2.1.1.3"}})
	if rep.PDUsPerRound != 1 || rep.Pressure != "low" || rep.Items[0].Kind != "scalar_get" {
		t.Errorf("标量代价错: %+v", rep)
	}
	// 同表两列合并 walk：ifHCInOctets + ifHCOutOctets，48 行 → 5 PDU
	rep = EstimateSelectionCost(SelectionCostRequest{OIDs: []string{
		"1.3.6.1.2.1.31.1.1.1.6", "1.3.6.1.2.1.31.1.1.1.10"}})
	if rep.PDUsPerRound != 5 {
		t.Errorf("同表合并 walk PDU 应 5，得 %d (%+v)", rep.PDUsPerRound, rep.Items)
	}
	if rep.Items[1].PDUs != 0 {
		t.Errorf("第二列不应再计 PDU: %+v", rep.Items[1])
	}
	// 未知 OID 显形警告
	rep = EstimateSelectionCost(SelectionCostRequest{OIDs: []string{"1.3.6.1.4.1.99999.1.1"}})
	if rep.Items[0].Kind != "unknown" || len(rep.Warnings) == 0 {
		t.Errorf("未知 OID 应警告: %+v", rep)
	}
	// 行数覆盖推高压力：接口表 3000 行 → 300 PDU high + 大表警告
	rep = EstimateSelectionCost(SelectionCostRequest{
		OIDs:         []string{"1.3.6.1.2.1.31.1.1"},
		RowEstimates: map[string]int{"1.3.6.1.2.1.31.1.1": 3000},
		DeviceCount:  10, IntervalSec: 60,
	})
	if rep.Pressure != "high" || rep.RequestsPerMin != 3000 {
		t.Errorf("高压力判定错: pressure=%s rpm=%v", rep.Pressure, rep.RequestsPerMin)
	}
	if len(rep.Warnings) == 0 {
		t.Error("大表全勾应警告")
	}
	// 缺省设备数/周期
	rep = EstimateSelectionCost(SelectionCostRequest{})
	if rep.DeviceCount != 1 || rep.IntervalSec != 60 || rep.PDUsPerRound != 0 {
		t.Errorf("缺省值错: %+v", rep)
	}
}

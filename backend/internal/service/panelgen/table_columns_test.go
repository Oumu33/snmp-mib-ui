package panelgen

import (
	"encoding/json"
	"strings"
	"testing"
)

//  #17：表格/状态表列头本地化——值列显示语义名、原名降为字段说明；
// 索引/设备名列显示双语语义名。趋势类面板不得带这些覆写。
func TestTableColumnOverrides(t *testing.T) {
	table := &PanelSpec{
		Symbol: "hwEntityOpticalTxPower", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.9",
		Title: "光模块发送功率", Kind: KindTable, Unit: "dBm",
		PromQL:     `hwEntityOpticalTxPower{device_id="32"}`,
		IndexLabel: "entPhysicalName", LinkField: "entPhysicalName",
		LinkURL: "/d/mibui-snmp-device?var-device=${__value}",
	}
	status := &PanelSpec{
		Symbol: "hwEntityFanState", Title: "风扇状态", Kind: KindStatus,
		PromQL: `hwEntityFanState{device_id="32"}`, IndexLabel: "entPhysicalName",
	}
	trend := &PanelSpec{
		Symbol: "ifHCInOctets", Title: "接口入流量", Kind: KindRateBps,
		PromQL: `rate(ifHCInOctets{device_id="32"}[5m])`, IndexLabel: "ifName",
	}
	dash := BuildDashboard("t", "uid1", "ds1", 41, []*PanelSpec{table, status, trend})
	raw, err := json.Marshal(dash)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, want := range []string{
		`"displayName","value":"光模块发送功率"`,   // 值列语义名
		`"description","value":"hwEntityOpticalTxPower"`, // 原名降为说明
		`"displayName","value":"实体名称 · Physical Name"`, // 索引列双语名
		`"displayName","value":"时间 · Time"`,
		`"displayName","value":"风扇状态"`, // 状态表值列
	} {
		if !strings.Contains(s, want) {
			t.Errorf("看板 JSON 缺列名覆写 %s", want)
		}
	}
	// 趋势面板不得出现表格列覆写（其标题不该被写进 Value 列覆写）。
	panels := dash["panels"].([]any)
	var trendJSON string
	for _, p := range panels {
		pm := p.(map[string]any)
		if pm["title"] == "接口入流量" {
			b, _ := json.Marshal(pm)
			trendJSON = string(b)
		}
	}
	if strings.Contains(trendJSON, "displayName") {
		t.Errorf("趋势面板不应带列名覆写: %s", trendJSON[:200])
	}
}

// 数值清单表不得再被字符串表的 organize 变换吞掉 Value 列（2026-11-28
// device 32 光功率清单活验实证的回归）；字符串表保持旧口径。
func TestTableOrganizeKeepsValueForNumeric(t *testing.T) {
	numeric := &PanelSpec{
		Symbol: "hwEntityOpticalTxPower", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.9",
		Title: "光模块发送功率·清单", Kind: KindTable, Unit: "dBm",
		PromQL: `sort_desc(hwEntityOpticalTxPower{device_id="32"})`,
		IndexLabel: "entPhysicalName", LinkField: "entPhysicalName",
	}
	strtab := &PanelSpec{
		Symbol: "tempReading", OID: "1.3.6.1.4.1.19046.11.1.1.1.2.1.3",
		Title: "温度读数（XCC）", Kind: KindTable,
		PromQL: `tempReading{device_id="9"}`, IndexLabel: "tempIndex",
		StringTable: true,
	}
	dash := BuildDashboard("t", "uid1", "ds1", 41, []*PanelSpec{numeric, strtab})
	panels := dash["panels"].([]any)
	byTitle := map[string]map[string]any{}
	for _, p := range panels {
		pm := p.(map[string]any)
		byTitle[pm["title"].(string)] = pm
	}
	excl := func(pm map[string]any) map[string]any {
		tr := pm["transformations"].([]any)[0].(map[string]any)
		return tr["options"].(map[string]any)["excludeByName"].(map[string]any)
	}
	ne := excl(byTitle["光模块发送功率·清单"])
	if _, bad := ne["Value"]; bad {
		t.Errorf("数值清单表 organize 不得排除 Value 列: %v", ne)
	}
	if _, ok := ne["Time"]; !ok {
		t.Errorf("数值清单表 organize 应排除 Time 列: %v", ne)
	}
	se := excl(byTitle["温度读数（XCC）"])
	if _, ok := se["Value"]; !ok {
		t.Errorf("字符串表 organize 应排除 Value 列（值恒为 1）: %v", se)
	}
	// 伴生索引列覆写必须在（实体表 entPhysicalIndex 列头本地化）。
	raw, _ := json.Marshal(dash)
	if !strings.Contains(string(raw), `"displayName","value":"实体索引 · Physical Index"`) {
		t.Errorf("看板 JSON 缺 entPhysicalIndex 列名覆写")
	}
	// StringTable 标记由 BuildPanel 按 Syntax 定：DisplayString 为真、数值型为假。
	sp, err := BuildPanel("tempReading", 9, 60)
	if err != nil || !sp.StringTable {
		t.Errorf("tempReading 应为 StringTable: spec=%+v err=%v", sp, err)
	}
	np, err := BuildPanel("hwEntityOpticalTxPower", 32, 300)
	if err != nil || np.StringTable {
		t.Errorf("hwEntityOpticalTxPower 不应为 StringTable: spec=%+v err=%v", np, err)
	}
	// 分流清单继承源 spec 的 StringTable=false（源为 GaugeSeries）。
	parts := SplitByCardinality(np, 54)
	if len(parts) != 3 || parts[2].Kind != KindTable || parts[2].StringTable {
		t.Errorf("分流清单应为非字符串 KindTable: %+v", parts)
	}
}

package panelgen

import "testing"

// TestBuilderDashboardAreaGraphMode 构建器面积点选的下发口径：GraphMode=area 的
// timeseries 面板带 fillOpacity 填充且不堆叠；缺省形态不带 custom 填充。
func TestBuilderDashboardAreaGraphMode(t *testing.T) {
	mk := func(gm string) map[string]any {
		d := BuildBuilderDashboard("t", "", "uid1", "ds1", 39, []BuilderPanel{
			{Title: "x", Viz: VizTimeseries, PromQL: "up", Unit: "short", GraphMode: gm, GridPos: GridPos{X: 0, Y: 0, W: 12, H: 9}},
		})
		panels := d["panels"].([]any)
		return panels[0].(map[string]any)
	}
	area := mk("area")
	fc := area["fieldConfig"].(map[string]any)["defaults"].(map[string]any)
	custom, ok := fc["custom"].(map[string]any)
	if !ok {
		t.Fatalf("area 面板缺 custom: %v", fc)
	}
	if custom["fillOpacity"] != 35 {
		t.Fatalf("area fillOpacity 应 35，实得 %v", custom["fillOpacity"])
	}
	if _, has := custom["stacking"]; has {
		t.Fatalf("area 不许堆叠（改变数值语义）: %v", custom)
	}
	plain := mk("")
	fc2 := plain["fieldConfig"].(map[string]any)["defaults"].(map[string]any)
	if _, has := fc2["custom"]; has {
		t.Fatalf("缺省形态不应带 custom: %v", fc2)
	}
}

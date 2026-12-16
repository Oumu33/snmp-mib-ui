package panelgen

import (
	"encoding/json"
	"strings"
	"testing"
)

//  #18 补齐：带 LegendCalcs 的趋势面板图例统计列须四件齐
// （当前 lastNotNull／最大 max／最小 min／平均 mean）。
func TestLegendCalcsFour(t *testing.T) {
	spec, err := BuildPanel("ifHCInOctets", 32, 300)
	if err != nil {
		t.Fatal(err)
	}
	spec.LegendCalcs = true
	dash := BuildDashboard("t", "u", "ds", 41, []*PanelSpec{spec})
	raw, _ := json.Marshal(dash)
	s := string(raw)
	for _, c := range []string{`"lastNotNull"`, `"max"`, `"min"`, `"mean"`} {
		if !strings.Contains(s, c) {
			t.Errorf("图例统计列缺 %s", c)
		}
	}
}

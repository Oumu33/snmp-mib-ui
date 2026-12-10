package api

import (
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/panelgen"
)

//  #4 首行状态卡阵列：单对象看板状态色块提至首行、收紧 6 宽；
// 多对象看板不重排。
func TestStatusArrayOrder(t *testing.T) {
	one := []model.PanelObjectRef{{Kind: "device", ID: 32}}
	two := []model.PanelObjectRef{{Kind: "device", ID: 32}, {Kind: "device", ID: 33}}
	trend := model.PanelDef{Title: "流量", Viz: string(panelgen.VizTimeseries), Nature: "rate", Objects: one}
	status := model.PanelDef{Title: "风扇状态", Viz: string(panelgen.VizState), Nature: string(panelgen.NatureStatus), Objects: one}

	defs := []model.PanelDef{trend, status}
	if got := statusArrayOrder(defs); got[0] != 1 || got[1] != 0 {
		t.Fatalf("单对象应状态面板居首: %v", got)
	}
	multi := []model.PanelDef{trend, status}
	multi[0].Objects, multi[1].Objects = two, two
	if got := statusArrayOrder(multi); got[0] != 0 || got[1] != 1 {
		t.Fatalf("多对象不应重排: %v", got)
	}

	out := builderPanelsForDispatch(defs, "zh")
	if len(out) != 2 {
		t.Fatalf("下发面板数不对: %d", len(out))
	}
	// out 保持原序：out[0]=趋势、out[1]=状态卡；状态卡应落在 (0,0) 且 6 宽。
	if out[1].GridPos.X != 0 || out[1].GridPos.Y != 0 || out[1].GridPos.W != 6 {
		t.Fatalf("状态卡应首行阵列位 (0,0,6): %+v", out[1].GridPos)
	}
	if out[0].GridPos.X != 6 {
		t.Fatalf("趋势面板应顺排在状态卡右侧: %+v", out[0].GridPos)
	}
}

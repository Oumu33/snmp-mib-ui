package panelgen

import (
	"encoding/json"
	"strings"
	"testing"
)

//  #7 状态墙：多对象状态走 state-timeline；聚合形态状态三件＝
// 异常数卡＋状态墙＋清单（TopN 趋势对枚举值无意义，换墙）。
func TestStatusWallParts(t *testing.T) {
	enum := map[int64]string{1: "up", 2: "down"}
	multi := Parts(LayoutMulti, Classified{Nature: NatureStatus}, "ifOperStatus{x}", enum)
	if len(multi) != 1 || multi[0].Viz != VizStateTimeline || multi[0].Instant {
		t.Fatalf("多对象状态应状态墙（范围查询）: %+v", multi)
	}
	agg := Parts(LayoutAggregate, Classified{Nature: NatureStatus}, "ifOperStatus{x}", enum)
	if len(agg) != 3 || agg[0].Viz != VizStat || agg[1].Viz != VizStateTimeline || agg[1].Part != "wall" || agg[2].Viz != VizTable {
		t.Fatalf("聚合状态应异常数卡＋状态墙＋清单: %+v", agg)
	}
	if w, h := DefaultSize(VizStateTimeline); w != 24 || h != 8 {
		t.Fatalf("状态墙默认尺寸应 24x8: %dx%d", w, h)
	}
	if s := PartSuffix("wall", "zh", "count"); s != " · 状态墙" {
		t.Fatalf("wall 后缀不对: %q", s)
	}
	// 下发形态：Grafana state-timeline＋枚举映射，目标非即时。
	dash := BuildBuilderDashboard("t", "", "u1", "ds1", 41, []BuilderPanel{
		{Title: "接口状态 · 状态墙", Viz: VizStateTimeline, PromQL: "ifOperStatus{x}", Legend: "{{ifName}}", Enum: enum},
	})
	raw, _ := json.Marshal(dash)
	s := string(raw)
	for _, want := range []string{`"type":"state-timeline"`, `"text":"up"`, `"text":"down"`, `"mergeValues":true`} {
		if !strings.Contains(s, want) {
			t.Errorf("状态墙看板 JSON 缺 %s", want)
		}
	}
	if strings.Contains(s, `"instant":true`) {
		t.Errorf("状态墙目标应为范围查询，不应 instant")
	}
}

//  #10 汇总面：组图配方 snmp_fleet_summary 双查询合并表。
func TestFleetSummary(t *testing.T) {
	spec, err := BuildGroupPanel("snmp_fleet_summary", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !spec.MergeTable || !strings.Contains(spec.PromQL, "ifHCInOctets") || !strings.Contains(spec.ExtraExpr, "ifHCOutOctets") {
		t.Fatalf("汇总面配方不对: %+v", spec)
	}
	if spec.W != 24 {
		t.Fatalf("汇总面应整行宽 24: %d", spec.W)
	}
	dash := BuildDashboard("t", "u1", "ds1", 41, []*PanelSpec{spec})
	raw, _ := json.Marshal(dash)
	s := string(raw)
	for _, want := range []string{`"id":"merge"`, `"入流量 · Inbound"`, `"出流量 · Outbound"`, `"Value #A"`, `"Value #B"`, `"format":"table"`} {
		if !strings.Contains(s, want) {
			t.Errorf("汇总面看板 JSON 缺 %s", want)
		}
	}
	if strings.Contains(s, `"displayName","value":"设备汇总 · 流量对照"`) {
		t.Errorf("合并表值列不应被单值列覆写改名")
	}
}

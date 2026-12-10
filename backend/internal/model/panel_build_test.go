package model

import (
	"encoding/json"
	"strings"
	"testing"
)

//  往返测试（件一·6 gridPos 保存/下发回路）：
// 保存段（api create/update 把前端 panels 重编成 definition 存库）与读回段
// （dispatch 解 definition → PanelBuildDef）经 PanelDef JSON tag 往返，
// 断言键名与前端契约 grid_pos 对齐、x=0/y=0 不缺键、逐字段相等。
func TestPanelDefGridPosRoundTrip(t *testing.T) {
	in := PanelBuildDef{Panels: []PanelDef{
		// compose 响应形状：compose 时点 X/Y 为零值（左上角），W/H 由 DefaultSize 给出
		{Title: "接口入流量", Source: "snmp", PromQL: "q1", Viz: "timeseries",
			GridPos: &PanelGridPos{X: 0, Y: 0, W: 12, H: 9}},
		// 用户拖过的位置
		{Title: "CPU", Source: "component", PromQL: "q2", Viz: "gauge",
			GridPos: &PanelGridPos{X: 6, Y: 3, W: 18, H: 10}},
	}}
	saved, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	s := string(saved)
	// 键名契约：定义 JSON 用 grid_pos（前端 client.ts:2835），不得回退 gridPos（D4）
	if strings.Contains(s, `"gridPos"`) {
		t.Fatal(`定义 JSON 不得出现 gridPos 键（前端契约是 grid_pos）: ` + s)
	}
	if !strings.Contains(s, `"grid_pos":{`) {
		t.Fatal("定义 JSON 应含 grid_pos 键: " + s)
	}
	// D5：x=0/y=0 是左上角合法坐标，序列化不得缺键（缺键令前端 hasPos 判真但 toPx 得 NaN）
	if !strings.Contains(s, `"x":0`) || !strings.Contains(s, `"y":0`) {
		t.Fatal("x=0/y=0 序列化缺键: " + s)
	}
	// 读回段逐字段相等
	var back PanelBuildDef
	if err := json.Unmarshal(saved, &back); err != nil {
		t.Fatal(err)
	}
	want := []PanelGridPos{{0, 0, 12, 9}, {6, 3, 18, 10}}
	for i, w := range want {
		if back.Panels[i].GridPos == nil || *back.Panels[i].GridPos != w {
			t.Fatalf("面板 %d gridPos 保存→读回不等: want %+v got %+v", i, w, back.Panels[i].GridPos)
		}
	}
}

// 同批件一改版字段随同一 definition 往返不丢（保存→读回，保 6 项回路完整性抽查）。
func TestPanelDefNewFieldsRoundTrip(t *testing.T) {
	in := PanelBuildDef{Panels: []PanelDef{{
		Title: "接口入流量", Source: "snmp", PromQL: "q1",
		Viz: "timeseries", Layout: "multi", Part: "main", GroupKey: "snmp|job|IF-MIB|ifHCInOctets",
		Nature: "counter", Instant: false, Legend: "{{obj}}", Enum: map[int64]string{1: "up", 2: "down"},
		Thresholds: []PanelThreshold{{Value: 80, Color: "red"}},
		GridPos:    &PanelGridPos{X: 0, Y: 0, W: 12, H: 9},
		Objects:    []PanelObjectRef{{Kind: "device", ID: 7}},
		Module:     "IF-MIB", Facet: "interface",
		SemanticZh: "接口入流量", SemanticEn: "ifHCInOctets",
		ObjectZh: "sw-1", ObjectEn: "sw-1", SeriesCount: 3,
	}}}
	saved, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var back PanelBuildDef
	if err := json.Unmarshal(saved, &back); err != nil {
		t.Fatal(err)
	}
	p := back.Panels[0]
	switch {
	case p.Viz != "timeseries" || p.Layout != "multi" || p.Part != "main" || p.GroupKey != "snmp|job|IF-MIB|ifHCInOctets":
		t.Fatalf("viz/layout/part/group 丢字段: %+v", p)
	case p.Nature != "counter" || p.Legend != "{{obj}}" || len(p.Enum) != 2 || p.Enum[1] != "up":
		t.Fatalf("nature/legend/enum 丢字段: %+v", p)
	case len(p.Thresholds) != 1 || p.Thresholds[0].Value != 80 || p.Thresholds[0].Color != "red":
		t.Fatalf("thresholds 丢字段: %+v", p)
	case p.GridPos == nil || *p.GridPos != (PanelGridPos{0, 0, 12, 9}):
		t.Fatalf("gridPos 丢字段: %+v", p.GridPos)
	case len(p.Objects) != 1 || p.Objects[0] != (PanelObjectRef{Kind: "device", ID: 7}):
		t.Fatalf("objects 丢字段: %+v", p)
	case p.Module != "IF-MIB" || p.Facet != "interface" ||
		p.SemanticZh != "接口入流量" || p.SemanticEn != "ifHCInOctets" ||
		p.ObjectZh != "sw-1" || p.ObjectEn != "sw-1" || p.SeriesCount != 3:
		t.Fatalf("module/facet/双行标题/series_count 丢字段: %+v", p)
	}
}

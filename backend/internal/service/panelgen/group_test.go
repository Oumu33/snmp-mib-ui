package panelgen

import (
	"strings"
	"testing"
)

func TestBuildGroupPanelRecipes(t *testing.T) {
	for _, r := range GroupRecipes {
		spec, err := BuildGroupPanel(r.ID, nil)
		if err != nil {
			t.Fatalf("%s: %v", r.ID, err)
		}
		if spec.PromQL == "" || !spec.Group {
			t.Fatalf("%s: 空查询或未标组图", r.ID)
		}
		if !strings.Contains(spec.PromQL, `job=~"snmp-dev-.+"`) {
			t.Fatalf("%s: 全范围应按 job 圈定：%s", r.ID, spec.PromQL)
		}
		if spec.W <= 0 || spec.H <= 0 {
			t.Fatalf("%s: 组图面板必须带尺寸（分组行布局前提）", r.ID)
		}
	}
	scoped, err := BuildGroupPanel("snmp_total_in", []int64{16, 13})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(scoped.PromQL, `device_id=~"13|16"`) {
		t.Fatalf("范围选择子应排序拼 device_id 集合：%s", scoped.PromQL)
	}
	top, _ := BuildGroupPanel("snmp_top_errors", nil)
	if !strings.Contains(top.PromQL, "topk(8") || !strings.Contains(top.PromQL, "device_name") {
		t.Fatalf("TopN 应按 device_name 分组取前 8：%s", top.PromQL)
	}
	// 基准对齐：流量 Top10 分方向、趋势镜像负值下行。
	tin, _ := BuildGroupPanel("snmp_top_traffic", nil)
	tout, _ := BuildGroupPanel("snmp_top_traffic_out", nil)
	if !strings.Contains(tin.PromQL, "topk(10") || !strings.Contains(tin.PromQL, "ifHCInOctets") || strings.Contains(tin.PromQL, "ifHCOutOctets") {
		t.Fatalf("上行 Top10 应只含入向：%s", tin.PromQL)
	}
	if !strings.Contains(tout.PromQL, "topk(10") || !strings.Contains(tout.PromQL, "ifHCOutOctets") || strings.Contains(tout.PromQL, "ifHCInOctets") {
		t.Fatalf("下行 Top10 应只含出向：%s", tout.PromQL)
	}
	trend, _ := BuildGroupPanel("snmp_fleet_trend", nil)
	if !strings.HasPrefix(trend.ExtraExpr, "-sum(rate(ifHCOutOctets") || trend.Legend != "上行" || trend.ExtraLegend != "下行" {
		t.Fatalf("趋势应镜像双向：%+v", trend)
	}
	tbl, _ := BuildGroupPanel("snmp_device_table_in", nil)
	if tbl.Kind != KindTable || tbl.LinkField != "device_name" || !strings.Contains(tbl.LinkURL, "var-device=") {
		t.Fatalf("清单表应带下钻链接：%+v", tbl)
	}
	if _, err := BuildGroupPanel("nope", nil); err == nil {
		t.Fatal("表外配方必须拒绝")
	}
}

func TestStateSetAndTemplateMatcher(t *testing.T) {
	spec, err := BuildPanel("ifOperStatus", 12, 120)
	if err != nil {
		t.Fatal(err)
	}
	if !spec.StateSet || !strings.HasSuffix(spec.PromQL, "== 1") {
		t.Fatalf("状态集查询须 ==1 过滤：%s", spec.PromQL)
	}
	if spec.IndexLabel != "ifName" {
		t.Fatalf("索引标签应为采集面实证的 ifName，实际 %s", spec.IndexLabel)
	}
	tspec, err := BuildPanelForMatcher("ifHCInOctets", `{device_name="$device"}`, 60)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tspec.PromQL, `device_name="$device"`) {
		t.Fatalf("模板形态应使用 $device 变量选择子：%s", tspec.PromQL)
	}
	// 旧设备形态逐字不变（除状态集/ifName 两处定版修正）
	dspec, _ := BuildPanel("ifHCInOctets", 12, 60)
	if dspec.PromQL != `rate(ifHCInOctets{device_id="12"}[4m]) * 8` {
		t.Fatalf("设备形态查询漂移：%s", dspec.PromQL)
	}
}

func TestPingAndVarChainAndWindow(t *testing.T) {
	ping, err := BuildGroupPanel("snmp_ping_table", nil)
	if err != nil || ping.Kind != KindTable || len(ping.Thresholds) != 2 {
		t.Fatalf("PING 配方应表格+红绿阈值: %+v %v", ping, err)
	}
	chain := DefaultVarChain()
	if len(chain) != 5 || chain[0].Name != "region" || chain[4].Name != "index" {
		t.Fatalf("变量链应五级区域→接口: %+v", chain)
	}
	SetDashboardWindow(true)
	d := BuildDashboard("t", "u", "ds", 39, nil)
	if d["time"].(map[string]any)["from"] != "now-15m" {
		t.Fatalf("单机短窗应 15m: %v", d["time"])
	}
	SetDashboardWindow(false)
	d = BuildDashboard("t", "u", "ds", 39, nil)
	if d["time"].(map[string]any)["from"] != "now-3h" {
		t.Fatalf("总览长窗应 3h: %v", d["time"])
	}
}

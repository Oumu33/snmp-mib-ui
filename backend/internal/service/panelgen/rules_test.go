package panelgen

import "testing"

func TestClassifyMetric(t *testing.T) {
	cases := map[string]Nature{
		"up":                               NatureStatus,
		"node_cpu_seconds_total":           NatureCounter,
		"http_requests_total":              NatureCounter,
		"node_memory_MemTotal_bytes":       NatureBytes,
		"mem_used_percent":                 NaturePercent,
		"cpu_usage_idle":                   NaturePercent,
		"node_boot_time_seconds":           NatureSeconds,
		"system_uptime":                    NatureSeconds,
		"node_load1":                       NaturePlain,
		"node_network_receive_bytes_total": NatureCounter, // 计数器优先于 bytes
	}
	for name, want := range cases {
		if got := ClassifyMetric(name); got != want {
			t.Errorf("ClassifyMetric(%q) = %s, want %s", name, got, want)
		}
	}
}

func TestDecideFinishSpec(t *testing.T) {
	// 使用率当前值 → 仪表，70/90 阈值，1 位小数（规格表三节图元 1）
	f := DecideFinish(NaturePercent, "")
	if f.Kind != KindGaugePct || f.Unit != "percent" || *f.Decimals != 1 {
		t.Fatalf("percent current: %+v", f)
	}
	if len(f.Thresholds) != 3 || *f.Thresholds[1].Value != 70 || *f.Thresholds[2].Value != 90 {
		t.Fatalf("percent thresholds: %+v", f.Thresholds)
	}
	// 容量当前值 → 大数字卡，单位自动缩放（bytes），1 位小数
	f = DecideFinish(NatureBytes, "current")
	if f.Kind != KindStat || f.Unit != "bytes" || *f.Decimals != 1 || f.W != 3 || f.H != 4 {
		t.Fatalf("bytes current: %+v", f)
	}
	// 速率当前值 → 渐变底走势卡（深蓝底、area）
	f = DecideFinish(NatureRate, "")
	if f.Kind != KindStat || f.ColorMode != "background" || f.GraphMode != "area" ||
		len(f.Thresholds) != 1 || f.Thresholds[0].Color != "#2B5EA7" {
		t.Fatalf("rate current: %+v", f)
	}
	// 走势 → 趋势图带 Last/Max 图例
	f = DecideFinish(NaturePercent, "trend")
	if f.Kind != KindTrend || !f.LegendCalcs {
		t.Fatalf("percent trend: %+v", f)
	}
	// 计数 → 大数字卡 0 位小数
	f = DecideFinish(NatureCounter, "current")
	if f.Kind != KindStat || *f.Decimals != 0 {
		t.Fatalf("counter current: %+v", f)
	}
}

func TestAvailableSemanticsNodeExporter(t *testing.T) {
	names := []string{
		"node_cpu_seconds_total", "node_memory_MemAvailable_bytes", "node_memory_MemTotal_bytes",
		"node_memory_SwapFree_bytes", "node_memory_SwapTotal_bytes", "node_load1",
		"node_boot_time_seconds", "node_filesystem_avail_bytes", "node_filesystem_size_bytes",
		"node_network_receive_bytes_total", "node_network_transmit_bytes_total",
		"node_disk_read_bytes_total", "node_disk_written_bytes_total", "up",
	}
	avail := AvailableSemantics(names)
	ids := make(map[string]bool)
	for _, a := range avail {
		ids[a.Semantic.ID] = true
		if a.Dialect != "node_exporter" {
			t.Fatalf("dialect = %s", a.Dialect)
		}
	}
	for _, want := range []string{"host_cpu_usage", "host_mem_usage", "host_mem_total",
		"host_fs_usage", "host_net_recv_rate", "host_uptime", "host_cpu_cores", "host_status"} {
		if !ids[want] {
			t.Errorf("semantic %s should be available", want)
		}
	}
	// 底料缺失 → 不提供（node_disk_read_bytes_total 在册时才有读速率；删掉试）
	names2 := []string{"node_cpu_seconds_total"}
	avail2 := AvailableSemantics(names2)
	for _, a := range avail2 {
		if a.Semantic.ID == "host_mem_usage" {
			t.Error("host_mem_usage must not be available without memory metrics")
		}
	}
	// 判不出方言 → 空
	if got := AvailableSemantics([]string{"some_random_metric"}); len(got) != 0 {
		t.Errorf("unknown dialect should yield none, got %d", len(got))
	}
}

func TestSemanticFinishProfiles(t *testing.T) {
	sem, _ := LookupSemantic("host_fs_usage")
	f := sem.FinishFor("")
	if len(f.Thresholds) != 3 || *f.Thresholds[1].Value != 75 {
		t.Fatalf("fs thresholds should be 75/90: %+v", f.Thresholds)
	}
	sem, _ = LookupSemantic("host_swap_usage")
	f = sem.FinishFor("")
	if len(f.Thresholds) != 3 || *f.Thresholds[1].Value != 50 || *f.Thresholds[2].Value != 80 {
		t.Fatalf("swap thresholds should be 50/80: %+v", f.Thresholds)
	}
}

func TestBuildDashboardFinishing(t *testing.T) {
	one := 1
	specs := []*PanelSpec{
		{Title: "obj CPU 使用率", Kind: KindGaugePct, Unit: "percent", PromQL: "x",
			Decimals: &one, Thresholds: ThresholdProfile("usage"), W: 4, H: 6},
		{Title: "obj 物理内存总量", Kind: KindStat, Unit: "bytes", PromQL: "y",
			Decimals: &one, ColorMode: "value", W: 3, H: 4},
		{Title: "obj CPU 使用率趋势", Kind: KindTrend, Unit: "percent", PromQL: "z",
			LegendCalcs: true, W: 12, H: 8},
	}
	d := BuildDashboard("t", "u", "ds", 39, specs)
	all := d["panels"].([]any)
	// 自动配图路径带分组 row 行：3 组 → 3 行 row + 3 张数据面板
	var panels []any
	rows := 0
	for _, p := range all {
		if p.(map[string]any)["type"] == "row" {
			rows++
			continue
		}
		panels = append(panels, p)
	}
	if rows != 3 || len(panels) != 3 {
		t.Fatalf("rows = %d, panels = %d", rows, len(panels))
	}
	p0 := panels[0].(map[string]any)
	if p0["type"] != "gauge" {
		t.Errorf("panel0 type = %v", p0["type"])
	}
	gp := p0["gridPos"].(map[string]any)
	if gp["w"] != 4 || gp["h"] != 6 {
		t.Errorf("panel0 grid = %v", gp)
	}
	fc := p0["fieldConfig"].(map[string]any)["defaults"].(map[string]any)
	if fc["unit"] != "percent" || fc["noValue"] != "N/A" {
		t.Errorf("panel0 fieldConfig = %v", fc)
	}
	if _, ok := fc["thresholds"]; !ok {
		t.Error("panel0 missing thresholds")
	}
	// 大数字卡无阈值+value 色 → 色板首色
	p1 := panels[1].(map[string]any)
	fc1 := p1["fieldConfig"].(map[string]any)["defaults"].(map[string]any)
	th := fc1["thresholds"].(map[string]any)["steps"].([]any)
	if th[0].(map[string]any)["color"] != AccentPalette[0] {
		t.Errorf("stat accent = %v", th)
	}
	// 趋势图例带 calcs
	p2 := panels[2].(map[string]any)
	legend := p2["options"].(map[string]any)["legend"].(map[string]any)
	if legend["displayMode"] != "table" {
		t.Errorf("trend legend = %v", legend)
	}
}

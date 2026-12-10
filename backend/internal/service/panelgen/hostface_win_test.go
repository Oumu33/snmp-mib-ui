package panelgen

// hostface_windows_test.go —— windows 面符号集表驱动测试：条数定版、关键指标在位
// （指标名/图型/单位/计算口径/阈值）、PromQL 形态、0.32 改名别名登记。

import (
	"testing"
)

// TestWindowsHostSymbolCount 条数定版：windows 面五组（CPU/内存/磁盘/网络/服务状态）共 10 条。
// 增删条目须连同本测试与本报告的清单一起改。
func TestWindowsHostSymbolCount(t *testing.T) {
	table := HostSymbols(FaceWindows)
	if len(table) != 10 {
		t.Fatalf("windows 面符号集应为 10 条，got %d", len(table))
	}
}

// TestWindowsHostKeySymbols 关键指标在位：指标名（exporter 真名）、图型、单位、计算口径、索引标签。
func TestWindowsHostKeySymbols(t *testing.T) {
	cases := []struct {
		name        string
		symbol      string
		form        HostForm
		unit        string
		compute     HostCompute
		labels      []string
		labelFilter string
	}{
		{"cpu_used_pct", "windows_cpu_time_seconds_total", HostFormTrend, "percent", ComputeCPUUsedPct, nil, `mode="idle"`},
		{"mem_available_bytes", "windows_memory_available_bytes", HostFormTrend, "bytes", ComputeGauge, nil, ""},
		{"mem_used_pct", "windows_memory_physical_free_bytes", HostFormTrend, "percent", ComputeUsedPct, nil, ""},
		{"disk_used_pct", "windows_logical_disk_free_bytes", HostFormTrend, "percent", ComputeUsedPct, []string{"volume"}, ""},
		{"disk_iops", "windows_logical_disk_reads_total", HostFormTrend, "ops", ComputeRateSumPair, []string{"volume"}, ""},
		{"disk_read_bps", "windows_logical_disk_read_bytes_total", HostFormTrend, "Bps", ComputeRate, []string{"volume"}, ""},
		{"disk_write_bps", "windows_logical_disk_write_bytes_total", HostFormTrend, "Bps", ComputeRate, []string{"volume"}, ""},
		{"net_in_bps", "windows_net_bytes_received_total", HostFormTrend, "bps", ComputeRate8, []string{"nic"}, ""},
		{"net_out_bps", "windows_net_bytes_sent_total", HostFormTrend, "bps", ComputeRate8, []string{"nic"}, ""},
		{"service_running", "windows_service_state", HostFormStatus, "short", ComputeStatus, []string{"service"}, `state="running"`},
	}
	for _, c := range cases {
		s, ok := LookupHost(FaceWindows, c.name)
		if !ok {
			t.Fatalf("关键指标 %s 不在位", c.name)
		}
		if s.Symbol != c.symbol {
			t.Fatalf("%s 指标名不符：got %s want %s", c.name, s.Symbol, c.symbol)
		}
		if s.Form != c.form {
			t.Fatalf("%s 图型不符：got %s want %s", c.name, s.Form, c.form)
		}
		if s.Unit != c.unit {
			t.Fatalf("%s 单位不符：got %s want %s", c.name, s.Unit, c.unit)
		}
		if s.Compute != c.compute {
			t.Fatalf("%s 计算口径不符：got %s want %s", c.name, s.Compute, c.compute)
		}
		if len(s.Labels) != len(c.labels) {
			t.Fatalf("%s 索引标签不符：got %v want %v", c.name, s.Labels, c.labels)
		}
		for i := range c.labels {
			if s.Labels[i] != c.labels[i] {
				t.Fatalf("%s 索引标签不符：got %v want %v", c.name, s.Labels, c.labels)
			}
		}
		if s.LabelFilter != c.labelFilter {
			t.Fatalf("%s 标签过滤不符：got %s want %s", c.name, s.LabelFilter, c.labelFilter)
		}
	}
}

// TestWindowsHostThresholds 既定口径与阈值在位：CPU>80%（既定）、内存>85%（既定）、磁盘 80/90。
func TestWindowsHostThresholds(t *testing.T) {
	cases := []struct {
		name    string
		hasTH   bool
		warn    float64
		crit    float64
		hasCrit bool
		dir     ThresholdDir
	}{
		{"cpu_used_pct", true, 80, 90, true, ThresholdAbove},
		{"mem_used_pct", true, 85, 90, true, ThresholdAbove},
		{"disk_used_pct", true, 80, 90, true, ThresholdAbove},
		{"mem_available_bytes", false, 0, 0, false, ""},
		{"net_in_bps", false, 0, 0, false, ""},
		{"net_out_bps", false, 0, 0, false, ""},
	}
	for _, c := range cases {
		s, ok := LookupHost(FaceWindows, c.name)
		if !ok {
			t.Fatalf("%s 不在位", c.name)
		}
		if c.hasTH {
			if s.Threshold == nil {
				t.Fatalf("%s 应有阈值口径", c.name)
			}
			if s.Threshold.Warn != c.warn {
				t.Fatalf("%s warn 应为 %v，got %v", c.name, c.warn, s.Threshold.Warn)
			}
			if c.hasCrit {
				if s.Threshold.Crit == nil || *s.Threshold.Crit != c.crit {
					t.Fatalf("%s crit 应为 %v", c.name, c.crit)
				}
			} else if s.Threshold.Crit != nil {
				t.Fatalf("%s 不应登记 crit", c.name)
			}
			if s.Threshold.Dir != c.dir {
				t.Fatalf("%s 阈值方向不符：got %s want %s", c.name, s.Threshold.Dir, c.dir)
			}
		} else if s.Threshold != nil {
			t.Fatalf("%s 不应设阈值", c.name)
		}
	}
}

// TestWindowsHostPromQL PromQL 形态定版（选择器沿用 device_id 口径，窗口由 RateWindow 推导）。
func TestWindowsHostPromQL(t *testing.T) {
	cases := []struct {
		name     string
		interval int
		want     string
	}{
		{"cpu_used_pct", 120, `100 - (rate(windows_cpu_time_seconds_total{device_id="7",mode="idle"}[8m]) * 100)`},
		{"mem_used_pct", 120, `((windows_memory_physical_total_bytes{device_id="7"} - windows_memory_physical_free_bytes{device_id="7"}) / windows_memory_physical_total_bytes{device_id="7"} * 100) and (windows_memory_physical_total_bytes{device_id="7"} > 0)`},
		{"disk_used_pct", 120, `((windows_logical_disk_size_bytes{device_id="7"} - windows_logical_disk_free_bytes{device_id="7"}) / windows_logical_disk_size_bytes{device_id="7"} * 100) and (windows_logical_disk_size_bytes{device_id="7"} > 0)`},
		{"disk_iops", 120, `(rate(windows_logical_disk_reads_total{device_id="7"}[8m]) + rate(windows_logical_disk_writes_total{device_id="7"}[8m]))`},
		{"disk_read_bps", 120, `rate(windows_logical_disk_read_bytes_total{device_id="7"}[8m])`},
		{"disk_write_bps", 120, `rate(windows_logical_disk_write_bytes_total{device_id="7"}[8m])`},
		{"net_in_bps", 120, `rate(windows_net_bytes_received_total{device_id="7"}[8m]) * 8`},
		{"net_out_bps", 120, `rate(windows_net_bytes_sent_total{device_id="7"}[8m]) * 8`},
		{"mem_available_bytes", 120, `windows_memory_available_bytes{device_id="7"}`},
		{"service_running", 120, `windows_service_state{device_id="7",state="running"}`},
	}
	for _, c := range cases {
		p, err := BuildHostPanel(FaceWindows, c.name, 7, c.interval)
		if err != nil {
			t.Fatalf("%s 生成失败：%v", c.name, err)
		}
		if p.PromQL != c.want {
			t.Fatalf("%s PromQL 不符：\n got %s\nwant %s", c.name, p.PromQL, c.want)
		}
	}
}

// TestWindowsHostCPURenameAlias 0.32 改名登记：新名为主、旧名落 Aliases（docs/upgrade/0.32.md 改名表）。
func TestWindowsHostCPURenameAlias(t *testing.T) {
	s, ok := LookupHost(FaceWindows, "cpu_used_pct")
	if !ok {
		t.Fatalf("cpu_used_pct 不在位")
	}
	if s.Symbol != "windows_cpu_time_seconds_total" {
		t.Fatalf("0.32+ 主名应为 windows_cpu_time_seconds_total，got %s", s.Symbol)
	}
	found := false
	for _, a := range s.Aliases {
		if a == "windows_cpu_time_total" {
			found = true
		}
	}
	if !found {
		t.Fatalf("旧名 windows_cpu_time_total 应落 Aliases（≤0.31 口径）")
	}
}

// TestWindowsHostServiceStatusEnum 服务状态枚举定版：1=running（绿）、0=not_running（红），
// 未登记值「未知」灰态（红线：状态类不许默认涂绿）。
func TestWindowsHostServiceStatusEnum(t *testing.T) {
	s, ok := LookupHost(FaceWindows, "service_running")
	if !ok {
		t.Fatalf("service_running 不在位")
	}
	if s.EnumName(1) != "running" || s.EnumColor(1) != "green" {
		t.Fatalf("值 1 应显 running/绿")
	}
	if s.EnumName(0) != "not_running" || s.EnumColor(0) != "red" {
		t.Fatalf("值 0 应显 not_running/红（非运行=down 口径，官方告警示例 {state=\"running\"}==0）")
	}
	if s.EnumName(2) != "未知" || s.EnumColor(2) != "gray" {
		t.Fatalf("未登记值应显「未知」灰态")
	}
	// Grafana 映射片段：逐登记值显式着色
	fc := s.FieldConfig()
	def := fc["defaults"].(map[string]any)
	mappings, ok := def["mappings"].([]any)
	if !ok || len(mappings) != len(s.Enum) {
		t.Fatalf("状态映射应逐登记值生成（%d 值）", len(s.Enum))
	}
}

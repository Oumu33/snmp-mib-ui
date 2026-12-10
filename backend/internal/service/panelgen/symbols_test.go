package panelgen

import (
	"testing"
)

// TestSourceValidateTable 源符号表自检：唯一、不撞 SNMP 表、家族键合法、status 必带枚举、
// ratio 条目分母在册且不带 standalone 阈值。
func TestSourceValidateTable(t *testing.T) {
	if err := SourceValidateTable(); err != nil {
		t.Fatalf("SourceValidateTable: %v", err)
	}
	if _, ok := SourceLookup("pve_up_gauge"); !ok {
		t.Fatalf("pve_up_gauge 应在源符号表中")
	}
	if _, ok := SourceLookup("ifOperStatus"); ok {
		t.Fatalf("ifOperStatus 是 SNMP 符号，不许混进源符号表")
	}
}

// TestSourceClassifyHooks 每族抽代表指标，断言 Classify 命中源符号集后按配死规则出图。
func TestSourceClassifyHooks(t *testing.T) {
	cases := []struct {
		name      string
		nature    Nature
		unit      string
		counter   bool
		threshold float64
		hasTH     bool
	}{
		{"DCGM_FI_DEV_GPU_UTIL_gauge", NaturePercent, "percent", false, 0, false},
		{"DCGM_FI_DEV_GPU_TEMP_gauge", NatureGauge, "celsius", false, 60, true},
		{"vsphere_host_cpu_usage_average", NaturePercent, "percent", false, 80, true},
		{"vsphere_vm_mem_usage_average", NaturePercent, "percent", false, 85, true},
		{"pve_cpu_usage_ratio_gauge", NaturePercent, "percentunit", false, 0.8, true},
		{"pve_up_gauge", NatureStatus, "short", false, 0, false},
		{"windows_cpu_time_seconds_total_counter", NatureGauge, "percentunit", true, 0.8, true},
		{"windows_logical_disk_read_bytes_total_counter", NatureCounter, "Bps", true, 0, false},
		{"mysql_global_status_slow_queries_value", NatureCounter, "cps", true, 0, false},
		{"redis_memory_used_bytes_gauge", NatureCapacity, "bytes", false, 0, false},
	}
	for _, c := range cases {
		got := Classify(MetricInfo{Name: c.name})
		if got.Nature != c.nature {
			t.Errorf("%s: nature=%s want %s", c.name, got.Nature, c.nature)
		}
		if got.Unit != c.unit {
			t.Errorf("%s: unit=%s want %s", c.name, got.Unit, c.unit)
		}
		if got.Counter != c.counter {
			t.Errorf("%s: counter=%v want %v", c.name, got.Counter, c.counter)
		}
		if c.hasTH {
			if len(got.Thresholds) == 0 || got.Thresholds[0].Value != c.threshold {
				t.Errorf("%s: thresholds=%v want first=%v", c.name, got.Thresholds, c.threshold)
			}
		} else if len(got.Thresholds) != 0 {
			t.Errorf("%s: thresholds 应为空，得 %v", c.name, got.Thresholds)
		}
	}
}

// TestSourceLookupFallbackAndBuildPanelGuard Lookup 兜底返回源符号的 Mapping 视图，
// BuildPanel 对源符号一律拒绝（SNMP 生成器只认 device_id 口径）。
func TestSourceLookupFallbackAndBuildPanelGuard(t *testing.T) {
	m, ok := Lookup("redis_memory_used_bytes_gauge")
	if !ok {
		t.Fatalf("Lookup 应兜底命中源符号集")
	}
	if m.Title != "内存已用" || m.OID != "" || !m.Verified {
		t.Fatalf("视图字段不对：Title=%q OID=%q Verified=%v", m.Title, m.OID, m.Verified)
	}
	if m.Kind != KindRatioPct || m.RatioPeer != "redis_memory_max_bytes_gauge" {
		t.Fatalf("ratio 视图不对：Kind=%s RatioPeer=%s", m.Kind, m.RatioPeer)
	}
	if _, ok := Lookup("ifOperStatus"); !ok {
		t.Fatalf("SNMP 主表查 ifOperStatus 应保持原样可用")
	}
	_, ok2 := Lookup("redis_memory_used_bytes_gauge")
	if !ok2 {
		t.Fatalf("源符号 Lookup 兜底应命中")
	}
	if err := func() error {
		defer func() {
			if r := recover(); r != nil {
				t.Logf("BuildPanel 拒绝源符号：%v", r)
			}
		}()
		spec, err := BuildPanel("redis_memory_used_bytes_gauge", 1, 60)
		if err == nil {
			t.Fatalf("BuildPanel 对源符号必须拒绝，却返回了 %v", spec)
		}
		return nil
	}(); err != nil {
		t.Fatal(err)
	}
}

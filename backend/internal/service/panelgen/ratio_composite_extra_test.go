// ratio_composite__test.go ——  复合表达式形态与除零保护测试。
//
// 覆盖：①diff_ratio_pct（(总量−扣除项)/总量）生成形态与操作数探活集；
// ②三类 SNMP 复合形态＋主机面四类百分比计算的除零保护（分母为 0 → 无数据，
// 语句层以 and (分母 > 0) 实现，不出 +Inf/NaN）；③反例：扣除项/分母未登记
// 时表自检拒绝、主机面缺 Peer 时生成拒绝；④标签一致性：复合形态两操作数
// 发射完全相同的选择子（同标签集前提由构造保证）。
package panelgen

import (
	"strings"
	"testing"
)

// withFixtureMappings 临时向全局映射表追加夹具条目（测后还原）。
// 注：bySymbol 是 init 期建的静态索引，夹具须同步重建索引才对 Lookup/ValidateTable 可见。
func withFixtureMappings(t *testing.T, extra ...Mapping) {
	t.Helper()
	orig, origIdx := Mappings, bySymbol
	cp := append([]Mapping{}, orig...)
	Mappings = append(cp, extra...)
	bySymbol = make(map[string]*Mapping, len(Mappings))
	for i := range Mappings {
		bySymbol[Mappings[i].Symbol] = &Mappings[i]
	}
	t.Cleanup(func() { Mappings, bySymbol = orig, origIdx })
}

func diffFixtures() (total, part, entry Mapping) {
	total = Mapping{Symbol: "fixTotalBytes", OID: "1.3.6.1.4.1.99999.1.1", MIB: "FIXTURE-MIB", Syntax: "Gauge64",
		Kind: KindGaugeSeries, Title: "总量", Unit: "bytes", IndexLabel: "fixIndex", Verified: true, Hidden: true,
		Note: " 测试夹具：总量操作数"}
	part = Mapping{Symbol: "fixAvailBytes", OID: "1.3.6.1.4.1.99999.1.2", MIB: "FIXTURE-MIB", Syntax: "Gauge64",
		Kind: KindGaugeSeries, Title: "可用量", Unit: "bytes", IndexLabel: "fixIndex", Verified: true, Hidden: true,
		Note: " 测试夹具：扣除项操作数"}
	entry = Mapping{Symbol: "fixUsedPct", OID: "1.3.6.1.4.1.99999.1", MIB: "FIXTURE-MIB", Syntax: "composite",
		Kind: KindDiffRatioPct, Title: "使用率", Unit: "percent", IndexLabel: "fixIndex", Verified: true,
		RatioNumerator: "fixTotalBytes", RatioPeer: "fixAvailBytes",
		Note: " 测试夹具：(total−avail)/total 复合条目"}
	return total, part, entry
}

// TestDiffRatioPctGeneration (A−B)/A 形态：发射式逐字钉住（含除零保护与双操作数同选择子）。
func TestDiffRatioPctGeneration(t *testing.T) {
	total, part, entry := diffFixtures()
	withFixtureMappings(t, total, part, entry)
	spec, err := BuildPanel("fixUsedPct", 7, 120)
	if err != nil {
		t.Fatalf("diff_ratio 生成失败: %v", err)
	}
	want := `((fixTotalBytes{device_id="7"} - fixAvailBytes{device_id="7"}) / fixTotalBytes{device_id="7"} * 100) and (fixTotalBytes{device_id="7"} > 0)`
	if spec.PromQL != want {
		t.Fatalf("diff_ratio 发射式不符:\n got %s\nwant %s", spec.PromQL, want)
	}
	// 探活集 = 两操作数（复合条目自身无原始序列）。
	probes := entry.ProbeSymbols()
	if len(probes) != 2 || probes[0] != "fixTotalBytes" || probes[1] != "fixAvailBytes" {
		t.Fatalf("diff_ratio 探活集应为 [fixTotalBytes fixAvailBytes]，实得 %v", probes)
	}
	// 表自检通过（操作数齐在册）。
	if err := ValidateTable(); err != nil {
		t.Fatalf("夹具在册时 ValidateTable 应通过: %v", err)
	}
}

// TestDiffRatioPctUnregisteredOperand 反例：扣除项未登记 → 表自检拒绝（禁静默拼空图）。
func TestDiffRatioPctUnregisteredOperand(t *testing.T) {
	total, _, entry := diffFixtures()
	withFixtureMappings(t, total, entry) // 故意不登记 part
	err := ValidateTable()
	if err == nil || !strings.Contains(err.Error(), "扣除项 fixAvailBytes 未登记") {
		t.Fatalf("扣除项未登记应被自检拒绝，实得: %v", err)
	}
}

// TestRatioZeroGuards 除零保护横切断言：现行目录内全部比值类发射式都带
// and (分母 > 0) 保护段，且保护对象正是该形态的分母。
func TestRatioZeroGuards(t *testing.T) {
	cases := []struct {
		symbol string
		guard  string
	}{
		{"hrStorageUsed", `(hrStorageSize{device_id="7",hrStorageType="1.3.6.1.2.1.25.2.1.2"} > 0)`},
		{"cempMemPoolUtilization", `((cempMemPoolUsed{device_id="7"} + cempMemPoolFree{device_id="7"}) > 0)`},
	}
	for _, c := range cases {
		spec, err := BuildPanel(c.symbol, 7, 120)
		if err != nil {
			t.Fatalf("%s 生成失败: %v", c.symbol, err)
		}
		if !strings.Contains(spec.PromQL, " and "+c.guard) {
			t.Fatalf("%s 发射式缺除零保护段 %s:\n%s", c.symbol, c.guard, spec.PromQL)
		}
	}
}

// TestHostPercentZeroGuards 主机面四百分比：发射式逐条带除零保护。
func TestHostPercentZeroGuards(t *testing.T) {
	cases := []struct {
		face    HostFace
		name    string
		guardPt string
	}{
		{FaceWindows, "mem_used_pct", `and (windows_memory_physical_total_bytes{device_id="7"} > 0)`},
		{FaceWindows, "disk_used_pct", `and (windows_logical_disk_size_bytes{device_id="7"} > 0)`},
		{FaceRedis, "hit_ratio_pct", `and ((rate(redis_keyspace_hits_total{device_id="7"}[8m]) + rate(redis_keyspace_misses_total{device_id="7"}[8m])) > 0)`},
		{FaceRedis, "memory_usage_pct", `and (redis_memory_max_bytes{device_id="7"} > 0)`},
	}
	for _, c := range cases {
		var sym *HostSymbol
		for _, s := range HostSymbols(c.face) {
			if s.Name == c.name {
				sym = s
			}
		}
		if sym == nil {
			t.Fatalf("%s 面缺编目条目 %s", c.face, c.name)
		}
		q, err := hostPromQL(sym, 7, "8m")
		if err != nil {
			t.Fatalf("%s/%s 生成失败: %v", c.face, c.name, err)
		}
		if !strings.Contains(q, c.guardPt) {
			t.Fatalf("%s/%s 发射式缺除零保护段 %s:\n%s", c.face, c.name, c.guardPt, q)
		}
	}
}

// TestHostPeerMissingRejected 反例：比值类计算缺 Peer → 生成拒绝（不拼半截式）。
func TestHostPeerMissingRejected(t *testing.T) {
	s := &HostSymbol{Face: FaceWindows, Name: "broken_used_pct", Symbol: "windows_memory_physical_free_bytes",
		Compute: ComputeUsedPct, Unit: "percent"}
	if _, err := hostPromQL(s, 7, "8m"); err == nil || !strings.Contains(err.Error(), "缺分母指标 Peer") {
		t.Fatalf("缺 Peer 应拒绝生成，实得: %v", err)
	}
}

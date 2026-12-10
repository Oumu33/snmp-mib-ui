package panelgen

// hostface_redis_test.go —— Redis 面符号集表驱动测试：条数定版、关键指标在位
// （指标名/图型/单位/计算口径/阈值）、PromQL 形态、mixin 佐证的内存阈值口径。

import (
	"strings"
	"testing"
)

// TestRedisHostSymbolCount 条数定版：Redis 面五组（内存/命中率/连接数/键数/驱逐数）共 8 条。
// 增删条目须连同本测试与本报告的清单一起改。
func TestRedisHostSymbolCount(t *testing.T) {
	table := HostSymbols(FaceRedis)
	if len(table) != 8 {
		t.Fatalf("Redis 面符号集应为 8 条，got %d", len(table))
	}
}

// TestRedisHostKeySymbols 关键指标在位：指标名（exporter 真名）、图型、单位、计算口径、索引标签。
func TestRedisHostKeySymbols(t *testing.T) {
	cases := []struct {
		name    string
		symbol  string
		peer    string
		form    HostForm
		unit    string
		compute HostCompute
		labels  []string
	}{
		{"memory_used_bytes", "redis_memory_used_bytes", "", HostFormTrend, "bytes", ComputeGauge, nil},
		{"memory_usage_pct", "redis_memory_used_bytes", "redis_memory_max_bytes", HostFormTrend, "percent", ComputeGaugeRatioPct, nil},
		{"hit_ratio_pct", "redis_keyspace_hits_total", "redis_keyspace_misses_total", HostFormTrend, "percent", ComputeCounterHitPct, nil},
		{"connected_clients", "redis_connected_clients", "", HostFormTrend, "short", ComputeGauge, nil},
		{"connection_usage_pct", "redis_connected_clients", "redis_max_clients", HostFormTrend, "percent", ComputeGaugeRatioPct, nil},
		{"db_keys", "redis_db_keys", "", HostFormTrend, "short", ComputeGauge, []string{"db"}},
		{"evicted_keys_rate", "redis_evicted_keys_total", "", HostFormTrend, "ops", ComputeRate, nil},
		{"rejected_connections_rate", "redis_rejected_connections_total", "", HostFormTrend, "ops", ComputeRate, nil},
	}
	for _, c := range cases {
		s, ok := LookupHost(FaceRedis, c.name)
		if !ok {
			t.Fatalf("关键指标 %s 不在位", c.name)
		}
		if s.Symbol != c.symbol {
			t.Fatalf("%s 指标名不符：got %s want %s", c.name, s.Symbol, c.symbol)
		}
		if s.Peer != c.peer {
			t.Fatalf("%s 对偶指标不符：got %s want %s", c.name, s.Peer, c.peer)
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
	}
}

// TestRedisHostThresholds 阈值在位：内存使用率 warn=90（官方 mixin RedisOutOfMemory 同界值）、
// 命中率 warn=90（below）、连接使用率 80/90、驱逐/被拒 warn=0。
func TestRedisHostThresholds(t *testing.T) {
	cases := []struct {
		name    string
		warn    float64
		crit    float64
		hasCrit bool
		dir     ThresholdDir
	}{
		{"memory_usage_pct", 90, 0, false, ThresholdAbove},
		{"hit_ratio_pct", 90, 0, false, ThresholdBelow},
		{"connection_usage_pct", 80, 90, true, ThresholdAbove},
		{"evicted_keys_rate", 0, 0, false, ThresholdAbove},
		{"rejected_connections_rate", 0, 0, false, ThresholdAbove},
	}
	for _, c := range cases {
		s, ok := LookupHost(FaceRedis, c.name)
		if !ok {
			t.Fatalf("%s 不在位", c.name)
		}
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
	}
}

// TestRedisHostPromQL PromQL 形态定版。
func TestRedisHostPromQL(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"memory_used_bytes", `redis_memory_used_bytes{device_id="7"}`},
		{"memory_usage_pct", `(redis_memory_used_bytes{device_id="7"} / redis_memory_max_bytes{device_id="7"} * 100) and (redis_memory_max_bytes{device_id="7"} > 0)`},
		{"hit_ratio_pct", `(rate(redis_keyspace_hits_total{device_id="7"}[8m]) / (rate(redis_keyspace_hits_total{device_id="7"}[8m]) + rate(redis_keyspace_misses_total{device_id="7"}[8m])) * 100) and ((rate(redis_keyspace_hits_total{device_id="7"}[8m]) + rate(redis_keyspace_misses_total{device_id="7"}[8m])) > 0)`},
		{"connected_clients", `redis_connected_clients{device_id="7"}`},
		{"connection_usage_pct", `(redis_connected_clients{device_id="7"} / redis_max_clients{device_id="7"} * 100) and (redis_max_clients{device_id="7"} > 0)`},
		{"db_keys", `redis_db_keys{device_id="7"}`},
		{"evicted_keys_rate", `rate(redis_evicted_keys_total{device_id="7"}[8m])`},
		{"rejected_connections_rate", `rate(redis_rejected_connections_total{device_id="7"}[8m])`},
	}
	for _, c := range cases {
		p, err := BuildHostPanel(FaceRedis, c.name, 7, 120)
		if err != nil {
			t.Fatalf("%s 生成失败：%v", c.name, err)
		}
		if p.PromQL != c.want {
			t.Fatalf("%s PromQL 不符：\n got %s\nwant %s", c.name, p.PromQL, c.want)
		}
	}
}

// TestRedisMemoryUsagePctMixinBound 内存使用率阈值与官方 mixin 同界（>90 warning），
// 且 maxmemory=0 边界注记在位（未设 maxmemory 的实例比值无意义）。
func TestRedisMemoryUsagePctMixinBound(t *testing.T) {
	s, ok := LookupHost(FaceRedis, "memory_usage_pct")
	if !ok {
		t.Fatalf("memory_usage_pct 不在位")
	}
	if s.Threshold == nil || s.Threshold.Warn != 90 || s.Threshold.Dir != ThresholdAbove {
		t.Fatalf("内存使用率应为 above 方向 warn=90（mixin 同界）")
	}
	if s.Note == "" || !strings.Contains(s.Note, "maxmemory") {
		t.Fatalf("memory_usage_pct 应注记 maxmemory=0 边界")
	}
}

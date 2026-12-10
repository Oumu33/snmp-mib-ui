package panelgen

// hostface_mysql_test.go —— MySQL 面符号集表驱动测试：条数定版、关键指标在位
// （指标名/图型/单位/计算口径/阈值）、PromQL 形态、复制线程状态枚举红线。

import (
	"testing"
)

// TestMySQLHostSymbolCount 条数定版：MySQL 面五组（连接数/QPS/慢查询/缓冲池/复制）共 11 条。
// 增删条目须连同本测试与本报告的清单一起改。
func TestMySQLHostSymbolCount(t *testing.T) {
	table := HostSymbols(FaceMySQL)
	if len(table) != 11 {
		t.Fatalf("MySQL 面符号集应为 11 条，got %d", len(table))
	}
}

// TestMySQLHostKeySymbols 关键指标在位：指标名（exporter 真名）、图型、单位、计算口径、索引标签。
func TestMySQLHostKeySymbols(t *testing.T) {
	cases := []struct {
		name        string
		symbol      string
		peer        string
		form        HostForm
		unit        string
		compute     HostCompute
		labelFilter string
	}{
		{"threads_connected", "mysql_global_status_threads_connected", "", HostFormTrend, "short", ComputeGauge, ""},
		{"connection_usage_pct", "mysql_global_status_threads_connected", "mysql_global_variables_max_connections", HostFormTrend, "percent", ComputeGaugeRatioPct, ""},
		{"qps", "mysql_global_status_queries", "", HostFormTrend, "ops", ComputeRate, ""},
		{"slow_queries_rate", "mysql_global_status_slow_queries", "", HostFormTrend, "ops", ComputeRate, ""},
		{"buffer_pool_hit_pct", "mysql_global_status_innodb_buffer_pool_reads", "mysql_global_status_innodb_buffer_pool_read_requests", HostFormTrend, "percent", ComputeBufferHitPct, ""},
		{"buffer_pool_data_pages", "mysql_global_status_buffer_pool_pages", "", HostFormTrend, "short", ComputeGauge, `state="data"`},
		{"buffer_pool_dirty_pages", "mysql_global_status_buffer_pool_dirty_pages", "", HostFormTrend, "short", ComputeGauge, ""},
		{"buffer_pool_size", "mysql_global_variables_innodb_buffer_pool_size", "", HostFormScalar, "bytes", ComputeGauge, ""},
		{"replica_lag", "mysql_slave_status_seconds_behind_master", "", HostFormTrend, "s", ComputeGauge, ""},
		{"replica_io_running", "mysql_slave_status_slave_io_running", "", HostFormStatus, "short", ComputeStatus, ""},
		{"replica_sql_running", "mysql_slave_status_slave_sql_running", "", HostFormStatus, "short", ComputeStatus, ""},
	}
	for _, c := range cases {
		s, ok := LookupHost(FaceMySQL, c.name)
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
		if s.LabelFilter != c.labelFilter {
			t.Fatalf("%s 标签过滤不符：got %s want %s", c.name, s.LabelFilter, c.labelFilter)
		}
	}
}

// TestMySQLHostThresholds 阈值在位：连接使用率 80/90、慢查询 warn=0、命中率 95/90（below）、
// 复制延迟 60/300。全部为建议值口径的条目不得冒充有据（见各条 Note）。
func TestMySQLHostThresholds(t *testing.T) {
	cases := []struct {
		name    string
		warn    float64
		crit    float64
		hasCrit bool
		dir     ThresholdDir
	}{
		{"connection_usage_pct", 80, 90, true, ThresholdAbove},
		{"slow_queries_rate", 0, 0, false, ThresholdAbove},
		{"buffer_pool_hit_pct", 95, 90, true, ThresholdBelow},
		{"replica_lag", 60, 300, true, ThresholdAbove},
	}
	for _, c := range cases {
		s, ok := LookupHost(FaceMySQL, c.name)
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

// TestMySQLHostPromQL PromQL 形态定版。
func TestMySQLHostPromQL(t *testing.T) {
	cases := []struct {
		name string
		want string
	}{
		{"threads_connected", `mysql_global_status_threads_connected{device_id="7"}`},
		{"connection_usage_pct", `(mysql_global_status_threads_connected{device_id="7"} / mysql_global_variables_max_connections{device_id="7"} * 100) and (mysql_global_variables_max_connections{device_id="7"} > 0)`},
		{"qps", `rate(mysql_global_status_queries{device_id="7"}[8m])`},
		{"slow_queries_rate", `rate(mysql_global_status_slow_queries{device_id="7"}[8m])`},
		{"buffer_pool_hit_pct", `(100 * (1 - rate(mysql_global_status_innodb_buffer_pool_reads{device_id="7"}[8m]) / rate(mysql_global_status_innodb_buffer_pool_read_requests{device_id="7"}[8m]))) and (rate(mysql_global_status_innodb_buffer_pool_read_requests{device_id="7"}[8m]) > 0)`},
		{"buffer_pool_data_pages", `mysql_global_status_buffer_pool_pages{device_id="7",state="data"}`},
		{"buffer_pool_dirty_pages", `mysql_global_status_buffer_pool_dirty_pages{device_id="7"}`},
		{"buffer_pool_size", `mysql_global_variables_innodb_buffer_pool_size{device_id="7"}`},
		{"replica_lag", `mysql_slave_status_seconds_behind_master{device_id="7"}`},
		{"replica_io_running", `mysql_slave_status_slave_io_running{device_id="7"}`},
		{"replica_sql_running", `mysql_slave_status_slave_sql_running{device_id="7"}`},
	}
	for _, c := range cases {
		p, err := BuildHostPanel(FaceMySQL, c.name, 7, 120)
		if err != nil {
			t.Fatalf("%s 生成失败：%v", c.name, err)
		}
		if p.PromQL != c.want {
			t.Fatalf("%s PromQL 不符：\n got %s\nwant %s", c.name, p.PromQL, c.want)
		}
	}
}

// TestMySQLReplicaStatusEnum 复制线程状态枚举定版（红线：不许默认涂绿）：
// 1=running（绿）、0=not_running（红，含 Connecting——exporter 源码 parseStatus 将
// No/off/disabled/Connecting 全映射 0），未登记值「未知」灰态。
func TestMySQLReplicaStatusEnum(t *testing.T) {
	for _, name := range []string{"replica_io_running", "replica_sql_running"} {
		s, ok := LookupHost(FaceMySQL, name)
		if !ok {
			t.Fatalf("%s 不在位", name)
		}
		if s.EnumName(1) != "running" || s.EnumColor(1) != "green" {
			t.Fatalf("%s 值 1 应显 running/绿", name)
		}
		if s.EnumName(0) != "not_running" || s.EnumColor(0) != "red" {
			t.Fatalf("%s 值 0 应显 not_running/红（No/Connecting 同为非运行态）", name)
		}
		if s.EnumName(9) != "未知" || s.EnumColor(9) != "gray" {
			t.Fatalf("%s 未登记值应显「未知」灰态", name)
		}
	}
}

// hostface_mysql.go —— 主机面符号集·MySQL（mysqld_exporter，MySQL 实例座位）。
//
// 指标名出处（钉版官方仓库，经 goproxy.cn 拉入模块缓存逐一核对）：
//   - github.com/prometheus/mysqld_exporter v0.21.0 源码：
//     collector/global_status.go（SHOW GLOBAL STATUS 通用路径 → mysql_global_status_<小写状态变量>，
//     validPrometheusName 小写化在 collector/global_variables.go；buffer_pool_pages{state}/
//     buffer_pool_dirty_pages/commands_total{command} 为特化路径，state="total" 在源码中被跳过）；
//     collector/global_variables.go（SHOW GLOBAL VARIABLES 通用路径 → mysql_global_variables_<小写变量>）；
//     collector/slave_status.go（SHOW SLAVE STATUS → mysql_slave_status_<小写列名>，typed gauge：
//     seconds_behind_master/slave_io_running/slave_sql_running；Yes/on→1，No/off/disabled/
//     Connecting→0，collector/collector.go parseStatus；标签 master_host/master_uuid/
//     channel_name/connection_name；MySQL 8.0.22+ 亦可能出 replica_* 列名变体）；
//   - mysqld-mixin/（官方 mixin）：alerts/general.yaml（mysql_up != 1 → critical）、
//     rules/rules.yaml（instance:mysql_slave_lag_seconds 录制规则同款指标）、
//     dashboards/mysql-overview.json；
//   - Grafana 公共仪表盘 7362（Percona MySQL Overview，本座已下载 JSON 实证）：
//     threads_connected 与 mysql_global_variables_max_connections 同图对照、
//     rate(mysql_global_status_queries)、rate(mysql_global_status_slow_queries)、
//     mysql_global_status_buffer_pool_pages{state="data"} 用法同源。
//
// 阈值口径：
//   - 连接使用率 80/90、慢查询 warn=0（出现即关注）、缓冲池命中率 95/90（below）、
//     复制延迟 60/300：官方 exporter 生态（mixin 告警只有 MySQLDown，无数值阈值；mixin 仪表盘
//     的分带为单值面板配色、非告警语义）无权威公开数值出处——按行业惯例登记为建议值，
//     合并线可按实例规格调整（如实注记，不冒充有据）。
package panelgen

// MySQLHostSymbols MySQL 面符号集（连接数/QPS/慢查询/缓冲池/复制五组，11 条）。
// Verified 依据：上列钉版官方源码逐一核对（采集在平台已跑通；指标名核对口径与验真口径的差异见报告）。
var MySQLHostSymbols = []*HostSymbol{
	{
		Face: FaceMySQL, Name: "threads_connected", Symbol: "mysql_global_status_threads_connected",
		Semantic: "当前连接数", SemanticEN: "Currently Connected Threads",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "short",
		Verified: true,
		Source:   "mysqld_exporter v0.21.0 collector/global_status.go（SHOW GLOBAL STATUS 通用路径，Threads_connected→小写）",
		Note:     "Threads_connected 原值（Gauge）；上限对照与占比口径见 connection_usage_pct",
	},
	{
		Face: FaceMySQL, Name: "connection_usage_pct", Symbol: "mysql_global_status_threads_connected",
		Semantic: "连接使用率", SemanticEN: "Connection Usage Ratio",
		Form: HostFormTrend, Compute: ComputeGaugeRatioPct, Unit: "percent",
		Peer:      "mysql_global_variables_max_connections",
		Threshold: &HostThreshold{Warn: 80, Crit: ptrF64(90), Dir: ThresholdAbove},
		Verified:  true,
		Source:    "mysqld_exporter v0.21.0 collector/global_status.go＋ collector/global_variables.go（max_connections→mysql_global_variables_max_connections）；Grafana 公共仪表盘 7362「MySQL Connections」同款三线对照用法",
		Note:      "threads_connected / max_connections×100（两 Gauge 相除）。80/90 为建议值（官方生态无权威公开数值出处，行业惯例与 CPU/磁盘分带一致），合并线可调",
	},
	{
		Face: FaceMySQL, Name: "qps", Symbol: "mysql_global_status_queries",
		Semantic: "每秒查询数", SemanticEN: "Queries per Second (QPS)",
		Form: HostFormTrend, Compute: ComputeRate, Unit: "ops",
		Verified: true,
		Source:   "mysqld_exporter v0.21.0 collector/global_status.go（Queries→mysql_global_status_queries）；Grafana 7362「Current QPS」同款用法",
		Note:     "Queries 计数器 rate（次/秒）；workload 相关，不设阈值。按命令拆分见 mysql_global_status_commands_total{command}（本集未收）",
	},
	{
		Face: FaceMySQL, Name: "slow_queries_rate", Symbol: "mysql_global_status_slow_queries",
		Semantic: "慢查询速率", SemanticEN: "Slow Queries Rate",
		Form: HostFormTrend, Compute: ComputeRate, Unit: "ops",
		Threshold: &HostThreshold{Warn: 0, Dir: ThresholdAbove},
		Verified:  true,
		Source:    "mysqld_exporter v0.21.0 collector/global_status.go（Slow_queries→mysql_global_status_slow_queries）；Grafana 7362「MySQL Slow Queries」同款用法",
		Note:      "Slow_queries 计数器 rate（次/秒）。warn=0＝窗口内出现慢查询即越界（慢日志治理口径：稳态应为 0）；crit 未登记（无权威公开出处）",
	},
	{
		Face: FaceMySQL, Name: "buffer_pool_hit_pct", Symbol: "mysql_global_status_innodb_buffer_pool_reads",
		Semantic: "缓冲池命中率", SemanticEN: "InnoDB Buffer Pool Hit Ratio",
		Form: HostFormTrend, Compute: ComputeBufferHitPct, Unit: "percent",
		Peer:      "mysql_global_status_innodb_buffer_pool_read_requests",
		Threshold: &HostThreshold{Warn: 95, Crit: ptrF64(90), Dir: ThresholdBelow},
		Verified:  true,
		Source:    "mysqld_exporter v0.21.0 collector/global_status.go（Innodb_buffer_pool_reads / Innodb_buffer_pool_read_requests→小写通用路径）",
		Note: "100×(1 - 物理读/逻辑读)（Innodb_buffer_pool_reads=从磁盘读页，read_requests=逻辑读请求，官方 SHOW GLOBAL STATUS 定义）。" +
			"95/90（below，越低越差）为建议值（行业惯例口径 95%+，官方生态无权威公开数值出处），合并线可调",
	},
	{
		Face: FaceMySQL, Name: "buffer_pool_data_pages", Symbol: "mysql_global_status_buffer_pool_pages",
		Semantic: "缓冲池数据页数", SemanticEN: "InnoDB Buffer Pool Data Pages",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "short",
		Labels: []string{"state"}, LabelFilter: `state="data"`,
		Verified: true,
		Source:   "mysqld_exporter v0.21.0 collector/global_status.go（globalStatusRE 特化：buffer_pool_pages{state=data|free|misc|old}，state=\"total\" 被源码跳过）",
		Note:     "按 state 分列 Gauge；本条登记 data 态（数据页）。容量绝对值（字节）见 buffer_pool_size",
	},
	{
		Face: FaceMySQL, Name: "buffer_pool_dirty_pages", Symbol: "mysql_global_status_buffer_pool_dirty_pages",
		Semantic: "缓冲池脏页数", SemanticEN: "InnoDB Buffer Pool Dirty Pages",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "short",
		Verified: true,
		Source:   "mysqld_exporter v0.21.0 collector/global_status.go（特化路径：dirty 态单独指标 buffer_pool_dirty_pages）",
		Note:     "脏页常驻量高位提示刷脏压力（相对 data 页占比看趋势）；不设阈值（与实例写负载/页大小相关）",
	},
	{
		Face: FaceMySQL, Name: "buffer_pool_size", Symbol: "mysql_global_variables_innodb_buffer_pool_size",
		Semantic: "缓冲池容量", SemanticEN: "InnoDB Buffer Pool Size",
		Form: HostFormScalar, Compute: ComputeGauge, Unit: "bytes",
		Verified: true,
		Source:   "mysqld_exporter v0.21.0 collector/global_variables.go（innodb_buffer_pool_size→mysql_global_variables_innodb_buffer_pool_size，SHOW GLOBAL VARIABLES 通用 Gauge）",
		Note:     "实例配置值（标量卡）；与 buffer_pool_data_pages 对照看水位。配置量不设阈值",
	},
	{
		Face: FaceMySQL, Name: "replica_lag", Symbol: "mysql_slave_status_seconds_behind_master",
		Semantic: "复制延迟", SemanticEN: "Replica Lag Seconds",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "s",
		Labels:    []string{"master_host", "channel_name"},
		Threshold: &HostThreshold{Warn: 60, Crit: ptrF64(300), Dir: ThresholdAbove},
		Verified:  true,
		Source:    "mysqld_exporter v0.21.0 collector/slave_status.go（typed gauge：seconds_behind_master；SHOW SLAVE STATUS 列小写）；官方 mixin rules.yaml 录制规则 instance:mysql_slave_lag_seconds 同款指标",
		Note: "Seconds_Behind_Master 原值（秒）。60/300 为建议值（官方 mixin 告警仅 MySQLDown、无数值延迟阈值；行业惯例口径），合并线可调。" +
			"官方 mixin 已给出扣减 sql_delay 的录制规则（instance:mysql_slave_lag_seconds），有延迟复制配置时建议改用录制序列",
	},
	{
		Face: FaceMySQL, Name: "replica_io_running", Symbol: "mysql_slave_status_slave_io_running",
		Semantic: "复制 IO 线程状态", SemanticEN: "Replica IO Thread State",
		Form: HostFormStatus, Compute: ComputeStatus, Unit: "short",
		Labels:   []string{"master_host", "channel_name"},
		Enum:     map[int64]string{1: "running", 0: "not_running"},
		Verified: true,
		Source:   "mysqld_exporter v0.21.0 collector/slave_status.go（typed gauge：slave_io_running）＋ collector/collector.go parseStatus（Yes→1；No/Connecting→0）",
		Note: "SHOW SLAVE STATUS Slave_IO_Running 列值映射：Yes=1（绿）、No/Connecting=0（红，Connecting 亦为非运行态——源码注释明示）；" +
			"枚举只认登记值，其余显「未知」灰态。MySQL 8.0.22+ 列名变体 Replica_IO_Running（源码 slaveStatusMetricTypes 同登记 replica_io_running）由采集侧按列名出对应指标，本条按经典列名登记",
	},
	{
		Face: FaceMySQL, Name: "replica_sql_running", Symbol: "mysql_slave_status_slave_sql_running",
		Semantic: "复制 SQL 线程状态", SemanticEN: "Replica SQL Thread State",
		Form: HostFormStatus, Compute: ComputeStatus, Unit: "short",
		Labels:   []string{"master_host", "channel_name"},
		Enum:     map[int64]string{1: "running", 0: "not_running"},
		Verified: true,
		Source:   "mysqld_exporter v0.21.0 collector/slave_status.go（typed gauge：slave_sql_running）＋ collector/collector.go parseStatus（Yes→1；No→0）",
		Note:     "SHOW SLAVE STATUS Slave_SQL_Running 列值映射：Yes=1（绿）、No=0（红）；枚举只认登记值，其余显「未知」灰态。列名变体同 replica_io_running 注",
	},
}

// init 自注册进主机面注册表（既有文件零改动；注册法见 hostface.go 头注）。
func init() {
	registerHostSymbols(MySQLHostSymbols)
}

// hostface_redis.go —— 主机面符号集·Redis（redis_exporter，Redis 实例座位）。
//
// 指标名出处（钉版官方仓库，经 goproxy.cn 拉入模块缓存逐一核对）：
//   - github.com/oliver006/redis_exporter v1.99.0 源码 exporter/exporter.go：
//     INFO 字段改名映射（used_memory→redis_memory_used_bytes、maxmemory→redis_memory_max_bytes、
//     maxclients→redis_max_clients、mem_fragmentation_ratio→redis_mem_fragmentation_ratio、
//     total_commands_processed→redis_commands_processed_total、evicted_keys→redis_evicted_keys_total、
//     keyspace_hits/misses→redis_keyspace_hits_total/redis_keyspace_misses_total、
//     rejected_connections→redis_rejected_connections_total、connected_slaves→redis_connected_slaves）；
//     exporter/info.go（db_keys/db_keys_expiring，label db）；exporter/exporter_test.go、http_test.go
//     （redis_connected_clients、redis_config_maxclients 实测样例佐证）；
//   - contrib/redis-mixin/（官方 mixin）v1.99.0：alerts/redis.libsonnet
//     （RedisDown: redis_up==0 → critical；RedisOutOfMemory: redis_memory_used_bytes/
//     redis_total_system_memory_bytes×100 > 90 → warning；RedisTooManyConnections: 阈值可配）；
//     rules/redis.libsonnet（redis_memory_fragmentation_ratio = used_rss/used 录制规则）。
//
// 阈值口径：
//   - 内存使用率 warn=90：官方 mixin RedisOutOfMemory 以 >90%（warning）为界——有据
//     （注：mixin 分母为 total_system_memory_bytes 且需 --include-system-metrics 开启；
//     本条改用 maxmemory 口径（redis_memory_max_bytes），语义见条目 Note；crit 未登记）。
//   - 命中率 warn=90（below）、连接使用率 80/90、驱逐/被拒连接 warn=0（出现即关注）：
//     官方生态无权威公开数值出处（mixin 连接阈值为可配项、默认 100 为示例值不宜引用），
//     按行业惯例登记为建议值，合并线可调（如实注记）。
package panelgen

// RedisHostSymbols Redis 面符号集（内存/命中率/连接数/键数/驱逐数五组，8 条）。
// Verified 依据：上列钉版官方源码逐一核对（采集在平台已跑通；指标名核对口径与验真口径的差异见报告）。
var RedisHostSymbols = []*HostSymbol{
	{
		Face: FaceRedis, Name: "memory_used_bytes", Symbol: "redis_memory_used_bytes",
		Semantic: "内存已用", SemanticEN: "Memory Used",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "bytes",
		Verified: true,
		Source:   "redis_exporter v1.99.0 exporter/exporter.go INFO 改名映射（used_memory→memory_used_bytes）",
		Note:     "INFO used_memory 原值（字节）；占比口径见 memory_usage_pct",
	},
	{
		Face: FaceRedis, Name: "memory_usage_pct", Symbol: "redis_memory_used_bytes",
		Semantic: "内存使用率", SemanticEN: "Memory Usage Ratio",
		Form: HostFormTrend, Compute: ComputeGaugeRatioPct, Unit: "percent",
		Peer:      "redis_memory_max_bytes",
		Threshold: &HostThreshold{Warn: 90, Dir: ThresholdAbove},
		Verified:  true,
		Source:    "redis_exporter v1.99.0 exporter/exporter.go（maxmemory→redis_memory_max_bytes）；官方 mixin alerts/redis.libsonnet RedisOutOfMemory（>90 → warning）",
		Note: "used / maxmemory×100。warn=90 有据（官方 mixin 告警同界值；mixin 分母为 total_system_memory_bytes 且需开启 include-system-metrics，本条为 maxmemory 口径）。" +
			"实例未设 maxmemory 时 redis_memory_max_bytes=0（README 明示），比值无意义——出图前须以 redis_memory_max_bytes>0 判定（合并线处理，此为已知边界）；crit 未登记",
	},
	{
		Face: FaceRedis, Name: "hit_ratio_pct", Symbol: "redis_keyspace_hits_total",
		Semantic: "缓存命中率", SemanticEN: "Keyspace Hit Ratio",
		Form: HostFormTrend, Compute: ComputeCounterHitPct, Unit: "percent",
		Peer:      "redis_keyspace_misses_total",
		Threshold: &HostThreshold{Warn: 90, Dir: ThresholdBelow},
		Verified:  true,
		Source:    "redis_exporter v1.99.0 exporter/exporter.go INFO 改名映射（keyspace_hits/misses→redis_keyspace_hits_total/redis_keyspace_misses_total）",
		Note:      "rate(hits)/(rate(hits)+rate(misses))×100（计数器先 rate 再相除）。warn=90（below，越低越差）为建议值（无权威公开出处），合并线可调",
	},
	{
		Face: FaceRedis, Name: "connected_clients", Symbol: "redis_connected_clients",
		Semantic: "当前连接数", SemanticEN: "Connected Clients",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "short",
		Verified: true,
		Source:   "redis_exporter v1.99.0 exporter/exporter.go（INFO connected_clients→redis_connected_clients；exporter_test.go 实测样例佐证）",
		Note:     "INFO connected_clients 原值；上限占比口径见 connection_usage_pct。官方 mixin RedisTooManyConnections 为绝对值阈值（可配项）",
	},
	{
		Face: FaceRedis, Name: "connection_usage_pct", Symbol: "redis_connected_clients",
		Semantic: "连接使用率", SemanticEN: "Connection Usage Ratio",
		Form: HostFormTrend, Compute: ComputeGaugeRatioPct, Unit: "percent",
		Peer:      "redis_max_clients",
		Threshold: &HostThreshold{Warn: 80, Crit: ptrF64(90), Dir: ThresholdAbove},
		Verified:  true,
		Source:    "redis_exporter v1.99.0 exporter/exporter.go INFO 改名映射（maxclients→redis_max_clients）＋（connected_clients 同上条）",
		Note:      "connected_clients / max_clients×100（两 Gauge 相除）。80/90 为建议值（无权威公开出处，与连接类口径一致），合并线可调；CONFIG GET 口径另有 redis_config_maxclients（http_test.go 佐证），本条取 INFO 口径",
	},
	{
		Face: FaceRedis, Name: "db_keys", Symbol: "redis_db_keys",
		Semantic: "键数量", SemanticEN: "Keys per DB",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "short",
		Labels:   []string{"db"},
		Verified: true,
		Source:   "redis_exporter v1.99.0 exporter/info.go（db_keys，label db）",
		Note:     "按 db 分列的键总数（Gauge）；workload 相关，不设阈值。过期键数另有 redis_db_keys_expiring{db}（本集未收）",
	},
	{
		Face: FaceRedis, Name: "evicted_keys_rate", Symbol: "redis_evicted_keys_total",
		Semantic: "键驱逐速率", SemanticEN: "Evicted Keys Rate",
		Form: HostFormTrend, Compute: ComputeRate, Unit: "ops",
		Threshold: &HostThreshold{Warn: 0, Dir: ThresholdAbove},
		Verified:  true,
		Source:    "redis_exporter v1.99.0 exporter/exporter.go INFO 改名映射（evicted_keys→redis_evicted_keys_total）",
		Note:      "evicted_keys 计数器 rate（次/秒）。warn=0＝窗口内出现驱逐即越界（驱逐=内存压力信号，配 maxmemory-policy 淘汰策略的实例为常态工作项、无淘汰策略的实例为容量告警——按实例策略解读）；crit 未登记",
	},
	{
		Face: FaceRedis, Name: "rejected_connections_rate", Symbol: "redis_rejected_connections_total",
		Semantic: "被拒连接速率", SemanticEN: "Rejected Connections Rate",
		Form: HostFormTrend, Compute: ComputeRate, Unit: "ops",
		Threshold: &HostThreshold{Warn: 0, Dir: ThresholdAbove},
		Verified:  true,
		Source:    "redis_exporter v1.99.0 exporter/exporter.go INFO 改名映射（rejected_connections→redis_rejected_connections_total）",
		Note:      "rejected_connections 计数器 rate（次/秒，maxmemory/连接上限触发的 maxclients 拒绝）。warn=0＝出现即越界；crit 未登记",
	},
}

// init 自注册进主机面注册表（既有文件零改动；注册法见 hostface.go 头注）。
func init() {
	registerHostSymbols(RedisHostSymbols)
}

// hostface_windows.go —— 主机面符号集·windows_exporter（Windows 主机座位）。
//
// 指标名出处（钉版官方仓库，经 goproxy.cn 拉入模块缓存逐一核对）：
//   - github.com/prometheus-community/windows_exporter v0.32.1 tag 源码
//     （internal/collector/{cpu,memory,logical_disk,net,service}）＋ v0.32.1 tag docs
//     （docs/collector.{cpu,memory,logical_disk,net,service}.md）；
//   - master 分支 internal/collector/cpu/cpu.go 源码交叉核对（指标名与 v0.32.1 一致；
//     master 文档页滞后，以源码为准）；
//   - v0.30.9 tag docs 佐证 memory/logical_disk 命名自 0.30 起即为现行名 → 版本地板 ≥ v0.30；
//   - 0.32 改名对照：docs/upgrade/0.32.md 改名表（windows_cpu_time_total →
//     windows_cpu_time_seconds_total，同值改名）→ 旧名落首条 Aliases。
//
// 阈值口径：
//   - CPU>80% 为既定口径（任务书）；windows_exporter 官方文档 collector.cpu.md 告警示例
//     亦用 >80（severity: warning）——warn=80 有据；crit=90 为建议值（无权威公开出处，见注）。
//   - 内存>85% 为既定口径（任务书）——warn=85；官方文档 collector.memory.md 告警示例
//     「MemoryLow >90（warning）」——crit=90 有据。
//   - 磁盘 80/90 有据：Grafana 公共仪表盘 14694「Hard Disk Usage」面板阈值带
//     （绿→80 黄→90 红，本座已下载仪表盘 JSON 实证）；官方文档 collector.logical_disk.md
//     告警示例另用 >95（severity: high），注于条目。
//   - 网络流量不设阈值：占比口径依赖 windows_net_current_bandwidth_bytes（链路带宽相关），
//     官方文档告警示例为「rate(bytes_total)/current_bandwidth×100 > 95」，交合并线按链路自选。
package panelgen

// WindowsHostSymbols windows 面符号集（CPU/内存/磁盘/网络/服务状态五组，10 条）。
// Verified 依据：上列钉版官方源码/文档逐一核对（非真机 walk——采集在平台已跑通，
// 指标名核对口径与验真口径的差异见各条 Note 与报告）。
var WindowsHostSymbols = []*HostSymbol{
	{
		Face: FaceWindows, Name: "cpu_used_pct", Symbol: "windows_cpu_time_seconds_total",
		Aliases:  []string{"windows_cpu_time_total"},
		Semantic: "CPU 使用率", SemanticEN: "CPU Utilization",
		Form: HostFormTrend, Compute: ComputeCPUUsedPct, Unit: "percent",
		LabelFilter: `mode="idle"`,
		Threshold:   &HostThreshold{Warn: 80, Crit: ptrF64(90), Dir: ThresholdAbove},
		Verified:    true,
		Source:      "windows_exporter v0.32.1 internal/collector/cpu/cpu.go（BuildFQName \"time_seconds_total\"）＋ docs/collector.cpu.md",
		Note: "100 - rate(idle)×100，官方文档告警示例同口径（示例用 irate[2m]，本包统一 rate＋RateWindow）。" +
			"0.32 改名（旧名 windows_cpu_time_total 落 Aliases，docs/upgrade/0.32.md 改名表：同值改名）。" +
			"官方告警示例 >80（warning）；crit=90 为建议值（无权威公开出处，合并线可调）；>80 为既定口径",
	},
	{
		Face: FaceWindows, Name: "mem_available_bytes", Symbol: "windows_memory_available_bytes",
		Semantic: "可用物理内存", SemanticEN: "Available Physical Memory",
		Form: HostFormTrend, Compute: ComputeGauge, Unit: "bytes",
		Verified: true,
		Source:   "windows_exporter v0.32.1 internal/collector/memory/memory.go＋ docs/collector.memory.md（v0.30.9 tag docs 同名，地板 ≥v0.30）",
		Note:     "立即可用于分配的物理内存（standby/free/zero 三表之和，官方定义）；绝对量不设阈值，占比口径见 mem_used_pct",
	},
	{
		Face: FaceWindows, Name: "mem_used_pct", Symbol: "windows_memory_physical_free_bytes",
		Semantic: "内存使用率", SemanticEN: "Memory Utilization",
		Form: HostFormTrend, Compute: ComputeUsedPct, Unit: "percent",
		Peer:      "windows_memory_physical_total_bytes",
		Threshold: &HostThreshold{Warn: 85, Crit: ptrF64(90), Dir: ThresholdAbove},
		Verified:  true,
		Source:    "windows_exporter v0.32.1 internal/collector/memory/memory.go＋ docs/collector.memory.md「Useful queries：100 - 100×free/total」",
		Note:      "(1 - free/total)×100，官方文档 Useful queries 同口径。warn=85 为既定口径；官方告警示例「MemoryLow >90（warning）」→ crit=90 有据",
	},
	{
		Face: FaceWindows, Name: "disk_used_pct", Symbol: "windows_logical_disk_free_bytes",
		Semantic: "磁盘使用率", SemanticEN: "Disk Utilization",
		Form: HostFormTrend, Compute: ComputeUsedPct, Unit: "percent",
		Labels: []string{"volume"}, Peer: "windows_logical_disk_size_bytes",
		Threshold: &HostThreshold{Warn: 80, Crit: ptrF64(90), Dir: ThresholdAbove},
		Verified:  true,
		Source:    "windows_exporter v0.32.1 internal/collector/logical_disk/logical_disk.go＋ docs/collector.logical_disk.md「Useful queries：100 - 100×free/size」",
		Note: "按 volume 分卷；官方文档注明 free/size 每 10–15 分钟刷新（Windows 性能计数器同行为）。" +
			"80/90 有据：Grafana 公共仪表盘 14694「Hard Disk Usage」阈值带（绿→80 黄→90 红）；官方告警示例另用 >95（high），供合并线选档",
	},
	{
		Face: FaceWindows, Name: "disk_iops", Symbol: "windows_logical_disk_reads_total",
		Semantic: "磁盘 IOPS", SemanticEN: "Disk IOPS",
		Form: HostFormTrend, Compute: ComputeRateSumPair, Unit: "ops",
		Labels: []string{"volume"}, Peer: "windows_logical_disk_writes_total",
		Verified: true,
		Source:   "windows_exporter v0.32.1 internal/collector/logical_disk/logical_disk.go（reads_total/writes_total）＋ docs/collector.logical_disk.md「Calculate rate of total IOPS」",
		Note:     "读+写操作速率合计（官方文档同口径示例）；workload 相关，不设阈值",
	},
	{
		Face: FaceWindows, Name: "disk_read_bps", Symbol: "windows_logical_disk_read_bytes_total",
		Semantic: "磁盘读吞吐", SemanticEN: "Disk Read Throughput",
		Form: HostFormTrend, Compute: ComputeRate, Unit: "Bps",
		Labels:   []string{"volume"},
		Verified: true,
		Source:   "windows_exporter v0.32.1 internal/collector/logical_disk/logical_disk.go（read_bytes_total）＋ docs/collector.logical_disk.md",
		Note:     "字节/秒（Bps），不做 ×8（磁盘吞吐行业惯例按字节计，区别于网络面 bps）；workload 相关，不设阈值",
	},
	{
		Face: FaceWindows, Name: "disk_write_bps", Symbol: "windows_logical_disk_write_bytes_total",
		Semantic: "磁盘写吞吐", SemanticEN: "Disk Write Throughput",
		Form: HostFormTrend, Compute: ComputeRate, Unit: "Bps",
		Labels:   []string{"volume"},
		Verified: true,
		Source:   "windows_exporter v0.32.1 internal/collector/logical_disk/logical_disk.go（write_bytes_total）＋ docs/collector.logical_disk.md",
		Note:     "字节/秒（Bps），不做 ×8；workload 相关，不设阈值",
	},
	{
		Face: FaceWindows, Name: "net_in_bps", Symbol: "windows_net_bytes_received_total",
		Semantic: "网络入流量", SemanticEN: "Network In Traffic",
		Form: HostFormTrend, Compute: ComputeRate8, Unit: "bps",
		Labels:   []string{"nic"},
		Verified: true,
		Source:   "windows_exporter v0.32.1 internal/collector/net/net.go（bytes_received_total，label nic）＋ docs/collector.net.md",
		Note: "rate×8 换算比特/秒（×8 在 PromQL 里显形，与 SNMP 面同规矩）。不设阈值：占比口径依赖链路带宽 " +
			"windows_net_current_bandwidth_bytes（官方告警示例为 >95% 带宽占比），交合并线按链路自选",
	},
	{
		Face: FaceWindows, Name: "net_out_bps", Symbol: "windows_net_bytes_sent_total",
		Semantic: "网络出流量", SemanticEN: "Network Out Traffic",
		Form: HostFormTrend, Compute: ComputeRate8, Unit: "bps",
		Labels:   []string{"nic"},
		Verified: true,
		Source:   "windows_exporter v0.32.1 internal/collector/net/net.go（bytes_sent_total，label nic）＋ docs/collector.net.md",
		Note:     "rate×8 换算比特/秒；同 net_in_bps 不设阈值（官方告警示例为 >95% 带宽占比）",
	},
	{
		Face: FaceWindows, Name: "service_running", Symbol: "windows_service_state",
		Semantic: "服务运行状态", SemanticEN: "Windows Service State",
		Form: HostFormStatus, Compute: ComputeStatus, Unit: "short",
		Labels: []string{"service"}, LabelFilter: `state="running"`,
		Enum:     map[int64]string{1: "running", 0: "not_running"},
		Verified: true,
		Source:   "windows_exporter v0.32.1 internal/collector/service/service.go（windows_service_state，labels service/state；状态集 stopped/start pending/stop pending/running/continue pending/pause pending/paused/unknown）＋ docs/collector.service.md",
		Note: "查询形态 {state=\"running\"}：1=running（绿），0=非 running（红，官方告警示例「{state=\"running\"}==0 → Service down」同口径）；" +
			"枚举只认登记值，其余显「未知」灰态。0.32 起标签 name→service（v0.32.1 docs 实证）；≤0.31 采集侧标签为 name，合并线按采集版本对齐图例",
	},
}

// init 自注册进主机面注册表（既有文件零改动；注册法见 hostface.go 头注）。
func init() {
	registerHostSymbols(WindowsHostSymbols)
}

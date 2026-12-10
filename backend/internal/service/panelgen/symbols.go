// symbols.go —— 非 SNMP 数据源符号集（第四包件二 ZV391）。
//
// 覆盖五类已落库数据源：DCGM/GPU、VMware/vSphere、Proxmox VE、windows_exporter、
// 数据库 exporter（mysql＋redis）。指标名一律取验证平台 VictoriaMetrics 实查到的真实
// 指标族（192.0.2.150:8427 /select/0/prometheus，2026-11-28 实查；原始实查清单存
// prep 报告附证据），含 VictoriaMetrics 入库归一化后缀（_gauge/_counter/_value）——
// PromQL 必须用归一化真名查询，文档臆造名一律不收。
//
// 配图规则定版口径（用户 2026-11-27 终版，与 builder.go 图元规格表一致）：
//   - 判型先对象基数（LayoutFor）：≤8 个对象多线同图/并列小卡，>8 个对象聚合＋TopN＋清单＋单机下钻
//     （Parts 通用展开；GPU 8 卡样板即 MultiMax 边界）；
//   - 本表定死性质后按 builder.go 性质→图型：百分比→仪表、计数器→rate 趋势、容量→大数字卡＋单位缩放、
//     状态量→状态色块（未登记值灰态，禁涂绿）；
//   - 阈值定版：CPU>80%、内存>85%、温度>60°C、存储>85%（percentunit 比值指标按 0-1 折算阈值）。
//
// 本表只登记「名字＋量纲已在平台实测」的条目；名字在库但量纲未实测、或库里没有的
// （如 mysql 复制序列），一律不进表，列报告「待实查」清单——不许硬编。
package panelgen

import (
	"fmt"
	"strings"
)

// SourceFamily 数据源家族键（五类，数据库拆 mysql/redis 两个家族）。
type SourceFamily string

const (
	FamilyDCGM    SourceFamily = "dcgm"    // dcgm-exporter（NVIDIA GPU）
	FamilyVSphere SourceFamily = "vsphere" // vmware_exporter（vCenter/ESXi）
	FamilyPVE     SourceFamily = "pve"     // prometheus-pve-exporter
	FamilyWindows SourceFamily = "windows" // windows_exporter
	FamilyMySQL   SourceFamily = "mysql"   // mysqld (mysqld_exporter)
	FamilyRedis   SourceFamily = "redis"   // redis (redis_exporter)
)

// SourceSymbol 一条非 SNMP 数据源符号。Symbol 是平台库真名（含归一化后缀），
// PromQL 直接以该名查询。RatioPeer 登记简单比值（同标签集两指标相除）的分母，
// api 层 ratio 分支据 asMapping 的 Kind=KindRatioPct 拼装 num/den×100。
type SourceSymbol struct {
	Symbol      string           // 平台库真名（含 _gauge/_counter/_value 后缀）
	Family      SourceFamily     // 所属家族
	Zh, En      string           // 语义名（中/英）
	Syntax      string           // 计量语法标签：counter|gauge（树/说明参考，不驱动规则）
	Nature      Nature           // Nature 定死性质
	Unit        string           // Grafana unit id（与真值量纲一致）
	Counter     bool             // true=需 rate()（计数器语义）
	Bits        bool             // true=字节计数 ×8 出 bps
	ScaleDiv    float64          // 原值除数（0/1=不除）
	Thresholds  []Threshold      // 定版阈值（percentunit 指标按 0-1 值域配）
	IndexLabel  string           // 对象/索引标签（平台实查标签结构，图例与下钻对象）
	Enum        map[int64]string // 状态量值域（Nature=status 时必填，未登记值灰态）
	RatioPeer   string           // 简单比值分母指标真名（空=非比值）
	RatioFilter string           // 比值两侧附加标签过滤（进 PromQL 两侧选择器）
	Note        string           // 验源注记（平台实查口径）
}

// VerifiedOn 各家族指标的验源口径：全部来自验证平台 VictoriaMetrics 指标族实查
// （http://192.0.2.150:8427/select/0/prometheus，2026-11-28）＋样本序列标签实查。
// 平台库无此名的指标不许进表；状态枚举值以 exporter 文档语义＋平台实测值为准。
const VerifiedOn = "验证平台 VM 实查 2026-11-28（192.0.2.150:8427）"

// SourceSymbols 五类数据源符号集。名字全部来自平台库实查清单；性质/单位/阈值按
// 定版口径配死，选指标即出成品图。验证平台库内各族完整清单见报告附证据。
var SourceSymbols = []SourceSymbol{
	// ---------- DCGM/GPU（dcgm-exporter；对象=gpu 标签，多卡聚合＋TopN＋单卡下钻） ----------
	{Symbol: "DCGM_FI_DEV_GPU_UTIL_gauge", Family: FamilyDCGM, Zh: "GPU 利用率", En: "GPU utilization",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percent", IndexLabel: "gpu", Note: VerifiedOn},
	{Symbol: "DCGM_FI_DEV_MEM_COPY_UTIL_gauge", Family: FamilyDCGM, Zh: "显存带宽利用率", En: "GPU memory bandwidth utilization",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percent", IndexLabel: "gpu", Note: VerifiedOn},
	{Symbol: "DCGM_FI_DEV_FB_USED_gauge", Family: FamilyDCGM, Zh: "显存已用", En: "GPU framebuffer used",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "mbytes", IndexLabel: "gpu",
		Note: VerifiedOn + "；值域实测 51-67k MiB"},
	{Symbol: "DCGM_FI_DEV_FB_FREE_gauge", Family: FamilyDCGM, Zh: "显存剩余", En: "GPU framebuffer free",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "mbytes", IndexLabel: "gpu",
		Note: VerifiedOn + "；与 USED 同索引成对"},
	{Symbol: "DCGM_FI_DEV_GPU_TEMP_gauge", Family: FamilyDCGM, Zh: "GPU 温度", En: "GPU temperature",
		Syntax: "gauge", Nature: NatureGauge, Unit: "celsius", Thresholds: []Threshold{{Value: 60, Color: "red"}},
		IndexLabel: "gpu", Note: VerifiedOn + "；值域实测 56-73°C，阈值 60°C 定版口径"},
	{Symbol: "DCGM_FI_DEV_POWER_USAGE_gauge", Family: FamilyDCGM, Zh: "GPU 功耗", En: "GPU power draw",
		Syntax: "gauge", Nature: NatureGauge, Unit: "watt", IndexLabel: "gpu",
		Note: VerifiedOn + "；值域实测 295-560W"},
	{Symbol: "DCGM_FI_DEV_ECC_SBE_VOL_TOTAL_gauge", Family: FamilyDCGM, Zh: "ECC 单比特错误（累计）", En: "ECC single-bit errors (cumulative)",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "gpu",
		Note: VerifiedOn + "；dcgm-exporter 原生 gauge 口径，值随生命周期累计"},
	{Symbol: "DCGM_FI_DEV_ECC_DBE_VOL_TOTAL_gauge", Family: FamilyDCGM, Zh: "ECC 双比特错误（累计）", En: "ECC double-bit errors (cumulative)",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "gpu",
		Note: VerifiedOn + "；同上"},
	{Symbol: "DCGM_FI_DEV_SM_CLOCK_gauge", Family: FamilyDCGM, Zh: "SM 时钟", En: "SM clock",
		Syntax: "gauge", Nature: NatureGauge, Unit: "Mhertz", IndexLabel: "gpu", Note: VerifiedOn},
	{Symbol: "DCGM_FI_DEV_MEM_CLOCK_gauge", Family: FamilyDCGM, Zh: "显存时钟", En: "Memory clock",
		Syntax: "gauge", Nature: NatureGauge, Unit: "Mhertz", IndexLabel: "gpu", Note: VerifiedOn},
	{Symbol: "DCGM_FI_DEV_XID_ERRORS_gauge", Family: FamilyDCGM, Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "gpu",
		En: "XID error code", Zh: "XID 错误码",
		Note: VerifiedOn + "；0=正常（近期错误码），非 0 按驱动文档查码表"},
	{Symbol: "DCGM_FI_DEV_COUNT_gauge", Family: FamilyDCGM, Zh: "可见卡数", En: "Visible GPU count",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "gpu", Note: VerifiedOn},

	// ---------- VMware/vSphere（vmware_exporter；主机对象=esxhostname，VM 对象=vmname，
	// 数据存储对象=dsname；多主机/多 VM 按基数分档：几十台起聚合＋TopN＋清单＋下钻） ----------
	{Symbol: "vsphere_host_cpu_usage_average", Family: FamilyVSphere, Zh: "主机 CPU 使用率", En: "Host CPU usage",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percent", Thresholds: []Threshold{{Value: 80, Color: "red"}},
		IndexLabel: "esxhostname", Note: VerifiedOn + "；vSphere cpu:usage 口径 0-100%，实测 17-26"},
	{Symbol: "vsphere_host_cpu_utilization_average", Family: FamilyVSphere, Zh: "主机 CPU 利用率（含开销）", En: "Host CPU utilization (incl. overhead)",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percent", Thresholds: []Threshold{{Value: 80, Color: "red"}},
		IndexLabel: "esxhostname", Note: VerifiedOn},
	{Symbol: "vsphere_host_cpu_usagemhz_average", Family: FamilyVSphere, Zh: "主机 CPU 用量（MHz）", En: "Host CPU usage (MHz)",
		Syntax: "gauge", Nature: NatureGauge, Unit: "Mhertz", IndexLabel: "esxhostname", Note: VerifiedOn},
	{Symbol: "vsphere_host_mem_usage_average", Family: FamilyVSphere, Zh: "主机内存使用率", En: "Host memory usage",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percent", Thresholds: []Threshold{{Value: 85, Color: "red"}},
		IndexLabel: "esxhostname", Note: VerifiedOn + "；超分场景可 >100%（气球/交换时）"},
	{Symbol: "vsphere_host_mem_granted_average", Family: FamilyVSphere, Zh: "主机已授内存", En: "Host memory granted",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "kbytes", IndexLabel: "esxhostname", Note: VerifiedOn + "；vSphere 内存口径 KB"},
	{Symbol: "vsphere_host_mem_consumed_average", Family: FamilyVSphere, Zh: "主机消耗内存", En: "Host memory consumed",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "kbytes", IndexLabel: "esxhostname", Note: VerifiedOn},
	{Symbol: "vsphere_vm_cpu_usage_average", Family: FamilyVSphere, Zh: "VM CPU 使用率", En: "VM CPU usage",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percent", Thresholds: []Threshold{{Value: 80, Color: "red"}},
		IndexLabel: "vmname", Note: VerifiedOn + "；实测 4-6（低载样板）"},
	{Symbol: "vsphere_vm_mem_usage_average", Family: FamilyVSphere, Zh: "VM 内存使用率", En: "VM memory usage",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percent", Thresholds: []Threshold{{Value: 85, Color: "red"}},
		IndexLabel: "vmname", Note: VerifiedOn},
	{Symbol: "vsphere_vm_mem_granted_average", Family: FamilyVSphere, Zh: "VM 已授内存", En: "VM memory granted",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "kbytes", IndexLabel: "vmname", Note: VerifiedOn},
	{Symbol: "vsphere_vm_disk_maxTotalLatency_latest", Family: FamilyVSphere, Zh: "VM 磁盘最大时延", En: "VM disk max latency",
		Syntax: "gauge", Nature: NatureGauge, Unit: "ms", IndexLabel: "vmname", Note: VerifiedOn},
	{Symbol: "vsphere_datastore_disk_used_latest", Family: FamilyVSphere, Zh: "数据存储已用", En: "Datastore used",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "kbytes", IndexLabel: "dsname",
		RatioPeer: "vsphere_datastore_disk_capacity_latest",
		Note:      VerifiedOn + "；实测 LocalDS_0 ≈ 197GiB；RatioPeer 拼用量比 used/capacity×100（存储>85% 定版阈值）"},
	{Symbol: "vsphere_datastore_disk_provisioned_latest", Family: FamilyVSphere, Zh: "数据存储已置备", En: "Datastore provisioned",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "kbytes", IndexLabel: "dsname", Note: VerifiedOn},
	{Symbol: "vsphere_datastore_disk_capacity_latest", Family: FamilyVSphere, Zh: "数据存储总容量", En: "Datastore capacity",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "kbytes", IndexLabel: "dsname", Note: VerifiedOn},

	// ---------- Proxmox VE（prometheus-pve-exporter；对象=id 标签：node/…、qemu/…、lxc/…；
	// 节点与来宾同指标族，基数分档同上） ----------
	{Symbol: "pve_cpu_usage_ratio_gauge", Family: FamilyPVE, Zh: "CPU 使用率", En: "CPU usage",
		Syntax: "gauge", Nature: NaturePercent, Unit: "percentunit", Thresholds: []Threshold{{Value: 0.8, Color: "red"}},
		IndexLabel: "id", Note: VerifiedOn + "；实测 0-1 比值（0.05-0.37），unit=percentunit"},
	{Symbol: "pve_memory_usage_bytes_gauge", Family: FamilyPVE, Zh: "内存已用", En: "Memory used",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "id",
		RatioPeer: "pve_memory_size_bytes_gauge",
		Note:      VerifiedOn + "；RatioPeer 拼用量比 usage/size×100（内存>85% 定版阈值）"},
	{Symbol: "pve_memory_size_bytes_gauge", Family: FamilyPVE, Zh: "内存总量", En: "Memory total",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "id", Note: VerifiedOn},
	{Symbol: "pve_disk_usage_bytes_gauge", Family: FamilyPVE, Zh: "存储已用", En: "Storage used",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "id",
		RatioPeer: "pve_disk_size_bytes_gauge",
		Note:      VerifiedOn + "；RatioPeer 拼用量比 usage/size×100（存储>85% 定版阈值）"},
	{Symbol: "pve_disk_size_bytes_gauge", Family: FamilyPVE, Zh: "存储总量", En: "Storage total",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "id", Note: VerifiedOn},
	{Symbol: "pve_up_gauge", Family: FamilyPVE, Zh: "运行状态", En: "Up status",
		Syntax: "gauge", Nature: NatureStatus, Unit: "short", Enum: map[int64]string{0: "down", 1: "up"},
		IndexLabel: "id", Note: VerifiedOn + "；实测全 1（up）；未登记值灰态禁涂绿"},
	{Symbol: "pve_uptime_seconds_gauge", Family: FamilyPVE, Zh: "运行时长", En: "Uptime",
		Syntax: "gauge", Nature: NatureGauge, Unit: "s", IndexLabel: "id",
		Note: VerifiedOn + "；实测 839k/3603k 秒"},

	// ---------- windows_exporter（对象=instance/url 标签按抓取面，磁盘卷=volume、网卡=nic；
	// 语义与 node_exporter 对齐：CPU 时间片计数器、内存容量、磁盘/网卡字节计数器） ----------
	{Symbol: "windows_cpu_time_seconds_total_counter", Family: FamilyWindows, Zh: "CPU 时间片（按模式）", En: "CPU time by mode",
		Syntax: "counter", Nature: NatureGauge, Unit: "percentunit", Counter: true,
		Thresholds: []Threshold{{Value: 0.8, Color: "red"}}, IndexLabel: "mode",
		Note: VerifiedOn + "；rate 后为单核占比 0-1（percentunit），阈值 0.8＝CPU>80% 定版口径；core 标签为分组掩码"},
	{Symbol: "windows_memory_available_bytes_gauge", Family: FamilyWindows, Zh: "可用内存", En: "Memory available",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "",
		Note: VerifiedOn + "；使用率=(total−available)/total 属跨指标运算，api 层暂不可拼（见报告待接清单）"},
	{Symbol: "windows_memory_physical_total_bytes_gauge", Family: FamilyWindows, Zh: "物理内存总量", En: "Physical memory total",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "", Note: VerifiedOn},
	{Symbol: "windows_memory_committed_bytes_gauge", Family: FamilyWindows, Zh: "已提交内存", En: "Memory committed",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "", Note: VerifiedOn},
	{Symbol: "windows_logical_disk_size_bytes_gauge", Family: FamilyWindows, Zh: "卷容量", En: "Volume capacity",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "volume", Note: VerifiedOn},
	{Symbol: "windows_logical_disk_free_bytes_gauge", Family: FamilyWindows, Zh: "卷剩余空间", En: "Volume free space",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "volume",
		Note: VerifiedOn + "；使用率=(size−free)/size 属跨指标运算，api 层暂不可拼（见报告待接清单）"},
	{Symbol: "windows_logical_disk_read_bytes_total_counter", Family: FamilyWindows, Zh: "读吞吐", En: "Disk read throughput",
		Syntax: "counter", Nature: NatureCounter, Unit: "Bps", Counter: true, IndexLabel: "volume", Note: VerifiedOn},
	{Symbol: "windows_logical_disk_write_bytes_total_counter", Family: FamilyWindows, Zh: "写吞吐", En: "Disk write throughput",
		Syntax: "counter", Nature: NatureCounter, Unit: "Bps", Counter: true, IndexLabel: "volume", Note: VerifiedOn},
	{Symbol: "windows_logical_disk_reads_total_counter", Family: FamilyWindows, Zh: "读 IOPS", En: "Disk read IOPS",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "volume", Note: VerifiedOn},
	{Symbol: "windows_logical_disk_writes_total_counter", Family: FamilyWindows, Zh: "写 IOPS", En: "Disk write IOPS",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "volume", Note: VerifiedOn},
	{Symbol: "windows_net_bytes_received_total_counter", Family: FamilyWindows, Zh: "网卡接收吞吐", En: "NIC receive throughput",
		Syntax: "counter", Nature: NatureCounter, Unit: "Bps", Counter: true, IndexLabel: "nic", Note: VerifiedOn},
	{Symbol: "windows_net_bytes_sent_total_counter", Family: FamilyWindows, Zh: "网卡发送吞吐", En: "NIC send throughput",
		Syntax: "counter", Nature: NatureCounter, Unit: "Bps", Counter: true, IndexLabel: "nic", Note: VerifiedOn},
	{Symbol: "windows_net_packets_received_total_counter", Family: FamilyWindows, Zh: "网卡收包速率", En: "NIC receive packet rate",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "nic", Note: VerifiedOn},
	{Symbol: "windows_net_packets_sent_total_counter", Family: FamilyWindows, Zh: "网卡发包速率", En: "NIC send packet rate",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "nic", Note: VerifiedOn},
	{Symbol: "windows_system_processor_queue_length_gauge", Family: FamilyWindows, Zh: "处理器队列长度", En: "Processor queue length",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "", Note: VerifiedOn},

	// ---------- 数据库 exporter · MySQL（mysqld_exporter；对象=url 标签按抓取面。
	// 复制序列 mysql_slave_status_* 平台未落库（样板库非复制节点），不进表，列报告待实查） ----------
	{Symbol: "mysql_global_status_connections_value", Family: FamilyMySQL, Zh: "连接尝试", En: "Connection attempts",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "",
		Note: VerifiedOn + "；MySQL Connections 状态变量（累计连接尝试），实测 405 起步单调增"},
	{Symbol: "mysql_global_status_threads_connected_value", Family: FamilyMySQL, Zh: "当前连接数", En: "Threads connected",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "", Note: VerifiedOn + "；实测 1"},
	{Symbol: "mysql_global_status_threads_running_value", Family: FamilyMySQL, Zh: "活跃线程", En: "Threads running",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "", Note: VerifiedOn + "；实测 2"},
	{Symbol: "mysql_global_status_aborted_connects_value", Family: FamilyMySQL, Zh: "连接中止（累计）", En: "Aborted connects",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "mysql_global_status_aborted_clients_value", Family: FamilyMySQL, Zh: "客户中止（累计）", En: "Aborted clients",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "mysql_global_status_bytes_received_value", Family: FamilyMySQL, Zh: "接收吞吐（累计字节）", En: "Bytes received",
		Syntax: "counter", Nature: NatureCounter, Unit: "Bps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "mysql_global_status_bytes_sent_value", Family: FamilyMySQL, Zh: "发送吞吐（累计字节）", En: "Bytes sent",
		Syntax: "counter", Nature: NatureCounter, Unit: "Bps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "mysql_global_status_slow_queries_value", Family: FamilyMySQL, Zh: "慢查询速率", En: "Slow queries",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "mysql_global_status_questions_value", Family: FamilyMySQL, Zh: "查询速率", En: "Questions",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "mysql_global_status_commands_total_counter", Family: FamilyMySQL, Zh: "命令计数（按 command）", En: "Commands by type",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "command", Note: VerifiedOn},
	{Symbol: "mysql_global_status_uptime_value", Family: FamilyMySQL, Zh: "运行时长", En: "Uptime",
		Syntax: "gauge", Nature: NatureGauge, Unit: "s", IndexLabel: "", Note: VerifiedOn},
	{Symbol: "mysql_global_status_innodb_buffer_pool_bytes_data_value", Family: FamilyMySQL, Zh: "InnoDB 缓冲池数据量", En: "InnoDB buffer pool data",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "", Note: VerifiedOn},

	// ---------- 数据库 exporter · Redis（对象=url 标签按抓取面，键库=db 标签） ----------
	{Symbol: "redis_memory_used_bytes_gauge", Family: FamilyRedis, Zh: "内存已用", En: "Memory used",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "",
		RatioPeer: "redis_memory_max_bytes_gauge",
		Note:      VerifiedOn + "；RatioPeer 拼用量比 used/max×100（内存>85% 定版阈值；maxmemory=0 无上限时比值无意义，预览如实显示）"},
	{Symbol: "redis_memory_max_bytes_gauge", Family: FamilyRedis, Zh: "内存上限配置值", En: "Memory limit (config)",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "",
		Note: VerifiedOn + "；maxmemory 配置值；=0 表示未设上限（此时用量比无意义，预览如实显示）"},
	{Symbol: "redis_memory_used_peak_bytes_gauge", Family: FamilyRedis, Zh: "内存峰值", En: "Memory peak",
		Syntax: "gauge", Nature: NatureCapacity, Unit: "bytes", IndexLabel: "", Note: VerifiedOn},
	{Symbol: "redis_connected_clients_gauge", Family: FamilyRedis, Zh: "已连客户端", En: "Connected clients",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "", Note: VerifiedOn + "；实测 1"},
	{Symbol: "redis_blocked_clients_gauge", Family: FamilyRedis, Zh: "阻塞客户端", En: "Blocked clients",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "", Note: VerifiedOn},
	{Symbol: "redis_keyspace_hits_total_counter", Family: FamilyRedis, Zh: "键空间命中（累计）", En: "Keyspace hits",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "redis_keyspace_misses_total_counter", Family: FamilyRedis, Zh: "键空间未命中（累计）", En: "Keyspace misses",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "", Note: VerifiedOn},
	{Symbol: "redis_db_keys_gauge", Family: FamilyRedis, Zh: "键数", En: "Keys",
		Syntax: "gauge", Nature: NatureGauge, Unit: "short", IndexLabel: "db", Note: VerifiedOn + "；db 标签实测 db0/db6/db9"},
	{Symbol: "redis_evicted_keys_total_counter", Family: FamilyRedis, Zh: "驱逐键速率", En: "Evicted keys",
		Syntax: "counter", Nature: NatureCounter, Unit: "cps", Counter: true, IndexLabel: "", Note: VerifiedOn},
}

// SourceLookup 按平台库真名查源符号；不存在返回 ok=false（与 SNMP 表共用「表外拒绝」口径）。
func SourceLookup(name string) (*SourceSymbol, bool) {
	for i := range SourceSymbols {
		if SourceSymbols[i].Symbol == name {
			return &SourceSymbols[i], true
		}
	}
	return nil, false
}

// SourceValidateTable 源符号表自检（测试与启动自检共用）：符号唯一、不与 SNMP 表冲突、
// 家族键合法、status 条目必须有枚举、非 status 条目单位非空、ratio 条目分母在册且
// 自身不带阈值（比值形态的存储>85% 阈值由 api ratio 分支定死，standalone 容量卡不配阈值）。
func SourceValidateTable() error {
	seen := map[string]bool{}
	for i := range SourceSymbols {
		s := &SourceSymbols[i]
		if strings.TrimSpace(s.Symbol) == "" {
			return fmt.Errorf("源符号表存在空名条目")
		}
		if seen[s.Symbol] {
			return fmt.Errorf("源符号表符号重复：%s", s.Symbol)
		}
		seen[s.Symbol] = true
		if _, snmp := bySymbol[s.Symbol]; snmp {
			return fmt.Errorf("源符号 %s 与 SNMP 映射表冲突", s.Symbol)
		}
		switch s.Family {
		case FamilyDCGM, FamilyVSphere, FamilyPVE, FamilyWindows, FamilyMySQL, FamilyRedis:
		default:
			return fmt.Errorf("源符号 %s 家族键非法：%s", s.Symbol, s.Family)
		}
		if s.Nature == NatureStatus && len(s.Enum) == 0 {
			return fmt.Errorf("status 条目 %s 缺枚举表", s.Symbol)
		}
		if s.Nature != NatureStatus && strings.TrimSpace(s.Unit) == "" {
			return fmt.Errorf("非 status 条目 %s 缺单位", s.Symbol)
		}
		if s.RatioPeer != "" {
			if _, ok := SourceLookup(s.RatioPeer); !ok {
				return fmt.Errorf("ratio 条目 %s 的分母 %s 未登记", s.Symbol, s.RatioPeer)
			}
			if len(s.Thresholds) > 0 {
				return fmt.Errorf("ratio 条目 %s 不配 standalone 阈值（比值阈值由 api ratio 分支定死）", s.Symbol)
			}
		}
	}
	return nil
}

// classified 固定规则 → 判型结果（表命中即配死，不走名字正则猜）。
func (s *SourceSymbol) classified() Classified {
	return Classified{
		Nature:     s.Nature,
		Unit:       s.Unit,
		Counter:    s.Counter,
		Bits:       s.Bits,
		ScaleDiv:   s.ScaleDiv,
		Thresholds: s.Thresholds,
	}
}

// asMapping SNMP Mapping 视图：供 api 层 enhancer（panelgen.Lookup 兜底）取中文名、
// 单位与比值分母；OID 恒为空——BuildPanel 据此拒绝源符号（SNMP 面板生成器只认 device_id 口径）。
func (s *SourceSymbol) asMapping() *Mapping {
	k := KindGaugeSeries
	if s.RatioPeer != "" {
		k = KindRatioPct
	}
	return &Mapping{
		Symbol: s.Symbol, OID: "", MIB: "source:" + string(s.Family), Syntax: s.Syntax,
		Kind: k, Title: s.Zh, Unit: s.Unit, IndexLabel: s.IndexLabel, Enum: s.Enum,
		RatioPeer: s.RatioPeer, RatioFilter: s.RatioFilter,
		Verified: true, Note: s.Note,
	}
}

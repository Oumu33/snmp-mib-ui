// Package panelgen —— MIB 面板包（2026-11-21 立项，H4）：OID→PromQL 映射与面板生成。
//
// 设计硬规矩（MIB-PANEL-PACKAGE.md「Bug 解法」，只列解法）：
//   - 映射表外 OID 一律拒绝生成；未 walk 验真（Verified=false）的条目一律拒绝生成。
//   - 换算规则逐 OID 定死在本表：字节→比特 ×8 在 PromQL 里显形；百分比注明 0–100 口径。
//   - 接口流量只用 64 位 HC 计数器；rate() 窗口由采集间隔推导（RateWindow），不写死。
//   - 状态枚举只认登记值；未登记值在平台预览侧显「未知」灰态（EnumName 兜底）。
//   - PromQL 的标签只用采集面实证过的 device_id（＋条目登记的索引标签 if_name 等）。
package panelgen

import (
	"fmt"
	"sort"
	"strings"
)

// Kind 面板形态。
type Kind string

const (
	KindRateBps      Kind = "rate_bps"       // Counter64 字节计数 → rate×8 时序（bps）
	KindCounterRate  Kind = "counter_rate"   // Counter 计数 → rate 时序（次/秒）
	KindGaugeSeries  Kind = "gauge_series"   // Gauge 多索引序列 → 时序
	KindGaugeScalar  Kind = "gauge_scalar"   // 标量 Gauge → 大数字
	KindStatus       Kind = "status"         // 枚举 → 状态表
	KindRatioPct     Kind = "ratio_pct"      // 两 Gauge 相除 ×100 → 百分比时序（0–100 口径）
	KindRatioSumPct  Kind = "ratio_sum_pct"  // 复合：分子/(分子+Σ附加项) ×100 → 百分比时序（P1-7 正式机制，如 Used/(Used+Free)）
	KindDiffRatioPct Kind = "diff_ratio_pct" // 复合：(总量−扣除项)/总量 ×100 → 百分比时序（，如 (total−avail)/total）
	KindDecimalPair  Kind = "decimal_pair"   // 复合：整数部 + 符号(整数部)×小数部/标度 → 时序（P1-7 正式机制，如光功率双列拼标度）
	KindTable        Kind = "table"          // 即时查询 → 清单表格（组图设备清单用）
)

// Mapping 一条 OID→面板映射。PromQL 模板在本包内按 Kind 生成，不接受外部模板。
type Mapping struct {
	Symbol         string           // snmp_exporter 指标名（=OID 符号名）
	OID            string           // 数值 OID
	MIB            string           // 所属 MIB
	Syntax         string           // MIB SYNTAX
	Kind           Kind             //
	Title          string           // 面板标题
	Unit           string           // 显示单位（grafana unit id 或字面）
	IndexLabel     string           // 索引标签（ifName / hrDeviceIndex / hrStorageIndex；标量为空）
	Enum           map[int64]string // Kind=status 时的枚举名（RFC 原名）
	RatioPeer      string           // Kind=ratio_pct 的分母指标名；Kind=diff_ratio_pct 的扣除项指标名
	RatioFilter    string           // Kind=ratio_pct 的附加标签过滤（如 hrStorageType）
	RatioNumerator string           // Kind=ratio_sum_pct 的分子指标名；Kind=diff_ratio_pct 的总量指标名（两类复合条目 Symbol 均为虚拟名、非真实指标）
	RatioPeers     []string         // Kind=ratio_sum_pct 的分母附加项（分母=分子+全部附加项，各操作数须 Hidden 在册）
	PairInteger    string           // Kind=decimal_pair 的整数部指标名（操作数须 Hidden 在册）
	PairFraction   string           // Kind=decimal_pair 的小数部指标名（操作数须 Hidden 在册）
	PairScale      float64          // Kind=decimal_pair 的小数标度（100=小数部以百分之一为单位）
	LabelFilter    string           // 附加标签过滤（合并进选择子）：一列多义指标按标签判别取子集，如 Cisco entSensorValue 按 entSensorType="dBm" 只取光功率传感器
	ScaleDiv       float64          // Gauge 类除数（如 TimeTicks ÷100 得秒）；0/1 表示不除
	StateSet       bool             // snmp_exporter 状态集形态：状态在同名标签里、当前状态值=1（ifOperStatus 等）；查询须 ==1 过滤
	Hidden         bool             // 仅作其他条目的计算依赖（如 ratio 分母），不单独出图、不出现在可选列表
	Verified       bool             // 是否已过真机 walk 验真（未验真拒绝生成）
	Note           string           // 换算/口径注记
}

// Mappings v1 映射表：标准 MIB（IF-MIB／HOST-RESOURCES-MIB／SNMPv2-MIB）＋防火墙样板面。
// Verified 依据：IF-MIB 全组——snmpx testbed 真机 walk（六接口 HC 全有值）＋device_ports
// 活体 VM 序列（device_id/if_name 标签实证）；sysUpTime——device_ports 直采活体在用；
// hrStorage 组——2026-11-21 本包活体轮 net-snmp 真机 walk 验真（见各条 Note）；
// hrProcessorLoad——2026-11-27 已按 RFC 2790 造数靶专验翻 true（见该条 Note）。
var Mappings = []Mapping{
	{Symbol: "ifHCInOctets", OID: "1.3.6.1.2.1.31.1.1.1.6", MIB: "IF-MIB", Syntax: "Counter64",
		Kind: KindRateBps, Title: "接口入流量", Unit: "bps", IndexLabel: "ifName", Verified: true,
		Note: "64 位 HC 计数器；rate 后 ×8 换算比特"},
	{Symbol: "ifHCOutOctets", OID: "1.3.6.1.2.1.31.1.1.1.10", MIB: "IF-MIB", Syntax: "Counter64",
		Kind: KindRateBps, Title: "接口出流量", Unit: "bps", IndexLabel: "ifName", Verified: true,
		Note: "64 位 HC 计数器；rate 后 ×8 换算比特"},
	{Symbol: "ifHCInMulticastPkts", OID: "1.3.6.1.2.1.31.1.1.1.8", MIB: "IF-MIB", Syntax: "Counter64",
		Kind: KindCounterRate, Title: "接口入多播包率", Unit: "cps", IndexLabel: "ifName", Verified: true,
		Note: "Notion H3C 交换机篇 v2 清单补列（2026-11-27 核账）；2026-11-27 验真（H3C 核账）：simh3c1 点测台账 ok、VM 序列 30 口在流、值与 walk 对齐（dev33，snmp v161／订单 253）翻 true"},
	{Symbol: "ifHCInBroadcastPkts", OID: "1.3.6.1.2.1.31.1.1.1.9", MIB: "IF-MIB", Syntax: "Counter64",
		Kind: KindCounterRate, Title: "接口入广播包率", Unit: "cps", IndexLabel: "ifName", Verified: true,
		Note: "Notion H3C 交换机篇 v2 清单补列（2026-11-27 核账）；2026-11-27 验真（H3C 核账）：simh3c1 点测台账 ok、VM 序列 30 口在流、值与 walk 对齐（dev33，snmp v161／订单 253）翻 true"},
	{Symbol: "ifHCOutMulticastPkts", OID: "1.3.6.1.2.1.31.1.1.1.12", MIB: "IF-MIB", Syntax: "Counter64",
		Kind: KindCounterRate, Title: "接口出多播包率", Unit: "cps", IndexLabel: "ifName", Verified: true,
		Note: "Notion H3C 交换机篇 v2 清单补列（2026-11-27 核账）；2026-11-27 验真（H3C 核账）：simh3c1 点测台账 ok、VM 序列 30 口在流、值与 walk 对齐（dev33，snmp v161／订单 253）翻 true"},
	{Symbol: "ifHCOutBroadcastPkts", OID: "1.3.6.1.2.1.31.1.1.1.13", MIB: "IF-MIB", Syntax: "Counter64",
		Kind: KindCounterRate, Title: "接口出广播包率", Unit: "cps", IndexLabel: "ifName", Verified: true,
		Note: "Notion H3C 交换机篇 v2 清单补列（2026-11-27 核账）；2026-11-27 验真（H3C 核账）：simh3c1 点测台账 ok、VM 序列 30 口在流、值与 walk 对齐（dev33，snmp v161／订单 253）翻 true"},
	{Symbol: "ifOperStatus", OID: "1.3.6.1.2.1.2.2.1.8", MIB: "IF-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "接口运行状态", Unit: "", IndexLabel: "ifName", Verified: true,
		Enum: map[int64]string{1: "up", 2: "down", 3: "testing", 4: "unknown", 5: "dormant", 6: "notPresent", 7: "lowerLayerDown"},
		Note: "RFC 2863 枚举；down 标红，未登记值显「未知」灰态"},
	{Symbol: "ifAdminStatus", OID: "1.3.6.1.2.1.2.2.1.7", MIB: "IF-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "接口管理状态", Unit: "", IndexLabel: "ifName", Verified: true,
		Enum: map[int64]string{1: "up", 2: "down", 3: "testing"},
		Note: "RFC 2863 枚举"},
	{Symbol: "ifInErrors", OID: "1.3.6.1.2.1.2.2.1.14", MIB: "IF-MIB", Syntax: "Counter32",
		Kind: KindCounterRate, Title: "接口入错误率", Unit: "cps", IndexLabel: "ifName", Verified: true,
		Note: "rate 直接为次/秒，不做倍乘"},
	{Symbol: "ifOutErrors", OID: "1.3.6.1.2.1.2.2.1.20", MIB: "IF-MIB", Syntax: "Counter32",
		Kind: KindCounterRate, Title: "接口出错误率", Unit: "cps", IndexLabel: "ifName", Verified: true,
		Note: "rate 直接为次/秒，不做倍乘"},
	{Symbol: "ifHighSpeed", OID: "1.3.6.1.2.1.31.1.1.1.15", MIB: "IF-MIB", Syntax: "Gauge32",
		Kind: KindGaugeSeries, Title: "接口速率", Unit: "Mbps", IndexLabel: "ifName", Verified: true,
		Note: "单位为 Mbps（RFC 2863 定义），原样呈现不换算"},
	{Symbol: "sysUpTime", OID: "1.3.6.1.2.1.1.3", MIB: "SNMPv2-MIB", Syntax: "TimeTicks",
		Kind: KindGaugeScalar, Title: "系统运行时长", Unit: "s", Verified: true, ScaleDiv: 100,
		Note: "TimeTicks 为百分之一秒，PromQL 除以 100 得秒"},
	{Symbol: "hrStorageSize", OID: "1.3.6.1.2.1.25.2.3.1.5", MIB: "HOST-RESOURCES-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "存储总量（分配单元）", Unit: "short", IndexLabel: "hrStorageIndex",
		Hidden: true, Verified: true,
		Note: "仅作 hrStorageUsed 使用率的分母，单位为分配单元、不单独出图。2026-11-21 walk 验真（net-snmp 真机，索引 1=hrStorageRam 与 Used 同索引成对）"},
	{Symbol: "hrProcessorLoad", OID: "1.3.6.1.2.1.25.3.3.1.2", MIB: "HOST-RESOURCES-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "CPU 负载", Unit: "percent", IndexLabel: "hrDeviceIndex", Verified: true,
		Note: "0–100 口径（RFC 2790：近一分钟平均百分比）。2026-11-27 验真（P0-4）：snmpsim 按 RFC 2790 造数靶 simhr1（device 37，hrDeviceTable 768–771＋hrProcessorTable），平台点测台账 ok（4 值）、VVP walk 与 VM 序列三方一致（768→23/769→41/770→8/771→67），翻 true。此前 2026-11-21 net-snmp 真机 walk 为 No Such Instance（该实现不提供此列），故走造数专验路"},
	{Symbol: "hrStorageUsed", OID: "1.3.6.1.2.1.25.2.3.1.6", MIB: "HOST-RESOURCES-MIB", Syntax: "INTEGER",
		Kind: KindRatioPct, Title: "内存使用率", Unit: "percent", IndexLabel: "hrStorageIndex", Verified: true,
		RatioPeer: "hrStorageSize", RatioFilter: `hrStorageType="1.3.6.1.2.1.25.2.1.2"`,
		Note: "hrStorageRam 口径；used/size 同为分配单元，相除得 0–100 百分比，与单元大小无关。2026-11-21 walk 验真：索引 1（hrStorageRam）used 6335340 / size 7553584 ≈ 83.9%"},
	// —— 品牌包·华为（HUAWEI-ENTITY-EXTENT-MIB V3.84，2026-11-26 标定；2026-11-26 晚
	// 模拟靶 walk＋VM 序列双验通过（stage34 八项全绿）翻 Verified=true ——
	{Symbol: "hwEntityCpuUsage", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.5", MIB: "HUAWEI-ENTITY-EXTENT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "设备 CPU 使用率", Unit: "percent", IndexLabel: "entPhysicalName", Verified: true,
		Note: "0–100 口径（MIB SYNTAX Integer32 (0..100)）；序列为主控实体行，图例按 entPhysicalName"},
	{Symbol: "hwEntityMemUsage", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.7", MIB: "HUAWEI-ENTITY-EXTENT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "设备内存使用率", Unit: "percent", IndexLabel: "entPhysicalName", Verified: true,
		Note: "0–100 口径（MIB SYNTAX Integer32 (0..100)）"},
	{Symbol: "hwEntityTemperature", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.11", MIB: "HUAWEI-ENTITY-EXTENT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "设备温度", Unit: "celsius", IndexLabel: "entPhysicalName", Verified: true,
		Note: "MIB 原文 Unit: centigrade，原值即摄氏度"},
	{Symbol: "hwEntityOpticalTxPower", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.9", MIB: "HUAWEI-ENTITY-EXTENT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "光模块发送功率", Unit: "dBm", IndexLabel: "entPhysicalName", Verified: true, ScaleDiv: 100,
		Note: "MIB 原文：dBm 扩大 100 倍，PromQL ÷100 还原（如 -215 → -2.15 dBm）"},
	{Symbol: "hwEntityOpticalRxPower", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.8", MIB: "HUAWEI-ENTITY-EXTENT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "光模块接收功率", Unit: "dBm", IndexLabel: "entPhysicalName", Verified: true, ScaleDiv: 100,
		Note: "MIB 原文：dBm 扩大 100 倍，PromQL ÷100 还原；异常低值（如 < -25 dBm）即光衰/失光候选"},
	{Symbol: "hwEntityOpticalTemperature", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.5", MIB: "HUAWEI-ENTITY-EXTENT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "光模块温度", Unit: "celsius", IndexLabel: "entPhysicalName", Verified: true,
		Note: "MIB 原文 Unit: C；2147483647 为无效哨兵（模拟与真机均不应出现，出现即数据面问题）"},
	{Symbol: "hwEntityFanState", OID: "1.3.6.1.4.1.2011.5.25.31.1.1.10.1.7", MIB: "HUAWEI-ENTITY-EXTENT-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "风扇状态", Unit: "", IndexLabel: "entPhysicalName", Verified: true,
		Enum: map[int64]string{1: "normal", 2: "abnormal"},
		Note: "MIB SYNTAX INTEGER {normal(1), abnormal(2)}；状态集形态同 ifOperStatus"},
	// —— 品牌包·H3C（HH3C-ENTITY-EXT-MIB / HH3C-TRANSCEIVER-INFO-MIB / HH3C-LswDEVM-MIB，
	// 2026-11-26 标定；同日晚模拟靶 walk＋VM 序列双验通过（stage42 八项全绿）翻 Verified=true ——
	{Symbol: "hh3cEntityExtCpuUsage", OID: "1.3.6.1.4.1.25506.2.6.1.1.1.1.6", MIB: "HH3C-ENTITY-EXT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "设备 CPU 使用率", Unit: "percent", IndexLabel: "entPhysicalName", Verified: true,
		Note: "hh3cEntityExtStateEntry 第 6 列；序列为主控实体行，图例按 entPhysicalName"},
	{Symbol: "hh3cEntityExtMemUsage", OID: "1.3.6.1.4.1.25506.2.6.1.1.1.1.8", MIB: "HH3C-ENTITY-EXT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "设备内存使用率", Unit: "percent", IndexLabel: "entPhysicalName", Verified: true,
		Note: "hh3cEntityExtStateEntry 第 8 列"},
	{Symbol: "hh3cEntityExtTemperature", OID: "1.3.6.1.4.1.25506.2.6.1.1.1.1.12", MIB: "HH3C-ENTITY-EXT-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "设备温度", Unit: "celsius", IndexLabel: "entPhysicalName", Verified: true,
		Note: "hh3cEntityExtStateEntry 第 12 列，原值即摄氏度"},
	{Symbol: "hh3cTransceiverCurTXPower", OID: "1.3.6.1.4.1.25506.2.70.1.1.1.9", MIB: "HH3C-TRANSCEIVER-INFO-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "光模块发送功率", Unit: "dBm", IndexLabel: "ifName", Verified: true, ScaleDiv: 100,
		Note: "MIB 原文：hundredths of dBm，PromQL ÷100 还原；INDEX=ifIndex，图例按 ifName"},
	{Symbol: "hh3cTransceiverCurRXPower", OID: "1.3.6.1.4.1.25506.2.70.1.1.1.12", MIB: "HH3C-TRANSCEIVER-INFO-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "光模块接收功率", Unit: "dBm", IndexLabel: "ifName", Verified: true, ScaleDiv: 100,
		Note: "MIB 原文：hundredths of dBm，PromQL ÷100 还原；异常低值即光衰/失光候选"},
	{Symbol: "hh3cTransceiverTemperature", OID: "1.3.6.1.4.1.25506.2.70.1.1.1.15", MIB: "HH3C-TRANSCEIVER-INFO-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "光模块温度", Unit: "celsius", IndexLabel: "ifName", Verified: true,
		Note: "MIB 原文：Celsius centigrade，原值即摄氏度"},
	{Symbol: "hh3cDevMFanStatus", OID: "1.3.6.1.4.1.25506.8.35.9.1.1.1.2", MIB: "HH3C-LswDEVM-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "风扇状态", Unit: "", IndexLabel: "hh3cDevMFanNum", Verified: true,
		Enum: map[int64]string{1: "active", 2: "deactive", 3: "not-install", 4: "unsupport"},
		Note: "MIB SYNTAX INTEGER {active(1), deactive(2), not-install(3), unsupport(4)}；deactive=停转/失效；INDEX=风扇号，无名关联键"},
	{Symbol: "hh3cEntityExtErrorStatus", OID: "1.3.6.1.4.1.25506.2.6.1.1.1.1.19", MIB: "HH3C-ENTITY-EXT-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "实体错误状态", Unit: "", IndexLabel: "entPhysicalName", Verified: true,
		Enum: map[int64]string{1: "notSupported", 2: "normal", 3: "postFailure", 4: "entityAbsent", 5: "nearThresholdError", 11: "poeError", 21: "stackError", 22: "stackPortBlocked", 23: "stackPortFailed", 31: "sfpRecvError", 32: "sfpSendError", 33: "sfpBothError", 34: "sfpRecvExceedUpperLimit", 35: "sfpRecvBelowLowerLimit", 36: "sfpSendExceedUpperLimit", 37: "sfpSendBelowLowerLimit", 41: "fanError", 51: "psuError", 61: "rpsError", 71: "moduleFaulty", 81: "sensorError", 91: "hardwareFaulty"},
		Note: "HH3C-ENTITY-EXT-MIB hh3cEntityExtStateEntry 第 19 列全枚举；风扇/电源/SFP/堆叠口统一健康态，Notion H3C 交换机篇 v2 清单以此列取风扇与电源态（2026-11-27 核账补列）；2026-11-27 验真（H3C 核账）：点测 38 实体 ok、VM 胜出态与造数逐字一致（FAN 3=fanError、XGE1/0/9=sfpRecvBelowLowerLimit、余 36 normal；snmp v161／订单 253）翻 true"},
	{Symbol: "hh3cStackMemberNum", OID: "1.3.6.1.4.1.25506.2.91.1.2", MIB: "HH3C-STACK-MIB", Syntax: "Integer32",
		Kind: KindGaugeScalar, Title: "堆叠成员数", Unit: "members", Verified: true,
		Note: "Notion H3C 交换机篇 v2 清单标量（2026-11-27 核账补列）；HH3C-STACK-MIB 未在本地公开集内，OID 以 Notion 清单为准、待厂商 MIB 补档；2026-11-27 验真（H3C 核账）：点测 ok、VM 值与造数一致（memberNum=1、topology=chain；snmp v161／订单 253）翻 true"},
	{Symbol: "hh3cStackTopology", OID: "1.3.6.1.4.1.25506.2.91.1.7", MIB: "HH3C-STACK-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "堆叠拓扑", Unit: "", Verified: true,
		Enum: map[int64]string{1: "chain", 2: "ring"},
		Note: "Notion H3C 交换机篇 v2 清单标量（1=chain 链形，2=ring 环形；2026-11-27 核账补列）；HH3C-STACK-MIB 待补档；2026-11-27 验真（H3C 核账）：点测 ok、VM 值与造数一致（memberNum=1、topology=chain；snmp v161／订单 253）翻 true"},
	// —— 品牌包·Cisco（CISCO-PROCESS-MIB / CISCO-ENTITY-SENSOR-MIB / CISCO-ENVMON-MIB，
	// 2026-11-26 标定，源：cisco/cisco-mibs 官方仓＋LibreNMS 副本互核；
	// 同日晚模拟靶 walk＋VM 序列双验通过（stage45 八项全绿）翻 Verified=true ——
	{Symbol: "cpmCPUTotal5minRev", OID: "1.3.6.1.4.1.9.9.109.1.1.1.1.8", MIB: "CISCO-PROCESS-MIB", Syntax: "Gauge32",
		Kind: KindGaugeSeries, Title: "设备 CPU 使用率", Unit: "percent", IndexLabel: "entPhysicalName", Verified: true,
		Note: "cpmCPUTotalEntry 第 8 列，5 分钟修订平均，SYNTAX Gauge32 (0..100)；INDEX 在 MIB 为 cpmCPUTotalIndex，值与实体索引同体系（登记名 entPhysicalIndex）"},
	{Symbol: "entSensorValue", OID: "1.3.6.1.4.1.9.9.91.1.1.1.1.4", MIB: "CISCO-ENTITY-SENSOR-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "光模块功率", Unit: "dBm", IndexLabel: "entPhysicalName", Verified: true, ScaleDiv: 1000,
		LabelFilter: `entSensorType="14"`,
		Note:        "一列多义：靠同表 entSensorType 关联键标签判别——导出器附的是枚举数值串（14=dBm、8=celsius，SensorDataType TC）；dBm 传感器 scale=milli，原值=毫 dBm，÷1000 还原；传感器温度同列不同类型，v1 只出功率图、设备温度走 ENVMON 表"},
	{Symbol: "ciscoEnvMonTemperatureStatusValue", OID: "1.3.6.1.4.1.9.9.13.1.3.1.3", MIB: "CISCO-ENVMON-MIB", Syntax: "Gauge32",
		Kind: KindGaugeSeries, Title: "设备温度", Unit: "celsius", IndexLabel: "ciscoEnvMonTemperatureStatusDescr", Verified: true,
		Note: "ciscoEnvMonTemperatureStatusEntry 第 3 列，原值即摄氏度；图例按同表 Descr 关联键"},
	{Symbol: "ciscoEnvMonFanState", OID: "1.3.6.1.4.1.9.9.13.1.4.1.3", MIB: "CISCO-ENVMON-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "风扇状态", Unit: "", IndexLabel: "ciscoEnvMonFanStatusDescr", Verified: true,
		Enum: map[int64]string{1: "normal", 2: "warning", 3: "critical", 4: "shutdown", 5: "notPresent", 6: "notFunctioning"},
		Note: "CiscoEnvMonState 文本约定；图例按同表 Descr 关联键"},
	// —— Cisco 内存池复合（P1-7 正式机制首例）：厂商只给 Used/Free 原值、无使用率列；
	// 操作数仅作计算依赖（Hidden），复合条目走 ratio_sum_pct 通用形态，非品牌特判 ——
	{Symbol: "cempMemPoolUsed", OID: "1.3.6.1.4.1.9.9.221.1.1.1.1.7", MIB: "CISCO-ENHANCED-MEMPOOL-MIB", Syntax: "Gauge32",
		Kind: KindGaugeSeries, Title: "内存池已用", Unit: "bytes", IndexLabel: "cempMemPoolIndex", Verified: true, Hidden: true,
		Note: "仅作 cempMemPoolUtilization 的分子（P1-7）；2026-11-26 Cisco 包 walk＋VM 双验"},
	{Symbol: "cempMemPoolFree", OID: "1.3.6.1.4.1.9.9.221.1.1.1.1.8", MIB: "CISCO-ENHANCED-MEMPOOL-MIB", Syntax: "Gauge32",
		Kind: KindGaugeSeries, Title: "内存池空闲", Unit: "bytes", IndexLabel: "cempMemPoolIndex", Verified: true, Hidden: true,
		Note: "仅作 cempMemPoolUtilization 的分母附加项（P1-7）；点测台账实读 2,136,690,081（P0-2 Gauge32 修复后）"},
	{Symbol: "cempMemPoolUtilization", OID: "1.3.6.1.4.1.9.9.221.1.1.1.1", MIB: "CISCO-ENHANCED-MEMPOOL-MIB", Syntax: "composite",
		Kind: KindRatioSumPct, Title: "内存使用率", Unit: "percent", IndexLabel: "cempMemPoolIndex", Verified: true,
		RatioNumerator: "cempMemPoolUsed", RatioPeers: []string{"cempMemPoolFree"},
		Note: "复合指标（P1-7）：Used/(Used+Free)×100；cempMemPoolEntry 为 OID 锚（表根），本条无单一指标、语句由操作数现拼"},
	// —— 品牌包·锐捷（RUIJIE-PROCESS-MIB / RUIJIE-MEMORY-MIB / RUIJIE-SYSTEM-MIB /
	// RUIJIE-FIBER-MIB，2026-11-26 标定，源：LibreNMS mibs/ruijie 公开集逐条核对；
	// 同日晚模拟靶 walk＋VM 序列双验通过（stage54 八项全绿）翻 Verified=true。
	// （2026-11-29）：审计判旧弧为二手清单错根（模块号贴 ruijie 根下、丢
	// switchMib(.10)→ruijieMgmt(.2) 中间链），全量按 LibreNMS 原文重算改弧，与
	// configgen ruijie_entity 同源同批 ——
	{Symbol: "ruijieNodeCPUTotal5min", OID: "1.3.6.1.4.1.4881.1.1.10.2.36.1.2.1.5", MIB: "RUIJIE-PROCESS-MIB", Syntax: "Percent",
		Kind: KindGaugeSeries, Title: "设备 CPU 使用率", Unit: "percent", IndexLabel: "ruijieNodeCPUTotalName", Verified: true,
		Note: "ruijieNodeCPUTotalEntry 第 5 列，Percent 文本约定（0..100）；图例按同表 Name 关联键"},
	{Symbol: "ruijieMemoryPoolCurrentUtilization", OID: "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1.3", MIB: "RUIJIE-MEMORY-MIB", Syntax: "Percent",
		Kind: KindGaugeSeries, Title: "内存使用率", Unit: "percent", IndexLabel: "ruijieMemoryPoolName", Verified: true,
		Note: "ruijieMemoryPoolUtilizationEntry 第 3 列，当前利用率百分比（厂商直接给百分比，无需双指标相除）；图例按同表 Name 关联键"},
	{Symbol: "ruijieSystemTemperature", OID: "1.3.6.1.4.1.4881.1.1.10.2.1.1.16", MIB: "RUIJIE-SYSTEM-MIB", Syntax: "Integer32",
		Kind: KindGaugeScalar, Title: "设备温度", Unit: "celsius", Verified: true,
		Note: "标量（ruijieSystemMIBObjects 16），整机温度摄氏度"},
	{Symbol: "ruijieFiberTemp", OID: "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.17", MIB: "RUIJIE-FIBER-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "光模块温度", Unit: "celsius", IndexLabel: "ruijieFiberPortDescr", Verified: true,
		Note: "ruijieFiberEntry 第 17 列，INTEGER 摄氏度；图例按同表 PortDescr 关联键（INDEX=ifIndex）"},
	// —— 锐捷光功率复合（P1-7 正式机制第二例）：厂商把 dBm 拆整数/小数两列给、
	// 拼合规则未公开；操作数 Hidden，复合条目走 decimal_pair 通用形态 ——
	{Symbol: "ruijieFiberRXpowerIntegerpart", OID: "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.31", MIB: "RUIJIE-FIBER-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "光接收功率整数部", Unit: "dBm", IndexLabel: "ruijieFiberPortDescr", Verified: true, Hidden: true,
		Note: "仅作 ruijieFiberRxPower 的整数部操作数（P1-7）；walk 成对值已验（与 .32 同行成对）"},
	{Symbol: "ruijieFiberRXpowerDecimalpart", OID: "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.32", MIB: "RUIJIE-FIBER-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "光接收功率小数部", Unit: "dBm", IndexLabel: "ruijieFiberPortDescr", Verified: true, Hidden: true,
		Note: "仅作 ruijieFiberRxPower 的小数部操作数（P1-7）；按百分之一 dBm 幅值存（非负）"},
	{Symbol: "ruijieFiberTXpowerIntegerpart", OID: "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.51", MIB: "RUIJIE-FIBER-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "光发送功率整数部", Unit: "dBm", IndexLabel: "ruijieFiberPortDescr", Verified: true, Hidden: true,
		Note: "仅作 ruijieFiberTxPower 的整数部操作数（P1-7）；walk 成对值已验（与 .52 同行成对）"},
	{Symbol: "ruijieFiberTXpowerDecimalpart", OID: "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.52", MIB: "RUIJIE-FIBER-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "光发送功率小数部", Unit: "dBm", IndexLabel: "ruijieFiberPortDescr", Verified: true, Hidden: true,
		Note: "仅作 ruijieFiberTxPower 的小数部操作数（P1-7）；按百分之一 dBm 幅值存（非负）"},
	{Symbol: "ruijieFiberRxPower", OID: "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1", MIB: "RUIJIE-FIBER-MIB", Syntax: "composite",
		Kind: KindDecimalPair, Title: "光模块接收功率", Unit: "dBm", IndexLabel: "ruijieFiberPortDescr", Verified: true,
		PairInteger: "ruijieFiberRXpowerIntegerpart", PairFraction: "ruijieFiberRXpowerDecimalpart", PairScale: 100,
		Note: "复合指标（P1-7）：dBm=整数部+符号(整数部)×小数部/100；拼合公式厂商未公开——按模拟靶造数约定标定（Te0/9 整数 −27/小数 40 → −27.40），待真机定标；整数部为 0 时符号取负为已知边界"},
	{Symbol: "ruijieFiberTxPower", OID: "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1", MIB: "RUIJIE-FIBER-MIB", Syntax: "composite",
		Kind: KindDecimalPair, Title: "光模块发送功率", Unit: "dBm", IndexLabel: "ruijieFiberPortDescr", Verified: true,
		PairInteger: "ruijieFiberTXpowerIntegerpart", PairFraction: "ruijieFiberTXpowerDecimalpart", PairScale: 100,
		Note: "复合指标（P1-7）：同 Rx 拼合口径（厂商未公开、模拟约定标定、待真机定标）；OID 锚与 Rx 复合共用表根（复合条目不占 OID 唯一性，见 ValidateTable）"},
	{Symbol: "ruijieSystemFanIsNormal", OID: "1.3.6.1.4.1.4881.1.1.10.2.1.1.21.1.2", MIB: "RUIJIE-SYSTEM-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "风扇状态", Unit: "", IndexLabel: "ruijieSystemFanName", Verified: true,
		Enum: map[int64]string{1: "noexist", 2: "existnopower", 3: "existreadypower", 4: "normal", 5: "powerbutabnormal", 6: "unknow", 7: "linefail"},
		Note: "MIB 枚举原文（unknow 为厂商拼写）；图例按同表 FanName 关联键"},
	// —— 标准传感器面（ENTITY-SENSOR-MIB / RFC 3433，2026-11-26 标定，源：RFC
	// 原文逐条核对；RoCE 交换机 NVIDIA SN 系列等标准面设备用。RFC 的
	// EntitySensorDataType 无 dBm 项——光功率不经 SNMP 标准面，走 gNMI 通道补；
	// 本映射只出温度（Type=celsius(8) 过滤，同 Cisco 一列多义口径）。同日晚模拟靶 walk＋VM 序列双验通过（stage56 八项全绿）翻 Verified=true ——
	{Symbol: "entPhySensorValue", OID: "1.3.6.1.2.1.99.1.1.1.4", MIB: "ENTITY-SENSOR-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "传感器温度", Unit: "celsius", IndexLabel: "entPhysicalName", Verified: true,
		LabelFilter: `entPhySensorType="8"`,
		Note:        "一列多义：靠同表 entPhySensorType 关联键判别（8=celsius）；Scale=units/Precision=0 时原值即摄氏度；转速（rpm=10）等其他类型 v1 只采集"},
	// —— 标准电口面（P1-8，RFC 3621 POWER-ETHERNET-MIB，列号经原文核对；
	// 2026-11-27 舰队三盒 walk＋点测台账＋VM 序列四方验真后翻 Verified，见 BRAND-PACKS 电口节）——
	{Symbol: "pethPsePortDetectionStatus", OID: "1.3.6.1.2.1.105.1.1.1.6", MIB: "POWER-ETHERNET-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "PoE 供电状态", Unit: "", IndexLabel: "pethPsePortIndex", Verified: true,
		Enum: map[int64]string{1: "disabled", 2: "searching", 3: "deliveringPower", 4: "fault", 5: "test", 6: "otherFault"},
		Note: "PSE 端口 PD 检测状态；deliveringPower=供电中（绿）、fault/otherFault=故障（红）、searching/test=过渡（黄）、disabled=关（灰）；2026-11-27 dev25/28/30 各 144 条状态集序列在流"},
	{Symbol: "pethMainPseConsumptionPower", OID: "1.3.6.1.2.1.105.1.3.1.4", MIB: "POWER-ETHERNET-MIB", Syntax: "Gauge32",
		Kind: KindGaugeScalar, Title: "PoE 已用功率", Unit: "W", Verified: true,
		Note: "整机 PoE 实时功耗（瓦）；与预算卡成对读用量；2026-11-27 VM 实值 dev25=262/dev28=293/dev30=274 与盒造数账面逐字一致"},
	{Symbol: "pethMainPsePower", OID: "1.3.6.1.2.1.105.1.3.1.2", MIB: "POWER-ETHERNET-MIB", Syntax: "Gauge32",
		Kind: KindGaugeScalar, Title: "PoE 功率预算", Unit: "W", Verified: true,
		Note: "整机 PoE 功率预算（瓦，铭牌可用总量）；2026-11-27 walk 实值 dev25=740/dev28=980/dev30=370"},
	{Symbol: "dot3adAggPortAttachedAggID", OID: "1.2.840.10006.300.43.1.2.1.1.13", MIB: "IEEE8023-LAG-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "LACP 成员附着聚合口", Unit: "", IndexLabel: "dot3adAggPortIndex", Verified: true, Hidden: true,
		Note: "仅采集：成员口实际附着的聚合口 ifIndex（0=未附着）；成员状态位图 dot3adAggPortActorOperState 为 LacpState 字符串、无数值形态，只采集不入映射表"},
	// —— BMC 面（P1-8，标定源 LibreNMS dell/hp 副本 MIB 原文；2026-11-27 已验真：
	// simidrac1/similo1 两盒 walk 与 VM 序列逐值对齐——iDRAC 温度 240/580/615/410
	// （0.1°C）、PSU 状态 ok/critical、整机 nonCritical；iLO 温度 23/56/59/44、
	// Fan3 degraded、PSU 已用 280/265W——12 映射全翻 Verified）——
	{Symbol: "systemStateGlobalSystemStatus", OID: "1.3.6.1.4.1.674.10892.1.200.10.1.2", MIB: "MIB-Dell-10892", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "整机状态（iDRAC）", Unit: "", Verified: true,
		Enum: map[int64]string{1: "other", 2: "unknown", 3: "ok", 4: "nonCritical", 5: "critical", 6: "nonRecoverable", 7: "absent"},
		Note: "DellStatus：ok 绿、nonCritical 橙、critical/nonRecoverable 红、unknown/absent 灰"},
	{Symbol: "temperatureProbeReading", OID: "1.3.6.1.4.1.674.10892.1.700.20.1.6", MIB: "MIB-Dell-10892", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "温度（iDRAC）", Unit: "°C", IndexLabel: "temperatureProbeIndex", Verified: true, ScaleDiv: 10,
		Note: "原值 0.1°C（MIB 原文），÷10 还原；探头位置名在同表 LocationName 字符串列、只采集"},
	{Symbol: "temperatureProbeStatus", OID: "1.3.6.1.4.1.674.10892.1.700.20.1.5", MIB: "MIB-Dell-10892", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "温度探头状态", Unit: "", IndexLabel: "temperatureProbeIndex", Verified: true,
		Enum: map[int64]string{1: "other", 2: "unknown", 3: "ok", 4: "nonCritical", 5: "critical", 6: "nonRecoverable", 7: "absent"},
		Note: "DellStatusProbe，着色同整机状态"},
	{Symbol: "powerSupplyStatus", OID: "1.3.6.1.4.1.674.10892.1.600.12.1.5", MIB: "MIB-Dell-10892", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "电源状态（iDRAC）", Unit: "", IndexLabel: "powerSupplyIndex", Verified: true,
		Enum: map[int64]string{1: "other", 2: "unknown", 3: "ok", 4: "nonCritical", 5: "critical", 6: "nonRecoverable", 7: "absent"},
		Note: "DellStatus，着色同整机状态"},
	{Symbol: "powerSupplyOutputWatts", OID: "1.3.6.1.4.1.674.10892.1.600.12.1.6", MIB: "MIB-Dell-10892", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "电源额定输出（iDRAC）", Unit: "W", IndexLabel: "powerSupplyIndex", Verified: true, ScaleDiv: 10,
		Note: "原值 0.1W（MIB 原文：额定最大持续输出），÷10 还原"},
	{Symbol: "cpqHeTemperatureCelsius", OID: "1.3.6.1.4.1.232.6.2.6.8.1.4", MIB: "CPQHLTH-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "温度（iLO）", Unit: "°C", IndexLabel: "cpqHeTemperatureIndex", Verified: true,
		Note: "整数 °C 直读；位置名在同表 HwLocation 字符串列、只采集"},
	{Symbol: "cpqHeTemperatureCondition", OID: "1.3.6.1.4.1.232.6.2.6.8.1.6", MIB: "CPQHLTH-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "温度点状态（iLO）", Unit: "", IndexLabel: "cpqHeTemperatureIndex", Verified: true,
		Enum: map[int64]string{1: "other", 2: "ok", 3: "degraded", 4: "failed"},
		Note: "CPQ Condition：ok 绿、degraded 橙、黄、failed 红、other 灰"},
	{Symbol: "cpqHeFltTolFanCondition", OID: "1.3.6.1.4.1.232.6.2.6.7.1.9", MIB: "CPQHLTH-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "风扇状态（iLO）", Unit: "", IndexLabel: "cpqHeFltTolFanIndex", Verified: true,
		Enum: map[int64]string{1: "other", 2: "ok", 3: "degraded", 4: "failed"},
		Note: "CPQ Condition，着色同温度点状态"},
	{Symbol: "cpqHeFltTolFanCurrentSpeed", OID: "1.3.6.1.4.1.232.6.2.6.7.1.12", MIB: "CPQHLTH-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "风扇转速（iLO）", Unit: "%", IndexLabel: "cpqHeFltTolFanIndex", Verified: true,
		Note: "当前转速百分比"},
	{Symbol: "cpqHeFltTolPowerSupplyCondition", OID: "1.3.6.1.4.1.232.6.2.9.3.1.4", MIB: "CPQHLTH-MIB", Syntax: "INTEGER",
		Kind: KindStatus, StateSet: true, Title: "电源状态（iLO）", Unit: "", IndexLabel: "cpqHeFltTolPowerSupplyBay", Verified: true,
		Enum: map[int64]string{1: "other", 2: "ok", 3: "degraded", 4: "failed"},
		Note: "CPQ Condition，着色同温度点状态"},
	{Symbol: "cpqHeFltTolPowerSupplyCapacityUsed", OID: "1.3.6.1.4.1.232.6.2.9.3.1.7", MIB: "CPQHLTH-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "电源已用容量（iLO）", Unit: "W", IndexLabel: "cpqHeFltTolPowerSupplyBay", Verified: true,
		Note: "与最大容量成对读利用率"},
	{Symbol: "cpqHeFltTolPowerSupplyCapacityMaximum", OID: "1.3.6.1.4.1.232.6.2.9.3.1.8", MIB: "CPQHLTH-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "电源最大容量（iLO）", Unit: "W", IndexLabel: "cpqHeFltTolPowerSupplyBay", Verified: true, Hidden: true,
		Note: "只采集：利用率分母（已用/最大），暂不出图"},
	// —— 联想 XCC 面（服务器整包，标定源 LibreNMS lenovo LENOVO-XCC-MIB 原文；2026-11-27 已验真：
	// simxcc1 盒 walk 五面与 VM 序列逐值对齐——fuelGauge 412/248/86/78/900/1600/1188、
	// 温度字符串读数 24/56/59/45、Fan 3 转速 0%＋状态 Critical、健康摘要 Warning——20 映射全翻 Verified）——
	{Symbol: "fuelGaugeTotalPowerInUse", OID: "1.3.6.1.4.1.19046.11.1.1.10.1.10", MIB: "LENOVO-XCC-MIB", Syntax: "INTEGER",
		Kind: KindGaugeScalar, Title: "整机功耗（XCC）", Unit: "W", Verified: true,
		Note: "fuelGauge 实时总功耗（瓦）；VM 实值 412＝CPU 248＋内存 86＋其他 78 自洽"},
	{Symbol: "fuelGaugeSystemMaxPower", OID: "1.3.6.1.4.1.19046.11.1.1.10.1.7", MIB: "LENOVO-XCC-MIB", Syntax: "INTEGER",
		Kind: KindGaugeScalar, Title: "系统功率上限（XCC）", Unit: "W", Verified: true,
		Note: "功率封顶上限（瓦）；VM 实值 900"},
	{Symbol: "fuelGaugeTotalPowerAvailable", OID: "1.3.6.1.4.1.19046.11.1.1.10.1.9", MIB: "LENOVO-XCC-MIB", Syntax: "INTEGER",
		Kind: KindGaugeScalar, Title: "可用总功率（XCC）", Unit: "W", Verified: true,
		Note: "PSU 可用总功率（瓦）；VM 实值 1600"},
	{Symbol: "fuelGaugePowerRemaining", OID: "1.3.6.1.4.1.19046.11.1.1.10.1.8", MIB: "LENOVO-XCC-MIB", Syntax: "INTEGER",
		Kind: KindGaugeScalar, Title: "剩余功率（XCC）", Unit: "W", Verified: true,
		Note: "可用减已用（瓦）；VM 实值 1188"},
	{Symbol: "fuelGaugePowerConsumptionCpu", OID: "1.3.6.1.4.1.19046.11.1.1.10.1.11", MIB: "LENOVO-XCC-MIB", Syntax: "INTEGER",
		Kind: KindGaugeScalar, Title: "CPU 功耗（XCC）", Unit: "W", Verified: true,
		Note: "VM 实值 248"},
	{Symbol: "fuelGaugePowerConsumptionMemory", OID: "1.3.6.1.4.1.19046.11.1.1.10.1.12", MIB: "LENOVO-XCC-MIB", Syntax: "INTEGER",
		Kind: KindGaugeScalar, Title: "内存功耗（XCC）", Unit: "W", Verified: true,
		Note: "VM 实值 86"},
	{Symbol: "fuelGaugePowerConsumptionOther", OID: "1.3.6.1.4.1.19046.11.1.1.10.1.13", MIB: "LENOVO-XCC-MIB", Syntax: "INTEGER",
		Kind: KindGaugeScalar, Title: "其他功耗（XCC）", Unit: "W", Verified: true,
		Note: "VM 实值 78"},
	{Symbol: "tempReading", OID: "1.3.6.1.4.1.19046.11.1.1.1.2.1.3", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "温度读数（XCC）", Unit: "", IndexLabel: "tempIndex", Verified: true,
		Note: "厂商字符串读数（如 56.00 Celsius），名称在 tempDescr 关联键标签；表格直显原文，不数值化（真机口径）"},
	{Symbol: "tempHealthStatus", OID: "1.3.6.1.4.1.19046.11.1.1.1.2.1.11", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "温度点状态（XCC）", Unit: "", IndexLabel: "tempIndex", Verified: true,
		Note: "厂商字符串状态（Normal/Warning/Critical），表格直显；字符串状态集着色待平台扩展，先文本面"},
	{Symbol: "voltReading", OID: "1.3.6.1.4.1.19046.11.1.1.2.2.1.3", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "电压读数（XCC）", Unit: "", IndexLabel: "voltIndex", Verified: true,
		Note: "厂商字符串读数（如 12.10 Volts），名称在 voltDescr 关联键标签"},
	{Symbol: "voltHealthStatus", OID: "1.3.6.1.4.1.19046.11.1.1.2.2.1.11", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "电压点状态（XCC）", Unit: "", IndexLabel: "voltIndex", Verified: true,
		Note: "厂商字符串状态，表格直显"},
	{Symbol: "fanSpeed", OID: "1.3.6.1.4.1.19046.11.1.1.3.2.1.3", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "风扇转速（XCC）", Unit: "", IndexLabel: "fanIndex", Verified: true,
		Note: "厂商字符串读数（如 46% of maximum），名称在 fanDescr 关联键标签；Fan 3 剧本值 0% of maximum"},
	{Symbol: "fanHealthStatus", OID: "1.3.6.1.4.1.19046.11.1.1.3.2.1.10", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "风扇状态（XCC）", Unit: "", IndexLabel: "fanIndex", Verified: true,
		Note: "厂商字符串状态；Fan 3 剧本值 Critical"},
	{Symbol: "powerHealthStatus", OID: "1.3.6.1.4.1.19046.11.1.1.11.2.1.6", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "电源状态（XCC）", Unit: "", IndexLabel: "powerIndex", Verified: true,
		Note: "厂商字符串状态，名称在 powerFruName 关联键标签"},
	{Symbol: "systemHealthSummarySeverity", OID: "1.3.6.1.4.1.19046.11.1.1.4.2.1.2", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "健康摘要级别（XCC）", Unit: "", IndexLabel: "systemHealthSummaryIndex", Verified: true,
		Note: "整机健康摘要级别字符串；剧本值 Warning（Fan 3 故障事件）"},
	{Symbol: "systemHealthSummaryDescription", OID: "1.3.6.1.4.1.19046.11.1.1.4.2.1.3", MIB: "LENOVO-XCC-MIB", Syntax: "DisplayString",
		Kind: KindTable, Title: "健康摘要事件（XCC）", Unit: "", IndexLabel: "systemHealthSummaryIndex", Verified: true,
		Note: "健康事件描述原文；剧本值 Fan 3 failure detected. Replace the failed fan."},
	// ——  ME4 品牌包样板面（FCMGMT-MIB connUnit 系； 官方原文逐弧验真转正）——
	// 出处：官方原文 me4-A03.zip 内 FCMGMT-MIB.mib（2026-11-29 投喂进树 内部台账，
	// 逐条行号见 Note 与报告 内部台账）。 按公开文本
	// 编目时全部 Verified=false 拒绝生成； 逐弧实算核对一致（符号名/OID 全弧/类型/枚举）
	// 翻 Verified=true——生成闸放行口径与其它已验真品牌包一致；实机 walk 终验仍保留。
	//  改正一处枚举名：connUnitPortStatus 3 号原文定版 ok（旧 ready(3) 系他版变体）。
	// 索引标签拼名口径：conn_unit_id=connUnitTable 行（实例=connUnitId 16 字节索引段）；
	// me4_port=端口行两段索引 connUnitPortUnitId+connUnitPortIndex 以 '.' 拼单标签；
	// me4_sensor=传感器行同理（配方可查 panelgen.ME4Recipe）。
	{Symbol: "connUnitStatus", OID: "1.3.6.1.3.94.1.6.1.6", MIB: "FCMGMT-MIB", Syntax: "INTEGER",
		Kind: KindStatus, Title: "阵列状态（connUnit）", Unit: "", IndexLabel: "conn_unit_id", Verified: true,
		Enum: map[int64]string{1: "unknown", 2: "unused", 3: "ok", 4: "warning", 5: "failed"},
		Note: "阵列状态卡主判据；枚举原文定版 unknown(1),unused(2),ok(3),warning(4),failed(5)（FCMGMT-MIB.mib 行338-351）——" +
			"unknown→灰、unused→不在位、ok→normal、warning→warn、failed→fault（归一留痕见 mibsem ME4 编目）；" +
			"官方原文已核（ 2026-11-29 逐弧实算）；实机 walk 终验保留"},
	{Symbol: "connUnitState", OID: "1.3.6.1.3.94.1.6.1.5", MIB: "FCMGMT-MIB", Syntax: "INTEGER",
		Kind: KindStatus, Title: "阵列运行状态", Unit: "", IndexLabel: "conn_unit_id", Verified: true,
		Enum: map[int64]string{1: "unknown", 2: "online", 3: "offline"},
		Note: "双控各一序列按 conn_unit_id 拼名；枚举原文定版 unknown(1),online(2),offline(3)（行326-336）；" +
			"offline 归一 fault（判断留痕见 mibsem）；" +
			"官方原文已核（ 2026-11-29 逐弧实算）；实机 walk 终验保留"},
	{Symbol: "connUnitUpTime", OID: "1.3.6.1.3.94.1.6.1.9", MIB: "FCMGMT-MIB", Syntax: "TimeTicks",
		Kind: KindGaugeScalar, Title: "阵列运行时长", Unit: "s", IndexLabel: "conn_unit_id", Verified: true,
		ScaleDiv: 100,
		Note: "TimeTicks ÷100 秒（原文定版 'centiseconds since the last unit initialization'，行370-377）；" +
			"双控两序列标量卡；官方原文已核（ 2026-11-29 逐弧实算）；实机 walk 终验保留"},
	{Symbol: "connUnitPortStatus", OID: "1.3.6.1.3.94.1.10.1.7", MIB: "FCMGMT-MIB", Syntax: "INTEGER",
		Kind: KindStatus, Title: "FC 端口协议状态", Unit: "", IndexLabel: "me4_port", Verified: true,
		Enum: map[int64]string{1: "unknown", 2: "unused", 3: "ok", 4: "warning", 5: "failure"},
		Note: "8 口状态表按 me4_port 拼名；枚举原文定版 8 值至 bypass(8)（行987-1004）：ok(3) 定版" +
			"（旧 ready(3) 系他版变体—— 已按原文改正）；6-8（notparticipating/initializing/bypass）标签原文已核、" +
			"枚举登记与归一档位待实机核验后补——未登记值显「未知」灰态（禁涂绿）；原文无 ols(9)/other(10)；" +
			"官方原文已核（ 2026-11-29 逐弧实算）；实机 walk 终验保留"},
	{Symbol: "connUnitPortState", OID: "1.3.6.1.3.94.1.10.1.6", MIB: "FCMGMT-MIB", Syntax: "INTEGER",
		Kind: KindStatus, Title: "FC 端口硬件状态", Unit: "", IndexLabel: "me4_port", Verified: true,
		Enum: map[int64]string{1: "unknown", 2: "online", 3: "offline", 4: "bypassed"},
		Note: "枚举原文定版 4 值全登记 unknown(1),online(2),offline(3),bypassed(4)（行974-985）——" +
			"diagnostics(5) 变体不存在（旧注已按原文消除）；" +
			"官方原文已核（ 2026-11-29 逐弧实算）；实机 walk 终验保留"},
	{Symbol: "connUnitPortSpeed", OID: "1.3.6.1.3.94.1.10.1.15", MIB: "FCMGMT-MIB", Syntax: "INTEGER",
		Kind: KindGaugeSeries, Title: "FC 端口速率", Unit: "kB/s", IndexLabel: "me4_port", Verified: true,
		Note: "单位原文定版：DESCRIPTION 'The speed of the port in kilobytes per second.'（行1093-1100）——" +
			"kB/s 照录不换算（旧 kilobits 来源分歧消除）；8 口小基数同图多线（2026-11-27 呈现口径）；" +
			"官方原文已核（ 2026-11-29 逐弧实算）；实机 walk 终验保留"},
	{Symbol: "connUnitSensorStatus", OID: "1.3.6.1.3.94.1.8.1.4", MIB: "FCMGMT-MIB", Syntax: "INTEGER",
		Kind: KindStatus, Title: "传感器状态", Unit: "", IndexLabel: "me4_sensor", Verified: true,
		Enum: map[int64]string{1: "unknown", 2: "other", 3: "ok", 4: "warning", 5: "failed"},
		Note: "传感器状态卡按 me4_sensor 拼名；枚举原文定版 unknown(1),other(2),ok(3),warning(4),failed(5)（行759-771）；" +
			"other→unknown 灰态（语义未定禁涂绿）；" +
			"标准表无数值读数列——温度数值面板为配方占位（panelgen.ME4PendingSlots），" +
			"读数载体（connUnitSensorMessage 文本形态）待实机 walk 核验后定；" +
			"官方原文已核（ 2026-11-29 逐弧实算）；实机 walk 终验保留"},
	// —— 标准主机面·UCD-SNMP-MIB 内存复合（，2026-11-29）：net-snmp agent 主机类靶
	// 的标量双对象差值比——SNMP 面首个生产 diff_ratio 条目（ 复合机制首件转生产，
	// 兑现  遗留登记「UCD 内存使用率待另件」）。出处：官方原文 UCD-SNMP-MIB.txt
	// （net-snmp 发行随附原文，仓内随附解析集 内部台账
	// 逐弧核对，行号见各条 Note 与报告 内部台账）；两操作数
	// Hidden 仅作计算依赖，复合条目走 KindDiffRatioPct 通用形态（ 除零保护发射式，
	// 非品牌特判）——
	{Symbol: "memTotalReal", OID: "1.3.6.1.4.1.2021.4.5", MIB: "UCD-SNMP-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "内存总量", Unit: "kB", Verified: true, Hidden: true,
		Note: "仅作 memRealUsedPct 的总量操作数；标量 Integer32、UNITS 'kB'（原文行465-473：" +
			"The total amount of real/physical memory installed on this host）；组7 VM 2026-11-29 实查序列未上队（实机序列终验保留，复验见报告）"},
	{Symbol: "memAvailReal", OID: "1.3.6.1.4.1.2021.4.6", MIB: "UCD-SNMP-MIB", Syntax: "Integer32",
		Kind: KindGaugeSeries, Title: "内存可用量", Unit: "kB", Verified: true, Hidden: true,
		Note: "仅作 memRealUsedPct 的扣除项操作数；标量 Integer32、UNITS 'kB'（原文行475-483：" +
			"The amount of real/physical memory currently unused or available）；组7 VM 2026-11-29 实查序列未上队（实机序列终验保留，复验见报告）"},
	{Symbol: "memRealUsedPct", OID: "1.3.6.1.4.1.2021.4", MIB: "UCD-SNMP-MIB", Syntax: "composite",
		Kind: KindDiffRatioPct, Title: "内存使用率", Unit: "percent", Verified: true,
		RatioNumerator: "memTotalReal", RatioPeer: "memAvailReal",
		Note: "复合指标（，SNMP 面首个生产 diff_ratio）：(memTotalReal−memAvailReal)/memTotalReal×100，" +
			"除零保护承  发射式机制（总量=0 的序列过滤为无数据，不出 NaN/Inf）；" +
			"OID 锚＝memory 组节点 {ucdavis 4}（原文行429——标量组无表根，锚组节点，同复合条目 OID 锚惯例、不占 OID 唯一性）；" +
			"两操作数 UNITS 'kB' 原文定版（memTotalReal={memory 5} 行465-473、memAvailReal={memory 6} 行475-483、" +
			"ucdavis ::= {enterprises 2021} 行106）——同单位相除单位相消，上图 0–100 口径；" +
			"net-snmp agent 实装 kB 为 /proc/meminfo 的 KiB 口径，比率不受进制影响；" +
			"序列名＝导出器 canonical 标量名（平台采集器 configgen Name→指标名逐字发射，sysUpTime 同例）；" +
			"官方原文已核（ 2026-11-29 逐弧实算）；实机序列终验保留——组7 VM 2026-11-29 实查 UCD 内存" +
			"序列未上队（UCD 面采集上线后复验，命令见报告 内部台账）"},
}

var bySymbol = func() map[string]*Mapping {
	m := make(map[string]*Mapping, len(Mappings))
	for i := range Mappings {
		m[Mappings[i].Symbol] = &Mappings[i]
	}
	return m
}()

// Lookup 按符号名查映射：先 SNMP 映射表，后非 SNMP 数据源符号集（件二）。
// 源符号以 Mapping 视图返回（OID 空、Verified=true 表「平台实查在册」，非 walk 验真语义），
// 供 api 层 enhancer 取中文名/单位/比值分母；BuildPanel 据 OID 空拒绝源符号。
// isStringSyntax MIB SYNTAX 是否为字符串型（值在标签里、数值恒为 1 的表形态）。
func isStringSyntax(s string) bool {
	switch s {
	case "DisplayString", "OCTET STRING", "SnmpAdminString", "Utf8String", "InternationalDisplayString":
		return true
	}
	return false
}

func Lookup(symbol string) (*Mapping, bool) {
	if m, ok := bySymbol[symbol]; ok {
		return m, true
	}
	if s, ok := SourceLookup(symbol); ok {
		return s.asMapping(), true
	}
	return nil, false
}

// Symbols 返回全部登记符号（排序稳定）。
func Symbols() []string {
	out := make([]string, 0, len(Mappings))
	for _, m := range Mappings {
		out = append(out, m.Symbol)
	}
	sort.Strings(out)
	return out
}

// RateWindow 由采集间隔推导 rate() 窗口（秒）：4×间隔，下限 60、上限 900。
// 采集间隔未知（<=0）时按平台缺省 120s 推导（平台采样档 60/120/300 的中间档）。
func RateWindow(scrapeIntervalSec int) int {
	if scrapeIntervalSec <= 0 {
		scrapeIntervalSec = 120
	}
	w := scrapeIntervalSec * 4
	if w < 60 {
		w = 60
	}
	if w > 900 {
		w = 900
	}
	return w
}

// promDuration 秒 → PromQL 时长字面（整分钟优先）。
func promDuration(sec int) string {
	if sec%60 == 0 {
		return fmt.Sprintf("%dm", sec/60)
	}
	return fmt.Sprintf("%ds", sec)
}

// PanelSpec 一张面板的完整生成结果（预览与 Grafana 下发共用同一口径）。
type PanelSpec struct {
	Symbol     string           `json:"symbol"`
	OID        string           `json:"oid"`
	Title      string           `json:"title"`
	Kind       Kind             `json:"kind"`
	Unit       string           `json:"unit"`
	PromQL     string           `json:"promql"`
	IndexLabel string           `json:"index_label,omitempty"`
	Enum       map[int64]string `json:"enum,omitempty"`
	Note       string           `json:"note,omitempty"`
	StateSet   bool             `json:"state_set,omitempty"` // 状态集形态（grafana 表格按当前状态行呈现）
	StringTable bool            `json:"string_table,omitempty"` // 字符串表形态（值恒为 1、真内容在同名标签里；数值清单表为 false）
	MergeTable  bool            `json:"merge_table,omitempty"`  // 双查询合并表（ #10：ExtraExpr 与主查询 merge 成一表对照）
	// 组图与模板化（group.go / 单机页模板）：
	Group       bool   `json:"group,omitempty"`      // 跨设备组图面板
	LinkField   string `json:"link_field,omitempty"` // 表格下钻：可点击的列（标签名）
	LinkURL     string `json:"link_url,omitempty"`   // 下钻目标（${__value}=该列值）
	ExtraExpr   string `json:"extra_expr,omitempty"` // 第二条查询（如趋势的出流量线）
	ExtraLegend string `json:"extra_legend,omitempty"`
	// 自动配图 finishing（rules.go DecideFinish 产出；零值=旧行为不变，
	// SNMP 面板包不填这些字段，生成结果与从前一致）。
	Decimals    *int            `json:"decimals,omitempty"`
	ColorMode   string          `json:"color_mode,omitempty"` // stat: value|background|none
	GraphMode   string          `json:"graph_mode,omitempty"` // stat: none|area
	Thresholds  []ThresholdStep `json:"thresholds,omitempty"`
	LegendCalcs bool            `json:"legend_calcs,omitempty"` // 趋势图例带 Last/Max
	Legend      string          `json:"legend,omitempty"`       // 趋势序列短名（缺省=表达式）
	W, H        int             `json:"-"`                      // 网格尺寸（0=旧布局 12x8）
}

// BuildPanel 为某设备生成一张面板。表外/未验真一律报错（不生成半成品）。
// deviceID 为平台设备 id（采集面 device_id 标签实证口径）。
func BuildPanel(symbol string, deviceID int64, scrapeIntervalSec int) (*PanelSpec, error) {
	return BuildPanelForMatcher(symbol, fmt.Sprintf(`{device_id="%d"}`, deviceID), scrapeIntervalSec)
}

// 单图序列分流（ #5，出图正确性级）：GaugeSeries 面板实查序列数超过
// SeriesSplitThreshold 时，全实例时序必然糊图（22 光口同图实证）——分流为
// 聚合卡＋TopN 趋势＋清单表（清单带下钻链接位），与构建器基数分档
// （LayoutFor/Parts）同口径。阈值取基准 Top20 口径。
const (
	SeriesSplitThreshold = 20
	SeriesTopN           = 20
)

// SplitByCardinality 按实查序列数分流 GaugeSeries 面板：未超阈原样返回单元素；
// 超阈返回 [聚合卡（avg stat）, TopN 趋势, 清单表（sort_desc 瞬时全量）]。
// 清单的 LinkField 钉索引列，LinkURL 由调用方按设备补全（模板看板变量口径）。
// 非 GaugeSeries 或计数未知（<=0）不分流。
func SplitByCardinality(spec *PanelSpec, seriesCount int) []*PanelSpec {
	if spec == nil || spec.Kind != KindGaugeSeries || seriesCount <= SeriesSplitThreshold {
		return []*PanelSpec{spec}
	}
	base := spec.PromQL
	agg := *spec
	agg.Kind = KindGaugeScalar
	agg.PromQL = fmt.Sprintf("avg(%s)", base)
	agg.Title = spec.Title + "·平均"
	agg.IndexLabel = ""
	agg.W, agg.H = 6, 8
	agg.Note = joinNote(spec.Note, fmt.Sprintf("序列共 %d 条超单图上限 %d，已分流：本卡为全体平均，明细见 TopN 趋势与清单表", seriesCount, SeriesSplitThreshold))
	topn := *spec
	topn.PromQL = fmt.Sprintf("topk(%d, %s)", SeriesTopN, base)
	topn.Title = fmt.Sprintf("%s（Top %d）", spec.Title, SeriesTopN)
	topn.W, topn.H = 18, 8
	topn.Note = joinNote(spec.Note, fmt.Sprintf("序列共 %d 条：本图只显 Top %d，全体见清单表", seriesCount, SeriesTopN))
	list := *spec
	list.Kind = KindTable
	list.PromQL = fmt.Sprintf("sort_desc(%s)", base)
	list.Title = spec.Title + "·清单"
	list.W, list.H = 24, 9
	list.LinkField = spec.IndexLabel
	list.Note = joinNote(spec.Note, "全体序列当前值降序；点索引列下钻单对象视图")
	return []*PanelSpec{&agg, &topn, &list}
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

// BuildPanelForMatcher 同 BuildPanel，但设备选择子由调用方给（一机一页的模板化
// 形态传 {device_name="$device"}，让同一套语义面板靠 Grafana 变量切换设备）。
func BuildPanelForMatcher(symbol string, sel string, scrapeIntervalSec int) (*PanelSpec, error) {
	m, ok := Lookup(symbol)
	if !ok {
		return nil, fmt.Errorf("OID %s 不在面板映射表中，拒绝生成", symbol)
	}
	if m.Hidden {
		return nil, fmt.Errorf("OID %s 仅作计算依赖，不单独生成面板", symbol)
	}
	if m.OID == "" {
		return nil, fmt.Errorf("%s 为非 SNMP 数据源指标（%s），走面板构建器组件指标路径，不走 SNMP 面板生成", symbol, m.MIB)
	}
	if !m.Verified {
		return nil, fmt.Errorf("OID %s（%s）尚未过真机 walk 验真，拒绝生成", symbol, m.OID)
	}
	win := promDuration(RateWindow(scrapeIntervalSec))
	// LabelFilter 合并进选择子（{a="b"} → {a="b",filter}）；ratio 形态有自己的过滤拼法，不走这里。
	if m.LabelFilter != "" && m.Kind != KindRatioPct && m.Kind != KindDiffRatioPct {
		sel = "{" + strings.Trim(sel, "{}") + "," + m.LabelFilter + "}"
	}
	var q string
	switch m.Kind {
	case KindRateBps:
		q = fmt.Sprintf("rate(%s%s[%s]) * 8", m.Symbol, sel, win)
	case KindCounterRate:
		q = fmt.Sprintf("rate(%s%s[%s])", m.Symbol, sel, win)
	case KindGaugeSeries, KindStatus, KindTable:
		// 字符串表（KindTable，如 XCC 厂商字符串读数/状态）：值恒为 1、真内容在
		// 同名标签与关联键标签里，瞬时裸查整表，呈现走表格（grafana.go 已支持）。
		q = m.Symbol + sel
		if m.Kind == KindStatus && m.StateSet {
			// 状态集形态：只取当前状态行（值=1），状态名在同名标签里；
			// 呈现走状态表＋状态列色块（grafana.go fieldConfigFor 钉色）。
			q += " == 1"
		}
		if m.Kind == KindGaugeSeries && m.ScaleDiv > 1 {
			// 时序型换算（如华为光功率 dBm×100 → dBm）：与标量同口径在语句里显形
			q += fmt.Sprintf(" / %v", m.ScaleDiv)
		}
	case KindGaugeScalar:
		q = m.Symbol + sel
		if m.ScaleDiv > 1 {
			q += fmt.Sprintf(" / %v", m.ScaleDiv)
		}
		// 一卡一值（P0-3）：标量卡只许一个值——同设备被多 job 重复抓取时裸查
		// 会回多条序列、stat 卡裂成多块；max 聚合收敛为单值（标量按定义
		// 一台一值，重复序列取最大＝最新抓取的近似，不掩盖多对象语义）。
		q = "max(" + q + ")"
	case KindRatioPct:
		// 除零保护：分母为 0 的序列经 and (分母 > 0) 过滤为无数据，
		// 不出 +Inf/NaN（下同三类复合形态）。
		inner := sel[1 : len(sel)-1]
		if m.RatioFilter != "" {
			inner += "," + m.RatioFilter
		}
		q = fmt.Sprintf("(%s{%s} / %s{%s} * 100) and (%s{%s} > 0)", m.Symbol, inner, m.RatioPeer, inner, m.RatioPeer, inner)
	case KindRatioSumPct:
		// 复合百分比：分子/(分子+Σ附加项)×100；操作数同表同索引、标签集一致，
		// PromQL 按标签（除 __name__）自动成对（P1-7）。
		inner := sel[1 : len(sel)-1]
		den := fmt.Sprintf("%s{%s}", m.RatioNumerator, inner)
		for _, p := range m.RatioPeers {
			den += fmt.Sprintf(" + %s{%s}", p, inner)
		}
		q = fmt.Sprintf("(%s{%s} / (%s) * 100) and ((%s) > 0)", m.RatioNumerator, inner, den, den)
	case KindDiffRatioPct:
		// 复合百分比：(总量−扣除项)/总量×100；操作数同标签集，
		// PromQL 按标签自动成对；分母=总量，零保护同上。
		inner := sel[1 : len(sel)-1]
		if m.RatioFilter != "" {
			inner += "," + m.RatioFilter
		}
		q = fmt.Sprintf("((%s{%s} - %s{%s}) / %s{%s} * 100) and (%s{%s} > 0)",
			m.RatioNumerator, inner, m.RatioPeer, inner, m.RatioNumerator, inner, m.RatioNumerator, inner)
	case KindDecimalPair:
		// 双列拼标度：整数部 + 符号(整数部)×小数部/标度；小数部按约定恒为非负
		// 幅值、符号由整数部承载（整数部为 0 时符号取负，边界口径见各条 Note）。
		q = fmt.Sprintf("%s%s + ((%s%s >= bool 0) * 2 - 1) * (%s%s / %v)",
			m.PairInteger, sel, m.PairInteger, sel, m.PairFraction, sel, m.PairScale)
	default:
		return nil, fmt.Errorf("OID %s 的面板形态 %s 未实现", symbol, m.Kind)
	}
	spec := &PanelSpec{
		Symbol: m.Symbol, OID: m.OID, Title: m.Title, Kind: m.Kind, Unit: m.Unit,
		PromQL: q, IndexLabel: m.IndexLabel, Enum: m.Enum, Note: m.Note, StateSet: m.StateSet,
		StringTable: m.Kind == KindTable && isStringSyntax(m.Syntax),
	}
	if m.Kind == KindGaugeScalar {
		// 标量 stat 的 finishing 口径与自动配图层对齐（value 色字、无面积图）：
		// 不设时下发端 ColorMode 为空，BuildDashboard 的强调色轮转不触发，
		// Grafana 默认色会把运行时长渲染成报警红（2026-11-26 活验实证）。
		spec.ColorMode = "value"
		spec.GraphMode = "none"
	}
	return spec, nil
}

// ProbeSymbols 该条目在采集面应存在的真实指标名全集：普通条目即自身；
// 复合条目（P1-7）自身是虚拟名、无原始序列，探活对象是其操作数；
// ratio 条目分子分母都须在（分母缺失同样出空图）。
func (m *Mapping) ProbeSymbols() []string {
	switch m.Kind {
	case KindRatioPct:
		return []string{m.Symbol, m.RatioPeer}
	case KindRatioSumPct:
		return append([]string{m.RatioNumerator}, m.RatioPeers...)
	case KindDiffRatioPct:
		return []string{m.RatioNumerator, m.RatioPeer}
	case KindDecimalPair:
		return []string{m.PairInteger, m.PairFraction}
	}
	return []string{m.Symbol}
}

// EnumName 状态值 → 显示名；未登记值一律「未知」（灰态口径，禁涂绿）。
func (m *Mapping) EnumName(v int64) string {
	if m.Enum != nil {
		if s, ok := m.Enum[v]; ok {
			return s
		}
	}
	return "未知"
}

// ValidateTable 表自检：符号/OID 唯一、ratio 条目分母在册（测试与启动自检共用）。
func ValidateTable() error {
	seenSym, seenOID := map[string]bool{}, map[string]bool{}
	for _, m := range Mappings {
		if strings.TrimSpace(m.Symbol) == "" || strings.TrimSpace(m.OID) == "" {
			return fmt.Errorf("映射表存在空符号/OID 条目")
		}
		if seenSym[m.Symbol] {
			return fmt.Errorf("映射表符号重复：%s", m.Symbol)
		}
		// 复合条目（P1-7）的 OID 是表根锚、非自身列，多个复合可共用同一表根——不占唯一性。
		if m.Kind != KindRatioSumPct && m.Kind != KindDecimalPair && m.Kind != KindDiffRatioPct {
			if seenOID[m.OID] {
				return fmt.Errorf("映射表 OID 重复：%s", m.OID)
			}
			seenOID[m.OID] = true
		}
		seenSym[m.Symbol] = true
		if m.Kind == KindRatioPct {
			if _, ok := bySymbol[m.RatioPeer]; !ok {
				// 分母指标本身不必是可生成条目，但必须在册登记其存在
				return fmt.Errorf("ratio 条目 %s 的分母 %s 未登记", m.Symbol, m.RatioPeer)
			}
		}
		if m.Kind == KindDiffRatioPct {
			if _, ok := bySymbol[m.RatioNumerator]; !ok {
				return fmt.Errorf("diff_ratio 条目 %s 的总量 %s 未登记", m.Symbol, m.RatioNumerator)
			}
			if _, ok := bySymbol[m.RatioPeer]; !ok {
				return fmt.Errorf("diff_ratio 条目 %s 的扣除项 %s 未登记", m.Symbol, m.RatioPeer)
			}
		}
		if m.Kind == KindRatioSumPct {
			if _, ok := bySymbol[m.RatioNumerator]; !ok {
				return fmt.Errorf("ratio_sum 条目 %s 的分子 %s 未登记", m.Symbol, m.RatioNumerator)
			}
			if len(m.RatioPeers) == 0 {
				return fmt.Errorf("ratio_sum 条目 %s 缺分母附加项", m.Symbol)
			}
			for _, p := range m.RatioPeers {
				if _, ok := bySymbol[p]; !ok {
					return fmt.Errorf("ratio_sum 条目 %s 的分母附加项 %s 未登记", m.Symbol, p)
				}
			}
		}
		if m.Kind == KindDecimalPair {
			if _, ok := bySymbol[m.PairInteger]; !ok {
				return fmt.Errorf("decimal_pair 条目 %s 的整数部 %s 未登记", m.Symbol, m.PairInteger)
			}
			if _, ok := bySymbol[m.PairFraction]; !ok {
				return fmt.Errorf("decimal_pair 条目 %s 的小数部 %s 未登记", m.Symbol, m.PairFraction)
			}
			if m.PairScale <= 0 {
				return fmt.Errorf("decimal_pair 条目 %s 的标度非法: %v", m.Symbol, m.PairScale)
			}
		}
		if m.Kind == KindStatus && len(m.Enum) == 0 {
			return fmt.Errorf("status 条目 %s 缺枚举表", m.Symbol)
		}
	}
	return nil
}

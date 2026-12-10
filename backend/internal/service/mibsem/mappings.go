// mappings.go —— 五品牌逐族映射表（件四核心交付物）。
//
// 纪律（红线）：
//   1. unified 条目必有真对象 OID + 公开出处（Source/SourceURL），OID 恒为对象 OID（不带实例后缀）；
//   2. 未核实/多候选未定/需实机 walk 的格子一律 pending，禁臆造 OID；
//   3. no_object 仅用于公开 MIB 全文核验确无真对象的情形（注明出处）；
//   4. 状态族 EnumMap 只登记已核枚举值；未核枚举归一为 unknown（禁涂绿）。
//
// 出处索引（2026-11-28 核验）：
//   [OBS-HW]  https://mibs.observium.org/mib/HUAWEI-ENTITY-EXTENT-MIB/   （华为全 MIB 文本）
//   [OIDREF-HW-OPT] https://oidref.com/1.3.6.1.4.1.2011.5.25.31.1.1.3.1.8 （hwEntityOpticalRxPower 单位原文）
//   [OBS-H3C] https://mibs.observium.org/mib/HH3C-ENTITY-EXT-MIB/        （华三全 MIB 文本，90 对象）
//   [H3C-DOC] https://www.h3c.com/cn/d_202609/2914143_30005_0.htm        （HH3C-TRANSCEIVER-INFO-MIB 官方文档）
//   [OIDREF-CPM] https://oidref.com/1.3.6.1.4.1.9.9.109.1.1.1.1          （CISCO-PROCESS-MIB 列号）
//   [OIDREF-ENV] https://oidref.com/1.3.6.1.4.1.9.9.13.1.3.1             （CISCO-ENVMON-MIB 温度表列号）
//   [OBS-CISCOTC] https://mibs.observium.org/mib/CISCO-ENVMON-MIB/       （CiscoEnvMonState 枚举全文）
//   [OIDREF-SENS] https://oidref.com/1.3.6.1.4.1.9.9.91.1.1.1.1          （CISCO-ENTITY-SENSOR-MIB 列号）
//   [RJ-COMM] https://community.ruijie.com/archiver/?tid-151.html        （锐捷官方社区：CPU/内存/温度候选 OID）
//   [NV-KB] https://docs.nvidia.com/networking-ethernet-software/knowledge-base/Configuration-and-Usage/Monitoring/Expose-CPU-and-Memory-Information-via-SNMP
//   [NV-SENS] https://enterprise-support.nvidia.com/s/article/getting-started-with-snmp-mibs-for-mellanox-switches
//   [MLNX-TMP] https://ipnetwork-monitor.com/mibs/MELLANOX-MIB-2/tempSensor.shtml （tempSensor 单位原文 °C）
//   [RFC2863] IF-MIB RFC 2863（仓库 configgen 登记表同源）
//   [RFC1213] RFC1213-MIB ifEntry 32 位流量列（仓内 seed/mibs/RFC1213-MIB.txt:404-411/465-472 逐列实算；
//             SPEC 6.2.5:506/6.3.6:596 降级口径——仅设备无 ifXTable 时按降级三选一出现，标注可信度低）
//   [RFC4268] ENTITY-STATE-MIB RFC 4268（仓内 seed/mibs/ENTITY-STATE-MIB.txt:137-233 逐列实算：
//             entStateOper/Alarm/Standby=1.3.6.1.2.1.131.1.1.1.{3,5,6}，INDEX=entPhysicalIndex；
//             TC 枚举原文见 seed/mibs/ENTITY-STATE-TC-MIB.txt）
//   [RFC3433] ENTITY-SENSOR-MIB RFC 3433（entPhySensor*；EntitySensorDataType 止于 truthvalue(12)——
//             无 dBm(14)/specialEnum(13)（·B1 三方核对），dBm(14) 属 Cisco 实现扩展、
//             实机核验后才作硬过滤，见 cisco optical_rx 条目注记）
//   [OIDREF-HW-FAN] https://oidref.com/1.3.6.1.4.1.2011.5.25.31.1.1.10.1.7 （hwEntityFanState 枚举
//             SYNTAX 原文 INTEGER{normal(1),abnormal(2)}； 补核）
//   [OIDREF-HW-PWR] https://oidref.com/1.3.6.1.4.1.2011.5.25.31.1.1.18.1.6 （hwEntityPwrState 枚举
//             SYNTAX 原文 INTEGER{supply(1),notSupply(2),sleep(3),unknown(4)}； 补核）
package mibsem

// Mapping 品牌×族映射条目（覆盖矩阵一格）。
type Mapping struct {
	Brand     string        // 品牌键
	Family    string        // 族键
	Coverage  Coverage      // 三态
	OID       string        // 对象 OID（不带实例后缀；pending/no_object 留空）
	Object    string        // MIB 对象名
	RawUnit   string        // 原始单位（量纲注记）
	Conv      Conv          // 原始读数→归一读数
	Source    string        // 出处名（如 "Observium HUAWEI-ENTITY-EXTENT-MIB"）
	SourceURL string        // 出处链接（可核）
	Remark    string        // 注记：索引语义/平台差异/待实查原因/真缺口说明
	EnumMap   map[int]Level // 状态族：已核枚举值→归一档位（nil=枚举未核）
}

// 标准路对象 OID（RFC 2863 IF-MIB / RFC 1213 MIB-II / RFC 3433 ENTITY-SENSOR-MIB /
// RFC 4268 ENTITY-STATE-MIB——五品牌共用的公开真对象，列号均按仓内 seed 文本实算）。
const (
	oidIfHCInOctets   = "1.3.6.1.2.1.31.1.1.1.6"   // ifHCInOctets（64 位入流量）
	oidIfHCOutOctets  = "1.3.6.1.2.1.31.1.1.1.10"  // ifHCOutOctets（64 位出流量）
	oidIfInErrors     = "1.3.6.1.2.1.2.2.1.14"     // ifInErrors
	oidIfInDiscards   = "1.3.6.1.2.1.2.2.1.13"     // ifInDiscards
	oidIfOutDiscards  = "1.3.6.1.2.1.2.2.1.19"     // ifOutDiscards
	oidIfOutErrors    = "1.3.6.1.2.1.2.2.1.20"     // ifOutErrors
	oidIfInOctets32   = "1.3.6.1.2.1.2.2.1.10"     // ifInOctets（32 位降级口径，SPEC 6.3.6）[·C5]
	oidIfOutOctets32  = "1.3.6.1.2.1.2.2.1.16"     // ifOutOctets（32 位降级口径，SPEC 6.3.6）[·C5]
	// entPhySensorOperStatus（RFC 3433 传感器状态）：99 链 seed 实算＝entitySensorMIB={mib-2 99}（:57）
	// →entitySensorObjects 1（:59-60）→entPhySensorTable 1（:269）→entPhySensorEntry 1（:287）
	// →entPhySensorOperStatus={entPhySensorEntry 5}（:360）＝99.1.1.1.5。
	// [ 修] 原登记 1.3.6.1.2.1.99.1.1.1.1.5 多一段弧＝死 OID（ 终验 §3.3 W1/W2 定案），
	// 实算校验见 mibsem_test.go TestOIDColumnRecompute。
	oidEntPhySensorOp = "1.3.6.1.2.1.99.1.1.1.5" // entPhySensorOperStatus（RFC 3433 传感器状态）[ 修：删多余弧]
	oidEntStateOper   = "1.3.6.1.2.1.131.1.1.1.3"  // entStateOper（RFC 4268 实体操作状态）[·C4]
	oidEntStateAlarm  = "1.3.6.1.2.1.131.1.1.1.5"  // entStateAlarm（RFC 4268，BITS 型）[·C4]
	oidEntStateStdby  = "1.3.6.1.2.1.131.1.1.1.6"  // entStateStandby（RFC 4268）[·C4]
)

// standardIfMappings 接口流量/错包丢包：五品牌统一走 IF-MIB（RFC 2863 公开真对象，
// 与 configgen if_mib 模块登记同源；64 位 HC 列为唯一合法流量口径）。
func standardIfMappings(brand string) []Mapping {
	return []Mapping{
		{Brand: brand, Family: "if_traffic", Coverage: CovUnified,
			OID: oidIfHCInOctets, Object: "ifHCInOctets", RawUnit: "octets(counter64)",
			Conv: Conv{Type: ConvRateBps, Scale: 8},
			Source: "RFC 2863 IF-MIB", SourceURL: "https://datatracker.ietf.org/doc/html/rfc2863",
			Remark: "入流量：64 位 HC 列唯一合法口径，禁静默 32 位冒充；差分出速率后 ×8 得 bps（configgen if_mib 同源）"},
		{Brand: brand, Family: "if_traffic", Coverage: CovUnified,
			OID: oidIfHCOutOctets, Object: "ifHCOutOctets", RawUnit: "octets(counter64)",
			Conv: Conv{Type: ConvRateBps, Scale: 8},
			Source: "RFC 2863 IF-MIB", SourceURL: "https://datatracker.ietf.org/doc/html/rfc2863",
			Remark: "出流量：同 ifHCInOctets 口径"},
		{Brand: brand, Family: "if_errors", Coverage: CovUnified,
			OID: oidIfInErrors, Object: "ifInErrors", RawUnit: "packets(counter32)",
			Conv: Conv{Type: ConvRatePkt},
			Source: "RFC 2863 IF-MIB", SourceURL: "https://datatracker.ietf.org/doc/html/rfc2863",
			Remark: "入错包：counter 差分出速率上图；清零兜底同规（configgen 登记表同源）"},
		{Brand: brand, Family: "if_errors", Coverage: CovUnified,
			OID: oidIfOutErrors, Object: "ifOutErrors", RawUnit: "packets(counter32)",
			Conv: Conv{Type: ConvRatePkt},
			Source: "RFC 2863 IF-MIB", SourceURL: "https://datatracker.ietf.org/doc/html/rfc2863",
			Remark: "出错包：同 ifInErrors 口径"},
		{Brand: brand, Family: "if_errors", Coverage: CovUnified,
			OID: oidIfInDiscards, Object: "ifInDiscards", RawUnit: "packets(counter32)",
			Conv: Conv{Type: ConvRatePkt},
			Source: "RFC 2863 IF-MIB", SourceURL: "https://datatracker.ietf.org/doc/html/rfc2863",
			Remark: "入丢弃：counter 差分出速率上图"},
		{Brand: brand, Family: "if_errors", Coverage: CovUnified,
			OID: oidIfOutDiscards, Object: "ifOutDiscards", RawUnit: "packets(counter32)",
			Conv: Conv{Type: ConvRatePkt},
			Source: "RFC 2863 IF-MIB", SourceURL: "https://datatracker.ietf.org/doc/html/rfc2863",
			Remark: "出丢弃：counter 差分出速率上图"},
		// —— 32 位降级口径（ 补 ·C5；SPEC 6.2.5:506/6.3.6:596 定版：仅设备无 ifXTable 时
		// 按降级三选一出现（降频采/标注数据不可信/弃采），必须标注可信度低，禁静默 32 位冒充；
		// seed/mibs/RFC1213-MIB.txt:404-411/465-472 逐列实算 ifEntry 10/16。
		// 追加在尾部：64 位 HC 列仍是首条唯一合法主口径，Normalize/mappingOf 行为不变）——
		{Brand: brand, Family: "if_traffic", Coverage: CovUnified,
			OID: oidIfInOctets32, Object: "ifInOctets", RawUnit: "octets(counter32)",
			Conv: Conv{Type: ConvRateBps, Scale: 8},
			Source: "RFC 1213 MIB-II（仓内 seed/mibs/RFC1213-MIB.txt 逐列实算）", SourceURL: "https://datatracker.ietf.org/doc/html/rfc1213",
			Remark: "入流量 32 位降级口径：仅在设备无 ifXTable（ifHCInOctets 无实例）时按 SPEC 6.3.6 降级三选一使用，" +
				"数据必须标注可信度低；10G 满速约 3.4 秒回绕（SPEC 6.3.6 原文），禁静默替代 64 位主口径 [·C5]"},
		{Brand: brand, Family: "if_traffic", Coverage: CovUnified,
			OID: oidIfOutOctets32, Object: "ifOutOctets", RawUnit: "octets(counter32)",
			Conv: Conv{Type: ConvRateBps, Scale: 8},
			Source: "RFC 1213 MIB-II（仓内 seed/mibs/RFC1213-MIB.txt 逐列实算）", SourceURL: "https://datatracker.ietf.org/doc/html/rfc1213",
			Remark: "出流量 32 位降级口径：同 ifInOctets 降级约束（SPEC 6.3.6：降级三选一＋可信度低标注，禁静默冒充）[·C5]"},
	}
}

// huaweiMappings 华为（VRP，enterprise 2011）。核心表：HUAWEI-ENTITY-EXTENT-MIB hwEntityStateTable
// （1.3.6.1.4.1.2011.5.25.31.1.1.1，索引=entPhysicalIndex；Observium 全 MIB 文本逐列核验）。
func huaweiMappings() []Mapping {
	const hwState = "1.3.6.1.4.1.2011.5.25.31.1.1.1.1" // hwEntityStateEntry
	const obsHW = "Observium HUAWEI-ENTITY-EXTENT-MIB（全 MIB 文本）"
	const obsHWURL = "https://mibs.observium.org/mib/HUAWEI-ENTITY-EXTENT-MIB/"
	return append([]Mapping{
		{Brand: "huawei", Family: "cpu_util", Coverage: CovUnified,
			OID: hwState + ".5", Object: "hwEntityCpuUsage", RawUnit: "percent(0-100)",
			Conv: Conv{Type: ConvIdentity},
			Source: obsHW, SourceURL: obsHWURL,
			Remark: "整机 CPU 利用率百分比（对象自带阈值 hwEntityCpuUsageThreshold=.6）；实例=OID+实体索引"},
		{Brand: "huawei", Family: "mem_util", Coverage: CovUnified,
			OID: hwState + ".7", Object: "hwEntityMemUsage", RawUnit: "percent(0-100)",
			Conv: Conv{Type: ConvIdentity},
			Source: obsHW, SourceURL: obsHWURL,
			Remark: "内存利用率百分比（对象自带阈值 hwEntityMemUsageThreshold=.8、总量 hwEntityMemSize=.9）"},
		{Brand: "huawei", Family: "temperature", Coverage: CovUnified,
			OID: hwState + ".11", Object: "hwEntityTemperature", RawUnit: "celsius",
			Conv: Conv{Type: ConvIdentity},
			Source: obsHW, SourceURL: obsHWURL,
			Remark: "实体温度（对象自带阈值 hwEntityTemperatureThreshold=.12）"},
		{Brand: "huawei", Family: "fan_status", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.2011.5.25.31.1.1.10.1.7", Object: "hwEntityFanState", RawUnit: "enum",
			Conv:    Conv{Type: ConvIdentity},
			EnumMap: map[int]Level{1: LevelNormal, 2: LevelFault},
			Source: obsHW, SourceURL: obsHWURL,
			Remark: "风扇状态（hwFanStatusTable=.10；Present=.6、转速 hwEntityFanSpeed=.5、汇总 hwEntityTotalFanNum=.38/hwEntityNomalFanNum=.39）；" +
				"枚举已核（ 补核，对回  注记缺口）：SYNTAX INTEGER{normal(1),abnormal(2)} [OIDREF-HW-FAN] MIB 原文——" +
				"normal→normal、abnormal→fault（二元枚举无 warn 中间档，不臆造）；" +
				"枚举值实机 walk 终验仍保留；未收录枚举值照旧归 unknown（禁涂绿）"},
		{Brand: "huawei", Family: "power_status", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.2011.5.25.31.1.1.18.1.6", Object: "hwEntityPwrState", RawUnit: "enum",
			Conv:    Conv{Type: ConvIdentity},
			EnumMap: map[int]Level{1: LevelNormal, 2: LevelFault, 3: LevelWarn, 4: LevelUnknown},
			Source: obsHW, SourceURL: obsHWURL,
			Remark: "电源状态（hwPwrStatusTable=.18；Present=.5、电压 .8/电流 .7、汇总 hwEntityTotalPwrNum=.40/hwEntityNomalPwrNum=.41）；" +
				"枚举已核（ 补核，对回  注记缺口）：SYNTAX INTEGER{supply(1),notSupply(2),sleep(3),unknown(4)} [OIDREF-HW-PWR] MIB 原文——" +
				"supply→normal、notSupply→fault（出处注记：值为 2 时须查电源告警）、sleep→warn（休眠档偏离正常供电的映射判断，报告留痕）、unknown→unknown；" +
				"枚举值实机 walk 终验仍保留；未收录枚举值照旧归 unknown（禁涂绿）"},
		{Brand: "huawei", Family: "optical_rx", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.8", Object: "hwEntityOpticalRxPower", RawUnit: "dBm×100（0.01dBm）",
			Conv: Conv{Type: ConvScale, Scale: 0.01},
			Source: "oidref HUAWEI-ENTITY-EXTENT-MIB hwEntityOpticalRxPower（单位原文：value is expanded 100 times）",
			SourceURL: "https://oidref.com/1.3.6.1.4.1.2011.5.25.31.1.1.3.1.8",
			Remark: "收光功率：原始值×0.01 得 dBm（hwOpticalModuleInfoTable=.3）；" +
				"对象自带 RX 告警阈值 hwEntityOpticalRxLowWarnThreshold=.20；" +
				"平台差异：部分老款交换（S3700/S5700/S9300 等）实回 µW——实机核验按平台分流后再换算"},
	}, standardIfMappings("huawei")...)
}

// h3cMappings 华三（Comware，enterprise 25506）。核心表：HH3C-ENTITY-EXT-MIB hh3cEntityExtStateTable
// （1.3.6.1.4.1.25506.2.6.1.1.1，索引=entPhysicalIndex；Observium 全 MIB 文本 90 对象核验——
// 该 MIB 无风扇/电源状态专表，私有路真缺，标准路待实机核验）。
func h3cMappings() []Mapping {
	const h3State = "1.3.6.1.4.1.25506.2.6.1.1.1.1" // hh3cEntityExtStateEntry
	const obsH3C = "Observium HH3C-ENTITY-EXT-MIB（全 MIB 文本）"
	const obsH3CURL = "https://mibs.observium.org/mib/HH3C-ENTITY-EXT-MIB/"
	return append([]Mapping{
		{Brand: "h3c", Family: "cpu_util", Coverage: CovUnified,
			OID: h3State + ".6", Object: "hh3cEntityExtCpuUsage", RawUnit: "percent(0-100)",
			Conv: Conv{Type: ConvIdentity},
			Source: obsH3C, SourceURL: obsH3CURL,
			Remark: "实体 CPU 利用率（阈值 hh3cEntityExtCpuUsageThreshold=.7；1/5 分钟均值 .33/.34）"},
		{Brand: "h3c", Family: "mem_util", Coverage: CovUnified,
			OID: h3State + ".8", Object: "hh3cEntityExtMemUsage", RawUnit: "percent(0-100)",
			Conv: Conv{Type: ConvIdentity},
			Source: obsH3C, SourceURL: obsH3CURL,
			Remark: "实体内存利用率（阈值 .9、总量 hh3cEntityExtMemSize=.10 bytes）"},
		{Brand: "h3c", Family: "temperature", Coverage: CovUnified,
			OID: h3State + ".12", Object: "hh3cEntityExtTemperature", RawUnit: "celsius",
			Conv: Conv{Type: ConvIdentity},
			Source: obsH3C, SourceURL: obsH3CURL,
			Remark: "实体温度（对象自带阈值 hh3cEntityExtTemperatureThreshold=.13）"},
		{Brand: "h3c", Family: "fan_status", Coverage: CovPending,
			OID: "", Object: "", RawUnit: "",
			Source: obsH3C, SourceURL: obsH3CURL,
			Remark: "真缺（私有路）：HH3C-ENTITY-EXT-MIB 全文核验（90 对象清单）无风扇专表；" +
				"Comware 通常走 ENTITY-SENSOR-MIB entPhySensor（RFC 3433）rpm 类传感器——实机 walk 核验后定；" +
				"若标准路亦未实现则为品牌级真缺口"},
		{Brand: "h3c", Family: "power_status", Coverage: CovPending,
			OID: "", Object: "", RawUnit: "",
			Source: obsH3C, SourceURL: obsH3CURL,
			Remark: "真缺（私有路）：HH3C-ENTITY-EXT-MIB 无电源状态专表（hh3cEntityExtPowerTable 仅" +
				"hh3cEntityExtNominalPower/CurrentPower 功率数值，非状态）；标准路 RFC 3433 待实机核验；" +
				"RFC 4268 entState* 标准降级/对照对象已登记（StandardFallbacks， 补 [·C4]）——" +
				"品牌实现未核，格态维持 pending 不涂绿 [·G7]"},
		{Brand: "h3c", Family: "optical_rx", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.25506.2.70.1.1.1.12", Object: "hh3cTransceiverCurRXPower", RawUnit: "dBm×100（百分之一 dBm）",
			Conv: Conv{Type: ConvScale, Scale: 0.01},
			Source: "H3C 官方 MIB 文档 09-HH3C-TRANSCEIVER-INFO-MIB",
			SourceURL: "https://www.h3c.com/cn/d_202609/2914143_30005_0.htm",
			Remark: "收光功率：原始值×0.01 得 dBm（hh3cTransceiverInfoTable=.1，索引=ifIndex，实例=OID+ifIndex）；" +
				"发光功率 hh3cTransceiverCurTXPower 同表未核列号，暂不收录"},
	}, standardIfMappings("h3c")...)
}

// ciscoMappings 思科（IOS/IOS-XE/NX-OS，enterprise 9）。
// CPU：CISCO-PROCESS-MIB；内存：CISCO-MEMORY-POOL-MIB（比值法）；温度/风扇/电源：CISCO-ENVMON-MIB；
// 光功率：CISCO-ENTITY-SENSOR-MIB（类型/量纲双列）。
func ciscoMappings() []Mapping {
	const obsEnv = "Observium CISCO-ENVMON-MIB（CiscoEnvMonState 枚举全文）"
	const obsEnvURL = "https://mibs.observium.org/mib/CISCO-ENVMON-MIB/"
	// CiscoEnvMonState：normal(1) warning(2) critical(3) shutdown(4) notPresent(5) notFunctioning(6)
	ciscoEnvState := map[int]Level{
		1: LevelNormal, 2: LevelWarn, 3: LevelFault, 4: LevelFault, 5: LevelAbsent, 6: LevelFault,
	}
	return append([]Mapping{
		{Brand: "cisco", Family: "cpu_util", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.9.9.109.1.1.1.1.7", Object: "cpmCPUTotal1minRev", RawUnit: "percent(0-100)",
			Conv: Conv{Type: ConvIdentity},
			Source: "oidref CISCO-PROCESS-MIB cpmCPUTotalEntry（列号）+ Cisco 官方文档 Collect CPU Utilization with SNMP",
			SourceURL: "https://oidref.com/1.3.6.1.4.1.9.9.109.1.1.1.1",
			Remark: "1 分钟 CPU%（5 分钟口径 cpmCPUTotal5minRev=.8；实例=OID+cpmCPUTotalIndex）"},
		{Brand: "cisco", Family: "mem_util", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.9.9.48.1.1.1.5", Object: "ciscoMemoryPoolUsed(+Free=.6)", RawUnit: "bytes(Gauge32)",
			Conv: Conv{Type: ConvRatio},
			Source: "Observium CISCO-MEMORY-POOL-MIB（ciscoMemoryPoolUsed=.5 / ciscoMemoryPoolFree=.6）",
			SourceURL: "https://mibs.observium.org/mib/CISCO-MEMORY-POOL-MIB",
			Remark: "利用率=used/(used+free)×100（比值法，NormalizeMemory 计算）；" +
				"64 位替代路 CISCO-PROCESS-MIB cpmCPUMemoryHCUsed=.17/cpmCPUMemoryHCFree=.19（列号已核）"},
		{Brand: "cisco", Family: "temperature", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.9.9.13.1.3.1.3", Object: "ciscoEnvMonTemperatureStatusValue", RawUnit: "celsius",
			Conv: Conv{Type: ConvIdentity},
			Source: "oidref CISCO-ENVMON-MIB ciscoEnvMonTemperatureStatusEntry（列号）",
			SourceURL: "https://oidref.com/1.3.6.1.4.1.9.9.13.1.3.1",
			Remark: "测温点温度（State=.6 同表；负温支持列 ciscoEnvMonTemperatureStatusValueRev1=.7）"},
		{Brand: "cisco", Family: "fan_status", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.9.9.13.1.4.1.3", Object: "ciscoEnvMonFanState", RawUnit: "enum(CiscoEnvMonState)",
			Conv: Conv{Type: ConvIdentity}, EnumMap: ciscoEnvState,
			Source: obsEnv, SourceURL: obsEnvURL,
			Remark: "风扇状态；枚举全文已核：normal(1)/warning(2)/critical(3)/shutdown(4)/notPresent(5)/notFunctioning(6)"},
		{Brand: "cisco", Family: "power_status", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.9.9.13.1.5.1.3", Object: "ciscoEnvMonSupplyState", RawUnit: "enum(CiscoEnvMonState)",
			Conv: Conv{Type: ConvIdentity}, EnumMap: ciscoEnvState,
			Source: obsEnv, SourceURL: obsEnvURL,
			Remark: "电源状态；同 CiscoEnvMonState 枚举（表 1.3.6.1.4.1.9.9.13.1.5）"},
		{Brand: "cisco", Family: "optical_rx", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.9.9.91.1.1.1.1.4", Object: "entSensorValue", RawUnit: "按 entSensorType/entSensorScale 换算",
			Conv: Conv{Type: ConvIdentity},
			Source: "oidref CISCO-ENTITY-SENSOR-MIB entSensorValueEntry（列号）",
			SourceURL: "https://oidref.com/1.3.6.1.4.1.9.9.91.1.1.1.1",
			Remark: "收光功率取法：过滤 entSensorType(.1)=dBm 的光口传感器再取 entSensorValue(.4)；" +
				"实际值=entSensorValue×量纲系数 entSensorScale(.2)（units(9)=直读）；" +
				"dBm 类型值=14 属 Cisco 实现扩展——RFC 3433 原版 EntitySensorDataType 止于 truthvalue(12)" +
				"（已按仓内 seed/mibs/ENTITY-SENSOR-MIB.txt 原文核对，无 dBm/specialEnum），" +
				"14 号值实机 walk entSensorType 核验后才作硬过滤；阈值走 entSensorThresholdTable（列号待核）"},
	}, standardIfMappings("cisco")...)
}

// ruijieMappings 锐捷（RGOS，enterprise 4881——官方社区帖与监控生态一致；miblib 受控字典暂无 ruijie 键，扩展归后续包件）。
// 官方社区帖（[RJ-COMM]）仅明确 CPU/内存/温度三 OID；风扇/电源/光功率官方帖无 OID——登记待实查。
// （2026-11-29）：两条 RGOS 私有登记（cpu_util/mem_util）已按 LibreNMS mibs/ruijie
// 原文（RUIJIE-PROCESS-MIB／RUIJIE-MEMORY-MIB）逐弧复核：弧均在册、一致保留，出处标注改实。
func ruijieMappings() []Mapping {
	const rjSrc = "Ruijie 官方社区帖（SNC 告警 OID 核对）"
	const rjURL = "https://community.ruijie.com/archiver/?tid-151.html"
	return append([]Mapping{
		{Brand: "ruijie", Family: "cpu_util", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.4881.1.1.10.2.36.1.1", Object: "（RGOS 私有：CPU 占用）", RawUnit: "percent（按帖内 SNC 口径推断）",
			Conv: Conv{Type: ConvIdentity},
			Source: "RUIJIE-PROCESS-MIB（LibreNMS mibs/ruijie 原文 [ 复核]）ruijieMgmt 36→ruijieProcessMIB 1→ruijieCPUMIBObjects 1→ruijieCpuGeneralMibsGroup",
			SourceURL: "https://raw.githubusercontent.com/librenms/librenms/master/mibs/ruijie/RUIJIE-PROCESS-MIB",
			Remark: "CPU 占用（官方帖 [RJ-COMM] 2026-11-26 登记； 按 RUIJIE-PROCESS-MIB 原文复核：弧=ruijieCpuGeneralMibsGroup 组节点、原文在册一致保留）；单对象读数，单位 % 待实机 walk 复核后再定值"},
		{Brand: "ruijie", Family: "mem_util", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1", Object: "（RGOS 私有：内存占用）", RawUnit: "未知（byte 或 percent）",
			Conv: Conv{Type: ConvIdentity},
			Source: "RUIJIE-MEMORY-MIB（LibreNMS mibs/ruijie 原文 [ 复核]）ruijieMgmt 35→ruijieMemoryMIB 1→ruijieMemoryPoolMIBObjects 1→ruijieMemoryPoolUtilizationTable 1→ruijieMemoryPoolUtilizationEntry",
			SourceURL: "https://raw.githubusercontent.com/librenms/librenms/master/mibs/ruijie/RUIJIE-MEMORY-MIB",
			Remark: "内存占用（官方帖 [RJ-COMM] 2026-11-26 登记； 按 RUIJIE-MEMORY-MIB 原文复核：弧=ruijieMemoryPoolUtilizationEntry 行根、原文在册一致保留）；单值语义=占用，总量/单位未核——归一读数单位实机复核后定（先按原始值透传）"},
		{Brand: "ruijie", Family: "temperature", Coverage: CovPending,
			OID: "", Object: "", RawUnit: "",
			Source: rjSrc, SourceURL: rjURL,
			Remark: "待实查：官方帖列三个温度候选 OID（…2.1.1.16.0 / …2.1.1.44.1.5 / …2.1.1.23.1.3）" +
				"无权威对应关系，实机 walk 核对语义后再归一；不预设哪一个为真"},
		{Brand: "ruijie", Family: "fan_status", Coverage: CovPending,
			OID: "", Object: "", RawUnit: "",
			Source: rjSrc, SourceURL: rjURL,
			Remark: "待实查：官方帖无风扇 OID；锐捷设备普遍实现 ENTITY-MIB/ENTITY-SENSOR 标准路——实机 walk 后定，未核前不涂绿"},
		{Brand: "ruijie", Family: "power_status", Coverage: CovPending,
			OID: "", Object: "", RawUnit: "",
			Source: rjSrc, SourceURL: rjURL,
			Remark: "待实查：官方帖无电源 OID；同 fan_status 走标准路实机核验；" +
				"RFC 4268 entState* 标准对照已登记（StandardFallbacks [·C4]），品牌实现未核维持 pending"},
		{Brand: "ruijie", Family: "optical_rx", Coverage: CovPending,
			OID: "", Object: "", RawUnit: "",
			Source: rjSrc, SourceURL: rjURL,
			Remark: "待实查：官方帖无光功率 OID；ENTITY-SENSOR-MIB dBm 传感器路待实机核验"},
	}, standardIfMappings("ruijie")...)
}

// nvidiaMappings NVIDIA Networking（Onyx=Mellanox enterprise 33049；Cumulus Linux=Net-SNMP agent 走 UCD-SNMP-MIB 2021）。
func nvidiaMappings() []Mapping {
	const nvKB = "NVIDIA Cumulus KB：Expose CPU and Memory Information via SNMP"
	const nvKBURL = "https://docs.nvidia.com/networking-ethernet-software/knowledge-base/Configuration-and-Usage/Monitoring/Expose-CPU-and-Memory-Information-via-SNMP"
	const nvSens = "NVIDIA 官方指南 Getting Started with SNMP MIBs for Mellanox Switches"
	const nvSensURL = "https://enterprise-support.nvidia.com/s/article/getting-started-with-snmp-mibs-for-mellanox-switches"
	const rfc3433 = "RFC 3433 ENTITY-SENSOR-MIB"
	const rfc3433URL = "https://datatracker.ietf.org/doc/html/rfc3433"
	// RFC 3433 EntitySensorStatus（entPhySensorOperStatus 列的 TC）：ok(1) unavailable(2) nonoperational(3)
	// ——枚举取值与列号已按仓内 seed/mibs/ENTITY-SENSOR-MIB.txt 原文核对
	// （注意：RFC 3433 原版 EntitySensorDataType 止于 truthvalue(12)，无 dBm(14)/specialEnum(13)）。
	sensorOpState := map[int]Level{1: LevelNormal, 2: LevelWarn, 3: LevelFault}
	return append([]Mapping{
		{Brand: "nvidia", Family: "cpu_util", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.2021.11.11", Object: "ssCpuIdle", RawUnit: "percent(0-100)",
			Conv: Conv{Type: ConvIdle},
			Source: nvKB + "；UCD-SNMP-MIB", SourceURL: nvKBURL,
			Remark: "Cumulus Linux 路：利用率=100−idle（ssCpuUser=.9/ssCpuSystem=.10 可替代）；" +
				"Onyx 私有 snmCpu 对象列号未核——待实查后再补第二路"},
		{Brand: "nvidia", Family: "mem_util", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.2021.4.5", Object: "memTotalReal(+memAvailReal=.6)", RawUnit: "KBytes",
			Conv: Conv{Type: ConvRatio},
			Source: nvKB + "；UCD-SNMP-MIB", SourceURL: nvKBURL,
			Remark: "Cumulus Linux 路：利用率=（Total−Avail）/Total×100，NormalizeMemory 计算；实例=对象 OID+.0"},
		{Brand: "nvidia", Family: "temperature", Coverage: CovUnified,
			OID: "1.3.6.1.4.1.33049.2.1.1.6.1.1.4", Object: "tempSensor", RawUnit: "celsius（MIB 原文 Temperature value in Celsius）",
			Conv: Conv{Type: ConvIdentity},
			Source: "MELLANOX-MIB-2（ipnetwork-monitor MIB 文本，单位原文 °C）",
			SourceURL: "https://ipnetwork-monitor.com/mibs/MELLANOX-MIB-2/tempSensor.shtml",
			Remark: "Onyx 温度传感器（tempTable=.6.1）；现代平台亦可走 ENTITY-SENSORS-MIB 标准路（NVIDIA 官方指南口径）"},
		{Brand: "nvidia", Family: "fan_status", Coverage: CovUnified,
			OID: oidEntPhySensorOp, Object: "entPhySensorOperStatus", RawUnit: "enum(EntitySensorStatus)",
			Conv: Conv{Type: ConvIdentity}, EnumMap: sensorOpState,
			Source: nvSens + "；" + rfc3433, SourceURL: nvSensURL,
			Remark: "标准路（RFC 3433）：rpm 类传感器（entPhySensorType=10）取 entPhySensorOperStatus；" +
				"枚举 ok(1)/unavailable(2)/nonoperational(3) 已核；" +
				"传感器级状态≠风扇专有状态枚举——MELLANOX-ENTITY-SENSOR-MIB 私有扩展列号待实查后细分"},
		{Brand: "nvidia", Family: "power_status", Coverage: CovUnified,
			OID: oidEntPhySensorOp, Object: "entPhySensorOperStatus", RawUnit: "enum(EntitySensorStatus)",
			Conv: Conv{Type: ConvIdentity}, EnumMap: sensorOpState,
			Source: nvSens + "；" + rfc3433, SourceURL: nvSensURL,
			Remark: "标准路（RFC 3433）：PSU 类传感器（entPhySensorType=truthvalue/watts）取传感器状态；同 fan_status 细分注记"},
		{Brand: "nvidia", Family: "optical_rx", Coverage: CovPending,
			OID: "", Object: "", RawUnit: "",
			Source: nvSens, SourceURL: nvSensURL,
			Remark: "待实查：Onyx snmXcvr/ENTITY-SENSOR dBm 传感器路实机 walk 后定；未核前不收录不涂绿；" +
				" 复核：Onyx 私有 MIB（snmXcvr 等）仅 NVIDIA 官方 portal 登录可得，公开权威文本不可得——维持待实查不硬补"},
	}, standardIfMappings("nvidia")...)
}

// mappingsAll 全量映射表（5 品牌 × 8 族 = 40 格；if_traffic/if_errors 为族内多指标格——
// 标准路每品牌各 4 条，另含各品牌私有/标准路条目，pending 格无条目 OID）。
func mappingsAll() []Mapping {
	out := []Mapping{}
	out = append(out, huaweiMappings()...)
	out = append(out, h3cMappings()...)
	out = append(out, ciscoMappings()...)
	out = append(out, ruijieMappings()...)
	out = append(out, nvidiaMappings()...)
	return out
}

// StandardFallback 标准路降级/对照对象登记（ 补 ·C4：entState 族此前零登记）。
// RFC 文本在仓内 seed 逐列实算核对；逐品牌实现未核（·G7：标准对象在≠品牌真机实现），
// 故不进 40 格覆盖矩阵、不翻任何格色——仅供采集配置降级取数与实机 walk 对照。
type StandardFallback struct {
	Family    string // 适用族（families 键）
	OID       string // 对象 OID（不带实例后缀）
	Object    string // MIB 对象名
	RawUnit   string // 原始单位/类型
	EnumNote  string // TC 枚举原文注记（seed 核）；空=非枚举
	IndexNote string // 索引语义
	Note      string // 用途/降级条件＋审计条目号
	SourceURL string // 出处（RFC datatracker；seed 文本见头注 [RFC4268]）
}

// standardFallbacks 电源/实体状态标准路（RFC 4268）：entityStateMIB={mib-2 131}、
// entStateTable=131.1.1、entStateEntry=131.1.1.1、INDEX=entPhysicalIndex
// （seed/mibs/ENTITY-STATE-MIB.txt:50/56/68/70/76 逐级实算；列号 .3/.5/.6 见 :172/:220/:233）。
var standardFallbacks = []StandardFallback{
	{Family: "power_status", OID: oidEntStateOper, Object: "entStateOper", RawUnit: "enum(EntityOperState)",
		EnumNote:  "unknown(1)/disabled(2)/enabled(3)/testing(4)（seed/mibs/ENTITY-STATE-TC-MIB.txt:75-78）",
		IndexNote: "INDEX=entPhysicalIndex（seed/mibs/ENTITY-STATE-MIB.txt:76）",
		Note:      "实体操作状态标准路（电源等实体通用）；归一对照：enabled→normal、disabled→fault、testing→unknown；[·C4]",
		SourceURL: "https://datatracker.ietf.org/doc/html/rfc4268"},
	{Family: "power_status", OID: oidEntStateAlarm, Object: "entStateAlarm", RawUnit: "bits(EntityAlarmStatus)",
		EnumNote:  "BITS：unknown(0)/underRepair(1)/critical(2)/major(3)/minor(4)/warning(5)/indeterminate(6)（seed/mibs/ENTITY-STATE-TC-MIB.txt:131-141）",
		IndexNote: "INDEX=entPhysicalIndex",
		Note:      "实体告警状态标准路（BITS 位集非单值枚举——归一时按位判：critical/major→fault、minor/warning→warn、全零位→normal）；[·C4]",
		SourceURL: "https://datatracker.ietf.org/doc/html/rfc4268"},
	{Family: "power_status", OID: oidEntStateStdby, Object: "entStateStandby", RawUnit: "enum(EntityStandbyStatus)",
		EnumNote:  "unknown(1)/hotStandby(2)/coldStandby(3)/providingService(4)（seed/mibs/ENTITY-STATE-TC-MIB.txt:161-167）",
		IndexNote: "INDEX=entPhysicalIndex",
		Note:      "实体冗余/备机状态标准路；归一对照：providingService→normal、hot/coldStandby→warn（备用档）、unknown→unknown；[·C4]",
		SourceURL: "https://datatracker.ietf.org/doc/html/rfc4268"},
}

// StandardFallbacks 标准路降级/对照对象（稳定序副本）。
func StandardFallbacks() []StandardFallback {
	out := make([]StandardFallback, len(standardFallbacks))
	copy(out, standardFallbacks)
	return out
}

// Package mibsem —— 跨品牌语义归一（ 件四）：
//   - families：核心指标族定版（统一语义名中英双轨 + 统一单位 + 统一阈值口径 + 呈现口径）
//   - mappings：五品牌（华为/H3C/Cisco/锐捷/NVIDIA）逐族映射表，每条带公开出处
//   - convert：原始读数→归一读数换算（量纲缩放 0.01dBm、比值法利用率、华氏转摄氏、CPU idle 反算）
//   - coverage：品牌×族覆盖矩阵（已归一/品牌无此对象/待实查 三态，禁无对象涂绿）
//   - present：多设备呈现口径（2026-11-27 终版：小基数同图多线/同屏卡片，大基数聚合+TopN+清单+下钻）
//
// 纪律：本表每条 unified 映射必须有可核公开出处（Source/SourceURL），未核实对象一律 pending，
// 禁臆造 OID；状态族未知枚举值归一为 unknown（不许涂绿）。
package mibsem

// Coverage 覆盖矩阵三态（任务定版：三态分明，不许把无对象写成已覆盖）。
type Coverage string

const (
	CovUnified  Coverage = "unified"   // 已归一：品牌有真对象且出处已核（OID/单位/换算齐）
	CovNoObject Coverage = "no_object" // 品牌无此对象：公开 MIB 核验确无（真缺口，注明出处）
	CovPending  Coverage = "pending"   // 待实查：出处未核到/多候选未定/需实机 walk 核验
)

// Level 状态族归一档位（跨品牌统一；unknown=枚举未核/值未知——禁涂绿）。
type Level string

const (
	LevelNormal  Level = "normal"  // 正常
	LevelWarn    Level = "warn"    // 告警（阈值超限或 warning 档）
	LevelFault   Level = "fault"   // 故障（critical/shutdown/notFunctioning 等）
	LevelAbsent  Level = "absent"  // 部件不在位（notPresent——与故障/未知分列）
	LevelUnknown Level = "unknown" // 状态未知：枚举未核、读数失败、厂商枚举未核实
)

// Unit 归一单位（跨品牌统一口径）。
type Unit string

const (
	UnitPercent Unit = "percent" // 利用率 %
	UnitCelsius Unit = "celsius" // 温度 °C（华氏读数统一转摄氏）
	UnitDBm     Unit = "dBm"     // 光功率 dBm（0.01dBm 量纲统一 ×0.01）
	UnitBps     Unit = "bps"     // 接口速率 bit/s（octets 差分×8）
	UnitPktRate Unit = "pkt/s"   // 错包/丢包速率 包/s（counter 差分）
	UnitStatus  Unit = "status"  // 状态族：离散档位非数值
)

// Kind 归一后指标形态（决定呈现与聚合方式）。
type Kind string

const (
	KindGauge  Kind = "gauge"        // 瞬时值（CPU/内存/温度/光功率）
	KindRate   Kind = "counter_rate" // counter 差分速率（流量/错包/丢包）
	KindStatus Kind = "status"       // 状态带/状态卡（风扇/电源）
)

// Rollup 呈现与聚合口径（归一映射须同时支撑两档呈现——2026-11-27 终版按基数分）。
type Rollup struct {
	SeriesMode   string // 小基数：per_device_line=同语义同图多线；status_card=同屏状态卡
	TopN         bool   // 大基数：TopN 取数是否适用（状态族禁数值 TopN）
	DefaultTopN  string // TopN 排序口径（max/min/sum）——仅 TopN=true 有效
	AggRollup    string // 大基数聚合口径：avg/max/sum/status_counts
	Drilldown    bool   // 大基数是否配清单+下钻单机
}

// Threshold 阈值口径（统一阈值与最佳实践基准一致：CPU>80%、内存>85%、温度>60°C）。
// WarnAbove 严格大于才告警（>80 不含 80）；DeviceThresholdOID=设备自带阈值对象（如有则优先）。
type Threshold struct {
	HasWarn            bool    // 无固定阈值族=false（不臆造数值口径）
	WarnAbove          float64 // 归一单位下的告警下限
	Note               string  // 口径注记（含出处或"待实查定值"）
	DeviceThresholdOID string  // 设备自带阈值对象（优先于固定口径）
}

// Family 语义族（统一语义名中英双轨 + 统一单位 + 聚合/呈现 + 阈值口径）。
type Family struct {
	Key      string   // 族键（稳定 ID，出图/告警绑定用）
	CN       string   // 中文名
	EN       string   // 英文名
	Unit     Unit     // 归一单位
	Kind     Kind     // 形态
	Metrics  []string // 族内归一指标名（入/出、错包/丢包等）
	Rollup   Rollup
	Threshold Threshold
}

// families 核心八族定版（任务定版核心族；阈值三口径为任务给定最佳实践基准）。
var families = map[string]Family{
	"cpu_util": {
		Key: "cpu_util", CN: "CPU 利用率", EN: "CPU Utilization",
		Unit: UnitPercent, Kind: KindGauge, Metrics: []string{"cpu_percent"},
		Rollup: Rollup{SeriesMode: "per_device_line", TopN: true, DefaultTopN: "max",
			AggRollup: "avg+max", Drilldown: true},
		Threshold: Threshold{HasWarn: true, WarnAbove: 80,
			Note: "CPU>80%（任务定版，与最佳实践基准一致）；严格大于才告警"},
	},
	"mem_util": {
		Key: "mem_util", CN: "内存利用率", EN: "Memory Utilization",
		Unit: UnitPercent, Kind: KindGauge, Metrics: []string{"mem_percent"},
		Rollup: Rollup{SeriesMode: "per_device_line", TopN: true, DefaultTopN: "max",
			AggRollup: "avg+max", Drilldown: true},
		Threshold: Threshold{HasWarn: true, WarnAbove: 85,
			Note: "内存>85%（任务定版）；Cisco/华三等有对象自带阈值时仍以统一口径出图、对象阈值作参考"},
	},
	"temperature": {
		Key: "temperature", CN: "设备温度", EN: "Device Temperature",
		Unit: UnitCelsius, Kind: KindGauge, Metrics: []string{"temp_celsius"},
		Rollup: Rollup{SeriesMode: "per_device_line", TopN: true, DefaultTopN: "max",
			AggRollup: "max", Drilldown: true},
		Threshold: Threshold{HasWarn: true, WarnAbove: 60,
			Note: "温度>60°C（任务定版）；华为/华三/思科均有对象自带阈值，出图统一口径优先、对象阈值作校准"},
	},
	"fan_status": {
		Key: "fan_status", CN: "风扇状态", EN: "Fan Status",
		Unit: UnitStatus, Kind: KindStatus, Metrics: []string{"fan_level"},
		Rollup: Rollup{SeriesMode: "status_card", TopN: false,
			AggRollup: "status_counts", Drilldown: true},
		Threshold: Threshold{HasWarn: false,
			Note: "状态族：枚举归一 normal/warn/fault/absent/unknown；未核枚举一律 unknown（禁涂绿）"},
	},
	"power_status": {
		Key: "power_status", CN: "电源状态", EN: "Power Supply Status",
		Unit: UnitStatus, Kind: KindStatus, Metrics: []string{"psu_level"},
		Rollup: Rollup{SeriesMode: "status_card", TopN: false,
			AggRollup: "status_counts", Drilldown: true},
		Threshold: Threshold{HasWarn: false, Note: "同 fan_status 口径"},
	},
	"if_traffic": {
		Key: "if_traffic", CN: "接口流量（入/出）", EN: "Interface Traffic (In/Out)",
		Unit: UnitBps, Kind: KindRate, Metrics: []string{"if_in_bps", "if_out_bps"},
		Rollup: Rollup{SeriesMode: "per_device_line", TopN: true, DefaultTopN: "sum",
			AggRollup: "sum+TopN", Drilldown: true},
		Threshold: Threshold{HasWarn: false,
			Note: "无固定数值阈值：利用率口径分母只许 ifHighSpeed（RFC 2863；configgen 登记表同源）"},
	},
	"if_errors": {
		Key: "if_errors", CN: "接口错包/丢包", EN: "Interface Errors/Drops",
		Unit: UnitPktRate, Kind: KindRate,
		Metrics: []string{"if_in_errors", "if_out_errors", "if_in_discards", "if_out_discards"},
		Rollup: Rollup{SeriesMode: "per_device_line", TopN: true, DefaultTopN: "max",
			AggRollup: "sum+TopN", Drilldown: true},
		Threshold: Threshold{HasWarn: false,
			Note: "无统一固定阈值（各厂/各口规格差异大）：登记为待定值口径，不臆造数值；按速率上图"},
	},
	"optical_rx": {
		Key: "optical_rx", CN: "光模块收发光功率", EN: "Optical Module RX Power",
		Unit: UnitDBm, Kind: KindGauge, Metrics: []string{"rx_dbm"},
		Rollup: Rollup{SeriesMode: "per_device_line", TopN: true, DefaultTopN: "min",
			AggRollup: "min（最弱光优先）", Drilldown: true},
		Threshold: Threshold{HasWarn: false,
			Note: "无统一固定 dBm 口径（随模块规格变化）：优先设备对象自带 RX 告警阈值（华为 hwEntityOpticalRxLowWarnThreshold 已核）；TopN 取最弱光",
			DeviceThresholdOID: "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.20"},
	},
}

// Brand 归一覆盖品牌（五品牌包定版；NVIDIA 含 Onyx(33049)/Cumulus(Net-SNMP) 两条 NOS 路）。
type Brand struct {
	Key         string   // 品牌键
	Name        string   // 展示名（中文优先）
	Enterprises []uint32 // SNMP 企业号段
	NOS         string   // 操作系统线索
}

var brands = map[string]Brand{
	"huawei": {Key: "huawei", Name: "华为", Enterprises: []uint32{2011}, NOS: "VRP"},
	"h3c":    {Key: "h3c", Name: "华三", Enterprises: []uint32{25506}, NOS: "Comware"},
	"cisco":  {Key: "cisco", Name: "思科", Enterprises: []uint32{9}, NOS: "IOS/IOS-XE/NX-OS"},
	"ruijie": {Key: "ruijie", Name: "锐捷", Enterprises: []uint32{4881}, NOS: "RGOS"},
	"nvidia": {Key: "nvidia", Name: "NVIDIA", Enterprises: []uint32{33049, 2021},
		NOS: "Onyx(Mellanox)/Cumulus(Net-SNMP)"},
}

// Families 全部语义族（稳定序）。
func Families() []Family {
	keys := []string{"cpu_util", "mem_util", "temperature", "fan_status",
		"power_status", "if_traffic", "if_errors", "optical_rx"}
	out := make([]Family, 0, len(keys))
	for _, k := range keys {
		out = append(out, families[k])
	}
	return out
}

// FamilyOf 族键查族。
func FamilyOf(key string) (Family, bool) {
	f, ok := families[key]
	return f, ok
}

// Brands 全部品牌（稳定序：华为/华三/思科/锐捷/NVIDIA）。
func Brands() []Brand {
	keys := []string{"huawei", "h3c", "cisco", "ruijie", "nvidia"}
	out := make([]Brand, 0, len(keys))
	for _, k := range keys {
		out = append(out, brands[k])
	}
	return out
}

// BrandOf 品牌键查品牌。
func BrandOf(key string) (Brand, bool) {
	b, ok := brands[key]
	return b, ok
}

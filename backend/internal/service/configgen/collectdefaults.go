// collectdefaults.go —— 默认采集集与开销账（6.3.4/6.3.5 P0 级）：
// 必采 OID 集 v1 照录（41 个对象定义，全部标准 MIB 出处，对象定义清单见 mibsem.go registry）；
// 四档轮询（任何对象不许快于 60s）；单设备默认集定义数上限 60；厂商私有 ≤15（本批零厂商私有对象）；
// 开销账在勾的那一刻算（算法=6.3.4 原文），设计假设显式标注。
package configgen

import (
	"fmt"
	"hash/fnv"
)

// DefaultSetModules 默认集模块（E 组 ups 仅 UPS 设备；D 组 lldp 仅勾选后按拓扑专项档生成；
// F 组 dot11/session/pdu 仅对应类型设备—— 网络三盒四类适用面，device_type 字面
// wireless_ac/firewall/pdu 逐字比对，与 "ups" 既有口径同法；其他类型零变化）。
// 对象定义数照录 41：A7 + B13 + C9 + D6 + E6（D 组 6 列仅拓扑专项计）； 不占 41 口径。
// UPS 默认集收敛（2026-11-28）：合并后实算 64 超 6.3.4 上限 60，两处收敛——
// ①ups 设备不带 entity_assets（UPS 的 SNMP 卡普遍不实现 ENTITY-MIB 物理资产表，
// 身份面由 system_assets 覆盖；该模块仍在登记表内，实现它的型号可勾选加回）；
// ②ups 三条 NumLines 静态行数标量拆入伴生模块 ups_lines（不进默认集，勾选可加；
// ObjectDefsCount 按模块定义计，OID 级排除不动计数，故拆模块）。
// 收敛后 ups 默认集 = 38 − 5 ＋ 23 = 56 ≤ 60；其他类型零变化，三骨架零对象。
func DefaultSetModules(deviceType string) []string {
	mods := []string{"system_poll", "if_mib", "entity_health", "entity_assets", "system_assets"}
	if deviceType == "ups" {
		mods = append(mods, "ups")
		for i, m := range mods {
			if m == "entity_assets" {
				mods = append(mods[:i:i], mods[i+1:]...)
				break
			}
		}
	}
	if deviceType == "wireless_ac" {
		mods = append(mods, "dot11")
	}
	if deviceType == "firewall" {
		mods = append(mods, "session")
	}
	if deviceType == "pdu" {
		mods = append(mods, "pdu")
	}
	return mods
}

// DefaultObjectCount 必采 41 对照数（A7+B13+C9+D6+E6；D 组 6 列按 SPEC 单列计数口径含在 41 内）。
const DefaultObjectCount = 41

// RegistryObjectCount 登记表内对象定义总数（默认集 35 + D 组 6 列 + 资产类拆分后的重合计数——以 registry 实算为准）。
func RegistryObjectCount() int {
	n := 0
	for _, m := range registry {
		n += len(m.Scalars)
		for _, t := range m.Tables {
			n += len(t.Columns)
		}
	}
	return n
}

// DefaultDeviceRows 设备默认集实例数设计假设（6.3.4：网络设备约 500 条时间线/台〔48 口算例〕；
// 其他 SNMP 设备约 150 条/台——**设计假设须标注，真机纳管后按档案回填真数**，T14 步 5 即最小回填）。
func DefaultDeviceRows(deviceType string) int {
	if deviceType == "switch" || deviceType == "router" || deviceType == "firewall" {
		return 500
	}
	return 150
}

// OverheadAccount 开销账（勾选/生成即算，6.3.2.4：账在勾的那一刻算，不是事后补）。
type OverheadAccount struct {
	DeviceCount     int    `json:"device_count"`
	ModuleCount     int    `json:"module_count"`
	ObjectDefs      int    `json:"object_defs"`       // 标量+表列定义合计（不含实例展开）
	EstInstances    int    `json:"est_instances"`     // 估算实例总数（含假设系数）
	MaxRepetitions  int    `json:"max_repetitions"`   // 按档次
	PacketsPerRound int    `json:"packets_per_round"` // 每轮报文数 ≈ 实例总数 ÷ max-rep（向上取整）
	TimelinesTotal  int    `json:"timelines_total"`   // 全网时间线 ≈ Σ 各设备实例数
	PollIntervalSec int    `json:"poll_interval_sec"` // 主周期（traffic 档）
	OverBudget      bool   `json:"over_budget"`       // 超基数预算提示（>60 定义 or 单实例承载 >200 台）
	BudgetNotes     string `json:"budget_notes"`
	AssumptionNote  string `json:"assumption_note"`
}

// 每设备定义数上限（6.3.4：单设备默认集对象定义数上限 60 个，标量+表列定义合计，不含实例展开）。
const MaxObjectDefsPerDevice = 60

// 单 exporter 实例承载设备数一期上限（经验值，未压测，标注待 MVP 后复核——6.3.3）。
const MaxDevicesPerExporterInstance = 200

// ComputeOverhead 开销账（对象定义数按登记表实算；实例数按设计假设系数回填口径）。
func ComputeOverhead(deviceCount, objectDefs int, deviceType, collectTier string, maxRepetitions int) *OverheadAccount {
	if maxRepetitions <= 0 {
		maxRepetitions = 25
	}
	rows := DefaultDeviceRows(deviceType)
	// 实例数估算 = 设备默认行数 × (本集定义数/默认集定义数)——保守比例换算，非实测
	est := 0
	if DefaultObjectCount > 0 {
		est = rows * deviceCount * objectDefs / DefaultObjectCount
	}
	if est < deviceCount {
		est = deviceCount // 下限：每设备至少自身标量实例
	}
	packets := (est + maxRepetitions - 1) / maxRepetitions
	notes := ""
	over := false
	if objectDefs > MaxObjectDefsPerDevice {
		over = true
		notes += fmt.Sprintf("对象定义数 %d 超单设备上限 60（6.3.4）；", objectDefs)
	}
	if deviceCount > MaxDevicesPerExporterInstance {
		over = true
		notes += fmt.Sprintf("单实例承载 %d 台超经验上限 200（6.3.3，待 MVP 后复核）；", deviceCount)
	}
	if notes == "" {
		notes = "在预算内（单设备定义 ≤60、单实例 ≤200 台）"
	}
	return &OverheadAccount{
		DeviceCount: deviceCount, ObjectDefs: objectDefs, EstInstances: est,
		MaxRepetitions: maxRepetitions, PacketsPerRound: packets, TimelinesTotal: est,
		PollIntervalSec: moduleInterval("traffic", collectTier), OverBudget: over, BudgetNotes: notes,
		AssumptionNote: "实例数为设计假设推算（网络设备≈500 时间线/台、其他≈150/台，6.3.4 标注口径）；真机纳管后按档案回填真数",
	}
}

// DeviceOffsetSeed 错峰偏移种子（6.3.4：设备按哈希在轮询周期内均匀错峰，偏移量进部署计划/生成产物）。
func DeviceOffsetSeed(deviceID int64, periodSec int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(fmt.Sprintf("device:%d", deviceID)))
	return int(h.Sum32() % uint32(periodSec))
}

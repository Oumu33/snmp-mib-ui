// hrstorage.go —— hr_storage 模块派生层（，2026-11-28）：hrStorage 派生使用率合同
// （Used/Size）与 hrStorageType 分组的生成侧落码。查询层（panelgen KindRatioPct：
// hrStorageUsed/hrStorageSize×100，按 hrStorageType 原文 OID 过滤）与本合同同式同红线；
// 本文件是该合同的可测实现（最小测试 hrstorage_test.go），下游派生消费方以本实现为单一口径。
//
// 红线（票面原文：Size=0 或哨兵不产出——禁假指标）：RFC 2790 hrStorageSize SYNTAX
// Integer32(0..2147483647)，值域内 0=无法确定/无限（哨兵语义），负值=超值域畸形；
// 命中哨兵/零值/畸形的行零产出（跳过不涂绿，禁编造派生指标）。
package configgen

// hrStorageTypeGroups hrStorageTypes TC 子 OID → 分组桶（内存/虚拟内存/磁盘）。
// 出处：HOST-RESOURCES-TYPES（RFC 2790）标准登记值；hrStorageRam=1.3.6.1.2.1.25.2.1.2 另有
// panelgen 2026-11-21 net-snmp 真机 walk 验真在案（panelgen.go RatioFilter 消费同值）。
// HOST-RESOURCES-TYPES MIB 文本已于 （2026-12-03）补入 seed/mibs（标准发行本
// 复制入库、README 已登记），本表取值与在库文本逐条对账由 hrstorage_test 钉死；
// 表外未知类型 OID 一律落 other（不编造分组），厂商注册子树同此。
var hrStorageTypeGroups = map[string]string{
	"1.3.6.1.2.1.25.2.1.2":  "memory",         // hrStorageRam
	"1.3.6.1.2.1.25.2.1.3":  "virtual_memory", // hrStorageVirtualMemory
	"1.3.6.1.2.1.25.2.1.4":  "disk",           // hrStorageFixedDisk
	"1.3.6.1.2.1.25.2.1.5":  "disk",           // hrStorageRemovableDisk
	"1.3.6.1.2.1.25.2.1.6":  "disk",           // hrStorageFloppyDisk
	"1.3.6.1.2.1.25.2.1.7":  "disk",           // hrStorageCompactDisc
	"1.3.6.1.2.1.25.2.1.8":  "disk",           // hrStorageRamDisk
	"1.3.6.1.2.1.25.2.1.9":  "disk",           // hrStorageFlashMemory
	"1.3.6.1.2.1.25.2.1.10": "disk",           // hrStorageNetworkDisk
}

// hrStorageGroupOther 未知/未登记 hrStorageType 的兜底桶（hrStorageOther 及全部表外 OID）。
const hrStorageGroupOther = "other"

// HrStorageTypeGroup hrStorageType 原文（点分串）→ 分组桶（memory|virtual_memory|disk|other）。
func HrStorageTypeGroup(typeOID string) string {
	if g, ok := hrStorageTypeGroups[typeOID]; ok {
		return g
	}
	return hrStorageGroupOther
}

// HrStorageRow hrStorage 表单行 walk 结果（真实形状输入；数值=设备原始返回值，未换算）。
type HrStorageRow struct {
	Index      int64  // hrStorageIndex
	TypeOID    string // hrStorageType 原文（AutonomousType 点分串）
	Descr      string // hrStorageDescr
	AllocUnits int64  // hrStorageAllocationUnits（字节/单元）
	Size       int64  // hrStorageSize（分配单元数；0=哨兵）
	Used       int64  // hrStorageUsed（分配单元数）
}

// HrStorageUsage 派生使用率序列（一行合格输入恰产出一条；哨兵/零值/畸形行零产出——红线）。
type HrStorageUsage struct {
	Group      string  // hrStorageType 分组桶（memory|virtual_memory|disk|other）
	TypeOID    string  // hrStorageType 原文（采集侧标签同值——panelgen RatioFilter 消费形态）
	Descr      string  // hrStorageDescr（实例识别）
	Index      int64   // hrStorageIndex
	AllocUnits int64   // 分配单元字节数（物理量换算乘数；不参与红线——使用率比率与它无关）
	SizeUnits  int64   // hrStorageSize 原值（分配单元数）
	UsedUnits  int64   // hrStorageUsed 原值（分配单元数）
	UsagePct   float64 // Used/Size×100（0–100 期望值域；不钳位——超配如实呈现，禁改真实值）
}

// DeriveHrStorageUsage hrStorage 派生使用率（合同：usage=Used/Size×100，分组=hrStorageType）。
// 红线落码：Size≤0（含哨兵 0 与负值畸形）或 Used<0 的行不产出（跳过，不产假指标）；
// 分子分母同分配单元相除（比率与单元大小无关——panelgen 同式），UsagePct 不钳位（设备
// 报什么派生什么，超配行如实出 >100——改真实值属伪造，禁）。
func DeriveHrStorageUsage(rows []HrStorageRow) []HrStorageUsage {
	out := make([]HrStorageUsage, 0, len(rows))
	for _, r := range rows {
		if r.Size <= 0 || r.Used < 0 {
			continue // 红线：哨兵/零值/畸形行禁产出派生指标（禁假指标）
		}
		out = append(out, HrStorageUsage{
			Group: HrStorageTypeGroup(r.TypeOID), TypeOID: r.TypeOID, Descr: r.Descr,
			Index: r.Index, AllocUnits: r.AllocUnits,
			SizeUnits: r.Size, UsedUnits: r.Used,
			UsagePct: float64(r.Used) / float64(r.Size) * 100,
		})
	}
	return out
}

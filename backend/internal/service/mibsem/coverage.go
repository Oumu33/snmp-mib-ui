// coverage.go —— 覆盖矩阵访问器与多设备呈现口径。
//
// 呈现口径（2026-11-27 用户亲评终版，按基数分；样板=已验 GPU 看板 mibui-gpu-1 多对象同屏聚合）：
//   设备不多时（个位数到十几台）：GPU 式聚合或一 IP 一面板平铺都行；
//   设备多时（几十台起）：不许全量刷屏，走聚合＋TopN＋清单＋下钻单机。
// 归一映射同时支撑两档呈现：同语义同图多线（小基数）与聚合/TopN 取数（大基数）。
package mibsem

// 呈现分档边界（十几台=≤19 可任选；几十台起=≥20 强制聚合档——从严归大基数档）。
const (
	SmallModeMaxDevices = 19
	LargeModeMinDevices = 20
)

// Plan 单族单基数下的呈现计划（出图/取数口径；归一层只给口径，渲染归前端）。
type Plan struct {
	Brand                string
	Family               string
	Coverage             Coverage // 该品牌族覆盖态（pending/no_object 呈现为缺口占位，禁涂绿）
	Mode                 string   // "small" | "large"
	MultiLineOK          bool     // 小基数：同语义同图多线
	PerDevicePanelsOK    bool     // 小基数：一 IP 一面板平铺
	RequiresAggregation  bool     // 大基数：强制聚合（禁全量刷屏）
	TopNEligible         bool     // 大基数：TopN 取数（状态族 false）
	TopNOrder            string   // TopN 排序口径（max/sum/min）
	AggRollup            string   // 聚合口径
	NeedsListDrilldown   bool     // 大基数：清单+下钻单机
	StatusCountAgg       bool     // 状态族大基数：正常/告警计数聚合
	Note                 string
}

// PresentationPlan 呈现计划（族键 + 设备基数 → 两档呈现口径之一）。
func PresentationPlan(brand, familyKey string, deviceCount int) Plan {
	f, fok := families[familyKey]
	_, bok := brands[brand]
	cov := Coverage("")
	if bok {
		if m, ok := mappingOf(brand, familyKey); ok {
			cov = m.Coverage
		}
	}
	large := deviceCount >= LargeModeMinDevices
	p := Plan{
		Brand: brand, Family: familyKey, Coverage: cov,
		Mode: map[bool]string{true: "large", false: "small"}[large],
		// 小基数默认两档都行（GPU 式聚合或一 IP 一面板平铺——2026-11-27 终版）
		MultiLineOK:       !large && fok,
		PerDevicePanelsOK: !large && fok,
		// 大基数强制聚合+清单+下钻（禁全量刷屏）
		RequiresAggregation: large && fok,
		NeedsListDrilldown:  large && fok,
	}
	if !fok {
		p.Note = "未知族——不出计划"
		return p
	}
	p.TopNEligible = large && f.Rollup.TopN
	p.TopNOrder = f.Rollup.DefaultTopN
	p.AggRollup = f.Rollup.AggRollup
	if f.Kind == KindStatus {
		p.TopNEligible = false // 状态族禁数值 TopN——按状态计数聚合
		p.StatusCountAgg = large
	}
	switch {
	case large:
		p.Note = "大基数：聚合＋TopN＋清单＋下钻单机，禁全量刷屏（2026-11-27 终版）"
	default:
		p.Note = "小基数：GPU 式聚合或一 IP 一面板平铺均可（样板 mibui-gpu-1）"
	}
	return p
}

// MatrixCell 覆盖矩阵格（品牌×族，矩阵恒 5×8=40 格；if_traffic/if_errors 格内含多指标条目）。
type MatrixCell struct {
	Brand       string
	BrandName   string
	Family      string
	FamilyCN    string
	FamilyEN    string
	Coverage    Coverage
	OIDs        []string // 格内 unified 条目对象 OID（pending/no_object 为空）
	Objects     []string
	RawUnits    []string
	Sources     []string
	SourceURLs  []string
	EnumVerified bool    // 状态族：枚举映射是否已核（false=读数归 unknown）
	Remark      string
}

// CoverageMatrix 品牌×族覆盖矩阵（三态分明；任务交付面）。
func CoverageMatrix() []MatrixCell {
	familyKeys := []string{"cpu_util", "mem_util", "temperature", "fan_status",
		"power_status", "if_traffic", "if_errors", "optical_rx"}
	brandKeys := []string{"huawei", "h3c", "cisco", "ruijie", "nvidia"}
	out := make([]MatrixCell, 0, len(brandKeys)*len(familyKeys))
	for _, bk := range brandKeys {
		b := brands[bk]
		for _, fk := range familyKeys {
			f := families[fk]
			cell := MatrixCell{
				Brand: bk, BrandName: b.Name,
				Family: fk, FamilyCN: f.CN, FamilyEN: f.EN,
			}
			var remarks []string
			enumVerified := true
			for _, m := range mappingsAll() {
				if m.Brand != bk || m.Family != fk {
					continue
				}
				if cell.Coverage == "" {
					cell.Coverage = m.Coverage // 同格首条定态（映射表构造保证同格同态——测试校验）
				}
				if m.Coverage == CovUnified {
					cell.OIDs = append(cell.OIDs, m.OID)
					cell.Objects = append(cell.Objects, m.Object)
					cell.RawUnits = append(cell.RawUnits, m.RawUnit)
					cell.Sources = append(cell.Sources, m.Source)
					cell.SourceURLs = append(cell.SourceURLs, m.SourceURL)
					if m.EnumMap == nil && f.Kind == KindStatus {
						enumVerified = false
					}
				}
				if m.Remark != "" {
					remarks = append(remarks, m.Remark)
				}
			}
			cell.EnumVerified = enumVerified
			cell.Remark = joinRemarks(remarks)
			out = append(out, cell)
		}
	}
	return out
}

// CoverageOf 品牌×族查覆盖态（快捷口）。
func CoverageOf(brand, family string) (Coverage, bool) {
	m, ok := mappingOf(brand, family)
	if !ok {
		return "", false
	}
	return m.Coverage, true
}

// UnifiedOIDs 品牌×族全部 unified OID（采集配置/出图取数用；pending 格返回空）。
func UnifiedOIDs(brand, family string) []string {
	var out []string
	for _, m := range mappingsAll() {
		if m.Brand == brand && m.Family == family && m.Coverage == CovUnified {
			out = append(out, m.OID)
		}
	}
	return out
}

// TrueGaps 真缺口清单（pending+no_object 全量；报告「真缺口清单」面）。
// 注记区分：no_object=公开 MIB 确无真对象；pending=出处未核/需实机 walk——两者都列，禁涂绿。
func TrueGaps() []MatrixCell {
	var out []MatrixCell
	for _, c := range CoverageMatrix() {
		if c.Coverage != CovUnified {
			out = append(out, c)
		}
	}
	return out
}

func joinRemarks(rs []string) string {
	out := ""
	for i, r := range rs {
		if i > 0 {
			out += "；"
		}
		out += r
	}
	return out
}

// CoverageStat 单品牌覆盖统计（ 三态口径 cell 级重算； 补前/补后对照用）。
type CoverageStat struct {
	Brand             string
	BrandName         string
	Cells             int     // 品牌×族格数（恒 8）
	Unified           int     // unified 格数
	Pending           int     // pending 格数
	NoObject          int     // no_object 格数
	UnifiedRate       float64 // 格级覆盖率 Unified/Cells×100
	UnifiedEntries    int     // unified 映射条目数（族内多指标累计，含降级口径条目）
	EnumVerifiedCells int     // 状态族 unified 格中枚举已核（EnumVerified）的格数
}

// CoverageStats 各品牌覆盖统计（三态口径与 CoverageMatrix 同源；品牌顺序同 Brands）。
//  新增——只读聚合，不改既有矩阵语义。
func CoverageStats() []CoverageStat {
	var out []CoverageStat
	var cur *CoverageStat
	for _, c := range CoverageMatrix() {
		if cur == nil || cur.Brand != c.Brand {
			out = append(out, CoverageStat{Brand: c.Brand, BrandName: c.BrandName})
			cur = &out[len(out)-1]
		}
		cur.Cells++
		f := families[c.Family]
		switch c.Coverage {
		case CovUnified:
			cur.Unified++
			cur.UnifiedEntries += len(c.OIDs)
			if f.Kind == KindStatus && c.EnumVerified {
				cur.EnumVerifiedCells++
			}
		case CovPending:
			cur.Pending++
		case CovNoObject:
			cur.NoObject++
		}
	}
	for i := range out {
		if out[i].Cells > 0 {
			out[i].UnifiedRate = float64(out[i].Unified) / float64(out[i].Cells) * 100
		}
	}
	return out
}

// builder.go —— 面板构建器改版（第四包件一，2026-11-27）：判型、功能面归类、阈值、两行标题、
// 布局与 Grafana 看板 JSON。纯函数，不碰数据库、不发请求——取数与实查在 api 层。
//
// 定版口径（用户 2026-11-27 连环亲定）：
//   - 先看对象基数再看指标性质：1 个=单机形态；2–8 个=多线同图/并列小卡；>8 个=只出聚合
//     （大数字卡＋TopN＋清单表格，趋势只画 TopN 线）；单机靠下钻。
//   - 性质：百分比→仪表；计数器→趋势自动 rate；容量→大数字卡＋单位缩放；状态量→状态色块。
//   - 阈值（最佳实践）：CPU>80%、内存>85%、温度>60°C、存储>85%。
//   - MIB 解析直出为默认路径：映射表只做增强（中文名/图型/阈值），未映射不挡出图。
//   - 两行标题：第一行对象名（小灰字、只许中间省略），第二行语义名（永不截断）。
//   - 下发看板不锁死：editable=true，gridPos 随面板定义保存。
//
// 下发标题四条（件一·8，2026-11-27 用户亲口裁决，逐字落实）：
//   ① 面板标题只放语义名，原生单行，语义名永不截断（死规则）；对象名不进标题，归图例与面板说明；
//   ② 单对象面板例外：标题拼「语义名 · 对象名」（语义名在前；超长截断先吃对象名尾）；
//   ③ 看板标题/说明带所选对象清单；
//   ④ 平台预览两行制不变（对象名＋语义名两行），与下发标题口径分轨，不许混。
package panelgen

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Viz 面板图型。
type Viz string

const (
	VizTimeseries Viz = "timeseries"
	VizGauge      Viz = "gauge"
	VizStat       Viz = "stat"
	VizState      Viz = "state" // 状态色块（Grafana 侧 stat + 值映射着色）
	VizTable      Viz = "table"
	VizStateTimeline Viz = "state-timeline" // 状态墙（ #7：多对象状态随时间成墙，每对象一行色带）
)

// Layout 对象基数形态。
type Layout string

const (
	LayoutSingle    Layout = "single"
	LayoutMulti     Layout = "multi"
	LayoutAggregate Layout = "aggregate"
)

// Nature 定义见 rules.go（两代核心合并后统一，含 capacity/gauge）。

// MultiMax 多线同图上限（含）；超过即聚合形态。
const MultiMax = 8

// TopN 聚合形态 TopN 条数。
const TopN = 10

// MetricInfo 判型输入：指标原始事实（MIB 解析或数据源实查）＋可选增强。
type MetricInfo struct {
	Name        string           // 指标名（= MIB 对象名 / 组件指标名）
	Syntax      string           // MIB SYNTAX（如 Counter64、Gauge32、DisplayString）
	MIBUnit     string           // MIB UNITS 子句原文
	Enum        map[int64]string // 枚举值域（状态量）
	Description string
	Module      string // MIB 模块名（组件指标为空）
	Table       string // MIB 所属表名（列对象）
	SemanticZh  string // 中文语义名（映射表/指标字典增强；空=回退原名）
	SemanticEn  string // 英文名（空=回退原名）
	Histogram   bool   // 组件指标直方图族（*_bucket）
}

// Threshold 一级阈值（超过即告警色）。
type Threshold struct {
	Value float64 `json:"value"`
	Color string  `json:"color"`
}

// Classified 判型结果。
type Classified struct {
	Nature     Nature
	Unit       string // Grafana unit id
	Counter    bool   // 需 rate
	Bits       bool   // 字节计数需 ×8 出 bps
	ScaleDiv   float64
	Thresholds []Threshold
}

var (
	rePercent  = regexp.MustCompile(`(?i)(percent|pct|util|usage|ratio|load)`)
	reCapacity = regexp.MustCompile(`(?i)(size|capacity|total|free|used|avail|bytes|octets)$`)
	reOctets   = regexp.MustCompile(`(?i)(octets|bytes)`)
	reCPU      = regexp.MustCompile(`(?i)(cpu|processor)`)
	reMem      = regexp.MustCompile(`(?i)(mem|ram)`)
	reTemp     = regexp.MustCompile(`(?i)(temp|thermal)`)
	reStorage  = regexp.MustCompile(`(?i)(storage|disk|filesystem|fs_|volume)`)
	reIfaceUtil = regexp.MustCompile(`(?i)(if.*util|util.*if|interface.*usage|bandwidth.*util)`)
	reOptical  = regexp.MustCompile(`(?i)(optical|rxpower|txpower|光功率|光模块)`)
	reFan      = regexp.MustCompile(`(?i)(fan|风扇)`)
)

// mibUnitToGrafana MIB UNITS → Grafana unit id（未识别回 short，原文在面板说明里保留）。
func mibUnitToGrafana(u string) (string, float64) {
	l := strings.ToLower(strings.TrimSpace(u))
	switch {
	case l == "":
		return "", 0
	case strings.Contains(l, "percent") || l == "%":
		return "percent", 0
	case strings.Contains(l, "celsius") || strings.Contains(l, "degree"):
		return "celsius", 0
	case l == "seconds" || l == "second" || l == "s":
		return "s", 0
	case strings.Contains(l, "milli") && strings.Contains(l, "second"):
		return "ms", 0
	case strings.Contains(l, "hundredths of a second") || strings.Contains(l, "centi"):
		return "s", 100
	case strings.Contains(l, "kbyte") || l == "kb":
		return "kbytes", 0
	case strings.Contains(l, "mbyte") || l == "mb":
		return "mbytes", 0
	case strings.Contains(l, "byte") || strings.Contains(l, "octet"):
		return "bytes", 0
	case strings.Contains(l, "dbm"):
		return "dBm", 0
	case strings.Contains(l, "milliwatt"):
		return "mwatt", 0
	case strings.Contains(l, "watt"):
		return "watt", 0
	case strings.Contains(l, "millivolt"):
		return "mvolt", 0
	case strings.Contains(l, "volt"):
		return "volt", 0
	case strings.Contains(l, "milliamp"):
		return "mamp", 0
	case strings.Contains(l, "amp"):
		return "amp", 0
	case strings.Contains(l, "rpm"):
		return "rotrpm", 0
	case strings.Contains(l, "mbps") || strings.Contains(l, "megabit"):
		return "Mbits", 0
	case strings.Contains(l, "bps") || strings.Contains(l, "bits per second"):
		return "bps", 0
	}
	return "short", 0
}

func isCounterSyntax(s string) bool {
	l := strings.ToLower(s)
	return strings.Contains(l, "counter")
}

// Classify 按指标事实判性质、单位与阈值（不依赖对象基数）。
// 非 SNMP 数据源符号集（件二）命中即短路：性质/单位/阈值按表配死，不靠名字正则猜。
func Classify(m MetricInfo) Classified {
	if s, ok := SourceLookup(m.Name); ok {
		return s.classified()
	}
	c := Classified{}
	unit, div := mibUnitToGrafana(m.MIBUnit)
	name := m.Name
	lname := strings.ToLower(name)
	switch {
	case len(m.Enum) > 0:
		c.Nature = NatureStatus
	case m.Histogram:
		c.Nature, c.Unit = NatureGauge, "s"
	case isCounterSyntax(m.Syntax) || strings.HasSuffix(lname, "_total") || strings.HasSuffix(lname, "_count"):
		c.Nature, c.Counter = NatureCounter, true
		if reOctets.MatchString(name) {
			if strings.Contains(lname, "octets") {
				c.Bits, c.Unit = true, "bps"
			} else {
				c.Unit = "Bps"
			}
		} else {
			c.Unit = "cps"
		}
	case unit == "percent" || (unit == "" && rePercent.MatchString(name)):
		c.Nature, c.Unit = NaturePercent, "percent"
	case strings.EqualFold(m.Syntax, "TimeTicks") || strings.Contains(m.Syntax, "<TimeTicks>"):
		c.Nature, c.Unit, c.ScaleDiv = NatureGauge, "s", 100
	case unit == "bytes" || unit == "kbytes" || unit == "mbytes" || (unit == "" && reCapacity.MatchString(name)):
		c.Nature = NatureCapacity
		c.Unit = unit
		if c.Unit == "" {
			if reOctets.MatchString(name) {
				c.Unit = "bytes"
			} else {
				c.Unit = "short"
			}
		}
	default:
		c.Nature, c.Unit = NatureGauge, unit
		if c.Unit == "" {
			c.Unit = "short"
		}
	}
	if div > 0 {
		c.ScaleDiv = div
	}
	c.Thresholds = thresholdsFor(m, c)
	return c
}

// thresholdsFor 最佳实践阈值（黄/红两档）：CPU 70/85、内存 75/90、存储 75/90、
// 接口利用率 70/90、温度 50/65°C、光功率过低告警（dBm 越低越差，阈值步进按
// Grafana 绝对步进语义：<-12 红、-12~-8 黄、>-8 绿——步进首档无值=红）；
// 其余不设阈值，不编造。
func thresholdsFor(m MetricInfo, c Classified) []Threshold {
	text := m.Name + " " + m.Table + " " + m.SemanticEn
	if c.Unit == "dBm" || reOptical.MatchString(text) {
		return []Threshold{{Value: -12, Color: "orange"}, {Value: -8, Color: "green"}}
	}
	if c.Unit == "celsius" || (c.Nature != NatureStatus && reTemp.MatchString(text)) {
		return []Threshold{{Value: 50, Color: "orange"}, {Value: 65, Color: "red"}}
	}
	if c.Nature != NaturePercent {
		return nil
	}
	switch {
	case reIfaceUtil.MatchString(text):
		return []Threshold{{Value: 70, Color: "orange"}, {Value: 90, Color: "red"}}
	case reCPU.MatchString(text):
		return []Threshold{{Value: 70, Color: "orange"}, {Value: 85, Color: "red"}}
	case reStorage.MatchString(text):
		return []Threshold{{Value: 75, Color: "orange"}, {Value: 90, Color: "red"}}
	case reMem.MatchString(text):
		return []Threshold{{Value: 75, Color: "orange"}, {Value: 90, Color: "red"}}
	}
	return nil
}

// LayoutFor 对象基数 → 形态（基数=序列数，0 视同单机：无数据时按单机出位、预览如实标无数据）。
func LayoutFor(seriesCount int) Layout {
	switch {
	case seriesCount <= 1:
		return LayoutSingle
	case seriesCount <= MultiMax:
		return LayoutMulti
	default:
		return LayoutAggregate
	}
}

// PanelPart 一个勾选指标落成的一张面板（聚合形态一个指标落三张）。
type PanelPart struct {
	Part    string // main|agg|topn|list
	Viz     Viz
	Expr    string
	Instant bool
}

// ---------- 状态集分片 ----------

// okStateName 枚举里的「正常」状态名（值域口径同 okEnumValue，返回名字——状态集的
// 状态名在同名标签里，异常数按名过滤）。
func okStateName(enum map[int64]string) string {
	v := okEnumValue(enum)
	if v < 0 {
		return ""
	}
	return enum[v]
}

// StateSetAbnormalExpr 状态集异常数表达式：当前状态行（值=1）且状态名∉正常名集的对象数。
//
//	count(<sym>{<sel>, <sym>!~"正常名"} == 1) or vector(0)
//
// `== 1` 只留当前状态行（其余状态指示序列是 0 值，不能进计数——旧链把它们数成异常，
// 4 风扇 16 序列数出 12 的实证即此）；负则匹配把当前状态≠正常态的对象留下（PromQL
// 匹配器全字锚定，QuoteMeta 防状态名含正则字元）。全正常或无数据时 count 为空、
// or vector(0) 兜底出 0（与非状态集 count((expr) != ok) or vector(0) 同兜底口径）。
// 枚举无正常值（如堆叠拓扑 chain/ring）时退化为数对象总数（与普通枚举 count(expr) 兜底同位）。
func StateSetAbnormalExpr(symbol, sel string, enum map[int64]string) string {
	if ok := okStateName(enum); ok != "" {
		return fmt.Sprintf("count(%s{%s,%s!~%q} == 1) or vector(0)", symbol, sel, symbol, regexp.QuoteMeta(ok))
	}
	return fmt.Sprintf("count(%s{%s} == 1) or vector(0)", symbol, sel)
}

// StateSetParts 状态集形态的状态分片（； 改墙/色块表达式）。
// expr 为当前状态行表达式（已 ==1 过滤，已带对象标签）——清单逐字沿用（活验口径不许动）；
// wallExpr 为状态墙/状态色块表达式（StateSetWallExpr 折算枚举值后按同一对象补名包装，
// 着色由 defaults 层值映射承载）；异常数卡不依赖对象标签、由 StateSetAbnormalExpr 按名现拼。
//   - 单对象：状态色块（stat，即时值，取 wallExpr）；
//   - 多对象（2–8）：状态墙（state-timeline，范围查询，取 wallExpr）；
//   - 聚合（>8 对象）：异常数卡＋状态墙＋清单表（与  #7 普通枚举三件同位，
//     语义按状态集口径）。
func StateSetParts(layout Layout, expr, wallExpr, symbol, sel string, enum map[int64]string) []PanelPart {
	switch layout {
	case LayoutSingle:
		return []PanelPart{{Part: "main", Viz: VizState, Expr: wallExpr, Instant: true}}
	case LayoutMulti:
		return []PanelPart{{Part: "main", Viz: VizStateTimeline, Expr: wallExpr}}
	}
	return []PanelPart{
		{Part: "agg", Viz: VizStat, Expr: StateSetAbnormalExpr(symbol, sel, enum)},
		{Part: "wall", Viz: VizStateTimeline, Expr: wallExpr},
		{Part: "list", Viz: VizTable, Expr: expr, Instant: true},
	}
}

// AggregateFunc 聚合函数：计数器/容量求和，其余求平均；状态量数异常个数。
func AggregateFunc(n Nature) string {
	switch n {
	case NatureCounter, NatureCapacity:
		return "sum"
	}
	return "avg"
}

// okEnumValue 枚举里的「正常」值（up/ok/normal/running/present 等）；找不到返回 -1。
func okEnumValue(enum map[int64]string) int64 {
	keys := make([]int64, 0, len(enum))
	for k := range enum {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		switch strings.ToLower(enum[k]) {
		case "up", "ok", "normal", "running", "present", "active", "good", "true", "on":
			return k
		}
	}
	return -1
}

// Parts 按形态与性质把一个指标表达式展开为面板（expr 为已带选择器、已套 rate/换算的单序列表达式）。
func Parts(layout Layout, c Classified, expr string, enum map[int64]string) []PanelPart {
	switch layout {
	case LayoutSingle:
		switch c.Nature {
		case NaturePercent:
			return []PanelPart{{Part: "main", Viz: VizGauge, Expr: expr}}
		case NatureCapacity:
			return []PanelPart{{Part: "main", Viz: VizStat, Expr: expr}}
		case NatureStatus:
			return []PanelPart{{Part: "main", Viz: VizState, Expr: expr, Instant: true}}
		}
		return []PanelPart{{Part: "main", Viz: VizTimeseries, Expr: expr}}
	case LayoutMulti:
		switch c.Nature {
		case NatureStatus:
			//  #7 状态墙：2–8 个对象的状态用单值色块只能看此刻，
			// 成墙后每对象一行色带、随时间看状态变迁（state-timeline）。
			return []PanelPart{{Part: "main", Viz: VizStateTimeline, Expr: expr}}
		case NatureCapacity:
			return []PanelPart{{Part: "main", Viz: VizStat, Expr: expr}}
		}
		return []PanelPart{{Part: "main", Viz: VizTimeseries, Expr: expr}}
	}
	// 聚合形态：大数字卡＋TopN 趋势＋清单表格
	agg := fmt.Sprintf("%s(%s)", AggregateFunc(c.Nature), expr)
	if c.Nature == NatureStatus {
		if ok := okEnumValue(enum); ok >= 0 {
			agg = fmt.Sprintf("count((%s) != %d) or vector(0)", expr, ok)
		} else {
			agg = fmt.Sprintf("count(%s)", expr)
		}
		//  #7：状态量的 TopN 趋势无意义（枚举值排序），换状态墙——
		// 几十个对象一面墙看全状态与变迁；异常数卡＋清单表保留。
		return []PanelPart{
			{Part: "agg", Viz: VizStat, Expr: agg},
			{Part: "wall", Viz: VizStateTimeline, Expr: expr},
			{Part: "list", Viz: VizTable, Expr: fmt.Sprintf("sort_desc(%s)", expr), Instant: true},
		}
	}
	return []PanelPart{
		{Part: "agg", Viz: VizStat, Expr: agg},
		{Part: "topn", Viz: VizTimeseries, Expr: fmt.Sprintf("topk(%d, %s)", TopN, expr)},
		{Part: "list", Viz: VizTable, Expr: fmt.Sprintf("sort_desc(%s)", expr), Instant: true},
	}
}

// DefaultSize 图型默认宽高（24 列栅格；同一行面板高度一致，便于两行标题基线对齐）。
func DefaultSize(v Viz) (w, h int) {
	switch v {
	case VizGauge, VizStat:
		return 6, 7
	case VizState:
		return 12, 7
	case VizStateTimeline:
		return 24, 8
	}
	return 12, 9
}

// GridPos Grafana 栅格位置。
type GridPos struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// AutoPlace 顺排：从左到右填 24 列，放不下换行；行高取该行最高面板（基线对齐）。
func AutoPlace(sizes []GridPos) []GridPos {
	out := make([]GridPos, len(sizes))
	x, y, rowH := 0, 0, 0
	for i, s := range sizes {
		w, h := s.W, s.H
		if w <= 0 || w > 24 {
			w = 12
		}
		if h <= 0 {
			h = 8
		}
		if x+w > 24 {
			x, y, rowH = 0, y+rowH, 0
		}
		out[i] = GridPos{X: x, Y: y, W: w, H: h}
		x += w
		if h > rowH {
			rowH = h
		}
	}
	return out
}

// ---------- 功能面归类（组件 → 功能面 → 指标 的中间层） ----------

// Facet 功能面。
type Facet struct {
	Key string
	Zh  string
	En  string
}

// Facets 定版顺序（未命中归 other，组件指标未命中按名前缀另起一面）。
var Facets = []Facet{
	{"interface", "接口", "Interfaces"},
	{"optic", "光模块", "Optics"},
	{"power", "电源", "Power"},
	{"fan", "风扇", "Fans"},
	{"temperature", "温度", "Temperature"},
	{"cpu", "CPU", "CPU"},
	{"memory", "内存与存储", "Memory & storage"},
	{"system", "系统", "System"},
	{"runtime", "运行时", "Runtime"},
	{"http", "HTTP", "HTTP"},
	{"other", "其他", "Other"},
}

var facetRules = []struct {
	key string
	re  *regexp.Regexp
}{
	{"optic", regexp.MustCompile(`(?i)(optic|transceiver|sfp|xfp|qsfp|ddm|laser|rxpower|txpower|biascurrent)`)},
	{"interface", regexp.MustCompile(`(?i)(^if|iftable|ifxtable|interface|ethernet|^port|dot3|lldp)`)},
	{"power", regexp.MustCompile(`(?i)(power|psu|supply|voltage|volt|watt)`)},
	{"fan", regexp.MustCompile(`(?i)fan`)},
	{"temperature", regexp.MustCompile(`(?i)(temp|thermal)`)},
	{"cpu", regexp.MustCompile(`(?i)(cpu|processor)`)},
	{"memory", regexp.MustCompile(`(?i)(mem|storage|disk|filesystem|buffer|heap)`)},
	{"runtime", regexp.MustCompile(`(?i)^(go_|process_|jvm_|python_)`)},
	{"http", regexp.MustCompile(`(?i)(^http_|_http_|request)`)},
	{"system", regexp.MustCompile(`(?i)(^sys|uptime|^up$|build_info|_info$)`)},
}

// FacetOf 指标 → 功能面键（先看所属表名再看指标名；均未命中回 other）。
func FacetOf(name, table string) string {
	for _, probe := range []string{table, name} {
		if probe == "" {
			continue
		}
		for _, r := range facetRules {
			if r.re.MatchString(probe) {
				return r.key
			}
		}
	}
	return "other"
}

// FacetName 功能面显示名。
func FacetName(key, lang string) string {
	for _, f := range Facets {
		if f.Key == key {
			if lang == "en" {
				return f.En
			}
			return f.Zh
		}
	}
	return key
}

// FacetOrder 功能面排序位。
func FacetOrder(key string) int {
	for i, f := range Facets {
		if f.Key == key {
			return i
		}
	}
	return len(Facets)
}

// ---------- 两行标题 ----------

// ObjectLine 第一行对象名：1 个直接用名；≤3 个顿号/逗号连接；更多写「N 台设备」/「N objects」。
// 中间省略由前端按宽度做（这里不截字，保证下发与预览同源）。
func ObjectLine(names []string, lang, unitZh string) string {
	switch {
	case len(names) == 0:
		return ""
	case len(names) <= 3:
		if lang == "en" {
			return strings.Join(names, ", ")
		}
		return strings.Join(names, "、")
	}
	if lang == "en" {
		return fmt.Sprintf("%d objects", len(names))
	}
	if unitZh == "" {
		unitZh = "个对象"
	}
	return fmt.Sprintf("%d %s", len(names), unitZh)
}

// SemanticName 第二行语义名：按语言取增强名，无映射回退原名。
func SemanticName(m MetricInfo, lang string) string {
	if lang == "en" {
		if m.SemanticEn != "" {
			return m.SemanticEn
		}
		return m.Name
	}
	if m.SemanticZh != "" {
		return m.SemanticZh
	}
	return m.Name
}

// PartSuffix 聚合形态三张面板的语义名后缀。
func PartSuffix(part, lang string, agg string) string {
	switch part {
	case "agg":
		if lang == "en" {
			if agg == "sum" {
				return " · total"
			}
			if agg == "count" {
				return " · abnormal count"
			}
			return " · average"
		}
		if agg == "sum" {
			return " · 合计"
		}
		if agg == "count" {
			return " · 异常数"
		}
		return " · 平均"
	case "topn":
		if lang == "en" {
			return fmt.Sprintf(" · Top %d", TopN)
		}
		return fmt.Sprintf(" · 前 %d", TopN)
	case "list":
		if lang == "en" {
			return " · list"
		}
		return " · 清单"
	case "wall":
		if lang == "en" {
			return " · Status Wall"
		}
		return " · 状态墙"
	}
	return ""
}

// ---------- 下发标题（件一·8 定版四条） ----------

// TitleMaxRunes 下发标题长度上限（字位，非字节）。裁决只定「超长先吃对象名尾」未定上限数；
// 60 字位为实现定值（长中文语义名＋适度对象名），可调不可破红线：语义名永不截断。
const TitleMaxRunes = 60

// titleSep 单对象拼名分隔符（裁决逐字口径「语义名 · 对象名」）。
const titleSep = " · "

// DispatchTitle 面板下发标题：
//   - 多对象＝语义名裸放（对象名不进标题，归图例与面板说明——裁决①）；
//   - 单对象＝「语义名 · 对象名」，语义名在前；超长先吃对象名尾，语义名永不截断（裁决②）。
func DispatchTitle(sem, obj string, single bool) string {
	if !single || obj == "" || sem == "" {
		return sem
	}
	if runeLen(sem)+runeLen(titleSep)+runeLen(obj) <= TitleMaxRunes {
		return sem + titleSep + obj
	}
	allow := TitleMaxRunes - runeLen(sem) - runeLen(titleSep)
	if allow <= 0 {
		return sem // 语义名已吃满上限：对象名整体让位（名永不截断）
	}
	return sem + titleSep + tailTruncate(obj, allow)
}

// DashboardTitle 看板标题＝构建名＋所选对象清单（裁决③）：≤3 个列对象名；更多写「N 台设备/N objects」。
// 超长先吃对象清单尾，构建名（语义位）永不截断——与面板单对象拼名同一红线。
func DashboardTitle(name string, names []string, lang, unitZh string) string {
	if name == "" {
		return ObjectLine(names, lang, unitZh)
	}
	line := ObjectLine(names, lang, unitZh)
	if line == "" {
		return name
	}
	open, close := "（", "）"
	if lang == "en" {
		open, close = " (", ")"
	}
	avail := TitleMaxRunes - runeLen(name) - runeLen(open) - runeLen(close)
	if avail <= 0 {
		return name // 构建名已吃满上限：清单整体让位
	}
	return name + open + tailTruncate(line, avail) + close
}

// DashboardObjectDesc 看板说明的对象清单段（裁决③）：全列对象名，不缩略（说明有空间）。
func DashboardObjectDesc(names []string, lang string) string {
	if len(names) == 0 {
		return ""
	}
	joined := strings.Join(names, "、")
	if lang == "en" {
		joined = strings.Join(names, ", ")
		return "Objects: " + joined
	}
	return "对象清单：" + joined
}

// runeLen 字位长度（标题上限按字位计，中文语义名不吃双语字节亏）。
func runeLen(s string) int { return utf8.RuneCountInString(s) }

// tailTruncate 尾截：保留头部＋「…」，总长不超 max 字位；语义名永不进本函数。
func tailTruncate(s string, max int) string {
	if runeLen(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max-1]) + "…"
}

// ---------- Grafana 看板 JSON（构建器改版专用；旧 BuildDashboard 保持原样供 MIB 页与旧构建） ----------

// BuilderPanel 下发输入（api 层由 model.PanelDef 转来）。
type BuilderPanel struct {
	Title       string // 下发标题（DispatchTitle 产出：多对象=语义名裸放；单对象=「语义名 · 对象名」；语义名永不截断）
	ObjectLine  string // 对象名（放面板说明；图例按对象显示——对象名不进标题，裁决①）
	Viz         Viz
	PromQL      string
	Unit        string
	Legend      string
	Instant     bool
	Enum        map[int64]string
	Thresholds  []Threshold
	GridPos     GridPos
	Description string
	GraphMode   string // 图形模式覆盖（""=按图型默认；"area"=趋势面积填充，用户在构建器点选）

	// ——  状态集三字段（compose 从 panelgen 映射传播；零值=普通枚举旧形态，零回归）——
	StateSet   bool   // snmp_exporter 状态集：状态名在同名标签里、当前状态行值=1；分片见 StateSetParts
	Symbol     string // 状态标签名（=指标名；状态集清单的状态列，organize 改显语义名）
	IndexLabel string // 状态集清单的索引列（organize indexByName 置首）
}

// StateSetWallExpr 状态墙/状态色块表达式：把 ==1 的当前状态指示序列折算成
// 登记状态的枚举值，让墙的每条序列在数值上可区分状态——defaults 层 value mappings
// （stateSetEnumMappings）按枚举值给 名＋色 才有数可映射。旧链把着色押在 byRegexp
// 按名 overrides 上（builder 状态墙  形态），而 state-timeline 的 override 匹配
// 走字段名（数据帧字段名＝指标名，图例「对象＋状态名」是 legend 模板展开的显示名），
// 行名尾锚永远命不中——活图 build-15 全灰、图例只显「未知」即此（grafana.go fieldConfigFor
// 状态集分支同日实测注释同证：「byRegexp 匹配不到展开行名」）。
//
// 逐登记状态出一项精确匹配项（标签全等匹配器 `="名"`，不走正则、状态名含字元也安全；
// PromQL 匹配器全字锚定语义由 `=` 精确匹配承担），当前状态行（值=1）保留后乘该状态的
// 枚举值：`(<sym>{<sel>, <sym>="名"} == 1) * <枚举值>`；各项以 or 并集（选择器互斥，
// 无重复序列）。未登记状态名无对应项 → 不生成序列（「未知」口径由清单面承担——清单
// 沿用 ==1 全量行表达式）。同名多值（罕见）只发一条项（同 stateSetEnumMappings 口径）。
func StateSetWallExpr(symbol, sel string, enum map[int64]string) string {
	keys := make([]int64, 0, len(enum))
	for k := range enum {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	terms := make([]string, 0, len(enum))
	seen := map[string]bool{}
	for _, k := range keys {
		name := enum[k]
		if name == "" || seen[name] {
			continue // 同名多值（罕见）只发一条项
		}
		seen[name] = true
		terms = append(terms, fmt.Sprintf("(%s{%s,%s=%q} == 1) * %d", symbol, sel, symbol, name, k))
	}
	return strings.Join(terms, " or ")
}

// stateSetEnumMappings 状态集面板 defaults 层值映射：键=登记枚举值，text=状态名、
// color=stateColor 名色权威（与 grafana.go 品牌路 fieldConfigFor 状态集分支同一名色源：
// active 绿、deactive 红、not-install/unsupport 等未归类灰）。墙/状态色块的值已被
// StateSetWallExpr 折算成枚举值，此处按值给名色——着色全由 defaults 承载，不发任何
// override（旧 byRegexp 按名 overrides 已废：字段名匹配命不中，活图全灰实证）。
// 未登记值不进映射 → 落 defaults 的 fixed 灰（未知不涂绿红线）。
func stateSetEnumMappings(enum map[int64]string) []any {
	keys := make([]int64, 0, len(enum))
	for k := range enum {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	opts := map[string]any{}
	seen := map[string]bool{}
	for _, k := range keys {
		name := enum[k]
		if name == "" || seen[name] {
			continue // 同名多值（罕见）只发一条映射
		}
		seen[name] = true
		opts[fmt.Sprintf("%d", k)] = map[string]any{"text": name, "color": stateColor(name)}
	}
	return []any{map[string]any{"type": "value", "options": opts}}
}

func stateMappings(enum map[int64]string) []any {
	ok := okEnumValue(enum)
	opts := map[string]any{}
	for k, v := range enum {
		color := "#8c8c99" // 未判定为正常/异常的登记值：中性灰（不涂绿）
		lv := strings.ToLower(v)
		switch {
		case k == ok:
			color = "green"
		case strings.Contains(lv, "down") || strings.Contains(lv, "fail") || strings.Contains(lv, "critical") ||
			strings.Contains(lv, "error") || strings.Contains(lv, "notpresent") || strings.Contains(lv, "absent"):
			color = "red"
		case strings.Contains(lv, "warn") || strings.Contains(lv, "degraded") || strings.Contains(lv, "testing"):
			color = "orange"
		}
		opts[fmt.Sprintf("%d", k)] = map[string]any{"text": v, "color": color}
	}
	return []any{map[string]any{"type": "value", "options": opts}}
}

func thresholdSteps(ts []Threshold) map[string]any {
	steps := []any{map[string]any{"color": "green", "value": nil}}
	for _, t := range ts {
		steps = append(steps, map[string]any{"color": t.Color, "value": t.Value})
	}
	return map[string]any{"mode": "absolute", "steps": steps}
}

// BuildBuilderDashboard 构建器看板 JSON：gridPos 原样下发、editable=true（Grafana 里可继续拖）、
// 数据源按 uid 绑定（与 UpsertAndVerify 回读校验同口径）、看板说明带对象清单（裁决③）。
func BuildBuilderDashboard(title, desc, uid, dsUID string, schemaVersion int, panels []BuilderPanel) map[string]any {
	ds := map[string]any{"type": "prometheus", "uid": dsUID}
	out := make([]any, 0, len(panels))
	for i, p := range panels {
		unit := p.Unit
		if unit == "" {
			unit = "short"
		}
		defaults := map[string]any{"unit": unit}
		options := map[string]any{}
		typ := string(p.Viz)
		target := map[string]any{"refId": "A", "datasource": ds, "expr": p.PromQL, "legendFormat": p.Legend}
		switch p.Viz {
		case VizGauge:
			defaults["min"] = 0
			if p.Unit == "percentunit" {
				defaults["max"] = 1 // percentunit（0-1 比值）仪表量程照值域配
			} else {
				defaults["max"] = 100
			}
			defaults["thresholds"] = thresholdSteps(p.Thresholds)
			options["showThresholdMarkers"] = true
		case VizStat:
			defaults["thresholds"] = thresholdSteps(p.Thresholds)
			options["colorMode"] = "value"
			options["graphMode"] = "area"
			options["reduceOptions"] = map[string]any{"calcs": []string{"lastNotNull"}}
		case VizState:
			typ = "stat"
			if p.StateSet {
				//  状态集状态色块：值已由 StateSetWallExpr 折算成登记枚举值，着色由
				// defaults 层值映射按值给 名＋色（stateSetEnumMappings，stateColor 权威）。
				// 旧「1→未知灰基底＋byRegexp 按名 override」已废：override 按字段名匹配
				// 命不中任何序列（活图 build-15 实证），值恒 1 也无数可映射。
				defaults["mappings"] = stateSetEnumMappings(p.Enum)
			} else {
				defaults["mappings"] = stateMappings(p.Enum)
			}
			defaults["color"] = map[string]any{"mode": "fixed", "fixedColor": "#8c8c99"}
			options["colorMode"] = "background"
			options["graphMode"] = "none"
			options["textMode"] = "value_and_name"
			options["reduceOptions"] = map[string]any{"calcs": []string{"lastNotNull"}}
			target["instant"] = true
		case VizStateTimeline:
			if p.StateSet {
				//  状态集状态墙：值已由 StateSetWallExpr 折算成登记枚举值（未登记状态
				// 不生成序列，「未知」口径由清单面承担），着色全由 defaults 层值映射承载——
				// 按枚举值给 名＋色（stateSetEnumMappings，stateColor 权威，与 grafana.go
				// 品牌路同口径；普通枚举状态墙 stateMappings 同为 defaults 数值映射机制，
				// 活图已证 defaults 数值映射在 state-timeline 生效）。旧 byRegexp 按名
				// overrides 已废：state-timeline 的 override 匹配走字段名（数据帧字段名＝
				// 指标名），legend 模板展开的「对象＋状态名」不是字段名，永远命不中——
				// build-15 活图全灰、图例只显「未知」即此。fixed 灰兜底保留：未登记值
				// （映射未命中）不落 Grafana 默认绿（红线）。
				defaults["mappings"] = stateSetEnumMappings(p.Enum)
				defaults["color"] = map[string]any{"mode": "fixed", "fixedColor": "#8c8c99"}
			} else {
				//  #7 状态墙：枚举值映射着色（正常绿/异常红/未登记灰，
				// 与状态色块同口径 stateMappings）；每序列一行、图例列状态名。
				defaults["mappings"] = stateMappings(p.Enum)
			}
			options["showValue"] = "never"
			options["mergeValues"] = true
			options["rowHeight"] = 0.9
			options["legend"] = map[string]any{"displayMode": "list", "placement": "bottom", "showLegend": true}
		case VizTable:
			target["instant"], target["format"] = true, "table"
			if !p.StateSet {
				options["sortBy"] = []any{map[string]any{"displayName": "Value", "desc": true}}
			}
		default:
			typ = "timeseries"
			custom := map[string]any{}
			if p.GraphMode == "area" {
				// 面积形态（构建器点选）：线 + 填充，不堆叠（堆叠会改变数值语义）。
				custom["drawStyle"] = "line"
				custom["fillOpacity"] = 35
				custom["lineWidth"] = 1
			}
			if len(p.Thresholds) > 0 {
				defaults["thresholds"] = thresholdSteps(p.Thresholds)
				custom["thresholdsStyle"] = map[string]any{"mode": "line+area"}
			}
			if len(custom) > 0 {
				defaults["custom"] = custom
			}
			// 最佳实践一.7／差距 18：图例带统计列（最大/最小/当前/平均），对象名归图例位。
			options["legend"] = map[string]any{"displayMode": "list", "placement": "bottom", "showLegend": true,
				"calcs": []string{"max", "min", "lastNotNull", "mean"}}
		}
		if p.Instant && p.Viz != VizTable {
			target["instant"] = true
		}
		desc := p.ObjectLine
		if p.Description != "" {
			if desc != "" {
				desc += "\n"
			}
			desc += p.Description
		}
		fc := map[string]any{"defaults": defaults, "overrides": []any{}}
		if p.Viz == VizTable {
			// 单位按列角色分流：只套数值列（Value）；标签/ID 列
			// （collector_instance/device_id 等数值型标签）不许带单位——
			// defaults 全局单位会被 Grafana 套到每一列（曾现「10 dbm/32 dbm」）。
			//  状态集清单 Value 列被隐藏（对象＋状态名口径），只隐单位不发 override。
			unitVal := defaults["unit"]
			delete(defaults, "unit")
			if !p.StateSet {
				fc["overrides"] = []any{map[string]any{
					"matcher":    map[string]any{"id": "byName", "options": "Value"},
					"properties": []any{map[string]any{"id": "unit", "value": unitVal}},
				}}
			}
		}
		panel := map[string]any{
			"id":          i + 1,
			"type":        typ,
			"title":       p.Title,
			"description": desc,
			"datasource":  ds,
			"gridPos":     map[string]any{"x": p.GridPos.X, "y": p.GridPos.Y, "w": p.GridPos.W, "h": p.GridPos.H},
			"targets":     []any{target},
			"fieldConfig": fc,
			"options":     options,
		}
		if p.Viz == VizTable && p.StateSet {
			//  状态集清单（对象＋状态名口径，与 grafana.go:311 状态集表格对齐）：
			// 隐 Value/Time/簿记标签（__name__/collector_instance/device_id/device_name/
			// instance/job/module），索引列置首，状态列（同名标签）改显「状态」。非状态集
			// 清单保持旧口径（Value 保留、按 Value 降序、单位 override 在 Value 列）。
			excl := map[string]any{
				"__name__": true, "collector_instance": true, "device_id": true, "device_name": true,
				"instance": true, "job": true, "module": true, "Time": true, "Value": true,
			}
			idx := map[string]any{}
			if p.IndexLabel != "" && p.IndexLabel != p.Symbol {
				idx[p.IndexLabel] = 0
			}
			rename := map[string]any{}
			if p.Symbol != "" {
				// 状态列改显「状态」（grafana.go:311 状态集表格 renameByName 同口径）。
				rename[p.Symbol] = "状态"
			}
			panel["transformations"] = []any{map[string]any{
				"id": "organize",
				"options": map[string]any{
					"excludeByName": excl, "indexByName": idx, "renameByName": rename,
				},
			}}
		}
		out = append(out, panel)
	}
	return map[string]any{
		"title":         title,
		"description":   desc,
		"uid":           uid,
		"schemaVersion": schemaVersion,
		"version":       1,
		"editable":      true,
		"time":          map[string]any{"from": "now-6h", "to": "now"},
		"refresh":       "30s",
		"panels":        out,
	}
}

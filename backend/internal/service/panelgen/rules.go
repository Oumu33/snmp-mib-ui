package panelgen

// rules.go —— 自动配图规则层（《图元规格表》2026-11-26 定版的落码）。
//
// 口径：用户只选指标，一步出图。图型、单位、小数位、阈值、配色全部由本层
// 按指标性质自动配齐（规格表二/三节）；标题由调用方按「对象名＋语义名」
// 占位规则生成（规格表七节），本层不写死任何具体名字。
// 本文件只做纯函数判定，不碰网络与存储，便于逐条对着规格表单测。

import "strings"

// 新增面板形态（组件/语义面板用；SNMP 映射面继续用既有 Kind 集）。
const (
	KindGaugePct Kind = "gauge_pct" // 使用率仪表（grafana gauge，渐变阈值）
	KindStat     Kind = "stat"      // 大数字卡（计数/容量/比率/时长/状态）
	KindBarGauge Kind = "bargauge"  // TopN 渐变条
	KindTrend    Kind = "trend"     // 趋势图（timeseries＋Last/Max 图例）
)

// Nature 指标性质（规格表二的判定输入）。
type Nature string

const (
	NatureCounter Nature = "counter" // 累计计数器（出图前 rate 整形）
	NaturePercent Nature = "percent" // 使用率/百分比（0–100 口径）
	NatureBytes   Nature = "bytes"   // 字节量（单位自动缩放）
	NatureRate    Nature = "rate"    // 速率（字节/s 等，已是瞬时量）
	NatureSeconds Nature = "seconds" // 时长（秒）
	NatureStatus  Nature = "status"  // 状态量（up/down）
	NatureRatio   Nature = "ratio"
	NatureCapacity Nature = "capacity" // 容量（builder 判型用）
	NatureGauge    Nature = "gauge" // 一般量（builder 判型用）   // 比率（超配比等，小数）
	NaturePlain   Nature = "plain"   // 一般标量
)

// ClassifyMetric 按指标名判定性质（原始指标路径用；语义路径自带性质）。
// 判定顺序即优先级：状态 > 计数器 > 百分比 > 字节 > 时长 > 一般标量。
func ClassifyMetric(name string) Nature {
	switch {
	case name == "up":
		return NatureStatus
	case strings.HasSuffix(name, "_total") || strings.HasSuffix(name, "_count") ||
		strings.Contains(name, "_total_") || strings.HasSuffix(name, "_sum"):
		return NatureCounter
	case strings.Contains(name, "percent") || strings.Contains(name, "usage") ||
		strings.Contains(name, "utilization") || strings.HasSuffix(name, "_pct"):
		return NaturePercent
	case strings.Contains(name, "bytes"):
		return NatureBytes
	case strings.Contains(name, "seconds") || strings.Contains(name, "uptime"):
		return NatureSeconds
	default:
		return NaturePlain
	}
}

// ThresholdStep 一个阈值台阶（Value=nil 为地板台阶）。
type ThresholdStep struct {
	Value *float64 `json:"value,omitempty"`
	Color string   `json:"color"`
}

func f64(v float64) *float64 { return &v }

// ThresholdProfile 规格表三节的阈值档案：使用率 70/90、文件系统 75/90、交换 50/80。
func ThresholdProfile(name string) []ThresholdStep {
	switch name {
	case "usage":
		return []ThresholdStep{{nil, "green"}, {f64(70), "yellow"}, {f64(90), "red"}}
	case "fs":
		return []ThresholdStep{{nil, "green"}, {f64(75), "yellow"}, {f64(90), "red"}}
	case "swap":
		return []ThresholdStep{{nil, "green"}, {f64(50), "yellow"}, {f64(80), "red"}}
	}
	return nil
}

// AccentPalette 规格表一节卡片强调色板（同行轮转、相邻不重复）。
var AccentPalette = []string{"#5794F2", "#8AB8FF", "#B877D9", "#73BF69", "#FF6B9D", "#FAAD14"}

// Finish 一张面板的全部 finishing（图型＋单位＋小数位＋配色＋尺寸）。
type Finish struct {
	Kind        Kind
	Unit        string
	Decimals    *int
	ColorMode   string // stat 用：value|background|none
	GraphMode   string // stat 用：none|area
	Thresholds  []ThresholdStep
	LegendCalcs bool // 趋势图图例带 Last/Max
	W, H        int
}

func dec(v int) *int { return &v }

// DecideFinish 按性质与视角配 finishing（规格表二/三节）。
// view: "" 或 "current" = 当前值形态；"trend" = 走势形态；"topn" = 排行形态。
func DecideFinish(n Nature, view string) Finish {
	if view == "trend" {
		f := Finish{Kind: KindTrend, LegendCalcs: true, W: 12, H: 8}
		switch n {
		case NaturePercent:
			f.Unit, f.Decimals = "percent", dec(1)
		case NatureBytes:
			f.Unit, f.Decimals = "bytes", dec(1)
		case NatureRate:
			f.Unit, f.Decimals = "Bps", dec(1)
		case NatureSeconds:
			f.Unit, f.Decimals = "s", dec(0)
		case NatureCounter:
			f.Unit, f.Decimals = "short", dec(2)
		default:
			f.Unit, f.Decimals = "short", dec(2)
		}
		return f
	}
	switch n {
	case NaturePercent:
		return Finish{Kind: KindGaugePct, Unit: "percent", Decimals: dec(1),
			Thresholds: ThresholdProfile("usage"), W: 4, H: 6}
	case NatureBytes:
		return Finish{Kind: KindStat, Unit: "bytes", Decimals: dec(1),
			ColorMode: "value", W: 3, H: 4}
	case NatureRate:
		// 渐变底走势卡：深蓝底＋白字＋卡内面积图（底色渐变 Grafana 无原生
		// 渐变填充，用档案深蓝色 #2B5EA7 近似，差异记验收清单）。
		return Finish{Kind: KindStat, Unit: "Bps", Decimals: dec(1),
			ColorMode: "background", GraphMode: "area",
			Thresholds: []ThresholdStep{{nil, "#2B5EA7"}}, W: 4, H: 4}
	case NatureSeconds:
		return Finish{Kind: KindStat, Unit: "s", Decimals: dec(0),
			ColorMode: "value", W: 3, H: 4}
	case NatureRatio:
		return Finish{Kind: KindStat, Unit: "short", Decimals: dec(2),
			ColorMode: "value", W: 3, H: 4}
	case NatureStatus:
		return Finish{Kind: KindStat, Unit: "short", Decimals: dec(0),
			ColorMode: "background", W: 3, H: 4}
	case NatureCounter:
		// 计数类当前值（对象个数等）：纯色字大数字卡。
		return Finish{Kind: KindStat, Unit: "short", Decimals: dec(0),
			ColorMode: "value", W: 3, H: 4}
	default:
		return Finish{Kind: KindStat, Unit: "short", Decimals: dec(2),
			ColorMode: "value", W: 3, H: 4}
	}
}

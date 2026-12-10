// convert.go —— 原始读数→归一读数换算与阈值/状态判定。
// 换算类型全部有真实来源驱动：0.01dBm 量纲缩放（华为/华三光功率）、比值法利用率（思科/NVIDIA 内存）、
// 华氏转摄氏（归一层能力储备——当前核验集内无华氏对象，不臆造使用场景）、CPU idle 反算（Cumulus）。
package mibsem

import (
	"errors"
	"fmt"
	"math"
)

// ConvType 换算类型（原始值→归一值）。
type ConvType string

const (
	ConvIdentity ConvType = "identity"    // 直读（单位/量纲已一致）
	ConvScale    ConvType = "scale"       // v×Scale+Offset（0.01dBm 量纲等）
	ConvRatio    ConvType = "ratio"       // 双对象比值法（used/(used+free)×100）——NormalizeMemory 计算
	ConvFtoC     ConvType = "fahrenheit"  // 华氏转摄氏：(v−32)×5/9
	ConvIdle     ConvType = "cpu_idle"    // 利用率=100−v（CPU idle 反算）
	ConvRateBps  ConvType = "rate_bps"    // octets counter 差分×Scale(=8)→bps（差分由采集层完成）
	ConvRatePkt  ConvType = "rate_pkt"    // packets counter 差分→pkt/s（差分由采集层完成）
)

// Conv 换算规格。
type Conv struct {
	Type   ConvType
	Scale  float64 // ConvScale/ConvRateBps 的线性系数
	Offset float64 // ConvScale 的平移量（预留）
}

// ErrUnsupportedConv 换算类型未知（映射表防呆——新增类型必须先补 Apply 分支与测试）。
var ErrUnsupportedConv = errors.New("mibsem: 未支持的换算类型")

// ErrPendingMapping pending/no_object 条目无真对象可归一（调用方必须显式处理，禁静默透传涂绿）。
var ErrPendingMapping = errors.New("mibsem: 该品牌×族为待实查/无对象，无归一读数")

// Apply 单输入换算（identity/scale/fahrenheit/idle/rate_*；ratio 需双对象走 NormalizeMemory）。
func (c Conv) Apply(v float64) (float64, error) {
	switch c.Type {
	case ConvIdentity:
		return v, nil
	case ConvScale:
		return v*c.Scale + c.Offset, nil
	case ConvFtoC:
		return (v - 32) * 5 / 9, nil
	case ConvIdle:
		return 100 - v, nil
	case ConvRateBps:
		return v * c.Scale, nil // 采集层已完成 counter 差分（octets/s→bps ×8）
	case ConvRatePkt:
		return v, nil // 采集层已完成 counter 差分（pkt/s 直读）
	default:
		return 0, fmt.Errorf("%w: %q", ErrUnsupportedConv, c.Type)
	}
}

// NormalizeMemory 比值法利用率（双对象：Cisco ciscoMemoryPoolUsed/Free、NVIDIA memTotalReal/memAvailReal）。
// modeA=true 表示 pair 为 (used,free)；false 表示 (total,avail)——总量减剩余即占用。
func NormalizeMemory(pairA, pairB float64, modeUsedFree bool) (float64, error) {
	total := pairA + pairB
	if modeUsedFree {
		if total <= 0 {
			return 0, errors.New("mibsem: 内存总量非法（used+free<=0）")
		}
		return pairA / total * 100, nil
	}
	if pairA <= 0 {
		return 0, errors.New("mibsem: 内存总量非法（total<=0）")
	}
	used := pairA - pairB
	if used < 0 {
		return 0, errors.New("mibsem: 剩余内存大于总量")
	}
	return used / pairA * 100, nil
}

// Normalize 品牌×族×原始读数 → 归一读数（归一单位）。
// pending/no_object 条目返回 ErrPendingMapping——调用方按「无真对象」呈现，不许伪造数值。
func Normalize(brand, family string, raw float64) (float64, Unit, error) {
	m, ok := mappingOf(brand, family)
	if !ok {
		return 0, "", fmt.Errorf("mibsem: 未知品牌或族 %s/%s", brand, family)
	}
	if m.Coverage != CovUnified {
		return 0, "", ErrPendingMapping
	}
	v, err := m.Conv.Apply(raw)
	if err != nil {
		return 0, "", err
	}
	f, ok := families[family]
	if !ok {
		return 0, "", fmt.Errorf("mibsem: 未知族 %s", family)
	}
	return v, f.Unit, nil
}

// NormalizeStatus 品牌×状态族×原始枚举值 → 归一档位。
// 未核枚举（EnumMap 未含该值）一律 unknown——状态未知不许涂绿。
func NormalizeStatus(brand, family string, enumVal int) Level {
	m, ok := mappingOf(brand, family)
	if !ok || m.Coverage != CovUnified {
		return LevelUnknown
	}
	if m.EnumMap == nil {
		return LevelUnknown // 枚举定义未核（如华为风扇/电源）——禁涂绿
	}
	if lv, ok := m.EnumMap[enumVal]; ok {
		return lv
	}
	return LevelUnknown
}

// EvaluateThreshold 统一阈值判定（严格大于才告警；无固定阈值族恒 normal+备注语义）。
func EvaluateThreshold(family string, normalized float64) Level {
	f, ok := families[family]
	if !ok || !f.Threshold.HasWarn {
		return LevelNormal
	}
	if normalized > f.Threshold.WarnAbove {
		return LevelWarn
	}
	return LevelNormal
}

// CompareAcrossBrands 两品牌同族归一对照（报告「归一前后对照样例」与测试共用）。
// 返回两品牌归一读数与统一单位；任一品牌 pending/no_object 则错误返回。
func CompareAcrossBrands(brandA, brandB, family string, rawA, rawB float64) (outA, outB float64, unit Unit, err error) {
	outA, unit, err = Normalize(brandA, family, rawA)
	if err != nil {
		return 0, 0, "", fmt.Errorf("品牌 %s：%w", brandA, err)
	}
	outB, unitB, err := Normalize(brandB, family, rawB)
	if err != nil {
		return 0, 0, "", fmt.Errorf("品牌 %s：%w", brandB, err)
	}
	if unitB != unit {
		return 0, 0, "", fmt.Errorf("mibsem: 两品牌归一单位不一致 %s/%s", unit, unitB)
	}
	return outA, outB, unit, nil
}

// mappingOf 品牌×族 → 映射条目（族内多指标族取首条代表行；流量/错包族单值归一走首行换算规则）。
func mappingOf(brand, family string) (Mapping, bool) {
	for _, m := range mappingsAll() {
		if m.Brand == brand && m.Family == family {
			return m, true
		}
	}
	return Mapping{}, false
}

// almostEqual 浮点比较（测试与对照样例共用；1e-9 相对精度）。
func almostEqual(a, b float64) bool {
	if a == b {
		return true
	}
	return math.Abs(a-b) <= 1e-9*math.Max(math.Abs(a), math.Abs(b))
}

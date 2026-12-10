// mibsem_test.go —— 件四归一层测试面：
//   覆盖矩阵纪律（三态分明/无对象不涂绿/OID 出处齐/企业号段越界拦截）、
//   换算正确性（0.01dBm 量纲/比值法/华氏转摄氏/idle 反算）、
//   统一阈值口径（严格大于）、状态归一（未知枚举禁涂绿）、
//   两品牌对照样例、两档呈现口径（含 19/20 分档边界）、
//   列号实算校验（：seed MIB ::= 链全程弧实算 vs 登记值，封「同弧多一弧」盲区）。
package mibsem

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var oidPattern = regexp.MustCompile(`^\d+(\.\d+)+$`)

// TestMatrixCompleteness 矩阵恒 5×8=40 格、同格同态、unified 必有 OID+出处、pending 必无 OID。
func TestMatrixCompleteness(t *testing.T) {
	cells := CoverageMatrix()
	if len(cells) != 40 {
		t.Fatalf("矩阵格数=%d，应 40（5 品牌×8 族）", len(cells))
	}
	for _, c := range cells {
		if c.Coverage == "" {
			t.Fatalf("%s/%s 覆盖态空", c.Brand, c.Family)
		}
		switch c.Coverage {
		case CovUnified:
			if len(c.OIDs) == 0 {
				t.Fatalf("%s/%s unified 但无 OID（不许涂绿）", c.Brand, c.Family)
			}
			for _, s := range c.Sources {
				if s == "" {
					t.Fatalf("%s/%s unified 条目缺出处", c.Brand, c.Family)
				}
			}
			for _, u := range c.SourceURLs {
				if u == "" {
					t.Fatalf("%s/%s unified 条目缺出处链接", c.Brand, c.Family)
				}
			}
		case CovPending, CovNoObject:
			if len(c.OIDs) != 0 {
				t.Fatalf("%s/%s 态=%s 却登记了 OID（禁臆造）：%v", c.Brand, c.Family, c.Coverage, c.OIDs)
			}
			if c.Remark == "" {
				t.Fatalf("%s/%s 非覆盖格缺注记（真缺口/待实查须注明缘由）", c.Brand, c.Family)
			}
		}
	}
}

// TestOIDNoFabrication unified OID 必为点分十进制且不越品牌企业号段/标准弧——
// 红线「不许臆造 OID」的结构化拦截。
func TestOIDNoFabrication(t *testing.T) {
	allowedPrefix := map[string][]string{
		"huawei": {"1.3.6.1.4.1.2011.", "1.3.6.1.2.1."},
		"h3c":    {"1.3.6.1.4.1.25506.", "1.3.6.1.2.1."},
		"cisco":  {"1.3.6.1.4.1.9.", "1.3.6.1.2.1."},
		"ruijie": {"1.3.6.1.4.1.4881.", "1.3.6.1.2.1."},
		"nvidia": {"1.3.6.1.4.1.33049.", "1.3.6.1.4.1.2021.", "1.3.6.1.2.1."},
	}
	for _, m := range mappingsAll() {
		if m.Coverage != CovUnified {
			continue
		}
		if !oidPattern.MatchString(m.OID) {
			t.Fatalf("%s/%s OID 非点分十进制：%q", m.Brand, m.Family, m.OID)
		}
		ok := false
		for _, p := range allowedPrefix[m.Brand] {
			if len(m.OID) >= len(p) && m.OID[:len(p)] == p {
				ok = true
				break
			}
		}
		if !ok {
			t.Fatalf("%s/%s OID %s 越出品牌企业号段与标准弧（映射表禁臆造）", m.Brand, m.Family, m.OID)
		}
	}
}

// TestCoverageCounts 三态分布与核验结论一致：33 格 unified、7 格 pending、0 格 no_object。
func TestCoverageCounts(t *testing.T) {
	var unified, pending, noObj int
	for _, c := range CoverageMatrix() {
		switch c.Coverage {
		case CovUnified:
			unified++
		case CovPending:
			pending++
		case CovNoObject:
			noObj++
		}
	}
	if unified != 33 || pending != 7 || noObj != 0 {
		t.Fatalf("三态分布 unified=%d pending=%d no_object=%d，应 33/7/0", unified, pending, noObj)
	}
}

// TestConversions 换算正确性（0.01dBm 量纲/比值法/华氏转摄氏/idle 反算）。
func TestConversions(t *testing.T) {
	cases := []struct {
		conv    Conv
		in, out float64
		name    string
	}{
		{Conv{Type: ConvScale, Scale: 0.01}, -2015, -20.15, "华为光功率 dBm×100"},
		{Conv{Type: ConvScale, Scale: 0.01}, -356, -3.56, "华三光功率 百分之一dBm"},
		{Conv{Type: ConvScale, Scale: 0.01}, 12, 0.12, "华三光功率 正值样例"},
		{Conv{Type: ConvFtoC}, 212, 100, "华氏转摄氏（沸点）"},
		{Conv{Type: ConvFtoC}, 32, 0, "华氏转摄氏（冰点）"},
		{Conv{Type: ConvFtoC}, 140, 60, "华氏 140°F=60°C（温度阈值口径衔接）"},
		{Conv{Type: ConvIdle}, 72, 28, "CPU idle 反算"},
		{Conv{Type: ConvIdentity}, 42.5, 42.5, "直读"},
	}
	for _, c := range cases {
		got, err := c.conv.Apply(c.in)
		if err != nil {
			t.Fatalf("%s：Apply 出错 %v", c.name, err)
		}
		if !almostEqual(got, c.out) {
			t.Fatalf("%s：in=%v 得 %v，应 %v", c.name, c.in, got, c.out)
		}
	}
	if _, err := (Conv{Type: ConvType("bogus")}).Apply(1); !errors.Is(err, ErrUnsupportedConv) {
		t.Fatalf("未知换算类型应报 ErrUnsupportedConv，得 %v", err)
	}

	// 比值法：思科 (used,free)=(3,1)→75；NVIDIA (total,avail)=(8,2)→75
	if v, err := NormalizeMemory(3, 1, true); err != nil || !almostEqual(v, 75) {
		t.Fatalf("比值法 used/free：v=%v err=%v", v, err)
	}
	if v, err := NormalizeMemory(8, 2, false); err != nil || !almostEqual(v, 75) {
		t.Fatalf("比值法 total/avail：v=%v err=%v", v, err)
	}
	if _, err := NormalizeMemory(0, 0, true); err == nil {
		t.Fatalf("总量非法应报错")
	}
}

// TestThresholds 统一阈值口径（严格大于：80/85/60 不含等值；无固定阈值族恒 normal）。
func TestThresholds(t *testing.T) {
	cases := []struct {
		family string
		in     float64
		want   Level
	}{
		{"cpu_util", 80, LevelNormal}, {"cpu_util", 80.0001, LevelWarn}, {"cpu_util", 95, LevelWarn},
		{"mem_util", 85, LevelNormal}, {"mem_util", 85.1, LevelWarn},
		{"temperature", 60, LevelNormal}, {"temperature", 60.1, LevelWarn},
		{"temperature", -5, LevelNormal}, {"temperature", 100, LevelWarn},
		{"if_errors", 99999, LevelNormal}, {"optical_rx", -80, LevelNormal}, // 无固定阈值族
	}
	for _, c := range cases {
		if got := EvaluateThreshold(c.family, c.in); got != c.want {
			t.Fatalf("%s(%v)=%s，应 %s", c.family, c.in, got, c.want)
		}
	}
}

// TestNormalizeStatus 状态归一：已核枚举逐值、未知值与未核枚举一律 unknown（禁涂绿）。
func TestNormalizeStatus(t *testing.T) {
	// 思科 CiscoEnvMonState（枚举全文已核）
	cisco := map[int]Level{1: LevelNormal, 2: LevelWarn, 3: LevelFault, 4: LevelFault, 5: LevelAbsent, 6: LevelFault}
	for v, want := range cisco {
		if got := NormalizeStatus("cisco", "fan_status", v); got != want {
			t.Fatalf("cisco fan_status(%d)=%s，应 %s", v, got, want)
		}
	}
	if got := NormalizeStatus("cisco", "power_status", 4); got != LevelFault {
		t.Fatalf("cisco power_status(4)=%s，应 fault", got)
	}
	if got := NormalizeStatus("cisco", "fan_status", 99); got != LevelUnknown {
		t.Fatalf("cisco fan_status(99)=%s，应 unknown（未知枚举禁涂绿）", got)
	}
	// 华为风扇/电源： 已按 oidref MIB 原文补核枚举（原「枚举未核一律 unknown」占位口径
	// 随之升级—— §10.1 协议「映射升级测试随之更新」；逐值断言见 TestHuaweiEnumVerified）。
	// 此处只保未收录枚举值禁涂绿的红线：
	if got := NormalizeStatus("huawei", "fan_status", 99); got != LevelUnknown {
		t.Fatalf("huawei fan_status(99)=%s，应 unknown（未收录枚举禁涂绿）", got)
	}
	// pending 格（华三风扇）：无真对象——恒 unknown
	if got := NormalizeStatus("h3c", "fan_status", 1); got != LevelUnknown {
		t.Fatalf("h3c fan_status(1)=%s，应 unknown", got)
	}
	// NVIDIA 标准路 RFC 3433 EntitySensorOperStatus
	for v, want := range map[int]Level{1: LevelNormal, 2: LevelWarn, 3: LevelFault} {
		if got := NormalizeStatus("nvidia", "power_status", v); got != want {
			t.Fatalf("nvidia power_status(%d)=%s，应 %s", v, got, want)
		}
	}
}

// TestNormalizePending 待实查/无对象格禁出归一读数（ErrPendingMapping 显式失败，禁静默涂绿）。
func TestNormalizePending(t *testing.T) {
	for _, tc := range []struct{ brand, family string }{
		{"h3c", "fan_status"}, {"h3c", "power_status"}, {"ruijie", "temperature"},
		{"ruijie", "fan_status"}, {"ruijie", "power_status"}, {"ruijie", "optical_rx"},
		{"nvidia", "optical_rx"},
	} {
		if _, _, err := Normalize(tc.brand, tc.family, 1); !errors.Is(err, ErrPendingMapping) {
			t.Fatalf("%s/%s 应 ErrPendingMapping，得 %v", tc.brand, tc.family, err)
		}
	}
	if _, _, err := Normalize("nobody", "cpu_util", 1); err == nil || errors.Is(err, ErrPendingMapping) {
		t.Fatalf("未知品牌应报错而非 ErrPendingMapping")
	}
}

// TestNormalizeCrossBrand 归一后同语义跨品牌可比（对照样例：两品牌同读数→同归一值同单位）。
func TestNormalizeCrossBrand(t *testing.T) {
	// 温度：华为/思科同读数 42 → 42°C
	a, b, unit, err := CompareAcrossBrands("huawei", "cisco", "temperature", 42, 42)
	if err != nil || !almostEqual(a, 42) || !almostEqual(b, 42) || unit != UnitCelsius {
		t.Fatalf("温度对照：a=%v b=%v unit=%v err=%v", a, b, unit, err)
	}
	// 光功率：华为 raw -2015（0.01dBm）与华三 raw -356（百分之一 dBm）→ -20.15/-3.56 dBm 同单位
	a, b, unit, err = CompareAcrossBrands("huawei", "h3c", "optical_rx", -2015, -356)
	if err != nil || !almostEqual(a, -20.15) || !almostEqual(b, -3.56) || unit != UnitDBm {
		t.Fatalf("光功率对照：a=%v b=%v unit=%v err=%v", a, b, unit, err)
	}
	// CPU：华为/思科 65 → 65% 同单位
	a, b, unit, err = CompareAcrossBrands("huawei", "cisco", "cpu_util", 65, 65)
	if err != nil || !almostEqual(a, 65) || !almostEqual(b, 65) || unit != UnitPercent {
		t.Fatalf("CPU 对照：a=%v b=%v unit=%v err=%v", a, b, unit, err)
	}
	// CPU：思科直读 65 与 Cumulus idle 反算 35 → 同 65% 归一口径
	a, b, unit, err = CompareAcrossBrands("cisco", "nvidia", "cpu_util", 65, 35)
	if err != nil || !almostEqual(a, 65) || !almostEqual(b, 65) || unit != UnitPercent {
		t.Fatalf("CPU 对照（idle 反算）：a=%v b=%v unit=%v err=%v", a, b, unit, err)
	}
	// pending 格对照：显式失败
	if _, _, _, err := CompareAcrossBrands("huawei", "h3c", "fan_status", 1, 1); err == nil {
		t.Fatalf("pending 格对照应报错")
	}
}

// TestThresholdCrossBrand 同阈值跨品牌：思科 81% 与 Cumulus 81%（idle=19）同判 warn。
func TestThresholdCrossBrand(t *testing.T) {
	ciscoV, _, err := Normalize("cisco", "cpu_util", 81)
	if err != nil {
		t.Fatal(err)
	}
	nvV, _, err := Normalize("nvidia", "cpu_util", 19) // idle=19 → 利用率 81
	if err != nil {
		t.Fatal(err)
	}
	if EvaluateThreshold("cpu_util", ciscoV) != LevelWarn ||
		EvaluateThreshold("cpu_util", nvV) != LevelWarn {
		t.Fatalf("两品牌 81%% 均应 warn：cisco=%v nvidia=%v", ciscoV, nvV)
	}
}

// TestPresentationPlan 两档呈现口径（2026-11-27 终版）与 19/20 分档边界。
func TestPresentationPlan(t *testing.T) {
	// 小基数（5 台）：同图多线与一 IP 一面板平铺均可，不强制聚合
	p := PresentationPlan("huawei", "cpu_util", 5)
	if p.Mode != "small" || !p.MultiLineOK || !p.PerDevicePanelsOK || p.RequiresAggregation {
		t.Fatalf("小基数计划不符：%+v", p)
	}
	// 边界：19 台仍小基数；20 台起（几十台档从严）强制聚合
	if PresentationPlan("huawei", "cpu_util", 19).Mode != "small" {
		t.Fatalf("19 台应小基数")
	}
	p = PresentationPlan("huawei", "cpu_util", 20)
	if p.Mode != "large" || !p.RequiresAggregation || !p.NeedsListDrilldown || !p.TopNEligible {
		t.Fatalf("20 台应强制聚合档：%+v", p)
	}
	p = PresentationPlan("huawei", "cpu_util", 50)
	if !p.RequiresAggregation || !p.TopNEligible || p.MultiLineOK || p.PerDevicePanelsOK {
		t.Fatalf("大基数禁全量刷屏（多线/平铺应关）：%+v", p)
	}
	// 大基数状态族：状态计数聚合 + 清单下钻，禁数值 TopN
	p = PresentationPlan("cisco", "fan_status", 50)
	if !p.StatusCountAgg || p.TopNEligible || !p.RequiresAggregation {
		t.Fatalf("状态族大基数计划不符：%+v", p)
	}
	// pending 覆盖格进计划要显形（禁涂绿）：华三风扇 50 台 → 大基数聚合档成立，
	// 但覆盖态必须显形 pending 且无数值 TopN（缺口占位呈现）
	p = PresentationPlan("h3c", "fan_status", 50)
	if p.Coverage != CovPending || p.TopNEligible || !p.RequiresAggregation || !p.NeedsListDrilldown {
		t.Fatalf("pending 格呈现计划应显形缺口且走聚合档：%+v", p)
	}
	// 大基数 TopN 排序口径：温度取 max（最热）、光功率取 min（最弱）
	if PresentationPlan("huawei", "temperature", 50).TopNOrder != "max" {
		t.Fatalf("温度 TopN 应按 max")
	}
	if PresentationPlan("huawei", "optical_rx", 50).TopNOrder != "min" {
		t.Fatalf("光功率 TopN 应按 min（最弱光优先）")
	}
}

// TestIf32FallbackPerBrand  补 ·C5（表驱动，每品牌 2 条新映射）：
// 五品牌 if_traffic 各增 ifInOctets/ifOutOctets 32 位降级条目——OID 为 ifEntry 10/16 实算值、
// 换算 rate_bps×8、注记含降级口径与 C5 标识、出处齐；64 位 HC 主口径仍居首，Normalize 行为不变。
func TestIf32FallbackPerBrand(t *testing.T) {
	cases := []struct {
		brand string
	}{
		{"huawei"}, {"h3c"}, {"cisco"}, {"ruijie"}, {"nvidia"},
	}
	for _, tc := range cases {
		oids := UnifiedOIDs(tc.brand, "if_traffic")
		if len(oids) != 4 {
			t.Fatalf("%s if_traffic unified OID 数=%d，应 4（64 位主口径 2＋32 位降级 2）", tc.brand, len(oids))
		}
		if oids[0] != oidIfHCInOctets || oids[1] != oidIfHCOutOctets {
			t.Fatalf("%s if_traffic 前两条应仍为 64 位 HC 主口径：%v", tc.brand, oids)
		}
		if oids[2] != oidIfInOctets32 || oids[3] != oidIfOutOctets32 {
			t.Fatalf("%s if_traffic 降级条目 OID 应为 .2.2.1.10/.16（seed RFC1213 实算）：%v", tc.brand, oids)
		}
		var seen32 int
		for _, m := range mappingsAll() {
			if m.Brand != tc.brand || m.Family != "if_traffic" ||
				(m.OID != oidIfInOctets32 && m.OID != oidIfOutOctets32) {
				continue
			}
			seen32++
			if m.Conv.Type != ConvRateBps || m.Conv.Scale != 8 {
				t.Fatalf("%s 降级条目 %s 换算应 rate_bps×8：%+v", tc.brand, m.OID, m.Conv)
			}
			if !strings.Contains(m.Remark, "降级") || !strings.Contains(m.Remark, "C5") {
				t.Fatalf("%s 降级条目 %s 注记缺降级/C5 标识：%s", tc.brand, m.OID, m.Remark)
			}
			if m.Source == "" || m.SourceURL == "" {
				t.Fatalf("%s 降级条目 %s 缺出处", tc.brand, m.OID)
			}
			// 换算数值样例：125000000 octets/s ×8 = 1 Gbps
			v, err := m.Conv.Apply(125000000)
			if err != nil || !almostEqual(v, 1e9) {
				t.Fatalf("%s 降级条目 %s Apply(125000000)=%v err=%v，应 1e9 bps", tc.brand, m.OID, v, err)
			}
		}
		if seen32 != 2 {
			t.Fatalf("%s 32 位降级条目数=%d，应 2", tc.brand, seen32)
		}
		// 主口径行为不变：mappingOf 仍取 HC 首条（引擎既有语义不动）
		if first, ok := mappingOf(tc.brand, "if_traffic"); !ok || first.OID != oidIfHCInOctets {
			t.Fatalf("%s mappingOf(if_traffic) 应仍取 64 位 HC 首条，得 %+v", tc.brand, first)
		}
	}
}

// TestStandardFallbacksEntState  补 ·C4：entState 三对象标准降级/对照路登记——
// OID 与 seed 实算一致（131.1.1.1.{3,5,6}）、TC 枚举注记与 seed 原文一致；
// 且只入 StandardFallbacks 目录，不进 40 格矩阵（品牌实现未核，格态不翻色）。
func TestStandardFallbacksEntState(t *testing.T) {
	fbs := StandardFallbacks()
	if len(fbs) != 3 {
		t.Fatalf("标准降级/对照对象数=%d，应 3（entStateOper/Alarm/Standby）", len(fbs))
	}
	type want struct {
		oid      string
		enumTok  string // EnumNote 必含的 seed TC 枚举片段
		unit     string
	}
	cases := map[string]want{
		"entStateOper":    {oidEntStateOper, "testing(4)", "enum(EntityOperState)"},
		"entStateAlarm":   {oidEntStateAlarm, "indeterminate(6)", "bits(EntityAlarmStatus)"},
		"entStateStandby": {oidEntStateStdby, "providingService(4)", "enum(EntityStandbyStatus)"},
	}
	seen := map[string]bool{}
	for _, fb := range fbs {
		w, ok := cases[fb.Object]
		if !ok {
			t.Fatalf("意外登记对象 %s", fb.Object)
		}
		seen[fb.Object] = true
		if fb.OID != w.oid {
			t.Fatalf("%s OID=%s，应 %s（seed RFC 4268 实算）", fb.Object, fb.OID, w.oid)
		}
		if !strings.HasPrefix(fb.OID, "1.3.6.1.2.1.131.1.1.1.") {
			t.Fatalf("%s OID 越出 entityState 弧：%s", fb.Object, fb.OID)
		}
		if fb.Family != "power_status" {
			t.Fatalf("%s 适用族=%s，应 power_status", fb.Object, fb.Family)
		}
		if fb.RawUnit != w.unit {
			t.Fatalf("%s 类型注记=%s，应 %s", fb.Object, fb.RawUnit, w.unit)
		}
		if !strings.Contains(fb.EnumNote, w.enumTok) {
			t.Fatalf("%s TC 枚举注记缺 seed 原文片段 %q：%s", fb.Object, w.enumTok, fb.EnumNote)
		}
		if !strings.Contains(fb.Note, "C4") || fb.SourceURL == "" {
			t.Fatalf("%s 缺审计条目号/出处：%s / %s", fb.Object, fb.Note, fb.SourceURL)
		}
	}
	for obj := range cases {
		if !seen[obj] {
			t.Fatalf("缺 %s 登记", obj)
		}
	}
	// 不进矩阵：任一品牌 power_status 的 unified OID 都不得出现 131.x（格态不翻色）
	for _, b := range Brands() {
		for _, oid := range UnifiedOIDs(b.Key, "power_status") {
			if strings.HasPrefix(oid, "1.3.6.1.2.1.131.") {
				t.Fatalf("%s power_status 矩阵格混入 entState OID %s（降级目录不得翻格色）", b.Key, oid)
			}
		}
	}
}

// TestHuaweiEnumVerified  补核华为风扇/电源枚举（对回  §5 注记缺口；
// 枚举 SYNTAX 原文出处 [OIDREF-HW-FAN]/[OIDREF-HW-PWR]）：
// fan normal(1)→normal、abnormal(2)→fault；power supply(1)→normal、notSupply(2)→fault、
// sleep(3)→warn（映射判断，报告留痕）、unknown(4)→unknown；未收录值禁涂绿。
func TestHuaweiEnumVerified(t *testing.T) {
	fan := map[int]Level{1: LevelNormal, 2: LevelFault}
	for v, want := range fan {
		if got := NormalizeStatus("huawei", "fan_status", v); got != want {
			t.Fatalf("huawei fan_status(%d)=%s，应 %s", v, got, want)
		}
	}
	pwr := map[int]Level{1: LevelNormal, 2: LevelFault, 3: LevelWarn, 4: LevelUnknown}
	for v, want := range pwr {
		if got := NormalizeStatus("huawei", "power_status", v); got != want {
			t.Fatalf("huawei power_status(%d)=%s，应 %s", v, got, want)
		}
	}
	if NormalizeStatus("huawei", "fan_status", 99) != LevelUnknown ||
		NormalizeStatus("huawei", "power_status", 99) != LevelUnknown {
		t.Fatalf("华为未收录枚举值应 unknown（禁涂绿）")
	}
}

// TestCoverageStats  覆盖率统计（ 三态口径 cell 级重算，补后 pin）：
// 格级三态补前补后不变（33/7/0，存疑格不硬补）；条目级 unified 53→63（每品牌 +2 条 32 位降级）；
// 华为状态族枚举已核 0→2 格。
func TestCoverageStats(t *testing.T) {
	type expect struct {
		unified, pending, noObj int
		rate                    float64
		entries, enumCells      int
	}
	want := map[string]expect{
		//        unified pending noObj rate  entries enumCells
		"huawei": {8, 0, 0, 100, 14, 2},
		"h3c":    {6, 2, 0, 75, 12, 0},
		"cisco":  {8, 0, 0, 100, 14, 2},
		"ruijie": {4, 4, 0, 50, 10, 0},
		"nvidia": {7, 1, 0, 87.5, 13, 2},
	}
	stats := CoverageStats()
	if len(stats) != 5 {
		t.Fatalf("品牌统计数=%d，应 5", len(stats))
	}
	var totalEntries int
	for _, s := range stats {
		w, ok := want[s.Brand]
		if !ok {
			t.Fatalf("意外品牌 %s", s.Brand)
		}
		if s.Cells != 8 {
			t.Fatalf("%s 格数=%d，应 8", s.Brand, s.Cells)
		}
		if s.Unified != w.unified || s.Pending != w.pending || s.NoObject != w.noObj {
			t.Fatalf("%s 三态=%d/%d/%d，应 %d/%d/%d", s.Brand, s.Unified, s.Pending, s.NoObject,
				w.unified, w.pending, w.noObj)
		}
		if !almostEqual(s.UnifiedRate, w.rate) {
			t.Fatalf("%s 格级覆盖率=%v，应 %v", s.Brand, s.UnifiedRate, w.rate)
		}
		if s.UnifiedEntries != w.entries {
			t.Fatalf("%s unified 条目数=%d，应 %d", s.Brand, s.UnifiedEntries, w.entries)
		}
		if s.EnumVerifiedCells != w.enumCells {
			t.Fatalf("%s 枚举已核格数=%d，应 %d", s.Brand, s.EnumVerifiedCells, w.enumCells)
		}
		totalEntries += s.UnifiedEntries
	}
	if totalEntries != 63 {
		t.Fatalf("全表 unified 条目总数=%d，应 63（补前 53＋本件 32 位降级 10）", totalEntries)
	}
}

// ====================  列号实算校验（对回  §6 P1）====================
//  终验 §1/§3.3 定案：TestOIDNoFabrication 只做企业号段/标准弧前缀级拦截，
// 拦不住「标准弧内多一弧」（oidEntPhySensorOp 死 OID 即在该盲区全绿通过）。
// 本节补测：按仓内 seed MIB 的 ::= { parent N } 链从根逐弧实算全程弧，与登记值逐条比对；
// 实算源不足的条目（品牌私有 MIB 文本不在 seed）单独列清单并逐项 pin——不假装验过、不猜改（红线）。

var (
	// seedKwRe 对象定义名候选：名字＋宏关键字（OBJECT IDENTIFIER/OBJECT-TYPE/MODULE-IDENTITY/
	// NOTIFICATION-TYPE/MODULE-COMPLIANCE/OBJECT-GROUP/NOTIFICATION-GROUP/AGENT-CAPABILITIES——
	// TEXTUAL-CONVENTION 不是 OID 节点，不入列）。
	seedKwRe = regexp.MustCompile(`([A-Za-z][A-Za-z0-9-]*)[ \t\r\n]+(OBJECT IDENTIFIER|OBJECT-TYPE|MODULE-IDENTITY|NOTIFICATION-TYPE|MODULE-COMPLIANCE|OBJECT-GROUP|NOTIFICATION-GROUP|AGENT-CAPABILITIES)`)
	// seedClRe OID 赋值子句 ::= { 路径 }（路径元素＝名/名(弧号)/弧号，无嵌套花括号）。
	seedClRe = regexp.MustCompile(`::=[ \t\r\n]*\{([^{}]*)\}`)
	seedNumRe   = regexp.MustCompile(`^[0-9]+$`)
	seedPathNum = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9-]*)\(([0-9]+)\)$`)
)

// seedStopNames ASN.1 子句关键字（可居行首但不是定义名）——
// 防「SYNTAX OBJECT IDENTIFIER」之类子句被误配成定义名。
var seedStopNames = map[string]bool{
	"SYNTAX": true, "MAX-ACCESS": true, "ACCESS": true, "STATUS": true,
	"DESCRIPTION": true, "INDEX": true, "AUGMENTS": true, "DEFVAL": true,
	"REFERENCE": true, "UNITS": true, "OBJECTS": true, "NOTIFICATIONS": true,
	"MANDATORY-GROUPS": true, "GROUP": true, "MODULE": true, "LAST-UPDATED": true,
	"ORGANIZATION": true, "CONTACT-INFO": true, "REVISION": true, "PRODUCT-RELEASE": true,
	"SUPPORTS": true, "INCLUDES": true, "VARIATION": true, "WRITE-SYNTAX": true,
	"MIN-ACCESS": true, "CREATION-TRACES": true,
}

// blankSeedNoise 引号串内容与 -- 注释置空（ASN.1 "" 转义识别；换行保留）。
// MIB 正文文本不影响 ::= { parent N } 实算链，置空只为防正文干扰配对。
func blankSeedNoise(src string) string {
	out := []byte(src)
	inStr := false
	for i := 0; i < len(src); i++ {
		c := src[i]
		if inStr {
			if c == '"' {
				if i+1 < len(src) && src[i+1] == '"' { // 引号转义 ""
					out[i], out[i+1] = ' ', ' '
					i++
					continue
				}
				inStr = false
				continue
			}
			if c != '\n' && c != '\r' && c < 0x80 {
				out[i] = ' '
			}
			continue
		}
		if c == '"' {
			inStr = true
			continue
		}
		if c == '-' && i+1 < len(src) && src[i+1] == '-' { // 注释至行尾
			for i < len(src) && src[i] != '\n' {
				if src[i] < 0x80 {
					out[i] = ' '
				}
				i++
			}
			continue
		}
	}
	return string(out)
}

// seedMIB seed 全量定义表：raw=名字→全部定义链（同名多链合法——跨 RFC 重声明写法不同、
// 实算值须收敛，如 internet 在 RFC1155-SMI={iso org(3) dod(6) 1} 与 SNMPv2-SMI={dod 1} 同值 1.3.6.1），
// res=名字→实算全程弧（点分十进制）。
type seedMIB struct {
	raw        map[string][][]string
	res        map[string]string
	conflicts  []string
	conflicted map[string]bool
}

func newSeedMIB() *seedMIB {
	return &seedMIB{
		raw:        map[string][][]string{},
		res:        map[string]string{"iso": "1", "ccitt": "0", "joint-iso-itu-t": "2"}, // 顶层根（ASN.1 约定）
		conflicted: map[string]bool{},
	}
}

func (m *seedMIB) addDef(name string, elems []string) {
	key := strings.Join(elems, " ")
	for _, prev := range m.raw[name] {
		if strings.Join(prev, " ") == key {
			return // 同链重复（跨文件同值同写法）
		}
	}
	m.raw[name] = append(m.raw[name], elems)
}

// evalChain 只按已收敛值实算一条链（未收敛依赖→失败，交给下一轮不动点）。
func (m *seedMIB) evalChain(elems []string) (string, bool) {
	var parts []string
	for _, e := range elems {
		switch {
		case seedNumRe.MatchString(e): // 纯弧号
			parts = append(parts, e)
		case seedPathNum.MatchString(e): // 名(弧号)——路径内联弧号（如 org(3) dod(6)）
			parts = append(parts, seedPathNum.FindStringSubmatch(e)[2])
		default: // 父名——用已收敛实算值
			v, ok := m.res[e]
			if !ok {
				return "", false
			}
			parts = append(parts, strings.Split(v, ".")...)
		}
	}
	return strings.Join(parts, "."), true
}

// resolveAll 不动点实算全部定义链：每轮用已收敛值实算未收敛名，直到无进展。
// 同名多链实算值不一致＝冲突（解析面异常，测试面直接红）；实算不出的名留空（required 名在测试面显式断言）。
func (m *seedMIB) resolveAll() {
	for changed := true; changed; {
		changed = false
		for name, chains := range m.raw {
			if _, done := m.res[name]; done || m.conflicted[name] {
				continue
			}
			for _, chain := range chains {
				v, ok := m.evalChain(chain)
				if !ok {
					continue
				}
				if cur, done := m.res[name]; done && cur != v {
					m.conflicts = append(m.conflicts, fmt.Sprintf("%s: 实算多值 %s vs %s", name, cur, v))
					m.conflicted[name] = true
					changed = true
					break
				}
				m.res[name] = v
				changed = true
			}
		}
	}
}

// loadSeedMIB 读 seed/mibs 全部 MIB 文本，抽取 ::= { parent N } 定义链并实算。
// 每文件独立配对（子句与其前最近一个定义名候选成对；子句关键字剔除后取末位）。
func loadSeedMIB(t *testing.T, dir string) *seedMIB {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("seed MIB 目录不可读 %s：%v——列号实算环境缺失，拒绝假验", dir, err)
	}
	m := newSeedMIB()
	for _, ent := range entries {
		fn := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(strings.ToLower(fn), ".txt") || strings.EqualFold(fn, "README.md") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, fn))
		if err != nil {
			t.Fatalf("seed 文件不可读 %s：%v", fn, err)
		}
		clean := blankSeedNoise(string(b))
		type kwTok struct {
			name string
			end  int
		}
		var kws []kwTok
		for _, loc := range seedKwRe.FindAllStringSubmatchIndex(clean, -1) {
			nm := clean[loc[2]:loc[3]]
			if seedStopNames[nm] {
				continue
			}
			kws = append(kws, kwTok{name: nm, end: loc[1]})
		}
		prevEnd := 0
		for _, loc := range seedClRe.FindAllStringSubmatchIndex(clean, -1) {
			def := ""
			for _, kw := range kws {
				if kw.end <= loc[0] && kw.end > prevEnd {
					def = kw.name // 该子句前最近（子句间）的定义名候选
				}
			}
			prevEnd = loc[1]
			if def == "" {
				continue
			}
			m.addDef(def, strings.Fields(clean[loc[2]:loc[3]]))
		}
	}
	m.resolveAll()
	return m
}

// seedRecomputeCases 标准路登记常量 ↔ seed 实算（12 条，全程弧；want 引用登记常量——
// 登记值与 seed 实算不一致即红，列尾号与弧数都须对上）。
// 链路行号留痕（报告 §2 逐链实算表）：RFC1155-SMI.txt:12/:16（internet/mgmt 根链）；
// IF-MIB.txt:44/:46/:539/:549/:683/:747；RFC1213-MIB.txt:15/:39/:197/:208/:411/:443/:453/:472/:508/:517；
// ENTITY-SENSOR-MIB.txt:57/:60/:269/:287/:360；ENTITY-STATE-MIB.txt:50/:54/:68/:77/:172/:220/:233。
var seedRecomputeCases = []struct {
	name  string // MIB 对象名（与 Mapping.Object/StandardFallback.Object 干名一致）
	file  string // seed 实算源
	chain string // ::= 链留痕（与解析器互为印证）
	want  string // 登记常量（引用 mappings.go 当前登记值）
}{
	{"ifHCInOctets", "IF-MIB.txt", "mib-2 31→ifMIBObjects 1→ifXTable 1→ifXEntry 6", oidIfHCInOctets},
	{"ifHCOutOctets", "IF-MIB.txt", "mib-2 31→ifMIBObjects 1→ifXTable 1→ifXEntry 10", oidIfHCOutOctets},
	{"ifInOctets", "RFC1213-MIB.txt", "mib-2 2→ifTable 2→ifEntry 10", oidIfInOctets32},
	{"ifOutOctets", "RFC1213-MIB.txt", "mib-2 2→ifTable 2→ifEntry 16", oidIfOutOctets32},
	{"ifInErrors", "RFC1213-MIB.txt", "mib-2 2→ifTable 2→ifEntry 14", oidIfInErrors},
	{"ifInDiscards", "RFC1213-MIB.txt", "mib-2 2→ifTable 2→ifEntry 13", oidIfInDiscards},
	{"ifOutDiscards", "RFC1213-MIB.txt", "mib-2 2→ifTable 2→ifEntry 19", oidIfOutDiscards},
	{"ifOutErrors", "RFC1213-MIB.txt", "mib-2 2→ifTable 2→ifEntry 20", oidIfOutErrors},
	{"entPhySensorOperStatus", "ENTITY-SENSOR-MIB.txt", "mib-2 99→entitySensorObjects 1→entPhySensorTable 1→entPhySensorEntry 5", oidEntPhySensorOp},
	{"entStateOper", "ENTITY-STATE-MIB.txt", "mib-2 131→entStateObjects 1→entStateTable 1→entStateEntry 3", oidEntStateOper},
	{"entStateAlarm", "ENTITY-STATE-MIB.txt", "mib-2 131→entStateObjects 1→entStateTable 1→entStateEntry 5", oidEntStateAlarm},
	{"entStateStandby", "ENTITY-STATE-MIB.txt", "mib-2 131→entStateObjects 1→entStateTable 1→entStateEntry 6", oidEntStateStdby},
}

// seedUnverifiedWant 实算源不足清单（22 条目/22 唯一值）：对象所属品牌私有 MIB 文本不在仓内 seed，
// 本测试不实算、不判对错（其登记依据仍以建件期外部公开文本为准，见映射表 Source/SourceURL）。
// 新增登记 OID 必须显式进本清单或补 seed 文本＋实算——禁静默漏验（逐项 pin）。
var seedUnverifiedWant = []string{
	"1.3.6.1.4.1.2021.11.11",          // nvidia cpu_util ssCpuIdle（UCD-SNMP-MIB 不在 seed）
	"1.3.6.1.4.1.2021.4.5",            // nvidia mem_util memTotalReal（UCD-SNMP-MIB 不在 seed）
	"1.3.6.1.4.1.33049.2.1.1.6.1.1.4", // nvidia temperature tempSensor（MELLANOX-MIB-2 不在 seed）
	"1.3.6.1.4.1.2011.5.25.31.1.1.1.1.5",  // huawei cpu_util hwEntityCpuUsage（HUAWEI-ENTITY-EXTENT-MIB 不在 seed）
	"1.3.6.1.4.1.2011.5.25.31.1.1.1.1.7",  // huawei mem_util hwEntityMemUsage
	"1.3.6.1.4.1.2011.5.25.31.1.1.1.1.11", // huawei temperature hwEntityTemperature
	"1.3.6.1.4.1.2011.5.25.31.1.1.10.1.7", // huawei fan_status hwEntityFanState
	"1.3.6.1.4.1.2011.5.25.31.1.1.18.1.6", // huawei power_status hwEntityPwrState
	"1.3.6.1.4.1.2011.5.25.31.1.1.3.1.8",  // huawei optical_rx hwEntityOpticalRxPower
	"1.3.6.1.4.1.2011.5.25.31.1.1.3.1.20", // families optical_rx DeviceThresholdOID（hwEntityOpticalRxLowWarnThreshold）
	"1.3.6.1.4.1.25506.2.6.1.1.1.1.6",     // h3c cpu_util hh3cEntityExtCpuUsage（HH3C-ENTITY-EXT-MIB 不在 seed）
	"1.3.6.1.4.1.25506.2.6.1.1.1.1.8",     // h3c mem_util hh3cEntityExtMemUsage
	"1.3.6.1.4.1.25506.2.6.1.1.1.1.12",    // h3c temperature hh3cEntityExtTemperature
	"1.3.6.1.4.1.25506.2.70.1.1.1.12",     // h3c optical_rx hh3cTransceiverCurRXPower（HH3C-TRANSCEIVER-INFO-MIB 不在 seed）
	"1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1",  // ruijie mem_util（RGOS 私有；[] 已按 LibreNMS 原文 RUIJIE-MEMORY-MIB 复核=ruijieMemoryPoolUtilizationEntry，seed 未纳入仍 pin）
	"1.3.6.1.4.1.4881.1.1.10.2.36.1.1",    // ruijie cpu_util（RGOS 私有；[] 已按 LibreNMS 原文 RUIJIE-PROCESS-MIB 复核=ruijieCpuGeneralMibsGroup，seed 未纳入仍 pin）
	"1.3.6.1.4.1.9.9.109.1.1.1.1.7",       // cisco cpu_util cpmCPUTotal1minRev（CISCO-PROCESS-MIB 不在 seed）
	"1.3.6.1.4.1.9.9.13.1.3.1.3",          // cisco temperature ciscoEnvMonTemperatureStatusValue（CISCO-ENVMON-MIB 不在 seed）
	"1.3.6.1.4.1.9.9.13.1.4.1.3",          // cisco fan_status ciscoEnvMonFanState
	"1.3.6.1.4.1.9.9.13.1.5.1.3",          // cisco power_status ciscoEnvMonSupplyState
	"1.3.6.1.4.1.9.9.48.1.1.1.5",          // cisco mem_util ciscoMemoryPoolUsed（CISCO-MEMORY-POOL-MIB 不在 seed）
	"1.3.6.1.4.1.9.9.91.1.1.1.1.4",        // cisco optical_rx entSensorValue（CISCO-ENTITY-SENSOR-MIB 不在 seed）
}

// TestOIDColumnRecompute 列号实算校验：
//   ① 常量级：标准路 12 对象按 seed ::= 链从根逐弧实算全程弧，与 mappings.go 登记常量逐条比对；
//   ② 条目级：mibsem 全部已登记 OID（矩阵 unified 条目＋StandardFallbacks 目录＋族 DeviceThresholdOID）
//      扫表——对象名在 seed 可实算者逐条比对；实算源不足者列清单逐项 pin（不假装验过）。
func TestOIDColumnRecompute(t *testing.T) {
	db := loadSeedMIB(t, filepath.Join("..", "..", "..", "seed", "mibs"))
	if len(db.conflicts) > 0 {
		t.Fatalf("seed MIB 同名定义冲突（解析面异常，拒绝实算）：%s", strings.Join(db.conflicts, "；"))
	}

	// ① 常量级：seed 实算 == 登记常量（全程弧逐段比对）
	for _, c := range seedRecomputeCases {
		got, ok := db.res[c.name]
		if !ok {
			t.Fatalf("seed 实算不出 %s（源=%s）——解析面缺陷或 seed 缺文，拒绝假验", c.name, c.file)
		}
		if got != c.want {
			t.Fatalf("%s seed 实算=%s，登记=%s（%s：{%s} 链）——列尾号或弧数不符，禁登记死 OID", c.name, got, c.want, c.file, c.chain)
		}
	}

	// ② 条目级扫全表：矩阵 unified＋StandardFallbacks＋族 DeviceThresholdOID
	verified := 0
	verifiedVals := map[string]bool{}
	unverified := 0
	unverifiedVals := map[string]string{} // OID→代表条目（唯一值清单）
	for _, m := range mappingsAll() {
		if m.Coverage != CovUnified || m.OID == "" {
			continue // pending/no_object 格无登记 OID，不入实算面
		}
		if got, ok := db.res[m.Object]; ok && got != "" {
			if got != m.OID {
				t.Fatalf("%s/%s %s seed 实算=%s，登记=%s——列尾号或弧数不符", m.Brand, m.Family, m.Object, got, m.OID)
			}
			verified++
			verifiedVals[m.OID] = true
			continue
		}
		unverified++
		if _, seen := unverifiedVals[m.OID]; !seen {
			unverifiedVals[m.OID] = m.Brand + "/" + m.Family + " " + m.Object
		}
	}
	for _, fb := range standardFallbacks {
		if got, ok := db.res[fb.Object]; ok && got != "" {
			if got != fb.OID {
				t.Fatalf("目录 %s seed 实算=%s，登记=%s——列尾号或弧数不符", fb.Object, got, fb.OID)
			}
			verified++
			verifiedVals[fb.OID] = true
		}
	}
	for _, f := range Families() {
		if oid := f.Threshold.DeviceThresholdOID; oid != "" {
			unverified++
			unverifiedVals[oid] = f.Key + " DeviceThresholdOID（阈值对象，seed 无该 MIB 文本）"
		}
	}

	// ③ 覆盖口径 pin（63 矩阵条目＋3 目录条目＋1 族阈值对象＝67 登记 OID 行）：
	//    实算覆盖 45 行/12 唯一值；实算源不足 22 行/22 唯一值；未验清单逐项比对，禁漂移。
	if verified != 45 {
		t.Fatalf("seed 实算覆盖条目=%d，应 45（矩阵 if 40＋sensor 2＋entState 目录 3）——实算面漂移，逐条排查", verified)
	}
	if unverified != 22 {
		t.Fatalf("实算源不足条目=%d，应 22（品牌私有 21＋族 DeviceThresholdOID 1）——新登记 OID 须显式入清单或补 seed", unverified)
	}
	if len(verifiedVals) != 12 {
		t.Fatalf("实算覆盖唯一 OID 值=%d，应 12（if 8＋entPhySensor 1＋entState 3）", len(verifiedVals))
	}
	gotList := make([]string, 0, len(unverifiedVals))
	for oid := range unverifiedVals {
		gotList = append(gotList, oid)
	}
	sort.Strings(gotList)
	wantList := append([]string(nil), seedUnverifiedWant...)
	sort.Strings(wantList)
	if strings.Join(gotList, "\n") != strings.Join(wantList, "\n") {
		t.Fatalf("实算源不足清单漂移（红线：登记 OID 不许静默漏验）——\ngot=%v\nwant=%v", gotList, wantList)
	}
	for _, oid := range gotList {
		t.Logf("UNVERIFIED|%s|%s（实算源不足：品牌私有 MIB 文本不在 seed，只列清单不判定）", oid, unverifiedVals[oid])
	}
	t.Logf("RECOMPUTE|entries_total=%d|verified_entries=%d|verified_unique=%d|unverified_entries=%d|unverified_unique=%d",
		verified+unverified, verified, len(verifiedVals), unverified, len(unverifiedVals))
}

// ucd_mem_ratio__test.go ——  UCD 内存使用率复合编目钉值与生成式测试。
//
// 原文钉值依据：UCD-SNMP-MIB.txt（net-snmp 发行随附原文，仓内随附解析集
// 内部台账，1679 行）：
//   行106       ucdavis MODULE-IDENTITY ::= { enterprises 2021 }
//   行429       memory OBJECT IDENTIFIER ::= { ucdavis 4 }
//   行465-473   memTotalReal = { memory 5 } = 1.3.6.1.4.1.2021.4.5（SYNTAX Integer32，UNITS "kB"）
//   行475-483   memAvailReal = { memory 6 } = 1.3.6.1.4.1.2021.4.6（SYNTAX Integer32，UNITS "kB"）
//
// 覆盖：①编目钉值（两操作数 OID 逐字钉原文值＋复合条目锚/形态/单位/操作数登记）；
// ②生成式（发射式逐字、除零保护段对象与位置、单位、无 NaN/Inf、双操作数同选择子）；
// ③操作数隐藏拒绝与探活集（与 P1-7/ 口径同源）；④真实编目表自检全绿
// （ 复合机制回归共存——既有 ratio 测试零触碰，本文件全为新增件）。
package panelgen

import (
	"strings"
	"testing"
)

// findMapping 按符号名取真实编目条目（非夹具——钉生产编目本体）。
func findMapping(t *testing.T, symbol string) *Mapping {
	t.Helper()
	for i := range Mappings {
		if Mappings[i].Symbol == symbol {
			return &Mappings[i]
		}
	}
	t.Fatalf("编目缺条目 %s", symbol)
	return nil
}

// TestUCDMemRatioCatalogPin 编目钉值：两操作数 OID 逐字钉原文值（行465-473/行475-483），
// 复合条目 OID 锚钉 memory 组节点（行429）、形态/语义名/单位/操作数登记钉同类百分比编目既有写法。
func TestUCDMemRatioCatalogPin(t *testing.T) {
	total := findMapping(t, "memTotalReal")
	avail := findMapping(t, "memAvailReal")
	comp := findMapping(t, "memRealUsedPct")

	// 操作数：OID 逐字钉原文弧 {ucdavis 4}.{memory 5/6}＝1.3.6.1.4.1.2021.4.5/.6
	if total.OID != "1.3.6.1.4.1.2021.4.5" {
		t.Fatalf("memTotalReal OID 须逐字钉原文 {memory 5}＝1.3.6.1.4.1.2021.4.5，got %s", total.OID)
	}
	if avail.OID != "1.3.6.1.4.1.2021.4.6" {
		t.Fatalf("memAvailReal OID 须逐字钉原文 {memory 6}＝1.3.6.1.4.1.2021.4.6，got %s", avail.OID)
	}
	for _, m := range []*Mapping{total, avail, comp} {
		if m.MIB != "UCD-SNMP-MIB" {
			t.Fatalf("%s 所属 MIB 须为 UCD-SNMP-MIB，got %s", m.Symbol, m.MIB)
		}
		if !m.Verified {
			t.Fatalf("%s 应按  官方原文逐弧实算口径翻 true", m.Symbol)
		}
	}
	// 操作数 SYNTAX Integer32（原文行466/476）＋仅作计算依赖（Hidden）
	if total.Syntax != "Integer32" || avail.Syntax != "Integer32" {
		t.Fatalf("操作数 SYNTAX 须钉原文 Integer32，got %s/%s", total.Syntax, avail.Syntax)
	}
	if !total.Hidden || !avail.Hidden {
		t.Fatalf("两操作数须 Hidden 仅作计算依赖，got total.Hidden=%v avail.Hidden=%v", total.Hidden, avail.Hidden)
	}
	// 复合条目：diff_ratio 形态、OID 锚＝memory 组节点（行429）、操作数登记、单位/语义名既有写法
	if comp.Kind != KindDiffRatioPct {
		t.Fatalf("复合条目形态须为 diff_ratio_pct，got %s", comp.Kind)
	}
	if comp.OID != "1.3.6.1.4.1.2021.4" {
		t.Fatalf("复合条目 OID 锚须为 memory ::= { ucdavis 4 }＝1.3.6.1.4.1.2021.4（行429），got %s", comp.OID)
	}
	if comp.RatioNumerator != "memTotalReal" {
		t.Fatalf("总量操作数须为 memTotalReal，got %s", comp.RatioNumerator)
	}
	if comp.RatioPeer != "memAvailReal" {
		t.Fatalf("扣除项操作数须为 memAvailReal，got %s", comp.RatioPeer)
	}
	if comp.Unit != "percent" {
		t.Fatalf("单位须钉同类百分比编目既有写法 percent，got %s", comp.Unit)
	}
	if comp.Title != "内存使用率" {
		t.Fatalf("语义名须钉同类百分比编目既有写法「内存使用率」，got %s", comp.Title)
	}
	if comp.IndexLabel != "" {
		t.Fatalf("标量双对象无索引标签，IndexLabel 应为空，got %q", comp.IndexLabel)
	}
	// 操作数在册（ValidateTable 前提；操作数须标注 kB 单位——原文 UNITS 'kB' 留痕）
	if _, ok := bySymbol[comp.RatioNumerator]; !ok {
		t.Fatalf("总量操作数 %s 未在册", comp.RatioNumerator)
	}
	if _, ok := bySymbol[comp.RatioPeer]; !ok {
		t.Fatalf("扣除项操作数 %s 未在册", comp.RatioPeer)
	}
	if total.Unit != "kB" || avail.Unit != "kB" {
		t.Fatalf("操作数单位须照录原文 UNITS 'kB'，got %s/%s", total.Unit, avail.Unit)
	}
}

// TestUCDMemRatioGeneration 生成式：发射式逐字钉（ 机制），除零保护段在尾部且
// 保护对象正是差值比分母（=总量操作数 memTotalReal）。
func TestUCDMemRatioGeneration(t *testing.T) {
	spec, err := BuildPanel("memRealUsedPct", 12, 120)
	if err != nil {
		t.Fatalf("memRealUsedPct 生成失败: %v", err)
	}
	want := `((memTotalReal{device_id="12"} - memAvailReal{device_id="12"}) / memTotalReal{device_id="12"} * 100) and (memTotalReal{device_id="12"} > 0)`
	if spec.PromQL != want {
		t.Fatalf("memRealUsedPct 发射式不符:\n got %s\nwant %s", spec.PromQL, want)
	}
	if spec.Unit != "percent" {
		t.Fatalf("面板单位须为 percent，got %s", spec.Unit)
	}
	if spec.OID != "1.3.6.1.4.1.2021.4" {
		t.Fatalf("面板 OID 须为锚 1.3.6.1.4.1.2021.4，got %s", spec.OID)
	}
	if spec.Kind != KindDiffRatioPct {
		t.Fatalf("面板形态须为 diff_ratio_pct，got %s", spec.Kind)
	}
	// 除零保护：memTotalReal=0 的序列经 and (memTotalReal > 0) 过滤为无数据，
	// 不出 NaN/Inf（ 口径）——保护段位置与对象双钉。
	if !strings.HasSuffix(spec.PromQL, `and (memTotalReal{device_id="12"} > 0)`) {
		t.Fatalf("发射式尾部须为总量除零保护段: %s", spec.PromQL)
	}
	if strings.Contains(spec.PromQL, `memAvailReal{device_id="12"} > 0`) {
		t.Fatalf("除零保护对象错钉扣除项（分母是总量）: %s", spec.PromQL)
	}
	if strings.Contains(spec.PromQL, "NaN") || strings.Contains(spec.PromQL, "Inf") {
		t.Fatalf("发射式不得出现 NaN/Inf 字面: %s", spec.PromQL)
	}
	// 双操作数同选择子（同标签集前提由构造保证， ④标签一致性口径）
	if !strings.Contains(spec.PromQL, `memTotalReal{device_id="12"}`) ||
		!strings.Contains(spec.PromQL, `memAvailReal{device_id="12"}`) {
		t.Fatalf("双操作数须同选择子发射: %s", spec.PromQL)
	}
}

// TestUCDMemRatioOperandsHidden 操作数隐藏拒绝（不单独出图）＋复合条目探活集＝两操作数。
func TestUCDMemRatioOperandsHidden(t *testing.T) {
	for _, sym := range []string{"memTotalReal", "memAvailReal"} {
		if _, err := BuildPanel(sym, 12, 120); err == nil || !strings.Contains(err.Error(), "不单独生成面板") {
			t.Fatalf("操作数 %s 应拒绝单独生成，got %v", sym, err)
		}
	}
	comp := findMapping(t, "memRealUsedPct")
	probes := comp.ProbeSymbols()
	if len(probes) != 2 || probes[0] != "memTotalReal" || probes[1] != "memAvailReal" {
		t.Fatalf("diff_ratio 探活集应为 [memTotalReal memAvailReal]，实得 %v", probes)
	}
}

// TestUCDMemRatioTableSelfCheck 真实编目表自检（含新三件）全绿——与既有测试共用
// ValidateTable 同一判据，保证  复合机制回归共存（既有 ratio 测试零触碰）。
func TestUCDMemRatioTableSelfCheck(t *testing.T) {
	if err := ValidateTable(); err != nil {
		t.Fatalf("映射表自检失败：%v", err)
	}
	//  既有 diff_ratio 夹具机制回归共存：真实表基础上叠加  三件夹具仍须全绿。
	fTotal, fPart, entry := diffFixtures()
	withFixtureMappings(t, fTotal, fPart, entry)
	if err := ValidateTable(); err != nil {
		t.Fatalf("夹具叠加真实编目后自检应通过: %v", err)
	}
}

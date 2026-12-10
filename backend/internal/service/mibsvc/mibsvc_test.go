// mibsvc_test.go —— 三项编译校验单测（T7 验收核心：残缺 MIB → 校验未过 + 精确明细）+
// OID 树构建样例（INDEX 逐段/枚举值域）+ 预设种子全绿。
package mibsvc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const seedDir = "../../../seed/mibs"

// brokenMib 三类残缺样例：①语法断（缺 END 前括号失衡）②IMPORTS 断链（符号不存在于被导入模块）③TC 缺失（SYNTAX 引用未定义类型）。
const syntaxBroken = `TEST-SYNTAX-BROKEN DEFINITIONS ::= BEGIN
IMPORTS TimeTicks FROM SNMPv2-SMI;

testObject OBJECT-TYPE
    SYNTAX TimeTicks
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "syntax broken: missing END closing sequence"
::= { test 1 }`

const importsBroken = `TEST-IMPORTS-BROKEN DEFINITIONS ::= BEGIN
IMPORTS nonexistentSymbol FROM SNMPv2-SMI;

testObject OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "imports broken"
::= { test 1 }

END`

const tcBroken = `TEST-TC-BROKEN DEFINITIONS ::= BEGIN
IMPORTS Integer32 FROM SNMPv2-SMI;

testObject OBJECT-TYPE
    SYNTAX NoSuchTextualConvention
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "tc broken"
::= { test 1 }

END`

const goodTiny = `TEST-GOOD DEFINITIONS ::= BEGIN
IMPORTS Integer32, OBJECT-TYPE, mib-2 FROM SNMPv2-SMI;

testGood OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "tiny good mib"
::= { mib-2 999 }

END`

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCompileBrokenMibs(t *testing.T) {
	svc := New(seedDir)
	t.Run("语法断到行", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "TEST-SYNTAX-BROKEN.txt", syntaxBroken)
		rep := svc.Compile(dir)
		if rep.Verified {
			t.Fatal("语法残缺应校验未过")
		}
		found := false
		for _, e := range rep.Errors {
			if e.Check == "syntax" && e.File == "TEST-SYNTAX-BROKEN.txt" {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺语法失败明细（check=syntax 到文件），got %+v", rep.Errors)
		}
	})
	t.Run("IMPORTS 断链点名符号与模块", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "TEST-IMPORTS-BROKEN.txt", importsBroken)
		rep := svc.Compile(dir)
		if rep.Verified {
			t.Fatal("IMPORTS 断链应校验未过")
		}
		found := false
		for _, e := range rep.Errors {
			if e.Check == "imports" && e.Symbol == "nonexistentSymbol" && e.Module == "SNMPv2-SMI" && e.Line >= 1 {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺 IMPORTS 明细（符号+模块+行），got %+v", rep.Errors)
		}
	})
	t.Run("TC 缺失点名对象", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "TEST-TC-BROKEN.txt", tcBroken)
		rep := svc.Compile(dir)
		if rep.Verified {
			t.Fatal("TC 缺失应校验未过")
		}
		found := false
		for _, e := range rep.Errors {
			if e.Check == "objects" && e.Symbol == "testObject" {
				found = true
			}
		}
		if !found {
			t.Fatalf("缺 TC 缺失明细（objects 点名对象），got %+v", rep.Errors)
		}
	})
	t.Run("干净小 MIB 过三项", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, dir, "TEST-GOOD.txt", goodTiny)
		rep := svc.Compile(dir)
		if !rep.Verified {
			t.Fatalf("干净 MIB 应全过，got %+v", rep.Errors)
		}
		if len(rep.Modules) != 1 || rep.Modules[0] != "TEST-GOOD" {
			t.Fatalf("模块名应登记 TEST-GOOD，got %v", rep.Modules)
		}
		if rep.OIDCount < 1 {
			t.Fatalf("对象数应 ≥1，got %d", rep.OIDCount)
		}
		// 文件名 discipline：已改名 <MODULE>.txt
		if _, err := os.Stat(filepath.Join(dir, "TEST-GOOD.txt")); err != nil {
			t.Fatalf("文件应已按模块名改名: %v", err)
		}
	})
}

// TestPresetSeedMibsCompile 预设种子编译校验（定版点 3 + T7 增补 + change-017 销账口径）：
// 基础 SMI/TC 补齐后其余模块全部三项通过；仍缺文本的两个模块（RFC-1212/LLDP-MIB，见 seed/mibs/README.md
// 缺口登记）的 import 断链逐条点名——断言失败明细只落在已登记缺口上（禁新缺口混入）。
// IANA-ENTITY-MIB 已随 change-017 补齐（seed/mibs/README.md「change-017 增补」节），documentedGaps 相应条目销账：
// ENTITY 家族（ENTITY-MIB/ENTITY-SENSOR-MIB/ENTITY-STATE-MIB/ENTITY-STATE-TC-MIB）断链闭环、全绿可解析。
// smiParserLimitations gosmi v0.4.4 解析器局限白名单（符号@模块；README「gosmi 解析器局限」节同步登记）。
var smiParserLimitations = map[string]bool{
	"NetworkAddress@RFC1155-SMI": true, // [APPLICATION 0] IMPLICIT OCTET STRING 标签类型
	"ObjectSyntax@SNMPv2-SMI":    true, // CHOICE 构造
}

func TestPresetSeedMibsCompile(t *testing.T) {
	svc := New(seedDir)
	names, err := svc.PresetModules()
	if err != nil || len(names) == 0 {
		t.Fatalf("预设种子模块清单失败: %v", err)
	}
	if !strings.Contains(strings.Join(names, ","), "IF-MIB") {
		t.Fatalf("IF-MIB 应在种子清单内，got %v", names)
	}
	// 逐文件独立编译（包语义=一个包一个校验单元；种子目录是多模块合集，逐份判 green/gap）
	// 已登记文本缺口（README「仍缺」节）：断链只许指向这三处
	documentedGaps := map[string]bool{"RFC-1212": true, "LLDP-MIB": true} // IANA-ENTITY-MIB 已补齐销账（change-017）
	files, err2 := mibFiles(seedDir)
	if err2 != nil || len(files) == 0 {
		t.Fatalf("种子文件枚举失败: %v", err2)
	}
	green := map[string]bool{}
	for _, f := range files {
		tmp := t.TempDir()
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, filepath.Base(f)), b, 0o644); err != nil {
			t.Fatal(err)
		}
		rep := svc.Compile(tmp)
		for _, e := range rep.Errors {
			okGap := e.Check == "imports" && documentedGaps[e.Module]
			// gosmi 解析器局限（README 已登记）：SMIv1/v2 基础模块的 ASN.1 构造（[APPLICATION n] 标签/CHOICE）
			// gosmi v0.4.4 不解析——符号白名单逐条登记，新符号出现即测试失败逼登记
			okLimit := e.Check == "imports" && smiParserLimitations[e.Symbol+"@"+e.Module]
			if !okGap && !okLimit {
				t.Fatalf("%s 出现未登记缺口：%+v（若为新缺口须先在 seed/mibs/README.md 登记再同步本测试）", filepath.Base(f), e)
			}
		}
		if rep.Verified {
			for _, m := range rep.Modules {
				green[m] = true
			}
		}
	}
	// 可解析模块 ≥17（16 份既有 + IANA-ENTITY-MIB 补齐 + ENTITY-MIB 断链修复；RFC1213-MIB 仍因 RFC-1212 缺口受损）
	if len(green) < 17 {
		t.Fatalf("可解析种子模块应 ≥15，got %d: %v", len(green), green)
	}
	for _, want := range []string{"IF-MIB", "SNMPv2-SMI", "SNMPv2-TC", "SNMPv2-MIB", "HCNUM-TC", "UPS-MIB",
		"ENTITY-MIB", "ENTITY-SENSOR-MIB", "ENTITY-STATE-MIB", "ENTITY-STATE-TC-MIB", "IANA-ENTITY-MIB"} {
		if !green[want] {
			t.Fatalf("模块 %s 应在可解析清单内（ENTITY 家族随 IANA-ENTITY-MIB 补齐全绿），got %v", want, green)
		}
	}
}

// choiceUnresolved SYNTAX 指向包内不存在的类型名——③ 点名不放行（防 CHOICE 放行误扩）。
const choiceUnresolved = `TEST-CHOICE-UNRESOLVED DEFINITIONS ::= BEGIN
IMPORTS Integer32, OBJECT-TYPE, mib-2 FROM SNMPv2-SMI;

testChoiceUnresolved OBJECT-TYPE
    SYNTAX NoSuchChoiceType
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "syntax names a type absent from the package"
::= { mib-2 998 }

END`

// TestCompileChoiceSyntaxColumn  实测回归：gosmi 加载器不注册 CHOICE 类型
// （RFC1155-SMI NetworkAddress 实测 GetNode/GetType 均查无，README「gosmi 解析器局限」在案），
// SMIv1 列（RFC1213 atNetAddress SYNTAX NetworkAddress）节点 Type 为空曾被误点名
// 「类型不可解析」→ 含 SMIv1 文本的 zip 品牌包整包误拒（live 证据：19 份标准 MIB 包仅此一错被 422）。
// 修复口径：声明 SYNTAX 名为包内可解析 CHOICE 类型时放行（AST 层已定义，OID 语义在位）；
// 包内查无的 CHOICE 名仍如实点名。
func TestCompileChoiceSyntaxColumn(t *testing.T) {
	svc := New(seedDir)
	dir := t.TempDir()
	for _, f := range []string{"RFC1155-SMI.txt", "RFC1213-MIB.txt", "SNMPv2-SMI.txt"} {
		b, err := os.ReadFile(filepath.Join(seedDir, f))
		if err != nil {
			t.Fatalf("read seed %s: %v", f, err)
		}
		writeFile(t, dir, f, string(b))
	}
	rep := svc.Compile(dir)
	if !rep.Verified {
		t.Fatalf("SMIv1 CHOICE 列包应校验通过（atNetAddress 放行），got errs: %+v", rep.Errors)
	}
	if rep.OIDCount == 0 {
		t.Fatal("RFC1213-MIB 应产出 OID 计数")
	}
	// 防误放行：SYNTAX 指向包内不存在的 CHOICE 名仍点名
	dir2 := t.TempDir()
	writeFile(t, dir2, "TEST-CHOICE-UNRESOLVED.txt", choiceUnresolved)
	rep2 := svc.Compile(dir2)
	if rep2.Verified {
		t.Fatal("SYNTAX 指向包内不存在类型应校验未过")
	}
	found := false
	for _, e := range rep2.Errors {
		if e.Check == "objects" && e.Symbol == "testChoiceUnresolved" {
			found = true
		}
	}
	if !found {
		t.Fatalf("应点名 testChoiceUnresolved 类型不可解析，got %+v", rep2.Errors)
	}
}

// TestBuildTreeIFMib 树构建样例：INDEX 逐段（ifTable→ifEntry INDEX[ifIndex]）+ 枚举值域（ifOperStatus）。
func TestBuildTreeIFMib(t *testing.T) {
	svc := New(seedDir)
	indexInfo := svc.ParseIndexInfo(seedDir)
	cols, ok := indexInfo["ifEntry"]
	if !ok {
		t.Fatalf("ifEntry INDEX 未提取，got %d 行记录", len(indexInfo))
	}
	if len(cols) != 1 || cols[0].Name != "ifIndex" || cols[0].Implied {
		t.Fatalf("ifTable INDEX 应为单段 ifIndex 非 IMPLIED，got %+v", cols)
	}
	nodes, ok, err := svc.BuildModuleTree("IF-MIB", indexInfo)
	if err != nil || !ok {
		t.Fatalf("IF-MIB 建树失败: %v", err)
	}
	byName := map[string]TreeNode{}
	for _, n := range nodes {
		byName[n.Name] = n
	}
	ifAdmin, ok := byName["ifAdminStatus"]
	if !ok {
		t.Fatal("树中应有 ifAdminStatus")
	}
	if len(ifAdmin.Enum) != 3 {
		t.Fatalf("ifAdminStatus 枚举应 3 值，got %v", ifAdmin.Enum)
	}
	if ifAdmin.Enum[1] != "up" || ifAdmin.Enum[2] != "down" {
		t.Fatalf("枚举值域不符: %v", ifAdmin.Enum)
	}
	ifHC, ok := byName["ifHCInOctets"]
	if !ok || ifHC.Kind != "column" || !strings.Contains(ifHC.Syntax, "Counter64") {
		t.Fatalf("ifHCInOctets 应为 Counter64 列，got %+v", ifHC)
	}
	if ifTable, ok := byName["ifTable"]; !ok || ifTable.Kind != "table" {
		t.Fatal("树中应有 ifTable 表节点")
	}
}

func min3(n int) int {
	if n < 3 {
		return n
	}
	return 3
}

// P1-6 脏样本：同模块内重复 OID 登记——原先静默放行（oid_count 照计），须判败并点名两符号。
const dupOIDMib = `DUP-OID-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;

dupRoot OBJECT IDENTIFIER ::= { enterprises 99999 }

dupA OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "first"
    ::= { dupRoot 1 }

dupB OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "second with same OID"
    ::= { dupRoot 1 }

END`

func TestCompileDuplicateOID(t *testing.T) {
	svc := New(seedDir)
	dir := t.TempDir()
	writeFile(t, dir, "DUP-OID-MIB.txt", dupOIDMib)
	rep := svc.Compile(dir)
	if rep.Verified {
		t.Fatal("重复 OID 登记应校验未过")
	}
	found := false
	for _, e := range rep.Errors {
		if e.Check == "objects" && strings.Contains(e.Message, "dupA") && strings.Contains(e.Message, "dupB") && strings.Contains(e.Message, "1.3.6.1.4.1.99999.1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺重复 OID 明细（点名两符号+OID），got %+v", rep.Errors)
	}
}

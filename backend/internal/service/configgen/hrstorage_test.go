// hrstorage_test.go —— hr_storage 模块最小测试（，2026-11-28）：
//  1. 登记表在位与形态（出处=seed/mibs HOST-RESOURCES-MIB.txt 可核；勾选制不进默认集）；
//  2. 派生红线：Size=0（哨兵）/负值、Used 负值 → 零产出（禁假指标）；
//  3. 真实形状派生样例：panelgen 2026-11-21 net-snmp 真机 walk 验真值（Ram 索引 1
//     used 6335340 / size 7553584 ≈ 83.9%）+ 虚拟内存/磁盘/哨兵行混排——合格行恰出、分组正确；
//  4. snmp.yml 真实形状生成样例：hr_storage 勾选集经 assembleSnmpYml 实装配——walk 段、
//     三数值列、双 lookup（Descr=DisplayString、Type→无类型限定）在位，关联键列不作数值
//     metric，产物过回读解析闸（-v 输出可作报告样例）。
package configgen

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
)

// TestHrStorageModuleRegistered 登记表在位与形态（hrStorageTable 六列 + hrMemorySize 标量 + INDEX { hrStorageIndex }；六列与标量为  补登后形态）。
func TestHrStorageModuleRegistered(t *testing.T) {
	def, ok := registry["hr_storage"]
	if !ok || def == nil {
		t.Fatalf("hr_storage 模块不在 MIB 语义登记表")
	}
	if def.Tier != "health" {
		t.Fatalf("hr_storage 应属 health 档（300s），实得 %s", def.Tier)
	}
	if len(def.Tables) != 1 {
		t.Fatalf("hr_storage 应恰一张 hrStorageTable，实得 %d 张", len(def.Tables))
	}
	tb := def.Tables[0]
	if tb.OID != "1.3.6.1.2.1.25.2.3" {
		t.Fatalf("hrStorageTable OID 应 1.3.6.1.2.1.25.2.3，实得 %s", tb.OID)
	}
	if len(tb.Indexes) != 1 || tb.Indexes[0].Name != "hrStorageIndex" || tb.Indexes[0].ASN1Type != "Integer32" {
		t.Fatalf("INDEX 应为 hrStorageIndex(Integer32) 单段，实得 %+v", tb.Indexes)
	}
	if len(tb.Columns) != 6 {
		t.Fatalf("hrStorageTable 应登记 6 列（Type/Descr/AllocationUnits/Size/Used/AllocationFailures），实得 %d", len(tb.Columns))
	}
	wantCols := []struct {
		oid, name string
		lookup    bool
	}{
		{"1.3.6.1.2.1.25.2.3.1.2", "hrStorageType", true},
		{"1.3.6.1.2.1.25.2.3.1.3", "hrStorageDescr", true},
		{"1.3.6.1.2.1.25.2.3.1.4", "hrStorageAllocationUnits", false},
		{"1.3.6.1.2.1.25.2.3.1.5", "hrStorageSize", false},
		{"1.3.6.1.2.1.25.2.3.1.6", "hrStorageUsed", false},
		{"1.3.6.1.2.1.25.2.3.1.7", "hrStorageAllocationFailures", false},
	}
	for i, w := range wantCols {
		c := tb.Columns[i]
		if c.OID != w.oid || c.Name != w.name || c.IsLookup != w.lookup {
			t.Fatalf("列 %d 应 %s(%s, lookup=%v)，实得 %s(%s, lookup=%v)", i, w.name, w.oid, w.lookup, c.Name, c.OID, c.IsLookup)
		}
	}
	//  补登形态：AllocationFailures 为 Counter32 计数列；hrMemorySize 标量在位
	af := tb.Columns[5]
	if af.Type != "counter" || af.WrapBits != 32 {
		t.Fatalf("hrStorageAllocationFailures 应 counter/32 位回绕，实得 %s/%d", af.Type, af.WrapBits)
	}
	if len(def.Scalars) != 1 || def.Scalars[0].Name != "hrMemorySize" || def.Scalars[0].OID != "1.3.6.1.2.1.25.2.2" {
		t.Fatalf("hr_storage 应登记 hrMemorySize 标量（1.3.6.1.2.1.25.2.2），实得 %+v", def.Scalars)
	}
	// 关联键必采兜底（plan 层表有勾选列即强制纳入 lookup 列）依赖 IsLookup 标记在位
	if tb.Source != "rfc" || !strings.Contains(tb.SourceRef, "RFC 2790") {
		t.Fatalf("hrStorageTable 出处应为 RFC 2790（seed/mibs 文本可核），实得 %s/%s", tb.Source, tb.SourceRef)
	}
}

// TestHrStorageNotInDefaultSet 勾选制：不进默认集——默认集必采 41 照录不变（collectdefaults 口径）。
func TestHrStorageNotInDefaultSet(t *testing.T) {
	for _, dt := range []string{"switch", "router", "firewall", "ups", "host", "wireless_ac", "pdu"} {
		for _, m := range DefaultSetModules(dt) {
			if m == "hr_storage" {
				t.Fatalf("hr_storage 不应进默认集（设备类型 %s）——默认集必采 41 照录不变", dt)
			}
		}
	}
	if DefaultObjectCount != 41 {
		t.Fatalf("DefaultObjectCount 应保持 41（必采照录），实得 %d", DefaultObjectCount)
	}
}

// TestDeriveHrStorageUsageSentinelRedLine 红线直证：Size=0（哨兵——无法确定/无限）、Size<0、
// Used<0（超值域畸形）一律零产出；全哨兵输入产出空集。
func TestDeriveHrStorageUsageSentinelRedLine(t *testing.T) {
	rows := []HrStorageRow{
		{Index: 1, TypeOID: "1.3.6.1.2.1.25.2.1.2", Descr: "Real Memory", Size: 0, Used: 0},    // 哨兵 Size=0
		{Index: 2, TypeOID: "1.3.6.1.2.1.25.2.1.4", Descr: "/dev/sda1", Size: -1, Used: 10},    // 负值畸形 Size
		{Index: 3, TypeOID: "1.3.6.1.2.1.25.2.1.4", Descr: "/dev/sda2", Size: 1000, Used: -5},  // 负值畸形 Used
		{Index: 4, TypeOID: "1.3.6.1.2.1.25.2.1.3", Descr: "Swap Space", Size: 0, Used: 100},   // 哨兵 Size=0 有 Used
		{Index: 5, TypeOID: "", Descr: "unknown-type", Size: -100, Used: -100},                  // 双畸形
	}
	got := DeriveHrStorageUsage(rows)
	if len(got) != 0 {
		t.Fatalf("哨兵/零值/畸形行必须零产出（禁假指标），实得 %d 条: %+v", len(got), got)
	}
}

// TestDeriveHrStorageUsageRealShape 真实形状：panelgen 2026-11-21 net-snmp 真机 walk 验真值
// （Ram 索引 1 used 6335340 / size 7553584 ≈ 83.9%，panelgen.go Note 在案）打头，虚拟内存/
// 磁盘/哨兵行混排——合格行恰出（4 进 3 出）、分组按 hrStorageType、比率与 panelgen 同式。
func TestDeriveHrStorageUsageRealShape(t *testing.T) {
	rows := []HrStorageRow{
		{Index: 1, TypeOID: "1.3.6.1.2.1.25.2.1.2", Descr: "Real Memory", AllocUnits: 1024, Size: 7553584, Used: 6335340},
		{Index: 2, TypeOID: "1.3.6.1.2.1.25.2.1.3", Descr: "Swap Space", AllocUnits: 1024, Size: 2097152, Used: 1048576},
		{Index: 3, TypeOID: "1.3.6.1.2.1.25.2.1.4", Descr: "/", AllocUnits: 4096, Size: 0, Used: 999999}, // 哨兵：Size=0
		{Index: 4, TypeOID: "1.3.6.1.2.1.25.2.1.4", Descr: "/data", AllocUnits: 4096, Size: 10485760, Used: 2621440},
	}
	got := DeriveHrStorageUsage(rows)
	if len(got) != 3 {
		t.Fatalf("4 行输入（含 1 哨兵行）应产出 3 条，实得 %d 条: %+v", len(got), got)
	}
	// 真机验真行：Ram 内存使用率 ≈ 83.87%（panelgen Note ≈83.9% 同式）
	if got[0].Group != "memory" || got[0].Index != 1 {
		t.Fatalf("首条应为 memory 组索引 1，实得 %s/%d", got[0].Group, got[0].Index)
	}
	if math.Abs(got[0].UsagePct-83.87) > 0.05 {
		t.Fatalf("Ram 使用率应 ≈83.87（6335340/7553584×100），实得 %v", got[0].UsagePct)
	}
	if got[1].Group != "virtual_memory" || math.Abs(got[1].UsagePct-50) > 1e-9 {
		t.Fatalf("虚拟内存应为 virtual_memory 组 50%%，实得 %s/%v", got[1].Group, got[1].UsagePct)
	}
	if got[2].Group != "disk" || math.Abs(got[2].UsagePct-25) > 1e-9 {
		t.Fatalf("磁盘应为 disk 组 25%%，实得 %s/%v", got[2].Group, got[2].UsagePct)
	}
	for _, u := range got {
		if u.TypeOID == "" || u.Descr == "" {
			t.Fatalf("派生序列须携带 hrStorageType 原文与 Descr（查询层分组过滤依赖）: %+v", u)
		}
	}
	t.Logf("真实形状派生样例（4 进 3 出，哨兵行 /dev/sda 零产出）:")
	for _, u := range got {
		t.Logf("  group=%-14s index=%d descr=%-12s type=%s used=%d size=%d usage=%.2f%%",
			u.Group, u.Index, u.Descr, u.TypeOID, u.UsedUnits, u.SizeUnits, u.UsagePct)
	}
}

// TestHrStorageTypeGroupClassification TC 分组桶（HOST-RESOURCES-TYPES 标准登记值；Ram 值另有
// panelgen walk 验真在案）；表外未知 OID 落 other（不编造分组）。
func TestHrStorageTypeGroupClassification(t *testing.T) {
	cases := []struct {
		oid, want string
	}{
		{"1.3.6.1.2.1.25.2.1.1", "other"},           // hrStorageOther
		{"1.3.6.1.2.1.25.2.1.2", "memory"},          // hrStorageRam（walk 验真在案）
		{"1.3.6.1.2.1.25.2.1.3", "virtual_memory"},  // hrStorageVirtualMemory
		{"1.3.6.1.2.1.25.2.1.4", "disk"},            // hrStorageFixedDisk
		{"1.3.6.1.2.1.25.2.1.7", "disk"},            // hrStorageCompactDisc
		{"1.3.6.1.2.1.25.2.1.10", "disk"},           // hrStorageNetworkDisk
		{"1.3.6.1.4.1.99999", "other"},              // 厂商注册子树：未知落 other
		{"", "other"},                               // 空值兜底
	}
	for _, c := range cases {
		if got := HrStorageTypeGroup(c.oid); got != c.want {
			t.Fatalf("hrStorageType %s 应归 %s，实得 %s", c.oid, c.want, got)
		}
	}
}

// TestHrStorageSnmpYmlShape snmp.yml 真实形状生成样例：hr_storage 勾选集（全部登记列）经
// assembleSnmpYml 实装配——walk 段落 hrStorageTable OID；数值列 Size/Used/AllocationUnits
// 为 gauge metric、AllocationFailures 为 counter（indexes=hrStorageIndex）；双 lookup
// （Descr→DisplayString、Type→无类型限定，OID 点分串标签）逐 metric 携带；关联键列不作
// 数值 metric；产物过回读解析闸。
func TestHrStorageSnmpYmlShape(t *testing.T) {
	svc := New(nil, model.BaselineExporterVersion, nil)
	dev := goldenDevice(1, "testbed-host-01", "127.0.0.1", model.DataModePull, 1)
	dp := &DevicePlan{Device: dev, Auth: goldenAuthV2c(), PollSec: moduleInterval("traffic", dev.CollectTier)}
	dp.Offset = DeviceOffsetSeed(dev.ID, dp.PollSec)
	def := registry["hr_storage"]
	mp := &ModulePlan{Name: "hr_storage", IntervalSec: moduleInterval(def.Tier, dev.CollectTier),
		Def: def, SelectedOID: map[string]bool{}, HasSelection: true}
	for _, c := range def.Tables[0].Columns {
		mp.SelectedOID[c.OID] = true
	}
	dp.Modules = []*ModulePlan{mp}
	content, _, err := svc.assembleSnmpYml([]*DevicePlan{dp})
	if err != nil {
		t.Fatalf("装配: %v", err)
	}
	if err := ValidateArtifactParse(model.GenEngineSnmpYml, content); err != nil {
		t.Fatalf("hr_storage 产物必须过回读解析闸: %v\n%s", err, content)
	}
	for _, want := range []string{
		"  hr_storage:\n",
		"    walk:\n      - 1.3.6.1.2.1.25.2.3\n",
		"- name: hrStorageSize\n        oid: 1.3.6.1.2.1.25.2.3.1.5\n        type: gauge\n",
		"- name: hrStorageUsed\n        oid: 1.3.6.1.2.1.25.2.3.1.6\n        type: gauge\n",
		"- name: hrStorageAllocationUnits\n        oid: 1.3.6.1.2.1.25.2.3.1.4\n        type: gauge\n",
		"- name: hrStorageAllocationFailures\n        oid: 1.3.6.1.2.1.25.2.3.1.7\n        type: counter\n",
		"labelname: hrStorageIndex\n            type: Integer32\n",
		"labelname: hrStorageDescr\n            oid: 1.3.6.1.2.1.25.2.3.1.3\n            type: DisplayString\n",
		"labelname: hrStorageType\n            oid: 1.3.6.1.2.1.25.2.3.1.2\n",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("hr_storage snmp.yml 产物缺形状段 %q\n%s", want, content)
		}
	}
	// 关联键列不作数值 metric（6.3.6.3 lookup 口径）；逐 metric 结构断言（不靠行缩进）：
	// 恰 3 条数值 metric，各携双 lookup——hrStorageType 无类型限定（OID 原文点分串标签，
	// panelgen RatioFilter 消费形态），hrStorageDescr 标 DisplayString（T14 先例口径）。
	if strings.Contains(content, "- name: hrStorageType\n") || strings.Contains(content, "- name: hrStorageDescr\n") {
		t.Fatalf("关联标签列不得作数值 metric 输出\n%s", content)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("YAML 回读: %v", err)
	}
	hr, ok := doc["modules"].(map[string]any)["hr_storage"].(map[string]any)
	if !ok {
		t.Fatalf("modules.hr_storage 段缺失\n%s", content)
	}
	metrics, ok := hr["metrics"].([]any)
	if !ok || len(metrics) != 4 {
		t.Fatalf("hr_storage 应恰 4 条数值 metric（Type/Descr 为 lookup 不出），实得 %d", len(metrics))
	}
	for _, m := range metrics {
		mm := m.(map[string]any)
		lookups, ok := mm["lookups"].([]any)
		if !ok || len(lookups) != 2 {
			t.Fatalf("metric %v 应携双 lookup（Type+Descr），实得 %v", mm["name"], mm["lookups"])
		}
		lType := lookups[0].(map[string]any)
		lDescr := lookups[1].(map[string]any)
		if lType["labelname"] != "hrStorageType" {
			t.Fatalf("lookup[0] 应为 hrStorageType，实得 %v", lType)
		}
		if _, has := lType["type"]; has {
			t.Fatalf("hrStorageType lookup 不得带类型限定（OID 原文点分串标签），实得 %v", lType["type"])
		}
		if lDescr["labelname"] != "hrStorageDescr" || lDescr["type"] != "DisplayString" {
			t.Fatalf("lookup[1] 应为 hrStorageDescr(DisplayString)，实得 %v", lDescr)
		}
	}
	t.Logf("hr_storage snmp.yml 真实形状生成样例:\n%s", content)
}

// TestHrStorageTypesReconciledWithSeedText  出处对账：hrStorageTypeGroups 的每个
// 登记 OID 必须与 seed/mibs/HOST-RESOURCES-TYPES.txt 在库文本逐条对上（名称→子弧号），
// 且分组归桶与名称语义一致（Ram→memory、VirtualMemory→virtual_memory、其余具名存储
// 类型→disk、Other 不入表落 other 兜底）。文本缺失或漂移即红——分组表自此有据可核，
// 不再靠硬编码自述。
func TestHrStorageTypesReconciledWithSeedText(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "seed", "mibs", "HOST-RESOURCES-TYPES.txt"))
	if err != nil {
		t.Fatalf("HOST-RESOURCES-TYPES 文本应在 seed/mibs 在库（ 补入）: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "hrStorageTypes          OBJECT IDENTIFIER ::= { hrStorage 1 }") &&
		!regexp.MustCompile(`hrStorageTypes\s+OBJECT IDENTIFIER\s+::=\s+\{\s*hrStorage\s+1\s*\}`).MatchString(text) {
		t.Fatalf("在库文本缺 hrStorageTypes ::= { hrStorage 1 } 登记行")
	}
	// 逐名提子弧号：<Name> OBJECT-IDENTITY ... ::= { hrStorageTypes N }
	re := regexp.MustCompile(`(?s)(hrStorage\w+)\s+OBJECT-IDENTITY.*?::=\s+\{\s*hrStorageTypes\s+(\d+)\s*\}`)
	found := map[string]int{}
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		n := 0
		_, _ = fmt.Sscanf(m[2], "%d", &n)
		found[m[1]] = n
	}
	wantGroup := map[string]string{
		"hrStorageRam": "memory", "hrStorageVirtualMemory": "virtual_memory",
		"hrStorageFixedDisk": "disk", "hrStorageRemovableDisk": "disk",
		"hrStorageFloppyDisk": "disk", "hrStorageCompactDisc": "disk",
		"hrStorageRamDisk": "disk", "hrStorageFlashMemory": "disk",
		"hrStorageNetworkDisk": "disk",
	}
	for name, group := range wantGroup {
		sub, ok := found[name]
		if !ok {
			t.Fatalf("在库文本缺 %s 的 OBJECT-IDENTITY 登记", name)
		}
		oid := fmt.Sprintf("1.3.6.1.2.1.25.2.1.%d", sub)
		if got := HrStorageTypeGroup(oid); got != group {
			t.Fatalf("%s（%s）应归 %s，实得 %s", name, oid, group, got)
		}
	}
	// hrStorageOther（子弧 1）在库但不入分组表——落 other 兜底属实
	if sub, ok := found["hrStorageOther"]; !ok || sub != 1 {
		t.Fatalf("hrStorageOther 应登记为子弧 1，实得 %v", found)
	}
	if got := HrStorageTypeGroup("1.3.6.1.2.1.25.2.1.1"); got != hrStorageGroupOther {
		t.Fatalf("hrStorageOther 应落 other 兜底，实得 %s", got)
	}
	// 分组表不得有文本外多余登记（表内 9 键与文本具名类型一一对应）
	if len(hrStorageTypeGroups) != len(wantGroup) {
		t.Fatalf("分组表应恰 %d 键（与文本具名类型对应），实得 %d", len(wantGroup), len(hrStorageTypeGroups))
	}
}

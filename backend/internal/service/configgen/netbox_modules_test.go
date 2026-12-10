// netbox_modules_test.go ——  网络三盒四类模块最小测试（dot11/session/ups/pdu）：
//  1. 四模块登记与适用面（DefaultSetModules 按类型追加；既有类型逐字零变化）；
//  2. ups 扩全逐条对照 RFC 1628 文本（seed/mibs/UPS-MIB.txt 可核）+ 既有 6 对象语义逐字段钉住（红线）；
//  3. 生成片段断言：ups 26 条 metric / 三骨架空模块显形占位（无 walk/get），回读解析闸放行；
//  4. 证据导出口（_DUMP=1 打印四模块生成样例——报告 内部台账 引用）。
package configgen

import (
	"os"
	"sort"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// ---- 固定计划（goldenPlan 同法，device_type 参数化；无 DB 依赖） ----

func netboxDevice(id int64, devType string) *model.Device {
	inst := int64(1)
	return &model.Device{ID: id, Name: "netbox-" + devType, MgmtIP: "192.0.2.10", DeviceType: devType,
		SnmpVersion: strPtr("v2c"), DataMode: model.DataModePull, CollectTier: model.CollectTierAccess,
		Port: 161, CollectorInstanceID: &inst, Status: model.InstanceUnknown}
}

func netboxPlan(devType string) *DevicePlan {
	dev := netboxDevice(40+int64(len(devType)), devType)
	dp := &DevicePlan{Device: dev, Auth: goldenAuthV2c(), PollSec: moduleInterval("traffic", dev.CollectTier)}
	dp.Offset = DeviceOffsetSeed(dev.ID, dp.PollSec)
	for _, m := range DefaultSetModules(devType) {
		def := registry[m]
		mp := &ModulePlan{Name: m, IntervalSec: moduleInterval(def.Tier, dev.CollectTier), Def: def, SelectedOID: map[string]bool{}}
		for _, sc := range def.Scalars {
			mp.SelectedOID[sc.OID] = true
		}
		for _, tb := range def.Tables {
			for _, c := range tb.Columns {
				mp.SelectedOID[c.OID] = true
			}
		}
		dp.Modules = append(dp.Modules, mp)
	}
	sort.Slice(dp.Modules, func(i, j int) bool { return dp.Modules[i].Name < dp.Modules[j].Name })
	return dp
}

// snmpYmlModuleBlock 提取产物 modules 段内单模块块（下一模块头为止）——断言与证据导出共用。
func snmpYmlModuleBlock(t *testing.T, content, module string) string {
	t.Helper()
	marker := strings.Index(content, "\nmodules:\n")
	if marker < 0 {
		t.Fatalf("产物缺 modules 段")
	}
	body := content[marker:]
	head := "  " + module + ":\n"
	start := strings.Index(body, head)
	if start < 0 {
		t.Fatalf("产物缺模块段 %s", module)
	}
	lines := strings.Split(strings.TrimPrefix(body[start:], head), "\n")
	out := []string{head[:len(head)-1]}
	for _, ln := range lines {
		if strings.HasPrefix(ln, "  ") && !strings.HasPrefix(ln, "    ") && strings.HasSuffix(ln, ":") {
			break // 下一模块头（两空格顶层键）
		}
		out = append(out, ln)
	}
	return strings.Join(out, "\n") + "\n"
}

// netboxMetricCount 模块指标条数（标量 + 表列；关联键列不作数值指标不计——与产物 metrics 段同口径）。
func netboxMetricCount(m string) int {
	def := registry[m]
	n := len(def.Scalars)
	for _, t := range def.Tables {
		for _, c := range t.Columns {
			if !c.IsLookup {
				n++
			}
		}
	}
	return n
}

// ---- 1. 登记与适用面 ----

// TestNetboxModulesRegistered 四模块登记在位：模块名/档位/注记齐备。
func TestNetboxModulesRegistered(t *testing.T) {
	for _, name := range []string{"dot11", "session", "ups", "pdu"} {
		def := RegistryModule(name)
		if def == nil {
			t.Fatalf("模块 %s 未登记（ 四模块缺失）", name)
		}
		if def.Name != name {
			t.Fatalf("模块 %s 登记名不符: %s", name, def.Name)
		}
		if def.Tier != "health" {
			t.Fatalf("模块 %s 档位应 health（健康档，与 ups 既有口径同档）: %s", name, def.Tier)
		}
		if strings.TrimSpace(def.Note) == "" {
			t.Fatalf("模块 %s 注记必须非空（骨架模块须显形说明 OID 待核状态）", name)
		}
	}
}

// TestDefaultSetModulesNetboxTypes 适用面表驱动：仅对应类型追加专属模块；既有类型（含空类型/未知类型）逐字零变化。
func TestDefaultSetModulesNetboxTypes(t *testing.T) {
	base := []string{"system_poll", "if_mib", "entity_health", "entity_assets", "system_assets"}
	with := func(m string) []string {
		out := append([]string{}, base...)
		return append(out, m)
	}
	// ups 收敛（2026-11-28）：追加 ups 模块且去掉 entity_assets（理由见 collectdefaults.go）。
	upsWant := []string{"system_poll", "if_mib", "entity_health", "system_assets", "ups"}
	cases := []struct {
		devType string
		want    []string
	}{
		{"switch", base}, {"router", base}, {"storage", base}, {"server_bmc", base},
		{"", base}, {"unknown_gadget", base},
		{"ups", upsWant},
		{"wireless_ac", with("dot11")},
		{"firewall", with("session")},
		{"pdu", with("pdu")},
	}
	for _, c := range cases {
		got := DefaultSetModules(c.devType)
		if len(got) != len(c.want) {
			t.Fatalf("device_type=%s 模块集不符: got %v want %v", c.devType, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("device_type=%s 模块集不符: got %v want %v", c.devType, got, c.want)
			}
		}
	}
	// 既有类型（switch）不得混入四专属模块——默认不改既有设备类型生成结果的正面断言
	for _, m := range DefaultSetModules("switch") {
		if m == "ups" || m == "dot11" || m == "session" || m == "pdu" {
			t.Fatalf("既有类型 switch 默认集混入专属模块 %s（红线：默认不改既有生成结果）", m)
		}
	}
}

// TestNetboxExistingTypesGenerationUnchanged 既有类型生成零变化（switch 全链）：计划模块集=基础五模块、
// 对象定义数照录 38（原 29＋v1 IF-MIB 扩列 9）、产物不含四专属模块段（金样逐字节回归另见 golden_test.go）。
func TestNetboxExistingTypesGenerationUnchanged(t *testing.T) {
	plan := netboxPlan("switch")
	names := []string{}
	for _, mp := range plan.Modules {
		names = append(names, mp.Name)
	}
	if len(names) != 5 {
		t.Fatalf("switch 模块集应为基础 5 模块: %v", names)
	}
	if n := plan.ObjectDefsCount(); n != 38 {
		t.Fatalf("switch 对象定义数应 38（原照录 29＋v1 线 IF-MIB 扩列 9：ifAlias/ifDescr/ifHCInBroadcastPkts/ifHCInMulticastPkts/ifHCOutBroadcastPkts/ifHCOutMulticastPkts/ifMtu/ifSpeed/ifType，2026-11-28 合并裁决），实得 %d", n)
	}
	svc := New(nil, model.BaselineExporterVersion, nil)
	content, _, err := svc.assembleSnmpYml([]*DevicePlan{plan})
	if err != nil {
		t.Fatalf("装配: %v", err)
	}
	for _, m := range []string{"ups", "dot11", "session", "pdu"} {
		if strings.Contains(content, "  "+m+":\n") {
			t.Fatalf("switch 产物混入专属模块段 %s（红线：默认不改既有生成结果）", m)
		}
	}
}

// ---- 2. ups 语义钉住与扩全对照 ----

// upsExistingScalars 既有 6 标量的既有语义快照（红线： 不许改动既有指标语义——逐字段对照）。
var upsExistingScalars = []ScalarDef{
	{OID: "1.3.6.1.2.1.33.1.2.1", Name: "upsBatteryStatus", Type: "enum",
		EnumValues: map[int]string{1: "unknown", 2: "batteryNormal", 3: "batteryLow", 4: "batteryDepleted"},
		Help:       "电池状态", Tier: "health", Source: "rfc", SourceRef: "RFC 1628 UPS-MIB"},
	{OID: "1.3.6.1.2.1.33.1.2.2", Name: "upsSecondsOnBattery", Type: "gauge", Unit: "seconds",
		Help: "电池供电时长", Tier: "health", Source: "rfc", SourceRef: "RFC 1628 UPS-MIB"},
	{OID: "1.3.6.1.2.1.33.1.2.3", Name: "upsEstimatedMinutesRemaining", Type: "gauge", Unit: "minutes",
		Help: "预计剩余供电分钟", Tier: "health", Source: "rfc", SourceRef: "RFC 1628 UPS-MIB"},
	{OID: "1.3.6.1.2.1.33.1.2.4", Name: "upsEstimatedChargeRemaining", Type: "gauge", Unit: "percent",
		Help: "预计剩余电量", Tier: "health", Source: "rfc", SourceRef: "RFC 1628 UPS-MIB"},
	{OID: "1.3.6.1.2.1.33.1.4.1", Name: "upsOutputSource", Type: "enum",
		EnumValues: map[int]string{1: "none", 2: "normal", 3: "bypass", 4: "battery", 5: "booster", 6: "reducer"},
		Help:       "输出来源", Tier: "health", Source: "rfc", SourceRef: "RFC 1628 UPS-MIB"},
	{OID: "1.3.6.1.2.1.33.1.6.1", Name: "upsAlarmsPresent", Type: "gauge",
		Help: "当前告警数", Tier: "health", Source: "rfc", SourceRef: "RFC 1628 UPS-MIB"},
}

func scalarEqual(a, b ScalarDef) bool {
	if a.OID != b.OID || a.Name != b.Name || a.Type != b.Type || a.Unit != b.Unit ||
		a.WrapBits != b.WrapBits || a.Help != b.Help || a.Tier != b.Tier ||
		a.Source != b.Source || a.SourceRef != b.SourceRef || len(a.EnumValues) != len(b.EnumValues) {
		return false
	}
	for k, v := range a.EnumValues {
		if b.EnumValues[k] != v {
			return false
		}
	}
	return true
}

// TestUpsExistingSemanticsUnchanged 既有 6 标量逐字段钉住（含顺序——顺序即产物发射序）。
func TestUpsExistingSemanticsUnchanged(t *testing.T) {
	def := RegistryModule("ups")
	if def == nil {
		t.Fatalf("ups 模块未登记")
	}
	if len(def.Scalars) < len(upsExistingScalars) {
		t.Fatalf("ups 标量数 %d < 既有 6", len(def.Scalars))
	}
	for i, want := range upsExistingScalars {
		if got := def.Scalars[i]; !scalarEqual(got, want) {
			t.Fatalf("既有标量 #%d 语义被改动（红线）:\n got %+v\nwant %+v", i, got, want)
		}
	}
}

// TestUpsExpansionRFC1628 扩全 20 对象逐条对照 RFC 1628 文本（UNITS/类型/表索引照录；seed/mibs/UPS-MIB.txt 可核）。
func TestUpsExpansionRFC1628(t *testing.T) {
	def := RegistryModule("ups")
	type scWant struct {
		oid, name, typ, unit string
		wrap                 int
	}
	scalars := []scWant{
		{"1.3.6.1.2.1.33.1.2.5", "upsBatteryVoltage", "gauge", "0.1 Volt DC", 0},
		{"1.3.6.1.2.1.33.1.2.6", "upsBatteryCurrent", "gauge", "0.1 Amp DC", 0},
		{"1.3.6.1.2.1.33.1.2.7", "upsBatteryTemperature", "gauge", "degrees Centigrade", 0},
		{"1.3.6.1.2.1.33.1.3.1", "upsInputLineBads", "counter", "events", 32},
		{"1.3.6.1.2.1.33.1.3.2", "upsInputNumLines", "gauge", "lines", 0},
		{"1.3.6.1.2.1.33.1.4.2", "upsOutputFrequency", "gauge", "0.1 Hertz", 0},
		{"1.3.6.1.2.1.33.1.4.3", "upsOutputNumLines", "gauge", "lines", 0},
		{"1.3.6.1.2.1.33.1.5.1", "upsBypassFrequency", "gauge", "0.1 Hertz", 0},
		{"1.3.6.1.2.1.33.1.5.2", "upsBypassNumLines", "gauge", "lines", 0},
	}
	linesDef := RegistryModule("ups_lines")
	if linesDef == nil {
		t.Fatalf("ups_lines 伴生模块未登记（2026-11-28 收敛拆分）")
	}
	for _, w := range scalars {
		found := false
		// NumLines 三标量 2026-11-28 起登记在 ups_lines，其余仍在 ups。
		src := def.Scalars
		if strings.HasSuffix(w.name, "NumLines") {
			src = linesDef.Scalars
		}
		for _, got := range src {
			if got.OID == w.oid {
				found = true
				if got.Name != w.name || got.Type != w.typ || got.Unit != w.unit || got.WrapBits != w.wrap {
					t.Fatalf("扩全标量 %s 字段不符: got name=%s type=%s unit=%s wrap=%d, want name=%s type=%s unit=%s wrap=%d",
						w.oid, got.Name, got.Type, got.Unit, got.WrapBits, w.name, w.typ, w.unit, w.wrap)
				}
			}
		}
		if !found {
			t.Fatalf("扩全标量 %s(%s) 缺登记", w.name, w.oid)
		}
	}
	type colWant struct {
		oid, name, typ, unit string
	}
	tables := []struct {
		name, oid, index string
		cols             []colWant
	}{
		{"upsInputTable", "1.3.6.1.2.1.33.1.3.3", "upsInputLineIndex", []colWant{
			{"1.3.6.1.2.1.33.1.3.3.1.2", "upsInputFrequency", "gauge", "0.1 Hertz"},
			{"1.3.6.1.2.1.33.1.3.3.1.3", "upsInputVoltage", "gauge", "RMS Volts"},
			{"1.3.6.1.2.1.33.1.3.3.1.4", "upsInputCurrent", "gauge", "0.1 RMS Amp"},
			{"1.3.6.1.2.1.33.1.3.3.1.5", "upsInputTruePower", "gauge", "Watts"},
		}},
		{"upsOutputTable", "1.3.6.1.2.1.33.1.4.4", "upsOutputLineIndex", []colWant{
			{"1.3.6.1.2.1.33.1.4.4.1.2", "upsOutputVoltage", "gauge", "RMS Volts"},
			{"1.3.6.1.2.1.33.1.4.4.1.3", "upsOutputCurrent", "gauge", "0.1 RMS Amp"},
			{"1.3.6.1.2.1.33.1.4.4.1.4", "upsOutputPower", "gauge", "Watts"},
			{"1.3.6.1.2.1.33.1.4.4.1.5", "upsOutputPercentLoad", "gauge", "percent"},
		}},
		{"upsBypassTable", "1.3.6.1.2.1.33.1.5.3", "upsBypassLineIndex", []colWant{
			{"1.3.6.1.2.1.33.1.5.3.1.2", "upsBypassVoltage", "gauge", "RMS Volts"},
			{"1.3.6.1.2.1.33.1.5.3.1.3", "upsBypassCurrent", "gauge", "0.1 RMS Amp"},
			{"1.3.6.1.2.1.33.1.5.3.1.4", "upsBypassPower", "gauge", "Watts"},
		}},
	}
	for _, wt := range tables {
		found := false
		for _, got := range def.Tables {
			if got.OID != wt.oid {
				continue
			}
			found = true
			if got.Name != wt.name || len(got.Indexes) != 1 || got.Indexes[0].Name != wt.index {
				t.Fatalf("扩全表 %s 名/索引不符: %+v", wt.oid, got)
			}
			if len(got.Columns) != len(wt.cols) {
				t.Fatalf("扩全表 %s 列数 %d ≠ %d", wt.oid, len(got.Columns), len(wt.cols))
			}
			for i, wc := range wt.cols {
				gc := got.Columns[i]
				if gc.OID != wc.oid || gc.Name != wc.name || gc.Type != wc.typ || gc.Unit != wc.unit {
					t.Fatalf("扩全表 %s 列 #%d 不符: got %+v want %+v", wt.oid, i, gc, wc)
				}
			}
		}
		if !found {
			t.Fatalf("扩全表 %s 缺登记", wt.oid)
		}
	}
	// 预算闸：ups 设备默认集定义数 2026-11-28 已收敛 = 基础 38 − entity_assets 5
	// ＋ ups 23（NumLines 三标量拆入 ups_lines 伴生模块）= 56 ≤ 6.3.4 上限 60（理由见 collectdefaults.go）。
	plan := netboxPlan("ups")
	if n := plan.ObjectDefsCount(); n != 56 {
		t.Fatalf("ups 设备对象定义数应 56（38−5+23，收敛后），实得 %d", n)
	}
}

// ---- 3. 生成片段断言 ----

// TestUpsSnmpYmlGeneration ups 设备 snmp.yml：walk 3 根/get 12 标量/metrics 23 条（默认集口径：
// 2026-11-28 收敛后三条 NumLines 不进默认，登记表内仍在、勾选可加回）；枚举走状态集、计数器走 rate 型；
// 既有枚举字面照原样出现在产物（红线钉住）。
func TestUpsSnmpYmlGeneration(t *testing.T) {
	svc := New(nil, model.BaselineExporterVersion, nil)
	plan := netboxPlan("ups")
	content, _, err := svc.assembleSnmpYml([]*DevicePlan{plan})
	if err != nil {
		t.Fatalf("装配: %v", err)
	}
	blk := snmpYmlModuleBlock(t, content, "ups")
	// 分段提取（walk/get 段行——以显式段头为终止符）
	sec := func(name, term string) []string {
		start := strings.Index(blk, "    "+name+":\n")
		if start < 0 {
			return nil
		}
		rest := blk[start+len(name)+6:]
		end := strings.Index(rest, term)
		if end < 0 {
			end = len(rest)
		}
		return strings.Split(strings.TrimSuffix(rest[:end], "\n"), "\n")
	}
	// walk 段：三表根（entry 级 OID，排序后）
	walk := sec("walk", "\n    get:\n")
	if len(walk) != 3 {
		t.Fatalf("ups walk 段应 3 根，实得 %d\n模块块:\n%s", len(walk), blk)
	}
	for _, w := range []string{"1.3.6.1.2.1.33.1.3.3", "1.3.6.1.2.1.33.1.4.4", "1.3.6.1.2.1.33.1.5.3"} {
		if !strings.Contains(blk, "      - "+w+"\n") {
			t.Fatalf("ups walk 段缺表根 %s\n模块块:\n%s", w, blk)
		}
	}
	// get 段：12 标量（15 登记标量 − 3 NumLines 默认排除），实例后缀 .0
	get := sec("get", "\n    metrics:\n")
	if len(get) != 12 {
		t.Fatalf("ups get 段应 12 条标量（收敛后），实得 %d\n模块块:\n%s", len(get), blk)
	}
	for _, ln := range get {
		if !strings.HasSuffix(strings.TrimSpace(ln), ".0") {
			t.Fatalf("get 段标量须带实例后缀 .0（R1 口径）: %q", ln)
		}
	}
	if !strings.Contains(blk, "      - 1.3.6.1.2.1.33.1.2.1.0\n") {
		t.Fatalf("get 段缺 sysUpTime 同款既有标量 upsBatteryStatus.0\n模块块:\n%s", blk)
	}
	// metrics 段：23 条
	if mN := strings.Count(blk, "      - name: "); mN != 23 {
		t.Fatalf("ups metrics 应 23 条（12 标量 + 11 表列，收敛后），实得 %d\n模块块:\n%s", mN, blk)
	}
	// 类型口径：计数器走 counter（展示层差分出 rate）、枚举走 EnumAsStateSet（状态集）
	if !strings.Contains(blk, "- name: upsInputLineBads\n        oid: 1.3.6.1.2.1.33.1.3.1\n        type: counter\n") {
		t.Fatalf("upsInputLineBads 应为 counter 型（计数器走 rate 口径）\n模块块:\n%s", blk)
	}
	if !strings.Contains(blk, "- name: upsBatteryStatus\n        oid: 1.3.6.1.2.1.33.1.2.1\n        type: EnumAsStateSet\n") {
		t.Fatalf("upsBatteryStatus 应为 EnumAsStateSet（枚举走状态口径）\n模块块:\n%s", blk)
	}
	// 既有枚举字面照原样（既有语义不动——包括 upsOutputSource 既有字面；错位存疑登记归报告）
	if !strings.Contains(blk, "          1: unknown\n          2: batteryNormal\n") {
		t.Fatalf("upsBatteryStatus 既有枚举字面被改动（红线）\n模块块:\n%s", blk)
	}
	if !strings.Contains(blk, "          1: none\n          2: normal\n") {
		t.Fatalf("upsOutputSource 既有枚举字面被改动（红线：不改既有指标语义）\n模块块:\n%s", blk)
	}
	// 回读解析闸放行
	if err := ValidateArtifactParse(model.GenEngineSnmpYml, content); err != nil {
		t.Fatalf("ups 产物未过回读解析闸: %v", err)
	}
}

// TestNetboxSkeletonSnmpYml 三骨架模块生成形态：模块头+注记在位、无 walk/get、metrics 空段（显形占位
// 非静默跳过）；回读解析闸放行（顶层 auths/modules 结构不受骨架影响）。
func TestNetboxSkeletonSnmpYml(t *testing.T) {
	svc := New(nil, model.BaselineExporterVersion, nil)
	for _, devType := range []string{"wireless_ac", "firewall", "pdu"} {
		plan := netboxPlan(devType)
		content, _, err := svc.assembleSnmpYml([]*DevicePlan{plan})
		if err != nil {
			t.Fatalf("装配(%s): %v", devType, err)
		}
		blk := snmpYmlModuleBlock(t, content, DefaultSetModules(devType)[5])
		if strings.Contains(blk, "    walk:\n") || strings.Contains(blk, "    get:\n") {
			t.Fatalf("骨架模块 %s 不应产生 walk/get 段（OID 零登记）\n模块块:\n%s", devType, blk)
		}
		if strings.Contains(blk, "      - name: ") {
			t.Fatalf("骨架模块 %s 不应产生 metric 条目（禁编造）\n模块块:\n%s", devType, blk)
		}
		if !strings.Contains(blk, "    metrics:\n") || !strings.Contains(blk, "零登记") {
			t.Fatalf("骨架模块 %s 缺 metrics 空段或待核注记（显形占位口径）\n模块块:\n%s", devType, blk)
		}
		if err := ValidateArtifactParse(model.GenEngineSnmpYml, content); err != nil {
			t.Fatalf("%s 产物未过回读解析闸: %v", devType, err)
		}
	}
}

// TestNetboxModuleMetricCounts 模块指标条数（报告口径）：ups=23＋ups_lines=3（2026-11-28 收敛拆分，合计仍 26）、三骨架=0。
func TestNetboxModuleMetricCounts(t *testing.T) {
	want := map[string]int{"ups": 23, "ups_lines": 3, "dot11": 0, "session": 0, "pdu": 0}
	for m, w := range want {
		if got := netboxMetricCount(m); got != w {
			t.Fatalf("模块 %s 指标条数应 %d，实得 %d", m, w, got)
		}
	}
}

// ---- 4. 证据导出口 ----

// TestNetboxReportSampleDump 证据导出口（_DUMP=1 时打印四模块生成样例——报告引用；默认跳过不污染常规测试输出）。
func TestNetboxReportSampleDump(t *testing.T) {
	if os.Getenv("_DUMP") == "" {
		t.Skip("证据导出口：_DUMP=1 时打印四模块 snmp.yml 模块块（报告 内部台账 引用）")
	}
	svc := New(nil, model.BaselineExporterVersion, nil)
	for _, devType := range []string{"ups", "wireless_ac", "firewall", "pdu"} {
		plan := netboxPlan(devType)
		content, _, err := svc.assembleSnmpYml([]*DevicePlan{plan})
		if err != nil {
			t.Fatalf("装配(%s): %v", devType, err)
		}
		m := DefaultSetModules(devType)[5]
		t.Logf("===== device_type=%s 模块 %s 指标条数=%d =====\n%s", devType, m, netboxMetricCount(m),
			snmpYmlModuleBlock(t, content, m))
	}
}

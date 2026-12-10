// mibsem_tableoid__test.go ——  表 OID 零容忍钉值（2026-11-29）：
//
// 背景：ifTable 曾错登 ifEntry 弧（1.3.6.1.2.1.2.2.1），专线 真机 -test 实验台实证
// categraf input.snmp 初始化即拒载（「Was that a table? IF-MIB::ifEntry」）。根因形态：
// TableDef.OID 旧注释「entry 级」埋歧义，登记表内同型错弧混登（ifXTable 登表节点、
// ifTable 登 entry 弧）。本文件三重闸门防再潜伏：
//
//  1. TestTableOIDPin —— 全量表级登记逐条钉值（registry 全部 TableDef + blacklistTables），
//     键=模块/表名（同名表多模块复登逐模块钉）；双向覆盖闸：新增表登记未钉值即测试失败。
//  2. TestTableColumnArcStructural —— 仓内 MIB 原文已核的表（seed/mibs 原本可查原文），
//     钉「列 OID = 表 OID + entry 弧 .1 + 列号」结构不变量；原文不可核（待真机）的表不进本闸。
//  3. TestTableWalkRootsEngines —— 两引擎（categraf/snmp_yml，telegraf 旁证）干跑产物
//     walk 根集合跨引擎一致、全部等于登记表节点 OID；ifTable walk 根必须为 1.3.6.1.2.1.2.2。
//
// 钉值出处逐条见钉值表注释；原文核账详见报告 内部台账。
package configgen

import (
	"sort"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// tableOIDPin 表级登记钉值表。键 "模块名/表名"（同名表多模块复登逐模块钉）。
// 判定分档：〔原文已核〕= seed/mibs MIB 原文逐弧核过；〔待真机〕= 仓内两处藏书
// （seed/mibs、内部台账）均无该 MIB 文本，
// 登记值按现有出处保留、待真机 MIB 校验定案（不许猜改， 红线）。
var tableOIDPin = map[string]string{
	// ---- 〔原文已核〕seed/mibs 逐弧核对（IF-MIB/ENTITY-MIB/ENTITY-SENSOR-MIB/HOST-RESOURCES-MIB/UPS-MIB）----
	"if_mib/ifXTable":                     "1.3.6.1.2.1.31.1.1",   // IF-MIB.txt L530-539：ifXTable ::= { ifMIBObjects 1 }（ifMIBObjects={ifMIB 1} L46）
	"if_mib/ifTable":                      "1.3.6.1.2.1.2.2",      // IF-MIB.txt L48+L130-137：ifTable ::= { interfaces 2 }、interfaces ::= { mib-2 2 }；旧值 .2.2.1=ifEntry 弧（ifEntry ::= { ifTable 1 }，L147）（ 修正）
	"entity_health/entPhySensorTable":     "1.3.6.1.2.1.99.1.1",   // ENTITY-SENSOR-MIB.txt L57/60/262-269：表 ::= { entitySensorObjects 1 }；旧值 .99.1.1.1=entPhySensorEntry 弧（ 修正）；本表列 OID .99.1.1.1.1.X 深一弧=字段级错弧（只登记不修）
	"entity_health/hrProcessorTable":      "1.3.6.1.2.1.25.3.3",   // HOST-RESOURCES-MIB.txt L100/104/543-555：hrProcessorTable ::= { hrDevice 3 }；旧值 .25.3.3.1.2=hrProcessorLoad 列节点（ 修正）
	"hr_storage/hrStorageTable":           "1.3.6.1.2.1.25.2.3",   // HOST-RESOURCES-MIB.txt L100/103/267-300：hrStorageTable ::= { hrStorage 3 }（hrStorage={host 2} L103）
	"entity_assets/entPhysicalTable":      "1.3.6.1.2.1.47.1.1.1", // ENTITY-MIB.txt L117/120/262-269：entPhysicalTable ::= { entityPhysical 1 }（entityPhysical={entityMIBObjects 1}，entityMIB={mib-2 47}）
	"huawei_entity/entPhysicalTable":      "1.3.6.1.2.1.47.1.1.1", // 同上（关联键行定义复登）
	"h3c_entity/entPhysicalTable":         "1.3.6.1.2.1.47.1.1.1", // 同上
	"cisco_entity/entPhysicalTable":       "1.3.6.1.2.1.47.1.1.1", // 同上
	"entity_sensor_std/entPhysicalTable":  "1.3.6.1.2.1.47.1.1.1", // 同上
	"h3c_entity/ifXTable":                 "1.3.6.1.2.1.31.1.1",   // IF-MIB.txt L530-539（关联键行定义复登）
	"entity_sensor_std/entPhySensorTable": "1.3.6.1.2.1.99.1.1",   // ENTITY-SENSOR-MIB.txt L57/60/262-269（表节点＋entry 弧列，登记即正确）
	"ups/upsInputTable":                   "1.3.6.1.2.1.33.1.3.3", // UPS-MIB.txt L209/233-240：upsInputTable ::= { upsInput 3 }（upsInput={upsObjects 3}，upsObjects={upsMIB 1}，upsMIB={mib-2 33} L31/L47）
	"ups/upsOutputTable":                  "1.3.6.1.2.1.33.1.4.4", // UPS-MIB.txt L308/346：upsOutputTable ::= { upsOutput 3 }（upsOutput={upsObjects 4}）
	"ups/upsBypassTable":                  "1.3.6.1.2.1.33.1.5.3", // UPS-MIB.txt L426/454：upsBypassTable ::= { upsBypass 3 }（upsBypass={upsObjects 5}）
	// ---- 〔待真机 MIB 校验〕仓内两处藏书均无该 MIB 文本，登记值保留、待原文定案（不许猜改）----
	"lldp_neighbor/lldpRemTable":                     "1.0.8802.1.1.2.1.4.1.1",              // IEEE 802.1AB LLDP-MIB 无原文；P1 形态（列=表+.1.X）结构自洽
	"poe_pse/pethPsePortTable":                       "1.3.6.1.2.1.105.1.1.1",               // RFC 3621 无原文；P2 形态（列=表OID+列号，缺 entry 弧）——表 OID=entry 弧或列缺弧二义，待原文
	"poe_pse/pethMainPseTable":                       "1.3.6.1.2.1.105.1.3.1",               // RFC 3621 无原文；P2 形态二义待原文
	"lacp_agg/dot3adAggTable":                        "1.2.840.10006.300.43.1.1.1",          // IEEE 802.3ad IEEE8023-LAG-MIB 无原文；P1 形态自洽
	"lacp_agg/dot3adAggPortTable":                    "1.2.840.10006.300.43.1.2.1",          // IEEE 802.3ad 无原文；P1 形态自洽
	"dell_idrac/systemStateTable":                    "1.3.6.1.4.1.674.10892.1.200.10",      // MIB-Dell-10892 无原文；P1 形态自洽
	"dell_idrac/temperatureProbeTable":               "1.3.6.1.4.1.674.10892.1.700.20",      // 无原文；P1 形态自洽
	"dell_idrac/powerSupplyTable":                    "1.3.6.1.4.1.674.10892.1.600.12",      // 无原文；P1 形态自洽
	"hp_cpq/cpqHeTemperatureTable":                   "1.3.6.1.4.1.232.6.2.6.8",             // CPQHLTH-MIB 无原文；P1 形态自洽
	"hp_cpq/cpqHeFltTolFanTable":                     "1.3.6.1.4.1.232.6.2.6.7",             // 无原文；P1 形态自洽
	"hp_cpq/cpqHeFltTolPowerSupplyTable":             "1.3.6.1.4.1.232.6.2.9.3",             // 无原文；P1 形态自洽
	"lenovo_xcc/xccTempTable":                        "1.3.6.1.4.1.19046.11.1.1.1.2",        // LENOVO-XCC-MIB 无原文；P1 形态自洽
	"lenovo_xcc/xccVoltTable":                        "1.3.6.1.4.1.19046.11.1.1.2.2",        // 无原文；P1 形态自洽
	"lenovo_xcc/xccFanTable":                         "1.3.6.1.4.1.19046.11.1.1.3.2",        // 无原文; P1 形态自洽
	"lenovo_xcc/xccHealthSummaryTable":               "1.3.6.1.4.1.19046.11.1.1.4.2",        // 无原文；P1 形态自洽
	"lenovo_xcc/xccPowerTable":                       "1.3.6.1.4.1.19046.11.1.1.11.2",       // 无原文；P1 形态自洽
	"huawei_entity/hwEntityStateTable":               "1.3.6.1.4.1.2011.5.25.31.1.1.1.1",    // HUAWEI-ENTITY-EXTENT-MIB 无原文；P1 形态自洽（ 列级已核）
	"huawei_entity/hwEntityOpticalInfoTable":         "1.3.6.1.4.1.2011.5.25.31.1.1.3.1",    // 无原文；P1 形态自洽
	"huawei_entity/hwEntityFanTable":                 "1.3.6.1.4.1.2011.5.25.31.1.1.10.1",   // 无原文；P1 形态自洽
	"h3c_entity/hh3cEntityExtStateTable":             "1.3.6.1.4.1.25506.2.6.1.1.1.1",       // HH3C-ENTITY-EXT-MIB 无原文；P2 形态二义待原文
	"h3c_entity/hh3cTransceiverInfoTable":            "1.3.6.1.4.1.25506.2.70.1.1.1",        // HH3C-TRANSCEIVER-INFO-MIB 无原文；P2 形态二义待原文
	"h3c_entity/hh3cdevMFanStatusTable":              "1.3.6.1.4.1.25506.8.35.9.1.1.1",      // HH3C-LswDEVM-MIB 无原文；P2 形态二义待原文
	"cisco_entity/cpmCPUTotalTable":                  "1.3.6.1.4.1.9.9.109.1.1.1.1",         // CISCO-PROCESS-MIB 无原文；P2 形态二义待原文
	"cisco_entity/entSensorValueTable":               "1.3.6.1.4.1.9.9.91.1.1.1.1",          // CISCO-ENTITY-SENSOR-MIB 无原文；P2 形态二义待原文
	"cisco_entity/ciscoEnvMonTemperatureStatusTable": "1.3.6.1.4.1.9.9.13.1.3.1",            // CISCO-ENVMON-MIB 无原文；P2 形态二义待原文
	"cisco_entity/ciscoEnvMonFanStatusTable":         "1.3.6.1.4.1.9.9.13.1.4.1",            // 无原文；P2 形态二义待原文
	"cisco_entity/cempMemPoolTable":                  "1.3.6.1.4.1.9.9.221.1.1.1.1",         // CISCO-ENHANCED-MEMPOOL-MIB 无原文；P2 形态二义待原文
	"ruijie_entity/ruijieNodeCPUTotalTable":          "1.3.6.1.4.1.4881.1.1.10.2.36.1.2.1",  // RUIJIE-PROCESS-MIB 无仓内原文；P2 形态—— 链算术（Table 1→Entry）显 entry 弧嫌疑，待原文
	"ruijie_entity/ruijieMemoryPoolUtilizationTable": "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1",  // RUIJIE-MEMORY-MIB 无原文；P2 形态同上
	"ruijie_entity/ruijieSystemFanIsNormalTable":     "1.3.6.1.4.1.4881.1.1.10.2.1.1.21.1",  // RUIJIE-SYSTEM-MIB 无原文；P2 形态同上
	"ruijie_entity/ruijieFiberTable":                 "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1", // RUIJIE-FIBER-MIB 无原文；P2 形态同上
}

// blacklistTableOIDPin 黑名单表钉值（blacklistTables 只作 walk 护栏不作采集面，钉值防漂移）。
var blacklistTableOIDPin = map[string]string{
	"ipRouteTable":      "1.3.6.1.2.1.4.21",       // RFC1213-MIB.txt L992：ipRouteTable ::= { ip 21 }（ip={mib-2 4} L43）
	"ipNetToMediaTable": "1.3.6.1.2.1.4.22",       // RFC1213-MIB.txt L1273： ::= { ip 22 }
	"ipAddrTable":       "1.3.6.1.2.1.4.20",       // RFC1213-MIB.txt L898： ::= { ip 20 }
	"dot1dTpFdbTable":   "1.3.6.1.2.1.17.4.3",     // BRIDGE-MIB.txt L70/145/787-797： ::= { dot1dTp 3 }（dot1dTp={dot1dBridge 4}，dot1dBridge={mib-2 17}）
	"dot1qTpFdbTable":   "1.3.6.1.2.1.17.7.1.2.2", // Q-BRIDGE-MIB（RFC 4363）无仓内原文，待真机 MIB 校验；P1 形态自洽
}

// tableArcStructural 仓内原文已核且列 OID 亦已核的表集合：结构闸（列=表+.1+列号）适用面。
// entity_health/entPhySensorTable 不进本闸（表 OID 已修为节点，但其列 OID 深一弧=字段级错弧，
// 另有审计账；原文正确的列值见 entity_sensor_std 同表登记）。
var tableArcStructural = map[string]bool{
	"if_mib/ifXTable":                     true,
	"if_mib/ifTable":                      true,
	"hr_storage/hrStorageTable":           true,
	"entity_health/hrProcessorTable":      true,
	"entity_assets/entPhysicalTable":      true,
	"huawei_entity/entPhysicalTable":      true,
	"h3c_entity/entPhysicalTable":         true,
	"cisco_entity/entPhysicalTable":       true,
	"entity_sensor_std/entPhysicalTable":  true,
	"h3c_entity/ifXTable":                 true,
	"entity_sensor_std/entPhySensorTable": true,
	"ups/upsInputTable":                   true,
	"ups/upsOutputTable":                  true,
	"ups/upsBypassTable":                  true,
}

// TestTableOIDPin 全量表级登记钉值＋双向覆盖闸（新增表登记不钉值即失败）。
func TestTableOIDPin(t *testing.T) {
	got := map[string]string{}
	for name, mod := range registry {
		if mod == nil {
			continue
		}
		for _, tb := range mod.Tables {
			got[name+"/"+tb.Name] = tb.OID
		}
	}
	for key, want := range tableOIDPin {
		if got[key] != want {
			t.Errorf("表登记 %s OID = %q, want %s（逐条出处见钉值表注释）", key, got[key], want)
		}
	}
	// 双向闸 A：登记里有、钉值表没有（新增登记漏钉——防再潜伏主闸）
	var unpinned []string
	for key := range got {
		if _, ok := tableOIDPin[key]; !ok {
			unpinned = append(unpinned, key)
		}
	}
	if len(unpinned) > 0 {
		sort.Strings(unpinned)
		t.Errorf("以下表登记未钉值（新登记必须同步入钉值表）：%s", strings.Join(unpinned, ", "))
	}
	// 双向闸 B：钉值表里有、登记里没有（登记被删后钉值成死条目——同步清理）
	var stale []string
	for key := range tableOIDPin {
		if _, ok := got[key]; !ok {
			stale = append(stale, key)
		}
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		t.Errorf("钉值表存在死条目（登记已删但钉值未清）：%s", strings.Join(stale, ", "))
	}
}

// TestTableColumnArcStructural 原文已核表的结构不变量：列 OID = 表 OID+".1."+列号
// （entry 弧 .1 后接列号；列号取列 OID 末弧）。entity_health/entPhySensorTable 因列级错弧
// （深一弧）不进本闸——错弧详情登记于报告，不在本件修复面。
func TestTableColumnArcStructural(t *testing.T) {
	for name, mod := range registry {
		if mod == nil {
			continue
		}
		for _, tb := range mod.Tables {
			key := name + "/" + tb.Name
			if !tableArcStructural[key] {
				continue
			}
			for _, c := range tb.Columns {
				// 列号 = 列 OID 末弧；SMI 不变量：列 OID 必为 表OID+".1."+列号
				i := strings.LastIndex(c.OID, ".")
				if i < 0 {
					t.Errorf("表 %s 列 %s OID 非法（无弧分隔）：%s", key, c.Name, c.OID)
					continue
				}
				want := tb.OID + ".1." + c.OID[i+1:]
				if c.OID != want {
					t.Errorf("表 %s 列 %s OID=%s 不满足 表节点+.1+列号 不变量（want %s）", key, c.Name, c.OID, want)
				}
			}
		}
	}
}

// TestTableWalkRootsEngines 两引擎（categraf/snmp_yml 主闸＋telegraf 旁证）干跑产物
// walk 根逐项核对：全部等于登记表节点 OID、ifTable=.2.2、旧错弧值绝迹。
// 口径注记：snmp_yml（snmp_exporter 路径）承载 asset 档拉取（entity_assets 的 entPhysicalTable
// walk），categraf/telegraf 引擎过滤 asset 档——故 snmp_yml 期望集多一个 .47.1.1.1（引擎分工差异，
// 非错弧）；同口径引擎（categraf/telegraf）集合必须逐项相等。
func TestTableWalkRootsEngines(t *testing.T) {
	db := goldenDB(t)
	// 期望 walk 根集合 = 金样 fixture（switch 默认集：entity_health/if_mib/system_poll）的表节点，
	// 含本次修正的三条错弧值——产物必须收敛到这些表节点。
	wantRoots := []string{
		"1.3.6.1.2.1.99.1.1", // entity_health/entPhySensorTable（ 修正后）
		"1.3.6.1.2.1.25.3.3", // entity_health/hrProcessorTable（ 修正后）
		"1.3.6.1.2.1.31.1.1", // if_mib/ifXTable
		"1.3.6.1.2.1.2.2",    // if_mib/ifTable（ 修正后）
	}
	wantRootsSnmpYml := append([]string{"1.3.6.1.2.1.47.1.1.1"}, wantRoots...) // entity_assets/entPhysicalTable（snmp_yml 独有 asset 档）
	forbidden := map[string]bool{
		"1.3.6.1.2.1.2.2.1":      true, // 旧 ifTable 错弧（ifEntry）
		"1.3.6.1.2.1.99.1.1.1":   true, // 旧 entPhySensorTable 错弧（entry）
		"1.3.6.1.2.1.25.3.3.1.2": true, // 旧 hrProcessorTable 错弧（hrProcessorLoad 列）
	}
	byName := map[string]string{}
	for _, tc := range goldenCases(t, db) {
		switch tc.engine {
		case model.GenEngineCategraf, model.GenEngineTelegraf, model.GenEngineSnmpYml:
			roots := parseWalkRoots(tc.engine, tc.content)
			if len(roots) == 0 {
				t.Fatalf("%s 产物无 walk 根（fixture 应覆盖 if_mib/entity_health 表面）", tc.name)
			}
			byName[tc.name] = strings.Join(roots, ",")
			for _, r := range roots {
				if forbidden[r] {
					t.Errorf("%s walk 根含旧错弧值 %s（ 修正必须传导到产物）", tc.name, r)
				}
			}
		}
	}
	// 同口径引擎集合相等（categraf 与 telegraf 同 fixture 同集合）
	sameScope := [][]string{
		{"telegraf_pull_v2c", "categraf_pull_v2c"},
		{"telegraf_push_v3", "categraf_push_v3"},
	}
	for _, g := range sameScope {
		first := byName[g[0]]
		for _, n := range g[1:] {
			if byName[n] != first {
				t.Errorf("walk 根跨引擎不一致：%s=[%s] vs %s=[%s]", g[0], first, n, byName[n])
			}
		}
	}
	// 集合恰等于期望（fixture 固定 → 钉死集合，防静默增删；snmp_yml 按 asset 档口径单独钉）
	wantFor := map[string][]string{
		"snmp_yml_v2c":      wantRootsSnmpYml,
		"snmp_yml_v3":       wantRootsSnmpYml,
		"categraf_pull_v2c": wantRoots,
		"categraf_push_v3":  wantRoots,
		"telegraf_pull_v2c": wantRoots,
		"telegraf_push_v3":  wantRoots,
	}
	for name, want := range wantFor {
		got := strings.Split(byName[name], ",")
		sort.Strings(got)
		wantSorted := append([]string(nil), want...)
		sort.Strings(wantSorted)
		if strings.Join(got, ",") != strings.Join(wantSorted, ",") {
			t.Errorf("%s walk 根集合 = [%s], want [%s]", name, strings.Join(got, ","), strings.Join(wantSorted, ","))
		}
	}
}

// parseWalkRoots 从干跑产物提取 walk 根（按引擎产物语法解析；与生成链同一产物面）。
func parseWalkRoots(engine, content string) []string {
	var roots []string
	lines := splitLines(content)
	switch engine {
	case model.GenEngineCategraf, model.GenEngineTelegraf:
		// TOML：[[instances.table]]（telegraf：[[inputs.snmp.table]]）块下的 oid = 行为 walk 根；
		// [[...field]] 块的 oid 是列 OID，不算。
		mode := ""
		tableHdr := "[[instances.table]]"
		fieldHdr := "[[instances.table.field]]"
		if engine == model.GenEngineTelegraf {
			tableHdr = "[[inputs.snmp.table]]"
			fieldHdr = "[[inputs.snmp.table.field]]"
		}
		for _, l := range lines {
			trim := strings.TrimSpace(l)
			switch {
			case trim == tableHdr:
				mode = "table"
			case trim == fieldHdr:
				mode = "field"
			case strings.HasPrefix(trim, "[["):
				mode = "other"
			case strings.HasPrefix(trim, "oid =") && mode == "table":
				if v, ok := strings.CutPrefix(trim, `oid = "`); ok && strings.HasSuffix(v, `"`) {
					roots = append(roots, strings.TrimSuffix(v, `"`))
				}
			}
		}
	case model.GenEngineSnmpYml:
		// YAML：walk: 键下连续 "- OID" 列表项。
		inWalk := false
		for _, l := range lines {
			trim := strings.TrimSpace(l)
			switch {
			case strings.HasPrefix(l, "    walk:"):
				inWalk = true
			case inWalk && strings.HasPrefix(trim, "- ") && strings.HasPrefix(l, "      "):
				roots = append(roots, strings.TrimSpace(strings.TrimPrefix(trim, "- ")))
			case inWalk:
				inWalk = false
			}
		}
	}
	return roots
}

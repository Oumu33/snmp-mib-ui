package configgen

import "testing"

// lacp_agg / hp_cpq 登记与 MIB 原文逐 OID 对账（2026-11-28 分歧核对定版）。
// 期望值来源：IEEE8023-LAG-MIB（LibreNMS 官方仓原文，lagMIB 根
// iso(1) member-body(2) us(840) ieee802dot3(10006) snmpmibs(300) 43）与
// CPQHLTH-MIB 原文逐节点解析。表 OID 记表节点本身（与 hrStorageTable
// 口径一致）；此前 lacp 两表误记 entry OID（…1.1.1.1/…2.1.1.1），已正。
func TestMIBSourceLacpHp(t *testing.T) {
	want := map[string]map[string]string{
		"lacp_agg": {
			"dot3adAggTable":                 "1.2.840.10006.300.43.1.1.1",
			"dot3adAggActorSystemPriority":   "1.2.840.10006.300.43.1.1.1.1.3",
			"dot3adAggAggregateOrIndividual": "1.2.840.10006.300.43.1.1.1.1.5",
			"dot3adAggActorOperKey":          "1.2.840.10006.300.43.1.1.1.1.7",
			"dot3adAggPortTable":             "1.2.840.10006.300.43.1.2.1",
			"dot3adAggPortActorOperKey":      "1.2.840.10006.300.43.1.2.1.1.5",
			"dot3adAggPortSelectedAggID":     "1.2.840.10006.300.43.1.2.1.1.12",
			"dot3adAggPortAttachedAggID":     "1.2.840.10006.300.43.1.2.1.1.13",
			"dot3adAggPortActorOperState":    "1.2.840.10006.300.43.1.2.1.1.21",
		},
		"hp_cpq": {
			"cpqHeTemperatureTable":                 "1.3.6.1.4.1.232.6.2.6.8",
			"cpqHeTemperatureCelsius":               "1.3.6.1.4.1.232.6.2.6.8.1.4",
			"cpqHeTemperatureCondition":             "1.3.6.1.4.1.232.6.2.6.8.1.6",
			"cpqHeTemperatureHwLocation":            "1.3.6.1.4.1.232.6.2.6.8.1.8",
			"cpqHeFltTolFanTable":                   "1.3.6.1.4.1.232.6.2.6.7",
			"cpqHeFltTolFanCondition":               "1.3.6.1.4.1.232.6.2.6.7.1.9",
			"cpqHeFltTolFanHwLocation":              "1.3.6.1.4.1.232.6.2.6.7.1.11",
			"cpqHeFltTolFanCurrentSpeed":            "1.3.6.1.4.1.232.6.2.6.7.1.12",
			"cpqHeFltTolPowerSupplyTable":           "1.3.6.1.4.1.232.6.2.9.3",
			"cpqHeFltTolPowerSupplyCondition":       "1.3.6.1.4.1.232.6.2.9.3.1.4",
			"cpqHeFltTolPowerSupplyCapacityUsed":    "1.3.6.1.4.1.232.6.2.9.3.1.7",
			"cpqHeFltTolPowerSupplyCapacityMaximum": "1.3.6.1.4.1.232.6.2.9.3.1.8",
			"cpqHeFltTolPowerSupplyHwLocation":      "1.3.6.1.4.1.232.6.2.9.3.1.15",
		},
	}
	for modName, tables := range want {
		mod := RegistryModule(modName)
		if mod == nil {
			t.Fatalf("模块 %s 未登记", modName)
		}
		got := map[string]string{}
		for _, tb := range mod.Tables {
			got[tb.Name] = tb.OID
			for _, c := range tb.Columns {
				got[c.Name] = c.OID
			}
		}
		for name, oid := range tables {
			if got[name] != oid {
				t.Errorf("%s.%s: 登记 %s ≠ MIB 原文 %s", modName, name, got[name], oid)
			}
		}
	}
}

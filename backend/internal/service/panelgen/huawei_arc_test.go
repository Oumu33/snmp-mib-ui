package panelgen

import (
	"strings"
	"testing"
)

//  回归：华为 HUAWEI-ENTITY-EXTENT-MIB 根弧曾误写 2011.5.31（少一段 25），
// 7 符号全为死 OID。正确根弧 = 1.3.6.1.4.1.2011.5.25.31（审计双证：oidref 节点
// 命名核 + mibsem ::= 链实算）。本测试把实算正确值钉死，防再犯。
func TestHuaweiEntityExtentArc(t *testing.T) {
	want := map[string]string{
		"hwEntityCpuUsage":           "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.5",
		"hwEntityMemUsage":           "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.7",
		"hwEntityTemperature":        "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.11",
		"hwEntityOpticalTxPower":     "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.9",
		"hwEntityOpticalRxPower":     "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.8",
		"hwEntityOpticalTemperature": "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.5",
		"hwEntityFanState":           "1.3.6.1.4.1.2011.5.25.31.1.1.10.1.7",
	}
	for sym, oid := range want {
		m, ok := Lookup(sym)
		if !ok {
			t.Errorf("符号 %s 不在册", sym)
			continue
		}
		if m.OID != oid {
			t.Errorf("符号 %s OID = %s, want %s（ 实算）", sym, m.OID, oid)
		}
	}
	// 死弧全集守卫：任一映射不许再含 2011.5.31. 弧段。
	for i := range Mappings {
		if strings.Contains(Mappings[i].OID, "2011.5.31.") {
			t.Errorf("映射 %s 仍含死弧 OID %s", Mappings[i].Symbol, Mappings[i].OID)
		}
	}
}

package configgen

import (
	"strings"
	"testing"
)

//  回归：configgen 语义登记里华为 hwEntity 三表（状态/光/风扇）曾同根误写
// 2011.5.31 死弧（少一段 25）。正确根弧 = 1.3.6.1.4.1.2011.5.25.31。
// 本测试遍历全登记 OID：死弧零容忍 + 关键节点逐条钉值。
func TestHuaweiEntityExtentArc(t *testing.T) {
	wantCols := map[string]string{
		"hwEntityCpuUsage":           "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.5",
		"hwEntityMemUsage":           "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.7",
		"hwEntityTemperature":        "1.3.6.1.4.1.2011.5.25.31.1.1.1.1.11",
		"hwEntityOpticalTxPower":     "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.9",
		"hwEntityOpticalRxPower":     "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.8",
		"hwEntityOpticalTemperature": "1.3.6.1.4.1.2011.5.25.31.1.1.3.1.5",
		"hwEntityFanState":           "1.3.6.1.4.1.2011.5.25.31.1.1.10.1.7",
	}
	wantTables := map[string]string{
		"hwEntityStateTable":       "1.3.6.1.4.1.2011.5.25.31.1.1.1.1",
		"hwEntityOpticalInfoTable": "1.3.6.1.4.1.2011.5.25.31.1.1.3.1",
		"hwEntityFanTable":         "1.3.6.1.4.1.2011.5.25.31.1.1.10.1",
	}
	gotCols := map[string]string{}
	gotTables := map[string]string{}
	for _, mod := range registry {
		for _, s := range mod.Scalars {
			if strings.Contains(s.OID, "2011.5.31.") {
				t.Errorf("标量 %s 仍含死弧 OID %s", s.Name, s.OID)
			}
		}
		for _, tb := range mod.Tables {
			if strings.Contains(tb.OID, "2011.5.31.") {
				t.Errorf("表 %s 仍含死弧 OID %s", tb.Name, tb.OID)
			}
			gotTables[tb.Name] = tb.OID
			for _, c := range tb.Columns {
				if strings.Contains(c.OID, "2011.5.31.") {
					t.Errorf("列 %s 仍含死弧 OID %s", c.Name, c.OID)
				}
				gotCols[c.Name] = c.OID
			}
		}
	}
	for name, oid := range wantCols {
		if gotCols[name] != oid {
			t.Errorf("列 %s OID = %q, want %s（ 实算）", name, gotCols[name], oid)
		}
	}
	for name, oid := range wantTables {
		if gotTables[name] != oid {
			t.Errorf("表 %s OID = %q, want %s（ 实算）", name, gotTables[name], oid)
		}
	}
}

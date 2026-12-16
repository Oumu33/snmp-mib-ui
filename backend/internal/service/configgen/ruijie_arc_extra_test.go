package configgen

import (
	"strings"
	"testing"
)

//  回归：configgen 语义登记 ruijie_entity 曾为二手清单错根——模块号贴到 ruijie 根下、
// 整段丢掉 switchMib(.10)→ruijieMgmt(.2) 中间链（同型华为  死弧）。正确根链
// = ruijie(4881)→products(.1)→switch(.1)→switchMib(.10)→ruijieMgmt(.2)，由 RUIJIE-SMI 原文
// 钉死；模块号以各自原文件为准：SYSTEM=1、MEMORY=35、PROCESS=36、FIBER=105（LibreNMS
// mibs/ruijie 原文逐符号实算）。本测试遍历全登记 OID：错根零容忍 + 关键节点逐条钉值。
func TestRuijieEntityArc(t *testing.T) {
	wantScalars := map[string]string{
		"ruijieSystemTemperature": "1.3.6.1.4.1.4881.1.1.10.2.1.1.16",
	}
	wantTables := map[string]string{
		"ruijieNodeCPUTotalTable":          "1.3.6.1.4.1.4881.1.1.10.2.36.1.2.1",
		"ruijieMemoryPoolUtilizationTable": "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1",
		"ruijieSystemFanIsNormalTable":     "1.3.6.1.4.1.4881.1.1.10.2.1.1.21.1",
		"ruijieFiberTable":                 "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1",
	}
	wantCols := map[string]string{
		"ruijieNodeCPUTotalName":             "1.3.6.1.4.1.4881.1.1.10.2.36.1.2.1.2",
		"ruijieNodeCPUTotal5min":             "1.3.6.1.4.1.4881.1.1.10.2.36.1.2.1.5",
		"ruijieMemoryPoolName":               "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1.2",
		"ruijieMemoryPoolCurrentUtilization": "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1.3",
		"ruijieMemoryPoolUsed":               "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1.7",
		"ruijieSystemFanIsNormal":            "1.3.6.1.4.1.4881.1.1.10.2.1.1.21.1.2",
		"ruijieSystemFanName":                "1.3.6.1.4.1.4881.1.1.10.2.1.1.21.1.3",
		"ruijieSystemFanSpeed":               "1.3.6.1.4.1.4881.1.1.10.2.1.1.21.1.4",
		"ruijieFiberPortDescr":               "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.2",
		"ruijieFiberTemp":                    "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.17",
		"ruijieFiberVoltage":                 "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.19",
		"ruijieFiberBias":                    "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.21",
		"ruijieFiberRXpowerIntegerpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.31",
		"ruijieFiberRXpowerDecimalpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.32",
		"ruijieFiberTXpowerIntegerpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.51",
		"ruijieFiberTXpowerDecimalpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.52",
	}
	gotScalars := map[string]string{}
	gotTables := map[string]string{}
	gotCols := map[string]string{}
	for _, mod := range registry {
		// 错根零容忍：登记内所有 4881 私有弧必须挂在 ruijieMgmt（4881.1.1.10.2）之下——
		// 缺 switchMib(.10)/ruijieMgmt(.2) 中间链的二手清单错根一次全逮。
		for _, s := range mod.Scalars {
			if strings.HasPrefix(s.OID, "1.3.6.1.4.1.4881.") && !strings.HasPrefix(s.OID, "1.3.6.1.4.1.4881.1.1.10.2.") {
				t.Errorf("标量 %s 不在 ruijieMgmt 子树（缺 .10.2 中间链）：%s", s.Name, s.OID)
			}
			if strings.HasPrefix(s.Name, "ruijie") {
				gotScalars[s.Name] = s.OID
			}
		}
		for _, tb := range mod.Tables {
			if strings.HasPrefix(tb.OID, "1.3.6.1.4.1.4881.") && !strings.HasPrefix(tb.OID, "1.3.6.1.4.1.4881.1.1.10.2.") {
				t.Errorf("表 %s 不在 ruijieMgmt 子树（缺 .10.2 中间链）：%s", tb.Name, tb.OID)
			}
			if strings.HasPrefix(tb.Name, "ruijie") {
				gotTables[tb.Name] = tb.OID
			}
			for _, c := range tb.Columns {
				if strings.HasPrefix(c.OID, "1.3.6.1.4.1.4881.") && !strings.HasPrefix(c.OID, "1.3.6.1.4.1.4881.1.1.10.2.") {
					t.Errorf("列 %s 不在 ruijieMgmt 子树（缺 .10.2 中间链）：%s", c.Name, c.OID)
				}
				if strings.HasPrefix(c.Name, "ruijie") {
					gotCols[c.Name] = c.OID
				}
			}
		}
	}
	for name, oid := range wantScalars {
		if gotScalars[name] != oid {
			t.Errorf("标量 %s OID = %q, want %s（RUIJIE-SYSTEM-MIB 原文实算）", name, gotScalars[name], oid)
		}
	}
	for name, oid := range wantTables {
		if gotTables[name] != oid {
			t.Errorf("表 %s OID = %q, want %s（各行模块原文实算）", name, gotTables[name], oid)
		}
	}
	for name, oid := range wantCols {
		if gotCols[name] != oid {
			t.Errorf("列 %s OID = %q, want %s（各行模块原文实算）", name, gotCols[name], oid)
		}
	}
}

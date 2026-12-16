package panelgen

import (
	"strings"
	"testing"
)

//  回归：panelgen 品牌包·锐捷条目曾与 configgen 同批二手清单错根——模块号贴
// ruijie 根下、丢 switchMib(.10)→ruijieMgmt(.2) 中间链。正确根链 =
// 1.3.6.1.4.1.4881.1.1.10.2（RUIJIE-SMI 原文钉死），各行模块原文实算钉值：
// PROCESS=36、MEMORY=35、SYSTEM=1、FIBER=105。复合条目 OID 锚=同表 Entry 根。
func TestRuijieBrandPackArc(t *testing.T) {
	want := map[string]string{
		"ruijieNodeCPUTotal5min":             "1.3.6.1.4.1.4881.1.1.10.2.36.1.2.1.5",
		"ruijieMemoryPoolCurrentUtilization": "1.3.6.1.4.1.4881.1.1.10.2.35.1.1.1.3",
		"ruijieSystemTemperature":            "1.3.6.1.4.1.4881.1.1.10.2.1.1.16",
		"ruijieFiberTemp":                    "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.17",
		"ruijieFiberRXpowerIntegerpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.31",
		"ruijieFiberRXpowerDecimalpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.32",
		"ruijieFiberTXpowerIntegerpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.51",
		"ruijieFiberTXpowerDecimalpart":      "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1.52",
		"ruijieFiberRxPower":                 "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1",
		"ruijieFiberTxPower":                 "1.3.6.1.4.1.4881.1.1.10.2.105.1.1.1",
		"ruijieSystemFanIsNormal":            "1.3.6.1.4.1.4881.1.1.10.2.1.1.21.1.2",
	}
	for sym, oid := range want {
		m, ok := Lookup(sym)
		if !ok {
			t.Errorf("符号 %s 不在册", sym)
			continue
		}
		if m.OID != oid {
			t.Errorf("符号 %s OID = %s, want %s（各行模块原文实算）", sym, m.OID, oid)
		}
	}
	// 复合条目子符号引用核对：PairInteger/PairFraction 必须与操作数在册符号同名。
	for _, sym := range []string{"ruijieFiberRxPower", "ruijieFiberTxPower"} {
		m, ok := Lookup(sym)
		if !ok {
			continue
		}
		for _, ref := range []string{m.PairInteger, m.PairFraction} {
			if _, ok := Lookup(ref); !ok {
				t.Errorf("复合 %s 子符号 %s 不在册", sym, ref)
			}
		}
	}
	// 错根全集守卫：任一映射不许再挂错根（缺 .10.2 中间链的 4881 弧段）。
	for i := range Mappings {
		if strings.HasPrefix(Mappings[i].OID, "1.3.6.1.4.1.4881.") && !strings.HasPrefix(Mappings[i].OID, "1.3.6.1.4.1.4881.1.1.10.2.") {
			t.Errorf("映射 %s 不在 ruijieMgmt 子树（缺 .10.2 中间链）：%s", Mappings[i].Symbol, Mappings[i].OID)
		}
	}
}

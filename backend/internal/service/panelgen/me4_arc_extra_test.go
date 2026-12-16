package panelgen

import (
	"strings"
	"testing"
)

//  回归：panelgen 品牌包·ME4 条目官方原文逐弧钉值——模块锚＝connSet={fcmgmt 1}
// （FCMGMT-MIB.mib 原文行 67/71 定版，fcMgmtMIB=1.3.6.1.3.94）：connUnitTable=.1.6、
// SensorTable=.1.8、PortTable=.1.10；列号=原文 OBJECT-TYPE ::= 实算。7 条映射 OID 与
// 原文定义逐字一致；connUnitPortStatus 3 号枚举原文定版 ok（旧 ready 系他版变体）。
// 错根零容忍守卫：任一 FCGMT-MIB 映射不许越出 connSet 业务子树（94.1.*）——事件弧
// 94.0.*（trap 参考条目不进面板映射表）与其它弧段一律拒收。
func TestME4BrandPackArc(t *testing.T) {
	want := map[string]string{
		"connUnitStatus":       "1.3.6.1.3.94.1.6.1.6",
		"connUnitState":        "1.3.6.1.3.94.1.6.1.5",
		"connUnitUpTime":       "1.3.6.1.3.94.1.6.1.9",
		"connUnitPortStatus":   "1.3.6.1.3.94.1.10.1.7",
		"connUnitPortState":    "1.3.6.1.3.94.1.10.1.6",
		"connUnitPortSpeed":    "1.3.6.1.3.94.1.10.1.15",
		"connUnitSensorStatus": "1.3.6.1.3.94.1.8.1.4",
	}
	for sym, oid := range want {
		m, ok := Lookup(sym)
		if !ok {
			t.Errorf("符号 %s 不在册", sym)
			continue
		}
		if m.OID != oid {
			t.Errorf("符号 %s OID = %s, want %s（官方原文逐弧实算）", sym, m.OID, oid)
		}
		if !m.Verified {
			t.Errorf("符号 %s Verified=false—— 原文逐弧已核应转正（生成闸放行口径）", sym)
		}
	}
	// 枚举原文定版钉值（ 改正面）：3 号=ok；6-8（notparticipating/initializing/bypass）
	// 标签原文已核、枚举登记待实机核验后补（禁涂绿）；原文无 ols(9)/other(10)。
	m, ok := Lookup("connUnitPortStatus")
	if !ok {
		t.Fatal("connUnitPortStatus 不在册")
	}
	if m.Enum[3] != "ok" {
		t.Errorf("connUnitPortStatus 枚举 3 = %q, want \"ok\"（FCMGMT-MIB.mib 行987-1004 定版）", m.Enum[3])
	}
	if _, exists := m.Enum[9]; exists {
		t.Errorf("connUnitPortStatus 枚举不得登记 9（ols 原文不存在）")
	}
	// 错根全集守卫：任一 FCGMT-MIB 映射必须挂在 connSet 业务子树（1.3.6.1.3.94.1.）——
	// 缺 .1 中间链（贴 fcMgmtMIB 根/事件弧/其它弧段）即为错根，零容忍。
	for i := range Mappings {
		if Mappings[i].MIB == "FCMGMT-MIB" && !strings.HasPrefix(Mappings[i].OID, "1.3.6.1.3.94.1.") {
			t.Errorf("映射 %s 不在 connSet 业务子树（错根零容忍）：%s", Mappings[i].Symbol, Mappings[i].OID)
		}
	}
}

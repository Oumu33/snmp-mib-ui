package mibsem

import (
	"strings"
	"testing"
)

// me4_arc__test.go ——  回归：ME4 编目 33 条 OID 逐弧钉值（官方原文
// me4-A03.zip→内部台账 逐行实算）。表锚＝connSet={fcmgmt 1}
// （原文行 67/71 定版，fcMgmtMIB=1.3.6.1.3.94）：connUnitTable=.1.6、RevsTable=.1.7、
// SensorTable=.1.8、PortTable=.1.10；列号=原文 SEQUENCE/OBJECT-TYPE ::= 实算。
// 待核例外钉定：connUnitVendorId 本版原文无此列（connUnit 表止于 connUnitEventCurrID(28)），
// OID 维持公开文本所载 .1.31 原样、Pending=true（禁猜弧、禁删条装没）。
func TestME4CatalogArcs(t *testing.T) {
	want := map[string]string{
		// connSet 标量（原文行 100-110：uNumber ::= { connSet 1 }）
		"uNumber": "1.3.6.1.3.94.1.1",
		// connUnitTable（原文行 172： ::= { connSet 6 }；connUnitEntry={connUnitTable 1}，
		// 列号=原文 ::= { connUnitEntry N } 实算）
		"connUnitId":         "1.3.6.1.3.94.1.6.1.1",
		"connUnitGlobalId":   "1.3.6.1.3.94.1.6.1.2",
		"connUnitType":       "1.3.6.1.3.94.1.6.1.3",
		"connUnitNumports":   "1.3.6.1.3.94.1.6.1.4",
		"connUnitState":      "1.3.6.1.3.94.1.6.1.5",
		"connUnitStatus":     "1.3.6.1.3.94.1.6.1.6",
		"connUnitProduct":    "1.3.6.1.3.94.1.6.1.7",
		"connUnitSn":         "1.3.6.1.3.94.1.6.1.8",
		"connUnitUpTime":     "1.3.6.1.3.94.1.6.1.9",
		"connUnitNumSensors": "1.3.6.1.3.94.1.6.1.14",
		"connUnitName":       "1.3.6.1.3.94.1.6.1.20",
		"connUnitVendorId":   "1.3.6.1.3.94.1.6.1.31", // 待核例外：本版原文无此列，禁猜弧改值
		// connUnitRevsTable（原文行 625： ::= { connSet 7 }）
		"connUnitRevsUnitId":      "1.3.6.1.3.94.1.7.1.1",
		"connUnitRevsIndex":       "1.3.6.1.3.94.1.7.1.2",
		"connUnitRevsRevId":       "1.3.6.1.3.94.1.7.1.3",
		"connUnitRevsDescription": "1.3.6.1.3.94.1.7.1.4",
		// connUnitSensorTable（原文行 697： ::= { connSet 8 }）
		"connUnitSensorUnitId":         "1.3.6.1.3.94.1.8.1.1",
		"connUnitSensorIndex":          "1.3.6.1.3.94.1.8.1.2",
		"connUnitSensorName":           "1.3.6.1.3.94.1.8.1.3",
		"connUnitSensorStatus":         "1.3.6.1.3.94.1.8.1.4",
		"connUnitSensorInfo":           "1.3.6.1.3.94.1.8.1.5",
		"connUnitSensorMessage":        "1.3.6.1.3.94.1.8.1.6",
		"connUnitSensorType":           "1.3.6.1.3.94.1.8.1.7",
		"connUnitSensorCharacteristic": "1.3.6.1.3.94.1.8.1.8",
		// connUnitPortTable（原文行 842： ::= { connSet 10 }）
		"connUnitPortUnitId": "1.3.6.1.3.94.1.10.1.1",
		"connUnitPortIndex":  "1.3.6.1.3.94.1.10.1.2",
		"connUnitPortType":   "1.3.6.1.3.94.1.10.1.3",
		"connUnitPortState":  "1.3.6.1.3.94.1.10.1.6",
		"connUnitPortStatus": "1.3.6.1.3.94.1.10.1.7",
		"connUnitPortWwn":    "1.3.6.1.3.94.1.10.1.10",
		"connUnitPortFCId":   "1.3.6.1.3.94.1.10.1.11",
		"connUnitPortSpeed":  "1.3.6.1.3.94.1.10.1.15",
	}
	rows := ME4Symbols()
	if len(rows) != len(want) {
		t.Fatalf("编目条数=%d，钉值表 %d 条——两侧须同步（漂移即红）", len(rows), len(want))
	}
	for _, s := range rows {
		oid, ok := want[s.Symbol]
		if !ok {
			t.Errorf("符号 %s 无钉值条目——新编目须先入钉值表", s.Symbol)
			continue
		}
		if s.OID != oid {
			t.Errorf("符号 %s OID = %s, want %s（官方原文逐弧实算）", s.Symbol, s.OID, oid)
		}
	}
	// 待核例外钉定：vendorId 必须 Pending=true、其余 32 条一律 Pending=false
	for _, s := range rows {
		if s.Symbol == "connUnitVendorId" {
			if !s.Pending {
				t.Errorf("connUnitVendorId 必须保持 Pending=true（本版原文无此列——禁无依据翻已核）")
			}
			continue
		}
		if s.Pending {
			t.Errorf("符号 %s Pending=true—— 原文逐弧已核应转正", s.Symbol)
		}
	}
	// 枚举原文定版钉值（ 改正面）：connUnitPortStatus 3 号=ok（旧 ready 系他版变体）、
	// 8 值止于 bypass(8)（无 ols(9)）；connUnitPortState 4 值（无 diagnostics(5)）；
	// SensorCharacteristic 9 值（无 door(10)）；FcUnitType 14 值。
	for sym, note := range map[string]string{
		"connUnitPortStatus":           "unknown(1),unused(2),ok(3),warning(4),failure(5),notparticipating(6),initializing(7),bypass(8)",
		"connUnitPortState":            "unknown(1),online(2),offline(3),bypassed(4)",
		"connUnitSensorCharacteristic": "unknown(1),other(2),temperature(3),pressure(4),emf(5),currentValue(6),airflow(7),frequency(8),power(9)",
	} {
		s, ok := ME4LookupSymbol(sym)
		if !ok {
			t.Errorf("符号 %s 不在册", sym)
			continue
		}
		if s.EnumNote != note {
			t.Errorf("符号 %s EnumNote 与原文定版不符：\n got %s\nwant %s", sym, s.EnumNote, note)
		}
	}
	if s, _ := ME4LookupSymbol("connUnitType"); !strings.Contains(s.EnumNote, "storage-access-device(14)") || strings.Contains(s.EnumNote, "wdm(15)") {
		t.Errorf("connUnitType EnumNote 应按原文定版 14 值（止于 storage-access-device(14)，无 wdm(15)）：%s", s.EnumNote)
	}
}

package api

import (
	"strings"
	"testing"
)

//  #3 变量链：模板组装时仅光模块面跟随 $index（其值域＝光口实体名）；
// 风扇/板卡温度同为 entPhysicalName 索引但实体不在光口值域内，不跟随；
// 接口面（ifName，不同命名空间）亦不跟随。
func TestAssembleTemplateIndexChain(t *testing.T) {
	ent, err := assemblePanelDef(assembleItem{Source: "snmp", Symbol: "hwEntityOpticalTxPower", Template: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ent.PromQL, `entPhysicalName=~"$index"`) || !strings.Contains(ent.PromQL, `device_name="$device"`) {
		t.Fatalf("光模块模板面板应带 $device+$index 链: %s", ent.PromQL)
	}
	for _, sym := range []string{"hwEntityFanState", "hwEntityTemperature"} {
		other, err := assemblePanelDef(assembleItem{Source: "snmp", Symbol: sym, Template: true})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(other.PromQL, "$index") {
			t.Fatalf("%s 实体不在 $index 光口值域内，不应跟随: %s", sym, other.PromQL)
		}
	}
	iface, err := assemblePanelDef(assembleItem{Source: "snmp", Symbol: "ifHCInOctets", Template: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(iface.PromQL, "$index") {
		t.Fatalf("接口面不应跟随 $index（命名空间不同）: %s", iface.PromQL)
	}
	if !strings.Contains(iface.PromQL, `device_name="$device"`) {
		t.Fatalf("接口模板面板应带 $device: %s", iface.PromQL)
	}
}

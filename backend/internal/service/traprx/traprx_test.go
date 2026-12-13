package traprx

import (
	"net"
	"testing"

	"github.com/gosnmp/gosnmp"
)

func TestParsePacketV2cLinkDown(t *testing.T) {
	pkt := &gosnmp.SnmpPacket{
		Version: gosnmp.Version2c,
		Variables: []gosnmp.SnmpPDU{
			{Name: ".1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(123456)},
			{Name: ".1.3.6.1.6.3.1.1.4.1.0", Type: gosnmp.ObjectIdentifier, Value: ".1.3.6.1.6.3.1.1.5.3"},
			{Name: ".1.3.6.1.2.1.2.2.1.1.3", Type: gosnmp.Integer, Value: 3},
		},
	}
	ev := ParsePacket(pkt, &net.UDPAddr{IP: net.ParseIP("192.0.2.121"), Port: 161})
	if ev.TrapName != "linkDown" || ev.TrapOID != "1.3.6.1.6.3.1.1.5.3" || ev.Severity != "warn" {
		t.Errorf("v2c linkDown 解析错: %+v", ev)
	}
	if ev.SysUpTime != "123456" || ev.SourceIP != "192.0.2.121" || len(ev.Varbinds) != 3 {
		t.Errorf("varbind/sysUpTime 错: %+v", ev)
	}
}

func TestParsePacketV1GenericAndEnterprise(t *testing.T) {
	pkt := &gosnmp.SnmpPacket{Version: gosnmp.Version1}
	pkt.Enterprise = ".1.3.6.1.4.1.2011"
	pkt.GenericTrap = 2 // linkDown
	pkt.SpecificTrap = 0
	ev := ParsePacket(pkt, nil)
	if ev.TrapName != "linkDown" || ev.TrapOID != "1.3.6.1.6.3.1.1.5.3" || ev.Enterprise != "1.3.6.1.4.1.2011" {
		t.Errorf("v1 generic 解析错: %+v", ev)
	}
	pkt.GenericTrap = 6
	pkt.SpecificTrap = 42
	ev = ParsePacket(pkt, nil)
	if ev.TrapName != "enterpriseSpecific" || ev.TrapOID != "1.3.6.1.4.1.2011.0.42" {
		t.Errorf("v1 enterpriseSpecific 解析错: %+v", ev)
	}
}

func TestTrapNameUnknown(t *testing.T) {
	if TrapNameForOID("1.3.6.1.4.1.99999.0.1") != "unknown" {
		t.Error("未知 trap OID 应 unknown 显形")
	}
	if TrapNameForOID(".1.3.6.1.6.3.1.1.5.4") != "linkUp" {
		t.Error("linkUp 映射错")
	}
}

func TestPortFromEnv(t *testing.T) {
	t.Setenv("MIBUI_TRAP_PORT", "")
	if PortFromEnv() != 1162 {
		t.Error("缺省应 1162")
	}
	t.Setenv("MIBUI_TRAP_PORT", "0")
	if PortFromEnv() != 0 {
		t.Error("0 应关闭")
	}
	t.Setenv("MIBUI_TRAP_PORT", "abc")
	if PortFromEnv() != 1162 {
		t.Error("非法应回退 1162")
	}
	t.Setenv("MIBUI_TRAP_PORT", "162")
	if PortFromEnv() != 162 {
		t.Error("162 应生效")
	}
}

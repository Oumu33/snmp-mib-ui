package configgen

import "testing"

func TestIdentifyVendor(t *testing.T) {
	if v := IdentifyVendor("1.3.6.1.2.1.1.1.0"); v.Kind != "standard" {
		t.Errorf("标准 MIB 应 standard: %+v", v)
	}
	if v := IdentifyVendor("1.3.6.1.4.1.674.10892.1"); v.Enterprise != 674 || v.Brand == "unknown" {
		t.Errorf("Dell 674 应识别: %+v", v)
	}
	if v := IdentifyVendor("1.3.6.1.4.1.999999.1"); v.Brand != "unknown" || v.Enterprise != 999999 {
		t.Errorf("未登记应显形 unknown: %+v", v)
	}
}

func TestCompileCheck(t *testing.T) {
	good := "TEST-MIB DEFINITIONS ::= BEGIN\nIMPORTS\n  OBJECT-TYPE FROM SNMPv2-SMI;\nfoo OBJECT-TYPE\n  SYNTAX Integer32\n  MAX-ACCESS read-only\n  STATUS current\n  DESCRIPTION \"x\"\n  ::= { 1 3 6 }\nEND\n"
	if errs := CompileCheck(good); len(errs) != 0 {
		t.Errorf("合法 MIB 不应报错: %+v", errs)
	}
	bad := "TEST-MIB DEFINITIONS ::= BEGIN\nfoo OBJECT-TYPE\n  MAX-ACCESS read-only\n"
	errs := CompileCheck(bad)
	found := map[string]bool{}
	for _, e := range errs {
		found[e.Message] = true
		if e.Line <= 0 {
			t.Errorf("错误须带行号: %+v", e)
		}
	}
	if len(errs) < 3 {
		t.Errorf("坏 MIB 应报多条: %+v", errs)
	}
}

func TestBaselineCompare(t *testing.T) {
	d := BaselineCompare(
		[]BaselineSample{{OID: "1.1", Value: 10}, {OID: "1.2", Value: 5}, {OID: "1.3", Value: 1}},
		[]BaselineSample{{OID: "1.1", Value: 12}, {OID: "1.2", Value: 5}, {OID: "1.4", Value: 9}},
	)
	m := map[string]string{}
	for _, x := range d {
		m[x.OID] = x.Status
	}
	if m["1.1"] != "changed" || m["1.2"] != "unchanged" || m["1.3"] != "missing" || m["1.4"] != "new" {
		t.Errorf("基线对比状态错: %+v", d)
	}
}

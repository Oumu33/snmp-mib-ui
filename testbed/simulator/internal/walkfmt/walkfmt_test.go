package walkfmt

import (
	"strings"
	"testing"
)

const sample = `.1.3.6.1.2.1.1.1.0 = STRING: "Linux evan-VVP 7.0.0-38-generic"
.1.3.6.1.2.1.1.2.0 = OID: .1.3.6.1.4.1.8072.3.2.10
.1.3.6.1.2.1.1.3.0 = Timeticks: (8037817) 22:19:38.17
.1.3.6.1.2.1.2.2.1.3.1 = INTEGER: 24
.1.3.6.1.2.1.2.2.1.5.4 = Gauge32: 0
.1.3.6.1.2.1.2.2.1.10.1 = Counter32: 40068669
.1.3.6.1.2.1.31.1.1.1.6.1 = Counter64: 18446744073709551615
.1.3.6.1.2.1.2.2.1.6.1 = ""
.1.3.6.1.2.1.2.2.1.6.2 = Hex-STRING: 00 0C 29 7E B7 80
	11 22 33
.1.3.6.1.2.1.1.4.0 = IpAddress: 127.0.0.1
.1.3.6.1.2.1.1.7.0 = INTEGER: up(1)
.1.3.6.1.2.1.1.5.0 = STRING: bare value
# comment line

.1.3.6.1.2.1.1.9.0 = STRING: "esc \" q \\ end"
`

func TestParseSample(t *testing.T) {
	vbs, err := ParseFileText(sample)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(vbs) != 13 {
		t.Fatalf("varbinds=%d want 13", len(vbs))
	}
	cases := []struct {
		oid string
		typ Type
	}{
		{"1.3.6.1.2.1.1.1.0", TypeString},
		{"1.3.6.1.2.1.1.2.0", TypeOID},
		{"1.3.6.1.2.1.1.3.0", TypeTimeTicks},
		{"1.3.6.1.2.1.2.2.1.3.1", TypeInteger},
		{"1.3.6.1.2.1.2.2.1.5.4", TypeGauge32},
		{"1.3.6.1.2.1.2.2.1.10.1", TypeCounter32},
		{"1.3.6.1.2.1.31.1.1.1.6.1", TypeCounter64},
		{"1.3.6.1.2.1.2.2.1.6.1", TypeString},
		{"1.3.6.1.2.1.2.2.1.6.2", TypeHexString},
		{"1.3.6.1.2.1.1.4.0", TypeIpAddress},
		{"1.3.6.1.2.1.1.7.0", TypeInteger},
		{"1.3.6.1.2.1.1.5.0", TypeString},
		{"1.3.6.1.2.1.1.9.0", TypeString},
	}
	for i, c := range cases {
		if vbs[i].OID != c.oid {
			t.Errorf("vb[%d].OID=%s want %s", i, vbs[i].OID, c.oid)
		}
		if vbs[i].Type != c.typ {
			t.Errorf("vb[%d].Type=%s want %s", i, vbs[i].Type, c.typ)
		}
	}
	// 语义抽验
	if got := string(vbs[0].Bytes); !strings.HasPrefix(got, "Linux ") {
		t.Errorf("sysDescr value: %q", got)
	}
	if vbs[2].Int != 8037817 {
		t.Errorf("timeticks=%d", vbs[2].Int)
	}
	if vbs[6].Uint != 18446744073709551615 {
		t.Errorf("counter64 max parse got %d", vbs[6].Uint)
	}
	if vbs[7].Type != TypeString || len(vbs[7].Bytes) != 0 {
		t.Errorf("empty string: type=%s len=%d", vbs[7].Type, len(vbs[7].Bytes))
	}
	// 跨行 Hex-STRING 合并
	if want := []byte{0x00, 0x0C, 0x29, 0x7E, 0xB7, 0x80, 0x11, 0x22, 0x33}; string(vbs[8].Bytes) != string(want) {
		t.Errorf("hex continuation: %x", vbs[8].Bytes)
	}
	if vbs[9].Bytes[0] != 127 || vbs[9].Bytes[3] != 1 {
		t.Errorf("ip: %v", vbs[9].Bytes)
	}
	if vbs[10].Int != 1 {
		t.Errorf("enum integer=%d want 1", vbs[11].Int)
	}
	if string(vbs[12].Bytes) != `esc " q \ end` {
		t.Errorf("escaped string: %q", string(vbs[12].Bytes))
	}
}

func TestParseRejectsSymbolicOID(t *testing.T) {
	_, err := ParseFileText("SNMPv2-MIB::sysDescr.0 = STRING: \"x\"\n")
	if err == nil || !strings.Contains(err.Error(), "non-numeric OID") {
		t.Fatalf("want symbolic OID rejection, got %v", err)
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	_, err := ParseFileText("hello world\n")
	if err == nil {
		t.Fatal("want error for garbage line")
	}
}

func TestRoundTrip(t *testing.T) {
	vbs, err := ParseFileText(sample)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	var sb strings.Builder
	for _, v := range vbs {
		sb.WriteString(v.Line())
		sb.WriteString("\n")
	}
	again, err := ParseFileText(sb.String())
	if err != nil {
		t.Fatalf("reparse: %v", err)
	}
	if len(again) != len(vbs) {
		t.Fatalf("roundtrip count %d != %d", len(again), len(vbs))
	}
	for i := range vbs {
		a, b := vbs[i], again[i]
		if a.OID != b.OID || a.Type != b.Type || string(a.Bytes) != string(b.Bytes) ||
			a.Int != b.Int || a.Uint != b.Uint || a.OIDVal != b.OIDVal {
			t.Errorf("roundtrip mismatch at %d: %+v vs %+v", i, a, b)
		}
	}
}

func TestParseIndexed(t *testing.T) {
	recs, err := ParseIndexed(strings.Split(sample, "\n"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(recs) != 13 {
		t.Fatalf("records=%d want 13", len(recs))
	}
	// 跨行 Hex 记录覆盖两行原文
	hex := recs[8]
	if len(hex.RawLines) != 2 {
		t.Errorf("hex record raw lines=%d want 2", len(hex.RawLines))
	}
	// 首行行号正确（第 1 行起）
	if recs[0].LineNo != 1 || recs[1].LineNo != 2 {
		t.Errorf("line numbers %d/%d", recs[0].LineNo, recs[1].LineNo)
	}
}

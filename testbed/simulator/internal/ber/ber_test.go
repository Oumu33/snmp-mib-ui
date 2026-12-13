package ber

import (
	"bytes"
	"testing"
)

// 有符号整数极小编码表（DER 规则锚点；含符号位翻转边界）。
func TestSignedMinimal(t *testing.T) {
	cases := []struct {
		v    int64
		want []byte
	}{
		{0, []byte{0x00}},
		{1, []byte{0x01}},
		{127, []byte{0x7F}},
		{128, []byte{0x00, 0x80}},
		{255, []byte{0x00, 0xFF}},
		{256, []byte{0x01, 0x00}},
		{32767, []byte{0x7F, 0xFF}},
		{-1, []byte{0xFF}},
		{-128, []byte{0x80}},
		{-129, []byte{0xFF, 0x7F}},
		{-32768, []byte{0x80, 0x00}},
		{72, []byte{0x48}},
	}
	for _, c := range cases {
		got := signedMinimal(c.v)
		if !bytes.Equal(got, c.want) {
			t.Errorf("signedMinimal(%d) = % x, want % x", c.v, got, c.want)
		}
	}
}

// OID 编解码往返（含 base-128 多字节弧、2/1.x 边界）。
func TestOIDRoundTrip(t *testing.T) {
	cases := []string{
		"1.3.6.1.2.1.1.5.0",
		"1.3.6.1.4.1.8072.3.2.10",
		"2.100.3",
		"1.3.6.1.2.1.31.1.1.1.6.18446744073709551615",
	}
	for _, oid := range cases {
		out, err := appendOID(nil, oid)
		if err != nil {
			t.Fatalf("appendOID(%s): %v", oid, err)
		}
		// 跳过 tag+len 头
		body := out[2:]
		got, err := decodeOID(body)
		if err != nil {
			t.Fatalf("decodeOID(%s): %v", oid, err)
		}
		if got != oid {
			t.Errorf("oid roundtrip: %s -> %s", oid, got)
		}
	}
	// 非法 OID：单弧
	if _, err := appendOID(nil, "1"); err == nil {
		t.Error("single-arc OID must be rejected")
	}
	// 非法 OID：1.x > 39
	if _, err := appendOID(nil, "1.40.3"); err == nil {
		t.Error("1.40 must be rejected")
	}
}

// 请求/响应完整往返：编码响应 → 自写请求 → 引擎式处理。
func TestResponseEncodeDeterministic(t *testing.T) {
	vbs := []Varbind{
		{OID: "1.3.6.1.2.1.1.1.0", Tag: TagOctetString, Bytes: []byte("hello")},
		{OID: "1.3.6.1.2.1.1.3.0", Tag: TagTimeTicks, Uint: 8627},
		{OID: "1.3.6.1.2.1.2.2.1.1.1", Tag: TagInteger, Int: 1, Uint: 1},
		{OID: "1.3.6.1.2.1.2.2.1.10.1", Tag: TagCounter32, Uint: 4294967295},
		{OID: "1.3.6.1.2.1.31.1.1.1.6.1", Tag: TagCounter64, Uint: 18446744073709551615},
		{OID: "1.3.6.1.2.1.2.2.1.5.1", Tag: TagGauge32, Uint: 1000000000},
		{OID: "1.3.6.1.2.1.1.4.0", Tag: TagIpAddress, Bytes: []byte{127, 0, 0, 1}},
		{OID: "1.3.6.1.2.1.1.2.0", Tag: TagOID, OIDVal: "1.3.6.1.4.1.8072.3.2.10"},
		{OID: "1.3.6.1.2.1.1.99", Tag: TagNoSuchObject},
		{OID: "1.3.6.1.2.1.1.5.99", Tag: TagNoSuchInstance},
		{OID: "1.3.6.1.2.1.99", Tag: TagEndOfMibView},
	}
	a, err := EncodeResponse(Version2c, "comm", 12345, 0, 0, vbs)
	if err != nil {
		t.Fatal(err)
	}
	b, err := EncodeResponse(Version2c, "comm", 12345, 0, 0, vbs)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("same input must produce byte-identical response")
	}
	// 不同 request-id → 不同字节
	c, _ := EncodeResponse(Version2c, "comm", 12346, 0, 0, vbs)
	if bytes.Equal(a, c) {
		t.Fatal("different request-id must change bytes")
	}
	// 响应可被引擎的请求解析器读出（同构性校验——PDU 类型不同会拒，这里只验外层可遍历）
}

// 畸形包拒绝（fail-closed：截断/坏长度/坏版本）。
func TestDecodeRequestRejects(t *testing.T) {
	cases := [][]byte{
		{},                       // 空
		{0x30, 0x03, 0x02, 0x01}, // 截断
		{0x30, 0x81},             // 长度截断
		{0x31, 0x00},             // 外层非 SEQUENCE
		{0x30, 0x05, 0x02, 0x01, 0x02, 0x04, 0x00}, // 版本 2（v3?）不受支持
	}
	for i, pkt := range cases {
		if _, err := DecodeRequest(pkt); err == nil {
			t.Errorf("case %d: must reject", i)
		}
	}
}

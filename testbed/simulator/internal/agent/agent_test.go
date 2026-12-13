package agent

import (
	"bytes"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"mibui-fusion/testbed/simulator/internal/ber"
	"mibui-fusion/testbed/simulator/internal/corpus"
	"mibui-fusion/testbed/simulator/internal/walkfmt"
)

// 测试语料取自仓库语料库（本测试床自己的入库语料——验收 2 的比对基准）。
func mustLoadCorpus(t *testing.T) []*corpus.File {
	t.Helper()
	files, err := corpus.LoadDir("../../corpus/walks")
	if err != nil {
		t.Fatalf("load corpus: %v", err)
	}
	return files
}

func mustDevice(t *testing.T, f *corpus.File, community string) *Device {
	t.Helper()
	d, err := BuildDevice(Personality{Name: "t-" + f.Meta.CorpusID, Corpus: f.Meta.CorpusID, Community: community, Port: 10161}, f)
	if err != nil {
		t.Fatalf("build device: %v", err)
	}
	return d
}

// v2c GET 请求编码（测试辅助：直接经 ber 层组包）。
func mustGetReq(t *testing.T, rid int32, oids ...string) []byte {
	t.Helper()
	vbs := make([]ber.Varbind, len(oids))
	for i, o := range oids {
		vbs[i] = ber.Varbind{OID: o, Tag: ber.TagNull}
	}
	// 请求编码没有导出的便捷函数——用 EncodeResponse 的底层 writer 组装会失真；
	// 这里直接手工组 GET 请求（SEQUENCE{ver,comm,A0{rid,0,0,SEQ{vb}}}）。
	w := &reqWriter{}
	w.int(ber.Version2c)
	w.oct("sim-ro")
	w.pdu(ber.PDUGetRequest, rid, 0, 0, oids)
	return w.out()
}

type reqWriter struct{ b []byte }

func (w *reqWriter) int(v int64) {
	ib := signedInt(v)
	w.b = append(w.b, 0x02, byte(len(ib)))
	w.b = append(w.b, ib...)
}
func (w *reqWriter) oct(s string) {
	w.b = append(w.b, 0x04, byte(len(s)))
	w.b = append(w.b, s...)
}
func (w *reqWriter) oid(s string) {
	body := oidBytes(s)
	w.b = append(w.b, 0x06, byte(len(body)))
	w.b = append(w.b, body...)
}
func (w *reqWriter) vbNull(oid string) {
	inner := []byte{}
	ib := oidBytes(oid)
	inner = append(inner, 0x06, byte(len(ib)))
	inner = append(inner, ib...)
	inner = append(inner, 0x05, 0x00)
	w.b = append(w.b, 0x30, byte(len(inner)))
	w.b = append(w.b, inner...)
}
func (w *reqWriter) pdu(tag byte, rid int32, es, ei int, oids []string) {
	body := []byte{}
	rb := signedInt(int64(rid))
	body = append(body, 0x02, byte(len(rb)))
	body = append(body, rb...)
	body = append(body, 0x02, 0x01, byte(es), 0x02, 0x01, byte(ei))
	vl := &reqWriter{}
	for _, o := range oids {
		vl.vbNull(o)
	}
	body = append(body, 0x30, byte(len(vl.b)))
	body = append(body, vl.b...)
	w.b = append(w.b, tag, byte(len(body)))
	w.b = append(w.b, body...)
}
func (w *reqWriter) out() []byte {
	out := []byte{0x30, byte(len(w.b))}
	return append(out, w.b...)
}

func signedInt(v int64) []byte {
	switch {
	case v == 0:
		return []byte{0}
	case v > 0 && v <= 127:
		return []byte{byte(v)}
	default:
		var out []byte
		for x := v; x > 0; x >>= 8 {
			out = append([]byte{byte(x)}, out...)
		}
		if out[0]&0x80 != 0 {
			out = append([]byte{0}, out...)
		}
		return out
	}
}

func oidBytes(s string) []byte {
	parts := strings.Split(s, ".")
	body := []byte{byte(40*atoi(parts[0]) + atoi(parts[1]))}
	for _, p := range parts[2:] {
		v := uint64(atoi(p))
		if v < 128 {
			body = append(body, byte(v))
			continue
		}
		var tmp []byte
		for v > 0 {
			tmp = append([]byte{byte(v & 0x7F)}, tmp...)
			v >>= 7
		}
		for i := range tmp {
			if i < len(tmp)-1 {
				tmp[i] |= 0x80
			}
		}
		body = append(body, tmp...)
	}
	return body
}

func atoi(s string) int {
	n := 0
	for _, c := range s {
		n = n*10 + int(c-'0')
	}
	return n
}

// decodeResp 解析应答包（测试断言用）。
func decodeResp(t *testing.T, pkt []byte) (rid int32, errStatus, errIndex int, vbs []ber.Varbind) {
	t.Helper()
	if _, err := ber.DecodeRequest(pkt); err == nil {
		t.Fatalf("response parsed as request?!")
	}
	// 应答与请求同构（SEQUENCE/ver/comm/A2{...}）——借 DecodeRequest 不行（PDU 类型不同），
	// 简单手解：
	r := &simpleTLV{b: pkt}
	tag, body, err := r.next()
	if err != nil || tag != 0x30 {
		t.Fatalf("outer: %v", err)
	}
	r2 := &simpleTLV{b: body}
	_, _, _ = r2.next() // version
	_, _, _ = r2.next() // community
	pduTag, pduBody, err := r2.next()
	if err != nil {
		t.Fatalf("pdu: %v", err)
	}
	if pduTag != ber.PDUGetResponse {
		t.Fatalf("pdu tag %#x", pduTag)
	}
	r3 := &simpleTLV{b: pduBody}
	_, rb, _ := r3.next()
	rid = int32(signedIntVal(rb))
	_, eb, _ := r3.next()
	errStatus = int(signedIntVal(eb))
	_, ib, _ := r3.next()
	errIndex = int(signedIntVal(ib))
	_, vl, err := r3.next()
	if err != nil {
		t.Fatalf("varbind list: %v", err)
	}
	r4 := &simpleTLV{b: vl}
	for r4.i < len(r4.b) {
		_, vbody, err := r4.next()
		if err != nil {
			t.Fatalf("varbind: %v", err)
		}
		r5 := &simpleTLV{b: vbody}
		_, ob, _ := r5.next()
		oid, err := decodeOIDTest(ob)
		if err != nil {
			t.Fatalf("oid: %v", err)
		}
		vtag, vbody, _ := r5.next()
		vb := ber.Varbind{OID: oid, Tag: ber.Tag(vtag)}
		switch vb.Tag {
		case ber.TagInteger:
			vb.Int = signedIntVal(vbody)
			vb.Uint = uint64(vb.Int)
		case ber.TagCounter32, ber.TagGauge32, ber.TagTimeTicks, ber.TagCounter64:
			for _, c := range vbody {
				vb.Uint = vb.Uint<<8 | uint64(c)
			}
		case ber.TagOctetString, ber.TagIpAddress:
			vb.Bytes = vbody
		case ber.TagOID:
			s, _ := decodeOIDTest(vbody)
			vb.OIDVal = s
		}
		vbs = append(vbs, vb)
	}
	return rid, errStatus, errIndex, vbs
}

func signedIntVal(b []byte) int64 {
	if len(b) == 0 {
		return 0
	}
	var v int64
	if b[0]&0x80 != 0 {
		v = -1
	}
	for _, c := range b {
		v = v<<8 | int64(c)
	}
	return v
}

func decodeOIDTest(b []byte) (string, error) {
	if len(b) == 0 {
		return "", fmt.Errorf("empty")
	}
	first := int(b[0])
	arcs := []string{fmt.Sprint(first / 40), fmt.Sprint(first % 40)}
	v := uint64(0)
	for _, c := range b[1:] {
		v = v<<7 | uint64(c&0x7F)
		if c&0x80 == 0 {
			arcs = append(arcs, fmt.Sprint(v))
			v = 0
		}
	}
	return strings.Join(arcs, "."), nil
}

// ---------- 语义用例 ----------

func TestGetSemantics(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	if linux == nil {
		t.Fatal("linux corpus missing")
	}
	d := mustDevice(t, linux, "sim-ro")

	// 1) 精确命中
	resp, err := d.Handle(mustGetReq(t, 1, "1.3.6.1.2.1.1.5.0"))
	if err != nil {
		t.Fatalf("get sysName.0: %v", err)
	}
	_, es, _, vbs := decodeResp(t, resp)
	if es != 0 || len(vbs) != 1 || vbs[0].Tag != ber.TagOctetString {
		t.Fatalf("sysName.0: es=%d vbs=%+v", es, vbs)
	}

	// 2) 标量漏 .0（历史缺陷 R1 的语义面）→ noSuchInstance
	resp, _ = d.Handle(mustGetReq(t, 2, "1.3.6.1.2.1.1.5"))
	_, es, _, vbs = decodeResp(t, resp)
	if es != 0 || vbs[0].Tag != ber.TagNoSuchInstance {
		t.Fatalf("scalar without .0: es=%d tag=%#x want noSuchInstance", es, vbs[0].Tag)
	}

	// 3) 未注册列 → noSuchObject
	resp, _ = d.Handle(mustGetReq(t, 3, "1.3.6.1.2.1.1.99.0"))
	_, es, _, vbs = decodeResp(t, resp)
	if vbs[0].Tag != ber.TagNoSuchObject {
		t.Fatalf("unknown column: tag=%#x want noSuchObject", vbs[0].Tag)
	}

	// 4) 列已注册、行不存在 → noSuchInstance
	resp, _ = d.Handle(mustGetReq(t, 4, "1.3.6.1.2.1.2.2.1.2.99"))
	_, es, _, vbs = decodeResp(t, resp)
	if vbs[0].Tag != ber.TagNoSuchInstance {
		t.Fatalf("missing row: tag=%#x want noSuchInstance", vbs[0].Tag)
	}

	// 5) 深层未知 OID → noSuchObject
	resp, _ = d.Handle(mustGetReq(t, 5, "1.3.6.1.2.1.99.99.99.99"))
	_, _, _, vbs = decodeResp(t, resp)
	if vbs[0].Tag != ber.TagNoSuchObject {
		t.Fatalf("deep unknown: tag=%#x", vbs[0].Tag)
	}
}

func TestGetNextNumericOrder(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	d, err := BuildDevice(Personality{Name: "sw48", Corpus: linux.Meta.CorpusID, Community: "sim-ro", Port: 10161, IfClone: 48}, linux)
	if err != nil {
		t.Fatal(err)
	}
	// 1.3.6.1.2.1.2.2.1.1.9 的后继必须是 .10（数字序）——字符串序会得出相反结论
	resp, err := d.Handle(v2cGetNext(t, 7, "1.3.6.1.2.1.2.2.1.1.9"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, vbs := decodeResp(t, resp)
	if vbs[0].OID != "1.3.6.1.2.1.2.2.1.1.10" {
		t.Fatalf("next after .9 = %s, want .10 (numeric order)", vbs[0].OID)
	}
	// 末尾 GETNEXT → endOfMibView（取设备表最后一个 OID 的后继——if_clone 后表大于语料）
	last := d.table.oids[len(d.table.oids)-1]
	resp, _ = d.Handle(v2cGetNext(t, 8, last))
	_, _, _, vbs = decodeResp(t, resp)
	if vbs[0].Tag != ber.TagEndOfMibView {
		t.Fatalf("want endOfMibView, got tag %#x (%s)", vbs[0].Tag, vbs[0].OID)
	}
}

func v2cGetNext(t *testing.T, rid int32, oids ...string) []byte {
	t.Helper()
	w := &reqWriter{}
	w.int(ber.Version2c)
	w.oct("sim-ro")
	w.pdu(ber.PDUGetNext, rid, 0, 0, oids)
	return w.out()
}

func TestGetBulk(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	d := mustDevice(t, linux, "sim-ro")
	// GETBULK：1 non-repeater + 1 repeater, m=8
	pkt := bulkReq(t, 9, 1, 8, "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.2.2.1.1")
	resp, err := d.Handle(pkt)
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, vbs := decodeResp(t, resp)
	// non-repeater：1 个（sysDescr.0 的后继=sysObjectID.0）
	if len(vbs) < 1 || vbs[0].OID != "1.3.6.1.2.1.1.2.0" {
		t.Fatalf("non-repeater result: %+v", vbs)
	}
	// repeater：ifIndex 6 行后跨列继续（GETBULK 语义：沿全 MIB 走满 m 次或 endOfMibView）
	if len(vbs) != 9 {
		t.Fatalf("getbulk total=%d want 9 (1 non-rep + 8 repeater)", len(vbs))
	}
	for i := 1; i <= 6; i++ {
		if vbs[i].OID != fmt.Sprintf("1.3.6.1.2.1.2.2.1.1.%d", i) {
			t.Fatalf("repeater vbs[%d]=%s", i, vbs[i].OID)
		}
	}
	if vbs[7].OID != "1.3.6.1.2.1.2.2.1.2.1" || vbs[8].OID != "1.3.6.1.2.1.2.2.1.2.2" {
		t.Fatalf("repeater cross-column continuation: %s / %s", vbs[7].OID, vbs[8].OID)
	}
}

func bulkReq(t *testing.T, rid int32, nonRep, maxRep int, oids ...string) []byte {
	t.Helper()
	return bulkReqVer(t, rid, nonRep, maxRep, ber.Version2c, oids...)
}

func bulkReqVer(t *testing.T, rid int32, nonRep, maxRep, version int, oids ...string) []byte {
	t.Helper()
	w := &reqWriter{}
	w.int(int64(version))
	w.oct("sim-ro")
	// GETBULK PDU：error-status 位=non-repeaters，error-index 位=max-repetitions
	body := []byte{}
	rb := signedInt(int64(rid))
	body = append(body, 0x02, byte(len(rb)))
	body = append(body, rb...)
	body = append(body, 0x02, 0x01, byte(nonRep), 0x02, 0x01, byte(maxRep))
	vl := &reqWriter{}
	for _, o := range oids {
		vl.vbNull(o)
	}
	body = append(body, 0x30, byte(len(vl.b)))
	body = append(body, vl.b...)
	w.b = append(w.b, ber.PDUGetBulk, byte(len(body)))
	w.b = append(w.b, body...)
	return w.out()
}

// tooBig 护栏：if_clone 1024 行 + 大 max-rep → 截尾应答（或 tooBig），且必 ≤ 护栏。
func TestGetBulkTooBigTruncation(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	d, err := BuildDevice(Personality{Name: "big", Corpus: linux.Meta.CorpusID, Community: "sim-ro", Port: 10161, IfClone: 1024}, linux)
	if err != nil {
		t.Fatal(err)
	}
	pkt := bulkReq(t, 10, 0, maxGetBulkRepetitions, "1.3.6.1.2.1.2.2.1")
	resp, err := d.Handle(pkt)
	if err != nil {
		t.Fatal(err)
	}
	if len(resp) > maxResponseBytes {
		t.Fatalf("response %d bytes exceeds guardrail", len(resp))
	}
	_, es, _, vbs := decodeResp(t, resp)
	if es == ber.ErrStatusTooBig {
		t.Fatalf("tooBig without trying truncation")
	}
	if len(vbs) == 0 {
		t.Fatal("truncated to nothing")
	}
	// 正常规模下 max-rep=25（接入档）全量 13 列 × 1024 行走多轮也各自 ≤ 护栏
}

func TestV1Semantics(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	d := mustDevice(t, linux, "sim-ro")
	_ = linux
	// v1 GET 落空 → noSuchName(2)，index 指向首个落空
	pkt := v1GetReq(t, 11, "1.3.6.1.2.1.1.5.0", "1.3.6.1.2.1.1.99.0")
	resp, err := d.Handle(pkt)
	if err != nil {
		t.Fatal(err)
	}
	_, es, ei, _ := decodeResp(t, resp)
	if es != ber.ErrStatusNoSuchName || ei != 2 {
		t.Fatalf("v1 get miss: es=%d ei=%d want 2/2", es, ei)
	}
	// v1 GETNEXT 越界 → noSuchName（用语料最后一个 OID）
	lastOID := linux.Varbinds[len(linux.Varbinds)-1].OID
	pkt = v1GetNextReq(t, 12, lastOID)
	resp, _ = d.Handle(pkt)
	_, es, _, _ = decodeResp(t, resp)
	if es != ber.ErrStatusNoSuchName {
		t.Fatalf("v1 getnext end: es=%d want noSuchName", es)
	}
	// v1 GETBULK → genErr（引擎写死口径，留档）
	resp, _ = d.Handle(bulkReqVer(t, 13, 0, 10, ber.Version1, "1.3.6.1.2.1.1"))
	_, es, _, _ = decodeResp(t, resp)
	if es != ber.ErrStatusGenErr {
		t.Fatalf("v1 getbulk: es=%d want genErr", es)
	}
}

func v1GetReq(t *testing.T, rid int32, oids ...string) []byte {
	t.Helper()
	w := &reqWriter{}
	w.int(ber.Version1)
	w.oct("sim-ro")
	w.pdu(ber.PDUGetRequest, rid, 0, 0, oids)
	return w.out()
}

func v1GetNextReq(t *testing.T, rid int32, oids ...string) []byte {
	t.Helper()
	w := &reqWriter{}
	w.int(ber.Version1)
	w.oct("sim-ro")
	w.pdu(ber.PDUGetNext, rid, 0, 0, oids)
	return w.out()
}

// 确定性（round12 2.3）：同一语料同一请求序列 → 逐字节一致。
func TestDeterminism(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	d1 := mustDevice(t, linux, "sim-ro")
	d2 := mustDevice(t, linux, "sim-ro")
	requests := [][]byte{
		mustGetReq(t, 42, "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.1.3.0"),
		mustGetReq(t, 42, "1.3.6.1.2.1.1.5"),                             // noSuchInstance 路径
		mustGetReq(t, 42, "1.3.6.1.2.1.1.99.0"),                          // noSuchObject 路径
		mustGetReq(t, 42, "1.3.6.1.2.1.2.2.1.1.9"),                       // GETNEXT
		bulkReq(t, 42, 1, 5, "1.3.6.1.2.1.1.1.0", "1.3.6.1.2.1.2.2.1.1"), // GETBULK
	}
	for i, req := range requests {
		r1, err1 := d1.Handle(req)
		for round := 0; round < 100; round++ {
			r2, err2 := d2.Handle(req)
			if (err1 == nil) != (err2 == nil) {
				t.Fatalf("req %d: err mismatch", i)
			}
			if err1 == nil && !bytes.Equal(r1, r2) {
				t.Fatalf("req %d: response not deterministic (round %d)", i, round)
			}
		}
	}
}

// Counter64 边界（round12 验收 2）：max/0/2^63 逐值回放，类型与数值双保真。
func TestCounter64Boundary(t *testing.T) {
	files := mustLoadCorpus(t)
	var edge *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "edge-counter64" {
			edge = f
		}
	}
	if edge == nil {
		t.Fatal("edge corpus missing")
	}
	d := mustDevice(t, edge, "sim-ro")
	cases := map[string]uint64{
		"1.3.6.1.2.1.31.1.1.1.6.1":  18446744073709551615,
		"1.3.6.1.2.1.31.1.1.1.7.1":  0,
		"1.3.6.1.2.1.31.1.1.1.10.1": 9223372036854775807,
		"1.3.6.1.2.1.31.1.1.1.11.1": 18446744073709551614,
	}
	oids := make([]string, 0, len(cases))
	for o := range cases {
		oids = append(oids, o)
	}
	resp, err := d.Handle(mustGetReq(t, 21, oids...))
	if err != nil {
		t.Fatal(err)
	}
	_, es, _, vbs := decodeResp(t, resp)
	if es != 0 || len(vbs) != len(oids) {
		t.Fatalf("es=%d n=%d", es, len(vbs))
	}
	for _, vb := range vbs {
		want := cases[vb.OID]
		if vb.Tag != ber.TagCounter64 {
			t.Errorf("%s: tag %#x want Counter64", vb.OID, vb.Tag)
		}
		if vb.Uint != want {
			t.Errorf("%s: value %d want %d", vb.OID, vb.Uint, want)
		}
	}
	// Counter32 max 与 Gauge32 max 同验
	resp, _ = d.Handle(mustGetReq(t, 22, "1.3.6.1.2.1.2.2.1.10.1", "1.3.6.1.2.1.31.1.1.1.15.1"))
	_, _, _, vbs = decodeResp(t, resp)
	if vbs[0].Tag != ber.TagCounter32 || vbs[0].Uint != 4294967295 {
		t.Errorf("counter32 max: %+v", vbs[0])
	}
	if vbs[1].Tag != ber.TagGauge32 || vbs[1].Uint != 4294967295 {
		t.Errorf("gauge32 max: %+v", vbs[1])
	}
}

// community 不符 → 静默丢弃（与真机一致：不回包）。
func TestWrongCommunityDropped(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	d := mustDevice(t, linux, "sim-ro")
	w := &reqWriter{}
	w.int(ber.Version2c)
	w.oct("wrong-community")
	w.pdu(ber.PDUGetRequest, 30, 0, 0, []string{"1.3.6.1.2.1.1.5.0"})
	resp, err := d.Handle(w.out())
	if err == nil || resp != nil {
		t.Fatal("wrong community must be dropped silently")
	}
}

// if_clone 形状人格：行数、ifNumber、克隆 ifName 唯一性。
func TestIfCloneExpansion(t *testing.T) {
	files := mustLoadCorpus(t)
	var linux *corpus.File
	for _, f := range files {
		if f.Meta.CorpusID == "linux-host-net-snmp" {
			linux = f
		}
	}
	d, err := BuildDevice(Personality{Name: "sw48", Corpus: linux.Meta.CorpusID, Community: "sim-ro", Port: 10161, IfClone: 48}, linux)
	if err != nil {
		t.Fatal(err)
	}
	// ifNumber.0 → 48
	resp, _ := d.Handle(mustGetReq(t, 31, "1.3.6.1.2.1.2.1.0"))
	_, _, _, vbs := decodeResp(t, resp)
	if vbs[0].Int != 48 {
		t.Fatalf("ifNumber=%d want 48", vbs[0].Int)
	}
	// ifIndex 列 48 行
	n := 0
	for _, vb := range d.table.vbs {
		if strings.HasPrefix(vb.OID, "1.3.6.1.2.1.2.2.1.1.") {
			n++
		}
	}
	if n != 48 {
		t.Fatalf("ifIndex rows=%d want 48", n)
	}
	// 克隆 ifName 唯一
	names := map[string]bool{}
	for _, vb := range d.table.vbs {
		if strings.HasPrefix(vb.OID, "1.3.6.1.2.1.31.1.1.1.1.") {
			if names[string(vb.Bytes)] {
				t.Fatalf("duplicate ifName %q", vb.Bytes)
			}
			names[string(vb.Bytes)] = true
		}
	}
	// clone 后 GET 第 48 行 ifName
	resp, _ = d.Handle(mustGetReq(t, 32, "1.3.6.1.2.1.31.1.1.1.1.48"))
	_, _, _, vbs = decodeResp(t, resp)
	if vbs[0].Tag != ber.TagOctetString || !strings.HasSuffix(string(vbs[0].Bytes), "_48") {
		t.Fatalf("cloned ifName: %+v", vbs[0])
	}
}

// ---------- 端到端（真 gosnmp 客户端 × 真 UDP）：回放与原 walk 逐项比对（round12 验收 2） ----------

func TestEndToEndParity(t *testing.T) {
	files := mustLoadCorpus(t)
	for _, f := range files {
		t.Run(f.Meta.CorpusID, func(t *testing.T) {
			port := freePort(t)
			dev, err := BuildDevice(Personality{Name: "parity", Corpus: f.Meta.CorpusID, Community: "parity-ro", Port: port}, f)
			if err != nil {
				t.Fatal(err)
			}
			srv := &Server{}
			srv.Register(dev)
			if err := srv.Start(); err != nil {
				t.Fatal(err)
			}
			defer srv.Close()

			g := &gosnmp.GoSNMP{
				Target: "127.0.0.1", Port: uint16(port), Transport: "udp",
				Community: "parity-ro", Version: gosnmp.Version2c,
				Timeout: 2 * time.Second, Retries: 1, MaxOids: 16, MaxRepetitions: 25,
			}
			if err := g.Connect(); err != nil {
				t.Fatal(err)
			}
			defer g.Conn.Close()

			// 全树 BulkWalk 与语料逐项比对（OID/类型/值）
			var walked []gosnmp.SnmpPDU
			err = g.BulkWalk("1.3", func(p gosnmp.SnmpPDU) error {
				walked = append(walked, p)
				return nil
			})
			if err != nil {
				t.Fatalf("bulkwalk: %v", err)
			}
			if len(walked) != len(f.Varbinds) {
				t.Fatalf("walked %d varbinds, corpus has %d", len(walked), len(f.Varbinds))
			}
			for i, p := range walked {
				want := f.Varbinds[i]
				if got := strings.TrimPrefix(p.Name, "."); got != want.OID {
					t.Fatalf("item %d: oid %s want %s", i, got, want.OID)
				}
				checkValue(t, i, p, want)
			}

			// GET 标量带 .0（平台标量口径）——真值回读
			res, err := g.Get([]string{"1.3.6.1.2.1.1.3.0"})
			if err != nil {
				t.Fatalf("get sysUpTime: %v", err)
			}
			if res.Variables[0].Type != gosnmp.TimeTicks {
				t.Fatalf("sysUpTime type %v", res.Variables[0].Type)
			}

			// GET 标量漏 .0 → noSuchInstance（真 gosnmp 解出的异常类型位；sysDescr 两份语料都有）
			res, err = g.Get([]string{"1.3.6.1.2.1.1.1"})
			if err != nil {
				t.Fatalf("get no-instance: %v", err)
			}
			if res.Variables[0].Type != gosnmp.NoSuchInstance {
				t.Fatalf("scalar without .0: type %v want NoSuchInstance", res.Variables[0].Type)
			}

			// 错 community → 超时（静默丢弃）
			g2 := &gosnmp.GoSNMP{
				Target: "127.0.0.1", Port: uint16(port), Transport: "udp",
				Community: "wrong", Version: gosnmp.Version2c,
				Timeout: 200 * time.Millisecond, Retries: 0, MaxOids: 16,
			}
			if err := g2.Connect(); err != nil {
				t.Fatal(err)
			}
			defer g2.Conn.Close()
			if _, err := g2.Get([]string{"1.3.6.1.2.1.1.5.0"}); err == nil {
				t.Fatal("wrong community must time out")
			}
		})
	}
}

// pduInt/pduUint —— gosnmp v1.47 数值解码按类型/宽度出 int/uint/uint32/uint64，统一归一。
func pduInt(p gosnmp.SnmpPDU) int64 {
	switch v := p.Value.(type) {
	case int:
		return int64(v)
	case int64:
		return v
	case uint:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return int64(v)
	}
	return 0
}

func pduUint(p gosnmp.SnmpPDU) uint64 {
	switch v := p.Value.(type) {
	case int:
		return uint64(v)
	case uint:
		return uint64(v)
	case uint32:
		return uint64(v)
	case uint64:
		return v
	}
	return 0
}

func checkValue(t *testing.T, i int, p gosnmp.SnmpPDU, want walkfmt.Varbind) {
	t.Helper()
	switch want.Type {
	case "STRING":
		if p.Type != gosnmp.OctetString {
			t.Fatalf("item %d (%s): type %v want OctetString", i, want.OID, p.Type)
		}
		if string(p.Value.([]byte)) != string(want.Bytes) {
			t.Fatalf("item %d (%s): value %q want %q", i, want.OID, p.Value, want.Bytes)
		}
	case "INTEGER":
		if p.Type != gosnmp.Integer {
			t.Fatalf("item %d (%s): type %v want Integer", i, want.OID, p.Type)
		}
		if pduInt(p) != want.Int {
			t.Fatalf("item %d (%s): value %v want %d", i, want.OID, p.Value, want.Int)
		}
	case "Gauge32":
		if p.Type != gosnmp.Gauge32 || pduUint(p) != want.Uint {
			t.Fatalf("item %d (%s): %+v want Gauge32 %d", i, want.OID, p, want.Uint)
		}
	case "Counter32":
		if p.Type != gosnmp.Counter32 || pduUint(p) != want.Uint {
			t.Fatalf("item %d (%s): %+v want Counter32 %d", i, want.OID, p, want.Uint)
		}
	case "Counter64":
		if p.Type != gosnmp.Counter64 || pduUint(p) != want.Uint {
			t.Fatalf("item %d (%s): %+v want Counter64 %d", i, want.OID, p, want.Uint)
		}
	case "Timeticks":
		if p.Type != gosnmp.TimeTicks || pduUint(p) != uint64(want.Int) {
			t.Fatalf("item %d (%s): %+v want TimeTicks %d", i, want.OID, p, want.Int)
		}
	case "OID":
		if p.Type != gosnmp.ObjectIdentifier || strings.TrimPrefix(p.Value.(string), ".") != want.OIDVal {
			t.Fatalf("item %d (%s): %+v want OID %s", i, want.OID, p, want.OIDVal)
		}
	case "IpAddress":
		if p.Type != gosnmp.IPAddress {
			t.Fatalf("item %d (%s): type %v want IPAddress", i, want.OID, p.Type)
		}
	case "Hex-STRING":
		if p.Type != gosnmp.OctetString || string(p.Value.([]byte)) != string(want.Bytes) {
			t.Fatalf("item %d (%s): %+v want hex %x", i, want.OID, p, want.Bytes)
		}
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

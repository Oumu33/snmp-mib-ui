// Package ber —— SNMP v1/v2c 线上格式的最小 BER 编解码（回放引擎侧）。
//
// 只覆盖引擎需要的状态子集：请求解码（GET/GETNEXT/GETBULK）与响应编码（GetResponse，
// 含 noSuchObject/noSuchInstance/endOfMibView 异常值与 Counter64 等应用类型）。
// 不引第三方依赖——引擎侧零外部包，保证确定性输出不受编码库行为漂移影响；
// 客户端侧（runner）用平台同款 gosnmp，两侧行为互相校验（见 agent 端到端测试）。
package ber

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Tag SNMP 值标签（线上一字节）。
type Tag byte

const (
	TagInteger     Tag = 0x02
	TagOctetString Tag = 0x04
	TagNull        Tag = 0x05
	TagOID         Tag = 0x06
	TagIpAddress   Tag = 0x40 // APPLICATION 0
	TagCounter32   Tag = 0x41 // APPLICATION 1
	TagGauge32     Tag = 0x42 // APPLICATION 2
	TagTimeTicks   Tag = 0x43 // APPLICATION 3
	TagOpaque      Tag = 0x44 // APPLICATION 4
	TagCounter64   Tag = 0x46 // APPLICATION 6
	// SNMPv2c 异常值（context class, primitive）
	TagNoSuchObject   Tag = 0x80
	TagNoSuchInstance Tag = 0x81
	TagEndOfMibView   Tag = 0x82
)

// PDU 类型（context class, constructed）。
const (
	PDUGetRequest  = 0xA0
	PDUGetNext     = 0xA1
	PDUGetResponse = 0xA2
	PDUSetRequest  = 0xA3
	PDUGetBulk     = 0xA5
)

// 错误状态（v1 错误 / v2c 通用）。
const (
	ErrStatusNoError    = 0
	ErrStatusTooBig     = 1
	ErrStatusNoSuchName = 2 // v1
	ErrStatusGenErr     = 5
)

// 版本号（线上一致）。
const (
	Version1  = 0
	Version2c = 1
)

// Varbind 线上一条绑定。OID 规范：点分、无前导点。
type Varbind struct {
	OID    string
	Tag    Tag
	Int    int64  // TagInteger（有符号）
	Uint   uint64 // Counter32/Gauge32/Counter64/TimeTicks（无符号）
	Bytes  []byte // OctetString/IpAddress(4B)/Opaque
	OIDVal string // TagOID 值
}

// Request 解码后的请求。
type Request struct {
	Version        int
	Community      string
	PDUType        byte
	RequestID      int32
	NonRepeaters   int // GETBULK: error-status 位
	MaxRepetitions int // GETBULK: error-index 位
	Varbinds       []Varbind
}

var (
	ErrTruncated  = errors.New("ber: packet truncated")
	ErrMalformed  = errors.New("ber: malformed packet")
	ErrTooLarge   = errors.New("ber: packet too large")
	maxPacketSize = 65535
)

// ---------- 解码 ----------

type reader struct {
	b []byte
	i int
}

func (r *reader) byteAt() (byte, error) {
	if r.i >= len(r.b) {
		return 0, ErrTruncated
	}
	c := r.b[r.i]
	r.i++
	return c, nil
}

func (r *reader) readN(n int) ([]byte, error) {
	if n < 0 || r.i+n > len(r.b) {
		return nil, ErrTruncated
	}
	out := r.b[r.i : r.i+n]
	r.i += n
	return out, nil
}

// readTLV 读一个 TLV，返回 tag 与值体。
func (r *reader) readTLV() (byte, []byte, error) {
	tag, err := r.byteAt()
	if err != nil {
		return 0, nil, err
	}
	l, err := r.readLength()
	if err != nil {
		return 0, nil, err
	}
	body, err := r.readN(l)
	if err != nil {
		return 0, nil, err
	}
	return tag, body, nil
}

func (r *reader) readLength() (int, error) {
	c, err := r.byteAt()
	if err != nil {
		return 0, err
	}
	if c < 0x80 {
		return int(c), nil
	}
	n := int(c & 0x7F)
	if n == 0 || n > 4 {
		return 0, fmt.Errorf("%w: bad long length %d", ErrMalformed, n)
	}
	b, err := r.readN(n)
	if err != nil {
		return 0, err
	}
	l := 0
	for _, x := range b {
		l = l<<8 | int(x)
	}
	if l > maxPacketSize {
		return 0, ErrTooLarge
	}
	return l, nil
}

// DecodeRequest 解析 v1/v2c 请求包。仅接受 GET/GETNEXT/GETBULK（SET 等由引擎层拒绝或忽略）。
func DecodeRequest(pkt []byte) (*Request, error) {
	if len(pkt) > maxPacketSize {
		return nil, ErrTooLarge
	}
	r := &reader{b: pkt}
	tag, body, err := r.readTLV()
	if err != nil {
		return nil, err
	}
	if tag != 0x30 {
		return nil, fmt.Errorf("%w: outer tag %#x not SEQUENCE", ErrMalformed, tag)
	}
	rr := &reader{b: body}

	// version
	t, vb, err := rr.readTLV()
	if err != nil {
		return nil, err
	}
	if t != byte(TagInteger) {
		return nil, fmt.Errorf("%w: version tag %#x", ErrMalformed, t)
	}
	version, err := decodeInt(vb)
	if err != nil {
		return nil, err
	}
	if version != Version1 && version != Version2c {
		return nil, fmt.Errorf("%w: unsupported version %d", ErrMalformed, version)
	}

	// community
	t, vb, err = rr.readTLV()
	if err != nil {
		return nil, err
	}
	if t != byte(TagOctetString) {
		return nil, fmt.Errorf("%w: community tag %#x", ErrMalformed, t)
	}

	req := &Request{Version: int(version), Community: string(vb)}

	// PDU
	t, vb, err = rr.readTLV()
	if err != nil {
		return nil, err
	}
	switch t {
	case PDUGetRequest, PDUGetNext, PDUGetBulk, PDUSetRequest:
		req.PDUType = t
	default:
		return nil, fmt.Errorf("%w: pdu type %#x", ErrMalformed, t)
	}
	pr := &reader{b: vb}
	t, vb, err = pr.readTLV()
	if err != nil {
		return nil, err
	}
	if t != byte(TagInteger) {
		return nil, fmt.Errorf("%w: request-id tag %#x", ErrMalformed, t)
	}
	rid, err := decodeInt(vb)
	if err != nil {
		return nil, err
	}
	if rid < math.MinInt32 || rid > math.MaxInt32 {
		return nil, fmt.Errorf("%w: request-id out of int32", ErrMalformed)
	}
	req.RequestID = int32(rid)

	t, vb, err = pr.readTLV()
	if err != nil {
		return nil, err
	}
	if t != byte(TagInteger) {
		return nil, fmt.Errorf("%w: error-status tag %#x", ErrMalformed, t)
	}
	es, err := decodeInt(vb)
	if err != nil {
		return nil, err
	}
	t, vb, err = pr.readTLV()
	if err != nil {
		return nil, err
	}
	if t != byte(TagInteger) {
		return nil, fmt.Errorf("%w: error-index tag %#x", ErrMalformed, t)
	}
	ei, err := decodeInt(vb)
	if err != nil {
		return nil, err
	}
	req.NonRepeaters = int(es)
	req.MaxRepetitions = int(ei)

	// varbind list
	t, vb, err = pr.readTLV()
	if err != nil {
		return nil, err
	}
	if t != 0x30 {
		return nil, fmt.Errorf("%w: varbind-list tag %#x", ErrMalformed, t)
	}
	vr := &reader{b: vb}
	for vr.i < len(vr.b) {
		t, body, err := vr.readTLV()
		if err != nil {
			return nil, err
		}
		if t != 0x30 {
			return nil, fmt.Errorf("%w: varbind tag %#x", ErrMalformed, t)
		}
		// OID
		br := &reader{b: body}
		t, ob, err := br.readTLV()
		if err != nil {
			return nil, err
		}
		if t != byte(TagOID) {
			return nil, fmt.Errorf("%w: varbind name tag %#x", ErrMalformed, t)
		}
		oid, err := decodeOID(ob)
		if err != nil {
			return nil, err
		}
		// value（请求里一般为 NULL；引擎不消费请求值，只跳过）
		vt, _, err := br.readTLV()
		if err != nil {
			return nil, err
		}
		req.Varbinds = append(req.Varbinds, Varbind{OID: oid, Tag: Tag(vt)})
	}
	return req, nil
}

func decodeInt(b []byte) (int64, error) {
	if len(b) == 0 || len(b) > 8 {
		return 0, fmt.Errorf("%w: integer length %d", ErrMalformed, len(b))
	}
	var v int64
	if b[0]&0x80 != 0 {
		v = -1
	}
	for _, c := range b {
		v = v<<8 | int64(c)
	}
	return v, nil
}

// decodeOID 解码 OID 内容字节（首字节 40*a+b）。
func decodeOID(b []byte) (string, error) {
	if len(b) == 0 {
		return "", fmt.Errorf("%w: empty oid", ErrMalformed)
	}
	first := int(b[0])
	if first < 40 {
		return "", fmt.Errorf("%w: oid first arc %#x", ErrMalformed, first)
	}
	var arcs []string
	switch {
	case first < 80:
		arcs = append(arcs, strconv.Itoa(first/40), strconv.Itoa(first%40))
	default:
		arcs = append(arcs, "2", strconv.Itoa(first-80))
	}
	v := uint64(0)
	for _, c := range b[1:] {
		v = v<<7 | uint64(c&0x7F)
		if c&0x80 == 0 {
			arcs = append(arcs, strconv.FormatUint(v, 10))
			v = 0
		}
	}
	if v != 0 || (len(b) > 1 && b[len(b)-1]&0x80 != 0) {
		return "", fmt.Errorf("%w: truncated oid continuation", ErrMalformed)
	}
	return strings.Join(arcs, "."), nil
}

// ---------- 编码 ----------

type writer struct{ b []byte }

func (w *writer) byteW(c byte) { w.b = append(w.b, c) }

// wrap 把已写入的内容体包成 TLV。
func (w *writer) wrap(tag byte) {
	body := w.b
	out := make([]byte, 0, len(body)+5)
	out = append(out, tag)
	out = appendLength(out, len(body))
	out = append(out, body...)
	w.b = out
}

func appendLength(out []byte, n int) []byte {
	switch {
	case n < 0x80:
		return append(out, byte(n))
	case n <= 0xFF:
		return append(out, 0x81, byte(n))
	case n <= 0xFFFF:
		return append(out, 0x82, byte(n>>8), byte(n))
	default:
		return append(out, 0x83, byte(n>>16), byte(n>>8), byte(n))
	}
}

// appendOID 编码 OID 字符串（无前导点点分形态）。
func appendOID(out []byte, oid string) ([]byte, error) {
	arcs := strings.Split(oid, ".")
	if len(arcs) < 2 {
		return nil, fmt.Errorf("ber: oid needs ≥2 arcs: %q", oid)
	}
	a0, err := strconv.ParseUint(arcs[0], 10, 32)
	if err != nil {
		return nil, fmt.Errorf("ber: oid arc0 %q", arcs[0])
	}
	a1, err := strconv.ParseUint(arcs[1], 10, 32)
	if err != nil {
		return nil, fmt.Errorf("ber: oid arc1 %q", arcs[1])
	}
	if a0 > 2 || (a0 < 2 && a1 > 39) {
		return nil, fmt.Errorf("ber: oid arcs out of range %q", oid)
	}
	body := make([]byte, 0, len(oid))
	body = append(body, byte(a0*40+a1))
	for _, s := range arcs[2:] {
		v, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("ber: oid arc %q", s)
		}
		body = appendBase128(body, v)
	}
	out = append(out, byte(TagOID))
	out = appendLength(out, len(body))
	return append(out, body...), nil
}

func appendBase128(out []byte, v uint64) []byte {
	if v == 0 {
		return append(out, 0)
	}
	var tmp [10]byte
	n := 0
	for v > 0 {
		tmp[n] = byte(v & 0x7F)
		v >>= 7
		n++
	}
	for i := n - 1; i >= 0; i-- {
		c := tmp[i]
		if i != 0 {
			c |= 0x80
		}
		out = append(out, c)
	}
	return out
}

func appendInt(out []byte, v int64) []byte {
	body := signedMinimal(v)
	out = append(out, byte(TagInteger))
	out = appendLength(out, len(body))
	return append(out, body...)
}

// signedMinimal 有符号整数的极小补码编码（DER 规则：首字节决定符号位，禁冗余前导）。
func signedMinimal(v int64) []byte {
	if v == 0 {
		return []byte{0}
	}
	n := 1
	for {
		top := v >> (8 * (n - 1)) // 算术移位保号
		if v > 0 && top <= 127 {
			break
		}
		if v < 0 && top >= -128 {
			break
		}
		n++
	}
	out := make([]byte, n)
	for i := 0; i < n; i++ {
		out[i] = byte(v >> (8 * (n - 1 - i)))
	}
	return out
}

func appendUint(out []byte, tag Tag, v uint64) ([]byte, error) {
	var body []byte
	switch tag {
	case TagCounter32, TagGauge32, TagTimeTicks:
		if v > math.MaxUint32 {
			return nil, fmt.Errorf("ber: value %d exceeds 32-bit %d", v, tag)
		}
		body = unsignedMinimal(v, 4)
	case TagCounter64:
		body = unsignedMinimal(v, 8)
	case TagInteger:
		body = signedMinimal(int64(v))
	default:
		return nil, fmt.Errorf("ber: appendUint bad tag %#x", tag)
	}
	out = append(out, byte(tag))
	out = appendLength(out, len(body))
	return append(out, body...), nil
}

func unsignedMinimal(v uint64, maxBytes int) []byte {
	if v == 0 {
		return []byte{0}
	}
	var tmp [8]byte
	n := 0
	for v > 0 {
		tmp[n] = byte(v)
		v >>= 8
		n++
	}
	out := make([]byte, 0, n+1)
	for i := n - 1; i >= 0; i-- {
		out = append(out, tmp[i])
	}
	if out[0]&0x80 != 0 {
		out = append([]byte{0}, out...)
	}
	return out
}

// EncodeVarbind 编码一条 varbind 到 out。
func EncodeVarbind(out []byte, vb Varbind) ([]byte, error) {
	body := make([]byte, 0, 32)
	var err error
	body, err = appendOID(body, vb.OID)
	if err != nil {
		return nil, err
	}
	switch vb.Tag {
	case TagNull, TagNoSuchObject, TagNoSuchInstance, TagEndOfMibView:
		body = append(body, byte(vb.Tag), 0x00)
	case TagOctetString:
		body = append(body, byte(TagOctetString))
		body = appendLength(body, len(vb.Bytes))
		body = append(body, vb.Bytes...)
	case TagIpAddress:
		if len(vb.Bytes) != 4 {
			return nil, fmt.Errorf("ber: ipaddress needs 4 bytes, got %d", len(vb.Bytes))
		}
		body = append(body, byte(TagIpAddress), 0x04)
		body = append(body, vb.Bytes...)
	case TagOpaque:
		body = append(body, byte(TagOpaque))
		body = appendLength(body, len(vb.Bytes))
		body = append(body, vb.Bytes...)
	case TagOID:
		body, err = appendOID(body, vb.OIDVal)
		if err != nil {
			return nil, err
		}
	case TagInteger:
		// 有符号整数走 Int 字段（挂到统一 switch 外避免歧义）
		body = appendInt(body, vb.Int)
	case TagCounter32, TagGauge32, TagTimeTicks, TagCounter64:
		body, err = appendUint(body, vb.Tag, vb.Uint)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("ber: unsupported varbind tag %#x", vb.Tag)
	}
	out = append(out, 0x30)
	out = appendLength(out, len(body))
	return append(out, body...), nil
}

// EncodeResponse 编码 GetResponse 包（v1/v2c 语义：error-status/error-index + varbinds）。
// 输出逐字节确定：同一入参永远产生同一字节序列。
func EncodeResponse(version int, community string, requestID int32, errStatus, errIndex int, vbs []Varbind) ([]byte, error) {
	w := &writer{}
	// varbind list
	for _, vb := range vbs {
		var err error
		w.b, err = EncodeVarbind(w.b, vb)
		if err != nil {
			return nil, err
		}
	}
	w.wrap(0x30)
	// PDU：request-id, error-status, error-index, varbind-list
	pdu := &writer{}
	pdu.b = appendInt(pdu.b, int64(requestID))
	pdu.b = appendInt(pdu.b, int64(errStatus))
	pdu.b = appendInt(pdu.b, int64(errIndex))
	pdu.b = append(pdu.b, w.b...)
	pdu.wrap(PDUGetResponse)
	// 外层：version + community + PDU
	pkt := &writer{}
	pkt.b = appendInt(pkt.b, int64(version))
	pkt.b = append(pkt.b, byte(TagOctetString))
	pkt.b = appendLength(pkt.b, len(community))
	pkt.b = append(pkt.b, community...)
	pkt.b = append(pkt.b, pdu.b...)
	pkt.wrap(0x30)
	return pkt.b, nil
}

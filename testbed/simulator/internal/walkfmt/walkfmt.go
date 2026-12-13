// Package walkfmt —— snmpwalk 经典文本格式（数字 OID 形态）的解析与序列化。
//
// 语料库的物理载体就是 snmpwalk 原始输出文本（net-snmp 5.9.4，-On 数字 OID + 空值显示模式采集），
// 本包只做「文本行 ⇆ 类型化 varbind」的双向转换，保证回放与原 walk 逐项可比对。
// 支持的值形态（实测本机 snmpd 全部形态，见 内部台账）：
//
//	.1.3.6.1.2.1.1.1.0 = STRING: "Linux ... "
//	.1.3.6.1.2.1.1.2.0 = OID: .1.3.6.1.4.1.8072.3.2.10
//	.1.3.6.1.2.1.1.3.0 = Timeticks: (8037817) 22:19:38.17
//	.1.3.6.1.2.1.2.2.1.3.1 = INTEGER: 24
//	.1.3.6.1.2.1.2.2.1.5.4 = Gauge32: 0
//	.1.3.6.1.2.1.2.2.1.10.1 = Counter32: 40068669
//	.1.3.6.1.2.1.31.1.1.1.6.1 = Counter64: 40068669
//	.1.3.6.1.2.1.2.2.1.6.1 = ""            （零长八位组串）
//	.1.3.6.1.2.1.2.2.1.6.2 = Hex-STRING: 00 0C 29 7E B7 80
//	.1.3.6.1.2.1.1.4.0 = IpAddress: 127.0.0.1
//
// 兼容形态（历史真机 walk 常见，容忍解析）：STRING: 未加引号裸值、INTEGER: up(1) 枚举取括号数字、
// Symbolic::name.0 前缀（取尾部数字 OID 时仅接受纯数字 OID——符号名一律拒绝，避免无 MIB 误解析）。
package walkfmt

import (
	"fmt"
	"strconv"
	"strings"
)

// Type 语料值的语义类型（与 net-snmp 输出标签一一对应）。
type Type string

const (
	TypeString    Type = "STRING"
	TypeHexString Type = "Hex-STRING"
	TypeInteger   Type = "INTEGER"
	TypeGauge32   Type = "Gauge32"
	TypeCounter32 Type = "Counter32"
	TypeCounter64 Type = "Counter64"
	TypeTimeTicks Type = "Timeticks"
	TypeIpAddress Type = "IpAddress"
	TypeOID       Type = "OID"
	TypeNull      Type = "Null"
)

// Varbind 一条 walk 记录。OID 规范：点分数字、无前导点（与平台 snmpx PDU 口径一致）。
type Varbind struct {
	OID  string
	Type Type

	Bytes  []byte // STRING / HexString（归一为原始字节）/ IpAddress（4 字节）
	Int    int64  // INTEGER / Timeticks
	Uint   uint64 // Gauge32 / Counter32 / Counter64
	OIDVal string // OID 类型值（点分、无前导点）
	Raw    string // 原文值文本（保真用；Hex-STRING 含原空格排布）
}

// Line 把 varbind 序列化回经典 walk 行（canonical 形态）。
func (v Varbind) Line() string {
	switch v.Type {
	case TypeString:
		return fmt.Sprintf("%s = STRING: %q", dot(v.OID), string(v.Bytes))
	case TypeHexString:
		return fmt.Sprintf("%s = Hex-STRING: %s", dot(v.OID), hexSpaced(v.Bytes))
	case TypeInteger, TypeTimeTicks:
		return fmt.Sprintf("%s = %s: (%d) %s", dot(v.OID), v.Type, v.Int, ticksHuman(v.Int))
	case TypeGauge32, TypeCounter32:
		return fmt.Sprintf("%s = %s: %d", dot(v.OID), v.Type, v.Uint)
	case TypeCounter64:
		return fmt.Sprintf("%s = %s: %d", dot(v.OID), v.Type, v.Uint)
	case TypeIpAddress:
		return fmt.Sprintf("%s = %s: %d.%d.%d.%d", dot(v.OID), v.Type, v.Bytes[0], v.Bytes[1], v.Bytes[2], v.Bytes[3])
	case TypeOID:
		return fmt.Sprintf("%s = OID: %s", dot(v.OID), dot(v.OIDVal))
	case TypeNull:
		return fmt.Sprintf("%s = Null", dot(v.OID))
	default:
		return fmt.Sprintf("%s = %s: %s", dot(v.OID), v.Type, v.Raw)
	}
}

func dot(oid string) string {
	if strings.HasPrefix(oid, ".") {
		return oid
	}
	return "." + oid
}

func hexSpaced(b []byte) string {
	parts := make([]string, len(b))
	for i, c := range b {
		parts[i] = fmt.Sprintf("%02X", c)
	}
	return strings.Join(parts, " ")
}

func ticksHuman(t int64) string {
	cs := t % 100
	s := t / 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", s/3600, (s/60)%60, s%60, cs)
}

// ParseLines 解析 walk 文本（可含续行的 Hex-STRING）。返回 varbinds 与行号映射（与输入行一一对应，注释/空行为 -1 跳过）。
// 任何无法解析的非空非注释行都返回错误（fail-closed：语料不许带半解析内容入库）。
func ParseLines(lines []string) ([]Varbind, error) {
	var out []Varbind
	pendingHex := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			pendingHex = false
			continue
		}
		if pendingHex && isHexContinuation(trimmed, line) {
			// Hex-STRING 续行：把十六进制对并入上一条
			if err := appendHex(&out[len(out)-1], trimmed); err != nil {
				return nil, fmt.Errorf("line %d: %w", i+1, err)
			}
			continue
		}
		pendingHex = false
		vb, hexCont, err := parseLine(trimmed)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		out = append(out, vb)
		pendingHex = hexCont
	}
	return out, nil
}

// ParseFileText 便捷入口：整段文本解析。
func ParseFileText(text string) ([]Varbind, error) {
	return ParseLines(strings.Split(text, "\n"))
}

// Record 带原文行信息的 varbind（脱敏器做最小行级改写用）。
type Record struct {
	Varbind  Varbind
	LineNo   int      // 首行行号（1 起）
	RawLines []string // 该 varbind 覆盖的原始行（Hex-STRING 续行可跨多行）
}

// ParseIndexed 解析并保留每个 varbind 的原文行（含续行）。
func ParseIndexed(lines []string) ([]Record, error) {
	var out []Record
	pendingHex := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			pendingHex = false
			continue
		}
		if pendingHex && isHexContinuation(trimmed, line) {
			rec := &out[len(out)-1]
			if err := appendHex(&rec.Varbind, trimmed); err != nil {
				return nil, fmt.Errorf("line %d: %w", i+1, err)
			}
			rec.RawLines = append(rec.RawLines, line)
			continue
		}
		pendingHex = false
		vb, hexCont, err := parseLine(trimmed)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		out = append(out, Record{Varbind: vb, LineNo: i + 1, RawLines: []string{line}})
		pendingHex = hexCont
	}
	return out, nil
}

// parseLine 解析单行。返回 (varbind, 是否 Hex-STRING 可能带续行, error)。
func parseLine(line string) (Varbind, bool, error) {
	eq := strings.Index(line, " = ")
	if eq < 0 {
		return Varbind{}, false, fmt.Errorf("no ' = ' separator: %q", line)
	}
	oidPart := strings.TrimSpace(line[:eq])
	valPart := strings.TrimSpace(line[eq+3:])

	oid, err := normalizeOID(oidPart)
	if err != nil {
		return Varbind{}, false, err
	}

	// 拆类型标签与值
	colon := strings.Index(valPart, ": ")
	var typeStr, valStr string
	switch {
	case valPart == `""`:
		return Varbind{OID: oid, Type: TypeString, Bytes: []byte{}, Raw: `""`}, false, nil
	case strings.HasPrefix(valPart, "Hex-STRING:"):
		typeStr, valStr = "Hex-STRING", strings.TrimSpace(strings.TrimPrefix(valPart, "Hex-STRING:"))
	case strings.HasPrefix(valPart, "STRING: "):
		typeStr, valStr = "STRING", strings.TrimSpace(strings.TrimPrefix(valPart, "STRING: "))
	case strings.HasPrefix(valPart, "STRING:"):
		typeStr, valStr = "STRING", strings.TrimSpace(strings.TrimPrefix(valPart, "STRING:"))
	case strings.HasPrefix(valPart, "OID: "):
		typeStr, valStr = "OID", strings.TrimSpace(strings.TrimPrefix(valPart, "OID: "))
	case colon > 0:
		typeStr, valStr = strings.TrimSpace(valPart[:colon]), strings.TrimSpace(valPart[colon+2:])
	default:
		return Varbind{}, false, fmt.Errorf("unrecognized value form: %q", valPart)
	}

	v := Varbind{OID: oid, Type: Type(typeStr), Raw: valStr}
	switch v.Type {
	case TypeString:
		b, err := parseStringValue(valStr)
		if err != nil {
			return Varbind{}, false, err
		}
		v.Bytes = b
		return v, false, nil
	case TypeHexString:
		if err := appendHex(&v, valStr); err != nil {
			return Varbind{}, false, err
		}
		return v, true, nil // 可能有续行
	case TypeInteger:
		n, err := parseIntLoose(valStr)
		if err != nil {
			return Varbind{}, false, err
		}
		v.Int = n
		return v, false, nil
	case TypeTimeTicks:
		// (8037817) 22:19:38.17 —— 取括号内百毫秒 tick
		open := strings.Index(valStr, "(")
		close := strings.Index(valStr, ")")
		if open < 0 || close <= open {
			return Varbind{}, false, fmt.Errorf("timeticks without (n): %q", valStr)
		}
		n, err := strconv.ParseInt(valStr[open+1:close], 10, 64)
		if err != nil {
			return Varbind{}, false, fmt.Errorf("bad timeticks %q: %w", valStr, err)
		}
		v.Int = n
		return v, false, nil
	case TypeGauge32, TypeCounter32, TypeCounter64:
		n, err := strconv.ParseUint(strings.TrimSpace(valStr), 10, 64)
		if err != nil {
			return Varbind{}, false, fmt.Errorf("bad %s value %q: %w", v.Type, valStr, err)
		}
		if v.Type != TypeCounter64 && n > 0xFFFFFFFF {
			return Varbind{}, false, fmt.Errorf("%s value %d exceeds 32 bits", v.Type, n)
		}
		v.Uint = n
		return v, false, nil
	case TypeIpAddress:
		ip := strings.Split(valStr, ".")
		if len(ip) != 4 {
			return Varbind{}, false, fmt.Errorf("bad IpAddress %q", valStr)
		}
		b := make([]byte, 4)
		for i, s := range ip {
			n, err := strconv.ParseUint(s, 10, 8)
			if err != nil {
				return Varbind{}, false, fmt.Errorf("bad IpAddress %q: %w", valStr, err)
			}
			b[i] = byte(n)
		}
		v.Bytes = b
		return v, false, nil
	case TypeOID:
		oidVal, err := normalizeOID(valStr)
		if err != nil {
			return Varbind{}, false, fmt.Errorf("bad OID value %q: %w", valStr, err)
		}
		v.OIDVal = oidVal
		return v, false, nil
	default:
		return Varbind{}, false, fmt.Errorf("unsupported type %q", v.Type)
	}
}

// parseStringValue STRING 值：优先按带引号解析（处理 \" 转义），否则原样裸值。
func parseStringValue(s string) ([]byte, error) {
	if !strings.HasPrefix(s, `"`) {
		return []byte(s), nil
	}
	// 找未转义的结尾引号
	var b strings.Builder
	for i := 1; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			if i+1 >= len(s) {
				return nil, fmt.Errorf("dangling escape in string %q", s)
			}
			b.WriteByte(s[i+1])
			i++
		case '"':
			return []byte(b.String()), nil
		default:
			b.WriteByte(c)
		}
	}
	return nil, fmt.Errorf("unterminated quoted string %q", s)
}

// parseIntLoose 整数：容忍枚举后缀 up(1) —— 取括号内数字。
func parseIntLoose(s string) (int64, error) {
	if strings.Contains(s, "(") {
		open := strings.Index(s, "(")
		close := strings.Index(s, ")")
		if close > open {
			s = s[open+1 : close]
		}
	}
	return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
}

// normalizeOID OID 归一：去前导点、去符号名前缀（仅当纯数字形态）、逐段校验。
func normalizeOID(s string) (string, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, ".")
	if s == "" {
		return "", fmt.Errorf("empty OID")
	}
	// 符号名形态（含字母）一律拒绝——无 MIB 无法安全解析，防止错位入库
	for _, arc := range strings.Split(s, ".") {
		if arc == "" {
			return "", fmt.Errorf("empty OID arc in %q", s)
		}
		if _, err := strconv.ParseUint(arc, 10, 64); err != nil {
			return "", fmt.Errorf("non-numeric OID %q (corpus 只收 -On 数字 OID 形态)", s)
		}
	}
	return s, nil
}

// CompareOIDs 数字序比较两个点分 OID（SNMP 字典序：逐弧数值比较，非字符串比较——
// ".1.3.6.1.2.9" 与 ".1.3.6.1.2.10" 的正确序是 9 < 10，字符串比较会得出相反结论）。
func CompareOIDs(a, b string) int {
	aa := strings.Split(a, ".")
	bb := strings.Split(b, ".")
	for i := 0; i < len(aa) && i < len(bb); i++ {
		x, _ := strconv.ParseUint(aa[i], 10, 64)
		y, _ := strconv.ParseUint(bb[i], 10, 64)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	switch {
	case len(aa) < len(bb):
		return -1
	case len(aa) > len(bb):
		return 1
	}
	return 0
}

// SortedInOIDOrder 校验 varbind 序列按 OID 数字序严格递增（真 walk 的形态；
// 重复 OID 或乱序会在 GETNEXT 游标上产生错误行为，入库即拒）。
func SortedInOIDOrder(vbs []Varbind) bool {
	for i := 1; i < len(vbs); i++ {
		if CompareOIDs(vbs[i-1].OID, vbs[i].OID) >= 0 {
			return false
		}
	}
	return true
}

// appendHex 把空格分隔的十六进制对追加进 varbind 的 Bytes。
func appendHex(v *Varbind, s string) error {
	fields := strings.Fields(s)
	for _, f := range fields {
		if len(f) != 2 {
			return fmt.Errorf("bad hex pair %q", f)
		}
		b, err := strconv.ParseUint(f, 16, 8)
		if err != nil {
			return fmt.Errorf("bad hex pair %q: %w", f, err)
		}
		v.Bytes = append(v.Bytes, byte(b))
	}
	v.Type = TypeHexString
	return nil
}

// isHexContinuation 判断是否 Hex-STRING 续行（无 = 分隔、纯十六进制对与空白）。
func isHexContinuation(trimmed, _ string) bool {
	if strings.Contains(trimmed, " = ") {
		return false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	for _, f := range fields {
		if len(f) != 2 {
			return false
		}
		if _, err := strconv.ParseUint(f, 16, 8); err != nil {
			return false
		}
	}
	return true
}

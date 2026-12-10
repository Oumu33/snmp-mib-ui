// index.go —— 表索引拼接（6.3.6.5 定版）：按 MIB INDEX 定义逐段编码，禁按模板字符串凑数。
// 编码规则（SMI）：Integer/Integer32/Gauge→原值十进制；变长 OctetString→[长度][字节...]；
// 定长（SIZE(n)）或 IMPLIED OctetString→[字节...]（无长度前缀）；IpAddress→4 个原始字节逐段；
// OID→[子 id 数][子 id...]。
package configgen

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// EncodeIndex 按索引定义编码一行实例后缀（如 "2" / "1.12.2.10.0.0.2"）。
// vals 与 def.Indexes 一一对应；类型不匹配/缺段即报错（索引拼错不报错是最阴险的坑——宁可硬失败）。
func EncodeIndex(def *TableDef, vals ...any) (string, error) {
	if len(vals) != len(def.Indexes) {
		return "", fmt.Errorf("索引段数不符：%s INDEX %d 段，实得 %d", def.Name, len(def.Indexes), len(vals))
	}
	parts := make([]string, 0, len(def.Indexes))
	for i, col := range def.Indexes {
		seg, err := encodeSegment(col, vals[i])
		if err != nil {
			return "", fmt.Errorf("索引段 %s(%d): %w", col.Name, i+1, err)
		}
		parts = append(parts, seg...)
	}
	return strings.Join(parts, "."), nil
}

func encodeSegment(col IndexCol, v any) ([]string, error) {
	switch col.ASN1Type {
	case "Integer32", "Integer", "gauge", "counter":
		n, ok := toInt(v)
		if !ok {
			return nil, fmt.Errorf("须为整数，实得 %T(%v)", v, v)
		}
		return []string{strconv.FormatInt(n, 10)}, nil
	case "OctetString", "DisplayString", "PhysAddress48":
		b, err := toBytes(v)
		if err != nil {
			return nil, err
		}
		if col.FixedSize > 0 && len(b) != col.FixedSize {
			return nil, fmt.Errorf("定长 %d 字节，实得 %d", col.FixedSize, len(b))
		}
		if col.FixedSize > 0 || col.Implied {
			// 无长度前缀（定长 SIZE / IMPLIED）
			return bytesToSegs(b), nil
		}
		return append([]string{strconv.Itoa(len(b))}, bytesToSegs(b)...), nil
	case "IpAddress":
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("IpAddress 须为点分字符串，实得 %T", v)
		}
		ip := net.ParseIP(s).To4()
		if ip == nil {
			return nil, fmt.Errorf("非法 IPv4 地址: %s", s)
		}
		return bytesToSegs(ip), nil
	default:
		return nil, fmt.Errorf("索引段类型 %s 未支持（须登记表内类型）", col.ASN1Type)
	}
}

func toInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case uint32:
		return int64(n), true
	case uint64:
		return int64(n), true
	case string:
		x, err := strconv.ParseInt(n, 10, 64)
		return x, err == nil
	}
	return 0, false
}

func toBytes(v any) ([]byte, error) {
	switch b := v.(type) {
	case string:
		return []byte(b), nil
	case []byte:
		return b, nil
	}
	return nil, fmt.Errorf("须为字符串或字节，实得 %T", v)
}

func bytesToSegs(b []byte) []string {
	out := make([]string, len(b))
	for i, x := range b {
		out[i] = strconv.Itoa(int(x))
	}
	return out
}

// values.go —— gosnmp 数值解码归一（v1.47 按类型/宽度出 int/uint/uint32/uint64，
// 与平台 snmpx.toPDU 同一问题面；此处给 collection 包内复用的归一助手）。
package collection

import (
	"github.com/gosnmp/gosnmp"

	"mibui-fusion/testbed/simulator/internal/walkfmt"
)

// corpusVarbind 语料 varbind 别名（parity 比对用）。
type corpusVarbind = walkfmt.Varbind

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

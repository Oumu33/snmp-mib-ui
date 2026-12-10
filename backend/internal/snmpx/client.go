// Package snmpx —— 平台 SNMP 客户端底座（WP-03 T3，全包公共件）：
// GET/GETNEXT/WALK/BULKWALK 统一入口，timeout/retries/max-repetitions 可配并按采集档次给默认值（6.3.4）；
// 凭据值只驻内存、禁进任何日志与错误串（13.2）；失败分类全平台共用一表（6.1.2.5/7.4）。
// 上游依赖：github.com/gosnmp/gosnmp v1.47.0（老平台同款先例；经 goproxy.cn 拉取，变更说明见 PROGRESS T3）。
package snmpx

import (
	"fmt"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Target 采集目标（管理面 UDP；port 缺省 161）。
type Target struct {
	Address string // 主机名或 IP（管理面地址，6.1.1）
	Port    int
}

func (t Target) port() int {
	if t.Port == 0 {
		return 161
	}
	return t.Port
}

// Params 会话参数（可配；零值取默认——timeout 显著小于采集周期，6.3.4）。
type Params struct {
	Timeout        time.Duration // 缺省 2s（显著小于最低 60s 轮询档）
	Retries        int           // 缺省 1
	MaxRepetitions int           // GETBULK；核心档约 50、接入档约 25（文档级默认值，实测修订留痕）
	MaxOids        int           // 单次 GET 最大 OID 数；缺省 16
	ConnectTimeout time.Duration // TCP/UDP 建连（缺省同 Timeout）
}

func (p Params) withDefaults() Params {
	if p.Timeout <= 0 {
		p.Timeout = 2 * time.Second
	}
	if p.Retries < 0 {
		p.Retries = 0
	}
	if p.MaxRepetitions <= 0 {
		p.MaxRepetitions = 25
	}
	if p.MaxOids <= 0 {
		p.MaxOids = 16
	}
	if p.ConnectTimeout <= 0 {
		p.ConnectTimeout = p.Timeout
	}
	return p
}

// ParamsForTier 按采集档次给 GETBULK 分档默认值（6.3.4：核心约 50、接入约 25；文档级默认值，按实测修订并留痕）。
func ParamsForTier(tier string) Params {
	switch tier {
	case "core":
		return Params{MaxRepetitions: 50}
	default:
		return Params{MaxRepetitions: 25}
	}
}

// PDU 统一取值出参（类型/原值；禁把原值外溢进日志——调用方按留底纪律处理）。
type PDU struct {
	OID   string
	Type  string // Integer|OctetString|Null|OID|IpAddress|Counter32|Gauge32|TimeTicks|Counter64|NoSuchObject|NoSuchInstance|...
	Int   int64
	Uint  uint64
	Bytes []byte
}

// IsPrintable OctetString 是否可打印（文本型对象取值展示用）。
func (p PDU) PrintableString() (string, bool) {
	if p.Type != "OctetString" {
		return "", false
	}
	for _, b := range p.Bytes {
		if b < 0x20 || b > 0x7e {
			return "", false
		}
	}
	return string(p.Bytes), true
}

func toPDU(v gosnmp.SnmpPDU) PDU {
	// gosnmp v1.47 解码类型：Integer/Counter32/Gauge32/TimeTicks→uint32；Counter64→uint64；
	// OctetString→[]byte；OID/IpAddress→string。按真实类型归一，禁盲断言 []byte。
	p := PDU{OID: strings.TrimPrefix(v.Name, "."), Type: v.Type.String()} // 平台 OID 规范：无前导点
	switch val := v.Value.(type) {
	case int:
		p.Int = int64(val)
		p.Uint = uint64(val)
	case int64:
		p.Int = val
	case uint:
		p.Int = int64(val)
		p.Uint = uint64(val)
	case uint32:
		p.Int = int64(val)
		p.Uint = uint64(val)
	case uint64:
		p.Uint = val
		if val <= 1<<63-1 {
			p.Int = int64(val)
		}
	case string:
		p.Bytes = []byte(val)
		if v.Type == gosnmp.ObjectIdentifier {
			p.Type = "OID"
		}
		if v.Type == gosnmp.IPAddress {
			p.Type = "IpAddress"
		}
	case []byte:
		p.Bytes = val
	case nil:
	default:
	}
	return p
}

// session 构造会话（auth 参数只进内存结构，不落日志）。
func session(t Target, p Params, auth *Auth) (*gosnmp.GoSNMP, error) {
	p = p.withDefaults()
	g := &gosnmp.GoSNMP{
		Target:         t.Address,
		Port:           uint16(t.port()),
		Transport:      "udp",
		Timeout:        p.Timeout,
		Retries:        p.Retries,
		MaxOids:        p.MaxOids,
		MaxRepetitions: uint32(p.MaxRepetitions),
	}
	if auth != nil {
		if err := auth.apply(g); err != nil {
			return nil, err
		}
	}
	if err := g.Connect(); err != nil {
		// 错误串只含地址与传输层事实，禁含任何凭据材料
		return nil, fmt.Errorf("snmpx connect %s:%d: %w", t.Address, t.port(), err)
	}
	return g, nil
}

// Get 单发 GET（标量实例：调用方保证 .0 后缀——标量实例后缀恒为 .0，6.2.3.1）。
func Get(t Target, p Params, auth *Auth, oids []string) ([]PDU, error) {
	g, err := session(t, p, auth)
	if err != nil {
		return nil, err
	}
	defer g.Conn.Close()
	resp, err := g.Get(oids)
	if err != nil {
		return nil, err
	}
	return collectVarbinds(resp), nil
}

// GetNext 单发 GETNEXT（测语义/游标探测用）。
func GetNext(t Target, p Params, auth *Auth, oids []string) ([]PDU, error) {
	g, err := session(t, p, auth)
	if err != nil {
		return nil, err
	}
	defer g.Conn.Close()
	resp, err := g.GetNext(oids)
	if err != nil {
		return nil, err
	}
	return collectVarbinds(resp), nil
}

// Walk 子树 walk（BULKWALK 走 GETBULK；大表黑名单由调用方（服务层）前置拦截——本包不做业务判断但保留 max-repetitions 分档）。
func Walk(t Target, p Params, auth *Auth, root string) ([]PDU, error) {
	g, err := session(t, p, auth)
	if err != nil {
		return nil, err
	}
	defer g.Conn.Close()
	var out []PDU
	err = g.BulkWalk(root, func(pdu gosnmp.SnmpPDU) error {
		out = append(out, toPDU(pdu))
		return nil
	})
	if err != nil {
		return out, err
	}
	return out, nil
}

// collectVarbinds 响应变-bind 统一转 PDU（含 NoSuchObject/NoSuchInstance/EndOfMibView 类型位）。
func collectVarbinds(resp *gosnmp.SnmpPacket) []PDU {
	if resp == nil {
		return nil
	}
	out := make([]PDU, 0, len(resp.Variables))
	for _, v := range resp.Variables {
		out = append(out, toPDU(v))
	}
	return out
}

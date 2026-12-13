// Package traprx —— SNMP Trap 接收与 OID 事件对接（MIB/OID 深挖⑤，2026-12-11）。
// gosnmp TrapListener 监听 UDP（默认 1162 避特权端口，env MIBUI_TRAP_PORT 覆盖；
// 设 0 关闭）。解析 v1（enterprise/generic/specific）与 v2c（snmpTrapOID varbind），
// trap OID 映射语义名，落 platform_events（kind=snmp_trap、source=trap）。
// 注：repo/events.go 旧口径「SNMP Trap 一期不落库」由本项用户令 supersede。
package traprx

import (
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/gosnmp/gosnmp"

	"mibui-fusion/backend/internal/repo"
)

// 标准 trap OID → 语义名（RFC 3418 SNMPv2-MIB / RFC 1157 generic trap）。
var standardTraps = map[string]string{
	"1.3.6.1.6.3.1.1.5.1": "coldStart",
	"1.3.6.1.6.3.1.1.5.2": "warmStart",
	"1.3.6.1.6.3.1.1.5.3": "linkDown",
	"1.3.6.1.6.3.1.1.5.4": "linkUp",
	"1.3.6.1.6.3.1.1.5.5": "authenticationFailure",
	"1.3.6.1.6.3.1.1.5.6": "egpNeighborLoss",
}

// v1 generic-trap 码 → 语义名与等价 v2 trap OID（RFC 1157 §4.1.6 / RFC 3584 转换）。
var genericTraps = map[int]struct{ name, oid string }{
	0: {"coldStart", "1.3.6.1.6.3.1.1.5.1"},
	1: {"warmStart", "1.3.6.1.6.3.1.1.5.2"},
	2: {"linkDown", "1.3.6.1.6.3.1.1.5.3"},
	3: {"linkUp", "1.3.6.1.6.3.1.1.5.4"},
	4: {"authenticationFailure", "1.3.6.1.6.3.1.1.5.5"},
	5: {"egpNeighborLoss", "1.3.6.1.6.3.1.1.5.6"},
}

const (
	oidSysUpTime   = "1.3.6.1.2.1.1.3.0"
	oidSnmpTrapOID = "1.3.6.1.6.3.1.1.4.1.0"
)

// Varbind 单个变量绑定（值统一字符串化，类型名留痕）。
type Varbind struct {
	OID   string `json:"oid"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// TrapEvent 解析后的 trap 事件。
type TrapEvent struct {
	SourceIP   string    `json:"source_ip"`
	Version    string    `json:"version"` // v1|v2c|v3
	TrapOID    string    `json:"trap_oid"`
	TrapName   string    `json:"trap_name"` // 语义名，未知=unknown（显形不猜）
	Enterprise string    `json:"enterprise,omitempty"`
	Generic    *int      `json:"generic_trap,omitempty"`
	Specific   *int      `json:"specific_trap,omitempty"`
	SysUpTime  string    `json:"sys_uptime,omitempty"`
	Varbinds   []Varbind `json:"varbinds"`
	Severity   string    `json:"severity"` // info|warn|error
}

// TrapNameForOID trap OID 语义名映射（未知返回 "unknown"）。
func TrapNameForOID(oid string) string {
	if n, ok := standardTraps[strings.TrimPrefix(oid, ".")]; ok {
		return n
	}
	return "unknown"
}

func severityFor(name string) string {
	switch name {
	case "linkDown", "authenticationFailure", "coldStart":
		return "warn"
	case "linkUp", "warmStart":
		return "info"
	default:
		return "info"
	}
}

func varbindValue(v gosnmp.SnmpPDU) string {
	switch val := v.Value.(type) {
	case []byte:
		return string(val)
	case string:
		return val
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", val)
	}
}

// ParsePacket gosnmp 包 → TrapEvent（纯函数，可测）。
func ParsePacket(pkt *gosnmp.SnmpPacket, remote *net.UDPAddr) TrapEvent {
	ev := TrapEvent{TrapName: "unknown", Severity: "info", Varbinds: []Varbind{}}
	if remote != nil {
		ev.SourceIP = remote.IP.String()
	}
	switch pkt.Version {
	case gosnmp.Version1:
		ev.Version = "v1"
	case gosnmp.Version3:
		ev.Version = "v3"
	default:
		ev.Version = "v2c"
	}
	for _, v := range pkt.Variables {
		oid := strings.TrimPrefix(v.Name, ".")
		val := varbindValue(v)
		ev.Varbinds = append(ev.Varbinds, Varbind{OID: oid, Type: v.Type.String(), Value: val})
		switch oid {
		case oidSysUpTime, "1.3.6.1.2.1.1.3":
			ev.SysUpTime = val
		case oidSnmpTrapOID, "1.3.6.1.6.3.1.1.4.1":
			ev.TrapOID = strings.TrimPrefix(val, ".")
		}
	}
	if ev.Version == "v1" {
		ev.Enterprise = strings.TrimPrefix(pkt.Enterprise, ".")
		g, sp := pkt.GenericTrap, pkt.SpecificTrap
		ev.Generic, ev.Specific = &g, &sp
		if gt, ok := genericTraps[g]; ok {
			ev.TrapName = gt.name
			if ev.TrapOID == "" {
				ev.TrapOID = gt.oid
			}
		} else if g == 6 { // enterpriseSpecific：enterprise.0.specific（RFC 3584）
			ev.TrapName = "enterpriseSpecific"
			if ev.TrapOID == "" && ev.Enterprise != "" {
				ev.TrapOID = fmt.Sprintf("%s.0.%d", ev.Enterprise, sp)
			}
		}
	}
	if ev.TrapName == "unknown" && ev.TrapOID != "" {
		ev.TrapName = TrapNameForOID(ev.TrapOID)
	}
	ev.Severity = severityFor(ev.TrapName)
	return ev
}

// Receiver trap 接收服务。
type Receiver struct {
	db       *repo.DB
	listener *gosnmp.TrapListener
	Port     int
}

// PortFromEnv MIBUI_TRAP_PORT 解析（缺省 1162；0=关闭；非法值回退缺省并记日志由调用方）。
func PortFromEnv() int {
	v := strings.TrimSpace(os.Getenv("MIBUI_TRAP_PORT"))
	if v == "" {
		return 1162
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 || n > 65535 {
		log.Printf("[traprx] MIBUI_TRAP_PORT=%q 非法，回退默认 1162", v)
		return 1162
	}
	return n
}

// Start 启动监听（阻塞；调用方 go Start()）。port=0 直接返回 nil（关闭）。
// 监听失败返回 error，调用方只记日志不拖死主服务。
func Start(db *repo.DB, port int) (*Receiver, error) {
	if port == 0 {
		log.Printf("[traprx] MIBUI_TRAP_PORT=0，trap 接收关闭")
		return nil, nil
	}
	r := &Receiver{db: db, Port: port}
	tl := gosnmp.NewTrapListener()
	tl.Params = &gosnmp.GoSNMP{Version: gosnmp.Version2c, Community: "public"}
	tl.OnNewTrap = func(pkt *gosnmp.SnmpPacket, remote *net.UDPAddr) {
		ev := ParsePacket(pkt, remote)
		if err := r.store(ev); err != nil {
			log.Printf("[traprx] trap 落库失败（%s %s）: %v", ev.SourceIP, ev.TrapName, err)
		}
	}
	r.listener = tl
	go func() {
		if err := tl.Listen(fmt.Sprintf("0.0.0.0:%d", port)); err != nil {
			log.Printf("[traprx] trap 监听 UDP %d 失败（主服务不受影响）: %v", port, err)
		}
	}()
	log.Printf("[traprx] trap 接收监听 UDP %d（v1/v2c，落 platform_events kind=snmp_trap）", port)
	return r, nil
}

// Close 停止监听。
func (r *Receiver) Close() {
	if r != nil && r.listener != nil {
		r.listener.Close()
	}
}

func (r *Receiver) store(ev TrapEvent) error {
	detail, _ := json.Marshal(ev)
	title := fmt.Sprintf("SNMP Trap %s 来自 %s", ev.TrapName, ev.SourceIP)
	if ev.TrapOID != "" {
		title += "（" + ev.TrapOID + "）"
	}
	_, err := r.db.InsertPlatformEvent(repo.PlatformEvent{
		Kind: "snmp_trap", Severity: ev.Severity, Title: title,
		Detail: string(detail), Source: "trap",
	})
	return err
}

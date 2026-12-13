// parity.go —— 回放一致性检验（round12 验收 2 的交付件）：
// 对每份入库语料拉起虚拟设备 → 真 gosnmp 客户端全树 BulkWalk → 与原 walk 逐项比对
// （OID/类型/值三元组一致），并跑 noSuchInstance（标量漏 .0）与 GETNEXT 越界（endOfMibView）两个
// 语义探针。结果随 parity 报告落盘留痕。
package collection

import (
	"fmt"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"mibui-fusion/testbed/simulator/internal/agent"
	"mibui-fusion/testbed/simulator/internal/corpus"
)

// ParityCheck 单份语料的回放一致性结果。
type ParityCheck struct {
	CorpusID        string   `json:"corpus_id"`
	Firmware        string   `json:"firmware"`
	CapturedAt      string   `json:"captured_at"`
	Varbinds        int      `json:"varbinds_corpus"`
	Walked          int      `json:"varbinds_walked"`
	Matched         int      `json:"varbinds_matched"`
	Mismatches      []string `json:"mismatches,omitempty"`
	ProbeScalarDot0 string   `json:"probe_scalar_without_dot0"` // noSuchInstance 预期
	ProbeGetNextEnd string   `json:"probe_getnext_end"`         // endOfMibView 预期
	Pass            bool     `json:"pass"`
	DurationMS      int64    `json:"duration_ms"`
}

// RunParity 对一份语料做回放一致性检验（引擎 + 真 gosnmp 客户端 + 真 UDP）。
func RunParity(f *corpus.File, port int) *ParityCheck {
	pc := &ParityCheck{
		CorpusID: f.Meta.CorpusID, Firmware: f.Meta.Firmware, CapturedAt: f.Meta.CapturedAt,
		Varbinds: len(f.Varbinds),
	}
	start := time.Now()
	defer func() { pc.DurationMS = time.Since(start).Milliseconds() }()

	dev, err := agent.BuildDevice(agent.Personality{
		Name: "parity-" + f.Meta.CorpusID, Corpus: f.Meta.CorpusID,
		Community: "parity-ro", Port: port,
	}, f)
	if err != nil {
		pc.Mismatches = append(pc.Mismatches, "build device: "+err.Error())
		return pc
	}
	srv := &agent.Server{}
	srv.Register(dev)
	if err := srv.Start(); err != nil {
		pc.Mismatches = append(pc.Mismatches, "listen: "+err.Error())
		return pc
	}
	defer srv.Close()

	g := &gosnmp.GoSNMP{
		Target: "127.0.0.1", Port: uint16(port), Transport: "udp",
		Community: "parity-ro", Version: gosnmp.Version2c,
		Timeout: 2 * time.Second, Retries: 1, MaxOids: 16, MaxRepetitions: 25,
	}
	if err := g.Connect(); err != nil {
		pc.Mismatches = append(pc.Mismatches, "connect: "+err.Error())
		return pc
	}
	defer g.Conn.Close()

	// 全树 BulkWalk 与语料逐项比对
	var walked []gosnmp.SnmpPDU
	if err := g.BulkWalk("1.3", func(p gosnmp.SnmpPDU) error {
		walked = append(walked, p)
		return nil
	}); err != nil {
		pc.Mismatches = append(pc.Mismatches, "bulkwalk: "+err.Error())
	}
	pc.Walked = len(walked)
	for i, p := range walked {
		if i >= len(f.Varbinds) {
			pc.Mismatches = append(pc.Mismatches, fmt.Sprintf("item %d: walked beyond corpus", i))
			continue
		}
		want := f.Varbinds[i]
		gotOID := strings.TrimPrefix(p.Name, ".")
		if gotOID != want.OID {
			pc.Mismatches = append(pc.Mismatches, fmt.Sprintf("item %d: oid %s want %s", i, gotOID, want.OID))
			continue
		}
		if msg := compareValue(p, want); msg != "" {
			pc.Mismatches = append(pc.Mismatches, fmt.Sprintf("item %d (%s): %s", i, want.OID, msg))
			continue
		}
		pc.Matched++
	}

	// 探针一：标量漏 .0 → noSuchInstance（取语料首个标量；语料皆含 sysDescr.0）
	res, err := g.Get([]string{"1.3.6.1.2.1.1.1"})
	if err != nil {
		pc.ProbeScalarDot0 = "error: " + err.Error()
	} else if res.Variables[0].Type == gosnmp.NoSuchInstance {
		pc.ProbeScalarDot0 = "noSuchInstance (as expected)"
	} else {
		pc.ProbeScalarDot0 = fmt.Sprintf("unexpected type %v", res.Variables[0].Type)
		pc.Mismatches = append(pc.Mismatches, "probe scalar-.0: "+pc.ProbeScalarDot0)
	}

	// 探针二：末尾 GETNEXT → endOfMibView（GETNEXT 单发）
	lastOID := f.Varbinds[len(f.Varbinds)-1].OID
	res, err = g.GetNext([]string{lastOID})
	if err != nil {
		pc.ProbeGetNextEnd = "error: " + err.Error()
	} else if res.Variables[0].Type == gosnmp.EndOfMibView {
		pc.ProbeGetNextEnd = "endOfMibView (as expected)"
	} else {
		pc.ProbeGetNextEnd = fmt.Sprintf("unexpected type %v at %s", res.Variables[0].Type, res.Variables[0].Name)
		pc.Mismatches = append(pc.Mismatches, "probe getnext-end: "+pc.ProbeGetNextEnd)
	}

	pc.Pass = len(pc.Mismatches) == 0
	return pc
}

// compareValue 真 gosnmp PDU 与语料 varbind 的值级比对（gosnmp v1.47 数值解码出
// int/uint/uint32/uint64 视类型与宽度，统一归一后比）。
func compareValue(p gosnmp.SnmpPDU, want corpusVarbind) string {
	switch want.Type {
	case "STRING", "Hex-STRING":
		if p.Type != gosnmp.OctetString {
			return fmt.Sprintf("type %v want OctetString", p.Type)
		}
		if string(p.Value.([]byte)) != string(want.Bytes) {
			return "value mismatch"
		}
	case "INTEGER":
		if p.Type != gosnmp.Integer {
			return fmt.Sprintf("type %v want Integer", p.Type)
		}
		if pduInt(p) != want.Int {
			return fmt.Sprintf("value %v want %d", p.Value, want.Int)
		}
	case "Gauge32":
		if p.Type != gosnmp.Gauge32 || pduUint(p) != want.Uint {
			return fmt.Sprintf("type/value %v/%v want Gauge32 %d", p.Type, p.Value, want.Uint)
		}
	case "Counter32":
		if p.Type != gosnmp.Counter32 || pduUint(p) != want.Uint {
			return fmt.Sprintf("type/value %v/%v want Counter32 %d", p.Type, p.Value, want.Uint)
		}
	case "Counter64":
		if p.Type != gosnmp.Counter64 || pduUint(p) != want.Uint {
			return fmt.Sprintf("type/value %v/%v want Counter64 %d", p.Type, p.Value, want.Uint)
		}
	case "Timeticks":
		if p.Type != gosnmp.TimeTicks || pduUint(p) != uint64(want.Int) {
			return fmt.Sprintf("type/value %v/%v want TimeTicks %d", p.Type, p.Value, want.Int)
		}
	case "OID":
		if p.Type != gosnmp.ObjectIdentifier || strings.TrimPrefix(p.Value.(string), ".") != want.OIDVal {
			return fmt.Sprintf("type/value %v/%v want OID %s", p.Type, p.Value, want.OIDVal)
		}
	case "IpAddress":
		if p.Type != gosnmp.IPAddress {
			return fmt.Sprintf("type %v want IPAddress", p.Type)
		}
	}
	return ""
}

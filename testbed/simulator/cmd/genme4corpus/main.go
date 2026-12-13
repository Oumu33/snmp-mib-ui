// genme4corpus —— ME4 品牌包靶数据生成脚本。
//
// 产出：一台 ME4 双控靶（connUnit×2 ＋ FC 口×8 ＋ 传感器×8）的 mibui-walk-v1 walk 语料——
// 本树既有靶数据约定位置 corpus/walks/*.walk（snmpwalk -On 数字 OID 文本形态，
// 元数据头＋文体，载入走 internal/corpus 同一条解析路径）。OID 取值与 backend mibsem
// ME4 符号集编目逐条对齐（编目列＝语料列；索引段=connUnitId 16 字节逐弧展开，两段索引表
// 追加行序号弧）。全部取值为合成靶数据（红线三：模拟器证据≠真机证据），OID 形态为
// FCMGMT-MIB 标准结构推定/待原文校验（官方 me4-A03.zip 原文投喂前不作已校验宣称）。
//
// 用法：
//
//	go run ./cmd/genme4corpus -out ../../corpus/walks/me4-dual-ctrl-fcmgmt.walk
//	go run ./cmd/genme4corpus -out ... -snmprec-out <path>   # 另出 snmpsim .snmprec 外送参考形态
//
// 口径注记：本树无 .snmprec 解析路径——.snmprec 形态仅经 -snmprec-out 按需外送
// （RFC 2578 APPLICATION tag 号：2=INTEGER、4x=OCTET STRING(hex)、6o=OID、
// 66=Gauge32、67=TimeTicks），不写入 corpus 约定位置，不冒充本树解析形态。
//
// fail-closed：落盘前对产出全文跑 corpus.Parse（红线一二强制校验＋OID 数字序）＋SelfCheck
// （脱敏自检）——与 simagent 载入同一套闸，任何一项未过即拒绝写出。
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"mibui-fusion/testbed/simulator/internal/corpus"
	"mibui-fusion/testbed/simulator/internal/walkfmt"
)

// 合成靶形态常量（确定性：同脚本重跑逐字节一致——红线二/三同源纪律）。
var (
	unitIDCtrl0 = hexBytes("41 4D 45 34 43 54 52 30 00 00 00 00 00 00 00 01") // ASCII "AME4CTRL0"+pad
	unitIDCtrl1 = hexBytes("41 4D 45 34 43 54 52 31 00 00 00 00 00 00 00 02") // ASCII "AME4CTRL1"+pad
)

// OID 弧常量（FCMGMT-MIB 标准结构推定——与 mibsem me4pack.go 编目同源同值）。
const (
	oidUNumber       = "1.3.6.1.3.94.1.1"     // connSet 标量（.0 实例）
	tblConnUnit      = "1.3.6.1.3.94.1.6.1"   // connUnitEntry 列前缀
	tblRevs          = "1.3.6.1.3.94.1.7.1"   // connUnitRevsEntry
	tblSensor        = "1.3.6.1.3.94.1.8.1"   // connUnitSensorEntry
	tblPort          = "1.3.6.1.3.94.1.10.1"  // connUnitPortEntry
	oidSysDescr      = "1.3.6.1.2.1.1.1.0"
	oidSysObjectID   = "1.3.6.1.2.1.1.2.0"
	oidSysUpTime     = "1.3.6.1.2.1.1.3.0"
	oidSysName       = "1.3.6.1.2.1.1.5.0"
	oidSysLocation   = "1.3.6.1.2.1.1.6.0"
	capturedAt       = "2026-11-28"
	scrubEmptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" // 空脱敏集合指纹（sha256 of ""）
)

func hexBytes(s string) []byte {
	fields := strings.Fields(s)
	b := make([]byte, 0, len(fields))
	for _, f := range fields {
		var v int
		if _, err := fmt.Sscanf(f, "%02X", &v); err != nil {
			panic("genme4corpus: bad hex constant " + f)
		}
		b = append(b, byte(v))
	}
	return b
}

// row 一条待写 varbind（渲染成 walk 行前先统一排序）。
type row struct {
	oid  string
	val  walkfmt.Varbind
	sort string // 排序键（=OID 数字形态）
}

func buildRows() []row {
	rows := make([]row, 0, 192)
	add := func(oid string, vb walkfmt.Varbind) {
		rows = append(rows, row{oid: oid, val: vb, sort: oid})
	}
	str := func(oid, s string) { add(oid, walkfmt.Varbind{OID: oid, Type: walkfmt.TypeString, Bytes: []byte(s)}) }
	integer := func(oid string, n int64) { add(oid, walkfmt.Varbind{OID: oid, Type: walkfmt.TypeInteger, Int: n}) }
	ticks := func(oid string, n int64) { add(oid, walkfmt.Varbind{OID: oid, Type: walkfmt.TypeTimeTicks, Int: n}) }
	hexs := func(oid string, b []byte) { add(oid, walkfmt.Varbind{OID: oid, Type: walkfmt.TypeHexString, Bytes: b}) }
	oct := func(oid, val string) { add(oid, walkfmt.Varbind{OID: oid, Type: walkfmt.TypeOID, OIDVal: val}) }

	// —— system 段（walk 惯例样板；值全部合成，sysObjectID 仅到企业号段 674——
	// ME4 具体产品 sysObjectID 子弧不臆造，待实机 walk 回填）——
	str(oidSysDescr, "synthetic ME4 dual-ctrl fixture (genme4corpus; not a real device)")
	oct(oidSysObjectID, "1.3.6.1.4.1.674")
	ticks(oidSysUpTime, 479112000)
	str(oidSysName, "syn-me4-01")
	str(oidSysLocation, "testbed-synthetic")

	// —— connSet 标量：双控=2 ——
	integer(oidUNumber+".0", 2)

	// —— 每控 connUnitTable 12 列（编目列全量落靶）——
	unitRows := func(id []byte, ctrl int) {
		u := idxArcs(id)
		c := fmt.Sprintf("%d", ctrl)
		hexs(tblConnUnit+".1."+u, id)                       // connUnitId（索引本体）
		hexs(tblConnUnit+".2."+u, append([]byte{0x50, 0x01, 0x4D, 0x45, 0x34, 0x00, 0x00, byte(0x30 + ctrl)}, id[8:]...)) // connUnitGlobalId
		integer(tblConnUnit+".3."+u, 11)                    // connUnitType=storage-subsystem(11) 推定
		integer(tblConnUnit+".4."+u, 4)                     // connUnitNumports（每控 4）
		integer(tblConnUnit+".5."+u, 2)                     // connUnitState=online(2)
		integer(tblConnUnit+".6."+u, 3)                     // connUnitStatus=ok(3)
		str(tblConnUnit+".7."+u, "ME4 Series (synthetic fixture)") // connUnitProduct
		str(tblConnUnit+".8."+u, "SYN-SN-CTRL"+c)                  // connUnitSn
		ticks(tblConnUnit+".9."+u, int64(479112000-ctrl*100000))   // connUnitUpTime
		integer(tblConnUnit+".14."+u, 4)                    // connUnitNumSensors（每控 4）
		str(tblConnUnit+".20."+u, "syn-me4-ctrl-"+c)        // connUnitName
		str(tblConnUnit+".31."+u, "DELL")                   // connUnitVendorId

		// —— connUnitRevsTable：每控 1 条修订（固件载体占位，值合成）——
		hexs(tblRevs+".1."+u, id)
		integer(tblRevs+".2."+u+".1", 1)
		str(tblRevs+".3."+u+".1", "SYN-FW-1.0")
		str(tblRevs+".4."+u+".1", "ME4 controller firmware (synthetic placeholder)")

		// —— connUnitSensorTable：每控 4 传感器（温度×2＋风扇×1＋电源×1）——
		type sensor struct {
			idx    int64
			name   string
			status int64
			msg    string
			stype  int64 // board(8)/fan(4)/power-supply(5)
			charz  int64 // temperature(3)/airflow(7)/power(9)
		}
		sensors := []sensor{
			{1, "ctrl" + c + " temp 1 (synthetic)", 3, "38 C nominal (synthetic)", 8, 3},
			{2, "ctrl" + c + " temp 2 (synthetic)", 3, "41 C nominal (synthetic)", 8, 3},
			{3, "ctrl" + c + " fan 1 (synthetic)", 3, "fan ok (synthetic)", 4, 7},
			{4, "ctrl" + c + " psu 1 (synthetic)", 3, "psu ok (synthetic)", 5, 9},
		}
		if ctrl == 1 {
			sensors[1] = sensor{2, "ctrl" + c + " temp 2 (synthetic)", 4, "44 C above nominal (synthetic)", 8, 3} // warn 形态样例
		}
		for _, sn := range sensors {
			s := fmt.Sprintf("%d", sn.idx)
			hexs(tblSensor+".1."+u+"."+s, id)
			integer(tblSensor+".2."+u+"."+s, sn.idx)
			str(tblSensor+".3."+u+"."+s, sn.name)
			integer(tblSensor+".4."+u+"."+s, sn.status)
			str(tblSensor+".5."+u+"."+s, "temp-sensor serial (synthetic)")
			str(tblSensor+".6."+u+"."+s, sn.msg)
			integer(tblSensor+".7."+u+"."+s, sn.stype)
			integer(tblSensor+".8."+u+"."+s, sn.charz)
		}

		// —— connUnitPortTable：每控 4 个 FC 口（双控共 8）——
		// ctrl0 四口全在线；ctrl1 口 4 离线（State=offline→Status=unknown，DESCRIPTION 原文口径）。
		speeds := map[int64]int64{1: 16000000, 2: 16000000, 3: 8000000, 4: 8000000} // kB/s 照录口径（16G/8G 级合成值）
		for p := int64(1); p <= 4; p++ {
			ps := fmt.Sprintf("%d", p)
			inst := u + "." + ps
			wwn := []byte{0x50, 0x01, 0x4D, 0x45, 0x34, 0x00, 0x00, byte(0x10*ctrl + int(p))}
			fcid := []byte{0x01, 0x02, byte(0x10*ctrl + int(p))} // FcAddressId SIZE(3) 推定
			hexs(tblPort+".1."+inst, id)
			integer(tblPort+".2."+inst, p)
			integer(tblPort+".3."+inst, 5) // connUnitPortType=n-port(5) 推定
			online := ctrl == 0 || p <= 3
			if online {
				integer(tblPort+".6."+inst, 2) // State=online(2)
				integer(tblPort+".7."+inst, 3) // Status=ready(3)
			} else {
				integer(tblPort+".6."+inst, 3) // State=offline(3)
				integer(tblPort+".7."+inst, 1) // Status=unknown(1)（State 非 online 时照 DESCRIPTION 报 unknown）
			}
			hexs(tblPort+".10."+inst, wwn) // connUnitPortWwn（8 字节名推定）
			hexs(tblPort+".11."+inst, fcid)
			if online {
				integer(tblPort+".15."+inst, speeds[p])
			} else {
				integer(tblPort+".15."+inst, 0)
			}
		}
	}
	unitRows(unitIDCtrl0, 0)
	unitRows(unitIDCtrl1, 1)
	return rows
}

// idxArcs 索引段展开：16 字节 connUnitId → 逐字节十进制弧（OCTET STRING INDEX 编码推定形态）。
func idxArcs(id []byte) string {
	parts := make([]string, len(id))
	for i, b := range id {
		parts[i] = fmt.Sprintf("%d", b)
	}
	return strings.Join(parts, ".")
}

// ---------- 渲染 ----------

// line 渲染单行（snmpwalk -On 经典形态；Hex-STRING 空格排布——不带冒号，避免 MAC 形态误伤脱敏自检）。
func line(r row) string {
	v := r.val
	switch v.Type {
	case walkfmt.TypeString:
		return fmt.Sprintf("%s = STRING: %q", dotted(r.oid), string(v.Bytes))
	case walkfmt.TypeHexString:
		parts := make([]string, len(v.Bytes))
		for i, b := range v.Bytes {
			parts[i] = fmt.Sprintf("%02X", b)
		}
		return dotted(r.oid) + " = Hex-STRING: " + strings.Join(parts, " ")
	case walkfmt.TypeInteger:
		return fmt.Sprintf("%s = INTEGER: %d", dotted(r.oid), v.Int)
	case walkfmt.TypeTimeTicks:
		return fmt.Sprintf("%s = Timeticks: (%d) %s", dotted(r.oid), v.Int, ticksHuman(v.Int))
	case walkfmt.TypeOID:
		return fmt.Sprintf("%s = OID: %s", dotted(r.oid), dotted(v.OIDVal))
	default:
		panic("genme4corpus: 未实现的值形态 " + string(v.Type))
	}
}

func dotted(oid string) string {
	if strings.HasPrefix(oid, ".") {
		return oid
	}
	return "." + oid
}

func ticksHuman(t int64) string {
	cs := t % 100
	s := t / 100
	return fmt.Sprintf("%d:%02d:%02d.%02d", s/3600, (s/60)%60, s%60, cs)
}

// snmprecLine snmpsim .snmprec 外送参考形态（本树无该解析路径——见头注口径注记）。
// tag 取 RFC 2578 APPLICATION tag 号：2=INTEGER、4s=OCTET STRING(文本)、4x=OCTET STRING(hex)、
// 6o=OID、67=TimeTicks；官方 snmpsim 文档 tag 表存在公开漂移，以 RFC 2578 tag 号为准并在报告留痕。
func snmprecLine(r row) string {
	v := r.val
	switch v.Type {
	case walkfmt.TypeString:
		return fmt.Sprintf("%s|4s|%s", r.oid, string(v.Bytes))
	case walkfmt.TypeHexString:
		parts := make([]string, len(v.Bytes))
		for i, b := range v.Bytes {
			parts[i] = fmt.Sprintf("%02x", b)
		}
		return fmt.Sprintf("%s|4x|%s", r.oid, strings.Join(parts, ""))
	case walkfmt.TypeInteger:
		return fmt.Sprintf("%s|2|%d", r.oid, v.Int)
	case walkfmt.TypeTimeTicks:
		return fmt.Sprintf("%s|67|%d", r.oid, v.Int)
	case walkfmt.TypeOID:
		return fmt.Sprintf("%s|6o|%s", r.oid, v.OIDVal)
	default:
		panic("genme4corpus: 未实现的值形态 " + string(v.Type))
	}
}

// ---------- 主流程（fail-closed）----------

func main() {
	out := flag.String("out", "", "walk 语料输出路径（mibui-walk-v1；corpus/walks 约定位置）")
	snmprecOut := flag.String("snmprec-out", "", "可选：另出 snmpsim .snmprec 外送参考形态（不入 corpus 约定位置）")
	flag.Parse()
	if *out == "" {
		fmt.Fprintln(os.Stderr, "genme4corpus: 需要 -out（见 -h）")
		os.Exit(2)
	}

	rows := buildRows()
	sort.SliceStable(rows, func(i, j int) bool { return walkfmt.CompareOIDs(rows[i].sort, rows[j].sort) < 0 })
	// 防御性断言：排序后严格递增（重复/乱序即失败——GETNEXT 游标要求）
	for i := 1; i < len(rows); i++ {
		if walkfmt.CompareOIDs(rows[i-1].sort, rows[i].sort) >= 0 {
			fatal(fmt.Errorf("产出 OID 未严格递增：%s ↔ %s", rows[i-1].oid, rows[i].oid))
		}
	}

	meta := []string{
		"# mibui-corpus-format: mibui-walk-v1",
		"# corpus_id: me4-dual-ctrl-fcmgmt",
		"# vendor_semantic: synthetic-fcmgmt",
		"# device_model: Dell PowerVault ME4 (synthetic dual-ctrl fixture; not a real device)",
		"# firmware: n/a (synthetic fixture; ME4 固件版本待实机 walk 回填——语料占位值 SYN-FW-1.0)",
		"# captured_at: " + capturedAt,
		"# capture_tool: genme4corpus (testbed/simulator/cmd/genme4corpus, deterministic generator); ruleset r1 自检随载入 fail-closed",
		"# provenance: synthetic-edge-case",
		"# sanitized: true",
		"# sanitization_at: " + capturedAt,
		"# sanitization_set: r1",
		"# scrub_set_sha256: " + scrubEmptySHA256,
		"# notes:  ME4 品牌包靶数据——双控 connUnit×2＋FC 口×8（ctrl1 口4 offline 形态）＋传感器×8（ctrl1 温度2 warn 形态）；" +
			"OID 取值与 backend mibsem me4pack.go 编目逐条对齐（161 条 FCMGMT 实例）；" +
			"OID 形态=FCMGMT-MIB 标准结构推定/待原文校验（官方 me4-A03.zip 原文投喂后逐 OID 复核）；" +
			"索引编码=connUnitId SIZE(16) 逐字节弧（推定形态）；FCID SIZE(3)/WWN SIZE(8) 推定；" +
			"sysObjectID 仅到企业号段 674（产品子弧待实机回填）；红线三：本语料为合成靶数据，模拟器证据≠真机证据",
	}
	lines := append(append([]string{}, meta...), "", "")
	for _, r := range rows {
		lines = append(lines, line(r))
	}

	// fail-closed：与 simagent 载入同一套闸——Parse（红线一二＋数字序）＋SelfCheck（脱敏）。
	f, err := corpus.Parse(*out, lines)
	if err != nil {
		fatal(fmt.Errorf("产出未过语料解析闸：%w", err))
	}
	if findings := corpus.SelfCheck(f); len(findings) > 0 {
		var sb strings.Builder
		for _, fd := range findings {
			sb.WriteString("\n  - " + fd.String())
		}
		fatal(fmt.Errorf("产出未过脱敏自检（%d 处命中）%s", len(findings), sb.String()))
	}
	if err := os.WriteFile(*out, []byte(strings.Join(lines, "\n")+"\n"), 0644); err != nil {
		fatal(err)
	}
	fmt.Printf("genme4corpus: %s 已写出（%s，varbinds=%d；解析闸＋脱敏自检通过）\n",
		*out, f.Summarize(), len(f.Varbinds))

	if *snmprecOut != "" {
		var sb strings.Builder
		for _, r := range rows {
			sb.WriteString(snmprecLine(r))
			sb.WriteString("\n")
		}
		if err := os.WriteFile(*snmprecOut, []byte(sb.String()), 0644); err != nil {
			fatal(err)
		}
		fmt.Printf("genme4corpus: %s 已写出（snmpsim .snmprec 外送参考形态；本树无该解析路径）\n", *snmprecOut)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "genme4corpus: "+err.Error())
	os.Exit(1)
}

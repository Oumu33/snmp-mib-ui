// mibdeep.go —— MIB/OID 深挖五项的纯逻辑面（2026-12-11 用户全要）：
// ①语义覆盖显形 ②表索引人性化解析 ③固件漂移 diff ④勾选采集代价预估。
// ⑤Trap 接收在 service/traprx。本文件只读 registry，不改生成链口径；
// 未覆盖/无法解析一律显形（unknown/缺口清单），禁静默裸奔、禁编造。
package configgen

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ---------- ① 语义覆盖显形 ----------

// SemanticGap 单个 OID 的语义缺口（缺什么逐项列明）。
type SemanticGap struct {
	OID     string   `json:"oid"`
	Name    string   `json:"name"`
	Module  string   `json:"module"`
	Kind    string   `json:"kind"` // scalar|table_column
	Type    string   `json:"type"`
	Missing []string `json:"missing"` // unit|help|enum_values
}

// ModuleCoverage 单模块覆盖统计。
type ModuleCoverage struct {
	Module          string `json:"module"`
	Total           int    `json:"total"`
	Scalars         int    `json:"scalars"`
	TableColumns    int    `json:"table_columns"`
	MissingUnit     int    `json:"missing_unit"`
	MissingHelp     int    `json:"missing_help"`
	EnumMissingVals int    `json:"enum_missing_values"`
	OctetString     int    `json:"octet_string"`
	Covered         int    `json:"covered"` // 无缺口对象数
}

// SemanticCoverageReport 全登记表覆盖报告。
type SemanticCoverageReport struct {
	Modules []ModuleCoverage `json:"modules"`
	Total   ModuleCoverage   `json:"total"`
	Gaps    []SemanticGap    `json:"gaps"`
	Note    string           `json:"note"`
}

// numericTypes 需 Unit 才算覆盖的数值型（OctetString/DisplayString 文本型不强求 Unit，
// 但单独计数显形；enum 强求 EnumValues）。
func semanticMissing(typ, unit, help string, enumVals map[int]string) []string {
	var miss []string
	switch typ {
	case "gauge", "counter":
		if strings.TrimSpace(unit) == "" {
			miss = append(miss, "unit")
		}
	case "enum", "EnumAsInfo":
		if len(enumVals) == 0 {
			miss = append(miss, "enum_values")
		}
	}
	if strings.TrimSpace(help) == "" {
		miss = append(miss, "help")
	}
	return miss
}

// SemanticCoverage 遍历 registry 出覆盖报告（模块名排序，缺口按模块+OID 排序，确定性输出）。
func SemanticCoverage() SemanticCoverageReport {
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	rep := SemanticCoverageReport{
		Note: "数值型（gauge/counter）缺 Unit、enum 缺 EnumValues、任意型缺 Help 计为语义缺口；" +
			"OctetString 文本型不强求 Unit 但单独计数。缺口对象生成时裸奔，须补登记或知情接受。",
	}
	for _, n := range names {
		m := registry[n]
		mc := ModuleCoverage{Module: n}
		add := func(oid, name, kind, typ, unit, help string, ev map[int]string) {
			mc.Total++
			if kind == "scalar" {
				mc.Scalars++
			} else {
				mc.TableColumns++
			}
			if typ == "OctetString" || typ == "DisplayString" {
				mc.OctetString++
			}
			miss := semanticMissing(typ, unit, help, ev)
			for _, x := range miss {
				switch x {
				case "unit":
					mc.MissingUnit++
				case "help":
					mc.MissingHelp++
				case "enum_values":
					mc.EnumMissingVals++
				}
			}
			if len(miss) == 0 {
				mc.Covered++
			} else {
				rep.Gaps = append(rep.Gaps, SemanticGap{
					OID: oid, Name: name, Module: n, Kind: kind, Type: typ, Missing: miss,
				})
			}
		}
		for _, sc := range m.Scalars {
			add(sc.OID, sc.Name, "scalar", sc.Type, sc.Unit, sc.Help, sc.EnumValues)
		}
		for ti := range m.Tables {
			for _, c := range m.Tables[ti].Columns {
				add(c.OID, c.Name, "table_column", c.Type, c.Unit, c.Help, c.EnumValues)
			}
		}
		rep.Modules = append(rep.Modules, mc)
		t := &rep.Total
		t.Total += mc.Total
		t.Scalars += mc.Scalars
		t.TableColumns += mc.TableColumns
		t.MissingUnit += mc.MissingUnit
		t.MissingHelp += mc.MissingHelp
		t.EnumMissingVals += mc.EnumMissingVals
		t.OctetString += mc.OctetString
		t.Covered += mc.Covered
	}
	sort.Slice(rep.Gaps, func(i, j int) bool {
		if rep.Gaps[i].Module != rep.Gaps[j].Module {
			return rep.Gaps[i].Module < rep.Gaps[j].Module
		}
		return rep.Gaps[i].OID < rep.Gaps[j].OID
	})
	if rep.Gaps == nil {
		rep.Gaps = []SemanticGap{}
	}
	return rep
}

// ---------- ② 表索引人性化解析 ----------

// IndexSegmentResolved 单段索引解析结果。
type IndexSegmentResolved struct {
	Position   int      `json:"position"`
	Raw        []int    `json:"raw"` // 本段消费的原始子标识
	Name       string   `json:"name"`
	ASN1Type   string   `json:"asn1_type"`
	Display    string   `json:"display"`               // 人性化显示（整数原样/字符串解码/MAC 等）
	LookupOIDs []string `json:"lookup_oids,omitempty"` // 关联键列实例 OID（前端据此 GET 口名等）
	Unknown    bool     `json:"unknown,omitempty"`
	Note       string   `json:"note,omitempty"`
}

// ResolveIndexResult 索引解析结果。
type ResolveIndexResult struct {
	TableOID  string                 `json:"table_oid"`
	TableName string                 `json:"table_name,omitempty"`
	Module    string                 `json:"module,omitempty"`
	Segments  []IndexSegmentResolved `json:"segments"`
	Display   string                 `json:"display"` // 各段 Display 以 " / " 拼接
	Resolved  bool                   `json:"resolved"`
	Note      string                 `json:"note,omitempty"`
}

func findTable(oid string) (string, *TableDef) {
	for name, m := range registry {
		for ti := range m.Tables {
			if m.Tables[ti].OID == oid {
				return name, &m.Tables[ti]
			}
		}
	}
	return "", nil
}

// lookupColumns 表内 IsLookup 关联键列（口名/别名等）。
func lookupColumns(tb *TableDef) []ColDef {
	var out []ColDef
	for _, c := range tb.Columns {
		if c.IsLookup {
			out = append(out, c)
		}
	}
	return out
}

// ResolveTableIndex 按 TableDef.Indexes 逐段消费索引子标识：
// Integer32/Unsigned32/Gauge32/Counter32/TimeTicks 等单段整数；
// OctetString 定长（FixedSize）消费 N 段、变长首段为长度、IMPLIED 消费剩余全部；
// IpAddress 4 段点分。段数不足/类型不识 → 该段 unknown 显形，不猜。
// indexSuffix 为完整索引后缀（各段原始子标识拼接，如 ifIndex=3 传 [3]）。
func ResolveTableIndex(tableOID string, indexSuffix []int) ResolveIndexResult {
	res := ResolveIndexResult{TableOID: tableOID}
	mod, tb := findTable(tableOID)
	if tb == nil {
		res.Note = "表 OID 未在语义登记表登记，索引段语义 unknown，不猜测"
		res.Segments = []IndexSegmentResolved{{
			Position: 0, Raw: indexSuffix, Name: "unknown", ASN1Type: "unknown",
			Display: joinInts(indexSuffix), Unknown: true,
		}}
		res.Display = joinInts(indexSuffix)
		return res
	}
	res.TableName, res.Module = tb.Name, mod
	lookups := lookupColumns(tb)
	pos := 0
	allOK := true
	for i, idx := range tb.Indexes {
		seg := IndexSegmentResolved{Position: i, Name: idx.Name, ASN1Type: idx.ASN1Type}
		consume := func(n int) bool {
			if pos+n > len(indexSuffix) {
				return false
			}
			seg.Raw = append([]int{}, indexSuffix[pos:pos+n]...)
			pos += n
			return true
		}
		switch idx.ASN1Type {
		case "Integer32", "Unsigned32", "Gauge32", "Counter32", "Counter64", "TimeTicks", "Integer":
			if consume(1) {
				seg.Display = fmt.Sprintf("%s=%d", idx.Name, seg.Raw[0])
			} else {
				seg.Unknown, seg.Display = true, idx.Name+"=?"
				seg.Note = "索引段数不足"
			}
		case "IpAddress":
			if consume(4) {
				seg.Display = fmt.Sprintf("%s=%d.%d.%d.%d", idx.Name, seg.Raw[0], seg.Raw[1], seg.Raw[2], seg.Raw[3])
			} else {
				seg.Unknown, seg.Display = true, idx.Name+"=?"
				seg.Note = "IpAddress 索引需 4 段，段数不足"
			}
		case "OctetString", "DisplayString", "PhysAddress":
			switch {
			case idx.FixedSize > 0:
				if consume(idx.FixedSize) {
					seg.Display = idx.Name + "=" + decodeOctets(seg.Raw, idx.ASN1Type)
				} else {
					seg.Unknown, seg.Display = true, idx.Name+"=?"
					seg.Note = fmt.Sprintf("定长 %d 段，段数不足", idx.FixedSize)
				}
			case idx.Implied:
				if consume(len(indexSuffix)-pos) && len(seg.Raw) > 0 {
					seg.Display = idx.Name + "=" + decodeOctets(seg.Raw, idx.ASN1Type)
				} else {
					seg.Unknown, seg.Display = true, idx.Name+"=?"
					seg.Note = "IMPLIED 变长段为空"
				}
			default: // 变长：首段长度前缀
				if pos < len(indexSuffix) && consume(1+indexSuffix[pos]) {
					seg.Display = idx.Name + "=" + decodeOctets(seg.Raw[1:], idx.ASN1Type)
				} else {
					seg.Unknown, seg.Display = true, idx.Name+"=?"
					seg.Note = "变长段长度前缀与剩余段数不符"
				}
			}
		default:
			seg.Unknown, seg.Display = true, idx.Name+"=?"
			seg.Note = "索引类型 " + idx.ASN1Type + " 未支持解析，显形 unknown"
			if pos < len(indexSuffix) {
				consume(1)
			}
		}
		if seg.Unknown {
			allOK = false
		}
		// 关联键列实例 OID：仅单段索引表可直接拼（多段表需全后缀拼接，同样成立）。
		if i == len(tb.Indexes)-1 && pos == len(indexSuffix) {
			for _, lc := range lookups {
				seg.LookupOIDs = append(seg.LookupOIDs, lc.OID+"."+joinInts(indexSuffix))
			}
		}
		res.Segments = append(res.Segments, seg)
	}
	if pos < len(indexSuffix) {
		allOK = false
		res.Note = fmt.Sprintf("索引后缀多出 %d 段未被 INDEX 定义消费，显形不吞", len(indexSuffix)-pos)
		res.Segments = append(res.Segments, IndexSegmentResolved{
			Position: len(tb.Indexes), Raw: append([]int{}, indexSuffix[pos:]...),
			Name: "unknown", ASN1Type: "unknown", Display: joinInts(indexSuffix[pos:]), Unknown: true,
		})
	}
	parts := make([]string, 0, len(res.Segments))
	for _, s := range res.Segments {
		parts = append(parts, s.Display)
	}
	res.Display = strings.Join(parts, " / ")
	res.Resolved = allOK
	return res
}

func joinInts(v []int) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = strconv.Itoa(x)
	}
	return strings.Join(parts, ".")
}

// decodeOctets 八位字节段人性化解码：PhysAddress/6 字节出 MAC；
// 全可打印 ASCII 出字符串；否则点分十进制原样。
func decodeOctets(raw []int, asn1Type string) string {
	if len(raw) == 6 && (asn1Type == "PhysAddress" || asn1Type == "OctetString") {
		hex := make([]string, 6)
		for i, b := range raw {
			hex[i] = fmt.Sprintf("%02x", b&0xff)
		}
		// 仅当确为 MAC 形态（PhysAddress）才冒号化，普通 6 字节串走下方可打印判定优先
		if asn1Type == "PhysAddress" {
			return strings.Join(hex, ":")
		}
	}
	printable := len(raw) > 0
	for _, b := range raw {
		if b < 0x20 || b > 0x7e {
			printable = false
			break
		}
	}
	if printable {
		bs := make([]byte, len(raw))
		for i, b := range raw {
			bs[i] = byte(b)
		}
		return string(bs)
	}
	if len(raw) == 6 {
		hex := make([]string, 6)
		for i, b := range raw {
			hex[i] = fmt.Sprintf("%02x", b&0xff)
		}
		return strings.Join(hex, ":")
	}
	return joinInts(raw)
}

// ---------- ③ 固件漂移 diff ----------

// DriftObject 参与漂移对比的单个对象（MIB 包/语义快照的最小投影）。
type DriftObject struct {
	OID        string         `json:"oid"`
	Name       string         `json:"name"`
	Type       string         `json:"type"`
	Unit       string         `json:"unit,omitempty"`
	EnumValues map[int]string `json:"enum_values,omitempty"`
}

// DriftChange 单条漂移。
type DriftChange struct {
	OID      string `json:"oid"`
	Name     string `json:"name,omitempty"`
	Kind     string `json:"kind"`     // added|removed|type_changed|unit_changed|enum_changed|name_changed
	Severity string `json:"severity"` // high|medium|low
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
	Detail   string `json:"detail,omitempty"`
}

// DriftReport 漂移报告。
type DriftReport struct {
	Added       int           `json:"added"`
	Removed     int           `json:"removed"`
	TypeChanged int           `json:"type_changed"`
	UnitChanged int           `json:"unit_changed"`
	EnumChanged int           `json:"enum_changed"`
	NameChanged int           `json:"name_changed"`
	High        int           `json:"high"`
	Changes     []DriftChange `json:"changes"`
	Note        string        `json:"note"`
}

func enumString(ev map[int]string) string {
	if len(ev) == 0 {
		return ""
	}
	keys := make([]int, 0, len(ev))
	for k := range ev {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%d=%s", k, ev[k])
	}
	return strings.Join(parts, ",")
}

// DiffDrift 对比两组对象清单（before=旧固件/旧包，after=新固件/新包），以 OID 为键。
// 严重度：type/enum 变化=high（采集语义已变，旧配置可能采错）；增删=medium；
// unit/name 变化=low（呈现面变化）。重复 OID 以后出现者为准并在 Detail 注明不另计。
func DiffDrift(before, after []DriftObject) DriftReport {
	rep := DriftReport{Changes: []DriftChange{},
		Note: "type/enum 变化=high（语义已变须复核勾选与出图）；增删=medium；unit/name=low"}
	bMap := map[string]DriftObject{}
	for _, o := range before {
		bMap[o.OID] = o
	}
	aMap := map[string]DriftObject{}
	for _, o := range after {
		aMap[o.OID] = o
	}
	oids := map[string]bool{}
	for oid := range bMap {
		oids[oid] = true
	}
	for oid := range aMap {
		oids[oid] = true
	}
	sorted := make([]string, 0, len(oids))
	for oid := range oids {
		sorted = append(sorted, oid)
	}
	sort.Strings(sorted)
	for _, oid := range sorted {
		b, inB := bMap[oid]
		a, inA := aMap[oid]
		switch {
		case !inB:
			rep.Added++
			rep.Changes = append(rep.Changes, DriftChange{OID: oid, Name: a.Name,
				Kind: "added", Severity: "medium", After: a.Type})
		case !inA:
			rep.Removed++
			rep.Changes = append(rep.Changes, DriftChange{OID: oid, Name: b.Name,
				Kind: "removed", Severity: "medium", Before: b.Type,
				Detail: "对象消失：已勾选采集将采空，须摘除或换替代 OID"})
		default:
			if b.Type != a.Type {
				rep.TypeChanged++
				rep.High++
				rep.Changes = append(rep.Changes, DriftChange{OID: oid, Name: a.Name,
					Kind: "type_changed", Severity: "high", Before: b.Type, After: a.Type})
			}
			if enumString(b.EnumValues) != enumString(a.EnumValues) {
				rep.EnumChanged++
				rep.High++
				rep.Changes = append(rep.Changes, DriftChange{OID: oid, Name: a.Name,
					Kind: "enum_changed", Severity: "high",
					Before: enumString(b.EnumValues), After: enumString(a.EnumValues)})
			}
			if b.Unit != a.Unit {
				rep.UnitChanged++
				rep.Changes = append(rep.Changes, DriftChange{OID: oid, Name: a.Name,
					Kind: "unit_changed", Severity: "low", Before: b.Unit, After: a.Unit})
			}
			if b.Name != a.Name {
				rep.NameChanged++
				rep.Changes = append(rep.Changes, DriftChange{OID: oid, Name: a.Name,
					Kind: "name_changed", Severity: "low", Before: b.Name, After: a.Name})
			}
		}
	}
	return rep
}

// RegistryDriftObjects 当前登记表投影为漂移对比对象清单（供与固件快照对比）。
func RegistryDriftObjects() []DriftObject {
	var out []DriftObject
	for _, m := range registry {
		for _, sc := range m.Scalars {
			out = append(out, DriftObject{OID: sc.OID, Name: sc.Name, Type: sc.Type,
				Unit: sc.Unit, EnumValues: sc.EnumValues})
		}
		for ti := range m.Tables {
			for _, c := range m.Tables[ti].Columns {
				out = append(out, DriftObject{OID: c.OID, Name: c.Name, Type: c.Type,
					Unit: c.Unit, EnumValues: c.EnumValues})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OID < out[j].OID })
	return out
}

// ---------- ④ 勾选采集代价预估 ----------

// SelectionCostRequest 代价预估入参。
type SelectionCostRequest struct {
	OIDs        []string `json:"oids"`
	DeviceCount int      `json:"device_count"` // 缺省 1
	IntervalSec int      `json:"interval_sec"` // 缺省 60
	// RowEstimates 表 OID→行数估计覆盖（实测行数优先于默认假设）。
	RowEstimates map[string]int `json:"row_estimates,omitempty"`
}

// SelectionCostItem 单 OID 代价明细。
type SelectionCostItem struct {
	OID       string `json:"oid"`
	Name      string `json:"name,omitempty"`
	Kind      string `json:"kind"` // scalar_get|table_walk|table_column_walk|unknown
	TableOID  string `json:"table_oid,omitempty"`
	TableName string `json:"table_name,omitempty"`
	EstRows   int    `json:"est_rows,omitempty"`
	PDUs      int    `json:"pdus_per_round"`
	EstBytes  int    `json:"est_bytes_per_round"`
	Note      string `json:"note,omitempty"`
}

// SelectionCostReport 代价预估报告。
type SelectionCostReport struct {
	Items          []SelectionCostItem `json:"items"`
	DeviceCount    int                 `json:"device_count"`
	IntervalSec    int                 `json:"interval_sec"`
	PDUsPerRound   int                 `json:"pdus_per_round"`      // 单设备每轮
	BytesPerRound  int                 `json:"est_bytes_per_round"` // 单设备每轮估算字节
	RequestsPerMin float64             `json:"requests_per_min"`    // 全设备合计
	Pressure       string              `json:"pressure"`            // low|medium|high
	PressureNote   string              `json:"pressure_note"`
	Warnings       []string            `json:"warnings"`
	Assumptions    []string            `json:"assumptions"`
}

// 默认行数假设（注明出处口径：经验量级，非实测；有实测经 RowEstimates 覆盖）。
func defaultRowEstimate(tb *TableDef) int {
	name := strings.ToLower(tb.Name)
	switch {
	case strings.Contains(name, "ifx") || strings.Contains(name, "iftable") || strings.Contains(name, "interface"):
		return 48
	case strings.Contains(name, "entphysical") || strings.Contains(name, "entity"):
		return 64
	case strings.Contains(name, "lldp"):
		return 32
	default:
		return 32
	}
}

const (
	costScalarBytes  = 120 // 单 varbind GET 请求+响应估算字节
	costWalkRowBytes = 140 // walk 每行每列估算字节（含 OID 编码开销）
	costWalkBatch    = 10  // GETBULK max-repetitions 假设：每 PDU 约 10 行
)

// EstimateSelectionCost 勾选代价预估：标量=get 1 PDU；表/表列=walk，
// 同表多列合并一次 walk（PDU 按行数/批量计，不按列重复计 walk 往返，字节按列计）。
// 压力等级阈值（单设备每轮 PDU）：<50 low；50–200 medium；>200 high。
func EstimateSelectionCost(req SelectionCostRequest) SelectionCostReport {
	devices := req.DeviceCount
	if devices <= 0 {
		devices = 1
	}
	interval := req.IntervalSec
	if interval <= 0 {
		interval = 60
	}
	rep := SelectionCostReport{
		DeviceCount: devices, IntervalSec: interval, Items: []SelectionCostItem{}, Warnings: []string{},
		Assumptions: []string{
			"标量每轮 1 次 GET（约120字节）；表列走 GETBULK walk，每 PDU 约10行、每行每列约140字节",
			"默认行数假设：接口表48行、实体表64行、LLDP表32行、其余表32行（经验量级，非实测；row_estimates 可覆盖）",
			"同表多列合并一次 walk：PDU 按行数计、字节按列数计",
			"压力等级（单设备每轮PDU）：<50 low，50-200 medium，>200 high",
		},
	}
	// 建索引：标量 OID、表 OID、列 OID→表
	type colRef struct {
		mod string
		tb  *TableDef
		col ColDef
	}
	scalars := map[string]ScalarDef{}
	tables := map[string]*TableDef{}
	cols := map[string]colRef{}
	for mod, m := range registry {
		for _, sc := range m.Scalars {
			scalars[sc.OID] = sc
		}
		for ti := range m.Tables {
			tb := &m.Tables[ti]
			tables[tb.OID] = tb
			for _, c := range tb.Columns {
				cols[c.OID] = colRef{mod: mod, tb: tb, col: c}
			}
		}
	}
	// 同表勾选列计数（合并 walk）
	tableCols := map[string]int{}
	tableWhole := map[string]bool{}
	for _, oid := range req.OIDs {
		if tb, ok := tables[oid]; ok {
			tableWhole[tb.OID] = true
			tableCols[tb.OID] = len(tb.Columns)
		} else if cr, ok := cols[oid]; ok {
			if !tableWhole[cr.tb.OID] {
				tableCols[cr.tb.OID]++
			}
		}
	}
	seenTable := map[string]bool{}
	for _, oid := range req.OIDs {
		if sc, ok := scalars[oid]; ok {
			rep.Items = append(rep.Items, SelectionCostItem{OID: oid, Name: sc.Name,
				Kind: "scalar_get", PDUs: 1, EstBytes: costScalarBytes})
			rep.PDUsPerRound++
			rep.BytesPerRound += costScalarBytes
			continue
		}
		var tb *TableDef
		kind, name := "", ""
		if t, ok := tables[oid]; ok {
			tb, kind, name = t, "table_walk", t.Name
		} else if cr, ok := cols[oid]; ok {
			tb, kind, name = cr.tb, "table_column_walk", cr.col.Name
		}
		if tb == nil {
			rep.Items = append(rep.Items, SelectionCostItem{OID: oid, Kind: "unknown",
				PDUs: 1, EstBytes: costScalarBytes,
				Note: "未在语义登记表登记，按单 GET 估算，实际可能是整树 walk，代价不可控"})
			rep.PDUsPerRound++
			rep.BytesPerRound += costScalarBytes
			rep.Warnings = append(rep.Warnings, "OID "+oid+" 未登记：代价按单 GET 估算，若实为大表 walk 压力远超预估")
			continue
		}
		rows := defaultRowEstimate(tb)
		if v, ok := req.RowEstimates[tb.OID]; ok && v > 0 {
			rows = v
		}
		ncols := tableCols[tb.OID]
		if ncols <= 0 {
			ncols = 1
		}
		item := SelectionCostItem{OID: oid, Name: name, Kind: kind,
			TableOID: tb.OID, TableName: tb.Name, EstRows: rows}
		if seenTable[tb.OID] {
			item.Note = "同表已计 walk，本列只增字节不增 PDU"
			item.EstBytes = rows * costWalkRowBytes
			rep.BytesPerRound += item.EstBytes
		} else {
			seenTable[tb.OID] = true
			pdus := (rows + costWalkBatch - 1) / costWalkBatch
			if pdus < 1 {
				pdus = 1
			}
			item.PDUs = pdus
			item.EstBytes = rows * ncols * costWalkRowBytes
			rep.PDUsPerRound += pdus
			rep.BytesPerRound += item.EstBytes
			if rows >= 256 || (tableWhole[tb.OID] && len(tb.Columns) >= 10) {
				rep.Warnings = append(rep.Warnings, fmt.Sprintf(
					"大表 %s（估%d行×%d列）全勾 walk：老设备 CPU 可能被打满，建议只勾必要列或拉长周期",
					tb.Name, rows, ncols))
			}
		}
		rep.Items = append(rep.Items, item)
	}
	rep.RequestsPerMin = float64(rep.PDUsPerRound*devices) * 60.0 / float64(interval)
	switch {
	case rep.PDUsPerRound > 200:
		rep.Pressure = "high"
		rep.PressureNote = "单设备每轮 PDU>200：老设备/低端交换机有被打满风险，建议减列或拉长周期"
	case rep.PDUsPerRound >= 50:
		rep.Pressure = "medium"
		rep.PressureNote = "单设备每轮 PDU 50-200：常规设备可承受，低端设备注意 CPU"
	default:
		rep.Pressure = "low"
		rep.PressureNote = "单设备每轮 PDU<50：压力低"
	}
	return rep
}

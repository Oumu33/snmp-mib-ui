// Package agent —— walk 回放引擎：把语料加载为虚拟 SNMP 目标，对外提供 v1/v2c 的
// GET / GETNEXT / GETBULK 应答语义（round12 第二章 2.2-2）。
//
// 保真度边界（写死，见 内部台账）：本引擎验证协议语义与数据形状，
// 不验证厂商固件的时序、性能与怪癖；不做设备行为仿真（时序/负载/故障注入）。
//
// 确定性（2.3 红线）：应答字节 = f(语料, 请求字节)——无时钟、无随机数、无全局可变状态；
// 同一语料同一请求序列逐字节一致（有专门单测钉住）。
package agent

import (
	"fmt"
	"sort"
	"strings"
	"sync/atomic"

	"mibui-fusion/testbed/simulator/internal/ber"
	"mibui-fusion/testbed/simulator/internal/corpus"
	"mibui-fusion/testbed/simulator/internal/walkfmt"
)

// maxGetBulkRepetitions GETBULK max-repetitions 引擎侧上限（防 CPU 放大；足够触发 tooBig 回归路径）。
const maxGetBulkRepetitions = 8192

// maxResponseBytes 响应包尺寸护栏（UDP 载荷实际安全线；超出按 3416 语义截尾或 tooBig）。
const maxResponseBytes = 65000

// Table 排好序（OID 数字序）的语料表。
type Table struct {
	vbs  []ber.Varbind
	oids []string // 平行数组，避免热路径重复取字段
}

// NewTable 从 varbinds 建表（要求已按 OID 数字序严格递增）。
func NewTable(vbs []ber.Varbind) (*Table, error) {
	t := &Table{vbs: vbs, oids: make([]string, len(vbs))}
	for i := range vbs {
		t.oids[i] = vbs[i].OID
		if i > 0 && walkfmt.CompareOIDs(t.oids[i-1], t.oids[i]) >= 0 {
			return nil, fmt.Errorf("table not sorted at %s", t.oids[i])
		}
	}
	return t, nil
}

// NewTableFromCorpus 语料 → 表。
func NewTableFromCorpus(f *corpus.File) (*Table, error) {
	return NewTable(vbsFromCorpus(f))
}

func vbsFromCorpus(f *corpus.File) []ber.Varbind {
	out := make([]ber.Varbind, len(f.Varbinds))
	for i, v := range f.Varbinds {
		out[i] = varbindToBER(v)
	}
	return out
}

func varbindToBER(v walkfmt.Varbind) ber.Varbind {
	b := ber.Varbind{OID: v.OID}
	switch v.Type {
	case walkfmt.TypeString:
		b.Tag, b.Bytes = ber.TagOctetString, v.Bytes
	case walkfmt.TypeHexString:
		b.Tag, b.Bytes = ber.TagOctetString, v.Bytes
	case walkfmt.TypeInteger:
		b.Tag, b.Int, b.Uint = ber.TagInteger, v.Int, uint64(v.Int)
	case walkfmt.TypeGauge32:
		b.Tag, b.Uint = ber.TagGauge32, v.Uint
	case walkfmt.TypeCounter32:
		b.Tag, b.Uint = ber.TagCounter32, v.Uint
	case walkfmt.TypeCounter64:
		b.Tag, b.Uint = ber.TagCounter64, v.Uint
	case walkfmt.TypeTimeTicks:
		b.Tag, b.Uint = ber.TagTimeTicks, uint64(v.Int)
	case walkfmt.TypeIpAddress:
		b.Tag, b.Bytes = ber.TagIpAddress, v.Bytes
	case walkfmt.TypeOID:
		b.Tag, b.OIDVal = ber.TagOID, v.OIDVal
	default:
		b.Tag = ber.TagNull
	}
	return b
}

// get 精确查。
func (t *Table) get(oid string) (ber.Varbind, bool) {
	i := sort.Search(len(t.oids), func(i int) bool { return walkfmt.CompareOIDs(t.oids[i], oid) >= 0 })
	if i < len(t.oids) && t.oids[i] == oid {
		return t.vbs[i], true
	}
	return ber.Varbind{}, false
}

// next 第一个 > oid 的条目（SNMP GETNEXT 语义）。
func (t *Table) next(oid string) (ber.Varbind, bool) {
	i := sort.Search(len(t.oids), func(i int) bool { return walkfmt.CompareOIDs(t.oids[i], oid) > 0 })
	if i < len(t.oids) {
		return t.vbs[i], true
	}
	return ber.Varbind{}, false
}

// instanceKnown GET 落空时的 noSuchInstance/noSuchObject 判定（近似真机注册语义，引擎写死口径）：
//   - 请求 OID 是某已录 OID 的严格前缀（标量漏 .0 的形态）→ true；
//   - 请求 OID 与某已录 OID 同父（列已注册、行不存在，如 ifDescr.99 与 ifDescr.1 同父）→ true；
//   - 否则 noSuchObject。
//
// 已知局限（留档）：多弧复合索引表的行缺失（如 lldpRemTable col.99.1）按 noSuchObject 处理，
// 真机多返回 noSuchInstance——负向语义断言只对单弧索引列（ifTable/ifXTable）承诺。
// 字典序下同前缀/同父元素必然连续（弧序列字典序性质），两向均 O(log n + k)。
func (t *Table) instanceKnown(oid string) bool {
	// (a) 请求是某已录 OID 的严格前缀
	i := sort.Search(len(t.oids), func(i int) bool { return walkfmt.CompareOIDs(t.oids[i], oid) >= 0 })
	if i < len(t.oids) && strings.HasPrefix(t.oids[i], oid+".") {
		return true
	}
	// (b) 同父兄弟存在（父=去掉尾弧；兄弟块在字典序下连续，越过即停）
	dot := strings.LastIndexByte(oid, '.')
	if dot < 0 {
		return false
	}
	parent := oid[:dot]
	parentOf := func(s string) string {
		d := strings.LastIndexByte(s, '.')
		if d < 0 {
			return s
		}
		return s[:d]
	}
	for j := i; j < len(t.oids) && parentOf(t.oids[j]) == parent; j++ {
		return true
	}
	for j := i - 1; j >= 0 && parentOf(t.oids[j]) == parent; j-- {
		return true
	}
	return false
}

// ---------- 设备人格 ----------

// Personality 一台模拟设备的人格（profiles 文件一节）。
type Personality struct {
	Name      string `yaml:"name"`
	Corpus    string `yaml:"corpus"` // 语料路径（相对 profiles 文件目录）
	Community string `yaml:"community"`
	Port      int    `yaml:"port"`
	IfClone   int    `yaml:"if_clone"` // 可选：接口行克隆到 N（形状人格，见 expandIfaces）
}

// Device 一台已装配的虚拟设备。
type Device struct {
	Personality Personality
	Corpus      *corpus.File
	table       *Table
	// 统计（仅引擎自观测用，不参与应答——不影响确定性）
	ReqGet, ReqGetNext, ReqGetBulk, ReqDropped, RespTooBig uint64
}

// BuildDevice 装配：语料表 + 可选接口行克隆（if_clone，形状人格）。
func BuildDevice(p Personality, f *corpus.File) (*Device, error) {
	vbs := vbsFromCorpus(f)
	if p.IfClone > 0 {
		expanded, err := expandIfaces(vbs, p.IfClone)
		if err != nil {
			return nil, fmt.Errorf("device %s: %w", p.Name, err)
		}
		vbs = expanded
	}
	t, err := NewTable(vbs)
	if err != nil {
		return nil, fmt.Errorf("device %s: %w", p.Name, err)
	}
	return &Device{Personality: p, Corpus: f, table: t}, nil
}

// 接口表相关 OID 前缀。
const (
	prefixIfIndex   = "1.3.6.1.2.1.2.2.1.1"  // ifIndex 列
	prefixIfTable   = "1.3.6.1.2.1.2.2.1"    // ifTable 全列
	prefixIfXTable  = "1.3.6.1.2.1.31.1.1.1" // ifXTable 全列
	oidIfNumber     = "1.3.6.1.2.1.2.1.0"
	oidIfNameColumn = "1.3.6.1.2.1.31.1.1.1.1" // ifName（关联键，克隆行改名）
)

// expandIfaces 形状人格：把接口表克隆到 N 行。ifIndex 列现有行数 K < N 时，
// 对 ifTable/ifXTable 每列的每行值克隆生成 K+1..N 行（计数器原值克隆——形状装置非数据仿真）；
// ifName 克隆行取「原名_N」（关联键唯一性）；ifNumber.0 更新为 N。确定性：同输入同输出。
func expandIfaces(vbs []ber.Varbind, n int) ([]ber.Varbind, error) {
	if n <= 0 || n > 1024 {
		return nil, fmt.Errorf("if_clone %d 越界（1..1024）", n)
	}
	// 现有接口行数：ifIndex 列实例数
	k := 0
	for _, v := range vbs {
		if strings.HasPrefix(v.OID, prefixIfIndex+".") {
			k++
		}
	}
	if k == 0 {
		return nil, fmt.Errorf("if_clone 需要语料含 ifIndex 列（%s.*）", prefixIfIndex)
	}
	if n <= k {
		return vbs, nil // 已够行数，原样
	}
	out := make([]ber.Varbind, 0, len(vbs)+(n-k)*8)
	for _, v := range vbs {
		out = append(out, v)
	}
	// 每列取一个模板行（首个遇到的行；同列各行同型，值克隆自模板——形状装置非数据仿真）
	templates := map[string]ber.Varbind{}
	var colOrder []string
	for _, v := range vbs {
		inIfTable := strings.HasPrefix(v.OID, prefixIfTable+".")
		inIfXTable := strings.HasPrefix(v.OID, prefixIfXTable+".")
		if !inIfTable && !inIfXTable {
			continue
		}
		if inIfTable && strings.HasPrefix(v.OID, prefixIfIndex+".") {
			continue // ifIndex 克隆行单独生成
		}
		idx := v.OID[strings.LastIndexByte(v.OID, '.')+1:]
		if idx == "0" {
			continue
		}
		col := v.OID[:strings.LastIndexByte(v.OID, '.')]
		if _, seen := templates[col]; !seen {
			templates[col] = v
			colOrder = append(colOrder, col)
		}
	}
	var clones []ber.Varbind
	for _, col := range colOrder {
		v := templates[col]
		isIfName := strings.HasPrefix(col, oidIfNameColumn)
		for i := k + 1; i <= n; i++ {
			c := v
			c.OID = col + "." + itoa(i)
			if isIfName {
				c.Tag = ber.TagOctetString
				c.Bytes = []byte(string(v.Bytes) + "_" + itoa(i))
			}
			clones = append(clones, c)
		}
	}
	out = append(out, clones...)
	// ifIndex 克隆行（INTEGER i）
	for i := k + 1; i <= n; i++ {
		out = append(out, ber.Varbind{OID: prefixIfIndex + "." + itoa(i), Tag: ber.TagInteger, Int: int64(i), Uint: uint64(i)})
	}
	// ifNumber.0 → N（保持原类型）
	for i := range out {
		if out[i].OID == oidIfNumber {
			out[i].Uint = uint64(n)
			out[i].Int = int64(n)
		}
	}
	sort.Slice(out, func(a, b int) bool { return walkfmt.CompareOIDs(out[a].OID, out[b].OID) < 0 })
	// 去重（克隆不应产生重复，防御性断言）
	for i := 1; i < len(out); i++ {
		if out[i].OID == out[i-1].OID {
			return nil, fmt.Errorf("if_clone produced duplicate OID %s", out[i].OID)
		}
	}
	return out, nil
}

func itoa(i int) string { return fmt.Sprintf("%d", i) }

// ---------- 请求处理（纯函数：应答字节 = f(表, 请求字节)） ----------

var errNoResponse = fmt.Errorf("agent: no response (dropped)")

// Handle 处理一个请求包，返回应答字节（community 不符等场景返回 errNoResponse——静默丢弃，与真机一致）。
func (d *Device) Handle(pkt []byte) ([]byte, error) {
	req, err := ber.DecodeRequest(pkt)
	if err != nil {
		atomic.AddUint64(&d.ReqDropped, 1)
		return nil, errNoResponse
	}
	if req.Community != d.Personality.Community {
		atomic.AddUint64(&d.ReqDropped, 1)
		return nil, errNoResponse
	}
	switch req.PDUType {
	case ber.PDUGetRequest:
		atomic.AddUint64(&d.ReqGet, 1)
		return d.handleGet(req)
	case ber.PDUGetNext:
		atomic.AddUint64(&d.ReqGetNext, 1)
		return d.handleGetNext(req)
	case ber.PDUGetBulk:
		if req.Version == ber.Version2c {
			atomic.AddUint64(&d.ReqGetBulk, 1)
			return d.handleGetBulk(req)
		}
		// v1 无 GETBULK：genErr（近似；真机行为不一，本引擎写死这一种并留档）
		atomic.AddUint64(&d.ReqDropped, 1)
		return d.respond(req, ber.ErrStatusGenErr, 1, nil)
	default:
		// SET 等：只读引擎，拒绝（v2c 返回 noSuchName 不合适——用 genErr；v1 同）
		atomic.AddUint64(&d.ReqDropped, 1)
		return d.respond(req, ber.ErrStatusGenErr, 1, nil)
	}
}

func (d *Device) respond(req *ber.Request, errStatus, errIndex int, vbs []ber.Varbind) ([]byte, error) {
	out, err := ber.EncodeResponse(req.Version, req.Community, req.RequestID, errStatus, errIndex, vbs)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// handleGet GET：命中→值；落空→按注册语义 noSuchInstance/noSuchObject。
// v1 命不上任何对象 → noSuchName 错误（RFC 1157；真机一致性按本引擎写死口径）。
func (d *Device) handleGet(req *ber.Request) ([]byte, error) {
	out := make([]ber.Varbind, 0, len(req.Varbinds))
	firstMiss := -1
	var missTag ber.Tag
	for i, vb := range req.Varbinds {
		if got, ok := d.table.get(vb.OID); ok {
			out = append(out, got)
			continue
		}
		if firstMiss < 0 {
			firstMiss = i
			missTag = ber.TagNoSuchInstance
			if !d.table.instanceKnown(vb.OID) {
				missTag = ber.TagNoSuchObject
			}
		}
		out = append(out, ber.Varbind{OID: vb.OID, Tag: missTag})
	}
	if firstMiss >= 0 && req.Version == ber.Version1 {
		// v1：全包错误（error-index 指向首个落空 varbind）
		return d.respond(req, ber.ErrStatusNoSuchName, firstMiss+1, nil)
	}
	return d.respond(req, ber.ErrStatusNoError, 0, out)
}

// handleGetNext GETNEXT：每 varbind 取后继；v2c 越界→endOfMibView；v1 越界→noSuchName。
func (d *Device) handleGetNext(req *ber.Request) ([]byte, error) {
	out := make([]ber.Varbind, 0, len(req.Varbinds))
	firstEnd := -1
	for i, vb := range req.Varbinds {
		if got, ok := d.table.next(vb.OID); ok {
			out = append(out, got)
			continue
		}
		if firstEnd < 0 {
			firstEnd = i
		}
		out = append(out, ber.Varbind{OID: vb.OID, Tag: ber.TagEndOfMibView})
	}
	if firstEnd >= 0 && req.Version == ber.Version1 {
		return d.respond(req, ber.ErrStatusNoSuchName, firstEnd+1, nil)
	}
	return d.respond(req, ber.ErrStatusNoError, 0, out)
}

// handleGetBulk GETBULK（v2c）：N=non-repeaters（各取一次 GETNEXT），R=其余列各取最多 M 次
// GETNEXT（越界即 endOfMibView 收行）。响应超护栏 → 按序截尾；截到空 → tooBig。
func (d *Device) handleGetBulk(req *ber.Request) ([]byte, error) {
	n := req.NonRepeaters
	if n < 0 {
		n = 0
	}
	if n > len(req.Varbinds) {
		n = len(req.Varbinds)
	}
	m := req.MaxRepetitions
	if m <= 0 {
		m = 1
	}
	if m > maxGetBulkRepetitions {
		m = maxGetBulkRepetitions
	}
	r := len(req.Varbinds) - n

	out := make([]ber.Varbind, 0, n+r*m)
	for i := 0; i < n; i++ {
		if got, ok := d.table.next(req.Varbinds[i].OID); ok {
			out = append(out, got)
		} else {
			out = append(out, ber.Varbind{OID: req.Varbinds[i].OID, Tag: ber.TagEndOfMibView})
		}
	}
	for i := n; i < len(req.Varbinds); i++ {
		cur := req.Varbinds[i].OID
		for j := 0; j < m; j++ {
			got, ok := d.table.next(cur)
			if !ok {
				out = append(out, ber.Varbind{OID: cur, Tag: ber.TagEndOfMibView})
				break
			}
			out = append(out, got)
			cur = got.OID
		}
	}
	// 尺寸护栏：按序截尾（RFC 3416 允许少回；net-snmp 同型行为），全放不下才 tooBig。
	// 各 varbind 编码尺寸线性可加（TLV 定长包裹），二分最大可容纳前缀，避免逐条重编码的 O(n²)。
	if len(out) > 0 {
		sizes := make([]int, len(out))
		total := 0
		for i, vb := range out {
			enc, err := ber.EncodeVarbind(nil, vb)
			if err != nil {
				return nil, err
			}
			sizes[i] = len(enc)
			total += sizes[i]
		}
		if total <= maxResponseBytes-overheadBytes {
			return d.respond(req, ber.ErrStatusNoError, 0, out)
		}
		lo, hi := 0, len(out) // 前缀 [0, k) 可容纳的最大 k
		for lo < hi {
			mid := (lo + hi + 1) / 2
			sum := 0
			for _, s := range sizes[:mid] {
				sum += s
			}
			if sum <= maxResponseBytes-overheadBytes {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		if lo > 0 {
			return d.respond(req, ber.ErrStatusNoError, 0, out[:lo])
		}
	}
	atomic.AddUint64(&d.RespTooBig, 1)
	return d.respond(req, ber.ErrStatusTooBig, 0, nil)
}

// overheadBytes 响应包固定开销（外层+版本+community+PDU 头）的保守预留。
const overheadBytes = 128

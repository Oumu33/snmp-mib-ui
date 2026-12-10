// me4pack_test.go —— ME4 符号集编目测试（ 编目→ 原文验真转正）：
// 编目完整性（符号/OID 唯一、出处齐、判型合法、语义名双轨）、
// 验真两态纪律（32 条官方原文已核 Pending=false＋connUnitVendorId 本版原文无此列保持 Pending=true——
// 禁无依据翻已核、禁把待核写成已核）、
// 状态归一（登记值逐值、未登记值一律 unknown 禁涂绿）、
// trap 框架（DELLTRAPS 5 条私有 trap 原文已核；FCGMT 标准事件弧 5 条  完整原文核清翻正）、
// 靶数据逐条对齐（corpus/walks ME4 语料的每个 FCMGMT 实例 OID 必须落在编目列之下，
// 逐列实例数与靶形态一致——双控 connUnit×2、revs×2、sensor×8、port×8、uNumber×1）。
package mibsem

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestME4CatalogIntegrity 编目完整性＋验真两态纪律（逐条）。
func TestME4CatalogIntegrity(t *testing.T) {
	if err := ME4Validate(); err != nil {
		t.Fatalf("ME4 编目自检失败：%v", err)
	}
	rows := ME4Symbols()
	if len(rows) != 33 {
		t.Fatalf("ME4 编目条数=%d，应 33（connSet 标量 1＋connUnit 12＋Revs 4＋Sensor 8＋Port 8）", len(rows))
	}
	byTable := map[string]int{}
	pendingCount := 0
	for _, s := range rows {
		byTable[s.Table]++
		if s.SemanticCN == "" || s.SemanticEN == "" {
			t.Fatalf("%s 语义名中英双轨不全", s.Symbol)
		}
		if !strings.HasPrefix(s.OID, "1.3.6.1.3.94.") {
			t.Fatalf("%s OID %s 越出 FCMGMT 标准弧（编目禁私有弧；私有弧只许 trap 占位）", s.Symbol, s.OID)
		}
		switch s.Judgement {
		case Me4JudgementStatus, Me4JudgementTrend, Me4JudgementInventory:
		default:
			t.Fatalf("%s 判型非法：%s", s.Symbol, s.Judgement)
		}
		// 验真两态：已核条目出处必落官方原文文件＋行号；待核条目保持 Pending＋待原文校验标注
		if s.Pending {
			pendingCount++
			if !strings.Contains(s.Remark, "待原文校验") {
				t.Fatalf("%s Pending=true 注记缺「待原文校验」标注", s.Symbol)
			}
			if strings.Contains(s.Source, "官方原文") {
				t.Fatalf("%s 待核条目出处不得挂官方原文（禁把待核写成已核）", s.Symbol)
			}
		} else {
			if !strings.Contains(s.Source, "官方原文") || !strings.Contains(s.Source, "行") {
				t.Fatalf("%s 已核条目出处必落官方原文文件＋行号，得 %q", s.Symbol, s.Source)
			}
			if !strings.Contains(s.Remark, "官方原文已核") {
				t.Fatalf("%s 已核条目注记缺「官方原文已核」标注", s.Symbol)
			}
		}
	}
	// 待核面钉定：仅 connUnitVendorId（本版原文 connUnit 表止于 28 列、无 VendorId—— 点名待核）
	if pendingCount != 1 {
		t.Fatalf("Pending 条数=%d，应 1（connUnitVendorId 本版原文无此列）", pendingCount)
	}
	if s, ok := ME4LookupSymbol("connUnitVendorId"); !ok || !s.Pending {
		t.Fatalf("connUnitVendorId 必须在册且保持 Pending=true（禁删条装没、禁猜弧保留）")
	}
	want := map[string]int{
		"connSet 标量": 1, "connUnitTable": 12, "connUnitRevsTable": 4,
		"connUnitSensorTable": 8, "connUnitPortTable": 8,
	}
	for tb, n := range want {
		if byTable[tb] != n {
			t.Fatalf("表 %s 编目条数=%d，应 %d", tb, byTable[tb], n)
		}
	}
	// 任务点名符号必须全部在册
	for _, sym := range []string{
		"connUnitState", "connUnitStatus", "connUnitProduct", "connUnitSn", // 单元：状态/型号/序列号
		"connUnitRevsRevId",                                                                                   // 固件（修订号载体）
		"connUnitPortState", "connUnitPortStatus", "connUnitPortSpeed", "connUnitPortType", "connUnitPortWwn", // 端口四点
		"connUnitSensorStatus", "connUnitSensorMessage", // 传感器：状态/温度读数候选载体
	} {
		if _, ok := ME4LookupSymbol(sym); !ok {
			t.Fatalf("任务点名符号 %s 未编目", sym)
		}
	}
	// 状态族必须有已核枚举（原文定版）+归一档位；温度读数列禁登记成数值符号
	for _, s := range rows {
		if s.Judgement == Me4JudgementStatus {
			if s.Unit != "status" || len(s.EnumMap) == 0 || s.EnumNote == "" {
				t.Fatalf("%s 状态族登记不全（单位/枚举注记/归一档位）", s.Symbol)
			}
		}
	}
	if s, _ := ME4LookupSymbol("connUnitSensorMessage"); s.Judgement == Me4JudgementTrend {
		t.Fatalf("connUnitSensorMessage 是文本列，禁判成数值趋势（标准表无数值读数列）")
	}
}

// TestME4StatusNormalization 状态归一：已登记值逐值断言；未登记值/未知符号一律 unknown（禁涂绿）。
func TestME4StatusNormalization(t *testing.T) {
	cases := []struct {
		symbol string
		val    int
		want   Level
	}{
		// connUnitState：online→normal、offline→fault（判断留痕见编目 Remark）
		{"connUnitState", 2, LevelNormal}, {"connUnitState", 3, LevelFault}, {"connUnitState", 1, LevelUnknown},
		{"connUnitState", 99, LevelUnknown},
		// connUnitStatus：unused→absent、ok→normal、warning→warn、failed→fault
		{"connUnitStatus", 2, LevelAbsent}, {"connUnitStatus", 3, LevelNormal},
		{"connUnitStatus", 4, LevelWarn}, {"connUnitStatus", 5, LevelFault}, {"connUnitStatus", 99, LevelUnknown},
		// 传感器：other→unknown（禁涂绿）
		{"connUnitSensorStatus", 3, LevelNormal}, {"connUnitSensorStatus", 4, LevelWarn},
		{"connUnitSensorStatus", 5, LevelFault}, {"connUnitSensorStatus", 2, LevelUnknown},
		// 端口硬件状态：bypassed→warn；原文 4 值定版（diagnostics(5) 不存在）越界值归 unknown
		{"connUnitPortState", 2, LevelNormal}, {"connUnitPortState", 3, LevelFault},
		{"connUnitPortState", 4, LevelWarn}, {"connUnitPortState", 5, LevelUnknown},
		// 端口协议状态：6-8（notparticipating/initializing/bypass）标签原文已核、归一档位判断
		// 待实机核验后补——暂不登记归 unknown（禁涂绿）；9（ols）原文无此值
		{"connUnitPortStatus", 3, LevelNormal}, {"connUnitPortStatus", 2, LevelAbsent},
		{"connUnitPortStatus", 5, LevelFault}, {"connUnitPortStatus", 6, LevelUnknown},
		{"connUnitPortStatus", 7, LevelUnknown}, {"connUnitPortStatus", 8, LevelUnknown},
		{"connUnitPortStatus", 9, LevelUnknown},
		// 非状态族符号与未知符号：恒 unknown
		{"connUnitType", 11, LevelUnknown}, {"no-such-symbol", 1, LevelUnknown},
	}
	for _, c := range cases {
		if got := NormalizeME4Status(c.symbol, c.val); got != c.want {
			t.Fatalf("NormalizeME4Status(%s,%d)=%s，应 %s", c.symbol, c.val, got, c.want)
		}
	}
}

// TestME4TrapFramework DELLTRAPS 5 条私有 trap（ 原文已核落编目，全保留）＋FCGMT 标准事件弧
// 5 条（ 完整原文核清翻正：弧/varbinds/Pending 逐条钉定）。
func TestME4TrapFramework(t *testing.T) {
	tf := ME4TrapFramework()
	if tf.Brand != "dell" || tf.DellEnterprise != 674 {
		t.Fatalf("trap 框架品牌/号段不符：%+v", tf)
	}
	// ：DellTrapsArc 原文定版（dell={enterprises 674}，trap 事件弧=674.0）
	if tf.DellTrapsArc != "1.3.6.1.4.1.674.0" {
		t.Fatalf("DELLTRAPS trap 事件弧=%q，应 1.3.6.1.4.1.674.0（DELLTRAPS-MIB 原文行25/30-113 定版）", tf.DellTrapsArc)
	}
	// 私有 trap 5 条：OID 原文实算（::= 1..5 → 674.0.N）、varbinds 三件套同、Pending=false（原文在手）
	if len(tf.PrivateDELLTraps) != 5 {
		t.Fatalf("DELLTRAPS 私有 trap 条数=%d，应 5（原文 TRAP-TYPE 全集）", len(tf.PrivateDELLTraps))
	}
	wantDell := map[string]string{
		"dellEventInfoTrap": "1.3.6.1.4.1.674.0.1", "dellEventWarningTrap": "1.3.6.1.4.1.674.0.2",
		"dellEventErrorTrap": "1.3.6.1.4.1.674.0.3", "dellEventCriticalTrap": "1.3.6.1.4.1.674.0.4",
		"dellEventResolvedTrap": "1.3.6.1.4.1.674.0.5",
	}
	for _, tr := range tf.PrivateDELLTraps {
		if want, ok := wantDell[tr.Symbol]; !ok || tr.OID != want {
			t.Fatalf("私有 trap %s OID=%s，应 %s（原文 ::= N 实算）", tr.Symbol, tr.OID, want)
		}
		if tr.Varbinds != "connUnitEventId, connUnitEventType, connUnitEventDescr" {
			t.Fatalf("私有 trap %s varbinds=%q，应三件套（原文 VARIABLES 逐条同）", tr.Symbol, tr.Varbinds)
		}
		if tr.Pending {
			t.Fatalf("私有 trap %s Pending=true——原文全文在手已逐条核对，禁写成待核", tr.Symbol)
		}
	}
	// 标准事件弧参考 5 条（ 完整原文核清翻正，FCMGMT-MIB.mib trap 段行 2184-2224）：
	// 弧/varbinds/Pending 逐条钉定（禁回退成待核）；.0.2 原文无定义（仅注释「no longer used」）不补位
	if len(tf.StandardFCMGMTTraps) != 5 {
		t.Fatalf("标准事件弧参考条数=%d，应 5（原文 trap 段全集，.0.2 原文无定义不补位）", len(tf.StandardFCMGMTTraps))
	}
	wantStd := map[string]struct{ oid, vb string }{
		"connUnitStatusChange":       {"1.3.6.1.3.94.0.1", "connUnitStatus, connUnitState"},
		"connUnitDeletedTrap":        {"1.3.6.1.3.94.0.3", "connUnitId"},
		"connUnitEventTrap":          {"1.3.6.1.3.94.0.4", "connUnitEventId, connUnitEventType, connUnitEventObject, connUnitEventDescr"},
		"connUnitSensorStatusChange": {"1.3.6.1.3.94.0.5", "connUnitSensorStatus"},
		"connUnitPortStatusChange":   {"1.3.6.1.3.94.0.6", "connUnitPortStatus, connUnitPortState"},
	}
	seen := map[string]bool{}
	for _, tr := range tf.StandardFCMGMTTraps {
		want, ok := wantStd[tr.Symbol]
		if !ok {
			t.Fatalf("标准事件弧出现原文全集外条目：禁增删/挂错弧：%s", tr.Symbol)
		}
		if tr.OID != want.oid {
			t.Fatalf("%s OID=%s，应 %s（原文 ::= N 实算）", tr.Symbol, tr.OID, want.oid)
		}
		if tr.Varbinds != want.vb {
			t.Fatalf("%s varbinds=%q，应 %q（原文 VARIABLES 照录）", tr.Symbol, tr.Varbinds, want.vb)
		}
		if tr.Pending {
			t.Fatalf("%s Pending=true—— 完整原文 trap 段已核清，禁回退成待核", tr.Symbol)
		}
		seen[tr.OID] = true
	}
	if len(seen) != 5 {
		t.Fatalf("标准事件弧钉定覆盖=%d，应 5（五条须全部在册）", len(seen))
	}
	// 编目符号集本体不混入任何 trap OID（事件弧 94.0 与私有弧 674 都不入符号编目）
	for _, s := range ME4Symbols() {
		if strings.HasPrefix(s.OID, "1.3.6.1.3.94.0.") {
			t.Fatalf("符号编目混入标准事件弧 OID：%s %s", s.Symbol, s.OID)
		}
		if strings.HasPrefix(s.OID, "1.3.6.1.4.1.674.") {
			t.Fatalf("符号编目混入 DELLTRAPS 私有弧 OID：%s %s", s.Symbol, s.OID)
		}
	}
}

// TestME4CorpusAlignment 靶数据逐条对齐（ 验收三条合一）：
// corpus/walks ME4 语料的每个 FCMGMT 实例 OID 必须落在编目列 OID 之下（逐条对齐），
// 逐列实例数与靶形态一致（双控 connUnit×2、Revs×2、Sensor×8、Port×8、uNumber×1），
// 语料全表 OID 严格数字序递增（真 walk 形态）。
func TestME4CorpusAlignment(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..",
		"testbed", "simulator", "corpus", "walks", "me4-dual-ctrl-fcmgmt.walk")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ME4 靶语料不可读 %s：%v——生成脚本产出须入库（genme4corpus）", path, err)
	}
	lines := strings.Split(string(data), "\n")
	var oids []string
	for _, ln := range lines {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		eq := strings.Index(ln, " = ")
		if eq < 0 {
			t.Fatalf("语料行无 ' = ' 分隔：%q", ln)
		}
		oids = append(oids, strings.TrimPrefix(strings.TrimSpace(ln[:eq]), "."))
	}
	if len(oids) == 0 {
		t.Fatalf("语料文体为空：%s", path)
	}
	// 全表严格数字序递增（GETNEXT 游标要求；语料红线）
	for i := 1; i < len(oids); i++ {
		if me4OIDCompare(oids[i-1], oids[i]) >= 0 {
			t.Fatalf("语料未按 OID 数字序严格递增（%s ↔ %s）", oids[i-1], oids[i])
		}
	}
	// FCMGMT 实例逐条对齐编目列＋逐列实例数
	cols := ME4OIDColumns()
	counts := map[string]int{}
	totalFCMGMT := 0
	for _, oid := range oids {
		if !strings.HasPrefix(oid, "1.3.6.1.3.94.") {
			continue // system 组等非 FCMGMT 段不入对账面
		}
		totalFCMGMT++
		col := ""
		for _, c := range cols {
			if oid == c || strings.HasPrefix(oid, c+".") {
				col = c
				break
			}
		}
		if col == "" {
			t.Fatalf("语料实例 OID %s 落不到任何编目列——靶数据与符号集编目不对齐（禁漂移）", oid)
		}
		counts[col]++
	}
	wantPerTable := map[string]int{
		"connSet 标量": 1, "connUnitTable": 2, "connUnitRevsTable": 2,
		"connUnitSensorTable": 8, "connUnitPortTable": 8,
	}
	for _, s := range ME4Symbols() {
		want := wantPerTable[s.Table]
		if got := counts[s.OID]; got != want {
			t.Fatalf("编目列 %s（%s）语料实例数=%d，应 %d（靶形态：双控/8FC 口/8 传感器）", s.Symbol, s.OID, got, want)
		}
		delete(counts, s.OID)
	}
	if len(counts) != 0 {
		var extra []string
		for c := range counts {
			extra = append(extra, c)
		}
		sort.Strings(extra)
		t.Fatalf("语料存在编目外 FCMGMT 实例：%v（禁多列）", extra)
	}
	if totalFCMGMT != 161 {
		t.Fatalf("FCMGMT 段实例总数=%d，应 161（uNumber 1＋connUnit 24＋Revs 8＋Sensor 64＋Port 64）", totalFCMGMT)
	}
}

// me4OIDCompare OID 数字序比较（逐弧数值，非字符串序）。
func me4OIDCompare(a, b string) int {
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

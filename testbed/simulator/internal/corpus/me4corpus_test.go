// me4corpus_test.go —— ME4 靶语料可读性自测（ 验收：靶数据样例可被现有解析路径读出）。
//
// 现有解析路径＝本包 Load（mibui-walk-v1 元数据红线校验＋walkfmt 文体解析＋OID 数字序
// 强制＋SelfCheck 脱敏自检，fail-closed）——simagent/runner 载入靶数据走的正是这条路径。
// 本测试直接 Load 仓库内实物样例 corpus/walks/me4-dual-ctrl-fcmgmt.walk，
// 断言靶形态：双控 connUnit×2、Revs×2、Sensor×8、Port×8、uNumber×1（FCMGMT 段 161 条）。
package corpus

import (
	"strings"
	"testing"
)

// TestLoadME4Corpus 实物样例过现有解析路径（红线一二在 Load 内 fail-closed）。
func TestLoadME4Corpus(t *testing.T) {
	const path = "../../corpus/walks/me4-dual-ctrl-fcmgmt.walk"
	f, err := Load(path)
	if err != nil {
		t.Fatalf("ME4 靶语料未过现有解析路径 Load：%v", err)
	}
	if f.Meta.CorpusID != "me4-dual-ctrl-fcmgmt" {
		t.Fatalf("corpus_id=%q", f.Meta.CorpusID)
	}
	if f.Meta.Provenance != "synthetic-edge-case" {
		t.Fatalf("provenance=%q，应 synthetic-edge-case（合成靶数据）", f.Meta.Provenance)
	}
	if !f.Meta.Sanitized {
		t.Fatal("sanitized 未标 true（红线）")
	}
	// 靶形态计数：双控/8FC 口/8 传感器
	want := map[string]int{
		"1.3.6.1.3.94.1.1.0":   1, // uNumber.0
		"1.3.6.1.3.94.1.6.1.":  24, // connUnitEntry 列（12 列×2 控）
		"1.3.6.1.3.94.1.7.1.":  8,  // revs（4 列×2 控）
		"1.3.6.1.3.94.1.8.1.":  64, // sensor（8 列×4×2）
		"1.3.6.1.3.94.1.10.1.": 64, // port（8 列×4×2）
	}
	counts := map[string]int{}
	for _, vb := range f.Varbinds {
		for p := range want {
			if strings.HasPrefix(vb.OID, p) {
				counts[p]++
			}
		}
	}
	for p, n := range want {
		if counts[p] != n {
			t.Fatalf("FCMGMT 段 %s* 实例数=%d，应 %d", p, counts[p], n)
		}
	}
	if len(f.Varbinds) != 166 {
		t.Fatalf("语料 varbinds=%d，应 166（FCMGMT 161＋system 5）", len(f.Varbinds))
	}
}

package configedit

import (
	"strings"
	"testing"
)

func TestLineDiffIdentical(t *testing.T) {
	d := lineDiff("a\nb\n", "a\nb\n")
	if d.Added != 0 || d.Removed != 0 || len(d.Hunks) != 0 {
		t.Fatalf("同内容应零差异: %+v", d)
	}
}

func TestLineDiffMiddleEdit(t *testing.T) {
	old := "l1\nl2\nl3\nl4\nl5"
	new := "l1\nl2x\nl3\nl4\nl5"
	d := lineDiff(old, new)
	if d.Added != 1 || d.Removed != 1 {
		t.Fatalf("单行改记 added=1/removed=1: %+v", d)
	}
	if len(d.Hunks) != 1 || d.Hunks[0].At != 2 {
		t.Fatalf("差异块定位行 2: %+v", d.Hunks)
	}
	if len(d.Hunks[0].Removed) != 1 || d.Hunks[0].Removed[0] != "l2" ||
		len(d.Hunks[0].Added) != 1 || d.Hunks[0].Added[0] != "l2x" {
		t.Fatalf("差异块内容不符: %+v", d.Hunks[0])
	}
}

func TestLineDiffCapped(t *testing.T) {
	old := strings.Repeat("x\n", lineDiffMaxLines+10)
	neu := strings.Repeat("y\n", lineDiffMaxLines+10)
	d := lineDiff(old, neu)
	if !d.Capped {
		t.Fatalf("超限未置 capped: %+v", d)
	}
	if len(d.Hunks) != 1 || len(d.Hunks[0].Removed) != lineDiffMaxLines {
		t.Fatalf("截断未生效: %+v", d.Hunks)
	}
	if d.Removed != lineDiffMaxLines+10 {
		t.Fatalf("计数应为全量: %+v", d)
	}
}

func TestLineDiffTrailingNewlineNoPhantom(t *testing.T) {
	// 仅结尾换行差异不构成行差异（幻影行防护——落盘态差异不许冒充内容差异）
	d := lineDiff("a\nb", "a\nb\n")
	if d.Added != 0 || d.Removed != 0 {
		t.Fatalf("结尾换行差异应归零: %+v", d)
	}
}

// 红线三（round12 2.4「模拟器验过 ≠ 真机验过」）的防回归位：
// 报告构造器钉死 evidence_class/simulated/disclaimer，verdict 词表只有 sim_* 前缀——
// 任何让模拟器证据在词面上与真机证据混淆的改动在此响。
package report

import (
	"strings"
	"testing"
)

func TestNewReportPinsRedLines(t *testing.T) {
	r := NewReport("simulator-collection-round", "2026-10-30T00:00:00Z", map[string]any{"tier": "access"}, "gap-note")
	if r.EvidenceClass != "simulator" {
		t.Fatalf("evidence_class=%q want simulator", r.EvidenceClass)
	}
	if !r.Simulated {
		t.Fatal("simulated must be pinned true")
	}
	if r.Disclaimer != Disclaimer {
		t.Fatal("disclaimer must carry the显形文案 verbatim")
	}
	if r.ReportKind != "simulator-collection-round" || r.CorpusGap != "gap-note" || r.GeneratedAt != "2026-10-30T00:00:00Z" {
		t.Fatalf("constructor must pass through caller fields: %+v", r)
	}
}

func TestVerdictVocabularySimPrefixed(t *testing.T) {
	if VerdictSimPass != "sim_pass" || VerdictSimFailed != "sim_failed" {
		t.Fatalf("verdict vocabulary drifted: %q/%q", VerdictSimPass, VerdictSimFailed)
	}
	// 词面隔离：词表不得含裸 pass/failed——与真机验收口径在字面上不可混淆
	for _, v := range []string{VerdictSimPass, VerdictSimFailed} {
		if len(v) < 4 || v[:4] != "sim_" {
			t.Fatalf("verdict %q must be sim_-prefixed", v)
		}
	}
	if Disclaimer == "" || !strings.Contains(Disclaimer, "不构成真机验收证据") || !strings.Contains(Disclaimer, "不得与真机证据混排") {
		t.Fatal("disclaimer 文案缺关键红线句")
	}
}

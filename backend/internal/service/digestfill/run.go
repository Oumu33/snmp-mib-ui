// run.go —— 台账逐条回填主流程：筛选 → 逐条官方核验 → 行级改写 → 改写后全量自检 → 原子落盘。
package digestfill

import (
	"fmt"
	"os"
	"sort"
	"strings"
)

// Outcome 取值。
const (
	OutcomeVerified    = "verified"    // 三对证据一致，已（或 dry-run 下将）翻 verified
	OutcomePending     = "pending"     // 未验过，保持原验态，note 记原因
	OutcomeUnsupported = "unsupported" // 本工具不支持该组件口径，台账不动
)

// noteMarker 本工具写入 note 的段落起始标记（重跑时替换上一次的段落，不无限追加）。
const noteMarker = "；[digestfill "

// Options 运行参数。
type Options struct {
	LedgerPath string
	DryRun     bool
	Components []string // 空=全部组件
	Versions   []string // 空=全部版本（v 前缀可有可无）
}

// EntryState 条目验态快照。
type EntryState struct {
	VerifyStatus  string `json:"verify_status"`
	DigestPending bool   `json:"digest_pending"`
	ImageDigest   string `json:"image_digest"`
}

// EntryReport 单条报告。
type EntryReport struct {
	Component string     `json:"component"`
	Version   string     `json:"version"`
	Outcome   string     `json:"outcome"`
	Reason    string     `json:"reason,omitempty"`
	Before    EntryState `json:"before"`
	After     EntryState `json:"after"`
	Evidence  *Evidence  `json:"evidence,omitempty"`
}

// Summary 汇总计数。
type Summary struct {
	Candidates      int `json:"candidates"`       // 本次处理的未验条目数
	Verified        int `json:"verified"`         // 翻 verified 条数
	Pending         int `json:"pending"`          // 保持 pending 条数
	Unsupported     int `json:"unsupported"`      // 不支持条数
	SkippedVerified int `json:"skipped_verified"` // 命中筛选但已是 verified、跳过不动的条数
}

// Report 运行报告（--out 落 JSON）。
type Report struct {
	Ledger     string        `json:"ledger"`
	DryRun     bool          `json:"dry_run"`
	Components []string      `json:"components,omitempty"`
	Versions   []string      `json:"versions,omitempty"`
	StartedAt  string        `json:"started_at"`
	FinishedAt string        `json:"finished_at"`
	Written    bool          `json:"written"`
	Summary    Summary       `json:"summary"`
	Entries    []EntryReport `json:"entries"`
}

// Run 逐条核验并（非 dry-run 时）改写台账。已是 verified 的条目一律跳过不动；
// 每条翻 verified 都必须有该条自己的官方下载实算证据——没有整表翻转路径。
func Run(opts Options, v *Verifier) (*Report, error) {
	rep := &Report{Ledger: opts.LedgerPath, DryRun: opts.DryRun, Components: opts.Components,
		Versions: opts.Versions, StartedAt: v.nowString(), Entries: []EntryReport{}}
	info, err := os.Stat(opts.LedgerPath)
	if err != nil {
		return rep, fmt.Errorf("台账不可读 %s：%w", opts.LedgerPath, err)
	}
	data, err := os.ReadFile(opts.LedgerPath)
	if err != nil {
		return rep, fmt.Errorf("台账不可读 %s：%w", opts.LedgerPath, err)
	}
	lg, err := ParseLedger(data)
	if err != nil {
		return rep, err
	}
	compSet, err := componentFilter(lg, opts.Components)
	if err != nil {
		return rep, err
	}
	verSet := versionFilter(opts.Versions)

	expected := make([]LedgerEntry, len(lg.Entries))
	for i, e := range lg.Entries {
		expected[i] = *e
	}
	changed := false
	for i, e := range lg.Entries {
		if compSet != nil && !compSet[e.Component] {
			continue
		}
		if verSet != nil && !verSet[bareVersion(e.Version)] {
			continue
		}
		if e.VerifyStatus == "verified" {
			rep.Summary.SkippedVerified++
			continue
		}
		rep.Summary.Candidates++
		before := EntryState{VerifyStatus: e.VerifyStatus, DigestPending: e.DigestPending, ImageDigest: e.ImageDigest}
		vd := v.VerifyVersion(e.Component, e.Version, e.ImageDigest, e.DigestPending)
		ev := vd.Evidence
		er := EntryReport{Component: e.Component, Version: e.Version, Before: before, After: before, Evidence: &ev}
		switch {
		case vd.Unsupported:
			er.Outcome, er.Reason = OutcomeUnsupported, vd.Reason
			rep.Summary.Unsupported++
		case vd.OK:
			filled := strings.TrimSpace(e.ImageDigest) == ""
			note := appendNote(e.Note, successNote(ev, filled))
			after := EntryState{VerifyStatus: "verified", DigestPending: false, ImageDigest: ev.Digest}
			lg.Set(e, after.VerifyStatus, after.DigestPending, after.ImageDigest, note)
			er.Outcome, er.After = OutcomeVerified, after
			rep.Summary.Verified++
			changed = true
		default:
			note := appendNote(e.Note, failNote(ev.CheckedAt, vd.Reason))
			lg.Set(e, e.VerifyStatus, e.DigestPending, e.ImageDigest, note)
			er.Outcome, er.Reason = OutcomePending, vd.Reason
			rep.Summary.Pending++
			changed = true
		}
		expected[i] = *e
		rep.Entries = append(rep.Entries, er)
	}

	if changed {
		out := lg.Bytes()
		if err := selfCheck(data, out, expected); err != nil {
			rep.FinishedAt = v.nowString()
			return rep, fmt.Errorf("改写后台账自检失败（未写盘）：%w", err)
		}
		if !opts.DryRun {
			tmp := opts.LedgerPath + ".digestfill.tmp"
			if err := os.WriteFile(tmp, out, info.Mode().Perm()); err != nil {
				rep.FinishedAt = v.nowString()
				return rep, fmt.Errorf("台账写入失败：%w", err)
			}
			if err := os.Rename(tmp, opts.LedgerPath); err != nil {
				_ = os.Remove(tmp)
				rep.FinishedAt = v.nowString()
				return rep, fmt.Errorf("台账替换失败：%w", err)
			}
			rep.Written = true
		}
	}
	rep.FinishedAt = v.nowString()
	return rep, nil
}

// selfCheck 改写结果自检：行数不变、全量重解析逐条等于预期（未处理条目=原值）。
func selfCheck(before, after []byte, expected []LedgerEntry) error {
	if strings.Count(string(before), "\n") != strings.Count(string(after), "\n") {
		return fmt.Errorf("行数变化")
	}
	lg2, err := ParseLedger(after)
	if err != nil {
		return err
	}
	if len(lg2.Entries) != len(expected) {
		return fmt.Errorf("条目数 %d ≠ 预期 %d", len(lg2.Entries), len(expected))
	}
	for i, got := range lg2.Entries {
		w := expected[i]
		if got.Component != w.Component || got.Version != w.Version || got.ImageDigest != w.ImageDigest ||
			got.DigestPending != w.DigestPending || got.VerifyStatus != w.VerifyStatus || got.Note != w.Note {
			return fmt.Errorf("第 %d 条（%s %s）回读值与预期不一致", i+1, w.Component, w.Version)
		}
	}
	return nil
}

func componentFilter(lg *Ledger, comps []string) (map[string]bool, error) {
	if len(comps) == 0 {
		return nil, nil
	}
	known := map[string]bool{}
	for _, e := range lg.Entries {
		known[e.Component] = true
	}
	set := map[string]bool{}
	var unknown []string
	for _, c := range comps {
		c = strings.TrimSpace(c)
		if c == "" {
			continue
		}
		if !known[c] {
			unknown = append(unknown, c)
			continue
		}
		set[c] = true
	}
	if len(unknown) > 0 {
		sort.Strings(unknown)
		return nil, fmt.Errorf("台账无组件：%s", strings.Join(unknown, "、"))
	}
	if len(set) == 0 {
		return nil, nil
	}
	return set, nil
}

func versionFilter(vers []string) map[string]bool {
	set := map[string]bool{}
	for _, v := range vers {
		if b := bareVersion(v); b != "" {
			set[b] = true
		}
	}
	if len(set) == 0 {
		return nil
	}
	return set
}

// appendNote 替换上一次本工具写入的段落（若有）后追加新段落。
func appendNote(note, seg string) string {
	if i := strings.Index(note, noteMarker); i >= 0 {
		note = note[:i]
	}
	return strings.TrimRight(note, " ") + seg
}

func successNote(ev Evidence, filled bool) string {
	action := "与台账 image_digest 逐位一致"
	if filled {
		action = "回填 image_digest"
	}
	asset := ev.Asset
	if ev.External {
		asset += "（官方门户 " + ev.AssetURL + "）"
	}
	layer := fmt.Sprintf("；制品即资产本身（%s）", action)
	if ev.Layer == "inner" {
		layer = fmt.Sprintf("；包内 %s 实算 sha256=%s（%s）", ev.InnerPath, ev.InnerSHA256, action)
	}
	return fmt.Sprintf("%s%s] 三对证据一致→verified：tag=%s（官方 %s release 在案）；资产=%s；官方校验=%s 原值 %s；资产下载实算 sha256=%s%s；校验时间 %s",
		noteMarker, ev.CheckedAt, ev.Tag, ev.Repo, asset, strings.Join(ev.ChecksumSources, "+"),
		ev.OfficialSHA256, ev.AssetSHA256, layer, ev.CheckedAt)
}

func failNote(checkedAt, reason string) string {
	return fmt.Sprintf("%s%s] 未验过、保持原验态：%s", noteMarker, checkedAt, reason)
}

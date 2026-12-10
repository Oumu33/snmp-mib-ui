// upgrade_carry.go —— 件5 升级换版「配置带过去」（2026-11-25）：
//
//	三方比对：原模板渲染（基线）→ 当前生效配置（含人工改动）→ 新版模板重渲染。人工改动=基线→当前
//	的差异块；新模板没动过的位置直接带过去（clean），新模板也改了同一处的标冲突（conflict）由用户
//	逐块确认带不带。基线不可知（当前配置不是由模板渲染而来、追溯不到原始渲染）时退化为两方比对：
//	当前配置与新渲染的每处差异都列出，缺省保留当前内容。
//	执行段：换二进制后、起新版前落盘（先 cp -p 备份现文件为 .upgrade-prev 作恢复锚点）；判败时
//	先写回旧配置再恢复旧版二进制（同一判败恢复路径），成功三步终判过才把新配置版本推为生效。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// 比对模式。
const (
	CarryModeThreeWay = "three_way" // 基线可知：区分人工改动与模板变化
	CarryModeTwoWay   = "two_way"   // 基线不可知：只能列出当前配置与新渲染的差异

	carryMaxCells = 4000000 // 行级 LCS 表上限（约 2000×2000 行）
)

// CarryHunk 一处差异块。
type CarryHunk struct {
	ID           int      `json:"id"`
	Kind         string   `json:"kind"`             // manual=人工改动 | difference=两方差异 | template=模板变化（只读）
	Status       string   `json:"status,omitempty"` // clean=新模板没动该处，可直接带过去 | conflict=新模板也改了该处
	BaseStart    int      `json:"base_start"`       // 基线行号（1 起）
	BaseLines    []string `json:"base_lines"`       // 基线该处原文
	MineLines    []string `json:"mine_lines"`       // 当前配置该处内容（人工改动后）
	NewLines     []string `json:"new_lines"`        // 新渲染该处内容
	DefaultCarry bool     `json:"default_carry"`    // 缺省是否带过去

	aS, aE, bS, bE, rs, re int
}

// CarryPlan 比对结果（预览出参；建单时以同一输入重算并按 inputs_hash 防预览后变化）。
type CarryPlan struct {
	Mode            string      `json:"mode"`
	BaseKnown       bool        `json:"base_known"`
	Hunks           []CarryHunk `json:"hunks"`
	TemplateChanges []CarryHunk `json:"template_changes"`
	InputsHash      string      `json:"inputs_hash"`

	render []string
}

func carryLines(s string) []string { return strings.Split(s, "\n") }

// carryLCS 行级最长公共子序列匹配对（升序）。
func carryLCS(a, b []string) ([][2]int, error) {
	n, m := len(a), len(b)
	if n*m > carryMaxCells {
		return nil, fmt.Errorf("配置文件过大（%d×%d 行），不做逐行比对", n, m)
	}
	dp := make([][]int32, n+1)
	for i := range dp {
		dp[i] = make([]int32, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				dp[i][j] = dp[i+1][j+1] + 1
			case dp[i+1][j] >= dp[i][j+1]:
				dp[i][j] = dp[i+1][j]
			default:
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	pairs := [][2]int{}
	i, j := 0, 0
	for i < n && j < m {
		switch {
		case a[i] == b[j]:
			pairs = append(pairs, [2]int{i, j})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			i++
		default:
			j++
		}
	}
	return pairs, nil
}

type carrySpan struct{ aS, aE, bS, bE int }

// carrySpans 相邻匹配对之间的差异区间（a[aS:aE] ↔ b[bS:bE]，至少一侧非空）。
func carrySpans(pairs [][2]int, n, m int) []carrySpan {
	out := []carrySpan{}
	pi, pj := 0, 0
	all := append(append([][2]int{}, pairs...), [2]int{n, m})
	for _, p := range all {
		if p[0] > pi || p[1] > pj {
			out = append(out, carrySpan{pi, p[0], pj, p[1]})
		}
		pi, pj = p[0]+1, p[1]+1
	}
	return out
}

func copyLines(s []string) []string {
	out := make([]string, len(s))
	copy(out, s)
	return out
}

// CarryMerge 三方（或两方）比对。baseKnown=false 时 base 入参忽略，以新渲染作基线（两方比对）。
func CarryMerge(base, current, render string, baseKnown bool) (*CarryPlan, error) {
	mode := CarryModeThreeWay
	if !baseKnown {
		mode = CarryModeTwoWay
		base = render
	}
	b, c, r := carryLines(base), carryLines(current), carryLines(render)
	sum := sha256.Sum256([]byte(mode + "\x00" + base + "\x00" + current + "\x00" + render))
	plan := &CarryPlan{Mode: mode, BaseKnown: baseKnown, Hunks: []CarryHunk{}, TemplateChanges: []CarryHunk{},
		InputsHash: hex.EncodeToString(sum[:]), render: r}
	mPairs, err := carryLCS(b, c)
	if err != nil {
		return nil, err
	}
	rPairs, err := carryLCS(b, r)
	if err != nil {
		return nil, err
	}
	toR := make([]int, len(b))
	for i := range toR {
		toR[i] = -1
	}
	for _, p := range rPairs {
		toR[p[0]] = p[1]
	}
	kind := "manual"
	if !baseKnown {
		kind = "difference"
	}
	raw := []CarryHunk{}
	for _, sp := range carrySpans(mPairs, len(b), len(c)) {
		rs := 0
		for k := sp.aS - 1; k >= 0; k-- {
			if toR[k] >= 0 {
				rs = toR[k] + 1
				break
			}
		}
		re := len(r)
		for k := sp.aE; k < len(b); k++ {
			if toR[k] >= 0 {
				re = toR[k]
				break
			}
		}
		if re < rs {
			re = rs
		}
		clean := true
		if sp.aS > 0 && toR[sp.aS-1] < 0 {
			clean = false
		}
		if sp.aE < len(b) && toR[sp.aE] < 0 {
			clean = false
		}
		if re-rs != sp.aE-sp.aS {
			clean = false
		} else {
			for k := 0; k < sp.aE-sp.aS; k++ {
				if toR[sp.aS+k] != rs+k {
					clean = false
					break
				}
			}
		}
		status := "clean"
		if !clean {
			status = "conflict"
		}
		raw = append(raw, CarryHunk{Kind: kind, Status: status, BaseStart: sp.aS + 1,
			BaseLines: copyLines(b[sp.aS:sp.aE]), MineLines: copyLines(c[sp.bS:sp.bE]), NewLines: copyLines(r[rs:re]),
			DefaultCarry: true, aS: sp.aS, aE: sp.aE, bS: sp.bS, bE: sp.bE, rs: rs, re: re})
	}
	// 渲染侧区间重叠的相邻块合并（新模板删掉了两处人工改动之间的公共行）——合并后按冲突处理
	for _, h := range raw {
		if n := len(plan.Hunks); n > 0 && h.rs < plan.Hunks[n-1].re {
			p := &plan.Hunks[n-1]
			p.aE, p.bE = h.aE, h.bE
			if h.re > p.re {
				p.re = h.re
			}
			p.BaseLines = copyLines(b[p.aS:p.aE])
			p.MineLines = copyLines(c[p.bS:p.bE])
			p.NewLines = copyLines(r[p.rs:p.re])
			p.Status = "conflict"
			continue
		}
		plan.Hunks = append(plan.Hunks, h)
	}
	for i := range plan.Hunks {
		plan.Hunks[i].ID = i + 1
	}
	if baseKnown {
		for i, sp := range carrySpans(rPairs, len(b), len(r)) {
			plan.TemplateChanges = append(plan.TemplateChanges, CarryHunk{ID: i + 1, Kind: "template", BaseStart: sp.aS + 1,
				BaseLines: copyLines(b[sp.aS:sp.aE]), MineLines: []string{}, NewLines: copyLines(r[sp.bS:sp.bE])})
		}
	}
	return plan, nil
}

// DefaultAccept 缺省带过去的块集合。
func (p *CarryPlan) DefaultAccept() map[int]bool {
	out := map[int]bool{}
	for _, h := range p.Hunks {
		if h.DefaultCarry {
			out[h.ID] = true
		}
	}
	return out
}

// Build 按用户确认的块集合生成带过去的配置内容：新渲染为底，确认带过去的块换成当前配置该处内容。
func (p *CarryPlan) Build(accept map[int]bool) string {
	out := []string{}
	cursor := 0
	for _, h := range p.Hunks {
		rs := h.rs
		if rs < cursor {
			rs = cursor
		}
		re := h.re
		if re < rs {
			re = rs
		}
		out = append(out, p.render[cursor:rs]...)
		if accept[h.ID] {
			out = append(out, h.MineLines...)
		} else {
			out = append(out, p.render[rs:re]...)
		}
		cursor = re
	}
	if cursor < len(p.render) {
		out = append(out, p.render[cursor:]...)
	}
	return strings.Join(out, "\n")
}

// ---- 执行段 ----

// stepUpgradeConfig 升级/整单回滚的配置落盘：现文件在场先 cp -p 备份为 .upgrade-prev（哈希对账=恢复锚点），
// 再按版本内容落盘（与安装单部署期配置同一落盘实现：cred:// 通道层回填、0600/0644、远端哈希对账）。
func (e *Engine) stepUpgradeConfig(ctx context.Context, ch sshx.Channel, o *model.DeployOrder, plan *model.OrderTargetPlan,
	s *model.OrderStep, ref configStepRef) (json.RawMessage, error) {

	// 与安装链同一解析（resolveConfigHostPath，）：只携版本时按目标登记名。
	dest := e.resolveConfigHostPath(model.ConfigPayloadRef{
		ConfigVersionID: ref.VersionID, FilePath: ref.FilePath,
		CredentialBearing: ref.CredentialBearing,
	}, s.ComponentKey)
	backup := map[string]any{"had_old": false}
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+dest, sshx.RunOpts{Timeout: 5 * time.Second})
	// 非零退出=文件不在场（result 在、err 非空）；result 为 nil 才是通道级失败（同 stepBinaryBackup 口径）
	if err != nil && (ex == nil || ex.ExitCode == 0) {
		return nil, fmt.Errorf("配置文件存在性探测失败: %w", err)
	}
	if ex != nil && ex.ExitCode == 0 {
		oldHash, herr := ch.RemoteHash(ctx, dest)
		if herr != nil || oldHash == "" {
			return nil, fmt.Errorf("现配置文件哈希读取失败（恢复锚点不可用，拒绝覆盖）: %v", herr)
		}
		prev := dest + ".upgrade-prev"
		r, rerr := ch.Run(ctx, "/bin/cp -p "+dest+" "+prev, sshx.RunOpts{Timeout: 30 * time.Second})
		if rerr != nil || r == nil || r.ExitCode != 0 {
			return nil, fmt.Errorf("现配置文件备份失败: %s", runErrText(rerr))
		}
		bh, herr := ch.RemoteHash(ctx, prev)
		if herr != nil || bh != oldHash {
			return nil, fmt.Errorf("配置备份哈希与源不符（%s ≠ %s）——锚点不可信，拒绝覆盖", bh, oldHash)
		}
		backup = map[string]any{"had_old": true, "backup_path": prev, "backup_sha256": bh}
	}
	sub := *plan
	sub.Configs = map[string]model.ConfigPayloadRef{s.ComponentKey: {
		ConfigVersionID: ref.VersionID, FilePath: dest, CredentialBearing: ref.CredentialBearing,
	}}
	// 升级链恒携版本引用（走不到模板兜底分支），hostID 传 0。
	landed, lerr := e.stepDeployConfig(ctx, ch, o, &sub, s, 0)
	out := map[string]any{
		"written": true, "file_path": dest, "config_version_id": ref.VersionID,
		"config_backup": backup, "landed": landed,
		"note": "配置落盘（换二进制后、起服前）；现文件已备份为恢复锚点，判败时先写回旧配置再恢复旧版二进制",
	}
	if lerr != nil {
		return mustJSON(out), lerr
	}
	if ref.MarkDispatched {
		e.markCarryDispatched(ref.VersionID, o)
	}
	return mustJSON(out), nil
}

// markCarryDispatched 带过去的配置版本落盘登记（generated→dispatched，deploy_order_id=升级单；
// 续装重跑已登记的不重复登记）。
func (e *Engine) markCarryDispatched(versionID int64, o *model.DeployOrder) {
	v, err := e.db.GetConfigVersion(versionID)
	if err != nil || v == nil {
		return
	}
	if v.Status != model.CVStatusGenerated && v.Status != model.CVStatusDraft {
		return
	}
	if err := e.db.MarkVersionDispatched(versionID, o.ID, nil, nil, repo.AuditActor{Name: "deploy-engine"}); err != nil {
		log.Printf("[deploy] 升级带配置版本 %d dispatched 登记未落: %v", versionID, err)
		return
	}
	e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
		"kind": "config_version", "config_version_id": versionID, "to": model.CVStatusDispatched,
		"note": "升级带过去的配置已落盘（三步终判全过后推为生效）",
	})
}

// restoreUpgradeConfigOnFail 判败时写回旧配置（在恢复旧版二进制、重起之前）。无配置落盘项=nil。
func (e *Engine) restoreUpgradeConfigOnFail(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan,
	hr *model.HostRun, failed *model.OrderStep) map[string]any {

	if configStepFor(plan, hr.HostID, failed.ComponentKey) == nil {
		return nil
	}
	var cfg *model.OrderStep
	for i := range hr.Steps {
		if hr.Steps[i].ComponentKey == failed.ComponentKey && hr.Steps[i].Stage == model.StageRenderConfig {
			cfg = &hr.Steps[i]
		}
	}
	notNeeded := map[string]any{"result": "not_needed", "note": "配置尚未落盘（判败发生在配置落盘之前），无需写回"}
	if cfg == nil || cfg.Detail == nil {
		return notNeeded
	}
	var d struct {
		Written  bool   `json:"written"`
		FilePath string `json:"file_path"`
		Backup   *struct {
			HadOld     bool   `json:"had_old"`
			BackupPath string `json:"backup_path"`
			BackupSHA  string `json:"backup_sha256"`
		} `json:"config_backup"`
	}
	if json.Unmarshal(cfg.Detail, &d) != nil || !d.Written {
		return notNeeded
	}
	if d.Backup == nil || d.FilePath == "" {
		return map[string]any{"result": "failed", "reason": "配置落盘回执缺失备份记录，无法确认旧配置——现场保留待人工"}
	}
	dest := d.FilePath
	if d.Backup.HadOld {
		r, err := ch.Run(ctx, "/bin/cp -p "+d.Backup.BackupPath+" "+dest, sshx.RunOpts{Timeout: 30 * time.Second})
		if err != nil || r == nil || r.ExitCode != 0 {
			return map[string]any{"result": "failed", "file_path": dest, "reason": "旧配置回拷失败: " + runErrText(err)}
		}
		h, herr := ch.RemoteHash(ctx, dest)
		if herr != nil || h != d.Backup.BackupSHA {
			return map[string]any{"result": "failed", "file_path": dest,
				"reason": fmt.Sprintf("写回后哈希与升级前不符（%s ≠ %s）——现场保留待人工", h, d.Backup.BackupSHA)}
		}
		return map[string]any{"result": "restored", "file_path": dest, "from": d.Backup.BackupPath, "sha256": h,
			"note": "旧配置已从升级前备份写回（哈希一致）"}
	}
	r, err := ch.Run(ctx, "/bin/rm -f "+dest, sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil || r == nil || r.ExitCode != 0 {
		return map[string]any{"result": "failed", "file_path": dest, "reason": "删除本单新落的配置文件失败: " + runErrText(err)}
	}
	return map[string]any{"result": "restored", "file_path": dest, "note": "升级前该文件不存在：已删除本单新落的配置文件"}
}

// withConfigRestoreReceipt 把配置写回回执并入失败步骤回执（config_restore 字段）。
func withConfigRestoreReceipt(detail json.RawMessage, receipt map[string]any) json.RawMessage {
	m := map[string]any{}
	if len(detail) > 0 {
		_ = json.Unmarshal(detail, &m)
	}
	m["config_restore"] = receipt
	return mustJSON(m)
}

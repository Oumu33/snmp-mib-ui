// helpers.go —— 通道与时间小工具（本包内共用；禁与 dispatch/deploy 重复实现语义——仅薄封装）。
package configedit

import (
	"context"
	"strings"
	"time"

	"mibui-fusion/backend/internal/sshx"
)

func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// remoteCtx 主机侧单命令短超时上下文（远端哈希/存在性等；调用方持 cancel）。
func remoteCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 10*time.Second)
}

// remoteCtx15 全文拉取上下文（漂移差异/收编；传输量随 FetchCap 封顶——超限拒绝不冒充）。
func remoteCtx15() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 15*time.Second)
}

// remoteFileExists 主机文件存在性（test -f；「不存在」是合法对账态，与通道级失败分开）。
func remoteFileExists(ch sshx.Channel, path string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	r, err := ch.Run(ctx, "/usr/bin/test -f "+sshx.ShellQuote(path), sshx.RunOpts{Timeout: 5 * time.Second})
	if err != nil {
		if r != nil && r.ExitCode != 0 {
			return false, nil // 非零退出=test 为假=不存在
		}
		return false, err
	}
	return r.ExitCode == 0, nil
}

// ---- 行级 diff 摘要（SPEC §8 对账口径：算完即弃、只落摘要不落全文——全文以平台版本 content 为准）----

// diffHunk 差异块（at=旧内容侧 1-based 起始行；removed=旧有新无；added=新增）。
type diffHunk struct {
	At      int      `json:"at"`
	Removed []string `json:"removed,omitempty"`
	Added   []string `json:"added,omitempty"`
}

// LineDiffSummary 行级差异摘要（收编/漂移 diff_summary 落库形态）。
type LineDiffSummary struct {
	Added   int        `json:"added"`
	Removed int        `json:"removed"`
	Hunks   []diffHunk `json:"hunks,omitempty"`
	Capped  bool       `json:"capped,omitempty"` // 超摘要上限截断——全量以版本内容为准
}

const (
	lineDiffMaxHunks = 50 // 差异块数上限（防病态差异撑爆库行）
	lineDiffMaxLines = 40 // 单块行数上限（摘要是定位器不是全文）
)

// lineDiff 行级差异摘要：公共前后缀裁剪后余量记一块——摘要不追最小编辑序列，
// 足以定位差异区间与量级；行数/块数超限截断并置 capped。
func lineDiff(oldS, newS string) LineDiffSummary {
	oldL := strings.Split(strings.TrimSuffix(oldS, "\n"), "\n")
	newL := strings.Split(strings.TrimSuffix(newS, "\n"), "\n")
	sum := LineDiffSummary{}
	p := 0
	for p < len(oldL) && p < len(newL) && oldL[p] == newL[p] {
		p++
	}
	s := 0
	for s < len(oldL)-p && s < len(newL)-p && oldL[len(oldL)-1-s] == newL[len(newL)-1-s] {
		s++
	}
	rem := oldL[p : len(oldL)-s]
	add := newL[p : len(newL)-s]
	if len(rem) == 0 && len(add) == 0 {
		return sum
	}
	sum.Added, sum.Removed = len(add), len(rem)
	capped := false
	if len(rem) > lineDiffMaxLines {
		rem = rem[:lineDiffMaxLines]
		capped = true
	}
	if len(add) > lineDiffMaxLines {
		add = add[:lineDiffMaxLines]
		capped = true
	}
	if len(rem) > 0 || len(add) > 0 {
		if len(sum.Hunks) < lineDiffMaxHunks {
			sum.Hunks = append(sum.Hunks, diffHunk{At: p + 1, Removed: rem, Added: add})
		} else {
			capped = true
		}
	}
	sum.Capped = capped
	return sum
}

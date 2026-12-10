package deploy

// settle_test.go —— 落定窗复核口径（2026-12-05 进程面修复）：
// systemd 两读连续 active（慢启动先 activating 后落定应放行、永不 active 应
// 判败、通道失败上抛）；docker 同一实例稳定存活（RestartCount/StartedAt
// 不变）放行、崩溃循环（计数递增）判败且计数证据成对、未运行如实报。

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/sshx"
)

// settleFakeChannel 按脚本回放 is-active / docker inspect 读数（末条重复）。
type settleFakeChannel struct {
	activeSeq  []string
	activeIdx  int
	inspectSeq []string
	inspectIdx int
	nilRun     bool // 下一读返回 (nil, err) 模拟通道层失败
}

func (c *settleFakeChannel) Probe(ctx context.Context) error { return nil }
func (c *settleFakeChannel) PutFile(ctx context.Context, p string, b []byte, m uint32) error {
	return nil
}
func (c *settleFakeChannel) FetchFile(ctx context.Context, p string, max int64) ([]byte, error) {
	return nil, errors.New("unused")
}
func (c *settleFakeChannel) RemoteHash(ctx context.Context, p string) (string, error) {
	return "", errors.New("unused")
}
func (c *settleFakeChannel) Close() error { return nil }

func (c *settleFakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	if c.nilRun {
		c.nilRun = false
		return nil, errors.New("channel down")
	}
	switch {
	case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active "):
		out := c.activeSeq[min(c.activeIdx, len(c.activeSeq)-1)]
		c.activeIdx++
		code := 0
		if out != "active" {
			code = 3
		}
		return &sshx.RunResult{ExitCode: code, Stdout: out + "\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker inspect "):
		out := c.inspectSeq[min(c.inspectIdx, len(c.inspectSeq)-1)]
		c.inspectIdx++
		return &sshx.RunResult{ExitCode: 0, Stdout: out + "\n"}, nil
	}
	return &sshx.RunResult{ExitCode: 0}, nil
}

func TestSettleUnitActiveSlowStartPasses(t *testing.T) {
	ch := &settleFakeChannel{activeSeq: []string{"activating", "activating", "active", "active"}}
	ok, reads, last, err := settleUnitActive(context.Background(), ch, "mibui-vmagent.service", 2*time.Second, 10*time.Millisecond)
	if err != nil || !ok || last != "active" || reads != 4 {
		t.Fatalf("慢启动应落定放行：ok=%v reads=%d last=%q err=%v", ok, reads, last, err)
	}
}

func TestSettleUnitActiveNeverActiveFails(t *testing.T) {
	ch := &settleFakeChannel{activeSeq: []string{"failed"}}
	ok, _, last, err := settleUnitActive(context.Background(), ch, "mibui-vmagent.service", 300*time.Millisecond, 50*time.Millisecond)
	if err != nil || ok || last != "failed" {
		t.Fatalf("永不 active 应窗口耗尽判败：ok=%v last=%q err=%v", ok, last, err)
	}
}

func TestSettleUnitActiveFlappingFails(t *testing.T) {
	// active 与 inactive 交替——永不连续两读 active，应判败（标准不放宽）。
	ch := &settleFakeChannel{activeSeq: []string{"active", "inactive", "active", "inactive", "active", "inactive"}}
	ok, _, _, err := settleUnitActive(context.Background(), ch, "u.service", 400*time.Millisecond, 30*time.Millisecond)
	if err != nil || ok {
		t.Fatalf("交替闪烁不应放行：ok=%v err=%v", ok, err)
	}
}

func TestSettleUnitActiveChannelFailureSurfaces(t *testing.T) {
	ch := &settleFakeChannel{activeSeq: []string{"active"}, nilRun: true}
	_, _, _, err := settleUnitActive(context.Background(), ch, "u.service", time.Second, 10*time.Millisecond)
	if err == nil {
		t.Fatal("通道层失败应上抛而非进落定语义")
	}
}

func TestSettleContainerStableHealthyPasses(t *testing.T) {
	ch := &settleFakeChannel{inspectSeq: []string{"true|0|2026-12-05T00:00:00Z"}}
	ok, firstRC, lastRC, running, _, err := settleContainerStable(context.Background(), ch, "mibui-telegraf", 2*time.Second, 30*time.Millisecond, 10*time.Millisecond)
	if err != nil || !ok || !running || firstRC != 0 || lastRC != 0 {
		t.Fatalf("健康容器应稳定放行：ok=%v rc=%d→%d running=%v err=%v", ok, firstRC, lastRC, running, err)
	}
}

func TestSettleContainerCrashLoopFails(t *testing.T) {
	// 序列须长过窗口内总读数：fake 末条重复的语义下，短序列耗尽后会假装「稳定」
	// （真崩溃循环的计数永不停涨）——生成 100 条确保窗口内每读都是新实例。
	seq := make([]string, 0, 100)
	for i := 0; i < 100; i++ {
		seq = append(seq, fmt.Sprintf("true|%d|2026-12-05T00:%02d:%02dZ", i+1, i/60, i%60))
	}
	ch := &settleFakeChannel{inspectSeq: seq}
	ok, firstRC, lastRC, _, _, err := settleContainerStable(context.Background(), ch, "mibui-telegraf", 600*time.Millisecond, 30*time.Millisecond, 20*time.Millisecond)
	if err != nil || ok {
		t.Fatalf("崩溃循环应判败：ok=%v err=%v", ok, err)
	}
	if lastRC <= firstRC {
		t.Fatalf("判败证据应带计数涨幅：first=%d last=%d", firstRC, lastRC)
	}
}

func TestSettleContainerNotRunningFails(t *testing.T) {
	ch := &settleFakeChannel{inspectSeq: []string{"false|0|2026-12-05T00:00:00Z"}}
	ok, _, _, running, _, err := settleContainerStable(context.Background(), ch, "mibui-telegraf", 300*time.Millisecond, 30*time.Millisecond, 20*time.Millisecond)
	if err != nil || ok || running {
		t.Fatalf("未运行应判败且末读 running=false：ok=%v running=%v err=%v", ok, running, err)
	}
}

func TestSettleContainerRecoversOnceThenStable(t *testing.T) {
	// 启动初期崩一次（RC 0→1、StartedAt 变）后稳定存活——基准重置后应放行。
	ch := &settleFakeChannel{inspectSeq: []string{
		"true|0|2026-12-05T00:00:00Z",
		"true|1|2026-12-05T00:00:02Z",
		"true|1|2026-12-05T00:00:02Z",
	}}
	ok, firstRC, lastRC, _, _, err := settleContainerStable(context.Background(), ch, "mibui-telegraf", 2*time.Second, 30*time.Millisecond, 10*time.Millisecond)
	if err != nil || !ok || firstRC != 0 || lastRC != 1 {
		t.Fatalf("一次恢复后稳定应放行：ok=%v rc=%d→%d err=%v", ok, firstRC, lastRC, err)
	}
}

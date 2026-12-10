package deploy

// settle.go —— 进程级生效复核的落定窗（settle）口径。
//
// 实锤背景（2026-12-04/05 四例假败）：订单 571/572/592（vmagent 旗标 restart
// 后 is-active 两读 1s+1s 仍未过）与 593（抓取配置 SIGHUP 后单读非 active）——
// 事后实查服务均已正常起来、数据面全好，判败纯因复核读得太早：慢虚机上
// restart 后数秒内 unit 仍处 activating、旧进程优雅退出未完、或新进程短暂
// 重启回退。数据面终判早有  settle 口径，进程面缺位，本文件补齐：
//   - systemd：窗口内轮询 is-active，两读连续 active 才算过（沿用旧两读标准，
//     只是把观察窗从 2s 拉到落定窗）；
//   - docker：窗口内轮询 inspect，相隔 ≥settleStableGap 的两读皆 Running 且
//     RestartCount 与 StartedAt 均不变才算过——崩溃循环（订单 567 telegraf
//     RestartCount 涨到 13）下旧两读 State.Running 会在容器短暂存活的瞬间
//     放行；稳定性复核使该形态显形判败（docker restart 本身不涨
//     RestartCount，涨即 restart policy 在反复拉起）。
//
// 窗口耗尽仍未落定＝如实判败（末读状态与计数入回执），通过标准不放宽。

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/sshx"
)

const (
	settleWindow       = 15 * time.Second // 落定窗总长
	settlePollInterval = 1 * time.Second  // 轮询间隔
	settleStableGap    = 3 * time.Second  // docker 稳定性两读最小间隔
)

// settleUnitActive is-active 落定复核：window 内每 interval 一读，两读连续
// active 返回 ok=true；通道层失败（无读数）以 err 上抛——那不是状态读数、
// 不进落定语义；窗口耗尽 ok=false、last 为末读状态、reads 为总读数。
func settleUnitActive(ctx context.Context, ch sshx.Channel, unit string, window, interval time.Duration) (ok bool, reads int, last string, err error) {
	deadline := time.Now().Add(window)
	consecutive := 0
	for {
		ar, rerr := ch.Run(ctx, "/usr/bin/systemctl is-active "+unit, sshx.RunOpts{Timeout: 10 * time.Second})
		if ar == nil {
			return false, reads, last, fmt.Errorf("is-active 执行失败: %s", runErrText(rerr))
		}
		reads++
		last = trim(ar.Stdout)
		if last == "active" {
			consecutive++
			if consecutive >= 2 {
				return true, reads, last, nil
			}
		} else {
			consecutive = 0
		}
		if !time.Now().Add(interval).Before(deadline) {
			return false, reads, last, nil
		}
		time.Sleep(interval)
	}
}

// containerState docker inspect 单读（Running/RestartCount/StartedAt 一次取齐）。
type containerState struct {
	Running      bool
	RestartCount int64
	StartedAt    string
}

func readContainerState(ctx context.Context, ch sshx.Channel, name string) (*containerState, error) {
	ir, err := ch.Run(ctx, fmt.Sprintf("/usr/bin/docker inspect -f '{{.State.Running}}|{{.RestartCount}}|{{.State.StartedAt}}' %s", name), sshx.RunOpts{Timeout: 10 * time.Second})
	if ir == nil {
		return nil, fmt.Errorf("容器状态复核执行失败: %s", runErrText(err))
	}
	parts := strings.Split(trim(ir.Stdout), "|")
	if len(parts) != 3 {
		return nil, fmt.Errorf("容器状态复核输出不可解析: %q", trim(ir.Stdout))
	}
	rc, perr := strconv.ParseInt(parts[1], 10, 64)
	if perr != nil {
		return nil, fmt.Errorf("容器 RestartCount 不可解析: %q", parts[1])
	}
	return &containerState{Running: parts[0] == "true", RestartCount: rc, StartedAt: parts[2]}, nil
}

// settleContainerStable 容器落定复核：window 内每 interval 轮询——同一进程
// 实例（StartedAt 与 RestartCount 均不变）相隔 ≥gap 的两读皆 Running →
// ok=true；通道/解析失败以 err 上抛；窗口耗尽 ok=false。firstRC/lastRC 为
// 窗口内首末读的 RestartCount（判败回执证据：涨幅即崩溃循环实证），
// lastRunning 为末读运行态。
func settleContainerStable(ctx context.Context, ch sshx.Channel, name string, window, gap, interval time.Duration) (ok bool, firstRC, lastRC int64, lastRunning bool, reads int, err error) {
	deadline := time.Now().Add(window)
	var prev *containerState
	var prevAt time.Time
	for {
		st, rerr := readContainerState(ctx, ch, name)
		if rerr != nil {
			return false, firstRC, lastRC, lastRunning, reads, rerr
		}
		reads++
		if reads == 1 {
			firstRC = st.RestartCount
		}
		lastRC = st.RestartCount
		lastRunning = st.Running
		now := time.Now()
		if prev != nil && st.Running && prev.Running &&
			st.RestartCount == prev.RestartCount && st.StartedAt == prev.StartedAt &&
			now.Sub(prevAt) >= gap {
			return true, firstRC, lastRC, lastRunning, reads, nil
		}
		switch {
		case !st.Running:
			prev = nil // 非运行读数不作稳定性基准
		case prev == nil || st.StartedAt != prev.StartedAt || st.RestartCount != prev.RestartCount:
			prev, prevAt = st, now // 新实例出现才重置基准；同实例后续读沿用首见时刻
		}
		if !now.Add(interval).Before(deadline) {
			return false, firstRC, lastRC, lastRunning, reads, nil
		}
		time.Sleep(interval)
	}
}

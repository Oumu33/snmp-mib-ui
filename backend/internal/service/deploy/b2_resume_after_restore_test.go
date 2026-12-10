// b2_resume_after_restore_test.go —— lifecycle 缺口清单 B2 回归锚点（P1 修复）：
// 判败恢复达成后（旧版二进制回位+重起），resume 不得只重跑终判步对旧版进程判过 →
// succeeded → 按 plan.Versions 回写未真跑的钉定版本（expected_version 污染——单测级坐实
// 见 内部台账）。
//
// 修复语义：resume 对携恢复回执的主机×组件重播种（reseed）——service_stop/binary_swap/
// start_stop 检查点复位重跑，续装=真重投钉定版再终判；订单成功⇔钉定版真在场。
//
// 两形态：
//
//	① broken-stays-broken（O3 同款）：坏制重投仍坏 → resume 再判败再恢复，订单 failed，
//	   expected_version 维持旧版（污染死路）；
//	② transient（A2 同款窗口形态）：坏制为瞬态（重投后监听）→ resume 真重投后判过，
//	   订单 succeeded 且 expected_version=钉定版（回写挣得，非空转）。
package deploy

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// b2ProbeChannel scriptedChannel 包装：PutFile 翻转盘上世界态（新版重投落位=非旧版在场）。
type b2ProbeChannel struct {
	*scriptedChannel
	onPut func()
}

func (c *b2ProbeChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	c.onPut()
	return c.scriptedChannel.PutFile(ctx, remotePath, content, fileMode)
}

// b2RunBrokenUpgradeThenResume O3 复刻→恢复达成→不卸载立即 resume：
// brokenAfterRedelivery=false 时重投后的新版可监听（瞬态窗口形态），true 时恒坏（O3 形态）。
// 返回（首跑终态、resume 终态、PutFile 次数、resume 后实例行）。
func b2RunBrokenUpgradeThenResume(t *testing.T, db *repo.DB, brokenAfterRedelivery bool) (string, string, int, *model.ComponentInstance) {
	t.Helper()
	stash := retryBackoffs
	retryBackoffs = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond}
	t.Cleanup(func() { retryBackoffs = stash })

	_, hostID, versionID, artPath := lifecycleExecFixture(t, db)
	// 实例登记=旧版 v0.26.0 在装（升级对象的真实起点）
	if _, err := db.Exec(`UPDATE component_instances SET expected_version='v0.26.0' WHERE component_id=1 AND host_id=?`, hostID); err != nil {
		t.Fatalf("置实例登记版本: %v", err)
	}
	newBytes, _ := os.ReadFile(artPath)
	restored := false // 盘上 bin 当前=旧版？（恢复回位/新版重投翻转）
	putCount := 0
	// 服务态状态机（替代旧奇偶交替脚本）：旧版起点=在跑；stop/start/restart 命令
	// 翻转状态，is-active 按状态应答。settle 落定窗（2026-12-05 派单②）要求连续
	// 两读 active，奇偶交替脚本永远凑不齐两连读——状态机才是真实世界形态。
	svcRunning := true
	ch := &scriptedChannel{}
	wch := &b2ProbeChannel{scriptedChannel: ch, onPut: func() {
		putCount++
		restored = false // 新版落位：盘上回=新版
	}}
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.Contains(cmd, "systemctl stop"):
			svcRunning = false
			return &sshx.RunResult{ExitCode: 0}, nil
		case strings.Contains(cmd, "systemctl start") || strings.Contains(cmd, "systemctl restart"):
			svcRunning = true
			return &sshx.RunResult{ExitCode: 0}, nil
		case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active"):
			if svcRunning {
				return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
			}
			return &sshx.RunResult{ExitCode: 3, Stdout: "inactive\n"}, nil
		case strings.HasPrefix(cmd, "/usr/bin/curl"):
			if restored {
				return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil // 旧版进程在听：探活过（B2 判过位）
			}
			if !brokenAfterRedelivery && putCount >= 2 {
				return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil // 重投新版=瞬态已愈：探活过
			}
			return &sshx.RunResult{ExitCode: 7, Stderr: "curl: (7) Failed to connect"}, nil // 新版坏制：不监听
		}
		return nil, nil
	}
	ch.hashFn = func(path string) string {
		if path == "/opt/mibui-testbed/bin/bb/component-binary.prev" {
			return lcOldSHA
		}
		if path == "/opt/mibui-testbed/bin/bb/component-binary" {
			if restored {
				return lcOldSHA // 恢复后回位=旧版摘要
			}
			if ch.puts[path] != nil {
				return lcSum(newBytes) // 新版投递落地
			}
			return lcOldSHA // 投递前=旧版在场
		}
		return ""
	}
	orderID := buildUpgradeOrder(t, db, hostID, versionID, artPath)

	mkEngine := func() *Engine {
		e := NewEngine(db, nil, nil, nil, EngineConfig{})
		e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
			return wch, func() {}, nil
		}
		return e
	}
	e1 := mkEngine()
	e1.Enqueue(orderID)
	first := waitTerminal(t, db, orderID, 120*time.Second) // 健康探针 30s 预算窗×（首跑+恢复）+settle 落定读窗，30s 旧标定必超时（2026-12-05 派单②注记）
	if first != model.OrderFailed {
		o, _ := db.GetOrder(orderID)
		t.Fatalf("首跑（O3 形态：新版起得来、健康判败）应 failed，实得 %s（steps=%s）", first, string(o.Steps))
	}
	// 机械不变量：恢复达成（cp 回拷在场）+ 判败不回写（expected_version 维持 v0.26.0）
	cpBack := false
	for _, cmd := range ch.commands {
		if cmd == "/bin/cp -p /opt/mibui-testbed/bin/bb/component-binary.prev /opt/mibui-testbed/bin/bb/component-binary" {
			cpBack = true
		}
	}
	if !cpBack {
		t.Fatalf("恢复回拷命令缺失（恢复未达成）: %v", ch.commands)
	}
	inst0, _ := db.InstanceForDeployCheck(1, hostID)
	if inst0 == nil || inst0.ExpectedVersion != "v0.26.0" {
		t.Fatalf("首跑判败后实例登记版本=%+v want v0.26.0（判败不回写）", inst0)
	}
	t.Logf("[B2] 首跑 failed/health_check_failed，恢复达成，expected_version=%s status=%s", inst0.ExpectedVersion, inst0.Status)

	// ---- 不卸载，立即 resume ----
	e2 := mkEngine()
	if err := e2.Resume(orderID, repo.AuditActor{Name: "b2-test"}); err != nil {
		t.Fatalf("resume 调用失败: %v", err)
	}
	// 续装前订单已是 failed——waitTerminal 一读即回旧终态（g3 同款陷阱），先等离开 failed 再等终态
	waitOrderLeftStatus(t, db, orderID, model.OrderFailed, 10*time.Second)
	final := waitTerminal(t, db, orderID, 120*time.Second) // 同上：坏制重投再走一遍探针预算窗

	// 回写窗口：引擎先落订单终态、后回写实例面（waitForInstanceStatus 同口径）——有界等沉降
	inst := func() *model.ComponentInstance {
		deadline := time.Now().Add(2 * time.Second)
		cur, _ := db.InstanceForDeployCheck(1, hostID)
		for time.Now().Before(deadline) {
			if i, err := db.InstanceForDeployCheck(1, hostID); err == nil && i != nil && i.ExpectedVersion != "v0.26.0" {
				return i
			}
			time.Sleep(20 * time.Millisecond)
		}
		return cur
	}()
	return first, final, putCount, inst
}

// TestResumeAfterRestoreBrokenStaysBrokenNoPollution 形态①：坏制重投仍坏——resume 须真重投
// （binary_swap 第二次 PutFile）并再判败再恢复，订单 failed，expected_version 维持旧版。
// 修复前红形态：resume 不重投、对旧版进程判过 → succeeded → expected_version=v0.29.1 污染。
func TestResumeAfterRestoreBrokenStaysBrokenNoPollution(t *testing.T) {
	db := engineTestDB(t)
	_, final, putCount, inst := b2RunBrokenUpgradeThenResume(t, db, true)
	if putCount < 2 {
		t.Fatalf("resume 后 binary_swap 须重投钉定版（PutFile≥2），实得 %d——恢复后重播种未发生（B2 修复语义）", putCount)
	}
	if final != model.OrderFailed {
		t.Fatalf("坏制重投仍坏：resume 须诚实再判败 failed，实得 %s（对旧版进程空转判成功=B2 本形）", final)
	}
	if inst == nil || inst.ExpectedVersion != "v0.26.0" {
		t.Fatalf("expected_version 须维持旧版 v0.26.0（禁写回未真跑的钉定版），实得 %+v", inst)
	}
	t.Logf("[B2①] resume=failed（真重投 putCount=%d），expected_version 维持 v0.26.0——污染死路", putCount)
}

// TestResumeAfterRestoreTransientSucceedsWithEarnedWriteBack 形态②：瞬态窗口形态——resume
// 真重投后新版可监听，订单 succeeded 且 expected_version=钉定版（回写挣得）；binary_swap
// 必须重投（对恢复的旧版进程空转判成功不许判成）。
func TestResumeAfterRestoreTransientSucceedsWithEarnedWriteBack(t *testing.T) {
	db := engineTestDB(t)
	_, final, putCount, inst := b2RunBrokenUpgradeThenResume(t, db, false)
	if putCount < 2 {
		t.Fatalf("resume 后 binary_swap 须重投钉定版（PutFile≥2），实得 %d——恢复后重播种未发生", putCount)
	}
	if final != model.OrderSucceeded {
		t.Fatalf("瞬态重投后应 succeeded（续装价值保留），实得 %s", final)
	}
	if inst == nil || inst.ExpectedVersion != "v0.29.1" {
		t.Fatalf("重投判过后回写钉定版 v0.29.1（挣得），实得 %+v", inst)
	}
	t.Logf("[B2②] resume=succeeded（真重投 putCount=%d），expected_version=v0.29.1（挣得回写）", putCount)
}

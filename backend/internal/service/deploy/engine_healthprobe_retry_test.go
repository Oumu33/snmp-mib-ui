// engine_healthprobe_retry_test.go —— F1 探针重试窗单测（真机 §4 2026-11-21 实测回归，
// 内部台账 §24.4：systemd is-active 通过 ≠ 监听就绪，冷启动监听绑定晚于探针
// 致 4 次名义判败）：竞态先败后过须最终通过、预算耗尽须判败且证据逐次留痕、首发成功零
// 额外延迟、明确业务判定（HTTP 5xx 应答）零重试维持现口径。通道 fake 零真实网络。
package deploy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// retryVerified 探针 verified=true 夹具锚（HealthProbe.Verified 为指针）。
var retryVerified = true

// retryProbePlan 最小计划夹具：verified http_endpoint 组件（alertmanager 形态 9093 注册端点）。
func retryProbePlan(compKey string) (*model.OrderTargetPlan, *model.OrderStep) {
	comp := model.Component{
		Key: compKey, ID: 1,
		HealthProbe: model.HealthProbe{Type: "http_endpoint", Endpoint: "/-/healthy", Verified: &retryVerified},
		Ports:       []model.PortEntry{{Port: 9093, Protocol: "http"}},
	}
	plan := &model.OrderTargetPlan{
		ExecMode:   model.ExecModeExec,
		Components: map[string]model.Component{compKey: comp},
	}
	step := &model.OrderStep{Seq: 4, ComponentKey: compKey, Stage: model.StageHealthCheck, Action: "health_probe"}
	return plan, step
}

// curlScriptedChannel curl 前缀按脚本回执（runFn 计数器动态形态），其余命令回落 canned 预检回执。
func curlScriptedChannel(script func(call int) (*sshx.RunResult, error)) *scriptedChannel {
	call := 0
	return &scriptedChannel{runFn: func(cmd string) (*sshx.RunResult, error) {
		if !strings.HasPrefix(cmd, "/usr/bin/curl") {
			return nil, nil
		}
		call++
		return script(call)
	}}
}

func curlResult(exit int, code string) *sshx.RunResult {
	return &sshx.RunResult{ExitCode: exit, Stdout: code}
}

// TestHealthProbeTransientClassification F1 重试窗准入集（纯函数，零通道）：
// 无 HTTP 应答（000）的 exit 7 拒绝 / exit 28 超时 / exit 56 重置（docker-proxy 未就绪形态）
// 准许重试；拿到真实应答与其余错误码不重试。
func TestHealthProbeTransientClassification(t *testing.T) {
	cases := []struct {
		name string
		exit int
		code string
		want bool
	}{
		{name: "exit7 拒绝（冷启动监听未绑定实测形态）→ 准许重试", exit: 7, code: "000", want: true},
		{name: "exit28 -m 超时（绑定未 accept 形态）→ 准许重试", exit: 28, code: "000", want: true},
		{name: "exit56 重置（docker-proxy 后端未就绪形态，订单 99 实测）→ 准许重试", exit: 56, code: "000", want: true},
		{name: "exit56 但拿到 HTTP 应答 → 不重试", exit: 56, code: "200", want: false},
		{name: "exit22 HTTP 5xx 应答（服务已监听业务错误）→ 不重试", exit: 22, code: "500", want: false},
		{name: "exit0 非 200 应答（3xx 等）→ 不重试", exit: 0, code: "302", want: false},
		{name: "exit7 但拿到 HTTP 应答 → 不重试", exit: 7, code: "200", want: false},
		{name: "exit1 其余 curl 错误码 → 不重试（现口径）", exit: 1, code: "000", want: false},
		{name: "exit52 空应答 → 准许重试（2026-11-28 订单 337 实测补入准入集：docker-proxy 接受后后端未就绪即关连接、无应答）", exit: 52, code: "000", want: true},
		{name: "exit52 但拿到 HTTP 应答 → 不重试", exit: 52, code: "500", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := healthProbeTransient(tc.exit, tc.code); got != tc.want {
				t.Fatalf("healthProbeTransient(%d, %q)=%v want %v", tc.exit, tc.code, got, tc.want)
			}
		})
	}
}

// TestStepHealthCheckFirstProbeSuccessNoDelay 首发成功：单次尝试、零退避、回执形状与既有口径同。
func TestStepHealthCheckFirstProbeSuccessNoDelay(t *testing.T) {
	e := &Engine{}
	plan, step := retryProbePlan("alertmanager")
	ch := curlScriptedChannel(func(call int) (*sshx.RunResult, error) {
		return curlResult(0, "200"), nil
	})
	t0 := time.Now()
	detail, err := e.stepHealthCheck(context.Background(), ch, plan, step)
	wall := time.Since(t0)
	if err != nil {
		t.Fatalf("首发成功须 nil err，got %v", err)
	}
	if wall > 500*time.Millisecond {
		t.Fatalf("首发成功零额外延迟，实测墙钟 %v", wall)
	}
	if n := len(ch.commands); n != 1 {
		t.Fatalf("首发成功恰 1 次 curl，got %d", n)
	}
	var d map[string]any
	if err := json.Unmarshal(detail, &d); err != nil {
		t.Fatalf("detail 非法 JSON: %v", err)
	}
	if d["http_code"] != "200" || d["basis"] == nil || d["note"] != "探活出真值；组件实例状态照实推进" {
		t.Fatalf("首发回执形状与既有口径不符: %v", d)
	}
	if _, has := d["attempts"]; has {
		t.Fatalf("首发成功回执不得附加 attempts 字段（形状逐位同）: %v", d)
	}
}

// TestStepHealthCheckRetryRaceRecovers 竞态场景：首发 exit7 拒绝（监听绑定晚于探针实测形态）、
// 次发 200——最终通过不判败，重试证据留痕（2 次尝试、1 次起步退避）。
func TestStepHealthCheckRetryRaceRecovers(t *testing.T) {
	e := &Engine{}
	plan, step := retryProbePlan("alertmanager")
	ch := curlScriptedChannel(func(call int) (*sshx.RunResult, error) {
		if call == 1 {
			return curlResult(7, "000"), nil // 连接拒绝：监听绑定晚于探针（实测 ~75ms 竞态形态）
		}
		return curlResult(0, "200"), nil
	})
	t0 := time.Now()
	detail, err := e.stepHealthCheck(context.Background(), ch, plan, step)
	wall := time.Since(t0)
	if err != nil {
		t.Fatalf("竞态场景须最终通过，got %v", err)
	}
	if n := len(ch.commands); n != 2 {
		t.Fatalf("竞态场景恰 2 次 curl（首发+1 次重试），got %d", n)
	}
	if wall < 900*time.Millisecond || wall > 5*time.Second {
		t.Fatalf("次发前应有 1s 起步退避，实测墙钟 %v", wall)
	}
	var d map[string]any
	if err := json.Unmarshal(detail, &d); err != nil {
		t.Fatalf("detail 非法 JSON: %v", err)
	}
	if d["http_code"] != "200" {
		t.Fatalf("最终回执 http_code 须 200: %v", d)
	}
	attempts, ok := d["attempts"].([]any)
	if !ok || len(attempts) != 2 {
		t.Fatalf("竞态回执须含 2 次尝试留痕: %v", d["attempts"])
	}
	a0, a1 := attempts[0].(map[string]any), attempts[1].(map[string]any)
	if a0["disposition"] != "retry_transient" || a1["disposition"] != "success" {
		t.Fatalf("处置分类不符: %v / %v", a0, a1)
	}
	if a0["exit"] != float64(7) || a0["http_code"] != "000" || a0["at"] == nil || a0["elapsed_ms"] == nil {
		t.Fatalf("首发尝试证据不全（时间/退出码/应答码/耗时）: %v", a0)
	}
	if a1["exit"] != float64(0) || a1["http_code"] != "200" {
		t.Fatalf("次发尝试证据不全: %v", a1)
	}
}

// TestStepHealthCheckRetryBudgetExhaustedFails 持续未就绪：缩窗注入（先例 backupSlotClock 手法）
// 后预算耗尽判败，判败消息与 detail 证据逐次留痕（时间/退出码/应答码/处置）。
func TestStepHealthCheckRetryBudgetExhaustedFails(t *testing.T) {
	origBudget, origStart, origMax := healthProbeRetryBudget, healthProbeRetryDelayStart, healthProbeRetryDelayMax
	healthProbeRetryBudget = 3 * time.Second
	healthProbeRetryDelayStart = 200 * time.Millisecond
	healthProbeRetryDelayMax = 400 * time.Millisecond
	t.Cleanup(func() {
		healthProbeRetryBudget, healthProbeRetryDelayStart, healthProbeRetryDelayMax = origBudget, origStart, origMax
	})
	e := &Engine{}
	plan, step := retryProbePlan("victoria-metrics")
	ch := curlScriptedChannel(func(call int) (*sshx.RunResult, error) {
		return curlResult(7, "000"), nil // 恒拒绝：预算窗内监听始终未绑定
	})
	detail, err := e.stepHealthCheck(context.Background(), ch, plan, step)
	if err == nil {
		t.Fatalf("预算耗尽须判败，got nil err")
	}
	if !strings.Contains(err.Error(), "预算") || !strings.Contains(err.Error(), "尝试") || !strings.Contains(err.Error(), "停该台并保留现场") {
		t.Fatalf("判败消息须含预算耗尽与尝试数证据: %v", err)
	}
	if len(ch.commands) < 3 {
		t.Fatalf("预算窗内应发生多轮尝试，got %d", len(ch.commands))
	}
	var d map[string]any
	if err := json.Unmarshal(detail, &d); err != nil {
		t.Fatalf("判败 detail 非法 JSON: %v", err)
	}
	attempts, ok := d["attempts"].([]any)
	if !ok || len(attempts) != len(ch.commands) {
		t.Fatalf("判败证据须逐次留痕（attempts=%d，curl=%d）", len(attempts), len(ch.commands))
	}
	for i, raw := range attempts {
		a := raw.(map[string]any)
		if a["disposition"] != "retry_transient" {
			t.Fatalf("第 %d 次尝试处置须 retry_transient: %v", i+1, a)
		}
		if a["at"] == nil || a["exit"] != float64(7) || a["http_code"] != "000" {
			t.Fatalf("第 %d 次尝试证据不全（时间/退出码/应答码）: %v", i+1, a)
		}
	}
}

// TestStepHealthCheckBusinessErrorNoRetry 明确业务判定：HTTP 5xx 应答（服务已监听）维持现口径
// 立即判败、零重试（重试窗不稀释判败口径）。
func TestStepHealthCheckBusinessErrorNoRetry(t *testing.T) {
	e := &Engine{}
	plan, step := retryProbePlan("alertmanager")
	ch := curlScriptedChannel(func(call int) (*sshx.RunResult, error) {
		return curlResult(22, "500"), nil
	})
	detail, err := e.stepHealthCheck(context.Background(), ch, plan, step)
	if err == nil {
		t.Fatalf("HTTP 5xx 业务判定须判败，got nil err")
	}
	if !strings.Contains(err.Error(), "健康检查未过") || !strings.Contains(err.Error(), "500") {
		t.Fatalf("判败消息须维持现口径: %v", err)
	}
	if n := len(ch.commands); n != 1 {
		t.Fatalf("业务判定零重试，恰 1 次 curl，got %d", n)
	}
	var d map[string]any
	if err := json.Unmarshal(detail, &d); err != nil {
		t.Fatalf("判败 detail 非法 JSON: %v", err)
	}
	attempts := d["attempts"].([]any)
	if len(attempts) != 1 {
		t.Fatalf("业务判定留痕恰 1 次: %v", attempts)
	}
	if attempts[0].(map[string]any)["disposition"] != "fail_business" {
		t.Fatalf("处置须 fail_business: %v", attempts[0])
	}
}

// F-G1：探针预算按组件冷启分档——grafana 120s（冷启约 100s，默认 30s 必假败）；
// 其余组件与空键沿用默认预算。
func TestHealthProbeBudgetByComponent(t *testing.T) {
	if got := healthProbeBudget("grafana"); got != 120*time.Second {
		t.Fatalf("grafana 探针预算应为 120s，实得 %v", got)
	}
	if got := healthProbeBudget("prometheus"); got != healthProbeRetryBudget {
		t.Fatalf("未分档组件应沿用默认预算 %v，实得 %v", healthProbeRetryBudget, got)
	}
	if got := healthProbeBudget(""); got != healthProbeRetryBudget {
		t.Fatalf("空键应沿用默认预算 %v，实得 %v", healthProbeRetryBudget, got)
	}
}

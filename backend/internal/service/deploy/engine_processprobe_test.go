// engine_processprobe_test.go —— stepHealthCheck 对 health_probe.type=process 的执行语义
// （组件异常修复线 R-1 修复的回归锚点）：进程级判活走 systemctl is-active，不落 HTTP 探测。
package deploy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// scriptedChannel 在 fakeChannel 基础上按命令前缀返回脚本化结果（记录执行过的命令供断言）。
// 生命周期线扩展（返工书 4）：runFn 兜底钩子（动态回执如 date）、puts/hash 记录供换二进制
// 对账与数据面抽验断言。既有字段语义不变。
type scriptedChannel struct {
	fakeChannel
	responses map[string]sshx.RunResult
	commands  []string
	runFn     func(cmd string) (*sshx.RunResult, error)
	puts      map[string][]byte
	hash      map[string]string
	hashFn    func(remotePath string) string
}

func (c *scriptedChannel) Probe(ctx context.Context) error { return nil }

func (c *scriptedChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	c.commands = append(c.commands, cmd)
	for prefix, r := range c.responses {
		if strings.HasPrefix(cmd, prefix) {
			out := r.Stdout
			return &sshx.RunResult{ExitCode: r.ExitCode, Stdout: out}, nil
		}
	}
	// 部署自启回读夹具缺省（2026-12-05）：真机 is-enabled 恒有状态词回执；
	// 未显式脚本化时按 enabled 应答，免得各 runFn 的 catch-all 空回执误伤终判环。
	if strings.HasPrefix(cmd, "/usr/bin/systemctl is-enabled") {
		return &sshx.RunResult{ExitCode: 0, Stdout: "enabled\n"}, nil
	}
	if c.runFn != nil {
		if r, err := c.runFn(cmd); r != nil || err != nil {
			return r, err
		}
	}
	return c.fakeChannel.Run(ctx, cmd, opts) // 未脚本化命令回落 canned 预检回执（df/ss/date/docker）
}

func (c *scriptedChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	if c.puts == nil {
		c.puts = map[string][]byte{}
	}
	c.puts[remotePath] = content
	return nil
}

func (c *scriptedChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	if c.hashFn != nil {
		return c.hashFn(remotePath), nil
	}
	if c.hash != nil {
		return c.hash[remotePath], nil
	}
	return "", nil
}

func processProbePlan(compKey string) (*model.OrderTargetPlan, *model.OrderStep) {
	comp := model.Component{
		Key: compKey, ID: 1,
		HealthProbe: model.HealthProbe{Type: "process", Note: "进程存活"},
		Ports: []model.PortEntry{
			{Port: 514, Protocol: "udp"},
			{Port: 514, Protocol: "tcp"},
			{Port: 6514, Protocol: "udp"},
		},
	}
	plan := &model.OrderTargetPlan{
		ExecMode:   model.ExecModeExec,
		Components: map[string]model.Component{compKey: comp},
	}
	step := &model.OrderStep{Seq: 4, ComponentKey: compKey, Stage: model.StageHealthCheck, Action: "health_probe"}
	return plan, step
}

// TestStepHealthCheckProcessTypeActive type=process 组件判活走 is-active（不是 HTTP curl），
// is-active=active → 步骤通过（回执带 basis/is_active 真值）。
func TestStepHealthCheckProcessTypeActive(t *testing.T) {
	e := &Engine{}
	ch := &scriptedChannel{responses: map[string]sshx.RunResult{
		"/usr/bin/systemctl is-active": {ExitCode: 0, Stdout: "active\n"},
	}}
	plan, step := processProbePlan("syslog-ng")
	detail, designSkip, err := e.execStep(context.Background(), ch, nil, plan, nil, step)
	if err != nil {
		t.Fatalf("execStep=err %v", err)
	}
	if designSkip {
		t.Fatalf("designSkip=true（进程判活是真实探活，不许设计性跳过）")
	}
	var detailMap map[string]string
	if err := json.Unmarshal(detail, &detailMap); err != nil {
		t.Fatalf("detail 解析: %v", err)
	}
	if detailMap["is_active"] != "active" {
		t.Fatalf("is_active=%q want active（回执=%s）", detailMap["is_active"], string(detail))
	}
	if !strings.Contains(detailMap["basis"], "type=process") {
		t.Fatalf("basis 未显形注册口径: %q", detailMap["basis"])
	}
	// 命令面断言：只跑了 is-active，未落任何 curl HTTP 探测
	for _, cmd := range ch.commands {
		if strings.Contains(cmd, "curl") {
			t.Fatalf("type=process 组件落了 HTTP 探测命令: %s", cmd)
		}
	}
	if len(ch.commands) != 1 || !strings.Contains(ch.commands[0], "systemctl is-active mibui-syslog-ng.service") {
		t.Fatalf("执行命令面不符: %v", ch.commands)
	}
}

// TestStepHealthCheckProcessTypeNotActive is-active 非 active（exit 3）→ 步骤判败（如实显形）。
func TestStepHealthCheckProcessTypeNotActive(t *testing.T) {
	e := &Engine{}
	ch := &scriptedChannel{responses: map[string]sshx.RunResult{
		"/usr/bin/systemctl is-active": {ExitCode: 3, Stdout: "failed\n"},
	}}
	plan, step := processProbePlan("syslog-ng")
	_, _, err := e.execStep(context.Background(), ch, nil, plan, nil, step)
	if err == nil {
		t.Fatalf("is-active=failed 未判败")
	}
	if !strings.Contains(err.Error(), "is-active=failed") {
		t.Fatalf("判败未带状态真值: %v", err)
	}
}

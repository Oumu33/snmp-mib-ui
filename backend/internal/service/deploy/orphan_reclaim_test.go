// orphan_reclaim_test.go —— ZV392 缺口3（含缺口2 挂载验证面）单测。
package deploy

import (
	"context"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// ch 桩：Run 按命令前缀回脚本化结果（docker ps 列本单标签容器；docker rm -f 收回收结果）。
type reclaimChannel struct {
	fakeChannel
	psOut    string
	rmOK     bool
	commands []string
}

func (c *reclaimChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	c.commands = append(c.commands, cmd)
	if strings.HasPrefix(cmd, "/usr/bin/docker ps -a") {
		return &sshx.RunResult{ExitCode: 0, Stdout: c.psOut}, nil
	}
	if strings.HasPrefix(cmd, "/usr/bin/docker rm -f") {
		if c.rmOK {
			return &sshx.RunResult{ExitCode: 0}, nil
		}
		return &sshx.RunResult{ExitCode: 1, Stderr: "simulated failure"}, nil
	}
	return &sshx.RunResult{ExitCode: 0}, nil
}

// reclaimFixture 回滚计划夹具（回收项指向原单 220）。
func reclaimFixture() (*model.OrderTargetPlan, *model.HostRun, *model.OrderStep) {
	plan := &model.OrderTargetPlan{
		ResolvedKeys:     []string{"telegraf-gnmi"},
		RollbackOfOrder:  220,
		RollbackReclaims: []model.RollbackReclaimPin{{HostID: 1, ComponentKey: "telegraf-gnmi", ReclaimOrderID: 220}},
	}
	hr := &model.HostRun{HostID: 1}
	s := &model.OrderStep{ComponentKey: "telegraf-gnmi", Stage: model.StageOrphanReclaim}
	return plan, hr, s
}

// TestComposeTelegrafGnmiMountAndLabels 缺口2 挂载验证＋缺口3 标签面：携配置 compose 出
// 配置挂载/旗标/注册表口/订单标签四要素；无携配置不出挂载。
func TestComposeTelegrafGnmiMountAndLabels(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"telegraf-gnmi": {Key: "telegraf-gnmi", ImageRef: "telegraf",
				Ports: []model.PortEntry{{Port: 9274, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{Version: "v1.40.2", ImageDigestOCI: testOCIDigest}
	out, err := generateComposeFile(plan, "telegraf-gnmi", pin,
		"/opt/mibui-testbed/etc/telegraf-gnmi/config", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("compose 生成失败: %v", err)
	}
	for _, want := range []string{
		`- "/opt/mibui-testbed/etc/telegraf-gnmi/config:/etc/telegraf/telegraf.conf:ro"`,
		`- "--config=/etc/telegraf/telegraf.conf"`,
		`- "9274:9274"`,
		"labels:",
		`mibui.order_id: "42"`,
		`mibui.component: "telegraf-gnmi"`,
		`mibui.plan_hash: "abcdef123456"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("telegraf-gnmi compose 缺要素 %q\n%s", want, out)
		}
	}
	out2, err := generateComposeFile(plan, "telegraf-gnmi", pin,
		"", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("无配置 compose 生成失败: %v", err)
	}
	if strings.Contains(out2, "/etc/telegraf/telegraf.conf:ro") {
		t.Fatalf("无携配置不得挂配置卷\n%s", out2)
	}
}

// TestReclaimOrphansRemovesLabeled 标签容器在场所收（含停止态）。
func TestReclaimOrphansRemovesLabeled(t *testing.T) {
	e := &Engine{}
	plan, hr, s := reclaimFixture()
	ch := &reclaimChannel{psOut: "abc123 mibui-telegraf-gnmi running\ndef456 mibui-telegraf-gnmi exited\n", rmOK: true}
	detail, err := e.stepReclaimOrphans(context.Background(), ch, plan, hr, s)
	if err != nil {
		t.Fatalf("回收应成功: %v", err)
	}
	if !strings.Contains(string(detail), `"removed":2`) || !strings.Contains(string(detail), "abc123") {
		t.Fatalf("应回收 2 个并列容器 id: %s", detail)
	}
}

// TestReclaimOrphansZeroContainers 容器不在场=零动作如实注记（不冒充清理完成）。
func TestReclaimOrphansZeroContainers(t *testing.T) {
	e := &Engine{}
	plan, hr, s := reclaimFixture()
	ch := &reclaimChannel{psOut: "", rmOK: true}
	detail, err := e.stepReclaimOrphans(context.Background(), ch, plan, hr, s)
	if err != nil {
		t.Fatalf("零容器应成功: %v", err)
	}
	if !strings.Contains(string(detail), `"removed":0`) || !strings.Contains(string(detail), "不在场") {
		t.Fatalf("零容器应如实注记: %s", detail)
	}
}

// TestReclaimOrphansRmFailureFails 回收失败=步骤判败（现场保留，不掩盖）。
func TestReclaimOrphansRmFailureFails(t *testing.T) {
	e := &Engine{}
	plan, hr, s := reclaimFixture()
	ch := &reclaimChannel{psOut: "abc123 mibui-telegraf-gnmi running\n", rmOK: false}
	_, err := e.stepReclaimOrphans(context.Background(), ch, plan, hr, s)
	if err == nil {
		t.Fatalf("回收失败应判败")
	}
	if !strings.Contains(err.Error(), "回收未竟") {
		t.Fatalf("失败原因应显形: %v", err)
	}
}

// TestReclaimOrphansNoTargetRefuses 无回收目标单号=拒绝盲扫。
func TestReclaimOrphansNoTargetRefuses(t *testing.T) {
	e := &Engine{}
	plan := &model.OrderTargetPlan{RollbackOfOrder: 0}
	hr := &model.HostRun{HostID: 1}
	s := &model.OrderStep{ComponentKey: "telegraf-gnmi", Stage: model.StageOrphanReclaim}
	if _, err := e.stepReclaimOrphans(context.Background(), &reclaimChannel{}, plan, hr, s); err == nil {
		t.Fatalf("无回收目标单号应拒绝盲扫")
	}
}

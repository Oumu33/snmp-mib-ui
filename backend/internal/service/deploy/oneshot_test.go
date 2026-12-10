package deploy

// oneshot_test.go —— 一次性任务型组件部署语义（2026-11-26 第 2 件恢复）：
// vmbackup/vmrestore/vmctl 在 systemd 通道恒败于 systemctl start 退出 5
// （无 unit 可启）、docker 通道裸起容器立即退出——均为把工具当常驻服务
// 建模的缺口。定版语义：两通道 start_stop 止于投递＋登记，不触碰通道命令；
// 判定口径与复探 reconcile.IsOneshot 同源。

import (
	"context"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// oneshotRecordingChannel 记录全部 Run 命令的 fake 通道（断言「一条命令都不许发」）。
type oneshotRecordingChannel struct {
	cmds []string
}

func (c *oneshotRecordingChannel) Probe(ctx context.Context) error { return nil }
func (c *oneshotRecordingChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	c.cmds = append(c.cmds, cmd)
	return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
}
func (c *oneshotRecordingChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	return nil
}
func (c *oneshotRecordingChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}
func (c *oneshotRecordingChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return "", nil
}
func (c *oneshotRecordingChannel) Close() error { return nil }

func oneshotPlan() *model.OrderTargetPlan {
	return &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"vmbackup": {
				Key:         "vmbackup",
				HealthProbe: model.HealthProbe{Type: "none"},
				Ports:       nil,
			},
			"vmrestore": {
				Key:         "vmrestore",
				HealthProbe: model.HealthProbe{Type: "none"},
				Ports:       nil,
			},
			"victoria-metrics": {
				Key:         "victoria-metrics",
				HealthProbe: model.HealthProbe{Type: "http_endpoint", Endpoint: "/health"},
				Ports:       []model.PortEntry{{Port: 8428, Protocol: "http"}},
			},
		},
	}
}

func TestOneshotComponentPredicate(t *testing.T) {
	plan := oneshotPlan()
	if !oneshotComponent(plan, "vmbackup") {
		t.Fatal("vmbackup 应命中一次性判定（显式名单 + probe=none + 无端口）")
	}
	if oneshotComponent(plan, "victoria-metrics") {
		t.Fatal("victoria-metrics 是常驻服务，不许命中一次性判定")
	}
	if oneshotComponent(plan, "no-such-key") {
		t.Fatal("计划外组件不许命中一次性判定")
	}
}

func TestStepServiceStartOneshotSkipsSystemctl(t *testing.T) {
	e := &Engine{}
	ch := &oneshotRecordingChannel{}
	plan := oneshotPlan()
	step := &model.OrderStep{ComponentKey: "vmbackup"}
	detail, err := e.stepServiceStart(context.Background(), ch, plan, 3, step)
	if err != nil {
		t.Fatalf("一次性组件 start_stop 应成功（投递语义），实得错误: %v", err)
	}
	if len(ch.cmds) != 0 {
		t.Fatalf("一次性组件不许发任何通道命令（尤其 systemctl），实发: %v", ch.cmds)
	}
	if !strings.Contains(string(detail), `"form":"oneshot"`) {
		t.Fatalf("回执应标 form=oneshot，实得: %s", detail)
	}
}

// TestSystemdUnitTopologyBare topology 无参脚本类组件：bareService 模板应出
// direct 形态 unit，ExecStart 只写制品本体（无参数、无配置旗标）。
func TestSystemdUnitTopologyBare(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{}}
	r, ok := e.systemdUnitContent(plan, 3, "topology")
	if !ok || r.Form != "direct" {
		t.Fatalf("topology 应出 direct unit: ok=%v form=%q", ok, r.Form)
	}
	want := "ExecStart=/opt/mibui-test/bin/topology/component-binary\n"
	if !strings.Contains(r.Content, want) {
		t.Fatalf("ExecStart 应为制品本体无参形态 %q，实得:\n%s", want, r.Content)
	}
}

func TestStepServiceStartDockerOneshotSkipsCompose(t *testing.T) {
	e := &Engine{cfg: EngineConfig{DeployRoot: "/opt/mibui-testbed"}}
	ch := &oneshotRecordingChannel{}
	plan := oneshotPlan()
	step := &model.OrderStep{ComponentKey: "vmrestore"}
	detail, err := e.stepServiceStartDocker(context.Background(), ch, plan, step)
	if err != nil {
		t.Fatalf("一次性组件 docker start_stop 应成功（投递语义），实得错误: %v", err)
	}
	if len(ch.cmds) != 0 {
		t.Fatalf("一次性组件不许发任何通道命令（尤其 compose up），实发: %v", ch.cmds)
	}
	if !strings.Contains(string(detail), `"form":"oneshot"`) {
		t.Fatalf("回执应标 form=oneshot，实得: %s", detail)
	}
}

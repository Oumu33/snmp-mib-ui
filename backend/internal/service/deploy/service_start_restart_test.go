package deploy

// service_start_restart_test.go —— 缺陷 12 回归锚点（2026-11-28 立、2026-11-29 对齐）：
// stepServiceStart 必须无条件先 stop 再 start（让本单新配置/旗标生效；stop 对
// 未运行 unit 是无害空转）；此前恒 start，已运行服务换版静默不生效（telegraf 322）。
// 不许改走 restart：判败/恢复语义挂在 start 的失败信号上，restart 会冒充成功
// （6f1b813 回归教训，见 engine.go stepServiceStart 注记）。

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

// startVerbChannel 记录命令并按预置状态应答 is-active。
type startVerbChannel struct {
	cmds   []string
	active bool
}

func (c *startVerbChannel) Probe(ctx context.Context) error { return nil }
func (c *startVerbChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	c.cmds = append(c.cmds, cmd)
	if strings.HasPrefix(cmd, "/usr/bin/systemctl is-active") {
		if c.active {
			return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
		}
		return &sshx.RunResult{ExitCode: 3, Stdout: "inactive\n"}, nil
	}
	if strings.HasPrefix(cmd, "/usr/bin/systemctl is-enabled") {
		return &sshx.RunResult{ExitCode: 0, Stdout: "enabled\n"}, nil
	}
	if strings.Contains(cmd, "systemctl stop ") {
		c.active = false
	}
	if strings.Contains(cmd, "systemctl start ") {
		c.active = true // 启动动作后转 active（供步内复核读数）
	}
	return &sshx.RunResult{ExitCode: 0}, nil
}
func (c *startVerbChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	return nil
}
func (c *startVerbChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}
func (c *startVerbChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return "", errors.New("no such file")
}
func (c *startVerbChannel) Close() error { return nil }

func (c *startVerbChannel) has(substr string) bool {
	for _, cmd := range c.cmds {
		if strings.Contains(cmd, substr) {
			return true
		}
	}
	return false
}

func TestStepServiceStartRecyclesWhenActive(t *testing.T) {
	e := &Engine{db: engineTestDB(t), cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	plan := oneshotPlan()
	step := &model.OrderStep{ComponentKey: "victoria-metrics"}

	for _, initiallyActive := range []bool{true, false} {
		ch := &startVerbChannel{active: initiallyActive}
		detail, err := e.stepServiceStart(context.Background(), ch, plan, 3, step)
		if err != nil {
			t.Fatalf("start_stop 应成功（初始 active=%v）: %v", initiallyActive, err)
		}
		stopIdx, startIdx := -1, -1
		for i, cmd := range ch.cmds {
			if strings.Contains(cmd, "/usr/bin/systemctl stop mibui-victoria-metrics.service") && stopIdx < 0 {
				stopIdx = i
			}
			if strings.Contains(cmd, "/usr/bin/systemctl start mibui-victoria-metrics.service") && startIdx < 0 {
				startIdx = i
			}
		}
		if stopIdx < 0 || startIdx < 0 || stopIdx > startIdx {
			t.Fatalf("必须先 stop 再 start（顺序不可反，初始 active=%v），实发命令: %v", initiallyActive, ch.cmds)
		}
		if ch.has("/usr/bin/systemctl restart") {
			t.Fatalf("不许 restart（会冒充新版起服成功、吃掉判败信号），实发命令: %v", ch.cmds)
		}
		if !strings.Contains(string(detail), `"start_action":"stop_start"`) {
			t.Fatalf("回执应标 start_action=stop_start，实得: %s", detail)
		}
	}
}

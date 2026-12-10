package deploy

import (
	"errors"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/sshx"
)

// 真机校验实测锚点：docker 缺席（exit 127）不再判败（引擎执行面 local_file+systemd
// 不依赖容器运行时）；docker 在但 daemon 故障仍判败（T7 口径维持）。
// 混合部署线扩展（2026-11-01）：requireRuntime=true（计划含 docker 通道组件）时缺席即判败。
func TestRuntimeReadyVerdict(t *testing.T) {
	cases := []struct {
		name    string
		r       *sshx.RunResult
		err     error
		require bool
		passed  bool
		detailK string // detail 关键词
	}{
		{
			name:    "docker 可用",
			r:       &sshx.RunResult{ExitCode: 0, Stdout: "29.1.3\n"},
			passed:  true,
			detailK: "容器运行时可用",
		},
		{
			name:    "docker 命令缺席（127）→ 缺席注记 pass（纯 systemd 计划，零回归口径）",
			r:       &sshx.RunResult{ExitCode: 127},
			err:     errors.New("sshx[non_zero_exit]: 远端退出码 127"),
			passed:  true,
			detailK: "容器运行时缺席",
		},
		{
			name:    "docker 在但 daemon 不可用（exit 1）→ 仍判败",
			r:       &sshx.RunResult{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon at unix:///var/run/docker.sock"},
			err:     errors.New("sshx[non_zero_exit]: 远端退出码 1"),
			passed:  false,
			detailK: "容器运行时不可用",
		},
		{
			name:    "docker 可用 + requireRuntime → pass",
			r:       &sshx.RunResult{ExitCode: 0, Stdout: "27.5.1\n"},
			require: true,
			passed:  true,
			detailK: "容器运行时可用",
		},
		{
			name:    "docker 缺席 + requireRuntime（docker 模式计划）→ 判败",
			r:       &sshx.RunResult{ExitCode: 127},
			err:     errors.New("sshx[non_zero_exit]: 远端退出码 127"),
			require: true,
			passed:  false,
			detailK: "docker 模式部署要求容器运行时",
		},
		{
			name:    "daemon 不可用 + requireRuntime → 判败（不许把 daemon 故障洗成缺席）",
			r:       &sshx.RunResult{ExitCode: 1, Stderr: "Cannot connect to the Docker daemon"},
			err:     errors.New("sshx[non_zero_exit]: 远端退出码 1"),
			require: true,
			passed:  false,
			detailK: "容器运行时不可用",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			passed, detail := runtimeReadyVerdict(tc.r, tc.err, tc.require)
			if passed != tc.passed {
				t.Fatalf("passed=%v want %v (detail=%s)", passed, tc.passed, detail)
			}
			if !strings.Contains(detail, tc.detailK) {
				t.Fatalf("detail=%q 未含关键词 %q", detail, tc.detailK)
			}
		})
	}
}

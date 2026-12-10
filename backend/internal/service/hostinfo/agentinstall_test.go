// agentinstall_test.go —— round3：Agent 安装 Docker 的安装族判定与订单步骤（结构化 argv、过 ValidateSteps）。
package hostinfo

import (
	"encoding/base64"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/agentorders"
)

func strp(s string) *string { return &s }

func TestAgentDockerFamily(t *testing.T) {
	cases := []struct {
		host *model.Host
		want string
	}{
		{&model.Host{OSName: strp("Ubuntu 24.04.1 LTS")}, "apt"},
		{&model.Host{OSName: strp("Debian GNU/Linux 12 (bookworm)")}, "apt"},
		{&model.Host{OSName: strp("Rocky Linux 9.4 (Blue Onyx)")}, "dnf"},
		{&model.Host{OS: "rocky"}, "dnf"},
		{&model.Host{OSName: strp("Arch Linux")}, ""},
		{&model.Host{}, ""},
	}
	for _, c := range cases {
		got, reason := AgentDockerFamily(c.host)
		if got != c.want {
			t.Errorf("%+v: 期望 %q 得 %q（%s）", c.host, c.want, got, reason)
		}
		if got == "" && reason == "" {
			t.Errorf("判不出安装族时必须给原因: %+v", c.host)
		}
	}
}

func TestAgentDockerInstallStepsValid(t *testing.T) {
	for _, fam := range []string{"apt", "dnf"} {
		steps, err := AgentDockerInstallSteps(fam)
		if err != nil {
			t.Fatalf("%s: %v", fam, err)
		}
		if err := agentorders.ValidateSteps(steps); err != nil {
			t.Fatalf("%s 步骤应通过执行面订单校验: %v", fam, err)
		}
		last3 := steps[len(steps)-3:]
		if strings.Join(last3[0].Argv, " ") != "docker --version" ||
			strings.Join(last3[1].Argv, " ") != "systemctl is-active docker" ||
			strings.Join(last3[2].Argv, " ") != "docker compose version" {
			t.Fatalf("%s 末三步应为回验三步: %+v", fam, last3)
		}
		for _, st := range steps {
			if st.Action == model.StepActionWriteFile {
				continue // daemon.json 换源步单独在下方验
			}
			if st.Action != model.StepActionRunValidate || st.ExpectExit == nil || *st.ExpectExit != 0 {
				t.Fatalf("%s 步骤 %s 应为 run_validate 且期望退出码 0", fam, st.StepID)
			}
			for _, a := range st.Argv {
				if strings.ContainsAny(a, "|;&>`$") {
					t.Fatalf("%s 步骤 %s 含 shell 元字符（禁自由 shell 文本）: %q", fam, st.StepID, a)
				}
			}
		}
		// 换源步：恰一步 write_file 写 /etc/docker/daemon.json，内容含双源，
		// 且必须排在 enable-docker 之前（daemon 首启即带加速源）。
		wfIdx, enIdx := -1, -1
		for i, st := range steps {
			if st.StepID == "write-daemon-mirrors" {
				wfIdx = i
				if st.Action != model.StepActionWriteFile || st.Path != "/etc/docker/daemon.json" {
					t.Fatalf("%s 换源步形态不对: %+v", fam, st)
				}
				raw, derr := base64.StdEncoding.DecodeString(st.ContentB64)
				if derr != nil {
					t.Fatalf("%s 换源步 content_b64 不可解: %v", fam, derr)
				}
				for _, m := range DockerRegistryMirrors {
					if !strings.Contains(string(raw), m) {
						t.Fatalf("%s daemon.json 缺镜像源 %s: %s", fam, m, raw)
					}
				}
			}
			if st.StepID == "enable-docker" {
				enIdx = i
			}
		}
		if wfIdx < 0 || enIdx < 0 || wfIdx > enIdx {
			t.Fatalf("%s 换源步须存在且在 enable-docker 之前: write=%d enable=%d", fam, wfIdx, enIdx)
		}
	}
	if _, err := AgentDockerInstallSteps("pacman"); err == nil {
		t.Fatal("未知安装族应报错")
	}
}

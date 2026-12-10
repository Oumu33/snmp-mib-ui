// agentinstall.go —— 经 Agent 安装 Docker（round3：POST /api/hosts/docker-install via=agent）。
//
// 与 SSH 通道（install.go）的分工：SSH 通道由平台逐条远程执行 shell 命令；Agent 通道只能下发
// 执行面订单（agent_orders），steps 只许结构化 argv（SPEC 11.7：禁自由 shell 文本）。因此：
//   - dnf 系（rocky/rhel/centos/almalinux/ol）：与 SSH 通道同一 Docker 官方源 docker-ce 套件；
//   - apt 系（ubuntu/debian）：官方源登记需要 shell 重定向与 VERSION_CODENAME 拼接，argv 无法表达，
//     故改装发行版仓库自带的 docker.io + docker-compose-v2（同为 Docker Engine + compose v2 插件）。
// 回验三步与 SSH 通道一致（docker --version / systemctl is-active docker / docker compose version），
// 作为订单的 run_validate 步骤由 Agent 本地执行，任一步退出码非 0 即订单失败。
package hostinfo

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// DockerRegistryMirrors 平台默认 Docker 镜像加速源（国内双源）：与 真机 试验台
// 现行 /etc/docker/daemon.json 同款（2026-11-25 实测拉取正常）。装 Docker 时
// 随装写入 daemon.json——装完直连官方 Hub 在国内基本拉不动（缺陷 D1 的一半
// 根因），换源必须在安装途中一次做完，不留给用户事后手工补。
var DockerRegistryMirrors = []string{"https://docker.m.daocloud.io", "https://docker.1ms.run"}

// DockerDaemonJSON 平台下发的 daemon.json 全量内容（安装时该文件尚不存在或为
// 发行版缺省，整写不合并；存量机换源走 scripts/docker-mirror-setup.sh 的合并版）。
func DockerDaemonJSON() string {
	b, _ := json.Marshal(map[string]any{"registry-mirrors": DockerRegistryMirrors})
	return string(b) + "\n"
}

// AgentDockerFamily 由主机已登记的系统信息判定安装族（apt|dnf）。
// 系统信息为空或不在支持清单时返回空串与原因（不猜——先执行一次检测或等 Agent 盘点）。
func AgentDockerFamily(h *model.Host) (string, string) {
	if h == nil {
		return "", "主机不可读"
	}
	osText := h.OS
	if h.OSName != nil && *h.OSName != "" {
		osText = *h.OSName
	}
	s := strings.ToLower(strings.TrimSpace(osText))
	if s == "" {
		return "", "主机系统信息未知（先执行一次检测或等待 Agent 盘点回写）"
	}
	for k := range aptDistros {
		if strings.Contains(s, k) {
			return "apt", ""
		}
	}
	for _, k := range []string{"rocky", "red hat", "rhel", "centos", "alma", "oracle linux"} {
		if strings.Contains(s, k) {
			return "dnf", ""
		}
	}
	return "", fmt.Sprintf("主机系统 %q 不在 Agent 安装支持清单（apt 系 ubuntu/debian、dnf 系 rocky/rhel/centos/almalinux/ol）", osText)
}

func runStep(id string, argv ...string) model.AgentOrderStep {
	zero := 0
	return model.AgentOrderStep{StepID: id, Action: model.StepActionRunValidate, Argv: argv, ExpectExit: &zero}
}

// AgentDockerInstallSteps 生成 Agent 执行面订单步骤（全部为结构化 argv，经 agentorders.ValidateSteps 校验）。
func AgentDockerInstallSteps(family string) ([]model.AgentOrderStep, error) {
	var steps []model.AgentOrderStep
	switch family {
	case "apt":
		steps = []model.AgentOrderStep{
			runStep("apt-update", "apt-get", "update"),
			runStep("apt-install-docker", "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "docker.io", "docker-compose-v2"),
		}
	case "dnf":
		repoURL := "https://download.docker.com/linux/centos/docker-ce.repo"
		steps = []model.AgentOrderStep{
			runStep("dnf-plugins", "dnf", "-y", "install", "dnf-plugins-core"),
			runStep("dnf-add-repo", "dnf", "config-manager", "--add-repo", repoURL),
			runStep("dnf-install-docker", "dnf", "-y", "install", "docker-ce", "docker-ce-cli", "containerd.io", "docker-buildx-plugin", "docker-compose-plugin"),
		}
	default:
		return nil, fmt.Errorf("不支持的安装族 %q（只支持 apt|dnf）", family)
	}
	// 换源在 docker 首次启动（enable --now）之前落盘，daemon 起即带加速源，
	// 无需装完再重启一次。write_file 经 agent 的 filetx 原子落盘 /etc/docker/daemon.json。
	steps = append(steps,
		model.AgentOrderStep{StepID: "write-daemon-mirrors", Action: model.StepActionWriteFile,
			Path: "/etc/docker/daemon.json", Mode: "0644",
			ContentB64: base64.StdEncoding.EncodeToString([]byte(DockerDaemonJSON()))},
		runStep("verify-daemon-mirrors", "grep", "-q", "docker.m.daocloud.io", "/etc/docker/daemon.json"),
	)
	steps = append(steps,
		runStep("enable-docker", "systemctl", "enable", "--now", "docker"),
		runStep("verify-docker-version", "docker", "--version"),
		runStep("verify-docker-active", "systemctl", "is-active", "docker"),
		runStep("verify-compose-version", "docker", "compose", "version"),
	)
	return steps, nil
}

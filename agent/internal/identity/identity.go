// Package identity —— Agent 侧主机身份事实采集（机器事实只采集不加工；上报给平台作注册与换绑围栏依据）。
package identity

import (
	"os"
	"runtime"
	"strings"
)

// Identity 主机身份事实（machine_id/boot_id 是平台侧防换绑与重启识别的判定依据）。
type Identity struct {
	Hostname     string `json:"hostname"`
	MachineID    string `json:"machine_id"`
	BootID       string `json:"boot_id"`
	OS           string `json:"os"`
	Arch         string `json:"arch"`
	AgentVersion string `json:"agent_version"`
}

// Collect 采集本机身份。machine_id 缺失（容器/非常规系统）如实留空——注册会被平台拒绝，
// 不许伪造（禁假数据冒充身份）。
func Collect(version string) Identity {
	return Identity{
		Hostname:     hostName(),
		MachineID:    firstLine("/etc/machine-id"),
		BootID:       firstLine("/proc/sys/kernel/random/boot_id"),
		OS:           osRelease(),
		Arch:         runtime.GOARCH,
		AgentVersion: version,
	}
}

func hostName() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

func firstLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
}

// osRelease 从 /etc/os-release 取 PRETTY_NAME（无则 NAME+VERSION_ID；全无留空如实）。
func osRelease() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	var name, verID, pretty string
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(v, `"'`)
		switch k {
		case "PRETTY_NAME":
			pretty = v
		case "NAME":
			name = v
		case "VERSION_ID":
			verID = v
		}
	}
	if pretty != "" {
		return pretty
	}
	if name != "" {
		if verID != "" {
			return name + " " + verID
		}
		return name
	}
	return ""
}

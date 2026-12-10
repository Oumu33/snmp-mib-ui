// hostfacts.go —— 主机事实盘点（task-hostdocker DK-3/HM-4 agent 通道）：
// docker 对象（DK-3 点名实现：执行 docker --version 与 docker compose version，缺席=absent）
// + 系统信息（os-release / /proc/sys/kernel/osrelease / proc 资源 / statfs）。
// 轻量口径不变：纯标准库、零第三方依赖；仅本盘点两条外部命令为任务书点名要求，
// 其余采集维持零外部命令不变。取不到一律 nil 禁 0（沿本包既有口径，不编造）。
package collect

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// HostDocker docker 盘点事实（state 词表与平台同源：installed|absent|unknown）。
type HostDocker struct {
	State          string  `json:"state"`
	Version        *string `json:"version,omitempty"`
	ComposeVersion *string `json:"compose_version,omitempty"`
}

// HostSys 系统信息盘点事实（HM-4 字段面）。
type HostSys struct {
	OSName    *string `json:"os_name,omitempty"`
	OSVersion *string `json:"os_version,omitempty"`
	Kernel    *string `json:"kernel,omitempty"`
	Arch      *string `json:"arch,omitempty"`
	CPUCores  *int    `json:"cpu_cores,omitempty"`
	MemMB     *int    `json:"mem_mb,omitempty"`
	DiskGB    *int    `json:"disk_gb,omitempty"`
}

// HostFacts 注册/快照载荷的 host_facts 对象（缺席字段=该项不可得，平台如实空）。
type HostFacts struct {
	Docker *HostDocker `json:"docker,omitempty"`
	Sys    *HostSys    `json:"sys,omitempty"`
}

// dockerProbeTimeout 单条 docker 命令预算（版本查询秒级；daemon 卡死场景保 agent 主循环）。
const dockerProbeTimeout = 5 * time.Second

// CollectHostFacts 一次完整盘点（注册时与每轮全量快照前调用；纯读，不改主机状态）。
func CollectHostFacts() HostFacts {
	return HostFacts{Docker: collectDocker(), Sys: collectSys()}
}

// collectDocker docker 三态盘点：LookPath 缺席=absent；--version 可解析=installed；
// 命令异常/输出不可解析=unknown（禁把异常当 absent）。compose 版本独立解析，缺席如实空。
func collectDocker() *HostDocker {
	if _, err := exec.LookPath("docker"); err != nil {
		return &HostDocker{State: "absent"}
	}
	d := &HostDocker{State: "unknown"}
	if out, ok := runCmd(dockerProbeTimeout, "docker", "--version"); ok {
		if v := parseDockerVersionOut(out); v != "" {
			d.State = "installed"
			d.Version = &v
		}
	}
	if out, ok := runCmd(dockerProbeTimeout, "docker", "compose", "version"); ok {
		if v := parseComposeVersionOut(out); v != "" {
			d.ComposeVersion = &v
		}
	}
	return d
}

// collectSys 系统信息盘点（os-release/内核/架构/CPU/内存/根分区容量）。
func collectSys() *HostSys {
	s := &HostSys{Arch: strPtr(runtime.GOARCH)}
	name, ver := osReleaseName()
	s.OSName, s.OSVersion = name, ver
	if v := firstLineFile("/proc/sys/kernel/osrelease"); v != "" {
		s.Kernel = &v
	}
	if n := cpuCores(); n > 0 {
		s.CPUCores = &n
	}
	if mb := memTotalMB(); mb > 0 {
		s.MemMB = &mb
	}
	if gb := rootDiskGB(); gb > 0 {
		s.DiskGB = &gb
	}
	return s
}

// runCmd 带超时的单命令执行（stdout 首选；失败 ok=false——调用方如实留空）。
func runCmd(timeout time.Duration, name string, args ...string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(out)), true
}

// parseDockerVersionOut "Docker version 27.3.1, build xxx" → "27.3.1"。
func parseDockerVersionOut(out string) string {
	fields := strings.Fields(strings.TrimSpace(out))
	for i, f := range fields {
		if f == "version" && i+1 < len(fields) {
			return strings.TrimSuffix(fields[i+1], ",")
		}
	}
	return ""
}

// parseComposeVersionOut "Docker Compose version v2.39.0 ..." → "v2.39.0"（保原词形）。
func parseComposeVersionOut(out string) string {
	fields := strings.Fields(strings.TrimSpace(out))
	for i, f := range fields {
		if f == "version" && i+1 < len(fields) {
			v := strings.TrimSuffix(fields[i+1], ",")
			if len(v) > 0 && (v[0] == 'v' || v[0] >= '0' && v[0] <= '9') {
				return v
			}
			return ""
		}
	}
	return ""
}

// osReleaseName /etc/os-release PRETTY_NAME + VERSION_ID（与 identity.osRelease 同源不同面：
// 这里要独立 version 字段，PRETTY_NAME 缺席回落 NAME）。
func osReleaseName() (*string, *string) {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return nil, nil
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
	osName := pretty
	if osName == "" {
		osName = name
	}
	var nameP, verP *string
	if osName != "" {
		nameP = &osName
	}
	if verID != "" {
		verP = &verID
	}
	return nameP, verP
}

func firstLineFile(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
}

// cpuCores /proc/cpuinfo processor 行数（sched 口径不可用时的物理清单；取不到回落 runtime）。
func cpuCores() int {
	b, err := os.ReadFile("/proc/cpuinfo")
	if err == nil {
		n := 0
		for _, line := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(line, "processor") {
				n++
			}
		}
		if n > 0 {
			return n
		}
	}
	return runtime.NumCPU()
}

// memTotalMB /proc/meminfo MemTotal kB → MB（向下取整；取不到 0=不可得）。
func memTotalMB() int {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "MemTotal:") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				if kb, err := strconv.Atoi(f[1]); err == nil && kb > 0 {
					return kb / 1024
				}
			}
			return 0
		}
	}
	return 0
}

// rootDiskGB 根分区容量 statfs Blocks×Bsize → GB（statfs 为标准系统调用，非外部命令）。
func rootDiskGB() int {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return 0
	}
	total := uint64(st.Blocks) * uint64(st.Bsize)
	if total == 0 {
		return 0
	}
	return int(total / (1000 * 1000 * 1000))
}

func strPtr(s string) *string { return &s }

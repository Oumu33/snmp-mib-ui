// Package hostinfo —— 主机事实检测与 Docker 可选安装（task-hostdocker 2026-11-01）：
// DK-3 双通道一实现（SSH 通道为本包唯一实现，hybrid 与本包共用；agent 通道=注册/快照载荷落库
// ApplyAgentFacts）；HM-4 系统信息采集；DK-5 可选安装 Docker（发行版适配分步命令+回验三步）。
// 纪律：检测/安装命令清单全部进审计与任务日志；凭据材料零出现；unknown 禁冒充 absent。
package hostinfo

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// sectionMark 检测脚本分区标记行（###KEY）。
const sectionMark = "###"

// DetectScript 主机事实检测脚本（POSIX sh；全只读命令，不改主机状态）：
// 系统信息段（HM-4：os-release/uname/nproc/free/df）+ docker/compose 段（DK-3），
// docker/compose 段输出 RC= 退出码行（127=命令缺席；其余非零=执行异常，如实呈现）。
const DetectScript = `echo '###OS'
(. /etc/os-release 2>/dev/null; echo "${PRETTY_NAME:-}")
echo '###OSVER'
(. /etc/os-release 2>/dev/null; echo "${VERSION_ID:-}")
echo '###KERNEL'
uname -r 2>/dev/null
echo '###ARCH'
uname -m 2>/dev/null
echo '###CPU'
nproc 2>/dev/null || grep -c '^processor' /proc/cpuinfo 2>/dev/null
echo '###MEM'
free -m 2>/dev/null | awk '/^Mem:/{print $2}'
echo '###DISK'
df -BG / 2>/dev/null | awk 'NR==2{gsub(/G/,"",$2);print $2}'
echo '###DOCKER'
docker --version 2>&1
echo "RC=$?"
echo '###COMPOSE'
docker compose version 2>&1
echo "RC=$?"
`

// DetectOutput 检测脚本解析产物（字段零值=该段不可得，如实空）。
type DetectOutput struct {
	OSName         string
	OSVersion      string
	Kernel         string
	Arch           string
	CPUCores       *int
	MemMB          *int
	DiskGB         *int
	DockerState    string // installed|absent|unknown（unknown=段不可得/解析失败，禁当 absent）
	DockerVersion  string
	ComposeVersion string
	DockerRC       *int // docker 段原始退出码（127=缺席；诊断用）
	DockerOut      string
	ParseNote      string // 解析注记（审计/日志）
}

var (
	dockerVersionRe  = regexp.MustCompile(`Docker version ([^,\s]+)`)
	composeVersionRe = regexp.MustCompile(`version (v?[0-9][^,\s]*)`)
)

// ParseDetectOutput 解析 DetectScript 的 stdout（分区标记切分；缺段=不可得如实空）。
func ParseDetectOutput(out string) DetectOutput {
	sections := splitSections(out)
	var o DetectOutput
	o.OSName = firstLine(sections["OS"])
	o.OSVersion = firstLine(sections["OSVER"])
	o.Kernel = firstLine(sections["KERNEL"])
	o.Arch = firstLine(sections["ARCH"])
	o.CPUCores = parsePosInt(sections["CPU"])
	o.MemMB = parsePosInt(sections["MEM"])
	o.DiskGB = parsePosInt(sections["DISK"])

	docker := sections["DOCKER"]
	rc, rcLine := parseRC(docker)
	o.DockerRC = rc
	body := strings.TrimSpace(strings.ReplaceAll(strings.TrimSpace(docker), rcLine, ""))
	o.DockerOut = body
	switch {
	case rc == nil:
		o.DockerState = "unknown"
		o.ParseNote = joinNote(o.ParseNote, "docker 段无退出码行（通道截断？）")
	case *rc == 0:
		if m := dockerVersionRe.FindStringSubmatch(body); m != nil {
			o.DockerState = "installed"
			o.DockerVersion = m[1]
		} else {
			o.DockerState = "unknown"
			o.ParseNote = joinNote(o.ParseNote, "docker --version 输出不可解析: "+truncate(body, 120))
		}
	case *rc == 127:
		o.DockerState = "absent"
	default:
		o.DockerState = "unknown"
		o.ParseNote = joinNote(o.ParseNote, fmt.Sprintf("docker --version 非零退出 rc=%d: %s", *rc, truncate(body, 120)))
	}

	if comp := sections["COMPOSE"]; comp != "" {
		crc, crcLine := parseRC(comp)
		cbody := strings.TrimSpace(strings.ReplaceAll(strings.TrimSpace(comp), crcLine, ""))
		if crc != nil && *crc == 0 {
			if m := composeVersionRe.FindStringSubmatch(cbody); m != nil {
				o.ComposeVersion = m[1]
			}
		}
		// compose 缺席/异常不改变 docker_state（DK-1：docker_state 只看 docker 本体；compose 版本字段如实空）
	}
	return o
}

// splitSections 按 ###KEY 标记行切分脚本输出为段落文本（不含标记行本身）。
func splitSections(out string) map[string]string {
	sections := map[string]string{}
	cur := ""
	var buf strings.Builder
	flush := func() {
		if cur != "" {
			sections[cur] = buf.String()
		}
		buf.Reset()
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, sectionMark) && line != sectionMark {
			flush()
			cur = strings.TrimPrefix(line, sectionMark)
			continue
		}
		if cur != "" {
			buf.WriteString(line)
			buf.WriteString("\n")
		}
	}
	flush()
	return sections
}

// parseRC 段尾 RC=<n> 行 → 退出码（无该行=nil）与该行原文。
func parseRC(section string) (*int, string) {
	for _, line := range strings.Split(section, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "RC=") {
			if n, err := strconv.Atoi(strings.TrimPrefix(t, "RC=")); err == nil {
				return &n, t
			}
			return nil, t
		}
	}
	return nil, ""
}

// parsePosInt 段首正整数（nproc/free/df 产物）；不可得/非正=nil（取不到一律 nil 禁 0，沿 WP-05 口径）。
func parsePosInt(section string) *int {
	t := strings.TrimSpace(firstLine(section))
	if t == "" {
		return nil
	}
	n, err := strconv.Atoi(t)
	if err != nil || n <= 0 {
		return nil
	}
	return &n
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// ParseDockerVersionOutput 独立 `docker --version` 输出解析（安装回验用）。
func ParseDockerVersionOutput(out string) (string, bool) {
	if m := dockerVersionRe.FindStringSubmatch(strings.TrimSpace(out)); m != nil {
		return m[1], true
	}
	return "", false
}

// ParseComposeVersionOutput 独立 `docker compose version` 输出解析（安装回验用）。
func ParseComposeVersionOutput(out string) (string, bool) {
	if m := composeVersionRe.FindStringSubmatch(strings.TrimSpace(out)); m != nil {
		return m[1], true
	}
	return "", false
}

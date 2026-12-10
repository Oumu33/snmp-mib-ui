// probe.go —— 复探只读命令与回执解析（systemd / docker / Agent 快照之外的 SSH 两路）。
// 纪律：复探只发只读命令（systemctl is-active / systemctl show / docker inspect / cat /proc/uptime），
// 免 sudo；绝不 start/stop/restart——对账只改平台登记，不干预主机。
package reconcile

import (
	"bufio"
	"context"
	"strconv"
	"strings"
	"time"

	"mibui-fusion/backend/internal/sshx"
)

const (
	markShow   = "###SHOW"
	markUptime = "###UPTIME"

	cmdTimeout = 15 * time.Second
)

// systemdProps systemctl show 取的属性（时刻同时取 Monotonic 版：配合 /proc/uptime 推算真实时刻，
// 不依赖目标机时区缩写解析——取不到即留空，禁编造）。
var systemdProps = []string{
	"LoadState", "ActiveState", "SubState", "Result", "Type", "Restart", "ExecMainStatus", "NRestarts",
	"ActiveEnterTimestamp", "ActiveEnterTimestampMonotonic",
	"InactiveEnterTimestamp", "InactiveEnterTimestampMonotonic",
	"ExecMainExitTimestamp", "ExecMainExitTimestampMonotonic",
}

// systemdCommand 单实例 systemd 复探命令（一次往返：is-active + show + uptime）。
func systemdCommand(unit string) string {
	q := sshx.ShellQuote(unit)
	return "/usr/bin/systemctl is-active " + q + "; echo '" + markShow + "'; /usr/bin/systemctl show " + q +
		" -p " + strings.Join(systemdProps, ",") + "; echo '" + markUptime + "'; cat /proc/uptime"
}

// systemdFacts systemd 复探原始事实。
type systemdFacts struct {
	IsActive  string            `json:"is_active"`
	Props     map[string]string `json:"props"`
	UptimeSec float64           `json:"uptime_sec,omitempty"` // 0=取不到
}

func parseSystemd(out string) systemdFacts {
	f := systemdFacts{Props: map[string]string{}}
	section := "active"
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch line {
		case markShow:
			section = "show"
			continue
		case markUptime:
			section = "uptime"
			continue
		}
		if line == "" {
			continue
		}
		switch section {
		case "active":
			if f.IsActive == "" {
				f.IsActive = line
			}
		case "show":
			if i := strings.IndexByte(line, '='); i > 0 {
				f.Props[line[:i]] = line[i+1:]
			}
		case "uptime":
			if f.UptimeSec == 0 {
				if fs := strings.Fields(line); len(fs) > 0 {
					if v, err := strconv.ParseFloat(fs[0], 64); err == nil && v > 0 {
						f.UptimeSec = v
					}
				}
			}
		}
	}
	return f
}

func (f systemdFacts) get(k string) string { return strings.TrimSpace(f.Props[k]) }

// intProp 整数属性（空/[not set]/非数字=nil）。
func (f systemdFacts) intProp(k string) *int64 {
	v, err := strconv.ParseInt(f.get(k), 10, 64)
	if err != nil {
		return nil
	}
	return &v
}

// rawTS 时刻属性原文（空或 n/a=从未发生）。
func (f systemdFacts) rawTS(k string) string {
	v := f.get(k)
	if v == "" || v == "n/a" || v == "0" {
		return ""
	}
	return v
}

// monoAgeSec Monotonic 时刻距今秒数（uptime − mono/1e6；任一取不到=false）。
func (f systemdFacts) monoAgeSec(k string) (float64, bool) {
	v, err := strconv.ParseUint(f.get(k), 10, 64)
	if err != nil || v == 0 || f.UptimeSec <= 0 {
		return 0, false
	}
	sec := float64(v) / 1e6
	if sec > f.UptimeSec {
		return 0, false
	}
	return f.UptimeSec - sec, true
}

// sinceMs Monotonic 时刻换算 unix ms（取不到=nil）。
func (f systemdFacts) sinceMs(nowMs int64, k string) *int64 {
	age, ok := f.monoAgeSec(k)
	if !ok {
		return nil
	}
	v := nowMs - int64(age*1000)
	return &v
}

// dockerFormat docker inspect 取字段（State.Status/ExitCode/RestartCount/FinishedAt/StartedAt/Restarting/重启策略）。
const dockerFormat = "{{.State.Status}}|{{.State.ExitCode}}|{{.RestartCount}}|{{.State.FinishedAt}}|{{.State.StartedAt}}|{{.State.Restarting}}|{{.HostConfig.RestartPolicy.Name}}"

func dockerCommand(container string) string {
	return "/usr/bin/docker inspect -f " + sshx.ShellQuote(dockerFormat) + " " + sshx.ShellQuote(container)
}

// dockerFacts docker 复探原始事实。
type dockerFacts struct {
	Status        string `json:"status"`
	ExitCode      *int64 `json:"exit_code"`
	RestartCount  *int64 `json:"restart_count"`
	FinishedAt    string `json:"finished_at"`
	StartedAt     string `json:"started_at"`
	Restarting    bool   `json:"restarting"`
	RestartPolicy string `json:"restart_policy"`
}

func parseDocker(out string) (dockerFacts, bool) {
	line := strings.TrimSpace(out)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	parts := strings.Split(line, "|")
	if len(parts) < 7 || parts[0] == "" {
		return dockerFacts{}, false
	}
	f := dockerFacts{Status: parts[0], FinishedAt: parts[3], StartedAt: parts[4],
		Restarting: parts[5] == "true", RestartPolicy: parts[6]}
	if v, err := strconv.ParseInt(parts[1], 10, 64); err == nil {
		f.ExitCode = &v
	}
	if v, err := strconv.ParseInt(parts[2], 10, 64); err == nil {
		f.RestartCount = &v
	}
	return f, true
}

// dockerTimeMs RFC3339 时刻 → ms（零值 0001-01-01=从未发生 → nil）。
func dockerTimeMs(s string) *int64 {
	t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(s))
	if err != nil || t.Year() <= 1 {
		return nil
	}
	v := t.UnixMilli()
	return &v
}

// dockerAbsent inspect 回执是否为「对象不存在」。
func dockerAbsent(r *sshx.RunResult) bool {
	all := r.Stdout + "\n" + r.Stderr
	return strings.Contains(all, "No such object") || strings.Contains(all, "No such container")
}

// runRead 只读命令执行：远端非零退出（sshx 返回结果体 + ErrKindExit）照常交回结果体由调用方判读；
// 结果体缺席的通道层失败返回 err。
func runRead(ctx context.Context, ch sshx.Channel, cmd string) (*sshx.RunResult, error) {
	r, err := ch.Run(ctx, cmd, sshx.RunOpts{Timeout: cmdTimeout})
	if err != nil {
		if r != nil && sshx.KindOf(err) == sshx.ErrKindExit {
			return r, nil
		}
		return nil, err
	}
	if r == nil {
		return &sshx.RunResult{}, nil
	}
	return r, nil
}

// firstLine 首行（错误细节收敛）。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// durStr 人读时长（秒级取整）。
func durStr(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return d.Round(time.Second).String()
}

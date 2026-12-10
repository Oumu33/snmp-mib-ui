// collect_util.go —— 采集包配套：文件哈希、主机级自统计（agent 自身资源账与 uptime）。
package collect

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"strings"
)

// fileSHA256 文件 sha256 hex（漂移比对口径）。
func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// SelfStats agent 自身资源账（/proc/self；取不到的位 nil——禁 0 冒充）。
type SelfStats struct {
	CPUPct   *float64
	MemBytes *int64
}

// ReadSelfStats 自身 CPU%（相对上次调用）与 RSS。首次调用 CPU 无基线 → nil。
func ReadSelfStats(nowMs int64, clockTicks float64) SelfStats {
	pid := int64(os.Getpid())
	c := &Collector{procRoot: "/proc", clockTicks: clockTicks, pageSize: int64(os.Getpagesize())}
	var out SelfStats
	if st, ok := c.readProcStat(pid); ok {
		ticks := st.utime + st.stime
		if selfPrevTicks != 0 && nowMs > selfPrevAt {
			pct := float64(ticks-selfPrevTicks) / clockTicks * 1000 / float64(nowMs-selfPrevAt) * 100
			out.CPUPct = &pct
		}
		selfPrevTicks = ticks
		selfPrevAt = nowMs
	}
	if mem := c.readProcMem([]int64{pid}); mem != nil {
		out.MemBytes = mem
	}
	return out
}

var (
	selfPrevTicks uint64
	selfPrevAt    int64
)

// UptimeSec /proc/uptime 整秒（读不到 0，调用方如实转 nil）。
func UptimeSec() int64 {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return int64(v)
}

// ClockTicks USER_HZ（proc stat 步长；内核惯例 100）。
const ClockTicks = 100.0

// Package collect —— Agent 侧主机事实采集（一期口径：systemd unit 实例发现 + 进程/端口/资源/
// 受管配置哈希四路原始事实；health 结论禁自合成，一律不产出）。
// 数据源只读 /proc 与 cgroup 文件（纯标准库零外部命令）；取不到的位一律 nil——禁 0 冒充。
package collect

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ConfigFile 受管配置哈希行（与平台报文一致）。
type ConfigFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// Instance 单实例原始事实快照（DESIGN §13.3 reports 行字段；禁自合成健康结论）。
type Instance struct {
	InstanceKey     string       `json:"instance_key"`
	ComponentKey    string       `json:"component_key,omitempty"`
	ProcessState    string       `json:"process_state"`
	PortState       string       `json:"port_state"`
	VersionObserved *string      `json:"version_observed"`
	PID             *int64       `json:"pid"`
	StartedAt       *int64       `json:"started_at"`
	RestartCount    *int64       `json:"restart_count"`
	CPUPct          *float64     `json:"cpu_pct"`
	MemBytes        *int64       `json:"mem_bytes"`
	ConfigFiles     []ConfigFile `json:"config_files"`
	ListenPorts     []int32      `json:"-"`
}

// Collector 采集器。procRoot/cgroupRoot/netRoot 可注入（单测夹具）。
type Collector struct {
	UnitPrefixes []string
	WatchConfigs []string

	procRoot   string
	cgroupRoot string
	netRoot    string
	clockTicks float64 // USER_HZ（proc stat 步长；内核惯例 100）
	pageSize   int64
	prevTicks  map[string]uint64 // unit → 上轮 utime+stime 累计
	prevAtMs   map[string]int64  // unit → 上轮采样时刻
	prevPID    map[string]int64  // unit → 上轮代表 pid（restart 检测）
	restarts   map[string]int64  // unit → 累计重启观测数
	bootTimeMs int64             // /proc/stat btime（进程启动时刻换算锚）
	lastHashes map[string]string // watch path → 上轮 sha256（漂移检测）
}

// New 构造（roots 缺省 /proc、/sys/fs/cgroup）。
func New(unitPrefixes, watchConfigs []string) *Collector {
	return NewWithRoots(unitPrefixes, watchConfigs, "/proc", "/sys/fs/cgroup")
}

// NewWithRoots 测试注入构造。
func NewWithRoots(unitPrefixes, watchConfigs []string, procRoot, cgroupRoot string) *Collector {
	c := &Collector{
		UnitPrefixes: unitPrefixes,
		WatchConfigs: watchConfigs,
		procRoot:     procRoot,
		cgroupRoot:   cgroupRoot,
		netRoot:      procRoot,
		clockTicks:   100, // USER_HZ 内核惯例值（proc(5)）
		pageSize:     int64(os.Getpagesize()),
		prevTicks:    map[string]uint64{},
		prevAtMs:     map[string]int64{},
		prevPID:      map[string]int64{},
		restarts:     map[string]int64{},
		lastHashes:   map[string]string{},
	}
	c.bootTimeMs = c.readBootTimeMs()
	return c
}

// StateDir 载荷 供 main 做状态持久化（restart 计数与 pid 基线跨进程存续）。
func (c *Collector) PrevPIDSnapshot() map[string]int64 {
	out := make(map[string]int64, len(c.prevPID))
	for k, v := range c.prevPID {
		out[k] = v
	}
	return out
}

// RestoreState 装载持久化基线（重启计数跨 agent 进程存续）。
func (c *Collector) RestoreState(prevPID, restarts map[string]int64) {
	for k, v := range prevPID {
		c.prevPID[k] = v
	}
	for k, v := range restarts {
		c.restarts[k] = v
	}
}

// RestartCounts 导出累计重启观测（状态落盘用）。
func (c *Collector) RestartCounts() map[string]int64 {
	out := make(map[string]int64, len(c.restarts))
	for k, v := range c.restarts {
		out[k] = v
	}
	return out
}

// DiscoverUnits 列出受管前缀的 systemd unit（cgroup v2 system.slice 优先，v1 回退）。
func (c *Collector) DiscoverUnits() ([]string, error) {
	for _, slice := range []string{"system.slice"} {
		dir := filepath.Join(c.cgroupRoot, slice)
		ents, err := os.ReadDir(dir)
		if err != nil {
			if os.IsNotExist(err) {
				// v1 布局回退：/sys/fs/cgroup/systemd/system.slice
				dir = filepath.Join(c.cgroupRoot, "systemd", slice)
				ents, err = os.ReadDir(dir)
				if err != nil {
					continue
				}
				c.cgroupRoot = filepath.Dir(filepath.Dir(dir)) // 固定到可用布局根
			} else {
				return nil, err
			}
		}
		var out []string
		for _, e := range ents {
			name := e.Name()
			if !e.IsDir() || !strings.HasSuffix(name, ".service") {
				continue
			}
			if !matchPrefix(name, c.UnitPrefixes) {
				continue
			}
			out = append(out, name)
		}
		if out != nil || err == nil {
			sort.Strings(out)
			return out, nil
		}
	}
	return nil, nil
}

func matchPrefix(name string, prefixes []string) bool {
	if len(prefixes) == 0 {
		return true
	}
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// unitDir unit 的 cgroup 目录。
func (c *Collector) unitDir(unit string) string {
	return filepath.Join(c.cgroupRoot, "system.slice", unit)
}

// unitProcs unit 内全部进程号（cgroup.procs）。
func (c *Collector) unitProcs(unit string) []int64 {
	b, err := os.ReadFile(filepath.Join(c.unitDir(unit), "cgroup.procs"))
	if err != nil {
		return nil
	}
	var out []int64
	for _, line := range strings.Fields(string(b)) {
		if pid, err := strconv.ParseInt(line, 10, 64); err == nil && pid > 0 {
			out = append(out, pid)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Snapshot 一轮全量采集（进程/端口/资源/受管配置哈希；CPU 首轮无基线 → nil）。
func (c *Collector) Snapshot(nowMs int64) []Instance {
	units, err := c.DiscoverUnits()
	if err != nil {
		return nil
	}
	out := make([]Instance, 0, len(units))
	for _, unit := range units {
		procs := c.unitProcs(unit)
		inst := Instance{InstanceKey: unit, ComponentKey: deriveComponentKey(unit)}
		switch {
		case len(procs) > 0:
			inst.ProcessState = ProcRunning
			pid := procs[0] // 代表 pid（最小）；main 侧以 pid 更替判 restart
			inst.PID = &pid
			if st, ok := c.readProcStat(pid); ok {
				inst.StartedAt = st.startedAtMs
				ticks := st.utime + st.stime
				if prev, ok := c.prevTicks[unit]; ok {
					if at, ok2 := c.prevAtMs[unit]; ok2 && nowMs > at {
						total := ticks
						if ticks >= prev {
							total = ticks - prev
						}
						pct := float64(total) / c.clockTicks * 1000 / float64(nowMs-at) * 100
						inst.CPUPct = &pct
					}
				}
				c.prevTicks[unit] = ticks
				c.prevAtMs[unit] = nowMs
			}
			if mem := c.readProcMem(procs); mem != nil {
				inst.MemBytes = mem
			}
			// pid 更替 = restart（同 unit 两次观测代表 pid 不同）
			if prev, ok := c.prevPID[unit]; ok && prev != pid {
				c.restarts[unit]++
			}
			c.prevPID[unit] = pid
			ports, state := c.portState(procs)
			inst.PortState = state
			inst.ListenPorts = ports
		case dirExists(c.unitDir(unit)):
			inst.ProcessState = ProcExited
			inst.PortState = PortUnknown
			delete(c.prevTicks, unit)
			delete(c.prevAtMs, unit)
			delete(c.prevPID, unit)
		default:
			inst.ProcessState = ProcAbsent
			inst.PortState = PortUnknown
			delete(c.prevTicks, unit)
			delete(c.prevAtMs, unit)
			delete(c.prevPID, unit)
		}
		if rc, ok := c.restarts[unit]; ok && rc > 0 {
			v := rc
			inst.RestartCount = &v
		}
		out = append(out, inst)
	}
	// 消失 unit（cgroup 目录被 systemd 清理）的运行基线清账——restart 累计保留跨装续计
	seen := make(map[string]bool, len(units))
	for _, u := range units {
		seen[u] = true
	}
	for unit := range c.prevPID {
		if !seen[unit] {
			delete(c.prevPID, unit)
			delete(c.prevTicks, unit)
			delete(c.prevAtMs, unit)
		}
	}
	return out
}

// HashWatchConfigs 受管配置哈希比对（drift 事实来源）：返回本轮哈希表与相对上轮的变化集。
func (c *Collector) HashWatchConfigs() (map[string]string, map[string]string) {
	cur := map[string]string{}
	changed := map[string]string{}
	for _, p := range c.WatchConfigs {
		sum, err := fileSHA256(p)
		if err != nil {
			continue // 不可读/不存在：本轮跳过（不作漂移判定——禁把读不到当漂移）
		}
		cur[p] = sum
		if prev, ok := c.lastHashes[p]; ok && prev != sum {
			changed[p] = sum
		}
		c.lastHashes[p] = sum
	}
	return cur, changed
}

// deriveComponentKey 由 unit 名派生组件键最佳猜测（mibui-<key>.service → <key>；仅供平台参考，
// 平台按 unit_name/container_name 权威映射）。
func deriveComponentKey(unit string) string {
	s := strings.TrimSuffix(unit, ".service")
	s = strings.TrimPrefix(s, "mibui-")
	return s
}

func dirExists(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

// procStat /proc/<pid>/stat 解析结果（comm 可含空格与括号——以最后一个 ')' 切分）。
type procStat struct {
	utime, stime, starttime uint64
	startedAtMs             *int64
}

func (c *Collector) readProcStat(pid int64) (procStat, bool) {
	b, err := os.ReadFile(filepath.Join(c.procRoot, strconv.FormatInt(pid, 10), "stat"))
	if err != nil {
		return procStat{}, false
	}
	s := string(b)
	i := strings.LastIndex(s, ")")
	if i < 0 || i+2 > len(s) {
		return procStat{}, false
	}
	f := strings.Fields(s[i+2:]) // f[0]=state(第3字段)
	if len(f) < 20 {
		return procStat{}, false
	}
	utime, _ := strconv.ParseUint(f[11], 10, 64) // 第14字段
	stime, _ := strconv.ParseUint(f[12], 10, 64) // 第15字段
	start, _ := strconv.ParseUint(f[19], 10, 64) // 第22字段 starttime
	var startedAt *int64
	if c.bootTimeMs > 0 {
		ms := c.bootTimeMs + int64(float64(start)/c.clockTicks*1000)
		startedAt = &ms
	}
	return procStat{utime: utime, stime: stime, starttime: start, startedAtMs: startedAt}, true
}

// readProcMem 进程组 RSS 合计（statm 常驻页数 × 页大小；任一进程读不到即整体 nil——禁部分 0 冒充）。
func (c *Collector) readProcMem(pids []int64) *int64 {
	var total int64
	for _, pid := range pids {
		b, err := os.ReadFile(filepath.Join(c.procRoot, strconv.FormatInt(pid, 10), "statm"))
		if err != nil {
			return nil
		}
		f := strings.Fields(string(b))
		if len(f) < 2 {
			return nil
		}
		rssPages, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil {
			return nil
		}
		total += rssPages * c.pageSize
	}
	return &total
}

// readBootTimeMs /proc/stat btime（unix 秒 → ms；0=读不到，started_at 相应 nil）。
func (c *Collector) readBootTimeMs() int64 {
	b, err := os.ReadFile(filepath.Join(c.procRoot, "stat"))
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "btime ") {
			sec, err := strconv.ParseInt(strings.TrimSpace(line[6:]), 10, 64)
			if err == nil {
				return sec * 1000
			}
		}
	}
	return 0
}

// portState 进程组 TCP 监听态：fd→socket inode 与 /proc/net/tcp{,6} LISTEN（st=0A）求交。
// running 且有监听=listening；running 无监听=not_listening；fd 不可读（权限）=unknown。
func (c *Collector) portState(pids []int64) ([]int32, string) {
	listen := c.listenInodes()
	if len(listen) == 0 {
		return nil, PortUnknown
	}
	ports := map[int32]bool{}
	readable := false
	for _, pid := range pids {
		fdDir := filepath.Join(c.procRoot, strconv.FormatInt(pid, 10), "fd")
		ents, err := os.ReadDir(fdDir)
		if err != nil {
			continue // 无权限/进程已退
		}
		readable = true
		for _, e := range ents {
			link, err := os.Readlink(filepath.Join(fdDir, e.Name()))
			if err != nil || !strings.HasPrefix(link, "socket:[") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")
			if p, ok := listen[inode]; ok {
				ports[p] = true
			}
		}
	}
	if !readable {
		return nil, PortUnknown
	}
	out := make([]int32, 0, len(ports))
	for p := range ports {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	if len(out) > 0 {
		return out, PortListening
	}
	return out, PortNotListening
}

// listenInodes /proc/net/tcp 与 tcp6 中 LISTEN（st=0A）套接字 inode → 本地端口。
func (c *Collector) listenInodes() map[string]int32 {
	out := map[string]int32{}
	for _, f := range []string{"net/tcp", "net/tcp6"} {
		b, err := os.ReadFile(filepath.Join(c.netRoot, f))
		if err != nil {
			continue
		}
		lines := strings.Split(string(b), "\n")
		for i, line := range lines {
			if i == 0 { // 表头
				continue
			}
			fields := strings.Fields(line)
			if len(fields) < 10 || fields[3] != "0A" {
				continue
			}
			local := fields[1] // hex AAAAAAAA:PPPP
			_, portHex, ok := strings.Cut(local, ":")
			if !ok {
				continue
			}
			port, err := strconv.ParseInt(portHex, 16, 32)
			if err != nil {
				continue
			}
			out[fields[9]] = int32(port)
		}
	}
	return out
}

// 状态枚举（与平台侧 model 落字一致）。
const (
	ProcRunning      = "running"
	ProcExited       = "exited"
	ProcAbsent       = "absent"
	ProcUnknown      = "unknown"
	PortListening    = "listening"
	PortNotListening = "not_listening"
	PortUnknown      = "unknown"
)

// CurrentHashes 最近一轮受管配置哈希（纯读，不推进漂移基线——漂移判定唯一入口是 HashWatchConfigs）。
func (c *Collector) CurrentHashes() map[string]string {
	out := make(map[string]string, len(c.lastHashes))
	for k, v := range c.lastHashes {
		out[k] = v
	}
	return out
}

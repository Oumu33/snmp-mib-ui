// collect_test.go —— 采集器单测：夹具 /proc+cgroup 树钉死发现/状态/端口/资源四路原始事实口径。
package collect

import (
	"os"
	"path/filepath"
	"testing"
)

// fixtureTree 造 cgroup v2 + /proc 夹具：
//
//	mibui-a.service  运行（pid 100：cpu 10ticks、rss 2页、listen :8080）
//	mibui-b.service  存在但无进程（exited）
func fixtureTree(t *testing.T) (procRoot, cgRoot string) {
	t.Helper()
	root := t.TempDir()
	proc := filepath.Join(root, "proc")
	cg := filepath.Join(root, "cgroup")
	for _, d := range []string{
		filepath.Join(cg, "system.slice", "mibui-a.service"),
		filepath.Join(cg, "system.slice", "mibui-b.service"),
		filepath.Join(proc, "100"),
		filepath.Join(proc, "100", "fd"),
		filepath.Join(proc, "102"),
		filepath.Join(proc, "999"), // 非 unit 进程（fd 不可达路径）
		filepath.Join(proc, "net"),
	} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, body string) {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(cg, "system.slice", "mibui-a.service", "cgroup.procs"), "100\n102\n")
	write(filepath.Join(cg, "system.slice", "mibui-b.service", "cgroup.procs"), "")
	// /proc/100/stat：pid (comm) S ... utime=5 stime=5 starttime=2000（btime=1000 → started 20s）
	// 字段序列：pid (comm) state ppid ... 第14/15/22 位。comm 带空格验证按最后 ')' 切分。
	stat := "100 (mib ui agent) S 1 1 1 0 -1 4194560 100 0 0 0 5 5 0 0 20 0 1 0 2000 100000 100 18446744073709551615"
	write(filepath.Join(proc, "100", "stat"), stat)
	// statm：total resident=2 页（pid 102 再 1 页 → 合计 3 页）
	write(filepath.Join(proc, "100", "statm"), "100 2 1 1 0 0 0")
	write(filepath.Join(proc, "102", "statm"), "50 1 1 1 0 0 0")
	// 监听 socket：fd 3 → socket:[777]；/proc/net/tcp 有 inode 777 LISTEN 0A 端口 0x1F90=8080
	if err := os.Symlink("socket:[777]", filepath.Join(proc, "100", "fd", "3")); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(proc, "net", "tcp"),
		"  sl local_address rem_address st tx_queue rx_queue tr tm->when retrnsmt uid timeout inode\n"+
			"   0: 00000000:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 777 1\n")
	write(filepath.Join(proc, "stat"), "btime 1000\nintr 0\ncpu  1 2 3 4\n")
	return proc, cg
}

func TestSnapshotFacts(t *testing.T) {
	proc, cg := fixtureTree(t)
	c := NewWithRoots([]string{"mibui-"}, nil, proc, cg)
	insts := c.Snapshot(60_000)
	if len(insts) != 2 {
		t.Fatalf("应发现 2 个 unit, got %d: %+v", len(insts), insts)
	}
	a := insts[0]
	if a.InstanceKey != "mibui-a.service" || a.ComponentKey != "a" {
		t.Fatalf("键派生口径: %+v", a)
	}
	if a.ProcessState != ProcRunning {
		t.Fatalf("a 应 running, got %s", a.ProcessState)
	}
	if a.PID == nil || *a.PID != 100 {
		t.Fatalf("代表 pid 应 100（最小）, got %v", a.PID)
	}
	if a.StartedAt == nil || *a.StartedAt != 1_020_000 {
		t.Fatalf("started_at=btime+start/HZ*1000=1020000, got %v", a.StartedAt)
	}
	if a.MemBytes == nil || *a.MemBytes != 3*int64(os.Getpagesize()) {
		t.Fatalf("mem 应 3 页合计, got %v", a.MemBytes)
	}
	if a.PortState != PortListening || len(a.ListenPorts) != 1 || a.ListenPorts[0] != 8080 {
		t.Fatalf("端口口径: state=%s ports=%v", a.PortState, a.ListenPorts)
	}
	// 首轮 CPU 无基线 → nil（禁 0 冒充）
	if a.CPUPct != nil {
		t.Fatalf("首轮 cpu 应 nil, got %v", *a.CPUPct)
	}
	b := insts[1]
	if b.ProcessState != ProcExited || b.PortState != PortUnknown {
		t.Fatalf("b 应 exited/unknown: %+v", b)
	}
	// 第二轮：cpu 基线成立（0 增量 → 0.0 是真实测量值，允许）
	c2 := NewWithRoots([]string{"mibui-"}, nil, proc, cg)
	c2.Snapshot(60_000)
	insts2 := c2.Snapshot(61_000) // 1s 后，无新 ticks → 0%
	if insts2[0].CPUPct == nil {
		t.Fatalf("第二轮 cpu 应有值（0 增量也是测量值）")
	}
}

func TestStopDetectionByDisappearance(t *testing.T) {
	proc, cg := fixtureTree(t)
	c := NewWithRoots([]string{"mibui-"}, nil, proc, cg)
	c.Snapshot(60_000)
	// mibui-a.service 的 cgroup 目录被清理（unit 停止且 systemd 清账）
	if err := os.RemoveAll(filepath.Join(cg, "system.slice", "mibui-a.service")); err != nil {
		t.Fatal(err)
	}
	insts := c.Snapshot(61_000)
	if len(insts) != 1 {
		t.Fatalf("清账后只应剩 b, got %d", len(insts))
	}
	if got := c.PrevPIDSnapshot(); len(got) != 0 {
		t.Fatalf("消失 unit 的 pid 基线应清账, got %v", got)
	}
}

func TestPrefixFilter(t *testing.T) {
	proc, cg := fixtureTree(t)
	// 非受管前缀 unit 不入列
	if err := os.MkdirAll(filepath.Join(cg, "system.slice", "other-x.service"), 0o755); err != nil {
		t.Fatal(err)
	}
	c := NewWithRoots([]string{"mibui-"}, nil, proc, cg)
	if insts := c.Snapshot(0); len(insts) != 2 {
		t.Fatalf("前缀过滤后应 2 个, got %d", len(insts))
	}
}

func TestHashWatchConfigsDrift(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "snmp.yml")
	if err := os.WriteFile(p, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := New([]string{"mibui-"}, []string{p})
	_, changed := c.HashWatchConfigs()
	if len(changed) != 0 {
		t.Fatalf("首轮无漂移, got %v", changed)
	}
	if err := os.WriteFile(p, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, changed = c.HashWatchConfigs()
	if len(changed) != 1 || changed[p] == "" {
		t.Fatalf("改动应入漂移集, got %v", changed)
	}
	// 纯读口不推进基线
	if got := c.CurrentHashes(); len(got) != 1 || got[p] == "" {
		t.Fatalf("CurrentHashes 应含哈希, got %v", got)
	}
}

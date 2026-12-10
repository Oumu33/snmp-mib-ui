// reconcile_test.go —— 件13 复探对账单测（零真实网络：SSH 一律脚本化 sshx.Channel fake，
// 沿 api/hosts_docker_test.go staticChannel 夹具形态；库为临时 SQLite + 全量迁移）。
// 覆盖点：
//   ① syslog-ng 退出 6 小时被改标 down 并带原因（含「平台原登记 running」、退出时刻与时长）；
//   ② 一次性工具（vmbackup 等）永不判 running、只发只读命令（不 start/restart/stop、不 sudo）；
//      被当常驻服务重启循环判 oneshot_failed；无记录=未运行；平台运行记录退出码决定成功/失败；
//   ③ unit 不存在判「无实体」（redfish-exporter；docker 容器不存在同口径）；
//   ④ 通道不可用（连接失败 / 未绑凭据 / 指纹未登记）判 unknown，不保留原登记 running；
//   ⑤ 重启循环识别（auto-restart；无基线时累计+最近启动窗口；两轮差值）；
//   ⑥ 状态未变不重复发事件/审计（每次翻转一条）；
//   ⑦ Agent 在线且快照新鲜时优先用快照，不开 SSH；
//   ⑧ 一次性判定 = 显式名单 ∪（type=none 且无端口）；CAS：并发改过状态不抢写；周期配置解析。
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// ---- 脚本化通道 ----

type subCase struct {
	sub    string
	out    string
	exit   int
	stderr string
}

type scriptChannel struct {
	mu    sync.Mutex
	cases []subCase
	cmds  []string
	sudo  bool
}

func (c *scriptChannel) Probe(context.Context) error { return nil }
func (c *scriptChannel) Close() error                { return nil }
func (c *scriptChannel) PutFile(context.Context, string, []byte, uint32) error {
	return errors.New("复探不许投递文件")
}
func (c *scriptChannel) FetchFile(context.Context, string, int64) ([]byte, error) { return nil, nil }
func (c *scriptChannel) RemoteHash(context.Context, string) (string, error)       { return "", nil }
func (c *scriptChannel) Run(_ context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cmds = append(c.cmds, cmd)
	if opts.Sudo {
		c.sudo = true
	}
	for _, sc := range c.cases {
		if strings.Contains(cmd, sc.sub) {
			r := &sshx.RunResult{ExitCode: sc.exit, Stdout: sc.out, Stderr: sc.stderr}
			if sc.exit != 0 { // 与真实 sshx 同形：远端非零退出 = 结果体 + ErrKindExit
				return r, &sshx.Error{Kind: sshx.ErrKindExit, Detail: fmt.Sprintf("exit %d", sc.exit)}
			}
			return r, nil
		}
	}
	return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
}

func (c *scriptChannel) set(cases ...subCase) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cases = cases
}

// showOut 构造 systemd 复探回执（is-active + show 键值 + uptime）。
func showOut(isActive string, props map[string]string, uptimeSec float64) string {
	keys := make([]string, 0, len(props))
	for k := range props {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(isActive + "\n" + markShow + "\n")
	for _, k := range keys {
		b.WriteString(k + "=" + props[k] + "\n")
	}
	b.WriteString(markUptime + "\n")
	b.WriteString(fmt.Sprintf("%.2f 123456.00\n", uptimeSec))
	return b.String()
}

// mono 距今 ageSec 秒的 Monotonic 值（µs；uptime 取 100000s）。
const testUptime = 100000.0

func mono(ageSec float64) string { return fmt.Sprintf("%d", int64((testUptime-ageSec)*1e6)) }

// ---- 夹具 ----

type fixture struct {
	db    *repo.DB
	svc   *Service
	ch    *scriptChannel
	opens int
	cerr  error
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "reconcile.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	f := &fixture{db: db, ch: &scriptChannel{}}
	f.svc = &Service{DB: db, ChanOpen: func(context.Context, int64) (sshx.Channel, func(), error) {
		f.opens++
		if f.cerr != nil {
			return nil, nil, f.cerr
		}
		return f.ch, func() {}, nil
	}}
	ts := time.Now().UnixMilli()
	mustExec(t, db, `INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,agent_expected,created_at,updated_at)
	    VALUES(1,'rhel-01','192.0.2.10',22,'root','reachable',0,?,?)`, ts, ts)
	comps := []struct {
		id    int64
		key   string
		probe string
		ports string
	}{
		{1, "syslog-ng", `{"type":"process"}`, `[{"port":514,"protocol":"udp"}]`},
		{2, "vmbackup", `{"type":"none"}`, `[]`},
		{3, "redfish-exporter", `{"type":"metrics_up"}`, `[{"port":9610,"protocol":"http"}]`},
		{4, "vmagent", `{"type":"metrics_up","endpoint":"/metrics"}`, `[{"port":8429,"protocol":"http"}]`},
		{5, "blackbox-exporter", `{"type":"http_endpoint"}`, `[{"port":9115,"protocol":"http"}]`},
		{6, "vmrestore", `{"type":"none"}`, `[]`},
	}
	for _, c := range comps {
		mustExec(t, db, `INSERT INTO components(id,key,name,category,health_probe,ports,created_at) VALUES(?,?,?,?,?,?,?)`,
			c.id, c.key, c.key, "test", c.probe, c.ports, ts)
	}
	return f
}

func mustExec(t *testing.T, db *repo.DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("夹具 SQL 失败: %v\n%s", err, q)
	}
}

// addInstance 落实例行（unit/container 按部署回写口径）。
func (f *fixture) addInstance(t *testing.T, id, compID int64, key, status, container string) {
	t.Helper()
	ts := time.Now().UnixMilli()
	unit := "mibui-" + key + ".service"
	if container != "" {
		unit = container
	}
	mustExec(t, f.db, `INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,unit_name,
	    container_name,status,created_at,updated_at) VALUES(?,?,1,?,'na',0,?,?,?,?,?)`,
		id, compID, "mibui-"+key, unit, container, status, ts, ts)
}

func (f *fixture) run(t *testing.T) *RunReport {
	t.Helper()
	rep, err := f.svc.Run(context.Background(), RunOptions{Trigger: TriggerManual, Actor: repo.AuditActor{Name: "tester"}})
	if err != nil {
		t.Fatalf("复探失败: %v", err)
	}
	return rep
}

func (f *fixture) status(t *testing.T, id int64) string {
	t.Helper()
	inst, err := f.db.GetInstanceByID(id)
	if err != nil || inst == nil {
		t.Fatalf("读实例 %d: %v", id, err)
	}
	return inst.Status
}

func (f *fixture) state(t *testing.T, id int64) *repo.ReconcileState {
	t.Helper()
	st, err := f.db.GetReconcileState(id)
	if err != nil || st == nil {
		t.Fatalf("读对账行 %d: %v %+v", id, err, st)
	}
	return st
}

func (f *fixture) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := f.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("计数: %v", err)
	}
	return n
}

func (f *fixture) flipEvents(t *testing.T, id int64) int {
	return f.count(t, `SELECT COUNT(*) FROM platform_events WHERE kind=? AND ref_id=?`, repo.ReconcileEventKind, id)
}

func (f *fixture) flipAudits(t *testing.T, id int64) int {
	return f.count(t, `SELECT COUNT(*) FROM audit_log WHERE action=? AND target_id=?`, repo.ReconcileAuditActionFlip, fmt.Sprintf("%d", id))
}

// ---- ① syslog-ng 退出 6 小时 ----

func TestSyslogNgExitedFlippedWithReason(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 11, 1, "syslog-ng", model.InstanceRunning, "")
	f.ch.set(subCase{sub: "mibui-syslog-ng.service", out: showOut("inactive", map[string]string{
		"LoadState": "loaded", "ActiveState": "inactive", "SubState": "dead", "Result": "success", "Type": "simple",
		"Restart": "no", "ExecMainStatus": "0", "NRestarts": "0",
		"InactiveEnterTimestamp": "Wed 2026-11-25 04:00:00 CST", "InactiveEnterTimestampMonotonic": mono(6 * 3600),
		"ActiveEnterTimestamp": "Tue 2026-11-24 09:00:00 CST", "ActiveEnterTimestampMonotonic": mono(25 * 3600),
	}, testUptime)})
	rep := f.run(t)
	if rep.Flipped != 1 || rep.Mismatched != 1 {
		t.Fatalf("应改标 1 个: %+v", rep)
	}
	if got := f.status(t, 11); got != model.InstanceDown {
		t.Fatalf("syslog-ng 退出应改标 down，实得 %s", got)
	}
	st := f.state(t, 11)
	for _, want := range []string{"inactive (dead)", "Wed 2026-11-25 04:00:00 CST", "6h0m0s", "平台原登记 running"} {
		if !strings.Contains(st.Reason, want) {
			t.Fatalf("原因缺「%s」: %s", want, st.Reason)
		}
	}
	if st.Observed != ObsExited || st.Source != SrcSSHSystemd || !st.Mismatch || st.RegisteredStatus != model.InstanceRunning {
		t.Fatalf("对账行不对: %+v", st)
	}
	if st.SinceAt == nil || time.Since(time.UnixMilli(*st.SinceAt)) < 5*time.Hour {
		t.Fatalf("since_at 应推算到约 6 小时前: %v", st.SinceAt)
	}
	if f.flipEvents(t, 11) != 1 || f.flipAudits(t, 11) != 1 {
		t.Fatalf("翻转应各落 1 条事件与审计")
	}
	if sev := f.count(t, `SELECT COUNT(*) FROM platform_events WHERE ref_id=11 AND severity='error'`); sev != 1 {
		t.Fatalf("转 down 事件级别应为 error")
	}
}

// ---- ⑥ 状态未变不重复发事件 ----

func TestNoRepeatEventWhenStateUnchanged(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 11, 1, "syslog-ng", model.InstanceRunning, "")
	f.ch.set(subCase{sub: "mibui-syslog-ng.service", out: showOut("failed", map[string]string{
		"LoadState": "loaded", "ActiveState": "failed", "SubState": "failed", "Result": "exit-code", "ExecMainStatus": "1",
	}, testUptime)})
	f.run(t)
	f.run(t)
	f.run(t)
	if n := f.flipEvents(t, 11); n != 1 {
		t.Fatalf("连续三轮同一结论只许 1 条翻转事件，实得 %d", n)
	}
	if n := f.flipAudits(t, 11); n != 1 {
		t.Fatalf("连续三轮同一结论只许 1 条翻转审计，实得 %d", n)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM instance_reconcile_runs`); n != 3 {
		t.Fatalf("运行账应 3 行，实得 %d", n)
	}
	// 恢复（真机重新 active）→ 再翻转一次（down→running），共 2 条
	f.ch.set(subCase{sub: "mibui-syslog-ng.service", out: showOut("active", map[string]string{
		"LoadState": "loaded", "ActiveState": "active", "SubState": "running", "NRestarts": "0",
		"ActiveEnterTimestampMonotonic": mono(30),
	}, testUptime)})
	f.run(t)
	if got := f.status(t, 11); got != model.InstanceRunning {
		t.Fatalf("恢复后应 running，实得 %s", got)
	}
	if n := f.flipEvents(t, 11); n != 2 {
		t.Fatalf("恢复翻转应再落 1 条（共 2），实得 %d", n)
	}
	st := f.state(t, 11)
	if st.FlippedAt == nil {
		t.Fatalf("flipped_at 应保留最近翻转时刻")
	}
}

// ---- ② 一次性工具 ----

func noMutatingCommands(t *testing.T, ch *scriptChannel) {
	t.Helper()
	if ch.sudo {
		t.Fatalf("复探不许 sudo")
	}
	for _, c := range ch.cmds {
		for _, bad := range []string{"systemctl start", "systemctl restart", "systemctl stop", "systemctl enable",
			"systemctl kill", "docker start", "docker restart", "docker stop", "compose", "docker run"} {
			if strings.Contains(c, bad) {
				t.Fatalf("复探发出了非只读命令（%s）: %s", bad, c)
			}
		}
	}
}

func TestOneshotNeverRunningAndNoRestart(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 21, 2, "vmbackup", model.InstanceRunning, "")
	// 已实锤样本：被当常驻服务（Type=simple Restart=always）重启循环，此刻恰好 active (running)
	f.ch.set(subCase{sub: "mibui-vmbackup.service", out: showOut("active", map[string]string{
		"LoadState": "loaded", "ActiveState": "active", "SubState": "running", "Type": "simple", "Restart": "always",
		"NRestarts": "57", "ExecMainStatus": "1", "ExecMainExitTimestamp": "Wed 2026-11-25 10:00:01 CST",
		"ExecMainExitTimestampMonotonic": mono(20), "ActiveEnterTimestampMonotonic": mono(5),
	}, testUptime)})
	f.run(t)
	got := f.status(t, 21)
	if got == model.InstanceRunning {
		t.Fatalf("一次性工具永不许判 running")
	}
	if got != StatusOneshotFailed {
		t.Fatalf("被当常驻服务重启循环应判 oneshot_failed，实得 %s", got)
	}
	st := f.state(t, 21)
	if st.Kind != KindOneshot || st.Observed != ObsRestartLoop || !strings.Contains(st.Reason, "重启次数 57") ||
		!strings.Contains(st.Reason, "一次性工具被当常驻服务运行") {
		t.Fatalf("对账行不对: %+v", st)
	}
	noMutatingCommands(t, f.ch)

	// 第二轮：真机 auto-restart——仍不判 running、仍不发重启命令、状态未变不再发事件
	f.ch.set(subCase{sub: "mibui-vmbackup.service", out: showOut("activating", map[string]string{
		"LoadState": "loaded", "ActiveState": "activating", "SubState": "auto-restart", "Type": "simple",
		"Restart": "always", "NRestarts": "58", "ExecMainStatus": "1",
	}, testUptime)})
	f.run(t)
	if got := f.status(t, 21); got != StatusOneshotFailed {
		t.Fatalf("第二轮应维持 oneshot_failed，实得 %s", got)
	}
	if n := f.flipEvents(t, 21); n != 1 {
		t.Fatalf("状态未变不重复发事件，实得 %d", n)
	}
	noMutatingCommands(t, f.ch)
}

func TestOneshotNeverRunAndPlatformRecord(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 21, 2, "vmbackup", model.InstanceRunning, "")
	f.addInstance(t, 22, 6, "vmrestore", model.InstanceRunning, "")
	// 主机上无常驻 unit（一次性工具只投递二进制的正确形态）：not-found 不算无实体
	f.ch.set(subCase{sub: "systemctl", out: showOut("inactive", map[string]string{"LoadState": "not-found",
		"ActiveState": "inactive", "SubState": "dead"}, testUptime)})
	f.run(t)
	if got := f.status(t, 21); got != StatusOneshotNeverRun {
		t.Fatalf("无运行记录应判未运行，实得 %s", got)
	}
	if st := f.state(t, 21); st.Observed != ObsNeverRun || !strings.Contains(st.Reason, "未运行") {
		t.Fatalf("未运行对账行不对: %+v", st)
	}
	// 平台登记一次运行：vmbackup 退出码 0，vmrestore 退出码 2
	now := time.Now().UnixMilli()
	if _, err := f.db.RecordOneshotRun(repo.OneshotRun{InstanceID: 21, HostID: 1, ComponentKey: "vmbackup",
		FinishedAt: now - 60_000, ExitCode: 0, Source: "task"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.RecordOneshotRun(repo.OneshotRun{InstanceID: 22, HostID: 1, ComponentKey: "vmrestore",
		FinishedAt: now - 30_000, ExitCode: 2, Source: "task"}); err != nil {
		t.Fatal(err)
	}
	f.run(t)
	if got := f.status(t, 21); got != StatusOneshotSucceeded {
		t.Fatalf("退出码 0 应判最近运行成功，实得 %s", got)
	}
	st := f.state(t, 22)
	if st.FinalStatus != StatusOneshotFailed || st.ExitCode == nil || *st.ExitCode != 2 ||
		!strings.Contains(st.Reason, "退出码 2") {
		t.Fatalf("退出码 2 应判最近运行失败: %+v", st)
	}
	noMutatingCommands(t, f.ch)
}

func TestOneshotChannelUnavailableIsUnknownNotRunning(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 21, 2, "vmbackup", model.InstanceRunning, "")
	f.cerr = &sshx.Error{Kind: sshx.ErrKindConnect, Detail: "dial tcp 192.0.2.10:22: i/o timeout"}
	f.run(t)
	if got := f.status(t, 21); got != model.InstanceUnknown {
		t.Fatalf("通道不可用且无平台记录应 unknown，实得 %s", got)
	}
}

// ---- ③ 无实体 ----

func TestRedfishNoEntity(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 31, 3, "redfish-exporter", model.InstanceRunning, "")
	f.addInstance(t, 32, 5, "blackbox-exporter", model.InstanceRunning, "mibui-blackbox-exporter")
	f.ch.set(
		subCase{sub: "mibui-redfish-exporter.service", out: showOut("inactive", map[string]string{
			"LoadState": "not-found", "ActiveState": "inactive", "SubState": "dead"}, testUptime)},
		subCase{sub: "docker inspect", exit: 1, stderr: "Error: No such object: mibui-blackbox-exporter"},
	)
	f.run(t)
	for _, id := range []int64{31, 32} {
		if got := f.status(t, id); got != model.InstanceDown {
			t.Fatalf("实例 %d 无实体应判异常 down，实得 %s", id, got)
		}
		st := f.state(t, id)
		if st.Observed != ObsAbsent || !strings.Contains(st.Reason, "无实体") || !strings.Contains(st.Reason, "平台登记有、主机上没有") {
			t.Fatalf("实例 %d 无实体对账行不对: %+v", id, st)
		}
	}
}

// ---- ④ 通道不可用 ----

func TestChannelUnavailableUnknownNotGreen(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 41, 4, "vmagent", model.InstanceRunning, "")
	f.cerr = &sshx.Error{Kind: sshx.ErrKindConnect, Detail: "dial tcp 192.0.2.10:22: connect: no route to host"}
	rep := f.run(t)
	if got := f.status(t, 41); got != model.InstanceUnknown {
		t.Fatalf("通道不可用不许保留 running，实得 %s", got)
	}
	st := f.state(t, 41)
	if st.Source != SrcChannelUnavailable || !strings.Contains(st.Reason, "通道不可用") || !strings.Contains(st.Reason, "主机不可达") {
		t.Fatalf("原因应写明通道不可用/主机不可达: %+v", st)
	}
	if rep.Unknown != 1 {
		t.Fatalf("报告未知计数应 1: %+v", rep)
	}
	if n := f.count(t, `SELECT COUNT(*) FROM platform_events WHERE ref_id=41 AND severity='warn'`); n != 1 {
		t.Fatalf("running→unknown 应落 1 条 warn 事件，实得 %d", n)
	}
}

func TestDefaultDialPrecheckReasons(t *testing.T) {
	f := newFixture(t)
	f.svc.ChanOpen = nil // 走生产建连路径：前置缺项在连网前即报因（零网络）
	f.addInstance(t, 41, 4, "vmagent", model.InstanceRunning, "")
	f.run(t)
	st := f.state(t, 41)
	if st.FinalStatus != model.InstanceUnknown || !strings.Contains(st.Reason, "未绑定 SSH 凭据") {
		t.Fatalf("未绑凭据应 unknown 并写因: %+v", st)
	}
	// 绑了凭据但指纹未登记
	ts := time.Now().UnixMilli()
	mustExec(t, f.db, `INSERT INTO credentials(id,name,kind,secret_enc,created_at,updated_at) VALUES(9,'c','device_config_ssh','x',?,?)`, ts, ts)
	mustExec(t, f.db, `UPDATE hosts SET credential_id=9 WHERE id=1`)
	f.run(t)
	st = f.state(t, 41)
	if st.FinalStatus != model.InstanceUnknown || !strings.Contains(st.Reason, "指纹未登记") {
		t.Fatalf("指纹未登记应 unknown 并写因: %+v", st)
	}
}

// ---- ⑤ 重启循环 ----

func TestRestartLoopDetection(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 41, 4, "vmagent", model.InstanceRunning, "")
	f.addInstance(t, 11, 1, "syslog-ng", model.InstanceRunning, "")
	f.addInstance(t, 32, 5, "blackbox-exporter", model.InstanceRunning, "mibui-blackbox-exporter")
	f.ch.set(
		// 无基线：累计 12 次且 60s 前刚启动 → 疑似重启循环（active 时降级）
		subCase{sub: "mibui-vmagent.service", out: showOut("active", map[string]string{
			"LoadState": "loaded", "ActiveState": "active", "SubState": "running", "NRestarts": "12",
			"ActiveEnterTimestampMonotonic": mono(60)}, testUptime)},
		// auto-restart → 重启循环（异常）
		subCase{sub: "mibui-syslog-ng.service", out: showOut("activating", map[string]string{
			"LoadState": "loaded", "ActiveState": "activating", "SubState": "auto-restart", "NRestarts": "4",
			"ExecMainStatus": "2"}, testUptime)},
		// docker restarting
		subCase{sub: "docker inspect", out: "restarting|1|9|2026-11-25T02:00:00Z|2026-11-25T01:59:58Z|true|always\n"},
	)
	f.run(t)
	if st := f.state(t, 41); st.FinalStatus != model.InstanceDegraded || st.Observed != ObsRestartLoop ||
		!strings.Contains(st.Reason, "重启次数 12 次") || !strings.Contains(st.Reason, "疑似重启循环") {
		t.Fatalf("vmagent 应判疑似重启循环（降级）: %+v", st)
	}
	if st := f.state(t, 11); st.FinalStatus != model.InstanceDown || st.Observed != ObsRestartLoop {
		t.Fatalf("auto-restart 应判重启循环（异常）: %+v", st)
	}
	if st := f.state(t, 32); st.FinalStatus != model.InstanceDown || st.Observed != ObsRestartLoop ||
		!strings.Contains(st.Reason, "重启次数 9") {
		t.Fatalf("docker restarting 应判重启循环: %+v", st)
	}

	// 两轮差值：稳定服务（启动已久、累计 2 次）不判；下一轮升到 9 次 → +7 判循环
	f2 := newFixture(t)
	f2.addInstance(t, 41, 4, "vmagent", model.InstanceRunning, "")
	stable := func(n string) string {
		return showOut("active", map[string]string{"LoadState": "loaded", "ActiveState": "active",
			"SubState": "running", "NRestarts": n, "ActiveEnterTimestampMonotonic": mono(20 * 3600)}, testUptime)
	}
	f2.ch.set(subCase{sub: "mibui-vmagent.service", out: stable("2")})
	f2.run(t)
	if got := f2.status(t, 41); got != model.InstanceRunning {
		t.Fatalf("累计少量重启且启动已久不应判循环，实得 %s", got)
	}
	f2.ch.set(subCase{sub: "mibui-vmagent.service", out: stable("9")})
	f2.run(t)
	if st := f2.state(t, 41); st.FinalStatus != model.InstanceDegraded || !strings.Contains(st.Reason, "+7") {
		t.Fatalf("两轮差 +7 应判疑似重启循环: %+v", st)
	}
}

// ---- ⑦ Agent 快照优先 ----

func TestAgentSnapshotPreferredNoSSH(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 11, 1, "syslog-ng", model.InstanceRunning, "")
	ts := time.Now().UnixMilli()
	mustExec(t, f.db, `INSERT INTO agents(host_id,status,last_seen_at,created_at,updated_at) VALUES(1,'online',?,?,?)`, ts, ts, ts)
	mustExec(t, f.db, `INSERT INTO component_status_observations(host_id,instance_id,instance_key,source,process_state,ts_recv,seq,created_at)
	    VALUES(1,11,'mibui-syslog-ng.service','agent_local','exited',?,1,?)`, ts-30_000, ts-30_000)
	f.run(t)
	if f.opens != 0 {
		t.Fatalf("Agent 快照已足够时不许另开 SSH（开了 %d 次）", f.opens)
	}
	st := f.state(t, 11)
	if st.Source != SrcAgent || st.FinalStatus != model.InstanceDown || !strings.Contains(st.Reason, "Agent 快照") {
		t.Fatalf("应按 Agent 快照判退出: %+v", st)
	}
	// 快照过期 → 退 SSH
	mustExec(t, f.db, `UPDATE component_status_observations SET ts_recv=? WHERE instance_id=11`, ts-3_600_000)
	f.ch.set(subCase{sub: "mibui-syslog-ng.service", out: showOut("active", map[string]string{
		"LoadState": "loaded", "ActiveState": "active", "SubState": "running", "NRestarts": "0",
		"ActiveEnterTimestampMonotonic": mono(100)}, testUptime)})
	f.run(t)
	if f.opens != 1 || f.state(t, 11).Source != SrcSSHSystemd || f.status(t, 11) != model.InstanceRunning {
		t.Fatalf("快照过期应退 SSH 复探: opens=%d %+v", f.opens, f.state(t, 11))
	}
}

// ---- ⑧ 一次性判定 / CAS / 周期配置 / 演示实例 ----

func TestIsOneshotUnion(t *testing.T) {
	none := model.HealthProbe{Type: "none"}
	cases := []struct {
		key   string
		probe model.HealthProbe
		ports []model.PortEntry
		want  bool
	}{
		{"vmbackup", none, nil, true},
		{"vmctl", model.HealthProbe{}, nil, true}, // 注册表字段缺失也由显式名单兜底
		{"vmrestore", model.HealthProbe{Type: "http_endpoint"}, []model.PortEntry{{Port: 1}}, true},
		{"future-tool", none, nil, true},                                    // 注册表规则自动覆盖
		{"half-configured", none, []model.PortEntry{{Port: 9000}}, false},   // 有端口：不按一次性
		{"promtail", model.HealthProbe{Type: "http_endpoint"}, nil, false}, // 无端口但有探活：常驻
	}
	for _, c := range cases {
		if got := IsOneshot(c.key, c.probe, c.ports); got != c.want {
			t.Fatalf("IsOneshot(%s)=%v，应 %v", c.key, got, c.want)
		}
	}
}

func TestCASSkipWhenStatusChangedConcurrently(t *testing.T) {
	f := newFixture(t)
	f.addInstance(t, 11, 1, "syslog-ng", model.InstanceRunning, "")
	st := repo.ReconcileState{InstanceID: 11, HostID: 1, ComponentKey: "syslog-ng", Kind: KindService,
		Channel: ChannelSystemd, Source: SrcSSHSystemd, Observed: ObsExited, RegisteredStatus: model.InstanceDown,
		FinalStatus: model.InstanceUnknown, Mismatch: true, Reason: "x", CheckedAt: time.Now().UnixMilli()}
	oc, err := f.db.ApplyReconcileResult(st, "rhel-01", repo.AuditActor{Name: SystemActor})
	if err != nil || !oc.Skipped || oc.Flipped {
		t.Fatalf("登记态已变应跳过不抢写: %+v %v", oc, err)
	}
	if got := f.status(t, 11); got != model.InstanceRunning {
		t.Fatalf("CAS 落空不许改状态，实得 %s", got)
	}
}

func TestDemoInstancesSkipped(t *testing.T) {
	f := newFixture(t)
	ts := time.Now().UnixMilli()
	mustExec(t, f.db, `INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
	    VALUES(51,4,1,?,'na',0,'unknown',?,?)`, model.DemoLabelPrefix+"vmagent", ts, ts)
	rep := f.run(t)
	if rep.Total != 0 || f.opens != 0 || !strings.Contains(rep.Note, "演示实例 1 个") {
		t.Fatalf("演示实例不应参与真机复探: %+v opens=%d", rep, f.opens)
	}
}

func TestParseInterval(t *testing.T) {
	if d, on, _ := ParseInterval(""); d != DefaultInterval || !on {
		t.Fatalf("缺省应 5m 开启")
	}
	if _, on, _ := ParseInterval("off"); on {
		t.Fatalf("off 应关闭")
	}
	if d, _, _ := ParseInterval("5s"); d != 30*time.Second {
		t.Fatalf("过短应抬到 30s，实得 %s", d)
	}
	if d, _, _ := ParseInterval("2m"); d != 2*time.Minute {
		t.Fatalf("2m 解析错")
	}
}

type fakeRunner struct{ n int }

func (r *fakeRunner) Run(context.Context, RunOptions) (*RunReport, error) {
	r.n++
	return &RunReport{}, nil
}

func TestSchedulerRunOnce(t *testing.T) {
	r := &fakeRunner{}
	s := &Scheduler{Runner: r, Logf: func(string, ...any) {}}
	s.RunOnce(context.Background())
	if r.n != 1 {
		t.Fatalf("RunOnce 应触发一轮")
	}
}

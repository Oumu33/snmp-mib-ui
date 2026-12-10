// hostinfo_test.go —— 主机事实检测与安装单测（task-hostdocker；fake 通道零真实网络、临时库真迁移）：
//   - SSH 检测三态回写（installed/absent）+ 老字段兼容映射（DK-1）+ 系统信息落库（HM-4）；
//   - 检测失败 docker_state 保持原值不乱改 + 审计 failed（DK-3）；
//   - agent 通道落库（ApplyAgentFacts 枚举收口）；
//   - 安装全链（发行版识别→分步命令序→回验三步→installed 回写 source=manual-install）；
//   - 回验失败不回写；已装 skip；任务编排 partial 汇总+取消真停（DK-5）。
package hostinfo

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

func hostinfoTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "hostinfo.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func mkHost(t *testing.T, db *repo.DB, id int64, name string) {
	t.Helper()
	_, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: name, MgmtIP: "127.0.0.1", SSHPort: 22}, repo.AuditActor{Name: "test"})
	if err != nil {
		t.Fatalf("建档: %v", err)
	}
}

// scriptFake 按命令内容匹配回脚本化输出（记录执行序供断言）。
type scriptFake struct {
	mu    sync.Mutex
	cmds  []string
	cases []fakeCase
}

type fakeCase struct {
	match  func(cmd string) bool
	stdout string
	code   int
	err    error
}

func (f *scriptFake) record(cmd string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, cmd)
}

func (f *scriptFake) hit(cmd string) (fakeCase, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.cases {
		if c.match(cmd) {
			return c, true
		}
	}
	return fakeCase{}, false
}

func (f *scriptFake) Probe(ctx context.Context) error { return nil }
func (f *scriptFake) PutFile(_ context.Context, _ string, _ []byte, _ uint32) error {
	return nil
}
func (f *scriptFake) FetchFile(_ context.Context, _ string, _ int64) ([]byte, error) {
	return nil, nil
}
func (f *scriptFake) RemoteHash(_ context.Context, _ string) (string, error) { return "", nil }
func (f *scriptFake) Close() error                                           { return nil }

func (f *scriptFake) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	f.record(cmd)
	c, ok := f.hit(cmd)
	if !ok {
		return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
	}
	return &sshx.RunResult{ExitCode: c.code, Stdout: c.stdout, Stderr: ""}, c.err
}

func fakeSvc(db *repo.DB, ch sshx.Channel) *Service {
	return &Service{DB: db, ChanOpen: func(context.Context, int64) (sshx.Channel, func(), error) {
		return ch, func() {}, nil
	}}
}

func TestDetectViaSSHInstalledWritesAll(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-installed")
	ch := &scriptFake{cases: []fakeCase{
		{match: func(cmd string) bool { return strings.Contains(cmd, "###DOCKER") }, stdout: detectOutInstalled()},
	}}
	s := fakeSvc(db, ch)
	out, err := s.DetectViaSSH(context.Background(), 1, repo.AuditActor{Name: "test"})
	if err != nil {
		t.Fatalf("检测: %v", err)
	}
	if out.DockerState != model.DockerStateInstalled || out.DockerVersion != "27.3.1" {
		t.Fatalf("解析视图错: %+v", out)
	}
	h, _ := db.GetHost(1)
	if h.DockerState != model.DockerStateInstalled {
		t.Fatalf("docker_state 未回写: %s", h.DockerState)
	}
	// 老字段兼容映射：installed → 版本串
	if h.DockerVersion == nil || *h.DockerVersion != "27.3.1" {
		t.Fatalf("docker_version 兼容回写错: %v", h.DockerVersion)
	}
	if h.ComposeVersion == nil || *h.ComposeVersion != "v2.39.0" {
		t.Fatalf("compose_version 未落: %v", h.ComposeVersion)
	}
	if h.DockerDetectedAt == nil || h.DockerDetectSource != model.DetectSourceSSH {
		t.Fatalf("检测时间/来源未落: %v / %s", h.DockerDetectedAt, h.DockerDetectSource)
	}
	// 系统信息（HM-4）
	if h.OSName == nil || *h.OSName != "Ubuntu 24.04.1 LTS" || h.Kernel == nil || *h.Kernel != "6.8.0-49-generic" {
		t.Fatalf("系统信息未落: %+v", h)
	}
	if h.CPUCores == nil || *h.CPUCores != 8 || h.MemMB == nil || *h.MemMB != 15942 || h.DiskGB == nil || *h.DiskGB != 78 {
		t.Fatalf("资源信息未落: %+v", h)
	}
	if h.SysDetectSource != model.DetectSourceSSH || h.SysDetectedAt == nil {
		t.Fatalf("sys 来源/时间未落: %s %v", h.SysDetectSource, h.SysDetectedAt)
	}
	// 审计留痕
	audit, err := db.LatestHostDetectAudit(1)
	if err != nil || audit == nil || audit.Result != "success" {
		t.Fatalf("检测审计缺失或结果错: %v %+v", err, audit)
	}
}

func TestDetectViaSSHAbsentLegacyMapping(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-absent")
	ch := &scriptFake{cases: []fakeCase{
		{match: func(cmd string) bool { return strings.Contains(cmd, "###DOCKER") }, stdout: detectOutAbsent()},
	}}
	s := fakeSvc(db, ch)
	if _, err := s.DetectViaSSH(context.Background(), 1, repo.AuditActor{Name: "test"}); err != nil {
		t.Fatalf("检测: %v", err)
	}
	h, _ := db.GetHost(1)
	if h.DockerState != model.DockerStateAbsent {
		t.Fatalf("state 错: %s", h.DockerState)
	}
	// 老字段兼容映射：absent → 'absent'
	if h.DockerVersion == nil || *h.DockerVersion != "absent" {
		t.Fatalf("absent 映射错: %v", h.DockerVersion)
	}
}

func TestDetectViaSSHChannelFailureKeepsState(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-keep")
	// 预置 installed（既有事实），检测通道失败后必须保持原值
	if err := db.UpdateHostDockerDetection(1, repo.HostDockerDetection{
		State: model.DockerStateInstalled, Source: model.DetectSourceSSH, Version: strPtr("27.3.1"),
	}, repo.AuditActor{Name: "preset"}, true, ""); err != nil {
		t.Fatalf("预置: %v", err)
	}
	s := &Service{DB: db, ChanOpen: func(context.Context, int64) (sshx.Channel, func(), error) {
		return nil, nil, fmt.Errorf("connection refused")
	}}
	_, err := s.DetectViaSSH(context.Background(), 1, repo.AuditActor{Name: "test"})
	if err == nil {
		t.Fatal("通道失败必须上抛")
	}
	h, _ := db.GetHost(1)
	if h.DockerState != model.DockerStateInstalled || h.DockerVersion == nil || *h.DockerVersion != "27.3.1" {
		t.Fatalf("失败路径 state 被乱改: %s %v", h.DockerState, h.DockerVersion)
	}
	audit, _ := db.LatestHostDetectAudit(1)
	if audit == nil || audit.Result != "failed" {
		t.Fatalf("失败未审计: %+v", audit)
	}
}

func TestApplyAgentFacts(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-agent")
	s := &Service{DB: db}
	ver, cv := "27.4.0", "v2.38.0"
	cores := 16
	if err := s.ApplyAgentFacts(1, &AgentDockerFacts{State: model.DockerStateInstalled, Version: &ver, ComposeVersion: &cv},
		&AgentSysFacts{OSName: strPtr("Debian GNU/Linux 12"), Kernel: strPtr("6.1.0-0"), Arch: strPtr("aarch64"), CPUCores: &cores}); err != nil {
		t.Fatalf("agent 落库: %v", err)
	}
	h, _ := db.GetHost(1)
	if h.DockerState != model.DockerStateInstalled || h.DockerVersion == nil || *h.DockerVersion != "27.4.0" {
		t.Fatalf("agent docker 落库错: %+v", h)
	}
	if h.DockerDetectSource != model.DetectSourceAgent || h.SysDetectSource != model.DetectSourceAgent {
		t.Fatalf("source 必须是 agent: %s / %s", h.DockerDetectSource, h.SysDetectSource)
	}
	if h.Arch != "aarch64" || h.CPUCores == nil || *h.CPUCores != 16 {
		t.Fatalf("agent sys 落库错: %+v", h)
	}
	// 未知枚举收口 unknown（禁猜）
	if err := s.ApplyAgentFacts(1, &AgentDockerFacts{State: "weird"}, nil); err != nil {
		t.Fatalf("agent 落库2: %v", err)
	}
	h2, _ := db.GetHost(1)
	if h2.DockerState != model.DockerStateUnknown {
		t.Fatalf("未知枚举应收口 unknown: %s", h2.DockerState)
	}
}

func strPtr(s string) *string { return &s }

// ubuntuInstallFake 全程成功脚本（apt 系 + 回验三步真值）。
func ubuntuInstallFake() *scriptFake {
	return &scriptFake{cases: []fakeCase{
		{match: func(c string) bool { return strings.Contains(c, "ID=") }, stdout: "ID=ubuntu\nCODENAME=noble\n"},
		{match: func(c string) bool { return strings.Contains(c, "docker --version") }, stdout: "Docker version 27.3.1, build x\n"},
		{match: func(c string) bool { return strings.Contains(c, "is-active docker") }, stdout: "active\n"},
		{match: func(c string) bool { return strings.Contains(c, "compose version") }, stdout: "Docker Compose version v2.39.0\n"},
	}}
}

func TestInstallDockerUbuntuFullChain(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-install")
	ch := ubuntuInstallFake()
	s := fakeSvc(db, ch)
	var logs []string
	res, err := s.InstallDocker(context.Background(), 1, repo.AuditActor{Name: "op"}, func(l string) { logs = append(logs, l) })
	if err != nil {
		t.Fatalf("安装: %v", err)
	}
	if res.Status != "ok" {
		t.Fatalf("安装应成功: %+v", res)
	}
	// 命令序断言（DK-5：可审计分步命令，禁 curl|sh）
	joined := strings.Join(ch.cmds, "\n---\n")
	must := []string{
		"apt-get update",
		"apt-get install -y ca-certificates curl",
		"install -m 0755 -d /etc/apt/keyrings",
		"curl -fsSL https://download.docker.com/linux/ubuntu/gpg -o /etc/apt/keyrings/docker.asc",
		"chmod a+r /etc/apt/keyrings/docker.asc",
		"/etc/apt/sources.list.d/docker.list",
		"docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin",
		"systemctl enable --now docker",
	}
	for _, m := range must {
		if !strings.Contains(joined, m) {
			t.Fatalf("命令序缺步: %s\n实际:\n%s", m, joined)
		}
	}
	if strings.Contains(joined, "curl -fsSL .* | sh") || strings.Contains(joined, "| sh") {
		t.Fatal("禁 curl|sh 一把梭")
	}
	// 回写与审计
	h, _ := db.GetHost(1)
	if h.DockerState != model.DockerStateInstalled || h.DockerVersion == nil || *h.DockerVersion != "27.3.1" {
		t.Fatalf("installed 未回写: %+v", h)
	}
	if h.DockerDetectSource != model.DetectSourceManualInstall {
		t.Fatalf("source 必须 manual-install: %s", h.DockerDetectSource)
	}
	if h.ComposeVersion == nil || *h.ComposeVersion != "v2.39.0" {
		t.Fatalf("compose 未回写: %v", h.ComposeVersion)
	}
}

func TestInstallDockerVerifyFailKeepsState(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-verifyfail")
	ch := ubuntuInstallFake()
	// 回验③ compose 缺席 → 回验不全过
	ch.cases[3] = fakeCase{match: func(c string) bool { return strings.Contains(c, "compose version") }, stdout: "", code: 127}
	s := fakeSvc(db, ch)
	res, err := s.InstallDocker(context.Background(), 1, repo.AuditActor{Name: "op"}, nil)
	if err != nil {
		t.Fatalf("安装: %v", err)
	}
	if res.Status != "failed" {
		t.Fatalf("回验失败应 failed: %+v", res)
	}
	h, _ := db.GetHost(1)
	if h.DockerState != model.DockerStateUnknown {
		t.Fatalf("回验失败 docker_state 不许乱改: %s", h.DockerState)
	}
}

func TestInstallDockerAlreadyInstalledSkips(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-already")
	if err := db.UpdateHostDockerDetection(1, repo.HostDockerDetection{
		State: model.DockerStateInstalled, Source: model.DetectSourceSSH, Version: strPtr("27.3.1"),
	}, repo.AuditActor{Name: "preset"}, true, ""); err != nil {
		t.Fatalf("预置: %v", err)
	}
	ch := ubuntuInstallFake()
	s := fakeSvc(db, ch)
	res, _ := s.InstallDocker(context.Background(), 1, repo.AuditActor{Name: "op"}, nil)
	if res.Status != "skipped" {
		t.Fatalf("已装应 skip: %+v", res)
	}
	if len(ch.cmds) != 0 {
		t.Fatalf("skip 不许执行任何命令: %v", ch.cmds)
	}
}

func TestInstallDockerUnsupportedDistro(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-arch")
	ch := &scriptFake{cases: []fakeCase{
		{match: func(c string) bool { return strings.Contains(c, "ID=") }, stdout: "ID=arch\nCODENAME=\n"},
	}}
	s := fakeSvc(db, ch)
	res, _ := s.InstallDocker(context.Background(), 1, repo.AuditActor{Name: "op"}, nil)
	if res.Status != "failed" || !strings.Contains(res.Reason, "支持清单") {
		t.Fatalf("不支持的发行版应显式失败: %+v", res)
	}
}

func TestRunInstallTaskPartialSummary(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-ok")
	mkHost(t, db, 2, "h-bad")
	// h-ok 全成；h-bad 安装步骤失败（apt-get update 前通道正常、update 非零）
	okCh := ubuntuInstallFake()
	badCh := ubuntuInstallFake()
	badCh.cases = append(badCh.cases, fakeCase{match: func(c string) bool { return c == "apt-get update" }, stdout: "", code: 100})
	byHost := map[int64]sshx.Channel{1: okCh, 2: badCh}
	s := &Service{DB: db, ChanOpen: func(_ context.Context, hostID int64) (sshx.Channel, func(), error) {
		return byHost[hostID], func() {}, nil
	}}
	taskID, err := db.CreateBatchTask(model.TaskKindHostDockerInstall, "t", []byte("{}"), repo.AuditActor{Name: "op"})
	if err != nil {
		t.Fatalf("建任务: %v", err)
	}
	s.RunInstallTask(taskID, []int64{1, 2}, repo.AuditActor{Name: "op"})
	task, err2 := db.GetTask(taskID)
	if err2 != nil {
		t.Fatalf("读任务: %v", err2)
	}
	if task.Status != model.TaskStatusPartial {
		t.Fatalf("1 成 1 败应 partial: %s（result=%s）", task.Status, string(task.Result))
	}
	if !strings.Contains(string(task.Result), `"ok_count":1`) || !strings.Contains(string(task.Result), `"failed_count":1`) {
		t.Fatalf("汇总计数错: %s", string(task.Result))
	}
}

func TestRunInstallTaskCancelStopsRemaining(t *testing.T) {
	db := hostinfoTestDB(t)
	mkHost(t, db, 1, "h-a")
	mkHost(t, db, 2, "h-b")
	s := &Service{DB: db, ChanOpen: func(context.Context, int64) (sshx.Channel, func(), error) {
		return ubuntuInstallFake(), func() {}, nil
	}}
	taskID, _ := db.CreateBatchTask(model.TaskKindHostDockerInstall, "t", []byte("{}"), repo.AuditActor{Name: "op"})
	// 用户取消：任务行落 cancelled（终态胜出语义）
	if err := db.UpdateBatchTask(taskID, model.TaskStatusCancelled, nil, "", ""); err != nil {
		t.Fatalf("取消: %v", err)
	}
	s.RunInstallTask(taskID, []int64{1, 2}, repo.AuditActor{Name: "op"})
	task, _ := db.GetTask(taskID)
	if task.Status != model.TaskStatusCancelled {
		t.Fatalf("cancelled 终态必须胜出: %s", task.Status)
	}
}

// docker_test.go —— docker 部署通道单测（混合部署线 2026-11-01）：
//   - compose 生成同源口径（image 按锁定摘要引用、端口映射、配置挂载、pull_policy never）；
//   - 建单闸 ValidateDeployModes（无钉定/无锁定摘要/未覆盖组件逐项拒绝）；
//   - 引擎 docker 步骤（镜像拉取核验/落盘/compose up/健康）fake 通道全链；
//   - 混合单同单双通道 + 实例回写通道感知（unit_name/container_name）；
//   - docker 能力探测三态回写（版本串/absent）。
//
// 通道为 fake（chanOpen 注入点），零真实网络；库为临时库（migrations 真跑）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

const testOCIDigest = "ea1c7aa3ef3f307cd03e85f34abb604478ccb90b567fc690da0cd9776da76b13"

// detectScriptInstalledTpl/AbsentTpl hostinfo 统一检测脚本的 fake 应答（DK-3 合并后探测走同一脚本）。
const detectScriptInstalledTpl = `###OS
Ubuntu 24.04 LTS
###OSVER
24.04
###KERNEL
6.8.0-test
###ARCH
x86_64
###CPU
4
###MEM
3920
###DISK
40
###DOCKER
Docker version __V__, build test
RC=0
###COMPOSE
Docker Compose version v2.39.0
RC=0
`
const detectScriptAbsentTpl = `###OS
Ubuntu 24.04 LTS
###OSVER
24.04
###KERNEL
6.8.0-test
###ARCH
x86_64
###CPU
4
###MEM
3920
###DISK
40
###DOCKER
/bin/sh: docker: command not found
RC=127
###COMPOSE
/bin/sh: docker: command not found
RC=127
`

// dockerFakeChannel docker 通道 fake：按命令前缀回 canned 值并记录 PutFile 落盘物。
type dockerFakeChannel struct {
	mu       sync.Mutex
	puts     map[string]string // remote path → content
	versions map[string]string // hostID → docker version 回显（""=缺席 127）
}

func newDockerFake(version string) *dockerFakeChannel {
	return &dockerFakeChannel{puts: map[string]string{}, versions: map[string]string{"1": version, "2": version}}
}

func (c *dockerFakeChannel) Probe(ctx context.Context) error { return nil }

func (c *dockerFakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	switch {
	case strings.HasPrefix(cmd, "/bin/df"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "/dev/mapper/test 40960 20480 18432 53% /\n"}, nil
	case strings.HasPrefix(cmd, "/bin/sh -c") && strings.Contains(cmd, "ss "):
		return &sshx.RunResult{ExitCode: 0, Stdout: "LISTEN 0 128 0.0.0.0:22\n"}, nil
	case strings.HasPrefix(cmd, "/bin/date"):
		return &sshx.RunResult{ExitCode: 0, Stdout: fmt.Sprintf("%d", time.Now().UnixMilli())}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker version"):
		// 预检 ⑥ runtime_ready 仍走 docker version 单命令（preflight.go 既有口径）
		if v := c.versions["1"]; v == "" {
			return &sshx.RunResult{ExitCode: 127, Stderr: "command not found"}, nil
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: c.versions["1"] + "\n"}, nil
	case strings.Contains(cmd, "###DOCKER"):
		// hostinfo 统一检测脚本（DK-3 合并收口）：按 versions 约定合成安装态/缺席态输出
		v := c.versions["1"]
		if v == "" {
			return &sshx.RunResult{ExitCode: 0, Stdout: strings.ReplaceAll(detectScriptAbsentTpl, "__V__", v)}, nil
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: strings.ReplaceAll(detectScriptInstalledTpl, "__V__", v)}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker image inspect"):
		return &sshx.RunResult{ExitCode: 0, Stdout: `["prom/blackbox-exporter@sha256:` + testOCIDigest + `"]` + "\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker pull"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "Digest: sha256:" + testOCIDigest + "\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker compose"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "NAME IMAGE STATUS\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker inspect"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "true running\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl start"):
		return &sshx.RunResult{ExitCode: 0}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl is-enabled"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "enabled\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/curl"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "200\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/journalctl"):
		return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
	}
	return &sshx.RunResult{ExitCode: 0}, nil
}

func (c *dockerFakeChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.puts[remotePath] = string(content)
	return nil
}

func (c *dockerFakeChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}

func (c *dockerFakeChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	content, ok := c.puts[remotePath]
	if !ok {
		return "", &sshx.Error{Kind: sshx.ErrKindExit, Detail: "sha256sum 非零（文件缺失？）"}
	}
	return sha256Hex([]byte(content)), nil
}

func (c *dockerFakeChannel) Close() error { return nil }

// writeBytes 测试产物落盘。
func writeBytes(path string, b []byte) error { return os.WriteFile(path, b, 0o644) }

// boolPtr 测试用 *bool 构造。
func boolPtr(b bool) *bool { return &b }

// TestChannelFor 通道归一：逐组件覆盖优先于整单缺省；非 docker 值一律 systemd（零回归护栏）。
func TestChannelFor(t *testing.T) {
	plan := &model.OrderTargetPlan{
		DeployMode:  model.DeployModeSystemd,
		DeployModes: map[string]string{"a": model.DeployModeDocker, "b": "bogus"},
	}
	if got := ChannelFor(plan, "a"); got != model.DeployModeDocker {
		t.Fatalf("a=%s want docker", got)
	}
	for _, k := range []string{"b", "c"} {
		if got := ChannelFor(plan, k); got != model.DeployModeSystemd {
			t.Fatalf("%s=%s want systemd（非 docker 值归 systemd）", k, got)
		}
	}
	// 整单 docker：未覆盖组件也归 docker（闸在 ValidateDeployModes，不在 ChannelFor）
	plan2 := &model.OrderTargetPlan{DeployMode: model.DeployModeDocker}
	if got := ChannelFor(plan2, "x"); got != model.DeployModeDocker {
		t.Fatalf("整单 docker x=%s want docker", got)
	}
	// 旧订单（无模式字段）→ systemd（行为逐位不变）
	if got := ChannelFor(&model.OrderTargetPlan{}, "x"); got != model.DeployModeSystemd {
		t.Fatalf("旧订单 x=%s want systemd", got)
	}
	if PlanHasDocker(&model.OrderTargetPlan{}) {
		t.Fatalf("空计划 PlanHasDocker want false")
	}
}

// TestValidateDeployModes docker 建单闸：值域/未钉定/未锁定摘要/未覆盖组件逐项拒绝。
func TestValidateDeployModes(t *testing.T) {
	locked := model.ComponentVersion{ID: 11, Version: "v0.29.1", DigestPending: 0, ImageDigestOCI: testOCIDigest}
	noOCI := model.ComponentVersion{ID: 12, Version: "v0.1.0", DigestPending: 0, ImageDigestOCI: ""}
	pending := model.ComponentVersion{ID: 13, Version: "v0.2.0", DigestPending: 1, ImageDigestOCI: testOCIDigest}
	base := &ResolvedPlan{
		OrderKeys: []string{"blackbox-exporter", "unregistered-comp"},
		Components: map[string]model.Component{
			"blackbox-exporter": {Key: "blackbox-exporter", ImageRef: "prom/blackbox-exporter"},
			"unregistered-comp": {Key: "unregistered-comp"},
		},
	}
	base.Versions = map[string]model.ComponentVersion{"blackbox-exporter": locked}

	// 未覆盖组件先拦（闸序：覆盖先于锁定）。注：现行 29 个组件已全部登记
	// docker 模板（含 redfish-exporter——其模板在册、只是上游无官方镜像，
	// 部署会在锁定闸以 no_locked_image 拦下），未覆盖分支只剩未登记键可达，
	// 故本例用合成未登记键钉住闸序（ 定性修正，原例以 redfish 为
	// 未覆盖件已随模板登记而失效）。
	if _, _, err := ValidateDeployModes(base, model.DeployModeDocker, nil); err == nil {
		t.Fatalf("未登记组件未被 docker 通道覆盖应拒：docker_channel_uncovered")
	} else if ue, ok := err.(*UserError); !ok || ue.Code != "docker_channel_uncovered" {
		t.Fatalf("err=%v want docker_channel_uncovered", err)
	}
	// 覆盖件但未钉定 → no_locked_image
	bbOnly := &ResolvedPlan{
		OrderKeys:  []string{"blackbox-exporter"},
		Components: map[string]model.Component{"blackbox-exporter": {Key: "blackbox-exporter", ImageRef: "prom/blackbox-exporter"}},
		Versions:   map[string]model.ComponentVersion{},
	}
	if _, _, err := ValidateDeployModes(bbOnly, model.DeployModeDocker, nil); err == nil {
		t.Fatalf("未钉定版本应拒：no_locked_image")
	} else if ue, ok := err.(*UserError); !ok || ue.Code != "no_locked_image" {
		t.Fatalf("err=%v want no_locked_image", err)
	}
	withOCI := &ResolvedPlan{
		OrderKeys: bbOnly.OrderKeys, Components: bbOnly.Components,
		Versions: map[string]model.ComponentVersion{"blackbox-exporter": noOCI},
	}
	if _, _, err := ValidateDeployModes(withOCI, model.DeployModeDocker, nil); err == nil {
		t.Fatalf("钉定版本 image_digest_oci 空应拒：no_locked_image")
	}
	withPending := &ResolvedPlan{
		OrderKeys: bbOnly.OrderKeys, Components: bbOnly.Components,
		Versions: map[string]model.ComponentVersion{"blackbox-exporter": pending},
	}
	if _, _, err := ValidateDeployModes(withPending, model.DeployModeDocker, nil); err == nil {
		t.Fatalf("digest_pending 版本应拒：no_locked_image")
	}

	// 逐组件 docker：blackbox 有锁定 → 过；redfish systemd → 不受闸约束
	mode, modes, err := ValidateDeployModes(base, model.DeployModeSystemd, map[string]string{"blackbox-exporter": model.DeployModeDocker})
	if err != nil {
		t.Fatalf("合法混合单应过闸: %v", err)
	}
	if mode != model.DeployModeSystemd || modes["blackbox-exporter"] != model.DeployModeDocker {
		t.Fatalf("mode=%s modes=%v 归一不符", mode, modes)
	}
	// 计划外组件键拒绝
	if _, _, err := ValidateDeployModes(base, "", map[string]string{"ghost": model.DeployModeDocker}); err == nil {
		t.Fatalf("计划外组件应拒 unknown_component")
	}
	// 非法值拒绝
	if _, _, err := ValidateDeployModes(base, "compose", nil); err == nil {
		t.Fatalf("非法 deploy_mode 应拒 bad_request")
	}
}

// TestGenerateComposeFile 同源生成：镜像按锁定摘要引用、端口映射、配置挂载与命令旗标、pull_policy never。
func TestGenerateComposeFile(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"blackbox-exporter": {Key: "blackbox-exporter", ImageRef: "prom/blackbox-exporter",
				Ports: []model.PortEntry{{Port: 9115, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{VersionID: 11, Version: "v0.29.1", ImageDigestOCI: testOCIDigest}
	out, err := generateComposeFile(plan, "blackbox-exporter", pin, "/opt/mibui-testbed/etc/blackbox-exporter/config", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, want := range []string{
		"image: prom/blackbox-exporter@sha256:" + testOCIDigest,
		"container_name: mibui-blackbox-exporter",
		"pull_policy: never",
		`- "9115:9115"`,
		`- "/opt/mibui-testbed/etc/blackbox-exporter/config:/etc/blackbox_exporter/config.yml:ro"`,
		`- "--config.file=/etc/blackbox_exporter/config.yml"`,
		"restart: unless-stopped",
		"name: mibui-blackbox-exporter",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("compose 缺少 %q\n%s", want, out)
		}
	}
	if strings.Contains(out, ":latest") || strings.Contains(out, "prom/blackbox-exporter:v") {
		t.Fatalf("compose 出现浮动 tag（禁浮动 tag）:\n%s", out)
	}
	// 无配置计划：无挂载无旗标（镜像缺省 CMD）
	out2, err := generateComposeFile(plan, "blackbox-exporter", pin, "", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("无配置生成失败: %v", err)
	}
	if strings.Contains(out2, "volumes:") || strings.Contains(out2, "command:") {
		t.Fatalf("无配置计划不应有挂载/命令覆盖:\n%s", out2)
	}
	// 未锁定摘要拒绝（引擎层双保险）
	if _, err := generateComposeFile(plan, "blackbox-exporter", model.OrderVersionPin{Version: "v0.29.1"}, "", "x", "/opt/mibui-testbed", 42, nil, "", ""); err == nil {
		t.Fatalf("未锁定镜像应拒")
	}
	// 未覆盖组件拒绝
	if _, err := generateComposeFile(plan, "ghost-component", pin, "", "x", "/opt/mibui-testbed", 42, nil, "", ""); err == nil {
		t.Fatalf("未覆盖组件应拒")
	}
}

// TestGenerateComposeFileVM victoria-metrics 模板：数据卷同根挂载 + 定版参数。
func TestGenerateComposeFileVM(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"victoria-metrics": {Key: "victoria-metrics", ImageRef: "victoriametrics/victoria-metrics",
				Ports: []model.PortEntry{{Port: 8428, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{VersionID: 21, Version: "v1.155.0", ImageDigestOCI: "f60dc268b54ecf87f6e09d740c2b732838aa9193090cc741417c9f6386a130df"}
	out, err := generateComposeFile(plan, "victoria-metrics", pin, "", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, want := range []string{
		"image: victoriametrics/victoria-metrics@sha256:" + pin.ImageDigestOCI,
		`- "/opt/mibui-testbed/data/victoria-metrics:/data"`,
		`- "-storageDataPath=/data"`,
		`- "-httpListenAddr=:8428"`,
		`- "8428:8428"`,
		`user: "1000:1000"`, // 双通道同根数据目录属主契约（E2E 实测发现即修）
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("VM compose 缺少 %q\n%s", want, out)
		}
	}
}

// TestBuildOrderStepsModes 步骤骨架动作名随通道显形（systemd 动作名逐位不变=零回归锚点）。
func TestBuildOrderStepsModes(t *testing.T) {
	hosts := []model.Host{{ID: 1, Name: "h1"}}
	resolved := []string{"a", "b"}
	modeFor := func(k string) string {
		if k == "b" {
			return model.DeployModeDocker
		}
		return model.DeployModeSystemd
	}
	steps := BuildOrderSteps(model.OrderTypeInstall, resolved, hosts, modeFor)
	if len(steps.Hosts) != 1 {
		t.Fatalf("hosts=%d want 1", len(steps.Hosts))
	}
	byKey := map[string]map[string]string{} // key → stage→action
	for _, s := range steps.Hosts[0].Steps {
		if s.ComponentKey == "" {
			continue
		}
		if byKey[s.ComponentKey] == nil {
			byKey[s.ComponentKey] = map[string]string{}
		}
		byKey[s.ComponentKey][s.Stage] = s.Action
	}
	if byKey["a"]["image_fetch"] != "artifact_verify_and_deliver" || byKey["a"]["start_stop"] != "service_start" {
		t.Fatalf("systemd 组件动作名漂移: %v", byKey["a"])
	}
	if byKey["b"]["image_fetch"] != "image_pull_and_verify" || byKey["b"]["start_stop"] != "docker_compose_up" {
		t.Fatalf("docker 组件动作名未随通道显形: %v", byKey["b"])
	}
	if byKey["b"]["render_config"] != "deploy_time_config" || byKey["a"]["render_config"] != "deploy_time_config" {
		t.Fatalf("render_config 动作名两通道应同名（向导对账复用）: %v", byKey)
	}
	// nil modeFor=全 systemd（旧调用点行为不变）
	steps2 := BuildOrderSteps(model.OrderTypeInstall, resolved, hosts, nil)
	for _, s := range steps2.Hosts[0].Steps {
		if s.Stage == model.StageImageFetch && s.Action != "artifact_verify_and_deliver" {
			t.Fatalf("nil modeFor 应全 systemd")
		}
	}
}

// waitForInstances 终态后短窗等待实例回写（引擎先落订单终态、后回写实例面——轮询到终态时
// 回写可能未完成；2s 窗口内出现即视为完成）。
func waitForInstances(t *testing.T, db *repo.DB, hostID int64, want int) []model.ComponentInstance {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		insts, err := db.ListInstancesOfHost(hostID)
		if err == nil && len(insts) >= want {
			return insts
		}
		time.Sleep(20 * time.Millisecond)
	}
	insts, _ := db.ListInstancesOfHost(hostID)
	return insts
}

// seedComponents 测试库组件行（component_instances.component_id 外键依托；计划引用的 ID 必须在场）。
func seedComponents(t *testing.T, db *repo.DB, defs map[string]model.Component) {
	t.Helper()
	for _, c := range defs {
		if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(?,?,?,?,?)`,
			c.ID, c.Key, c.Key, "test", time.Now().UTC().UnixMilli()); err != nil {
			t.Fatalf("种组件 %s: %v", c.Key, err)
		}
	}
}

// runDockerTestOrder 装配引擎+fake 通道跑一单到终态（docker/混合单通用）。
func runDockerTestOrder(t *testing.T, db *repo.DB, plan model.OrderTargetPlan, resolved []string, fake *dockerFakeChannel) (int64, string, model.OrderSteps) {
	t.Helper()
	hosts := []model.Host{{ID: 1, Name: "rhel-01", MgmtIP: "127.0.0.1"}}
	if _, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "rhel-01", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "root"}, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatalf("建档: %v", err)
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeInstall, resolved, hosts, func(k string) string { return ChannelFor(&plan, k) }))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: "docker-test-hash", Targets: targets, Steps: steps,
		Actor: repo.AuditActor{Name: "docker-test"},
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	e := NewEngine(db, nil, nil, nil, EngineConfig{DeployRoot: "/opt/mibui-testbed"})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return fake, func() {}, nil
	}
	e.Enqueue(id)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		o, err := db.GetOrder(id)
		if err != nil {
			t.Fatalf("读单: %v", err)
		}
		if o.Status == model.OrderSucceeded || o.Status == model.OrderFailed || o.Status == model.OrderPartialFail {
			var got model.OrderSteps
			if err := json.Unmarshal(o.Steps, &got); err != nil {
				t.Fatalf("steps 解析: %v", err)
			}
			return id, o.Status, got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("订单未在时限内终态")
	return 0, "", model.OrderSteps{}
}

// TestEngineDockerChannelExecute docker 单通道 execute 全链（fake 通道）：
// 探测回写 → 预检过 → 镜像拉取核验（无产物）→ compose 落盘 → up -d → HTTP 健康过 → 实例回写容器名。
func TestEngineDockerChannelExecute(t *testing.T) {
	db := engineTestDB(t)
	fake := newDockerFake("27.5.1")
	seedComponents(t, db, map[string]model.Component{"blackbox-exporter": {ID: 5, Key: "blackbox-exporter"}})
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"blackbox-exporter"}, ResolvedKeys: []string{"blackbox-exporter"},
		HostIDs:    []int64{1},
		DeployMode: model.DeployModeDocker, DeployModes: map[string]string{},
		Components: map[string]model.Component{
			"blackbox-exporter": {Key: "blackbox-exporter", ID: 5, ImageRef: "prom/blackbox-exporter",
				HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: boolPtr(true)},
				Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}},
		},
		Versions: map[string]model.OrderVersionPin{"blackbox-exporter": {
			VersionID: 11, Version: "v0.29.1", ImageDigestOCI: testOCIDigest}},
	}
	id, status, steps := runDockerTestOrder(t, db, plan, []string{"blackbox-exporter"}, fake)
	if status != model.OrderSucceeded {
		for _, s := range steps.Hosts[0].Steps {
			t.Logf("step %d %s/%s %s err=%s detail=%s", s.Seq, s.Stage, s.Action, s.Status, s.Error, string(s.Detail))
		}
		t.Fatalf("订单终态=%s want succeeded", status)
	}
	// 探测回写：hosts.docker_version=27.5.1
	h, _ := db.GetHost(1)
	if h.DockerVersion == nil || *h.DockerVersion != "27.5.1" {
		t.Fatalf("hosts.docker_version=%v want 27.5.1", h.DockerVersion)
	}
	// compose 文件已落盘（fake 捕获）且含锁定摘要
	compose := fake.puts["/opt/mibui-testbed/compose/blackbox-exporter/docker-compose.yml"]
	if !strings.Contains(compose, "prom/blackbox-exporter@sha256:"+testOCIDigest) {
		t.Fatalf("compose 未按锁定摘要引用:\n%s", compose)
	}
	// 步骤回执：image_fetch 收到 RepoDigests 核验、start_stop 收到 compose ps
	// （data_plane_verify 设计性 skipped——8.2 三步终判归下发批次，禁自动判成功）
	for _, s := range steps.Hosts[0].Steps {
		if s.Stage == model.StageDataVerify {
			if s.Status != model.StepSkipped {
				t.Fatalf("data_verify 应设计性 skipped，实得 %s", s.Status)
			}
			continue
		}
		if s.Status != model.StepSucceeded {
			t.Fatalf("步骤 %d %s 状态=%s（execute 全链应全过）", s.Seq, s.Action, s.Status)
		}
		switch s.Action {
		case "image_pull_and_verify":
			var d map[string]any
			_ = json.Unmarshal(s.Detail, &d)
			if d["locked_oci"] != testOCIDigest {
				t.Fatalf("image_fetch 回执缺锁定摘要: %v", d)
			}
		case "docker_compose_up":
			var d map[string]any
			_ = json.Unmarshal(s.Detail, &d)
			if d["project"] != "mibui-blackbox-exporter" {
				t.Fatalf("start_stop 回执缺项目名: %v", d)
			}
		}
	}
	// 实例回写：unit_name=mibui-<key>（compose 项目）、container_name=mibui-<key>
	insts := waitForInstances(t, db, 1, 1)
	if len(insts) == 0 {
		t.Fatalf("实例回写缺失")
	}
	if insts[0].UnitName != "mibui-blackbox-exporter" || insts[0].ContainerName != "mibui-blackbox-exporter" {
		t.Fatalf("实例回写 unit=%q container=%q", insts[0].UnitName, insts[0].ContainerName)
	}
	_ = id
}

// TestEngineHybridOrderExecute 混合单（同单 systemd+docker 各一例）：两组件各自走各自通道，
// systemd 侧动作名/实例 unit_name 不变（零回归锚点）。
func TestEngineHybridOrderExecute(t *testing.T) {
	db := engineTestDB(t)
	fake := newDockerFake("27.5.1")
	seedComponents(t, db, map[string]model.Component{
		"victoria-metrics":  {ID: 7, Key: "victoria-metrics"},
		"blackbox-exporter": {ID: 5, Key: "blackbox-exporter"}})
	artPath := t.TempDir() + "/vm.bin"
	if err := writeBytes(artPath, []byte("vm-binary")); err != nil {
		t.Fatalf("写产物: %v", err)
	}
	sum := sha256Hex([]byte("vm-binary"))
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"victoria-metrics", "blackbox-exporter"},
		ResolvedKeys:  []string{"victoria-metrics", "blackbox-exporter"},
		HostIDs:       []int64{1},
		DeployModes:   map[string]string{"blackbox-exporter": model.DeployModeDocker},
		Artifacts: map[string]model.ArtifactRef{
			"victoria-metrics": {Source: model.ArtifactSourceLocalFile, Path: artPath, SHA256: sum, SizeBytes: 9}},
		Components: map[string]model.Component{
			"victoria-metrics": {Key: "victoria-metrics", ID: 7,
				HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: boolPtr(true)},
				Ports:       []model.PortEntry{{Port: 8428, Protocol: "http"}}},
			"blackbox-exporter": {Key: "blackbox-exporter", ID: 5, ImageRef: "prom/blackbox-exporter",
				HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: boolPtr(true)},
				Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}},
		},
		Versions: map[string]model.OrderVersionPin{
			"blackbox-exporter": {VersionID: 11, Version: "v0.29.1", ImageDigestOCI: testOCIDigest},
		},
	}
	_, status, steps := runDockerTestOrder(t, db, plan, []string{"victoria-metrics", "blackbox-exporter"}, fake)
	if status != model.OrderSucceeded {
		for _, s := range steps.Hosts[0].Steps {
			t.Logf("step %d %s/%s %s err=%s detail=%s", s.Seq, s.Stage, s.Action, s.Status, s.Error, string(s.Detail))
		}
		t.Fatalf("混合单终态=%s want succeeded", status)
	}
	for _, s := range steps.Hosts[0].Steps {
		if s.Stage == model.StageDataVerify && s.Status != model.StepSkipped {
			t.Fatalf("data_verify 应设计性 skipped，实得 %s", s.Status)
		}
	}
	seen := map[string]string{} // component → image/start action
	for _, s := range steps.Hosts[0].Steps {
		switch s.Stage {
		case model.StageImageFetch:
			seen[s.ComponentKey+"_img"] = s.Action
		case model.StageStartStop:
			seen[s.ComponentKey+"_start"] = s.Action
		}
	}
	if seen["victoria-metrics_img"] != "artifact_verify_and_deliver" || seen["victoria-metrics_start"] != "service_start" {
		t.Fatalf("systemd 组件动作名漂移: %v", seen)
	}
	if seen["blackbox-exporter_img"] != "image_pull_and_verify" || seen["blackbox-exporter_start"] != "docker_compose_up" {
		t.Fatalf("docker 组件动作名漂移: %v", seen)
	}
	// 实例回写通道感知
	insts := waitForInstances(t, db, 1, 2)
	byComp := map[int64]model.ComponentInstance{}
	for _, in := range insts {
		byComp[in.ComponentID] = in
	}
	if byComp[7].UnitName != "mibui-victoria-metrics.service" || byComp[7].ContainerName != "" {
		t.Fatalf("systemd 实例回写漂移: %+v", byComp[7])
	}
	if byComp[5].UnitName != "mibui-blackbox-exporter" || byComp[5].ContainerName != "mibui-blackbox-exporter" {
		t.Fatalf("docker 实例回写漂移: %+v", byComp[5])
	}
}

// TestProbeDockerWritebackAbsent 探测三态：缺席回写 absent（不拦单——systemd 组件照常执行）。
func TestProbeDockerWritebackAbsent(t *testing.T) {
	db := engineTestDB(t)
	fake := newDockerFake("") // docker 命令缺席（127）
	seedComponents(t, db, map[string]model.Component{"victoria-metrics": {ID: 7, Key: "victoria-metrics"}})
	artPath := t.TempDir() + "/vm.bin"
	if err := writeBytes(artPath, []byte("vm-binary")); err != nil {
		t.Fatalf("写产物: %v", err)
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"victoria-metrics"}, ResolvedKeys: []string{"victoria-metrics"},
		HostIDs: []int64{1},
		Artifacts: map[string]model.ArtifactRef{
			"victoria-metrics": {Source: model.ArtifactSourceLocalFile, Path: artPath, SHA256: sha256Hex([]byte("vm-binary")), SizeBytes: 9}},
		Components: map[string]model.Component{
			"victoria-metrics": {Key: "victoria-metrics", ID: 7,
				HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: boolPtr(true)},
				Ports:       []model.PortEntry{{Port: 8428, Protocol: "http"}}},
		},
	}
	_, status, _ := runDockerTestOrder(t, db, plan, []string{"victoria-metrics"}, fake)
	if status != model.OrderSucceeded {
		t.Fatalf("纯 systemd 单 docker 缺席应零影响，终态=%s", status)
	}
	h, _ := db.GetHost(1)
	if h.DockerVersion == nil || *h.DockerVersion != "absent" {
		t.Fatalf("hosts.docker_version=%v want absent", h.DockerVersion)
	}
}

// TestEngineDockerPreflightFail docker 组件 + 主机 docker 缺席 → 预检 ⑥ fail（单台停）。
func TestEngineDockerPreflightFail(t *testing.T) {
	db := engineTestDB(t)
	fake := newDockerFake("") // 缺席
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeDryRun,
		ComponentKeys: []string{"blackbox-exporter"}, ResolvedKeys: []string{"blackbox-exporter"},
		HostIDs:     []int64{1},
		DeployModes: map[string]string{"blackbox-exporter": model.DeployModeDocker},
		Components: map[string]model.Component{
			"blackbox-exporter": {Key: "blackbox-exporter", ID: 5, ImageRef: "prom/blackbox-exporter"},
		},
		Versions: map[string]model.OrderVersionPin{
			"blackbox-exporter": {VersionID: 11, Version: "v0.29.1", ImageDigestOCI: testOCIDigest},
		},
	}
	_, status, steps := runDockerTestOrder(t, db, plan, []string{"blackbox-exporter"}, fake)
	if status != model.OrderFailed {
		t.Fatalf("docker 组件+缺席主机终态=%s want failed", status)
	}
	hr := steps.Hosts[0]
	if hr.FailureClass != model.FailEnvPreflight {
		t.Fatalf("失败分类=%s want env_preflight_failed", hr.FailureClass)
	}
	found := false
	for _, it := range hr.Preflight {
		if it.Check == "runtime_ready" && it.Result == "fail" && strings.Contains(it.Detail, "docker 模式部署要求容器运行时") {
			found = true
		}
	}
	if !found {
		t.Fatalf("预检 ⑥ 未按 docker 模式判败: %+v", hr.Preflight)
	}
}

// TestGenerateComposeFileFlagOverrides 旗标覆盖（一键关联旗标型字段的生效面）：
// vmagent 有关联覆盖时 -remoteWrite.url 整体替换为关联值集（可多值）；
// 无覆盖时模板缺省保留。vminsert -storageNode 同理被主机可达地址替换。
func TestGenerateComposeFileFlagOverrides(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"vmagent": {Key: "vmagent", ImageRef: "victoriametrics/vmagent",
				Ports: []model.PortEntry{{Port: 8429, Protocol: "http"}}},
			"vminsert": {Key: "vminsert", ImageRef: "victoriametrics/vminsert",
				Ports: []model.PortEntry{{Port: 8480, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{VersionID: 22, Version: "v1.155.0", ImageDigestOCI: "d41d8cd98f00b204e9800998ecf8427e2d41d8cd98f00b204e9800998ecf8427e"}
	out, err := generateComposeFile(plan, "vmagent", pin, "/opt/mibui-testbed/etc/vmagent/config", "abcdef123456", "/opt/mibui-testbed",
		42, 		argOverrides{"-remoteWrite.url=": {"http://192.0.2.120:8427/insert/0/prometheus", "http://192.0.2.120:8428/api/v1/write"}}, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if !strings.Contains(out, "-remoteWrite.url=http://192.0.2.120:8427/insert/0/prometheus") ||
		!strings.Contains(out, "-remoteWrite.url=http://192.0.2.120:8428/api/v1/write") {
		t.Fatalf("关联覆盖值集未全量写入:\n%s", out)
	}
	if strings.Contains(out, "127.0.0.1:8428") {
		t.Fatalf("覆盖后模板缺省旗标必须消失:\n%s", out)
	}
	out2, err := generateComposeFile(plan, "vmagent", pin, "/opt/mibui-testbed/etc/vmagent/config", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if !strings.Contains(out2, "-remoteWrite.url=http://127.0.0.1:8428/api/v1/write") {
		t.Fatalf("无覆盖时缺省旗标应保留:\n%s", out2)
	}
	out3, err := generateComposeFile(plan, "vminsert", pin, "", "abcdef123456", "/opt/mibui-testbed",
		42, 		argOverrides{"-storageNode=": {"192.0.2.120:8400"}}, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if !strings.Contains(out3, "-storageNode=192.0.2.120:8400") || strings.Contains(out3, "-storageNode=127.0.0.1") {
		t.Fatalf("storageNode 覆盖未生效:\n%s", out3)
	}
}

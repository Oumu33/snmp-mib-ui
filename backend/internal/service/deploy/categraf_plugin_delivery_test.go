// categraf_plugin_delivery_test.go —— 插件配置随单送达与 docker 生效链单测（，2026-11-29）：
// compose 目录挂载（随单引用在场才挂、缺省零变化）、插件落盘（cred:// 回填 0600 + 哈希对账）、
// docker 生效（docker restart + State.Running 两读复核）、计划登记面过滤（pluginCarriesFor）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

const pluginCarryOCIDigest = "c43165f2a7570dac1f38032fa6b988b8993d612c6a15a54bf1d051967d6b45a4"

// TestComposeCategrafPluginVolume 随单引用在场 → compose 挂载插件目录（容器侧 conf/<input.*>/，
// ro 目录挂载——原子改名不脱钩 inode）；缺省（无随单引用）compose 与既有形态逐字不变。
func TestComposeCategrafPluginVolume(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"categraf": {Key: "categraf", ImageRef: "flashcatcloud/categraf",
				Ports: []model.PortEntry{{Port: 20090, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{VersionID: 31, Version: "v0.5.24", ImageDigestOCI: pluginCarryOCIDigest}
	hostPath := "/opt/mibui-testbed/etc/categraf/input.snmp/snmp.toml"
	containerDir := "/etc/categraf/conf/input.snmp"
	// 有随单引用：插件目录挂载进 compose（挂载串经 pluginCarryMountVolumes 派生——
	// stepRenderConfigDocker 渲染时以同一函数拼装 extraVolumes）
	with := *plan
	with.PluginConfigs = []model.PluginConfigCarry{{
		HostID: 42, ComponentKey: "categraf", ConfigVersionID: 199,
		HostPath: hostPath, ContainerDir: containerDir, CredentialBearing: true,
	}}
	out, err := generateComposeFile(&with, "categraf", pin, "/opt/mibui-testbed/etc/categraf/config", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "",
		pluginCarryMountVolumes(pluginCarriesFor(&with, 42, "categraf"))...)
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, want := range []string{
		`- "/opt/mibui-testbed/etc/categraf/input.snmp:/etc/categraf/conf/input.snmp:ro"`,
		`- "/opt/mibui-testbed/etc/categraf/config:/etc/categraf/conf/config.toml:ro"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("compose 缺少 %q\n%s", want, out)
		}
	}
	// 无随单引用：既有形态零变化（只有 config.toml 单文件挂载）
	without, err := generateComposeFile(plan, "categraf", pin, "/opt/mibui-testbed/etc/categraf/config", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if strings.Contains(without, "input.snmp") {
		t.Fatalf("无随单引用不得挂载插件目录（行为不变）\n%s", without)
	}
}

// pluginWorld 随单落盘/生效链夹具（temp DB + fake 通道）。
type pluginWorld struct {
	db *repo.DB
	e  *Engine
	ch *dispatchFakeChannel
}

func newPluginWorld(t *testing.T) *pluginWorld {
	t.Helper()
	db := engineTestDB(t)
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	ts := nowMs64()
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,image_ref,created_at)
		   VALUES(21,'categraf','categraf','seed','scrape','extension','restart','flashcatcloud/categraf',` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(41,'slice-a','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,container_name,status,created_at,updated_at)
		   VALUES(41,21,41,'categraf@a','pull','mibui-categraf','mibui-categraf','running',` + ts + `,` + ts + `)`,
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(2,'t-v2c','snmp_v2c',x'00414243','fp●●●●(len=7)','active',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("随单世界种子: %v\nSQL: %s", err, q)
		}
	}
	ch := &dispatchFakeChannel{files: map[string]string{}}
	e := NewEngine(db, nil, nil, nil, EngineConfig{MaxHostConcurrency: HostConcurrencyInit})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) { return ch, func() {}, nil }
	return &pluginWorld{db: db, e: e, ch: ch}
}

// TestStepDeployPluginConfigs 插件随单落盘：目录预建 + cred:// 回填 + credential_bearing→0600
// + 远端哈希对账（fake 通道按内容算哈希）；无随单引用=零动作。
func TestStepDeployPluginConfigs(t *testing.T) {
	w := newPluginWorld(t)
	tid, err := w.db.EnsureConfigTarget(nil, model.ConfigTargetCarrierExternal, "conf/input.snmp/snmp.toml", "toml")
	if err != nil {
		t.Fatalf("建 external 目标: %v", err)
	}
	content := "[[instances]]\nagents = [\"127.0.0.1:161\"]\n"
	vid, _, err := w.db.CreateGeneratedVersion(tid, content, "categraf", nil,
		json.RawMessage(`{"engine":"categraf","checks":[],"artifact":{"engine":"categraf","anchor_instance_id":41,"credential_bearing":true}}`),
		nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	carry := model.PluginConfigCarry{
		HostID: 41, ComponentKey: "categraf", ConfigVersionID: vid,
		HostPath:     "/opt/mibui-testbed/etc/categraf/input.snmp/snmp.toml",
		ContainerDir: "/etc/categraf/conf/input.snmp", CredentialBearing: true,
	}
	plan := &model.OrderTargetPlan{PluginConfigs: []model.PluginConfigCarry{carry}}
	step := &model.OrderStep{Seq: 1, Stage: model.StageRenderConfig, Action: "render_config_docker", Status: model.StepPending, ComponentKey: "categraf"}
	rec, err := w.e.stepDeployPluginConfigs(testCtx(t), w.ch, &model.DeployOrder{ID: 99}, plan, step, 41)
	if err != nil {
		t.Fatalf("随单落盘应成功: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(rec, &m); err != nil {
		t.Fatalf("回执解析: %v", err)
	}
	landed, _ := m["plugin_configs"].([]any)
	if len(landed) != 1 {
		t.Fatalf("应落盘 1 份插件配置: %+v", m)
	}
	if got := w.ch.files["/opt/mibui-testbed/etc/categraf/input.snmp/snmp.toml"]; got != content {
		t.Fatalf("落盘内容应与版本逐字一致: %q", got)
	}
	// 无随单引用：零动作（nil 回执，不落盘）
	emptyPlan := &model.OrderTargetPlan{}
	rec2, err := w.e.stepDeployPluginConfigs(testCtx(t), w.ch, &model.DeployOrder{ID: 99}, emptyPlan, step, 41)
	if err != nil || rec2 != nil {
		t.Fatalf("无随单引用应零动作: rec=%v err=%v", rec2, err)
	}
}

// TestStepDispatchEffectDockerRestart docker 实例生效：docker restart + State.Running 两读
// 皆 true 才算过；restart 非零退出=判败回显。
func TestStepDispatchEffectDockerRestart(t *testing.T) {
	w := newPluginWorld(t)
	ch := &dockerEffectFakeChannel{dispatchFakeChannel: *w.ch, dockerRunning: true}
	sl := &model.DispatchSlice{HostID: 41, ContainerName: "mibui-categraf", UnitName: "mibui-categraf"}
	plan := &model.DispatchTargetPlan{Effect: model.EffectActionPlan{ConfigKind: "插件配置", EffectAction: "restart", EffectMode: "restart", Verified: 1}}
	rec, err := w.e.stepDispatchEffect(testCtx(t), ch, plan, sl)
	if err != nil {
		t.Fatalf("docker 生效应成功（fake State.Running=true）: %v", err)
	}
	var m map[string]string
	if err := json.Unmarshal(rec, &m); err != nil || m["container"] != "mibui-categraf" || m["state_running"] != "true" {
		t.Fatalf("docker 生效回执形态: %+v err=%v", m, err)
	}
	// restart 非零退出 → 判败
	ch.dockerRestartExit = 1
	if _, err := w.e.stepDispatchEffect(testCtx(t), ch, plan, sl); err == nil {
		t.Fatal("docker restart 非零退出应判败")
	}
	// State.Running=false → 判败
	ch.dockerRestartExit = 0
	ch.dockerRunning = false
	if _, err := w.e.stepDispatchEffect(testCtx(t), ch, plan, sl); err == nil {
		t.Fatal("容器重启后未运行应判败")
	}
}

// TestStepDispatchEffectDockerReloadNotAdapted docker 实例 reload 显形失败（不冒充）。
func TestStepDispatchEffectDockerReloadNotAdapted(t *testing.T) {
	w := newPluginWorld(t)
	ch := &dockerEffectFakeChannel{dispatchFakeChannel: *w.ch, dockerRunning: true}
	sl := &model.DispatchSlice{HostID: 41, ContainerName: "mibui-categraf", UnitName: "mibui-categraf"}
	plan := &model.DispatchTargetPlan{Effect: model.EffectActionPlan{ConfigKind: "抓取配置", EffectAction: "signal", EffectMode: "reload", Verified: 1}}
	if _, err := w.e.stepDispatchEffect(testCtx(t), ch, plan, sl); err == nil {
		t.Fatal("docker 实例 reload 未适配应显形失败")
	}
}

// dockerEffectFakeChannel docker 生效命令族 fake（dispatchFakeChannel 的 docker 分支扩展）。
type dockerEffectFakeChannel struct {
	dispatchFakeChannel
	dockerRestartExit int  // docker restart 注入退出码
	dockerRunning     bool // docker inspect State.Running 注入值
}

func (f *dockerEffectFakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	switch {
	case strings.HasPrefix(cmd, "/usr/bin/docker restart "):
		return &sshx.RunResult{ExitCode: f.dockerRestartExit, Stdout: ""}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker inspect -f"):
		// 落定复核格式（Running|RestartCount|StartedAt）：稳定实例口径回放。
		out := "false|0|2026-01-01T00:00:00.000000000Z"
		if f.dockerRunning {
			out = "true|0|2026-01-01T00:00:00.000000000Z"
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: out + "\n"}, nil
	}
	return f.dispatchFakeChannel.Run(ctx, cmd, opts)
}

// TestPluginCarriesFor 计划登记面过滤（主机×组件）。
func TestPluginCarriesFor(t *testing.T) {
	plan := &model.OrderTargetPlan{PluginConfigs: []model.PluginConfigCarry{
		{HostID: 1, ComponentKey: "categraf", ConfigVersionID: 10},
		{HostID: 2, ComponentKey: "categraf", ConfigVersionID: 11},
		{HostID: 1, ComponentKey: "telegraf", ConfigVersionID: 12},
	}}
	if got := pluginCarriesFor(plan, 1, "categraf"); len(got) != 1 || got[0].ConfigVersionID != 10 {
		t.Fatalf("应只取主机1×categraf: %+v", got)
	}
	if got := pluginCarriesFor(plan, 3, "categraf"); len(got) != 0 {
		t.Fatalf("无登记主机应为空集: %+v", got)
	}
	if got := pluginCarriesFor(nil, 1, "categraf"); got != nil {
		t.Fatalf("空计划应为 nil: %+v", got)
	}
}

// testCtx 测试上下文（执行链步内 ctx）。
func testCtx(t *testing.T) context.Context {
	t.Helper()
	c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	return c
}

var _ = fmt.Sprintf // 保 fmt 引用（seed SQL 内使用）

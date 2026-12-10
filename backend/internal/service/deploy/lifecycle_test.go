// lifecycle_test.go —— 部署生命周期线单测（返工书 4）：升级/卸载步骤骨架、失败五分类映射、
// 预检预期占用豁免、sudo 白名单生命周期扩项。通道 fake、库为临时库（migrations 真跑）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

func lifecycleTestHosts() []model.Host {
	return []model.Host{{ID: 1, Name: "rhel-01", MgmtIP: "127.0.0.1"}}
}

// ---- 步骤骨架 ----

func TestBuildOrderStepsUpgradeSkeleton(t *testing.T) {
	steps := BuildOrderSteps(model.OrderTypeUpgrade, []string{"bb"}, lifecycleTestHosts(), nil)
	if len(steps.Hosts) != 1 {
		t.Fatalf("hosts=%d want 1", len(steps.Hosts))
	}
	type sp struct{ stage, action string }
	var got []sp
	for _, s := range steps.Hosts[0].Steps {
		if s.ComponentKey == "" {
			continue // 预检步
		}
		got = append(got, sp{s.Stage, s.Action})
	}
	want := []sp{
		{model.StageBinaryBackup, "backup_old_binary"},
		{model.StageServiceStop, "service_stop_old"},
		{model.StageBinarySwap, "artifact_verify_and_deliver"},
		{model.StageStartStop, "service_start"},
		{model.StageHealthCheck, "health_probe"},
		{model.StageDataVerify, "data_plane_sample"},
	}
	if len(got) != len(want) {
		t.Fatalf("upgrade 步骤数=%d want %d（备份→停旧→换二进制→起新→三步终判）: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("upgrade 第 %d 段=%v want %v（停旧在换二进制前——running binary 就地覆盖前必须停）", i+1, got[i], want[i])
		}
	}
}

func TestBuildOrderStepsUninstallSkeleton(t *testing.T) {
	steps := BuildOrderSteps(model.OrderTypeUninstall, []string{"bb"}, lifecycleTestHosts(), nil)
	type sp struct{ stage, action string }
	var got []sp
	for _, s := range steps.Hosts[0].Steps {
		if s.ComponentKey == "" {
			continue
		}
		got = append(got, sp{s.Stage, s.Action})
	}
	want := []sp{
		{model.StageServiceStop, "service_stop"},
		{model.StageUnitRemove, "disable_and_remove_unit"},
		{model.StageFileClean, "remove_managed_files"},
	}
	if len(got) != len(want) {
		t.Fatalf("uninstall 步骤数=%d want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("uninstall 第 %d 段=%v want %v", i+1, got[i], want[i])
		}
	}
}

// install 骨架零回归（既有五步逐位不变）。
func TestBuildOrderStepsInstallUnchanged(t *testing.T) {
	steps := BuildOrderSteps(model.OrderTypeInstall, []string{"bb"}, lifecycleTestHosts(), nil)
	var stages []string
	for _, s := range steps.Hosts[0].Steps {
		if s.ComponentKey != "" {
			stages = append(stages, s.Stage)
		}
	}
	want := []string{model.StageImageFetch, model.StageRenderConfig, model.StageStartStop, model.StageHealthCheck, model.StageDataVerify}
	if len(stages) != len(want) {
		t.Fatalf("install 步骤数漂移: %v", stages)
	}
	for i := range want {
		if stages[i] != want[i] {
			t.Fatalf("install 第 %d 阶段=%s want %s（既有口径零回归）", i+1, stages[i], want[i])
		}
	}
}

// ---- 失败五分类 ----

func TestLifecycleStepFailureClass(t *testing.T) {
	cases := map[string]string{
		model.StageBinaryBackup: model.FailImageFetch,
		model.StageBinarySwap:   model.FailImageFetch,
		model.StageServiceStop:  model.FailStart,
		model.StageUnitRemove:   model.FailStart,
		model.StageFileClean:    model.FailStart,
		model.StageDataVerify:   model.FailDataVerify,
	}
	for stage, want := range cases {
		if got := stepFailureClass(stage); got != want {
			t.Fatalf("stepFailureClass(%s)=%s want %s", stage, got, want)
		}
	}
	if !retryableClass(model.StageBinarySwap) || !retryableClass(model.StageBinaryBackup) {
		t.Fatalf("备份/换二进制应与产物投递同口径可重试")
	}
	if retryableClass(model.StageServiceStop) || retryableClass(model.StageFileClean) {
		t.Fatalf("停服/清文件不可重试")
	}
}

// ---- 预检预期占用豁免 ----

func fakeChanPorts(out string) sshx.Channel {
	return &scriptedChannel{responses: map[string]sshx.RunResult{
		"/bin/sh -c": {ExitCode: 0, Stdout: out},
	}, runFn: func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/bin/df"):
			return &sshx.RunResult{ExitCode: 0, Stdout: "/dev/mapper/test 40960 20480 18432 53% /\n"}, nil
		case strings.HasPrefix(cmd, "/bin/date"):
			return &sshx.RunResult{ExitCode: 0, Stdout: fmt.Sprintf("%d", time.Now().UnixMilli())}, nil
		case strings.HasPrefix(cmd, "/usr/bin/docker"):
			return &sshx.RunResult{ExitCode: 127}, nil
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
	}}
}

func TestPreflightExpectedOccupiedPass(t *testing.T) {
	ch := fakeChanPorts("LISTEN 0 128 0.0.0.0:9115\n")
	items, ok := RunPreflight(context.Background(), ch, PreflightDeps{
		PlannedPorts:     []model.PortEntry{{Port: 9115, Protocol: "http"}},
		ExpectedOccupied: map[int]string{9115: "目标组件旧版预期持有（upgrade 单）"},
	})
	if !ok {
		t.Fatalf("预期占用不应判败（升级/卸载对象旧版在场=预期态）: %+v", items)
	}
	found := false
	for _, it := range items {
		if it.Check == "port_conflict" {
			if it.Result != "pass" {
				t.Fatalf("预期占用应 pass 带注记: %+v", it)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("port_conflict 回执缺失")
	}
}

func TestPreflightUnexpectedOccupiedStillFails(t *testing.T) {
	ch := fakeChanPorts("LISTEN 0 128 0.0.0.0:9115\n")
	items, ok := RunPreflight(context.Background(), ch, PreflightDeps{
		PlannedPorts: []model.PortEntry{{Port: 9115, Protocol: "http"}},
	})
	if ok {
		t.Fatalf("无豁免时占用应维持既有判败口径: %+v", items)
	}
}

// ---- sudo 白名单生命周期扩项 ----

func TestSudoWhitelistLifecycleEntries(t *testing.T) {
	wl := DefaultWhitelist()
	allowed := []string{
		"/usr/bin/systemctl disable mibui-blackbox-exporter.service",
		"/usr/bin/systemctl enable mibui-blackbox-exporter.service",
		"/usr/bin/systemctl daemon-reload",
		"/usr/bin/rm -f /etc/systemd/system/mibui-blackbox-exporter.service",
	}
	for _, cmd := range allowed {
		if _, err := wl.Check(cmd); err != nil {
			t.Fatalf("白名单应放行 %s: %v", cmd, err)
		}
	}
	denied := []string{
		// rm 越出单元目录/多路径/其他旗标——平台侧逐项前缀匹配 + 个数上限双闸
		"/usr/bin/rm -f /etc/shadow",
		"/usr/bin/rm -f /etc/systemd/system/mibui-a.service /etc/systemd/system/other.service",
		"/usr/bin/rm -rf /etc/systemd/system/mibui-a.service",
		"/usr/bin/rm -f /etc/systemd/system/other.service",
		// disable 其他单元
		"/usr/bin/systemctl disable sshd",
		// 裸 systemctl 之外的参数
		"/usr/bin/systemctl isolate multi-user.target",
	}
	for _, cmd := range denied {
		if _, err := wl.Check(cmd); err == nil {
			t.Fatalf("白名单应拒绝 %s（10.4.2 命令级白名单）", cmd)
		}
	}
	// 既有四项零回归
	for _, cmd := range []string{
		"/usr/bin/systemctl start mibui-a.service",
		"/usr/bin/systemctl stop mibui-a.service",
		"/usr/bin/systemctl restart mibui-a.service",
		"/usr/bin/systemctl kill --signal=HUP mibui-a.service",
	} {
		if _, err := wl.Check(cmd); err != nil {
			t.Fatalf("既有白名单项回归: %s: %v", cmd, err)
		}
	}
}

// ---- 预期占用构造（引擎侧） ----

func TestPreflightDepsLifecycleExpectedPorts(t *testing.T) {
	plan := &model.OrderTargetPlan{
		OrderType:    model.OrderTypeUpgrade,
		ResolvedKeys: []string{"bb"},
		Components: map[string]model.Component{
			"bb": {Key: "bb", Ports: []model.PortEntry{{Port: 9115, Protocol: "http"}}},
		},
	}
	deps := lifecyclePreflightDepsForTest(plan)
	if deps.ExpectedOccupied[9115] == "" {
		t.Fatalf("upgrade 单计划端口应登记为预期占用: %+v", deps.ExpectedOccupied)
	}
	plan.OrderType = model.OrderTypeInstall
	deps = lifecyclePreflightDepsForTest(plan)
	if len(deps.ExpectedOccupied) != 0 {
		t.Fatalf("install 单不应登记预期占用（既有口径零回归）: %v", deps.ExpectedOccupied)
	}
}

func lifecyclePreflightDepsForTest(plan *model.OrderTargetPlan) PreflightDeps {
	// 复用引擎装配路径（方法级间接测；引擎实例仅需 db=nil 不可达路径）
	e := &Engine{}
	return e.preflightDeps(plan)
}

var _ = json.Marshal
var _ = context.Background

// ---- 建单闸（C2：实例在场/版本锁定/通道/同版拦截） ----

func lifecycleFixture(t *testing.T, db *repo.DB) (compID, hostID int64) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(1,'bb','bb','probe',strftime('%s','now')*1000)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "rhel-01", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	if _, err := db.UpsertInstanceForDeploy(1, hostID, "na", "mibui-bb.service", "", model.InstanceRunning, "/opt/mibui-testbed"); err != nil {
		t.Fatalf("种实例: %v", err)
	}
	return 1, hostID
}

func lifecycleResolved(t *testing.T, db *repo.DB, hostID int64) *ResolvedPlan {
	t.Helper()
	r, err := (&PlanResolver{DB: db}).ResolvePlan([]string{"bb"}, nil, nil, []int64{hostID})
	if err != nil {
		t.Fatalf("解析计划: %v", err)
	}
	return r
}

func TestValidateUpgradePlanGates(t *testing.T) {
	db := engineTestDB(t)
	compID, hostID := lifecycleFixture(t, db)
	hosts := []model.Host{{ID: hostID, Name: "rhel-01"}}
	requested := []string{"bb"}

	// 版本未落库（未钉版 + 版本库空集）
	resolved := lifecycleResolved(t, db, hostID)
	err := ValidateUpgradePlan(db, requested, hosts, resolved)
	ue, ok := err.(*UserError)
	if !ok || ue.Code != "version_not_landed" {
		t.Fatalf("版本库空集未钉版应 version_not_landed: %v", err)
	}

	// 版本已落库但未钉版 → version_required
	if _, err := db.ImportVersionWithAudit(compID, repo.ImportVersionInput{Version: "v0.26.0", ImageDigest: strings.Repeat("a", 64), Note: "t"}, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatalf("入库: %v", err)
	}
	resolved = lifecycleResolved(t, db, hostID)
	if err := ValidateUpgradePlan(db, requested, hosts, resolved); err == nil || !strings.Contains(err.Error(), "钉定目标锁定版本") {
		t.Fatalf("有库未钉版应 version_required: %v", err)
	}

	// 钉 digest_pending 版本 → version_not_locked
	pendID, err := db.ImportVersionWithAudit(compID, repo.ImportVersionInput{Version: "v0.30.0-pend", ImageDigest: strings.Repeat("b", 64), Note: "t"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("入库: %v", err)
	}
	if _, err := db.Exec(`UPDATE component_versions SET digest_pending=1 WHERE id=?`, pendID); err != nil {
		t.Fatalf("置 pending: %v", err)
	}
	resolved = lifecycleResolved(t, db, hostID)
	r2, err := (&PlanResolver{DB: db}).ResolvePlan([]string{"bb"}, map[string]int64{"bb": pendID}, nil, []int64{hostID})
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if err := ValidateUpgradePlan(db, requested, hosts, r2); err == nil || !strings.Contains(err.Error(), "未锁定制品摘要") {
		t.Fatalf("digest_pending 钉版应 version_not_locked: %v", err)
	}

	// 同版拦截（实例登记版本=目标版本；用锁定版本验同版闸）
	lockID, err := db.ImportVersionWithAudit(compID, repo.ImportVersionInput{Version: "v0.30.0", ImageDigest: strings.Repeat("e", 64), Note: "t"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("入库: %v", err)
	}
	if err := db.UpdateInstanceVersionForUpgrade(compID, hostID, lockID, "v0.30.0"); err != nil {
		t.Fatalf("实例版本回写: %v", err)
	}
	r3, err := (&PlanResolver{DB: db}).ResolvePlan([]string{"bb"}, map[string]int64{"bb": lockID}, nil, []int64{hostID})
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if err := ValidateUpgradePlan(db, requested, hosts, r3); err == nil || !strings.Contains(err.Error(), "升级必须换版") {
		t.Fatalf("同版升级应 version_unchanged: %v", err)
	}

	// ：docker 通道升级已点亮——docker 实例＋异版钉定过闸（不再
	// lifecycle_channel_not_supported）；同版闸对 docker 实例同口径生效。
	if _, err := db.Exec(`UPDATE component_instances SET container_name='mibui-bb', expected_version='' WHERE component_id=1`); err != nil {
		t.Fatalf("置容器名: %v", err)
	}
	if err := ValidateUpgradePlan(db, requested, hosts, r3); err != nil {
		t.Fatalf("docker 实例异版升级应过闸（ 点亮）: %v", err)
	}
	if _, err := db.Exec(`UPDATE component_instances SET expected_version='v0.30.0' WHERE component_id=1`); err != nil {
		t.Fatalf("置同版: %v", err)
	}
	if err := ValidateUpgradePlan(db, requested, hosts, r3); err == nil || !strings.Contains(err.Error(), "升级必须换版") {
		t.Fatalf("docker 实例同版升级应 version_unchanged: %v", err)
	}
	if _, err := db.Exec(`UPDATE component_instances SET expected_version='' WHERE component_id=1`); err != nil {
		t.Fatalf("复原版本: %v", err)
	}

	// 无实例 → no_instance
	if _, err := db.Exec(`DELETE FROM component_instances`); err != nil {
		t.Fatalf("清实例: %v", err)
	}
	if err := ValidateUpgradePlan(db, requested, hosts, r3); err == nil || !strings.Contains(err.Error(), "无既有实例") {
		t.Fatalf("无实例升级应 no_instance: %v", err)
	}
}

// TestValidateUpgradePlanUndeployedInstanceGate lifecycle 缺口清单 B1 回归锚点：
// 实例行在而 status=undeployed（卸载回写置态保留行，MarkInstanceUndeployed）→ 升级建单闸
// 必须拦（no_instance → API 422）——升级对象必须是已部署实例，行存在不等于已部署。
// 同源特性登记（行为不变断言）：卸载闸对 undeployed 行放行=合法对账态（重复卸载到达同口径、
// 幂等无害），登记不改行为。
func TestValidateUpgradePlanUndeployedInstanceGate(t *testing.T) {
	db := engineTestDB(t)
	compID, hostID := lifecycleFixture(t, db)
	// 前闸全过（锁定版钉定），只验 undeployed 实例闸
	vid, err := db.ImportVersionWithAudit(compID, repo.ImportVersionInput{Version: "v0.30.0", ImageDigest: strings.Repeat("d", 64), Note: "t"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("入库: %v", err)
	}
	r, err := (&PlanResolver{DB: db}).ResolvePlan([]string{"bb"}, map[string]int64{"bb": vid}, nil, []int64{hostID})
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	hosts := []model.Host{{ID: hostID, Name: "rhel-01"}}
	if _, err := db.MarkInstanceUndeployed(compID, hostID); err != nil {
		t.Fatalf("实例置 undeployed: %v", err)
	}
	err = ValidateUpgradePlan(db, []string{"bb"}, hosts, r)
	ue, ok := err.(*UserError)
	if !ok || ue.Code != "no_instance" {
		t.Fatalf("undeployed 实例行升级应 no_instance 拦截（B1）: %v", err)
	}
	if !strings.Contains(err.Error(), "已登记卸载") || !strings.Contains(err.Error(), "已部署实例") {
		t.Fatalf("拦截口径应显形注册语义（已登记卸载/已部署实例）: %v", err)
	}
	// 同源特性登记：卸载闸对 undeployed 行维持放行（合法对账态，不改行为）
	if err := ValidateUninstallPlan(db, []string{"bb"}, hosts, lifecycleResolved(t, db, hostID)); err != nil {
		t.Fatalf("undeployed 行卸载=合法对账态，应维持放行（登记口径不改行为）: %v", err)
	}
}

func TestValidateUpgradePlanHappyPath(t *testing.T) {
	db := engineTestDB(t)
	compID, hostID := lifecycleFixture(t, db)
	if _, err := db.ImportVersionWithAudit(compID, repo.ImportVersionInput{Version: "v0.27.0", ImageDigest: strings.Repeat("c", 64), Note: "t"}, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatalf("入库: %v", err)
	}
	vid, err := db.ImportVersionWithAudit(compID, repo.ImportVersionInput{Version: "v0.29.1", ImageDigest: strings.Repeat("d", 64), Note: "t"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("入库: %v", err)
	}
	r, err := (&PlanResolver{DB: db}).ResolvePlan([]string{"bb"}, map[string]int64{"bb": vid}, nil, []int64{hostID})
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if err := ValidateUpgradePlan(db, []string{"bb"}, []model.Host{{ID: hostID, Name: "rhel-01"}}, r); err != nil {
		t.Fatalf("合规升级单不应拦截: %v", err)
	}
}

func TestValidateUninstallPlanGates(t *testing.T) {
	db := engineTestDB(t)
	_, hostID := lifecycleFixture(t, db)
	resolved := lifecycleResolved(t, db, hostID)
	if err := ValidateUninstallPlan(db, []string{"bb"}, []model.Host{{ID: hostID, Name: "rhel-01"}}, resolved); err != nil {
		t.Fatalf("合规卸载单不应拦截: %v", err)
	}
	if _, err := db.Exec(`UPDATE component_instances SET container_name='mibui-bb'`); err != nil {
		t.Fatalf("置容器名: %v", err)
	}
	// 件4：docker 通道实例卸载已点亮——放行，且通道按实例登记判为 docker
	if err := ValidateUninstallPlan(db, []string{"bb"}, []model.Host{{ID: hostID, Name: "rhel-01"}}, resolved); err != nil {
		t.Fatalf("docker 实例卸载应放行（件4 点亮 compose down）: %v", err)
	}
	modes, err := UninstallChannelModes(db, []string{"bb"}, []model.Host{{ID: hostID, Name: "rhel-01"}}, resolved)
	if err != nil || modes["bb"] != model.DeployModeDocker {
		t.Fatalf("docker 实例卸载通道应为 docker: %v %v", modes, err)
	}
	if _, err := db.Exec(`DELETE FROM component_instances`); err != nil {
		t.Fatalf("清实例: %v", err)
	}
	if err := ValidateUninstallPlan(db, []string{"bb"}, []model.Host{{ID: hostID, Name: "rhel-01"}}, resolved); err == nil || !strings.Contains(err.Error(), "无既有实例") {
		t.Fatalf("无实例卸载应 no_instance: %v", err)
	}
}

// 生命周期键集：不自动补依赖（deps 在注册表但不在升级/卸载对象里）。
func TestLifecycleOrderKeysNoAutoAdd(t *testing.T) {
	db := engineTestDB(t)
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,depends_on,created_at) VALUES
	    (2,'dep','dep','probe','[]',strftime('%s','now')*1000),
	    (3,'app','app','probe','["dep"]',strftime('%s','now')*1000)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "u"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	resolved, err := (&PlanResolver{DB: db}).ResolvePlan([]string{"app"}, nil, nil, []int64{hostID})
	if err != nil {
		t.Fatalf("解析计划: %v", err)
	}
	if len(resolved.OrderKeys) != 2 || resolved.OrderKeys[0] != "dep" || resolved.OrderKeys[1] != "app" {
		t.Fatalf("解析应自动补依赖（install 语义不变）: %v", resolved.OrderKeys)
	}
	keys := LifecycleOrderKeys(resolved, []string{"app"})
	if len(keys) != 1 || keys[0] != "app" {
		t.Fatalf("生命周期键集应只含请求组件（不自动补依赖）: %v", keys)
	}
}

// ---- 执行链（C3：升级全链 / 判败恢复 / 卸载清场） ----

const (
	lcOldSHA = "1111111111111111111111111111111111111111111111111111111111111111"
	lcNewSHA = "2222222222222222222222222222222222222222222222222222222222222222"
)

// lifecycleExecFixture 组件+主机+实例+两版本+产物文件（升级/卸载执行链共用）。
func lifecycleExecFixture(t *testing.T, db *repo.DB) (compID, hostID, newVersionID int64, artPath string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,health_probe,ports,created_at) VALUES
	    (1,'bb','bb','probe','{"type":"http_endpoint","endpoint":"/-/healthy","verified":false}','[{"port":9115,"protocol":"http","exposure":"t"}]',strftime('%s','now')*1000)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "rhel-01", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	if _, err := db.UpsertInstanceForDeploy(1, hostID, "na", "mibui-bb.service", "", model.InstanceRunning, "/opt/mibui-testbed"); err != nil {
		t.Fatalf("种实例: %v", err)
	}
	if _, err := db.ImportVersionWithAudit(1, repo.ImportVersionInput{Version: "v0.26.0", ImageDigest: lcOldSHA, Note: "t"}, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatalf("入库旧版: %v", err)
	}
	newVersionID, err = db.ImportVersionWithAudit(1, repo.ImportVersionInput{Version: "v0.29.1", ImageDigest: lcNewSHA, Note: "t"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("入库新版: %v", err)
	}
	artPath = filepath.Join(t.TempDir(), "blackbox.tar.bin")
	if err := os.WriteFile(artPath, []byte("new-binary-bytes"), 0o644); err != nil {
		t.Fatalf("写产物: %v", err)
	}
	return 1, hostID, newVersionID, artPath
}

func lcSum(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

// waitForInstanceStatus 短轮询实例状态（引擎先落订单终态、后回写实例面——同 docker 链窗口口径）。
func waitForInstanceStatus(t *testing.T, db *repo.DB, hostID int64, want string) *model.ComponentInstance {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		inst, err := db.InstanceForDeployCheck(1, hostID)
		if err == nil && inst != nil && inst.Status == want {
			return inst
		}
		time.Sleep(20 * time.Millisecond)
	}
	inst, _ := db.InstanceForDeployCheck(1, hostID)
	return inst
}

// buildUpgradeOrder 建 execute 升级单（单组件单主机；产物+钉版齐备）。
func buildUpgradeOrder(t *testing.T, db *repo.DB, hostID, versionID int64, artPath string) int64 {
	t.Helper()
	b, _ := os.ReadFile(artPath)
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUpgrade, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{hostID},
		Artifacts: map[string]model.ArtifactRef{"bb": {Source: model.ArtifactSourceLocalFile,
			Path: artPath, SHA256: lcSum(b), SizeBytes: int64(len(b))}},
		Versions: map[string]model.OrderVersionPin{"bb": {VersionID: versionID, Version: "v0.29.1", ImageDigest: lcNewSHA}},
		Components: map[string]model.Component{"bb": {Key: "bb", ID: 1,
			HealthProbe: model.HealthProbe{Type: "http_endpoint", Endpoint: "/-/healthy"},
			Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}}},
	}
	targets, _ := json.Marshal(plan)
	hosts := []model.Host{{ID: hostID, Name: "rhel-01"}}
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeUpgrade, []string{"bb"}, hosts, nil))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeUpgrade, PlanHash: "lc-up-" + fmt.Sprint(time.Now().UnixNano()),
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "lc-test"},
	})
	if err != nil {
		t.Fatalf("建升级单: %v", err)
	}
	return id
}

// runWithScripted 用 scripted 通道把订单跑到终态。
func runWithScripted(t *testing.T, db *repo.DB, orderID int64, ch *scriptedChannel) string {
	t.Helper()
	e := NewEngine(db, nil, nil, nil, EngineConfig{})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return ch, func() {}, nil
	}
	e.Enqueue(orderID)
	return waitTerminal(t, db, orderID, 30*time.Second)
}

// TestUpgradeOrderExecutesHappyPath 升级全链（备份→停旧→换制→起新→探活→数据面抽验）：
// 终态 succeeded + 实例版本回写 + 新版二进制落位（PutFile 记录）。
func TestUpgradeOrderExecutesHappyPath(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, versionID, artPath := lifecycleExecFixture(t, db)
	newBytes, _ := os.ReadFile(artPath)
	ch := &scriptedChannel{}
	isActiveCalls := 0
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active"):
			isActiveCalls++
			switch isActiveCalls {
			case 1: // 停旧前在场
				return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
			case 2: // 停旧后
				return &sshx.RunResult{ExitCode: 3, Stdout: "inactive\n"}, nil
			default: // 起新后
				return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
			}
		case strings.HasPrefix(cmd, "/usr/bin/systemctl"):
			return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
		case strings.HasPrefix(cmd, "/bin/cp"):
			return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
		case strings.Contains(cmd, "-o /dev/null"): // 探活（health_probe 取 http_code）
			return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil
		case strings.HasPrefix(cmd, "/usr/bin/curl"): // 数据面抽验（样本体）
			return &sshx.RunResult{ExitCode: 0, Stdout: "# HELP blackbox_exporter_build_info x\nblackbox_exporter_build_info 1\n"}, nil
		}
		return nil, nil // 未脚本化命令回落 fakeChannel canned 预检
	}
	ch.hashFn = func(path string) string {
		if path == "/opt/mibui-testbed/bin/bb/component-binary" && ch.puts[path] != nil {
			return lcSum(newBytes)
		}
		if path == "/opt/mibui-testbed/bin/bb/component-binary.prev" {
			return lcOldSHA
		}
		if path == "/opt/mibui-testbed/bin/bb/component-binary" {
			return lcOldSHA
		}
		return ""
	}
	orderID := buildUpgradeOrder(t, db, hostID, versionID, artPath)
	st := runWithScripted(t, db, orderID, ch)
	if st != model.OrderSucceeded {
		o, _ := db.GetOrder(orderID)
		t.Fatalf("升级单应 succeeded，实得 %s（steps=%s）", st, string(o.Steps))
	}
	// 新版二进制落位 + 备份锚点命令在场
	if ch.puts["/opt/mibui-testbed/bin/bb/component-binary"] == nil {
		t.Fatalf("新版二进制未投递")
	}
	sawBackup := false
	for _, cmd := range ch.commands {
		if strings.HasPrefix(cmd, "/bin/cp -p /opt/mibui-testbed/bin/bb/component-binary ") &&
			strings.HasPrefix(strings.TrimPrefix(cmd, "/bin/cp -p /opt/mibui-testbed/bin/bb/component-binary "), "/opt/mibui-testbed/bin/bb/component-binary.prev") {
			sawBackup = true
		}
	}
	if !sawBackup {
		t.Fatalf("备份锚点命令缺失（恢复源必须先落）")
	}
	// 实例版本回写
	var inst *model.ComponentInstance
	var err error
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		inst, err = db.InstanceForDeployCheck(1, hostID)
		if err == nil && inst != nil && inst.ExpectedVersion == "v0.29.1" && inst.VersionID != nil && *inst.VersionID == versionID {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil || inst == nil {
		t.Fatalf("实例不可读: %v", err)
	}
	if inst.ExpectedVersion != "v0.29.1" || inst.VersionID == nil || *inst.VersionID != versionID {
		t.Fatalf("实例版本回写落空: %+v", inst)
	}
	// 三步终判最后三步逐位落 succeeded
	var steps model.OrderSteps
	o, _ := db.GetOrder(orderID)
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
	for _, s := range steps.Hosts[0].Steps {
		switch s.Stage {
		case model.StageStartStop, model.StageHealthCheck, model.StageDataVerify:
			if s.Status != model.StepSucceeded {
				t.Fatalf("终判步 %s 状态=%s want succeeded", s.Stage, s.Status)
			}
		}
	}
}

// TestUpgradeOrderRestoresOldBinaryOnStartFailure 判败恢复：起新判败 → 引擎内恢复旧版
// （回拷锚点+哈希对账+重起），失败步骤 Detail 带恢复回执，审计落 deploy_upgrade_restore，
// 订单终态 failed（不冒充成功；不经回滚端点）。
func TestUpgradeOrderRestoresOldBinaryOnStartFailure(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, versionID, artPath := lifecycleExecFixture(t, db)
	ch := &scriptedChannel{}
	isActiveCalls := 0
	startCalls := 0
	restored := false
	newBytes, _ := os.ReadFile(artPath)
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active"):
			isActiveCalls++
			switch {
			case isActiveCalls == 1: // 停旧前在场
				return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
			default: // 停旧后 inactive（恢复后重起判据走 is-active 二读，本脚本不再回 active 亦可过恢复留痕路径）
				return &sshx.RunResult{ExitCode: 3, Stdout: "inactive\n"}, nil
			}
		case strings.HasPrefix(cmd, "/usr/bin/systemctl start"):
			startCalls++
			if startCalls == 1 {
				return &sshx.RunResult{ExitCode: 1, Stderr: "Job failed\n"}, nil // 新版起失败
			}
			return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil // 恢复重起旧版
		case strings.HasPrefix(cmd, "/bin/cp -p /opt/mibui-testbed/bin/bb/component-binary.prev "):
			restored = true // 恢复回拷已发生：bin 哈希回落旧版
			return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
		case strings.HasPrefix(cmd, "/bin/cp"):
			return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
		case strings.HasPrefix(cmd, "/usr/bin/systemctl"):
			return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
		}
		return nil, nil // 未脚本化命令回落 fakeChannel canned 预检
	}
	ch.hashFn = func(path string) string {
		if path == "/opt/mibui-testbed/bin/bb/component-binary.prev" {
			return lcOldSHA
		}
		if path == "/opt/mibui-testbed/bin/bb/component-binary" {
			if restored {
				return lcOldSHA // 恢复后回位=旧版摘要
			}
			if ch.puts[path] != nil {
				return lcSum(newBytes) // 新版投递落地
			}
			return lcOldSHA // 投递前=旧版在场
		}
		return ""
	}
	orderID := buildUpgradeOrder(t, db, hostID, versionID, artPath)
	st := runWithScripted(t, db, orderID, ch)
	if st != model.OrderFailed {
		o, _ := db.GetOrder(orderID)
		t.Fatalf("起新判败应 failed，实得 %s（steps=%s）", st, string(o.Steps))
	}
	// 恢复动作在场：stop→cp 回拷→hash→start
	cpBack := false
	for _, cmd := range ch.commands {
		if cmd == "/bin/cp -p /opt/mibui-testbed/bin/bb/component-binary.prev /opt/mibui-testbed/bin/bb/component-binary" {
			cpBack = true
		}
	}
	if !cpBack {
		t.Fatalf("恢复回拷命令缺失: %v", ch.commands)
	}
	// 失败步骤 Detail 带恢复回执
	var steps model.OrderSteps
	o, _ := db.GetOrder(orderID)
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
	foundRestore := false
	for _, s := range steps.Hosts[0].Steps {
		if s.Status == model.StepFailed && s.Stage == model.StageStartStop && s.Detail != nil {
			var d map[string]any
			if json.Unmarshal(s.Detail, &d) == nil && d["restore"] == "attempted" {
				foundRestore = true
			}
		}
	}
	if !foundRestore {
		t.Fatalf("失败步骤未携恢复回执")
	}
	// 审计留痕
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='deploy_upgrade_restore'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("deploy_upgrade_restore 审计缺失: n=%d err=%v", n, err)
	}
}

// TestUninstallOrderCleansAndKeepsData 卸载全链：停服→删单元→清托管目录；数据目录默认保留；
// purge_data=true 才删。实例置 undeployed + 图节点与出入边移除。
func TestUninstallOrderCleansAndKeepsData(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	buildUninstall := func(purge bool, hash string) int64 {
		plan := model.OrderTargetPlan{
			OrderType: model.OrderTypeUninstall, ExecMode: model.ExecModeExec,
			ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{hostID},
			PurgeData: purge,
			Components: map[string]model.Component{"bb": {Key: "bb", ID: 1,
				HealthProbe: model.HealthProbe{Type: "http_endpoint"},
				Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}}},
		}
		targets, _ := json.Marshal(plan)
		hosts := []model.Host{{ID: hostID, Name: "rhel-01"}}
		steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeUninstall, []string{"bb"}, hosts, nil))
		id, _, err := db.CreateOrder(repo.CreateOrderParams{
			OrderType: model.OrderTypeUninstall, PlanHash: "lc-un-" + fmt.Sprint(time.Now().UnixNano()) + hash,
			Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "lc-test"},
		})
		if err != nil {
			t.Fatalf("建卸载单: %v", err)
		}
		return id
	}
	newCh := func() *scriptedChannel {
		ch := &scriptedChannel{}
		isActive := 0
		ch.runFn = func(cmd string) (*sshx.RunResult, error) {
			switch {
			case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active"):
				isActive++
				if isActive == 1 {
					return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
				}
				return &sshx.RunResult{ExitCode: 3, Stdout: "inactive\n"}, nil
			}
			return nil, nil // 未脚本化命令回落 fakeChannel canned 预检
		}
		return ch
	}

	// ① 默认保留数据目录
	ch := newCh()
	id := buildUninstall(false, "keep")
	if st := runWithScripted(t, db, id, ch); st != model.OrderSucceeded {
		o, _ := db.GetOrder(id)
		t.Fatalf("卸载单应 succeeded，实得 %s（%s）", st, string(o.Steps))
	}
	sawDataRM := false
	for _, cmd := range ch.commands {
		if strings.HasPrefix(cmd, "/usr/bin/rm -rf /opt/mibui-testbed/data/") {
			sawDataRM = true
		}
	}
	if sawDataRM {
		t.Fatalf("purge_data=false 不许删数据目录")
	}
	sawEtcRM := false
	for _, cmd := range ch.commands {
		if cmd == "/usr/bin/rm -rf /opt/mibui-testbed/etc/bb" {
			sawEtcRM = true
		}
	}
	if !sawEtcRM {
		t.Fatalf("托管目录 etc 未清")
	}
	// 回写在订单终态之后（docker 链同款窗口）——短轮询到位
	inst := waitForInstanceStatus(t, db, hostID, model.InstanceUndeployed)
	if inst == nil || inst.Status != model.InstanceUndeployed {
		t.Fatalf("实例应置 undeployed: %+v", inst)
	}

	// ② purge_data=true 连数据一并清
	ch2 := newCh()
	id2 := buildUninstall(true, "purge")
	if st := runWithScripted(t, db, id2, ch2); st != model.OrderSucceeded {
		t.Fatalf("purge 卸载单应 succeeded，实得 %s", st)
	}
	sawDataRM2 := false
	for _, cmd := range ch2.commands {
		if cmd == "/usr/bin/rm -rf /opt/mibui-testbed/data/bb" {
			sawDataRM2 = true
		}
	}
	if !sawDataRM2 {
		t.Fatalf("purge_data=true 应删数据目录")
	}
}

// ---- 修复条目 L1（lifecycle 线 2026-11-01）：存在性探测非零退出误判通道故障 ——

// TestBinaryBackupAbsentBinaryRefusesWithAnchorMessage 旧版二进制缺失应报「拒绝盲升级」语义，
// 不得误判为通道级故障（sshx.Run 对远端非零退出回传 (result, err) 双值；
// 原实现先判 err 使「缺失拒盲升级」分支不可达，报错文本错位）。
func TestBinaryBackupAbsentBinaryRefusesWithAnchorMessage(t *testing.T) {
	ch := &scriptedChannel{}
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		if strings.HasPrefix(cmd, "/usr/bin/test -f /opt/mibui-testbed/bin/bb/component-binary") {
			return &sshx.RunResult{ExitCode: 1}, &sshx.Error{Kind: sshx.ErrKindExit, Detail: "远端退出码 1"}
		}
		return nil, nil
	}
	e := &Engine{cfg: EngineConfig{DeployRoot: "/opt/mibui-testbed"}}
	hr := &model.HostRun{Steps: []model.OrderStep{{Seq: 1, ComponentKey: "bb", Stage: model.StageBinaryBackup}}}
	_, err := e.stepBinaryBackup(context.Background(), ch, hr, &hr.Steps[0])
	if err == nil {
		t.Fatalf("旧版二进制缺失应拒绝盲升级")
	}
	if !strings.Contains(err.Error(), "拒绝盲升级") {
		t.Fatalf("应报缺失语义而非通道故障: %v", err)
	}
}

// TestUnitRemoveAbsentUnitNotesAndContinues 单元文件缺席应跳过 disable/rm（如实注记），
// daemon-reload 照做、返回成功——缺席不得令整单失败（托管目录清理由 file_clean 承接；
// 原实现先判 err 使「缺席如实注记」分支不可达，缺席会误判整单失败）。
func TestUnitRemoveAbsentUnitNotesAndContinues(t *testing.T) {
	ch := &scriptedChannel{}
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/usr/bin/test -f /etc/systemd/system/mibui-bb.service"):
			return &sshx.RunResult{ExitCode: 1}, &sshx.Error{Kind: sshx.ErrKindExit, Detail: "远端退出码 1"}
		case strings.HasPrefix(cmd, "/usr/bin/systemctl"):
			return &sshx.RunResult{ExitCode: 0}, nil
		}
		return nil, nil
	}
	e := &Engine{wl: DefaultWhitelist()}
	detail, err := e.stepUnitRemove(context.Background(), ch, &model.OrderTargetPlan{}, &model.OrderStep{ComponentKey: "bb"})
	if err != nil {
		t.Fatalf("单元缺席应继续清场而非整单失败: %v", err)
	}
	if !strings.Contains(string(detail), "\"disabled\":false") || !strings.Contains(string(detail), "\"removed\":false") {
		t.Fatalf("回执应如实 disabled=false removed=false: %s", detail)
	}
	sawReload := false
	for _, c := range ch.commands {
		if strings.Contains(c, "daemon-reload") {
			sawReload = true
		}
	}
	if !sawReload {
		t.Fatalf("daemon-reload 应照做")
	}
}

// TestUninstallPurgeVariantDistinctPlanHash 修复条目 L2：purge_data=true 须产生不同计划哈希
// （否则 keep 变体在场后 purge 变体被幂等回放吞掉——order 8 重放实测暴露；
// 同升级单 artifacts 入哈希先例，extras 哈希视图机制）。
func TestUninstallPurgeVariantDistinctPlanHash(t *testing.T) {
	db := engineTestDB(t)
	lifecycleExecFixture(t, db)
	r := &PlanResolver{DB: db}
	base, err := r.ResolvePlan([]string{"bb"}, nil, nil, []int64{1})
	if err != nil {
		t.Fatalf("keep 变体解析: %v", err)
	}
	purge, err := r.ResolvePlan([]string{"bb"}, nil, nil, []int64{1}, map[string]any{"purge_data": true})
	if err != nil {
		t.Fatalf("purge 变体解析: %v", err)
	}
	if base.PlanHash == purge.PlanHash {
		t.Fatalf("purge_data=true 必须改变计划哈希（keep/purge 同哈希会被幂等回放吞掉 purge 变体）")
	}
}

// buildInstallOrder 建 execute 安装单（单组件单主机；产物+钉版齐备， 用）。
func buildInstallOrder(t *testing.T, db *repo.DB, hostID, versionID int64, artPath string) int64 {
	t.Helper()
	b, _ := os.ReadFile(artPath)
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{hostID},
		Artifacts: map[string]model.ArtifactRef{"bb": {Source: model.ArtifactSourceLocalFile,
			Path: artPath, SHA256: lcSum(b), SizeBytes: int64(len(b))}},
		Versions: map[string]model.OrderVersionPin{"bb": {VersionID: versionID, Version: "v0.29.1", ImageDigest: lcNewSHA}},
		Components: map[string]model.Component{"bb": {Key: "bb", ID: 1,
			HealthProbe: model.HealthProbe{Type: "http_endpoint", Endpoint: "/-/healthy"},
			Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}}},
	}
	targets, _ := json.Marshal(plan)
	hosts := []model.Host{{ID: hostID, Name: "rhel-01"}}
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeInstall, []string{"bb"}, hosts, nil))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: "lc-ins-" + fmt.Sprint(time.Now().UnixNano()),
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "lc-test"},
	})
	if err != nil {
		t.Fatalf("建安装单: %v", err)
	}
	return id
}

// TestInstallWritesBackInstanceVersion 安装成功回写必须落实例 version_id +
// expected_version（ 残余：此前只有升级面落、安装面恒空，版本登记漂移）。
func TestInstallWritesBackInstanceVersion(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, versionID, artPath := lifecycleExecFixture(t, db)
	newBytes, _ := os.ReadFile(artPath)
	// 前置实查：夹具实例行版本面为空——本件要补的正是这格。
	pre, err := db.InstanceForDeployCheck(1, hostID)
	if err != nil || pre == nil {
		t.Fatalf("夹具实例不可读: %v", err)
	}
	if pre.VersionID != nil || pre.ExpectedVersion != "" {
		t.Fatalf("夹具实例版本面应为空（前置形态）: %+v", pre)
	}
	ch := &scriptedChannel{}
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active"):
			// 安装链首个 is-active 即启动后复核（无停旧环节）——恒 active。
			return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
		case strings.HasPrefix(cmd, "/usr/bin/systemctl"):
			return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
		case strings.Contains(cmd, "-o /dev/null"):
			return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil
		case strings.HasPrefix(cmd, "/usr/bin/curl"):
			return &sshx.RunResult{ExitCode: 0, Stdout: "# HELP blackbox_exporter_build_info x\nblackbox_exporter_build_info 1\n"}, nil
		}
		return nil, nil
	}
	ch.hashFn = func(path string) string {
		if path == "/opt/mibui-testbed/bin/bb/component-binary" && ch.puts[path] != nil {
			return lcSum(newBytes)
		}
		return ""
	}
	orderID := buildInstallOrder(t, db, hostID, versionID, artPath)
	st := runWithScripted(t, db, orderID, ch)
	if st != model.OrderSucceeded {
		o, _ := db.GetOrder(orderID)
		t.Fatalf("安装单应 succeeded，实得 %s（steps=%s）", st, string(o.Steps))
	}
	inst, err := db.InstanceForDeployCheck(1, hostID)
	if err != nil || inst == nil {
		t.Fatalf("实例不可读: %v", err)
	}
	if inst.VersionID == nil || *inst.VersionID != versionID || inst.ExpectedVersion != "v0.29.1" {
		t.Fatalf("安装回写版本落空: version_id=%v expected=%q", inst.VersionID, inst.ExpectedVersion)
	}
}

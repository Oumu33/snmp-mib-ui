// retire_test.go —— 件4 卸载下线（一键退役）单测：默认保留数据、选择删除时清数据目录且审计写明、
// 实例与配置纳管销账、链路图投影不含已卸载实例、失败时不误销账、docker 通道 compose down、
// 退役预览口径、重装复位纳管。通道 scripted（零真实网络），库为临时库（migrations 真跑）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

const rtCfgPath = "/opt/mibui-testbed/etc/bb/config.yml"

// rtFixture lifecycleExecFixture（组件 bb#1 + 主机 + 实例）之上补：依赖组件 dep#2 实例、
// bb 的受管配置目标、链路图投影（host 节点 + bb/dep 两节点 + dep→bb 依赖边）。
func rtFixture(t *testing.T, db *repo.DB) (hostID, instID, targetID int64) {
	t.Helper()
	_, hostID, _, _ = lifecycleExecFixture(t, db)
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(2,'dep','dep','probe',strftime('%s','now')*1000)`); err != nil {
		t.Fatalf("种依赖组件: %v", err)
	}
	depInst, err := db.UpsertInstanceForDeploy(2, hostID, "na", "mibui-dep.service", "", model.InstanceRunning, "/opt/mibui-testbed")
	if err != nil {
		t.Fatalf("种依赖实例: %v", err)
	}
	inst, err := db.InstanceForDeployCheck(1, hostID)
	if err != nil || inst == nil {
		t.Fatalf("读实例: %v", err)
	}
	instID = inst.ID
	created, err := db.AutoManageConfigTargets(instID, []repo.AutoManageFile{{FilePath: rtCfgPath, Format: "yaml",
		Source: model.ConfigManagedSourceDeployLanded}}, nil, repo.AutoManageContext{Trigger: "deploy_writeback", Via: "wizard"})
	if err != nil || len(created) != 1 {
		t.Fatalf("种配置目标: %v %+v", err, created)
	}
	targetID = created[0].TargetID
	if err := db.UpsertGraphProjectionForDeploy(hostID, "rhel-01",
		[]repo.GraphProjectionInstance{{InstanceID: depInst, ComponentKey: "dep"}, {InstanceID: instID, ComponentKey: "bb"}},
		[]repo.GraphProjectionEdge{{FromKey: "dep", ToKey: "bb", Relation: "depends_on"}}); err != nil {
		t.Fatalf("种图投影: %v", err)
	}
	return hostID, instID, targetID
}

func rtUninstallOrder(t *testing.T, db *repo.DB, hostID int64, purge bool, modes map[string]string) int64 {
	t.Helper()
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUninstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{hostID},
		PurgeData: purge, DeployModes: modes,
		Components: map[string]model.Component{"bb": {Key: "bb", ID: 1,
			HealthProbe: model.HealthProbe{Type: "http_endpoint"},
			Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}}},
	}
	targets, _ := json.Marshal(plan)
	hosts := []model.Host{{ID: hostID, Name: "rhel-01"}}
	modeFor := func(k string) string { return ChannelFor(&plan, k) }
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeUninstall, []string{"bb"}, hosts, modeFor))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeUninstall, PlanHash: fmt.Sprintf("rt-%d-%v", time.Now().UnixNano(), purge),
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "rt-test"},
	})
	if err != nil {
		t.Fatalf("建卸载单: %v", err)
	}
	return id
}

// rtSystemdChannel systemd 卸载脚本：is-active 首读 active、之后 inactive；stopFail=true 时 stop 非零退出。
func rtSystemdChannel(stopFail bool) *scriptedChannel {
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
		case stopFail && strings.HasPrefix(cmd, "/usr/bin/systemctl stop"):
			return &sshx.RunResult{ExitCode: 1, Stderr: "Job failed\n"}, nil
		}
		return nil, nil
	}
	return ch
}

func rtAuditDetails(t *testing.T, db *repo.DB, action string) []string {
	t.Helper()
	rows, err := db.Query(`SELECT COALESCE(detail,'') FROM audit_log WHERE action=? ORDER BY id`, action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		out = append(out, d)
	}
	return out
}

func rtRetiredAt(t *testing.T, db *repo.DB, targetID int64) (bool, string) {
	t.Helper()
	var at *int64
	var reason string
	if err := db.QueryRow(`SELECT retired_at, retired_reason FROM config_targets WHERE id=?`, targetID).Scan(&at, &reason); err != nil {
		t.Fatalf("读目标 #%d（应保留不删）: %v", targetID, err)
	}
	return at != nil, reason
}

func rtGraphHasInstance(t *testing.T, db *repo.DB, instID int64) bool {
	t.Helper()
	nodes, err := db.ListNodes(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if n.RefID == fmt.Sprintf("component_instance:%d", instID) {
			return true
		}
	}
	return false
}

// TestRetireDefaultKeepsDataAndWritesOff 默认保留数据：不删 data/var；实例置 undeployed、配置目标退出纳管
// （行保留、配置管理清单不再显示）、链路图节点与出入边消失；销账审计写明「保留」。
func TestRetireDefaultKeepsDataAndWritesOff(t *testing.T) {
	db := engineTestDB(t)
	hostID, instID, targetID := rtFixture(t, db)
	if !rtGraphHasInstance(t, db, instID) {
		t.Fatalf("前置：图上应有 bb 节点")
	}
	ch := rtSystemdChannel(false)
	id := rtUninstallOrder(t, db, hostID, false, nil)
	if st := runWithScripted(t, db, id, ch); st != model.OrderSucceeded {
		o, _ := db.GetOrder(id)
		t.Fatalf("退役单应 succeeded，实得 %s（%s）", st, string(o.Steps))
	}
	for _, cmd := range ch.commands {
		if strings.HasPrefix(cmd, "/usr/bin/rm -rf /opt/mibui-testbed/data/") || strings.HasPrefix(cmd, "/usr/bin/rm -rf /opt/mibui-testbed/var/") {
			t.Fatalf("默认保留数据，不许删数据目录: %s", cmd)
		}
	}
	if inst := waitForInstanceStatus(t, db, hostID, model.InstanceUndeployed); inst == nil || inst.Status != model.InstanceUndeployed || inst.UnitName != "" {
		t.Fatalf("实例应置 undeployed 且承载单元清空: %+v", inst)
	}
	deadline := time.Now().Add(2 * time.Second)
	retired := false
	for time.Now().Before(deadline) && !retired {
		retired, _ = rtRetiredAt(t, db, targetID)
		time.Sleep(20 * time.Millisecond)
	}
	if !retired {
		t.Fatalf("配置目标应退出纳管（retired_at 非空，行保留）")
	}
	rows, err := db.ListConfigManagementRows()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.InstanceID == instID {
			t.Fatalf("配置管理清单不应再显示已退役实例: %+v", r)
		}
	}
	if rtGraphHasInstance(t, db, instID) {
		t.Fatalf("链路图不应再有已退役实例节点")
	}
	var edges int
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_edges e JOIN graph_nodes n ON n.id IN (e.src_node_id, e.dst_node_id) WHERE n.ref_id=?`,
		fmt.Sprintf("component_instance:%d", instID)).Scan(&edges); err != nil {
		t.Fatal(err)
	}
	if edges != 0 {
		t.Fatalf("已退役实例的关联边应一并消失，实得 %d", edges)
	}
	if len(rtAuditDetails(t, db, repo.AuditActionConfigTargetRetire)) != 1 {
		t.Fatalf("应落 1 条 config_target_retire 审计")
	}
	wo := rtAuditDetails(t, db, AuditActionUninstallWriteoff)
	if len(wo) != 1 || !strings.Contains(wo[0], "数据目录保留") {
		t.Fatalf("销账审计应写明数据目录保留: %v", wo)
	}
	if n := len(rtAuditDetails(t, db, AuditActionUninstallPurgeData)); n != 0 {
		t.Fatalf("保留数据不应落删数据审计: %d", n)
	}
}

// TestRetirePurgeDataCleansAndAudits 选择删除：data/var 两目录 rm -rf，审计逐条写明删掉的目录。
func TestRetirePurgeDataCleansAndAudits(t *testing.T) {
	db := engineTestDB(t)
	hostID, _, _ := rtFixture(t, db)
	ch := rtSystemdChannel(false)
	id := rtUninstallOrder(t, db, hostID, true, nil)
	if st := runWithScripted(t, db, id, ch); st != model.OrderSucceeded {
		t.Fatalf("删数据退役单应 succeeded，实得 %s", st)
	}
	saw := map[string]bool{}
	for _, cmd := range ch.commands {
		saw[cmd] = true
	}
	for _, want := range []string{"/usr/bin/rm -rf /opt/mibui-testbed/data/bb", "/usr/bin/rm -rf /opt/mibui-testbed/var/bb"} {
		if !saw[want] {
			t.Fatalf("选择删除应执行 %s", want)
		}
	}
	pd := rtAuditDetails(t, db, AuditActionUninstallPurgeData)
	if len(pd) != 1 || !strings.Contains(pd[0], "/opt/mibui-testbed/data/bb") || !strings.Contains(pd[0], "/opt/mibui-testbed/var/bb") {
		t.Fatalf("删数据审计应写明两个数据目录: %v", pd)
	}
	waitForInstanceStatus(t, db, hostID, model.InstanceUndeployed)
	deadline := time.Now().Add(2 * time.Second)
	var wo []string
	for time.Now().Before(deadline) && len(wo) == 0 {
		wo = rtAuditDetails(t, db, AuditActionUninstallWriteoff)
		time.Sleep(20 * time.Millisecond)
	}
	if len(wo) != 1 || !strings.Contains(wo[0], "二次确认删除") {
		t.Fatalf("销账审计应写明数据目录已删除: %v", wo)
	}
}

// TestRetireFailureDoesNotWriteOff 停服失败：订单 failed，实例仍 running、配置仍在管、图节点仍在（不误销账）。
func TestRetireFailureDoesNotWriteOff(t *testing.T) {
	db := engineTestDB(t)
	hostID, instID, targetID := rtFixture(t, db)
	ch := rtSystemdChannel(true)
	id := rtUninstallOrder(t, db, hostID, false, nil)
	if st := runWithScripted(t, db, id, ch); st != model.OrderFailed {
		t.Fatalf("停服失败应 failed，实得 %s", st)
	}
	time.Sleep(100 * time.Millisecond) // 回写窗口（成功路径在终态后回写；失败路径不应有任何回写）
	inst, err := db.InstanceForDeployCheck(1, hostID)
	if err != nil || inst == nil || inst.Status != model.InstanceRunning {
		t.Fatalf("失败台实例不应销登记: %+v %v", inst, err)
	}
	if retired, _ := rtRetiredAt(t, db, targetID); retired {
		t.Fatalf("失败台配置目标不应退出纳管")
	}
	if !rtGraphHasInstance(t, db, instID) {
		t.Fatalf("失败台图节点不应移除")
	}
	if n := len(rtAuditDetails(t, db, AuditActionUninstallWriteoff)); n != 0 {
		t.Fatalf("失败台不应落销账审计: %d", n)
	}
}

// TestGraphNodesExcludeUndeployedInstance 投影兜底：即便投影节点残留（其它写入面带回），已卸载实例节点也不出图。
func TestGraphNodesExcludeUndeployedInstance(t *testing.T) {
	db := engineTestDB(t)
	hostID, instID, _ := rtFixture(t, db)
	if !rtGraphHasInstance(t, db, instID) {
		t.Fatalf("在场实例节点应出图")
	}
	if _, err := db.MarkInstanceUndeployed(1, hostID); err != nil { // 只置态、不删投影：模拟残留
		t.Fatal(err)
	}
	if rtGraphHasInstance(t, db, instID) {
		t.Fatalf("已卸载实例节点不应出现在链路图节点集")
	}
	nodes, err := db.ListNodes([]string{"component_instance"})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 || nodes[0].Label != "dep" {
		t.Fatalf("按 kind 过滤时同样只剩在场实例 dep: %+v", nodes)
	}
}

// TestRetireDockerInstanceComposeDown docker 通道实例：compose down → 删 compose 目录 → 清托管目录，不碰 systemctl disable。
func TestRetireDockerInstanceComposeDown(t *testing.T) {
	db := engineTestDB(t)
	hostID, _, _ := rtFixture(t, db)
	if _, err := db.Exec(`UPDATE component_instances SET container_name='mibui-bb', unit_name='mibui-bb' WHERE component_id=1`); err != nil {
		t.Fatal(err)
	}
	ch := &scriptedChannel{}
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/usr/bin/docker compose"):
			return &sshx.RunResult{ExitCode: 0}, nil
		case strings.HasPrefix(cmd, "/usr/bin/docker inspect"):
			return &sshx.RunResult{ExitCode: 1, Stderr: "No such object"}, nil
		}
		return nil, nil
	}
	id := rtUninstallOrder(t, db, hostID, false, map[string]string{"bb": model.DeployModeDocker})
	if st := runWithScripted(t, db, id, ch); st != model.OrderSucceeded {
		o, _ := db.GetOrder(id)
		t.Fatalf("docker 退役单应 succeeded，实得 %s（%s）", st, string(o.Steps))
	}
	saw := map[string]bool{}
	for _, cmd := range ch.commands {
		saw[cmd] = true
		if strings.Contains(cmd, "systemctl disable") {
			t.Fatalf("docker 通道不应 systemctl disable: %s", cmd)
		}
	}
	for _, want := range []string{
		"/usr/bin/docker compose -p mibui-bb -f /opt/mibui-testbed/compose/bb/docker-compose.yml down",
		"/usr/bin/rm -rf /opt/mibui-testbed/compose/bb",
		"/usr/bin/rm -rf /opt/mibui-testbed/etc/bb",
	} {
		if !saw[want] {
			t.Fatalf("docker 退役缺命令 %s；实得 %v", want, ch.commands)
		}
	}
	inst := waitForInstanceStatus(t, db, hostID, model.InstanceUndeployed)
	if inst == nil || inst.Status != model.InstanceUndeployed || inst.ContainerName != "" {
		t.Fatalf("docker 实例应销登记（容器名清空）: %+v", inst)
	}
	steps := BuildOrderSteps(model.OrderTypeUninstall, []string{"bb"}, []model.Host{{ID: hostID}}, func(string) string { return model.DeployModeDocker })
	if steps.Hosts[0].Steps[1].Action != "docker_compose_down" || steps.Hosts[0].Steps[2].Action != "remove_compose_file" {
		t.Fatalf("docker 卸载动作名应随通道显形: %+v", steps.Hosts[0].Steps)
	}
}

// TestRetirePreviewScope 退役预览：将停服务 / 将删文件 / 数据目录 / 将退出纳管配置 / 图节点与边；已卸载即 blocked。
func TestRetirePreviewScope(t *testing.T) {
	db := engineTestDB(t)
	hostID, instID, targetID := rtFixture(t, db)
	e := NewEngine(db, nil, nil, nil, EngineConfig{})
	pv, err := e.ResolveRetirePreview(hostID, "bb")
	if err != nil {
		t.Fatal(err)
	}
	if pv.Blocked != "" || pv.InstanceID != instID || pv.Channel != model.DeployModeSystemd {
		t.Fatalf("预览基本面不符: %+v", pv)
	}
	if len(pv.Services) != 1 || pv.Services[0].Name != "mibui-bb.service" {
		t.Fatalf("将停服务应为 mibui-bb.service: %+v", pv.Services)
	}
	wantFiles := []string{"/etc/systemd/system/mibui-bb.service", "/opt/mibui-testbed/bin/bb", "/opt/mibui-testbed/etc/bb"}
	if strings.Join(pv.RemoveFiles, ",") != strings.Join(wantFiles, ",") {
		t.Fatalf("将删文件=%v want %v", pv.RemoveFiles, wantFiles)
	}
	if strings.Join(pv.DataDirs, ",") != "/opt/mibui-testbed/data/bb,/opt/mibui-testbed/var/bb" {
		t.Fatalf("数据目录=%v", pv.DataDirs)
	}
	if len(pv.ConfigTargets) != 1 || pv.ConfigTargets[0].TargetID != targetID {
		t.Fatalf("将退出纳管目标=%+v", pv.ConfigTargets)
	}
	if pv.Graph == nil || pv.Graph.EdgeCount != 1 {
		t.Fatalf("图节点与边（dep→bb 一条）: %+v", pv.Graph)
	}
	if _, err := db.MarkInstanceUndeployed(1, hostID); err != nil {
		t.Fatal(err)
	}
	pv, err = e.ResolveRetirePreview(hostID, "bb")
	if err != nil || pv.Blocked == "" {
		t.Fatalf("已卸载实例应 blocked: %+v %v", pv, err)
	}
	if _, err := e.ResolveRetirePreview(hostID, "nope"); err == nil {
		t.Fatalf("未知组件应报错")
	}
}

// TestRetiredTargetReactivatedOnReinstall 退役后重装同实例同文件：原退出行复位为在管，不重建新行，落复位审计。
func TestRetiredTargetReactivatedOnReinstall(t *testing.T) {
	db := engineTestDB(t)
	_, instID, targetID := rtFixture(t, db)
	if got, err := db.RetireConfigTargetsForInstance(instID, 99, "t", repo.AuditActor{Name: "t"}); err != nil || len(got) != 1 {
		t.Fatalf("退出纳管: %v %+v", err, got)
	}
	if got, _ := db.RetireConfigTargetsForInstance(instID, 99, "t", repo.AuditActor{Name: "t"}); len(got) != 0 {
		t.Fatalf("重复退出应幂等（不重复打标）: %+v", got)
	}
	created, err := db.AutoManageConfigTargets(instID, []repo.AutoManageFile{{FilePath: rtCfgPath, Format: "yaml",
		Source: model.ConfigManagedSourceDeployLanded}}, nil, repo.AutoManageContext{Trigger: "deploy_writeback", Via: "wizard"})
	if err != nil || len(created) != 1 || created[0].TargetID != targetID || !created[0].Reactivated {
		t.Fatalf("重装应复位原目标 #%d: %+v %v", targetID, created, err)
	}
	if retired, _ := rtRetiredAt(t, db, targetID); retired {
		t.Fatalf("复位后 retired_at 应清空")
	}
	if n := len(rtAuditDetails(t, db, repo.AuditActionConfigTargetReactivate)); n != 1 {
		t.Fatalf("应落 1 条复位审计: %d", n)
	}
}

var _ = context.Background

// configmanage_test.go —— 件1 部署完成自动纳管 + 存量补纳管单测（临时库真跑迁移，零网络零 SSH）：
// ① 三通道（向导 systemd / Docker / 集群逐节点单）同经 writeBackInstances 触发纳管，重复回写幂等；
// ② 候选口径：订单真落盘路径优先，无落盘回落注册表清单（README/example 剔除），纯旗标组件不建目标；
// ③ 补纳管只补缺：已在册不重建、已卸载与演示实例不纳管、二次执行零新建，汇总审计按触发口径落行。
package deploy

import (
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

const cmRoot = "/opt/mibui-testbed"

func cmComp(t *testing.T, db *repo.DB, id int64, key, files string) model.Component {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,config_files,created_at) VALUES(?,?,?,?,?,strftime('%s','now')*1000)`,
		id, key, key, "probe", files); err != nil {
		t.Fatalf("种组件 %s: %v", key, err)
	}
	c, err := db.GetComponentByKey(key)
	if err != nil || c == nil {
		t.Fatalf("读组件 %s: %v", key, err)
	}
	return *c
}

func cmHost(t *testing.T, db *repo.DB, name string) int64 {
	t.Helper()
	id, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: name, MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	return id
}

func cmTargets(t *testing.T, db *repo.DB, compID, hostID int64) []model.ConfigTarget {
	t.Helper()
	inst, err := db.InstanceForDeployCheck(compID, hostID)
	if err != nil || inst == nil {
		t.Fatalf("实例缺失（comp %d host %d）: %v", compID, hostID, err)
	}
	all, err := db.ListConfigTargets()
	if err != nil {
		t.Fatal(err)
	}
	out := []model.ConfigTarget{}
	for _, tg := range all {
		if tg.InstanceID != nil && *tg.InstanceID == inst.ID {
			out = append(out, tg)
		}
	}
	return out
}

func cmAuditCount(t *testing.T, db *repo.DB, action string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`, action).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAutoManageAfterDeployThreeChannels(t *testing.T) {
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{DeployRoot: cmRoot})
	vmagent := cmComp(t, db, 11, "vmagent", `[{"name":"prometheus.yml","format":"yaml"}]`)
	vmstorage := cmComp(t, db, 12, "vmstorage", `[]`)
	snmp := cmComp(t, db, 13, "snmp-exporter", `[{"name":"README.md","format":"text"},{"name":"snmp.yml","format":"yaml"},{"name":".env.gnmi.example","format":"example"}]`)
	h1, h2, h3 := cmHost(t, db, "wizard-host"), cmHost(t, db, "docker-host"), cmHost(t, db, "cluster-host")

	// ① 向导（systemd，携部署期配置：真落盘路径优先）
	wizard := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ResolvedKeys: []string{"vmagent"}, Components: map[string]model.Component{"vmagent": vmagent},
		Configs: map[string]model.ConfigPayloadRef{"vmagent": {ConfigVersionID: 999, FilePath: cmRoot + "/etc/vmagent/prometheus.yml"}}}
	o := &model.DeployOrder{ID: 7}
	for i := 0; i < 2; i++ { // 重复回写（续装/重部署）幂等
		e.writeBackInstances(o, wizard, &model.HostRun{HostID: h1, HostName: "wizard-host"})
	}
	ts := cmTargets(t, db, vmagent.ID, h1)
	if len(ts) != 1 || ts[0].FilePath != cmRoot+"/etc/vmagent/prometheus.yml" || ts[0].Format != "yaml" || ts[0].DriftStatus != model.DriftNeverDispatched {
		t.Fatalf("向导通道应按落盘路径纳管 1 个目标（never_dispatched）: %+v", ts)
	}

	// ② Docker 通道（无部署期配置：回落注册表，README/example 剔除）
	docker := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ResolvedKeys: []string{"snmp-exporter"}, Components: map[string]model.Component{"snmp-exporter": snmp},
		DeployModes: map[string]string{"snmp-exporter": model.DeployModeDocker}}
	e.writeBackInstances(&model.DeployOrder{ID: 8}, docker, &model.HostRun{HostID: h2, HostName: "docker-host"})
	e.writeBackInstances(&model.DeployOrder{ID: 8}, docker, &model.HostRun{HostID: h2, HostName: "docker-host"})
	ts = cmTargets(t, db, snmp.ID, h2)
	if len(ts) != 1 || ts[0].FilePath != "snmp.yml" {
		t.Fatalf("Docker 通道应按注册表纳管 snmp.yml 且剔除 README/example: %+v", ts)
	}

	// ③ 集群逐节点单（vmstorage 纯旗标无受管文件不建目标；同单 vmagent 照常纳管）
	cluster := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ResolvedKeys: []string{"vmstorage", "vmagent"},
		Components:   map[string]model.Component{"vmstorage": vmstorage, "vmagent": vmagent},
		Notes:        []string{"集群部署组 3（模板 t v1，档位 small，分片 1，副本因子 1）：本单=组内节点 1/1"}}
	e.writeBackInstances(&model.DeployOrder{ID: 9}, cluster, &model.HostRun{HostID: h3, HostName: "cluster-host"})
	if ts := cmTargets(t, db, vmstorage.ID, h3); len(ts) != 0 {
		t.Fatalf("纯旗标组件不应凭空建目标: %+v", ts)
	}
	if ts := cmTargets(t, db, vmagent.ID, h3); len(ts) != 1 || ts[0].FilePath != "prometheus.yml" {
		t.Fatalf("集群通道应触发纳管: %+v", ts)
	}

	// 审计：新建 3 个目标=3 行；detail 记通道与订单
	if n := cmAuditCount(t, db, model.AuditActionConfigTargetAutoManage); n != 3 {
		t.Fatalf("自动纳管审计=%d want 3（重复回写不重复记）", n)
	}
	rows, err := db.Query(`SELECT detail FROM audit_log WHERE action=? ORDER BY id`, model.AuditActionConfigTargetAutoManage)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	want := []struct {
		via   string
		order float64
	}{{"wizard", 7}, {"docker", 8}, {"cluster", 9}}
	i := 0
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		var d map[string]any
		_ = json.Unmarshal([]byte(raw), &d)
		if i < len(want) && (d["via"] != want[i].via || d["deploy_order_id"] != want[i].order || d["trigger"] != AutoManageTriggerDeploy) {
			t.Fatalf("第 %d 条纳管审计 detail 不符: %v", i+1, d)
		}
		i++
	}
}

func TestBackfillConfigTargetsOnlyFillsMissing(t *testing.T) {
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{DeployRoot: cmRoot})
	vmagent := cmComp(t, db, 11, "vmagent", `[{"name":"prometheus.yml","format":"yaml"}]`)
	snmp := cmComp(t, db, 13, "snmp-exporter", `[{"name":"README.md","format":"text"},{"name":"snmp.yml","format":"yaml"}]`)
	vmstorage := cmComp(t, db, 12, "vmstorage", `[]`)
	h1, h2, h3 := cmHost(t, db, "h1"), cmHost(t, db, "h2"), cmHost(t, db, "h3")

	// A：已有目标（配置生成链登记名形态）→ 不重建
	instA, _ := db.UpsertInstanceForDeploy(vmagent.ID, h1, "na", "mibui-vmagent.service", "", model.InstanceRunning, cmRoot)
	if _, err := db.EnsureConfigTarget(&instA, "component_instance", "prometheus.yml", "yaml"); err != nil {
		t.Fatal(err)
	}
	// B：缺目标，历史 install 订单在 h1 真落盘过 → 按落盘路径补
	if _, err := db.UpsertInstanceForDeploy(snmp.ID, h1, "na", "mibui-snmp-exporter.service", "", model.InstanceRunning, cmRoot); err != nil {
		t.Fatal(err)
	}
	targets, _ := json.Marshal(model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		Configs: map[string]model.ConfigPayloadRef{"snmp-exporter": {ConfigVersionID: 5, FilePath: cmRoot + "/etc/snmp-exporter/snmp.yml"}}})
	steps, _ := json.Marshal(model.OrderSteps{Hosts: []model.HostRun{{HostID: h1, Status: model.HostRunSucceeded, Steps: []model.OrderStep{}}}})
	if _, _, err := db.CreateOrder(repo.CreateOrderParams{OrderType: model.OrderTypeInstall, PlanHash: "cm-backfill-1",
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatal(err)
	}
	// C：纯旗标组件
	if _, err := db.UpsertInstanceForDeploy(vmstorage.ID, h1, "na", "mibui-vmstorage.service", "", model.InstanceRunning, cmRoot); err != nil {
		t.Fatal(err)
	}
	// D：已卸载
	if _, err := db.UpsertInstanceForDeploy(vmagent.ID, h2, "na", "mibui-vmagent.service", "", model.InstanceRunning, cmRoot); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MarkInstanceUndeployed(vmagent.ID, h2); err != nil {
		t.Fatal(err)
	}
	// E：演示数据实例
	if _, err := db.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,status,created_at,updated_at)
	    VALUES(?,?,?,?,?,1,1)`, vmagent.ID, h3, model.DemoLabelPrefix+"vmagent", "na", model.InstanceUnknown); err != nil {
		t.Fatal(err)
	}

	rep, err := e.BackfillConfigTargets(repo.AuditActor{Name: "system:startup"}, AutoManageTriggerStartup)
	if err != nil {
		t.Fatalf("补纳管: %v", err)
	}
	if rep.ScannedInstances != 5 || rep.CreatedTargets != 1 || rep.AlreadyManaged != 1 || rep.NoConfigFiles != 1 ||
		rep.SkippedUndeployed != 1 || rep.SkippedDemo != 1 || len(rep.Errors) != 0 {
		t.Fatalf("补纳管计数不符: %+v", rep)
	}
	if rep.Created[0].Source != model.ConfigManagedSourceDeployLanded || rep.Created[0].FilePath != cmRoot+"/etc/snmp-exporter/snmp.yml" {
		t.Fatalf("有落盘记录应按落盘路径补（不回落注册表）: %+v", rep.Created)
	}
	if ts := cmTargets(t, db, vmagent.ID, h1); len(ts) != 1 {
		t.Fatalf("已在册实例不应重建: %+v", ts)
	}
	if ts := cmTargets(t, db, vmagent.ID, h2); len(ts) != 0 {
		t.Fatalf("已卸载实例不应纳管: %+v", ts)
	}
	if n := cmAuditCount(t, db, model.AuditActionConfigTargetBackfill); n != 1 {
		t.Fatalf("启动补纳管有新建应记 1 条汇总审计: %d", n)
	}

	// 二次启动：零新建、不记汇总审计
	rep2, err := e.BackfillConfigTargets(repo.AuditActor{Name: "system:startup"}, AutoManageTriggerStartup)
	if err != nil || rep2.CreatedTargets != 0 || rep2.AlreadyManaged != 2 {
		t.Fatalf("二次补纳管应零新建: %v %+v", err, rep2)
	}
	if n := cmAuditCount(t, db, model.AuditActionConfigTargetBackfill); n != 1 {
		t.Fatalf("启动补纳管零新建不应记汇总审计: %d", n)
	}
	// 手动触发：零新建也必记
	uid := int64(1)
	if _, err := e.BackfillConfigTargets(repo.AuditActor{ID: &uid, Name: "alice"}, AutoManageTriggerManual); err != nil {
		t.Fatal(err)
	}
	if n := cmAuditCount(t, db, model.AuditActionConfigTargetBackfill); n != 2 {
		t.Fatalf("手动补纳管必记汇总审计: %d", n)
	}
	if n := cmAuditCount(t, db, model.AuditActionConfigTargetAutoManage); n != 1 {
		t.Fatalf("逐目标纳管审计=%d want 1", n)
	}
}

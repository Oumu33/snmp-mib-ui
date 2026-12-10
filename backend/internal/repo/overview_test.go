// overview_test.go —— 件3 平台总览数据层单测（零网络，临时库 + 真迁移）：
// 各计数与分布来自真实行、无健康合成记录记 unknown 不记 ok、grey 归 unknown、演示数据单列不混入、
// 已卸载实例/软删主机不计、最近部署与最近异常排序与上限。
package repo

import (
	"fmt"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func ovInsertHost(t *testing.T, db *DB, name, docker string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO hosts(name,mgmt_ip,status,docker_state,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
		name, "10.9.0.1", model.HostUnknown, docker, now(), now())
	if err != nil {
		t.Fatalf("种主机 %s: %v", name, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func ovInsertComponent(t *testing.T, db *DB, key string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO components(key,name,category,created_at) VALUES(?,?,?,?)`, key, key, "probe", now())
	if err != nil {
		t.Fatalf("种组件 %s: %v", key, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func ovInsertInstance(t *testing.T, db *DB, compID, hostID int64, name, status string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO component_instances(component_id,host_id,name,status,created_at,updated_at) VALUES(?,?,?,?,?,?)`,
		compID, hostID, name, status, now(), now())
	if err != nil {
		t.Fatalf("种实例 %s: %v", name, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func ovInsertDevice(t *testing.T, db *DB, name string) int64 {
	t.Helper()
	// mgmt_ip 有部分唯一索引（未删设备内唯一）：夹具以名称作地址保证唯一
	res, err := db.Exec(`INSERT INTO devices(name,mgmt_ip,created_at,updated_at) VALUES(?,?,?,?)`, name, "ip-"+name, now(), now())
	if err != nil {
		t.Fatalf("种设备 %s: %v", name, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func ovHealth(t *testing.T, db *DB, nodeID, state string, at int64) {
	t.Helper()
	if err := db.WriteHealthObservations([]HealthObsWrite{{NodeKind: "graph_node", NodeID: nodeID,
		State: state, Sources: "{}", Basis: "{}", ComputedAt: at}}); err != nil {
		t.Fatalf("落健康 %s: %v", nodeID, err)
	}
}

func ovExec(t *testing.T, db *DB, q string, args ...any) {
	t.Helper()
	if _, err := db.Exec(q, args...); err != nil {
		t.Fatalf("执行 %s: %v", q, err)
	}
}

func TestOverviewHealthAddUnknownNotOK(t *testing.T) {
	var h OverviewHealth
	h.add(nil)
	h.add(&model.HealthObservation{State: model.HealthGrey, ComputedAt: 5})
	h.add(&model.HealthObservation{State: model.HealthUnknown, ComputedAt: 7})
	h.add(&model.HealthObservation{State: "something_else", ComputedAt: 3})
	if h.OK != 0 || h.Unknown != 4 || h.Grey != 1 || h.NoRecord != 1 {
		t.Fatalf("无记录/grey/unknown/未知值一律记 unknown、不记 ok: %+v", h)
	}
	h.add(&model.HealthObservation{State: model.HealthOK, ComputedAt: 9})
	h.add(&model.HealthObservation{State: model.HealthWarn, ComputedAt: 2})
	h.add(&model.HealthObservation{State: model.HealthDown, ComputedAt: 1})
	if h.OK != 1 || h.Warn != 1 || h.Down != 1 || h.ComputedAt == nil || *h.ComputedAt != 9 {
		t.Fatalf("四态计数/最新合成时刻不符: %+v", h)
	}
}

func TestOverviewBlocksCountRealRowsAndSeparateDemo(t *testing.T) {
	db := openTestDB(t)
	h1 := ovInsertHost(t, db, "ov-host-1", "installed")
	h2 := ovInsertHost(t, db, "ov-host-2", "unknown")
	hDemo := ovInsertHost(t, db, model.DemoLabelPrefix+"ov-demo-host", "installed")
	hGone := ovInsertHost(t, db, "ov-host-retired", "installed")
	ovExec(t, db, `UPDATE hosts SET deleted_at=? WHERE id=?`, now(), hGone)

	// Agent：h1 在线（刚心跳）、h2 无记录=未装、演示主机在线只进 demo
	ovExec(t, db, `INSERT INTO agents(host_id,status,last_seen_at,created_at,updated_at) VALUES(?,?,?,?,?)`, h1, model.AgentOnline, now(), now(), now())
	ovExec(t, db, `INSERT INTO agents(host_id,status,last_seen_at,created_at,updated_at) VALUES(?,?,?,?,?)`, hDemo, model.AgentOnline, now(), now(), now())

	compA := ovInsertComponent(t, db, "vmagent")
	compB := ovInsertComponent(t, db, "victoria-metrics")
	ovInsertComponent(t, db, "grafana") // 注册未部署
	instA := ovInsertInstance(t, db, compA, h1, "mibui-vmagent", model.InstanceRunning)
	instB := ovInsertInstance(t, db, compB, h1, "mibui-vm", model.InstanceDeploying)
	instDemo := ovInsertInstance(t, db, compA, hDemo, model.DemoLabelPrefix+"vmagent", model.InstanceUnknown)
	ovInsertInstance(t, db, compB, h2, "mibui-vm-undeployed", model.InstanceUndeployed)
	ovInsertInstance(t, db, compB, hGone, "mibui-vm-on-retired", model.InstanceRunning)

	devA := ovInsertDevice(t, db, "ov-switch-a")
	ovInsertDevice(t, db, "ov-switch-b")
	devDemo := ovInsertDevice(t, db, model.DemoLabelPrefix+"ov-switch")
	ovExec(t, db, `INSERT INTO device_probe_states(device_id,method,last_probe_at,last_result,updated_at) VALUES(?,?,?,?,?)`,
		devA, "snmp", now(), "ok", now())
	ovExec(t, db, `INSERT INTO device_probe_states(device_id,method,last_probe_at,last_result,updated_at) VALUES(?,?,?,?,?)`,
		devDemo, "snmp", now(), "ok", now())

	ovExec(t, db, `INSERT INTO config_targets(instance_id,carrier,file_path,format,drift_status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		instA, "component_instance", "/etc/a.yml", "yaml", model.DriftDrifted, now(), now())
	ovExec(t, db, `INSERT INTO config_targets(instance_id,carrier,file_path,format,drift_status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		instB, "component_instance", "/etc/b.yml", "yaml", model.DriftNeverDispatched, now(), now())
	ovExec(t, db, `INSERT INTO config_targets(instance_id,carrier,file_path,format,drift_status,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		instDemo, "component_instance", "/etc/demo.yml", "yaml", model.DriftInSync, now(), now())

	// 健康：h1 ok、h2 无记录；instA warn、instB 无记录；演示实例 ok（不得进真实分布）；devA down、devB 无记录
	ovHealth(t, db, "host:"+itoa64(h1), model.HealthOK, 1000)
	ovHealth(t, db, "host:"+itoa64(hDemo), model.HealthOK, 1000)
	ovHealth(t, db, "component_instance:"+itoa64(instA), model.HealthWarn, 1000)
	ovHealth(t, db, "component_instance:"+itoa64(instDemo), model.HealthOK, 1000)
	ovHealth(t, db, "device:"+itoa64(devA), model.HealthDown, 1000)
	ovHealth(t, db, "device:"+itoa64(devDemo), model.HealthOK, 1000)

	idx, err := db.OverviewHealthIndex()
	if err != nil {
		t.Fatalf("健康索引: %v", err)
	}

	hosts, err := db.OverviewHosts(idx)
	if err != nil {
		t.Fatalf("主机块: %v", err)
	}
	if hosts.Total != 2 || hosts.Demo != 1 {
		t.Fatalf("主机真实 2 台（软删不计）、演示 1 台单列: %+v", hosts)
	}
	if hosts.Health == nil || hosts.Health.OK != 1 || hosts.Health.Unknown != 1 || hosts.Health.NoRecord != 1 {
		t.Fatalf("主机健康：h1 ok、h2 无记录记 unknown: %+v", hosts.Health)
	}
	if hosts.Docker["installed"] != 1 || hosts.Docker["unknown"] != 1 {
		t.Fatalf("Docker 分布取 docker_state 原值（演示/软删不计）: %+v", hosts.Docker)
	}

	agents, err := db.OverviewAgents(hosts.HostIDs, hosts.DemoHostIDs)
	if err != nil {
		t.Fatalf("Agent 块: %v", err)
	}
	if agents.Total != 2 || agents.Online != 1 || agents.NotInstalled != 1 || agents.Demo != 1 || agents.Offline != 0 {
		t.Fatalf("Agent：在线 1、未装 1、演示 1 单列: %+v", agents)
	}

	comps, err := db.OverviewComponents(idx)
	if err != nil {
		t.Fatalf("组件块: %v", err)
	}
	if comps.Registered != 3 || comps.Instances != 2 || comps.DemoInstances != 1 {
		t.Fatalf("注册 3、实例 2（已卸载/软删主机不计）、演示 1: %+v", comps)
	}
	if comps.Status[model.InstanceRunning] != 1 || comps.Status[model.InstanceDeploying] != 1 {
		t.Fatalf("实例状态取原值: %+v", comps.Status)
	}
	if comps.Health.OK != 0 || comps.Health.Warn != 1 || comps.Health.Unknown != 1 {
		t.Fatalf("实例健康：warn 1 + 无记录 unknown 1，演示 ok 不混入: %+v", comps.Health)
	}

	devs, err := db.OverviewDevices(idx)
	if err != nil {
		t.Fatalf("设备块: %v", err)
	}
	if devs.Total != 2 || devs.Demo != 1 || devs.Probe["ok"] != 1 || devs.Probe[OverviewProbeNever] != 1 {
		t.Fatalf("设备 2（演示单列）、探活 ok 1 + 未探活 1: %+v", devs)
	}
	if devs.Health.Down != 1 || devs.Health.Unknown != 1 || devs.Health.OK != 0 {
		t.Fatalf("设备健康 down 1 + unknown 1，演示 ok 不混入: %+v", devs.Health)
	}

	cfg, err := db.OverviewConfigDrift()
	if err != nil {
		t.Fatalf("漂移块: %v", err)
	}
	if cfg.Total != 2 || cfg.Demo != 1 || cfg.Drift[model.DriftDrifted] != 1 || cfg.Drift[model.DriftNeverDispatched] != 1 || cfg.Drift[model.DriftInSync] != 0 {
		t.Fatalf("漂移取 drift_status 原值、演示单列: %+v", cfg)
	}
}

func TestOverviewHealthIndexEmptyMeansAllUnknown(t *testing.T) {
	db := openTestDB(t)
	ovInsertHost(t, db, "ov-only", "unknown")
	idx, err := db.OverviewHealthIndex()
	if err != nil {
		t.Fatalf("健康索引: %v", err)
	}
	hosts, err := db.OverviewHosts(idx)
	if err != nil {
		t.Fatal(err)
	}
	if hosts.Health == nil || hosts.Health.OK != 0 || hosts.Health.Unknown != 1 || hosts.Health.ComputedAt != nil {
		t.Fatalf("无合成记录应全 unknown 且无合成时刻: %+v", hosts.Health)
	}
	// 健康索引不可用（nil）：health 子块为空，计数照出
	hosts, err = db.OverviewHosts(nil)
	if err != nil || hosts.Health != nil || hosts.Total != 1 {
		t.Fatalf("健康不可用时 health=nil、计数照出: %v %+v", err, hosts)
	}
}

func TestOverviewRecentOrdersSortLimitAndDemo(t *testing.T) {
	db := openTestDB(t)
	h := ovInsertHost(t, db, "ov-deploy-host", "installed")
	hDemo := ovInsertHost(t, db, model.DemoLabelPrefix+"ov-deploy-demo", "installed")
	for i := 1; i <= 5; i++ {
		target := fmt.Sprintf(`{"host_ids":[%d],"component_keys":["vmagent"]}`, h)
		if i == 4 {
			target = fmt.Sprintf(`{"host_ids":[%d],"component_keys":["vmagent"]}`, hDemo)
		}
		ovExec(t, db, `INSERT INTO deploy_orders(order_type,plan_hash,status,targets,created_at) VALUES(?,?,?,?,?)`,
			"install", fmt.Sprintf("ov-plan-%d", i), "succeeded", target, int64(1000*i))
	}
	items, latest, err := db.OverviewRecentOrders(3)
	if err != nil {
		t.Fatalf("最近部署: %v", err)
	}
	if len(items) != 3 {
		t.Fatalf("上限 3，实得 %d", len(items))
	}
	if items[0].CreatedAt != 5000 || items[1].CreatedAt != 4000 || items[2].CreatedAt != 3000 {
		t.Fatalf("应按 created_at 倒序: %+v", items)
	}
	if latest != 5000 {
		t.Fatalf("data_time 应取最新订单时刻 5000，实得 %d", latest)
	}
	if len(items[0].HostNames) != 1 || items[0].HostNames[0] != "ov-deploy-host" || items[0].Demo {
		t.Fatalf("主机名取档案、真实单不打演示: %+v", items[0])
	}
	if !items[1].Demo {
		t.Fatalf("目标为演示主机的订单应打 demo: %+v", items[1])
	}
	empty, latest0, err := openTestDB(t).OverviewRecentOrders(10)
	if err != nil || len(empty) != 0 || empty == nil || latest0 != 0 {
		t.Fatalf("空表应 [] 且无数据时刻: %v %+v %d", err, empty, latest0)
	}
}

func TestOverviewAnomaliesSourcesSortLimit(t *testing.T) {
	db := openTestDB(t)
	for _, ev := range []PlatformEvent{
		{Kind: "health_synthesis_round", Severity: "info", Title: "info 不算异常", CreatedAt: 9000},
		{Kind: "deploy_failed", Severity: "error", Title: "部署失败", Source: "deploy", CreatedAt: 3000},
		{Kind: "health_red", Severity: "warn", Title: "健康转红", Source: "health", CreatedAt: 5000},
	} {
		if _, err := db.InsertPlatformEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	ovExec(t, db, `INSERT INTO tasks(kind,title,status,error_class,error_msg,finished_at,created_at) VALUES(?,?,?,?,?,?,?)`,
		"deploy", "部署任务 A", model.TaskStatusFailed, "ssh", "连接超时", 4000, 100)
	ovExec(t, db, `INSERT INTO tasks(kind,title,status,finished_at,created_at) VALUES(?,?,?,?,?)`,
		"deploy", "部署任务 B", model.TaskStatusSucceeded, 8000, 100)
	ovExec(t, db, `INSERT INTO tasks(kind,title,status,finished_at,created_at) VALUES(?,?,?,?,?)`,
		"device_batch", "批量 C", model.TaskStatusPartial, 6000, 100)

	evs, err := db.OverviewRecentEventAnomalies(10)
	if err != nil || len(evs) != 2 {
		t.Fatalf("只取 error/warn 事件 2 条: %v %+v", err, evs)
	}
	tasks, err := db.OverviewRecentTaskAnomalies(10)
	if err != nil || len(tasks) != 2 {
		t.Fatalf("只取失败/部分成功任务 2 条: %v %+v", err, tasks)
	}
	merged := MergeOverviewAnomalies(evs, tasks, 3)
	if len(merged) != 3 {
		t.Fatalf("合并后上限 3，实得 %d", len(merged))
	}
	if merged[0].At != 6000 || merged[0].Source != "task" || merged[0].Severity != "warn" {
		t.Fatalf("首条应为 6000 部分成功任务(warn): %+v", merged[0])
	}
	if merged[1].At != 5000 || merged[1].Source != "event" {
		t.Fatalf("次条应为 5000 健康事件: %+v", merged[1])
	}
	if merged[2].At != 4000 || merged[2].Severity != "error" || merged[2].TaskID == nil || merged[2].Detail != "ssh：连接超时" {
		t.Fatalf("第三条应为 4000 失败任务（可跳任务详情、带错误摘要）: %+v", merged[2])
	}
	// 同刻：error 先于 warn
	same := MergeOverviewAnomalies(
		[]OverviewAnomaly{{Source: "event", ID: 1, Severity: "warn", At: 10}},
		[]OverviewAnomaly{{Source: "task", ID: 2, Severity: "error", At: 10}}, 10)
	if same[0].Severity != "error" {
		t.Fatalf("同刻 error 应排前: %+v", same)
	}
}

func TestOverviewEventLinksDeployOrderTask(t *testing.T) {
	db := openTestDB(t)
	ovExec(t, db, `INSERT INTO tasks(id,kind,title,status,created_at) VALUES(?,?,?,?,?)`, 77, "deploy", "t", model.TaskStatusFailed, 100)
	ovExec(t, db, `INSERT INTO deploy_orders(id,task_id,order_type,plan_hash,status,created_at) VALUES(?,?,?,?,?,?)`, 9, 77, "install", "ov-link", "failed", 100)
	ref := int64(9)
	if _, err := db.InsertPlatformEvent(PlatformEvent{Kind: "deploy_failed", Severity: "error", Title: "部署失败",
		RefType: "deploy_order", RefID: &ref, CreatedAt: 200}); err != nil {
		t.Fatal(err)
	}
	evs, err := db.OverviewRecentEventAnomalies(5)
	if err != nil || len(evs) != 1 || evs[0].TaskID == nil || *evs[0].TaskID != 77 || evs[0].RefID == nil || *evs[0].RefID != 9 {
		t.Fatalf("部署失败事件应带关联订单的任务 id 供跳转: %v %+v", err, evs)
	}
}

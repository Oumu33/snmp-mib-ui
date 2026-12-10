// endpoints_test.go —— 端点指向数据访问与解析单测（endpoints 线）。
// 钉死三件事：粒度优先级（部署级>主机级）、软删恢复派生（nil）、审计行落库（endpoint_set/clear）。
package repo

import (
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func seedHostAndVMInstance(t *testing.T, db *DB, mgmtIP string) (hostID, instID int64) {
	t.Helper()
	hostID, err := db.CreateHostWithAudit(HostWriteParams{Name: "ep-host", MgmtIP: mgmtIP, SSHPort: 22, AgentExpected: 0}, AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}
	// 组件注册表行（FK 依赖）——与 seed victoria-metrics 同键，端口 8428/http；已存在则复用
	var compID int64
	err = db.QueryRow(`SELECT id FROM components WHERE key='victoria-metrics'`).Scan(&compID)
	if err != nil {
		res, ierr := db.Exec(`INSERT INTO components(key,name,display_name,role,origin,optional,tier,category,health_probe,ports,effect_mode,created_at)
		    VALUES('victoria-metrics','victoria-metrics','VictoriaMetrics','tsdb','seed',0,'core','storage',
		    '{"type":"http_endpoint","port":"8428"}','[{"port":8428,"protocol":"http","exposure":"host"}]','restart',?)`, now())
		if ierr != nil {
			t.Fatalf("seed component: %v", ierr)
		}
		compID, _ = res.LastInsertId()
	}
	// 实例行裸 INSERT（不经 UpsertInstanceForDeploy——该签名归部署线所有，端点测试与其解耦）
	ts := now()
	res, ierr := db.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	    VALUES(?,?,?,?,?,?,?,?)`, compID, hostID, "mibui-victoria-metrics", model.DataModePull,
		"mibui-victoria-metrics.service", model.InstanceRunning, ts, ts)
	if ierr != nil {
		t.Fatalf("seed instance: %v", ierr)
	}
	instID, _ = res.LastInsertId()
	return hostID, instID
}

func TestEndpointPointingPriorityAndClear(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	hostID, instID := seedHostAndVMInstance(t, db, "192.0.2.120")

	// 无覆盖 → nil（消费面走派生默认）
	if p, err := db.OverrideForInstance(hostID, instID, "victoria-metrics"); err != nil || p != nil {
		t.Fatalf("无覆盖应返回 nil: %v %+v", err, p)
	}

	// 主机级覆盖
	hp, created, err := db.SetEndpointPointing(SetEndpointPointingParams{
		HostID: hostID, ComponentKey: "victoria-metrics", Endpoint: "192.0.2.143:18428",
		Precheck: []byte(`{"reachable":true}`), Actor: actor,
	})
	if err != nil || !created || hp == nil || hp.Endpoint != "192.0.2.143:18428" {
		t.Fatalf("set host-level: created=%v err=%v row=%+v", created, err, hp)
	}
	p, err := db.OverrideForInstance(hostID, instID, "victoria-metrics")
	if err != nil || p == nil || p.Endpoint != "192.0.2.143:18428" || p.InstanceID != nil {
		t.Fatalf("主机级覆盖应命中: %v %+v", err, p)
	}

	// 部署级覆盖压过主机级
	ip := instID
	if _, _, err := db.SetEndpointPointing(SetEndpointPointingParams{
		HostID: hostID, InstanceID: &ip, ComponentKey: "victoria-metrics", Endpoint: "10.9.9.9:9999", Actor: actor,
	}); err != nil {
		t.Fatalf("set deploy-level: %v", err)
	}
	p, err = db.OverrideForInstance(hostID, instID, "victoria-metrics")
	if err != nil || p == nil || p.Endpoint != "10.9.9.9:9999" || p.InstanceID == nil || *p.InstanceID != instID {
		t.Fatalf("部署级覆盖应压过主机级: %v %+v", err, p)
	}

	// 改值（同作用域 Upsert 不新建行）：主机级仍在但值更新
	hp2, created2, err := db.SetEndpointPointing(SetEndpointPointingParams{
		HostID: hostID, ComponentKey: "victoria-metrics", Endpoint: "192.0.2.143:28428", Actor: actor,
	})
	if err != nil || created2 || hp2 == nil || hp2.Endpoint != "192.0.2.143:28428" || hp2.ID != hp.ID {
		t.Fatalf("同作用域改值应更新原行: created=%v err=%v row=%+v", created2, err, hp2)
	}

	// 清部署级 → 回落主机级；清主机级 → 回落 nil（派生默认）
	if _, err := db.ClearEndpointPointing(p.ID, actor); err != nil {
		t.Fatalf("clear deploy-level: %v", err)
	}
	p, err = db.OverrideForInstance(hostID, instID, "victoria-metrics")
	if err != nil || p == nil || p.Endpoint != "192.0.2.143:28428" {
		t.Fatalf("清部署级后应回落主机级: %v %+v", err, p)
	}
	if _, err := db.ClearEndpointPointing(hp2.ID, actor); err != nil {
		t.Fatalf("clear host-level: %v", err)
	}
	if p, err = db.OverrideForInstance(hostID, instID, "victoria-metrics"); err != nil || p != nil {
		t.Fatalf("清主机级后应回落派生默认(nil): %v %+v", err, p)
	}
	auditActions(t, db, model.AuditTargetEndpointPoint, []string{model.AuditActionEndpointSet, model.AuditActionEndpointClear})

	// 清单不含软删行
	live, err := db.ListEndpointPointings()
	if err != nil || len(live) != 0 {
		t.Fatalf("全清后清单应为空: %v %+v", err, live)
	}
}

func TestEndpointFormatValidation(t *testing.T) {
	good := []string{"192.0.2.143:18428", "127.0.0.1:8428", "fw.example.com:9116", "host_1:1"}
	for _, g := range good {
		if err := ValidateEndpointFormat(g); err != nil {
			t.Fatalf("%q 应合法: %v", g, err)
		}
	}
	bad := []string{"", "no-port", ":8428", "host:", "host:0", "host:99999", "host:8x", "h ost:8", "host:8428/x", "[::1]:8428"}
	for _, b := range bad {
		if err := ValidateEndpointFormat(b); err == nil {
			t.Fatalf("%q 应被拒", b)
		}
	}
}

func TestEndpointPointingValidationOnSet(t *testing.T) {
	db := openTestDB(t)
	// 迁移账本自检：0008 在案
	v, err := migrate.Current(db.DB)
	if err != nil || v < 8 {
		t.Fatalf("0008 迁移应在案: v=%d err=%v", v, err)
	}
	_ = filepath.Join
	hostID, _ := seedHostAndVMInstance(t, db, "10.0.0.5")
	// 非法格式在服务层拦截（repo 层不做格式闸——但直接调用时也要能落）；此处只验存储路径幂等行不漂移
	p1, created, err := db.SetEndpointPointing(SetEndpointPointingParams{HostID: hostID, ComponentKey: "victoria-metrics", Endpoint: "10.0.0.9:18428", Actor: AuditActor{Name: "t"}})
	if err != nil || !created {
		t.Fatalf("set: %v", err)
	}
	p2, created2, err := db.SetEndpointPointing(SetEndpointPointingParams{HostID: hostID, ComponentKey: "victoria-metrics", Endpoint: "10.0.0.9:28428", Actor: AuditActor{Name: "t"}})
	if err != nil || created2 || p2.ID != p1.ID {
		t.Fatalf("同作用域 upsert 行应稳定: %+v created=%v err=%v", p2, created2, err)
	}
	// 另一主机同组件互不串扰（scope 隔离）
	hostID2, instID2 := seedHostAndVMInstance(t, db, "10.0.0.6")
	if p, err := db.OverrideForInstance(hostID2, instID2, "victoria-metrics"); err != nil || p != nil {
		t.Fatalf("另一主机不应命中覆盖: %v %+v", err, p)
	}
}

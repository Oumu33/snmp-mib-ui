// configmanage_test.go —— 件1 配置管理数据层单测：自动纳管幂等（同实例同文件按归一化路径只建一次、
// 审计同事务一行）、聚合清单字段来源（未纳管实例出空目标行、健康无记录=unknown 不涂绿、
// 漂移取原值、最后变更取审计真值且只读动作不算变更、已卸载实例不列）。
package repo

import (
	"path"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func cmSeedComponent(t *testing.T, db *DB, key, configFiles string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO components(key,name,category,config_files,created_at) VALUES(?,?,?,?,?)`,
		key, key, "probe", configFiles, now())
	if err != nil {
		t.Fatalf("种组件 %s: %v", key, err)
	}
	id, _ := res.LastInsertId()
	return id
}

func cmSeedHost(t *testing.T, db *DB, name string) int64 {
	t.Helper()
	id, err := db.CreateHostWithAudit(HostWriteParams{Name: name, MgmtIP: "10.0.0.1", SSHPort: 22}, AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	return id
}

func cmNormalize(key string) func(string) string {
	return func(p string) string {
		if strings.HasPrefix(p, "/") {
			return p
		}
		return "/opt/mibui-testbed/etc/" + key + "/" + path.Base(p)
	}
}

func cmCount(t *testing.T, db *DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatalf("计数 %s: %v", q, err)
	}
	return n
}

func TestAutoManageConfigTargetsIdempotent(t *testing.T) {
	db := openTestDB(t)
	compID := cmSeedComponent(t, db, "vmagent", `[{"name":"prometheus.yml","format":"yaml"}]`)
	hostID := cmSeedHost(t, db, "cm-host")
	instID, err := db.UpsertInstanceForDeploy(compID, hostID, "na", "mibui-vmagent.service", "", model.InstanceRunning, "/opt/mibui-testbed")
	if err != nil {
		t.Fatalf("种实例: %v", err)
	}
	mc := AutoManageContext{Trigger: "deploy_writeback", Via: "wizard", Channel: "systemd", OrderID: 9, Actor: AuditActor{Name: "alice"}}
	abs := []AutoManageFile{{FilePath: "/opt/mibui-testbed/etc/vmagent/prometheus.yml", Format: "yaml", Source: model.ConfigManagedSourceDeployLanded}}
	got, err := db.AutoManageConfigTargets(instID, abs, cmNormalize("vmagent"), mc)
	if err != nil || len(got) != 1 {
		t.Fatalf("首次纳管应新建 1 个目标: %v %+v", err, got)
	}
	// 重复部署同文件：不重建
	again, err := db.AutoManageConfigTargets(instID, abs, cmNormalize("vmagent"), mc)
	if err != nil || len(again) != 0 {
		t.Fatalf("同实例同文件二次纳管应零新建: %v %+v", err, again)
	}
	// 登记名形态（相对文件名）归一化后与已在册绝对路径相同：仍不重建
	rel := []AutoManageFile{{FilePath: "prometheus.yml", Format: "yaml", Source: model.ConfigManagedSourceRegistry}}
	if r, err := db.AutoManageConfigTargets(instID, rel, cmNormalize("vmagent"), mc); err != nil || len(r) != 0 {
		t.Fatalf("归一化同路径不应重复纳管: %v %+v", err, r)
	}
	if n := cmCount(t, db, `SELECT COUNT(*) FROM config_targets WHERE instance_id=?`, instID); n != 1 {
		t.Fatalf("目标行数=%d want 1", n)
	}
	tg, err := db.GetConfigTarget(got[0].TargetID)
	if err != nil || tg.DriftStatus != model.DriftNeverDispatched || tg.ActiveVersionID != nil || tg.Carrier != "component_instance" {
		t.Fatalf("纳管目标应 never_dispatched 且无 active（纳管≠已下发）: %v %+v", err, tg)
	}
	if n := cmCount(t, db, `SELECT COUNT(*) FROM audit_log WHERE action=? AND target_type=?`,
		model.AuditActionConfigTargetAutoManage, model.AuditTargetConfigTarget); n != 1 {
		t.Fatalf("纳管审计行=%d want 1（只在新建时记）", n)
	}
	// 实例不存在：报错不静默
	if _, err := db.AutoManageConfigTargets(99999, abs, nil, mc); err == nil {
		t.Fatal("不存在的实例应报错")
	}
}

func TestConfigManagementRowsFieldSources(t *testing.T) {
	db := openTestDB(t)
	vmagent := cmSeedComponent(t, db, "vmagent", `[{"name":"prometheus.yml","format":"yaml"}]`)
	vm := cmSeedComponent(t, db, "victoria-metrics", `[]`)
	alert := cmSeedComponent(t, db, "vmalert", `[]`)
	hostID := cmSeedHost(t, db, "cm-host")
	instA, _ := db.UpsertInstanceForDeploy(vmagent, hostID, "na", "mibui-vmagent.service", "", model.InstanceRunning, "/opt/mibui-testbed")
	instB, _ := db.UpsertInstanceForDeploy(vm, hostID, "na", "mibui-victoria-metrics.service", "", model.InstanceRunning, "/opt/mibui-testbed")
	if _, err := db.UpsertInstanceForDeploy(alert, hostID, "na", "mibui-vmalert.service", "", model.InstanceRunning, "/opt/mibui-testbed"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.MarkInstanceUndeployed(alert, hostID); err != nil {
		t.Fatal(err)
	}
	created, err := db.AutoManageConfigTargets(instA, []AutoManageFile{{FilePath: "/opt/mibui-testbed/etc/vmagent/prometheus.yml", Format: "yaml",
		Source: model.ConfigManagedSourceDeployLanded}}, nil, AutoManageContext{Trigger: "deploy_writeback", Actor: AuditActor{Name: "alice"}})
	if err != nil || len(created) != 1 {
		t.Fatalf("纳管: %v", err)
	}
	tidA := created[0].TargetID
	// 只读动作（漂移对账）不算「最后变更」
	if err := db.AppendAudit(AuditEntry{ActorName: "bob", Action: model.AuditActionConfigDriftCheck,
		TargetType: model.AuditTargetConfigTarget, TargetID: itoa64(tidA)}); err != nil {
		t.Fatal(err)
	}
	// B 有健康合成记录；A 无记录
	if err := db.WriteHealthObservations([]HealthObsWrite{{NodeKind: "graph_node", NodeID: "component_instance:" + itoa64(instB),
		State: model.HealthOK, Sources: "{}", Basis: "{}", ComputedAt: 1234}}); err != nil {
		t.Fatal(err)
	}

	rows, err := db.ListConfigManagementRows()
	if err != nil {
		t.Fatalf("清单: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("清单行数=%d want 2（已卸载实例不列）: %+v", len(rows), rows)
	}
	var a, b *ConfigManagementRow
	for i := range rows {
		switch rows[i].InstanceID {
		case instA:
			a = &rows[i]
		case instB:
			b = &rows[i]
		}
	}
	if a == nil || b == nil {
		t.Fatalf("缺行: %+v", rows)
	}
	if a.TargetID == nil || *a.TargetID != tidA || a.DriftStatus != model.DriftNeverDispatched || a.ActiveVersionNo != nil || a.VersionCount != 0 {
		t.Fatalf("A 行目标/漂移/版本应取库内原值: %+v", a)
	}
	if a.Health != model.HealthUnknown || a.HealthComputedAt != nil {
		t.Fatalf("A 无健康记录应 unknown（不涂绿）: %+v", a)
	}
	if a.LastChangeAt == nil || a.LastChangeBy != "alice" || a.LastChangeAction != model.AuditActionConfigTargetAutoManage {
		t.Fatalf("A 最后变更应取纳管审计真值（漂移对账不算变更）: %+v", a)
	}
	if b.TargetID != nil || b.DriftStatus != "" || b.LastChangeAt != nil {
		t.Fatalf("B 未纳管应出空目标行: %+v", b)
	}
	if b.Health != model.HealthOK || b.HealthComputedAt == nil || *b.HealthComputedAt != 1234 {
		t.Fatalf("B 健康应取合成原值: %+v", b)
	}
	if a.HostName != "cm-host" || a.ComponentKey != "vmagent" {
		t.Fatalf("主机/组件列应取档案原值: %+v", a)
	}
}

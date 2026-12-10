package repo

import (
	"encoding/json"
	"strconv"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// ：配置管理清单行↔载体目标显式关联——行自身目标为空壳时，deploy_plan
// 载体（按注册表文件名）与 external 载体（按版本生成锚）真版本目标挂到行上；
// 行自身已有版本时 deploy_plan 不重复挂、他锚 external 不挂。
func TestLinkedTargets(t *testing.T) {
	db := categrafDeliveryRepoFixture(t)
	actor := AuditActor{Name: "t"}
	if _, err := db.Exec(`INSERT INTO components(key,name,display_name,role,origin,optional,tier,category,health_probe,ports,effect_mode,config_files,created_at) VALUES('categraf','categraf','categraf','collector','seed',0,'core','collector','{}','[]','restart',?,1)`, `[{"name":"config.toml","format":"toml"}]`); err != nil {
		t.Fatal(err)
	}
	var compID int64
	if err := db.QueryRow(`SELECT id FROM components WHERE key='categraf'`).Scan(&compID); err != nil {
		t.Fatal(err)
	}
	hostID, err := db.CreateHostWithAudit(HostWriteParams{Name: "h1", MgmtIP: "10.0.0.1"}, actor)
	if err != nil {
		t.Fatal(err)
	}
	instID, err := db.UpsertInstanceForDeploy(compID, hostID, "docker", "", "mibui-categraf", model.InstanceRunning, "/opt/x")
	if err != nil {
		t.Fatal(err)
	}
	// 行自身目标（component_instance，0 版本空壳）
	ownID, err := db.EnsureConfigTarget(&instID, "component_instance", "/opt/x/etc/categraf/config", "toml")
	if err != nil {
		t.Fatal(err)
	}
	_ = ownID
	// deploy_plan 载体 config.toml（2 版）
	planID, err := db.EnsureConfigTarget(nil, "deploy_plan", "config.toml", "toml")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.CreateGeneratedVersion(planID, "a=1\n", "categraf", nil, nil, nil, actor); err != nil {
		t.Fatal(err)
	}
	// external 载体（锚=本实例）
	extID, err := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierExternal, "conf/input.snmp/snmp.toml", "toml")
	if err != nil {
		t.Fatal(err)
	}
	art := json.RawMessage(`{"engine":"categraf","checks":[],"artifact":{"anchor_instance_id":` + strconv.FormatInt(instID, 10) + `}}`)
	if _, _, err := db.CreateGeneratedVersion(extID, "b=1\n", "categraf", nil, art, nil, actor); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListConfigManagementRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("应 1 行，得 %d", len(rows))
	}
	links := rows[0].LinkedTargets
	if len(links) != 2 {
		t.Fatalf("应关联 2 个载体目标，得 %+v", links)
	}
	byBasis := map[string]LinkedConfigTarget{}
	for _, l := range links {
		byBasis[l.LinkBasis] = l
	}
	if l, ok := byBasis["deploy_plan_name"]; !ok || l.TargetID != planID || l.VersionCount != 1 {
		t.Fatalf("deploy_plan 关联不符: %+v", links)
	}
	if l, ok := byBasis["anchor_instance"]; !ok || l.TargetID != extID {
		t.Fatalf("external 锚关联不符: %+v", links)
	}
	// 行自身目标补一版后：deploy_plan 关联撤下（行已有自己的版本），锚关联保留。
	if _, _, err := db.CreateGeneratedVersion(ownID, "c=1\n", "template_toml", nil, nil, nil, actor); err != nil {
		t.Fatal(err)
	}
	rows, err = db.ListConfigManagementRows()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows[0].LinkedTargets) != 1 || rows[0].LinkedTargets[0].LinkBasis != "anchor_instance" {
		t.Fatalf("行有版本后应只剩锚关联: %+v", rows[0].LinkedTargets)
	}
}



package repo

// link_cred_test.go ——  写入凭据解析序（repo.ResolveLinkWriteCredentialID /
// ResolveDatasourceWriteCredentialID）：关联直挂 ＞ 目标数据源；集群 vmauth
// 数据源走组写入凭据（其行上挂的是只读凭据、只供消费侧）。

import (
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestResolveWriteCredentialID(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	mkCred := func(name, secret string) int64 {
		id, err := db.CreateCredential(fakeEncrypt, model.CredentialWriteParams{
			Name: name, Kind: model.CredentialKindAPIToken, Secret: secret,
		}, actor)
		if err != nil {
			t.Fatalf("建凭据 %s: %v", name, err)
		}
		return id
	}
	directCred := mkCred("direct", "du:dp")
	dsCred := mkCred("ds", "su:sp")
	writeCred := mkCred("group-write", "wu:wp")
	readCred := mkCred("group-read", "ru:rp")

	// 主机 1=写入方、2=vmauth 节点；组件与实例（GetInstanceByID 靠 join 回填 key）。
	if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,status,agent_expected,created_at,updated_at)
		VALUES (1,'writer','10.0.0.1','online',0,0,0),(2,'authnode','10.0.0.2','online',0,0,0)`); err != nil {
		t.Fatalf("建主机: %v", err)
	}
	var vmauthCompID int64
	if err := db.QueryRow(`SELECT id FROM components WHERE key='vmauth'`).Scan(&vmauthCompID); err != nil {
		res3, ierr := db.Exec(`INSERT INTO components(key,name,display_name,role,origin,optional,tier,category,health_probe,ports,effect_mode,created_at)
			VALUES('vmauth','vmauth','vmauth','auth','seed',0,'core','storage',
			'{"type":"http_endpoint","port":"8427"}','[{"port":8427,"protocol":"http","exposure":"host"}]','restart',0)`)
		if ierr != nil {
			t.Fatalf("seed vmauth 组件: %v", ierr)
		}
		vmauthCompID, _ = res3.LastInsertId()
	}
	res, err := db.Exec(`INSERT INTO component_instances(component_id,host_id,name,status,created_at,updated_at)
		VALUES (?,2,'vmauth@authnode','running',0,0)`, vmauthCompID)
	if err != nil {
		t.Fatalf("建 vmauth 实例: %v", err)
	}
	vmauthInstID, _ := res.LastInsertId()

	// 订单（membership 派生源）+ 集群组（写/读凭据分开挂账）。
	plan := model.OrderTargetPlan{HostIDs: []int64{2}, ResolvedKeys: []string{"vmauth"}}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal([]any{})
	oid, _, err := db.CreateOrder(CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: "-test", Targets: targets, Steps: steps, Actor: actor,
	})
	if err != nil {
		t.Fatalf("建订单: %v", err)
	}
	gid, err := db.CreateClusterDeployGroup(CreateClusterDeployGroupParams{
		TemplateID: 1, TemplateName: "t", TemplateVersion: 1, Tier: "mixed",
		SpecSnapshot: json.RawMessage(`{}`), AuthCredentialID: &writeCred, AuthReadCredentialID: &readCred,
		Actor: actor,
	})
	if err != nil {
		t.Fatalf("建组: %v", err)
	}
	if _, err := db.Exec(`UPDATE cluster_deploy_groups SET order_ids=?, status='dispatched' WHERE id=?`,
		"["+itoa(oid)+"]", gid); err != nil {
		t.Fatalf("组回填订单: %v", err)
	}

	mkDS := func(name string, instID, credID *int64) int64 {
		ds := &model.Datasource{
			Name: name, Kind: model.DatasourceKindVictoriaMetrics,
			BaseURL: "http://10.0.0.2:8427/select/0/prometheus", AuthType: "basic",
			CredentialID: credID, Origin: model.DatasourceOriginPlatform,
			InstanceID: instID, Status: model.DatasourceStatusUnknown,
		}
		if instID == nil {
			ds.Origin = "manual"
		}
		if err := db.CreateDatasource(ds); err != nil {
			t.Fatalf("建数据源 %s: %v", name, err)
		}
		return ds.ID
	}
	// 普通实例（挂 plainDS 作其登记数据源，供实例目标形态解析用例）。
	resP, err := db.Exec(`INSERT INTO component_instances(component_id,host_id,name,status,created_at,updated_at)
		VALUES (?,1,'vm@writer','running',0,0)`, vmauthCompID)
	if err != nil {
		t.Fatalf("建普通实例: %v", err)
	}
	plainInstID, _ := resP.LastInsertId()

	plainDS := mkDS("plain", &plainInstID, &dsCred)
	vmauthDS := mkDS("group-vmauth", &vmauthInstID, &readCred) // 行上挂只读凭据（消费侧）

	// 1) 数据源级：普通数据源 → 自身凭据；集群 vmauth 数据源 → 组写入凭据（非行上只读凭据）。
	dsRow, _ := db.GetDatasource(plainDS)
	if id, ok := db.ResolveDatasourceWriteCredentialID(dsRow); !ok || id != dsCred {
		t.Fatalf("普通数据源应解析自身凭据 %d，得 %d/%v", dsCred, id, ok)
	}
	dsRow, _ = db.GetDatasource(vmauthDS)
	if id, ok := db.ResolveDatasourceWriteCredentialID(dsRow); !ok || id != writeCred {
		t.Fatalf("集群 vmauth 数据源应解析组写入凭据 %d，得 %d/%v", writeCred, id, ok)
	}

	// 2) 关联级：直挂优先于数据源；无直挂走数据源（含集群例外）。
	if id, ok := db.ResolveLinkWriteCredentialID(model.ComponentLink{
		CredentialID: &directCred, TargetDatasourceID: &plainDS,
	}); !ok || id != directCred {
		t.Fatalf("直挂应优先，得 %d/%v", id, ok)
	}
	if id, ok := db.ResolveLinkWriteCredentialID(model.ComponentLink{
		TargetDatasourceID: &plainDS,
	}); !ok || id != dsCred {
		t.Fatalf("无直挂应走数据源凭据，得 %d/%v", id, ok)
	}
	if id, ok := db.ResolveLinkWriteCredentialID(model.ComponentLink{
		TargetDatasourceID: &vmauthDS,
	}); !ok || id != writeCred {
		t.Fatalf("集群目标应走组写入凭据，得 %d/%v", id, ok)
	}
	if _, ok := db.ResolveLinkWriteCredentialID(model.ComponentLink{}); ok {
		t.Fatal("空关联不应解析出凭据")
	}

	// 3) 实例目标形态（存量关联主形态， 活验抓到的缺口）：经实例登记的
	// 数据源解析——普通实例走其数据源凭据，集群 vmauth 实例走组写入凭据。
	if id, ok := db.ResolveLinkWriteCredentialID(model.ComponentLink{
		TargetInstanceID: plainInstID,
	}); !ok || id != dsCred {
		t.Fatalf("实例目标应经其数据源解析凭据 %d，得 %d/%v", dsCred, id, ok)
	}
	if id, ok := db.ResolveLinkWriteCredentialID(model.ComponentLink{
		TargetInstanceID: vmauthInstID,
	}); !ok || id != writeCred {
		t.Fatalf("集群 vmauth 实例目标应解析组写入凭据 %d，得 %d/%v", writeCred, id, ok)
	}
	if _, ok := db.ResolveLinkWriteCredentialID(model.ComponentLink{
		TargetInstanceID: 99999,
	}); ok {
		t.Fatal("无数据源登记的实例目标不应解析出凭据")
	}
}

package datasources

// sync_platform_test.go ——  登记面单测（2026-11-29 数据面口径）：
// 集群部署的可登记集合收口为「只登记 vmauth 口（auth 角色实例）」——成员口
// （vmselect/vminsert/vmstorage）零登记；非集群单机 VM 既有登记行为回归钉住；
// 存量成员口 platform 行经摘除段按平台正路退出（本面处置依据，直连 DB 删行禁用）。

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func syncTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "ds-sync-test.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

// seedSyncFixture 播主机/组件/实例夹具。hosts: 7=集群成员主机（insert/select/storage
// 三角色落点），8=auth 节点，9=非集群单机主机。components: 集群四件+单机 VM+vmagent。
func seedSyncFixture(t *testing.T, db *repo.DB) (vmauthInst, vmselectInst, vmInst int64) {
	t.Helper()
	const ts = "1700000000000"
	stmts := []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
		   VALUES(7,'member-host','192.0.2.10',22,'online',0,` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
		   VALUES(8,'auth-host','192.0.2.11',22,'online',0,` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
		   VALUES(9,'standalone-host','192.0.2.12',22,'online',0,` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at) VALUES
		   (40,'vmauth','vmauth','seed','gateway','core','restart','[{"port":8427,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (41,'vmselect','vmselect','seed','gateway','core','restart','[{"port":8481,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (42,'vminsert','vminsert','seed','gateway','core','restart','[{"port":8480,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (43,'vmstorage','vmstorage','seed','storage','core','restart','[{"port":8482,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (44,'victoria-metrics','victoria-metrics','seed','storage','core','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (45,'vmagent','vmagent','seed','collector','core','restart','[{"port":8429,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		// 集群成员主机三件（成员口）+ auth 节点 vmauth（集群统一入口）+ 非集群单机 VM（回归钉对象）
		`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at) VALUES
		   (60,41,7,'vmselect-m','running',` + ts + `,` + ts + `),
		   (61,42,7,'vminsert-m','running',` + ts + `,` + ts + `),
		   (62,43,7,'vmstorage-m','running',` + ts + `,` + ts + `),
		   (63,40,8,'vmauth-entry','running',` + ts + `,` + ts + `),
		   (64,44,9,'vm-standalone','running',` + ts + `,` + ts + `)`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具: %v\n%s", err, q)
		}
	}
	return 63, 60, 64
}

// seedClusterGroup 落一组两节点集群组账（planning→dispatched，订单 targets 带
// HostIDs×ResolvedKeys——ClusterMembership 反推归属的承载体）。
func seedClusterGroup(t *testing.T, db *repo.DB, memberHostID, authHostID int64) {
	t.Helper()
	spec := model.ClusterSpec{
		Tier: model.ClusterTierMixed, Shards: 1, ReplicationFactor: 1,
		Nodes: []model.ClusterNodeSpec{
			{HostID: memberHostID, Roles: []string{model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleStorage}},
			{HostID: authHostID, Roles: []string{model.ClusterRoleAuth}},
		},
	}
	specJSON, _ := json.Marshal(spec)
	gid, err := db.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: 1, TemplateName: "集群-sync-test", TemplateVersion: 1, Tier: model.ClusterTierMixed,
		SpecSnapshot: specJSON, Actor: repo.AuditActor{Name: "-test"},
	})
	if err != nil {
		t.Fatalf("建组: %v", err)
	}
	nodeJSON := func(host int64, keys ...string) []byte {
		b, _ := json.Marshal(map[string]any{
			"order_type": "install", "exec_mode": "execute",
			"component_keys": keys, "resolved_keys": keys, "host_ids": []int64{host},
		})
		return b
	}
	ids, _, err := db.CreateOrdersAtomic([]repo.CreateOrderParams{
		{OrderType: "install", PlanHash: "-sync-node-member", Targets: nodeJSON(memberHostID, "vminsert", "vmselect", "vmstorage"), Steps: []byte("[]")},
		{OrderType: "install", PlanHash: "-sync-node-auth", Targets: nodeJSON(authHostID, "vmauth"), Steps: []byte("[]")},
	})
	if err != nil {
		t.Fatalf("整组建单: %v", err)
	}
	if err := db.BindClusterGroupOrders(gid, ids, repo.AuditActor{Name: "-test"}); err != nil {
		t.Fatalf("绑单: %v", err)
	}
}

func TestSyncPlatformClusterRegistersOnlyVMAuth(t *testing.T) {
	db := syncTestDB(t)
	vmauthInst, vmselectInst, vmInst := seedSyncFixture(t, db)
	seedClusterGroup(t, db, 7, 8)

	n, err := SyncPlatform(db, 1700000000000)
	if err != nil {
		t.Fatalf("SyncPlatform: %v", err)
	}
	// 四角色集群组只产 1 条 vmauth 数据源；非集群单机 VM 既有行为不变 → 共 2 条
	if n != 2 {
		t.Fatalf("应登记 2 条（组 vmauth + 单机 VM），got %d", n)
	}
	vds, err := db.GetDatasourceByInstance(vmauthInst)
	if err != nil || vds == nil {
		t.Fatalf("组 vmauth 应登记: %v %+v", err, vds)
	}
	if vds.Origin != model.DatasourceOriginPlatform || vds.Kind != model.DatasourceKindVictoriaMetrics {
		t.Fatalf("组入口行口径错: %+v", vds)
	}
	if vds.BaseURL != "http://192.0.2.11:8427/select/0/prometheus" ||
		vds.WriteURL != "http://192.0.2.11:8427/insert/0/prometheus/api/v1/write" {
		t.Fatalf("组入口地址派生错: %+v", vds)
	}
	// 成员口零登记：vmselect/vminsert/vmstorage 一律无数据源行
	for _, iid := range []int64{vmselectInst, 61, 62} {
		if ds, _ := db.GetDatasourceByInstance(iid); ds != nil {
			t.Fatalf("成员口实例 %d 不该有数据源行: %+v", iid, ds)
		}
	}
	// 非集群单机 VM 回归钉：登记行为不变
	sds, err := db.GetDatasourceByInstance(vmInst)
	if err != nil || sds == nil {
		t.Fatalf("单机 VM 应照常登记: %v %+v", err, sds)
	}
	if sds.WriteURL != "http://192.0.2.12:8428/api/v1/write" {
		t.Fatalf("单机 VM 写入面派生错: %+v", sds)
	}
}

// TestSyncPlatformDedupNameOnUpdate 钉 F-D3 根因：同主机两 vmauth 实例——
// 旧口径只在新建时查撞名，更新面会把已带 #实例号后缀的行改回原名、撞 UNIQUE
// 致整轮同步中断（inst 90 的 ds 21 每 30s 一次实锤）。新口径：去重命名推广到
// 全部登记面，两轮同步均须成功、两行名保持相异且稳定。
func TestSyncPlatformDedupNameOnUpdate(t *testing.T) {
	db := syncTestDB(t)
	vmauthInst, _, _ := seedSyncFixture(t, db)
	seedClusterGroup(t, db, 7, 8)
	const ts = int64(1700000000000)
	// 同主机第二 vmauth 实例（组隔离第二口，id 65）+ 已带 #65 后缀的存量行
	if _, err := db.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at)
		VALUES(65,40,8,'vmauth-second','running',` + "1700000000000" + `,` + "1700000000000" + `)`); err != nil {
		t.Fatalf("插第二 vmauth 实例: %v", err)
	}
	second := int64(65)
	suffixed := &model.Datasource{Name: "vmauth @ auth-host #65", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://192.0.2.11:8427/select/0/prometheus", WriteURL: "http://192.0.2.11:8427/insert/0/prometheus/api/v1/write",
		Origin: model.DatasourceOriginPlatform, InstanceID: &second, Status: model.DatasourceStatusUnknown,
		CreatedAt: ts, UpdatedAt: ts}
	if err := db.CreateDatasource(suffixed); err != nil {
		t.Fatalf("建 #65 存量行: %v", err)
	}
	for round := 1; round <= 2; round++ {
		if _, err := SyncPlatform(db, ts); err != nil {
			t.Fatalf("第 %d 轮 SyncPlatform 应成功: %v", round, err)
		}
	}
	plain, err := db.GetDatasourceByInstance(vmauthInst)
	if err != nil || plain == nil || plain.Name != "vmauth @ auth-host" {
		t.Fatalf("首口行应保留原名，实得: %+v err=%v", plain, err)
	}
	secondRow, err := db.GetDatasourceByInstance(second)
	if err != nil || secondRow == nil || secondRow.Name != "vmauth @ auth-host #65" {
		t.Fatalf("第二口行应稳定带 #65 后缀，实得: %+v err=%v", secondRow, err)
	}
}

// TestSyncPlatformSkipsUndeployed 钉 F-D3 清理口径：已退役实例不登记——端点已
// 失效，留行只会探 down；其存量 platform 行由摘除段按平台正路退出（ds 14
// 同形态），且下一轮不再重建；在跑实例的行不受影响。
func TestSyncPlatformSkipsUndeployed(t *testing.T) {
	db := syncTestDB(t)
	_, _, vmInst := seedSyncFixture(t, db)
	seedClusterGroup(t, db, 7, 8)
	const ts = int64(1700000000000)
	// 已退役 vmauth 实例（host 9）+ 其失效存量行
	if _, err := db.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at)
		VALUES(66,40,9,'vmauth-retired','undeployed',` + "1700000000000" + `,` + "1700000000000" + `)`); err != nil {
		t.Fatalf("插已退役实例: %v", err)
	}
	retired := int64(66)
	stale := &model.Datasource{Name: "vmauth @ standalone-host", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://192.0.2.12:8427/select/0/prometheus", WriteURL: "http://192.0.2.12:8427/insert/0/prometheus/api/v1/write",
		Origin: model.DatasourceOriginPlatform, InstanceID: &retired, Status: model.DatasourceStatusDown,
		CreatedAt: ts, UpdatedAt: ts}
	if err := db.CreateDatasource(stale); err != nil {
		t.Fatalf("建失效存量行: %v", err)
	}
	for round := 1; round <= 2; round++ {
		if _, err := SyncPlatform(db, ts); err != nil {
			t.Fatalf("第 %d 轮 SyncPlatform 应成功: %v", round, err)
		}
	}
	if ds, _ := db.GetDatasource(stale.ID); ds != nil {
		t.Fatalf("已退役实例的失效行应被摘除: %+v", ds)
	}
	if ds, _ := db.GetDatasourceByInstance(retired); ds != nil {
		t.Fatalf("已退役实例不许重建数据源行: %+v", ds)
	}
	if ds, _ := db.GetDatasourceByInstance(vmInst); ds == nil {
		t.Fatal("在跑实例的行不许被误摘")
	}
}

// （审计活体：id 4/10/12 同形态）在登记面收口后由摘除段按平台口径退出——不是直连
// DB 删行。有 vmauth 入口行的组不误摘；manual 行不受摘除影响。
func TestSyncPlatformRemovesLegacyMemberRows(t *testing.T) {
	db := syncTestDB(t)
	vmauthInst, vmselectInst, _ := seedSyncFixture(t, db)
	seedClusterGroup(t, db, 7, 8)
	const ts = int64(1700000000000)
	// 伪造存量：成员口 platform 行（登记面收口前的漏口产物）
	legacy := &model.Datasource{Name: "vmselect @ member-host", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://192.0.2.10:8481/select/0/prometheus", WriteURL: "",
		Origin: model.DatasourceOriginPlatform, InstanceID: &vmselectInst, Status: model.DatasourceStatusUnknown,
		CreatedAt: ts, UpdatedAt: ts}
	if err := db.CreateDatasource(legacy); err != nil {
		t.Fatalf("建存量行: %v", err)
	}
	manual := &model.Datasource{Name: "外部VM", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://192.0.2.99:8428", Origin: model.DatasourceOriginManual,
		Status: model.DatasourceStatusUnknown, CreatedAt: ts, UpdatedAt: ts}
	if err := db.CreateDatasource(manual); err != nil {
		t.Fatalf("建 manual 行: %v", err)
	}
	if _, err := SyncPlatform(db, ts); err != nil {
		t.Fatalf("SyncPlatform: %v", err)
	}
	if ds, _ := db.GetDatasource(legacy.ID); ds != nil {
		t.Fatalf("存量成员口行应被摘除段退出: %+v", ds)
	}
	if ds, _ := db.GetDatasourceByName("外部VM"); ds == nil {
		t.Fatal("manual 行不许被摘除")
	}
	if ds, _ := db.GetDatasourceByInstance(vmauthInst); ds == nil {
		t.Fatal("组 vmauth 行不许被误摘")
	}
}

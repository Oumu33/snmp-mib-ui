package api

// component_links_guard_test.go ——  守卫单测（2026-11-29 数据面口径：集群对外
// 只留 vmauth 一个口）。钉面：
//   - 集群成员主机 vmagent remote_write → 组 vmauth 数据源：放行；
//   - 集群成员主机 vmagent remote_write → 非组入口（单机版/别组/手动外部/成员口
//     实例旧式目标）：apply 显式拦截（409 cluster_entry_guard）；
//   - 非集群主机：任意指向放行（零影响面）；
//   - 组无 vmauth 入口：不构成触发（存量无 auth 组不卡死）。
// 守卫裁决（拦截 vs 自动改指）与窗口口径见 内部台账。

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	dssvc "mibui-fusion/backend/internal/service/datasources"
)

// guardFixture 集群守卫测试夹具：host7=集群成员主机（vmagent/vminsert/vmstorage），
// host8=auth 节点（vmauth+vmselect），host9=非集群单机 VM 主机，host10=非集群
// vmagent 主机，host11=无入口组的成员主机（组 2 无 vmauth 入口）。
func guardFixture(t *testing.T) (*Server, int64, int64, int64, int64) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "guard-test.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db}
	const ts = "1700000000000"
	for _, q := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at) VALUES
		   (7,'member-host','192.0.2.10',22,'online',0,` + ts + `,` + ts + `),
		   (8,'auth-host','192.0.2.11',22,'online',0,` + ts + `,` + ts + `),
		   (9,'standalone-host','192.0.2.12',22,'online',0,` + ts + `,` + ts + `),
		   (10,'plain-host','192.0.2.13',22,'online',0,` + ts + `,` + ts + `),
		   (11,'entry-less-host','192.0.2.14',22,'online',0,` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at) VALUES
		   (40,'vmauth','vmauth','seed','gateway','core','restart','[{"port":8427,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (41,'vmselect','vmselect','seed','gateway','core','restart','[{"port":8481,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (42,'vminsert','vminsert','seed','gateway','core','restart','[{"port":8480,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (43,'vmstorage','vmstorage','seed','storage','core','restart','[{"port":8482,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (44,'victoria-metrics','victoria-metrics','seed','storage','core','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (45,'vmagent','vmagent','seed','collector','core','restart','[{"port":8429,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (46,'alloy','alloy','seed','collector','core','restart','[{"port":12345,"protocol":"http","exposure":"t"}]',` + ts + `),
		   (47,'telegraf','telegraf','seed','collector','core','restart','[{"port":9273,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at) VALUES
		   (60,41,8,'vmselect-c','running',` + ts + `,` + ts + `),
		   (61,42,7,'vminsert-c','running',` + ts + `,` + ts + `),
		   (62,43,7,'vmstorage-c','running',` + ts + `,` + ts + `),
		   (63,40,8,'vmauth-c','running',` + ts + `,` + ts + `),
		   (64,44,9,'vm-standalone','running',` + ts + `,` + ts + `),
		   (65,45,7,'vmagent-on-member','running',` + ts + `,` + ts + `),
		   (66,46,7,'alloy-on-member','running',` + ts + `,` + ts + `),
		   (67,47,7,'telegraf-on-member','running',` + ts + `,` + ts + `),
		   (68,45,10,'vmagent-plain','running',` + ts + `,` + ts + `),
		   (69,45,11,'vmagent-entry-less','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具: %v\n%s", err, q)
		}
	}
	actor := repo.AuditActor{Name: "-guard-test"}
	nodeJSON := func(host int64, keys ...string) []byte {
		b, _ := json.Marshal(map[string]any{
			"order_type": "install", "exec_mode": "execute",
			"component_keys": keys, "resolved_keys": keys, "host_ids": []int64{host},
		})
		return b
	}
	// 组 1：两节点集群组（host7=insert+storage，host8=auth+select），带 vmauth 入口
	spec1 := model.ClusterSpec{
		Tier: model.ClusterTierMixed, Shards: 1, ReplicationFactor: 1,
		Nodes: []model.ClusterNodeSpec{
			{HostID: 7, Roles: []string{model.ClusterRoleInsert, model.ClusterRoleStorage}},
			{HostID: 8, Roles: []string{model.ClusterRoleAuth, model.ClusterRoleSelect}},
		},
	}
	spec1JSON, _ := json.Marshal(spec1)
	gid1, err := db.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: 1, TemplateName: "集群-guard", TemplateVersion: 1, Tier: model.ClusterTierMixed,
		SpecSnapshot: spec1JSON, Actor: actor,
	})
	if err != nil {
		t.Fatalf("建组1: %v", err)
	}
	ids, _, err := db.CreateOrdersAtomic([]repo.CreateOrderParams{
		{OrderType: "install", PlanHash: "-guard-n1", Targets: nodeJSON(7, "vminsert", "vmstorage"), Steps: []byte("[]")},
		{OrderType: "install", PlanHash: "-guard-n2", Targets: nodeJSON(8, "vmauth", "vmselect"), Steps: []byte("[]")},
	})
	if err != nil {
		t.Fatalf("组1建单: %v", err)
	}
	if err := db.BindClusterGroupOrders(gid1, ids, actor); err != nil {
		t.Fatalf("组1绑单: %v", err)
	}
	// 组 2：无 vmauth 入口的成员组（存量模板无 auth 照常合法的守卫面反例）
	spec2 := model.ClusterSpec{
		Tier: model.ClusterTierMixed, Shards: 1, ReplicationFactor: 1,
		Nodes: []model.ClusterNodeSpec{
			{HostID: 11, Roles: []string{model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleStorage}},
		},
	}
	spec2JSON, _ := json.Marshal(spec2)
	gid2, err := db.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: 1, TemplateName: "集群-guard-noauth", TemplateVersion: 1, Tier: model.ClusterTierMixed,
		SpecSnapshot: spec2JSON, Actor: actor,
	})
	if err != nil {
		t.Fatalf("建组2: %v", err)
	}
	ids2, _, err := db.CreateOrdersAtomic([]repo.CreateOrderParams{
		{OrderType: "install", PlanHash: "-guard-n3", Targets: nodeJSON(11, "vminsert", "vmselect", "vmstorage"), Steps: []byte("[]")},
	})
	if err != nil {
		t.Fatalf("组2建单: %v", err)
	}
	if err := db.BindClusterGroupOrders(gid2, ids2, actor); err != nil {
		t.Fatalf("组2绑单: %v", err)
	}
	// 登记面同步（本面即漏口①修复的端到端钉：成员口零登记、组入口+单机 VM 各一条）
	if n, err := dssvc.SyncPlatform(s.DB, 1700000000000); err != nil || n != 2 {
		t.Fatalf("登记面同步应产 2 条（组入口+单机 VM），got %d err %v", n, err)
	}
	vmauthDS, err := db.GetDatasourceByInstance(63)
	if err != nil || vmauthDS == nil {
		t.Fatalf("组 vmauth 数据源应已登记: %v", err)
	}
	vmDS, err := db.GetDatasourceByInstance(64)
	if err != nil || vmDS == nil {
		t.Fatalf("单机 VM 数据源应已登记: %v", err)
	}
	manual := &model.Datasource{Name: "外部VM", Kind: model.DatasourceKindVictoriaMetrics,
		BaseURL: "http://192.0.2.99:8428", WriteURL: "http://192.0.2.99:8428/api/v1/write",
		Origin: model.DatasourceOriginManual, Status: model.DatasourceStatusUnknown,
		CreatedAt: 1, UpdatedAt: 1}
	if err := db.CreateDatasource(manual); err != nil {
		t.Fatalf("建手动行: %v", err)
	}
	// 守卫面词表钉
	if !clusterEntryGuardField("vmagent", "remote_write") ||
		!clusterEntryGuardField("alloy", "remote_write") ||
		!clusterEntryGuardField("telegraf", "output_url") {
		t.Fatal("写入面字段应全部进守卫触发面")
	}
	if clusterEntryGuardField("vmalert", "datasource_url") ||
		clusterEntryGuardField("grafana", "ds_metrics_url") ||
		clusterEntryGuardField("vminsert", "storage_nodes") ||
		clusterEntryGuardField("promtail", "push_url") {
		t.Fatal("查询面/内部面/日志推送面不应进守卫触发面")
	}
	return s, vmauthDS.ID, vmDS.ID, manual.ID, gid1
}

func guardApply(t *testing.T, s *Server, body string) (int, string, string) {
	t.Helper()
	w := callDS(t, s.handleComponentLinkApply, "POST", "/api/component-links/apply", body, nil)
	var resp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &resp)
	return w.Code, resp.Code, resp.Message
}

func guardApplyBody(sourceHost int64, sourceKey, fieldID, content string, dsIDs ...int64) string {
	ids := make([]string, 0, len(dsIDs))
	for _, id := range dsIDs {
		ids = append(ids, strconv.FormatInt(id, 10))
	}
	return `{"source_host_id":` + strconv.FormatInt(sourceHost, 10) +
		`,"source_component_key":"` + sourceKey + `","field_id":"` + fieldID + `","content":` +
		strconv.Quote(content) + `,"target_datasource_ids":[` + strings.Join(ids, ",") + `]}`
}

func TestGuardClusterMemberBlockedOnNonGroupTargets(t *testing.T) {
	s, vmauthDS, vmDS, manualDS, _ := guardFixture(t)
	// 组 vmauth 数据源 → 放行（落库 1 条，目标=组入口行）
	if code, code_, msg := guardApply(t, s, guardApplyBody(7, "vmagent", "remote_write", "global: {}\n", vmauthDS)); code != http.StatusOK {
		t.Fatalf("指向组 vmauth 应放行，got %d %s %s", code, code_, msg)
	}
	links, err := s.DB.ListLinksForField(7, "vmagent", "remote_write")
	if err != nil || len(links) != 1 || links[0].TargetDatasourceID == nil || *links[0].TargetDatasourceID != vmauthDS {
		t.Fatalf("放行后应落库 1 条组入口关联: %v %+v", err, links)
	}
	// 单机版数据源 → 拦截（漏口②同案：成员主机采集器写去单机版）
	if code, code_, msg := guardApply(t, s, guardApplyBody(7, "vmagent", "remote_write", "global: {}\n", vmDS)); code != http.StatusConflict || code_ != "cluster_entry_guard" {
		t.Fatalf("指向单机版应 409 cluster_entry_guard，got %d %s %s", code, code_, msg)
	}
	// 手动外部数据源 → 拦截
	if code, code_, msg := guardApply(t, s, guardApplyBody(7, "vmagent", "remote_write", "global: {}\n", manualDS)); code != http.StatusConflict || code_ != "cluster_entry_guard" {
		t.Fatalf("指向手动外部应 409 cluster_entry_guard，got %d %s %s", code, code_, msg)
	}
	// 拦截语须点名本组入口（专线/用户可循指引改选）
	if _, _, msg := guardApply(t, s, guardApplyBody(7, "vmagent", "remote_write", "global: {}\n", vmDS)); !strings.Contains(msg, "组 #") || !strings.Contains(msg, "vmauth") {
		t.Fatalf("拦截语应含组号与入口指引: %s", msg)
	}
	// 拦截不得落库（改指/放行面之外零副作用）
	links, _ = s.DB.ListLinksForField(7, "vmagent", "remote_write")
	if len(links) != 1 {
		t.Fatalf("拦截不应增删关联行，got %+v", links)
	}
}

func TestGuardClusterMemberBlockedOnMemberPortInstanceTarget(t *testing.T) {
	s, _, _, _, _ := guardFixture(t)
	// 0027 前旧式实例目标：成员口 vminsert 实例（spec 允许的对端）→ 守卫拦截
	body := `{"source_host_id":7,"source_component_key":"vmagent","field_id":"remote_write","content":"global: {}\n","target_instance_ids":[61]}`
	if code, code_, _ := guardApply(t, s, body); code != http.StatusConflict || code_ != "cluster_entry_guard" {
		t.Fatalf("成员口实例目标应拦截，got %d %s", code, code_)
	}
	// 旧式实例目标=本组 vmauth 实例 → 兼容放行（同入口，报告 §裁决记兼容面）
	body = `{"source_host_id":7,"source_component_key":"vmagent","field_id":"remote_write","content":"global: {}\n","target_instance_ids":[63]}`
	if code, code_, msg := guardApply(t, s, body); code != http.StatusOK {
		t.Fatalf("本组 vmauth 实例目标应放行，got %d %s %s", code, code_, msg)
	}
}

func TestGuardNonClusterHostAnyTargetPasses(t *testing.T) {
	s, vmauthDS, vmDS, manualDS, _ := guardFixture(t)
	// 非集群主机的 vmagent：单机版/手动外部/组入口任指放行（零影响面）
	for _, dsID := range []int64{vmDS, manualDS, vmauthDS} {
		if code, code_, msg := guardApply(t, s, guardApplyBody(10, "vmagent", "remote_write", "global: {}\n", dsID)); code != http.StatusOK {
			t.Fatalf("非集群主机应任意放行（目标 %d），got %d %s %s", dsID, code, code_, msg)
		}
	}
}

func TestGuardEntryLessGroupNotTriggered(t *testing.T) {
	s, _, vmDS, _, _ := guardFixture(t)
	// host11 属组 2（无 vmauth 入口）：守卫触发条件不成立 → 不拦
	if code, code_, msg := guardApply(t, s, guardApplyBody(11, "vmagent", "remote_write", "global: {}\n", vmDS)); code != http.StatusOK {
		t.Fatalf("无入口组的成员主机不应触发守卫，got %d %s %s", code, code_, msg)
	}
}

func TestGuardAlloyTelegrafWriteFace(t *testing.T) {
	s, vmauthDS, _, manualDS, _ := guardFixture(t)
	// alloy/telegraf 同为写入面：成员主机上指手动外部 → 拦截
	alloyCfg := "logging {\n  console = true\n}\nprometheus.remote_write \"default\" {\n  url = \"http://192.0.2.99:8428/api/v1/write\"\n}\n"
	if code, code_, _ := guardApply(t, s, guardApplyBody(7, "alloy", "remote_write", alloyCfg, manualDS)); code != http.StatusConflict || code_ != "cluster_entry_guard" {
		t.Fatalf("alloy 成员主机应拦截，got %d %s", code, code_)
	}
	telegrafCfg := "[agent]\n  interval = \"10s\"\n[[outputs.http]]\n  url = \"http://192.0.2.99:8428/api/v1/write\"\n"
	if code, code_, _ := guardApply(t, s, guardApplyBody(7, "telegraf", "output_url", telegrafCfg, manualDS)); code != http.StatusConflict || code_ != "cluster_entry_guard" {
		t.Fatalf("telegraf 成员主机应拦截，got %d %s", code, code_)
	}
	// 指向组入口 → 放行（守卫不触发；compose 单值改写照常走）
	if code, code_, msg := guardApply(t, s, guardApplyBody(7, "alloy", "remote_write", alloyCfg, vmauthDS)); code != http.StatusOK {
		t.Fatalf("alloy 指向组入口应放行，got %d %s %s", code, code_, msg)
	}
	if code, code_, msg := guardApply(t, s, guardApplyBody(7, "telegraf", "output_url", telegrafCfg, vmauthDS)); code != http.StatusOK {
		t.Fatalf("telegraf 指向组入口应放行，got %d %s %s", code, code_, msg)
	}
}

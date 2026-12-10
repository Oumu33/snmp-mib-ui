// clusterdeploy_test.go —— M-03 缺口批 repo 单测：集群组账状态机 / 整组原子建单（禁半组落地）/
// 模板集群档位登记闸（④扩容标注定版归一）。
package repo

import (
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func clusterTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "cluster.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func TestClusterGroupLifecycle(t *testing.T) {
	db := clusterTestDB(t)
	actor := AuditActor{Name: "tester"}
	gid, err := db.CreateClusterDeployGroup(CreateClusterDeployGroupParams{
		TemplateID: 7, TemplateName: "vm-cluster", TemplateVersion: 2, Tier: "mixed",
		SpecSnapshot: []byte(`{"tier":"mixed","shards":2,"replication_factor":2,"nodes":[]}`),
		ScaleNote:    model.ClusterScaleAnnotation, Actor: actor,
	})
	if err != nil {
		t.Fatalf("建组: %v", err)
	}
	g, err := db.GetClusterDeployGroup(gid)
	if err != nil || g == nil {
		t.Fatalf("回读组: %v", err)
	}
	if g.Status != model.ClusterGroupPlanning {
		t.Fatalf("新组应 planning: %s", g.Status)
	}
	if g.OrderIDs == nil || len(g.OrderIDs) != 0 {
		t.Fatalf("空集应为空数组禁 null: %+v", g.OrderIDs)
	}
	if g.ScaleNote != model.ClusterScaleAnnotation {
		t.Fatalf("④扩容标注应随组落账: %s", g.ScaleNote)
	}
	// 绑订单 → dispatched；绑定后禁再迁 failed_planning（状态机闸）
	if err := db.BindClusterGroupOrders(gid, []int64{11, 12}, actor); err != nil {
		t.Fatalf("绑订单: %v", err)
	}
	g, _ = db.GetClusterDeployGroup(gid)
	if g.Status != model.ClusterGroupDispatched || len(g.OrderIDs) != 2 || g.OrderIDs[0] != 11 {
		t.Fatalf("dispatched 形态不对: %+v", g)
	}
	if err := db.MarkClusterGroupFailedPlanning(gid, "x", actor); err == nil {
		t.Fatalf("dispatched 态禁迁 failed_planning（状态机闸缺位）")
	}
	// 终判落账：非绿 → verdict_nongreen；再落绿 → verdict_green（复判覆盖，可查可追溯）
	if err := db.SaveClusterGroupVerdict(gid, []byte(`{"overall":"nongreen"}`), false, actor); err != nil {
		t.Fatalf("落非绿终判: %v", err)
	}
	g, _ = db.GetClusterDeployGroup(gid)
	if g.Status != model.ClusterGroupVerdictNongreen {
		t.Fatalf("应 verdict_nongreen: %s", g.Status)
	}
	if err := db.SaveClusterGroupVerdict(gid, []byte(`{"overall":"green"}`), true, actor); err != nil {
		t.Fatalf("复判落绿: %v", err)
	}
	g, _ = db.GetClusterDeployGroup(gid)
	if g.Status != model.ClusterGroupVerdictGreen {
		t.Fatalf("复判应 verdict_green: %s", g.Status)
	}
	if len(g.Verdict) == 0 {
		t.Fatalf("终判落账后 verdict 应非空")
	}
	// 整群回滚落账：迁 rolled_back；2026-12-09 改版起 verdict 不再清——
	// 部署终判是带时点的历史事实，保留原判、回滚验空另行合并（rollback_check）。
	if err := db.MarkClusterGroupRolledBack(gid, []int64{21}, actor); err != nil {
		t.Fatalf("整群回滚落账: %v", err)
	}
	g, _ = db.GetClusterDeployGroup(gid)
	if g.Status != model.ClusterGroupRolledBack {
		t.Fatalf("回滚后应 rolled_back: %s", g.Status)
	}
	if len(g.Verdict) == 0 {
		t.Fatalf("回滚后 verdict 应保留部署终判原记录（2026-12-09 改版）")
	}
	// 规划失败态落账（planning → failed_planning）
	gid2, _ := db.CreateClusterDeployGroup(CreateClusterDeployGroupParams{
		TemplateID: 7, TemplateName: "vm-cluster", TemplateVersion: 2, Tier: "mixed",
		SpecSnapshot: []byte(`{}`), Actor: actor})
	if err := db.MarkClusterGroupFailedPlanning(gid2, "节点 1（host_id=9）: 主机不存在", actor); err != nil {
		t.Fatalf("落失败账: %v", err)
	}
	g2, _ := db.GetClusterDeployGroup(gid2)
	if g2.Status != model.ClusterGroupFailedPlanning || !strings.Contains(g2.FailureDetail, "host_id=9") {
		t.Fatalf("failed_planning 形态不对: %+v", g2)
	}
}

// TestCreateOrdersAtomic 整组原子建单：第二单 idempotency_key UNIQUE 冲突（plan_hash 与
// 幂等键异值的预置形态）→ 事务整体回滚，第一单零落库——禁半组落地的库侧最后防线实证。
func TestCreateOrdersAtomic(t *testing.T) {
	db := clusterTestDB(t)
	ts := now()
	// 预置陷阱：idempotency_key='h2' 被占（plan_hash='OTHER' 与入参哈希不同 → SELECT 不命中 →
	// INSERT 撞 idempotency_key UNIQUE）
	if _, err := db.Exec(`INSERT INTO deploy_orders(order_type,plan_hash,status,idempotency_key,created_at)
		VALUES('install','OTHER','queued','h2',?)`, ts); err != nil {
		t.Fatalf("预置陷阱单: %v", err)
	}
	params := []CreateOrderParams{
		{OrderType: "install", PlanHash: "h1", Targets: []byte(`{}`), Steps: []byte(`{}`), Actor: AuditActor{Name: "tester"}},
		{OrderType: "install", PlanHash: "h2", Targets: []byte(`{}`), Steps: []byte(`{}`), Actor: AuditActor{Name: "tester"}},
	}
	if _, _, err := db.CreateOrdersAtomic(params); err == nil {
		t.Fatalf("第二单撞 UNIQUE 应报错（触发整组回滚）")
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM deploy_orders WHERE plan_hash='h1'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("原子回滚后 h1 零落库（禁半组落地）: n=%d err=%v", n, err)
	}
	// 全新批次整组建单成功：两单同事务落行
	if _, _, err := db.CreateOrdersAtomic([]CreateOrderParams{
		{OrderType: "install", PlanHash: "k1", Targets: []byte(`{}`), Steps: []byte(`{}`), Actor: AuditActor{Name: "tester"}},
		{OrderType: "install", PlanHash: "k2", Targets: []byte(`{}`), Steps: []byte(`{}`), Actor: AuditActor{Name: "tester"}},
	}); err != nil {
		t.Fatalf("整组建单: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM deploy_orders WHERE plan_hash IN ('k1','k2')`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("整组建单应两单齐落: n=%d err=%v", n, err)
	}
}

// TestTemplateClusterSpecGate 模板集群档位登记闸：合法档位归一落库（④扩容标注定版文本随档），
// 非法档位 422 等价错误零落库，非集群模板（无 cluster_spec）不受影响。
func TestTemplateClusterSpecGate(t *testing.T) {
	db := clusterTestDB(t)
	actor := AuditActor{Name: "tester"}
	spec := `{"tier":"mixed","shards":2,"replication_factor":2,"nodes":[{"host_id":1,"roles":["insert","select","storage"]},{"host_id":2,"roles":["insert","select","storage"]}]}`
	tpl, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "vm-cluster", ClusterSpec: &spec}, actor)
	if err != nil {
		t.Fatalf("建集群模板: %v", err)
	}
	if tpl.ClusterSpec == nil || !strings.Contains(*tpl.ClusterSpec, "扩容标注") {
		t.Fatalf("④扩容标注应随档归一落库: %v", tpl.ClusterSpec)
	}
	if !strings.Contains(*tpl.ClusterSpec, `"replication_factor":2`) {
		t.Fatalf("档位参数应逐位在册: %s", *tpl.ClusterSpec)
	}
	bad := `{"tier":"mixed","shards":5,"replication_factor":2,"nodes":[]}`
	if _, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "bad-cluster", ClusterSpec: &bad}, actor); err == nil {
		t.Fatalf("分片数与 storage 节点数不一致应拒收")
	}
	notJSON := `{oops`
	if _, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "bad-json", ClusterSpec: &notJSON}, actor); err == nil {
		t.Fatalf("非 JSON 档位应拒收")
	}
	// 改版：档位更新落新版本行；非法更新拒收
	newSpec := strings.Replace(spec, `"replication_factor":2`, `"replication_factor":1`, 1)
	tpl2, err := db.UpdateDeployPlanTemplate(tpl.ID, DptWriteParams{ClusterSpec: &newSpec}, actor)
	if err != nil || tpl2.Version != tpl.Version+1 {
		t.Fatalf("改版应落新版本行: %+v err=%v", tpl2, err)
	}
	worse := strings.Replace(spec, `"shards":2`, `"shards":9`, 1)
	if _, err := db.UpdateDeployPlanTemplate(tpl.ID, DptWriteParams{ClusterSpec: &worse}, actor); err == nil {
		t.Fatalf("改版非法档位应拒收")
	}
}

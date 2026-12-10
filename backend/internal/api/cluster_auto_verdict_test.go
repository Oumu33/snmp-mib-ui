// cluster_auto_verdict_test.go ——  自动终判三面：
// 部署批次全成功自动落判且同批只触发一次 / 整群回滚批次自动落判 /
// 终判未跑成时错误显形（未评估不伪装、失败不重试刷屏）。
package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// autoVerdictGroup 造一个 dry_run 两节点组并回组 ID 与订单集。
func autoVerdictGroup(t *testing.T, s *Server) (int64, []int64) {
	t.Helper()
	tpl := createClusterTemplate(t, s, clusterSpecTwoNode)
	w := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(tpl.ID)+`,"exec_mode":"dry_run","scale_ack":true}`)
	var resp struct {
		Orders []int64                  `json:"orders"`
		Data   model.ClusterDeployGroup `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || len(resp.Orders) != 2 {
		t.Fatalf("前置整组下发: %v", err)
	}
	return resp.Data.ID, resp.Orders
}

func setOrdersStatus(t *testing.T, s *Server, ids []int64, status string) {
	t.Helper()
	for _, id := range ids {
		if _, err := s.DB.Exec(`UPDATE deploy_orders SET status=? WHERE id=?`, status, id); err != nil {
			t.Fatalf("置订单 %d 状态: %v", id, err)
		}
	}
}

func groupRow(t *testing.T, s *Server, id int64) *model.ClusterDeployGroup {
	t.Helper()
	g, err := s.DB.GetClusterDeployGroup(id)
	if err != nil || g == nil {
		t.Fatalf("回读组 %d: %v", id, err)
	}
	return g
}

func TestAutoVerdictDeployBatchFiresOnce(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, orders := autoVerdictGroup(t, s)
	setOrdersStatus(t, s, orders, model.OrderSucceeded)
	s.ClusterProber = &fixedProber{state: model.ClusterProbeUp}

	s.scanClusterAutoVerdict(context.Background())
	g := groupRow(t, s, gid)
	if g.Status != model.ClusterGroupVerdictGreen {
		t.Fatalf("部署批次全成功应自动落绿: %s", g.Status)
	}
	if !strings.Contains(string(g.Verdict), `"trigger":"auto_deploy"`) {
		t.Fatalf("终判应标 auto_deploy: %s", g.Verdict)
	}
	if g.AutoVerdictKey == "" || g.AutoVerdictAt == nil || g.AutoVerdictError != "" {
		t.Fatalf("自动记账应落键/时刻且无错误: key=%q at=%v err=%q", g.AutoVerdictKey, g.AutoVerdictAt, g.AutoVerdictError)
	}
	var v1 string
	_ = s.DB.QueryRow(`SELECT verdict FROM cluster_deploy_groups WHERE id=?`, gid).Scan(&v1)

	// 同批再扫不许重跑（幂等）：终判原文与事件数不变。
	s.scanClusterAutoVerdict(context.Background())
	var v2 string
	_ = s.DB.QueryRow(`SELECT verdict FROM cluster_deploy_groups WHERE id=?`, gid).Scan(&v2)
	if v1 != v2 {
		t.Fatalf("同批重复触发改写了终判:\n%s\n%s", v1, v2)
	}
	if n := countEvents(t, s, "cluster_group_verdict"); n != 1 {
		t.Fatalf("自动终判事件应恰 1 条: %d", n)
	}
}

func TestAutoVerdictWaitsForAllSucceeded(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, orders := autoVerdictGroup(t, s)
	setOrdersStatus(t, s, orders[:1], model.OrderSucceeded)
	s.ClusterProber = &fixedProber{state: model.ClusterProbeUp}

	s.scanClusterAutoVerdict(context.Background())
	g := groupRow(t, s, gid)
	if g.Status != model.ClusterGroupDispatched || len(g.Verdict) != 0 {
		t.Fatalf("批次未全成功不许自动终判: status=%s verdict=%s", g.Status, g.Verdict)
	}
	if g.AutoVerdictKey != "" {
		t.Fatalf("未触发不许落批次键: %q", g.AutoVerdictKey)
	}
}

func TestAutoVerdictRollbackBatch(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, orders := autoVerdictGroup(t, s)
	setOrdersStatus(t, s, orders, model.OrderSucceeded)
	// 整群回滚落账：退役单集 901/902（直接种已成功退役单）。
	ts := nowMs()
	for _, rid := range []int64{901, 902} {
		if _, err := s.DB.Exec(`INSERT INTO deploy_orders(id,order_type,plan_hash,status,targets,steps,created_at)
			VALUES(?,'uninstall','-rb','succeeded','{}','{}',?)`, rid, ts); err != nil {
			t.Fatalf("种退役单 %d: %v", rid, err)
		}
	}
	if err := s.DB.MarkClusterGroupRolledBack(gid, []int64{901, 902}, repo.AuditActor{Name: "tester"}); err != nil {
		t.Fatalf("回滚落账: %v", err)
	}
	s.ClusterProber = &fixedProber{state: model.ClusterProbeUnknown}

	s.scanClusterAutoVerdict(context.Background())
	g := groupRow(t, s, gid)
	// 新口径（2026-12-09 组 27 误判修正）：回滚批次只跑验空检查——判净空
	// 不判健康，结论进 verdict.rollback_check，不再生成部署式终判。
	var v model.ClusterVerdict
	if err := json.Unmarshal(g.Verdict, &v); err != nil || v.RollbackCheck == nil {
		t.Fatalf("回滚批次应落验空结论（rollback_check）: status=%s verdict=%s err=%v", g.Status, g.Verdict, err)
	}
	if v.RollbackCheck.Overall != "clean" {
		t.Fatalf("无残留实例时验空应为 clean: %s", g.Verdict)
	}
	if v.Trigger == "auto_rollback" {
		t.Fatalf("不应再生成部署式 auto_rollback 终判: %s", g.Verdict)
	}
	// status 保 rolled_back（流程态不动）。
	if g.Status != model.ClusterGroupRolledBack {
		t.Fatalf("验空后 status 应保 rolled_back: %s", g.Status)
	}
	// 同批不重复触发：再扫一轮验空时点不变。
	s.scanClusterAutoVerdict(context.Background())
	g2 := groupRow(t, s, gid)
	var v2 model.ClusterVerdict
	_ = json.Unmarshal(g2.Verdict, &v2)
	if v2.RollbackCheck == nil || v2.RollbackCheck.EvaluatedAt != v.RollbackCheck.EvaluatedAt {
		t.Fatalf("同批验空不应重复触发: before=%s after=%s", g.Verdict, g2.Verdict)
	}
}

// TestRollbackCheckPreservesDeployVerdict 部署终判先行落绿后整群回滚：
// 验空合并不得覆盖部署终判本体（组 27 事故的回归钉）。
func TestRollbackCheckPreservesDeployVerdict(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, orders := autoVerdictGroup(t, s)
	setOrdersStatus(t, s, orders, model.OrderSucceeded)
	s.ClusterProber = &fixedProber{state: model.ClusterProbeUp}
	s.scanClusterAutoVerdict(context.Background())
	g := groupRow(t, s, gid)
	var dv model.ClusterVerdict
	_ = json.Unmarshal(g.Verdict, &dv)
	if dv.Overall != "green" {
		t.Fatalf("前置部署终判应落绿: %s", g.Verdict)
	}
	ts := nowMs()
	for _, rid := range []int64{911, 912} {
		if _, err := s.DB.Exec(`INSERT INTO deploy_orders(id,order_type,plan_hash,status,targets,steps,created_at)
			VALUES(?,'uninstall','-rb2','succeeded','{}','{}',?)`, rid, ts); err != nil {
			t.Fatalf("种退役单 %d: %v", rid, err)
		}
	}
	if err := s.DB.MarkClusterGroupRolledBack(gid, []int64{911, 912}, repo.AuditActor{Name: "tester"}); err != nil {
		t.Fatalf("回滚落账: %v", err)
	}
	s.scanClusterAutoVerdict(context.Background())
	g = groupRow(t, s, gid)
	var v model.ClusterVerdict
	_ = json.Unmarshal(g.Verdict, &v)
	if v.Overall != "green" || v.EvaluatedAt != dv.EvaluatedAt {
		t.Fatalf("部署终判本体应原样保留: before=%s after=%s", dv.Overall, g.Verdict)
	}
	if v.RollbackCheck == nil || v.RollbackCheck.Overall != "clean" {
		t.Fatalf("验空结论应合并进来且为 clean: %s", g.Verdict)
	}
	if g.Status != model.ClusterGroupRolledBack {
		t.Fatalf("status 应保 rolled_back: %s", g.Status)
	}
}

// TestRollbackCheckRestoresClobberedVerdict 存量误判组自愈：verdict 已被
// auto_rollback 误判覆盖（trigger=auto_rollback）时，据更早的终判事件
// 恢复部署终判结论与时点，再合并验空结论。
func TestRollbackCheckRestoresClobberedVerdict(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, orders := autoVerdictGroup(t, s)
	setOrdersStatus(t, s, orders, model.OrderSucceeded)
	ts := nowMs()
	for _, rid := range []int64{921, 922} {
		if _, err := s.DB.Exec(`INSERT INTO deploy_orders(id,order_type,plan_hash,status,targets,steps,created_at)
			VALUES(?,'uninstall','-rb3','succeeded','{}','{}',?)`, rid, ts); err != nil {
			t.Fatalf("种退役单 %d: %v", rid, err)
		}
	}
	if err := s.DB.MarkClusterGroupRolledBack(gid, []int64{921, 922}, repo.AuditActor{Name: "tester"}); err != nil {
		t.Fatalf("回滚落账: %v", err)
	}
	// 种误判 verdict（13:07 形态）＋更早的部署终判事件（13:03 通过）。
	clobberedAt := ts + 240000
	clobbered := `{"overall":"nongreen","conditions":{},"unknown_nodes":[],"probes":[],"evaluated_at":` +
		int64Str(clobberedAt) + `,"note":"整组不涂绿","trigger":"auto_rollback"}`
	if _, err := s.DB.Exec(`UPDATE cluster_deploy_groups SET verdict=? WHERE id=?`, clobbered, gid); err != nil {
		t.Fatalf("种误判 verdict: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO platform_events(kind,severity,title,detail,source,ref_type,ref_id,created_at)
		VALUES('cluster_group_verdict','info','集群部署组 终判：整组可用（恢复测试）','条件明细','deploy','cluster_deploy_group',?,?)`,
		gid, ts+60000); err != nil {
		t.Fatalf("种终判事件: %v", err)
	}
	s.scanClusterAutoVerdict(context.Background())
	g := groupRow(t, s, gid)
	var v model.ClusterVerdict
	_ = json.Unmarshal(g.Verdict, &v)
	if v.Overall != "green" || v.Trigger != "auto_deploy" || v.EvaluatedAt != ts+60000 {
		t.Fatalf("部署终判应据事件恢复为 green/auto_deploy/事件时点: %s", g.Verdict)
	}
	if !strings.Contains(v.Note, "恢复") {
		t.Fatalf("恢复须在 note 里留痕: %s", v.Note)
	}
	if v.RollbackCheck == nil || v.RollbackCheck.Overall != "clean" {
		t.Fatalf("验空结论应合并进来: %s", g.Verdict)
	}
}

func TestAutoVerdictErrorVisible(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, orders := autoVerdictGroup(t, s)
	setOrdersStatus(t, s, orders, model.OrderSucceeded)
	if _, err := s.DB.Exec(`UPDATE cluster_deploy_groups SET spec_snapshot='{bad' WHERE id=?`, gid); err != nil {
		t.Fatalf("弄坏 spec: %v", err)
	}
	s.ClusterProber = &fixedProber{state: model.ClusterProbeUp}

	s.scanClusterAutoVerdict(context.Background())
	g := groupRow(t, s, gid)
	if len(g.Verdict) != 0 || g.Status != model.ClusterGroupDispatched {
		t.Fatalf("终判未跑成不许伪装结果态: status=%s verdict=%s", g.Status, g.Verdict)
	}
	if g.AutoVerdictError == "" {
		t.Fatalf("自动终判失败原因应显形于组行")
	}
	if n := countEvents(t, s, "cluster_group_auto_verdict_failed"); n != 1 {
		t.Fatalf("失败应进事件中心恰 1 条: %d", n)
	}
	// 已落键：后续扫描不许反复重试刷事件。
	s.scanClusterAutoVerdict(context.Background())
	if n := countEvents(t, s, "cluster_group_auto_verdict_failed"); n != 1 {
		t.Fatalf("同批失败不许重复触发: %d", n)
	}
}

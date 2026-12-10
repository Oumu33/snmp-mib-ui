package api

//  整群滚动升级状态机锚点：逐节点推进（建单→成功→下一节点）、
// 节点失败停滚如实落 stopped、含 auth 节点最后滚、节点内角色安全序。
// 订单状态直接种库（执行面由活验覆盖），本测只验编排状态机。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// upgradeGroupFixture 在 clusterAPITestServer 夹具（主机 1/2、组件 91-93）之上
// 补 vmauth 组件与四组件新旧两版，并落一个 dispatched 组＋实例行。
// 返回组 id 与四组件新版 pins。
func upgradeGroupFixture(t *testing.T, s *Server) (int64, map[string]int64) {
	t.Helper()
	ts := nowMs()
	if _, err := s.DB.Exec(`INSERT INTO components(id,key,name,display_name,role,origin,optional,tier,category,
		digest_pending,data_mode_applies,health_probe,ports,depends_on,config_files,effect_mode,scan_evidence,created_at)
		VALUES(94,'vmauth','vmauth','vmauth','VictoriaMetrics 集群','platform_extension',1,'extension','storage',
		0,0,'{"type":"http_endpoint","endpoint":"/health","verified":false}','[{"port":8427,"protocol":"http","exposure":"t"}]','[]','[]','pending_verify','{"primary_compose_refs":[]}',?)`, ts); err != nil {
		t.Fatalf("补 vmauth 组件: %v", err)
	}
	compIDs := map[string]int64{"vminsert": 91, "vmselect": 92, "vmstorage": 93, "vmauth": 94}
	oldIDs, newIDs := map[string]int64{}, map[string]int64{}
	for key, cid := range compIDs {
		oid, err := s.DB.ImportVersionWithAudit(cid, repo.ImportVersionInput{Version: "v1.0.0", ImageDigest: strings.Repeat("a", 64), Note: "t"}, repo.AuditActor{Name: "t"})
		if err != nil {
			t.Fatalf("旧版入库 %s: %v", key, err)
		}
		nid, err := s.DB.ImportVersionWithAudit(cid, repo.ImportVersionInput{Version: "v2.0.0", ImageDigest: strings.Repeat("b", 64), Note: "t"}, repo.AuditActor{Name: "t"})
		if err != nil {
			t.Fatalf("新版入库 %s: %v", key, err)
		}
		oldIDs[key], newIDs[key] = oid, nid
	}
	spec := model.ClusterSpec{Tier: model.ClusterTierMixed, Shards: 2, ReplicationFactor: 1,
		Nodes: []model.ClusterNodeSpec{
			{HostID: 1, Roles: []string{model.ClusterRoleStorage, model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleAuth}},
			{HostID: 2, Roles: []string{model.ClusterRoleStorage}},
		}}
	raw, _ := json.Marshal(spec)
	gid, err := s.DB.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateName: "-up", Tier: model.ClusterTierMixed, SpecSnapshot: raw,
		ScaleNote: model.ClusterScaleAnnotation, Actor: repo.AuditActor{Name: "tester"},
	})
	if err != nil {
		t.Fatalf("建组: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE cluster_deploy_groups SET status='dispatched' WHERE id=?`, gid); err != nil {
		t.Fatal(err)
	}
	for _, hn := range []struct {
		h    int64
		keys []string
	}{{1, []string{"vmstorage", "vminsert", "vmselect", "vmauth"}}, {2, []string{"vmstorage"}}} {
		for _, k := range hn.keys {
			if _, err := s.DB.Exec(`INSERT INTO component_instances(component_id,host_id,version_id,expected_version,status,created_at,updated_at)
				VALUES(?,?,?, 'v1.0.0', 'running', 1, 1)`, compIDs[k], hn.h, oldIDs[k]); err != nil {
				t.Fatalf("种实例 %s@%d: %v", k, hn.h, err)
			}
		}
	}
	return gid, newIDs
}

func TestClusterUpgradeStateMachine(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, pins := upgradeGroupFixture(t, s)
	g := groupRow(t, s, gid)
	st := &ClusterUpgradeState{Status: "rolling", Direction: "upgrade", TargetVersion: "v2.0.0",
		ExecMode: model.ExecModeExec, StartedAt: 1, OrderIDs: []int64{},
		Nodes: []ClusterUpgradeNode{
			{HostID: 2, Pins: map[string]int64{"vmstorage": pins["vmstorage"]}},
			{HostID: 1, Pins: map[string]int64{"vmstorage": pins["vmstorage"], "vminsert": pins["vminsert"], "vmselect": pins["vmselect"], "vmauth": pins["vmauth"]}},
		},
		PreVersions: map[string]map[string]ClusterPinSnap{}}
	if err := s.saveClusterUpgradeState(g, st); err != nil {
		t.Fatalf("落状态: %v", err)
	}
	// 第一步：给第一节点建单（不推进）。
	s.advanceClusterUpgrade(context.Background(), g, st)
	if st.Nodes[0].OrderID == 0 || st.Current != 0 {
		t.Fatalf("应先给第一节点建单: %+v", st.Nodes[0])
	}
	// 单成功 → 推进并给第二节点建单。
	if _, err := s.DB.Exec(`UPDATE deploy_orders SET status='succeeded' WHERE id=?`, st.Nodes[0].OrderID); err != nil {
		t.Fatal(err)
	}
	s.advanceClusterUpgrade(context.Background(), g, st)
	if st.Current != 1 {
		t.Fatalf("第一节点成功后应推进: current=%d", st.Current)
	}
	// 推进与建单分两步（扫描器一轮一步）：再推一轮才给第二节点建单。
	s.advanceClusterUpgrade(context.Background(), g, st)
	if st.Nodes[1].OrderID == 0 {
		t.Fatalf("第二轮应给第二节点建单: node1=%+v", st.Nodes[1])
	}
	// 第二单的步骤序：vmstorage 的步必须排在 vmauth 之前（节点内安全序）。
	var stepsRaw string
	if err := s.DB.QueryRow(`SELECT steps FROM deploy_orders WHERE id=?`, st.Nodes[1].OrderID).Scan(&stepsRaw); err != nil {
		t.Fatal(err)
	}
	var stepsObj struct {
		Hosts []struct {
			Steps []struct {
				ComponentKey string `json:"component_key"`
				Seq          int64  `json:"seq"`
			} `json:"steps"`
		} `json:"hosts"`
	}
	if err := json.Unmarshal([]byte(stepsRaw), &stepsObj); err != nil || len(stepsObj.Hosts) == 0 {
		t.Fatalf("步骤解析: %v", err)
	}
	seqOf := map[string]int64{}
	for _, stp := range stepsObj.Hosts[0].Steps {
		if _, ok := seqOf[stp.ComponentKey]; !ok {
			seqOf[stp.ComponentKey] = stp.Seq
		}
	}
	if !(seqOf["vmstorage"] < seqOf["vminsert"] && seqOf["vminsert"] < seqOf["vmselect"] && seqOf["vmselect"] < seqOf["vmauth"]) {
		t.Fatalf("节点内序应 storage→insert→select→auth: %v", seqOf)
	}
	// 第二单失败 → 停滚如实。
	if _, err := s.DB.Exec(`UPDATE deploy_orders SET status='failed' WHERE id=?`, st.Nodes[1].OrderID); err != nil {
		t.Fatal(err)
	}
	s.advanceClusterUpgrade(context.Background(), g, st)
	if st.Status != "stopped" || !strings.Contains(st.StopReason, "混合版本") {
		t.Fatalf("失败应停滚且如实落原因: status=%s reason=%s", st.Status, st.StopReason)
	}
	persisted := parseClusterUpgradeState(groupRow(t, s, gid))
	if persisted == nil || persisted.Status != "stopped" || len(persisted.OrderIDs) != 2 {
		t.Fatalf("停滚状态应落库: %+v", persisted)
	}
}

func TestClusterUpgradeRollOrderAuthLast(t *testing.T) {
	spec := &model.ClusterSpec{Nodes: []model.ClusterNodeSpec{
		{HostID: 11, Roles: []string{model.ClusterRoleStorage, model.ClusterRoleAuth}},
		{HostID: 12, Roles: []string{model.ClusterRoleStorage}},
		{HostID: 13, Roles: []string{model.ClusterRoleInsert}},
	}}
	got := rollNodeOrder(spec)
	if got[2].HostID != 11 || got[0].HostID != 12 || got[1].HostID != 13 {
		t.Fatalf("含 auth 节点应最后滚、其余保 spec 序: %+v", got)
	}
	if !(clusterRoleRank["vmstorage"] < clusterRoleRank["vminsert"] &&
		clusterRoleRank["vminsert"] < clusterRoleRank["vmselect"] &&
		clusterRoleRank["vmselect"] < clusterRoleRank["vmauth"]) {
		t.Fatal("节点内角色安全序错位")
	}
}

// TestClusterIsolationPortsOffsetOncePerNode  活验回归锚点：多节点隔离组
// 逐节点端口只偏移一次（共享组件快照曾让第二节点被偏移两次）。
func TestClusterIsolationPortsOffsetOncePerNode(t *testing.T) {
	s := clusterAPITestServer(t)
	// 先建一组占位（领隔离基 0），第二组领基 1。
	tpl := createClusterTemplate(t, s, clusterSpecTwoNode)
	w := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(tpl.ID)+`,"exec_mode":"dry_run","scale_ack":true}`)
	if w.Code != 201 && w.Code != 202 && w.Code != 200 {
		t.Fatalf("占位组建组: %d %s", w.Code, w.Body.String()[:200])
	}
	w2 := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(tpl.ID)+`,"exec_mode":"dry_run","scale_ack":true}`)
	var resp struct {
		Orders []int64 `json:"orders"`
		Data   struct {
			IsolationBase int `json:"isolation_base"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &resp); err != nil || len(resp.Orders) != 2 {
		t.Fatalf("第二组建组: %v code=%d body=%s", err, w2.Code, w2.Body.String()[:300])
	}
	if resp.Data.IsolationBase != 1 {
		t.Fatalf("第二组隔离基应为 1: %d", resp.Data.IsolationBase)
	}
	for _, oid := range resp.Orders {
		o, err := s.DB.GetOrder(oid)
		if err != nil || o == nil {
			t.Fatalf("读订单 %d: %v", oid, err)
		}
		var plan model.OrderTargetPlan
		if err := json.Unmarshal(o.Targets, &plan); err != nil {
			t.Fatalf("解析订单 %d 计划: %v", oid, err)
		}
		for _, p := range plan.Components["vmstorage"].Ports {
			if p.Port == 8482+200 || p.Port == 8400+200 {
				t.Fatalf("订单 %d 端口被偏移两次: %d", oid, p.Port)
			}
		}
		found := false
		for _, p := range plan.Components["vmstorage"].Ports {
			if p.Port == 8482+100 {
				found = true
			}
		}
		if !found {
			t.Fatalf("订单 %d vmstorage 端口应偏移一次到 8582: %+v", oid, plan.Components["vmstorage"].Ports)
		}
	}
}

// TestClusterUpgradeOrderPortsIsolated  活验修复三回归：隔离组升级单的
// 计划端口必须与安装单同口径偏移（漏偏移时 compose 重生成绑回基准口、
// 与同机存量组冲突，up 与判败恢复双双失败）。
func TestClusterUpgradeOrderPortsIsolated(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, pins := upgradeGroupFixture(t, s)
	if _, err := s.DB.Exec(`UPDATE cluster_deploy_groups SET isolation_base=2 WHERE id=?`, gid); err != nil {
		t.Fatal(err)
	}
	g := groupRow(t, s, gid)
	st := &ClusterUpgradeState{Status: "rolling", Direction: "upgrade", TargetVersion: "v2.0.0", ExecMode: model.ExecModeExec}
	node := &ClusterUpgradeNode{HostID: 1, Pins: map[string]int64{"vmstorage": pins["vmstorage"]}}
	oid, err := s.createClusterNodeUpgradeOrder(g, st, node)
	if err != nil {
		t.Fatalf("建升级单: %v", err)
	}
	o, err := s.DB.GetOrder(oid)
	if err != nil || o == nil {
		t.Fatalf("读升级单: %v", err)
	}
	var plan model.OrderTargetPlan
	if err := json.Unmarshal(o.Targets, &plan); err != nil {
		t.Fatalf("解析计划: %v", err)
	}
	if plan.ClusterBase != 2 {
		t.Fatalf("升级单隔离基应为 2: %d", plan.ClusterBase)
	}
	found := false
	for _, p := range plan.Components["vmstorage"].Ports {
		if p.Port == 8482 {
			t.Fatalf("升级单端口未偏移（基准口 8482 在场）")
		}
		if p.Port == 8482+200 {
			found = true
		}
	}
	if !found {
		t.Fatalf("升级单 vmstorage 端口应偏移到 8682: %+v", plan.Components["vmstorage"].Ports)
	}
}

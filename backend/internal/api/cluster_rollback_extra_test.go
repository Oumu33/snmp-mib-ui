// cluster_rollback__test.go ——  退役化身解析三面统一回归（第八轮复判
// 阻塞项；2026-12-01 全下线实战 C.10 三形态的夹具复演）：
//
//	A. inst 19 形态：隔离组（base=1）对级主张 × 基础行在场 × 组化身行已退役——
//	   批量守卫不得再按对误拦基础行（行级身份：基础行不是隔离组化身）；组回滚
//	   不得再报 rollback_no_orders——化身已全部不在场应零新单落 rolled_back 并显形。
//	B. 存量组（base=0）守卫保留：基础行确为该组化身时批量仍拦、组回滚真建单。
//	C. 残留未竟：成员对化身在场但建单被拦（组件不在注册表）→ 组账落
//	   rollback_incomplete、不落 rolled_back、残留逐对点名；且可再次回滚（不 422）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// seedRow 带落位名的实例行（unit_name=mibui-<slug>.service），返回行 id。
func seedRow(t *testing.T, s *Server, compID, hostID int64, slug, status string, updatedAt int64) int64 {
	t.Helper()
	res, err := s.DB.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	   VALUES(?,?,?,?,?,?,?,?)`, compID, hostID, "mibui-"+slug, "na", "mibui-"+slug+".service", status, updatedAt-1000, updatedAt)
	if err != nil {
		t.Fatalf("种实例行 %s: %v", slug, err)
	}
	id, _ := res.LastInsertId()
	return id
}

// seedGroup 建组＋绑定一张覆盖 (host, keys) 的订单＋钉隔离基，返回组 id。
// 订单计划哈希走真实解析器（keys 须已注册）；cc 等未注册键走手写计划路径见
// seedGroupRaw。
func seedGroup(t *testing.T, s *Server, hostID int64, keys []string, base int, comps map[string]model.Component) int64 {
	t.Helper()
	oid := seedHistoricalRetireOrder(t, s, keys, hostID, "execute", "succeeded", comps)
	gid, err := s.DB.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: 1, TemplateName: "vm-cluster", TemplateVersion: 1, Tier: "mixed",
		SpecSnapshot: json.RawMessage(`{"tier":"mixed"}`), Actor: repo.AuditActor{Name: "-test"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE cluster_deploy_groups SET isolation_base=? WHERE id=?`, base, gid); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.BindClusterGroupOrders(gid, []int64{oid}, repo.AuditActor{Name: "-test"}); err != nil {
		t.Fatal(err)
	}
	return gid
}

func callRollback(t *testing.T, s *Server, gid int64) (int, map[string]any) {
	t.Helper()
	w := callEndpointParams(t, s, s.handleRollbackClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups/:id/rollback",
		"", gin.Params{{Key: "id", Value: strconv.FormatInt(gid, 10)}})
	return w.Code, gateRespMap(t, w.Body.Bytes())
}

func groupStatus(t *testing.T, s *Server, gid int64) string {
	t.Helper()
	var st string
	if err := s.DB.QueryRow(`SELECT status FROM cluster_deploy_groups WHERE id=?`, gid).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// A. inst 19 形态复演。
func TestInst19FormDeadlockBroken(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}
	// 隔离组 base=1 覆盖 (host,bb)；其化身行 -g1 已退役；基础行在场 running。
	gid := seedGroup(t, s, hostID, []string{"bb"}, 1, comps)
	seedRow(t, s, 9001, hostID, "bb-g1", "undeployed", 1700000001000)
	baseRow := seedRow(t, s, 9001, hostID, "bb", "running", 1700000002000)

	// (1) 批量退役基础行：不得再被「组 #N 成员」对级误拦——基础行不是隔离组化身。
	w := callEndpoint(t, s, s.handleBatchRetireInstances, model.RoleAdmin, "POST", "/api/component-instances/batch-retire",
		fmt.Sprintf(`{"instance_ids":[%d]}`, baseRow))
	if w.Code != http.StatusOK {
		t.Fatalf("批量退役应 200，实得 %d body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	items := resp["data"].(map[string]any)["results"].([]any)
	item := items[0].(map[string]any)
	if ok, _ := item["ok"].(bool); !ok {
		t.Fatalf("基础行应放行真建单，实得 reason=%v", item["reason"])
	}

	// (2) 组回滚：化身行已全部不在场——零新单落 rolled_back 并在 note 显形，
	// 不得再 422 rollback_no_orders。
	code, rresp := callRollback(t, s, gid)
	if code != http.StatusAccepted {
		t.Fatalf("组回滚应 202，实得 %d resp=%v", code, rresp)
	}
	ids := rresp["data"].(map[string]any)["retire_order_ids"].([]any)
	if len(ids) != 0 {
		t.Fatalf("化身已全部不在场应零新单，实得 %v", ids)
	}
	if note, _ := rresp["note"].(string); !strings.Contains(note, "已全部不在场") {
		t.Fatalf("零新单落账须在 note 显形，实得：%s", note)
	}
	if st := groupStatus(t, s, gid); st != model.ClusterGroupRolledBack {
		t.Fatalf("组状态应落 rolled_back，实得 %s", st)
	}
}

// B. 存量组（base=0）成员守卫保留＋组回滚真建单。
func TestBaseGroupGuardKept(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}
	gid := seedGroup(t, s, hostID, []string{"bb"}, 0, comps)
	baseRow := seedRow(t, s, 9001, hostID, "bb", "running", 1700000002000)

	// 基础行确为 base=0 组化身：批量仍须拦下走整群回滚。
	w := callEndpoint(t, s, s.handleBatchRetireInstances, model.RoleAdmin, "POST", "/api/component-instances/batch-retire",
		fmt.Sprintf(`{"instance_ids":[%d]}`, baseRow))
	resp := gateRespMap(t, w.Body.Bytes())
	item := resp["data"].(map[string]any)["results"].([]any)[0].(map[string]any)
	if ok, _ := item["ok"].(bool); ok {
		t.Fatalf("base=0 组成员基础行不得走批量下线")
	}
	if reason, _ := item["reason"].(string); !strings.Contains(reason, "整群回滚") {
		t.Fatalf("拦截原因应指路整群回滚，实得：%s", reason)
	}

	// 组回滚真建一单并落 rolled_back。
	code, rresp := callRollback(t, s, gid)
	if code != http.StatusAccepted {
		t.Fatalf("组回滚应 202，实得 %d resp=%v", code, rresp)
	}
	ids := rresp["data"].(map[string]any)["retire_order_ids"].([]any)
	if len(ids) != 1 {
		t.Fatalf("在场化身应建一单，实得 %v", ids)
	}
	if st := groupStatus(t, s, gid); st != model.ClusterGroupRolledBack {
		t.Fatalf("组状态应落 rolled_back，实得 %s", st)
	}
}

// C. 残留未竟：bb 在场可退、cc 不在注册表无法解析——组账落 rollback_incomplete。
func TestResidualLandsIncomplete(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	// 手写计划：ResolvedKeys 含未注册键 cc（成员枚举只读 targets）。
	plan := model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb", "cc"}, ResolvedKeys: []string{"bb", "cc"}, AutoAdded: []string{},
		HostIDs: []int64{hostID},
		Components: map[string]model.Component{
			"bb": {ID: 9001, Key: "bb", Name: "bb"},
			"cc": {ID: 9003, Key: "cc", Name: "cc"},
		}}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeInstall, []string{"bb"},
		[]model.Host{{ID: hostID, Name: "gate-01"}}, nil))
	oid, _, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: "-residual-plan",
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "-test"}})
	if err != nil {
		t.Fatal(err)
	}
	gid, err := s.DB.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: 1, TemplateName: "vm-cluster", TemplateVersion: 1, Tier: "mixed",
		SpecSnapshot: json.RawMessage(`{"tier":"mixed"}`), Actor: repo.AuditActor{Name: "-test"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE cluster_deploy_groups SET isolation_base=0 WHERE id=?`, gid); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.BindClusterGroupOrders(gid, []int64{oid}, repo.AuditActor{Name: "-test"}); err != nil {
		t.Fatal(err)
	}
	seedRow(t, s, 9001, hostID, "bb", "running", 1700000002000)

	code, rresp := callRollback(t, s, gid)
	if code != http.StatusAccepted {
		t.Fatalf("残留形态组回滚应 202（未竟落账），实得 %d resp=%v", code, rresp)
	}
	data := rresp["data"].(map[string]any)
	if ids := data["retire_order_ids"].([]any); len(ids) != 1 {
		t.Fatalf("bb 应建一单，实得 %v", ids)
	}
	residuals := data["residuals"].([]any)
	if len(residuals) != 1 || residuals[0].(map[string]any)["component_key"] != "cc" {
		t.Fatalf("残留应逐对点名 cc，实得 %v", residuals)
	}
	if st := groupStatus(t, s, gid); st != model.ClusterGroupRollbackIncomplete {
		t.Fatalf("有残留不得落 rolled_back，应落 rollback_incomplete，实得 %s", st)
	}
	// 未竟态可再次回滚（不被 group_not_rollbackable 422 挡死）。
	code2, _ := callRollback(t, s, gid)
	if code2 != http.StatusAccepted {
		t.Fatalf("rollback_incomplete 应可再次整群回滚，实得 %d", code2)
	}
}

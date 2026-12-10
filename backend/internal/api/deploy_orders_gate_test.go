// deploy_orders_gate_test.go ——  实机状态闸 API 面单测（临时库+真实 handler，零真实网络）：
//   ① 同世系二次退役：装→退→再装→再退——第二退命中历史终态单必须真建新单（不回放、不冒充）；
//   ② 未部署组件退役不冒充执行成功：账面已不在场 → 已退役口径收口回放，回执显形「已退役、无新执行」；
//   ③ 组合与单件两口径各一例（通用建单口组合单、retire 口单件单）+ 在途单幂等语义不变；
//   ④ 安装面同病同闸：历史 succeeded 安装单在实例退役后重提 → 真建新单重装；实例在场 → 幂等回放不变；
//   ⑤ 组回滚引擎面（B.9 ③）：成员实机在场 → 真建新退役单入队，不拿历史退役单 id 冒充。
package api

import (
	"encoding/json"
	"path/filepath"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// gateAPITestServer 临时库 + 真实引擎（pool 缺位=订单入队后执行面失败，不影响建单断言）。
func gateAPITestServer(t *testing.T) *Server {
	t.Helper()
	s := &Server{DB: gateTestDB(t)}
	s.Deploy = deploy.NewEngine(s.DB, nil, nil, nil, deploy.EngineConfig{})
	return s
}

func gateTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "gate-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

// seedGateRegistry 注册表件（bb=#9001，dep=#9002）与纳管主机，返回主机 ID。
func seedGateRegistry(t *testing.T, s *Server) int64 {
	t.Helper()
	const ts = 1700000000000
	for _, c := range []struct {
		id    int64
		key   string
		ports string
	}{
		{9001, "bb", `[{"port":9115,"protocol":"http","exposure":"t"}]`},
		{9002, "dep", `[{"port":9116,"protocol":"http","exposure":"t"}]`},
	} {
		if _, err := s.DB.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,depends_on,created_at)
		   VALUES(?,?,?,?,?,?,?,?,?,?)`, c.id, c.key, c.key, "seed", "probe", "standard", "restart", c.ports, `[]`, ts); err != nil {
			t.Fatalf("种组件 %s: %v", c.key, err)
		}
	}
	hostID, err := s.DB.CreateHostWithAudit(repo.HostWriteParams{Name: "gate-01", MgmtIP: "127.0.0.55",
		SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "gate-test"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	return hostID
}

// seedGateInstance 实例行（可控 updated_at=实机纪元来源）。
func seedGateInstance(t *testing.T, s *Server, compID, hostID int64, status string, updatedAt int64) {
	t.Helper()
	if _, err := s.DB.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	   VALUES(?,?,?,?,?,?,?,?)`, compID, hostID, "mibui-bb", "na", "mibui-bb.service", status, updatedAt-1000, updatedAt); err != nil {
		t.Fatalf("种实例: %v", err)
	}
}

// seedHistoricalRetireOrder 以真实解析器算出同 payload 计划哈希，落历史终态卸载单。
func seedHistoricalRetireOrder(t *testing.T, s *Server, keys []string, hostID int64, execMode, status string, comps map[string]model.Component) int64 {
	t.Helper()
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(keys, nil, nil, []int64{hostID})
	if err != nil {
		t.Fatalf("解析历史单计划哈希: %v", err)
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUninstall, ExecMode: execMode,
		ComponentKeys: keys, ResolvedKeys: keys, AutoAdded: []string{},
		HostIDs: []int64{hostID}, Components: comps,
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeUninstall, keys,
		[]model.Host{{ID: hostID, Name: "gate-01"}}, nil))
	id, _, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeUninstall, PlanHash: resolved.PlanHash,
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "gate-test"},
	})
	if err != nil {
		t.Fatalf("种历史单: %v", err)
	}
	if _, err := s.DB.Exec(`UPDATE deploy_orders SET status=?, started_at=1700000000000, finished_at=1700000001000 WHERE id=?`, status, id); err != nil {
		t.Fatalf("置历史终态: %v", err)
	}
	return id
}

func gateRespMap(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("解码响应: %v（body=%s）", err, string(body))
	}
	return m
}

func gateOrderCount(t *testing.T, s *Server) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_orders`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func gateOrderStatus(t *testing.T, s *Server, id int64) string {
	t.Helper()
	var st string
	if err := s.DB.QueryRow(`SELECT status FROM deploy_orders WHERE id=?`, id).Scan(&st); err != nil {
		t.Fatalf("读订单 %d: %v", id, err)
	}
	return st
}

// ① 同世系二次退役（通用建单口·单件）：历史 succeeded 退役单在场 + 实机在场 → 201 真建新单；
// 同实机纪元重复提交只认新单（不产生双单）。
func TestGateSameLineageSecondRetireRecreates(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	seedGateInstance(t, s, 9001, hostID, "running", 1700000001000)
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}
	hist := seedHistoricalRetireOrder(t, s, []string{"bb"}, hostID, "execute", "succeeded", comps)

	body := `{"order_type":"uninstall","component_keys":["bb"],"host_ids":[` + strconv.FormatInt(hostID, 10) + `],"exec_mode":"execute"}`
	w := driveOrderCreate(t, s, model.RoleAdmin, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("实机在场应 201 真建新单，实得 %d body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	if v, _ := resp["idempotent_replay"].(bool); v {
		t.Fatalf("闸放行新单不应是幂等回放: %v", resp)
	}
	data := resp["data"].(map[string]any)
	newID := int64(data["id"].(float64))
	if newID == hist {
		t.Fatalf("必须新单（历史单 #%d 不得回放）", hist)
	}
	if n := gateOrderCount(t, s); n != 2 {
		t.Fatalf("应恰好两行（历史+新单），实得 %d", n)
	}
	if note, _ := resp["note"].(string); !strings.Contains(note, "实机闸放行") {
		t.Fatalf("回执应显形闸放行说明: %s", note)
	}
	// 同纪元重复提交（实机未变）→ 只认新单，不产生第三行
	w2 := driveOrderCreate(t, s, model.RoleAdmin, body)
	if w2.Code != http.StatusOK {
		t.Fatalf("同纪元重复提交应 200 收口，实得 %d body=%s", w2.Code, w2.Body.String())
	}
	if n := gateOrderCount(t, s); n != 2 {
		t.Fatalf("同纪元重复提交不产生双单，实得 %d", n)
	}
	resp2 := gateRespMap(t, w2.Body.Bytes())
	data2 := resp2["data"].(map[string]any)
	if int64(data2["id"].(float64)) != newID {
		t.Fatalf("同纪元重复提交应认同纪元单 #%d: %v", newID, resp2)
	}
}

// ② 未部署组件退役不冒充执行成功：账面已不在场 → 已退役口径收口回放（200），显形「已退役、无新执行」。
func TestGateAlreadyRetiredReplayHonestReceipt(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	seedGateInstance(t, s, 9001, hostID, "undeployed", 1700000001000)
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}
	hist := seedHistoricalRetireOrder(t, s, []string{"bb"}, hostID, "execute", "succeeded", comps)

	body := `{"order_type":"uninstall","component_keys":["bb"],"host_ids":[` + strconv.FormatInt(hostID, 10) + `],"exec_mode":"execute"}`
	w := driveOrderCreate(t, s, model.RoleAdmin, body)
	if w.Code != http.StatusOK {
		t.Fatalf("已退役应 200 幂等收口，实得 %d body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	if v, _ := resp["idempotent_replay"].(bool); !v {
		t.Fatalf("应显形幂等回放: %v", resp)
	}
	if note, _ := resp["note"].(string); !strings.Contains(note, "已退役") || !strings.Contains(note, "无新执行") {
		t.Fatalf("回执必须显形「已退役、无新执行」: %s", note)
	}
	if n := gateOrderCount(t, s); n != 1 {
		t.Fatalf("收口不产生新单行，实得 %d", n)
	}
	data := resp["data"].(map[string]any)
	if int64(data["id"].(float64)) != hist {
		t.Fatalf("应回放历史单 #%d: %v", hist, data["id"])
	}
}

// ③a 组合口径（通用建单口·两组件）：历史组合终态单 + 两实机均在场 → 201 真建新组合单。
func TestGateComboRetireRecreates(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	seedGateInstance(t, s, 9001, hostID, "running", 1700000001000)
	if _, err := s.DB.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	   VALUES(9002,?,'mibui-dep','na','mibui-dep.service','running',1700000000000,1700000000500)`, hostID); err != nil {
		t.Fatal(err)
	}
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}, "dep": {ID: 9002, Key: "dep", Name: "dep"}}
	keys := []string{"bb", "dep"}
	hist := seedHistoricalRetireOrder(t, s, keys, hostID, "execute", "succeeded", comps)

	body := `{"order_type":"uninstall","component_keys":["bb","dep"],"host_ids":[` + strconv.FormatInt(hostID, 10) + `],"exec_mode":"execute"}`
	w := driveOrderCreate(t, s, model.RoleAdmin, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("组合在退应 201 真建新单，实得 %d body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	data := resp["data"].(map[string]any)
	if int64(data["id"].(float64)) == hist {
		t.Fatalf("组合口径同样不得回放历史单 #%d", hist)
	}
	if n := gateOrderCount(t, s); n != 2 {
		t.Fatalf("组合闸放行应恰两行，实得 %d", n)
	}
}

// ③b 单件口径（retire 口 POST /api/deploy-orders/retire）：历史终态单 + 实机在场 → 201 真建新单，
// 且 deploy_retire_request 审计挂新单号（不挂历史单）。
func TestGateRetireOrderEndpointRecreates(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	seedGateInstance(t, s, 9001, hostID, "running", 1700000001000)
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}
	hist := seedHistoricalRetireOrder(t, s, []string{"bb"}, hostID, "execute", "succeeded", comps)

	w := callEndpoint(t, s, s.handleRetireOrder, model.RoleAdmin, "POST", "/api/deploy-orders/retire",
		`{"host_id":`+strconv.FormatInt(hostID, 10)+`,"component_key":"bb"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("retire 口实机在场应 201 真建新单，实得 %d body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	data := resp["data"].(map[string]any)
	newID := int64(data["id"].(float64))
	if newID == hist {
		t.Fatalf("retire 口不得回放历史单 #%d", hist)
	}
	if n := gateOrderCount(t, s); n != 2 {
		t.Fatalf("retire 口闸放行应恰两行，实得 %d", n)
	}
	var auditTarget string
	if err := s.DB.QueryRow(`SELECT target_id FROM audit_log WHERE action='deploy_retire_request' ORDER BY id DESC LIMIT 1`).Scan(&auditTarget); err != nil {
		t.Fatalf("读退役审计: %v", err)
	}
	if auditTarget != strconv.FormatInt(newID, 10) {
		t.Fatalf("退役审计应挂新单 #%d，实挂 %s", newID, auditTarget)
	}
}

// 在途单幂等语义不变：历史 queued 退役单 + 实机在场 → 200 回放既有单，零新行。
func TestGateInflightReplayUnchanged(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	seedGateInstance(t, s, 9001, hostID, "running", 1700000001000)
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}
	hist := seedHistoricalRetireOrder(t, s, []string{"bb"}, hostID, "execute", "queued", comps)

	body := `{"order_type":"uninstall","component_keys":["bb"],"host_ids":[` + strconv.FormatInt(hostID, 10) + `],"exec_mode":"execute"}`
	w := driveOrderCreate(t, s, model.RoleAdmin, body)
	if w.Code != http.StatusOK {
		t.Fatalf("在途单应 200 幂等回放，实得 %d, body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	data := resp["data"].(map[string]any)
	if int64(data["id"].(float64)) != hist {
		t.Fatalf("在途回放应返回既有单 #%d: %v", hist, data["id"])
	}
	if n := gateOrderCount(t, s); n != 1 {
		t.Fatalf("在途幂等不产生第二行，实得 %d", n)
	}
}

// ④ 安装面同病同闸：历史 succeeded 安装单 + 实例已被退役（账面不在场）→ 真建新单重装；
// 实例在场 → 既有幂等回放不变（认闸放行新单为最新行）。
func TestGateInstallFaceRecreateAfterRetire(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan([]string{"bb"}, nil, nil, []int64{hostID})
	if err != nil {
		t.Fatal(err)
	}
	plan := model.OrderTargetPlan{OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeDryRun,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, AutoAdded: []string{},
		HostIDs: []int64{hostID}, Components: map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeInstall, []string{"bb"},
		[]model.Host{{ID: hostID, Name: "gate-01"}}, nil))
	hist, _, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: resolved.PlanHash,
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "gate-test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE deploy_orders SET status='succeeded', finished_at=1700000001000 WHERE id=?`, hist); err != nil {
		t.Fatal(err)
	}
	body := `{"order_type":"install","component_keys":["bb"],"host_ids":[` + strconv.FormatInt(hostID, 10) + `],"exec_mode":"dry_run"}`
	// 场景 A：实例已退役（undeployed）→ 闸开真建新单重装
	seedGateInstance(t, s, 9001, hostID, "undeployed", 1700000002000)
	w := driveOrderCreate(t, s, model.RoleAdmin, body)
	if w.Code != http.StatusCreated {
		t.Fatalf("安装面账面不在场应 201 真建新单，实得 %d body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	data := resp["data"].(map[string]any)
	newID := int64(data["id"].(float64))
	if newID == hist {
		t.Fatalf("安装面不得回放历史 succeeded 单 #%d", hist)
	}
	if note, _ := resp["note"].(string); !strings.Contains(note, "实机闸放行") {
		t.Fatalf("安装面回执应显形闸放行: %s", note)
	}
	// 场景 B：重装后实例在场再重提安装 → 建单前预检同名组件闸先拦（既有闸不动，422 precheck_failed
	// 「要重装请先退役再装」）——安装面「实例在场」的回放分支在实际流量上由该闸先行收口。
	if _, err := s.DB.Exec(`UPDATE component_instances SET status='running', updated_at=1700000003000 WHERE component_id=9001`); err != nil {
		t.Fatal(err)
	}
	w2 := driveOrderCreate(t, s, model.RoleAdmin, body)
	if w2.Code != http.StatusUnprocessableEntity || !strings.Contains(w2.Body.String(), "precheck_failed") {
		t.Fatalf("实例在场重提安装应被既有同名闸 422 拦截，实得 %d body=%s", w2.Code, w2.Body.String())
	}
	if n := gateOrderCount(t, s); n != 2 {
		t.Fatalf("两行收口（历史+闸放行新单），预检拒绝不产单行，实得 %d", n)
	}
}

// ⑤ 组回滚引擎面（B.9 ③）：历史成员退役终态单 + 成员实机在场 → 整群回滚真建新退役单入队，
// 不拿历史退役单 id 冒充执行。
func TestGateClusterGroupRollbackRecreatesRetire(t *testing.T) {
	s := gateAPITestServer(t)
	hostID := seedGateRegistry(t, s)
	seedGateInstance(t, s, 9001, hostID, "running", 1700000001000)
	comps := map[string]model.Component{"bb": {ID: 9001, Key: "bb", Name: "bb"}}
	hist := seedHistoricalRetireOrder(t, s, []string{"bb"}, hostID, "execute", "succeeded", comps)
	gid, err := s.DB.CreateClusterDeployGroup(repo.CreateClusterDeployGroupParams{
		TemplateID: 1, TemplateName: "vm-cluster", TemplateVersion: 1, Tier: "mixed",
		SpecSnapshot: json.RawMessage(`{"tier":"mixed"}`), Actor: repo.AuditActor{Name: "gate-test"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.BindClusterGroupOrders(gid, []int64{hist}, repo.AuditActor{Name: "gate-test"}); err != nil {
		t.Fatal(err)
	}
	w := callEndpointParams(t, s, s.handleRollbackClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups/:id/rollback",
		"", gin.Params{{Key: "id", Value: strconv.FormatInt(gid, 10)}})
	if w.Code != http.StatusAccepted {
		t.Fatalf("整群回滚应 202，实得 %d body=%s", w.Code, w.Body.String())
	}
	resp := gateRespMap(t, w.Body.Bytes())
	data := resp["data"].(map[string]any)
	ids := data["retire_order_ids"].([]any)
	if len(ids) != 1 {
		t.Fatalf("单成员应一单: %v", ids)
	}
	got := int64(ids[0].(float64))
	if got == hist {
		t.Fatalf("组回滚不得返回历史退役单 id #%d 冒充执行", hist)
	}
	if st := gateOrderStatus(t, s, got); st != model.OrderQueued {
		t.Fatalf("新退役单应入队（queued），实得 %s", st)
	}
	if n := gateOrderCount(t, s); n != 2 {
		t.Fatalf("组回滚闸放行应恰两行，实得 %d", n)
	}
}

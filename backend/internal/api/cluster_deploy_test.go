// cluster_deploy_test.go —— M-03 缺口批 API 单测：按组下发（④扩容确认闸/组失败整组不下发/
// 整组原子建单成功路径）+ 集群级终判（全绿落账/单节点未知非绿）+ 档位预置端点。
// 直接驱动 handler（认证闸语义归中间件层——endpoints_test 同款口径）；Deploy 引擎缺位
// （Enqueue nil 守卫跳过——订单执行归引擎单测与活体面）。
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func clusterAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "cluster-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db}
	seedClusterFixtures(t, db)
	return s
}

// seedClusterFixtures 注册表三件套（VM 集群）+ 两台纳管主机（指纹登记）。
func seedClusterFixtures(t *testing.T, db *repo.DB) {
	t.Helper()
	ts := nowMs()
	for _, c := range []struct {
		id    int64
		key   string
		ports string
	}{
		{91, "vminsert", `[{"port":8480,"protocol":"http","exposure":"t"}]`},
		{92, "vmselect", `[{"port":8481,"protocol":"http","exposure":"t"}]`},
		{93, "vmstorage", `[{"port":8482,"protocol":"http","exposure":"t"},{"port":8400,"protocol":"tcp","exposure":"t"},{"port":8401,"protocol":"tcp","exposure":"t"}]`},
	} {
		if _, err := db.Exec(`INSERT INTO components(id,key,name,display_name,role,origin,optional,tier,category,
			digest_pending,data_mode_applies,health_probe,ports,depends_on,config_files,effect_mode,scan_evidence,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.id, c.key, c.key, c.key, "VictoriaMetrics 集群", "platform_extension", 1, "extension", "storage",
			0, 0, `{"type":"http_endpoint","endpoint":"/health","verified":false}`, c.ports, `[]`, `[]`, "pending_verify", `{"primary_compose_refs":[]}`, ts); err != nil {
			t.Fatalf("夹具组件 %s: %v", c.key, err)
		}
	}
	for _, h := range []struct {
		id   int64
		name string
		ip   string
	}{
		{1, "vm-node-a", "127.0.0.10"},
		{2, "vm-node-b", "127.0.0.11"},
	} {
		if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,agent_expected,status,host_key_fingerprint,created_at,updated_at)
			VALUES(?,?,?,22,'mibdeploy',0,'unknown','SHA256:test-fingerprint',?,?)`, h.id, h.name, h.ip, ts, ts); err != nil {
			t.Fatalf("夹具主机 %s: %v", h.name, err)
		}
	}
}

const clusterSpecTwoNode = `{"tier":"mixed","shards":2,"replication_factor":2,"nodes":[
	{"host_id":1,"roles":["insert","select","storage"]},{"host_id":2,"roles":["insert","select","storage"]}]}`

func createClusterTemplate(t *testing.T, s *Server, spec string) *model.DeployPlanTemplate {
	t.Helper()
	tpl, err := s.DB.CreateDeployPlanTemplate(repo.DptWriteParams{Name: "vm-cluster", ClusterSpec: &spec, Description: apiStrPtr("集群档位模板")}, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("建集群模板: %v", err)
	}
	// 下发闸要求 enabled=1（改版=落新版本行，取返回的新行）
	enabled := 1
	fresh, err := s.DB.UpdateDeployPlanTemplate(tpl.ID, repo.DptWriteParams{Enabled: &enabled}, repo.AuditActor{Name: "tester"})
	if err != nil || fresh == nil {
		t.Fatalf("启用模板: %v", err)
	}
	return fresh
}

func countOrders(t *testing.T, s *Server) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_orders`).Scan(&n); err != nil {
		t.Fatalf("计订单: %v", err)
	}
	return n
}

func countEvents(t *testing.T, s *Server, kind string) int {
	t.Helper()
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM platform_events WHERE kind=?`, kind).Scan(&n); err != nil {
		t.Fatalf("计事件: %v", err)
	}
	return n
}

// 任务书验收测试点 4：④扩容标注在位——模板归一落库 + 下发确认环节显式闸（未确认 422 拦截）。
func TestClusterGroupScaleAnnotationGate(t *testing.T) {
	s := clusterAPITestServer(t)
	tpl := createClusterTemplate(t, s, clusterSpecTwoNode)
	if tpl.ClusterSpec == nil || !strings.Contains(*tpl.ClusterSpec, "不自动再平衡") {
		t.Fatalf("④扩容标注应随档归一落库: %v", tpl.ClusterSpec)
	}
	// 未确认 → 422 scale_annotation_required，零组零单
	w := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(tpl.ID)+`,"exec_mode":"dry_run","scale_ack":false}`)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "scale_annotation_required") {
		t.Fatalf("未确认扩容标注应 422: %d %s", w.Code, w.Body.String())
	}
	if n := countOrders(t, s); n != 0 {
		t.Fatalf("未确认不应建单: %d", n)
	}
	var gcount int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM cluster_deploy_groups`).Scan(&gcount)
	if gcount != 0 {
		t.Fatalf("未确认不应落组账: %d", gcount)
	}
}

// 任务书验收测试点 1：组内节点计划生成失败 → 整组不下发（零订单）+ 失败原因进事件中心。
func TestClusterGroupPlanFailureNoDispatch(t *testing.T) {
	s := clusterAPITestServer(t)
	tpl := createClusterTemplate(t, s, clusterSpecTwoNode)
	// execute 模式缺产物 → 整组失败
	w := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(tpl.ID)+`,"exec_mode":"execute","scale_ack":true}`)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "cluster_group_plan_failed") {
		t.Fatalf("缺产物 execute 应 422 整组失败: %d %s", w.Code, w.Body.String())
	}
	if n := countOrders(t, s); n != 0 {
		t.Fatalf("组失败必须整组不下发（零订单落库）: %d", n)
	}
	if n := countEvents(t, s, "cluster_group_plan_failed"); n != 1 {
		t.Fatalf("失败原因应进事件中心: %d", n)
	}
	var g model.ClusterDeployGroup
	// 组账 failed_planning 可查
	var status string
	var detail string
	if err := s.DB.QueryRow(`SELECT status,COALESCE(failure_detail,'') FROM cluster_deploy_groups ORDER BY id DESC LIMIT 1`).Scan(&status, &detail); err != nil {
		t.Fatalf("读组账: %v", err)
	}
	if status != model.ClusterGroupFailedPlanning || !strings.Contains(detail, "产物") {
		t.Fatalf("组账应 failed_planning 且含失败原因: %s / %s", status, detail)
	}
	_ = g
	// 未纳管主机档位模板 → 计划失败同口径（host_not_managed）
	badSpec := strings.Replace(clusterSpecTwoNode, `"host_id":2`, `"host_id":999`, 1)
	badTpl := createClusterTemplate(t, s, badSpec)
	w2 := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(badTpl.ID)+`,"exec_mode":"dry_run","scale_ack":true}`)
	if w2.Code != http.StatusUnprocessableEntity || !strings.Contains(w2.Body.String(), "未纳管主机") || !strings.Contains(w2.Body.String(), "999") {
		t.Fatalf("未纳管主机应 422 且显形 host_id: %d %s", w2.Code, w2.Body.String())
	}
	if n := countOrders(t, s); n != 0 {
		t.Fatalf("未纳管主机组失败仍须零订单: %d", n)
	}
}

func int64Str(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// 整组下发成功路径（dry_run）：两节点两单齐落、组账 dispatched、订单 notes 携④标注与组语境、
// 事件中心 dispatched 事件；档位预置端点在位。
func TestClusterGroupDispatchSuccess(t *testing.T) {
	s := clusterAPITestServer(t)
	// ① 档位预置端点（两档预置）
	wp := callEndpoint(t, s, s.handleClusterTierPresets, model.RoleViewer, "GET", "/api/cluster-tier-presets", "")
	if wp.Code != http.StatusOK {
		t.Fatalf("预置端点应 200: %d", wp.Code)
	}
	if !strings.Contains(wp.Body.String(), "mixed_3n") || !strings.Contains(wp.Body.String(), "tiered") {
		t.Fatalf("两档预置应齐备: %s", wp.Body.String())
	}
	tpl := createClusterTemplate(t, s, clusterSpecTwoNode)
	w := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(tpl.ID)+`,"exec_mode":"dry_run","scale_ack":true}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("整组下发应 201: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Orders []int64                 `json:"orders"`
		Data   model.ClusterDeployGroup `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应解析: %v", err)
	}
	if len(resp.Orders) != 2 {
		t.Fatalf("2 节点应 2 单: %+v", resp.Orders)
	}
	if resp.Data.Status != model.ClusterGroupDispatched || len(resp.Data.OrderIDs) != 2 {
		t.Fatalf("组账应 dispatched 搭两单: %+v", resp.Data)
	}
	// 订单本体：notes 携④扩容标注与组语境；单内主机=各自节点
	for _, oid := range resp.Orders {
		o, err := s.DB.GetOrder(oid)
		if err != nil || o == nil {
			t.Fatalf("订单 %d 不可读: %v", oid, err)
		}
		var plan model.OrderTargetPlan
		if err := json.Unmarshal(o.Targets, &plan); err != nil {
			t.Fatalf("targets 解析: %v", err)
		}
		found := false
		for _, note := range plan.Notes {
			if strings.Contains(note, "不自动再平衡") {
				found = true
			}
		}
		if !found {
			t.Fatalf("订单 %d notes 应携④扩容标注: %v", oid, plan.Notes)
		}
		if len(plan.HostIDs) != 1 {
			t.Fatalf("逐节点订单应单主机: %+v", plan.HostIDs)
		}
		var steps model.OrderSteps
		if err := json.Unmarshal(o.Steps, &steps); err != nil || len(steps.Hosts) != 1 {
			t.Fatalf("订单 %d steps 应单台骨架: %v", oid, err)
		}
	}
	if n := countEvents(t, s, "cluster_group_dispatched"); n != 1 {
		t.Fatalf("整组下发应进事件中心: %d", n)
	}
	// 列表/详情端点
	wl := callEndpoint(t, s, s.handleListClusterGroups, model.RoleViewer, "GET", "/api/cluster-deploy-groups", "")
	if wl.Code != http.StatusOK || !strings.Contains(wl.Body.String(), "dispatched") {
		t.Fatalf("组清单应 200 且见 dispatched: %d %s", wl.Code, wl.Body.String())
	}
	wg := callEndpointParams(t, s, s.handleGetClusterGroup, model.RoleViewer, "GET", "/api/cluster-deploy-groups/:id", "",
		gin.Params{{Key: "id", Value: int64Str(resp.Data.ID)}})
	if wg.Code != http.StatusOK {
		t.Fatalf("组详情应 200: %d", wg.Code)
	}
}

// 任务书验收测试点 2/3（API 面）：集群级终判——全绿落账（组账+逐订单审计+事件中心），
// 单节点未知整组非绿（unknown 显形）。
func TestClusterGroupVerdictAPI(t *testing.T) {
	s := clusterAPITestServer(t)
	tpl := createClusterTemplate(t, s, clusterSpecTwoNode)
	w := callEndpoint(t, s, s.handleCreateClusterGroup, model.RoleAdmin, "POST", "/api/cluster-deploy-groups",
		`{"template_id":`+int64Str(tpl.ID)+`,"exec_mode":"dry_run","scale_ack":true}`)
	var resp struct {
		Orders []int64                 `json:"orders"`
		Data   model.ClusterDeployGroup `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || len(resp.Orders) != 2 {
		t.Fatalf("前置整组下发: %v", err)
	}
	// 全绿探针 → verdict_green + 逐订单审计行 + 事件
	s.ClusterProber = &fixedProber{state: model.ClusterProbeUp}
	wv := callEndpointParams(t, s, s.handleRunClusterVerdict, model.RoleAdmin, "POST", "/api/cluster-deploy-groups/:id/verdict", "",
		gin.Params{{Key: "id", Value: int64Str(resp.Data.ID)}})
	if wv.Code != http.StatusOK || !strings.Contains(wv.Body.String(), `"green"`) {
		t.Fatalf("全绿终判应 200 green: %d %s", wv.Code, wv.Body.String())
	}
	var status string
	_ = s.DB.QueryRow(`SELECT status FROM cluster_deploy_groups WHERE id=?`, resp.Data.ID).Scan(&status)
	if status != model.ClusterGroupVerdictGreen {
		t.Fatalf("组账应 verdict_green: %s", status)
	}
	var auditN int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='cluster_group_verdict' AND target_type='deploy_order'`).Scan(&auditN)
	if auditN != 2 {
		t.Fatalf("终判应进两单审计行: %d", auditN)
	}
	if n := countEvents(t, s, "cluster_group_verdict"); n != 1 {
		t.Fatalf("终判应进事件中心: %d", n)
	}
	// 单节点未知 → 非绿 + unknown 显形 + 组账 verdict_nongreen
	s.ClusterProber = &fixedProber{state: model.ClusterProbeUnknown}
	wv2 := callEndpointParams(t, s, s.handleRunClusterVerdict, model.RoleAdmin, "POST", "/api/cluster-deploy-groups/:id/verdict", "",
		gin.Params{{Key: "id", Value: int64Str(resp.Data.ID)}})
	if wv2.Code != http.StatusOK || !strings.Contains(wv2.Body.String(), "nongreen") {
		t.Fatalf("单节点未知应非绿: %d %s", wv2.Code, wv2.Body.String())
	}
	if !strings.Contains(wv2.Body.String(), "unknown_nodes") {
		t.Fatalf("未知节点应显形: %s", wv2.Body.String())
	}
	_ = s.DB.QueryRow(`SELECT status FROM cluster_deploy_groups WHERE id=?`, resp.Data.ID).Scan(&status)
	if status != model.ClusterGroupVerdictNongreen {
		t.Fatalf("组账应 verdict_nongreen: %s", status)
	}
}

// fixedProber 全端点固定三态（API 终判面注入）。
type fixedProber struct{ state string }

func (f *fixedProber) Probe(_ context.Context, url string) model.ClusterEndpointProbe {
	return model.ClusterEndpointProbe{URL: url, State: f.state}
}

// 回归（活体实抓缺陷）：cluster_spec 必须经 API 请求体贯通到 repo 登记闸——
// dptWriteRequest 漏带字段时建档静默落空档位（活体首轮实抓，测试钉死）。
func TestClusterSpecThroughTemplateAPI(t *testing.T) {
	s := clusterAPITestServer(t)
	w := callEndpoint(t, s, s.handleCreateDeployPlanTemplate, model.RoleAdmin, "POST", "/api/deploy-plan-templates",
		`{"name":"vm-api-spec","cluster_spec":"{\"tier\":\"mixed\",\"shards\":2,\"replication_factor\":2,\"nodes\":[{\"host_id\":1,\"roles\":[\"insert\",\"select\",\"storage\"]},{\"host_id\":2,\"roles\":[\"insert\",\"select\",\"storage\"]}]}"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("建档应 201: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "不自动再平衡") {
		t.Fatalf("API 出参应携归一后 cluster_spec（含④扩容标注）: %s", w.Body.String())
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_plan_templates WHERE cluster_spec IS NULL OR cluster_spec=''`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("cluster_spec 不得静默落空: n=%d err=%v", n, err)
	}
}

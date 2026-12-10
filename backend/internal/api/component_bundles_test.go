// component_bundles_test.go —— 件8② 常用组合包单测：存组合实查校验（未钉版/未锁版/组合外模式/主机不在册 422）、
// 落在 deploy_plan_templates（kind=component_bundle，同名再存=新版本行）、一键下发原样走 install 建单链
// （订单行+钉版+deploy_order_create 审计+组合下发审计；同计划二次下发幂等回放不出第二行）、钉定版本失效即拦。
// 引擎以 Shutdown 后的实例装配：Enqueue 直接返回——零执行、零真实网络（只验建单链）。
package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
	"mibui-fusion/backend/internal/sshx"
)

func bundleTestServer(t *testing.T) (*Server, int64) {
	t.Helper()
	s := auditTestServer(t)
	ts := time.Now().UTC().UnixMilli()
	hexd := "aa11bb22cc33dd44ee55ff6600112233445566778899aabbccddeeff00112233"
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(60,'bdl-a','bdl-a','seed','test','standard','restart','[]',?)`, []any{ts}},
		{`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(61,'bdl-b','bdl-b','seed','test','standard','restart','[]',?)`, []any{ts}},
		{`INSERT INTO component_versions(id,component_id,version,image_digest,digest_pending,effect_mode,created_at)
		   VALUES(6001,60,'1.9.0',?,0,'restart',?)`, []any{hexd, ts}},
		{`INSERT INTO component_versions(id,component_id,version,image_digest,digest_pending,effect_mode,created_at)
		   VALUES(6002,60,'2.0.0','',1,'restart',?)`, []any{ts}},
	} {
		if _, err := s.DB.Exec(q.sql, q.args...); err != nil {
			t.Fatalf("夹具: %v\n%s", err, q.sql)
		}
	}
	hostID, err := s.DB.CreateHostWithAudit(repo.HostWriteParams{Name: "bdl-host", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "root"},
		repo.AuditActor{Name: "bdl-test"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	return s, hostID
}

type bundleListResp struct {
	Data []struct {
		ID         int64    `json:"id"`
		Name       string   `json:"name"`
		Version    int64    `json:"version"`
		HostIDs    []int64  `json:"host_ids"`
		Issues     []string `json:"issues"`
		Components []struct {
			ComponentKey string `json:"component_key"`
			VersionID    *int64 `json:"version_id"`
			Version      string `json:"version"`
			DeployMode   string `json:"deploy_mode"`
		} `json:"components"`
	} `json:"data"`
	Total int `json:"total"`
}

func TestBundleSaveValidation(t *testing.T) {
	s, hostID := bundleTestServer(t)
	post := func(role, body string) int {
		return callEndpoint(t, s, s.handleSaveBundle, role, "POST", "/api/component-bundles", body).Code
	}
	if c := post(model.RoleViewer, `{"name":"x","components":[{"component_key":"bdl-b"}]}`); c != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d", c)
	}
	for _, bad := range []string{
		`{"name":"","components":[{"component_key":"bdl-b"}]}`,                            // 名称必填
		`{"name":"x","components":[]}`,                                                     // 空组合
		`{"name":"x","components":[{"component_key":"nope"}]}`,                             // 组件不在册
		`{"name":"x","components":[{"component_key":"bdl-a"}]}`,                            // 有版本却未钉版
		`{"name":"x","components":[{"component_key":"bdl-a","version_id":6002}]}`,          // 钉了未锁版本
		`{"name":"x","components":[{"component_key":"bdl-a","version_id":9999}]}`,          // 版本不存在
		`{"name":"x","components":[{"component_key":"bdl-b"}],"deploy_modes":{"bdl-a":"docker"}}`, // 模式覆盖组合外组件
		`{"name":"x","components":[{"component_key":"bdl-b"}],"deploy_mode":"k8s"}`,        // 模式取值非法
		`{"name":"x","components":[{"component_key":"bdl-b"}],"host_ids":[99999]}`,         // 主机不在册
	} {
		if c := post(model.RoleOperator, bad); c != http.StatusUnprocessableEntity {
			t.Fatalf("应 422: %d %s", c, bad)
		}
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_plan_templates`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("校验失败不应落行: n=%d err=%v", n, err)
	}
	// 合法：落 deploy_plan_templates，kind=component_bundle，版本号串随存快照
	body := `{"name":"edge-pack","components":[{"component_key":"bdl-a","version_id":6001},{"component_key":"bdl-b"}],"host_ids":[` +
		strconv.FormatInt(hostID, 10) + `]}`
	if c := post(model.RoleOperator, body); c != http.StatusCreated {
		t.Fatalf("合法组合应 201: %d", c)
	}
	var sk string
	if err := s.DB.QueryRow(`SELECT plan_skeleton FROM deploy_plan_templates WHERE name='edge-pack'`).Scan(&sk); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(sk, `"kind":"component_bundle"`) || !strings.Contains(sk, `"version":"1.9.0"`) {
		t.Fatalf("骨架应带 kind 与版本快照: %s", sk)
	}
	// 同名再存 → 新版本行；清单每名只出最高版本
	if c := post(model.RoleOperator, `{"name":"edge-pack","components":[{"component_key":"bdl-b"}]}`); c != http.StatusCreated {
		t.Fatalf("同名再存应 201: %d", c)
	}
	// 非组合包的同名方案模板占名 → 409
	if _, err := s.DB.CreateDeployPlanTemplate(repo.DptWriteParams{Name: "plain-tpl"}, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatal(err)
	}
	if c := post(model.RoleOperator, `{"name":"plain-tpl","components":[{"component_key":"bdl-b"}]}`); c != http.StatusConflict {
		t.Fatalf("名称被普通方案模板占用应 409: %d", c)
	}
	w := callEndpoint(t, s, s.handleListBundles, model.RoleViewer, "GET", "/api/component-bundles", "")
	var r bundleListResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Total != 1 || r.Data[0].Name != "edge-pack" || r.Data[0].Version != 2 || len(r.Data[0].Components) != 1 {
		t.Fatalf("清单应只出 edge-pack v2（普通方案模板不混入）: %+v", r)
	}
	var audits int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target_type=?`,
		model.AuditActionJobTemplateCreate, model.AuditTargetJobTemplate).Scan(&audits); err != nil || audits < 2 {
		t.Fatalf("存组合应留 job_template_create 审计: n=%d err=%v", audits, err)
	}
}

func TestBundleDispatchGoesThroughCreateOrderChain(t *testing.T) {
	s, hostID := bundleTestServer(t)
	hid := strconv.FormatInt(hostID, 10)
	w := callEndpoint(t, s, s.handleSaveBundle, model.RoleAdmin, "POST", "/api/component-bundles",
		`{"name":"core","components":[{"component_key":"bdl-a","version_id":6001},{"component_key":"bdl-b"}],"deploy_modes":{"bdl-b":"systemd"}}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("存组合: %d %s", w.Code, w.Body.String())
	}
	var saved struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &saved)
	bid := strconv.FormatInt(saved.Data.ID, 10)
	params := gin.Params{{Key: "id", Value: bid}}

	// 引擎未装配 → 503 如实
	if w := callEndpointParams(t, s, s.handleBundleDispatch, model.RoleAdmin, "POST", "/api/component-bundles/"+bid+"/dispatch",
		`{"host_ids":[`+hid+`]}`, params); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("引擎未装配应 503: %d", w.Code)
	}
	eng := deploy.NewEngine(s.DB, nil, sshx.NewPool(), nil, deploy.EngineConfig{})
	eng.Shutdown() // Enqueue 直接返回：只验建单链，不执行
	s.Deploy = eng

	// 组合未存主机且请求未选 → 400
	if w := callEndpointParams(t, s, s.handleBundleDispatch, model.RoleAdmin, "POST", "/api/component-bundles/"+bid+"/dispatch",
		``, params); w.Code != http.StatusBadRequest {
		t.Fatalf("无主机应 400: %d %s", w.Code, w.Body.String())
	}
	// viewer → 403
	if w := callEndpointParams(t, s, s.handleBundleDispatch, model.RoleViewer, "POST", "/api/component-bundles/"+bid+"/dispatch",
		`{"host_ids":[`+hid+`]}`, params); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d", w.Code)
	}
	// 预览：原样走计划预览接口
	w = callEndpointParams(t, s, s.handleBundlePreview, model.RoleOperator, "POST", "/api/component-bundles/"+bid+"/preview",
		`{"host_ids":[`+hid+`]}`, params)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"plan_hash"`) || !strings.Contains(w.Body.String(), `"bdl-a"`) {
		t.Fatalf("预览应 200 且含计划哈希: %d %s", w.Code, w.Body.String())
	}
	// execute 模式缺产物 → 建单链原样 422 artifact_required（不绕闸），零订单行
	w = callEndpointParams(t, s, s.handleBundleDispatch, model.RoleOperator, "POST", "/api/component-bundles/"+bid+"/dispatch",
		`{"host_ids":[`+hid+`],"exec_mode":"execute"}`, params)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "artifact_required") {
		t.Fatalf("execute 缺产物应 422 artifact_required: %d %s", w.Code, w.Body.String())
	}
	// 一键下发（dry_run 缺省）→ 201 订单行
	w = callEndpointParams(t, s, s.handleBundleDispatch, model.RoleOperator, "POST", "/api/component-bundles/"+bid+"/dispatch",
		`{"host_ids":[`+hid+`]}`, params)
	if w.Code != http.StatusCreated {
		t.Fatalf("一键下发应 201: %d %s", w.Code, w.Body.String())
	}
	var orders, created, dispatched int
	var targets string
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_orders`).Scan(&orders); err != nil || orders != 1 {
		t.Fatalf("应恰 1 张订单: n=%d err=%v", orders, err)
	}
	if err := s.DB.QueryRow(`SELECT targets FROM deploy_orders LIMIT 1`).Scan(&targets); err != nil {
		t.Fatal(err)
	}
	var plan model.OrderTargetPlan
	if err := json.Unmarshal([]byte(targets), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.OrderType != model.OrderTypeInstall || plan.ExecMode != model.ExecModeDryRun ||
		plan.Versions["bdl-a"].VersionID != 6001 || len(plan.HostIDs) != 1 || plan.HostIDs[0] != hostID {
		t.Fatalf("订单计划应随组合钉版且为 install dry_run: %+v", plan)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`, model.AuditActionDeployOrderCreate).Scan(&created); err != nil || created != 1 {
		t.Fatalf("建单链审计 deploy_order_create 应 1 行: n=%d err=%v", created, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target_id=?`, auditActionBundleDispatch, bid).Scan(&dispatched); err != nil || dispatched != 1 {
		t.Fatalf("组合下发审计应 1 行: n=%d err=%v", dispatched, err)
	}
	// 同组合同主机再下发 → 幂等回放 200，不出第二行
	w = callEndpointParams(t, s, s.handleBundleDispatch, model.RoleOperator, "POST", "/api/component-bundles/"+bid+"/dispatch",
		`{"host_ids":[`+hid+`]}`, params)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"idempotent_replay":true`) {
		t.Fatalf("二次下发应幂等回放 200: %d %s", w.Code, w.Body.String())
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM deploy_orders`).Scan(&orders); err != nil || orders != 1 {
		t.Fatalf("幂等回放不应出第二行: n=%d", orders)
	}

	// 钉定版本被删 → 组合失效，下发 422 bundle_stale
	if _, err := s.DB.Exec(`DELETE FROM component_versions WHERE id=6001`); err != nil {
		t.Fatal(err)
	}
	w = callEndpointParams(t, s, s.handleBundleDispatch, model.RoleOperator, "POST", "/api/component-bundles/"+bid+"/dispatch",
		`{"host_ids":[`+hid+`]}`, params)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "bundle_stale") {
		t.Fatalf("钉定版本失效应 422 bundle_stale: %d %s", w.Code, w.Body.String())
	}

	// 删除组合 → 清单为空
	if w := callEndpointParams(t, s, s.handleDeleteBundle, model.RoleAdmin, "DELETE", "/api/component-bundles/"+bid, "", params); w.Code != http.StatusOK {
		t.Fatalf("删除应 200: %d", w.Code)
	}
	w = callEndpoint(t, s, s.handleListBundles, model.RoleViewer, "GET", "/api/component-bundles", "")
	if !strings.Contains(w.Body.String(), `"total":0`) {
		t.Fatalf("删除后清单应空: %s", w.Body.String())
	}
}

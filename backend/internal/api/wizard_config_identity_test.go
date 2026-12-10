// wizard_config_identity_test.go ——  向导钉定链修复钉子单测（api 面）：部署向导配置步
//（POST /api/deploy-plans/config-preview）钉定既有版本前的装配/身份校验。留痕口径：config
// target 75/版本 174 —— rhelhost 主机上的 categraf 实例被错投 host-a 实例的 authored 配置
//（旧第①段跨主机候选回退），rhelhost 采集身份被写成 host-a。
//
// 覆盖：①他实例候选不再回退（rhelhost 预览不得钉 host-a 的 authored 版本，改渲染本机模板）；
// ②坏 authored TOML（语法错）422 authored_config_invalid；③authored 配置身份错挂他机
//（hostname/上报地址=host-a）422 identity_selfcheck_failed；④自身主机 authored 配置正常
// 钉定；⑤多主机单硬闸（身份字段单主机语义）422。
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// wizCfgDB 双实例双主机夹具（与 configgen guardDB 同形）：rocky(1)/host-a(2) 两主机、
// categraf 组件、实例 categraf@rhelhost(11)/categraf@host-a(12)。实例目标 config.toml
// 由用例按需取/建（EnsureConfigTarget），authored 版本由用例按需落。
func wizCfgDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "wizcfg.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移临时库: %v", err)
	}
	ts := int64(1735488000)
	tss := strconv.FormatInt(ts, 10)
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(9,'categraf','categraf','platform_extension','scrape','extension','pending_verify',
		   '[{"port":20090,"protocol":"http","exposure":"t"}]',` + tss + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,agent_expected,status,created_at,updated_at)
		   VALUES(1,'rhelhost','10.0.1.10',0,'unknown',` + tss + `,` + tss + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,agent_expected,status,created_at,updated_at)
		   VALUES(2,'host-a','10.0.2.20',0,'unknown',` + tss + `,` + tss + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(11,9,1,'categraf@rhelhost','pull',0,'unknown',` + tss + `,` + tss + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(12,9,2,'categraf@host-a','pull',0,'unknown',` + tss + `,` + tss + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子向导夹具: %v\nSQL: %s", err, q)
		}
	}
	return db
}

// wizCfgServer 预览端点夹具服务（Deploy 引擎装配——第②③段渲染分支需要 DeployRoot）。
func wizCfgServer(t *testing.T) *Server {
	t.Helper()
	db := wizCfgDB(t)
	return &Server{DB: db, Deploy: deploy.NewEngine(db, nil, nil, nil, deploy.EngineConfig{})}
}

// wizCfgPreview 调预览端点（admin 会话；JSON 入参→HTTP 出参）。
func wizCfgPreview(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/deploy-plans/config-preview", bytes.NewBufferString(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &model.UserAuth{User: model.User{Username: "wiz-tester", Role: model.RoleAdmin, ID: 1}})
	s.handleDeployPlanConfigPreview(c)
	return w
}

// wizCfgEntry 解析预览出参中的 categraf 条目。
func wizCfgEntry(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out struct {
		Configs []map[string]any `json:"configs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("出参解析: %v\n%s", err, w.Body.String())
	}
	for _, e := range out.Configs {
		if e["component_key"] == "categraf" {
			return e
		}
	}
	t.Fatalf("出参缺 categraf 条目\n%s", w.Body.String())
	return nil
}

// seedInstanceTargetVersion 实例目标取/建 + authored 版本落库（content=完整 config.toml）。
func seedInstanceTargetVersion(t *testing.T, s *Server, instanceID int64, content string) (int64, int64) {
	t.Helper()
	tid, err := s.DB.EnsureConfigTarget(&instanceID, "component_instance", "config.toml", "toml")
	if err != nil {
		t.Fatalf("EnsureConfigTarget: %v", err)
	}
	vr, _ := json.Marshal(map[string]any{
		"engine":   "template_toml",
		"artifact": map[string]any{"engine": "template_toml", "credential_bearing": false, "wizard_template": true},
	})
	vid, _, err := s.DB.CreateGeneratedVersion(tid, content, "wizard-template", nil, vr, nil, repo.AuditActor{Name: "wiz-test"})
	if err != nil {
		t.Fatalf("落 authored 版本: %v", err)
	}
	return tid, vid
}

func wizCfgTOML(hostname, writerIP string) string {
	return "[global]\nhostname = \"" + hostname + "\"\n[[writers]]\nurl = \"http://" + writerIP + ":8428/api/v1/write\"\n"
}

// TestWizardPinNoCrossHostCandidate 钉子面 ①：rhelhost 预览不得钉 host-a 实例的 authored 版本
//（跨主机候选回退已拆除——错投根因）；Rocky 自身无版本 → 按当前主机渲染本机模板落版钉定；
// 随后 host-a 预览遇到载体上 真机 渲染残留 → 校验拒绝不钉 → 重渲染 host-a 本机模板。
func TestWizardPinNoCrossHostCandidate(t *testing.T) {
	s := wizCfgServer(t)
	// host-a 实例目标落 authored 版本（hostname=host-a）
	_, vB := seedInstanceTargetVersion(t, s, 12, wizCfgTOML("host-a", "10.0.2.20"))

	// rhelhost 预览（Rocky 实例目标在册但无版本）
	w := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rhelhost 预览应 200: %d %s", w.Code, w.Body.String())
	}
	e := wizCfgEntry(t, w)
	ver, _ := e["version"].(map[string]any)
	if ver == nil {
		t.Fatalf("应钉定模板版\n%s", w.Body.String())
	}
	if int64(ver["id"].(float64)) == vB {
		t.Fatalf("rhelhost 预览不得钉定 host-a 实例的 authored 版本 %d", vB)
	}
	if !strings.Contains(ver["content"].(string), `hostname = "rhelhost"`) {
		t.Fatalf("rhelhost 预览应钉定按本机渲染的模板（hostname=rocky）\n%s", ver["content"])
	}
	if strings.Contains(ver["content"].(string), "host-a") {
		t.Fatalf("Rocky 钉定内容不得含他机主机名\n%s", ver["content"])
	}

	// host-a 预览：自身实例目标有 authored 版本（hostname=host-a，对 host-a 合法）→ 正常
	// 钉定自身版本（跨主机只禁「借他机」方向——自身实例版本对自身实例合法）
	w2 := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[2]}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("host-a 预览应 200: %d %s", w2.Code, w2.Body.String())
	}
	e2 := wizCfgEntry(t, w2)
	ver2, _ := e2["version"].(map[string]any)
	if ver2 == nil || int64(ver2["id"].(float64)) != vB {
		t.Fatalf("host-a 预览应钉定自身实例 authored 版本 %d\n%s", vB, w2.Body.String())
	}
}

// TestWizardPinCarrierResidueRerendered 钉子面 ①续：deploy_plan 共享载体上的他机渲染残留
//（hostname=rocky 的模板版）对 host-a 预览未过身份校验 → 不作钉定、按本机重渲染落版，
// Note 显形拒绝原因（非静默；两台实例目标均无版本的前提下走第②③段）。
func TestWizardPinCarrierResidueRerendered(t *testing.T) {
	s := wizCfgServer(t)
	// 两台实例目标均在册但均无版本；先让 rhelhost 预览渲染落版（载体现留 hostname=rocky 残留）
	w := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("rhelhost 预览应 200: %d %s", w.Code, w.Body.String())
	}
	// host-a 预览：载体版本 hostname=rocky ≠ host-a → 身份闸拒绝该候选 → 重渲染本机版
	w2 := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[2]}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("host-a 预览应 200: %d %s", w2.Code, w2.Body.String())
	}
	e2 := wizCfgEntry(t, w2)
	ver2, _ := e2["version"].(map[string]any)
	if ver2 == nil {
		t.Fatalf("host-a 预览应钉定重渲染版本\n%s", w2.Body.String())
	}
	if !strings.Contains(ver2["content"].(string), `hostname = "host-a"`) {
		t.Fatalf("host-a 预览应按本机重渲染（hostname=host-a，Rocky 残留须被身份闸拒绝）\n%s", ver2["content"])
	}
	note, _ := e2["note"].(string)
	if !strings.Contains(note, "未过装配/身份校验") {
		t.Fatalf("重渲染路径应在 Note 显形拒绝原因（非静默）: %s", note)
	}
}

// TestWizardPinBadAuthoredTOML 钉子面 ②：同主机实例目标上的坏 authored TOML（语法错）
// 被钉定前装配校验拦下 → 422 authored_config_invalid 明确报因。
func TestWizardPinBadAuthoredTOML(t *testing.T) {
	s := wizCfgServer(t)
	seedInstanceTargetVersion(t, s, 11, "[global]\nhostname = [unclosed\n[[writers]]\n")
	w := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[1]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("坏 authored TOML 预览必须 422: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["code"] != "authored_config_invalid" {
		t.Fatalf("错误码应 authored_config_invalid: %v", out["code"])
	}
}

// TestWizardPinForeignIdentity 钉子面 ③：同主机 authored 配置身份错挂他机（hostname 与
// 上报地址都是 host-a）→ 422 identity_selfcheck_failed，明细点名他机身份。
func TestWizardPinForeignIdentity(t *testing.T) {
	s := wizCfgServer(t)
	seedInstanceTargetVersion(t, s, 11, wizCfgTOML("host-a", "10.0.2.20"))
	w := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[1]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("身份错挂 authored 配置预览必须 422: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["code"] != "identity_selfcheck_failed" {
		t.Fatalf("错误码应 identity_selfcheck_failed: %v", out["code"])
	}
	det, _ := out["details"].([]any)
	if !strings.Contains(fmt.Sprint(det), "host-a") {
		t.Fatalf("明细应点名他机身份 host-a: %v", det)
	}
}

// TestWizardPinGoodAuthored 钉子面 ④：自身主机 authored 配置（hostname/上报地址=自身）
// 正常钉定（coverage=pinned，钉定目标=本实例目标）。
func TestWizardPinGoodAuthored(t *testing.T) {
	s := wizCfgServer(t)
	tidA, vA := seedInstanceTargetVersion(t, s, 11, wizCfgTOML("rhelhost", "10.0.1.10"))
	w := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[1]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("自身主机 authored 配置预览应 200: %d %s", w.Code, w.Body.String())
	}
	e := wizCfgEntry(t, w)
	ver, _ := e["version"].(map[string]any)
	if ver == nil || int64(ver["id"].(float64)) != vA {
		t.Fatalf("应钉定自身实例 authored 版本 %d\n%s", vA, w.Body.String())
	}
	if int64(e["target_id"].(float64)) != tidA {
		t.Fatalf("钉定目标应为本实例目标 %d: %v", tidA, e["target_id"])
	}
}

// TestWizardPinMultiHostRefused 钉子面 ⑤：categraf 主配置含主机身份字段，多主机单同内容
// 落盘必然身份错挂 → 422 拒绝并指明逐台部署口径。
func TestWizardPinMultiHostRefused(t *testing.T) {
	s := wizCfgServer(t)
	seedInstanceTargetVersion(t, s, 11, wizCfgTOML("rhelhost", "10.0.1.10"))
	w := wizCfgPreview(t, s, `{"component_keys":["categraf"],"host_ids":[1,2]}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("多主机 categraf 配置单必须 422: %d %s", w.Code, w.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out["code"] != "identity_selfcheck_failed" || !strings.Contains(fmt.Sprint(out["message"]), "多主机单") {
		t.Fatalf("错误应 identity_selfcheck_failed 且指明多主机口径: %v", out)
	}
}

package api

import (
	"encoding/json"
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
)

func dsTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "ds-test.db"))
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
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
		   VALUES(7,'rhel-host','192.0.2.10',22,'online',0,` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(40,'vmauth','vmauth','seed','gateway','core','restart','[{"port":8427,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at)
		   VALUES(50,40,7,'vmauth-inst','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具: %v\n%s", err, q)
		}
	}
	return s
}

func callDS(t *testing.T, h func(*gin.Context), method, target, body string, params gin.Params) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(method, target, strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Params = params
	h(c)
	return w
}

func TestDSRoleAndRender(t *testing.T) {
	if role, ok := dsRoleFor("vmagent", "remote_write"); !ok || role != "write" {
		t.Fatalf("vmagent remote_write role: %s %v", role, ok)
	}
	if _, ok := dsRoleFor("vminsert", "storage_nodes"); ok {
		t.Fatal("storage_nodes 不应接受数据源目标")
	}
	ds := &model.Datasource{Kind: "victoriametrics", BaseURL: "http://192.0.2.20:8428", WriteURL: "http://192.0.2.20:8428/api/v1/write"}
	if got := dsRenderedURL("write", ds); got != "http://192.0.2.20:8428/api/v1/write" {
		t.Fatalf("write render: %s", got)
	}
	if got := dsRenderedURL("query", ds); got != "http://192.0.2.20:8428" {
		t.Fatalf("query render: %s", got)
	}
	if got := dsEndpointOf(ds); got != "192.0.2.20:8428" {
		t.Fatalf("endpoint: %s", got)
	}
	loki := &model.Datasource{Kind: "loki", BaseURL: "http://192.0.2.30:3100"}
	if got := dsRenderedURL("push", loki); got != "http://192.0.2.30:3100/loki/api/v1/push" {
		t.Fatalf("loki push render: %s", got)
	}
}

func TestDatasourceOptionsAndApply(t *testing.T) {
	s := dsTestServer(t)
	// 手动登记一个外部 VM 数据源
	ext := &model.Datasource{Name: "外部VM", Kind: "victoriametrics",
		BaseURL: "http://192.0.2.20:8428", WriteURL: "http://192.0.2.20:8428/api/v1/write",
		Origin: "manual", Status: "unknown", CreatedAt: 1, UpdatedAt: 1}
	if err := s.DB.CreateDatasource(ext); err != nil {
		t.Fatalf("建外部数据源: %v", err)
	}
	// options：vmagent/remote_write 应只列数据源（平台 vmauth 同步登记 + 手动外部）
	w := callDS(t, s.handleComponentLinkOptions, "GET",
		"/api/component-links/options?source_component_key=vmagent&field_id=remote_write", "", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("options 状态 %d: %s", w.Code, w.Body.String())
	}
	var optResp struct {
		Data []linkOptionOut `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &optResp); err != nil {
		t.Fatalf("options 解析: %v", err)
	}
	if len(optResp.Data) != 2 {
		t.Fatalf("期望 2 个数据源选项，got %d: %+v", len(optResp.Data), optResp.Data)
	}
	var platformOpt *linkOptionOut
	for i := range optResp.Data {
		if optResp.Data[i].Origin == "platform" {
			platformOpt = &optResp.Data[i]
		}
		if optResp.Data[i].DatasourceID == nil {
			t.Fatalf("选项缺 datasource_id: %+v", optResp.Data[i])
		}
	}
	if platformOpt == nil || !platformOpt.Recommended {
		t.Fatalf("平台 vmauth 选项应存在且 recommended: %+v", optResp.Data)
	}
	if platformOpt.RenderedURL != "http://192.0.2.10:8427/insert/0/prometheus/api/v1/write" {
		t.Fatalf("vmauth write 渲染错: %s", platformOpt.RenderedURL)
	}
	// apply：选手动外部数据源
	applyBody := `{"source_host_id":7,"source_component_key":"vmagent","field_id":"remote_write","content":"global: {}\n","target_datasource_ids":[EXTID]}`
	applyBody = strings.Replace(applyBody, "EXTID", strconv.FormatInt(ext.ID, 10), 1)
	w = callDS(t, s.handleComponentLinkApply, "POST", "/api/component-links/apply", applyBody, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("apply 状态 %d: %s", w.Code, w.Body.String())
	}
	links, err := s.DB.ListLinksForField(7, "vmagent", "remote_write")
	if err != nil || len(links) != 1 {
		t.Fatalf("关联落库: %v %+v", err, links)
	}
	l := links[0]
	if l.TargetKind != "datasource" || l.TargetDatasourceID == nil || *l.TargetDatasourceID != ext.ID {
		t.Fatalf("关联目标种类错: %+v", l)
	}
	if l.RenderedURL != "http://192.0.2.20:8428/api/v1/write" {
		t.Fatalf("关联渲染错: %s", l.RenderedURL)
	}
}

func TestDatasourceCreateValidationAndPlatformGuards(t *testing.T) {
	s := dsTestServer(t)
	// 创建指标类未给 write_url → 按 base 派生（回归：创建路径曾漏派生，
	// 致向导当场添加的数据源缺写入面、关联被拒）。
	w0 := callDS(t, s.handleDatasourceCreate, "POST", "/api/datasources",
		`{"name":"派生行","kind":"victoriametrics","base_url":"http://192.0.2.20:8428"}`, nil)
	if w0.Code != http.StatusOK && w0.Code != http.StatusCreated {
		t.Fatalf("创建应成功，got %d: %s", w0.Code, w0.Body.String())
	}
	derived, err := s.DB.GetDatasourceByName("派生行")
	if err != nil || derived == nil {
		t.Fatalf("派生行应落库: %v", err)
	}
	if derived.WriteURL != "http://192.0.2.20:8428/api/v1/write" {
		t.Fatalf("创建应派生 write_url，got %q", derived.WriteURL)
	}
	// 非法类型 → 400
	w := callDS(t, s.handleDatasourceCreate, "POST", "/api/datasources",
		`{"name":"x","kind":"influxdb","base_url":"http://192.0.2.1:8086"}`, nil)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法 kind 应 400，got %d", w.Code)
	}
	// platform 行删除 → 409
	pds := &model.Datasource{Name: "平台行", Kind: "victoriametrics", BaseURL: "http://192.0.2.9:8428",
		Origin: "platform", Status: "unknown", CreatedAt: 1, UpdatedAt: 1}
	if err := s.DB.CreateDatasource(pds); err != nil {
		t.Fatalf("建平台行: %v", err)
	}
	w = callDS(t, s.handleDatasourceDelete, "DELETE", "/api/datasources/x", "",
		gin.Params{{Key: "id", Value: strconv.FormatInt(pds.ID, 10)}})
	if w.Code != http.StatusConflict {
		t.Fatalf("platform 行删除应 409，got %d: %s", w.Code, w.Body.String())
	}
	// 被关联占用的 manual 行删除 → 409
	ext := &model.Datasource{Name: "占用行", Kind: "victoriametrics", BaseURL: "http://192.0.2.21:8428",
		WriteURL: "http://192.0.2.21:8428/api/v1/write", Origin: "manual", Status: "unknown", CreatedAt: 1, UpdatedAt: 1}
	if err := s.DB.CreateDatasource(ext); err != nil {
		t.Fatalf("建占用行: %v", err)
	}
	applyBody := `{"source_host_id":7,"source_component_key":"vmagent","field_id":"remote_write","content":"global: {}\n","target_datasource_ids":[EXTID]}`
	applyBody = strings.Replace(applyBody, "EXTID", strconv.FormatInt(ext.ID, 10), 1)
	if w := callDS(t, s.handleComponentLinkApply, "POST", "/api/component-links/apply", applyBody, nil); w.Code != http.StatusOK {
		t.Fatalf("apply: %d %s", w.Code, w.Body.String())
	}
	w = callDS(t, s.handleDatasourceDelete, "DELETE", "/api/datasources/x", "",
		gin.Params{{Key: "id", Value: strconv.FormatInt(ext.ID, 10)}})
	if w.Code != http.StatusConflict {
		t.Fatalf("被占用数据源删除应 409，got %d", w.Code)
	}
}

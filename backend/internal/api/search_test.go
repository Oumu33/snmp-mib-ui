// search_test.go —— 全局搜索一口 handler 单测（SPEC B14，task-h1-search）：
// 四组分组回显/OID 组与 OID 树同权威（verified 包节点可搜）/types 过滤/limit 钳制/
// q 缺失 400/未登录 401 五钉。夹具 MIB 复用 mib_oidtree_test 的 TEST-HUAWEI 模块。
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

type searchResp struct {
	Data struct {
		Query   string                     `json:"query"`
		Limit   int                        `json:"limit"`
		Groups  map[string]json.RawMessage `json:"groups"`
		Counts  map[string]int             `json:"counts"`
		OIDScan map[string]any             `json:"oid_scan"`
	} `json:"data"`
}

func driveSearch(t *testing.T, s *Server, role, rawURL string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodGet, rawURL, nil)
	c.Request = req
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	s.handleSearch(c)
	return w
}

func seedSearchAPI(t *testing.T, s *Server) {
	t.Helper()
	now := nowMs()
	stmts := []string{
		`INSERT INTO devices(name,mgmt_ip,vendor,model,status,created_at,updated_at) VALUES('sw-core-01','10.1.0.1','Huawei','S6730','ok',` + intStr(now) + `,` + intStr(now) + `)`,
		`INSERT INTO devices(name,mgmt_ip,vendor,model,status,created_at,updated_at) VALUES('sw-edge-02','10.1.0.2','Huawei','S5735','ok',` + intStr(now) + `,` + intStr(now) + `)`,
		`INSERT INTO hosts(name,mgmt_ip,os,status,created_at,updated_at) VALUES('mon-host-01','10.2.0.1','Ubuntu 24.04','ok',` + intStr(now) + `,` + intStr(now) + `)`,
		`INSERT INTO components(key,name,display_name,category,created_at) VALUES('vmagent','vmagent','VM Agent','collect',` + intStr(now) + `)`,
	}
	for _, q := range stmts {
		if _, err := s.DB.Exec(q); err != nil {
			t.Fatalf("夹具: %v", err)
		}
	}
}

func intStr(v int64) string {
	return strconv.FormatInt(v, 10)
}

func decodeSearch(t *testing.T, w *httptest.ResponseRecorder) searchResp {
	t.Helper()
	var r searchResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解码响应: %v（body=%s）", err, w.Body.String())
	}
	return r
}

func TestSearchHandlerGroups(t *testing.T) {
	s := oidTreeTestServer(t)
	seedSearchAPI(t, s)

	// 设备组：q=sw- 命中两台设备。
	w := driveSearch(t, s, model.RoleViewer, "/api/search?q=sw-")
	if w.Code != http.StatusOK {
		t.Fatalf("q=sw- 应 200，实得 %d（%s）", w.Code, w.Body.String())
	}
	r := decodeSearch(t, w)
	if r.Data.Counts["devices"] != 2 {
		t.Fatalf("devices 应 2 命中，counts=%v", r.Data.Counts)
	}
	// OID 组：q=testvendor 命中夹具包节点（与 OID 树同权威）。
	w = driveSearch(t, s, model.RoleViewer, "/api/search?q=testvendor")
	r = decodeSearch(t, w)
	if r.Data.Counts["oids"] != 1 {
		t.Fatalf("oids 应 1 命中，counts=%v（body=%s）", r.Data.Counts, w.Body.String())
	}
	var oids []struct {
		Module string `json:"module"`
		Name   string `json:"name"`
		OID    string `json:"oid"`
	}
	if err := json.Unmarshal(r.Data.Groups["oids"], &oids); err != nil || len(oids) != 1 || oids[0].Module != "TEST-HUAWEI" || oids[0].Name != "testVendor" {
		t.Fatalf("OID 命中内容不对: %+v err=%v", oids, err)
	}
	if r.Data.OIDScan == nil || r.Data.OIDScan["modules_scanned"] == nil {
		t.Fatalf("oid_scan 应回显扫描面: %+v", r.Data.OIDScan)
	}
	// OID 数字子串：q=2011.1 命中 MODULE-IDENTITY 节点 OID。
	w = driveSearch(t, s, model.RoleViewer, "/api/search?q=2011.1")
	r = decodeSearch(t, w)
	if r.Data.Counts["oids"] < 1 {
		t.Fatalf("OID 数字子串应有命中，counts=%v", r.Data.Counts)
	}
	// 主机+组件组。
	w = driveSearch(t, s, model.RoleViewer, "/api/search?q=ubuntu")
	r = decodeSearch(t, w)
	if r.Data.Counts["hosts"] != 1 {
		t.Fatalf("hosts 应 1 命中，counts=%v", r.Data.Counts)
	}
	w = driveSearch(t, s, model.RoleViewer, "/api/search?q=vmagent")
	r = decodeSearch(t, w)
	if r.Data.Counts["components"] != 1 {
		t.Fatalf("components 应 1 命中，counts=%v", r.Data.Counts)
	}
}

func TestSearchHandlerParams(t *testing.T) {
	s := oidTreeTestServer(t)
	seedSearchAPI(t, s)

	// types 过滤（非默认选项）：只要 hosts 组。
	w := driveSearch(t, s, model.RoleViewer, "/api/search?q=10.&types=host")
	r := decodeSearch(t, w)
	if _, ok := r.Data.Groups["devices"]; ok {
		t.Fatalf("types=host 时不应回 devices 组: %v", r.Data.Groups)
	}
	if r.Data.Counts["hosts"] != 1 {
		t.Fatalf("types=host&q=10. hosts 应 1，counts=%v", r.Data.Counts)
	}
	// limit 钳制（非默认）：两台设备 limit=1 只回 1。
	w = driveSearch(t, s, model.RoleViewer, "/api/search?q=sw-&limit=1")
	r = decodeSearch(t, w)
	if r.Data.Counts["devices"] != 1 || r.Data.Limit != 1 {
		t.Fatalf("limit=1 应钳制为 1 命中，counts=%v limit=%d", r.Data.Counts, r.Data.Limit)
	}
	// q 缺失 400；未知 types 400；未登录 401。
	if w := driveSearch(t, s, model.RoleViewer, "/api/search"); w.Code != http.StatusBadRequest {
		t.Fatalf("q 缺失应 400，实得 %d", w.Code)
	}
	if w := driveSearch(t, s, model.RoleViewer, "/api/search?q=x&types=bogus"); w.Code != http.StatusBadRequest {
		t.Fatalf("types 非法应 400，实得 %d", w.Code)
	}
	if w := driveSearch(t, s, "", "/api/search?q=sw-"); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，实得 %d", w.Code)
	}
}

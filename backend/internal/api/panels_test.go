package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/service/panelgen"
)

// 下发与预览同守卫：采集面无序列时整单 422 点名拒绝，且拒绝发生在
// Grafana 接触之前（用不可达 Grafana 地址区分：守卫缺位时会先撞 Grafana 回 502）。
func TestDispatchPanelsNoDataGuard(t *testing.T) {
	s := dsTestServer(t)
	now := time.Now().UnixMilli()
	if _, err := s.DB.Exec(`INSERT INTO devices(id,name,mgmt_ip,status,created_at,updated_at) VALUES(42,'sw-guard-01','10.9.0.1','ok',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	var sym string
	for _, m := range panelgen.Mappings {
		if m.Verified && !m.Hidden {
			sym = m.Symbol
			break
		}
	}
	if sym == "" {
		t.Skip("映射表无已验真项")
	}
	body := fmt.Sprintf(`{"device_id":42,"symbols":[%q],"grafana_base_url":"http://127.0.0.1:1","grafana_credential_id":999,"datasource_uid":"x"}`, sym)

	// VM 无序列 → 422 点名该符号
	emptyVM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
	}))
	defer emptyVM.Close()
	t.Setenv(vmQueryBaseURLEnv, emptyVM.URL)
	rec := callDS(t, s.handleDispatchPanels, http.MethodPost, "/api/mib/panels/dispatch", body, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), sym) {
		t.Fatalf("无序列下发应 422 点名 %s，得 %d：%s", sym, rec.Code, rec.Body.String())
	}

	// VM 有序列 → 守卫放行，流程继续到凭据校验（999 不存在 → 404），证明不误拦有数下发
	oneVM := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":[{"__name__":"x","device_id":"42"}]}`))
	}))
	defer oneVM.Close()
	t.Setenv(vmQueryBaseURLEnv, oneVM.URL)
	rec = callDS(t, s.handleDispatchPanels, http.MethodPost, "/api/mib/panels/dispatch", body, nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("有序列应越过守卫到凭据校验 404，得 %d：%s", rec.Code, rec.Body.String())
	}
}

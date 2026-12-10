package datasources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestDeriveURLs(t *testing.T) {
	cases := []struct{ key, ep, base, write string }{
		{"vmauth", "192.0.2.10:8427", "http://192.0.2.10:8427/select/0/prometheus", "http://192.0.2.10:8427/insert/0/prometheus/api/v1/write"},
		{"victoria-metrics", "192.0.2.10:8428", "http://192.0.2.10:8428", "http://192.0.2.10:8428/api/v1/write"},
		{"vmselect", "192.0.2.10:8481", "http://192.0.2.10:8481/select/0/prometheus", ""},
		{"vminsert", "192.0.2.10:8480", "", "http://192.0.2.10:8480/insert/0/prometheus/api/v1/write"},
		{"victoria-logs", "192.0.2.10:9428", "http://192.0.2.10:9428", ""},
		{"loki", "192.0.2.10:3100", "http://192.0.2.10:3100", ""},
	}
	for _, c := range cases {
		base, write := DeriveURLs(c.key, c.ep)
		if base != c.base || write != c.write {
			t.Errorf("%s: got base=%q write=%q, want base=%q write=%q", c.key, base, write, c.base, c.write)
		}
	}
}

func TestProbeURL(t *testing.T) {
	vm := &model.Datasource{Kind: "victoriametrics", BaseURL: "http://h:8428"}
	if got := probeURL(vm); got != "http://h:8428/api/v1/query?query=up" {
		t.Fatalf("vm probe: %s", got)
	}
	ins := &model.Datasource{Kind: "victoriametrics", WriteURL: "http://h:8480/insert/0/prometheus/api/v1/write"}
	if got := probeURL(ins); got != "http://h:8480/health" {
		t.Fatalf("vminsert probe: %s", got)
	}
	loki := &model.Datasource{Kind: "loki", BaseURL: "http://h:3100"}
	if got := probeURL(loki); got != "http://h:3100/ready" {
		t.Fatalf("loki probe: %s", got)
	}
}

// probeTestDS 用 httptest 服务验 ProbeOne 的三态派生（需真库回写，用内存行+fake 库不可行——
// 这里只验 probeURL 目标与 HTTP 行为的组合：直接对服务发请求核对状态码口径）。
func TestProbeHTTPBehavior(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer up.Close()
	resp, err := probeClient.Get(up.URL + "/api/v1/query?query=up")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("up server: %v %v", resp, err)
	}
	resp.Body.Close()
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer auth.Close()
	resp, err = probeClient.Get(auth.URL)
	if err != nil || resp.StatusCode != 401 {
		t.Fatalf("auth server: %v %v", resp, err)
	}
	resp.Body.Close()
	// 关停的地址 → 连接失败（down 口径）
	resp, err = probeClient.Get(up.URL + "x")
	_ = resp
	if err == nil {
		t.Fatal("期望连接失败")
	}
	_ = context.Background
}

package versionwatch

//  仓库 manifest 摘要实拉测试：本地假仓库复演 docker.io 匿名
// Bearer 流程（401 挑战 → /token → 带令牌 200 + Docker-Content-Digest）。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const fakeDigest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// fakeRegistry 假仓库：known 映射 tag→是否可达；全部先 401 挑战。
func fakeRegistry(t *testing.T, known map[string]bool) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"token":"tok-1"}`)
	})
	mux.HandleFunc("/v2/", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			w.Header().Set("WWW-Authenticate",
				fmt.Sprintf(`Bearer realm="%s/token",service="registry.docker.io",scope="repository:victoriametrics/vmagent:pull"`, srv.URL))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		tag := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if !known[tag] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Docker-Content-Digest", "sha256:"+fakeDigest)
		w.WriteHeader(http.StatusOK)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchManifestDigestBearerFlow(t *testing.T) {
	srv := fakeRegistry(t, map[string]bool{"v1.155.0": true})
	t.Setenv("MIBUI_REGISTRY_BASE", srv.URL)
	digest, tag, err := FetchManifestDigest(context.Background(), nil, "victoriametrics/vmagent", "1.155.0")
	if err != nil {
		t.Fatalf("实拉应成功: %v", err)
	}
	if digest != fakeDigest || tag != "v1.155.0" {
		t.Fatalf("摘要/标签不对: %s %s", digest, tag)
	}
}

func TestFetchManifestDigestTagFallback(t *testing.T) {
	srv := fakeRegistry(t, map[string]bool{"13.3.1": true})
	t.Setenv("MIBUI_REGISTRY_BASE", srv.URL)
	digest, tag, err := FetchManifestDigest(context.Background(), nil, "grafana/grafana", "13.3.1")
	if err != nil {
		t.Fatalf("回退标签应成功: %v", err)
	}
	if digest != fakeDigest || tag != "13.3.1" {
		t.Fatalf("摘要/标签不对: %s %s", digest, tag)
	}
}

func TestFetchManifestDigestMissing(t *testing.T) {
	srv := fakeRegistry(t, map[string]bool{})
	t.Setenv("MIBUI_REGISTRY_BASE", srv.URL)
	if _, _, err := FetchManifestDigest(context.Background(), nil, "victoriametrics/vmagent", "9.9.9"); err == nil {
		t.Fatal("两标签都不存在应报错，不许编造摘要")
	}
}

func TestFetchManifestDigestClusterTag(t *testing.T) {
	// 集群三件上游只有 -cluster 后缀标签：应命中并回该标签。
	srv := fakeRegistry(t, map[string]bool{"v1.158.0-cluster": true})
	t.Setenv("MIBUI_REGISTRY_BASE", srv.URL)
	digest, tag, err := FetchManifestDigest(context.Background(), nil, "victoriametrics/vminsert", "1.158.0")
	if err != nil {
		t.Fatalf("集群标签应可锁定: %v", err)
	}
	if digest != fakeDigest || tag != "v1.158.0-cluster" {
		t.Fatalf("摘要/标签不对: %s %s", digest, tag)
	}
	// 非集群组件不许误锁 -cluster 变体。
	srv2 := fakeRegistry(t, map[string]bool{"v1.158.0-cluster": true})
	t.Setenv("MIBUI_REGISTRY_BASE", srv2.URL)
	if _, _, err := FetchManifestDigest(context.Background(), nil, "victoriametrics/vmagent", "1.158.0"); err == nil {
		t.Fatal("非集群组件不许走 -cluster 候选")
	}
}

func TestParseImageRef(t *testing.T) {
	cases := []struct{ in, host, repo string }{
		{"victoriametrics/vmagent", "docker.io", "victoriametrics/vmagent"},
		{"telegraf", "docker.io", "library/telegraf"},
		{"quay.io/prometheus/alertmanager", "quay.io", "prometheus/alertmanager"},
		{"localhost:5000/x/y", "localhost:5000", "x/y"},
	}
	for _, tc := range cases {
		h, r := ParseImageRef(tc.in)
		if h != tc.host || r != tc.repo {
			t.Errorf("ParseImageRef(%q)=(%q,%q) 期望 (%q,%q)", tc.in, h, r, tc.host, tc.repo)
		}
	}
}

// upstream_test.go —— 官方对照服务（VS-3）：映射/解析/缓存/离线四路；假传输层注入（无 socket）。
package upstream

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

const fakeReleases = `[
  {"tag_name":"v1.156.0","published_at":"2026-10-30T10:00:00Z","html_url":"https://github.com/x/releases/tag/v1.156.0","draft":false},
  {"tag_name":"v1.155.0","published_at":"2026-09-30T10:00:00Z","html_url":"https://github.com/x/releases/tag/v1.155.0","draft":false},
  {"tag_name":"","published_at":"2026-09-01T10:00:00Z","html_url":"","draft":false},
  {"tag_name":"v1.154.0-draft","published_at":"2026-08-30T10:00:00Z","html_url":"","draft":true}
]`

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func fakeResp(status int, body string, req *http.Request) *http.Response {
	return &http.Response{StatusCode: status, Status: "x",
		Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: req}
}

// testSvc 假官方源注入（无 socket：RoundTripper 回放；待办自定义状态码/响应体）。
func testSvc(t *testing.T, handle func(url string) (int, string)) *Service {
	t.Helper()
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		status, body := handle(req.URL.String())
		return fakeResp(status, body, req), nil
	})
	return NewWithClient("https://api.fake.invalid", &http.Client{Transport: rt})
}

// TestReleasesFetchAndParse 拉取解析：≤15 条、空 tag/draft 剔除、发布时间转 UTC ms。
func TestReleasesFetchAndParse(t *testing.T) {
	svc := testSvc(t, func(u string) (int, string) {
		if !strings.Contains(u, "/repos/VictoriaMetrics/VictoriaMetrics/releases") {
			t.Fatalf("应按映射仓库拉取，实得 %s", u)
		}
		if got := strings.SplitN(u[strings.Index(u, "?")+1:], "&", 2)[0]; got != "per_page=15" {
			t.Fatalf("per_page=15（老平台同值），实得 %q", got)
		}
		return 200, fakeReleases
	})
	snap := svc.Releases("victoria-metrics")
	if !snap.Available || len(snap.Releases) != 2 {
		t.Fatalf("应得 2 条有效 release（空 tag/draft 剔除）: %+v", snap)
	}
	if snap.Releases[0].Tag != "v1.156.0" || snap.Releases[0].PublishedAt == 0 {
		t.Fatalf("首条解析: %+v", snap.Releases[0])
	}
}

// TestReleasesCache 命中缓存不重拉（TTL ≥1 小时）；缓存带 Cached 标记、FetchedAt=原抓取时刻。
func TestReleasesCache(t *testing.T) {
	calls := 0
	svc := testSvc(t, func(u string) (int, string) {
		calls++
		return 200, fakeReleases
	})
	first := svc.Releases("vmagent")
	second := svc.Releases("vmagent")
	if calls != 1 {
		t.Fatalf("缓存期内应只拉一次，实拉 %d 次", calls)
	}
	if !second.Cached || second.FetchedAt != first.FetchedAt {
		t.Fatalf("缓存命中应带原抓取时刻: first=%+v second=%+v", first, second)
	}
	if svc.ttl < 60*60e9 { // ≥1 小时（ns）
		t.Fatalf("缓存 TTL 应 ≥1 小时（任务书 VS-3），实得 %v", svc.ttl)
	}
}

// TestReleasesOffline 拉不到→Available=false 带离线原因、失败不缓存（恢复后下请求重试）。
func TestReleasesOffline(t *testing.T) {
	state := 0
	svc := testSvc(t, func(u string) (int, string) {
		state++
		if state == 1 {
			return 502, ""
		}
		return 200, fakeReleases
	})
	down := svc.Releases("loki")
	if down.Available || down.Reason == "" {
		t.Fatalf("不可用应如实带原因: %+v", down)
	}
	if len(down.Releases) != 0 {
		t.Fatalf("不可用不得带编造版本清单（不收编 fallbackVersions）: %+v", down.Releases)
	}
	up := svc.Releases("loki")
	if !up.Available || state != 2 {
		t.Fatalf("失败不缓存：恢复后应重试成功（state=%d）", state)
	}
}

// TestRepoForUnmapped 未登记组件对照如实不可用（不编造映射）；老平台三条映射原样在。
func TestRepoForUnmapped(t *testing.T) {
	if _, ok := RepoFor("topology"); ok {
		t.Fatalf("topology 为源仓库自研（无上游发布物）——不得编造映射")
	}
	for key, want := range map[string]string{
		"snmp-exporter": "prometheus/snmp_exporter",
		"telegraf":      "influxdata/telegraf",
		"categraf":      "flashcatcloud/categraf",
	} {
		if got, ok := RepoFor(key); !ok || got != want {
			t.Fatalf("老平台映射收编 %s: %s %v", key, got, ok)
		}
	}
	svc := testSvc(t, func(u string) (int, string) { t.Fatal("未登记组件不得发起抓取"); return 0, "" })
	snap := svc.Releases("topology")
	if snap.Available || snap.Reason == "" {
		t.Fatalf("未登记组件对照应如实不可用: %+v", snap)
	}
	if got := ReleaseURL("snmp-exporter", "v0.31.0"); got != "https://github.com/prometheus/snmp_exporter/releases/tag/v0.31.0" {
		t.Fatalf("source_url 推导: %s", got)
	}
}

// TestAssetDigestsVerifyPath 修复三摘要核验口：资产 digest 提取/前缀剥离/tag 双探。
func TestAssetDigestsVerifyPath(t *testing.T) {
	asset := `{"assets":[{"name":"vm.tar.gz","digest":"sha256:` + strings.Repeat("a", 64) + `","size":1},{"name":"bad.txt","digest":"not-hex","size":1}]}`
	svc := testSvc(t, func(u string) (int, string) {
		if strings.Contains(u, "/releases/tags/v1.155.0") {
			return 200, asset
		}
		return 404, ""
	})
	got, ok := svc.AssetDigests("victoria-metrics", "v1.155.0")
	if !ok || len(got) != 1 || got[0] != strings.Repeat("a", 64) {
		t.Fatalf("资产 digest 提取/前缀剥离: got=%v ok=%v", got, ok)
	}
	// 不带 v 入参 → tag 双探应命中
	got2, ok2 := svc.AssetDigests("victoria-metrics", "1.155.0")
	if !ok2 || len(got2) != 1 {
		t.Fatalf("tag 双探命中: got=%v ok=%v", got2, ok2)
	}
	// 未知 tag / 官方 5xx → ok=false（无法校验口径）
	if _, ok3 := svc.AssetDigests("victoria-metrics", "9.9.9"); ok3 {
		t.Fatalf("未知 tag 应 ok=false")
	}
	down := testSvc(t, func(u string) (int, string) { return 503, "" })
	if _, ok4 := down.AssetDigests("victoria-metrics", "v1.155.0"); ok4 {
		t.Fatalf("官方 5xx 应 ok=false")
	}
	// 未登记组件不发起抓取，如实 ok=false
	if _, ok5 := svc.AssetDigests("topology", "v1.155.0"); ok5 {
		t.Fatalf("未登记组件应 ok=false（不发起抓取）")
	}
}

// TestReleasesAtomFallback GitHub API 403 限流时降级 releases.atom：
// 仍能感知最新官方 tag，且不清空可选项语义（可用=true）。
func TestReleasesAtomFallback(t *testing.T) {
	atom := `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <title>helm-chart/1.14.4: chore(main): Release v0.32.0</title>
    <updated>2026-11-01T10:00:00Z</updated>
    <link href="https://github.com/prometheus/snmp_exporter/releases/tag/v0.32.0" />
  </entry>
</feed>`
	svc := NewWithClient("https://api.fake.invalid", &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.String(), "/repos/prometheus/snmp_exporter/releases") {
			return fakeResp(http.StatusForbidden, `{"message":"rate limit"}`, req), nil
		}
		if strings.Contains(req.URL.String(), "/prometheus/snmp_exporter/releases.atom") {
			return fakeResp(http.StatusOK, atom, req), nil
		}
		return fakeResp(http.StatusNotFound, "", req), nil
	})})
	snap := svc.Releases("snmp-exporter")
	if !snap.Available || len(snap.Releases) != 1 || snap.Releases[0].Tag != "v0.32.0" {
		t.Fatalf("Atom fallback 应返回最新 tag: %+v", snap)
	}
}

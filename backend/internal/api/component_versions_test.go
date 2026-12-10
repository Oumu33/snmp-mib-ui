// component_versions_test.go —— 版本选择修复线（回归）：归一对照双向同 + import 摘要强制校验。
// 环境注记：本沙箱禁 socket，统一用假 RoundTripper 注入（upstream.NewWithClient），全程零实网。
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"mibui-fusion/backend/internal/service/upstream"
)

// roundTripFunc 假传输层（无 socket；回放官方响应体的注入口）。
type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// fakeUpstream 假官方源：releases 列表路由（对照面）+ releases/tags 资产路由（摘要核验口）。
func fakeUpstream(t *testing.T, releasesJSON string, assets map[string]string) *upstream.Service {
	t.Helper()
	rt := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		u := req.URL.String()
		switch {
		case strings.Contains(u, "/releases/tags/"):
			tag := u[strings.LastIndex(u, "/tags/")+len("/tags/"):]
			standalone, ok := assets[tag]
			if !ok {
				return &http.Response{StatusCode: http.StatusNotFound, Status: "404 Not Found",
					Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header), Request: req}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK",
				Body: io.NopCloser(strings.NewReader(standalone)), Header: make(http.Header), Request: req}, nil
		case strings.Contains(u, "/releases?per_page="):
			return &http.Response{StatusCode: http.StatusOK, Status: "200 OK",
				Body: io.NopCloser(strings.NewReader(releasesJSON)), Header: make(http.Header), Request: req}, nil
		default:
			t.Fatalf("假官方源意外路径: %s", u)
			return nil, fmt.Errorf("意外路径: %s", u)
		}
	})
	return upstream.NewWithClient("https://api.fake.invalid", &http.Client{Transport: rt})
}

func upstreamTestServer(t *testing.T, svc *upstream.Service) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "vercomp.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	tsI := int64(1700000000000)
	if _, err := db.DB.Exec("INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at) " +
		"VALUES(42,'grafana','grafana','seed','metrics','standard','restart','[]'," + strconv.FormatInt(tsI, 10) + ")"); err != nil {
		t.Fatalf("组件: %v", err)
	}
	if _, err := db.DB.Exec("INSERT INTO component_versions(component_id,version,image_digest,digest_pending,is_default,created_at) "+
		"VALUES(42,'13.3.0',?,0,1,?)", strings.Repeat("5", 64), tsI); err != nil {
		t.Fatalf("版本行: %v", err)
	}
	return &Server{DB: db, Upstream: svc}
}

func grafanaReleasesJSON() string {
	return `[{"tag_name":"v13.4.0","published_at":"2026-10-01T00:00:00Z","html_url":"https://github.com/grafana/grafana/releases/tag/v13.4.0","draft":false},` +
		`{"tag_name":"v13.3.0","published_at":"2026-09-01T00:00:00Z","html_url":"https://github.com/grafana/grafana/releases/tag/v13.3.0","draft":false}]`
}

func withAssetsJSON(digest string) string {
	return fmt.Sprintf(`{"tag_name":"v13.3.0","assets":[{"name":"grafana_13.3.0_amd64.deb","digest":"sha256:%s","size":1}]}`, digest)
}

func TestVersionCanonicalMatchLocked(t *testing.T) {
	// 伤疤用例回归：库内 grafana "13.3.0"（无 v），官方 tag "v13.3.0"（带 v）。
	// 归一口径：对照比较 strip 前导 v → locked=true、in_upstream=true（两向共证）。
	s := upstreamTestServer(t, fakeUpstream(t, grafanaReleasesJSON(), nil))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/components/grafana/versions/upstream", nil)
	c.Params = []gin.Param{{Key: "key", Value: "grafana"}}
	s.handleVersionsUpstream(c)
	if w.Code != http.StatusOK {
		t.Fatalf("对照面 200，实得 %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Data struct {
			UpstreamVersions []struct {
				TagName         string `json:"tag"` // 对照面序列化列名=Tag（github tag_name 仅官方 API 形）
				Locked          bool   `json:"locked"`
				LockedVersionID *int64 `json:"locked_version_id"`
			} `json:"upstream_versions"`
			LockedVersions []struct {
				Version    string `json:"version"`
				InUpstream *bool  `json:"in_upstream"`
			} `json:"locked_versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析响应: %v", err)
	}
	// v13.3.0 tag → 命中已锁行（方向一：官方→库）
	found := false
	for _, u := range body.Data.UpstreamVersions {
		if u.TagName == "v13.3.0" && u.Locked && u.LockedVersionID != nil {
			found = true
		}
	}
	if !found {
		t.Fatalf("已锁 13.3.0 应被 v13.3.0 tag 命中（归一收缩）：%+v", body.Data.UpstreamVersions)
	}
	// 13.3.0 锁版行 → in_upstream=true（方向二：库→官方）
	inFound := false
	for _, lv := range body.Data.LockedVersions {
		if lv.Version == "13.3.0" {
			if lv.InUpstream == nil || !*lv.InUpstream {
				t.Fatalf("13.3.0 应 in_upstream=true（tag v13.3.0 在官方）：%+v", lv)
			}
			inFound = true
		}
	}
	if !inFound {
		t.Fatalf("锁版行缺失: %+v", body.Data.LockedVersions)
	}
}

func TestVersionCanonicalMatchLockedVForm(t *testing.T) {
	// 反形：库内带 v（v13.3.0 入库形态）+ 官方无 v 的 tag 形对照，归一亦须双向命中。
	s := upstreamTestServer(t, fakeUpstream(t, `[{"tag_name":"v13.3.0","published_at":"2026-09-01T00:00:00Z","html_url":"u","draft":false}]`, nil))
	if _, err := s.DB.DB.Exec("DELETE FROM component_versions"); err != nil {
		t.Fatalf("清场: %v", err)
	}
	ts := int64(1700000000001)
	if _, err := s.DB.DB.Exec("INSERT INTO component_versions(component_id,version,image_digest,digest_pending,is_default,created_at) VALUES(42,'v13.3.0',?,0,1,?)", strings.Repeat("5", 64), ts); err != nil {
		t.Fatalf("重建: %v", err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/components/grafana/versions/upstream", nil)
	c.Params = []gin.Param{{Key: "key", Value: "grafana"}}
	s.handleVersionsUpstream(c)
	var body struct {
		Data struct {
			UpstreamVersions []struct {
				Tag    string `json:"tag"`
				Locked bool   `json:"locked"`
			} `json:"upstream_versions"`
			LockedVersions []struct {
				Version    string `json:"version"`
				InUpstream *bool  `json:"in_upstream"`
			} `json:"locked_versions"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if len(body.Data.UpstreamVersions) != 1 || !body.Data.UpstreamVersions[0].Locked {
		t.Fatalf("库带 v 形态亦应被 tag 命中: %+v", body.Data.UpstreamVersions)
	}
	if len(body.Data.LockedVersions) != 1 || body.Data.LockedVersions[0].InUpstream == nil || !*body.Data.LockedVersions[0].InUpstream {
		t.Fatalf("库带 v 形态 in_upstream 亦 true: %+v", body.Data.LockedVersions)
	}
}

func TestVersionCanonicalImportNormalizes(t *testing.T) {
	// import 行带 v 前缀也归一入库：不两种写法并存；摘要须与官方资产实算一致（修复三）。
	good := strings.Repeat("c", 64)
	s := upstreamTestServer(t, fakeUpstream(t, grafanaReleasesJSON(), map[string]string{
		"v13.2.5": withAssetsJSON(good),
	}))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/components/grafana/versions/import",
		strings.NewReader(`{"version":"v13.2.5","sha256":"`+good+`"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}})
	c.Params = []gin.Param{{Key: "key", Value: "grafana"}}
	s.handleImportComponentVersion(c)
	if w.Code != http.StatusCreated {
		t.Fatalf("摘要对上应 201：code=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"version":"13.2.5"`) {
		t.Fatalf("入库行必须归一（去 v）：%s", w.Body.String())
	}
	var n int
	if err := s.DB.DB.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE version='13.2.5'`).Scan(&n); err != nil {
		t.Fatalf("查行: %v", err)
	}
	if n != 1 {
		t.Fatalf("归一后应恰 1 行，实得 %d", n)
	}
}

func TestVersionImportDigestMismatchRejected(t *testing.T) {
	// 假摘要（全 a）必须被拒：官方侧有 v13.2.5 资产且 digest 是真实值 c…，a… 对不上 → 拒落库。
	s := upstreamTestServer(t, fakeUpstream(t, grafanaReleasesJSON(), map[string]string{
		"v13.2.5": withAssetsJSON(strings.Repeat("c", 64)),
	}))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/components/grafana/versions/import",
		strings.NewReader(`{"version":"13.2.5","sha256":"`+strings.Repeat("a", 64)+`"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}})
	c.Params = []gin.Param{{Key: "key", Value: "grafana"}}
	s.handleImportComponentVersion(c)
	if w.Code != http.StatusConflict {
		t.Fatalf("摘要不符应拒（409）：code=%d body=%s", w.Code, w.Body.String())
	}
	var n int
	if err := s.DB.DB.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE version='13.2.5'`).Scan(&n); err != nil {
		t.Fatalf("查行: %v", err)
	}
	if n != 0 {
		t.Fatalf("拒落库后不得有行，实得 %d", n)
	}
}

func TestVersionImportDigestUnverifiableNotStored(t *testing.T) {
	// 官方源不可达/无资产摘要：回「无法校验」且不落库（绝不拿未验证值入库）。
	s := upstreamTestServer(t, fakeUpstream(t, grafanaReleasesJSON(), nil))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/components/grafana/versions/import",
		strings.NewReader(`{"version":"13.2.5","sha256":"`+strings.Repeat("b", 64)+`"}`))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}})
	c.Params = []gin.Param{{Key: "key", Value: "grafana"}}
	s.handleImportComponentVersion(c)
	if w.Code != http.StatusConflict {
		t.Fatalf("无法校验应拒（409）：code=%d body=%s", w.Code, w.Body.String())
	}
	var n int
	if err := s.DB.DB.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE version='13.2.5'`).Scan(&n); err != nil {
		t.Fatalf("查行: %v", err)
	}
	if n != 0 {
		t.Fatalf("无法校验不得落库，实得 %d 行", n)
	}
}

// TestVersionSyncAddsPendingOnly GitHub 同步只新增 pending_verify 行，不覆盖已锁版本/
// 不抢默认版（自动更新可选项的核心安全边界）。
func TestVersionSyncAddsPendingOnly(t *testing.T) {
	s := upstreamTestServer(t, fakeUpstream(t, grafanaReleasesJSON(), nil))
	res, err := s.versionSyncService().SyncComponent(context.Background(), "grafana", repo.AuditActor{Name: "sync-test"})
	if err != nil {
		t.Fatalf("sync: %v", err)
	}
	if !res.Available || res.Added != 1 || len(res.AddedVersions) != 1 || res.AddedVersions[0] != "13.4.0" {
		t.Fatalf("sync result: %+v", res)
	}
	var pending, defaults int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=42 AND version='13.4.0' AND digest_pending=1 AND verify_status='pending_verify'`).Scan(&pending); err != nil {
		t.Fatalf("query pending: %v", err)
	}
	if pending != 1 {
		t.Fatalf("13.4.0 应为 pending_verify 一行，实得 %d", pending)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=42 AND is_default=1`).Scan(&defaults); err != nil {
		t.Fatalf("query default: %v", err)
	}
	if defaults != 1 {
		t.Fatalf("默认版应恰一，实得 %d", defaults)
	}
	var defVer string
	if err := s.DB.QueryRow(`SELECT version FROM component_versions WHERE component_id=42 AND is_default=1`).Scan(&defVer); err != nil {
		t.Fatalf("query default version: %v", err)
	}
	if defVer != "13.3.0" {
		t.Fatalf("新 pending 行不得抢默认版，实得 %s", defVer)
	}
}

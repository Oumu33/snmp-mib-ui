package versionwatch

// OCI 镜像摘要锁定（ / 复判 B.15）：按组件 image_ref + 版本号到镜像
// 仓库实拉 manifest 摘要（Docker-Content-Digest），供版本行补登
// image_digest_oci。只认仓库回执、不编造：拉不到/对不上如实报错，
// 调用方保持原行不写。标签候选序：「v」+版本（victoriametrics/prom 系
// GitHub 发布惯例）→ 版本原样（grafana/telegraf 系）。匿名 Bearer 流程
// 按仓库 401 的 WWW-Authenticate 走（docker.io 与自建仓库同路）。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"
)

// clusterOnlyRepos 只发布 -cluster 后缀镜像标签的仓库（VictoriaMetrics
// 集群三件：Docker Hub 实测 plain 标签不存在）。
var clusterOnlyRepos = map[string]bool{
	"victoriametrics/vminsert":  true,
	"victoriametrics/vmselect":  true,
	"victoriametrics/vmstorage": true,
}

// ParseImageRef 拆 image_ref → (仓库主机, 仓库路径)。首段含 '.'/':' 或为
// localhost 视为自建仓库主机；否则 docker.io（单段名补 library/ 前缀）。
func ParseImageRef(imageRef string) (host, repoPath string) {
	ref := strings.TrimSpace(imageRef)
	parts := strings.Split(ref, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		return parts[0], strings.Join(parts[1:], "/")
	}
	if len(parts) == 1 {
		return "docker.io", "library/" + parts[0]
	}
	return "docker.io", ref
}

// registryBase 仓库 API 基址（离线演练注入口：MIBUI_REGISTRY_BASE 覆盖，
// 形如 http://127.0.0.1:5000；docker.io 映射 registry-1.docker.io）。
func registryBase(host string) string {
	if v := strings.TrimRight(os.Getenv("MIBUI_REGISTRY_BASE"), "/"); v != "" {
		return v
	}
	if host == "docker.io" {
		return "https://registry-1.docker.io"
	}
	return "https://" + host
}

// digestHTTPClient 仓库抓取客户端（可选 MIBUI_UPSTREAM_PROXY，与 upstream 同口径）。
func digestHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if p := strings.TrimSpace(os.Getenv("MIBUI_UPSTREAM_PROXY")); p != "" {
		if u, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Timeout: 30 * time.Second, Transport: tr}
}

const manifestAccept = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.docker.distribution.manifest.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json"

var sha256HexRe = regexp.MustCompile(`^[0-9a-f]{64}$`)
var bearerRe = regexp.MustCompile(`(?i)Bearer\s+realm="([^"]+)"(?:,\s*service="([^"]*)")?(?:,\s*scope="([^"]*)")?`)

// FetchManifestDigest 实拉 manifest 摘要：返回 (摘要 hex（无 sha256: 前缀）, 命中的标签)。
func FetchManifestDigest(ctx context.Context, client *http.Client, imageRef, version string) (string, string, error) {
	if client == nil {
		client = digestHTTPClient()
	}
	host, repoPath := ParseImageRef(imageRef)
	base := registryBase(host)
	candidates := []string{"v" + version, version}
	if strings.HasPrefix(version, "v") {
		candidates = []string{version, strings.TrimPrefix(version, "v")}
	}
	// 集群专用镜像（vminsert/vmselect/vmstorage）上游只发布 -cluster 后缀标签
	// （实测 plain 标签恒 404，1.158.0 登记时实锤）——这三仓在 plain 候选后
	// 追加 -cluster 候选；其余组件不追加，防误锁集群变体。
	if clusterOnlyRepos[repoPath] {
		extra := make([]string, 0, len(candidates))
		for _, cand := range candidates {
			extra = append(extra, cand+"-cluster")
		}
		candidates = append(candidates, extra...)
	}
	var lastErr error
	for _, tag := range candidates {
		digest, err := fetchOneTag(ctx, client, base, repoPath, tag)
		if err == nil {
			return digest, tag, nil
		}
		lastErr = err
	}
	return "", "", fmt.Errorf("镜像 %s 标签候选（%s）均未取到 manifest 摘要: %w", imageRef, strings.Join(candidates, "/"), lastErr)
}

// fetchOneTag 单标签抓取（含一次匿名 Bearer 重试）。
func fetchOneTag(ctx context.Context, client *http.Client, base, repoPath, tag string) (string, error) {
	endpoint := fmt.Sprintf("%s/v2/%s/manifests/%s", base, repoPath, url.PathEscape(tag))
	do := func(token string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", manifestAccept)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return client.Do(req)
	}
	resp, err := do("")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		challenge := resp.Header.Get("WWW-Authenticate")
		m := bearerRe.FindStringSubmatch(challenge)
		if m == nil {
			return "", fmt.Errorf("仓库 401 且无 Bearer 挑战（%s）", challenge)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		token, err := fetchAnonymousToken(ctx, client, m[1], m[2], m[3])
		if err != nil {
			return "", err
		}
		resp2, err := do(token)
		if err != nil {
			return "", err
		}
		defer resp2.Body.Close()
		resp = resp2
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, resp.Body)
		return "", fmt.Errorf("仓库回 %d（tag=%s）", resp.StatusCode, tag)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	raw := strings.TrimSpace(resp.Header.Get("Docker-Content-Digest"))
	digest := strings.TrimPrefix(raw, "sha256:")
	if !sha256HexRe.MatchString(digest) {
		return "", fmt.Errorf("仓库回执摘要格式异常: %q", raw)
	}
	return digest, nil
}

// fetchAnonymousToken 按挑战取匿名 pull 令牌（docker.io auth 惯例）。
func fetchAnonymousToken(ctx context.Context, client *http.Client, realm, service, scope string) (string, error) {
	q := url.Values{}
	if service != "" {
		q.Set("service", service)
	}
	if scope != "" {
		q.Set("scope", scope)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm+"?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("令牌端点回 %d", resp.StatusCode)
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", err
	}
	if body.Token != "" {
		return body.Token, nil
	}
	if body.AccessToken != "" {
		return body.AccessToken, nil
	}
	return "", fmt.Errorf("令牌端点未回 token")
}

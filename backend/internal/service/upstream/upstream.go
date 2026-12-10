// Package upstream —— 组件官方版本对照（VS-3；task-verstyle 版本选择对齐老平台打法线）。
// 打法收编自老平台 /root/zcode-run/src/snmp-mib-ui/backend/internal/service/github.go
// GitHubService.GetVersions：组件→官方仓库映射表、releases API per_page=15、进程内缓存、
// 拉取失败如实降级。两处明示差异（不偷偷对齐）：
//  1. 老平台 fallbackVersions 硬编码兜底版本清单不收编——新平台兜底=已锁可选项不受影响
//     +对照区「官方对照不可用（离线）」注记（编造版本清单违反无据不编口径）；
//  2. 老平台拉到即选（选了即生成），新平台对照结果只作对照与候选（未锁新版仅显形，
//     入库完成前不进可选项、不许被选——D1 锁版闸不放开）。
//
// 仓库映射出处（无据不登记，未登记组件对照如实返回不可用）：
//   - 老平台 github.go collectorRepos（snmp-exporter/telegraf/categraf 三条原样收编）；
//   - 新平台 内部台账（2026-10-29 官方 releases API 核验实录）。
package upstream

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// repoByComponent 组件 key → 官方 GitHub 仓库（owner/repo）。
// 出处逐条对账：内部台账 官方源实录 + 老仓库 github.go collectorRepos。
var repoByComponent = map[string]string{
	// 老平台 github.go collectorRepos 三条（原样收编，行号 27-31）
	"snmp-exporter": "prometheus/snmp_exporter",
	"telegraf":      "influxdata/telegraf",
	"categraf":      "flashcatcloud/categraf",
	// 内部台账：VictoriaMetrics 套件同仓（§1 基线版本实录）
	"victoria-metrics": "VictoriaMetrics/VictoriaMetrics",
	"vmagent":          "VictoriaMetrics/VictoriaMetrics",
	"vmalert":          "VictoriaMetrics/VictoriaMetrics",
	// 2026-11-18 平台扩展注册（VM 全家桶补缺）：集群三件套与 vmauth 同仓同 release
	"vminsert":  "VictoriaMetrics/VictoriaMetrics",
	"vmselect":  "VictoriaMetrics/VictoriaMetrics",
	"vmstorage": "VictoriaMetrics/VictoriaMetrics",
	"vmauth":    "VictoriaMetrics/VictoriaMetrics",
	"vmbackup":  "VictoriaMetrics/VictoriaMetrics",
	"vmrestore": "VictoriaMetrics/VictoriaMetrics",
	"vmctl":     "VictoriaMetrics/VictoriaMetrics",
	// VictoriaLogs 独立仓、独立版本线
	"victoria-logs": "VictoriaMetrics/VictoriaLogs",
	// 内部台账 逐条官方源
	"alertmanager":      "prometheus/alertmanager",
	"blackbox-exporter": "prometheus/blackbox_exporter",
	"node-exporter":     "prometheus/node_exporter",
	"alloy":             "grafana/alloy",
	"grafana":           "grafana/grafana",
	"ipmi-exporter":     "prometheus-community/ipmi_exporter",
	"loki":              "grafana/loki",
	"redfish-exporter":  "jenningsloy318/redfish_exporter",
	"syslog-ng":         "syslog-ng/syslog-ng",
	"promtail":          "grafana/promtail",
	"pyroscope":         "grafana/pyroscope",
	"tempo":             "grafana/tempo",
	// topology：源仓库自研构建物、无上游发布物（version-locks.yaml 头注）——不登记，对照如实不可用
}

// RepoFor 组件官方仓库映射查询（未登记返回 false——对照区如实注记，不编造）。
func RepoFor(componentKey string) (string, bool) {
	repo, ok := repoByComponent[componentKey]
	return repo, ok
}

// ReleaseURL 官方 release 页 URL（对照区与入库 source_url 落账同源推导——
// 官方来源不另设字段口径，统一由本映射推导，改映射即全链一致）。
func ReleaseURL(componentKey, version string) string {
	repo, ok := RepoFor(componentKey)
	if !ok || version == "" {
		return ""
	}
	return fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, version)
}

// Release 对照区单条官方发布（tag 即版本串；published_at=官方发布时间 UTC ms）。
type Release struct {
	Tag         string `json:"tag"`
	PublishedAt int64  `json:"published_at"`
	URL         string `json:"url"`
}

// Snapshot 一次官方对照结果（可用性如实：Available=false 时 Reason 必带原因）。
type Snapshot struct {
	ComponentKey string    `json:"component_key"`
	Repo         string    `json:"repo"` // 空=官方仓库未登记
	Available    bool      `json:"available"`
	Reason       string    `json:"reason,omitempty"` // 不可用原因（离线/未登记）
	Releases     []Release `json:"releases"`         // 官方 releases 最近 ≤15 个（官方发布序）
	FetchedAt    int64     `json:"fetched_at"`       // 抓取时刻 UTC ms（命中缓存=原抓取时刻，对照区如实显示）
	Cached       bool      `json:"cached"`
}

const (
	// fetchTimeout API 单次抓取超时（任务书 VS-3：≤5s；老平台 10s 收紧）。
	fetchTimeout = 5 * time.Second
	// atomFetchTimeout Atom 降级抓取超时（GitHub 的 releases.atom 可到数百 KB，代理链路需更宽）。
	atomFetchTimeout = 30 * time.Second
	// cacheTTL 缓存有效期（任务书 VS-3：≥1 小时；取 90 分钟）。
	cacheTTL = 90 * time.Minute
	// perPage 官方 releases 拉取条数（老平台 github.go 行 60 同值 per_page=15）。
	perPage = 15
)

// envBase 抓取基址（离线演练注入口：MIBUI_UPSTREAM_GITHUB_API 覆盖默认官方 API 基址）。
func envBase() string {
	if v := strings.TrimRight(os.Getenv("MIBUI_UPSTREAM_GITHUB_API"), "/"); v != "" {
		return v
	}
	return "https://api.github.com"
}

// envWebBase GitHub 网页/Atom 基址（api.github.com 限流时的降级抓取口）。
func envWebBase() string {
	if v := strings.TrimRight(os.Getenv("MIBUI_UPSTREAM_GITHUB_WEB"), "/"); v != "" {
		return v
	}
	return "https://github.com"
}

// newHTTPClient 生产抓取客户端（可选 MIBUI_UPSTREAM_PROXY 显式代理；
// 比依赖 http.ProxyFromEnvironment 的进程级缓存更可控）。
func newHTTPClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if p := strings.TrimSpace(os.Getenv("MIBUI_UPSTREAM_PROXY")); p != "" {
		if u, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	return &http.Client{Timeout: fetchTimeout, Transport: tr}
}

// Service 官方版本对照服务（进程内缓存；失败不缓存——恢复后下一请求即重试）。
type Service struct {
	client  *http.Client
	base    string
	webBase string
	ttl     time.Duration

	mu    sync.RWMutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	snap      Snapshot
	expiresAt time.Time
}

// New 构造（base 缺省官方 API 基址，可用 MIBUI_UPSTREAM_GITHUB_API 覆盖；测试传 httptest 基址）。
func New(base string) *Service {
	return NewWithClient(base, &http.Client{Timeout: fetchTimeout})
}

// NewWithClient 构造（注入客户端：离线/无 socket 测试用假 RoundTripper 注入口）。
func NewWithClient(base string, client *http.Client) *Service {
	if base == "" {
		base = envBase()
	}
	if client == nil {
		client = &http.Client{Timeout: fetchTimeout}
	}
	return &Service{client: client, base: base, webBase: envWebBase(), ttl: cacheTTL, cache: make(map[string]cacheEntry)}
}

type ghRelease struct {
	TagName     string `json:"tag_name"`
	PublishedAt string `json:"published_at"`
	HTMLURL     string `json:"html_url"`
	Draft       bool   `json:"draft"`
}

// Releases 官方 releases 最近 ≤15 个（组件未登记/抓取失败均如实返回 Available=false，
// 不抛错——对照是增强呈现，不挡可选项主链）。
func (s *Service) Releases(componentKey string) Snapshot {
	repo, ok := RepoFor(componentKey)
	if !ok {
		return Snapshot{ComponentKey: componentKey, Available: false,
			Reason: "官方仓库未登记——对照不可用（无据不编造映射）", Releases: []Release{}, FetchedAt: nowMs()}
	}
	s.mu.RLock()
	if e, hit := s.cache[componentKey]; hit && time.Now().Before(e.expiresAt) {
		s.mu.RUnlock()
		out := e.snap
		out.Cached = true
		return out
	}
	s.mu.RUnlock()

	snap := s.fetch(componentKey, repo)
	if !snap.Available {
		return snap // 失败不缓存：恢复后下一请求即重试（离线注记每次如实）
	}
	s.mu.Lock()
	s.cache[componentKey] = cacheEntry{snap: snap, expiresAt: time.Now().Add(s.ttl)}
	s.mu.Unlock()
	return snap
}

func (s *Service) fetch(componentKey, repo string) Snapshot {
	fail := func(reason string) Snapshot {
		return Snapshot{ComponentKey: componentKey, Repo: repo, Available: false,
			Reason: "官方对照不可用（离线）：" + reason, Releases: []Release{}, FetchedAt: nowMs()}
	}
	releases, status, err := s.fetchAPI(repo)
	if err == nil && len(releases) > 0 {
		return Snapshot{ComponentKey: componentKey, Repo: repo, Available: true,
			Releases: releases, FetchedAt: nowMs()}
	}
	// GitHub API 限流/网络失败时降级到 releases.atom（Atom 不受 API 速率限制）。
	// 5xx 不降级（保留既有离线语义，避免把上游故障伪装成可用）。
	if status == http.StatusForbidden || status == http.StatusTooManyRequests || status == 0 {
		atomReleases, atomErr := s.fetchAtom(repo)
		if atomErr == nil && len(atomReleases) > 0 {
			return Snapshot{ComponentKey: componentKey, Repo: repo, Available: true,
				Releases: atomReleases, FetchedAt: nowMs()}
		}
		if atomErr != nil {
			if err != nil {
				err = fmt.Errorf("%v; Atom fallback: %w", err, atomErr)
			} else {
				err = atomErr
			}
		}
	}
	if err != nil {
		return fail(err.Error())
	}
	return fail("官方 releases 空返回")
}

func (s *Service) fetchAPI(repo string) ([]Release, int, error) {
	url := fmt.Sprintf("%s/repos/%s/releases?per_page=%d", s.base, repo, perPage)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "mibui-fusion")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("官方 API HTTP %d", resp.StatusCode)
	}
	var raw []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, resp.StatusCode, err
	}
	rels := make([]Release, 0, len(raw))
	for _, r := range raw {
		if r.TagName == "" || r.Draft {
			continue
		}
		rels = append(rels, Release{Tag: r.TagName, PublishedAt: parseGhTime(r.PublishedAt), URL: r.HTMLURL})
	}
	if len(rels) == 0 {
		return nil, resp.StatusCode, fmt.Errorf("官方 releases 空返回")
	}
	return rels, resp.StatusCode, nil
}

var atomVersionRe = regexp.MustCompile(`(?:syslog-ng-)?v?\d+\.\d+\.\d+`)

// fetchAtom GitHub releases.atom 降级读取（API 限流时仍可感知最新版本；不伪造版本清单）。
func (s *Service) fetchAtom(repo string) ([]Release, error) {
	feedURL := fmt.Sprintf("%s/%s/releases.atom", s.webBase, repo)
	req, err := http.NewRequest(http.MethodGet, feedURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "mibui-fusion")
	atomClient := *s.client
	atomClient.Timeout = atomFetchTimeout
	resp, err := atomClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("官方 releases.atom HTTP %d", resp.StatusCode)
	}
	var feed struct {
		Entries []struct {
			Title   string `xml:"title"`
			Updated string `xml:"updated"`
			Links   []struct {
				Href string `xml:"href,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return nil, err
	}
	rels := make([]Release, 0, len(feed.Entries))
	for _, e := range feed.Entries {
		link := ""
		tag := ""
		for _, l := range e.Links {
			if idx := strings.Index(l.Href, "/releases/tag/"); idx >= 0 {
				link = l.Href
				tag = l.Href[idx+len("/releases/tag/"):]
				if i := strings.IndexAny(tag, "?#"); i >= 0 {
					tag = tag[:i]
				}
				if unescaped, err := url.PathUnescape(tag); err == nil {
					tag = unescaped
				}
				break
			}
		}
		if tag == "" {
			// Fallback: only accept a version-shaped prefix at the beginning of the
			// title. Never scan arbitrary path segments such as helm-chart/1.2.3.
			title := strings.TrimSpace(e.Title)
			if loc := atomVersionRe.FindStringIndex(title); loc != nil && loc[0] == 0 {
				tag = title[loc[0]:loc[1]]
			}
		}
		if tag == "" {
			continue
		}
		rels = append(rels, Release{Tag: tag, PublishedAt: parseGhTime(e.Updated), URL: link})
	}
	if len(rels) == 0 {
		return nil, fmt.Errorf("官方 releases.atom 空返回")
	}
	return rels, nil
}

// AssetDigests 官方 release 资产实算 sha256 摘要清单（修复三·import 摘要强制校验核验口）：
// 按组件→官方仓库映射定位 release（tag 双探：原样 + v 前缀，均属官方命名空间，归一口经
// CanonicalVersion 判定等价），解析 GET /repos/{owner}/{repo}/releases/tags/{tag} 的资产
// digest 字段（github 侧上架时实算的 sha256，与官方 checksums 文件同值——fix-versionrows
// 台账已在案对账）。返回 {bare hex 摘要列表, 官方资产在案}；官方源不可达/未登记/资产无摘要
// 一律 ok=false 由调用方按「无法校验」处理——零猜测、零编造。
func (s *Service) AssetDigests(componentKey, version string) ([]string, bool) {
	repo, ok := RepoFor(componentKey)
	if !ok || version == "" {
		return nil, false
	}
	tags := []string{version}
	if CanonicalMatchTag(version) == "v"+strings.TrimSpace(version) {
		tags = append(tags, "v"+strings.TrimSpace(version))
	}
	for _, tag := range tags {
		digests, ok := s.assetDigestsForTag(repo, tag)
		if ok {
			return digests, true
		}
	}
	return nil, false
}

// CanonicalMatchTag tag 探序（修复三·核验口用）：版本串已是 tag 形则原样优先。
func CanonicalMatchTag(version string) string {
	v := strings.TrimSpace(version)
	if strings.HasPrefix(v, "v") && len(v) >= 2 && v[1] >= '0' && v[1] <= '9' {
		return v
	}
	return "v" + v
}

func (s *Service) assetDigestsForTag(repo, tag string) ([]string, bool) {
	url := fmt.Sprintf("%s/repos/%s/releases/tags/%s", s.base, repo, tag)
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "mibui-fusion")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var raw struct {
		Assets []struct {
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, false
	}
	out := make([]string, 0, len(raw.Assets))
	for _, a := range raw.Assets {
		h := strings.TrimPrefix(strings.TrimSpace(a.Digest), "sha256:")
		if isHex64(h) {
			out = append(out, strings.ToLower(h))
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

// parseGhTime GitHub API RFC3339 时间 → UTC ms（解析失败如实 0，不编）。
func parseGhTime(s string) int64 {
	if s == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return 0
	}
	return t.UTC().UnixMilli()
}

func nowMs() int64 { return time.Now().UTC().UnixMilli() }

// isHex64 64 位小写十六进制判定（资产 digest 形态核验；禁宽口径）。
func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

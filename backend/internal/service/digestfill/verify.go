// verify.go —— 单条版本官方核验：查 release（tag 在案）→ 选资产（资产名在案）→ 取官方校验物原值
// → 下载实算 sha256 → 包内二进制实算 → 与台账 image_digest 对账。零猜测：任何一环缺证据即返回原因。
package digestfill

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mibui-fusion/backend/internal/service/upstream"
)

// Config 核验器配置（基址全部可注入：单测用 httptest 假官方源）。
type Config struct {
	APIBase       string            // GitHub API 基址（空=MIBUI_UPSTREAM_GITHUB_API 或 https://api.github.com）
	WebBase       string            // GitHub 下载基址（空=MIBUI_UPSTREAM_GITHUB_WEB 或 https://github.com）
	ExternalBases map[string]string // 外部官方门户基址覆盖（键见 DefaultExternalBases）
	Client        *http.Client
	Token         string // GitHub API token（仅用于 API 请求，防限流；不发往下载链接）
	TempDir       string // 下载临时目录父目录（空=系统临时目录）
	Now           func() time.Time
	Specs         map[string]ArtifactSpec // nil=BuiltinSpecs()
	MaxAssetBytes int64                   // 单个制品大小上限（<=0 取 2GiB）
}

const (
	defaultMaxAssetBytes int64 = 2 << 30
	maxChecksumBytes     int64 = 4 << 20
	maxReleaseJSONBytes  int64 = 16 << 20
)

// Evidence 单条核验证据（成功=三对证据齐；失败=已取得的部分证据，便于排查）。
type Evidence struct {
	Repo            string   `json:"repo,omitempty"`
	Tag             string   `json:"tag,omitempty"`
	Asset           string   `json:"asset,omitempty"`
	AssetURL        string   `json:"asset_url,omitempty"`
	External        bool     `json:"external,omitempty"` // true=资产取自官方门户（非 GitHub release 资产）
	ChecksumSources []string `json:"checksum_sources,omitempty"`
	OfficialSHA256  string   `json:"official_sha256,omitempty"`
	AssetSHA256     string   `json:"asset_sha256,omitempty"`
	AssetBytes      int64    `json:"asset_bytes,omitempty"`
	InnerPath       string   `json:"inner_path,omitempty"`
	InnerSHA256     string   `json:"inner_sha256,omitempty"`
	Layer           string   `json:"layer,omitempty"`  // inner=包内二进制层；asset=资产本身
	Digest          string   `json:"digest,omitempty"` // 通过时写回台账的 image_digest
	CheckedAt       string   `json:"checked_at"`
}

// Verdict 单条核验结论。
type Verdict struct {
	OK          bool
	Unsupported bool
	Reason      string
	Evidence    Evidence
}

type ghAsset struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

type ghReleaseInfo struct {
	TagName string    `json:"tag_name"`
	Draft   bool      `json:"draft"`
	Assets  []ghAsset `json:"assets"`
}

type releaseLookup struct {
	info *ghReleaseInfo // nil 且 err nil = 官方无此 tag（404）
	err  error
}

type downloadResult struct {
	path string
	sha  string
	size int64
	err  error
}

type checksumValue struct {
	source string
	sum    string
}

// httpStatusError 非 200 响应（404 单独识别：旁挂校验物不存在≠下载失败）。
type httpStatusError struct {
	URL  string
	Code int
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d（%s）", e.Code, e.URL)
}

// Verifier 官方核验器（同一次运行内 release 查询与下载结果按 URL 缓存——VM 全家桶共用同一 vmutils 包）。
type Verifier struct {
	cfg       Config
	tmp       string
	releases  map[string]releaseLookup
	downloads map[string]downloadResult
	seq       int
}

// NewVerifier 构造核验器（创建独立临时目录，Close 清理）。
func NewVerifier(cfg Config) (*Verifier, error) {
	if cfg.APIBase == "" {
		cfg.APIBase = envOr("MIBUI_UPSTREAM_GITHUB_API", "https://api.github.com")
	}
	if cfg.WebBase == "" {
		cfg.WebBase = envOr("MIBUI_UPSTREAM_GITHUB_WEB", "https://github.com")
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	cfg.WebBase = strings.TrimRight(cfg.WebBase, "/")
	bases := map[string]string{}
	for k, v := range DefaultExternalBases {
		bases[k] = v
	}
	for k, v := range cfg.ExternalBases {
		if strings.TrimSpace(v) != "" {
			bases[k] = strings.TrimRight(strings.TrimSpace(v), "/")
		}
	}
	cfg.ExternalBases = bases
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: 10 * time.Minute}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Specs == nil {
		cfg.Specs = BuiltinSpecs()
	}
	if cfg.MaxAssetBytes <= 0 {
		cfg.MaxAssetBytes = defaultMaxAssetBytes
	}
	tmp, err := os.MkdirTemp(cfg.TempDir, "digestfill-")
	if err != nil {
		return nil, fmt.Errorf("临时目录创建失败：%w", err)
	}
	return &Verifier{cfg: cfg, tmp: tmp, releases: map[string]releaseLookup{}, downloads: map[string]downloadResult{}}, nil
}

// Close 清理本次运行的下载临时文件。
func (v *Verifier) Close() error {
	return os.RemoveAll(v.tmp)
}

func (v *Verifier) nowString() string {
	return v.cfg.Now().UTC().Format(time.RFC3339)
}

// VerifyVersion 单条核验。ledgerDigest/digestPending 为台账现值：台账已有 digest 时必须与官方制品
// 实算逐位一致才算通过；台账 digest 为空（digest_pending）时以官方核验通过的实算值回填。
func (v *Verifier) VerifyVersion(component, version, ledgerDigest string, digestPending bool) Verdict {
	ev := Evidence{CheckedAt: v.nowString()}
	fail := func(format string, a ...any) Verdict {
		return Verdict{Reason: oneLine(fmt.Sprintf(format, a...)), Evidence: ev}
	}
	spec, ok := v.cfg.Specs[component]
	if !ok {
		return Verdict{Unsupported: true, Evidence: ev,
			Reason: "本工具未登记该组件的官方制品口径（资产名/校验物/包内路径），不验"}
	}
	if spec.Unsupported != "" {
		return Verdict{Unsupported: true, Reason: spec.Unsupported, Evidence: ev}
	}
	repoName := spec.Repo
	if repoName == "" {
		r, ok := upstream.RepoFor(component)
		if !ok {
			return Verdict{Unsupported: true, Evidence: ev, Reason: "官方仓库未登记（upstream 映射无该组件），不验"}
		}
		repoName = r
	}
	ev.Repo = repoName
	if strings.TrimSpace(version) == "" {
		return fail("版本号为空")
	}

	// ① tag 在案
	rel, tag, err := v.resolveRelease(repoName, version)
	if err != nil {
		return fail("官方源不可达（release 查询失败）：%v", err)
	}
	if rel == nil {
		return fail("上游无此版：官方仓库 %s 无 tag %s", repoName, strings.Join(tagCandidates(version), " / "))
	}
	ev.Tag = tag
	ver := bareVersion(tag)

	// ② 资产名在案
	assetName, assetURL, gh, err := v.pickAsset(spec, repoName, tag, ver, rel)
	if err != nil {
		return fail("%v", err)
	}
	ev.Asset, ev.AssetURL, ev.External = assetName, assetURL, gh == nil

	// ③ 官方校验物原值
	officials, innerOfficial, err := v.officialChecksums(spec, repoName, tag, ver, rel, assetName, assetURL, gh)
	if err != nil {
		return fail("%v", err)
	}
	if len(officials) == 0 {
		return fail("官方未发布该资产校验物（release 内 checksums 文件 / 旁挂 .sha256 / GitHub 资产 digest 均无 %s 条目）——单方实算不足三对证据", assetName)
	}
	official := officials[0].sum
	for _, c := range officials {
		ev.ChecksumSources = append(ev.ChecksumSources, c.source)
	}
	for _, c := range officials[1:] {
		if c.sum != official {
			return fail("官方校验物互相不一致：%s", describeChecksums(officials))
		}
	}
	ev.OfficialSHA256 = official

	// ④ 下载实算
	dl := v.download(assetURL, v.cfg.MaxAssetBytes)
	if dl.err != nil {
		return fail("制品下载失败（%s）：%v", assetName, dl.err)
	}
	ev.AssetSHA256, ev.AssetBytes = dl.sha, dl.size
	if dl.sha != official {
		return fail("校验不符：官方 %s 原值 %s，下载实算 %s", strings.Join(ev.ChecksumSources, "+"), official, dl.sha)
	}
	layer := dl.sha
	ev.Layer = "asset"
	if spec.InnerPattern != "" {
		re, err := regexp.Compile(expandRegex(spec.InnerPattern, ver, tag))
		if err != nil {
			return fail("包内路径口径正则无效 %q：%v", spec.InnerPattern, err)
		}
		innerPath, innerSHA, err := hashInner(dl.path, assetName, re)
		if err != nil {
			return fail("包内二进制取值失败：%v", err)
		}
		ev.InnerPath, ev.InnerSHA256, ev.Layer = innerPath, innerSHA, "inner"
		if want, ok := innerOfficial[path.Base(innerPath)]; ok && want != innerSHA {
			return fail("包内二进制校验不符：官方 checksums %s=%s，解包实算 %s", path.Base(innerPath), want, innerSHA)
		}
		layer = innerSHA
	}

	// ⑤ 与台账对账
	ledger := strings.ToLower(strings.TrimSpace(ledgerDigest))
	if ledger != "" && ledger != layer {
		hint := ""
		if ev.Layer == "inner" && ledger == ev.AssetSHA256 {
			hint = "（台账值=资产包层 sha256，本工具口径为包内二进制层，口径异构需人工裁定）"
		}
		return fail("台账 image_digest %s 与官方制品实算 %s（%s 层）不符%s", ledger, layer, ev.Layer, hint)
	}
	_ = digestPending // 台账为空即回填；非空必须逐位一致（上面已判），digest_pending 标记不改变判据
	ev.Digest = layer
	return Verdict{OK: true, Evidence: ev}
}

// resolveRelease tag 双探；任一候选查询出错且无候选命中 → 返回错误（不把网络故障当「无此版」）。
func (v *Verifier) resolveRelease(repoName, version string) (*ghReleaseInfo, string, error) {
	var firstErr error
	for _, tag := range tagCandidates(version) {
		lk := v.lookupRelease(repoName, tag)
		if lk.err != nil {
			if firstErr == nil {
				firstErr = lk.err
			}
			continue
		}
		if lk.info != nil {
			return lk.info, lk.info.TagName, nil
		}
	}
	return nil, "", firstErr
}

func (v *Verifier) lookupRelease(repoName, tag string) releaseLookup {
	key := repoName + "@" + tag
	if lk, ok := v.releases[key]; ok {
		return lk
	}
	lk := v.fetchRelease(repoName, tag)
	v.releases[key] = lk
	return lk
}

func (v *Verifier) fetchRelease(repoName, tag string) releaseLookup {
	u := fmt.Sprintf("%s/repos/%s/releases/tags/%s", v.cfg.APIBase, repoName, url.PathEscape(tag))
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return releaseLookup{err: err}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mibui-fusion-digestfill")
	if v.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+v.cfg.Token)
	}
	resp, err := v.cfg.Client.Do(req)
	if err != nil {
		return releaseLookup{err: err}
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return releaseLookup{}
	case http.StatusForbidden, http.StatusTooManyRequests:
		return releaseLookup{err: fmt.Errorf("官方 API HTTP %d（疑似限流，可设 GITHUB_TOKEN 后重跑）", resp.StatusCode)}
	default:
		return releaseLookup{err: fmt.Errorf("官方 API HTTP %d", resp.StatusCode)}
	}
	var info ghReleaseInfo
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxReleaseJSONBytes)).Decode(&info); err != nil {
		return releaseLookup{err: fmt.Errorf("官方 API 响应解析失败：%w", err)}
	}
	if info.Draft {
		return releaseLookup{}
	}
	if info.TagName == "" {
		info.TagName = tag
	}
	return releaseLookup{info: &info}
}

// pickAsset 资产选择：GitHub release 资产按模板恰一命中；无命中且有官方门户模板时取门户 URL。
func (v *Verifier) pickAsset(spec ArtifactSpec, repoName, tag, ver string, rel *ghReleaseInfo) (string, string, *ghAsset, error) {
	for _, pat := range spec.AssetPatterns {
		re, err := regexp.Compile(expandRegex(pat, ver, tag))
		if err != nil {
			return "", "", nil, fmt.Errorf("资产名口径正则无效 %q：%v", pat, err)
		}
		var hits []int
		for i := range rel.Assets {
			if re.MatchString(rel.Assets[i].Name) {
				hits = append(hits, i)
			}
		}
		if len(hits) > 1 {
			names := make([]string, 0, len(hits))
			for _, i := range hits {
				names = append(names, rel.Assets[i].Name)
			}
			return "", "", nil, fmt.Errorf("资产匹配不唯一（%s）：%s", pat, strings.Join(names, "、"))
		}
		if len(hits) == 1 {
			a := rel.Assets[hits[0]]
			return a.Name, v.releaseDownloadURL(repoName, tag, a.Name), &a, nil
		}
	}
	if spec.ExternalURL != "" {
		u := expandName(spec.ExternalURL, ver, tag, "", v.cfg.ExternalBases[spec.ExternalBase])
		return path.Base(u), u, nil, nil
	}
	return "", "", nil, fmt.Errorf("资产缺失：release %s 无匹配资产（口径 %s；现有资产 %s）",
		tag, strings.Join(spec.AssetPatterns, " | "), listAssetNames(rel.Assets, 8))
}

func (v *Verifier) releaseDownloadURL(repoName, tag, name string) string {
	return fmt.Sprintf("%s/%s/releases/download/%s/%s", v.cfg.WebBase, repoName, url.PathEscape(tag), url.PathEscape(name))
}

// officialChecksums 收集该资产的全部官方校验值（checksums 文件 → 旁挂 .sha256 → GitHub 资产 digest），
// 另返回 checksums 文件全量条目（basename→sha256），供包内二进制交叉核对。
func (v *Verifier) officialChecksums(spec ArtifactSpec, repoName, tag, ver string, rel *ghReleaseInfo, assetName, assetURL string, gh *ghAsset) ([]checksumValue, map[string]string, error) {
	var vals []checksumValue
	all := map[string]string{}
	names := map[string]bool{}
	for _, a := range rel.Assets {
		names[a.Name] = true
	}
	if gh != nil {
		for _, tpl := range spec.ChecksumAssets {
			name := expandName(tpl, ver, tag, assetName, "")
			if !names[name] {
				continue
			}
			dl := v.download(v.releaseDownloadURL(repoName, tag, name), maxChecksumBytes)
			if dl.err != nil {
				return nil, nil, fmt.Errorf("官方校验物 %s 下载失败：%v", name, dl.err)
			}
			b, err := os.ReadFile(dl.path)
			if err != nil {
				return nil, nil, fmt.Errorf("官方校验物 %s 读取失败：%v", name, err)
			}
			m := parseChecksums(string(b))
			for k, s := range m {
				if _, dup := all[k]; !dup {
					all[k] = s
				}
			}
			if s, ok := m[assetName]; ok {
				vals = append(vals, checksumValue{source: "checksums_file:" + name, sum: s})
			}
		}
	}
	if spec.Sidecar {
		sideName := assetName + ".sha256"
		sideURL := ""
		if gh != nil {
			if names[sideName] {
				sideURL = v.releaseDownloadURL(repoName, tag, sideName)
			}
		} else {
			sideURL = assetURL + ".sha256"
		}
		if sideURL != "" {
			dl := v.download(sideURL, maxChecksumBytes)
			var se *httpStatusError
			switch {
			case dl.err == nil:
				b, err := os.ReadFile(dl.path)
				if err != nil {
					return nil, nil, fmt.Errorf("官方旁挂校验物 %s 读取失败：%v", sideName, err)
				}
				s := parseSidecar(string(b), assetName)
				if s == "" {
					return nil, nil, fmt.Errorf("官方旁挂校验物 %s 无可解析的 sha256", sideName)
				}
				vals = append(vals, checksumValue{source: "sidecar:" + sideName, sum: s})
			case errors.As(dl.err, &se) && se.Code == http.StatusNotFound:
				// 官方未发布旁挂校验物：如实为无，交由后续来源或最终「无校验物」判定。
			default:
				return nil, nil, fmt.Errorf("官方旁挂校验物 %s 下载失败：%v", sideName, dl.err)
			}
		}
	}
	if gh != nil {
		raw := strings.TrimSpace(gh.Digest)
		if strings.HasPrefix(raw, "sha256:") {
			if d := normalizeHex(strings.TrimPrefix(raw, "sha256:")); d != "" {
				vals = append(vals, checksumValue{source: "github_asset_digest", sum: d})
			}
		}
	}
	return vals, all, nil
}

func (v *Verifier) download(u string, limit int64) downloadResult {
	if r, ok := v.downloads[u]; ok {
		return r
	}
	r := v.fetchToFile(u, limit)
	v.downloads[u] = r
	return r
}

func (v *Verifier) fetchToFile(u string, limit int64) downloadResult {
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return downloadResult{err: err}
	}
	req.Header.Set("User-Agent", "mibui-fusion-digestfill")
	resp, err := v.cfg.Client.Do(req)
	if err != nil {
		return downloadResult{err: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return downloadResult{err: &httpStatusError{URL: u, Code: resp.StatusCode}}
	}
	v.seq++
	p := filepath.Join(v.tmp, fmt.Sprintf("dl-%04d", v.seq))
	f, err := os.Create(p)
	if err != nil {
		return downloadResult{err: err}
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, limit+1))
	closeErr := f.Close()
	if copyErr != nil {
		return downloadResult{err: fmt.Errorf("读取中断：%w", copyErr)}
	}
	if closeErr != nil {
		return downloadResult{err: closeErr}
	}
	if n > limit {
		return downloadResult{err: fmt.Errorf("超过大小上限 %d 字节", limit)}
	}
	if resp.ContentLength >= 0 && n != resp.ContentLength {
		return downloadResult{err: fmt.Errorf("下载不完整：%d/%d 字节", n, resp.ContentLength)}
	}
	return downloadResult{path: p, sha: hex.EncodeToString(h.Sum(nil)), size: n}
}

// hashInner 包内二进制实算（tar.gz / zip；路径须恰一命中）。
func hashInner(archivePath, assetName string, re *regexp.Regexp) (string, string, error) {
	low := strings.ToLower(assetName)
	switch {
	case strings.HasSuffix(low, ".tar.gz") || strings.HasSuffix(low, ".tgz"):
		return hashInnerTarGz(archivePath, re)
	case strings.HasSuffix(low, ".zip"):
		return hashInnerZip(archivePath, re)
	}
	return "", "", fmt.Errorf("资产 %s 非 tar.gz/zip 包，无法按包内路径取二进制", assetName)
}

func hashInnerTarGz(archivePath string, re *regexp.Regexp) (string, string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", "", fmt.Errorf("gzip 解包失败：%w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var hits []string
	hitPath, hitSHA := "", ""
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", "", fmt.Errorf("tar 解包失败：%w", err)
		}
		if !hdr.FileInfo().Mode().IsRegular() {
			continue
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if !re.MatchString(name) {
			continue
		}
		hits = append(hits, name)
		if len(hits) == 1 {
			h := sha256.New()
			if _, err := io.Copy(h, tr); err != nil {
				return "", "", fmt.Errorf("包内文件 %s 读取失败：%w", name, err)
			}
			hitPath, hitSHA = name, hex.EncodeToString(h.Sum(nil))
		}
	}
	return pickInner(hits, hitPath, hitSHA, re)
}

func hashInnerZip(archivePath string, re *regexp.Regexp) (string, string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", "", fmt.Errorf("zip 解包失败：%w", err)
	}
	defer zr.Close()
	var hits []string
	hitPath, hitSHA := "", ""
	for _, zf := range zr.File {
		if !zf.FileInfo().Mode().IsRegular() {
			continue
		}
		name := strings.TrimPrefix(zf.Name, "./")
		if !re.MatchString(name) {
			continue
		}
		hits = append(hits, name)
		if len(hits) == 1 {
			rc, err := zf.Open()
			if err != nil {
				return "", "", fmt.Errorf("包内文件 %s 打开失败：%w", name, err)
			}
			h := sha256.New()
			_, copyErr := io.Copy(h, rc)
			rc.Close()
			if copyErr != nil {
				return "", "", fmt.Errorf("包内文件 %s 读取失败：%w", name, copyErr)
			}
			hitPath, hitSHA = name, hex.EncodeToString(h.Sum(nil))
		}
	}
	return pickInner(hits, hitPath, hitSHA, re)
}

func pickInner(hits []string, hitPath, hitSHA string, re *regexp.Regexp) (string, string, error) {
	if len(hits) == 0 {
		return "", "", fmt.Errorf("包内未找到匹配 %s 的二进制", re.String())
	}
	if len(hits) > 1 {
		return "", "", fmt.Errorf("包内匹配不唯一：%s", strings.Join(hits, "、"))
	}
	return hitPath, hitSHA, nil
}

var reBSDChecksum = regexp.MustCompile(`^SHA256 \((.+)\) = ([0-9a-fA-F]{64})$`)

// parseChecksums 解析官方 checksums 文件（GNU「hash  name」/「hash *name」与 BSD「SHA256 (name) = hash」），
// 键取 basename。
func parseChecksums(text string) map[string]string {
	out := map[string]string{}
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := reBSDChecksum.FindStringSubmatch(line); m != nil {
			out[path.Base(strings.TrimSpace(m[1]))] = strings.ToLower(m[2])
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := normalizeHex(fields[0])
		if sum == "" {
			continue
		}
		name := strings.TrimSpace(line[len(fields[0]):])
		name = strings.TrimPrefix(name, "*")
		if name == "" {
			continue
		}
		out[path.Base(name)] = sum
	}
	return out
}

// parseSidecar 旁挂 .sha256：首个 64 位 hex；若带文件名则须是该资产。
func parseSidecar(text, assetName string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	sum := normalizeHex(fields[0])
	if sum == "" {
		return ""
	}
	if len(fields) >= 2 && path.Base(strings.TrimPrefix(fields[1], "*")) != assetName {
		return ""
	}
	return sum
}

func normalizeHex(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 64 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return ""
		}
	}
	return s
}

func describeChecksums(vals []checksumValue) string {
	parts := make([]string, 0, len(vals))
	for _, c := range vals {
		parts = append(parts, c.source+"="+c.sum)
	}
	return strings.Join(parts, "；")
}

func listAssetNames(assets []ghAsset, max int) string {
	if len(assets) == 0 {
		return "（无）"
	}
	names := make([]string, 0, max)
	for i, a := range assets {
		if i >= max {
			break
		}
		names = append(names, a.Name)
	}
	s := strings.Join(names, "、")
	if len(assets) > max {
		s += fmt.Sprintf(" 等 %d 个", len(assets))
	}
	return s
}

func envOr(key, def string) string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv(key)), "/"); v != "" {
		return v
	}
	return def
}

// oneLine 原因单行化（note 是单行标量）。
func oneLine(s string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("\r", " ", "\n", " ").Replace(s)), " ")
}

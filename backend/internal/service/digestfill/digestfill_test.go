// digestfill_test.go —— 版本摘要回填：一致→verified 证据齐、校验不符/台账不符/下载失败/无此版/
// 无官方校验物→保持 pending 且原因写清、dry-run 不改文件、只处理过滤的组件、行级改写不动其余字节。
// 零真实网络：官方源一律 httptest 假服务（回环地址）。
package digestfill

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func sumHex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func makeTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		body := files[n]
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func releaseJSON(tag string, assets ...ghAsset) string {
	b, _ := json.Marshal(ghReleaseInfo{TagName: tag, Assets: assets})
	return string(b)
}

// fakeUpstream 假官方源：/api/... 为 GitHub API，/web/... 为 release 下载，/dl/... 为官方门户。
type fakeUpstream struct {
	mu       sync.Mutex
	releases map[string]string
	files    map[string][]byte
	status   map[string]int
	hits     []string
}

func (f *fakeUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits = append(f.hits, r.URL.Path)
	code, forced := f.status[r.URL.Path]
	rel, isRel := f.releases[r.URL.Path]
	body, isFile := f.files[r.URL.Path]
	f.mu.Unlock()
	switch {
	case forced:
		w.WriteHeader(code)
	case isRel:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(rel))
	case isFile:
		_, _ = w.Write(body)
	default:
		http.NotFound(w, r)
	}
}

// setRelease / setFile / setStatus 加锁写入（与处理协程的读取建立 happens-before，-race 下不误报）。
func (f *fakeUpstream) setRelease(p, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.releases[p] = body
}

func (f *fakeUpstream) setFile(p string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[p] = body
}

func (f *fakeUpstream) setStatus(p string, code int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.status[p] = code
}

func (f *fakeUpstream) hitPaths() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.hits...)
}

const amAsset = "alertmanager-0.34.0.linux-amd64.tar.gz"

const (
	amAPIPath     = "/api/repos/prometheus/alertmanager/releases/tags/v0.34.0"
	amAssetPath   = "/web/prometheus/alertmanager/releases/download/v0.34.0/" + amAsset
	amSumsPath    = "/web/prometheus/alertmanager/releases/download/v0.34.0/sha256sums.txt"
	verifiedNote  = "已验行（夹具）：不得被改动"
	pendingNoteAM = "official GitHub release tag observed 2026-11-17; artifact sha256 not verified"
)

// ledgerTpl 台账夹具：%s=alertmanager v0.34.0 的 image_digest 值，%t=其 digest_pending。
const ledgerTpl = `# version-locks.yaml 测试夹具：头注与其余条目须原样保留
# 第二行头注
locks:
  - key: alertmanager
    versions:
      - version: v0.34.1
        image_digest: 154890307c382a186d4ddf9354cfa0cab08771f818aac1e647d0cf277ecef854
        digest_pending: false
        verify_status: verified
        note: ` + verifiedNote + `
      - version: v0.34.0
        image_digest: %s
        digest_pending: %t
        verify_status: pending_verify
        note: ` + pendingNoteAM + `
  - key: snmp-exporter
    versions:
      - version: v0.30.1
        image_digest: ""
        digest_pending: true
        verify_status: pending_verify
        note: 待回填（夹具）
`

type fixture struct {
	srv       *httptest.Server
	up        *fakeUpstream
	ledger    string
	amInner   []byte
	amArchive []byte
}

func newFixture(t *testing.T, ledger string) *fixture {
	t.Helper()
	up := &fakeUpstream{releases: map[string]string{}, files: map[string][]byte{}, status: map[string]int{}}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	p := filepath.Join(t.TempDir(), "version-locks.yaml")
	if err := os.WriteFile(p, []byte(ledger), 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fixture{srv: srv, up: up, ledger: p}
	f.amInner = []byte("alertmanager-binary-v0.34.0")
	f.amArchive = makeTarGz(t, map[string][]byte{
		"alertmanager-0.34.0.linux-amd64/alertmanager": f.amInner,
		"alertmanager-0.34.0.linux-amd64/amtool":       []byte("amtool-binary"),
		"alertmanager-0.34.0.linux-amd64/LICENSE":      []byte("license"),
	})
	up.setRelease(amAPIPath, releaseJSON("v0.34.0", ghAsset{Name: amAsset}, ghAsset{Name: "sha256sums.txt"},
		ghAsset{Name: "alertmanager-0.34.0.darwin-amd64.tar.gz"}))
	up.setFile(amAssetPath, f.amArchive)
	up.setFile(amSumsPath, []byte(strings.Repeat("0", 64)+"  alertmanager-0.34.0.darwin-amd64.tar.gz\n"+
		sumHex(f.amArchive)+"  "+amAsset+"\n"))
	return f
}

var fixedNow = time.Date(2026, 11, 25, 2, 0, 0, 0, time.UTC)

func (f *fixture) verifier(t *testing.T) *Verifier {
	t.Helper()
	v, err := NewVerifier(Config{
		APIBase:       f.srv.URL + "/api",
		WebBase:       f.srv.URL + "/web",
		ExternalBases: map[string]string{BaseGrafanaDL: f.srv.URL + "/dl", BaseInfluxDL: f.srv.URL + "/dl"},
		Client:        f.srv.Client(),
		TempDir:       t.TempDir(),
		Now:           func() time.Time { return fixedNow },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = v.Close() })
	return v
}

func readLedger(t *testing.T, p string) (*Ledger, []byte) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lg, err := ParseLedger(b)
	if err != nil {
		t.Fatalf("回读台账解析失败: %v", err)
	}
	return lg, b
}

func findEntry(t *testing.T, lg *Ledger, comp, ver string) *LedgerEntry {
	t.Helper()
	for _, e := range lg.Entries {
		if e.Component == comp && e.Version == ver {
			return e
		}
	}
	t.Fatalf("台账无 %s %s", comp, ver)
	return nil
}

// changedLineNumbers 两版文本逐行比对（行数须相同），返回改动行号（0 起）。
func changedLineNumbers(t *testing.T, a, b []byte) []int {
	t.Helper()
	la, lb := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	if len(la) != len(lb) {
		t.Fatalf("行数变化 %d → %d（不许整表重排）", len(la), len(lb))
	}
	var out []int
	for i := range la {
		if la[i] != lb[i] {
			out = append(out, i)
		}
	}
	return out
}

func pendingLedger() string { return fmt.Sprintf(ledgerTpl, `""`, true) }

// TestMatchFlipsVerifiedWithEvidence 三对证据一致 → 翻 verified、回填包内二进制 sha256、note 证据齐，
// 只改该条四行，头注/已验行/其他组件逐字节不动。
func TestMatchFlipsVerifiedWithEvidence(t *testing.T) {
	f := newFixture(t, pendingLedger())
	_, before := readLedger(t, f.ledger)
	rep, err := Run(Options{LedgerPath: f.ledger, Components: []string{"alertmanager"}}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Summary.Candidates != 1 || rep.Summary.Verified != 1 || rep.Summary.SkippedVerified != 1 || !rep.Written {
		t.Fatalf("汇总应为候选 1、翻 verified 1、跳过已验 1、已写回: %+v written=%v", rep.Summary, rep.Written)
	}
	lg, after := readLedger(t, f.ledger)
	e := findEntry(t, lg, "alertmanager", "v0.34.0")
	inner := sumHex(f.amInner)
	if e.VerifyStatus != "verified" || e.DigestPending || e.ImageDigest != inner {
		t.Fatalf("应翻 verified 且回填包内二进制 sha256: %+v", e)
	}
	for _, want := range []string{pendingNoteAM, "[digestfill 2026-11-25T02:00:00Z]", "tag=v0.34.0",
		"prometheus/alertmanager", "资产=" + amAsset, "checksums_file:sha256sums.txt", sumHex(f.amArchive),
		"alertmanager-0.34.0.linux-amd64/alertmanager", inner, "回填 image_digest", "校验时间 2026-11-25T02:00:00Z"} {
		if !strings.Contains(e.Note, want) {
			t.Fatalf("note 缺证据 %q: %s", want, e.Note)
		}
	}
	ev := rep.Entries[0].Evidence
	if ev == nil || ev.Tag != "v0.34.0" || ev.Asset != amAsset || ev.OfficialSHA256 != sumHex(f.amArchive) ||
		ev.AssetSHA256 != sumHex(f.amArchive) || ev.InnerSHA256 != inner || ev.Layer != "inner" || ev.CheckedAt == "" {
		t.Fatalf("报告证据不齐: %+v", ev)
	}
	if got := changedLineNumbers(t, before, after); len(got) != 4 {
		t.Fatalf("应只改该条 4 行（image_digest/digest_pending/verify_status/note），实改 %v", got)
	}
	if v := findEntry(t, lg, "alertmanager", "v0.34.1"); v.Note != verifiedNote || v.VerifyStatus != "verified" {
		t.Fatalf("已验行不得被改动: %+v", v)
	}
	if !strings.HasPrefix(string(after), "# version-locks.yaml 测试夹具：头注与其余条目须原样保留\n# 第二行头注\n") {
		t.Fatalf("头注须原样保留")
	}
}

// TestLedgerDigestMatchFlipsVerified 台账已有 digest（digest_pending=false）且与官方实算一致 → verified，digest 不变。
func TestLedgerDigestMatchFlipsVerified(t *testing.T) {
	inner := sumHex([]byte("alertmanager-binary-v0.34.0"))
	f := newFixture(t, fmt.Sprintf(ledgerTpl, inner, false))
	rep, err := Run(Options{LedgerPath: f.ledger, Components: []string{"alertmanager"}}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	lg, _ := readLedger(t, f.ledger)
	e := findEntry(t, lg, "alertmanager", "v0.34.0")
	if rep.Summary.Verified != 1 || e.VerifyStatus != "verified" || e.ImageDigest != inner || e.DigestPending {
		t.Fatalf("台账值与官方实算一致应翻 verified: %+v %+v", rep.Summary, e)
	}
	if !strings.Contains(e.Note, "与台账 image_digest 逐位一致") {
		t.Fatalf("note 应注明与台账逐位一致: %s", e.Note)
	}
}

// TestMismatchKeepsPending 各类不一致 → 保持原验态（pending_verify / digest_pending 不动），note 与报告写清原因。
func TestMismatchKeepsPending(t *testing.T) {
	archiveDigest := func(f *fixture) string { return sumHex(f.amArchive) }
	cases := []struct {
		name          string
		ledgerDigest  func(f *fixture) string // nil=空（digest_pending=true）
		mutate        func(f *fixture)
		wantReason    []string
		wantDigestPnd bool
	}{
		{
			name: "官方 checksums 与下载实算不符",
			mutate: func(f *fixture) {
				f.up.setFile(amSumsPath, []byte(strings.Repeat("a", 64)+"  "+amAsset+"\n"))
			},
			wantReason:    []string{"校验不符", strings.Repeat("a", 64)},
			wantDigestPnd: true,
		},
		{
			name:          "台账 digest 与官方实算不符",
			ledgerDigest:  func(*fixture) string { return strings.Repeat("b", 64) },
			wantReason:    []string{"台账 image_digest", strings.Repeat("b", 64), "不符"},
			wantDigestPnd: false,
		},
		{
			name:          "台账 digest 为资产包层（口径异构）",
			ledgerDigest:  archiveDigest,
			wantReason:    []string{"口径异构"},
			wantDigestPnd: false,
		},
		{
			name:          "制品下载失败",
			mutate:        func(f *fixture) { f.up.setStatus(amAssetPath, http.StatusInternalServerError) },
			wantReason:    []string{"制品下载失败", "HTTP 500"},
			wantDigestPnd: true,
		},
		{
			name:          "官方校验物下载失败",
			mutate:        func(f *fixture) { f.up.setStatus(amSumsPath, http.StatusBadGateway) },
			wantReason:    []string{"官方校验物 sha256sums.txt 下载失败"},
			wantDigestPnd: true,
		},
		{
			name:          "官方 API 不可达",
			mutate:        func(f *fixture) { f.up.setStatus(amAPIPath, http.StatusBadGateway) },
			wantReason:    []string{"官方源不可达"},
			wantDigestPnd: true,
		},
		{
			name: "release 无匹配资产",
			mutate: func(f *fixture) {
				f.up.setRelease(amAPIPath, releaseJSON("v0.34.0", ghAsset{Name: "sha256sums.txt"}))
			},
			wantReason:    []string{"资产缺失"},
			wantDigestPnd: true,
		},
		{
			name: "checksums 无该资产条目",
			mutate: func(f *fixture) {
				f.up.setFile(amSumsPath, []byte(strings.Repeat("0", 64)+"  other.tar.gz\n"))
			},
			wantReason:    []string{"官方未发布该资产校验物"},
			wantDigestPnd: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ledger := pendingLedger()
			var f *fixture
			if tc.ledgerDigest != nil {
				// 先建夹具取制品哈希，再按需要的台账值重写台账文件。
				f = newFixture(t, pendingLedger())
				ledger = fmt.Sprintf(ledgerTpl, tc.ledgerDigest(f), false)
				if err := os.WriteFile(f.ledger, []byte(ledger), 0o644); err != nil {
					t.Fatal(err)
				}
			} else {
				f = newFixture(t, ledger)
			}
			if tc.mutate != nil {
				tc.mutate(f)
			}
			_, before := readLedger(t, f.ledger)
			beforeEntry := findEntry(t, mustParse(t, before), "alertmanager", "v0.34.0")
			rep, err := Run(Options{LedgerPath: f.ledger, Components: []string{"alertmanager"}}, f.verifier(t))
			if err != nil {
				t.Fatalf("Run: %v", err)
			}
			if rep.Summary.Pending != 1 || rep.Summary.Verified != 0 || len(rep.Entries) != 1 {
				t.Fatalf("应保持 pending: %+v", rep.Summary)
			}
			er := rep.Entries[0]
			if er.Outcome != OutcomePending {
				t.Fatalf("outcome=%s", er.Outcome)
			}
			for _, w := range tc.wantReason {
				if !strings.Contains(er.Reason, w) {
					t.Fatalf("报告原因缺 %q: %s", w, er.Reason)
				}
			}
			lg, after := readLedger(t, f.ledger)
			e := findEntry(t, lg, "alertmanager", "v0.34.0")
			if e.VerifyStatus != "pending_verify" || e.DigestPending != tc.wantDigestPnd || e.ImageDigest != beforeEntry.ImageDigest {
				t.Fatalf("验态/digest 不得改动: before=%+v after=%+v", beforeEntry, e)
			}
			if !strings.Contains(e.Note, pendingNoteAM) || !strings.Contains(e.Note, "未验过、保持原验态") || !strings.Contains(e.Note, er.Reason) {
				t.Fatalf("note 应保留原文并追加原因: %s", e.Note)
			}
			if got := changedLineNumbers(t, before, after); len(got) != 1 {
				t.Fatalf("保持 pending 只许改 note 1 行，实改 %v", got)
			}
		})
	}
}

func mustParse(t *testing.T, b []byte) *Ledger {
	t.Helper()
	lg, err := ParseLedger(b)
	if err != nil {
		t.Fatal(err)
	}
	return lg
}

// TestTagMissingKeepsPending 官方无此 tag（双探均 404）→ 保持 pending，原因「上游无此版」。
func TestTagMissingKeepsPending(t *testing.T) {
	f := newFixture(t, pendingLedger())
	rep, err := Run(Options{LedgerPath: f.ledger, Components: []string{"snmp-exporter"}}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if rep.Summary.Pending != 1 || !strings.Contains(rep.Entries[0].Reason, "上游无此版") {
		t.Fatalf("应保持 pending 且原因=上游无此版: %+v %+v", rep.Summary, rep.Entries)
	}
	lg, _ := readLedger(t, f.ledger)
	e := findEntry(t, lg, "snmp-exporter", "v0.30.1")
	if e.VerifyStatus != "pending_verify" || !e.DigestPending || e.ImageDigest != "" || !strings.Contains(e.Note, "上游无此版") {
		t.Fatalf("snmp-exporter 条目应保持 pending 并记原因: %+v", e)
	}
}

// TestDryRunDoesNotModifyFile dry-run 照常核验出报告（含将翻 verified 的结论），文件逐字节不变。
func TestDryRunDoesNotModifyFile(t *testing.T) {
	f := newFixture(t, pendingLedger())
	_, before := readLedger(t, f.ledger)
	rep, err := Run(Options{LedgerPath: f.ledger, DryRun: true}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	_, after := readLedger(t, f.ledger)
	if !bytes.Equal(before, after) {
		t.Fatalf("dry-run 不得改台账文件")
	}
	if rep.Written || !rep.DryRun {
		t.Fatalf("dry-run 报告 written 应为 false: %+v", rep)
	}
	if rep.Summary.Verified != 1 || rep.Summary.Pending != 1 {
		t.Fatalf("dry-run 应照常给结论（alertmanager 将 verified、snmp-exporter 保持 pending）: %+v", rep.Summary)
	}
	for _, e := range rep.Entries {
		if e.Component == "alertmanager" && (e.After.VerifyStatus != "verified" || e.After.ImageDigest != sumHex(f.amInner)) {
			t.Fatalf("dry-run 报告应给出将写入的值: %+v", e)
		}
	}
	if _, err := os.Stat(f.ledger + ".digestfill.tmp"); !os.IsNotExist(err) {
		t.Fatalf("dry-run 不得留下临时文件")
	}
}

// TestComponentFilterOnlyTouchesSelected 只处理 --component 指定的组件：其余组件零请求、零改动、不进报告。
func TestComponentFilterOnlyTouchesSelected(t *testing.T) {
	f := newFixture(t, pendingLedger())
	lgBefore, _ := readLedger(t, f.ledger)
	amBefore := *findEntry(t, lgBefore, "alertmanager", "v0.34.0")
	rep, err := Run(Options{LedgerPath: f.ledger, Components: []string{"snmp-exporter"}}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, e := range rep.Entries {
		if e.Component != "snmp-exporter" {
			t.Fatalf("报告不得含未筛选组件: %+v", e)
		}
	}
	for _, p := range f.up.hitPaths() {
		if strings.Contains(p, "alertmanager") {
			t.Fatalf("未筛选组件不得发起任何请求: %s", p)
		}
	}
	lg, _ := readLedger(t, f.ledger)
	am := findEntry(t, lg, "alertmanager", "v0.34.0")
	if am.Note != amBefore.Note || am.VerifyStatus != amBefore.VerifyStatus || am.ImageDigest != amBefore.ImageDigest {
		t.Fatalf("未筛选组件条目不得改动: %+v", am)
	}
	if _, err := Run(Options{LedgerPath: f.ledger, Components: []string{"no-such"}}, f.verifier(t)); err == nil ||
		!strings.Contains(err.Error(), "台账无组件") {
		t.Fatalf("未知组件应报错，实得 %v", err)
	}
}

// TestVersionFilter --version 过滤（v 前缀可有可无）。
func TestVersionFilter(t *testing.T) {
	f := newFixture(t, pendingLedger())
	rep, err := Run(Options{LedgerPath: f.ledger, Versions: []string{"0.34.0"}, DryRun: true}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(rep.Entries) != 1 || rep.Entries[0].Version != "v0.34.0" {
		t.Fatalf("只应处理 v0.34.0: %+v", rep.Entries)
	}
}

// TestRerunReplacesPreviousSegment 重跑替换上一次 digestfill 段落，不无限追加。
func TestRerunReplacesPreviousSegment(t *testing.T) {
	f := newFixture(t, pendingLedger())
	for i := 0; i < 2; i++ {
		if _, err := Run(Options{LedgerPath: f.ledger, Components: []string{"snmp-exporter"}}, f.verifier(t)); err != nil {
			t.Fatalf("Run#%d: %v", i, err)
		}
	}
	lg, _ := readLedger(t, f.ledger)
	e := findEntry(t, lg, "snmp-exporter", "v0.30.1")
	if strings.Count(e.Note, noteMarker) != 1 || !strings.HasPrefix(e.Note, "待回填（夹具）") {
		t.Fatalf("重跑应只保留一段 digestfill 记录: %s", e.Note)
	}
}

const redfishLedger = `locks:
  - key: redfish-exporter
    versions:
      - version: 0.10.1
        image_digest: ""
        digest_pending: true
        verify_status: pending_verify
        note: 夹具
`

// TestRawAssetDigest 资产即二进制（redfish_exporter）：无 GitHub 资产 digest → 无官方校验物保持 pending；
// 有 digest 且与下载实算一致 → verified（layer=asset）。
func TestRawAssetDigest(t *testing.T) {
	bin := []byte("redfish-exporter-elf")
	const apiPath = "/api/repos/jenningsloy318/redfish_exporter/releases/tags/0.10.1"
	const dlPath = "/web/jenningsloy318/redfish_exporter/releases/download/0.10.1/redfish_exporter"

	t.Run("无官方校验物", func(t *testing.T) {
		f := newFixture(t, redfishLedger)
		f.up.setRelease(apiPath, releaseJSON("0.10.1", ghAsset{Name: "redfish_exporter"}))
		f.up.setFile(dlPath, bin)
		rep, err := Run(Options{LedgerPath: f.ledger}, f.verifier(t))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if rep.Summary.Pending != 1 || !strings.Contains(rep.Entries[0].Reason, "官方未发布该资产校验物") {
			t.Fatalf("无官方校验物应保持 pending: %+v", rep.Entries)
		}
		for _, p := range f.up.hitPaths() {
			if p == dlPath {
				t.Fatalf("无官方校验物时不应再下载制品（单方实算不构成证据）")
			}
		}
	})
	t.Run("GitHub 资产 digest 一致", func(t *testing.T) {
		f := newFixture(t, redfishLedger)
		f.up.setRelease(apiPath, releaseJSON("0.10.1", ghAsset{Name: "redfish_exporter", Digest: "sha256:" + sumHex(bin)}))
		f.up.setFile(dlPath, bin)
		rep, err := Run(Options{LedgerPath: f.ledger}, f.verifier(t))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		lg, _ := readLedger(t, f.ledger)
		e := findEntry(t, lg, "redfish-exporter", "0.10.1")
		if rep.Summary.Verified != 1 || e.VerifyStatus != "verified" || e.ImageDigest != sumHex(bin) || e.DigestPending {
			t.Fatalf("应翻 verified（layer=asset）: %+v %+v", rep.Entries, e)
		}
		if !strings.Contains(e.Note, "github_asset_digest") || !strings.Contains(e.Note, "制品即资产本身") {
			t.Fatalf("note 证据不齐: %s", e.Note)
		}
	})
}

// TestExternalPortalSidecar 官方门户资产（telegraf 口径）：tag 在 GitHub 核、制品与旁挂 .sha256 取自门户；
// 旁挂缺失（404）→ 保持 pending。
func TestExternalPortalSidecar(t *testing.T) {
	const ledger = `locks:
  - key: telegraf
    versions:
      - version: v1.39.2
        image_digest: ""
        digest_pending: true
        verify_status: pending_verify
        note: 夹具
`
	inner := []byte("telegraf-elf")
	archive := makeTarGz(t, map[string][]byte{"./telegraf-1.39.2/usr/bin/telegraf": inner, "./telegraf-1.39.2/etc/telegraf/telegraf.conf": []byte("x")})
	const asset = "telegraf-1.39.2_linux_amd64.tar.gz"
	setup := func(t *testing.T, withSidecar bool) *fixture {
		f := newFixture(t, ledger)
		f.up.setRelease("/api/repos/influxdata/telegraf/releases/tags/v1.39.2", releaseJSON("v1.39.2"))
		f.up.setFile("/dl/telegraf/releases/"+asset, archive)
		if withSidecar {
			f.up.setFile("/dl/telegraf/releases/"+asset+".sha256", []byte(sumHex(archive)+"  "+asset+"\n"))
		}
		return f
	}
	t.Run("旁挂一致", func(t *testing.T) {
		f := setup(t, true)
		rep, err := Run(Options{LedgerPath: f.ledger}, f.verifier(t))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		lg, _ := readLedger(t, f.ledger)
		e := findEntry(t, lg, "telegraf", "v1.39.2")
		if rep.Summary.Verified != 1 || e.ImageDigest != sumHex(inner) || !strings.Contains(e.Note, "官方门户") {
			t.Fatalf("门户旁挂一致应 verified 并回填 usr/bin/telegraf: %+v %+v", rep.Entries, e)
		}
	})
	t.Run("旁挂缺失", func(t *testing.T) {
		f := setup(t, false)
		rep, err := Run(Options{LedgerPath: f.ledger}, f.verifier(t))
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
		if rep.Summary.Pending != 1 || !strings.Contains(rep.Entries[0].Reason, "官方未发布该资产校验物") {
			t.Fatalf("旁挂缺失应保持 pending: %+v", rep.Entries)
		}
	})
}

// TestZipAssetRepoOverride zip 资产 + 仓库覆盖（promtail 随 grafana/loki release 发布，SHA256SUMS 校验）。
func TestZipAssetRepoOverride(t *testing.T) {
	const ledger = `locks:
  - key: promtail
    versions:
      - version: v3.6.8
        image_digest: ""
        digest_pending: true
        verify_status: pending_verify
        note: 夹具
`
	inner := []byte("promtail-elf")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("promtail-linux-amd64")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(inner); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	archive := buf.Bytes()
	const base = "/web/grafana/loki/releases/download/v3.6.8/"
	f := newFixture(t, ledger)
	f.up.setRelease("/api/repos/grafana/loki/releases/tags/v3.6.8", releaseJSON("v3.6.8",
		ghAsset{Name: "promtail-linux-amd64.zip"}, ghAsset{Name: "loki-linux-amd64.zip"}, ghAsset{Name: "SHA256SUMS"}))
	f.up.setFile(base+"promtail-linux-amd64.zip", archive)
	f.up.setFile(base+"SHA256SUMS", []byte(sumHex(archive)+"  promtail-linux-amd64.zip\n"+strings.Repeat("e", 64)+"  loki-linux-amd64.zip\n"))
	rep, err := Run(Options{LedgerPath: f.ledger}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	lg, _ := readLedger(t, f.ledger)
	e := findEntry(t, lg, "promtail", "v3.6.8")
	if rep.Summary.Verified != 1 || e.VerifyStatus != "verified" || e.ImageDigest != sumHex(inner) {
		t.Fatalf("zip 包内 promtail-linux-amd64 应回填并 verified: %+v %+v", rep.Entries, e)
	}
	if !strings.Contains(e.Note, "grafana/loki") || !strings.Contains(e.Note, "checksums_file:SHA256SUMS") {
		t.Fatalf("note 应记官方仓库 grafana/loki 与 SHA256SUMS: %s", e.Note)
	}
}

// TestUnsupportedLeavesLedgerUntouched 不支持口径（syslog-ng RPM）：报告如实列出，台账零改动、零请求。
func TestUnsupportedLeavesLedgerUntouched(t *testing.T) {
	const ledger = `locks:
  - key: syslog-ng
    versions:
      - version: 4.8.1
        image_digest: ""
        digest_pending: true
        verify_status: pending_verify
        note: 夹具
`
	f := newFixture(t, ledger)
	_, before := readLedger(t, f.ledger)
	rep, err := Run(Options{LedgerPath: f.ledger}, f.verifier(t))
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	_, after := readLedger(t, f.ledger)
	if rep.Summary.Unsupported != 1 || rep.Written || !bytes.Equal(before, after) || len(f.up.hitPaths()) != 0 {
		t.Fatalf("不支持口径应只入报告: %+v written=%v hits=%v", rep.Summary, rep.Written, f.up.hitPaths())
	}
}

// TestLedgerRoundTrip 行级解析/序列化逐字节同原文（LF 与 CRLF）；含「: 」「 #」的 note 自动加引号且回读一致。
func TestLedgerRoundTrip(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		src := strings.ReplaceAll(pendingLedger(), "\n", eol)
		lg, err := ParseLedger([]byte(src))
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		if string(lg.Bytes()) != src {
			t.Fatalf("未改动时序列化须逐字节同原文（eol=%q）", eol)
		}
		e := findEntry(t, lg, "snmp-exporter", "v0.30.1")
		tricky := `原因: Get "http://x": dial tcp # 端口 \ 反斜杠`
		lg.Set(e, "pending_verify", true, "", tricky)
		lg2, err := ParseLedger(lg.Bytes())
		if err != nil {
			t.Fatalf("改写后解析失败: %v", err)
		}
		if got := findEntry(t, lg2, "snmp-exporter", "v0.30.1").Note; got != tricky {
			t.Fatalf("note 回读不一致: %q", got)
		}
		if eol == "\r\n" && !strings.Contains(string(lg.Bytes()), "        digest_pending: true\r\n") {
			t.Fatalf("CRLF 行尾须保留")
		}
	}
}

// TestRealLedgerRoundTrip 真实台账（seed/version-locks.yaml）行级解析与 YAML 解析逐条一致、序列化逐字节同原文。
func TestRealLedgerRoundTrip(t *testing.T) {
	p := filepath.Join("..", "..", "..", "seed", "version-locks.yaml")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Skipf("真实台账不可读（%v）", err)
	}
	lg, err := ParseLedger(b)
	if err != nil {
		t.Fatalf("真实台账行级解析失败: %v", err)
	}
	if len(lg.Entries) == 0 || !bytes.Equal(lg.Bytes(), b) {
		t.Fatalf("真实台账序列化须逐字节同原文（条目 %d）", len(lg.Entries))
	}
}

// TestParseChecksums GNU / 二进制模式 / BSD / 带路径前缀 四种官方 checksums 行形。
func TestParseChecksums(t *testing.T) {
	a, b, c, d := strings.Repeat("a", 64), strings.Repeat("B", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	m := parseChecksums(a + "  x.tar.gz\n" + b + " *y.zip\r\nSHA256 (z.tar.gz) = " + c + "\n" + d + "  ./dist/w.tar.gz\n# 注释\nbad line\n")
	want := map[string]string{"x.tar.gz": a, "y.zip": strings.ToLower(b), "z.tar.gz": c, "w.tar.gz": d}
	for k, v := range want {
		if m[k] != v {
			t.Fatalf("%s: got %q want %q（全量 %v）", k, m[k], v, m)
		}
	}
	if len(m) != len(want) {
		t.Fatalf("多解析了条目: %v", m)
	}
	if parseSidecar(a+"  other.tar.gz", "x.tar.gz") != "" || parseSidecar(a, "x.tar.gz") != a {
		t.Fatalf("旁挂解析：文件名不符须拒、纯哈希须收")
	}
}

// TestBuiltinSpecsCompile 内置口径表全部正则可编译；不支持口径不登记下载模板。
func TestBuiltinSpecsCompile(t *testing.T) {
	for key, s := range BuiltinSpecs() {
		pats := append([]string{}, s.AssetPatterns...)
		if s.InnerPattern != "" {
			pats = append(pats, s.InnerPattern)
		}
		for _, p := range pats {
			if _, err := regexp.Compile(expandRegex(p, "1.2.3", "v1.2.3")); err != nil {
				t.Fatalf("%s 正则 %q 无效: %v", key, p, err)
			}
		}
		if s.Unsupported == "" && len(s.AssetPatterns) == 0 && s.ExternalURL == "" {
			t.Fatalf("%s 既无资产模板也无门户模板", key)
		}
	}
}

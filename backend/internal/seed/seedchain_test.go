// seedchain_test.go —— 种子→真库→HTTP 整链联测（task-fix-seedchain 防复发门）。
// 背景：交付运行库曾停在旧种子（旧 sha 5c5ccc8d…、16 组件、component_versions=0），
// 全仓此前无一条测试覆盖「种子加载→临时库→HTTP 选择器」整链。本文件把硬指标钉死：
// components 与 components.yaml 逐条一致、component_versions 与种子锁版一致、有锁版组件
// 恰 1 默认版、校验和落位 + 守卫拒绝语义 + 幂等重播 + 启动后 HTTP 实测
// （GET /api/components/:key/versions 非空且恰 1 默认版；回滚端点 501 红线不动）；
// 隔离库逐行一致门（专家复审 2026-11-04 §6 缺口 25）：空库冷启→全量迁移→种子加载后，
// 库行与种子逐行一致（行数+行序+关键字段，不只总数——此前仅证据层手工对账无自动化）。
// 期望值从种子文件本身推导（不写死数字）——种子再生成时本门自动跟随，不许自己腐化。
package seed_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/api"
	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/seed"
)

const (
	seedYAMLPath     = "../../seed/components.yaml"
	migrationsDir    = "../../migrations"
	chainTestAdminPW = "seedchain-pass-01"
)

// seedDocYAML 测试侧解析 components.yaml 的最小结构。
type seedDocVersion struct {
	Version      string `yaml:"version"`
	VerifyStatus string `yaml:"verify_status"`
}

type seedDocComponent struct {
	Key      string           `yaml:"key"`
	Versions []seedDocVersion `yaml:"versions"`
}

type seedDocYAML struct {
	Components []seedDocComponent `yaml:"components"`
}

// pickSeedDefault mirrors seed.Load default selection: highest verified + digest-locked
// version first; if none is verified, highest version overall. Canonical form is returned.
func pickSeedDefault(versions []seedDocVersion) string {
	best := ""
	for _, v := range versions {
		if v.VerifyStatus != "verified" {
			continue
		}
		cv := repo.CanonicalVersion(v.Version)
		if best == "" || repo.CompareVersions(cv, best) > 0 {
			best = cv
		}
	}
	if best != "" {
		return best
	}
	for _, v := range versions {
		cv := repo.CanonicalVersion(v.Version)
		if best == "" || repo.CompareVersions(cv, best) > 0 {
			best = cv
		}
	}
	return best
}

func pickLineDefault(versions []lineVersion) string {
	best := ""
	for _, v := range versions {
		if v.VerifyStatus != "verified" || v.DigestPend {
			continue
		}
		cv := repo.CanonicalVersion(v.Version)
		if best == "" || repo.CompareVersions(cv, best) > 0 {
			best = cv
		}
	}
	if best != "" {
		return best
	}
	for _, v := range versions {
		cv := repo.CanonicalVersion(v.Version)
		if best == "" || repo.CompareVersions(cv, best) > 0 {
			best = cv
		}
	}
	return best
}

func readSeedDoc(t *testing.T) seedDocYAML {
	t.Helper()
	var doc seedDocYAML
	b, err := os.ReadFile(seedYAMLPath)
	if err != nil {
		t.Fatalf("读种子文件: %v", err)
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatalf("解析 components.yaml: %v", err)
	}
	if len(doc.Components) == 0 {
		t.Fatalf("种子文件无组件条目（路径错或文件被清空）")
	}
	return doc
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// openSeededTempDB 临时库→迁移→现行种子加载（整链联测的公共前半段）。
func openSeededTempDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "seedchain.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, migrationsDir); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	if _, _, err := seed.Load(db, seedYAMLPath); err != nil {
		t.Fatalf("种子加载: %v", err)
	}
	return db
}

func countRows(t *testing.T, db *repo.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("计数 %s: %v", query, err)
	}
	return n
}

// TestSeedLoadHardMetrics 硬指标：components 与种子一致（含 pyroscope）、component_versions
// 与种子锁版一致、有锁版组件恰 1 默认版且版本号与种子数值段序最大者一致、无锁版组件空集如实、
// 校验和落位；幂等重播不增行；校验和守卫对不一致库存拒绝（根因语义钉死）。
// 多版本口径（U241 修复三）：每组件可有多条锁版，默认版=CompareVersions 数值段序最大者
// （与 seed.Load 对账口径同源），期望值仍从种子推导、不写死。
func TestSeedLoadHardMetrics(t *testing.T) {
	doc := readSeedDoc(t)
	wantComponents := len(doc.Components)
	wantVersionRows := 0
	versionsByKey := map[string]string{} // key → 期望默认版（CompareVersions 数值段序最大）
	versionsCount := map[string]int{}    // key → 期望锁版行数
	lockedKeys := 0                      // 有锁版组件数（每组件恰 1 默认）
	for _, c := range doc.Components {
		if len(c.Versions) > 0 {
			lockedKeys++
			wantVersionRows += len(c.Versions)
			versionsByKey[c.Key] = pickSeedDefault(c.Versions)
			versionsCount[c.Key] = len(c.Versions)
		}
	}

	db, err := repo.Open(filepath.Join(t.TempDir(), "hardmetrics.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, migrationsDir); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	seeded, checksum, err := seed.Load(db, seedYAMLPath)
	if err != nil {
		t.Fatalf("种子加载: %v", err)
	}
	if seeded != wantComponents {
		t.Fatalf("种子入库 %d 条，种子文件 %d 条", seeded, wantComponents)
	}
	raw, _ := os.ReadFile(seedYAMLPath)
	if checksum != sha256Hex(raw) {
		t.Fatalf("返回校验和与文件 sha256 不符: %s", checksum)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM components`); n != wantComponents {
		t.Fatalf("components=%d，种子=%d", n, wantComponents)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM components WHERE key='pyroscope'`); n != 1 {
		t.Fatalf("pyroscope 在库 %d 条（缺组件=旧种子残留特征）", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != wantVersionRows {
		t.Fatalf("component_versions=%d，种子锁版=%d", n, wantVersionRows)
	}
	// 每组件恰 1 主行 + vmagent 旗标附加行 1 条（2026-12-04：remote-write.flags
	// 「各自配置」restart 行，见 seed.go 附加矩阵行注记）。
	if n := countRows(t, db, `SELECT COUNT(*) FROM effect_matrix`); n != wantComponents+1 {
		t.Fatalf("effect_matrix=%d，应随组件恰 %d 条", n, wantComponents+1)
	}

	// 每有锁版组件恰 1 默认版且版本号与种子逐位一致；无锁版组件空集如实（0 行 0 默认）。
	for _, c := range doc.Components {
		var nVersions, nDefaults int
		if err := db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(is_default),0) FROM component_versions cv
		    JOIN components co ON co.id=cv.component_id WHERE co.key=?`, c.Key).Scan(&nVersions, &nDefaults); err != nil {
			t.Fatalf("查组件 %s: %v", c.Key, err)
		}
		if v, locked := versionsByKey[c.Key]; locked {
			if nVersions != versionsCount[c.Key] || nDefaults != 1 {
				t.Fatalf("组件 %s：锁版 %d 行（期望 %d）/默认 %d 个，应恰 %d 行 1 默认", c.Key, nVersions, versionsCount[c.Key], nDefaults, versionsCount[c.Key])
			}
			var got string
			if err := db.QueryRow(`SELECT cv.version FROM component_versions cv
			    JOIN components co ON co.id=cv.component_id WHERE co.key=? AND cv.is_default=1`, c.Key).Scan(&got); err != nil {
				t.Fatalf("查默认版 %s: %v", c.Key, err)
			}
			if got != v {
				t.Fatalf("组件 %s 默认版 %q ≠ 种子锁版 %q", c.Key, got, v)
			}
		} else if nVersions != 0 || nDefaults != 0 {
			t.Fatalf("无锁版组件 %s 应空集，实得 %d 行/%d 默认", c.Key, nVersions, nDefaults)
		}
	}

	// 校验和如实落位（seed_meta=文件 sha256）。
	stored, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil || !has || stored != checksum {
		t.Fatalf("seed_meta 校验和落位不符: stored=%s has=%v err=%v", stored, has, err)
	}

	// 幂等重播：再跑一遍计数不变（按 key/component+version upsert，不翻倍）。
	if _, _, err := seed.Load(db, seedYAMLPath); err != nil {
		t.Fatalf("幂等重播: %v", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM components`); n != wantComponents {
		t.Fatalf("重播后 components=%d（应仍 %d）", n, wantComponents)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != wantVersionRows {
		t.Fatalf("重播后 component_versions=%d（应仍 %d）", n, wantVersionRows)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions WHERE is_default=1`); n != lockedKeys {
		t.Fatalf("重播后默认版 %d 个（应仍恰每锁版组件 1 个=%d）", n, lockedKeys)
	}

	// 校验和守卫（SPEC 3.4）：库存校验和 ≠ 文件且已有组件 → 拒绝刷新。这正是旧交付库
	// 无法静默跟进新种子的语义——显形拒绝而非静默混合，本段把该语义钉死防回退。
	if err := tamperChecksum(db); err != nil {
		t.Fatalf("篡改库存校验和: %v", err)
	}
	_, _, err = seed.Load(db, seedYAMLPath)
	if err == nil {
		t.Fatalf("库存校验和被篡改后种子加载应拒绝（SPEC 3.4），实得 nil")
	}
	if !strings.Contains(err.Error(), "种子校验和不一致") {
		t.Fatalf("拒绝报错应含「种子校验和不一致」，实得: %v", err)
	}
}

// tamperChecksum 把库存校验和改成异值（模拟旧种子库存），验证守卫拒绝路径。
func tamperChecksum(db *repo.DB) error {
	return db.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE seed_meta SET value='0000000000000000000000000000000000000000000000000000000000000000'
		    WHERE key='components_yaml_sha256'`)
		return err
	})
}

// TestSeedHTTPChain 启动后 HTTP 实测门：装配真路由（首启闸→认证闸全链），
// setup 两步→登录→GET /api/components/:key/versions 非空且恰 1 默认版
// （重点覆盖全部有锁版组件，pyroscope 在列——旧交付库缺组件事故的直接回归位）；
// 回滚端点 POST /api/deploy-orders/:id/rollback 已随件2 点亮（不再 501）。
func TestSeedHTTPChain(t *testing.T) {
	doc := readSeedDoc(t)
	seedVersions := map[string]string{} // key → 期望默认版
	seedVerify := map[string]string{}   // key → 默认版验态
	for _, c := range doc.Components {
		if len(c.Versions) == 0 {
			continue
		}
		def := pickSeedDefault(c.Versions)
		seedVersions[c.Key] = def
		for _, v := range c.Versions {
			if repo.CanonicalVersion(v.Version) == def {
				seedVerify[c.Key] = v.VerifyStatus
				break
			}
		}
	}

	db := openSeededTempDB(t)
	srv := &api.Server{DB: db, MK: masterkey.New(filepath.Join(t.TempDir(), "master.key"))}
	gin.SetMode(gin.TestMode)
	ts := httptest.NewServer(api.NewRouter(srv))
	defer ts.Close()

	do := func(method, target, token, body string) (int, map[string]any) {
		t.Helper()
		var reqBody io.Reader
		if body != "" {
			reqBody = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, ts.URL+target, reqBody)
		if err != nil {
			t.Fatalf("构造请求: %v", err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, target, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// 首启闸未完成：业务口应 403 setup_required（首启两步强制的链路事实）。
	if code, _ := do("GET", "/api/components/victoria-metrics/versions", "", ""); code != http.StatusForbidden {
		t.Fatalf("setup 未完成应 403，实得 %d", code)
	}

	// setup 两步：设主密钥（平台生成）→ 建管理员 → 登录拿 Bearer。
	if code, _ := do("POST", "/api/setup/master-key", "", `{"mode":"generate"}`); code != http.StatusOK {
		t.Fatalf("setup master-key 应 200，实得 %d", code)
	}
	if code, _ := do("POST", "/api/setup/admin", "", fmt.Sprintf(`{"username":"admin","password":%q}`, chainTestAdminPW)); code != http.StatusCreated {
		t.Fatalf("setup admin 应 201，实得 %d", code)
	}
	code, out := do("POST", "/api/auth/login", "", fmt.Sprintf(`{"username":"admin","password":%q}`, chainTestAdminPW))
	if code != http.StatusOK {
		t.Fatalf("登录应 200，实得 %d", code)
	}
	token, _ := out["token"].(string)
	if token == "" {
		t.Fatalf("登录响应缺 token: %v", out)
	}

	// 主门：有锁版组件逐个 HTTP 实测——versions 非空、恰 1 默认版、版本号与种子逐位一致、
	// 默认版验态与种子逐位一致（verify_status；返工书 12 逐行验态出参）。
	for key, wantVersion := range seedVersions {
		code, out := do("GET", "/api/components/"+key+"/versions", token, "")
		if code != http.StatusOK {
			t.Fatalf("GET versions %s 应 200，实得 %d", key, code)
		}
		data, _ := out["data"].([]any)
		if len(data) == 0 {
			t.Fatalf("GET versions %s 空集（种子→真库→HTTP 链断裂特征）", key)
		}
		defaults := 0
		for _, row := range data {
			m, _ := row.(map[string]any)
			// is_default 出参是 0012 int 列（1/0），JSON 解码后为 float64，非布尔。
			if v, ok := m["is_default"].(float64); ok && v == 1 {
				defaults++
				if m["version"] != wantVersion {
					t.Fatalf("%s 默认版 %v ≠ 种子锁版 %q", key, m["version"], wantVersion)
				}
				if want := seedVerify[key]; want != "" && m["verify_status"] != want {
					t.Fatalf("%s 默认版验态 %v ≠ 种子验态 %q（返工书 12）", key, m["verify_status"], want)
				}
			}
		}
		if defaults != 1 {
			t.Fatalf("%s versions 出参默认版 %d 个（VS-4 应恰 1）", key, defaults)
		}
	}

	// 无锁版组件（空集如实呈现，期望值从种子推导——返工书 12 后 17 件全数锁版，此径为
	// 将来再生成空集组件保留）与不存在组件（404）口径。
	for _, c := range doc.Components {
		if len(c.Versions) > 0 {
			continue
		}
		code, out := do("GET", "/api/components/"+c.Key+"/versions", token, "")
		if code != http.StatusOK {
			t.Fatalf("%s versions 应 200，实得 %d", c.Key, code)
		}
		if data, _ := out["data"].([]any); len(data) != 0 {
			t.Fatalf("%s 无锁版应空数组，实得 %d 行", c.Key, len(data))
		}
	}
	if code, _ := do("GET", "/api/components/no-such-comp/versions", token, ""); code != http.StatusNotFound {
		t.Fatalf("不存在组件应 404，实得 %d", code)
	}

	// 件2（2026-11-25）：回滚端点已点亮——不再 501 not_implemented；空库订单 1 不存在按 4xx 拒绝。
	code, out = do("POST", "/api/deploy-orders/1/rollback", token, "")
	if code == http.StatusNotImplemented || code >= 500 {
		t.Fatalf("deploy-orders rollback 已点亮不应 501/5xx，实得 %d", code)
	}
	if out["code"] == "not_implemented" {
		t.Fatalf("rollback 已点亮，语义体不应再是 not_implemented")
	}
}

// ---- 隔离库逐行一致门（专家复审 2026-11-04 §6 缺口 25） ----
//
// 背景：隔离实例库面口径（fix-categraf422 A/B 实例「schema15/种子校验和 a407114bf533… 与台账
// 一致」）此前只有证据层核对（db-counts-samples.txt 行数样本、fix-versionrows-evidence
// 11-realdb-vs-isolated.txt 手工逐行对账脚本），全仓无一条自动化测试断言「空库冷启→全量迁移→
// 种子加载」后的隔离库与种子逐行一致。本门把该对账钉进测试：schema 全量无缺口、行数、行序、
// 关键字段逐行对得上（不只总数）；期望值一律从种子文件与迁移目录推导（不写死数字）——种子
// 再生成/迁移追加时本门自动跟随；生效矩阵派生与验态归一在测试侧逐条镜像 seed.Load，加载派生
// 规则被改而种子未动时本门显形。

type linePort struct {
	Port     int    `yaml:"port" json:"port"`
	Protocol string `yaml:"protocol" json:"protocol"`
	Exposure string `yaml:"exposure" json:"exposure"`
}

type lineHealthProbe struct {
	Type     string `yaml:"type" json:"type"`
	Endpoint string `yaml:"endpoint" json:"endpoint,omitempty"`
	Verified bool   `yaml:"verified" json:"verified"`
	Note     string `yaml:"note" json:"note,omitempty"`
}

type lineConfigFile struct {
	Name   string `yaml:"name" json:"name"`
	Format string `yaml:"format" json:"format"`
}

type lineScanEvidence struct {
	ConfigDir     string   `yaml:"config_dir" json:"config_dir"`
	Files         []string `yaml:"files" json:"files"`
	PrimaryRefs   []string `yaml:"primary_compose_refs" json:"primary_compose_refs"`
	CompanionRefs []string `yaml:"companion_compose_refs" json:"companion_compose_refs"`
}

type lineVersion struct {
	Version        string `yaml:"version"`
	ImageDigest    string `yaml:"image_digest"`
	ImageDigestOCI string `yaml:"image_digest_oci"`
	DigestPend     bool   `yaml:"digest_pending"`
	VerifyStatus   string `yaml:"verify_status"`
}

// lineComponent 测试侧逐行解析结构：JSON 列镜像 seed.Load 的入库编码（yaml/json 标签同款），
// 与库列做语义比对（键序无关）。YAML 其余键（image.note/source_build/ports_note/compose_services
// 等）seed.Load 不落库，此处同样不解析——比对面=落库面。
type lineComponent struct {
	Key             string `yaml:"key"`
	Name            string `yaml:"name"`
	DisplayName     string `yaml:"display_name"`
	Role            string `yaml:"role"`
	Origin          string `yaml:"origin"`
	Tier            string `yaml:"tier"`
	Optional        bool   `yaml:"optional"`
	Category        string `yaml:"category"`
	DataModeApplies bool   `yaml:"data_mode_applies"`
	Image           *struct {
		Ref       string `yaml:"ref"`
		SourceTag string `yaml:"source_tag"`
	} `yaml:"image"`
	Ports        []linePort       `yaml:"ports"`
	DependsOn    []string         `yaml:"depends_on"`
	HealthProbe  lineHealthProbe  `yaml:"health_probe"`
	ConfigFiles  []lineConfigFile `yaml:"config_files"`
	EffectMode   string           `yaml:"effect_mode"`
	EffectNote   string           `yaml:"effect_note"`
	Versions     []lineVersion    `yaml:"versions"`
	ScanEvidence lineScanEvidence `yaml:"scan_evidence"`
}

type seedLineDoc struct {
	Components []lineComponent `yaml:"components"`
}

func readSeedLineDoc(t *testing.T) seedLineDoc {
	t.Helper()
	b, err := os.ReadFile(seedYAMLPath)
	if err != nil {
		t.Fatalf("读种子文件: %v", err)
	}
	var doc seedLineDoc
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatalf("解析 components.yaml: %v", err)
	}
	if len(doc.Components) == 0 {
		t.Fatalf("种子文件无组件条目（路径错或文件被清空）")
	}
	return doc
}

// jsonLineEqual 语义比对：want 编码后与库列 JSON 文本各自解码再深层相等（键序无关、数值归一）；
// 库列非合法 JSON 即不等。
func jsonLineEqual(t *testing.T, want any, got string) bool {
	t.Helper()
	wantBytes, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("期望值编码: %v", err)
	}
	var wantAny, gotAny any
	if err := json.Unmarshal(wantBytes, &wantAny); err != nil {
		t.Fatalf("期望值解码: %v", err)
	}
	if err := json.Unmarshal([]byte(got), &gotAny); err != nil {
		return false
	}
	return reflect.DeepEqual(wantAny, gotAny)
}

func mustJSONLine(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("期望值编码: %v", err)
	}
	return string(b)
}

// 生效矩阵首批判生规则（与 seed.Load 的 configKindByComponent/effectSignalByComponent/
// effectOverrideByComponent 逐条镜像——种子未动而加载派生被改时本门显形）。
var (
	lineConfigKindByComponent = map[string]string{
		"victoria-metrics": "自身参数",
		"vmagent":          "抓取配置",
		"snmp-exporter":    "snmp.yml",
		"vmalert":          "告警规则",
		"alertmanager":     "路由配置",
		"grafana":          "provisioning/各自配置",
		"loki":             "各自配置",
		// （2026-11-29）：categraf SNMP 插件配置专属 kind（与 seed.go 同条镜像）
		"categraf": "插件配置",
	}
	lineEffectSignalByComponent = map[string]string{
		"victoria-metrics": "进程重启后 GET /health 返回 OK（官方端点）",
		"snmp-exporter":    "进程起来 + 9116 /metrics 可读（TCP 双条件）",
		"vmagent":          "SIGHUP 后新 job 出现在 /targets（2026-11-26 真机实测）",
	}
	lineEffectOverrideByComponent = map[string]struct {
		Action, Mode, Signal string
		Verified             int
	}{
		"victoria-metrics": {Action: "restart", Mode: "restart",
			Signal:   "进程重启后 GET /health 返回 OK（官方端点）",
			Verified: 0},
		"vmalert": {Action: "signal", Mode: "reload",
			Signal:   "规则先校验（validate）通过、再发 SIGHUP 热重载；生效证据=校验通过 + SIGHUP 发出且进程存活",
			Verified: 1},
		"vmagent": {Action: "signal", Mode: "reload",
			Signal:   "SIGHUP 热重载；生效证据=SIGHUP 发出后新 job 出现在 vmagent /targets 且进程存活（2026-11-26 真机实测回填）",
			Verified: 1},
		// 2026-12-04：telegraf 重启生效回填（与 seed.go 同条镜像）
		"telegraf": {Action: "restart", Mode: "restart",
			Signal:   "重启生效；生效证据=重启后进程/容器存活（is-active 或 State.Running 复核）且按新配置采集（prometheus_client 端点出新样本）",
			Verified: 1},
		// （2026-11-29）：categraf 重启生效定版（插件配置启动期加载——与 seed.go 同条镜像）
		"categraf": {Action: "restart", Mode: "restart",
			Signal:   "插件配置（conf/<input.*>/）启动期由 local 提供方加载——重启生效；生效证据=重启后进程/容器存活（is-active 或 State.Running 复核）且新插件配置在 conf 目录",
			Verified: 1},
		// （2026-11-30）：vmstorage 旗标型 docker 重建生效活验回填（与 seed.go 同条镜像）
		"vmstorage": {Action: "restart", Mode: "restart",
			Signal:   "旗标文件（vmstorage.flags）docker 通道按下发旗标重写 compose command 并重建容器——重启生效；生效证据=重建后 inspect 两读 Running 且 Config.Cmd 与下发旗标逐项一致（ 真机实测）",
			Verified: 1},
		// （2026-12-03）：vminsert/vmselect 旗标型 docker 重建生效各自活验回填（与 seed.go 同条镜像）
		"vminsert": {Action: "restart", Mode: "restart",
			Signal:   "旗标文件（vminsert.flags）docker 通道按下发旗标重写 compose command 并重建容器——重启生效；生效证据=重建后 inspect 两读 Running 且 Config.Cmd 与下发旗标逐项一致（ 真机实测）",
			Verified: 1},
		"vmselect": {Action: "restart", Mode: "restart",
			Signal:   "旗标文件（vmselect.flags）docker 通道按下发旗标重写 compose command 并重建容器——重启生效；生效证据=重建后 inspect 两读 Running 且 Config.Cmd 与下发旗标逐项一致（ 真机实测）",
			Verified: 1},
	}
)

// deriveLineEffect 按 seed.Load 同款派生该组件的生效矩阵期望行。
func deriveLineEffect(c lineComponent) (kind, action, mode, signal, note string, verified int) {
	kind = lineConfigKindByComponent[c.Key]
	if kind == "" {
		kind = "各自配置"
	}
	action, mode = "pending_verify", "restart"
	if c.EffectMode == "restart" {
		action = "restart"
	}
	signal = lineEffectSignalByComponent[c.Key]
	verified = 0
	if c.EffectMode == "restart" {
		verified = 1
	}
	note = c.EffectNote
	if ov, ok := lineEffectOverrideByComponent[c.Key]; ok {
		action, mode, signal, verified = ov.Action, ov.Mode, ov.Signal, ov.Verified
	}
	if signal == "" && verified == 0 {
		note = "待核实，按重启处理、下发锁定（SPEC 8.5）"
		if c.EffectNote != "" {
			note += "；" + c.EffectNote
		}
	}
	return kind, action, mode, signal, note, verified
}

// lineVerifyStatus 验态词表归一镜像（seed.normalizeVerifyStatus：非 verified 一律 pending_verify
// ——未验不冒充已验）。
func lineVerifyStatus(s string) string {
	if s == "verified" {
		return "verified"
	}
	return "pending_verify"
}

// TestSeedIsolatedDBLineByLine 隔离库逐行一致门：空临时库（隔离库同构）→全量迁移→种子加载，
// 断言 schema_migrations 恰为目录推导的 1..N 连续全量（隔离实例「schema15/16 冷启全量迁移」
// 口径自动化；0015 verify_status 列为缺口 25 所指 schema15 的物质面，必在）、三表行数、
// components 行序与逐行关键字段、component_versions 逐行关键字段（含 verify_status/is_default/
// image_digest_oci）、effect_matrix 逐行与派生规则一致。行内任一字段错位即逐行点名失败。
func TestSeedIsolatedDBLineByLine(t *testing.T) {
	doc := readSeedLineDoc(t)

	// —— 隔离库冷启动（与 categraf 修复线 A/B 隔离实例同构：空库→全量迁移→种子加载）——
	db, err := repo.Open(filepath.Join(t.TempDir(), "isolated-linebyline.db"))
	if err != nil {
		t.Fatalf("开隔离临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	applied, err := migrate.Run(db.DB, migrationsDir)
	if err != nil {
		t.Fatalf("迁移: %v", err)
	}
	seeded, checksum, err := seed.Load(db, seedYAMLPath)
	if err != nil {
		t.Fatalf("种子加载: %v", err)
	}

	// —— schema 门：applied 恰为迁移目录推导集且 1..N 连续（无缺口无多件）；0015 在列，
	// 且 0009/0012/0015 三列在位（image_digest_oci/is_default/verify_status——隔离实例
	// schema15 声明的物质面；迁移追加时头号自动跟随，不许写死）。
	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.sql"))
	if err != nil {
		t.Fatalf("枚举迁移目录: %v", err)
	}
	wantApplied := map[int]bool{}
	maxWanted := 0
	for _, p := range files {
		var v int
		if _, err := fmt.Sscanf(filepath.Base(p), "%d", &v); err != nil {
			t.Fatalf("迁移文件名须以编号开头: %s", filepath.Base(p))
		}
		wantApplied[v] = true
		if v > maxWanted {
			maxWanted = v
		}
	}
	if len(applied) != len(wantApplied) {
		t.Fatalf("隔离库迁移应用 %d 个，迁移目录 %d 个——隔离库必须全量迁移: applied=%v", len(applied), len(wantApplied), applied)
	}
	for i, v := range applied {
		if v != i+1 || !wantApplied[v] {
			t.Fatalf("隔离库迁移序列应恰 1..%d 连续，实得 applied=%v", maxWanted, applied)
		}
	}
	if !wantApplied[15] {
		t.Fatalf("迁移目录缺 0015（component_versions.verify_status——缺口 25 所指 schema15 物质面）")
	}
	cols := map[string]bool{}
	colRows, err := db.Query(`PRAGMA table_info(component_versions)`)
	if err != nil {
		t.Fatalf("查 component_versions 列: %v", err)
	}
	for colRows.Next() {
		var cid int
		var name, ctype string
		var notNull, pk int
		var dflt any
		if err := colRows.Scan(&cid, &name, &ctype, &notNull, &dflt, &pk); err != nil {
			t.Fatalf("扫 component_versions 列: %v", err)
		}
		cols[name] = true
	}
	_ = colRows.Close()
	for _, need := range []string{"image_digest_oci", "is_default", "verify_status"} {
		if !cols[need] {
			t.Fatalf("component_versions 缺列 %s——隔离库 schema 不完整（0009/0012/0015 未齐）", need)
		}
	}

	// —— 行数（第 0 层；逐行断言在后续各段）——
	wantVersionRows := 0
	for _, c := range doc.Components {
		wantVersionRows += len(c.Versions)
	}
	if seeded != len(doc.Components) {
		t.Fatalf("种子入库 %d 条，种子文件 %d 条", seeded, len(doc.Components))
	}
	if checksum != sha256Hex(mustReadSeed(t)) {
		t.Fatalf("返回校验和与文件 sha256 不符: %s", checksum)
	}
	stored, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil || !has || stored != checksum {
		t.Fatalf("seed_meta 校验和落位不符: stored=%s has=%v err=%v", stored, has, err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM components`); n != len(doc.Components) {
		t.Fatalf("components=%d，种子=%d", n, len(doc.Components))
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != wantVersionRows {
		t.Fatalf("component_versions=%d，种子锁版=%d", n, wantVersionRows)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM effect_matrix`); n != len(doc.Components)+1 {
		t.Fatalf("effect_matrix=%d，应随组件恰 %d 条", n, len(doc.Components)+1)
	}

	// —— 行序：components.id 序 == 种子 YAML 行序（顺序被改写即显形）。——
	idRows, err := db.Query(`SELECT key FROM components ORDER BY id`)
	if err != nil {
		t.Fatalf("按 id 序读组件: %v", err)
	}
	lineNo := 0
	for idRows.Next() {
		var key string
		if err := idRows.Scan(&key); err != nil {
			t.Fatalf("扫组件 key: %v", err)
		}
		if lineNo >= len(doc.Components) {
			t.Fatalf("components 行数超出种子条目数（第 %d 行 %s 多余）", lineNo+1, key)
		}
		if key != doc.Components[lineNo].Key {
			t.Fatalf("components 第 %d 行 key=%s ≠ 种子 YAML 行序 %s", lineNo+1, key, doc.Components[lineNo].Key)
		}
		lineNo++
	}
	_ = idRows.Close()
	if lineNo != len(doc.Components) {
		t.Fatalf("components 按 id 序读到 %d 行，种子 %d 条", lineNo, len(doc.Components))
	}

	// —— components 逐行关键字段（标量列直比 + JSON 列语义比对）——
	assertComponentsLineByLine(t, db, doc)

	// —— component_versions 逐行关键字段（含 0015 verify_status / 0012 is_default / 0009
	// image_digest_oci——categraf 修复线隔离实例逐行对账口径 (key,version,digest,
	// digest_pending,is_default,verify_status) 的自动化形态）——
	assertVersionsLineByLine(t, db, doc)

	// —— effect_matrix 逐行：与 seed.Load 派生规则（含 DESIGN §6 覆盖）逐字段一致——
	assertEffectMatrixLineByLine(t, db, doc)
}

// assertComponentsLineByLine components 逐行：每组件行 9 个标量字段 + 5 个 JSON 列与种子派生值一致。
func assertComponentsLineByLine(t *testing.T, db *repo.DB, doc seedLineDoc) {
	t.Helper()
	for _, c := range doc.Components {
		var name, display, role, origin, tier, category, description, imageRef, imageTag, effectMode string
		var optional, digestPending, dataMode int
		var probe, ports, deps, cfs, scanEv string
		if err := db.QueryRow(`SELECT name,COALESCE(display_name,''),role,origin,optional,tier,category,
		    description,COALESCE(image_ref,''),COALESCE(image_source_tag,''),digest_pending,data_mode_applies,
		    COALESCE(health_probe,''),COALESCE(ports,''),COALESCE(depends_on,''),COALESCE(config_files,''),
		    effect_mode,COALESCE(scan_evidence,'') FROM components WHERE key=?`, c.Key).Scan(
			&name, &display, &role, &origin, &optional, &tier, &category, &description, &imageRef, &imageTag,
			&digestPending, &dataMode, &probe, &ports, &deps, &cfs, &effectMode, &scanEv); err != nil {
			t.Fatalf("组件 %s 行缺失或读失败: %v", c.Key, err)
		}
		// var name 提前声明后原样使用，缺字段即在 Scan 处显形——逐行比对：
		line := func(field, got, want string) {
			t.Helper()
			if got != want {
				t.Fatalf("components[%s].%s 逐行不一致：库 %q ≠ 种子 %q", c.Key, field, got, want)
			}
		}
		line("name", name, c.Name)
		line("display_name", display, c.DisplayName)
		line("role", role, c.Role)
		line("origin", origin, c.Origin)
		line("tier", tier, c.Tier)
		line("category", category, c.Category)
		line("description", description, c.Role)                                  // seed.Load 以 role 兼作 description
		line("effect_mode", effectMode, seed.NormalizeEffectMode(c.Key, c.EffectMode)) // 入库归一后比对（F3）
		wantOptional, wantDataMode := 0, 0
		if c.Optional {
			wantOptional = 1
		}
		if c.DataModeApplies {
			wantDataMode = 1
		}
		if optional != wantOptional {
			t.Fatalf("components[%s].optional=%d ≠ 种子 %d", c.Key, optional, wantOptional)
		}
		if dataMode != wantDataMode {
			t.Fatalf("components[%s].data_mode_applies=%d ≠ 种子 %d", c.Key, dataMode, wantDataMode)
		}
		// 组件行 digest_pending 固定 1（seed.Load 语义：镜像 digest 锁定走 component_versions 行，
		// 组件行如实 pending）——被改即显形。
		if digestPending != 1 {
			t.Fatalf("components[%s].digest_pending=%d ≠ 加载语义 1（锁定走版本行）", c.Key, digestPending)
		}
		wantRef, wantTag := "", ""
		if c.Image != nil {
			wantRef, wantTag = c.Image.Ref, c.Image.SourceTag
		}
		line("image_ref", imageRef, wantRef)
		line("image_source_tag", imageTag, wantTag)

		// JSON 列：与种子派生值语义逐行比对（键序无关）。
		if !jsonLineEqual(t, c.HealthProbe, probe) {
			t.Fatalf("components[%s].health_probe 逐行不一致：库 %s ≠ 种子派生 %s", c.Key, probe, mustJSONLine(t, c.HealthProbe))
		}
		if !jsonLineEqual(t, c.Ports, ports) {
			t.Fatalf("components[%s].ports 逐行不一致：库 %s ≠ 种子派生 %s", c.Key, ports, mustJSONLine(t, c.Ports))
		}
		if !jsonLineEqual(t, c.DependsOn, deps) {
			t.Fatalf("components[%s].depends_on 逐行不一致：库 %s ≠ 种子派生 %s", c.Key, deps, mustJSONLine(t, c.DependsOn))
		}
		wantCfs := make([]map[string]string, 0, len(c.ConfigFiles)) // 与 seed.Load 同构：恒非 nil（空→[]）
		for _, f := range c.ConfigFiles {
			wantCfs = append(wantCfs, map[string]string{"name": f.Name, "format": f.Format})
		}
		if !jsonLineEqual(t, wantCfs, cfs) {
			t.Fatalf("components[%s].config_files 逐行不一致：库 %s ≠ 种子派生 %s", c.Key, cfs, mustJSONLine(t, wantCfs))
		}
		if !jsonLineEqual(t, c.ScanEvidence, scanEv) {
			t.Fatalf("components[%s].scan_evidence 逐行不一致：库 %s ≠ 种子派生 %s", c.Key, scanEv, mustJSONLine(t, c.ScanEvidence))
		}
	}
}

// assertVersionsLineByLine component_versions 逐行：每锁版行 digest/oci/digest_pending/
// verify_status/ports/depends_on/config_templates/effect_mode 与种子一致 + 恰 1 默认版且
// 版本号与对账规则一致。
func assertVersionsLineByLine(t *testing.T, db *repo.DB, doc seedLineDoc) {
	t.Helper()
	for _, c := range doc.Components {
		n := countRows(t, db, `SELECT COUNT(*) FROM component_versions cv
		    JOIN components co ON co.id=cv.component_id WHERE co.key=?`, c.Key)
		if n != len(c.Versions) {
			t.Fatalf("组件 %s 版本行 %d ≠ 种子锁版 %d", c.Key, n, len(c.Versions))
		}
		if len(c.Versions) == 0 {
			continue // 无锁版组件空集如实（逐行断言无事可对）
		}
		type verRow struct {
			digest, oci, verifyStatus, ports, deps, ctemplates, effectMode string
			digestPending, isDefault                                       int
		}
		got := map[string]verRow{}
		rows, err := db.Query(`SELECT cv.version,COALESCE(cv.image_digest,''),COALESCE(cv.image_digest_oci,''),
		    cv.digest_pending,cv.is_default,cv.verify_status,COALESCE(cv.ports,''),COALESCE(cv.depends_on,''),
		    COALESCE(cv.config_templates,''),cv.effect_mode
		    FROM component_versions cv JOIN components co ON co.id=cv.component_id WHERE co.key=?`, c.Key)
		if err != nil {
			t.Fatalf("读组件 %s 版本行: %v", c.Key, err)
		}
		for rows.Next() {
			var ver string
			var r verRow
			if err := rows.Scan(&ver, &r.digest, &r.oci, &r.digestPending, &r.isDefault, &r.verifyStatus,
				&r.ports, &r.deps, &r.ctemplates, &r.effectMode); err != nil {
				t.Fatalf("扫组件 %s 版本行: %v", c.Key, err)
			}
			if _, dup := got[ver]; dup {
				t.Fatalf("组件 %s 版本 %s 重复行（UNIQUE(component_id,version) 失守）", c.Key, ver)
			}
			got[ver] = r
		}
		_ = rows.Close()
		for _, v := range c.Versions {
			// 归一入库口径：库内版本行一律 canonical 形（U241-9 归一），期望按归一形对账，
			// 否则 Load 的 v 前缀归一会让期望形（v…）对不上库形。
			wantVer := repo.CanonicalVersion(v.Version)
			r, ok := got[wantVer]
			if !ok {
				t.Fatalf("组件 %s 缺种子锁版 %s（粗形 %s）的行", c.Key, wantVer, v.Version)
			}
			if r.digest != v.ImageDigest {
				t.Fatalf("component_versions[%s/%s].image_digest 逐行不一致：库 %q ≠ 种子 %q", c.Key, wantVer, r.digest, v.ImageDigest)
			}
			if r.oci != v.ImageDigestOCI {
				t.Fatalf("component_versions[%s/%s].image_digest_oci 逐行不一致：库 %q ≠ 种子 %q", c.Key, wantVer, r.oci, v.ImageDigestOCI)
			}
			wantPend := 0
			if v.DigestPend {
				wantPend = 1
			}
			if r.digestPending != wantPend {
				t.Fatalf("component_versions[%s/%s].digest_pending=%d ≠ 种子 %d", c.Key, wantVer, r.digestPending, wantPend)
			}
			if want := lineVerifyStatus(v.VerifyStatus); r.verifyStatus != want {
				t.Fatalf("component_versions[%s/%s].verify_status=%q ≠ 种子验态归一 %q（返工书 12 逐行验态）", c.Key, wantVer, r.verifyStatus, want)
			}
			// ports/depends_on/config_templates 随组件注册形态随行（seed.Load 同引用入库）。
			if !jsonLineEqual(t, c.Ports, r.ports) {
				t.Fatalf("component_versions[%s/%s].ports 逐行不一致：库 %s ≠ 组件派生 %s", c.Key, wantVer, r.ports, mustJSONLine(t, c.Ports))
			}
			if !jsonLineEqual(t, c.DependsOn, r.deps) {
				t.Fatalf("component_versions[%s/%s].depends_on 逐行不一致：库 %s ≠ 组件派生 %s", c.Key, wantVer, r.deps, mustJSONLine(t, c.DependsOn))
			}
			wantCf := make([]map[string]string, 0, len(c.ConfigFiles))
			for _, f := range c.ConfigFiles {
				wantCf = append(wantCf, map[string]string{"name": f.Name, "format": f.Format})
			}
			if !jsonLineEqual(t, wantCf, r.ctemplates) {
				t.Fatalf("component_versions[%s/%s].config_templates 逐行不一致：库 %s ≠ 组件派生 %s", c.Key, wantVer, r.ctemplates, mustJSONLine(t, wantCf))
			}
			if want := seed.NormalizeEffectMode(c.Key, c.EffectMode); r.effectMode != want {
				t.Fatalf("component_versions[%s/%s].effect_mode=%q ≠ 组件注册形态归一值 %q", c.Key, wantVer, r.effectMode, want)
			}
		}
		// 恰 1 默认版且为对账规则所定（种子重播无显式默认→对账取 version 最大行，与 0012 回填同尺）。
		if nDefaults := countRows(t, db, `SELECT COUNT(*) FROM component_versions cv
		    JOIN components co ON co.id=cv.component_id WHERE co.key=? AND cv.is_default=1`, c.Key); nDefaults != 1 {
			t.Fatalf("组件 %s 默认版 %d 个（VS-4 应恰 1）", c.Key, nDefaults)
		}
		var defVer string
		if err := db.QueryRow(`SELECT cv.version FROM component_versions cv
		    JOIN components co ON co.id=cv.component_id WHERE co.key=? AND cv.is_default=1`, c.Key).Scan(&defVer); err != nil {
			t.Fatalf("查组件 %s 默认版: %v", c.Key, err)
		}
		wantDef := pickLineDefault(c.Versions)
		if defVer != wantDef {
			t.Fatalf("组件 %s 默认版 %s ≠ 对账规则所定 %s（version DESC 最大行）", c.Key, defVer, wantDef)
		}
	}
}

// assertEffectMatrixLineByLine effect_matrix 逐行：每组件恰 1 行且六字段与 seed.Load 派生规则一致。
func assertEffectMatrixLineByLine(t *testing.T, db *repo.DB, doc seedLineDoc) {
	t.Helper()
	for _, c := range doc.Components {
		// vmagent 恰 2 行（主行抓取配置 + 旗标附加行「各自配置」，2026-12-04），其余恰 1。
		wantRows := 1
		if c.Key == "vmagent" {
			wantRows = 2
		}
		if n := countRows(t, db, `SELECT COUNT(*) FROM effect_matrix em
		    JOIN components co ON co.id=em.component_id WHERE co.key=?`, c.Key); n != wantRows {
			t.Fatalf("组件 %s 生效矩阵 %d 行，应恰 %d", c.Key, n, wantRows)
		}
		wantKind, wantAction, wantMode, wantSignal, wantNote, wantVerified := deriveLineEffect(c)
		var kind, action, mode, signal, note string
		var verified int
		if err := db.QueryRow(`SELECT em.config_kind,em.effect_action,em.effect_mode,
		    COALESCE(em.effect_signal,''),em.verified,COALESCE(em.note,'')
		    FROM effect_matrix em JOIN components co ON co.id=em.component_id WHERE co.key=? AND em.config_kind=?`, c.Key, wantKind).Scan(
			&kind, &action, &mode, &signal, &verified, &note); err != nil {
			t.Fatalf("读组件 %s 生效矩阵: %v", c.Key, err)
		}
		if kind != wantKind || action != wantAction || mode != wantMode || signal != wantSignal || note != wantNote || verified != wantVerified {
			t.Fatalf("effect_matrix[%s] 逐行不一致：库 (kind=%q action=%q mode=%q signal=%q verified=%d note=%q) ≠ 派生 (kind=%q action=%q mode=%q signal=%q verified=%d note=%q)",
				c.Key, kind, action, mode, signal, verified, note, wantKind, wantAction, wantMode, wantSignal, wantVerified, wantNote)
		}
	}
}

// mustReadSeed 返回种子文件原文（校验和比对用）。
func mustReadSeed(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(seedYAMLPath)
	if err != nil {
		t.Fatalf("读种子文件: %v", err)
	}
	return b
}

// buildLegacyDB 复合旧交付库形态（真库复核实录 mirror；真库 17 组件/17 版本行）：
// 13 条旧 v 前缀行（各 1 默认，含 victoria-metrics v1.155.0）＋4 条 canonical 行
// （grafana 13.3.0 / redfish-exporter 0.11.0 / syslog-ng 4.8.2-1.el10_1 / topology
// source-20261031）；seed_meta 放真库旧校验和 8ce4826f3806（异值于现行文件 → 触发守卫）。
func buildLegacyDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatalf("开老库形临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, migrationsDir); err != nil {
		t.Fatalf("老库迁移: %v", err)
	}
	ts := int64(1735488000)
	legacyComps := []struct {
		id  int64
		key string
	}{
		{1, "alertmanager"}, {2, "alloy"}, {3, "blackbox-exporter"}, {4, "grafana"},
		{5, "ipmi-exporter"}, {6, "loki"}, {7, "promtail"}, {8, "pyroscope"},
		{9, "redfish-exporter"}, {10, "snmp-exporter"}, {11, "syslog-ng"}, {12, "telegraf"},
		{13, "telegraf-gnmi"}, {14, "topology"}, {15, "victoria-metrics"},
		{16, "vmagent"}, {17, "vmalert"},
	}
	for _, c := range legacyComps {
		if _, err := db.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		    VALUES(?,?,?,'seed','metrics','standard','pending_verify','[]',?)`, c.id, c.key, c.key, ts); err != nil {
			t.Fatalf("老库组件 %s: %v", c.key, err)
		}
	}
	stale := []struct {
		id      int64
		version string
	}{
		{1, "v0.34.1"}, {2, "v1.21.2"}, {3, "v0.29.1"}, {5, "v1.10.1"},
		{6, "v3.7.9"}, {7, "v3.6.11"}, {8, "v2.4.2"}, {10, "v0.31.0"},
		{12, "v1.40.2"}, {13, "v1.40.2"}, {15, "v1.155.0"}, {16, "v1.155.0"}, {17, "v1.155.0"},
	}
	canonical := []struct {
		id      int64
		version string
	}{
		{4, "13.3.0"}, {9, "0.11.0"}, {11, "4.8.2-1.el10_1"}, {14, "source-20261031"},
	}
	for _, v := range append(append([]struct {
		id      int64
		version string
	}{}, stale...), canonical...) {
		if _, err := db.Exec(`INSERT INTO component_versions(component_id,version,image_digest,digest_pending,
		    ports,depends_on,config_templates,effect_mode,is_default,created_at)
		    VALUES(?,?,?,0, '[]','[]','[]','restart',1,?)`, v.id, v.version, "", ts); err != nil {
			t.Fatalf("老库版本 rows %s: %v", v.version, err)
		}
	}
	// 真库旧校验和（复还原状：与现行文件异值 → 守卫拒绝）
	if err := db.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO seed_meta(key,value) VALUES('components_yaml_sha256','8ce4826f38067ea4')
		    ON CONFLICT(key) DO UPDATE SET value='8ce4826f38067ea4'`)
		return err
	}); err != nil {
		t.Fatalf("放旧校验和: %v", err)
	}
	return db
}

// TestSeedAcceptChecksumRejectsFabricated 修复残留 (a)·活体路径单测：造假摘要（全零）
// 必拒且不落库；对账值与文件实算一致才接受；接受后守卫放行（Load 语义不被绕过）。
func TestSeedAcceptChecksumRejectsFabricated(t *testing.T) {
	db := openSeededTempDB(t) // 现行种子已入库（meta=文件校验和）
	actor := repo.AuditActor{Name: "u247-test"}

	if err := tamperChecksum(db); err != nil {
		t.Fatalf("篡改库存校验和: %v", err)
	}
	// 造假摘要（期望全零）→ 拒、不落库、meta 不变
	old, new, err := seed.AcceptChecksum(db, seedYAMLPath, strings.Repeat("0", 64), actor)
	if err == nil || !strings.Contains(err.Error(), "种子校验和不符") {
		t.Fatalf("造假摘要应拒不落库（须含「种子校验和不符」），实得 old=%q new=%q err=%v", old, new, err)
	}
	stored, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil || !has || stored != strings.Repeat("0", 64) {
		t.Fatalf("拒绝路径不得改 meta：stored=%q has=%v err=%v", stored, has, err)
	}
	// 对账值=文件实算 → 接受，meta 翻到新值
	actual := sha256Hex(mustReadSeed(t))
	old, new, err = seed.AcceptChecksum(db, seedYAMLPath, actual, actor)
	if err != nil {
		t.Fatalf("正确对账值应接受: %v", err)
	}
	if old != strings.Repeat("0", 64) || new != actual {
		t.Fatalf("接受回执不符：old=%q new=%q（应 %q → %s）", old, new, strings.Repeat("0", 64), actual)
	}
	stored, _, _ = db.GetMeta("components_yaml_sha256")
	if stored != actual {
		t.Fatalf("meta 应为新值 %s，实得 %s", actual, stored)
	}
	// 守卫按新值放行（Load 语义未被绕过）
	if _, _, err := seed.Load(db, seedYAMLPath); err != nil {
		t.Fatalf("接受后守卫应放行（SPEC 3.4 按新值复核）: %v", err)
	}
}

// TestSeedAcceptChecksumAndLegacyReplay 修复残留 (a)+(b) 老库升级路径联合回归：
// ① 旧库存按旧校验和守卫拒启动（SPEC 3.4 不静默跳过）→ ② 显式接受新校验和 →
// ③ 重播后：行数收敛为种子锁版行数（真库 69→56 口径；F1 闭合线 2026-11-16 起种子锁版 59 行，
// 期望改由种子实算驱动）、旧 v 前缀行清零、promtail 行数=种子实算且 canonical 3.6.11 在库、
// vm 默认归位 canonical 数值序最大行（v1.155.0→1.155.0）。
func TestSeedAcceptChecksumAndLegacyReplay(t *testing.T) {
	doc := readSeedDoc(t)
	db := buildLegacyDB(t)

	// ① 守卫拒绝
	_, _, err := seed.Load(db, seedYAMLPath)
	if err == nil || !strings.Contains(err.Error(), "种子校验和不一致") {
		t.Fatalf("老库旧校验和应拒启动（SPEC 3.4），实得 err=%v", err)
	}
	// ② 显式接受（对账值=文件实算）
	actual := sha256Hex(mustReadSeed(t))
	old, new, err := seed.AcceptChecksum(db, seedYAMLPath, actual, repo.AuditActor{Name: "u247-test"})
	if err != nil {
		t.Fatalf("显式接受: %v", err)
	}
	if old != "8ce4826f38067ea4" || new != actual {
		t.Fatalf("接受回执不符：old=%q new=%q", old, new)
	}
	// ③ 重播
	if _, _, err := seed.Load(db, seedYAMLPath); err != nil {
		t.Fatalf("接受后重播应成功: %v", err)
	}

	// 行数收敛为种子锁版行数（真库实测 69——旧 13 行 v 前缀不残留）。
	wantVersionRows := 0
	versionsByKey := map[string]string{}
	lockedKeys := 0
	for _, c := range doc.Components {
		if len(c.Versions) > 0 {
			lockedKeys++
			wantVersionRows += len(c.Versions)
			versionsByKey[c.Key] = pickSeedDefault(c.Versions)
		}
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != wantVersionRows {
		t.Fatalf("重播后 component_versions=%d，应收敛为种子锁版行数 %d（种子实算口径；真库历史 69→56、2026-11-16 起 59）", n, wantVersionRows)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions WHERE version LIKE 'v%'`); n != 0 {
		t.Fatalf("仍有旧 v 前缀行残留 %d 行", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions WHERE is_default=1`); n != lockedKeys {
		t.Fatalf("默认版 %d 个（应恰每锁版组件 1 个=%d）", n, lockedKeys)
	}

	// promtail 归一为种子锁版行数且全数 canonical 形；vm 默认归位（canonical 最大化）。
	// F1 闭合线（2026-11-16）起种子第二真实版本 v3.6.10 在库——行数期望改由种子实算驱动，
	// 不再钉死 1 行；旧 v3.6.11 行归一后 canonical 形在库仍逐行可点。
	promtailRows := countRows(t, db, `SELECT COUNT(*) FROM component_versions cv
	    JOIN components co ON co.id=cv.component_id WHERE co.key='promtail'`)
	promtailSeedRows := 0
	for _, c := range doc.Components {
		if c.Key == "promtail" {
			promtailSeedRows = len(c.Versions)
		}
	}
	if promtailSeedRows == 0 || promtailRows != promtailSeedRows {
		t.Fatalf("promtail 应 %d 行（种子锁版实算），实得 %d", promtailSeedRows, promtailRows)
	}
	var promtailCanonical string
	if err := db.QueryRow(`SELECT cv.version FROM component_versions cv JOIN components co ON co.id=cv.component_id
	    WHERE co.key='promtail' AND cv.version='3.6.11'`).Scan(&promtailCanonical); err != nil {
		t.Fatalf("promtail 旧 v3.6.11 行归一后 canonical 3.6.11 应在库: %v", err)
	}
	if promtailCanonical != "3.6.11" {
		t.Fatalf("promtail canonical 形态不符: %q", promtailCanonical)
	}
	var vmDefault string
	if err := db.QueryRow(`SELECT cv.version FROM component_versions cv JOIN components co ON co.id=cv.component_id
	    WHERE co.key='victoria-metrics' AND cv.is_default=1`).Scan(&vmDefault); err != nil {
		t.Fatalf("vm 默认版查行: %v", err)
	}
	if vmDefault != repo.CanonicalVersion(versionsByKey["victoria-metrics"]) {
		t.Fatalf("vm 默认应归位 %s，实得 %q", versionsByKey["victoria-metrics"], vmDefault)
	}

	// 每锁版组件恰一默认版且 = 种子数值段序最大 canonical 形。
	for key, want := range versionsByKey {
		var got string
		if err := db.QueryRow(`SELECT cv.version FROM component_versions cv JOIN components co ON co.id=cv.component_id
		    WHERE co.key=? AND cv.is_default=1`, key).Scan(&got); err != nil {
			t.Fatalf("查默认版 %s: %v", key, err)
		}
		if got != want {
			t.Fatalf("组件 %s 默认版 %q ≠ 种子锁版 %q", key, got, want)
		}
	}

	// 幂等重播不再增行（归一对账口径）
	if _, _, err := seed.Load(db, seedYAMLPath); err != nil {
		t.Fatalf("幂等重播: %v", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != wantVersionRows {
		t.Fatalf("幂等重播后行数 %d 应不变 %d", n, wantVersionRows)
	}
}

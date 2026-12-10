// round13_live_test.go —— 版本选择修复第十三执 live 驱动集成测试（U248/U252 断点续做）。
// 口径：旧库升级残留态夹具（backend/data/platform.db 系 .gitignore（*.db、data/）排除的
// 运行库实物不入库、独立 worktree 天然无该文件，且真库已随 U255 种子重播前移——旧态按真库
// 复核实录确定性重建，见 round13LegacyFixtureDB）走 SPEC 3.4 守卫拒绝 →
// 显式接受（seed.AcceptChecksum 审计）→ 重播对齐 canonical 形 + 旧 v 前缀行清理迁移 →
// 路由层完整链（首启向导→登录→v metrics versions 多版本选项→PUT default 翻非默认版→
// POST /api/deploy-plans/preview 显式钉版钉非默认版）。沙箱禁 socket：路由以
// gin.Engine.ServeHTTP（进程内、全中间件链）驱动，等价于 HTTP 服务启动链路（记录在报告）。
package seed_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/api"
	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/seed"
)

// round13LegacyChecksum 旧态真库校验和＝components.yaml@62762ccf 的 sha256（git show 逐位
// 复原实证 2026-11-11）；即 U248/U252 成文时真库实物 meta 实读值（全值 64 hex）。
const round13LegacyChecksum = "8ce4826f38067ea410c7f32c16613e081de8121dcde0bedc5f23501635f2e185"

// round13LegacyFixtureDB 旧库升级残留态夹具（真库历史形态确定性重建）：
// platform.db 系运行库实物，.gitignore（*.db、data/）排除不入库、独立 worktree 天然无文件；
// 真库已随 U255 种子重播前移（2026-11-11 只读 /tmp 副本实查 meta=5ae4790004dd…/56 行＝现行
// yaml 同步新态），断言所钉旧态（meta=8ce4826f3806…、组件 17、版本行 17＝13 旧 v 形＋4
// canonical 形）改由 buildLegacyDB（真库复核实录 mirror，seedchain_test.go 同一先例）重建；
// 校验和按真库全值 64 hex 补写（seedchain 侧 16 位短形口径各归各、互不影响）。
// 测试函数名与全部断言维持 U248/U252 口径不动。
func round13LegacyFixtureDB(t *testing.T) *repo.DB {
	t.Helper()
	db := buildLegacyDB(t)
	if _, err := db.Exec(`UPDATE seed_meta SET value=? WHERE key='components_yaml_sha256'`,
		round13LegacyChecksum); err != nil {
		t.Fatalf("夹具校验和补真库全值: %v", err)
	}
	return db
}

// TestRound13RealCopyGuardAcceptReplay 旧库升级残留 (a)+(b) 在旧库残留态夹具上的活体验真
// （真库历史形态重建口径，见 round13LegacyFixtureDB）：
// ① 守卫拒绝（SPEC 3.4）→ ② 显式接受（审计）→ ③ 重播对齐 canonical 形（行数收敛种子锁版行数、
// v 前缀清零、默认位归位数值段序最大 canonical）→ ④ 幂等重播行数不变。
func TestRound13RealCopyGuardAcceptReplay(t *testing.T) {
	db := round13LegacyFixtureDB(t)
	// 真库旧指纹留底：meta=8ce4826f3806…、组件 17、版本行 17（真库 17 行实物复核）。
	stored, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil || !has || stored != "8ce4826f38067ea410c7f32c16613e081de8121dcde0bedc5f23501635f2e185" {
		t.Fatalf("真库校验和不符实测: %q has=%v err=%v", stored, has, err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM components`); n != 17 {
		t.Fatalf("真库组件数 %d ≠ 17", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != 17 {
		t.Fatalf("真库版本行 %d ≠ 17", n)
	}

	// ① SPEC 3.4 守卫：旧校验和 ≠ 文件实算 → 拒绝（种子不落库、行数不变、meta 不翻）。
	if _, _, err := seed.Load(db, seedYAMLPath); err == nil || !strings.Contains(err.Error(), "种子校验和不一致") {
		t.Fatalf("真库旧校验和应拒: err=%v", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != 17 {
		t.Fatalf("守卫拒绝阶段行数动作不当为 %d（应保持 17）", n)
	}

	// ② 显式接受：对账值必须与文件实算逐位一致（不许造假摘要）。
	actual := sha256Hex(mustReadSeed(t))
	old, newc, err := seed.AcceptChecksum(db, seedYAMLPath, actual, repo.AuditActor{Name: "u253-live"})
	if err != nil {
		t.Fatalf("显式接受: %v", err)
	}
	if old != "8ce4826f38067ea410c7f32c16613e081de8121dcde0bedc5f23501635f2e185" || newc != actual {
		t.Fatalf("接受回执不符：old=%q new=%q", old, newc)
	}
	stored2, has2, _ := db.GetMeta("components_yaml_sha256")
	if !has2 || stored2 != actual {
		t.Fatalf("接受后 meta 应翻为新值 %s，实得 %q", actual, stored2)
	}
	var action string
	if err := db.QueryRow(`SELECT action FROM audit_log WHERE action='seed_checksum_accept' ORDER BY id DESC LIMIT 1`).Scan(&action); err != nil {
		t.Fatalf("seed_checksum_accept 审计缺位: %v", err)
	}
	if action != "seed_checksum_accept" {
		t.Fatalf("审计 action=%q", action)
	}

	// ③ 重播（accept 后守卫放行）：行数收敛 56、v 前缀清零、默认版恰一每锁版组件。
	doc := readSeedDoc(t)
	wantRows, wantKeys := 0, 0
	versByKey := map[string]string{}
	for _, c := range doc.Components {
		if len(c.Versions) == 0 {
			continue
		}
		wantKeys++
		wantRows += len(c.Versions)
		versByKey[c.Key] = pickSeedDefault(c.Versions)
	}
	if _, _, err := seed.Load(db, seedYAMLPath); err != nil {
		t.Fatalf("接受后重播应成功: %v", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != wantRows {
		t.Fatalf("重播后行数 %d ≠ 种子锁版行数 %d（真库活体验真口径）", n, wantRows)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions WHERE version LIKE 'v%'`); n != 0 {
		t.Fatalf("仍有旧 v 前缀行残留 %d 行（重播必须对齐 canonical 形）", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions WHERE is_default=1`); n != wantKeys {
		t.Fatalf("默认版 %d ≠ 有锁组件 %d（VS-4 恰一）", n, wantKeys)
	}
	for key, want := range versByKey {
		var got string
		if err := db.QueryRow(`SELECT cv.version FROM component_versions cv
		    JOIN components co ON co.id=cv.component_id
		    WHERE co.key=? AND cv.is_default=1`, key).Scan(&got); err != nil {
			t.Fatalf("查默认版 %s: %v", key, err)
		}
		if got != want {
			t.Fatalf("组件 %s 默认版 %q ≠ 种子锁版 %q", key, got, want)
		}
	}
	// F1 闭合线（2026-11-16）起 promtail 种子两行（3.6.11/3.6.10）——断言改为确定性在位检查：
	// canonical 3.6.11 恰 1 行在库（原 LIMIT 1 无序取行在两行形态下属顺序脆弱位）。
	var promtailCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM component_versions cv JOIN components co ON co.id=cv.component_id
	    WHERE co.key='promtail' AND cv.version='3.6.11'`).Scan(&promtailCount); err != nil {
		t.Fatalf("promtail 查行: %v", err)
	}
	if promtailCount != 1 {
		t.Fatalf("promtail canonical 3.6.11 应恰 1 行在库，实得 %d", promtailCount)
	}

	// ④ 幂等重播行数不变（锁版行数钉死）。
	if _, _, err := seed.Load(db, seedYAMLPath); err != nil {
		t.Fatalf("幂等重播: %v", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM component_versions`); n != wantRows {
		t.Fatalf("幂等重播后行数 %d 应不变 %d", n, wantRows)
	}
}

// TestRound13LiveRouteNonDefaultSelection 新装实例路由层全链（首启向导→登录→多版本选项→
// PUT default 改非默认→POST deploy-plans/preview 显式钉版核对计划钉住非默认版）。
func TestRound13LiveRouteNonDefaultSelection(t *testing.T) {
	db := openSeededTempDB(t) // 现行种子（F1 闭合线 2026-11-16 起 59 锁版行）已入库的冷启库
	srv := &api.Server{DB: db, MK: masterkey.New(filepath.Join(t.TempDir(), "master.key"))}
	gin.SetMode(gin.TestMode)
	router := api.NewRouter(srv)

	do := func(method, target, token, body string) (int, map[string]any) {
		t.Helper()
		var rdr io.Reader
		if body != "" {
			rdr = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, target, rdr)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}

	// 首启向导（B18）：status 200（未配置），业务口 403 setup_required。
	if code, _ := do("GET", "/api/setup/status", "", ""); code != http.StatusOK {
		t.Fatalf("setup status 应 200: %d", code)
	}
	if code, _ := do("GET", "/api/components/victoria-metrics/versions", "", ""); code != http.StatusForbidden {
		t.Fatalf("首启未完成业务口应 403，实得 %d", code)
	}
	if code, _ := do("POST", "/api/setup/master-key", "", `{"mode":"generate"}`); code != http.StatusOK {
		t.Fatalf("master-key 应 200: %d", code)
	}
	if code, _ := do("POST", "/api/setup/admin", "", fmt.Sprintf(`{"username":"admin","password":%q}`, chainTestAdminPW)); code != http.StatusCreated {
		t.Fatalf("setup admin 应 201: %d", code)
	}
	code, out := do("POST", "/api/auth/login", "", fmt.Sprintf(`{"username":"admin","password":%q}`, chainTestAdminPW))
	if code != http.StatusOK || out["token"] == "" {
		t.Fatalf("登录应 200+token: %d %v", code, out)
	}
	token, _ := out["token"].(string)

	// 多版本选项：vm versions ≥2 行、默认位恰一。
	code, out = do("GET", "/api/components/victoria-metrics/versions", token, "")
	if code != http.StatusOK {
		t.Fatalf("GET versions 200: %d", code)
	}
	vrows, _ := out["data"].([]any)
	if len(vrows) < 2 {
		t.Fatalf("多版本选项不足: %v", vrows)
	}
	type vRow struct {
		ID        int64  `json:"id"`
		Version   string `json:"version"`
		IsDefault int    `json:"is_default"`
	}
	var rows []vRow
	if err := json.Unmarshal(appendBytes(t, vrows), &rows); err != nil {
		t.Fatalf("解析 versions: %v", err)
	}
	defCount := 0
	for _, r := range rows {
		if r.IsDefault == 1 {
			defCount++
			// 默认版随现行种子走：digestfill 三轮（2026-11-25）把 v1.156.0 验过
			// 并锁 digest 后，最高已验+已锁版即 1.156.0（此前为 1.155.0）。
			if r.Version != "1.156.0" {
				t.Fatalf("vm 默认版应为 canonical 1.156.0: %v", r)
			}
		}
	}
	if len(rows) < 4 || defCount != 1 {
		t.Fatalf("vm versions 多版本应 4 行且恰 1 默认: %v", rows)
	}

	// 真选一次非默认版：PUT default 选 1.154.1，断言默认翻位。
	var targetID int64
	for _, r := range rows {
		if r.Version == "1.154.1" {
			targetID = r.ID
		}
	}
	if targetID == 0 {
		t.Fatalf("未找到 1.154.1 选项: %v", rows)
	}
	code, out = do("PUT", "/api/components/victoria-metrics/versions/default", token,
		fmt.Sprintf(`{"version_id":%d}`, targetID))
	if code != http.StatusOK {
		t.Fatalf("PUT default 应 200: %d %v", code, out)
	}
	data, _ := out["data"].(map[string]any)
	if data["version"] != "1.154.1" {
		t.Fatalf("默认版应翻为 1.154.1: %v", data)
	}

	// 再次 GET：默认位=1.154.1、恰一默认、行数不变。
	_, out = do("GET", "/api/components/victoria-metrics/versions", token, "")
	vrows2, _ := out["data"].([]any)
	var rows2 []vRow
	if err := json.Unmarshal(appendBytes(t, vrows2), &rows2); err != nil {
		t.Fatalf("解析 versions2: %v", err)
	}
	if len(rows2) != len(rows) {
		t.Fatalf("PUT 后版本行数应不变")
	}
	defCount = 0
	for _, r := range rows2 {
		if r.IsDefault == 1 {
			defCount++
			if r.Version != "1.154.1" {
				t.Fatalf("默认位翻转失败: %v", r)
			}
		}
	}
	if defCount != 1 {
		t.Fatalf("默认位应恰一")
	}

	// 纳管一台宿主（最小字段）供部署计划预览引用（规避未纳管 422）。
	ts := int64(1760000000000)
	if _, err := db.Exec(`INSERT INTO hosts(name,mgmt_ip,ssh_port,ssh_user,os,arch,site,agent_expected,status,remark,created_at,updated_at)
	    VALUES(?,?,22,'root','Ubuntu 22.04','amd64','r13',0,'unknown','r13 live 路由层用',?,?)`,
		"r13-live-host", "10.255.0.11", ts, ts); err != nil {
		t.Fatalf("宿主插入: %v", err)
	}

	// 部署计划预览：显式钉版 1.154.1（非默认版路线），计划必须钉住所选非默认版。
	code, out = do("POST", "/api/deploy-plans/preview", token,
		fmt.Sprintf(`{"component_keys":["victoria-metrics"],"versions":{"victoria-metrics":%d},"host_ids":[1]}`, targetID))
	if code != http.StatusOK {
		t.Fatalf("deploy-plans/preview 200: %d %v", code, out)
	}
	// 本处核的是「显式钉版后计划钉住非默认版本」，即钉版版本=所选 1.154.1
	// 而非随默认位（现行种子为 1.156.0）走。
	vplan, _ := out["version_plan"].(map[string]any)
	if vplan["available"] != true {
		t.Fatalf("version_plan 应 available=true: %v", vplan)
	}
	comps, _ := vplan["components"].(map[string]any)
	vmPin, _ := comps["victoria-metrics"].(map[string]any)
	if vmPin == nil || fmt.Sprint(vmPin["version_id"]) != fmt.Sprint(targetID) || vmPin["version"] != "1.154.1" {
		t.Fatalf("计划钉版应钉住所选非默认版: %v", vmPin)
	}

	// 件2（2026-11-25）：回滚端点已点亮——不再 501，也不许 5xx（订单不存在/不可回滚按 4xx 人话原因拒绝）。
	if code, _ := do("POST", "/api/deploy-orders/1/rollback", token, ""); code == http.StatusNotImplemented || code >= 500 {
		t.Fatalf("rollback 已点亮不应 501/5xx，实得 %d", code)
	}
}

// appendBytes 把 any 序列化为 JSON 字节（仅测试侧解码需要）。
func appendBytes(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("appendBytes: %v", err)
	}
	return b
}

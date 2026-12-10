// hosts_status_test.go —— hosts.status/last_probe_at 心跳派生 API 面单测。
// 直驱 handleListHosts / handleGetHost，钉住：
//
//	硬条件一：同一时刻列表与详情返回的 status 永不矛盾（且与响应内 agent 在线态同源一致）；
//	硬条件二：心跳超 90s（AgentOfflineAfterMs）自动转离线态，last_probe_at 停在最后心跳时刻（不假绿）；
//	硬条件三：无 agent / 在册未心跳 → unknown；last_probe_at 恒 null。
//	另钉：心跳到达后 status 跟随转在线、last_probe_at 回填=最近心跳时刻。
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// driveHostsRead 直驱主机读面 handler（列表/详情），不经路由中间件。
func driveHostsRead(t *testing.T, s *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, path, nil)
	if path == "/api/hosts/7" {
		c.Params = gin.Params{{Key: "id", Value: "7"}}
		s.handleGetHost(c)
	} else {
		s.handleListHosts(c)
	}
	return w
}

// mustHostOut 解响应 data（列表取首行，详情取对象）。
func mustHostOut(t *testing.T, w *httptest.ResponseRecorder, list bool) map[string]any {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
	}
	var body struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("解响应: %v", err)
	}
	var out map[string]any
	if list {
		var rows []map[string]any
		if err := json.Unmarshal(body.Data, &rows); err != nil {
			t.Fatalf("解列表: %v", err)
		}
		if len(rows) != 1 {
			t.Fatalf("夹具应恰 1 台主机, got %d", len(rows))
		}
		out = rows[0]
	} else {
		if err := json.Unmarshal(body.Data, &out); err != nil {
			t.Fatalf("解详情: %v", err)
		}
	}
	return out
}

func hostStatusOf(t *testing.T, out map[string]any) (string, any) {
	t.Helper()
	st, _ := out["status"].(string)
	return st, out["last_probe_at"]
}

// TestHostStatusHeartbeatDerivedAPI 三态全生命周期（无 agent → 在线 → 超阈离线 → 心跳恢复）。
func TestHostStatusHeartbeatDerivedAPI(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "hosts-status-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db}
	ts := nowMs()
	if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
		  VALUES(7,'-testbed','192.0.2.120',22,'unknown',1,?,?)`, ts, ts); err != nil {
		t.Fatalf("夹具: %v", err)
	}

	// ① 无 agent：列表与详情同刻一致 → unknown + last_probe_at null（硬条件三；禁涂绿）
	stList, lpaList := hostStatusOf(t, mustHostOut(t, driveHostsRead(t, s, "/api/hosts"), true))
	stDetail, lpaDetail := hostStatusOf(t, mustHostOut(t, driveHostsRead(t, s, "/api/hosts/7"), false))
	if stList != model.HostUnknown || stDetail != model.HostUnknown {
		t.Fatalf("无 agent 应 unknown: list=%s detail=%s", stList, stDetail)
	}
	if lpaList != nil || lpaDetail != nil {
		t.Fatalf("无 agent last_probe_at 应 null: list=%v detail=%v", lpaList, lpaDetail)
	}

	// ② agent 注册（注册即心跳）：阈值内 → reachable，last_probe_at=心跳时刻；与 agent 在线态一致（硬条件一）
	code := regCodeAPIHash(t, "code-")
	if _, err := db.IssueAgentRegistrationCode(7, code, "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue: %v", err)
	}
	seen := nowMs()
	if _, _, err := db.AgentRegister(code, "tok-", "mid-", "v0.1", "boot-", 0, 1, seen); err != nil {
		t.Fatalf("register: %v", err)
	}
	listOut := mustHostOut(t, driveHostsRead(t, s, "/api/hosts"), true)
	detailOut := mustHostOut(t, driveHostsRead(t, s, "/api/hosts/7"), false)
	stList, lpaList = hostStatusOf(t, listOut)
	stDetail, lpaDetail = hostStatusOf(t, detailOut)
	if stList != model.HostReachable || stDetail != model.HostReachable {
		t.Fatalf("阈值内心跳应 reachable: list=%s detail=%s", stList, stDetail)
	}
	if lpaList == nil || lpaDetail == nil || lpaList.(float64) != float64(seen) || lpaDetail.(float64) != float64(seen) {
		t.Fatalf("last_probe_at 应回填最近心跳时刻 %d: list=%v detail=%v", seen, lpaList, lpaDetail)
	}
	if ag, _ := listOut["agent"].(map[string]any); ag == nil || ag["status"] != model.AgentOnline {
		t.Fatalf("同响应 agent 徽标应 online（永不矛盾）, got %v", listOut["agent"])
	}

	// ③ 心跳超阈（回拨 120s > AgentOfflineAfterMs=90s）：读时派生按年龄现算自动翻离线，
	//     不依赖清扫作业（硬条件二）；last_probe_at 停在最后心跳时刻（不许假绿）
	stale := nowMs() - 120_000
	if _, err := db.Exec(`UPDATE agents SET last_seen_at=? WHERE host_id=7`, stale); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	listOut = mustHostOut(t, driveHostsRead(t, s, "/api/hosts"), true)
	detailOut = mustHostOut(t, driveHostsRead(t, s, "/api/hosts/7"), false)
	stList, lpaList = hostStatusOf(t, listOut)
	stDetail, lpaDetail = hostStatusOf(t, detailOut)
	if stList != model.HostUnreachable || stDetail != model.HostUnreachable {
		t.Fatalf("超阈值应 unreachable: list=%s detail=%s", stList, stDetail)
	}
	if lpaList == nil || lpaDetail == nil || lpaList.(float64) != float64(stale) || lpaDetail.(float64) != float64(stale) {
		t.Fatalf("last_probe_at 应停在最后心跳时刻 %d: list=%v detail=%v", stale, lpaList, lpaDetail)
	}
	if ag, _ := listOut["agent"].(map[string]any); ag == nil || ag["status"] != model.AgentOffline {
		t.Fatalf("同响应 agent 徽标应 offline（呈现兜底）, got %v", listOut["agent"])
	}

	// ④ 心跳到达：先离线 → 转在线（派生跟随），last_probe_at 更新为新心跳时刻
	rec := nowMs()
	meta := repo.AgentUplinkMeta{AgentID: 1, Seq: 1, SentAt: rec, BootID: "boot-", MachineID: "mid-", TsRecv: rec}
	if _, _, err := db.AgentHeartbeat(meta, repo.AgentSelfStats{}); err != nil {
		t.Fatalf("heartbeat: %v", err)
	}
	listOut = mustHostOut(t, driveHostsRead(t, s, "/api/hosts"), true)
	detailOut = mustHostOut(t, driveHostsRead(t, s, "/api/hosts/7"), false)
	stList, lpaList = hostStatusOf(t, listOut)
	stDetail, lpaDetail = hostStatusOf(t, detailOut)
	if stList != model.HostReachable || stDetail != model.HostReachable {
		t.Fatalf("心跳恢复后应转 online/reachable: list=%s detail=%s", stList, stDetail)
	}
	if lpaList == nil || lpaList.(float64) != float64(rec) {
		t.Fatalf("last_probe_at 应更新为新心跳时刻 %d, got %v", rec, lpaList)
	}
}

// regCodeAPIHash 测试用注册码哈希（sha256 hex——与 repo 层 regCodeHash / api 层 hashToken 同口径）。
func regCodeAPIHash(t *testing.T, code string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

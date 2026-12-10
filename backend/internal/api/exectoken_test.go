// exectoken_test.go —— 执行令牌仲裁面 API 单测（WP-10 缺口 A-4；直接驱动 handler 不经路由
// 中间件——认证闸语义归中间件层；callEndpointParams 复用 endpoints_test.go 同包夹具）。
// 覆盖：会话缺失 401 / viewer 写 403 / 非法 host_id 400 / 空原因 400 reason_required /
// 无牌接管 404 / admin 接管 200+审计 / admin 改道发牌 200 / agent 持牌改道 409 / 确认视图 200。
package api

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func execTokenAPIServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "exectoken-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db}
}

func (s *Server) seedTokenHost(t *testing.T, name string) int64 {
	t.Helper()
	id, err := s.DB.CreateHostWithAudit(repo.HostWriteParams{Name: name, MgmtIP: "192.0.2.121", SSHPort: 22, AgentExpected: 1},
		repo.AuditActor{Name: "exectoken-api-test"})
	if err != nil {
		t.Fatalf("建主机: %v", err)
	}
	return id
}

func tkHostParams(v int64) gin.Params {
	return gin.Params{{Key: "hostId", Value: tkFmtInt64(v)}}
}

func tkFmtInt64(v int64) string {
	if v == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

func TestHandleExecTokenTakeoverGates(t *testing.T) {
	s := execTokenAPIServer(t)
	hostID := s.seedTokenHost(t, "api-tk-host")
	p := tkHostParams(hostID)

	// 会话缺失 → 401
	if w := callEndpointParams(t, s, s.handleExecTokenTakeover, "", "POST", "/api/exec-tokens/x/takeover", `{"reason":"r"}`, p); w.Code != http.StatusUnauthorized {
		t.Fatalf("无会话应 401: %d", w.Code)
	}
	// viewer 写 → 403
	if w := callEndpointParams(t, s, s.handleExecTokenTakeover, model.RoleViewer, "POST", "/x", `{"reason":"r"}`, p); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d", w.Code)
	}
	// 非法 host_id → 400
	bad := gin.Params{{Key: "hostId", Value: "abc"}}
	if w := callEndpointParams(t, s, s.handleExecTokenTakeover, model.RoleAdmin, "POST", "/x", `{"reason":"r"}`, bad); w.Code != http.StatusBadRequest {
		t.Fatalf("非法 host_id 应 400: %d", w.Code)
	}
	// 空原因 → 400 reason_required
	if w := callEndpointParams(t, s, s.handleExecTokenTakeover, model.RoleAdmin, "POST", "/x", `{"reason":"  "}`, p); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "reason_required") {
		t.Fatalf("空原因应 400 reason_required: %d %s", w.Code, w.Body.String())
	}
	// 无牌 → 404 no_active_token
	if w := callEndpointParams(t, s, s.handleExecTokenTakeover, model.RoleAdmin, "POST", "/x", `{"reason":"接管演练"}`, p); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "no_active_token") {
		t.Fatalf("无牌应 404: %d %s", w.Code, w.Body.String())
	}
}

func TestHandleExecTokenTakeoverAndGrantLifecycle(t *testing.T) {
	s := execTokenAPIServer(t)
	hostID := s.seedTokenHost(t, "api-lc-host")
	p := tkHostParams(hostID)
	nowMs := time.Now().UTC().UnixMilli()

	// admin 改道发牌（无牌）→ 200 holder=ssh_fallback + 审计
	w := callEndpointParams(t, s, s.handleExecTokenGrantSSH, model.RoleAdmin, "POST", "/x", `{"reason":"agent 离线改道"}`, p)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"holder":"ssh_fallback"`) {
		t.Fatalf("改道发牌应 200: %d %s", w.Code, w.Body.String())
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='exec_token_grant_ssh' AND target_type='exec_token'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("改道审计应 1 行: n=%d err=%v", n, err)
	}

	// agent 牌在场 → 发牌 409；接管后 → 200 revoked + 审计
	o, created, err := s.DB.CreateAgentOrderRow(repo.NewAgentOrderIn{
		HostID: hostID, OrderType: model.AgentOrderProbeOnly, OrderSchema: model.AgentOrderSchemaV1,
		PlanHash: "sha256:api-lc", Steps: []byte(`[]`), IssuedAt: nowMs, ExpiresAt: nowMs + 3600_000,
		CreatedBy: "api-test", IdempotencyKey: "api-lc-k1",
	})
	if err != nil || !created {
		t.Fatalf("落单: %v %v", created, err)
	}
	if _, _, err := s.DB.IssueExecTokenForOrder(hostID, o.ID, nowMs, model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发 agent 牌: %v", err)
	}
	if w := callEndpointParams(t, s, s.handleExecTokenGrantSSH, model.RoleAdmin, "POST", "/x", `{"reason":"再改道"}`, p); w.Code != http.StatusConflict {
		t.Fatalf("agent 持牌改道应 409: %d %s", w.Code, w.Body.String())
	}
	w = callEndpointParams(t, s, s.handleExecTokenTakeover, model.RoleAdmin, "POST", "/x", `{"reason":"接管演练"}`, p)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"revoked":true`) {
		t.Fatalf("接管应 200 revoked: %d %s", w.Code, w.Body.String())
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='exec_token_force_takeover' AND target_type='exec_token'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("接管审计应 1 行: n=%d err=%v", n, err)
	}

	// 确认视图：viewer 可读，回执含 token 与 pending_orders 数组
	w = callEndpointParams(t, s, s.handleExecTokenView, model.RoleViewer, "GET", "/x", "", p)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"pending_orders":`) {
		t.Fatalf("视图应 200: %d %s", w.Code, w.Body.String())
	}
	// 接管后再改道发牌 → 新纪元（epoch 单调 +1 于每次发放兑现：首牌 e1 + agent 牌 e2 + 接管后救场牌 e3；
	// 接管自身不消费纪元——接管至再发放窗口无 active 牌，仲裁对全通道拒止）
	w = callEndpointParams(t, s, s.handleExecTokenGrantSSH, model.RoleAdmin, "POST", "/x", `{"reason":"接管后救场"}`, p)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"epoch":3`) {
		t.Fatalf("接管后发牌应 epoch=3: %d %s", w.Code, w.Body.String())
	}
}

package api

//  免登录高危口二次确认闸（复判 C.6 处置）端到端测试：经真实路由
// NewRouter 复演 2026-11-29 事故形态——免登录模式下裸 POST
// /api/hosts/batch-retire 直调。此前该调用以本机 admin 身份直接放行并
// 退役四台真机；现在必须被确认闸 403 拦下且留审计，带正确认码才放行。

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// seedGateAdmin 种一个 active admin（免登录模式的放行身份来源），并置主密钥
// 已初始化标记——首启闸（setupGate）两步全过才放行到访问控制链。
func seedGateAdmin(t *testing.T, s *Server) {
	t.Helper()
	const ts = 1700000000000
	if _, err := s.DB.Exec(`INSERT INTO users(username,password_hash,role,status,created_at,updated_at)
	   VALUES('admin','x',?,?,?,?)`, model.RoleAdmin, model.UserStatusActive, ts, ts); err != nil {
		t.Fatalf("种 admin: %v", err)
	}
	if err := s.DB.SetMetaKey(metaMasterKeyDone, "1"); err != nil {
		t.Fatalf("置主密钥标记: %v", err)
	}
}

// withDangerMode 临时切免登录+确认码两件全局开关，测试结束还原。
func withDangerMode(t *testing.T, disabled bool, code string) {
	t.Helper()
	oldD, oldC := AuthDisabled, DangerConfirmCode
	AuthDisabled, DangerConfirmCode = disabled, code
	t.Cleanup(func() { AuthDisabled, DangerConfirmCode = oldD, oldC })
}

func doReq(r http.Handler, method, target, body, code string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if code != "" {
		req.Header.Set(DangerConfirmHeader, code)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestIncidentPathBlocked(t *testing.T) {
	s := gateAPITestServer(t)
	seedGateAdmin(t, s)
	withDangerMode(t, true, "code-533")
	r := NewRouter(s)

	// 事故形态：裸 POST、无确认码 → 403 danger_confirm_required，且不落退役。
	w := doReq(r, http.MethodPost, "/api/hosts/batch-retire", `{"ids":[7]}`, "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "danger_confirm_required") {
		t.Fatalf("裸调用应被确认闸 403 拦下: %d %s", w.Code, w.Body.String())
	}
	var blocked int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`,
		model.AuditActionDangerBlocked).Scan(&blocked); err != nil || blocked != 1 {
		t.Fatalf("拦截应留审计 danger_confirm_blocked 一条: n=%d err=%v", blocked, err)
	}
	// 错码同样 403。
	w = doReq(r, http.MethodPost, "/api/hosts/batch-retire", `{"ids":[7]}`, "wrong")
	if w.Code != http.StatusForbidden {
		t.Fatalf("错码应 403: %d %s", w.Code, w.Body.String())
	}
	// 正确认码 → 闸放行（业务层对不存在主机逐件回失败、HTTP 200）。
	w = doReq(r, http.MethodPost, "/api/hosts/batch-retire", `{"ids":[7]}`, "code-533")
	if w.Code != http.StatusOK {
		t.Fatalf("正确认码应放行到业务层 200: %d %s", w.Code, w.Body.String())
	}
	// 读口不设闸：免登录下 GET 照常。
	w = doReq(r, http.MethodGet, "/api/hosts", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("读口不应被确认闸拦: %d %s", w.Code, w.Body.String())
	}
	// 其他高危面同样设闸（整群回滚抽查）。
	w = doReq(r, http.MethodPost, "/api/cluster-deploy-groups/15/rollback", `{}`, "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "danger_confirm_required") {
		t.Fatalf("整群回滚裸调用应被拦: %d %s", w.Code, w.Body.String())
	}
}

func TestUnsetCodeFailsClosed(t *testing.T) {
	s := gateAPITestServer(t)
	seedGateAdmin(t, s)
	withDangerMode(t, true, "")
	r := NewRouter(s)
	w := doReq(r, http.MethodPost, "/api/hosts/batch-retire", `{"ids":[7]}`, "anything")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "danger_code_unset") {
		t.Fatalf("未配置确认码应 fail-closed 403 danger_code_unset: %d %s", w.Code, w.Body.String())
	}
}

func TestSessionModeUnaffected(t *testing.T) {
	s := gateAPITestServer(t)
	seedGateAdmin(t, s)
	withDangerMode(t, false, "code-533")
	r := NewRouter(s)
	// 会话模式下确认闸不生效：无会话照旧 401（不是 403 danger_*）。
	w := doReq(r, http.MethodPost, "/api/hosts/batch-retire", `{"ids":[7]}`, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("会话模式无会话应 401: %d %s", w.Code, w.Body.String())
	}
}

// TestCreateOrderBypassClosed 老鲁复验补修：通用建单口的 uninstall/
// upgrade 型曾是等效绕行（免登录裸 POST 即可建卸载单）。现按型立闸：
// 裸调用 403＋审计；带码放行进业务层；install 型不拦。
func TestCreateOrderBypassClosed(t *testing.T) {
	withDangerMode(t, true, "code-535")
	s := gateAPITestServer(t)
	seedGateAdmin(t, s)
	r := NewRouter(s)
	countBlocked := func() int {
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='danger_confirm_blocked'`).Scan(&n); err != nil {
			t.Fatalf("查审计: %v", err)
		}
		return n
	}
	before := countBlocked()
	w := doReq(r, http.MethodPost, "/api/deploy-orders",
		`{"order_type":"uninstall","component_keys":["vmagent"],"host_ids":[999999]}`, "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "danger_confirm_required") {
		t.Fatalf("uninstall 裸建单应被确认闸 403: %d %s", w.Code, w.Body.String())
	}
	w = doReq(r, http.MethodPost, "/api/deploy-orders",
		`{"order_type":"upgrade","component_keys":["vmagent"],"host_ids":[999999]}`, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("upgrade 裸建单应被确认闸 403: %d %s", w.Code, w.Body.String())
	}
	if n := countBlocked(); n != before+2 {
		t.Fatalf("两次拦截应各落一条审计: before=%d now=%d", before, n)
	}
	// 带码：过闸进业务层（对不存在主机回业务错误，不许再是确认闸 403）。
	w = doReq(r, http.MethodPost, "/api/deploy-orders",
		`{"order_type":"uninstall","component_keys":["vmagent"],"host_ids":[999999]}`, "code-535")
	if w.Code == http.StatusForbidden && strings.Contains(w.Body.String(), "danger_") {
		t.Fatalf("带码应过闸: %d %s", w.Code, w.Body.String())
	}
	// install 型不在按型闸内（裸调用不被确认闸拦；业务层自理）。
	w = doReq(r, http.MethodPost, "/api/deploy-orders",
		`{"order_type":"install","component_keys":["vmagent"],"host_ids":[999999]}`, "")
	if w.Code == http.StatusForbidden && strings.Contains(w.Body.String(), "danger_") {
		t.Fatalf("install 型不应被确认闸拦: %d %s", w.Code, w.Body.String())
	}
	// 集群 upgrade 与 agent 发单口（路径闸新增面）：裸调用 403。
	w = doReq(r, http.MethodPost, "/api/cluster-deploy-groups/9/upgrade", `{"version":"1.157.0"}`, "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "danger_confirm_required") {
		t.Fatalf("集群 upgrade 裸调用应 403: %d %s", w.Code, w.Body.String())
	}
	w = doReq(r, http.MethodPost, "/api/agent-orders", `{"host_id":1,"order_type":"probe","steps":[]}`, "")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "danger_confirm_required") {
		t.Fatalf("agent 发单裸调用应 403: %d %s", w.Code, w.Body.String())
	}
}

func TestDangerPathSet(t *testing.T) {
	cases := []struct {
		method, path string
		want         bool
	}{
		{http.MethodPost, "/api/hosts/batch-retire", true},
		{http.MethodDelete, "/api/hosts/7", true},
		{http.MethodPost, "/api/component-instances/batch-retire", true},
		{http.MethodPost, "/api/deploy-orders/retire", true},
		{http.MethodPost, "/api/deploy-orders/9/rollback", true},
		{http.MethodPost, "/api/cluster-deploy-groups/9/rollback", true},
		{http.MethodPost, "/api/cluster-deploy-groups/9/upgrade-rollback", true},
		{http.MethodPost, "/api/cluster-deploy-groups/9/upgrade", true},
		{http.MethodPost, "/api/agent-orders", true},
		{http.MethodGet, "/api/agent-orders", false},
		{http.MethodPost, "/api/config-versions/9/rollback", true},
		{http.MethodPost, "/api/backups/9/restore", true},
		{http.MethodPost, "/api/backups/9/restore-on-boot", true},
		{http.MethodGet, "/api/hosts/batch-retire", false},
		{http.MethodGet, "/api/hosts/7", false},
		{http.MethodPut, "/api/hosts/7", false},
		{http.MethodPost, "/api/hosts", false},
		{http.MethodDelete, "/api/backup-restore/pending", false},
		{http.MethodPost, "/api/deploy-orders/9/resume", false},
		{http.MethodPost, "/api/deploy-orders", false},
	}
	for _, tc := range cases {
		if got := isDangerPath(tc.method, tc.path); got != tc.want {
			t.Errorf("isDangerPath(%s %s)=%v 期望 %v", tc.method, tc.path, got, tc.want)
		}
	}
}

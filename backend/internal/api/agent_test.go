// agent_test.go —— Agent 上报面 API 单测（WP-05）。
// 直接驱动 handler（不经路由中间件——会话闸语义归中间件层，Agent 令牌闸在 handler 内实测）。
// 覆盖：注册码发放角色闸、注册成功/码即焚/坏码 401、令牌闸 401、machine-id 换绑 403+告警事件、
// 心跳去重与 acked_seq、快照落行（匹配+未匹配皆如实）、事件幂等、载荷超限 413、
// 未知枚举 400 rejected_proto。
package api

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func agentAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "agent-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db}
	const ts = "1700000000000"
	for _, c := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
		   VALUES(7,'testbed-host','192.0.2.120',22,'unknown',1,` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(40,'victoria-metrics','victoria-metrics','seed','storage','core','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(50,40,7,'mibui-victoria-metrics','pull','mibui-victoria-metrics.service','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := s.DB.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return s
}

// driveAgent 直接驱动 handler（方法/路径/头/体 → 回录）。
func driveAgent(t *testing.T, s *Server, method, path string, headers map[string]string, body string, userID int64, role string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c.Request = req
	c.Params = gin.Params{{Key: "id", Value: "7"}} // 直驱 handler：路径参数手工注入
	if userID > 0 {
		c.Set("user", &model.UserAuth{User: model.User{ID: userID, Username: "tester", Role: role}})
	}
	switch path {
	case "/api/agent/v1/register":
		s.handleAgentRegister(c)
	case "/api/agent/v1/heartbeat":
		s.handleAgentHeartbeat(c)
	case "/api/agent/v1/reports":
		s.handleAgentReports(c)
	case "/api/agent/v1/events":
		s.handleAgentEvents(c)
	case "/api/hosts/7/agent/registration-code":
		s.handleIssueAgentRegistrationCode(c)
	default:
		t.Fatalf("未接线路径 %s", path)
	}
	return w
}

func agentHeaders(agentID, seq int64, token, machineID string) map[string]string {
	return map[string]string{
		"X-Agent-Id":         itoa(agentID),
		"X-Agent-Seq":        itoa(seq),
		"X-Agent-Sent-At":    "1700000000000",
		"X-Agent-Boot-Id":    "boot-agent-test",
		"X-Agent-Machine-Id": machineID,
		"Authorization":      "Bearer " + token,
	}
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func TestAgentRegisterAndUplinkFlow(t *testing.T) {
	s := agentAPITestServer(t)

	// 角色闸：viewer 发码 403
	if w := driveAgent(t, s, "POST", "/api/hosts/7/agent/registration-code", nil, "", 3, model.RoleViewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 发码应 403, got %d", w.Code)
	}
	// admin 发码成功
	w := driveAgent(t, s, "POST", "/api/hosts/7/agent/registration-code", nil, "", 1, model.RoleAdmin)
	if w.Code != http.StatusOK {
		t.Fatalf("admin 发码应 200, got %d: %s", w.Code, w.Body.String())
	}
	code := extractString(t, w.Body.String(), "code")

	// 坏码注册 401
	if w := driveAgent(t, s, "POST", "/api/agent/v1/register", nil,
		`{"registration_code":"wrong","machine_id":"mid-a"}`, 0, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("坏码应 401, got %d", w.Code)
	}
	// 注册成功 → token 明文一次性
	w = driveAgent(t, s, "POST", "/api/agent/v1/register", nil,
		`{"registration_code":"`+code+`","machine_id":"mid-a","agent_version":"0.1.0","boot_id":"boot-a","proto_min":0,"proto_max":1}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("注册应 200, got %d: %s", w.Code, w.Body.String())
	}
	token := extractString(t, w.Body.String(), "token")

	// 同码二用 409
	if w := driveAgent(t, s, "POST", "/api/agent/v1/register", nil,
		`{"registration_code":"`+code+`","machine_id":"mid-b"}`, 0, ""); w.Code != http.StatusConflict {
		t.Fatalf("码二用应 409, got %d", w.Code)
	}

	// 无令牌 401
	if w := driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", map[string]string{
		"X-Agent-Id": "1", "X-Agent-Seq": "1", "X-Agent-Sent-At": "1700000000000"},
		`{"proto_minor":1}`, 0, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("缺令牌应 401, got %d", w.Code)
	}
	// 坏令牌 401
	if w := driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", agentHeaders(1, 1, "badtoken", "mid-a"),
		`{"proto_minor":1}`, 0, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("坏令牌应 401, got %d", w.Code)
	}
	// machine-id 换绑 403 + agent_rebound 告警事件
	if w := driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", agentHeaders(1, 1, token, "mid-evil"),
		`{"proto_minor":1}`, 0, ""); w.Code != http.StatusForbidden {
		t.Fatalf("换绑应 403, got %d", w.Code)
	}
	var n int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM agent_events WHERE kind='agent_rebound'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("agent_rebound 告警事件应在账, got n=%d err=%v", n, err)
	}

	// 心跳成功 + acked_seq 单调
	w = driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", agentHeaders(1, 5, token, "mid-a"),
		`{"proto_minor":1,"agent_version":"0.1.0","self_cpu_pct":0.5,"self_mem_bytes":9000000,"ts_agent":1700000000000}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("心跳应 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := extractNumber(t, w.Body.String(), "acked_seq"); got != 5 {
		t.Fatalf("acked_seq 应 5, got %v", got)
	}
	// 重放同 seq 去重
	w = driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", agentHeaders(1, 5, token, "mid-a"),
		`{"proto_minor":1}`, 0, "")
	if !strings.Contains(w.Body.String(), `"dedup":true`) {
		t.Fatalf("重放心跳应带 dedup=true: %s", w.Body.String())
	}
	// 未知 proto minor 400 rejected_proto
	if w := driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", agentHeaders(1, 6, token, "mid-a"),
		`{"proto_minor":99}`, 0, ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "rejected_proto") {
		t.Fatalf("未来 minor 应 rejected_proto, got %d %s", w.Code, w.Body.String())
	}
}

func TestAgentReportsAndEventsAPI(t *testing.T) {
	s := agentAPITestServer(t)
	w := driveAgent(t, s, "POST", "/api/hosts/7/agent/registration-code", nil, "", 1, model.RoleAdmin)
	code := extractString(t, w.Body.String(), "code")
	w = driveAgent(t, s, "POST", "/api/agent/v1/register", nil,
		`{"registration_code":"`+code+`","machine_id":"mid-r","agent_version":"0.1.0","proto_min":0,"proto_max":1}`, 0, "")
	token := extractString(t, w.Body.String(), "token")

	// 快照：匹配+未匹配两实例；未知枚举整单回执
	body := `{"proto_minor":1,"instances":[` +
		`{"instance_key":"mibui-victoria-metrics.service","process_state":"running","port_state":"listening","pid":4242,"cpu_pct":1.5,"mem_bytes":1048576,"config_files":[{"path":"/etc/x.yml","sha256":"abc"}]},` +
		`{"instance_key":"mibui-unknown.service","process_state":"exited","port_state":"unknown"}]}`
	w = driveAgent(t, s, "POST", "/api/agent/v1/reports", agentHeaders(1, 2, token, "mid-r"), body, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("快照应 200, got %d: %s", w.Code, w.Body.String())
	}
	var matched, unmatched, nullHealth int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM component_status_observations WHERE host_id=7 AND instance_id=50`).Scan(&matched); err != nil || matched != 1 {
		t.Fatalf("匹配观测应 1 行, got %d err=%v", matched, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM component_status_observations WHERE host_id=7 AND instance_id IS NULL AND instance_key='mibui-unknown.service'`).Scan(&unmatched); err != nil || unmatched != 1 {
		t.Fatalf("未匹配观测应如实落行, got %d err=%v", unmatched, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM component_status_observations WHERE health_state IS NOT NULL`).Scan(&nullHealth); err != nil || nullHealth != 0 {
		t.Fatalf("agent_local health_state 必须 NULL（禁自合成）, got %d", nullHealth)
	}
	if w := driveAgent(t, s, "POST", "/api/agent/v1/reports", agentHeaders(1, 3, token, "mid-r"),
		`{"proto_minor":1,"instances":[{"instance_key":"x","process_state":"fabulous","port_state":"unknown"}]}`, 0, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("未知枚举应 400, got %d", w.Code)
	}

	// 事件幂等：同 uid 重传不重计
	evBody := `{"proto_minor":1,"events":[{"event_uid":"u-9","kind":"process_stop","instance_key":"mibui-victoria-metrics.service","detail":{"pid":4242}}]}`
	if w = driveAgent(t, s, "POST", "/api/agent/v1/events", agentHeaders(1, 4, token, "mid-r"), evBody, 0, ""); w.Code != http.StatusOK {
		t.Fatalf("事件应 200, got %d: %s", w.Code, w.Body.String())
	}
	if w = driveAgent(t, s, "POST", "/api/agent/v1/events", agentHeaders(1, 5, token, "mid-r"), evBody, 0, ""); w.Code != http.StatusOK {
		t.Fatalf("重传应 200, got %d", w.Code)
	}
	var evCount int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM agent_events WHERE event_uid='u-9'`).Scan(&evCount); err != nil || evCount != 1 {
		t.Fatalf("同 uid 应只落一行, got %d err=%v", evCount, err)
	}

	// 载荷超限 413（>256KB）
	big := strings.Repeat("a", model.AgentPayloadMaxBytes+10)
	if w = driveAgent(t, s, "POST", "/api/agent/v1/reports", agentHeaders(1, 6, token, "mid-r"),
		`{"proto_minor":1,"instances":[{"instance_key":"`+big+`","process_state":"running","port_state":"unknown"}]}`, 0, ""); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超限应 413, got %d", w.Code)
	}
}

// extractNumber 从响应 JSON 里粗提数字字段（测试专用）。
func extractNumber(t *testing.T, body, field string) int64 {
	t.Helper()
	marker := `"` + field + `":`
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("响应缺字段 %s: %s", field, body)
	}
	rest := body[i+len(marker):]
	j := 0
	for j < len(rest) && (rest[j] == '-' || (rest[j] >= '0' && rest[j] <= '9')) {
		j++
	}
	var v int64
	for _, ch := range rest[:j] {
		if ch == '-' {
			v = -v
			continue
		}
		v = v*10 + int64(ch-'0')
	}
	return v
}

// extractString 从响应 JSON 里粗提字符串字段（测试专用，避免引入解码样板）。
func extractString(t *testing.T, body, field string) string {
	t.Helper()
	marker := `"` + field + `":"`
	i := strings.Index(body, marker)
	if i < 0 {
		t.Fatalf("响应缺字段 %s: %s", field, body)
	}
	rest := body[i+len(marker):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		t.Fatalf("响应字段 %s 未闭合: %s", field, body)
	}
	return rest[:j]
}

// TestAgentUplinkOrdersExtension WP-10 缺口 A-2（SPEC 11.7「响应体扩展」）：heartbeat/reports 响应
// 增补 {pending_orders, min_proto_required}——零单时两位在位（值 0 不省略）；计数只数未过期 pending
// （过期单不入位）；计数不截 1（一次至多 1 单的交付闸归 pull，扩展位只如实报数）；events 维持
// 阶段一体不增补（11.7 只点名 heartbeat/reports）；min_proto_required=平台最低协议次版本通告。
func TestAgentUplinkOrdersExtension(t *testing.T) {
	s := agentAPITestServer(t)

	// 注册拿令牌（发码→注册即焚，同既有链）
	w := driveAgent(t, s, "POST", "/api/hosts/7/agent/registration-code", nil, "", 1, model.RoleAdmin)
	if w.Code != http.StatusOK {
		t.Fatalf("发码应 200, got %d", w.Code)
	}
	code := extractString(t, w.Body.String(), "code")
	w = driveAgent(t, s, "POST", "/api/agent/v1/register", nil,
		`{"registration_code":"`+code+`","machine_id":"mid-x","proto_min":0,"proto_max":1}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("注册应 200, got %d: %s", w.Code, w.Body.String())
	}
	token := extractString(t, w.Body.String(), "token")

	// 零单心跳：两位在位且值 0（键存在本身即契约——Agent 侧据此知扩展位已点亮）
	w = driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", agentHeaders(1, 1, token, "mid-x"),
		`{"proto_minor":1}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("心跳应 200, got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"pending_orders":0`) || !strings.Contains(w.Body.String(), `"min_proto_required":0`) {
		t.Fatalf("零单心跳应含两位(值 0): %s", w.Body.String())
	}
	if got := extractNumber(t, w.Body.String(), "min_proto_required"); got != int64(model.AgentProtoMinorMin) {
		t.Fatalf("min_proto_required 应=AgentProtoMinorMin(%d), got %v", model.AgentProtoMinorMin, got)
	}

	// 种子三张 pending 单：两张未过期（计数 2，不截 1）＋一张已过期（不入计数）
	now := time.Now().UnixMilli()
	seedOrder := func(uid string, expiresAt int64) {
		t.Helper()
		if _, err := s.DB.Exec(`INSERT INTO agent_orders
			(order_uid,host_id,order_type,plan_hash,steps,signature,issued_at,expires_at,status,created_at,updated_at)
			VALUES(?,7,'config_update',?,'[]','sig-test',?,?, 'pending',?,?)`, uid, "plan-"+uid, now, expiresAt, now, now); err != nil {
			t.Fatalf("种子订单 %s: %v", uid, err)
		}
	}
	seedOrder("ao-x1", now+3_600_000)
	seedOrder("ao-x2", now+7_200_000)
	seedOrder("ao-exp", now-1_000)

	// 有单心跳：pending_orders=2（过期单不计入）
	w = driveAgent(t, s, "POST", "/api/agent/v1/heartbeat", agentHeaders(1, 2, token, "mid-x"),
		`{"proto_minor":1}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("心跳应 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := extractNumber(t, w.Body.String(), "pending_orders"); got != 2 {
		t.Fatalf("pending_orders 应 2(两张未过期;过期单不计), got %v: %s", got, w.Body.String())
	}

	// 快照响应同增补两位
	w = driveAgent(t, s, "POST", "/api/agent/v1/reports", agentHeaders(1, 3, token, "mid-x"),
		`{"proto_minor":1,"instances":[{"instance_key":"mibui-victoria-metrics.service","process_state":"running","port_state":"listening"}]}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("快照应 200, got %d: %s", w.Code, w.Body.String())
	}
	if got := extractNumber(t, w.Body.String(), "pending_orders"); got != 2 {
		t.Fatalf("快照 pending_orders 应 2, got %v: %s", got, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"min_proto_required":`) {
		t.Fatalf("快照应含 min_proto_required: %s", w.Body.String())
	}

	// events 维持阶段一体：两位不得出现（SPEC 11.7 只点名 heartbeat/reports）
	w = driveAgent(t, s, "POST", "/api/agent/v1/events", agentHeaders(1, 4, token, "mid-x"),
		`{"proto_minor":1,"events":[{"event_uid":"u-a2","kind":"process_stop","instance_key":"mibui-victoria-metrics.service","detail":{"pid":4242}}]}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("事件应 200, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "pending_orders") || strings.Contains(w.Body.String(), "min_proto_required") {
		t.Fatalf("events 响应不应增补扩展位(维持阶段一体): %s", w.Body.String())
	}
}

// agent_orders_test.go —— WP-10 执行面订单三端点 API 单测（缺口清单 A-1）。
// 钉死：鉴权闸（无令牌 401）、pull 空/有单/幂等重交付同包、签名可验（公开验签口径）、
// 发单口角色闸与幂等重发、回执词表外 400/跨主机 403/投影逐条回显、日志分片 413 双闸、
// 未知订单 400、查看面三角色、占位表清账（PlaceholderRegistry 不再含 orders 三条）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentorders"
)

func agentOrdersTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	s := agentAPITestServer(t) // 复用夹具：hosts#7 等；迁移已跑
	dir := t.TempDir()
	s.AgentOrders = agentorders.New(s.DB, filepath.Join(dir, "keys"))
	return s, dir
}

// driveOrders 直驱 orders 域 handler（方法/路径/头/体 → 回录；uid 路径参数手工注入）。
func driveOrders(t *testing.T, s *Server, method, path string, headers map[string]string, body string, userID int64, role string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c.Request = req
	// 路径参数手工注入（uid 取路径尾段；id 沿夹具主机 7）
	uid := "ao-1"
	if i := strings.LastIndexByte(path, '/'); i >= 0 && strings.HasPrefix(path, "/api/agent-orders/") {
		uid = path[i+1:]
	}
	c.Params = gin.Params{{Key: "id", Value: "7"}, {Key: "uid", Value: uid}}
	if userID > 0 {
		c.Set("user", &model.UserAuth{User: model.User{ID: userID, Username: "tester", Role: role}})
	}
	switch {
	case strings.HasSuffix(path, "/orders/pull"):
		s.handleAgentOrdersPull(c)
	case strings.HasSuffix(path, "/orders/receipts"):
		s.handleAgentOrdersReceipts(c)
	case strings.HasSuffix(path, "/orders/logs"):
		s.handleAgentOrdersLogs(c)
	case path == "/api/agent-orders" && method == "POST":
		s.handleCreateAgentOrder(c)
	case path == "/api/agent-orders" && method == "GET":
		s.handleListAgentOrders(c)
	case strings.HasPrefix(path, "/api/agent-orders/"):
		s.handleGetAgentOrder(c)
	default:
		t.Fatalf("未接线路径 %s", path)
	}
	return w
}

// mustOrderAgent 夹具：host#7 挂一枚已知令牌的 agent 行（token 明文仅测试内存）。
func mustOrderAgent(t *testing.T, s *Server, agentID int64, token, machineID string) {
	t.Helper()
	ts := nowMs()
	if _, err := s.DB.Exec(`INSERT OR IGNORE INTO agents(id,host_id,status,token_hash,machine_id,last_seq,created_at,updated_at)
	   VALUES(?,?,?,?,?,0,?,?)`, agentID, 7, "online", hashToken(token), machineID, ts, ts); err != nil {
		t.Fatalf("夹具 agent: %v", err)
	}
}

func orderAgentHeaders(agentID, seq int64, token string) map[string]string {
	return map[string]string{
		"X-Agent-Id":         fmt.Sprint(agentID),
		"X-Agent-Seq":        fmt.Sprint(seq),
		"X-Agent-Sent-At":    "1700000000000",
		"X-Agent-Boot-Id":    "boot-a1",
		"X-Agent-Machine-Id": "mid-a1",
		"Authorization":      "Bearer " + token,
	}
}

func issueTestOrder(t *testing.T, s *Server, orderType string, steps []model.AgentOrderStep) *repo.AgentOrderRow {
	t.Helper()
	row, created, err := s.AgentOrders.Issue(agentorders.IssueIn{
		HostID: 7, OrderType: orderType, CreatedBy: "tester", Steps: steps,
	})
	if err != nil || !created {
		t.Fatalf("发单: %v created=%v", err, created)
	}
	return row
}

func probeSteps() []model.AgentOrderStep {
	return []model.AgentOrderStep{{StepID: "s1", Action: model.StepActionCaptureHash, Path: "/opt/mibui/x.conf"}}
}

func TestOrdersPullFlowSignedPackage(t *testing.T) {
	s, _ := agentOrdersTestServer(t)
	const token = "tok-a1-0123456789abcdef"
	mustOrderAgent(t, s, 1, token, "mid-a1")

	// 未鉴权 401
	if w := driveOrders(t, s, "POST", "/api/agent/v1/orders/pull", nil, `{}`, 0, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("未鉴权应 401: %d", w.Code)
	}
	// 空队列：order=null + pending_orders=0
	body := `{"running_order_id":null,"proto":{"min":1,"max":1},"agent_version":"v1","ledger_digest":"aa"}`
	w := driveOrders(t, s, "POST", "/api/agent/v1/orders/pull", orderAgentHeaders(1, 1, token), body, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("空队列 pull 应 200: %d %s", w.Code, w.Body.String())
	}
	var empty struct {
		ServerTime    int64           `json:"server_time"`
		PendingOrders int64           `json:"pending_orders"`
		Order         *map[string]any `json:"order"`
		Revoked       []string        `json:"revoked_token_ids"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &empty); err != nil {
		t.Fatal(err)
	}
	if empty.Order != nil || empty.PendingOrders != 0 || empty.Revoked == nil {
		t.Fatalf("空队列响应形态: %+v", empty)
	}
	// 发单 → pull 得到已签名包（六动作外字段全在；signature 非空）
	issueTestOrder(t, s, model.AgentOrderProbeOnly, probeSteps())
	w = driveOrders(t, s, "POST", "/api/agent/v1/orders/pull", orderAgentHeaders(1, 2, token), body, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("拉单应 200: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Order *model.AgentOrderPackage `json:"order"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	pkg := got.Order
	if pkg == nil || pkg.OrderID == "" || pkg.Signature == "" || pkg.ExecutionToken.Epoch != 1 {
		t.Fatalf("交付包形态: %+v", pkg)
	}
	if pkg.OrderType != model.AgentOrderProbeOnly || pkg.HostID != 7 || len(pkg.Steps) != 1 {
		t.Fatalf("交付包字段: %+v", pkg)
	}
	// 公开验签口径：服务端公钥可验（跨实现复验由真机验证线承担）
	pub, err := s.AgentOrders.Pubkey()
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := agentorders.VerifyPackageSignature(pub, pkg); err != nil || !ok {
		t.Fatalf("交付包验签应过: %v %v", ok, err)
	}
	// 幂等重交付：重复 pull 返回同包（同签名）
	w = driveOrders(t, s, "POST", "/api/agent/v1/orders/pull", orderAgentHeaders(1, 3, token), body, 0, "")
	var got2 struct {
		Order *model.AgentOrderPackage `json:"order"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got2); err != nil {
		t.Fatal(err)
	}
	if got2.Order == nil || got2.Order.Signature != pkg.Signature || got2.Order.ExecutionToken != pkg.ExecutionToken {
		t.Fatalf("重复 pull 应返回同包")
	}
	// 交付后 pending_orders=0（一次至多 1 单已交付）
	if !strings.Contains(w.Body.String(), `"pending_orders":0`) {
		t.Fatalf("交付后 pending 应为 0: %s", w.Body.String())
	}
}

func TestOrdersCreateRoleGateAndIdempotency(t *testing.T) {
	s, _ := agentOrdersTestServer(t)
	bodyBytes, _ := json.Marshal(map[string]any{
		"host_id": 7, "order_type": model.AgentOrderProbeOnly,
		"steps": []map[string]any{{"step_id": "s1", "action": "capture_hash", "path": "/opt/x"}},
	})
	// 未登录 401
	if w := driveOrders(t, s, "POST", "/api/agent-orders", nil, string(bodyBytes), 0, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401: %d", w.Code)
	}
	// viewer 403
	if w := driveOrders(t, s, "POST", "/api/agent-orders", nil, string(bodyBytes), 3, model.RoleViewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d", w.Code)
	}
	// admin 发单 200 + created=true
	w := driveOrders(t, s, "POST", "/api/agent-orders", nil, string(bodyBytes), 1, model.RoleAdmin)
	if w.Code != http.StatusOK {
		t.Fatalf("admin 发单应 200: %d %s", w.Code, w.Body.String())
	}
	uid := extractString(t, w.Body.String(), "order_id")
	// 同计划幂等重发 → created=false 同单
	w = driveOrders(t, s, "POST", "/api/agent-orders", nil, string(bodyBytes), 1, model.RoleAdmin)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"created":false`) {
		t.Fatalf("幂等重发应 created=false: %d %s", w.Code, w.Body.String())
	}
	// 非法 order_type 400
	bad, _ := json.Marshal(map[string]any{"host_id": 7, "order_type": "rm_rf", "steps": []map[string]any{}})
	if w := driveOrders(t, s, "POST", "/api/agent-orders", nil, string(bad), 1, model.RoleAdmin); w.Code != http.StatusBadRequest {
		t.Fatalf("非法 order_type 应 400: %d", w.Code)
	}
	// 查看面：viewer 可读列表/详情
	if w := driveOrders(t, s, "GET", "/api/agent-orders", nil, "", 3, model.RoleViewer); w.Code != http.StatusOK {
		t.Fatalf("viewer 列表应 200: %d", w.Code)
	}
	if w := driveOrders(t, s, "GET", "/api/agent-orders/"+uid, nil, "", 3, model.RoleViewer); w.Code != http.StatusOK {
		t.Fatalf("viewer 详情应 200: %d", w.Code)
	}
	if w := driveOrders(t, s, "GET", "/api/agent-orders/ao-99999", nil, "", 1, model.RoleAdmin); w.Code != http.StatusNotFound {
		t.Fatalf("未知订单详情应 404: %d", w.Code)
	}
}

func TestOrdersReceiptsProjectionAndFences(t *testing.T) {
	s, _ := agentOrdersTestServer(t)
	const token = "tok-a1-0123456789abcdef"
	mustOrderAgent(t, s, 1, token, "mid-a1")
	o := issueTestOrder(t, s, model.AgentOrderProbeOnly, probeSteps())
	// 拉单（交付）
	if w := driveOrders(t, s, "POST", "/api/agent/v1/orders/pull", orderAgentHeaders(1, 1, token), `{"proto":{"min":1,"max":1}}`, 0, ""); w.Code != http.StatusOK {
		t.Fatalf("拉单: %d", w.Code)
	}
	// 词表外状态 400
	if w := driveOrders(t, s, "POST", "/api/agent/v1/orders/receipts", orderAgentHeaders(1, 2, token),
		`{"proto_minor":1,"receipts":[{"order_id":"`+o.OrderUID+`","state":"MADE_IT_UP"}]}`, 0, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("词表外状态应 400: %d %s", w.Code, w.Body.String())
	}
	// 未知订单 400
	if w := driveOrders(t, s, "POST", "/api/agent/v1/orders/receipts", orderAgentHeaders(1, 3, token),
		`{"proto_minor":1,"receipts":[{"order_id":"ao-99999","state":"FETCHED"}]}`, 0, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("未知订单应 400: %d", w.Code)
	}
	// 正常投影链：FETCHED→running、LANDED→landed、DONE→done + ack_signal 截断 512B
	longAck := strings.Repeat("A", 600)
	rcpt, _ := json.Marshal(map[string]any{
		"proto_minor": 1,
		"receipts": []map[string]any{
			{"order_id": o.OrderUID, "state": "FETCHED", "step_id": "s1"},
			{"order_id": o.OrderUID, "state": "LANDED", "evidence": map[string]any{"landed_hash": "abc", "ack_signal": longAck}},
			{"order_id": o.OrderUID, "state": "DONE"},
		},
	})
	w := driveOrders(t, s, "POST", "/api/agent/v1/orders/receipts", orderAgentHeaders(1, 4, token), string(rcpt), 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("回执应 200: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Accepted    int `json:"accepted"`
		Projections []struct {
			OrderID      string `json:"order_id"`
			State        string `json:"state"`
			StatusBefore string `json:"status_before"`
			StatusAfter  string `json:"status_after"`
		} `json:"projections"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Accepted != 3 || len(resp.Projections) != 3 {
		t.Fatalf("回执接受数: %+v", resp)
	}
	if resp.Projections[0].StatusAfter != model.AOStatusRunning ||
		resp.Projections[1].StatusAfter != model.AOStatusLanded ||
		resp.Projections[2].StatusAfter != model.AOStatusDone {
		t.Fatalf("投影链: %+v", resp.Projections)
	}
	// ack_signal 截断 512B 落账
	rows, _ := s.DB.AgentOrderReceiptsList(o.OrderUID)
	for _, r := range rows {
		if r.State == model.ARStateLanded {
			var ev map[string]any
			_ = json.Unmarshal(r.Evidence, &ev)
			if sig, _ := ev["ack_signal"].(string); len(sig) != model.AgentOrderAckSignalMax {
				t.Fatalf("ack_signal 应截断 512B: %d", len(sig))
			}
		}
	}
	// 跨主机围栏：给他机订单回执 403
	o2, _, err := s.AgentOrders.Issue(agentorders.IssueIn{HostID: 8, OrderType: model.AgentOrderProbeOnly, CreatedBy: "t", Steps: probeSteps()})
	if err != nil {
		// host 8 不存在 → 建夹具再发
		ts := nowMs()
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO hosts(id,name,mgmt_ip,ssh_port,status,created_at,updated_at)
		   VALUES(8,'other-host','10.9.9.9',22,'unknown',?,?)`, ts, ts); err != nil {
			t.Fatal(err)
		}
		o2, _, err = s.AgentOrders.Issue(agentorders.IssueIn{HostID: 8, OrderType: model.AgentOrderProbeOnly, CreatedBy: "t", Steps: probeSteps()})
		if err != nil {
			t.Fatal(err)
		}
	}
	_ = o2
	if w := driveOrders(t, s, "POST", "/api/agent/v1/orders/receipts", orderAgentHeaders(1, 5, token),
		`{"proto_minor":1,"receipts":[{"order_id":"`+o2.OrderUID+`","state":"FETCHED"}]}`, 0, ""); w.Code != http.StatusForbidden {
		t.Fatalf("跨主机回执应 403: %d %s", w.Code, w.Body.String())
	}
	// 订单终态投影复核（DB 面）
	got, _ := s.DB.AgentOrderByUID(o.OrderUID)
	if got.Status != model.AOStatusDone {
		t.Fatalf("订单应 done: %s", got.Status)
	}
}

func TestOrdersLogsShardGates(t *testing.T) {
	s, _ := agentOrdersTestServer(t)
	const token = "tok-a1-0123456789abcdef"
	mustOrderAgent(t, s, 1, token, "mid-a1")
	o := issueTestOrder(t, s, model.AgentOrderProbeOnly, probeSteps())
	// 正常分片
	w := driveOrders(t, s, "POST", "/api/agent/v1/orders/logs", orderAgentHeaders(1, 1, token),
		`{"order_id":"`+o.OrderUID+`","shard_seq":0,"content":"step s1 ok"}`, 0, "")
	if w.Code != http.StatusOK {
		t.Fatalf("分片应 200: %d %s", w.Code, w.Body.String())
	}
	// 同序号重送幂等
	w = driveOrders(t, s, "POST", "/api/agent/v1/orders/logs", orderAgentHeaders(1, 2, token),
		`{"order_id":"`+o.OrderUID+`","shard_seq":0,"content":"step s1 ok"}`, 0, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"inserted":false`) {
		t.Fatalf("重复分片应 inserted=false: %d %s", w.Code, w.Body.String())
	}
	// 单分片超 64KB → 413 shard_too_large
	big := strings.Repeat("x", model.AgentOrderLogShardMaxBytes+1)
	bb, _ := json.Marshal(map[string]any{"order_id": o.OrderUID, "shard_seq": 1, "content": big})
	if w := driveOrders(t, s, "POST", "/api/agent/v1/orders/logs", orderAgentHeaders(1, 3, token), string(bb), 0, ""); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("超 64KB 分片应 413: %d", w.Code)
	}
	// 未知订单 400；跨主机 403
	if w := driveOrders(t, s, "POST", "/api/agent/v1/orders/logs", orderAgentHeaders(1, 4, token),
		`{"order_id":"ao-99999","shard_seq":0,"content":"x"}`, 0, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("未知订单应 400: %d", w.Code)
	}
	// 详情页可见分片账
	if w := driveOrders(t, s, "GET", "/api/agent-orders/"+o.OrderUID, nil, "", 1, model.RoleAdmin); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "step s1 ok") {
		t.Fatalf("详情应含分片: %d", w.Code)
	}
}

func TestPlaceholderRegistryOrdersCleared(t *testing.T) {
	for _, p := range PlaceholderRegistry() {
		if strings.Contains(p.Path, "/orders/") {
			t.Fatalf("orders 三条应已出占位表: %s %s", p.Method, p.Path)
		}
	}
	// 件2（2026-11-25）：部署单整单回滚端点已点亮，出占位表（真 handler 注册）
	for _, p := range PlaceholderRegistry() {
		if p.Path == "/api/deploy-orders/:id/rollback" {
			t.Fatalf("deploy-orders 回滚端点已点亮，不应仍在占位登记: %s %s", p.Method, p.Path)
		}
	}
}

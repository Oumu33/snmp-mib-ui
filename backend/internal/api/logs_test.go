// logs_test.go —— 原生日志检索 L1 单测（返工书 6，task-fix-placeholders）。
// 覆盖：三源投影（platform/deploy/task）/ 关键字 AND / 级别该级及以上 / 时间窗 /
// 游标分页 keyset（禁 offset：翻页不重不漏）/ sources 过滤 / 非法 cursor 400 / viewer 可读。
// 直接驱动 handler；部署/任务数据用最小 SQL 造数（真实 schema 事实源）。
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

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func logsTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db}
}

func callLogsAPI(t *testing.T, s *Server, role, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/logs/search", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	s.handleLogsSearch(c)
	return w
}

// seedLogs 三源造数：platform 3 行 / deploy 订单 1 单 3 步（1 败 1 跳 1 成）/ task 事件 2+终态 1。
func seedLogs(t *testing.T, s *Server, base int64) {
	t.Helper()
	if err := s.DB.InsertPlatformLogsBatch([]repo.PlatformLogIn{
		{TS: base + 100, Level: "info", Source: "http", Message: "HTTP GET /api/hosts → 200", RequestID: "req-a"},
		{TS: base + 200, Level: "warn", Source: "http", Message: "HTTP POST /api/deploy-orders → 422", RequestID: "req-b"},
		{TS: base + 300, Level: "error", Source: "app", Message: "平台启动异常示例：数据库打开失败", RequestID: ""},
	}); err != nil {
		t.Fatalf("platform 造数: %v", err)
	}
	steps := model.OrderSteps{Hosts: []model.HostRun{{
		HostID: 7, HostName: "rhel-01", MgmtIP: "192.0.2.120", Status: "failed",
		Steps: []model.OrderStep{
			{Seq: 1, Stage: "preflight", Action: "预检", Status: "succeeded", StartedAt: ptrMs(base + 400), FinishedAt: ptrMs(base + 410)},
			{Seq: 2, Stage: "install", Action: "安装组件", Status: "failed", ErrorClass: "channel", Error: "SSH 通道连接超时", StartedAt: ptrMs(base + 420), FinishedAt: ptrMs(base + 500)},
			{Seq: 3, Stage: "verify", Action: "终判", Status: "skipped", FinishedAt: ptrMs(base + 510)},
		},
	}}}
	stepsJSON, _ := json.Marshal(steps)
	_, err := s.DB.Exec(`INSERT INTO deploy_orders(id,order_type,plan_hash,status,targets,steps,idempotency_key,created_by,created_at,started_at,finished_at)
	    VALUES(11,'install','ph','failed','{}',?, 'idem-11',1,?,?,?)`, string(stepsJSON), base+390, base+400, base+520)
	if err != nil {
		t.Fatalf("deploy 造数: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO tasks(id,kind,title,status,progress,created_by,created_at,finished_at)
	    VALUES(21,'deploy','订单 11','failed',40,1,?,?)`, base+390, base+520); err != nil {
		t.Fatalf("task 造数: %v", err)
	}
	for i, typ := range []string{"state", "state"} {
		if _, err := s.DB.Exec(`INSERT INTO task_events(task_id,seq,type,payload,created_at) VALUES(21,?,?,?,?)`,
			i+1, typ, `{"kind":"step"}`, base+450+int64(i)*10); err != nil {
			t.Fatalf("task_events 造数: %v", err)
		}
	}
	if _, err := s.DB.Exec(`UPDATE tasks SET error_class='channel', error_msg='SSH 通道连接超时' WHERE id=21`); err != nil {
		t.Fatalf("task 终态: %v", err)
	}
}

func ptrMs(ms int64) *int64 { return &ms }

func decodeLogs(t *testing.T, w *httptest.ResponseRecorder) (rows []repo.LogRow, next string, matched map[string]int) {
	t.Helper()
	var resp struct {
		Data    []repo.LogRow  `json:"data"`
		Cursor  string         `json:"next_cursor"`
		Matched map[string]int `json:"matched"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("出参解析: %v: %s", err, w.Body.String())
	}
	return resp.Data, resp.Cursor, resp.Matched
}

func TestLogsSearchThreeSourcesAndOrdering(t *testing.T) {
	s := logsTestServer(t)
	base := nowTestBase()
	seedLogs(t, s, base)
	w := callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d}`, base, base+1000))
	if w.Code != http.StatusOK {
		t.Fatalf("检索: HTTP %d %s", w.Code, w.Body.String())
	}
	rows, _, matched := decodeLogs(t, w)
	// 全量：platform 3 + deploy 3 + task(2 事件+1 终态) 3 = 9，倒序。
	if len(rows) != 9 {
		t.Fatalf("全量行数应=9，实得 %d：%s", len(rows), w.Body.String())
	}
	if matched["platform"] != 3 || matched["deploy"] != 3 || matched["task"] != 3 {
		t.Fatalf("分源计数漂移: %v", matched)
	}
	for i := 1; i < len(rows); i++ {
		if rows[i-1].TS < rows[i].TS {
			t.Fatalf("倒序破坏: row%d ts=%d < row%d ts=%d", i-1, rows[i-1].TS, i, rows[i].TS)
		}
	}
	// 部署失败步 → error 级且错误文本随行；跳过步 → warn。
	var foundFail, foundSkip bool
	for _, r := range rows {
		if r.Source == "deploy" && strings.Contains(r.Message, "SSH 通道连接超时") {
			foundFail = r.Level == "error"
		}
		if r.Source == "deploy" && strings.Contains(r.Message, "skipped") {
			foundSkip = r.Level == "warn"
		}
	}
	if !foundFail || !foundSkip {
		t.Fatalf("部署步骤级别/错误文本投影缺失: fail=%v skip=%v", foundFail, foundSkip)
	}
}

func TestLogsSearchKeywordLevelAndSources(t *testing.T) {
	s := logsTestServer(t)
	base := nowTestBase()
	seedLogs(t, s, base)
	// 关键字 AND：同时含「SSH」「超时」→ 仅部署失败步 + 任务终态。
	w := callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d,"keywords":["SSH","超时"]}`, base, base+1000))
	rows, _, _ := decodeLogs(t, w)
	if len(rows) != 2 {
		t.Fatalf("关键字 AND 应命中 2 行（deploy 步+task 终态），实得 %d：%s", len(rows), w.Body.String())
	}
	// 级别 error：仅 error 行。
	w = callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d,"level":"error"}`, base, base+1000))
	rows, _, _ = decodeLogs(t, w)
	for _, r := range rows {
		if r.Level != "error" {
			t.Fatalf("level=error 混入 %s 行", r.Level)
		}
	}
	if len(rows) != 3 { // platform 启动异常 + deploy 失败步 + task 终态
		t.Fatalf("level=error 应命中 3 行，实得 %d", len(rows))
	}
	// sources=platform：仅平台自身日志。
	w = callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d,"sources":["platform"]}`, base, base+1000))
	rows, _, matched := decodeLogs(t, w)
	if len(rows) != 3 || matched["platform"] != 3 || matched["deploy"] != 0 {
		t.Fatalf("sources 过滤漂移: n=%d matched=%v", len(rows), matched)
	}
}

func TestLogsSearchCursorPaginationNoOverlap(t *testing.T) {
	s := logsTestServer(t)
	base := nowTestBase()
	seedLogs(t, s, base)
	// 第一页 page_size=2 + 游标翻页，直到取尽；全量 9 行不重不漏。
	seen := map[string]bool{}
	var collected []repo.LogRow
	cursor := ""
	pages := 0
	for {
		body := fmt.Sprintf(`{"from":%d,"to":%d,"page_size":2%s}`, base, base+1000, cursorJSON(cursor))
		w := callLogsAPI(t, s, model.RoleViewer, body)
		if w.Code != http.StatusOK {
			t.Fatalf("翻页: HTTP %d %s", w.Code, w.Body.String())
		}
		rows, next, _ := decodeLogs(t, w)
		pages++
		for _, r := range rows {
			k := fmt.Sprintf("%d|%s|%s", r.TS, r.Source, r.Message)
			if seen[k] {
				t.Fatalf("翻页重复行: %s", k)
			}
			seen[k] = true
			collected = append(collected, r)
		}
		if next == "" {
			break
		}
		cursor = next
		if pages > 10 {
			t.Fatal("翻页未收敛")
		}
	}
	if len(collected) != 9 {
		t.Fatalf("游标翻页总行数应=9，实得 %d", len(collected))
	}
	// 非法 cursor 拒绝。
	w := callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d,"cursor":"garbage!"}`, base, base+1000))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法 cursor 应 400，实得 %d", w.Code)
	}
}

func cursorJSON(cursor string) string {
	if cursor == "" {
		return ""
	}
	b, _ := json.Marshal(cursor)
	return `,"cursor":` + string(b)
}

func TestLogsSearchWindowAndValidation(t *testing.T) {
	s := logsTestServer(t)
	base := nowTestBase()
	seedLogs(t, s, base)
	// 窗口外不命中。
	w := callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d}`, base+2000, base+3000))
	rows, _, _ := decodeLogs(t, w)
	if len(rows) != 0 {
		t.Fatalf("窗口外应空，实得 %d", len(rows))
	}
	// from>to 拒绝。
	w = callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d}`, base+1000, base))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("from>to 应 400，实得 %d", w.Code)
	}
	// 非法 level 拒绝。
	w = callLogsAPI(t, s, model.RoleViewer, fmt.Sprintf(`{"from":%d,"to":%d,"level":"debug"}`, base, base+1000))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("非法 level 应 400，实得 %d", w.Code)
	}
	// 未认证 401（requireRole 语义）。
	w = callLogsAPI(t, s, "", fmt.Sprintf(`{"from":%d,"to":%d}`, base, base+1000))
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未认证应 401，实得 %d", w.Code)
	}
}

func nowTestBase() int64 { return 1793490000000 }

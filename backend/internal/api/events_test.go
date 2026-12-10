// events_test.go —— 站内事件中心读侧 handler 单测（SPEC B17，task-h3-events）：
// 未登录 401/空表如实空态/列表命中/非默认筛选（severity+read）/非法参数 400/
// 分页边界五钉。事件行经 repo 落点写入（产生方接线前的唯一写路径）。
package api

import (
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

type eventsResp struct {
	Data []struct {
		ID       int64  `json:"id"`
		Kind     string `json:"kind"`
		Severity string `json:"severity"`
		Title    string `json:"title"`
		Read     bool   `json:"read"`
	} `json:"data"`
	Page        int    `json:"page"`
	PageSize    int    `json:"page_size"`
	Total       int    `json:"total"`
	UnreadTotal int    `json:"unread_total"`
	DataTime    *int64 `json:"data_time"`
}

func eventsTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "events-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db}
}

func driveEvents(t *testing.T, s *Server, role, rawURL string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, rawURL, nil)
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	s.handleListEvents(c)
	return w
}

func decodeEvents(t *testing.T, w *httptest.ResponseRecorder) eventsResp {
	t.Helper()
	var r eventsResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解码响应: %v（body=%s）", err, w.Body.String())
	}
	return r
}

func seedEventsAPI(t *testing.T, s *Server) {
	t.Helper()
	readAt := int64(1_700_000_100_000)
	evs := []repo.PlatformEvent{
		{Kind: "deploy_failed", Severity: "error", Title: "部署失败：订单 7", Source: "deploy", CreatedAt: 1_700_000_001_000},
		{Kind: "backup_failed", Severity: "error", Title: "备份失败：校验和不一致", Source: "backup", ReadAt: &readAt, CreatedAt: 1_700_000_002_000},
		{Kind: "health_red", Severity: "warn", Title: "健康转红：实例 vmagent", Source: "health", CreatedAt: 1_700_000_003_000},
	}
	for _, ev := range evs {
		if _, err := s.DB.InsertPlatformEvent(ev); err != nil {
			t.Fatalf("夹具落事件: %v", err)
		}
	}
}

func TestEventsHandlerUnauthorized(t *testing.T) {
	s := eventsTestServer(t)
	w := driveEvents(t, s, "", "/api/events")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，实得 %d（%s）", w.Code, w.Body.String())
	}
}

func TestEventsHandlerEmptyHonest(t *testing.T) {
	s := eventsTestServer(t)
	w := driveEvents(t, s, model.RoleViewer, "/api/events")
	if w.Code != http.StatusOK {
		t.Fatalf("空表应 200，实得 %d（%s）", w.Code, w.Body.String())
	}
	r := decodeEvents(t, w)
	if r.Total != 0 || len(r.Data) != 0 || r.UnreadTotal != 0 {
		t.Fatalf("空表应如实空态，实得 total=%d len=%d unread=%d", r.Total, len(r.Data), r.UnreadTotal)
	}
	if r.Data == nil {
		t.Fatalf("data 应为 [] 而非 null")
	}
	if r.DataTime != nil {
		t.Fatalf("空表 data_time 应为 null，实得 %v", *r.DataTime)
	}
}

func TestEventsHandlerListAndFilters(t *testing.T) {
	s := eventsTestServer(t)
	seedEventsAPI(t, s)

	// 全量命中 + 倒序 + 未读计数。
	w := driveEvents(t, s, model.RoleViewer, "/api/events")
	r := decodeEvents(t, w)
	if r.Total != 3 || len(r.Data) != 3 || r.UnreadTotal != 2 {
		t.Fatalf("全量应 total=3 unread=2，实得 total=%d len=%d unread=%d", r.Total, len(r.Data), r.UnreadTotal)
	}
	if r.Data[0].Kind != "health_red" {
		t.Fatalf("应按 created_at DESC，首条实得 %s", r.Data[0].Kind)
	}
	if r.DataTime == nil {
		t.Fatalf("有数据时 data_time 不应为 null")
	}

	// 非默认筛选：severity=error → 2 条。
	w = driveEvents(t, s, model.RoleOperator, "/api/events?severity=error")
	r = decodeEvents(t, w)
	if r.Total != 2 {
		t.Fatalf("severity=error 应 2 条，实得 %d", r.Total)
	}
	// 非默认筛选：read=true → 1 条已读。
	w = driveEvents(t, s, model.RoleAdmin, "/api/events?read=true")
	r = decodeEvents(t, w)
	if r.Total != 1 || !r.Data[0].Read {
		t.Fatalf("read=true 应 1 条已读，实得 total=%d data=%+v", r.Total, r.Data)
	}
	// kind 筛选。
	w = driveEvents(t, s, model.RoleViewer, "/api/events?kind=health_red")
	r = decodeEvents(t, w)
	if r.Total != 1 || r.Data[0].Severity != "warn" {
		t.Fatalf("kind=health_red 应 1 条 warn，实得 total=%d", r.Total)
	}
	// 时间窗排除全部 → 如实空。
	w = driveEvents(t, s, model.RoleViewer, "/api/events?from=1700000100000&to=1700000200000")
	r = decodeEvents(t, w)
	if r.Total != 0 || len(r.Data) != 0 {
		t.Fatalf("窗外应空，实得 total=%d", r.Total)
	}
}

func TestEventsHandlerBadParams(t *testing.T) {
	s := eventsTestServer(t)
	for _, u := range []string{
		"/api/events?severity=fatal",
		"/api/events?read=yes",
		"/api/events?from=abc",
		"/api/events?to=-1",
		"/api/events?from=2000&to=1000",
	} {
		w := driveEvents(t, s, model.RoleViewer, u)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s 应 400，实得 %d（%s）", u, w.Code, w.Body.String())
		}
	}
}

func TestEventsHandlerPaging(t *testing.T) {
	s := eventsTestServer(t)
	seedEventsAPI(t, s)
	w := driveEvents(t, s, model.RoleViewer, "/api/events?page_size=2&page=2")
	r := decodeEvents(t, w)
	if r.Total != 3 || len(r.Data) != 1 || r.Page != 2 || r.PageSize != 2 {
		t.Fatalf("第二页应 1 条（total=3），实得 total=%d len=%d page=%d size=%d", r.Total, len(r.Data), r.Page, r.PageSize)
	}
	if r.Data[0].Kind != "deploy_failed" {
		t.Fatalf("第二页应为最旧一条 deploy_failed，实得 %s", r.Data[0].Kind)
	}
}

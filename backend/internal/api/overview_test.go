// overview_test.go —— 件3 GET /api/overview handler 单测（零网络，临时库 + 真迁移）：
// 未登录 401 / limit 非法 400 与上限钳制 / 空库如实空态（data_time=null、列表 []）/
// 演示数据不混入真实计数 / 某块数据源不可读 → 该块 available=false + 原因（其余块照出）/
// 健康索引不可读只标 health_available=false / 异常两源单源失败 partial、双源失败整块不可用。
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

type overviewBlockResp struct {
	Available       bool            `json:"available"`
	Reason          string          `json:"reason"`
	HealthAvailable *bool           `json:"health_available"`
	HealthReason    string          `json:"health_reason"`
	DataTime        *int64          `json:"data_time"`
	Data            json.RawMessage `json:"data"`
}

type overviewResp struct {
	Data struct {
		DemoSeeded bool              `json:"demo_seeded"`
		Hosts      overviewBlockResp `json:"hosts"`
		Agents     overviewBlockResp `json:"agents"`
		Components overviewBlockResp `json:"components"`
		Devices    overviewBlockResp `json:"devices"`
		Config     overviewBlockResp `json:"config_drift"`
		Orders     overviewBlockResp `json:"recent_orders"`
		Anomalies  overviewBlockResp `json:"recent_anomalies"`
	} `json:"data"`
	DataTime *int64 `json:"data_time"`
}

func overviewTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "overview-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db}
}

func driveOverview(t *testing.T, s *Server, role, rawURL string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, rawURL, nil)
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	s.handleOverview(c)
	return w
}

func decodeOverview(t *testing.T, w *httptest.ResponseRecorder) overviewResp {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("应 200，实得 %d（%s）", w.Code, w.Body.String())
	}
	var r overviewResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解码: %v（%s）", err, w.Body.String())
	}
	return r
}

func overviewData(t *testing.T, b overviewBlockResp) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b.Data, &m); err != nil {
		t.Fatalf("块 data 解码: %v（%s）", err, string(b.Data))
	}
	return m
}

func overviewExec(t *testing.T, s *Server, q string, args ...any) {
	t.Helper()
	if _, err := s.DB.Exec(q, args...); err != nil {
		t.Fatalf("执行 %s: %v", q, err)
	}
}

func TestOverviewUnauthorizedAndBadLimit(t *testing.T) {
	s := overviewTestServer(t)
	if w := driveOverview(t, s, "", "/api/overview"); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，实得 %d", w.Code)
	}
	for _, u := range []string{"/api/overview?limit=abc", "/api/overview?limit=0", "/api/overview?limit=-3"} {
		if w := driveOverview(t, s, model.RoleViewer, u); w.Code != http.StatusBadRequest {
			t.Fatalf("%s 应 400，实得 %d", u, w.Code)
		}
	}
	r := decodeOverview(t, driveOverview(t, s, model.RoleViewer, "/api/overview?limit=999"))
	if lim := overviewData(t, r.Data.Orders)["limit"]; lim != float64(overviewMaxLimit) {
		t.Fatalf("limit 超上限应钳到 %d，实得 %v", overviewMaxLimit, lim)
	}
}

func TestOverviewEmptyDBHonest(t *testing.T) {
	s := overviewTestServer(t)
	r := decodeOverview(t, driveOverview(t, s, model.RoleViewer, "/api/overview"))
	blocks := map[string]overviewBlockResp{
		"hosts": r.Data.Hosts, "agents": r.Data.Agents, "components": r.Data.Components, "devices": r.Data.Devices,
		"config_drift": r.Data.Config, "recent_orders": r.Data.Orders, "recent_anomalies": r.Data.Anomalies,
	}
	for name, b := range blocks {
		if !b.Available {
			t.Fatalf("空库 %s 应可用（空 ≠ 不可读）: %+v", name, b)
		}
		if b.DataTime != nil {
			t.Fatalf("空库 %s data_time 应为 null", name)
		}
	}
	if r.DataTime != nil {
		t.Fatalf("空库顶层 data_time 应为 null，实得 %v", *r.DataTime)
	}
	if h := overviewData(t, r.Data.Hosts); h["total"] != float64(0) {
		t.Fatalf("空库主机数应 0: %+v", h)
	}
	if items, ok := overviewData(t, r.Data.Orders)["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("最近部署应为 []（非 null）: %s", string(r.Data.Orders.Data))
	}
	if items, ok := overviewData(t, r.Data.Anomalies)["items"].([]any); !ok || len(items) != 0 {
		t.Fatalf("最近异常应为 []（非 null）: %s", string(r.Data.Anomalies.Data))
	}
	if r.Data.Hosts.HealthAvailable == nil || !*r.Data.Hosts.HealthAvailable {
		t.Fatalf("健康表可读时 health_available=true")
	}
}

func TestOverviewDemoNotMixedAndUnknownNotOK(t *testing.T) {
	s := overviewTestServer(t)
	ts := int64(1_700_000_000_000)
	overviewExec(t, s, `INSERT INTO hosts(name,mgmt_ip,status,created_at,updated_at) VALUES(?,?,?,?,?)`, "real-host", "10.1.1.1", "unknown", ts, ts)
	overviewExec(t, s, `INSERT INTO hosts(name,mgmt_ip,status,created_at,updated_at) VALUES(?,?,?,?,?)`, model.DemoLabelPrefix+"demo-host", "10.1.1.2", "unknown", ts, ts+5)
	r := decodeOverview(t, driveOverview(t, s, model.RoleOperator, "/api/overview"))
	h := overviewData(t, r.Data.Hosts)
	if h["total"] != float64(1) || h["demo"] != float64(1) {
		t.Fatalf("演示主机应单列 demo，不混入 total: %+v", h)
	}
	health, _ := h["health"].(map[string]any)
	if health == nil || health["ok"] != float64(0) || health["unknown"] != float64(1) {
		t.Fatalf("无合成记录应记 unknown 不记 ok: %+v", health)
	}
	if r.DataTime == nil || *r.DataTime != ts {
		t.Fatalf("data_time 应取真实主机行时刻（演示行不计）%d，实得 %v", ts, r.DataTime)
	}
}

func TestOverviewBlockUnavailableWhenSourceBroken(t *testing.T) {
	s := overviewTestServer(t)
	overviewExec(t, s, `INSERT INTO hosts(name,mgmt_ip,status,created_at,updated_at) VALUES(?,?,?,?,?)`, "h", "10.2.2.2", "unknown", 1, 1)
	overviewExec(t, s, `DROP TABLE device_probe_states`)
	overviewExec(t, s, `DROP TABLE health_observations`)
	r := decodeOverview(t, driveOverview(t, s, model.RoleViewer, "/api/overview"))
	if r.Data.Devices.Available || r.Data.Devices.Reason == "" || string(r.Data.Devices.Data) != "null" {
		t.Fatalf("设备数据源不可读应 available=false + 原因 + data=null（禁补 0）: %+v", r.Data.Devices)
	}
	if !r.Data.Hosts.Available {
		t.Fatalf("其余块不受牵连: %+v", r.Data.Hosts)
	}
	if r.Data.Hosts.HealthAvailable == nil || *r.Data.Hosts.HealthAvailable || r.Data.Hosts.HealthReason == "" {
		t.Fatalf("健康表不可读应只标 health_available=false + 原因: %+v", r.Data.Hosts)
	}
	if hh := overviewData(t, r.Data.Hosts); hh["health"] != nil || hh["total"] != float64(1) {
		t.Fatalf("健康不可读时 health=null、主机计数照出: %+v", hh)
	}
}

func TestOverviewAnomaliesPartialAndUnavailable(t *testing.T) {
	s := overviewTestServer(t)
	overviewExec(t, s, `INSERT INTO tasks(kind,title,status,finished_at,created_at) VALUES(?,?,?,?,?)`, "deploy", "失败任务", "failed", 50, 10)
	overviewExec(t, s, `DROP TABLE platform_events`)
	r := decodeOverview(t, driveOverview(t, s, model.RoleViewer, "/api/overview"))
	a := r.Data.Anomalies
	if !a.Available || a.Reason == "" {
		t.Fatalf("单源不可读应仍可用并给原因: %+v", a)
	}
	d := overviewData(t, a)
	if d["partial"] != true {
		t.Fatalf("单源不可读应 partial=true: %+v", d)
	}
	items, _ := d["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("应只剩任务源 1 条: %+v", d)
	}
	src, _ := d["sources"].(map[string]any)
	ev, _ := src["events"].(map[string]any)
	if ev == nil || ev["available"] != false {
		t.Fatalf("events 源应标不可读: %+v", src)
	}

	overviewExec(t, s, `DROP TABLE task_events`)
	overviewExec(t, s, `DROP TABLE tasks`)
	r = decodeOverview(t, driveOverview(t, s, model.RoleViewer, "/api/overview"))
	if r.Data.Anomalies.Available || string(r.Data.Anomalies.Data) != "null" {
		t.Fatalf("两源都不可读应整块 available=false + data=null: %+v", r.Data.Anomalies)
	}
}

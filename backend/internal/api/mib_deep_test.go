package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
)

func mibDeepTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "mibdeep.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatal(err)
	}
	return &Server{DB: db}
}

func mibDeepCall(t *testing.T, h gin.HandlerFunc, method, body string) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	} else {
		r = httptest.NewRequest(method, "/", nil)
	}
	c.Request = r
	h(c)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应非 JSON: %s", w.Body.String())
	}
	return w.Code, out
}

func TestMibDeepHandlers(t *testing.T) {
	s := mibDeepTestServer(t)

	code, out := mibDeepCall(t, s.handleMibSemanticCoverage, "GET", "")
	if code != 200 {
		t.Fatalf("coverage code=%d out=%v", code, out)
	}
	data := out["data"].(map[string]any)
	if data["total"].(map[string]any)["total"].(float64) == 0 {
		t.Error("coverage total 为 0")
	}

	code, out = mibDeepCall(t, s.handleMibResolveIndex, "POST",
		`{"table_oid":"1.3.6.1.2.1.31.1.1","index_suffix":[3]}`)
	if code != 200 || out["data"].(map[string]any)["display"] != "ifIndex=3" {
		t.Errorf("resolve-index 错: %d %v", code, out)
	}
	code, _ = mibDeepCall(t, s.handleMibResolveIndex, "POST", `{}`)
	if code != 400 {
		t.Errorf("resolve-index 空参应 400，得 %d", code)
	}

	// drift high 落报警事件
	code, out = mibDeepCall(t, s.handleMibDriftDiff, "POST",
		`{"before":[{"oid":"1.1","name":"a","type":"gauge"}],
		  "after":[{"oid":"1.1","name":"a","type":"counter"}],"label":"test-fw"}`)
	if code != 200 || out["alarm_event_id"].(float64) == 0 {
		t.Errorf("drift high 应落报警: %d %v", code, out)
	}
	events, total, err := s.DB.ListPlatformEvents(repo.PlatformEventFilter{Kind: "mib_drift"}, 1, 10)
	if err != nil || total != 1 || len(events) != 1 {
		t.Errorf("mib_drift 事件应 1 条: total=%d err=%v", total, err)
	}

	code, out = mibDeepCall(t, s.handleMibSelectionCost, "POST",
		`{"oids":["1.3.6.1.2.1.1.3","1.3.6.1.2.1.31.1.1.1.6"],"device_count":5,"interval_sec":60}`)
	if code != 200 || out["data"].(map[string]any)["pdus_per_round"].(float64) != 6 {
		t.Errorf("selection-cost 错: %d %v", code, out)
	}

	// traps 读侧：先落一条 snmp_trap 再读
	if _, err := s.DB.InsertPlatformEvent(repo.PlatformEvent{
		Kind: "snmp_trap", Severity: "warn", Title: "SNMP Trap linkDown 来自 10.0.0.1",
		Detail: `{"trap_name":"linkDown"}`, Source: "trap",
	}); err != nil {
		t.Fatal(err)
	}
	code, out = mibDeepCall(t, s.handleMibTraps, "GET", "")
	if code != 200 || out["total"].(float64) != 1 {
		t.Errorf("traps 读侧错: %d %v", code, out)
	}
}

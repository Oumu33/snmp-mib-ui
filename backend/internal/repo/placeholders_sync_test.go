// placeholders_sync_test.go —— 占位登记启动对账单测（返工书 6，task-fix-placeholders）。
// 缺陷史：交付真库 placeholder_apis=13 落后于代码注册表（备份线点亮 3 条后应为 10）——
// 机制本身为每次启动全量重建，本测钉死对账语义：库内残留旧账（含已点亮条目）时，
// SyncPlaceholders 后集合与注册表逐条一致（已点亮清账、未点亮保留、顺序无关）。
package repo

import (
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
)

func syncTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "placeholders.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func TestSyncPlaceholdersReconcilesStaleRows(t *testing.T) {
	db := syncTestDB(t)
	// 库内旧账：13 条（模拟交付真库：备份 3 条已在代码侧点亮，仍在表内占位）。
	stale := []PlaceholderAPI{
		{Method: "POST", Path: "/api/deploy-orders/:id/rollback", Reason: "回滚", Planned: "WP-04"},
		{Method: "GET", Path: "/api/events", Reason: "站内事件中心（B17）", Planned: "WP-04"},
		{Method: "GET", Path: "/api/quality/silent-devices", Reason: "静默设备清单（B11）", Planned: "WP-04"},
		{Method: "POST", Path: "/api/backups", Reason: "平台备份", Planned: "WP-07"},
		{Method: "GET", Path: "/api/backups", Reason: "备份列表", Planned: "WP-07"},
		{Method: "POST", Path: "/api/backups/:id/restore", Reason: "恢复", Planned: "WP-07"},
		{Method: "POST", Path: "/api/logs/search", Reason: "原生日志检索", Planned: "WP-08"},
		{Method: "POST", Path: "/api/metrics/series", Reason: "通用取数口", Planned: "WP-08"},
		{Method: "POST", Path: "/api/agent/v1/orders/pull", Reason: "Agent 拉单", Planned: "WP-10"},
		{Method: "POST", Path: "/api/agent/v1/orders/receipts", Reason: "Agent 执行回执", Planned: "WP-10"},
		{Method: "POST", Path: "/api/agent/v1/orders/logs", Reason: "Agent 执行日志分片", Planned: "WP-10"},
		{Method: "GET", Path: "/api/graph/path", Reason: "路径查询", Planned: "WP-11"},
		{Method: "GET", Path: "/api/search", Reason: "全局搜索", Planned: "二期初段"},
	}
	if _, _, err := db.SyncPlaceholders(stale); err != nil {
		t.Fatalf("预置旧账: %v", err)
	}

	// 现行注册表：6 条（quality/silent-devices 与 logs/search 已点亮出表，备份三条已出表，
	// search 已随 task-h1-search 按 SPEC B14 点亮出表，events 已随 task-h3-events 按
	// SPEC B17 点亮出表）。
	registry := []PlaceholderAPI{
		{Method: "POST", Path: "/api/deploy-orders/:id/rollback", Reason: "回滚", Planned: "WP-04"},
		{Method: "POST", Path: "/api/metrics/series", Reason: "通用取数口（#9 护栏）", Planned: "WP-08"},
		{Method: "POST", Path: "/api/agent/v1/orders/pull", Reason: "Agent 拉单（执行面）", Planned: "WP-10"},
		{Method: "POST", Path: "/api/agent/v1/orders/receipts", Reason: "Agent 执行回执（执行面）", Planned: "WP-10"},
		{Method: "POST", Path: "/api/agent/v1/orders/logs", Reason: "Agent 执行日志分片（执行面）", Planned: "WP-10"},
		{Method: "GET", Path: "/api/graph/path", Reason: "路径查询契约骨架（#12）", Planned: "WP-11"},
	}
	before, after, err := db.SyncPlaceholders(registry)
	if err != nil {
		t.Fatalf("对账: %v", err)
	}
	if before != 13 {
		t.Fatalf("对账前行数应=13（旧账），实得 %d", before)
	}
	if after != len(registry) {
		t.Fatalf("对账后行数应=%d（注册表），实得 %d", len(registry), after)
	}

	rows, err := db.ListPlaceholders()
	if err != nil {
		t.Fatalf("读回: %v", err)
	}
	if len(rows) != len(registry) {
		t.Fatalf("读回条数 %d ≠ 注册表 %d", len(rows), len(registry))
	}
	got := map[string]PlaceholderAPI{}
	for _, r := range rows {
		got[r.Method+" "+r.Path] = r
	}
	for _, want := range registry {
		r, ok := got[want.Method+" "+want.Path]
		if !ok {
			t.Fatalf("注册表条目缺失: %s %s", want.Method, want.Path)
		}
		if r.Reason != want.Reason || r.Planned != want.Planned {
			t.Fatalf("%s %s 描述漂移: got(%s|%s) want(%s|%s)", want.Method, want.Path, r.Reason, r.Planned, want.Reason, want.Planned)
		}
	}
	// 已点亮条目必须清账（备份三条 + 先前点亮两条 + B14 搜索 + B17 事件中心不再出现）。
	for _, lit := range []string{"POST /api/backups", "GET /api/backups", "POST /api/backups/:id/restore",
		"GET /api/quality/silent-devices", "POST /api/logs/search", "GET /api/search", "GET /api/events"} {
		if _, ok := got[lit]; ok {
			t.Fatalf("已点亮条目未清账: %s", lit)
		}
	}
}

func TestSyncPlaceholdersIdempotent(t *testing.T) {
	db := syncTestDB(t)
	registry := []PlaceholderAPI{
		{Method: "GET", Path: "/api/x", Reason: "r", Planned: "WP-T"},
	}
	if _, _, err := db.SyncPlaceholders(registry); err != nil {
		t.Fatalf("首轮: %v", err)
	}
	b, a, err := db.SyncPlaceholders(registry)
	if err != nil {
		t.Fatalf("二轮: %v", err)
	}
	if b != 1 || a != 1 {
		t.Fatalf("幂等性破坏: before=%d after=%d", b, a)
	}
	rows, _ := db.ListPlaceholders()
	if len(rows) != 1 || rows[0].Path != "/api/x" {
		t.Fatalf("重复对账产生漂移: %+v", rows)
	}
}

// events_test.go —— 站内事件中心库侧单测（SPEC B17，task-h3-events）：
// 空表如实空集/落点写入/类型与级别筛选/已读过滤/时间窗/分页边界五钉。
package repo

import (
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
)

func eventsTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "events.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func seedEvents(t *testing.T, db *DB) {
	t.Helper()
	readAt := int64(1_700_000_100_000)
	ref := int64(42)
	evs := []PlatformEvent{
		{Kind: "deploy_failed", Severity: "error", Title: "部署失败：订单 42 主机 h1 步骤 install 失败", Source: "deploy", RefType: "deploy_order", RefID: &ref, CreatedAt: 1_700_000_001_000},
		{Kind: "backup_failed", Severity: "error", Title: "备份失败：校验和不一致", Source: "backup", CreatedAt: 1_700_000_002_000},
		{Kind: "health_red", Severity: "warn", Title: "健康转红：实例 vmagent 数据面断流", Source: "health", CreatedAt: 1_700_000_003_000},
		{Kind: "health_red", Severity: "error", Title: "健康转红：实例 categraf 失联", Source: "health", ReadAt: &readAt, CreatedAt: 1_700_000_004_000},
		{Kind: "agent_offline", Severity: "info", Title: "Agent 失联：主机 h2 心跳超时", Source: "agent", CreatedAt: 1_700_000_005_000},
	}
	for _, ev := range evs {
		if _, err := db.InsertPlatformEvent(ev); err != nil {
			t.Fatalf("落点写入: %v", err)
		}
	}
}

func TestListPlatformEventsEmptyIsHonest(t *testing.T) {
	db := eventsTestDB(t)
	items, total, err := db.ListPlatformEvents(PlatformEventFilter{}, 1, 50)
	if err != nil {
		t.Fatalf("空表列表: %v", err)
	}
	if total != 0 || len(items) != 0 {
		t.Fatalf("空表应如实空集，实得 total=%d len=%d", total, len(items))
	}
	if items == nil {
		t.Fatalf("空集应为非 nil 切片（JSON [] 而非 null）")
	}
	unread, err := db.CountUnreadPlatformEvents()
	if err != nil || unread != 0 {
		t.Fatalf("空表未读应=0，实得 %d err=%v", unread, err)
	}
}

func TestListPlatformEventsFilters(t *testing.T) {
	db := eventsTestDB(t)
	seedEvents(t, db)

	// 全量：倒序（created_at DESC），最新在前。
	items, total, err := db.ListPlatformEvents(PlatformEventFilter{}, 1, 50)
	if err != nil || total != 5 || len(items) != 5 {
		t.Fatalf("全量应 5 条，实得 total=%d len=%d err=%v", total, len(items), err)
	}
	if items[0].Kind != "agent_offline" || items[4].Kind != "deploy_failed" {
		t.Fatalf("排序应 created_at DESC，实得首=%s 尾=%s", items[0].Kind, items[4].Kind)
	}

	// 类型筛选。
	items, total, _ = db.ListPlatformEvents(PlatformEventFilter{Kind: "health_red"}, 1, 50)
	if total != 2 || len(items) != 2 {
		t.Fatalf("kind=health_red 应 2 条，实得 %d", total)
	}
	// 级别筛选。
	items, total, _ = db.ListPlatformEvents(PlatformEventFilter{Severity: "error"}, 1, 50)
	if total != 3 || len(items) != 3 {
		t.Fatalf("severity=error 应 3 条，实得 %d", total)
	}
	// 已读过滤：read=true 只回已读 1 条且 Read 标记为真。
	items, total, _ = db.ListPlatformEvents(PlatformEventFilter{Read: boolPtr(true)}, 1, 50)
	if total != 1 || len(items) != 1 || !items[0].Read || items[0].ReadAt == nil {
		t.Fatalf("read=true 应 1 条已读，实得 total=%d items=%+v", total, items)
	}
	items, total, _ = db.ListPlatformEvents(PlatformEventFilter{Read: boolPtr(false)}, 1, 50)
	if total != 4 {
		t.Fatalf("read=false 应 4 条，实得 %d", total)
	}
	// 时间窗（闭区间）：[002, 004] 毫秒位命中 3 条。
	items, total, _ = db.ListPlatformEvents(PlatformEventFilter{From: 1_700_000_002_000, To: 1_700_000_004_000}, 1, 50)
	if total != 3 {
		t.Fatalf("时间窗应 3 条，实得 %d", total)
	}
	// 组合筛选：health_red + error → 1 条。
	items, total, _ = db.ListPlatformEvents(PlatformEventFilter{Kind: "health_red", Severity: "error"}, 1, 50)
	if total != 1 || items[0].Title == "" {
		t.Fatalf("组合筛选应 1 条，实得 %d", total)
	}
	// 未读总数不受筛选影响：4。
	unread, _ := db.CountUnreadPlatformEvents()
	if unread != 4 {
		t.Fatalf("未读总数应=4，实得 %d", unread)
	}
}

func TestListPlatformEventsPaging(t *testing.T) {
	db := eventsTestDB(t)
	seedEvents(t, db)
	// page_size=2：三页 2/2/1，total 恒 5。
	for page, want := range map[int]int{1: 2, 2: 2, 3: 1, 4: 0} {
		items, total, err := db.ListPlatformEvents(PlatformEventFilter{}, page, 2)
		if err != nil || total != 5 || len(items) != want {
			t.Fatalf("page=%d 应 %d 条（total=5），实得 len=%d total=%d err=%v", page, want, len(items), total, err)
		}
	}
	// 非法分页钳制：page<1→1、page_size>200→50（全量 5 条一页回齐）。
	items, total, _ := db.ListPlatformEvents(PlatformEventFilter{}, 0, 500)
	if total != 5 || len(items) != 5 {
		t.Fatalf("钳制后应一页回齐 5 条，实得 len=%d total=%d", len(items), total)
	}
}

func boolPtr(b bool) *bool { return &b }

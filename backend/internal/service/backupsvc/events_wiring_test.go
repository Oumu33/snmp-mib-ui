// events_wiring_test.go —— 备份事件产生方接线单测（R7 低项收尾）：
// Create 成功落 backup_created/info 一行、失败落 backup_failed/error 一行，
// 字段口径同 deploy 产生方（kind/severity/title/detail/source/ref_type/ref_id/created_at），
// 事件经 repo.ListPlatformEvents（/api/events 读侧同一存储）可读回。
package backupsvc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func listEventsByKind(t *testing.T, db *repo.DB, kind string) []repo.PlatformEvent {
	t.Helper()
	rows, total, err := db.ListPlatformEvents(repo.PlatformEventFilter{Kind: kind}, 1, 50)
	if err != nil {
		t.Fatalf("读事件: %v", err)
	}
	if total != len(rows) {
		t.Fatalf("事件计数不一致: total=%d rows=%d", total, len(rows))
	}
	return rows
}

func TestBackupCreateEmitsSuccessEvent(t *testing.T) {
	s, db := svcTestNew(t)
	b, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("创建备份: %v", err)
	}
	evs := listEventsByKind(t, db, "backup_created")
	if len(evs) != 1 {
		t.Fatalf("备份成功应产 1 条 backup_created 事件，实得 %d", len(evs))
	}
	ev := evs[0]
	if ev.Severity != "error" && ev.Severity != "info" {
		t.Fatalf("severity 非法: %q", ev.Severity)
	}
	if ev.Severity != "info" {
		t.Fatalf("备份成功事件 severity 应 info，实得 %q", ev.Severity)
	}
	if ev.Source != "backup" || ev.RefType != "platform_backup" {
		t.Fatalf("事件来源/关联类型不符: source=%q ref_type=%q", ev.Source, ev.RefType)
	}
	if ev.RefID == nil || *ev.RefID != b.ID {
		t.Fatalf("事件 ref_id 应为备份行号 %d，实得 %v", b.ID, ev.RefID)
	}
	if ev.Title == "" || ev.Detail == "" || ev.CreatedAt <= 0 {
		t.Fatalf("事件字段不齐: title=%q detail=%q created_at=%d", ev.Title, ev.Detail, ev.CreatedAt)
	}
	if !strings.Contains(ev.Detail, b.SHA256) {
		t.Fatalf("成功事件 detail 应含备份 sha256，实得 %q", ev.Detail)
	}
	if n := listEventsByKind(t, db, "backup_failed"); len(n) != 0 {
		t.Fatalf("备份成功不应产 backup_failed 事件，实得 %d", len(n))
	}
}

func TestBackupCreateEmitsFailureEvent(t *testing.T) {
	s, db := svcTestNew(t)
	// 备份根指向一个已存在的普通文件：MkdirAll 必败 → Create 执行失败。
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.BackupsRoot = blocker
	if _, err := s.Create(model.BackupKindManual, repo.AuditActor{Name: "tester"}); err == nil {
		t.Fatal("备份根不可用时 Create 应失败")
	}
	evs := listEventsByKind(t, db, "backup_failed")
	if len(evs) != 1 {
		t.Fatalf("备份失败应产 1 条 backup_failed 事件，实得 %d", len(evs))
	}
	ev := evs[0]
	if ev.Severity != "error" {
		t.Fatalf("备份失败事件 severity 应 error，实得 %q", ev.Severity)
	}
	if ev.Source != "backup" || ev.RefType != "platform_backup" {
		t.Fatalf("事件来源/关联类型不符: source=%q ref_type=%q", ev.Source, ev.RefType)
	}
	if ev.RefID != nil {
		t.Fatalf("失败无备份行号，ref_id 应缺省，实得 %v", *ev.RefID)
	}
	if ev.Title == "" || ev.Detail == "" || ev.CreatedAt <= 0 {
		t.Fatalf("事件字段不齐: title=%q detail=%q created_at=%d", ev.Title, ev.Detail, ev.CreatedAt)
	}
	if n := listEventsByKind(t, db, "backup_created"); len(n) != 0 {
		t.Fatalf("备份失败不应产 backup_created 事件，实得 %d", len(n))
	}
}

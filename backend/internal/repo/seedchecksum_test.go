// seedchecksum_test.go —— 种子校验和显式接受（修复残留 (a)）仓库层回归。
// 口径：显式步骤落库（seed_meta upsert）＋审计 action=seed_checksum_accept 在案；
// 不碰启动守卫语义（守卫=Load 侧判，此处只测落库面）。
package repo

import (
	"strings"
	"testing"
)

func genDigest(ch string, n int) string { return strings.Repeat(ch, n) }

func TestAcceptSeedChecksumPersistsAndAudited(t *testing.T) {
	db := verstyleTestDB(t)
	actor := AuditActor{ID: int64Ptr(7), Name: "acceptor"}

	// 首次接受（库内无旧值）：meta 落新值、old 为空。
	old, err := db.AcceptSeedChecksum(genDigest("a", 64), actor)
	if err != nil {
		t.Fatalf("首次接受: %v", err)
	}
	if old != "" {
		t.Fatalf("首次接受旧值应为空，实得 %q", old)
	}
	stored, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil || !has || stored != genDigest("a", 64) {
		t.Fatalf("meta 落位不符: stored=%s has=%v err=%v", stored, has, err)
	}

	// 再次接受不同值：old 返回旧值，meta 覆盖。
	old, err = db.AcceptSeedChecksum(genDigest("b", 64), actor)
	if err != nil {
		t.Fatalf("二次接受: %v", err)
	}
	if old != genDigest("a", 64) {
		t.Fatalf("二次接受旧值应回旧值 %q，实得 %q", genDigest("a", 64), old)
	}
	stored, _, _ = db.GetMeta("components_yaml_sha256")
	if stored != genDigest("b", 64) {
		t.Fatalf("meta 应覆盖为新值，实得 %s", stored)
	}

	// 审计行在案：action/actor 名/target 全口径在。
	var action, actorName, targetType, targetID string
	err = db.QueryRow(`SELECT action, actor_name, target_type, target_id FROM audit_log
	    WHERE action='seed_checksum_accept' ORDER BY id DESC LIMIT 1`).
		Scan(&action, &actorName, &targetType, &targetID)
	if err != nil {
		t.Fatalf("审计行: %v", err)
	}
	if action != "seed_checksum_accept" || actorName != "acceptor" || targetType != "seed_meta" || targetID != "components_yaml_sha256" {
		t.Fatalf("审计行口径不符: %s/%s/%s/%s", action, actorName, targetType, targetID)
	}
}

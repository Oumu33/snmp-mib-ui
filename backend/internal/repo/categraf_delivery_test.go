// categraf_delivery_test.go —— external 载体送达解析单测（，2026-11-29）：
// LatestDeliverableExternalVersionForAnchor——归属=生成锚（anchor_instance_id）、
// 状态=可送达（generated|active）、跨目标取最新；在途/终态/他锚版本不进随单解析面。
package repo

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func categrafDeliveryRepoFixture(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "repo-delivery.db"))
	if err != nil {
		t.Fatalf("开库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func artWithAnchor(anchor int64, extra string) string {
	a := map[string]any{"engine": "categraf", "anchor_instance_id": anchor, "credential_bearing": true}
	b, _ := json.Marshal(a)
	return `{"engine":"categraf","checks":[],"artifact":` + string(b) + extra + `}`
}

// TestLatestDeliverableExternalVersionForAnchor 送达解析面钉住：同锚最新、状态过滤、跨目标扫描、
// 他锚排除、双保险键一致。
func TestLatestDeliverableExternalVersionForAnchor(t *testing.T) {
	db := categrafDeliveryRepoFixture(t)
	t1path, err := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierExternal, "conf/input.snmp/snmp.toml", "toml")
	if err != nil {
		t.Fatalf("建目标1: %v", err)
	}
	t2path, err := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierExternal, "input.snmp/snmp.toml", "toml")
	if err != nil {
		t.Fatalf("建目标2: %v", err)
	}
	actor := AuditActor{Name: "t"}
	// 目标1：锚51 v1（generated）→ 锚51 v2（generated）→ 锚77 v3（generated）→ 锚51 v4（rolled_back）
	c := "[[instances]]\n"
	v1, _, _ := db.CreateGeneratedVersion(t1path, c+"a=1\n", "categraf", nil, json.RawMessage(artWithAnchor(51, "")), nil, actor)
	v2, _, _ := db.CreateGeneratedVersion(t1path, c+"a=2\n", "categraf", nil, json.RawMessage(artWithAnchor(51, "")), nil, actor)
	vA, _, _ := db.CreateGeneratedVersion(t1path, c+"a=3\n", "categraf", nil, json.RawMessage(artWithAnchor(77, "")), nil, actor)
	v4, _, _ := db.CreateGeneratedVersion(t1path, c+"a=4\n", "categraf", nil, json.RawMessage(artWithAnchor(51, "")), nil, actor)
	_ = db.TransitionConfigVersion(v4, model.CVStatusGenerated, model.CVStatusDispatched, actor, nil)
	_ = db.TransitionConfigVersion(v4, model.CVStatusDispatched, model.CVStatusVerifying, actor, nil)
	_ = db.TransitionConfigVersion(v4, model.CVStatusVerifying, model.CVStatusRolledBack, actor, nil)
	// 目标2（另一登记路径）：锚51 v5（generated，更晚）——跨目标取最新
	v5, _, _ := db.CreateGeneratedVersion(t2path, c+"a=5\n", "categraf", nil, json.RawMessage(artWithAnchor(51, "")), nil, actor)

	// 锚 51：应取 v5（跨目标最新可送达），路径=目标2 的登记路径
	ver, path, err := db.LatestDeliverableExternalVersionForAnchor(51)
	if err != nil || ver == nil {
		t.Fatalf("锚51应解析出版本: ver=%+v err=%v", ver, err)
	}
	if ver.ID != v5 || path != "input.snmp/snmp.toml" {
		t.Fatalf("应取跨目标最新可送达版本 v%d（在途/终态/他锚排除）: got %d path=%s", v5, ver.ID, path)
	}
	if ver.ID == v1 || ver.ID == v2 || ver.ID == v4 || ver.ID == vA {
		t.Fatalf("不应取旧版/在途/终态/他锚版本: %d", ver.ID)
	}
	// 锚 77：vA（generated）
	ver77, _, err := db.LatestDeliverableExternalVersionForAnchor(77)
	if err != nil || ver77 == nil || ver77.ID != vA {
		t.Fatalf("锚77应取 v%d: %+v err=%v", vA, ver77, err)
	}
	// 锚 999（无版本）：nil——部署单零携入
	ver9, path9, err := db.LatestDeliverableExternalVersionForAnchor(999)
	if err != nil || ver9 != nil || path9 != "" {
		t.Fatalf("无同锚版本应 nil: %+v %s %v", ver9, path9, err)
	}
}

// TestLatestDeliverableExternalVersionForAnchorActive active 版本可送达（生效后回滚前形态）。
func TestLatestDeliverableExternalVersionForAnchorActive(t *testing.T) {
	db := categrafDeliveryRepoFixture(t)
	tid, _ := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierExternal, "conf/input.snmp/snmp.toml", "toml")
	actor := AuditActor{Name: "t"}
	c := "[[instances]]\n"
	v1, _, _ := db.CreateGeneratedVersion(tid, c+"a=1\n", "categraf", nil, json.RawMessage(artWithAnchor(51, "")), nil, actor)
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		_ = db.TransitionConfigVersion(v1, mv[0], mv[1], actor, nil)
	}
	if _, err := db.ActivateConfigVersion(v1, actor); err != nil {
		t.Fatalf("激活: %v", err)
	}
	ver, _, err := db.LatestDeliverableExternalVersionForAnchor(51)
	if err != nil || ver == nil || ver.ID != v1 || ver.Status != model.CVStatusActive {
		t.Fatalf("active 版本应可送达: %+v err=%v", ver, err)
	}
}

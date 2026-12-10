// configedit_test.go —— repo 层配置收编单测（专家复审 §6 缺口 8 ＝ fulltest-alert FT-2 修复线）。
// 覆盖：CreateAdoptedVersion 同哈希幂等返回既有 vid（修复断言）＋重复收编幂等＋异内容建新版对照。
// 不覆盖：adopt-confirm 特例状态机（零触碰）、HTTP 层（修复面在 repo 层）。
package repo

import "testing"

func TestCreateAdoptedVersionSameHashIdempotent(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "ft2-fix"}
	targetID, err := db.EnsureConfigTarget(nil, "external_generation_target",
		"/opt/testbed/snmp.yml", "yaml")
	if err != nil {
		t.Fatalf("create target: %v", err)
	}

	const content = "modules:\n  ifx: walk: [1.3.6.1]\n"

	// 首次收编：建新 draft
	vid1, created, err := db.CreateAdoptedVersion(targetID, content, nil, false, nil, nil, actor)
	if err != nil {
		t.Fatalf("adopt#1: %v", err)
	}
	if !created || vid1 == 0 {
		t.Fatalf("首次收编应建新版本 created=true vid>0, got created=%v vid=%d", created, vid1)
	}

	// 同哈希再收编：幂等返回既有 vid（缺口 8 修复断言——修复前返 (0,false,nil)，
	// 上层 ops.go Adopt 拿 vid=0 续查 GetConfigVersion(0)→ErrNoRows→404「对象不存在」）
	vid2, created2, err := db.CreateAdoptedVersion(targetID, content, nil, false, nil, nil, actor)
	if err != nil {
		t.Fatalf("adopt#2 同哈希: %v", err)
	}
	if vid2 != vid1 {
		t.Fatalf("同哈希收编应幂等返回既有 vid=%d, got vid=%d（缺口 8 病灶形态=(0,false,nil)）", vid1, vid2)
	}
	if created2 {
		t.Fatal("同哈希收编 created 应为 false（不重复计版本）")
	}

	// 第三次重复收编：仍幂等（重复 adopt 幂等断言）
	vid3, created3, err := db.CreateAdoptedVersion(targetID, content, nil, false, nil, nil, actor)
	if err != nil || vid3 != vid1 || created3 {
		t.Fatalf("第三次同哈希收编应仍幂等 vid=%d created=false, got vid=%d created=%v err=%v", vid1, vid3, created3, err)
	}

	// 零重复计版本：该目标版本行数恒为 1
	var cnt int
	if err := db.QueryRow(`SELECT COUNT(*) FROM config_versions WHERE target_id=?`, targetID).Scan(&cnt); err != nil {
		t.Fatalf("count: %v", err)
	}
	if cnt != 1 {
		t.Fatalf("同哈希重复收编不得重复计版本：版本行数应 1, got %d", cnt)
	}

	// 既有版本仍可读（上层 GetConfigVersion 通道不 404）
	ver, err := db.GetConfigVersion(vid1)
	if err != nil || ver == nil {
		t.Fatalf("既有版本应可读: %v", err)
	}
}

func TestCreateAdoptedVersionDifferentHashCreatesNew(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "ft2-fix"}
	targetID, err := db.EnsureConfigTarget(nil, "external_generation_target",
		"/opt/testbed/snmp.yml", "yaml")
	if err != nil {
		t.Fatalf("create target: %v", err)
	}

	const contentA = "modules:\n  ifx: walk: [1.3.6.1]\n"
	const contentB = "modules:\n  ify: walk: [1.3.6.1.2]\n"

	vidA, createdA, err := db.CreateAdoptedVersion(targetID, contentA, nil, false, nil, nil, actor)
	if err != nil || !createdA {
		t.Fatalf("adopt A: err=%v created=%v", err, createdA)
	}
	vidB, createdB, err := db.CreateAdoptedVersion(targetID, contentB, nil, false, nil, nil, actor)
	if err != nil || !createdB {
		t.Fatalf("adopt B: err=%v created=%v", err, createdB)
	}
	if vidB == vidA {
		t.Fatal("异内容收编应建新版本行（幂等只对同哈希）")
	}
	var cnt int
	if err := db.QueryRow(`SELECT COUNT(*) FROM config_versions WHERE target_id=?`, targetID).Scan(&cnt); err != nil {
		t.Fatalf("count: %v", err)
	}
	if cnt != 2 {
		t.Fatalf("异内容两次收编应两行版本, got %d", cnt)
	}
}

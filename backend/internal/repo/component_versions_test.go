// component_versions_test.go —— 默认版恰一/入库不抢默认/改默认审计（VS-4；task-verstyle）。
package repo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func verstyleTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "verstyle.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	ts := int64(1735488000)
	if _, err := db.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
	    VALUES(1,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart','[]',?)`, ts); err != nil {
		t.Fatalf("种子组件: %v", err)
	}
	return db
}

func insertVer(t *testing.T, db *DB, version string) int64 {
	t.Helper()
	res, err := db.Exec(`INSERT INTO component_versions(component_id,version,image_digest,digest_pending,
	    ports,depends_on,config_templates,effect_mode,created_at)
	    VALUES(1,?,?,?, '[]','[]','[]','restart',1735488000)`, version,
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 0)
	if err != nil {
		t.Fatalf("插版本 %s: %v", version, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("版本 id: %v", err)
	}
	return id
}

// Test0012BackfillOnExistingData 真实升级路径：0011 及以前建库+既有锁版数据 → 单独执行 0012
// → 回填每组件恰一默认（版本号最大行）+部分唯一索引生效。
func Test0012BackfillOnExistingData(t *testing.T) {
	// 临时迁移目录只放 0011 及以前（模拟升级前库）
	pre := t.TempDir()
	entries, err := filepath.Glob(filepath.Join("..", "..", "migrations", "*.sql"))
	if err != nil {
		t.Fatalf("列迁移: %v", err)
	}
	for _, p := range entries {
		base := filepath.Base(p)
		if strings.Compare(base, "0012") < 0 {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("读迁移 %s: %v", base, err)
			}
			if err := os.WriteFile(filepath.Join(pre, base), b, 0o644); err != nil {
				t.Fatalf("拷迁移 %s: %v", base, err)
			}
		}
	}
	db, err := Open(filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, pre); err != nil {
		t.Fatalf("迁移（0011 止）: %v", err)
	}
	ts := int64(1735488000)
	if _, err := db.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
	    VALUES(1,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart','[]',?)`, ts); err != nil {
		t.Fatalf("种子组件: %v", err)
	}
	for _, v := range []string{"v0.30.0", "v0.31.0"} {
		if _, err := db.Exec(`INSERT INTO component_versions(component_id,version,image_digest,digest_pending,
		    ports,depends_on,config_templates,effect_mode,created_at)
		    VALUES(1,?,?,0, '[]','[]','[]','restart',?)`, v,
			"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", ts); err != nil {
			t.Fatalf("插版本 %s: %v", v, err)
		}
	}
	// 升级：migrate.Run 跑全量迁移目录（0012..0015 按序补应用——已应用版本自动跳过；
	// 与服务真实升级语义一致：升级=应用全部在途迁移，非只跳 0012 一张）
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("升级迁移（0012 起）: %v", err)
	}
	def, err := db.DefaultVersion(1)
	if err != nil || def == nil {
		t.Fatalf("回填后应有默认版: %v", err)
	}
	if def.Version != "v0.31.0" {
		t.Fatalf("默认版应为版本号最大行 v0.31.0，实得 %s", def.Version)
	}
	// 部分唯一索引：同组件第二个 is_default=1 必败
	if _, err := db.Exec(`INSERT INTO component_versions(component_id,version,image_digest,digest_pending,
	    ports,depends_on,config_templates,effect_mode,is_default,created_at)
	    VALUES(1,'v0.29.0','aa',0, '[]','[]','[]','restart',1,?)`, ts); err == nil {
		t.Fatalf("恰一部分唯一索引未生效：同组件第二个默认版插入成功")
	}
}

// TestImportDoesNotGrabDefault 入库不自动抢默认（VS-4）；组件无默认版首版成为默认。
func TestImportDoesNotGrabDefault(t *testing.T) {
	db := verstyleTestDB(t)
	existing := insertVer(t, db, "v0.31.0") // 手插行不经过迁移回填——显式建立默认版
	actor := AuditActor{Name: "verstyle-test"}
	if err := db.SetDefaultVersionWithAudit(1, existing, actor); err != nil {
		t.Fatalf("建立既有默认: %v", err)
	}
	vid, err := db.ImportVersionWithAudit(1, ImportVersionInput{
		Version: "v0.32.0", ImageDigest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Note: "官方 checksums 原值（测试）",
	}, actor)
	if err != nil {
		t.Fatalf("入库: %v", err)
	}
	v, err := db.GetVersionByID(1, vid)
	if err != nil || v == nil {
		t.Fatalf("入库回读: %v", err)
	}
	if v.IsDefault != 0 {
		t.Fatalf("新锁版不自动抢默认（VS-4），实得 is_default=%d", v.IsDefault)
	}
	// 无默认组件首版 → 成为默认
	if _, err := db.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
	    VALUES(2,'telegraf','telegraf','seed','scrape','standard','pending_verify','[]',1735488000)`); err != nil {
		t.Fatalf("种子组件2: %v", err)
	}
	tid, err := db.ImportVersionWithAudit(2, ImportVersionInput{
		Version: "v1.40.2", ImageDigest: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
	}, actor)
	if err != nil {
		t.Fatalf("首版入库: %v", err)
	}
	tv, _ := db.GetVersionByID(2, tid)
	if tv == nil || tv.IsDefault != 1 {
		t.Fatalf("无默认组件首版应成为默认版（恰一语义），实得 %+v", tv)
	}
}

// TestSetDefaultFlipAndAudit 改默认：清旧设新翻转+审计行在；重复设同一版幂等。
func TestSetDefaultFlipAndAudit(t *testing.T) {
	db := verstyleTestDB(t)
	insertVer(t, db, "v0.30.0")
	v2 := insertVer(t, db, "v0.31.0")
	actor := AuditActor{Name: "verstyle-test"}
	if err := db.SetDefaultVersionWithAudit(1, v2, actor); err != nil {
		t.Fatalf("改默认: %v", err)
	}
	def, _ := db.DefaultVersion(1)
	if def == nil || def.ID != v2 {
		t.Fatalf("默认版应翻转为 id=%d，实得 %+v", v2, def)
	}
	// 恰一：默认行数=1
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM component_versions WHERE component_id=1 AND is_default=1`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("恰一约束破坏: n=%d err=%v", n, err)
	}
	// 审计行在
	var action string
	if err := db.QueryRow(`SELECT action FROM audit_log WHERE action='component_version_default_set' ORDER BY id DESC LIMIT 1`).Scan(&action); err != nil || action != "component_version_default_set" {
		t.Fatalf("审计行缺失: %v %s", err, action)
	}
	// 幂等：重复设同版不报错
	if err := db.SetDefaultVersionWithAudit(1, v2, actor); err != nil {
		t.Fatalf("重复设默认应幂等: %v", err)
	}
	// 越权归属：不归属该组件的版本 id 拒绝
	if _, err := db.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
	    VALUES(3,'vmagent','vmagent','seed','scrape','core','pending_verify','[]',1735488000)`); err != nil {
		t.Fatalf("种子组件3: %v", err)
	}
	if err := db.SetDefaultVersionWithAudit(3, v2, actor); err == nil {
		t.Fatalf("跨组件改默认应拒绝")
	}
}

// TestImportDuplicateConflict 入库同版本冲突如实报错（唯一约束不静默吞）。
func TestImportDuplicateConflict(t *testing.T) {
	db := verstyleTestDB(t)
	actor := AuditActor{Name: "verstyle-test"}
	in := ImportVersionInput{Version: "v0.32.0", ImageDigest: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"}
	if _, err := db.ImportVersionWithAudit(1, in, actor); err != nil {
		t.Fatalf("首次入库: %v", err)
	}
	if _, err := db.ImportVersionWithAudit(1, in, actor); err == nil {
		t.Fatalf("重复入库应冲突报错")
	}
}

// 追加段（U241-9）：版本归一与比较器单测（修复一/三的机器面防回退）。
func TestCanonicalVersion(t *testing.T) {
	cases := map[string]string{
		"v13.3.0": "13.3.0", "13.3.0": "13.3.0",
		"v0.11.0": "0.11.0", "0.11.0": "0.11.0",
		"  v9.20.0  ":     "9.20.0",
		"vv1.0":           "vv1.0",  // 非 v+数字不剥
		"va1.0":           "va1.0",  // v 后非数字不剥
		"V1.0.0":          "V1.0.0", // 仅小写 v 剥（口径钉死）
		"source-20261031": "source-20261031",
		"":                "",
	}
	for in, want := range cases {
		if got := CanonicalVersion(in); got != want {
			t.Fatalf("CanonicalVersion(%q)=%q ≠ %q", in, got, want)
		}
	}
	if _, err := NormalizeVersionKey("  "); err == nil {
		t.Fatalf("NormalizeVersionKey 空串应拒")
	}
	if v, err := NormalizeVersionKey("v1.2.3"); err != nil || v != "1.2.3" {
		t.Fatalf("NormalizeVersionKey 归一: v=%q err=%v", v, err)
	}
}

func TestCompareVersions(t *testing.T) {
	cmpPairs := [][3]string{
		{"1.10.1", "1.9.0", ">"}, {"1.9.0", "1.10.1", "<"},
		{"10.0.0", "9.20.0", ">"}, {"9.20.0", "10.0.0", "<"},
		{"v13.3.0", "13.3.0", "="},
		{"13.4.0", "v13.3.0", ">"},
		{"4.8.2-1.el10_1", "4.8.1-1.el10_1", ">"},
		{"1.2.3", "1.2.3.1", "<"},
		{"0.11.0", "0.9.9", ">"},
		{"1.2", "1.02", "="},
		{"source-20261031", "source-20261031", "="},
	}
	for _, c := range cmpPairs {
		got := CompareVersions(c[0], c[1])
		switch c[2] {
		case ">":
			if got <= 0 {
				t.Fatalf("CompareVersions(%q,%q) 应 > 0，实得 %d", c[0], c[1], got)
			}
		case "<":
			if got >= 0 {
				t.Fatalf("CompareVersions(%q,%q) 应 < 0，实得 %d", c[0], c[1], got)
			}
		default:
			if got != 0 {
				t.Fatalf("CompareVersions(%q,%q) 应 = 0，实得 %d", c[0], c[1], got)
			}
		}
	}
	if got := CompareVersions("1.2.3", "1.2.3"); got != 0 {
		t.Fatalf("全等必须 0")
	}
}

// TestListVersionsSemverOrder H16 回归：版本列表必须按版本号序降序（最新在最上），
// 钉住文本字典序会翻车的两组跨界：1.9.0 < 1.10.0、v1.99 < v1.156；
// 兼查分页切片在排序后取段、默认版标记不随排序漂移。
func TestListVersionsSemverOrder(t *testing.T) {
	db := verstyleTestDB(t)
	for _, v := range []string{"1.9.0", "v1.156", "1.10.0", "v1.99", "2.0.0", "1.10.1"} {
		insertVer(t, db, v)
	}
	out, total, err := db.ListVersions(1, 1, 200)
	if err != nil {
		t.Fatalf("ListVersions: %v", err)
	}
	// 期望序按分段数值语义：1.99 的次段 99 > 1.10.1 的次段 10，故 v1.99 在 1.10.1 之上；
	// 文本字典序的错法是 v1.99 压过 v1.156、1.9.0 压过 1.10.0——两处都不得复现。
	want := []string{"2.0.0", "v1.156", "v1.99", "1.10.1", "1.10.0", "1.9.0"}
	if total != len(want) || len(out) != len(want) {
		t.Fatalf("total/len 不符: total=%d len=%d", total, len(out))
	}
	for i, w := range want {
		if out[i].Version != w {
			t.Fatalf("第 %d 位应为 %s, 得 %s（全序: %v）", i, w, out[i].Version, out)
		}
	}
	// 分页：pageSize=2 的第 2 页应是排序后的第 3–4 位
	page2, _, err := db.ListVersions(1, 2, 2)
	if err != nil || len(page2) != 2 || page2[0].Version != "v1.99" || page2[1].Version != "1.10.1" {
		t.Fatalf("分页切片不符: %+v err=%v", page2, err)
	}
	// CompareVersions 跨界直查（与列表同口径）
	if CompareVersions("1.9.0", "1.10.0") >= 0 || CompareVersions("v1.99", "v1.156") >= 0 {
		t.Fatal("CompareVersions 跨界判定错误")
	}
}

// TestPickDockerRecommended H17 回归：推荐=已锁定镜像版本里最新的一版
// （版本号序、非列表序）；最新版未锁定要跳过取次新锁定版；digest_pending
// 的不算锁定；全无锁定版=nil（如实无推荐）。
func TestPickDockerRecommended(t *testing.T) {
	mk := func(id int64, ver, oci string, pending int) model.ComponentVersion {
		return model.ComponentVersion{ID: id, Version: ver, ImageDigestOCI: oci, DigestPending: pending}
	}
	// 乱序输入：最新版 1.10.0 未锁定 → 应取已锁定的 1.9.0 而非字典序更大的未锁版
	vs := []model.ComponentVersion{
		mk(1, "1.9.0", "sha256:a", 0),
		mk(2, "1.10.0", "", 0),
		mk(3, "1.8.0", "sha256:b", 0),
	}
	if rec := PickDockerRecommended(vs); rec == nil || rec.Version != "1.9.0" {
		t.Fatalf("应推荐 1.9.0, 得 %+v", rec)
	}
	// 多个锁定版取版本号序最新（v1.156 > v1.99）
	vs2 := []model.ComponentVersion{
		mk(1, "v1.99", "sha256:a", 0),
		mk(2, "v1.156", "sha256:b", 0),
	}
	if rec := PickDockerRecommended(vs2); rec == nil || rec.Version != "v1.156" {
		t.Fatalf("应推荐 v1.156, 得 %+v", rec)
	}
	// digest_pending=1 的锁定不算数
	vs3 := []model.ComponentVersion{
		mk(1, "2.0.0", "sha256:a", 1),
		mk(2, "1.0.0", "sha256:b", 0),
	}
	if rec := PickDockerRecommended(vs3); rec == nil || rec.Version != "1.0.0" {
		t.Fatalf("pending 应跳过、推荐 1.0.0, 得 %+v", rec)
	}
	// 全无锁定 → nil
	vs4 := []model.ComponentVersion{mk(1, "2.0.0", "", 0), mk(2, "1.0.0", "", 0)}
	if rec := PickDockerRecommended(vs4); rec != nil {
		t.Fatalf("无锁定版应 nil, 得 %+v", rec)
	}
}

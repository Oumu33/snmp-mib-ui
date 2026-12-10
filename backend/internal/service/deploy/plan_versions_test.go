// plan_versions_test.go —— 版本钉定解析单测（组件版本可选线 2026-10-31）：
//
//	① 钉定合法路径：锁定版本钉住 → ResolvedPlan.Versions 随行、digest_pending 不显形；
//	② digest_pending 语义：未钉定（计划内无锁定版本）→ 显形，钉定后消失（只在真无锁定版本时出现）；
//	③ 钉定校验：版本不存在/不属于该组件/版本引用的组件不在计划内 → UserError 422 族；
//	④ 计划哈希：无钉定保持空版本计划位（WP-02 基线逐字节兼容）；钉定进哈希原文且同入参稳定、版本变则哈希变。
//
// 库为临时库（migrations 真跑）；组件/主机/版本行直插（夹具自持，不依赖种子文件）。
package deploy

import (
	"fmt"
	"testing"
	"time"

	"mibui-fusion/backend/internal/repo"
)

// planVersionFixtures 两组件（comp-b 依赖 comp-a）+ comp-a 一条锁定版本；返回 (db, compA版本ID, compA第二版本ID)。
func planVersionFixtures(t *testing.T) (*repo.DB, int64, int64) {
	t.Helper()
	db := engineTestDB(t)
	ts := time.Now().UTC().UnixMilli()
	digest := fmt.Sprintf("%064d", 1)
	for _, c := range []struct {
		key       string
		dependsOn string
	}{
		{"comp-a", "[]"},
		{"comp-b", `["comp-a"]`},
	} {
		if _, err := db.Exec(`INSERT INTO components(key,name,display_name,role,origin,optional,tier,category,
		    description,image_ref,image_source_tag,digest_pending,data_mode_applies,health_probe,ports,
		    depends_on,config_files,effect_mode,scan_evidence,created_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.key, c.key, c.key, "测试组件", "seed", 0, "standard", "test", "测试组件", "test/image", "latest",
			1, 0, "{}", "[]", c.dependsOn, "[]", "restart", "{}", ts); err != nil {
			t.Fatalf("插组件 %s: %v", c.key, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO hosts(name,mgmt_ip,ssh_port,ssh_user,os,arch,site,agent_expected,status,remark,created_at,updated_at)
	    VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		"plan-version-host", "10.255.0.99", 22, "root", "Linux", "amd64", "", 0, "active", "版本钉定单测夹具", ts, ts); err != nil {
		t.Fatalf("插主机: %v", err)
	}
	var compA int64
	if err := db.QueryRow(`SELECT id FROM components WHERE key='comp-a'`).Scan(&compA); err != nil {
		t.Fatalf("取 comp-a id: %v", err)
	}
	insVersion := func(version string) int64 {
		t.Helper()
		res, err := db.Exec(`INSERT INTO component_versions(component_id,version,image_digest,digest_pending,
		    ports,depends_on,config_templates,effect_mode,created_at) VALUES(?,?,?,0,'[]','[]','[]','restart',?)`,
			compA, version, digest, ts)
		if err != nil {
			t.Fatalf("插版本 %s: %v", version, err)
		}
		vid, err := res.LastInsertId()
		if err != nil {
			t.Fatalf("取版本 id: %v", err)
		}
		return vid
	}
	return db, insVersion("v1.2.3"), insVersion("v4.5.6")
}

func TestResolvePlanVersionPinning(t *testing.T) {
	db, vidA, _ := planVersionFixtures(t)
	r := &PlanResolver{DB: db}

	// ① 钉定合法路径：锁定版本随行、digest_pending 不显形（钉住即不再出现）
	res, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{"comp-a": vidA}, nil, []int64{1})
	if err != nil {
		t.Fatalf("钉定解析: %v", err)
	}
	v, ok := res.Versions["comp-a"]
	if !ok || v.Version != "v1.2.3" || v.ID != vidA {
		t.Fatalf("钉定版本应随行: %+v ok=%v", v, ok)
	}
	if res.DigestPending {
		t.Fatalf("钉定锁定版本后 digest_pending 不应显形")
	}

	// ② 未钉定（真无锁定版本）：digest_pending 显形
	res2, err := r.ResolvePlan([]string{"comp-a"}, nil, nil, []int64{1})
	if err != nil {
		t.Fatalf("无钉定解析: %v", err)
	}
	if !res2.DigestPending {
		t.Fatalf("未钉定组件应显形 digest_pending")
	}
	if len(res2.Versions) != 0 {
		t.Fatalf("无钉定时版本表应为空: %+v", res2.Versions)
	}
}

func TestResolvePlanVersionGuards(t *testing.T) {
	db, vidA, _ := planVersionFixtures(t)
	r := &PlanResolver{DB: db}

	// ③a 版本不存在 → version_not_found
	if _, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{"comp-a": 99999}, nil, []int64{1}); err == nil || !isUserErr(err, "version_not_found") {
		t.Fatalf("不存在版本应 version_not_found: %v", err)
	}
	// ③b 版本归属校验：comp-a 的版本钉给 comp-b → version_not_found
	if _, err := r.ResolvePlan([]string{"comp-b"}, map[string]int64{"comp-b": vidA}, nil, []int64{1}); err == nil || !isUserErr(err, "version_not_found") {
		t.Fatalf("跨组件钉版应 version_not_found: %v", err)
	}
	// ③c 版本引用的组件不在计划内（请求 comp-a，钉 comp-b）→ unknown_component
	if _, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{"comp-b": vidA}, nil, []int64{1}); err == nil || !isUserErr(err, "unknown_component") {
		t.Fatalf("计划外钉版应 unknown_component: %v", err)
	}
	// ③d 版本引用的组件不在注册表 → unknown_component
	if _, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{"ghost": vidA}, nil, []int64{1}); err == nil || !isUserErr(err, "unknown_component") {
		t.Fatalf("未知组件钉版应 unknown_component: %v", err)
	}
}

func TestResolvePlanVersionHash(t *testing.T) {
	db, vidA, vidA2 := planVersionFixtures(t)
	r := &PlanResolver{DB: db}

	// ④a 无钉定：哈希与 WP-02 基线同形（空版本计划位）——同入参两次稳定
	base1, err := r.ResolvePlan([]string{"comp-a"}, nil, nil, []int64{1})
	if err != nil {
		t.Fatalf("基线解析: %v", err)
	}
	base2, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{}, nil, []int64{1})
	if err != nil {
		t.Fatalf("空钉定解析: %v", err)
	}
	if base1.PlanHash != base2.PlanHash {
		t.Fatalf("空版本计划位应稳定（WP-02 基线兼容）: %s ≠ %s", base1.PlanHash, base2.PlanHash)
	}

	// ④b 钉定进哈希原文：钉定哈希 ≠ 无钉定哈希；同钉定稳定；版本变则哈希变
	pin1, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{"comp-a": vidA}, nil, []int64{1})
	if err != nil {
		t.Fatalf("钉定解析: %v", err)
	}
	if pin1.PlanHash == base1.PlanHash {
		t.Fatalf("钉定应改变计划哈希（版本是计划内容）")
	}
	pin2, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{"comp-a": vidA}, nil, []int64{1})
	if err != nil {
		t.Fatalf("同钉定再解析: %v", err)
	}
	if pin1.PlanHash != pin2.PlanHash {
		t.Fatalf("同入参（含版本位）哈希应稳定: %s ≠ %s", pin1.PlanHash, pin2.PlanHash)
	}
	pin3, err := r.ResolvePlan([]string{"comp-a"}, map[string]int64{"comp-a": vidA2}, nil, []int64{1})
	if err != nil {
		t.Fatalf("换版本解析: %v", err)
	}
	if pin3.PlanHash == pin1.PlanHash {
		t.Fatalf("版本不同计划哈希应不同")
	}
}

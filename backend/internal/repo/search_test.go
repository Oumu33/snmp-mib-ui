// search_test.go —— 全局搜索库侧投影单测（SPEC B14，task-h1-search）：
// 分组命中/软删排除/关键词字面转义（% 不得当通配）三钉。
package repo

import (
	"strconv"
	"testing"
)

func seedSearchFixtures(t *testing.T, db *DB) {
	t.Helper()
	now := int64(1762000000000)
	stmts := []string{
		`INSERT INTO devices(name,mgmt_ip,vendor,model,status,created_at,updated_at) VALUES('sw-core-01','10.1.0.1','Huawei','S6730','ok',` + searchItoa(now) + `,` + searchItoa(now) + `)`,
		`INSERT INTO devices(name,mgmt_ip,vendor,model,status,created_at,updated_at,deleted_at) VALUES('sw-gone','10.1.0.2','Huawei','S6730','ok',` + searchItoa(now) + `,` + searchItoa(now) + `,` + searchItoa(now) + `)`,
		`INSERT INTO devices(name,mgmt_ip,vendor,status,created_at,updated_at) VALUES('rtr-100%util','10.1.0.3','Cisco','ok',` + searchItoa(now) + `,` + searchItoa(now) + `)`,
		`INSERT INTO hosts(name,mgmt_ip,os,status,created_at,updated_at) VALUES('mon-host-01','10.2.0.1','Ubuntu 24.04','ok',` + searchItoa(now) + `,` + searchItoa(now) + `)`,
		`INSERT INTO hosts(name,mgmt_ip,os,status,created_at,updated_at,deleted_at) VALUES('mon-gone','10.2.0.2','Ubuntu 24.04','ok',` + searchItoa(now) + `,` + searchItoa(now) + `,` + searchItoa(now) + `)`,
		`INSERT INTO components(key,name,display_name,category,created_at) VALUES('vmagent','vmagent','VM Agent','collect',` + searchItoa(now) + `)`,
		`INSERT INTO components(key,name,display_name,category,created_at) VALUES('grafana','grafana','Grafana','display',` + searchItoa(now) + `)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatalf("夹具: %v\n%s", err, s)
		}
	}
}

func searchItoa(v int64) string {
	return strconv.FormatInt(v, 10)
}

func TestSearchGroupsAndSoftDelete(t *testing.T) {
	db := syncTestDB(t)
	seedSearchFixtures(t, db)

	devs, err := db.SearchDevices("huawei", 10)
	if err != nil {
		t.Fatalf("SearchDevices: %v", err)
	}
	if len(devs) != 1 || devs[0].Name != "sw-core-01" {
		t.Fatalf("设备组应只命中未删的 sw-core-01，实得 %+v", devs)
	}
	hosts, err := db.SearchHosts("ubuntu", 10)
	if err != nil {
		t.Fatalf("SearchHosts: %v", err)
	}
	if len(hosts) != 1 || hosts[0].Name != "mon-host-01" {
		t.Fatalf("主机组应只命中未删的 mon-host-01，实得 %+v", hosts)
	}
	comps, err := db.SearchComponents("vmagent", 10)
	if err != nil {
		t.Fatalf("SearchComponents: %v", err)
	}
	if len(comps) != 1 || comps[0].Key != "vmagent" {
		t.Fatalf("组件组应命中 vmagent，实得 %+v", comps)
	}
	// limit 钳制：q=0. 可命中两台设备（IP 子串），limit=1 只回 1。
	devs, _ = db.SearchDevices("10.1.0.", 1)
	if len(devs) != 1 {
		t.Fatalf("limit=1 应只回 1 行，实得 %d", len(devs))
	}
}

func TestSearchKeywordEscapedLiterally(t *testing.T) {
	db := syncTestDB(t)
	seedSearchFixtures(t, db)
	// q="%" 若被当通配会命中全部设备；字面口径只应命中名字含 % 的 rtr-100%util。
	devs, err := db.SearchDevices("%", 10)
	if err != nil {
		t.Fatalf("SearchDevices: %v", err)
	}
	if len(devs) != 1 || devs[0].Name != "rtr-100%util" {
		t.Fatalf("%% 须按字面匹配，实得 %+v", devs)
	}
	// q="_" 同理：无下划线设备名才对（夹具名用连字符）——应 0 命中而非通配全中。
	devs, _ = db.SearchDevices("_", 10)
	if len(devs) != 0 {
		t.Fatalf("_ 须按字面匹配，实得 %+v", devs)
	}
}

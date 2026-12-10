// version_updates_test.go —— 件8① 新版提醒单测：判定四态（可升级/官方新版未入库/已最新/未知）、
// 版本号数值序（1.10 > 1.9，禁字典序）、官方 tag 归一（预发布不计、库内已有不重复计）、
// 以及 GET /api/version-updates 读库全链（指定 item 与缺省取配置管理清单两路）。零网络（不开 include_upstream）。
package api

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func vuTestVersions() []model.ComponentVersion {
	return []model.ComponentVersion{
		{ID: 1, Version: "1.9.0", DigestPending: 0, IsDefault: 1, VerifyStatus: "verified"},
		{ID: 2, Version: "1.10.0", DigestPending: 0, VerifyStatus: "pending_verify"},
		{ID: 3, Version: "1.11.0", DigestPending: 1, VerifyStatus: "pending_verify"},
	}
}

func TestJudgeVersionUpdateUpgradable(t *testing.T) {
	v := judgeVersionUpdate("vmagent", "1.9.0", vuTestVersions(), nil, false, "")
	if v.Status != vuStatusUpgradable {
		t.Fatalf("1.9.0 有更新的锁定版 1.10.0，应 upgradable，实得 %s", v.Status)
	}
	if v.LatestLockedVersion == nil || *v.LatestLockedVersion != "1.10.0" || v.LatestLockedVersionID == nil || *v.LatestLockedVersionID != 2 {
		t.Fatalf("最新可选版本应为 1.10.0（数值序，非字典序 1.9.0）: %+v", v)
	}
	if v.NewerLockedCount != 1 || v.LatestLockedIsDefault {
		t.Fatalf("更新锁定版计数/默认版标记不符: %+v", v)
	}
	if v.LatestPendingVersion == nil || *v.LatestPendingVersion != "1.11.0" || !v.UnlockedNewer {
		t.Fatalf("库内待锁 1.11.0 应显形为未入库新版: %+v", v)
	}
	if v.Basis != "library" || v.UpstreamChecked {
		t.Fatalf("未开官方对照时 basis 应为 library: %+v", v)
	}
}

func TestJudgeVersionUpdateUpstreamOnly(t *testing.T) {
	// 当前已是最新锁定版；库内待锁 1.11.0 → 官方有新版未入库
	v := judgeVersionUpdate("vmagent", "1.10.0", vuTestVersions(), nil, false, "")
	if v.Status != vuStatusUpstreamOnly || v.NewerLockedCount != 0 {
		t.Fatalf("应 upstream_only: %+v", v)
	}
	// 只有锁定版 + 官方对照：预发布 tag 不计、库内已有版本不重复计、旧版不计
	locked := []model.ComponentVersion{{ID: 1, Version: "1.9.0"}, {ID: 2, Version: "1.10.0"}}
	v = judgeVersionUpdate("vmagent", "v1.10.0", locked, []string{"v1.13.0-rc1", "v1.12.0", "v1.10.0", "v1.2.0"}, true, "")
	if v.Status != vuStatusUpstreamOnly {
		t.Fatalf("官方 1.12.0 未入库应 upstream_only: %+v", v)
	}
	if v.LatestUpstreamVersion == nil || *v.LatestUpstreamVersion != "1.12.0" {
		t.Fatalf("官方最新稳定版应为 1.12.0（rc 不计）: %+v", v.LatestUpstreamVersion)
	}
	if v.LatestPendingVersion != nil || v.Basis != "library+upstream" {
		t.Fatalf("库内无待锁版、basis 应含 upstream: %+v", v)
	}
}

func TestJudgeVersionUpdateLatestAndUnknown(t *testing.T) {
	locked := []model.ComponentVersion{{ID: 1, Version: "1.9.0"}, {ID: 2, Version: "1.10.0"}}
	v := judgeVersionUpdate("vmagent", "1.10.0", locked, nil, false, "")
	if v.Status != vuStatusLatest || v.UnlockedNewer || v.LatestUpstreamVersion != nil {
		t.Fatalf("应 latest: %+v", v)
	}
	if v.Reason == "" {
		t.Fatalf("latest 应注明判定范围（未核对官方对照）")
	}
	// 当前版本比库内都新（手工装的新版）→ latest，不倒推「可升级」
	if v := judgeVersionUpdate("vmagent", "1.20.0", locked, nil, false, ""); v.Status != vuStatusLatest || v.NewerLockedCount != 0 {
		t.Fatalf("当前高于库内应 latest: %+v", v)
	}
	// 未登记版本 → unknown（不涂绿）；仍给出最新可选版本号
	v = judgeVersionUpdate("vmagent", "", locked, nil, false, "")
	if v.Status != vuStatusUnknown || v.LatestLockedVersion == nil || *v.LatestLockedVersion != "1.10.0" {
		t.Fatalf("未登记版本应 unknown 且仍报最新可选版本: %+v", v)
	}
	// 零版本组件：无锁定版=nil，如实空
	v = judgeVersionUpdate("topology", "1.0.0", nil, nil, false, "")
	if v.Status != vuStatusLatest || v.LatestLockedVersion != nil {
		t.Fatalf("零版本组件应 latest 且最新可选为空: %+v", v)
	}
}

func TestJudgeVersionUpdateNumericOrder(t *testing.T) {
	// 字典序会把 1.9.x 排在 1.10.x 之上；数值序 1.10.2 才是最新
	vers := []model.ComponentVersion{{ID: 5, Version: "1.9.9"}, {ID: 6, Version: "1.10.2"}, {ID: 7, Version: "1.10.10"}, {ID: 8, Version: "1.2.0"}}
	v := judgeVersionUpdate("x", "1.9.9", vers, nil, false, "")
	if v.LatestLockedVersion == nil || *v.LatestLockedVersion != "1.10.10" || v.NewerLockedCount != 2 {
		t.Fatalf("数值序：最新应 1.10.10、更新版 2 个: %+v", v)
	}
}

func TestParseVersionUpdateItems(t *testing.T) {
	items, bad := parseVersionUpdateItems([]string{"vmagent:1.9.0", "vmagent:1.9.0", "grafana:", " loki : 3.0.0 "})
	if bad != "" || len(items) != 3 {
		t.Fatalf("去重后应 3 条: %v %q", items, bad)
	}
	if items[2].ComponentKey != "loki" || items[2].CurrentVersion != "3.0.0" {
		t.Fatalf("应去空白: %+v", items[2])
	}
	if _, bad := parseVersionUpdateItems([]string{":1.0"}); bad == "" {
		t.Fatalf("空组件 key 应报错")
	}
}

type vuResp struct {
	Data   []versionUpdateOut `json:"data"`
	Counts map[string]int     `json:"counts"`
	Total  int                `json:"total"`
}

func TestHandleVersionUpdatesFromDB(t *testing.T) {
	s := auditTestServer(t)
	ts := time.Now().UTC().UnixMilli()
	hex := "aa11bb22cc33dd44ee55ff6600112233445566778899aabbccddeeff00112233"
	if _, err := s.DB.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
	   VALUES(70,'vu-comp','vu-comp','seed','test','standard','restart','[]',?)`, ts); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	for _, row := range []struct {
		id      int64
		ver     string
		pending int
	}{{7001, "1.9.0", 0}, {7002, "1.10.0", 0}, {7003, "1.11.0", 1}} {
		if _, err := s.DB.Exec(`INSERT INTO component_versions(id,component_id,version,image_digest,digest_pending,effect_mode,created_at)
		   VALUES(?,70,?,?,?,'restart',?)`, row.id, row.ver, hex, row.pending, ts); err != nil {
			t.Fatalf("种版本: %v", err)
		}
	}
	hostID, err := s.DB.CreateHostWithAudit(repo.HostWriteParams{Name: "vu-host", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "root"},
		repo.AuditActor{Name: "vu-test"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,expected_version,
	   agent_managed,unit_name,container_name,status,created_at,updated_at)
	   VALUES(7101,70,?,'vu-comp','na','1.9.0',0,'mibui-vu-comp.service','','running',?,?)`, hostID, ts, ts); err != nil {
		t.Fatalf("种实例: %v", err)
	}

	// 指定 item：可升级 / 官方新版未入库 / 组件不在册
	w := callEndpoint(t, s, s.handleVersionUpdates, model.RoleViewer, "GET",
		"/api/version-updates?item=vu-comp:1.9.0&item=vu-comp:1.10.0&item=nope:1.0.0", "")
	if w.Code != http.StatusOK {
		t.Fatalf("应 200: %d %s", w.Code, w.Body.String())
	}
	var r vuResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解码: %v", err)
	}
	got := map[string]versionUpdateOut{}
	for _, d := range r.Data {
		got[d.ComponentKey+"@"+d.CurrentVersion] = d
	}
	if got["vu-comp@1.9.0"].Status != vuStatusUpgradable || got["vu-comp@1.10.0"].Status != vuStatusUpstreamOnly ||
		got["nope@1.0.0"].Status != vuStatusUnknown {
		t.Fatalf("三态不符: %+v", got)
	}
	if lv := got["vu-comp@1.9.0"].LatestLockedVersion; lv == nil || *lv != "1.10.0" {
		t.Fatalf("最新可选版本应 1.10.0: %v", lv)
	}
	if r.Counts[vuStatusUpgradable] != 1 || r.Total != 3 {
		t.Fatalf("计数不符: %+v", r)
	}

	// 缺省：取配置管理清单在场实例（组件+登记版本）
	w = callEndpoint(t, s, s.handleVersionUpdates, model.RoleViewer, "GET", "/api/version-updates", "")
	r = vuResp{}
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || w.Code != http.StatusOK {
		t.Fatalf("缺省路径应 200: %d %v", w.Code, err)
	}
	if r.Total != 1 || r.Data[0].ComponentKey != "vu-comp" || r.Data[0].CurrentVersion != "1.9.0" || r.Data[0].Status != vuStatusUpgradable {
		t.Fatalf("缺省应只含在场实例 vu-comp@1.9.0 且可升级: %+v", r.Data)
	}

	// 非法 item → 400
	if w := callEndpoint(t, s, s.handleVersionUpdates, model.RoleViewer, "GET", "/api/version-updates?item=:1", ""); w.Code != http.StatusBadRequest {
		t.Fatalf("非法 item 应 400: %d", w.Code)
	}
}

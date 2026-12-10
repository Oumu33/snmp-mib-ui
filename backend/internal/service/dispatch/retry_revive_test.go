package dispatch

// retry_revive_test.go —— 缺陷 35 回归（2026-11-29）：终态版本受控重试。
// 背景：UNIQUE(target_id,content_hash) 下同内容永远生不出新版本；旧口径对 rolled_back/
// verify_failed 版本一律 409 version_terminal，内容正确却因终判时序判败的版本被永久
// 锁死（ 单 396/398 实证）。修复后：最新订单终态失败＋版本终态失败 → Plan 复活
// generated、按新尝试（attempt+1）全闸建单；superseded 仍 409 不许复用。

import (
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func forceLineage(t *testing.T, f *fixture, orderStatus, verStatus string) {
	t.Helper()
	ver, err := f.db.GetConfigVersion(f.verID)
	if err != nil || ver == nil || ver.DeployOrderID == nil {
		t.Fatalf("读版本世系: ver=%v err=%v", ver, err)
	}
	if _, err := f.db.Exec(`UPDATE deploy_orders SET status=? WHERE id=?`, orderStatus, *ver.DeployOrderID); err != nil {
		t.Fatalf("改订单状态: %v", err)
	}
	if _, err := f.db.Exec(`UPDATE config_versions SET status=? WHERE id=?`, verStatus, f.verID); err != nil {
		t.Fatalf("改版本状态: %v", err)
	}
}

func TestPlanRetryRevivesRolledBackVersion(t *testing.T) {
	f := newFixture(t, "")
	actor := repo.AuditActor{Name: "dispatch-test"}
	oid1, replay, _, err := f.svc.Plan(f.verID, baseReq(f), actor)
	if err != nil {
		t.Fatalf("首发建单: %v", err)
	}
	if replay || oid1 == 0 {
		t.Fatalf("首发应新建单，实得 oid=%d replay=%v", oid1, replay)
	}
	forceLineage(t, f, "failed", model.CVStatusRolledBack)

	oid2, replay2, report, err := f.svc.Plan(f.verID, baseReq(f), actor)
	if err != nil {
		t.Fatalf("终态重试应放行，实得: %v", err)
	}
	if replay2 || oid2 == 0 || oid2 == oid1 {
		t.Fatalf("重试应新建尝试单，实得 oid2=%d replay=%v（旧单 %d）", oid2, replay2, oid1)
	}
	found := false
	for _, c := range report.Checks {
		if c.Code == "version_retry_revive" && c.Result == "pass" {
			found = true
		}
	}
	if !found {
		t.Fatalf("报告应含 version_retry_revive 检查行，实得 %+v", report.Checks)
	}
	ver, err := f.db.GetConfigVersion(f.verID)
	if err != nil || ver == nil {
		t.Fatalf("读版本: %v", err)
	}
	if ver.Status != model.CVStatusDispatched {
		t.Fatalf("重试建单后版本应为 dispatched，实得 %s", ver.Status)
	}
	ord, err := f.db.GetOrder(oid2)
	if err != nil || ord == nil {
		t.Fatalf("读新单: %v", err)
	}
	var plan model.DispatchTargetPlan
	if err := json.Unmarshal(ord.Targets, &plan); err != nil {
		t.Fatalf("解析新单计划: %v", err)
	}
	if plan.Attempt != 2 || plan.SupersedesOrderID != oid1 {
		t.Fatalf("新单应为 attempt=2 取代旧单 %d，实得 attempt=%d supersedes=%d", oid1, plan.Attempt, plan.SupersedesOrderID)
	}
}

func TestPlanRetryRevivesVerifyFailedVersion(t *testing.T) {
	f := newFixture(t, "")
	actor := repo.AuditActor{Name: "dispatch-test"}
	oid1, _, _, err := f.svc.Plan(f.verID, baseReq(f), actor)
	if err != nil {
		t.Fatalf("首发建单: %v", err)
	}
	forceLineage(t, f, "failed", model.CVStatusVerifyFailed)
	oid2, replay2, _, err := f.svc.Plan(f.verID, baseReq(f), actor)
	if err != nil {
		t.Fatalf("verify_failed 重试应放行，实得: %v", err)
	}
	if replay2 || oid2 == oid1 || oid2 == 0 {
		t.Fatalf("重试应新建单，实得 oid2=%d replay=%v", oid2, replay2)
	}
}

func TestPlanSupersededStillTerminal(t *testing.T) {
	f := newFixture(t, "")
	actor := repo.AuditActor{Name: "dispatch-test"}
	if _, _, _, err := f.svc.Plan(f.verID, baseReq(f), actor); err != nil {
		t.Fatalf("首发建单: %v", err)
	}
	forceLineage(t, f, "failed", model.CVStatusSuperseded)
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), actor)
	ge := gateCode(t, err)
	if ge.Code != "version_terminal" || ge.HTTP != 409 {
		t.Fatalf("superseded 应 409 version_terminal，实得 %+v", ge)
	}
}

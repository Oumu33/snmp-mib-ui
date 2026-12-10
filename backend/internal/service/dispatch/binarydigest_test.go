// binarydigest_test.go —— 组件二进制 digest 复核闸单测（P5/G-B2-2；2026-11-06）：
// 错版阻断（got≠want → 422 component_binary_mismatch，零建单零状态迁移）、
// 二进制不可读阻断（component_binary_unreadable）、注册表无锁定值不适用如实注记（不冒充一致）、
// 一致放行（pass 行如实回显登记版本与验态）。全部临时库+fake 通道，零真实网络。
package dispatch

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// TestComponentBinaryDigestMismatchBlocks 目标机实算 ≠ 注册表锁定 → 422 component_binary_mismatch，
// 建单不发生（deploy_orders 零行）、版本状态不迁移（generated 原样）。
func TestComponentBinaryDigestMismatchBlocks(t *testing.T) {
	f := newFixture(t, "")
	// 注册表覆写为「旧登记 T14 构建物」形态（≠ fake 通道远端哈希 fixtureBinDigest——G-B2-2 原型）
	if _, err := f.db.Exec(`UPDATE component_versions SET image_digest='2158a94d00d46f93016f1f1a0820a781dc4389f2a92e7636938d927a56923003' WHERE component_id=9`); err != nil {
		t.Fatalf("覆写注册表 digest: %v", err)
	}
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	ge := gateCode(t, err)
	if ge.Code != "component_binary_mismatch" || ge.HTTP != 422 {
		t.Fatalf("应 422 component_binary_mismatch，实得 %s/%d: %v", ge.Code, ge.HTTP, ge)
	}
	if len(ge.Details) != 2 || !strings.HasPrefix(ge.Details[0], "got=") || !strings.HasPrefix(ge.Details[1], "want=") {
		t.Fatalf("拦截明细应含 got=/want= 完整双值: %v", ge.Details)
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM deploy_orders`).Scan(&n); err != nil {
		t.Fatalf("订单计数: %v", err)
	}
	if n != 0 {
		t.Fatalf("错版阻断后不应有订单行，实得 %d", n)
	}
	v, _ := f.db.GetConfigVersion(f.verID)
	if v.Status != model.CVStatusGenerated {
		t.Fatalf("版本状态应保持 generated（登记未发生），实得 %s", v.Status)
	}
}

// TestComponentBinaryDigestUnreadableBlocks 目标机二进制 sha256sum 不可读（缺失/通道失败）→
// 422 component_binary_unreadable——校验环境坏了就停单报错，禁降级放行。
func TestComponentBinaryDigestUnreadableBlocks(t *testing.T) {
	f := newFixture(t, "")
	delete(f.chanTmp.remoteHashes, fixtureBinaryPath) // fake 通道对二进制路径返回 not found
	_, _, _, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	ge := gateCode(t, err)
	if ge.Code != "component_binary_unreadable" || ge.HTTP != 422 {
		t.Fatalf("应 422 component_binary_unreadable，实得 %s/%d: %v", ge.Code, ge.HTTP, ge)
	}
	if len(ge.Details) != 1 || !strings.Contains(ge.Details[0], fixtureBinaryPath) {
		t.Fatalf("拦截明细应含二进制路径: %v", ge.Details)
	}
}

// TestComponentBinaryDigestUnregisteredNotApplicable 注册表无锁定值（无默认版）→
// 本闸不适用：pass 行如实注记（无登记值可比对，不冒充一致），链路照常建单。
func TestComponentBinaryDigestUnregisteredNotApplicable(t *testing.T) {
	f := newFixture(t, "")
	if _, err := f.db.Exec(`DELETE FROM component_versions WHERE component_id=9`); err != nil {
		t.Fatalf("清空版本注册: %v", err)
	}
	orderID, replay, report, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("无注册值应不适用放行而非拦截: %v", err)
	}
	if orderID == 0 || replay {
		t.Fatalf("应建新单: order=%d replay=%v", orderID, replay)
	}
	if !hasCheck(report, "component_binary_digest") {
		t.Fatalf("报告应含 component_binary_digest 行: %+v", report.Checks)
	}
	for _, c := range report.Checks {
		if c.Code == "component_binary_digest" && !strings.Contains(c.Detail, "不适用") {
			t.Fatalf("不适用行应如实注记（不冒充一致）: %+v", c)
		}
	}
}

// TestComponentBinaryDigestMatchPasses 一致放行：pass 行回显登记版本与验态
// （verify_status 如实示出——pending_verify 不涂绿的口径同款）。
func TestComponentBinaryDigestMatchPasses(t *testing.T) {
	f := newFixture(t, "")
	orderID, _, report, err := f.svc.Plan(f.verID, baseReq(f), repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("digest 一致应放行: %v", err)
	}
	if orderID == 0 {
		t.Fatalf("应建单")
	}
	found := false
	for _, c := range report.Checks {
		if c.Code != "component_binary_digest" {
			continue
		}
		found = true
		if c.Result != "pass" || !strings.Contains(c.Detail, "v0.31.0") || !strings.Contains(c.Detail, "verified") {
			t.Fatalf("一致行应 pass 且回显登记版本/验态: %+v", c)
		}
	}
	if !found {
		t.Fatalf("报告应含 component_binary_digest 行: %+v", report.Checks)
	}
}

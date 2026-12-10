// dispatch_test.go —— 下发数据层单测（WP-04 批次二 T2）：config_versions 状态机守卫全表 +
// dispatched/activate 同事务落库（diff 摘要/期望样本变化/旧 active 让位/审计同事务）+ 幂等/越权迁移拦截。
package repo

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func dispatchTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "dispatch.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func TestLegalConfigVersionTransitionGuard(t *testing.T) {
	legal := [][2]string{
		{model.CVStatusGenerated, model.CVStatusDispatched},
		{model.CVStatusDispatched, model.CVStatusVerifying},
		{model.CVStatusDispatched, model.CVStatusDispatchFailed},
		{model.CVStatusVerifying, model.CVStatusActive},
		{model.CVStatusVerifying, model.CVStatusVerifyFailed},
		{model.CVStatusDispatchFailed, model.CVStatusRolledBack},
		{model.CVStatusVerifyFailed, model.CVStatusRolledBack},
		{model.CVStatusActive, model.CVStatusSuperseded},
		{model.CVStatusDraft, model.CVStatusDispatched}, // edited/imported 来源跳过 generated（SPEC 3.10）
	}
	for _, tc := range legal {
		if !model.LegalConfigVersionTransition(tc[0], tc[1]) {
			t.Fatalf("合法迁移被拒: %s → %s", tc[0], tc[1])
		}
	}
	illegal := [][2]string{
		{model.CVStatusGenerated, model.CVStatusActive},       // 未下发未验证不得直达 active
		{model.CVStatusGenerated, model.CVStatusVerifying},    // 未落地不得进验证
		{model.CVStatusDispatched, model.CVStatusActive},      // 跳过验证
		{model.CVStatusActive, model.CVStatusDispatched},      // active 不得重下（新版本走新单）
		{model.CVStatusRolledBack, model.CVStatusDispatched},  // 终态不复用（禁横跳 8.2.6）
		{model.CVStatusVerifyFailed, model.CVStatusVerifying}, // 失败态不得倒带
		{model.CVStatusSuperseded, model.CVStatusActive},
	}
	for _, tc := range illegal {
		if model.LegalConfigVersionTransition(tc[0], tc[1]) {
			t.Fatalf("非法迁移被放行: %s → %s", tc[0], tc[1])
		}
	}
}

// seedDispatchTarget 建目标+两版本（v1 active、v2 generated）的测试夹具。
func seedDispatchTarget(t *testing.T, db *DB) (targetID, v1, v2 int64) {
	t.Helper()
	tid, err := db.EnsureConfigTarget(nil, "external_generation_target", "conf/dispatch-test.yml", "yaml")
	if err != nil {
		t.Fatalf("建目标: %v", err)
	}
	actor := AuditActor{Name: "dispatch-test"}
	mk := func(content string) int64 {
		vid, _, err := db.CreateGeneratedVersion(tid, content, "snmp_yml", nil, []byte(`{"checks":[],"artifact":{"modules":[{"name":"m1","oids":["1.2.3"],"get_oids":["1.2.3"]}]}}`), nil, actor)
		if err != nil {
			t.Fatalf("落版本: %v", err)
		}
		return vid
	}
	v1 = mk("v1-content")
	v2 = mk("v2-content")
	// 夹具走全状态机（守卫不允许 generated 直达 active——正是被测语义）
	for _, st := range [][2]string{
		{model.CVStatusGenerated, model.CVStatusDispatched},
		{model.CVStatusDispatched, model.CVStatusVerifying},
	} {
		if err := db.TransitionConfigVersion(v1, st[0], st[1], actor, nil); err != nil {
			t.Fatalf("夹具推进 v1 %s→%s: %v", st[0], st[1], err)
		}
	}
	if _, err := db.ActivateConfigVersion(v1, actor); err != nil {
		t.Fatalf("激活 v1: %v", err)
	}
	return tid, v1, v2
}

func TestMarkVersionDispatchedAndActivate(t *testing.T) {
	db := dispatchTestDB(t)
	tid, v1, v2 := seedDispatchTarget(t, db)
	actor := AuditActor{Name: "dispatch-test"}

	// 建单（幂等键=计划哈希由 service 层保证；此处直用 CreateOrder 关联）
	plan := map[string]any{"order_type": "config_update"}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(model.OrderSteps{})
	orderID, _, err := db.CreateOrder(CreateOrderParams{OrderType: model.OrderTypeConfigUpdate,
		PlanHash: "hash-dispatch-t2", Targets: targets, Steps: steps, Actor: actor})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}

	// 闸二基准：active=v1
	av, err := db.GetActiveVersionID(tid)
	if err != nil || av != v1 {
		t.Fatalf("active 基准应 v1: %v %d", err, av)
	}

	// dispatched：状态+订单关联+diff 摘要+期望样本变化 同事务落库
	diff := json.RawMessage(`{"stopped_collection":[{"oid":"1.2.3","module":"m1"}],"affected_devices":1}`)
	delta := json.RawMessage(`{"m1":-3}`)
	if err := db.MarkVersionDispatched(v2, orderID, diff, delta, actor); err != nil {
		t.Fatalf("MarkVersionDispatched: %v", err)
	}
	v, err := db.GetConfigVersion(v2)
	if err != nil || v == nil {
		t.Fatalf("读版本: %v", err)
	}
	if v.Status != model.CVStatusDispatched || v.DeployOrderID == nil || *v.DeployOrderID != orderID {
		t.Fatalf("dispatched 落库不符: status=%s order=%v", v.Status, v.DeployOrderID)
	}
	if len(v.DiffSummary) == 0 || len(v.ExpectedSampleDelta) == 0 {
		t.Fatalf("diff 摘要/期望样本变化必须建单时点落库（事后补不回历史——SPEC 3.1）")
	}

	// 重复下发拦截（generated→dispatched 已走，再次 dispatched 拒绝）
	if err := db.MarkVersionDispatched(v2, orderID, diff, delta, actor); err == nil {
		t.Fatalf("重复下发必须被状态机拦截（版本单调）")
	}

	// verifying → active：旧 active 让位 superseded + 指针推进
	if err := db.TransitionConfigVersion(v2, model.CVStatusDispatched, model.CVStatusVerifying, actor, nil); err != nil {
		t.Fatalf("verifying: %v", err)
	}
	prev, err := db.ActivateConfigVersion(v2, actor)
	if err != nil {
		t.Fatalf("activate: %v", err)
	}
	if prev != v1 {
		t.Fatalf("旧 active 应为 v1，实得 %d", prev)
	}
	av, _ = db.GetActiveVersionID(tid)
	if av != v2 {
		t.Fatalf("active 指针应 v2，实得 %d", av)
	}
	v1row, _ := db.GetConfigVersion(v1)
	if v1row.Status != model.CVStatusSuperseded {
		t.Fatalf("旧 active 应 superseded，实得 %s", v1row.Status)
	}
	v2row, _ := db.GetConfigVersion(v2)
	if v2row.Status != model.CVStatusActive {
		t.Fatalf("v2 应 active，实得 %s", v2row.Status)
	}

	// 审计同事务（dispatch/state_move/activate 三类行在案）
	n, err := db.countAuditActions(actor.Name, model.AuditActionConfigDispatch, model.AuditActionConfigStateMove, model.AuditActionConfigActivate)
	if err != nil || n < 3 {
		t.Fatalf("审计行不足（同事务落库）: n=%d err=%v", n, err)
	}
}

// TestActivateSupersedesOlderVerifyingSiblings 旧 verifying 草稿世系收口
//（2026-12-05 用户裁定）：同 target 更新版本 active 时，更旧的 verifying
// 版本同事务标 superseded；更新的 verifying 版本（可能验活途中）不许误收。
func TestActivateSupersedesOlderVerifyingSiblings(t *testing.T) {
	db := dispatchTestDB(t)
	tid, err := db.EnsureConfigTarget(nil, "external_generation_target", "conf/sibling-test.yml", "yaml")
	if err != nil {
		t.Fatalf("建目标: %v", err)
	}
	actor := AuditActor{Name: "sibling-test"}
	mkVerifying := func(content string) int64 {
		vid, _, err := db.CreateGeneratedVersion(tid, content, "snmp_yml", nil,
			[]byte(`{"checks":[],"artifact":{"modules":[{"name":"m1","oids":["1.2.3"],"get_oids":["1.2.3"]}]}}`), nil, actor)
		if err != nil {
			t.Fatalf("落版本: %v", err)
		}
		for _, st := range [][2]string{
			{model.CVStatusGenerated, model.CVStatusDispatched},
			{model.CVStatusDispatched, model.CVStatusVerifying},
		} {
			if err := db.TransitionConfigVersion(vid, st[0], st[1], actor, nil); err != nil {
				t.Fatalf("推进 %d %s→%s: %v", vid, st[0], st[1], err)
			}
		}
		return vid
	}
	vOld := mkVerifying("old-verifying")   // version_no 最小：应被收口
	vMid := mkVerifying("mid-activating")  // 本次激活
	vNew := mkVerifying("new-verifying")   // version_no 更大：不许误收
	if _, err := db.ActivateConfigVersion(vMid, actor); err != nil {
		t.Fatalf("activate: %v", err)
	}
	st := func(vid int64) string {
		v, err := db.GetConfigVersion(vid)
		if err != nil || v == nil {
			t.Fatalf("读版本 %d: %v", vid, err)
		}
		return v.Status
	}
	if got := st(vOld); got != model.CVStatusSuperseded {
		t.Fatalf("更旧 verifying 应 superseded，实得 %s", got)
	}
	if got := st(vMid); got != model.CVStatusActive {
		t.Fatalf("激活版本应 active，实得 %s", got)
	}
	if got := st(vNew); got != model.CVStatusVerifying {
		t.Fatalf("更新 verifying 不许误收，应仍 verifying，实得 %s", got)
	}
}

func TestActivateRequiresVerifying(t *testing.T) {
	db := dispatchTestDB(t)
	_, _, v2 := seedDispatchTarget(t, db)
	// v2 尚为 generated：直接 activate 必须被状态机拒绝（active 推进只许验活通过——8.2 第 8 条）
	if _, err := db.ActivateConfigVersion(v2, AuditActor{Name: "x"}); err == nil {
		t.Fatalf("未验证版本不得推进 active")
	}
}

// TestCreateOrderAndDispatchVersionAtomic（FT-3 孤儿订单修复）：建单+版本 dispatched 登记同事务——
// 正常双写一次落库；幂等回放短路不动版本状态；登记半途失败（状态机拒绝）整体回滚——
// 零孤儿订单行、订单创建审计随事务回滚、版本状态与既有关联原样。
func TestCreateOrderAndDispatchVersionAtomic(t *testing.T) {
	db := dispatchTestDB(t)
	tid, v1, v2 := seedDispatchTarget(t, db)
	actor := AuditActor{Name: "ft3-repo"}
	plan := map[string]any{"order_type": "config_update"}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(model.OrderSteps{})
	diff := json.RawMessage(`{"stopped_collection":[],"affected_devices":0}`)
	delta := json.RawMessage(`{}`)
	mkParams := func(hash string) CreateOrderParams {
		return CreateOrderParams{OrderType: model.OrderTypeConfigUpdate,
			PlanHash: hash, Targets: targets, Steps: steps, Actor: actor}
	}

	// 正常：建单+登记同事务一次落库（订单行+版本状态+双审计行）
	id, replay, err := db.CreateOrderAndDispatchVersion(v2, mkParams("ft3-repo-a"), diff, delta, actor)
	if err != nil || replay || id == 0 {
		t.Fatalf("正常建单应一次落库: id=%d replay=%v err=%v", id, replay, err)
	}
	v, err := db.GetConfigVersion(v2)
	if err != nil || v.Status != model.CVStatusDispatched || v.DeployOrderID == nil || *v.DeployOrderID != id {
		t.Fatalf("版本应 dispatched 且关联订单: %v %s %v", err, v.Status, v.DeployOrderID)
	}
	if len(v.DiffSummary) == 0 || len(v.ExpectedSampleDelta) == 0 {
		t.Fatalf("diff 摘要/期望样本变化应同事务落库（SPEC 3.1）")
	}
	if av, _ := db.GetActiveVersionID(tid); av != v1 {
		t.Fatalf("active 基准不应被建单链动: %d", av)
	}

	// 幂等回放：同 plan_hash 短路返回既有单、不动版本状态、零第二行
	id2, replay2, err := db.CreateOrderAndDispatchVersion(v2, mkParams("ft3-repo-a"), diff, delta, actor)
	if err != nil || !replay2 || id2 != id {
		t.Fatalf("同哈希应幂等回放: %d %v %v", id2, replay2, err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM deploy_orders`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("回放不得产第二行: n=%d err=%v", n, err)
	}

	// 半途失败：v2 已 dispatched，第二计划哈希建单成功后登记必被状态机拒绝 → 整体回滚
	var vse *VersionStateError
	_, _, err = db.CreateOrderAndDispatchVersion(v2, mkParams("ft3-repo-b"), diff, delta, actor)
	if !errors.As(err, &vse) || vse.From != model.CVStatusDispatched || vse.VersionID != v2 {
		t.Fatalf("应返回 VersionStateError(dispatched): %T %v", err, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM deploy_orders`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("半途失败必须整体回滚不留孤儿单: n=%d err=%v", n, err)
	}
	var auditN int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`,
		model.AuditActionDeployOrderCreate).Scan(&auditN); err != nil || auditN != 1 {
		t.Fatalf("孤儿订单创建审计必须随事务回滚: n=%d err=%v", auditN, err)
	}
	v, _ = db.GetConfigVersion(v2)
	if v.Status != model.CVStatusDispatched || v.DeployOrderID == nil || *v.DeployOrderID != id {
		t.Fatalf("失败路径版本应原样（dispatched/关联首单）: %s %v", v.Status, v.DeployOrderID)
	}
}

func TestEffectMatrixRowLookup(t *testing.T) {
	db := dispatchTestDB(t)
	// 测试库无种子进程——落最小组件+矩阵夹具（snmp.yml verified=1 定版行 / pending 行对照）
	ts := now()
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at) VALUES(9,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart',` + itoa(ts) + `)`,
		`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,effect_signal,verified,note,updated_at)
		   VALUES(9,'snmp.yml','restart','restart','进程起来 + 9116 /metrics 可读',1,'定版',` + itoa(ts) + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at) VALUES(2,'vmagent','vmagent','seed','scrape','core','restart',` + itoa(ts) + `)`,
		`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,verified,note,updated_at)
		   VALUES(2,'抓取配置','pending_verify','restart',0,'待核实按重启锁定',` + itoa(ts) + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("矩阵夹具: %v\nSQL: %s", err, q)
		}
	}
	compID := int64(9)
	row, err := db.GetEffectMatrixRow(compID, "snmp.yml")
	if err != nil || row == nil {
		t.Fatalf("snmp.yml 矩阵行应存在: %v", err)
	}
	if row.Verified != 1 || row.EffectMode != "restart" {
		t.Fatalf("snmp.yml 行应为 verified=1/restart: %+v", row)
	}
	pending, err := db.GetEffectMatrixRow(2, "抓取配置")
	if err != nil || pending == nil || pending.Verified != 0 {
		t.Fatalf("vmagent 抓取配置应为 pending（锁定闸依据）: %v %+v", err, pending)
	}
	none, err := db.GetEffectMatrixRow(compID, "不存在类别")
	if err != nil || none != nil {
		t.Fatalf("未登记类别应返回 nil 行: %v", err)
	}
}

func itoa(v int64) string { return fmt.Sprintf("%d", v) }

func (d *DB) countAuditActions(actor string, actions ...string) (int, error) {
	n := 0
	for _, a := range actions {
		var c int
		if err := d.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE actor_name=? AND action=?`, actor, a).Scan(&c); err != nil {
			return 0, err
		}
		n += c
	}
	return n, nil
}

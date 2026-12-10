// reverify_test.go —— verifying 挂起版本复验入口单测（真机 §24.4 F4 修复；reverify.go）：
//
//	场景覆盖（任务书⑤四场景 + 两扩展）：
//	T1 证据恢复→重证全过→active（合法迁移推进；原 verified 分片整体重证口径）；
//	T2 证据仍不可得→保持 verifying 不涂绿（挂起原因留痕三面）；
//	T3 同版本并发重复触发被拒（ReverifyInFlightError 回当前状态——单飞守卫）；
//	T4 非 verifying 态触发被拒（generated/dispatched/active/not_found 四形态）；
//	T5 复验判败→verify_failed（合法迁移；不自动建回滚单）；
//	T6 有未动分片→partial_landed 保持 verifying（8.2 第 8 条：全部分片 verified 才许 active）。
//
//	夹具复用 dispatch_exec_test.go 的下发世界（fake 通道+fake 证据源+临时库真迁移）；
//	挂起形态由 TestDispatchSuspendsWhenVMAbsent 同款流程真跑产出（非直构伪造）。
package deploy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/dispatch"
)

// blockingEvidence 阻塞式证据源（T3 并发守卫观测：Step2 阻塞至 release 关闭）。
type blockingEvidence struct {
	mu      sync.Mutex
	entered chan struct{}
	release chan struct{}
}

func (f *blockingEvidence) Step2(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	f.mu.Lock()
	if f.entered != nil {
		close(f.entered)
		f.entered = nil
	}
	f.mu.Unlock()
	<-f.release
	return false, true, "步二阻塞后挂起（测试注入）"
}

func (f *blockingEvidence) Step3(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	return false, true, "步三挂起（测试注入）"
}

// suspendWorld 挂起世界：真跑一单下发至 VM 缺席挂起（分片 landed+suspended），版本停 verifying。
// hosts 控制分片数；返回订单 ID。
func (w *dispatchWorld) suspendWorld(t *testing.T, hosts []int64) int64 {
	t.Helper()
	pauseVerifySettle(t)             // WP-07：等满周期注入即时返回（挂起来自 VM 缺席注入）
	w.e.SetEvidence(&fakeEvidence{}) // 全部挂起（VM 缺席注入——Rocky F4 同款形态）
	orderID := w.buildCustomDispatchOrder(t, hosts)
	waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	v, err := w.db.GetConfigVersion(w.versionID)
	if err != nil || v == nil {
		t.Fatalf("读版本: %v", err)
	}
	if v.Status != model.CVStatusVerifying {
		t.Fatalf("前置：挂起后版本应停 verifying（F4 形态）: %s", v.Status)
	}
	return orderID
}

// buildCustomDispatchOrder 分片数可配的下发单（buildDispatchOrder 同构；仅 hosts 可变——
// 单分片世界供 T1/T2/T5 全过激活/判败场景，双分片世界供 T6 未动分片场景）。
func (w *dispatchWorld) buildCustomDispatchOrder(t *testing.T, hosts []int64) int64 {
	t.Helper()
	contentHash := sha256Hex([]byte(dispatchContent))
	plan := model.DispatchTargetPlan{
		OrderType: model.OrderTypeConfigUpdate, ExecMode: model.ExecModeExec,
		ConfigVersionID: w.versionID, TargetID: 1, ComponentKey: "snmp-exporter", ComponentID: 9,
		Carrier: "component_instance", ContentHash: contentHash,
		Effect:                model.EffectActionPlan{ConfigKind: "snmp.yml", EffectAction: "restart", EffectMode: "restart", Verified: 1},
		RollbackBaseVersionID: 0,
		ExpectedSampleDelta:   json.RawMessage(`{"m":0}`),
	}
	hostModels := map[int64]string{}
	for _, id := range hosts {
		hostModels[id] = fmt.Sprintf("host-%d", id)
	}
	for _, id := range hosts {
		unit := "mibui-snmp-exporter.service"
		instID := int64Ptr(id) // 世界夹具 instance_id=host_id（41/42 同号）
		plan.Slices = append(plan.Slices, model.DispatchSlice{
			HostID: id, HostName: hostModels[id], MgmtIP: "127.0.0.1",
			FilePath: "/opt/mibui-testbed/etc/snmp-exporter/config", UnitName: unit, InstanceID: instID,
		})
	}
	planJSON, _ := json.Marshal(plan)
	steps := dispatch.BuildDispatchSteps(&plan)
	id, _, err := w.db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeConfigUpdate, PlanHash: "reverify-" + contentHash[:16] + fmt.Sprint(time.Now().UnixNano()),
		Targets: planJSON, Steps: steps, Actor: repo.AuditActor{Name: "reverify-test"},
	})
	if err != nil {
		t.Fatalf("建下发单: %v", err)
	}
	// Plan() 生产路径由 CreateOrderAndDispatchVersion 同事务落 deploy_order_id；测试世界直接
	// 建单，此处补登记（复验入口以 config_versions.deploy_order_id 圈定依据订单）。
	if _, err := w.db.Exec(`UPDATE config_versions SET deploy_order_id=? WHERE id=?`, id, w.versionID); err != nil {
		t.Fatalf("登记 deploy_order_id: %v", err)
	}
	w.e.Enqueue(id)
	return id
}

// reverifyHistory 读版本 reverify_history（validation_result 子键；artifact 原样保留断言共用）。
func reverifyHistory(t *testing.T, w *dispatchWorld) []map[string]any {
	t.Helper()
	v, err := w.db.GetConfigVersion(w.versionID)
	if err != nil || v == nil {
		t.Fatalf("读版本: %v", err)
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(v.ValidationResult, &doc); err != nil {
		t.Fatalf("validation_result 解析: %v", err)
	}
	if _, ok := doc["artifact"]; !ok {
		t.Fatalf("reverify_history 追加不得破坏既有子键（artifact 缺失）")
	}
	var hist []map[string]any
	if raw, ok := doc["reverify_history"]; ok {
		if err := json.Unmarshal(raw, &hist); err != nil {
			t.Fatalf("reverify_history 解析: %v", err)
		}
	}
	return hist
}

func auditCount(t *testing.T, w *dispatchWorld, versionID int64, phase string) int {
	t.Helper()
	rows, err := w.db.Query(`SELECT detail FROM audit_log WHERE action=? AND target_id=?`,
		model.AuditActionConfigReverify, fmt.Sprintf("%d", versionID))
	if err != nil {
		t.Fatalf("审计查询: %v", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var detail string
		if err := rows.Scan(&detail); err != nil {
			t.Fatalf("审计行读取: %v", err)
		}
		var d struct {
			Phase string `json:"phase"`
		}
		if json.Unmarshal([]byte(detail), &d) == nil && d.Phase == phase {
			n++
		}
	}
	return n
}

// T1：证据恢复→复验全过→active（合法迁移；active 指针推进；留痕三面在案）。
func TestReverifyActivatesWhenEvidenceRecovers(t *testing.T) {
	w := newDispatchWorld(t)
	orderID := w.suspendWorld(t, []int64{w.hostA})
	// 环境恢复：证据注入全过（同 fake 证据源换判值——模拟校验侧代理事故修复后证据链正常）
	w.e.SetEvidence(&fakeEvidence{step2: map[string]string{"41": "pass"}, step3: map[string]string{"41": "pass"}})
	actor := repo.AuditActor{Name: "reverify-test"}
	res, err := w.e.ReverifyVersion(context.Background(), w.versionID, actor)
	if err != nil {
		t.Fatalf("复验触发: %v", err)
	}
	if res.Verdict != "verified" || res.VersionStatus != model.CVStatusActive {
		t.Fatalf("复验应全过且版本 active: verdict=%s status=%s", res.Verdict, res.VersionStatus)
	}
	tid := w.verTargetID(t)
	av, _ := w.db.GetActiveVersionID(tid)
	if av != w.versionID {
		t.Fatalf("active 指针应推进至复验版本: %d", av)
	}
	// DB 现值重读（出参不以内存值为准）
	v, _ := w.db.GetConfigVersion(w.versionID)
	if v.Status != model.CVStatusActive {
		t.Fatalf("DB 现值应 active: %s", v.Status)
	}
	// 留痕三面：审计触发+结论两条
	if n := auditCount(t, w, w.versionID, "trigger"); n != 1 {
		t.Fatalf("触发审计应 1 条: %d", n)
	}
	if n := auditCount(t, w, w.versionID, "result"); n != 1 {
		t.Fatalf("结论审计应 1 条: %d", n)
	}
	// 版本记录 reverify_history 一条且 artifact 子键原样保留
	hist := reverifyHistory(t, w)
	if len(hist) != 1 {
		t.Fatalf("reverify_history 应 1 条: %d", len(hist))
	}
	if hist[0]["verdict"] != "verified" {
		t.Fatalf("历史条目应携 verdict: %v", hist[0]["verdict"])
	}
	// 订单任务事件流 kind=verify reverify=true 在案
	taskID, _ := w.db.OrderTaskID(orderID)
	var evN int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id=? AND type=? AND payload LIKE '%"reverify":true%'`,
		taskID, model.TaskEventLog).Scan(&evN); err != nil || evN != 1 {
		t.Fatalf("复验任务事件应 1 条: n=%d err=%v", evN, err)
	}
}

// T2：证据仍不可得→保持 verifying 不涂绿；挂起原因留痕。
func TestReverifyKeepsVerifyingWhenEvidenceStillUnavailable(t *testing.T) {
	w := newDispatchWorld(t)
	w.suspendWorld(t, []int64{w.hostA})
	// 证据仍缺席（同款 fakeEvidence 全挂起——不换判值）
	res, err := w.e.ReverifyVersion(context.Background(), w.versionID, repo.AuditActor{Name: "reverify-test"})
	if err != nil {
		t.Fatalf("复验触发: %v", err)
	}
	if res.Verdict != "suspended" {
		t.Fatalf("证据缺席复验应 suspended: %s", res.Verdict)
	}
	v, _ := w.db.GetConfigVersion(w.versionID)
	if v.Status != model.CVStatusVerifying {
		t.Fatalf("版本应保持 verifying（不推进 active、不涂绿——8.2 第 8 条）: %s", v.Status)
	}
	if av, _ := w.db.GetActiveVersionID(w.verTargetID(t)); av != 0 {
		t.Fatalf("active 指针不得推进: %d", av)
	}
	// 挂起原因留痕：历史条目携 suspended + 分片级 detail
	hist := reverifyHistory(t, w)
	if len(hist) != 1 || hist[0]["verdict"] != "suspended" {
		t.Fatalf("历史条目应 1 条 suspended: %+v", hist)
	}
	slices, _ := hist[0]["slices"].([]any)
	if len(slices) == 0 {
		t.Fatalf("历史条目应携分片摘要")
	}
	s0 := slices[0].(map[string]any)
	if s0["verdict"] != "suspended" || !strings.Contains(fmt.Sprint(s0["detail"]), "挂起") {
		t.Fatalf("分片摘要应携挂起结论与原因: %+v", s0)
	}
}

// T3：同版本并发重复触发被拒（ReverifyInFlightError 回当前状态——单飞守卫；③幂等防并发）。
func TestReverifyRejectsDuplicateWhileInFlight(t *testing.T) {
	w := newDispatchWorld(t)
	w.suspendWorld(t, []int64{w.hostA})
	blk := &blockingEvidence{entered: make(chan struct{}), release: make(chan struct{})}
	w.e.SetEvidence(blk)
	actor := repo.AuditActor{Name: "reverify-test"}
	type outcome struct {
		res *ReverifyResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := w.e.ReverifyVersion(context.Background(), w.versionID, actor)
		done <- outcome{res, err}
	}()
	select {
	case <-blk.entered:
	case <-time.After(10 * time.Second):
		t.Fatalf("首笔复验未进入证据查询（并发观测点未触发）")
	}
	// 第二笔：同版本重复触发——单飞守卫拒绝并回当前状态
	_, err := w.e.ReverifyVersion(context.Background(), w.versionID, actor)
	var rife *ReverifyInFlightError
	if err == nil || !errors.As(err, &rife) {
		t.Fatalf("重复触发应被拒（ReverifyInFlightError）: %v", err)
	}
	if rife.VersionID != w.versionID || rife.Status != model.CVStatusVerifying {
		t.Fatalf("在飞错误应携版本与当前状态: %+v", rife)
	}
	// 放行首笔：证据挂起收口（版本保持 verifying）
	close(blk.release)
	out := <-done
	if out.err != nil {
		t.Fatalf("首笔复验不应报错: %v", out.err)
	}
	if out.res.Verdict != "suspended" || out.res.VersionStatus != model.CVStatusVerifying {
		t.Fatalf("首笔复验应 suspended 且版本保持 verifying: %+v", out.res)
	}
	// 守卫释放后再触发可用（复验可重入——环境恢复后重试口径）
	w.e.SetEvidence(&fakeEvidence{step2: map[string]string{"41": "pass"}, step3: map[string]string{"41": "pass"}})
	res2, err := w.e.ReverifyVersion(context.Background(), w.versionID, actor)
	if err != nil || res2.Verdict != "verified" {
		t.Fatalf("守卫释放后复验应可用且全过: %v %+v", err, res2)
	}
}

// T4：非 verifying 态触发被拒（状态闸——dispatched/generated/active/不存在四形态）。
func TestReverifyRejectsNonVerifyingStates(t *testing.T) {
	w := newDispatchWorld(t)
	actor := repo.AuditActor{Name: "reverify-test"}
	// dispatched（世界夹具初态：版本已过渡 dispatched）
	if _, err := w.e.ReverifyVersion(context.Background(), w.versionID, actor); !isUserConflict(err) {
		t.Fatalf("dispatched 态复验应 409 拒绝: %v", err)
	}
	// generated（同目标新落一版——生成链初态）
	tid := w.verTargetID(t)
	v2, _, err := w.db.CreateGeneratedVersion(tid, "v2-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{}}`), nil, actor)
	if err != nil {
		t.Fatalf("落 v2: %v", err)
	}
	if _, err := w.e.ReverifyVersion(context.Background(), v2, actor); !isUserConflict(err) {
		t.Fatalf("generated 态复验应 409 拒绝: %v", err)
	}
	// active（经 verifying 推进后激活）
	if err := w.db.TransitionConfigVersion(w.versionID, model.CVStatusDispatched, model.CVStatusVerifying, actor, nil); err != nil {
		t.Fatalf("推进 verifying: %v", err)
	}
	if _, err := w.db.ActivateConfigVersion(w.versionID, actor); err != nil {
		t.Fatalf("激活: %v", err)
	}
	if _, err := w.e.ReverifyVersion(context.Background(), w.versionID, actor); !isUserConflict(err) {
		t.Fatalf("active 态复验应 409 拒绝: %v", err)
	}
	// 不存在版本
	if _, err := w.e.ReverifyVersion(context.Background(), 99999, actor); !isUserNotFound(err) {
		t.Fatalf("不存在版本应 404: %v", err)
	}
	// 拒绝型触发不落审计（audit_log 无 config_reverify 行——拒绝由 API 响应承载，禁刷屏）
	var n int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`, model.AuditActionConfigReverify).Scan(&n); err != nil || n != 0 {
		t.Fatalf("拒绝型触发不应落审计: n=%d err=%v", n, err)
	}
}

// T5：复验判败→verify_failed（合法迁移；不自动建回滚单——复验链禁隐式主机写动作）。
func TestReverifyFailVerdictMovesToVerifyFailed(t *testing.T) {
	w := newDispatchWorld(t)
	w.suspendWorld(t, []int64{w.hostA})
	// 证据恢复但步三判败（数据级实测不过——有证据的真判败）
	w.e.SetEvidence(&fakeEvidence{step2: map[string]string{"41": "pass"}, step3: map[string]string{"41": "fail"}})
	res, err := w.e.ReverifyVersion(context.Background(), w.versionID, repo.AuditActor{Name: "reverify-test"})
	if err != nil {
		t.Fatalf("复验触发: %v", err)
	}
	if res.Verdict != "failed" || res.VersionStatus != model.CVStatusVerifyFailed {
		t.Fatalf("判败复验应 failed 且版本 verify_failed: %+v", res)
	}
	v, _ := w.db.GetConfigVersion(w.versionID)
	if v.Status != model.CVStatusVerifyFailed {
		t.Fatalf("DB 现值应 verify_failed: %s", v.Status)
	}
	if av, _ := w.db.GetActiveVersionID(w.verTargetID(t)); av != 0 {
		t.Fatalf("active 指针不得推进: %d", av)
	}
	// 判败迁移自身落 config_state_move 审计（TransitionConfigVersion 同事务）+ 复验结论审计
	var mv int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target_id=?`,
		model.AuditActionConfigStateMove, fmt.Sprintf("%d", w.versionID)).Scan(&mv); err != nil || mv == 0 {
		t.Fatalf("verify_failed 迁移应审计留痕: n=%d err=%v", mv, err)
	}
	// 不自动建回滚单：本线后无 rollback 单产生
	orders, _, _ := w.db.ListOrders("", 1, 50)
	for i := range orders {
		if orders[i].OrderType == model.OrderTypeRollback {
			t.Fatalf("复验链不得隐式建回滚单（回滚语义归既有公开回滚入口）: 订单 %d", orders[i].ID)
		}
	}
}

// T6：有未动分片→已落地分片重证全过也保持 verifying（8.2 第 8 条：全部分片 verified 才许 active）。
func TestReverifyPartialLandedKeepsVerifying(t *testing.T) {
	w := newDispatchWorld(t)
	// 双分片世界：分片 A 挂起停滚 → B 未动（未落地）
	orderID := w.suspendWorld(t, []int64{w.hostA, w.hostB})
	w.e.SetEvidence(&fakeEvidence{step2: map[string]string{"41": "pass"}, step3: map[string]string{"41": "pass"}})
	res, err := w.e.ReverifyVersion(context.Background(), w.versionID, repo.AuditActor{Name: "reverify-test"})
	if err != nil {
		t.Fatalf("复验触发: %v", err)
	}
	if res.Verdict != "partial_landed" {
		t.Fatalf("有未动分片应 partial_landed: %s", res.Verdict)
	}
	v, _ := w.db.GetConfigVersion(w.versionID)
	if v.Status != model.CVStatusVerifying {
		t.Fatalf("版本应保持 verifying（未动分片在——8.2 第 8 条禁推进）: %s", v.Status)
	}
	if av, _ := w.db.GetActiveVersionID(w.verTargetID(t)); av != 0 {
		t.Fatalf("active 指针不得推进: %d", av)
	}
	// 分片结论面：A verified、B unlanded
	byHost := map[int64]string{}
	for _, s := range res.Slices {
		byHost[s.HostID] = s.Verdict
	}
	if byHost[w.hostA] != "verified" || byHost[w.hostB] != "unlanded" {
		t.Fatalf("分片结论应 A=verified/B=unlanded: %+v", byHost)
	}
	// 订单事件流留痕（partial_landed 结论同面入事件）
	taskID, _ := w.db.OrderTaskID(orderID)
	var evN int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM task_events WHERE task_id=? AND payload LIKE '%"reverify":true%'`,
		taskID).Scan(&evN); err != nil || evN != 1 {
		t.Fatalf("复验任务事件应 1 条: n=%d err=%v", evN, err)
	}
}

// ---- 错误形态判定助手（UserError 码面断言） ----

func isUserConflict(err error) bool {
	ue, ok := err.(*UserError)
	return ok && ue.Code == "conflict"
}

func isUserNotFound(err error) bool {
	ue, ok := err.(*UserError)
	return ok && ue.Code == "not_found"
}

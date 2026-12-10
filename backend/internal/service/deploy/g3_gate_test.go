// g3_gate_test.go —— G3 门禁四项单测（WP-04 遗留，副线 B 2026-10-30）：
//
//	① 状态机守卫：Resume 入口对订单状态的守卫（可续装/冲突/不存在/执行器占用）与
//	  启动对账 ReconcileInterrupted 的中断判败语义（10.4.4）；
//	② ResumeReset：检查点续装复位口径（succeeded 检查点保留、failed/running/skipped 复位
//	  pending、data_verify 设计性跳过不复位、主机行复位、审计留痕带复位计数）；
//	③ 终态聚合：aggregateStatus 全真值表（含 pending/running 夹杂与空集护栏）；
//	④ 重试分类：retryableChannel 通道错误分类、stepFailureClass/failClassOfStage 五分类映射、
//	  retryableClass 阶段可重试性、retryBackoffs 三档退避数字（SPEC 10.2.4 写死不许漂移）。
//
// 通道为 fake（chanOpen 注入点），零真实网络；库为临时库（migrations 真跑）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// ---- ① 状态机守卫：Resume 入口 ----

func TestG3ResumeGuardsOrderStatus(t *testing.T) {
	db := engineTestDB(t)
	e := newTestEngine(db, &concurrencyProbe{})
	actor := repo.AuditActor{Name: "g3-test"}

	// 不存在的订单：实落 repo.ErrNoRows 原样上抛（GetOrder 未归一 ErrNoRows——与 R5 dispatch
	// 假 id 同类缺陷，not_found UserError 分支不可达；已登记副线 B 线文档交主线另立修复条目，
	// 本测试只断言「有错」，不把泄漏映射冒充既定语义）
	if err := e.Resume(99999, actor); err == nil {
		t.Fatalf("假订单应有错")
	}

	// queued：未跑订单不可续装（正在执行冲突语义）
	queued := buildDryRunOrder(t, db, "hash-g3-queued", []int64{51}, []string{"c1"})
	if err := e.Resume(queued, actor); err == nil || !isUserErr(err, "conflict") {
		t.Fatalf("queued 订单应 conflict: %v", err)
	}

	// succeeded：全部成功无失败台可续装
	ok := buildDryRunOrder(t, db, "hash-g3-succeeded", []int64{52}, []string{"c1"})
	e.Enqueue(ok)
	if st := waitTerminal(t, db, ok, 30*time.Second); st != model.OrderSucceeded {
		t.Fatalf("前置：dry-run 单应 succeeded: %s", st)
	}
	if err := e.Resume(ok, actor); err == nil || !isUserErr(err, "conflict") {
		t.Fatalf("succeeded 订单应 conflict: %v", err)
	}

	// rolled_back：终态词表外不可续装（default 分支；不冒充可续装）
	rb := buildDryRunOrder(t, db, "hash-g3-rolledback", []int64{53}, []string{"c1"})
	if _, err := db.Exec(`UPDATE deploy_orders SET status='rolled_back' WHERE id=?`, rb); err != nil {
		t.Fatalf("夹具置 rolled_back: %v", err)
	}
	if err := e.Resume(rb, actor); err == nil || !isUserErr(err, "conflict") {
		t.Fatalf("rolled_back 订单应 conflict（default 分支）: %v", err)
	}

	// 执行器占用：可续装终态但 active 占位 → conflict（同订单防重入守卫）
	pf := buildDryRunOrder(t, db, "hash-g3-occupied", []int64{54}, []string{"c1"})
	if _, err := db.Exec(`UPDATE deploy_orders SET status='partial_failed' WHERE id=?`, pf); err != nil {
		t.Fatalf("夹具置 partial_failed: %v", err)
	}
	e.mu.Lock()
	e.active[pf] = true
	e.mu.Unlock()
	err := e.Resume(pf, actor)
	e.mu.Lock()
	delete(e.active, pf)
	e.mu.Unlock()
	if err == nil || !isUserErr(err, "conflict") {
		t.Fatalf("执行器占用中应 conflict: %v", err)
	}

	// partial_failed：可续装终态放行（异步执行启动，终态落 succeeded——dry-run 全通）
	if err := e.Resume(pf, actor); err != nil {
		t.Fatalf("partial_failed 应可续装: %v", err)
	}
	waitOrderLeftStatus(t, db, pf, model.OrderPartialFail, 10*time.Second)
	if st := waitTerminal(t, db, pf, 30*time.Second); st != model.OrderSucceeded {
		t.Fatalf("续装后应重新执行至 succeeded: %s", st)
	}
}

func isUserErr(err error, code string) bool {
	ue, ok := err.(*UserError)
	return ok && ue.Code == code
}

// ---- ① 状态机守卫：启动对账（执行器重启中断判败，10.4.4） ----

func TestG3ReconcileInterruptedMarksTerminal(t *testing.T) {
	db := engineTestDB(t)
	e := newTestEngine(db, &concurrencyProbe{})

	// running 单：主机 A 步骤在途（StepRunning）、主机 B 未动 → 中断判败、检查点保留
	rid := buildDryRunOrder(t, db, "hash-g3-reconcile", []int64{61, 62}, []string{"c1"})
	var steps model.OrderSteps
	loadSteps(t, db, rid, &steps)
	steps.Hosts[0].Status = model.HostRunRunning
	steps.Hosts[0].Steps[0].Status = model.StepSucceeded // 预检已成=检查点
	steps.Hosts[0].Steps[0].Checkpoint = true
	steps.Hosts[0].Steps[1].Status = model.StepRunning    // 在途步骤=中断
	steps.Hosts[0].Steps[1].Stage = model.StageImageFetch // 分类可推导
	saveStepsJSON(t, db, rid, &steps)
	if err := db.TransitionOrder(rid, model.OrderQueued, model.OrderRunning); err != nil {
		t.Fatalf("夹具置 running: %v", err)
	}

	// queued 无进度单：直接落 failed
	qid := buildDryRunOrder(t, db, "hash-g3-reconcile-queued", []int64{63}, []string{"c1"})

	e.ReconcileInterrupted()

	o, err := db.GetOrder(rid)
	if err != nil || o == nil {
		t.Fatalf("读对账单: %v", err)
	}
	// 中断判败口径：running 步骤=中断判 failed，未动（pending）主机也一并如实判 failed
	//（执行器重启后余量不冒充待执行）→ 两台皆败聚合落 failed
	if o.Status != model.OrderFailed {
		t.Fatalf("中断单应聚合落 failed（在途+未动全判败）: %s", o.Status)
	}
	var after model.OrderSteps
	loadSteps(t, db, rid, &after)
	hA := after.Hosts[0]
	if hA.Status != model.HostRunFailed {
		t.Fatalf("中断主机应落 failed: %s", hA.Status)
	}
	if hA.FailureClass != model.FailEnvPreflight {
		t.Fatalf("中断主机分类占位为环境类: %s", hA.FailureClass)
	}
	if hA.Steps[0].Status != model.StepSucceeded || !hA.Steps[0].Checkpoint {
		t.Fatalf("已成功检查点必须保留（续装可复跑）: %+v", hA.Steps[0])
	}
	if hA.Steps[1].Status != model.StepFailed || hA.Steps[1].ErrorClass != model.FailImageFetch {
		t.Fatalf("在途步骤应判 failed 且按 stage 分类（image_fetch→可重试类）: %+v", hA.Steps[1])
	}
	if after.Hosts[1].Status != model.HostRunFailed {
		t.Fatalf("未动主机也应如实判 failed（不冒充待执行）: %s", after.Hosts[1].Status)
	}

	qo, _ := db.GetOrder(qid)
	if qo == nil || qo.Status != model.OrderFailed {
		t.Fatalf("queued 无进度单应对账直落 failed: %+v", qo)
	}
}

// ---- ② ResumeReset：复位口径 ----

func TestG3ResumeResetSemantics(t *testing.T) {
	db := engineTestDB(t)
	oid := buildDryRunOrder(t, db, "hash-g3-reset", []int64{71, 72}, []string{"c1"})
	var steps model.OrderSteps
	loadSteps(t, db, oid, &steps)

	// 主机 71（succeeded）：预检+产物核验已成（检查点），渲染/起停/健康为设计性 skipped，数据验证设计性 skipped
	// ResumeReset 对已成功主机整台跳过（不重跑已成功主机——SPEC 10.2.3）
	hA := &steps.Hosts[0]
	hA.Status = model.HostRunSucceeded
	for i := range hA.Steps {
		hA.Steps[i].Status = model.StepSkipped
		hA.Steps[i].Detail = mustJSON(map[string]string{"note": "设计性跳过"})
	}
	hA.Steps[0].Status = model.StepSucceeded // preflight
	hA.Steps[0].Checkpoint = true
	hA.Steps[1].Status = model.StepSucceeded // image_fetch
	hA.Steps[1].Checkpoint = true

	// 主机 72（failed）：预检已成（检查点），产物核验失败（带分类与错误文本），余步级联 skipped
	hB := &steps.Hosts[1]
	hB.Status = model.HostRunFailed
	hB.FailureClass = model.FailImageFetch
	hB.FailureMsg = "投递三档退避用尽判失败"
	for i := range hB.Steps {
		hB.Steps[i].Status = model.StepSkipped
		hB.Steps[i].Detail = mustJSON(map[string]string{"note": "级联跳过"})
	}
	hB.Steps[0].Status = model.StepSucceeded // preflight 检查点
	hB.Steps[0].Checkpoint = true
	hB.Steps[0].FinishedAt = nowPtr()
	hB.Steps[1].Status = model.StepFailed // image_fetch 失败步
	hB.Steps[1].Error = "投递失败"
	hB.Steps[1].ErrorClass = model.FailImageFetch
	hB.Steps[1].StartedAt = nowPtr()
	hB.Steps[1].FinishedAt = nowPtr()
	saveStepsJSON(t, db, oid, &steps)

	// 复位计数：主机 A 整台跳过贡献 0（succeeded 主机不重跑，连设计性 skipped 也不动）；
	//           主机 B 复位 4（image_fetch failed + 渲染/起停/健康级联 skipped；
	//           preflight 检查点保留、data_verify 设计性跳过保留）
	reset, err := db.ResumeReset(oid, repo.AuditActor{Name: "g3-test"})
	if err != nil {
		t.Fatalf("ResumeReset: %v", err)
	}
	if reset != 4 {
		t.Fatalf("复位计数应为 4（B:4；succeeded 主机整台跳过、检查点与 data_verify 不复位）: %d", reset)
	}

	var after model.OrderSteps
	loadSteps(t, db, oid, &after)
	a := after.Hosts[0]
	if a.Status != model.HostRunSucceeded {
		t.Fatalf("已成功主机不得重跑（状态保留 succeeded）: %s", a.Status)
	}
	if a.Steps[0].Status != model.StepSucceeded || !a.Steps[0].Checkpoint ||
		a.Steps[1].Status != model.StepSucceeded || !a.Steps[1].Checkpoint {
		t.Fatalf("检查点步骤必须原样保留: %+v / %+v", a.Steps[0], a.Steps[1])
	}
	if a.Steps[2].Status != model.StepSkipped || a.Steps[3].Status != model.StepSkipped || a.Steps[4].Status != model.StepSkipped {
		t.Fatalf("succeeded 主机的设计性 skipped 步骤整台跳过语义下不得复位: %+v %+v %+v", a.Steps[2], a.Steps[3], a.Steps[4])
	}
	if a.Steps[5].Status != model.StepSkipped {
		t.Fatalf("data_verify 设计性跳过保留语义（复位后重跑也会再跳）: %+v", a.Steps[5])
	}
	b := after.Hosts[1]
	if b.Status != model.HostRunPending || b.FailureClass != "" || b.FailureMsg != "" {
		t.Fatalf("失败主机行应复位 pending 且清失败归因: %+v", b)
	}
	if b.Steps[0].Status != model.StepSucceeded || !b.Steps[0].Checkpoint || b.Steps[0].FinishedAt == nil {
		t.Fatalf("失败主机上的已成功检查点必须原样保留: %+v", b.Steps[0])
	}
	if b.Steps[1].Status != model.StepPending || b.Steps[1].Error != "" || b.Steps[1].ErrorClass != "" ||
		b.Steps[1].StartedAt != nil || b.Steps[1].FinishedAt != nil || b.Steps[1].Detail != nil {
		t.Fatalf("failed 步骤复位应清错误文本/分类/时刻/回执: %+v", b.Steps[1])
	}
	for _, i := range []int{2, 3, 4} {
		if b.Steps[i].Status != model.StepPending {
			t.Fatalf("级联 skipped 步骤应复位 pending: %+v", b.Steps[i])
		}
	}
	if b.Steps[5].Status != model.StepSkipped {
		t.Fatalf("主机 B 的 data_verify 同样保留: %+v", b.Steps[5])
	}

	// 审计留痕：deploy_order_resume 带 reset_steps=4
	var detail string
	if err := db.QueryRow(`SELECT detail FROM audit_log WHERE action='deploy_order_resume' AND target_id=? ORDER BY id DESC LIMIT 1`,
		fmt.Sprintf("%d", oid)).Scan(&detail); err != nil {
		t.Fatalf("续装复位应审计留痕: %v", err)
	}
	if want := `"reset_steps":4`; !strings.Contains(detail, want) {
		t.Fatalf("审计 detail 应含复位计数 %s: %s", want, detail)
	}

	// 异常口径：不存在的订单报错；无步骤视图报错
	if _, err := db.ResumeReset(424242, repo.AuditActor{Name: "g3-test"}); err == nil {
		t.Fatalf("不存在的订单应报错")
	}
	if _, err := db.Exec(`UPDATE deploy_orders SET steps='' WHERE id=?`, oid); err != nil {
		t.Fatalf("夹具清空 steps: %v", err)
	}
	if _, err := db.ResumeReset(oid, repo.AuditActor{Name: "g3-test"}); err == nil {
		t.Fatalf("无步骤视图应报错")
	}
}

// ---- ② ResumeReset：引擎级续装闭环（检查点不重跑、失败台复跑） ----

func TestG3ResumeEngineCycleRerunsFailedHostOnly(t *testing.T) {
	db := engineTestDB(t)
	probe := &concurrencyProbe{}
	e := newTestEngine(db, probe)
	oid := buildDryRunOrder(t, db, "hash-g3-cycle", []int64{81, 82}, []string{"c1"})

	// 错峰梯度归零（与既有 G1 压测同款夹具手法）：生产值下 engine.go:334 的
	// time.Duration(i)*hostStartGap*time.Second 对 i≥1 量纲为秒²（hostStartGap 本身已是
	// Duration=1s，再乘 time.Second）——多主机单会挂起 31.7 年/台。缺陷已登记副线 B 线文档
	// 交主线另立修复条目；本测试不动生产代码，归零后验证续装语义本身。
	stash := hostStartGap
	hostStartGap = 0
	defer func() { hostStartGap = stash }()

	// 首跑：主机 82 通道不可用 → 该台失败（预检未过），主机 81 成功 → partial_failed
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		if hr.HostID == 82 {
			return nil, nil, fmt.Errorf("主机 82 通道材料不可用（夹具注入）")
		}
		return &fakeChannel{hostID: hr.HostID, probe: probe}, func() {}, nil
	}
	e.Enqueue(oid)
	if st := waitTerminal(t, db, oid, 30*time.Second); st != model.OrderPartialFail {
		t.Fatalf("首跑应 partial_failed（单台停余机续）: %s", st)
	}
	var first model.OrderSteps
	loadSteps(t, db, oid, &first)
	if first.Hosts[0].Status != model.HostRunSucceeded {
		t.Fatalf("主机 81 应成功: %s", first.Hosts[0].Status)
	}
	if first.Hosts[1].Status != model.HostRunFailed {
		t.Fatalf("主机 82 应失败: %s", first.Hosts[1].Status)
	}

	// 续装：通道恢复（主机 82 放行）→ 仅失败台复跑，检查点保留 → succeeded
	// 竞态修复（2026-11-03）：引擎先落整单终态、后释放 active 占位守卫（runOrder 落终态后
	// 还有 syncTaskTerminal/finishAudit 与 defer 收尾），waitTerminal 一见终态即 Resume 会
	// 撞进「执行器占用中」的合法 retryable 冲突窗口——续装前先等守卫释放，测试语义不变。
	waitOrderReleased(t, e, oid, 10*time.Second)
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return &fakeChannel{hostID: hr.HostID, probe: probe}, func() {}, nil
	}
	if err := e.Resume(oid, repo.AuditActor{Name: "g3-test"}); err != nil {
		t.Fatalf("续装发起: %v", err)
	}
	// 等待离开首轮终态（防 stale partial_failed 读竞态），再等新终态
	waitOrderLeftStatus(t, db, oid, model.OrderPartialFail, 10*time.Second)
	if st := waitTerminal(t, db, oid, 30*time.Second); st != model.OrderSucceeded {
		t.Fatalf("续装后应全 succeeded: %s", st)
	}
	var after model.OrderSteps
	loadSteps(t, db, oid, &after)
	hA, hB := after.Hosts[0], after.Hosts[1]
	if hA.Status != model.HostRunSucceeded || hB.Status != model.HostRunSucceeded {
		t.Fatalf("两台终态应均 succeeded: %s / %s", hA.Status, hB.Status)
	}
	for _, s := range hB.Steps {
		if s.Status == model.StepSkipped && s.Stage != model.StageDataVerify &&
			s.Stage != model.StageRenderConfig && s.Stage != model.StageStartStop && s.Stage != model.StageHealthCheck {
			t.Fatalf("主机 82 复跑后非设计性步骤不得残留 skipped: %+v", s)
		}
	}
	// 主机 81 检查点时刻未被续装重置（已成功步骤不重跑——SPEC 10.2.3）
	if hA.Steps[0].FinishedAt == nil || hA.Steps[1].FinishedAt == nil {
		t.Fatalf("主机 81 检查点回执时刻应保留: %+v %+v", hA.Steps[0], hA.Steps[1])
	}
}

// ---- ③ 终态聚合：全真值表 ----

func TestG3AggregateStatusTruthTable(t *testing.T) {
	mk := func(statuses ...string) []model.HostRun {
		out := make([]model.HostRun, 0, len(statuses))
		for _, s := range statuses {
			out = append(out, model.HostRun{Status: s})
		}
		return out
	}
	cases := []struct {
		name     string
		statuses []model.HostRun
		want     string
	}{
		{"全成功", mk("succeeded", "succeeded", "succeeded"), model.OrderSucceeded},
		{"全失败", mk("failed", "failed"), model.OrderFailed},
		{"全级联跳过（0 成 0 独立失败也按全败口径）", mk("skipped", "skipped"), model.OrderFailed},
		{"成败夹杂", mk("succeeded", "failed"), model.OrderPartialFail},
		{"成功+未动（pending 不计成败）", mk("succeeded", "pending"), model.OrderPartialFail},
		{"在途+失败", mk("running", "failed"), model.OrderPartialFail},
		{"三态齐全", mk("succeeded", "failed", "skipped"), model.OrderPartialFail},
		{"空集护栏（len=0 不得判 succeeded）", mk(), model.OrderPartialFail},
	}
	for _, tc := range cases {
		if got := aggregateStatus(tc.statuses); got != tc.want {
			t.Fatalf("%s: aggregateStatus=%s want %s", tc.name, got, tc.want)
		}
	}
}

// ---- ④ 重试分类 ----

func TestG3RetryableChannelClassification(t *testing.T) {
	retryable := map[sshx.ErrorKind]bool{
		sshx.ErrKindConnect: true, // 连接失败 → 三档退避可重试
		sshx.ErrKindTimeout: true, // 超时 → 可重试
	}
	nonRetryable := map[sshx.ErrorKind]bool{
		sshx.ErrKindAuth:        false, // 鉴权失败 → 直接停（重试无意义且放大失败面）
		sshx.ErrKindFingerprint: false, // 指纹不符 → 立即停（安全闸，禁重试绕过）
		sshx.ErrKindExit:        false, // 远端非零退出
		sshx.ErrKindProtocol:    false, // 协议层错误
		sshx.ErrKindOutputCap:   false, // 输出超限
	}
	for kind, want := range retryable {
		if got := retryableChannel(kind); got != want {
			t.Fatalf("retryableChannel(%s)=%v want %v", kind, got, want)
		}
	}
	for kind, want := range nonRetryable {
		if got := retryableChannel(kind); got != want {
			t.Fatalf("retryableChannel(%s)=%v want %v", kind, got, want)
		}
	}
}

func TestG3FailureClassMapping(t *testing.T) {
	// 部署链 stage → 五分类（SPEC 10.2.3 回执必须带类别；渲染配置折叠进 container_start_failed 的既定解释性映射）
	deployMap := map[string]string{
		model.StagePreflight:    model.FailEnvPreflight,
		model.StageImageFetch:   model.FailImageFetch,
		model.StageRenderConfig: model.FailStart,
		model.StageStartStop:    model.FailStart,
		model.StageHealthCheck:  model.FailHealthCheck,
		model.StageDataVerify:   model.FailDataVerify,
		"unknown_stage":         "", // 词表外留空（不冒充分类）
	}
	for stage, want := range deployMap {
		if got := stepFailureClass(stage); got != want {
			t.Fatalf("stepFailureClass(%s)=%s want %s", stage, got, want)
		}
	}
	// 下发链 stage → 五分类（闸三/备份=环境类；落盘=投递类；生效=启动类；终判=数据类）
	dispatchMap := map[string]string{
		model.StageGatePrecheck: model.FailEnvPreflight,
		model.StageBackup:       model.FailEnvPreflight,
		model.StageWriteFile:    model.FailImageFetch,
		model.StageEffect:       model.FailStart,
		model.StageFinalVerdict: model.FailDataVerify,
		"unknown_stage":         "",
	}
	for stage, want := range dispatchMap {
		if got := failClassOfStage(stage); got != want {
			t.Fatalf("failClassOfStage(%s)=%s want %s", stage, got, want)
		}
	}
	// 阶段可重试性：只有镜像/产物获取按三档退避（预检、校验、版本冲突不可重试直接停）
	if !retryableClass(model.StageImageFetch) {
		t.Fatalf("image_fetch 应可重试")
	}
	for _, stage := range []string{model.StagePreflight, model.StageRenderConfig, model.StageStartStop,
		model.StageHealthCheck, model.StageDataVerify, "unknown_stage"} {
		if retryableClass(stage) {
			t.Fatalf("%s 不应可重试", stage)
		}
	}
}

func TestG3RetryBackoffLadder(t *testing.T) {
	// SPEC 10.2.4 数字写死：5s→15s→45s 三档，用尽判失败——禁漂移
	want := []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}
	if len(retryBackoffs) != len(want) {
		t.Fatalf("退避档数应为 3: %v", retryBackoffs)
	}
	for i := range want {
		if retryBackoffs[i] != want[i] {
			t.Fatalf("第 %d 档退避 %s ≠ %s（SPEC 写死不许漂移）", i+1, retryBackoffs[i], want[i])
		}
	}
}

// ---- 步骤视图小工具 ----

func loadSteps(t *testing.T, db *repo.DB, orderID int64, out *model.OrderSteps) {
	t.Helper()
	o, err := db.GetOrder(orderID)
	if err != nil || o == nil {
		t.Fatalf("读订单 %d: %v", orderID, err)
	}
	if err := json.Unmarshal(o.Steps, out); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
}

func saveStepsJSON(t *testing.T, db *repo.DB, orderID int64, steps *model.OrderSteps) {
	t.Helper()
	b, err := json.Marshal(steps)
	if err != nil {
		t.Fatalf("steps 序列化: %v", err)
	}
	if err := db.SaveOrderSteps(orderID, b); err != nil {
		t.Fatalf("steps 落库: %v", err)
	}
}

// waitOrderLeftStatus 等订单离开给定状态（续装起跑观测点——首轮终态的 stale 读竞态防护：
// waitTerminal 只认终态，续装前订单已是 partial_failed，直接等会立刻读到旧终态返回）。
func waitOrderLeftStatus(t *testing.T, db *repo.DB, orderID int64, prev string, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		o, err := db.GetOrder(orderID)
		if err != nil {
			t.Fatalf("读订单: %v", err)
		}
		if o.Status != prev {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("订单 %d 在 %s 内未离开状态 %s", orderID, timeout, prev)
}

// waitOrderReleased 等执行器释放订单占用守卫（Resume 前置）：active 占位在 runOrder 落整单
// 终态之后才于 defer 中释放（同订单防重入守卫必须覆盖整个执行段——先释放会在终态落库前
// 开双执行窗口），故「库里已见终态」与「守卫已释放」之间存在合法的收尾窗口；此处轮询
// e.active（同包直读，与 TestG3ResumeGuardsOrderStatus 的占用夹具同款手法）等其清空。
func waitOrderReleased(t *testing.T, e *Engine, orderID int64, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		_, busy := e.active[orderID]
		e.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("订单 %d 在 %s 内未被执行器释放占用守卫", orderID, timeout)
}

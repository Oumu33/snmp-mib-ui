// taskfeed_test.go —— B4 任务中心 × 执行引擎接合层单测：任务行装配（幂等）、事件流差分
// （步骤/主机/进度/终态）、取消真停（在途中止 + 未起跑收尾 + 不触发自动回滚）、
// CAS 终态胜出（cancelled 不被引擎终态覆盖）、启动对账任务同步。fake 通道零真实网络。
package deploy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// ---- 测试工具 ----

func taskIDOfOrder(t *testing.T, db *repo.DB, orderID int64) int64 {
	t.Helper()
	id, err := db.OrderTaskID(orderID)
	if err != nil || id == 0 {
		t.Fatalf("订单 %d 应有任务行指针（task_id 回填）: id=%d err=%v", orderID, id, err)
	}
	return id
}

func getTask(t *testing.T, db *repo.DB, id int64) *model.Task {
	t.Helper()
	task, err := db.GetTask(id)
	if err != nil || task == nil {
		t.Fatalf("读任务 %d: %v", id, err)
	}
	return task
}

func waitTaskTerminal(t *testing.T, db *repo.DB, taskID int64, timeout time.Duration) *model.Task {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		task, err := db.GetTask(taskID)
		if err != nil {
			t.Fatalf("读任务: %v", err)
		}
		switch task.Status {
		case model.TaskStatusSucceeded, model.TaskStatusFailed, "partial_failed", model.TaskStatusCancelled:
			return task
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("任务 %d 在 %s 内未达终态（订单终态先落、任务行同步随后——两笔独立写）", taskID, timeout)
	return nil
}

func eventsOf(t *testing.T, db *repo.DB, taskID int64) []model.TaskEvent {
	t.Helper()
	var out []model.TaskEvent
	var after int64
	for {
		evs, err := db.TaskEventsAfter(taskID, after, 200)
		if err != nil {
			t.Fatalf("读事件流: %v", err)
		}
		out = append(out, evs...)
		if len(evs) < 200 {
			break
		}
		after = evs[len(evs)-1].Seq
	}
	return out
}

// findEventKinds 按 payload.kind 过滤事件（解析失败=契约破坏即 fail）。
func findEventKinds(t *testing.T, evs []model.TaskEvent, kind string) []model.TaskEvent {
	t.Helper()
	var out []model.TaskEvent
	for _, e := range evs {
		var p map[string]any
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("事件 seq=%d payload 非 JSON: %v（%s）", e.Seq, err, e.Payload)
		}
		if p["kind"] == kind {
			out = append(out, e)
		}
	}
	return out
}

// ---- 用例 ----

// 入队即装配：任务行 kind/title/payload 正确、task_id 回填、事件流 seq 从 1 连续、
// 首事件=queued state、终态 done 携 order_final、步骤/进度事件在场。
func TestEnqueueCreatesTaskWithEventStream(t *testing.T) {
	db := engineTestDB(t)
	e := newTestEngine(db, &concurrencyProbe{})
	orderID := buildDryRunOrder(t, db, "hash-b4-stream", []int64{51}, []string{"c1"})

	e.Enqueue(orderID)
	waitTerminal(t, db, orderID, 30*time.Second)

	taskID := taskIDOfOrder(t, db, orderID)
	task := waitTaskTerminal(t, db, taskID, 15*time.Second)
	if task.Kind != model.TaskKindDeploy {
		t.Fatalf("任务 kind 应 deploy: %s", task.Kind)
	}
	if task.Status != model.TaskStatusSucceeded {
		t.Fatalf("任务终态应 succeeded: %s", task.Status)
	}
	if task.Progress != 100 {
		t.Fatalf("终态进度应 100: %d", task.Progress)
	}
	if task.StartedAt == nil || task.FinishedAt == nil || task.HeartbeatAt == nil {
		t.Fatalf("started/finished/heartbeat 应有值: %+v", task)
	}
	var p model.TaskOrderPayload
	if err := json.Unmarshal(task.Payload, &p); err != nil {
		t.Fatalf("payload 解析: %v", err)
	}
	if p.OrderID != orderID || p.OrderType != model.OrderTypeInstall || p.ExecMode != model.ExecModeDryRun {
		t.Fatalf("payload 关联字段不符: %+v", p)
	}
	if len(p.Hosts) != 1 || p.Hosts[0].ID != 51 || p.Hosts[0].Name != "host-51" {
		t.Fatalf("payload 主机引用应含名字: %+v", p.Hosts)
	}

	evs := eventsOf(t, db, taskID)
	if len(evs) == 0 {
		t.Fatal("事件流为空")
	}
	for i, e := range evs {
		if e.Seq != int64(i+1) {
			t.Fatalf("seq 应从 1 连续无跳号: evs[%d].seq=%d", i, e.Seq)
		}
	}
	if evs[0].Type != model.TaskEventState {
		t.Fatalf("首事件应为 state: %s", evs[0].Type)
	}
	if len(findEventKinds(t, evs, "step")) == 0 {
		t.Fatal("无步骤迁移事件")
	}
	if len(findEventKinds(t, evs, "preflight")) == 0 {
		t.Fatal("无预检回执事件")
	}
	dones := findEventKinds(t, evs, "task")
	if len(dones) == 0 {
		t.Fatal("无任务生命周期事件")
	}
	last := dones[len(dones)-1]
	if last.Type != model.TaskEventDone {
		t.Fatalf("末个 task 事件应为 done: %s", last.Type)
	}
	var dp map[string]any
	_ = json.Unmarshal(last.Payload, &dp)
	if dp["order_final"] != model.OrderSucceeded {
		t.Fatalf("done 应携 order_final=succeeded: %s", last.Payload)
	}
	// 心跳续推在案：BumpTaskProgress 恒写 heartbeat_at（同值不落 progress 事件——事件数应少于 saveSteps 次数）
	var progressEvents int
	for _, e := range evs {
		if e.Type == model.TaskEventProgress {
			progressEvents++
		}
	}
	if progressEvents == 0 {
		t.Fatal("无进度事件")
	}
}

// 取消（执行中）：真停——在途步骤中止、未起跑步骤断收尾、任务行落 cancelled 且引擎终态
// 同步不覆盖（CAS 终态胜出）、done 事件如实携双终态。
func TestCancelRunningDeployTaskTrueStop(t *testing.T) {
	db := engineTestDB(t)
	probe := &concurrencyProbe{}
	e := newTestEngine(db, probe)
	orderID := buildDryRunOrder(t, db, "hash-b4-cancel", []int64{61}, []string{"c1"})

	block := newBlockingChannel()
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return block, func() {}, nil
	}
	e.Enqueue(orderID)
	if !waitTrue(t, block.entered, 10*time.Second) {
		t.Fatal("通道未进入阻塞点（Probe 未被调用）")
	}
	// 先 CAS 后真停指令（引擎被 Probe 阻塞不可能先行收尾——CAS 必中；api 层时序相反，
	// 真停指令先行、CAS 兜底：引擎抢跑收尾时 CAS 终态守卫如实 409，测试不模拟该窄竞态）
	taskID := taskIDOfOrder(t, db, orderID)
	cancelled, err := db.CancelTask(taskID, repo.AuditActor{Name: "cancel-test"}, "测试取消", true)
	if err != nil || !cancelled {
		t.Fatalf("运行中任务应可取消: %v %v", cancelled, err)
	}
	if !e.CancelOrder(orderID) {
		t.Fatal("执行器在场时 CancelOrder 应返回 true")
	}
	final := waitTerminal(t, db, orderID, 30*time.Second)
	if final != model.OrderFailed {
		t.Fatalf("取消后订单应按自身词表收口 failed: %s", final)
	}
	// done 事件在订单终态之后的收尾段落库（syncTaskTerminal，engine.go:386），且执行器
	// 占用守卫 active[orderID] 在 goroutine defer 中晚于该收尾释放——「库里已见终态」与
	// 「done 事件已落」之间存在合法窗口；先等守卫释放（runOrder 已返回=收尾已毕）再断言
	// 副信道，与 TestG3ResumeEngineCycleRerunsFailedHostOnly 的续装前置同款（waitOrderReleased）。
	waitOrderReleased(t, e, orderID, 10*time.Second)
	got, _ := db.GetOrder(orderID)
	task := getTask(t, db, taskID)
	if task.Status != model.TaskStatusCancelled {
		t.Fatalf("任务行应 cancelled（终态胜出）: %s", task.Status)
	}
	if task.ErrorClass != "cancelled" {
		t.Fatalf("error_class 应 cancelled: %s", task.ErrorClass)
	}
	// 步骤如实：无任何 succeeded（取消先于执行）；未起跑=skipped + 取消注记
	var steps model.OrderSteps
	if err := json.Unmarshal(got.Steps, &steps); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
	h := steps.Hosts[0]
	if h.Status != model.HostRunFailed {
		t.Fatalf("被取消主机应 failed（归因取消）: %+v", h)
	}
	if h.FailureMsg == "" || !strings.Contains(h.FailureMsg, "任务取消") {
		t.Fatalf("主机失败消息应注明取消: %q", h.FailureMsg)
	}
	for _, s := range h.Steps {
		if s.Status == model.StepSucceeded {
			t.Fatalf("取消后不得出现成功步骤: %+v", s)
		}
	}
	last := h.Steps[len(h.Steps)-1]
	if last.Status != model.StepSkipped || !strings.Contains(string(last.Detail), "任务已取消") {
		t.Fatalf("未起跑步骤应 skipped+取消注记: %+v", last)
	}
	// 事件流：取消 state + done（task_status=cancelled 且 order_final=failed 双终态如实）
	evs := eventsOf(t, db, taskID)
	var cancelEv, doneEv bool
	for _, e := range evs {
		var p map[string]any
		_ = json.Unmarshal(e.Payload, &p)
		if p["kind"] == "task" {
			if ts, _ := p["task_status"].(string); ts == model.TaskStatusCancelled {
				cancelEv = true
			}
			if e.Type == model.TaskEventDone {
				doneEv = true
				if p["order_final"] != model.OrderFailed || p["task_status"] != model.TaskStatusCancelled {
					t.Fatalf("done 应如实携双终态: %s", e.Payload)
				}
			}
		}
	}
	if !cancelEv || !doneEv {
		t.Fatalf("事件流缺取消 state 或 done 事件: cancel=%v done=%v", cancelEv, doneEv)
	}
	// 取消审计在案（谁/何时/执行器在场）
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='task_cancel'`).Scan(&n); err != nil || n == 0 {
		t.Fatalf("取消应审计留痕: n=%d err=%v", n, err)
	}
}

// 取消（起跑前）：ctx 已撤时 runOrder 不迁移任何主机，余量如实收尾（不冒充执行）；
// 任务行保持 cancelled（引擎终态不得覆盖）。
func TestCancelBeforeRunLeavesStepsUntouched(t *testing.T) {
	db := engineTestDB(t)
	e := newTestEngine(db, &concurrencyProbe{})
	orderID := buildDryRunOrder(t, db, "hash-b4-prerun", []int64{62}, []string{"c1"})

	// 复刻 Enqueue 装配序（测试直驱 runOrder：ctx 预先取消=「取消生效于起跑前」）
	o, err := db.GetOrder(orderID)
	if err != nil || o == nil {
		t.Fatalf("读订单: %v", err)
	}
	e.ensureTask(o)
	taskID := taskIDOfOrder(t, db, orderID)
	if cancelled, err := db.CancelTask(taskID, repo.AuditActor{Name: "cancel-test"}, "起跑前取消", false); err != nil || !cancelled {
		t.Fatalf("queued 任务应可取消: %v %v", cancelled, err)
	}
	ctx, done := e.takeCancelCtx(orderID)
	done() // 撤销上下文（真实路径由 goroutine defer 执行——此处同步收；闭包内含 cancel()）

	if err := e.runOrder(ctx, orderID); err != nil {
		t.Fatalf("runOrder: %v", err)
	}
	got, _ := db.GetOrder(orderID)
	if got.Status != model.OrderFailed {
		t.Fatalf("起跑前取消订单应 failed: %s", got.Status)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(got.Steps, &steps); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
	for _, h := range steps.Hosts {
		for _, s := range h.Steps {
			if s.Status != model.StepSkipped {
				t.Fatalf("起跑前取消：所有步骤应如实 skipped（未执行）: %+v", s)
			}
		}
	}
	task := getTask(t, db, taskID)
	if task.Status != model.TaskStatusCancelled {
		t.Fatalf("任务行应保持 cancelled（引擎终态不得覆盖）: %s", task.Status)
	}
	// result 仍应被引擎回写（订单终态不丢——取消不抹执行痕迹）
	if task.Result == nil || !strings.Contains(string(task.Result), "order_final") {
		t.Fatalf("终态 result 应回写（取消不抹订单终态）: %s", task.Result)
	}
}

// 取消 CAS 守卫：终态任务拒绝取消；cancelled 任务行不被后续终态同步覆盖（终态胜出）。
func TestCancelTaskCASGuardsTerminal(t *testing.T) {
	db := engineTestDB(t)
	orderID := buildDryRunOrder(t, db, "hash-b4-cas", []int64{63}, []string{"c1"})
	o, _ := db.GetOrder(orderID)
	taskID, _, err := db.EnsureOrderTask(model.TaskKindDeploy, "测试任务", orderID, orderTaskPayload(o), nil)
	if err != nil {
		t.Fatalf("装配任务行: %v", err)
	}
	// 幂等：同订单再装配同任务行
	if id2, created, err := db.EnsureOrderTask(model.TaskKindDeploy, "测试任务", orderID, orderTaskPayload(o), nil); err != nil || created || id2 != taskID {
		t.Fatalf("任务行装配应幂等: id2=%d created=%v err=%v", id2, created, err)
	}
	if ok, _ := db.CancelTask(taskID, repo.AuditActor{Name: "c1"}, "", false); !ok {
		t.Fatal("queued 应可取消")
	}
	if ok, _ := db.CancelTask(taskID, repo.AuditActor{Name: "c2"}, "", false); ok {
		t.Fatal("终态任务二次取消应被 CAS 拒绝")
	}
	// 引擎终态同步：status 不覆盖，result/finished_at 照写
	old, eff, err := db.SyncOrderTask(taskID, model.TaskStatusSucceeded, 100, true,
		mustJSON(map[string]any{"order_final": "succeeded"}), nil)
	if err != nil {
		t.Fatalf("终态同步: %v", err)
	}
	if old != model.TaskStatusCancelled || eff != model.TaskStatusCancelled {
		t.Fatalf("cancelled 必须终态胜出: old=%s eff=%s", old, eff)
	}
	task := getTask(t, db, taskID)
	if task.Result == nil || !strings.Contains(string(task.Result), "succeeded") {
		t.Fatalf("取消任务仍应回写订单终态 result: %s", task.Result)
	}
}

// 启动对账：崩溃遗留 running 订单判终态后，既有任务行同步落终态（禁永久「执行中」）；
// B4 前存量订单（无任务行）不回填。
func TestReconcileInterruptedSyncsTaskRow(t *testing.T) {
	db := engineTestDB(t)
	e := newTestEngine(db, &concurrencyProbe{})
	orderID := buildDryRunOrder(t, db, "hash-b4-reconcile", []int64{64}, []string{"c1"})
	o, _ := db.GetOrder(orderID)
	e.ensureTask(o)
	taskID := taskIDOfOrder(t, db, orderID)

	// 伪造崩溃遗留：订单 running + 一个 running 步骤
	_ = db.TransitionOrder(orderID, model.OrderQueued, model.OrderRunning)
	var steps model.OrderSteps
	_ = json.Unmarshal(o.Steps, &steps)
	steps.Hosts[0].Status = model.HostRunRunning
	steps.Hosts[0].Steps[0].Status = model.StepRunning
	if err := db.SaveOrderSteps(orderID, mustJSON(steps)); err != nil {
		t.Fatalf("落伪造 steps: %v", err)
	}
	if _, _, err := db.SyncOrderTask(taskID, model.TaskStatusRunning, 0, false, nil, nil); err != nil {
		t.Fatalf("伪造 running 任务: %v", err)
	}

	e.ReconcileInterrupted()
	got, _ := db.GetOrder(orderID)
	if got.Status != model.OrderFailed {
		t.Fatalf("中断对账应判终态（单台全败=failed）: %s", got.Status)
	}
	task := getTask(t, db, taskID)
	if task.Status != model.TaskStatusFailed {
		t.Fatalf("对账后任务应落 failed 终态: %s", task.Status)
	}
	dones := 0
	for _, e := range eventsOf(t, db, taskID) {
		if e.Type == model.TaskEventDone {
			dones++
		}
	}
	if dones == 0 {
		t.Fatal("对账终态应落 done 事件")
	}
	// 存量订单（无任务行）不回填
	order2 := buildDryRunOrder(t, db, "hash-b4-reconcile-legacy", []int64{65}, []string{"c1"})
	o2, _ := db.GetOrder(order2)
	_ = db.TransitionOrder(order2, model.OrderQueued, model.OrderRunning)
	_ = db.SaveOrderSteps(order2, o2.Steps)
	e.ReconcileInterrupted()
	if tid, _ := db.OrderTaskID(order2); tid != 0 {
		t.Fatalf("存量订单对账不得回填任务行: task_id=%d", tid)
	}
}

// 下发链任务流：kind=config_dispatch、verify 事件（三步终判三态）、版本状态事件、
// 回滚事件落原单任务流、回滚单有自身任务行。
func TestDispatchTaskStreamVerifyAndRollbackEvents(t *testing.T) {
	w := newDispatchWorld(t)
	pauseVerifySettle(t) // WP-07：等满周期注入即时返回（下发链夹具 300s 周期档不实等——行为语义由 verifySettle 缺省实现承载）
	actor := repo.AuditActor{Name: "dispatch-exec-test"}
	tid := w.verTargetID(t)
	v0, _, _ := w.db.CreateGeneratedVersion(tid, "v0-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{}}`), nil, actor)
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		_ = w.db.TransitionConfigVersion(v0, mv[0], mv[1], actor, nil)
	}
	_, _ = w.db.ActivateConfigVersion(v0, actor)

	// 全过路径：verify=verified ×2 分片 + config_version active 推进
	w.e.SetEvidence(&rollingEvidence{perCall: []string{"pass", "pass", "pass", "pass"}})
	orderID := w.buildDispatchOrder(t, false, map[string]any{"rollback_base": v0})
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderSucceeded {
		t.Fatalf("全片 verified 应 succeeded: %s", o.Status)
	}
	taskID := taskIDOfOrder(t, w.db, orderID)
	task := waitTaskTerminal(t, w.db, taskID, 15*time.Second)
	if task.Kind != model.TaskKindConfigDispatch {
		t.Fatalf("下发任务 kind 应 config_dispatch: %s", task.Kind)
	}
	if task.Status != model.TaskStatusSucceeded {
		t.Fatalf("任务终态应 succeeded: %s", task.Status)
	}
	evs := eventsOf(t, w.db, taskID)
	verifies := findEventKinds(t, evs, "verify")
	if len(verifies) != 2 {
		t.Fatalf("两分片应各有一条 verify 事件: %d", len(verifies))
	}
	for _, v := range verifies {
		var p map[string]any
		_ = json.Unmarshal(v.Payload, &p)
		if p["verdict"] != "verified" {
			t.Fatalf("verify 结论应 verified: %s", v.Payload)
		}
	}
	var cvActive, cvVerifying bool
	for _, e := range findEventKinds(t, evs, "config_version") {
		var p map[string]any
		_ = json.Unmarshal(e.Payload, &p)
		if p["to"] == "active" {
			cvActive = true
		}
		if p["to"] == model.CVStatusVerifying {
			cvVerifying = true
		}
	}
	if !cvActive || !cvVerifying {
		t.Fatalf("版本状态事件缺 verifying/active: %v %v", cvVerifying, cvActive)
	}

	// 判败自动回滚（平台基线路径）：原单任务流有 rollback 事件（携回滚单号）；回滚单有自身任务行
	w2 := newDispatchWorld(t)
	actor2 := repo.AuditActor{Name: "dispatch-exec-test"}
	tid2 := w2.verTargetID(t)
	v0b, _, _ := w2.db.CreateGeneratedVersion(tid2, "v0-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{}}`), nil, actor2)
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		_ = w2.db.TransitionConfigVersion(v0b, mv[0], mv[1], actor2, nil)
	}
	_, _ = w2.db.ActivateConfigVersion(v0b, actor2)
	// 第一片终判判败（建回滚单）；回滚单验活挂起（suspend）
	w2.e.SetEvidence(&rollingEvidence{perCall: []string{"fail", "suspend", "suspend"}})
	order2 := w2.buildDispatchOrder(t, false, map[string]any{"rollback_base": v0b})
	o2 := waitOrderTerminal(t, w2.db, order2, 30*time.Second)
	if o2.Status != model.OrderPartialFail {
		t.Fatalf("判败单应 partial_failed: %s", o2.Status)
	}
	task2ID := taskIDOfOrder(t, w2.db, order2)
	var rbEvent *model.TaskEvent
	for _, e := range eventsOf(t, w2.db, task2ID) {
		if findEventKinds(t, []model.TaskEvent{e}, "rollback") != nil {
			rbEvent = &e
			break
		}
	}
	if rbEvent == nil {
		t.Fatal("判败原单任务流应含 rollback 事件")
	}
	var rp map[string]any
	_ = json.Unmarshal(rbEvent.Payload, &rp)
	if rp["rollback_triggered"] != true || rp["rollback_order_id"] == nil {
		t.Fatalf("rollback 事件应携触发标记与回滚单号: %s", rbEvent.Payload)
	}
	// 回滚单自身任务行（config_dispatch）在案
	rbOrderID, _ := rp["rollback_order_id"].(float64)
	rbTaskID, err := w2.db.OrderTaskID(int64(rbOrderID))
	if err != nil || rbTaskID == 0 {
		t.Fatalf("回滚单应有自身任务行: %v %v", rbTaskID, err)
	}
	rbTask := waitTaskTerminal(t, w2.db, rbTaskID, 15*time.Second)
	if rbTask.Kind != model.TaskKindConfigDispatch {
		t.Fatalf("回滚单任务 kind 应 config_dispatch: %s", rbTask.Kind)
	}
}

// ---- 阻塞通道（取消真停观测点）----

type blockingChannel struct {
	entered chan struct{}
	in      bool
}

func newBlockingChannel() *blockingChannel {
	return &blockingChannel{entered: make(chan struct{})}
}

func (b *blockingChannel) markIn() {
	if !b.in {
		b.in = true
		close(b.entered)
	}
}

func (b *blockingChannel) Probe(ctx context.Context) error {
	b.markIn()
	<-ctx.Done() // 阻塞至取消（真停观测点：取消前不得放行）
	return ctx.Err()
}

func (b *blockingChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	return &sshx.RunResult{ExitCode: 0}, nil
}
func (b *blockingChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	return nil
}
func (b *blockingChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}
func (b *blockingChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return "", nil
}
func (b *blockingChannel) Close() error { return nil }

func waitTrue(t *testing.T, ch chan struct{}, timeout time.Duration) bool {
	t.Helper()
	select {
	case <-ch:
		return true
	case <-time.After(timeout):
		return false
	}
}

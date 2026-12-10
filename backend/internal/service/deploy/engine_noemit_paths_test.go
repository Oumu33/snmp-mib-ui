// engine_noemit_paths_test.go —— F-2 未验项闭合：两路径不发事件的测试钉（ §7 未验项②）。
// ① 起跑前取消（runOrder 入口 ctx 已撤）：取消非判败，订单 failed 收尾但不落 platform_events——
//
//	承件注记该分支「取消竞态窗不宜单测钉」，本钉以直接调用 runOrder 携预撤 ctx 的方式把窗口关死
//	（等价语义、零竞态：ctx.Err() 在入口检查处必为已撤）。
//
// ② 启动对账 ReconcileInterrupted 中断判败：属对账口径，不发事件——queued 无进度与 running 有
//
//	步骤进度两形态各钉一次。
//
// 通道零注入零真实网络（取消分支在通道材料装配之前；对账不执行）；库为临时库（migrations 真跑）。
package deploy

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// TestPreStartCancelLandsNoPlatformEvent 起跑前取消：订单 failed、步骤未动（skipped+取消注记）、
// 事件零行（取消非判败——该分支自行收尾，不经 emitDeployFailureEvent）。
func TestPreStartCancelLandsNoPlatformEvent(t *testing.T) {
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{})
	orderID := buildDryRunOrder(t, db, "hash--cancel", []int64{7}, []string{"c1"})

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // 起跑前已撤：runOrder 入口检查处 ctx.Err() 必非 nil
	if err := e.runOrder(ctx, orderID); err != nil {
		t.Fatalf("起跑前取消分支应 nil 收尾，实得 err=%v", err)
	}

	o, err := db.GetOrder(orderID)
	if err != nil {
		t.Fatalf("读订单: %v", err)
	}
	if o.Status != model.OrderFailed {
		t.Fatalf("取消收尾应 failed，实得 %s", o.Status)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("解析 steps: %v", err)
	}
	if len(steps.Hosts) != 1 {
		t.Fatalf("应恰 1 台，实得 %d", len(steps.Hosts))
	}
	h := steps.Hosts[0]
	if h.Status != model.HostRunSkipped {
		t.Fatalf("未起跑台应 skipped（不冒充执行/失败），实得 %s", h.Status)
	}
	if h.FailureMsg == "" || !strings.Contains(h.FailureMsg, "任务取消") {
		t.Fatalf("应携取消语境回执: %q", h.FailureMsg)
	}
	for _, s := range h.Steps {
		if s.Status != model.StepSkipped {
			t.Fatalf("步骤 %d（%s）应 skipped，实得 %s", s.Seq, s.Stage, s.Status)
		}
	}

	evs, total := listAllEvents(t, db)
	if total != 0 || len(evs) != 0 {
		t.Fatalf("取消路径不发事件：实得 total=%d len=%d", total, len(evs))
	}
}

// TestReconcileQueuedOrderLandsNoPlatformEvent 启动对账（queued 无步骤进度）：直接判 failed，零事件。
func TestReconcileQueuedOrderLandsNoPlatformEvent(t *testing.T) {
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{})
	orderID := buildDryRunOrder(t, db, "hash--reconcile-queued", []int64{7}, []string{"c1"})

	e.ReconcileInterrupted()

	o, err := db.GetOrder(orderID)
	if err != nil {
		t.Fatalf("读订单: %v", err)
	}
	if o.Status != model.OrderFailed {
		t.Fatalf("对账应判 failed，实得 %s", o.Status)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("解析 steps: %v", err)
	}
	for _, s := range steps.Hosts[0].Steps {
		if s.Status != model.StepPending {
			t.Fatalf("queued 无进度形态步骤应保持 pending（步骤未动），实得 %s", s.Status)
		}
	}
	evs, total := listAllEvents(t, db)
	if total != 0 || len(evs) != 0 {
		t.Fatalf("启动对账不发事件（queued）：实得 total=%d len=%d", total, len(evs))
	}
}

// TestReconcileRunningProgressLandsNoPlatformEvent 启动对账（running 有步骤进度）：running 步骤
// 如实判失败并携对账注记、主机/订单判败，零事件。
func TestReconcileRunningProgressLandsNoPlatformEvent(t *testing.T) {
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{})
	orderID := buildDryRunOrder(t, db, "hash--reconcile-running", []int64{7}, []string{"c1"})

	// 布置中断形态：订单 running、主机 running、预检步已成功（检查点）、制品步 running。
	var steps model.OrderSteps
	o, err := db.GetOrder(orderID)
	if err != nil {
		t.Fatalf("读订单: %v", err)
	}
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("解析 steps: %v", err)
	}
	steps.Hosts[0].Status = model.HostRunRunning
	steps.Hosts[0].Steps[0].Status = model.StepSucceeded
	steps.Hosts[0].Steps[1].Status = model.StepRunning
	b, _ := json.Marshal(steps)
	if err := db.SaveOrderSteps(orderID, b); err != nil {
		t.Fatalf("落中断形态 steps: %v", err)
	}
	if err := db.TransitionOrder(orderID, model.OrderQueued, model.OrderRunning); err != nil {
		t.Fatalf("迁 running: %v", err)
	}

	e.ReconcileInterrupted()

	o2, err := db.GetOrder(orderID)
	if err != nil {
		t.Fatalf("读订单: %v", err)
	}
	if o2.Status != model.OrderFailed {
		t.Fatalf("对账应判 failed，实得 %s", o2.Status)
	}
	var got model.OrderSteps
	if err := json.Unmarshal(o2.Steps, &got); err != nil {
		t.Fatalf("解析 steps: %v", err)
	}
	h := got.Hosts[0]
	if h.Status != model.HostRunFailed {
		t.Fatalf("中断台应 failed，实得 %s", h.Status)
	}
	if got.Hosts[0].Steps[0].Status != model.StepSucceeded {
		t.Fatalf("检查点步不应被对账改写，实得 %s", got.Hosts[0].Steps[0].Status)
	}
	s := got.Hosts[0].Steps[1]
	if s.Status != model.StepFailed {
		t.Fatalf("running 步骤应判失败，实得 %s", s.Status)
	}
	if !strings.Contains(s.Error, "启动对账") {
		t.Fatalf("应携对账注记: %q", s.Error)
	}
	evs, total := listAllEvents(t, db)
	if total != 0 || len(evs) != 0 {
		t.Fatalf("启动对账不发事件（running 有进度）：实得 total=%d len=%d", total, len(evs))
	}
}

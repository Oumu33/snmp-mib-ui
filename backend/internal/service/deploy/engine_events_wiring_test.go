// engine_events_wiring_test.go —— F-2 产生方接线（deploy 路）引擎面单测：部署订单真实失败
// 终态（failed/partial_failed）落 platform_events 恰一行（kind=deploy_failed/severity=error/
// source=deploy/ref_type=deploy_order+ref_id=订单号；内容三要素=订单号/组件/失败原因，不记
// 凭据）；成功单零事件（防过发）。通道为 fake/注入（零真实网络）；库为临时库（migrations 真跑）。
package deploy

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// waitEngineIdle 等订单执行器 goroutine 完整收尾（active 注销发生在 runOrder 返回之后——
// 终态先落、事件后落的异步窗由此消除，断言不竞态）。
func waitEngineIdle(t *testing.T, e *Engine, orderID int64) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		idle := !e.active[orderID]
		e.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("订单 %d 执行器 5s 未收尾", orderID)
}

func listAllEvents(t *testing.T, db *repo.DB) ([]repo.PlatformEvent, int) {
	t.Helper()
	evs, total, err := db.ListPlatformEvents(repo.PlatformEventFilter{}, 1, 50)
	if err != nil {
		t.Fatalf("读事件: %v", err)
	}
	return evs, total
}

// ① 整单失败（单台预检拒：通道材料不可用——与真实面 fingerprint_mismatch 同形）→ 恰一行事件，
// 四字段口径 + 三要素内容逐项核对。
func TestDeployOrderFailureLandsPlatformEvent(t *testing.T) {
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{})
	orderID := buildDryRunOrder(t, db, "hash-f2-fail", []int64{1}, []string{"c1"})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return nil, nil, fmt.Errorf("sshx[fingerprint_mismatch]: 主机未登记 SSH host key 指纹（纳管时登记，SPEC 10.4.2）；禁未验指纹连接")
	}
	e.Enqueue(orderID)
	if st := waitTerminal(t, db, orderID, 30*time.Second); st != model.OrderFailed {
		t.Fatalf("订单应 failed，实得 %s", st)
	}
	waitEngineIdle(t, e, orderID)

	evs, total := listAllEvents(t, db)
	if total != 1 || len(evs) != 1 {
		t.Fatalf("失败单应落恰 1 行事件，实得 total=%d len=%d", total, len(evs))
	}
	ev := evs[0]
	if ev.Kind != "deploy_failed" || ev.Severity != "error" || ev.Source != "deploy" {
		t.Fatalf("字段口径失配: kind=%s severity=%s source=%s", ev.Kind, ev.Severity, ev.Source)
	}
	if ev.RefType != "deploy_order" || ev.RefID == nil || *ev.RefID != orderID {
		t.Fatalf("ref 口径失配: ref_type=%q ref_id=%v want=%d", ev.RefType, ev.RefID, orderID)
	}
	for _, frag := range []string{"部署订单", fmt.Sprint(orderID), "failed", "c1"} {
		if !strings.Contains(ev.Title, frag) {
			t.Fatalf("title 应含订单号/终态/组件三要素: %q 缺 %q", ev.Title, frag)
		}
	}
	for _, frag := range []string{"主机 1", "env_preflight_failed", "fingerprint_mismatch"} {
		if !strings.Contains(ev.Detail, frag) {
			t.Fatalf("detail 应含失败原因: %q 缺 %q", ev.Detail, frag)
		}
	}
	if ev.Read || ev.ReadAt != nil {
		t.Fatalf("新事件应未读: read=%v read_at=%v", ev.Read, ev.ReadAt)
	}
}

// ② 部分失败（两台：一台通道注入失败、一台 fake 成功）→ 恰一行事件，成功台不进原因行。
func TestDeployOrderPartialFailLandsPlatformEvent(t *testing.T) {
	db := engineTestDB(t)
	// 错峰梯度归零（与 G1/G3 既有夹具手法同款；g3_gate_test.go 既有登记，不在本线修）
	stash := hostStartGap
	hostStartGap = 0
	defer func() { hostStartGap = stash }()

	probe := &concurrencyProbe{}
	e := NewEngine(db, nil, nil, nil, EngineConfig{})
	orderID := buildDryRunOrder(t, db, "hash-f2-partial", []int64{11, 12}, []string{"c1"})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		if hr.HostID == 12 {
			return nil, nil, fmt.Errorf("主机 12 通道材料不可用（夹具注入）")
		}
		return &fakeChannel{hostID: hr.HostID, probe: probe}, func() {}, nil
	}
	e.Enqueue(orderID)
	if st := waitTerminal(t, db, orderID, 30*time.Second); st != model.OrderPartialFail {
		t.Fatalf("订单应 partial_failed，实得 %s", st)
	}
	waitEngineIdle(t, e, orderID)

	evs, total := listAllEvents(t, db)
	if total != 1 || len(evs) != 1 {
		t.Fatalf("部分失败单应落恰 1 行事件，实得 total=%d len=%d", total, len(evs))
	}
	ev := evs[0]
	if ev.Kind != "deploy_failed" || ev.Severity != "error" {
		t.Fatalf("字段口径失配: kind=%s severity=%s", ev.Kind, ev.Severity)
	}
	if !strings.Contains(ev.Title, "partial_failed") || !strings.Contains(ev.Title, fmt.Sprint(orderID)) {
		t.Fatalf("title 应含终态 partial_failed 与订单号: %q", ev.Title)
	}
	if !strings.Contains(ev.Detail, "主机 12（failed）") || !strings.Contains(ev.Detail, "通道材料不可用") {
		t.Fatalf("detail 应含失败台原因: %q", ev.Detail)
	}
	if strings.Contains(ev.Detail, "主机 11") {
		t.Fatalf("成功台不进原因行: %q", ev.Detail)
	}
}

// ③ 整单成功 → 零事件（防过发：失败终态才落事件）。
func TestDeployOrderSuccessLandsNoPlatformEvent(t *testing.T) {
	db := engineTestDB(t)
	probe := &concurrencyProbe{}
	e := newTestEngine(db, probe)
	orderID := buildDryRunOrder(t, db, "hash-f2-ok", []int64{1}, []string{"c1"})
	e.Enqueue(orderID)
	if st := waitTerminal(t, db, orderID, 30*time.Second); st != model.OrderSucceeded {
		t.Fatalf("订单应 succeeded，实得 %s", st)
	}
	waitEngineIdle(t, e, orderID)
	if _, total := listAllEvents(t, db); total != 0 {
		t.Fatalf("成功单应零事件，实得 total=%d", total)
	}
}

// exectoken_gate_test.go —— 部署引擎双链执行令牌仲裁闸单测（WP-10 缺口 A-4 SSH 同查；SPEC 11.8）。
// 钉死：target-plan 链 execute 单他通道持牌未过期=开工前拒单（词面显形+零通道开启+余步 skipped）、
// dry-run 豁免（无主机写动作不冒充执行）、dispatch 链同闸（分片级拒止→全单停滚——H3 灰度纪律
// 8.2.4 定版「上一片判败则全单停滚，未动片不动」，令牌粒度=整机不等于滚动豁免）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// buildGateExecOrder 建 execute 口径 install 单（单主机；闸在开工前触发，通道/步骤骨架不被触达）。
func buildGateExecOrder(t *testing.T, db *repo.DB, hostID int64) int64 {
	t.Helper()
	hosts := []model.Host{{ID: hostID, Name: fmt.Sprintf("host-%d", hostID), MgmtIP: "127.0.0.1"}}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"c1"}, ResolvedKeys: []string{"c1"}, HostIDs: []int64{hostID},
		Components: map[string]model.Component{"c1": {Key: "c1", ID: 1}},
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeInstall, []string{"c1"}, hosts, nil))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: fmt.Sprintf("gate-%d-%d", hostID, time.Now().UnixNano()),
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "gate-test"},
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	return id
}

// TestRunHostGateBlockedByAgentToken execute 单+agent 持牌未过期 → 开工前拒单：
// 主机 failed 词面「执行令牌仲裁拦截」、通道零开启（SSH 未触主机）、余步 skipped。
func TestRunHostGateBlockedByAgentToken(t *testing.T) {
	db := engineTestDB(t)
	hostID := int64(61)
	if _, _, err := db.IssueExecTokenForChannel(hostID, nil, repo.ExecTokenHolderAgent, "gate-test", time.Now().UTC().UnixMilli(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发 agent 牌: %v", err)
	}
	var opened atomic.Bool
	e := NewEngine(db, nil, nil, nil, EngineConfig{MaxHostConcurrency: HostConcurrencyInit})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		opened.Store(true)
		return &fakeChannel{hostID: hr.HostID}, func() {}, nil
	}
	id := buildGateExecOrder(t, db, hostID)
	e.Enqueue(id)
	waitTerminal(t, db, id, 10*time.Second)

	o, err := db.GetOrder(id)
	if err != nil {
		t.Fatalf("读单: %v", err)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
	hr := steps.Hosts[0]
	if hr.Status != model.HostRunFailed {
		t.Fatalf("主机应 failed: %s", hr.Status)
	}
	if !strings.Contains(hr.FailureMsg, "执行令牌仲裁拦截") || !strings.Contains(hr.FailureMsg, "agent") {
		t.Fatalf("失败词面应显形拦截+持牌者: %s", hr.FailureMsg)
	}
	if opened.Load() {
		t.Fatalf("仲裁拦截应发生在通道开启前（SSH 零触主机）")
	}
	for _, s := range hr.Steps {
		if s.Status != model.StepSkipped {
			t.Fatalf("拦截后余步应 skipped: step %d=%s", s.Seq, s.Status)
		}
	}
}

// TestRunHostGateDryRunExempt dry-run 无主机写动作 → 闸豁免照常跑（持牌在场不拦只读面）。
func TestRunHostGateDryRunExempt(t *testing.T) {
	db := engineTestDB(t)
	hostID := int64(62)
	if _, _, err := db.IssueExecTokenForChannel(hostID, nil, repo.ExecTokenHolderAgent, "gate-test", time.Now().UTC().UnixMilli(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发 agent 牌: %v", err)
	}
	e := newTestEngine(db, &concurrencyProbe{})
	id := buildDryRunOrder(t, db, fmt.Sprintf("gate-dry-%d", time.Now().UnixNano()), []int64{hostID}, []string{"c1"})
	e.Enqueue(id)
	st := waitTerminal(t, db, id, 15*time.Second)
	if st != model.OrderSucceeded {
		t.Fatalf("dry-run 持牌在场应照常 succeeded（闸豁免）: %s", st)
	}
}

// TestDispatchGateBlockedPerSlice dispatch 链同闸：hostA 持牌拒止（落地前失败）→ 全单停滚
//（H3 灰度纪律 8.2.4 定版——未动片不动），hostB 未动且零通道触达；整单 partial_failed、
// 主机未动不涉回滚（无自动回滚单）。
func TestDispatchGateBlockedPerSlice(t *testing.T) {
	w := newDispatchWorld(t)
	if _, _, err := w.db.IssueExecTokenForChannel(w.hostA, nil, repo.ExecTokenHolderAgent, "gate-test", time.Now().UTC().UnixMilli(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发 agent 牌: %v", err)
	}
	id := w.buildDispatchOrder(t, false, nil)
	o := waitOrderTerminal(t, w.db, id, 15*time.Second)
	if o.Status != model.OrderPartialFail {
		t.Fatalf("持牌片落地前拒止应 partial_failed（8.2.4）: %s", o.Status)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
	for _, h := range steps.Hosts {
		if h.HostID == w.hostA {
			if h.Status != model.HostRunFailed || !strings.Contains(h.FailureMsg, "执行令牌仲裁拦截") {
				t.Fatalf("持牌片应拒止且词面显形: %s %s", h.Status, h.FailureMsg)
			}
		}
	}
	if st := hostStep(t, o, w.hostB, model.StageGatePrecheck); st.Status != model.StepPending {
		t.Fatalf("无牌片必须未动（H3 停滚——8.2.4，未动片不动）: %+v", st)
	}
	// 两片都零通道触达：持牌片开工前拒止、无牌片未动片不动
	if len(w.chA.files) != 0 {
		t.Fatalf("持牌片应零通道触达: %v", w.chA.files)
	}
	if len(w.chB.files) != 0 {
		t.Fatalf("未动片不动（H3 停滚）不应触达通道: %v", w.chB.files)
	}
}

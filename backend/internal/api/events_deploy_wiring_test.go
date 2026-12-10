// events_deploy_wiring_test.go —— F-2 产生方接线（deploy 路）API 面全链单测：部署订单真实
// 失败（真实引擎通道链：目标主机不可读→预检拒→整单 failed）→ platform_events 落一行 →
// GET /api/events 读回（kind 筛选/未读计数/字段口径/三要素内容逐项核对）。引擎零注入、
// 零真实网络（主机档案缺失在通道材料装配前即拒）；库为临时库（migrations 真跑）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

type deployWiringEventRow struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Severity  string `json:"severity"`
	Title     string `json:"title"`
	Detail    string `json:"detail"`
	Source    string `json:"source"`
	RefType   string `json:"ref_type"`
	RefID     *int64 `json:"ref_id"`
	Read      bool   `json:"read"`
	CreatedAt int64  `json:"created_at"`
}

type deployWiringEventsResp struct {
	Data        []deployWiringEventRow `json:"data"`
	Total       int                    `json:"total"`
	UnreadTotal int                    `json:"unread_total"`
}

// TestDeployOrderFailureReadableViaEventsAPI 全链：订单失败→事件落库→GET /api/events 读回。
func TestDeployOrderFailureReadableViaEventsAPI(t *testing.T) {
	s := eventsTestServer(t)
	s.Deploy = deploy.NewEngine(s.DB, nil, nil, nil, deploy.EngineConfig{})

	// 建单（直落 repo，形态同引擎测试夹具）：组件 c1、主机 5——主机档案不入库，
	// 真实通道链在 channelForHost 处如实拒（「主机 5 不可读」），整单 failed。
	hostID := int64(5)
	resolved := []string{"c1"}
	hosts := []model.Host{{ID: hostID, Name: "f2-wiring-host", MgmtIP: "127.0.0.1"}}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeDryRun,
		ComponentKeys: resolved, ResolvedKeys: resolved, HostIDs: []int64{hostID},
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeInstall, resolved, hosts, nil))
	orderID, _, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: "hash-f2-api-wiring",
		Targets: targets, Steps: steps,
		Actor: repo.AuditActor{Name: "f2-wiring-test"},
	})
	if err != nil {
		t.Fatalf("建测试订单: %v", err)
	}
	s.Deploy.Enqueue(orderID)

	// 等真实执行链收口（轮询订单终态；执行器 goroutine 收尾在终态后，事件行再等闲）。
	deadline := time.Now().Add(30 * time.Second)
	for {
		o, err := s.DB.GetOrder(orderID)
		if err != nil {
			t.Fatalf("读订单: %v", err)
		}
		terminal := o.Status == model.OrderFailed || o.Status == model.OrderPartialFail ||
			o.Status == model.OrderSucceeded
		if terminal {
			if o.Status != model.OrderFailed {
				t.Fatalf("订单应 failed，实得 %s", o.Status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("订单 30s 未到终态（status=%s）", o.Status)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// GET /api/events?kind=deploy_failed 读回（viewer 角色即可读——读侧口径不受本线改动影响）。
	// 事件行由执行器 goroutine 在订单终态之后异步落库，计数与列表又是两次查询：
	// 断言前先轮询等事件行落定（total 与 len 同时为 1），再做严格断言——只改测试
	// 等待逻辑，不动事件产生与计数实现（全量并行跑时曾读到 total=0 len=1 的赛跑抖动）。
	var r deployWiringEventsResp
	evDeadline := time.Now().Add(10 * time.Second)
	for {
		w := driveEvents(t, s, model.RoleViewer, "/api/events?kind=deploy_failed")
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/events 应 200，实得 %d body=%s", w.Code, w.Body.String())
		}
		if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
			t.Fatalf("解码响应: %v（body=%s）", err, w.Body.String())
		}
		if r.Total == 1 && len(r.Data) == 1 {
			break
		}
		if time.Now().After(evDeadline) {
			t.Fatalf("事件行 10s 内未落定: total=%d len=%d unread=%d", r.Total, len(r.Data), r.UnreadTotal)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r.UnreadTotal != 1 {
		t.Fatalf("应恰 1 行未读事件: total=%d len=%d unread=%d", r.Total, len(r.Data), r.UnreadTotal)
	}
	ev := r.Data[0]
	if ev.Kind != "deploy_failed" || ev.Severity != "error" || ev.Source != "deploy" {
		t.Fatalf("字段口径失配: kind=%s severity=%s source=%s", ev.Kind, ev.Severity, ev.Source)
	}
	if ev.RefType != "deploy_order" || ev.RefID == nil || *ev.RefID != orderID {
		t.Fatalf("ref 口径失配: ref_type=%q ref_id=%v want=%d", ev.RefType, ev.RefID, orderID)
	}
	for _, frag := range []string{"部署订单", fmt.Sprint(orderID), "failed", "c1"} {
		if !strings.Contains(ev.Title, frag) {
			t.Fatalf("title 应含订单号/终态/组件: %q 缺 %q", ev.Title, frag)
		}
	}
	if !strings.Contains(ev.Detail, fmt.Sprintf("主机 %d", hostID)) || !strings.Contains(ev.Detail, "不可读") {
		t.Fatalf("detail 应含真实失败原因: %q", ev.Detail)
	}
	if ev.Read {
		t.Fatalf("新事件应未读")
	}

	// 未接线的产生方零冒充：全表仍只此一行（backup/health 等产生方不在本批）。
	w2 := driveEvents(t, s, model.RoleViewer, "/api/events")
	if w2.Code != http.StatusOK {
		t.Fatalf("GET /api/events 应 200，实得 %d", w2.Code)
	}
	var r2 deployWiringEventsResp
	if err := json.Unmarshal(w2.Body.Bytes(), &r2); err != nil {
		t.Fatalf("解码响应: %v", err)
	}
	if r2.Total != 1 {
		t.Fatalf("全表应仍恰 1 行（无其他产生方冒充），实得 %d", r2.Total)
	}
}

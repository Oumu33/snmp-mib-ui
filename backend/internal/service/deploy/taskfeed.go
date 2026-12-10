// taskfeed.go —— B4 任务中心与订单执行引擎的接合层：
//
//	订单入队时装配任务行（幂等键 deploy-order:<id>，kind 按订单类型映射 deploy|config_dispatch），
//	执行循环经 saveSteps 单一收口做步骤/主机/进度差分落 task_events（部署与下发两链共用——
//	SPEC 10.3 同一订单体系禁第二套），终态经 SyncOrderTask 同步任务行（cancelled 终态胜出）。
//	事件 payload 一律不含凭据材料（与订单 steps 回执同纪律——SPEC 13.2）。
//
// 事件 kind 契约（payload.kind，前端渲染依据）：
//
//	task（state/done：任务与订单生命周期；cancel 对象附取消语境）、host（state：主机行迁移）、
//	step（state：步骤迁移，含 error_class）、progress（progress：整单百分比）、
//	preflight（log：预检六项逐项回执）、verify（log：三步终判结论 verified|suspended|failed）、
//	rollback（log：判败自动回滚已触发）、rollback_finished（log：回滚单收口）、
//	config_version（log：版本状态机迁移）、double_fail（log：双败挂起）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"log"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// orderTaskKind 订单类型 → 任务 kind（SPEC tasks.kind 词表；upgrade/uninstall 未点亮但映射先行）。
func orderTaskKind(orderType string) string {
	switch orderType {
	case model.OrderTypeInstall, model.OrderTypeUpgrade, model.OrderTypeUninstall:
		return model.TaskKindDeploy
	default: // config_update / rollback
		return model.TaskKindConfigDispatch
	}
}

// orderTaskKindOf 订单 → 任务 kind（件2：部署单整单回滚单 order_type=rollback 但走部署执行链，
// 任务归 deploy；其余同 orderTaskKind）。
func orderTaskKindOf(o *model.DeployOrder) string {
	if IsDeployRollbackOrder(o) {
		return model.TaskKindDeploy
	}
	return orderTaskKind(o.OrderType)
}

// orderTaskTitle 任务标题（人读；详情页以 payload 结构化字段为准）。
func orderTaskTitle(o *model.DeployOrder) string {
	kind := orderTaskKindOf(o)
	var plan model.OrderTargetPlan
	_ = json.Unmarshal(o.Targets, &plan)
	if kind == model.TaskKindConfigDispatch {
		var dp model.DispatchTargetPlan
		_ = json.Unmarshal(o.Targets, &dp)
		label := "下发"
		if o.OrderType == model.OrderTypeRollback {
			label = "回滚"
		}
		ver := ""
		if dp.ConfigVersionID != 0 {
			ver = fmt.Sprintf("，版本 v%d", dp.ConfigVersionID)
		}
		return fmt.Sprintf("%s订单 #%d（%s%s，%d 分片）", label, o.ID, o.OrderType, ver, len(dp.Slices))
	}
	if plan.RollbackKind == model.RollbackKindDeployOrder {
		return fmt.Sprintf("整单回滚订单 #%d（回滚原单 #%d，%d 组件 × %d 主机）", o.ID, plan.RollbackOfOrder,
			len(plan.ResolvedKeys), len(plan.HostIDs))
	}
	return fmt.Sprintf("部署订单 #%d（%s，%d 组件 × %d 主机）", o.ID, o.OrderType,
		len(plan.ResolvedKeys), len(plan.HostIDs))
}

// orderTaskPayload 任务 payload（详情页关联订单与主机名显示的结构化载体）。
func orderTaskPayload(o *model.DeployOrder) json.RawMessage {
	out := map[string]any{"order_id": o.ID, "order_type": o.OrderType, "plan_hash": o.PlanHash}
	if orderTaskKindOf(o) == model.TaskKindConfigDispatch {
		var dp model.DispatchTargetPlan
		if json.Unmarshal(o.Targets, &dp) == nil {
			out["exec_mode"] = dp.ExecMode
			out["config_version_id"] = dp.ConfigVersionID
			out["slices"] = len(dp.Slices)
			hosts := make([]model.TaskHostRef, 0, len(dp.Slices))
			for _, sl := range dp.Slices {
				hosts = append(hosts, model.TaskHostRef{ID: sl.HostID, Name: sl.HostName})
			}
			out["hosts"] = hosts
			out["component_keys"] = []string{dp.ComponentKey}
		}
	} else {
		var plan model.OrderTargetPlan
		if json.Unmarshal(o.Targets, &plan) == nil {
			out["exec_mode"] = plan.ExecMode
			out["component_keys"] = plan.ResolvedKeys
			hosts := make([]model.TaskHostRef, 0, len(plan.HostIDs))
			for _, id := range plan.HostIDs {
				name := ""
				for _, hr := range planHostNames(o) {
					if hr.ID == id {
						name = hr.Name
					}
				}
				hosts = append(hosts, model.TaskHostRef{ID: id, Name: name})
			}
			out["hosts"] = hosts
		}
	}
	return mustJSON(out)
}

// planHostNames 从 steps JSON 取主机名（targets 的 OrderTargetPlan 不含主机名——名字在执行视图）。
func planHostNames(o *model.DeployOrder) []model.TaskHostRef {
	var steps model.OrderSteps
	if json.Unmarshal(o.Steps, &steps) != nil {
		return nil
	}
	out := make([]model.TaskHostRef, 0, len(steps.Hosts))
	for _, h := range steps.Hosts {
		out = append(out, model.TaskHostRef{ID: h.HostID, Name: h.HostName})
	}
	return out
}

// ensureTask 订单任务行装配（幂等；Enqueue/Resume 入队同步调用——API 响应返回前 task_id 已回填）。
// 失败只记日志不阻断执行：任务中心是观察面，禁因观察面故障改变订单执行语义。
func (e *Engine) ensureTask(o *model.DeployOrder) int64 {
	if o.TaskID != nil && *o.TaskID > 0 {
		e.rememberTaskID(o.ID, *o.TaskID)
		return *o.TaskID
	}
	if id := e.cachedTaskID(o.ID); id > 0 {
		return id
	}
	taskID, _, err := e.db.EnsureOrderTask(orderTaskKindOf(o), orderTaskTitle(o), o.ID,
		orderTaskPayload(o), o.CreatedBy)
	if err != nil {
		log.Printf("[deploy] 订单 %d 任务行装配失败（执行不阻断）: %v", o.ID, err)
		return 0
	}
	e.rememberTaskID(o.ID, taskID)
	return taskID
}

// ---- 订单 → 任务 ID 缓存（saveSteps 热路径禁逐次查库）----

func (e *Engine) rememberTaskID(orderID, taskID int64) {
	e.mu.Lock()
	e.taskIDs[orderID] = taskID
	e.mu.Unlock()
}

func (e *Engine) cachedTaskID(orderID int64) int64 {
	e.mu.Lock()
	id := e.taskIDs[orderID]
	e.mu.Unlock()
	return id
}

// taskForOrder 订单当前任务行 ID（缓存未命中回查库——进程重启后 saveSteps 差分续接；0=无关联）。
func (e *Engine) taskForOrder(orderID int64) int64 {
	if id := e.cachedTaskID(orderID); id > 0 {
		return id
	}
	taskID, err := e.db.OrderTaskID(orderID)
	if err != nil || taskID == 0 {
		return 0
	}
	e.rememberTaskID(orderID, taskID)
	return taskID
}

// ---- 生命周期同步 ----

// syncTaskRunning 订单起跑（queued→running）同步任务行；terminal 由 syncTaskTerminal 收口。
func (e *Engine) syncTaskRunning(orderID int64) {
	taskID := e.taskForOrder(orderID)
	if taskID == 0 {
		return
	}
	if _, _, err := e.db.SyncOrderTask(taskID, model.TaskStatusRunning, 0, false, nil, nil); err != nil {
		log.Printf("[deploy] 订单 %d 任务行 running 同步失败: %v", orderID, err)
	}
}

// syncTaskTerminal 订单终态同步（两条执行链收口共用；重读订单取真值）。
func (e *Engine) syncTaskTerminal(orderID int64) {
	taskID := e.taskForOrder(orderID)
	if taskID == 0 {
		return
	}
	o, err := e.db.GetOrder(orderID)
	if err != nil || o == nil {
		log.Printf("[deploy] 订单 %d 终态任务同步失败（订单不可读）: %v", orderID, err)
		return
	}
	taskStatus, ok := model.OrderTaskStatus(o.Status)
	if !ok {
		return // 非终态（理论不可达——终态收口只读终态订单）
	}
	var steps model.OrderSteps
	_ = json.Unmarshal(o.Steps, &steps)
	result := mustJSON(map[string]any{
		"order_id": orderID, "order_type": o.OrderType, "order_final": o.Status,
		"hosts": hostSummaryOf(steps),
	})
	if _, eff, err := e.db.SyncOrderTask(taskID, taskStatus, 100, true, result, nil); err != nil {
		log.Printf("[deploy] 订单 %d 任务行终态同步失败: %v", orderID, err)
	} else if eff != taskStatus {
		log.Printf("[deploy] 订单 %d 任务行保持 %s（取消为本终态胜出；订单终态 %s 见 result）", orderID, eff, o.Status)
	}
}

func hostSummaryOf(steps model.OrderSteps) []map[string]any {
	out := make([]map[string]any, 0, len(steps.Hosts))
	for _, h := range steps.Hosts {
		out = append(out, map[string]any{
			"host_id": h.HostID, "host_name": h.HostName, "status": h.Status, "failure_class": h.FailureClass,
		})
	}
	return out
}

// ---- 取消注册表（执行器真停）----

// CancelOrder 取消订单执行：撤销订单执行上下文（在途通道操作随 ctx 中止、未起跑步骤不再执行）。
// 返回执行器是否在场（订单在本进程在跑）。订单状态机不设 cancelled——订单按自身词表收口
// （终态 failed/partial_failed，取消语境由步骤回执与任务行承载；DESIGN §3.4 任务级 cancelled 记于 tasks）。
func (e *Engine) CancelOrder(orderID int64) bool {
	e.mu.Lock()
	cancel, active := e.cancelFns[orderID]
	e.mu.Unlock()
	if !active {
		return false
	}
	log.Printf("[deploy] 订单 %d 收到取消指令（执行器真停）", orderID)
	cancel()
	return true
}

// takeCancelCtx 入队时登记可取消上下文（Enqueue/Resume 共用；runOrder 使用之）。
func (e *Engine) takeCancelCtx(orderID int64) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	e.mu.Lock()
	e.cancelFns[orderID] = cancel
	e.mu.Unlock()
	return ctx, func() {
		e.mu.Lock()
		delete(e.cancelFns, orderID)
		e.mu.Unlock()
		cancel()
	}
}

// ---- saveSteps 差分 → task_events（单一收口：部署链与下发链每次步骤落库都经此）----

// emitStepsDiff 保存前（oldSteps，库内现行全量视图）后（fresh，本台新态）差分：步骤迁移/
// 主机迁移/预检回执落事件，整单进度经 BumpTaskProgress 推进（同值自动抑制事件）。
// taskForOrder=0（B4 前存量订单无任务行）时整体跳过——观察面缺席不碰执行面。
func (e *Engine) emitStepsDiff(orderID int64, oldSteps model.OrderSteps, fresh *model.HostRun) {
	taskID := e.taskForOrder(orderID)
	if taskID == 0 {
		return
	}
	var oldHost *model.HostRun
	for i := range oldSteps.Hosts {
		if oldSteps.Hosts[i].HostID == fresh.HostID {
			oldHost = &oldSteps.Hosts[i]
			break
		}
	}
	var evs []repo.TaskEventIn
	add := func(typ string, payload map[string]any) {
		evs = append(evs, repo.TaskEventIn{Type: typ, Payload: mustJSON(payload)})
	}
	if oldHost != nil {
		if oldHost.Status != fresh.Status {
			add(model.TaskEventState, map[string]any{
				"kind": "host", "host_id": fresh.HostID, "host_name": fresh.HostName,
				"from": oldHost.Status, "to": fresh.Status,
				"failure_class": fresh.FailureClass, "failure_msg": fresh.FailureMsg,
			})
		}
		if len(fresh.Preflight) > 0 && len(oldHost.Preflight) == 0 {
			add(model.TaskEventLog, map[string]any{
				"kind": "preflight", "host_id": fresh.HostID, "host_name": fresh.HostName,
				"items": fresh.Preflight, "ok": fresh.Status != model.HostRunFailed,
			})
		}
		for _, ns := range fresh.Steps {
			for _, os := range oldHost.Steps {
				if os.Seq == ns.Seq && os.Stage == ns.Stage && os.Status != ns.Status {
					add(model.TaskEventState, map[string]any{
						"kind": "step", "host_id": fresh.HostID, "host_name": fresh.HostName,
						"step_seq": ns.Seq, "stage": ns.Stage, "component_key": ns.ComponentKey,
						"action": ns.Action, "from": os.Status, "to": ns.Status,
						"error_class": ns.ErrorClass, "error": ns.Error,
					})
					break
				}
			}
		}
	}
	// 整单进度：oldSteps 换入本台新态后计算（禁为进度再查一遍库——saveSteps 已持全量前态）
	eff := model.OrderSteps{Hosts: make([]model.HostRun, len(oldSteps.Hosts))}
	copy(eff.Hosts, oldSteps.Hosts)
	replaced := false
	for i := range eff.Hosts {
		if eff.Hosts[i].HostID == fresh.HostID {
			eff.Hosts[i] = *fresh
			replaced = true
		}
	}
	if !replaced {
		eff.Hosts = append(eff.Hosts, *fresh)
	}
	done, total := progressCounts(eff)
	pct := 0
	if total > 0 {
		pct = done * 100 / total
	}
	if err := e.db.BumpTaskProgress(taskID, pct, mustJSON(map[string]any{
		"kind": "progress", "progress": pct, "done_steps": done, "total_steps": total,
	})); err != nil {
		log.Printf("[deploy] 订单 %d 任务进度推进失败: %v", orderID, err)
	}
	// 步骤/主机/预检事件（可空；进度事件由 BumpTaskProgress 独立承载，两处不重复）
	if len(evs) > 0 {
		if err := e.db.AppendTaskEvents(taskID, evs); err != nil {
			log.Printf("[deploy] 订单 %d 任务事件追加失败: %v", orderID, err)
		}
	}
}

// progressCounts 全量步骤视图中已决步骤数（succeeded/failed/skipped 均为已决——
// 失败停该台后余步 skipped，订单不会再回到这些步骤）。
func progressCounts(steps model.OrderSteps) (done, total int) {
	for _, h := range steps.Hosts {
		for _, s := range h.Steps {
			total++
			switch s.Status {
			case model.StepSucceeded, model.StepFailed, model.StepSkipped:
				done++
			}
		}
	}
	return done, total
}

// taskEvent 追加单条事件（下发链里程碑入口：验证结论/回滚/版本迁移/双败挂起）。
func (e *Engine) taskEvent(orderID int64, typ string, payload map[string]any) {
	taskID := e.taskForOrder(orderID)
	if taskID == 0 {
		return
	}
	if err := e.db.AppendTaskEvents(taskID, []repo.TaskEventIn{{Type: typ, Payload: mustJSON(payload)}}); err != nil {
		log.Printf("[deploy] 订单 %d 任务事件追加失败: %v", orderID, err)
	}
}

// taskEventJSON 追加单条事件（payload 已序列化形态——verify 回执原样透传用）。
func (e *Engine) taskEventRaw(orderID int64, typ string, payload json.RawMessage) {
	taskID := e.taskForOrder(orderID)
	if taskID == 0 {
		return
	}
	if err := e.db.AppendTaskEvents(taskID, []repo.TaskEventIn{{Type: typ, Payload: payload}}); err != nil {
		log.Printf("[deploy] 订单 %d 任务事件追加失败: %v", orderID, err)
	}
}

// markCancelledHosts 取消后余量主机/步骤的收尾标记（未起跑部分如实 skipped，不冒充成功/失败）。
func (e *Engine) markCancelledHosts(orderID int64, steps *model.OrderSteps, fromIdx int) {
	for i := fromIdx; i < len(steps.Hosts); i++ {
		h := &steps.Hosts[i]
		if h.Status == model.HostRunSucceeded {
			continue
		}
		for si := range h.Steps {
			if h.Steps[si].Status == model.StepPending || h.Steps[si].Status == model.StepRunning {
				h.Steps[si].Status = model.StepSkipped
				h.Steps[si].Detail = mustJSON(map[string]string{"note": "任务已取消（用户取消：执行器真停，本步未起跑）"})
			}
		}
		if h.Status != model.HostRunFailed {
			h.Status = model.HostRunSkipped
			h.FailureMsg = "任务取消（用户取消：该台未起跑）"
		}
	}
	_ = e.db.SaveOrderSteps(orderID, mustJSON(steps))
}

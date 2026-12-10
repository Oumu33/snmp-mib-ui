// dispatch_group_exec.go —— 分组下发执行（缺口① C 案，2026-12-05）：
// 多版本同单的两相执行——先全员落地（写盘+生效），再逐片联合终判。配对版本
// （exporter 新模块 + vmagent 新 job）互为前置的死锁由此消除：取证时点在双方
// 都生效之后，窗口锚定各片自己的生效时刻、按联合内最慢周期折算（证据标准
// 与单发逐字一致，不放宽）。任一相位判败 → 整组回滚（逐成员按其备份/基线建
// rollback 单，走同一状态机）；挂起 → 全组不推进 active。
package deploy

import (
	"context"
	"fmt"
	"log"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// runGroupDispatchOrder 分组订单执行主流程（runDispatchOrder 在 GroupMode 时分流到此；
// 订单状态已由主流程迁到 running）。同主机约束在建单期已硬拦——全程只持一把主机锁。
func (e *Engine) runGroupDispatchOrder(ctx context.Context, o *model.DeployOrder, plan *model.DispatchTargetPlan, steps *model.OrderSteps) error {
	actor := repo.AuditActor{Name: "dispatch-engine"}
	n := len(steps.Hosts)
	memberPlans := make([]*model.DispatchTargetPlan, n)
	for i := range plan.Slices {
		memberPlans[i] = e.memberPlanFor(plan, &plan.Slices[i])
	}
	sem := e.hostSem
	sem <- struct{}{}
	lock := e.hostLock(steps.Hosts[0].HostID)
	lock.Lock()
	defer func() {
		lock.Unlock()
		<-sem
	}()

	runs := make([]*sliceRun, n)
	landedIdx := []int{}
	verifyingStarted := map[int]bool{}
	markVerifying := func(i int) {
		if verifyingStarted[i] {
			return
		}
		verifyingStarted[i] = true
		vid := memberPlans[i].ConfigVersionID
		if err := e.db.TransitionConfigVersion(vid, model.CVStatusDispatched, model.CVStatusVerifying, actor,
			map[string]any{"order_id": o.ID, "slice_host": steps.Hosts[i].HostID, "group": true}); err != nil {
			log.Printf("[dispatch] 分组订单 %d 成员版本 %d verifying 迁移未落（幂等口径）: %v", o.ID, vid, err)
		} else {
			e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
				"kind": "config_version", "config_version_id": vid,
				"from": model.CVStatusDispatched, "to": model.CVStatusVerifying,
				"note": "分组成员落地：版本进入验活窗口（联合终判在全员落地后）",
			})
		}
	}

	// ---- 相位一：全员落地 ----
	landOK := true
	var landFailOutcome sliceOutcome
	landFailIdx := -1
	cancelled := false
	for i := 0; i < n; i++ {
		if ctx.Err() != nil {
			e.markCancelledHosts(o.ID, steps, i)
			cancelled = true
			break
		}
		outcome, run := e.landDispatchSlice(ctx, o, memberPlans[i], &plan.Slices[i], &steps.Hosts[i], false)
		runs[i] = run
		if run != nil && run.landed {
			landedIdx = append(landedIdx, i)
			markVerifying(i)
		}
		switch outcome {
		case sliceLandedPending, sliceVerified:
			continue // verified=dry-run 显式跳过（无副作用、无终判）
		}
		landOK = false
		landFailOutcome = outcome
		landFailIdx = i
		break
	}

	closeRuns := func() {
		for _, r := range runs {
			if r != nil && r.closeCh != nil {
				r.closeCh()
			}
		}
	}

	if cancelled {
		closeRuns()
		e.closeOutGroupHosts(o, steps, "组单取消收口：该成员未走完终判（整组中止）")
		final := aggregateStatus(steps.Hosts)
		if err := e.db.TransitionOrder(o.ID, model.OrderRunning, final); err != nil {
			return err
		}
		_ = e.db.AppendAudit(dispatchFinishAudit(o.ID, final, *steps, *plan, ""))
		log.Printf("[dispatch] 分组订单 %d 取消收口，终态 %s", o.ID, final)
		return nil
	}

	if !landOK {
		closeRuns()
		// 已落地成员整组回滚（含生效失败的那片——文件已写）；未落地成员版本释放。
		if len(landedIdx) > 0 {
			e.autoRollbackGroup(o, plan, steps, memberPlans, landedIdx)
		}
		landedSet := map[int]bool{}
		for _, i := range landedIdx {
			landedSet[i] = true
		}
		// 未落地成员（失败片的落地前失败 + 停滚后从未起跑的成员）一律释放版本——
		// 组单已败，其版本不许永停 dispatched 锁死重试（ 同口径）。
		for i := 0; i < n; i++ {
			if landedSet[i] {
				continue
			}
			e.releaseGroupMember(o, memberPlans[i], "分组落地相位失败、该成员未落地（主机未动）——版本释放为 dispatch_failed，可重试下发")
		}
		e.closeOutGroupHosts(o, steps, "落地相位失败整组中止：该成员未走完（已落地成员随整组回滚）")
		final := aggregateStatus(steps.Hosts)
		if err := e.db.TransitionOrder(o.ID, model.OrderRunning, final); err != nil {
			return err
		}
		_ = e.db.AppendAudit(dispatchFinishAudit(o.ID, final, *steps, *plan, ""))
		log.Printf("[dispatch] 分组订单 %d 落地相位失败（片 %d，结论 %d），终态 %s", o.ID, landFailIdx, landFailOutcome, final)
		return nil
	}

	// ---- 相位二：逐片联合终判 ----
	allVerified := true
	suspended := false
	suspendMsg := ""
	verdictFailed := false
	for i := 0; i < n; i++ {
		if runs[i] == nil {
			continue // dry-run 片：无终判
		}
		outcome := e.verdictDispatchSlice(ctx, o, memberPlans[i], &plan.Slices[i], &steps.Hosts[i], runs[i])
		runs[i].closeCh()
		runs[i] = nil
		switch outcome {
		case sliceVerified:
			continue
		case sliceSuspended:
			suspended = true
			allVerified = false
			suspendMsg = fmt.Sprintf("分组成员 %d（版本 %d）已落地未验活（证据不可得）——全组如实挂起：不推进任何成员 active、不涂绿", i+1, memberPlans[i].ConfigVersionID)
		case sliceCancelled:
			allVerified = false
			e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
				"kind": "task", "task_status": model.TaskStatusCancelled,
				"note": fmt.Sprintf("取消生效于分组成员 %d 终判中", i+1),
			})
			closeRuns()
			e.closeOutGroupHosts(o, steps, "组单取消收口：该成员未走完终判（整组中止）")
			final := aggregateStatus(steps.Hosts)
			if err := e.db.TransitionOrder(o.ID, model.OrderRunning, final); err != nil {
				return err
			}
			_ = e.db.AppendAudit(dispatchFinishAudit(o.ID, final, *steps, *plan, ""))
			return nil
		default: // sliceFailedRollback
			allVerified = false
			verdictFailed = true
		}
		if verdictFailed {
			break
		}
	}
	closeRuns()

	if verdictFailed {
		// 整组回滚：全部已落地成员逐个恢复（判败成员与已 verified 成员一视同仁——
		// 联合终判不过=整组不成立，宿主回到下发前）。
		e.autoRollbackGroup(o, plan, steps, memberPlans, landedIdx)
	}
	e.closeOutGroupHosts(o, steps, "联合终判未轮到：组内成员判败、整组回滚，该成员终判未执行")
	final := aggregateStatus(steps.Hosts)
	if final == model.OrderSucceeded && allVerified && !suspended {
		for i := range memberPlans {
			if _, err := e.db.ActivateConfigVersion(memberPlans[i].ConfigVersionID, actor); err != nil {
				log.Printf("[dispatch] 分组订单 %d 成员版本 %d active 推进未落: %v", o.ID, memberPlans[i].ConfigVersionID, err)
			} else {
				e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
					"kind": "config_version", "config_version_id": memberPlans[i].ConfigVersionID,
					"to":   "active",
					"note": "联合终判全过：分组成员 active 指针推进",
				})
			}
		}
	}
	if err := e.db.TransitionOrder(o.ID, model.OrderRunning, final); err != nil {
		return err
	}
	_ = e.db.AppendAudit(dispatchFinishAudit(o.ID, final, *steps, *plan, suspendMsg))
	log.Printf("[dispatch] 分组订单 %d 终态 %s（成员 %d，allVerified=%v suspended=%v）", o.ID, final, n, allVerified, suspended)
	return nil
}

// closeOutGroupHost 组单终局扫尾（纯函数）：把一条未终结的成员 HostRun 落到
// 终态——已执行步保持原样，未跑步（pending/running）标 skipped 并在 Detail 留
// 注记；成员 HostRun 状态：有步已成功（真落地过）→ failed（其变更已随整组回
// 滚），一步未跑 → skipped。返回是否发生了收口。订单 589 实锤根因：相位二首
// 成员判败后 break，其余成员的 HostRun 永停 running、final_verdict 永停
// pending——终局前必须扫尾，不许把 running 账面留进终态订单。
func closeOutGroupHost(hr *model.HostRun, reason string) bool {
	if hr.Status == model.HostRunSucceeded || hr.Status == model.HostRunFailed || hr.Status == model.HostRunSkipped {
		return false
	}
	landed := false
	for i := range hr.Steps {
		switch hr.Steps[i].Status {
		case model.StepSucceeded:
			landed = true
		case model.StepPending, model.StepRunning:
			hr.Steps[i].Status = model.StepSkipped
			hr.Steps[i].Detail = mustJSON(map[string]string{"note": reason})
		}
	}
	if landed {
		hr.Status = model.HostRunFailed
	} else {
		hr.Status = model.HostRunSkipped
	}
	hr.FailureMsg = reason
	return true
}

// closeOutGroupHosts 对全组 HostRun 扫尾并逐条落库（终局 TransitionOrder 前调用）。
func (e *Engine) closeOutGroupHosts(o *model.DeployOrder, steps *model.OrderSteps, reason string) {
	for i := range steps.Hosts {
		if closeOutGroupHost(&steps.Hosts[i], reason) {
			if err := e.saveSteps(o.ID, &steps.Hosts[i]); err != nil {
				log.Printf("[dispatch] 分组订单 %d 成员 %d 终局扫尾落账失败: %v", o.ID, i+1, err)
			}
		}
	}
}

// releaseGroupMember 未落地成员的版本释放（与单发落地前失败收口同口径：
// dispatched→dispatch_failed，主机未动、无可回滚）。
func (e *Engine) releaseGroupMember(o *model.DeployOrder, mp *model.DispatchTargetPlan, reason string) {
	actor := repo.AuditActor{Name: "dispatch-engine"}
	if err := e.db.TransitionConfigVersion(mp.ConfigVersionID, model.CVStatusDispatched, model.CVStatusDispatchFailed, actor,
		map[string]any{"order_id": o.ID, "reason": reason, "group": true}); err != nil {
		log.Printf("[dispatch] 分组订单 %d 成员版本 %d 释放未落: %v", o.ID, mp.ConfigVersionID, err)
	}
}

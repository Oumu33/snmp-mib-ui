// dispatch_rollback.go —— 判败自动回滚一次（SPEC 8.2 第 6 条 / 11.7 回滚衔接）：
//
//	回滚=恢复上一版本 → 按生效矩阵重新生效 → 仍走三步终判；实现为独立 rollback 单
//	（order_type=rollback，指向目标历史版本——SPEC 10.3 版本单调唯一例外），走同一状态机禁快速通道。
//	一次下发只许自动回滚一次：rollback 单判败不再回滚（双败挂起：停止一切自动动作、审计留痕，
//	事件中心未建不冒充已通知——留痕与后续批次 B17/B7 接线位）。
package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/dispatch"
)

// autoRollbackOnce 判败收口：判败版本状态迁移 + 建 rollback 单（restore 基线）异步执行。
func (e *Engine) autoRollbackOnce(orig *model.DeployOrder, plan *model.DispatchTargetPlan) {
	actor := repo.AuditActor{Name: "dispatch-engine"}

	// 1. 判败版本状态机迁移（dispatched→dispatch_failed / verifying→verify_failed）
	ver, err := e.db.GetConfigVersion(plan.ConfigVersionID)
	if err == nil && ver != nil {
		reason := map[string]any{"order_id": orig.ID, "reason": "三步终判判败（自动回滚路径——8.2.6）"}
		switch ver.Status {
		case model.CVStatusDispatched:
			if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatched, model.CVStatusDispatchFailed, actor, reason); err != nil {
				log.Printf("[dispatch] 版本 %d dispatch_failed 迁移未落: %v", ver.ID, err)
			}
		case model.CVStatusVerifying:
			if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusVerifying, model.CVStatusVerifyFailed, actor, reason); err != nil {
				log.Printf("[dispatch] 版本 %d verify_failed 迁移未落: %v", ver.ID, err)
			}
		}
	}

	// 2a. 无平台基线版本（首次下发判败）：回滚源=主机 pre-dispatch 备份（backup 步骤留档）——
	// 恢复主机自身上一态（10.2.3 检查点语义）；备份缺失=无可恢复态 → 双败挂起
	if plan.RollbackBaseVersionID == 0 {
		// 重读订单（orig 的内存 steps 是执行前骨架——备份路径在执行中经 saveSteps 落库）
		fresh, err := e.db.GetOrder(orig.ID)
		if err != nil || fresh == nil {
			e.hangDoubleFail(orig, plan, "回滚源订单不可读（停止自动动作）")
			return
		}
		backupOf, err := backupPathsOf(fresh)
		if err != nil || len(backupOf) == 0 {
			e.hangDoubleFail(orig, plan, "无回滚基线（首次下发判败且无主机备份可恢复）")
			return
		}
		rb := *plan
		rb.OrderType = model.OrderTypeRollback
		rb.ConfigVersionID = plan.ConfigVersionID // 引用态保持（恢复内容来自主机备份）
		rb.FailedVersionID = plan.ConfigVersionID
		rb.RollbackOfOrder = orig.ID
		rb.RestoreFromBackup = true
		rb.ExecMode = plan.ExecMode
		for i := range rb.Slices {
			rb.Slices[i].BackupOf = backupOf[rb.Slices[i].HostID]
		}
		rb.Notes = append(rb.Notes, "自动回滚一次（8.2.6；无平台基线版本——从主机 pre-dispatch 备份恢复）→ 按生效矩阵重新生效 → 仍走三步终判")
		e.enqueueRollback(orig, &rb, plan)
		return
	}

	// 2b. 合并文件（vmagent 抓取配置/snmp.yml）回滚走主机备份字节恢复——基线版本
	// 内容 ≠ 现场合并态（多版本 job/auth 并集），按基线恢复会漏删失败版本新引入
	// 的定义（订单 586 负例实锤：snmp.yml 回滚后残留 cred_24，vmagent 仅因内容
	// 巧合才字节一致）。终判面取基线版本（与恢复后 active 一致→空面通过）。
	if len(plan.Slices) == 1 && (isVMAgentScrapeFile(plan, &plan.Slices[0]) || isSnmpYmlFile(plan, &plan.Slices[0])) {
		if fresh, ferr := e.db.GetOrder(orig.ID); ferr == nil && fresh != nil {
			if backupOf, berr := backupPathsOf(fresh); berr == nil {
				if bp, ok := backupOf[plan.Slices[0].HostID]; ok && bp != "" {
					rb := *plan
					rb.OrderType = model.OrderTypeRollback
					if plan.RollbackBaseVersionID != 0 {
						rb.ConfigVersionID = plan.RollbackBaseVersionID
						if bv, verr := e.db.GetConfigVersion(plan.RollbackBaseVersionID); verr == nil && bv != nil {
							rb.ContentHash = bv.ContentHash
						}
					}
					rb.FailedVersionID = plan.ConfigVersionID
					rb.RollbackOfOrder = orig.ID
					rb.RestoreFromBackup = true
					rb.ExecMode = plan.ExecMode
					rb.Slices[0].BackupOf = bp
					rb.Notes = append(rb.Notes, "自动回滚一次（8.2.6；合并文件——从主机 pre-dispatch 备份字节恢复，基线版本内容≠现场合并态）→ 按生效矩阵重新生效 → 仍走三步终判")
					e.enqueueRollback(orig, &rb, plan)
					return
				}
			}
		}
		// 备份不可读时落回基线恢复（不比现在差），不挂起。
	}

	// 3. 建 rollback 单（restore 基线版本；同一状态机同一通道，禁第二套回滚机制）
	baseVer, err := e.db.GetConfigVersion(plan.RollbackBaseVersionID)
	if err != nil || baseVer == nil {
		e.hangDoubleFail(orig, plan, "回滚基线版本不可读（禁盲回滚）")
		return
	}
	rb := *plan
	rb.OrderType = model.OrderTypeRollback
	rb.ConfigVersionID = plan.RollbackBaseVersionID
	rb.FailedVersionID = plan.ConfigVersionID
	rb.RollbackOfOrder = orig.ID
	rb.ContentHash = baseVer.ContentHash
	rb.ExecMode = plan.ExecMode
	rb.Notes = append(rb.Notes, fmt.Sprintf("自动回滚一次（8.2.6）：恢复版本 v%d（hash %.16s…）→ 按生效矩阵重新生效 → 仍走三步终判",
		baseVer.VersionNo, baseVer.ContentHash))
	e.enqueueRollback(orig, &rb, plan)
}

// autoRollbackGroup 分组判败整组回滚（缺口① C 案）：逐个已落地成员按其自己的
// 基线/备份建 rollback 单（与 autoRollbackOnce 同机制、逐成员一单）——备份路径
// 按分片序号取本单 steps（backupPathsOf 按 HostID 键在同主机多分片下会撞键，
// 分组路径禁用）。成员回滚单判败即双败挂起（enqueueRollback/回滚单执行链原样）。
func (e *Engine) autoRollbackGroup(orig *model.DeployOrder, plan *model.DispatchTargetPlan, steps *model.OrderSteps, memberPlans []*model.DispatchTargetPlan, landedIdx []int) {
	actor := repo.AuditActor{Name: "dispatch-engine"}
	for _, idx := range landedIdx {
		mp := memberPlans[idx]

		// 1. 成员版本状态机迁移（与单发判败同口径）
		ver, err := e.db.GetConfigVersion(mp.ConfigVersionID)
		if err == nil && ver != nil {
			reason := map[string]any{"order_id": orig.ID, "reason": "分组联合终判判败（整组回滚——缺口① C 案）", "group": true}
			switch ver.Status {
			case model.CVStatusDispatched:
				if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatched, model.CVStatusDispatchFailed, actor, reason); err != nil {
					log.Printf("[dispatch] 分组成员版本 %d dispatch_failed 迁移未落: %v", ver.ID, err)
				}
			case model.CVStatusVerifying:
				if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusVerifying, model.CVStatusVerifyFailed, actor, reason); err != nil {
					log.Printf("[dispatch] 分组成员版本 %d verify_failed 迁移未落: %v", ver.ID, err)
				}
			}
		}

		// 2. 回滚单计划：成员计划克隆（去分组绑定——回滚单是普通单版本单），
		//    分片绑定的版本字段清零（plan 级字段已由 memberPlanFor 填好成员值）。
		rb := *mp
		rb.OrderType = model.OrderTypeRollback
		rb.FailedVersionID = mp.ConfigVersionID
		rb.RollbackOfOrder = orig.ID
		rb.GroupMode = false
		sl := mp.Slices[0]
		sl.ConfigVersionID, sl.TargetID, sl.ContentHash = 0, 0, ""
		sl.CredentialBearing, sl.Effect, sl.RollbackBaseVersionID = false, nil, 0
		sl.ExpectedSampleDelta = nil

		// 合并文件（vmagent 抓取配置/snmp.yml）与无基线成员一律走备份字节恢复：
		// 基线版本内容 ≠ 现场合并态（多版本 job/auth 并集），按基线恢复会漏删失败
		// 版本新引入的定义（订单 586 负例实锤：snmp.yml 回滚后残留 cred_24）。
		mergedFile := isVMAgentScrapeFile(mp, &sl) || isSnmpYmlFile(mp, &sl)
		if mp.RollbackBaseVersionID == 0 || mergedFile {
			// 从本片 pre-dispatch 备份恢复（按分片序号取，禁 HostID 键）。
			backupOf := ""
			for _, s := range steps.Hosts[idx].Steps {
				if s.Stage == model.StageBackup && s.Detail != nil {
					var d struct {
						BackupPath string `json:"backup_path"`
					}
					if json.Unmarshal(s.Detail, &d) == nil {
						backupOf = d.BackupPath
					}
				}
			}
			if backupOf == "" {
				if mp.RollbackBaseVersionID == 0 {
					e.hangDoubleFail(orig, mp, fmt.Sprintf("分组成员版本 %d 无回滚基线且无主机备份可恢复", mp.ConfigVersionID))
					continue
				}
				// 合并文件但备份缺失：落回基线恢复（不比现在差）。
			} else {
				if mp.RollbackBaseVersionID != 0 {
					rb.ConfigVersionID = mp.RollbackBaseVersionID // 终判面取基线（与恢复后 active 一致→空面通过）
					if bv, verr := e.db.GetConfigVersion(mp.RollbackBaseVersionID); verr == nil && bv != nil {
						rb.ContentHash = bv.ContentHash
					}
				} else {
					rb.ConfigVersionID = mp.ConfigVersionID // 引用态保持（恢复内容来自主机备份）
				}
				rb.RestoreFromBackup = true
				sl.BackupOf = backupOf
				rb.Slices = []model.DispatchSlice{sl}
				rb.Notes = append(rb.Notes, "分组整组回滚（合并文件/无平台基线——从主机 pre-dispatch 备份字节恢复）→ 按生效矩阵重新生效 → 仍走三步终判")
				e.enqueueRollback(orig, &rb, mp)
				continue
			}
		}

		baseVer, err := e.db.GetConfigVersion(mp.RollbackBaseVersionID)
		if err != nil || baseVer == nil {
			e.hangDoubleFail(orig, mp, fmt.Sprintf("分组成员版本 %d 回滚基线版本不可读（禁盲回滚）", mp.ConfigVersionID))
			continue
		}
		rb.ConfigVersionID = mp.RollbackBaseVersionID
		rb.ContentHash = baseVer.ContentHash
		rb.Slices = []model.DispatchSlice{sl}
		rb.Notes = append(rb.Notes, fmt.Sprintf("分组整组回滚：恢复成员基线版本 v%d → 按生效矩阵重新生效 → 仍走三步终判", baseVer.VersionNo))
		e.enqueueRollback(orig, &rb, mp)
	}
}

// enqueueRollback 回滚单落库+入队（平台基线版本恢复与主机备份恢复两路共用）。
func (e *Engine) enqueueRollback(orig *model.DeployOrder, rb *model.DispatchTargetPlan, failedPlan *model.DispatchTargetPlan) {
	actor := repo.AuditActor{Name: "dispatch-engine"}
	rbJSON, _ := json.Marshal(rb)
	steps := dispatch.BuildDispatchSteps(rb)
	sum := sha256.Sum256(rbJSON)
	rbOrderID, _, err := e.db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeRollback, PlanHash: "rb-" + hex.EncodeToString(sum[:]) + "-" + fmt.Sprint(orig.ID),
		Targets: rbJSON, Steps: steps, CreatedBy: orig.CreatedBy, Actor: actor,
	})
	if err != nil {
		log.Printf("[dispatch] 回滚单建单失败（订单 %d）: %v", orig.ID, err)
		e.hangDoubleFail(orig, failedPlan, "回滚单建单失败（停止自动动作，等人工）")
		return
	}
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorName: "dispatch-engine", Action: "dispatch_auto_rollback",
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", orig.ID),
		Detail: mustJSON(map[string]any{
			"failed_version_id":  failedPlan.ConfigVersionID,
			"restore_version_id": rb.ConfigVersionID, "restore_from_backup": rb.RestoreFromBackup,
			"rollback_order_id": rbOrderID,
			"note":              "判败自动回滚一次（8.2.6）；回滚单走同一状态机与三步终判；双败即挂起",
		}),
	})
	log.Printf("[dispatch] 订单 %d 判败 → 自动回滚单 %d（restore_from_backup=%v）", orig.ID, rbOrderID, rb.RestoreFromBackup)
	// 回滚事件进原单任务流（B4：rollback 事件——回滚单走同一状态机自证，其步骤/终态在自身任务流）
	e.taskEvent(orig.ID, model.TaskEventLog, map[string]any{
		"kind": "rollback", "rollback_triggered": true, "rollback_order_id": rbOrderID,
		"restore_version_id": rb.ConfigVersionID, "restore_from_backup": rb.RestoreFromBackup,
		"note": "三步终判判败 → 自动回滚一次（8.2.6）；回滚单执行进度见其任务详情",
	})
	e.Enqueue(rbOrderID)
}

// backupPathsOf 原单各分片的备份路径（backup 步骤 detail.backup_path；无备份=首次落地）。
func backupPathsOf(orig *model.DeployOrder) (map[int64]string, error) {
	var steps model.OrderSteps
	if err := json.Unmarshal(orig.Steps, &steps); err != nil {
		return nil, err
	}
	out := map[int64]string{}
	for _, h := range steps.Hosts {
		for _, s := range h.Steps {
			if s.Stage == model.StageBackup && s.Detail != nil {
				var d struct {
					BackupPath string `json:"backup_path"`
				}
				if json.Unmarshal(s.Detail, &d) == nil && d.BackupPath != "" {
					out[h.HostID] = d.BackupPath
				}
			}
		}
	}
	return out, nil
}

// hangDoubleFail 双败挂起：停止一切自动动作、审计留痕（横跳会冲掉排障分岔证据——8.2.6 禁两版本间反复）。
func (e *Engine) hangDoubleFail(orig *model.DeployOrder, plan *model.DispatchTargetPlan, reason string) {
	log.Printf("[dispatch] 订单 %d 双败挂起（停止一切自动动作）: %s", orig.ID, reason)
	// 双败挂起进任务事件流（B4：double_fail 事件——事件中心 B17 未建，任务流先行承载）
	e.taskEvent(orig.ID, model.TaskEventLog, map[string]any{
		"kind": "double_fail", "failed_version_id": plan.ConfigVersionID, "reason": reason,
		"note": "双败挂起（8.2.6）：停止一切自动动作，不再在两版本间横跳；人工处置入口（事件中心/通知通道随 B17/B7 批次接线）",
	})
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorName: "dispatch-engine", Action: "dispatch_double_fail_hang",
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", orig.ID),
		Detail: mustJSON(map[string]any{
			"failed_version_id": plan.ConfigVersionID, "reason": reason,
			"note": "双败挂起（8.2.6）：停止一切自动动作，不再在两版本间横跳；人工处置入口（事件中心/通知通道随 B17/B7 批次接线，本批审计留痕不冒充已通知）",
		}),
	})
}

// finishRollbackOrder 回滚单收口：restore 全部落地 → 被回滚版本 rolled_back（主机已回到上一版——11.7 映射）；
// 回滚执行失败 → 双败挂起（不再自动动作）。
func (e *Engine) finishRollbackOrder(orig *model.DeployOrder, plan *model.DispatchTargetPlan, steps model.OrderSteps, final string) {
	actor := repo.AuditActor{Name: "dispatch-engine"}
	// restore 达成判定：任何分片的生效步失败 = restore 未达成（双败）；验活挂起（skipped）不停滚不停收口
	allLanded := true
	for _, h := range steps.Hosts {
		for _, s := range h.Steps {
			if s.Stage == model.StageEffect && s.Status == model.StepFailed {
				allLanded = false
			}
		}
	}
	if !allLanded || final == model.OrderFailed {
		e.hangDoubleFail(orig, plan, "回滚单执行未达成 restore（双败挂起，停止一切自动动作）")
		return
	}
	// 被回滚版本 → rolled_back（主机已恢复上一版；验证挂起语境随审计注记）
	if plan.FailedVersionID != 0 {
		ver, err := e.db.GetConfigVersion(plan.FailedVersionID)
		if err == nil && ver != nil {
			extra := map[string]any{"rollback_order_id": orig.ID, "note": "自动回滚收尾（主机已恢复上一版本——11.7 ROLLED_BACK 映射）"}
			switch ver.Status {
			case model.CVStatusDispatchFailed:
				_ = e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatchFailed, model.CVStatusRolledBack, actor, extra)
			case model.CVStatusVerifyFailed:
				_ = e.db.TransitionConfigVersion(ver.ID, model.CVStatusVerifyFailed, model.CVStatusRolledBack, actor, extra)
			}
		}
	}
	// 公开配置回滚特例（WP-06）：restore 落地 → 被恢复版本推回 active（SPEC 3.10 active 推进特例
	// =收编采纳/回滚订单显式指向历史版本；ActivateRestoredVersion 同事务做旧 active superseded 让位+
	// 指针推进+drift_status=in_sync，全程审计）。自动回滚单不置位 PromoteRestored——其恢复目标本就是
	// 建单时点 active，指针不动（恢复版本已是 active 时本调用为无指针动作的幂等收口）。
	if plan.PromoteRestored && plan.ConfigVersionID != 0 {
		if _, err := e.db.ActivateRestoredVersion(plan.ConfigVersionID, actor, map[string]any{
			"rollback_order_id": orig.ID,
			"note":              "公开配置回滚收口：restore 落地+按矩阵重新生效，恢复版本推回 active（回滚恢复特例——SPEC 3.10/10.3）",
		}); err != nil {
			log.Printf("[dispatch] 回滚单 %d 恢复版本 %d active 推进未落: %v", orig.ID, plan.ConfigVersionID, err)
		} else {
			e.taskEvent(orig.ID, model.TaskEventLog, map[string]any{
				"kind": "config_version", "config_version_id": plan.ConfigVersionID, "to": model.CVStatusActive,
				"note": "回滚单 restore 达成：恢复版本推回 active（回滚恢复特例；旧 active superseded 让位——同事务审计）",
			})
		}
	}
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorName: "dispatch-engine", Action: "dispatch_rollback_landed",
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", orig.ID),
		Detail: mustJSON(map[string]any{
			"restored_version_id": plan.ConfigVersionID, "failed_version_id": plan.FailedVersionID,
			"order_final": final,
			"note":        "回滚单收口：restore 落地并按矩阵重新生效；三步终判语境（VM 缺席挂起或全过）随分片 final_verdict 步骤留痕",
		}),
	})
	e.taskEvent(orig.ID, model.TaskEventLog, map[string]any{
		"kind": "rollback_finished", "rollback_order_id": orig.ID,
		"restored_version_id": plan.ConfigVersionID, "failed_version_id": plan.FailedVersionID,
		"final": final, "note": "回滚单收口（restore 落地并按矩阵重新生效）",
	})
}

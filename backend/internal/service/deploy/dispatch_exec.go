// dispatch_exec.go —— 下发执行链（WP-04 批次二；复用部署引擎同一套订单/状态机/回执体系——SPEC 10.3）：
//
//	逐片滚动（SPEC 8.2.4：上一片三步终判过才许动下一片，判败停滚整单 partial_failed）；
//	每片步骤：闸三复核 → 备份（最近 5 份）→ cred:// 回填 0600 + 临时文件 + 原子 rename →
//	生效矩阵动作（重启/SIGHUP）→ 三步终判（verify.go；终判状态只能由平台侧写——8.2 第 1 条）；
//	判败默认自动回滚一次（restore 单走同一状态机），双败挂起停止一切自动动作（8.2.6）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// runDispatchOrder 下发单执行主流程（config_update 与 rollback 单共用；rollback 单判败不二次回滚——
// 一次下发只许自动回滚一次，双败挂起 8.2.6）。
func (e *Engine) runDispatchOrder(ctx context.Context, o *model.DeployOrder) error {
	var plan model.DispatchTargetPlan
	if err := json.Unmarshal(o.Targets, &plan); err != nil {
		return fmt.Errorf("订单 %d targets 解析失败: %w", o.ID, err)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		return fmt.Errorf("订单 %d steps 解析失败: %w", o.ID, err)
	}
	from := o.Status
	if from == model.OrderQueued || from == model.OrderPartialFail || from == model.OrderFailed {
		if err := e.db.TransitionOrder(o.ID, from, model.OrderRunning); err != nil {
			return fmt.Errorf("订单 %d 状态迁移失败: %w", o.ID, err)
		}
	}
	e.syncTaskRunning(o.ID)

	// 分组下发（缺口① C 案）：两相执行走专属主流程（全员落地→联合终判→整组回滚）。
	if plan.GroupMode && plan.OrderType != model.OrderTypeRollback {
		return e.runGroupDispatchOrder(ctx, o, &plan, &steps)
	}

	actor := repo.AuditActor{Name: "dispatch-engine"}
	isRollback := plan.OrderType == model.OrderTypeRollback
	verifyingStarted := false
	preLandFailed := false // 任一分片落地前失败（主机未动）——收口释放版本用
	allVerified := true    // 任一分片未 verified（挂起/判败/停滚）即不得推进 active——8.2 第 8 条
	suspendMsg := ""
	rollbackTriggered := false
	_ = rollbackTriggered // 回滚单异步自证；原单终态由 aggregate 决定（partial_failed）

	// 逐片滚动（顺序=分片数组序；灰度序不许压缩——8.2.7）
	for i := 0; i < len(steps.Hosts); i++ {
		slice := &steps.Hosts[i]
		sl := plan.Slices[i]
		// 取消（B4）：执行器真停——未动分片如实收尾，不触发自动回滚、不进双败挂起
		if ctx.Err() != nil {
			e.markCancelledHosts(o.ID, &steps, i)
			e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
				"kind": "task", "task_status": model.TaskStatusCancelled,
				"note": fmt.Sprintf("取消生效于分片 %d 前：余量 %d 片未起跑（灰度序未压缩，主机未动）", i+1, len(steps.Hosts)-i),
			})
			break
		}
		sem := e.hostSem
		sem <- struct{}{}
		lock := e.hostLock(slice.HostID)
		lock.Lock()
		outcome, landed := e.runDispatchSlice(ctx, o, &plan, &sl, slice, isRollback)
		lock.Unlock()
		<-sem

		if landed && !verifyingStarted && !isRollback {
			// 首片落地 → 版本 dispatched→verifying（验活窗口挂起；终判归平台侧——8.2）
			if err := e.db.TransitionConfigVersion(plan.ConfigVersionID,
				model.CVStatusDispatched, model.CVStatusVerifying, actor,
				map[string]any{"order_id": o.ID, "slice_host": slice.HostID}); err != nil {
				log.Printf("[dispatch] 订单 %d 版本 verifying 迁移未落（幂等口径，可能已迁移）: %v", o.ID, err)
			} else {
				e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
					"kind": "config_version", "config_version_id": plan.ConfigVersionID,
					"from": model.CVStatusDispatched, "to": model.CVStatusVerifying,
					"note": "首片落地：版本进入验活窗口（终判归平台侧——8.2）",
				})
			}
			verifyingStarted = true
		}
		switch outcome {
		case sliceVerified:
			continue // H3 通过：下一片许动
		case sliceCancelled:
			// 取消：停滚、不回滚、不双败挂起（取消非判败——8.2.6 只对判败生效）
			allVerified = false
			e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
				"kind": "task", "task_status": model.TaskStatusCancelled,
				"note": fmt.Sprintf("取消生效于分片 %d（主机 %d）执行中：在途操作已中止", i+1, slice.HostID),
			})
		case sliceSuspended:
			suspendMsg = fmt.Sprintf("分片 %d（主机 %d）已落地未验活（VM/vmagent 缺席：步二/步三证据不可得）——如实挂起：不推进 active、不涂绿；未动分片按灰度序待验证后续装（步二/步三全过复验留 WP-07）", i+1, slice.HostID)
			log.Printf("[dispatch] 订单 %d: %s", o.ID, suspendMsg)
			allVerified = false
			if isRollback {
				continue // 回滚单=恢复已知安全态的安全动作（11.7：不许等平台批准）——验活挂起不停滚
			}
		case sliceFailedRollback:
			allVerified = false
			if isRollback {
				// 回滚单判败 = 双败：停止一切自动动作（一次下发只许自动回滚一次——8.2.6）
				e.hangDoubleFail(o, &plan, "回滚单执行判败（双败挂起）")
			} else {
				rollbackTriggered = true
				e.autoRollbackOnce(o, &plan)
			}
		case sliceFailedNoRollback:
			allVerified = false
			preLandFailed = true
			if isRollback {
				e.hangDoubleFail(o, &plan, "回滚单落地前失败（双败挂起）")
			} else {
				log.Printf("[dispatch] 订单 %d 分片主机 %d 落地前失败（主机未动，不涉回滚）", o.ID, slice.HostID)
			}
		}
		break // 非 verified 结论一律停滚（未动片不动——8.2.4）
	}

	final := aggregateStatus(steps.Hosts)
	// 三步全过才许 active 指针推进（8.2 第 8 条）：全部分片 verified（无挂起/判败）且非回滚单
	// （发现即修：单分片挂起时 aggregate=succeeded，但 active 推进必须以「无未验活分片」为准）
	if !isRollback && final == model.OrderSucceeded && verifyingStarted && allVerified {
		if _, err := e.db.ActivateConfigVersion(plan.ConfigVersionID, actor); err != nil {
			log.Printf("[dispatch] 订单 %d active 推进未落: %v", o.ID, err)
		} else {
			e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
				"kind": "config_version", "config_version_id": plan.ConfigVersionID,
				"to": "active", "note": "全部分片 verified：active 指针推进（三步全过才许推进——8.2 第 8 条）",
			})
		}
	}
	if !isRollback && preLandFailed && !verifyingStarted {
		//  实证修复：落地前失败（备份/通道/闸复核段）收口释放版本——
		// 此前版本永停 dispatched：同内容草稿被哈希唯一键挡、重下发被终态闸
		// 挡，版本被一张失败单永久锁死。主机未动、无可回滚，迁移
		// dispatched→dispatch_failed（状态机既有边）使版本可重试下发。
		if err := e.db.TransitionConfigVersion(plan.ConfigVersionID,
			model.CVStatusDispatched, model.CVStatusDispatchFailed, actor,
			map[string]any{"order_id": o.ID, "reason": "下发单落地前失败（主机未动）——版本释放为 dispatch_failed，可重试下发"}); err != nil {
			log.Printf("[dispatch] 订单 %d 版本 dispatch_failed 释放未落: %v", o.ID, err)
		} else {
			e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
				"kind": "config_version", "config_version_id": plan.ConfigVersionID,
				"from": model.CVStatusDispatched, "to": model.CVStatusDispatchFailed,
				"note": "落地前失败收口：版本释放（主机未动，不涉回滚）",
			})
		}
	}
	if isRollback {
		// 回滚单收口：restore 落地 → 被回滚版本 rolled_back；订单终态 rolled_back（成功收口）
		e.finishRollbackOrder(o, &plan, steps, final)
		if final == model.OrderSucceeded {
			final = model.OrderRolledBack // SPEC 10.3：回滚订单类型显式标 rollback，终态 rolled_back
		}
	}
	if err := e.db.TransitionOrder(o.ID, model.OrderRunning, final); err != nil {
		return err
	}
	_ = e.db.AppendAudit(dispatchFinishAudit(o.ID, final, steps, plan, suspendMsg))
	log.Printf("[dispatch] 订单 %d 终态 %s（%s，分片 %d，rollback_of=%d）",
		o.ID, final, plan.OrderType, len(plan.Slices), plan.RollbackOfOrder)
	return nil
}

// sliceOutcome 单分片执行结论。
type sliceOutcome int

const (
	sliceVerified         sliceOutcome = iota // 三步终判全过（H3 通过，下一片许动）
	sliceSuspended                            // 已落地未验活（VM 缺席挂起，停滚）
	sliceFailedRollback                       // 判败 → 自动回滚一次
	sliceFailedNoRollback                     // 落地前失败（主机未动）
	sliceCancelled                            // 用户取消（执行器真停；停滚不回滚——B4）
	sliceLandedPending                        // 已落地待终判（分组路径内部相位，land/verdict 两相之间）
)

// sliceRun 分片落地相位的运行态：通道保持打开到终判完（旗标终判要读文件/进程），
// 由调用方在终判后 closeCh。vin 在落地相位末按生效完成时刻定窗（联合终判时各片
// 仍以各自生效时刻为窗下界——证据标准不因分组放宽）。
type sliceRun struct {
	ch      sshx.Channel
	closeCh func()
	vin     verifyInput
	landed  bool
}

// memberPlanFor 分组分片 → 成员计划视图：分片绑了自己的版本时，把 plan 级字段
// 换成分片的（版本/target/哈希/凭据/生效矩阵/回滚基线/样本增量），使既有单片
// 执行/终判/回滚链逐字复用、零第二套逻辑。未绑定的旧分片原样返回 plan。
func (e *Engine) memberPlanFor(plan *model.DispatchTargetPlan, sl *model.DispatchSlice) *model.DispatchTargetPlan {
	if sl.ConfigVersionID == 0 {
		return plan
	}
	mp := *plan
	mp.ConfigVersionID = sl.ConfigVersionID
	mp.TargetID = sl.TargetID
	mp.ContentHash = sl.ContentHash
	mp.CredentialBearing = sl.CredentialBearing
	if sl.Effect != nil {
		mp.Effect = *sl.Effect
	}
	mp.RollbackBaseVersionID = sl.RollbackBaseVersionID
	if len(sl.ExpectedSampleDelta) > 0 {
		mp.ExpectedSampleDelta = sl.ExpectedSampleDelta
	}
	mp.GroupMode = false
	mp.Slices = []model.DispatchSlice{*sl}
	// 组件键按成员 target 解析（plan 级 ComponentKey 是首成员的，分组成员可不同组件）。
	if tgt, err := e.db.GetConfigTarget(sl.TargetID); err == nil && tgt != nil && tgt.ComponentKey != "" {
		mp.ComponentKey = tgt.ComponentKey
	}
	return &mp
}

// verifySettle 等满一个完整采集周期的注入缝（单测注入点；缺省阻塞等待、ctx 取消即返——
// 与 backupSlotClock 同款注入先例；等待发生在生效成功之后、终判之前，取消语义=取消非判败）。
var verifySettle = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// landDispatchSlice 分片落地相位：闸三复核 → 备份 → 落盘 → 生效（不含终判）。
// 结论为 sliceLandedPending 时返回的 sliceRun 持有打开的通道，调用方终判后负责
// closeCh；其余终局结论通道已在本函数内关闭（run 为 nil 或仅携带 landed 标记）。
// 分组路径（缺口① C 案）先全员落地、再逐片联合终判；单发路径 land 后立即 verdict，
// 与拆分前逐字同序。
func (e *Engine) landDispatchSlice(ctx context.Context, o *model.DeployOrder, plan *model.DispatchTargetPlan,
	sl *model.DispatchSlice, hr *model.HostRun, isRollback bool) (sliceOutcome, *sliceRun) {

	hr.Status = model.HostRunRunning
	_ = e.saveSteps(o.ID, hr)

	// 执行令牌仲裁闸（WP-10 缺口 A-4 SSH 同查，SPEC 11.8 防双写②——下发链同为平台 SSH 写通路，
	// 开工前同查令牌行，他通道持牌未过期直接拒单；DB 读失败 fail-closed 拒单不冒进）。
	allow, arbVerdict, terr := e.db.ArbitrateExecWrite(hr.HostID, repo.ExecTokenHolderSSH, 0, time.Now().UTC().UnixMilli())
	if terr != nil || !allow {
		msg := "执行令牌仲裁拦截（verdict=" + arbVerdict + "）：单写者纪律（SPEC 11.8）——他通道持牌未过期，" +
			"先经任务中心人工接管或等租约到期"
		if terr != nil {
			msg = "执行令牌仲裁闸读取失败（fail-closed 拒单）: " + terr.Error()
		} else if t, _ := e.db.ActiveExecToken(hr.HostID); t != nil {
			msg = fmt.Sprintf("执行令牌仲裁拦截（持牌者=%s epoch=%d expires_at=%d，%s）：单写者纪律（SPEC 11.8）"+
				"——先经任务中心人工接管或等租约到期", t.Holder, t.Epoch, t.ExpiresAt, arbVerdict)
		}
		e.failSliceEarly(o, hr, msg)
		return sliceFailedNoRollback, nil
	}

	ch, closeCh, err := e.openChannel(ctx, hr)
	if err != nil {
		if ctx.Err() != nil {
			// 取消而非通道故障：如实落「任务取消」（通道材料不可用的误导性措辞不冒充真因）
			return e.cancelSlice(o, hr), nil
		}
		e.failSliceEarly(o, hr, "通道不可用（凭据/指纹/网络）: "+err.Error())
		return sliceFailedNoRollback, nil
	}
	handedOff := false
	defer func() {
		if !handedOff {
			closeCh()
		}
	}()

	// ① 闸三执行前复核（建单闸已过；执行前通道再证一次——8.3 闸三）
	if err := ch.Probe(ctx); err != nil {
		if ctx.Err() != nil {
			return e.cancelSlice(o, hr), nil
		}
		e.failSliceEarly(o, hr, "闸三执行前复核未过（目标可达）: "+err.Error())
		return sliceFailedNoRollback, nil
	}
	markStepOK(hr, model.StageGatePrecheck, mustJSON(map[string]string{
		"gate": "三闸之三（目标可达）执行前复核通过；host key 指纹强制比对在连接路径", "host": hr.MgmtIP}))
	_ = e.saveSteps(o.ID, hr)

	// dry-run 拦截（U1 线登记疵点修复，FT-3 复跑报告 §六-1）：拦截点前置到闸三复核之后、一切
	// 副作用步之前——原拦截点位于备份/落盘之后，dry_run 单先真备份（mkdir/cp -p/滚动删）真落盘
	// （PutFile 写靶机、cred:// 通道层回填）再整段回标 skipped，回执（未落地）与物理（已落地且含
	// 已回填凭据）相反。dry_run 语义=真预检+只读通道动作（SPEC 10.2.2；闸三探活保留），备份/落盘/
	// 生效/终判四步零执行、显式 skipped（不冒充执行也不假跳过）；与部署链 execStep 步内 dry 判断
	// （engine.go）同一口径，本链步骤集中故取单点前置，语义等价。
	// landed=false 口径不变：版本停留 dispatched（FT-3 建单面同事务不受影响）。
	if plan.ExecMode == model.ExecModeDryRun {
		for si := range hr.Steps {
			switch hr.Steps[si].Stage {
			case model.StageBackup, model.StageWriteFile, model.StageEffect, model.StageFinalVerdict:
				hr.Steps[si].Status = model.StepSkipped
				hr.Steps[si].Detail = mustJSON(map[string]string{"note": "dry-run：副作用步骤显式跳过（闸三复核与通道确认为真；未执行任何副作用动作——不冒充已落地）"})
			}
		}
		hr.Status = model.HostRunSucceeded
		_ = e.saveSteps(o.ID, hr)
		return sliceVerified, nil
	}

	// MIB 供给（缺陷 36）：categraf 配置下发先落内嵌标准 MIB 集到主机
	// etc/categraf/mibs（compose 挂载进容器 /root/.snmp/mibs）——镜像自带 MIB
	// 仅两件，无供给则 input.snmp 在容器重启加载时必败。供给失败=落盘前判败，
	// 不带残缺配置继续（dry-run 已在上方拦截，本步不执行）。
	if plan.ComponentKey == "categraf" {
		if _, merr := e.ensureCategrafMIBs(ctx, ch); merr != nil {
			_ = e.failStep(o, hr, model.StageWriteFile, nil, fmt.Errorf("categraf MIB 集供给失败: %w", merr))
			return sliceFailedNoRollback, nil
		}
	}

	// ② 备份现文件（留最近 5 份——9.3 落地三步之一）
	backupDetail, backupMissing, backupErr := e.stepBackup(ctx, ch, sl)
	if backupErr != nil {
		_ = e.failStep(o, hr, model.StageBackup, backupDetail, backupErr)
		return sliceFailedNoRollback, nil
	}
	if backupMissing {
		if i := lastStepOf(hr, model.StageBackup); i >= 0 {
			hr.Steps[i].Status = model.StepSkipped // 设计性跳过如实显形（不冒充成功）
			hr.Steps[i].Detail = backupDetail
		}
	} else {
		markStepOK(hr, model.StageBackup, backupDetail)
	}
	_ = e.saveSteps(o.ID, hr)

	// ③ 落盘：回滚单 restore-from-backup=主机备份回拷；常规单=cred:// 回填（内存）→ 0600/0644 →
	// 临时文件 + 原子 rename → 远端哈希对账
	var writeDetail json.RawMessage
	var writeErr error
	landed := true // 写盘成功=落地（临时文件+原子 rename 语义；后续失败属生效/验活段）
	if isRollback && plan.RestoreFromBackup {
		if sl.BackupOf == "" {
			writeErr = fmt.Errorf("分片无备份路径（restore_from_backup 无源）")
		} else {
			writeDetail, writeErr = e.stepRestoreFromBackup(ctx, ch, sl)
		}
	} else {
		var content string
		var mode uint32
		content, mode, err = e.dispatchContent(plan)
		if err != nil {
			_ = e.failStep(o, hr, model.StageWriteFile, nil, err)
			return sliceFailedNoRollback, nil
		}
		// 合并落盘（用户 2026-12-04 硬性追加）：vmagent 抓取配置不许整份覆盖——先与
		// 现场既有文件合并（只增/更新平台自己管的 job，用户手写的原样保留），合并失败
		// 显式判负、不回退到整份覆盖兜底（见 vmagent_merge.go）。
		if isVMAgentScrapeFile(plan, sl) {
			merged, merr := e.mergeVMAgentOntoRemote(ctx, ch, sl, content)
			if merr != nil {
				_ = e.failStep(o, hr, model.StageWriteFile, nil, fmt.Errorf("抓取配置合并失败（拒绝整份覆盖）: %w", merr))
				return sliceFailedNoRollback, nil
			}
			content = merged
		}
		// snmp.yml 同族合并（缺口①活验跟进修3）：生成按设备子集、落盘整份替换会丢
		// 他设备的 auth/module 定义（订单 580：设备 15 的 public_v2 被 v258 盖掉，
		// exporter 报 Unknown auth、up=0）。auths/modules 按键取并集、同名覆盖。
		if isSnmpYmlFile(plan, sl) {
			merged, merr := e.mergeSnmpYmlOntoRemote(ctx, ch, sl, content)
			if merr != nil {
				_ = e.failStep(o, hr, model.StageWriteFile, nil, fmt.Errorf("snmp.yml 合并失败（拒绝整份覆盖）: %w", merr))
				return sliceFailedNoRollback, nil
			}
			content = merged
		}
		writeDetail, writeErr = e.stepWriteFile(ctx, ch, sl, content, mode, plan)
	}
	if writeErr != nil {
		_ = e.failStep(o, hr, model.StageWriteFile, writeDetail, writeErr)
		return sliceFailedNoRollback, nil
	}
	markStepOK(hr, model.StageWriteFile, writeDetail)
	_ = e.saveSteps(o.ID, hr)

	// ④ 生效动作（按生效矩阵快照：restart / reload[SIGHUP]）
	effectDetail, effectErr := e.stepDispatchEffect(ctx, ch, plan, sl)
	if effectErr != nil {
		markStepFail(hr, model.StageEffect, effectDetail, effectErr)
		hr.Status = model.HostRunFailed
		hr.FailureClass = failClassOfStage(model.StageEffect)
		hr.FailureMsg = effectErr.Error()
		_ = e.saveSteps(o.ID, hr)
		log.Printf("[dispatch] 订单 %d 分片主机 %d 生效失败（步一判败→回滚路径）: %v", o.ID, hr.HostID, effectErr)
		return sliceFailedRollback, &sliceRun{landed: landed}
	}
	markStepOK(hr, model.StageEffect, effectDetail)
	_ = e.saveSteps(o.ID, hr)

	run := &sliceRun{ch: ch, closeCh: closeCh, landed: true}
	run.vin = e.dispatchVerifyInput(plan)
	run.vin.Since = time.Now() // WP-07 D3：查询窗下界=生效动作完成时刻（effect 步成功即记）
	handedOff = true
	return sliceLandedPending, run
}

// verdictDispatchSlice 分片终判相位（⑤ 三步终判；终判状态只能由平台侧写——8.2 第 1 条；
// 证据源=平台侧 VM 查询）。分组路径在全员落地后逐片调用：取证时点已在全部生效之后，
// 联合内最慢周期由各片 vin.firstCycleWait 按自身生效时刻折算——证据标准不放宽。
func (e *Engine) verdictDispatchSlice(ctx context.Context, o *model.DeployOrder, plan *model.DispatchTargetPlan,
	sl *model.DispatchSlice, hr *model.HostRun, run *sliceRun) sliceOutcome {
	ch := run.ch
	// ⑤ 三步终判（终判状态只能由平台侧写——8.2 第 1 条；证据源=平台侧 VM 查询）
	if ctx.Err() != nil {
		return e.cancelSlice(o, hr)
	}
	vin := run.vin // 落地相位末已按生效完成时刻定窗（WP-07 D3）
	// WP-07：等满受影响设备第一个完整采集周期再判（8.2 步二「生效后第一个完整采集周期内
	// up=1」、配套 2「观察窗从生效动作完成起算」）——不等满即判=拿生效前旧样本充数（FT-3
	// 现象 A 根，G-B2-5 同族）。reload 变体 artifact 无周期档→不等待（走规则组可见性）。
	if wait := vin.firstCycleWait(); wait > 0 {
		if serr := verifySettle(ctx, wait); serr != nil {
			return e.cancelSlice(o, hr)
		}
	}
	// ：旗标类目标（.flags＋派生退化）改走生效复核终判（verify_flags.go）；
	// 其余目标三步终判口径逐字不变。
	var verdict verdict
	if isFlagsVerdictCase(plan, sl, vin) {
		verdict = e.verifyFlagsEffect(ctx, ch, plan, sl)
	} else {
		verdict = e.verifySlice(ctx, plan, sl, o, vin)
	}
	// 验证结论进事件流（B4：verify 事件——verified|suspended|failed 三态与摘要证据）
	e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
		"kind": "verify", "host_id": hr.HostID, "host_name": hr.HostName,
		"verdict": verdictLabel(verdict), "summary": verdictSummary(verdict),
	})
	if verdict.err != nil {
		markStepFail(hr, model.StageFinalVerdict, verdict.detail, verdict.err)
		hr.Status = model.HostRunFailed
		hr.FailureClass = model.FailDataVerify
		hr.FailureMsg = verdict.err.Error()
		_ = e.saveSteps(o.ID, hr)
		log.Printf("[dispatch] 订单 %d 分片主机 %d 三步终判判败→回滚路径: %v", o.ID, hr.HostID, verdict.err)
		return sliceFailedRollback
	}
	if verdict.suspended {
		if i := lastStepOf(hr, model.StageFinalVerdict); i >= 0 {
			hr.Steps[i].Status = model.StepSkipped
			hr.Steps[i].Detail = verdict.detail
		}
		// 分片执行本身已成功（落地+生效）；验活挂起由 final_verdict=skipped 如实承载（不冒充 verified）
		hr.Status = model.HostRunSucceeded
		_ = e.saveSteps(o.ID, hr)
		return sliceSuspended
	}
	markStepOK(hr, model.StageFinalVerdict, verdict.detail)
	hr.Status = model.HostRunSucceeded
	_ = e.saveSteps(o.ID, hr)
	return sliceVerified
}

// runDispatchSlice 单发路径组合：land 后立即 verdict（与拆分前逐字同序、同语义）。
func (e *Engine) runDispatchSlice(ctx context.Context, o *model.DeployOrder, plan *model.DispatchTargetPlan,
	sl *model.DispatchSlice, hr *model.HostRun, isRollback bool) (sliceOutcome, bool) {
	outcome, run := e.landDispatchSlice(ctx, o, plan, sl, hr, isRollback)
	if outcome != sliceLandedPending {
		if run != nil {
			return outcome, run.landed
		}
		return outcome, false
	}
	defer run.closeCh()
	return e.verdictDispatchSlice(ctx, o, plan, sl, hr, run), run.landed
}

// ---- 单步实现 ----

// backupSlotClock 备份槽取时（单测注入点；缺省 time.Now）——同秒双单回归测试的确定性时钟。
var backupSlotClock = time.Now

// backupSlotMu 备份槽「占位探测→落盘」进程内串行化锁（RF-1）：占位探测与 cp 落盘之间远端无
// 原子原语，同进程两单并发同秒同文件时靠该锁关闭互覆窗口（锁覆盖分配+cp+滚动全程）。备份为
// 短操作（两三条远端命令），进程级串行时延可忽略；跨进程残余窗口与 backupsvc.uniqueTarget
// 同口径（探测-落盘非原子），如实登记不涂绿。
var backupSlotMu sync.Mutex

// allocBackupSlotLocked 备份槽分配（backupsvc.uniqueTarget 毫秒兜底同款口径；调用方须已持
// backupSlotMu）：秒级基名 <dir>/<ts>.bak → 远端占用探测 → 已占用追加毫秒 <dir>/<ts>.m<毫秒>.bak
// → 仍占用 → 显式报错拒绝覆盖（回滚槽=保命件，宁失败不静默互覆）。
// 占用探测用 test -f：槽文件恒为 cp -p 落地的普通文件，-f 与 -e 同语义。
// 毫秒后缀带 m 前缀（'m'>'b'）：同秒毫秒名按字典序恒排在秒级基名之后，保「字典序=时间序」
// 旋转不变量（ls|sort -r 依赖；纯数字后缀 .%03d. 会被排到 .bak 之前、破坏时间序）。
func allocBackupSlotLocked(ctx context.Context, ch sshx.Channel, dir string) (string, error) {
	ts := backupSlotClock().UTC().Format("20060102T150405Z")
	bak := dir + "/" + ts + ".bak"
	occupied, err := remotePathExists(ctx, ch, bak)
	if err != nil {
		return "", fmt.Errorf("备份槽占用探测失败: %w", err)
	}
	if occupied {
		ms := backupSlotClock().UTC().UnixMilli() % 1000
		bak = fmt.Sprintf("%s/%s.m%03d.bak", dir, ts, ms)
		occupied, err = remotePathExists(ctx, ch, bak)
		if err != nil {
			return "", fmt.Errorf("备份槽占用探测失败: %w", err)
		}
		if occupied {
			return "", fmt.Errorf("备份槽冲突，拒绝覆盖（回滚槽=保命件；同秒同文件第三份备份请稍后重试）: %s", bak)
		}
	}
	return bak, nil
}

// remotePathExists 远端路径在场性探测（test -f；非零退出=不在场——sshx.Run 对非零退出回传
// (result, err) 双值，result 为 nil 才是通道级失败，同 stepBackup 存在性探测对账口径）。
func remotePathExists(ctx context.Context, ch sshx.Channel, path string) (bool, error) {
	r, err := ch.Run(ctx, "/usr/bin/test -f "+path, sshx.RunOpts{Timeout: 5 * time.Second})
	if err != nil && (r == nil || r.ExitCode == 0) {
		return false, err
	}
	return r != nil && r.ExitCode == 0, nil
}

// stepBackup 备份现文件（最近 5 份滚动；现文件不存在=首次落地，如实 skipped 不冒充备份成功）。
func (e *Engine) stepBackup(ctx context.Context, ch sshx.Channel, sl *model.DispatchSlice) (detail json.RawMessage, missing bool, err error) {
	dir := sl.FilePath + ".platform-backups"
	if _, err := ch.Run(ctx, "/bin/mkdir -p "+dir, sshx.RunOpts{Timeout: 10 * time.Second}); err != nil {
		return nil, false, fmt.Errorf("备份目录准备失败: %w", err)
	}
	ex, err := ch.Run(ctx, "/usr/bin/test -f "+sl.FilePath, sshx.RunOpts{Timeout: 5 * time.Second})
	// sshx.Run 对非零退出回传 (result, err) 双值：非零退出=test 为假=现文件不在场（首次落地合法态，
	// 同 configedit.remoteFileExists 对账口径）；result 为 nil 才是通道级失败（连接/超时/协议）。
	// 原实现先判 err 把非零退出误判为通道故障，「首次落地 skipped」分支不可达——order 5 演练实测发现即修。
	if err != nil && (ex == nil || ex.ExitCode == 0) {
		return nil, false, fmt.Errorf("存在性探测失败: %w", err)
	}
	if ex == nil || ex.ExitCode != 0 {
		return mustJSON(map[string]string{"stage": model.StageBackup,
			"note": "现文件不存在（首次落地，无备份对象）——如实记 skipped，不冒充备份成功"}), true, nil
	}
	// RF-1（manual-rollback-sop-drill-20261105 §6.1 移交，Ubuntu 夜跑 U1 修复）：原槽名=秒级
	// 时间戳，同一秒内两单下发同文件→同槽静默互覆（隔离演练订单 4 备份回执声明 a36d7e73=v3
	// 被同秒订单 5 备份覆盖为 7ec0a7f6=v4，v3 pre-dispatch 备份永久丢失且账面回执失真）。
	// 修复=backupsvc.uniqueTarget 毫秒兜底同款口径（占用探测→毫秒→拒绝覆盖）+ backupSlotMu
	// 进程内串行化关闭并发窗口；后缀形态与排序不变量见 allocBackupSlotLocked 注释。
	backupSlotMu.Lock()
	defer backupSlotMu.Unlock()
	bak, err := allocBackupSlotLocked(ctx, ch, dir)
	if err != nil {
		return nil, false, err
	}
	for _, cmd := range []string{
		"/bin/cp -p " + sl.FilePath + " " + bak,
		// 滚动保留最近 5 份——按文件名排序（备份名为 UTC 时间戳，字典序=时间序；禁按 mtime：
		// cp -p 保留源文件 mtime，mtime 排序会把「源文件较旧的新备份」误判为最旧而误删——T6 实测发现即修）
		"/bin/ls -1 " + dir + " | /usr/bin/sort -r | /usr/bin/tail -n +6 | /usr/bin/xargs -r -I{} /bin/rm -f " + dir + "/{}",
	} {
		r, err := ch.Run(ctx, cmd, sshx.RunOpts{Timeout: 10 * time.Second})
		if err != nil || r.ExitCode != 0 {
			return nil, false, fmt.Errorf("备份执行失败: %s", runErrText(err))
		}
	}
	h, _ := ch.RemoteHash(ctx, bak)
	return mustJSON(map[string]any{"stage": model.StageBackup, "backup_path": bak, "backup_sha256": h,
		"note": "备份现文件完成（滚动保留最近 5 份；回滚槽=保命件）"}), false, nil
}

// stepWriteFile 落盘（cred:// 通道层回填 → 0600/0644 → 临时文件 + 原子 rename〔PutFile 语义〕→ 远端哈希对账）。
func (e *Engine) stepWriteFile(ctx context.Context, ch sshx.Channel, sl *model.DispatchSlice,
	content string, mode uint32, plan *model.DispatchTargetPlan) (json.RawMessage, error) {

	resolved, replaced, err := ResolveCredRefs(e.db, e.mk, nil, "dispatch-engine", content)
	if err != nil {
		return nil, fmt.Errorf("cred:// 回填失败: %w", err)
	}
	if err := ch.PutFile(ctx, sl.FilePath, []byte(resolved), mode); err != nil {
		return nil, fmt.Errorf("落盘失败: %w", err)
	}
	rh, err := ch.RemoteHash(ctx, sl.FilePath)
	if err != nil {
		return nil, fmt.Errorf("远端哈希对账失败: %w", err)
	}
	// 平台账面哈希=引用态；落盘哈希=回填态——对账按回填后内容算
	if rh != sha256Hex([]byte(resolved)) {
		return nil, fmt.Errorf("远端哈希与回填后内容不符（落地不完整，现场保留）")
	}
	gidDetail, err := e.applyConfigReaderGID(ctx, ch, plan.ComponentKey, sl.FilePath, mode)
	if err != nil {
		return nil, err
	}
	detail := map[string]any{
		"remote_path": sl.FilePath, "mode": fmt.Sprintf("%04o", mode),
		"remote_sha256": rh, "cred_refs_replaced": replaced,
		"note": "cred:// 引用通道层回填（解密已审计）；0600 物化 + 临时文件 + 原子 rename；回执不含凭据材料",
	}
	if gidDetail != nil {
		detail["reader_gid_fix"] = gidDetail
	}
	return mustJSON(detail), nil
}

// dispatchContent 下发内容与落盘权限（引用态内容原样读取——凭据明文只在通道层内存出现）。
func (e *Engine) dispatchContent(plan *model.DispatchTargetPlan) (string, uint32, error) {
	ver, err := e.db.GetConfigVersion(plan.ConfigVersionID)
	if err != nil || ver == nil {
		return "", 0, fmt.Errorf("下发版本 %d 不可读", plan.ConfigVersionID)
	}
	mode := FileModeForContent(plan.CredentialBearing, ver.Content)
	return ver.Content, mode, nil
}

// stepRestoreFromBackup 回滚单 restore-from-backup：主机 pre-dispatch 备份回拷现位（cp -p 保权限）+
// 远端哈希留证（恢复源=backup 步骤留档路径——主机自身上一态，10.2.3 检查点语义）。
func (e *Engine) stepRestoreFromBackup(ctx context.Context, ch sshx.Channel, sl *model.DispatchSlice) (json.RawMessage, error) {
	r, err := ch.Run(ctx, "/bin/cp -p "+sl.BackupOf+" "+sl.FilePath, sshx.RunOpts{Timeout: 15 * time.Second})
	if err != nil || r.ExitCode != 0 {
		return nil, fmt.Errorf("备份回拷失败: %s", runErrText(err))
	}
	h, err := ch.RemoteHash(ctx, sl.FilePath)
	if err != nil {
		return nil, fmt.Errorf("恢复后哈希对账失败: %w", err)
	}
	return mustJSON(map[string]any{
		"remote_path": sl.FilePath, "restore_source": sl.BackupOf, "remote_sha256": h,
		"note": "restore-from-backup（无平台基线版本的首次下发判败回滚——恢复主机自身上一态）；回执不含凭据材料",
	}), nil
}

// stepDispatchEffect 生效动作（按生效矩阵快照：restart=白名单 systemctl restart + is-active；
// reload=validate 短跑通过 + SIGHUP〔白名单 systemctl kill --signal=HUP〕）。
// ：docker 通道实例（分片携 container_name）无 systemd unit——restart 走容器重启
// （docker restart + State.Running 复核，同 systemctl 两读口径）；reload 未适配 docker 形态
// 显形失败不冒充。
func (e *Engine) stepDispatchEffect(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) (json.RawMessage, error) {
	switch plan.Effect.EffectMode {
	case "restart":
		if sl.ContainerName != "" {
			// ：旗标型配置在 docker 通道走 compose 重建消费（restart 换不了 args）。
			if strings.HasSuffix(sl.FilePath, ".flags") {
				return e.effectFlagsDockerRecreate(ctx, ch, plan, sl)
			}
			return e.effectRestartDocker(ctx, ch, sl)
		}
		// REWORK-ASSOC.md 口径二：vmagent 写入指向旗标——systemd 通道的 remoteWrite.url
		// 是启动旗标、不支持 SIGHUP 热加载，且 ExecStart 在直写形态下把旗标值静态拼死，
		// 单纯重启旧 unit 不会生效，必须先按模板重拼 ExecStart、重写 unit、daemon-reload，
		// 再重启（见 vmagent_remote_write_effect.go；与下方「抓取配置」的普通 restart
		// 路径是两条互不相干的目标，不冲突）。
		if isVMAgentRemoteWriteFlagsFile(plan, sl) {
			return e.effectVMAgentRemoteWriteRestart(ctx, ch, plan, sl)
		}
		return e.effectRestart(ctx, ch, sl.UnitName)
	case "reload":
		if sl.ContainerName != "" {
			return e.effectReloadDocker(ctx, ch, plan, sl)
		}
		return e.effectReload(ctx, ch, plan, sl)
	}
	return nil, fmt.Errorf("生效矩阵模式 %s 无执行动作（建单时点快照 %s/%s）", plan.Effect.EffectMode, plan.Effect.EffectAction, plan.Effect.EffectMode)
}

// effectReloadDocker docker 通道 reload：单文件 bind mount 下原子 rename 换 inode，
// 容器内仍见旧文件、SIGHUP 读不到新配置（单916实锤）；改 docker restart 刷新挂载
// + 落定窗 Running 稳定复核。
func (e *Engine) effectReloadDocker(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) (json.RawMessage, error) {
	r, err := ch.Run(ctx, "/usr/bin/docker restart "+sl.ContainerName, sshx.RunOpts{Timeout: 30 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("容器重启（reload）执行失败: %w", err)
	}
	if r == nil || r.ExitCode != 0 {
		code := -1
		stderr := ""
		if r != nil {
			code = r.ExitCode
			stderr = firstLineOf(r.Stderr)
		}
		return mustJSON(map[string]string{"container": sl.ContainerName, "hup_exit": fmt.Sprint(code)}),
			fmt.Errorf("docker restart（reload）非零退出 %d: %s", code, stderr)
	}
	ok, firstRC, lastRC, lastRunning, reads, serr := settleContainerStable(ctx, ch, sl.ContainerName, settleWindow, settleStableGap, settlePollInterval)
	if serr != nil {
		return nil, serr
	}
	if !ok {
		return mustJSON(map[string]string{"container": sl.ContainerName, "state_running": fmt.Sprint(lastRunning),
				"restart_count_first": fmt.Sprint(firstRC), "restart_count_last": fmt.Sprint(lastRC)}),
			fmt.Errorf("容器重启（reload）后未稳定运行（Running=%v RestartCount %d→%d）", lastRunning, firstRC, lastRC)
	}
	return mustJSON(map[string]string{"container": sl.ContainerName, "state_running": "true",
		"restart_count": fmt.Sprint(lastRC), "settle_reads": fmt.Sprint(reads),
		"signal": "docker_restart", "note": "生效矩阵 reload 执行成功（docker 通道）：单文件挂载换inode须重启刷新，docker restart + 落定窗 Running 稳定"}), nil
}

// effectRestartDocker docker 通道实例容器重启生效：docker restart（stopped 容器
// 亦拉起）+ 落定稳定性复核（settle.go：同一实例两读 Running 且 RestartCount/
// StartedAt 不变——崩溃循环显形判败，订单 567 教训）。挂载纪律：插件配置目录
// 挂载（compose 渲染定版）下主机侧改名即时可见，容器重启即按新插件配置加载
// （categraf 插件配置启动期加载——local 提供方）。
func (e *Engine) effectRestartDocker(ctx context.Context, ch sshx.Channel, sl *model.DispatchSlice) (json.RawMessage, error) {
	r, err := ch.Run(ctx, "/usr/bin/docker restart "+sl.ContainerName, sshx.RunOpts{Timeout: 60 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("容器重启执行失败: %w", err)
	}
	if r == nil || r.ExitCode != 0 {
		code := -1
		stderr := ""
		if r != nil {
			code = r.ExitCode
			stderr = firstLineOf(r.Stderr)
		}
		return mustJSON(map[string]string{"container": sl.ContainerName, "restart_exit": fmt.Sprint(code)}),
			fmt.Errorf("docker restart 非零退出 %d（步一进程级判败）: %s", code, stderr)
	}
	// 容器落定复核（settle 口径，见 settle.go）：旧两读 State.Running 会在崩溃循环
	// 容器短暂存活的瞬间放行（订单 567 telegraf RestartCount 涨到 13 仍判过）；
	// 改为落定窗内稳定性复核——同一进程实例两读皆 Running 且 RestartCount/
	// StartedAt 不变才算过，崩溃循环显形判败。
	ok, firstRC, lastRC, lastRunning, reads, serr := settleContainerStable(ctx, ch, sl.ContainerName, settleWindow, settleStableGap, settlePollInterval)
	if serr != nil {
		return nil, serr
	}
	if !ok {
		detail := map[string]string{"container": sl.ContainerName, "state_running": fmt.Sprint(lastRunning),
			"restart_count_first": fmt.Sprint(firstRC), "restart_count_last": fmt.Sprint(lastRC),
			"settle_reads": fmt.Sprint(reads)}
		if !lastRunning {
			return mustJSON(detail),
				fmt.Errorf("容器重启后未运行（落定窗末读 State.Running=false）——步一进程级判败")
		}
		return mustJSON(detail),
			fmt.Errorf("容器重启后未稳定（%ds 窗内无同一实例两读稳定存活，RestartCount %d→%d——疑似崩溃循环）——步一进程级判败", int(settleWindow/time.Second), firstRC, lastRC)
	}
	return mustJSON(map[string]string{"container": sl.ContainerName, "state_running": "true",
		"restart_count": fmt.Sprint(lastRC), "settle_reads": fmt.Sprint(reads),
		"signal": "component_ack", "note": "生效矩阵 restart 执行成功（docker 通道）：docker restart + 落定窗内两读 Running 且 RestartCount/StartedAt 稳定（步一通过；插件配置目录挂载下主机侧落盘即时可见，重启后 local 提供方加载）"}), nil
}

// effectRestart 重启生效（sudo 白名单内 systemctl restart + is-active 复核——snmp-exporter 定版口径）。
func (e *Engine) effectRestart(ctx context.Context, ch sshx.Channel, unit string) (json.RawMessage, error) {
	r, err := ch.Run(ctx, "/usr/bin/systemctl restart "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("重启执行失败: %w", err)
	}
	if r.ExitCode != 0 {
		jr, _ := ch.Run(ctx, "/usr/bin/journalctl -u "+unit+" -n 15 --no-pager -o cat", sshx.RunOpts{})
		logs := ""
		if jr != nil && jr.ExitCode == 0 {
			logs = jr.Stdout
		}
		return mustJSON(map[string]string{"unit": unit, "journal_tail": logs}),
			fmt.Errorf("systemctl restart 非零退出 %d（步一进程级判败）", r.ExitCode)
	}
	// is-active 落定复核（settle 口径，见 settle.go）：Type=simple 单元 start 作业在
	// 进程 fork 即完成、晚死进程会先报 active，故须两读连续 active；且慢虚机上
	// restart 后数秒内 unit 仍 activating/旧进程未退完——旧两读（1s+1s）在订单
	// 571/572/592 实锤假败，改走 15s 落定窗轮询，通过标准不变。
	ok, reads, last, serr := settleUnitActive(ctx, ch, unit, settleWindow, settlePollInterval)
	if serr != nil {
		return nil, serr
	}
	if !ok {
		jr, _ := ch.Run(ctx, "/usr/bin/journalctl -u "+unit+" -n 15 --no-pager -o cat", sshx.RunOpts{})
		logs := ""
		if jr != nil && jr.ExitCode == 0 {
			logs = jr.Stdout
		}
		return mustJSON(map[string]string{"unit": unit, "is_active": last, "settle_reads": fmt.Sprint(reads), "journal_tail": logs}),
			fmt.Errorf("is-active 落定复核未过（%ds 窗内未见两读连续 active，末读 %s）——步一进程级判败", int(settleWindow/time.Second), last)
	}
	return mustJSON(map[string]string{"unit": unit, "is_active": "active", "settle_check": "落定窗内两读连续 active", "settle_reads": fmt.Sprint(reads),
		"signal": "component_ack", "note": "生效矩阵 restart 执行成功：systemctl restart 白名单内 + is-active 落定复核通过（步一通过；回执三级信号只作审计证据字段）"}), nil
}

// effectReload 重载生效（validate→SIGHUP；8.2 第 5 条）。validate 形态按组件分派：
// vmalert 走规则短跑（下方原实现）；vmagent 走官方 -promscrape.config.dryRun（exit 0
// 为通过——与 dispatch 试加载 trialCommandFor 同口径）；其余 reload 组件未适配前
// 显形失败，禁拿 vmalert 旗标硬跑他组件二进制（2026-11-26 第八轮复审活验实锤：
// vmagent 下发单 126 的 effect 步以 vmalert 旗标跑 vmagent 二进制、exit 2 判败）。
func (e *Engine) effectReload(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) (json.RawMessage, error) {
	if plan.ComponentKey == "vmagent" {
		return e.effectReloadVMAgent(ctx, ch, plan, sl)
	}
	if plan.ComponentKey != "vmalert" {
		return nil, fmt.Errorf("reload 生效未适配组件 %s（仅 vmalert/vmagent 已适配）——显形失败，不冒充校验通过", plan.ComponentKey)
	}
	// ① 规则校验（组件自身解析手段短跑；不指向任何采集目标）
	bin := fmt.Sprintf("%s/bin/%s/component-binary", e.cfg.DeployRoot, plan.ComponentKey)
	// FT-1 修复（expert-review-20261104 §6 阻断级 5）：validate 短跑 flags 与真进程对齐。
	// 原实现硬带 -remoteWrite.url=http://127.0.0.1:1——真进程无此 flag 时，含 record 规则的
	// 文件短跑通过、真进程热重载必拒（fulltest-alert 订单 3 假绿 journal 原文），
	// 步一假绿来源一。对齐=短跑前读真进程 cmdline（systemctl show MainPID + /proc/<pid>/cmdline，
	// 只读、无 sudo、无生产语义），真进程带 -remoteWrite.url 才在短跑带上之（值=黑洞地址，
	// 试加载无生产写语义）；真进程 MainPID 不可读/不在场=短跑环境无法对齐 → 显形失败
	// （不冒充校验通过——SIGHUP 路径本就要求真进程在场，MainPID=0 与 SIGHUP 必败同语义，提前显形）。
	pidOut, err := ch.Run(ctx, "/usr/bin/systemctl show -p MainPID --value "+sl.UnitName, sshx.RunOpts{Timeout: 10 * time.Second})
	if pidOut == nil {
		return nil, fmt.Errorf("validate 短跑环境对齐失败：真进程 MainPID 不可读: %w", err)
	}
	pid := trim(pidOut.Stdout)
	if pid == "" || pid == "0" {
		return nil, fmt.Errorf("validate 短跑环境对齐失败：单元 %s 无运行中主进程（MainPID=%s）——重载生效对象不在场，禁在无进程上冒充校验通过", sl.UnitName, pid)
	}
	cmdline, err := ch.Run(ctx, "/usr/bin/tr '\\0' '\\n' < /proc/"+pid+"/cmdline", sshx.RunOpts{Timeout: 10 * time.Second, MaxOutputKB: 16})
	if cmdline == nil {
		return nil, fmt.Errorf("validate 短跑环境对齐失败：真进程 cmdline 不可读（pid %s）: %w", pid, err)
	}
	hasRW := false
	for _, tok := range strings.Split(cmdline.Stdout, "\n") {
		t := trim(tok)
		if t == "-remoteWrite.url" || strings.HasPrefix(t, "-remoteWrite.url=") {
			hasRW = true
		}
	}
	rwFlag := ""
	if hasRW {
		rwFlag = "-remoteWrite.url=http://127.0.0.1:1 "
	}
	// FT-1 修复二·线C2 增量：validate 短跑环境与真进程环境对齐（同源三参数，对齐方式注记——
	// 详情随 内部台账）：① 配置文件路径同源：--rule=sl.FilePath 即链上下发目标路径
	// =真进程 SIGHUP 后加载的同一路径；② flags 同源：-remoteWrite.url 随真进程 cmdline 在场性对齐
	// （上段：有→带黑洞值；无→不带）；③ 环境变量同源：读真进程 /proc/<pid>/environ（最佳努力分层）：
	//   environ 可读 → 短跑以真进程环境同带执行——值零过平台：environ 读数在远端侧 export 进短跑环境，
	//   不回传平台、不进命令串/回执/日志（通道层超时错误含命令首行，命令串禁含环境值——凭据零入文红线）；
	//   environ 不可读（跨用户进程等权限形态）→ 短跑不裹环境、回执 env_aligned 如实注记，不阻断
	//   （分层依据：-remoteWrite.url 具规则载入语义=硬对齐、对齐失败=显形失败；environ 对 validate 面无
	//   载入语义，不可得≠冒充——注记放行）。已知局限：environ 值含换行时远端侧按行导出会截断该值
	//   （NUL 分隔转行后 read 逐行语义；罕见形态，注记在案）。
	envAligned := false
	if tst, _ := ch.Run(ctx, "/usr/bin/test -r /proc/"+pid+"/environ", sshx.RunOpts{Timeout: 5 * time.Second}); tst != nil && tst.ExitCode == 0 {
		envAligned = true
	}
	validateCmd := fmt.Sprintf("/usr/bin/timeout 8 %s --rule=%s --datasource.url=http://127.0.0.1:1 %s-notifier.blackhole --httpListenAddr=127.0.0.1:0", bin, sl.FilePath, rwFlag)
	if envAligned {
		// 环境同源包裹：远端侧读真进程 environ → 逐条 export → exec 短跑（值零回传平台）。
		// < <(...) 进程替换为 bash 特有（dash 不支持）；Rocky/Ubuntu 靶机 bash 标配。
		validateCmd = fmt.Sprintf(
			"/bin/bash -c 'while IFS= read -r __l; do case \"$__l\" in *=*) export \"$__l\";; esac; done < <(tr \"\\0\" \"\\n\" < /proc/%s/environ); exec %s'",
			pid, validateCmd)
	}
	// 真机实测发现即修：vmalert 规则校验短跑缺 -datasource.url/-notifier.blackhole 会 fatal 255
	// （v1.155.0 启动必填；1.1:1 空源与 blackhole 均无采集/通知语义，与试加载同形态）。
	// flags 对齐注记：datasource/notifier/httpListenAddr 恒用黑洞值（无生产语义）；
	// -remoteWrite.url 按 cmdline 检出结果对齐（真进程有→短跑带黑洞值；无→短跑不带）。
	vr, err := ch.Run(ctx, validateCmd, sshx.RunOpts{Timeout: 20 * time.Second, MaxOutputKB: 16})
	// 真机实测发现即修：sshx.Run 对非零退出同时返回 (RunResult, error)——exit 124（校验
	// 短跑存活至超时=通过）也会带 error，原判序把成功形态误杀成"规则校验执行失败"。退出码以
	// RunResult 为准（channel.go 试加载同款纪律）。
	if vr == nil {
		return nil, fmt.Errorf("规则校验执行失败: %w", err)
	}
	if vr.ExitCode != 124 {
		return mustJSON(map[string]string{"stage": model.StageEffect, "exit": fmt.Sprint(vr.ExitCode)}),
			fmt.Errorf("规则校验未过（exit %d）——validate→SIGHUP 第一段失败", vr.ExitCode)
	}
	// ② SIGHUP（sudo 白名单 systemctl kill --signal=HUP——白名单扩项随批次留痕 内部台账 §1）
	hr2, err := ch.Run(ctx, "/usr/bin/systemctl kill --signal=HUP "+sl.UnitName, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 15 * time.Second})
	if err != nil || hr2.ExitCode != 0 {
		return nil, fmt.Errorf("SIGHUP 发送失败（exit %d）", exitOf(hr2, err))
	}
	// SIGHUP 后落定复核（settle 口径，见 settle.go）：单读在重载 churn 瞬间必假败
	// （订单 593 同族实锤），改走落定窗两读连续 active。
	ok, _, last, serr := settleUnitActive(ctx, ch, sl.UnitName, settleWindow, settlePollInterval)
	if serr != nil {
		return nil, serr
	}
	if !ok {
		return nil, fmt.Errorf("SIGHUP 后进程未落定（%ds 窗内未见两读连续 active，末读 %s）——步一进程级判败", int(settleWindow/time.Second), last)
	}
	align := "off→短跑同不带"
	if hasRW {
		align = "on→短跑同带（黑洞值）"
	}
	envNote := "off→短跑未带真进程环境（environ 不可读；值零过平台）"
	if envAligned {
		envNote = "on→短跑同带真进程环境（远端侧 export，值零过平台不进回执）"
	}
	return mustJSON(map[string]string{"unit": sl.UnitName, "signal": "component_ack",
		"flags_aligned_remoteWrite_url": align, "env_aligned": envNote,
		"note": "生效矩阵 reload 执行成功：validate 短跑通过（flags 与真进程 cmdline 对齐；环境随真进程 environ 同带——线C2 增量）+ SIGHUP 发出 + 进程存活（步一通过；规则组可见性证据随 8.2 vmalert 变体终判——FT-1 修复）"}), nil
}

// effectReloadVMAgent vmagent 重载生效：官方 dryRun 校验下发文件（exit 0=解析通过）
// → SIGHUP → is-active 复核。dryRun 只解析目标文件、无生产抓取语义；真进程不在场时
// systemctl kill 自然失败并显形（不在无进程上冒充生效）。
func (e *Engine) effectReloadVMAgent(ctx context.Context, ch sshx.Channel, plan *model.DispatchTargetPlan, sl *model.DispatchSlice) (json.RawMessage, error) {
	bin := fmt.Sprintf("%s/bin/%s/component-binary", e.cfg.DeployRoot, plan.ComponentKey)
	vr, err := ch.Run(ctx, fmt.Sprintf("/usr/bin/timeout 8 %s -promscrape.config=%s -promscrape.config.dryRun", bin, sl.FilePath),
		sshx.RunOpts{Timeout: 20 * time.Second, MaxOutputKB: 16})
	if vr == nil {
		return nil, fmt.Errorf("vmagent 配置校验执行失败: %w", err)
	}
	if vr.ExitCode != 0 {
		return mustJSON(map[string]string{"stage": model.StageEffect, "exit": fmt.Sprint(vr.ExitCode)}),
			fmt.Errorf("vmagent 配置校验未过（dryRun exit %d）——validate→SIGHUP 第一段失败", vr.ExitCode)
	}
	hr2, err := ch.Run(ctx, "/usr/bin/systemctl kill --signal=HUP "+sl.UnitName, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 15 * time.Second})
	if err != nil || hr2.ExitCode != 0 {
		return nil, fmt.Errorf("SIGHUP 发送失败（exit %d）", exitOf(hr2, err))
	}
	// SIGHUP 后落定复核（settle 口径，见 settle.go）：订单 593 实锤单读假败
	// （SIGHUP 后进程实际存活、is-active 首读撞重载瞬间），改走落定窗。
	ok, reads, last, serr := settleUnitActive(ctx, ch, sl.UnitName, settleWindow, settlePollInterval)
	if serr != nil {
		return nil, serr
	}
	if !ok {
		return nil, fmt.Errorf("SIGHUP 后进程未落定（%ds 窗内未见两读连续 active，末读 %s）——步一进程级判败", int(settleWindow/time.Second), last)
	}
	return mustJSON(map[string]string{"unit": sl.UnitName, "signal": "component_ack", "settle_reads": fmt.Sprint(reads),
		"note": "生效矩阵 reload 执行成功：vmagent dryRun 校验通过（exit 0）+ SIGHUP 发出 + 落定窗内进程存活（步一通过；新 job 可见性随终判采样窗核对）"}), nil
}

// ---- 失败收口与步骤标记 ----

// failSliceEarly 落地前失败（主机未动——不算回滚场景，11.7 步 2 语义）。
func (e *Engine) failSliceEarly(o *model.DeployOrder, hr *model.HostRun, msg string) {
	hr.Status = model.HostRunFailed
	hr.FailureClass = model.FailEnvPreflight
	hr.FailureMsg = msg
	e.markHostSteps(hr, model.StepSkipped, "前序失败停执行（落地前失败：主机未动，不涉回滚）")
	_ = e.saveSteps(o.ID, hr)
	log.Printf("[dispatch] 订单 %d 主机 %d 落地前失败: %s", o.ID, hr.HostID, msg)
}

// failStep 失败步骤标记（单台停：余步骤 skipped；已成功步骤保留为检查点——复用部署链语义）。
func (e *Engine) failStep(o *model.DeployOrder, hr *model.HostRun, stage string, detail json.RawMessage, err error) sliceOutcome {
	if i := lastStepOf(hr, stage); i >= 0 {
		hr.Steps[i].Status = model.StepFailed
		hr.Steps[i].ErrorClass = failClassOfStage(stage)
		hr.Steps[i].Error = err.Error()
		if detail != nil {
			hr.Steps[i].Detail = detail
		}
	}
	hr.Status = model.HostRunFailed
	hr.FailureClass = failClassOfStage(stage)
	hr.FailureMsg = fmt.Sprintf("步骤（%s）失败：%s", stage, err.Error())
	for j := 0; j < len(hr.Steps); j++ {
		if hr.Steps[j].Status == model.StepPending || hr.Steps[j].Status == model.StepRunning {
			hr.Steps[j].Status = model.StepSkipped
			hr.Steps[j].Detail = mustJSON(map[string]string{"note": "该分片前序步骤失败停执行（单片停、整单停滚——8.2.4）"})
		}
	}
	_ = e.saveSteps(o.ID, hr)
	log.Printf("[dispatch] 订单 %d 主机 %d 步骤 %s 失败: %v", o.ID, hr.HostID, stage, err)
	return sliceFailedNoRollback
}

func markStepOK(hr *model.HostRun, stage string, detail json.RawMessage) {
	if i := lastStepOf(hr, stage); i >= 0 {
		hr.Steps[i].Status = model.StepSucceeded
		hr.Steps[i].Checkpoint = true
		hr.Steps[i].Detail = detail
	}
}

func markStepFail(hr *model.HostRun, stage string, detail json.RawMessage, err error) {
	if i := lastStepOf(hr, stage); i >= 0 {
		hr.Steps[i].Status = model.StepFailed
		hr.Steps[i].ErrorClass = failClassOfStage(stage)
		hr.Steps[i].Error = err.Error()
		if detail != nil {
			hr.Steps[i].Detail = detail
		}
	}
}

func lastStepOf(hr *model.HostRun, stage string) int {
	for i := len(hr.Steps) - 1; i >= 0; i-- {
		if hr.Steps[i].Stage == stage {
			return i
		}
	}
	return -1
}

func failClassOfStage(stage string) string {
	switch stage {
	case model.StageGatePrecheck, model.StageBackup:
		return model.FailEnvPreflight
	case model.StageWriteFile:
		return model.FailImageFetch // 落盘/投递类（可重试口径与产物投递一致）
	case model.StageEffect:
		return model.FailStart
	case model.StageFinalVerdict:
		return model.FailDataVerify
	}
	return ""
}

// dispatchFinishAudit 下发单终态审计（附挂起/回滚语境——事件中心未建，审计留痕不冒充通知）。
func dispatchFinishAudit(orderID int64, final string, steps model.OrderSteps, plan model.DispatchTargetPlan, suspendMsg string) repo.AuditEntry {
	hostSummary := make([]map[string]any, 0, len(steps.Hosts))
	for _, h := range steps.Hosts {
		hostSummary = append(hostSummary, map[string]any{
			"host_id": h.HostID, "status": h.Status, "failure_class": h.FailureClass,
		})
	}
	detail := map[string]any{
		"final_status": final, "hosts": hostSummary, "order_type": plan.OrderType,
		"config_version_id": plan.ConfigVersionID, "slices": len(plan.Slices),
		"note": "下发单终态由引擎落；版本状态机（dispatched/verifying/active/失败态）为验活真相源",
	}
	if suspendMsg != "" {
		detail["suspended"] = suspendMsg
	}
	return repo.AuditEntry{
		ActorName: "dispatch-engine", Action: "dispatch_order_finish",
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", orderID),
		Detail: mustJSON(detail),
	}
}

// ---- 工具 ----

func (e *Engine) openChannel(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
	if e.chanOpen != nil {
		return e.chanOpen(ctx, hr)
	}
	return e.channelForHost(ctx, hr)
}

func trim(s string) string { return strings.TrimSpace(s) }

// cancelSlice 取消收尾（单分片）：在途/未起跑步骤如实标记，主机行落失败态但归因「任务取消」
// （非五分类失败——ErrorClass 留空 + 明文注记，禁冒充环境/健康类故障）。
func (e *Engine) cancelSlice(o *model.DeployOrder, hr *model.HostRun) sliceOutcome {
	for si := range hr.Steps {
		s := &hr.Steps[si]
		switch s.Status {
		case model.StepPending:
			s.Status = model.StepSkipped
			s.Detail = mustJSON(map[string]string{"note": "任务已取消（用户取消：执行器真停，本步未起跑）"})
		case model.StepRunning:
			s.Status = model.StepFailed
			s.Error = "任务取消中断（执行器真停；非五分类失败——用户取消）"
		}
	}
	hr.Status = model.HostRunFailed
	hr.FailureMsg = "任务取消（用户取消：执行器真停）"
	_ = e.saveSteps(o.ID, hr)
	log.Printf("[dispatch] 订单 %d 主机 %d 执行中取消（执行器真停）", o.ID, hr.HostID)
	return sliceCancelled
}

// verdictLabel 验证结论 → 事件词（三态：verified/suspended/failed）。
func verdictLabel(v verdict) string {
	switch {
	case v.err != nil:
		return "failed"
	case v.suspended:
		return "suspended"
	default:
		return "verified"
	}
}

// verdictSummary 验证结论摘要（detail 原文已在订单 steps 回执；事件流只携轻摘要）。
func verdictSummary(v verdict) string {
	switch {
	case v.err != nil:
		return v.err.Error()
	case v.suspended:
		return "已落地未验活（VM/vmagent 缺席：步二/步三证据不可得）——如实挂起，不推进 active、不涂绿"
	default:
		return "三步终判全过（H3 通过）"
	}
}

func runErrText(err error) string {
	if err == nil {
		return "无回执"
	}
	return err.Error()
}

func exitOf(r *sshx.RunResult, err error) int {
	if r != nil {
		return r.ExitCode
	}
	return -1
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

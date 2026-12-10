// reverify.go —— verifying 挂起版本复验入口（真机 §24.4 F4 修复；dispatch_exec 挂起注记
// 「步二/步三全过复验留 WP-07」的落地）：
//
//	背景（内部台账 §24.4 F4）：证据通道瞬时不可得时分片按口径挂起（sliceSuspended、
//	不涂绿——行为正确不改），但版本就此永久停 verifying：同内容 configgen 去重回同一版本
//	（UNIQUE(target_id,content_hash)）、同计划 dispatch 幂等回放旧单（计划哈希回放不动版本状态）、
//	状态机 verifying 只进 active/verify_failed——三者均无法再触发校验。
//
//	本入口语义（对齐任务书与 8.2）：
//	① 只对 verifying 态版本开放（其余态 409 version_state_rejected）；
//	② 复验=对版本全部已落地分片沿用原三步终判逻辑重跑步二/步三证据采集与判定（含原已 verified
//	   分片——激活前证据面整体重证，不用历史结论充数），终判状态只能由平台侧写；证据恢复了才许
//	   沿合法迁移推进 active，不许直接改状态放行；
//	③ 幂等防并发：同版本同时只许一个复验在跑（进程内守卫），重复触发回当前状态（409
//	   reverify_in_flight 携版本现值）；
//	④ 留痕三面：audit_log（config_reverify 触发/结论两条）+ 订单任务事件流（kind=verify，
//	   reverify=true）+ 版本记录（validation_result.reverify_history 只增追加——按键取用的既有
//	   消费方 artifact/validate/edited_inherit 不受影响）；挂起原因随结论入三面。
//
//	判定出口（全部走 model.LegalConfigVersionTransition 合法迁移，repo 层守卫在库）：
//	全部落地分片重证通过且无未动分片 → ActivateConfigVersion（verifying→active，8.2 第 8 条）；
//	任一分片判败 → TransitionConfigVersion（verifying→verify_failed）；证据仍不可得 → 保持
//	verifying（挂起原因留痕，不涂绿）；存在未动分片 → 保持 verifying（active 不许推进——8.2 第 8
//	条「全部分片 verified 才许推进」，未动分片归订单续装入口，灰度序不压缩——8.2.7）。
//
//	诚实边界（如实登记）：复验判败只迁 verify_failed 留痕，不自动建回滚单（回滚语义归既有
//	公开配置回滚入口 POST /api/config-versions/:id/rollback；自动回滚一次的 8.2.6 口径绑定在
//	原下发单执行链，复验链不另起副作用单——避免复验入口隐式触发主机写动作）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// ReverifyInFlightError 同版本复验并发重复触发（③幂等防并发：同时只许一个复验在跑）。
// API 层映射 409 reverify_in_flight，details 携版本当前状态——「重复触发回当前状态」。
type ReverifyInFlightError struct {
	VersionID int64
	Status    string
}

func (e *ReverifyInFlightError) Error() string {
	return fmt.Sprintf("版本 %d 复验已在执行中（当前状态 %s）；同版本同时只许一个复验在跑，重复触发已拒绝——稍后查询版本状态或等本轮复验收口", e.VersionID, e.Status)
}

// ReverifySliceResult 单分片复验结论（出参+留痕共用）。
type ReverifySliceResult struct {
	HostID   int64           `json:"host_id"`
	HostName string          `json:"host_name,omitempty"`
	Landed   bool            `json:"landed"`
	Verdict  string          `json:"verdict"` // verified|suspended|failed|unlanded
	Detail   json.RawMessage `json:"detail,omitempty"`
}

// ReverifyResult 复验结论出参（API data 载体）。
type ReverifyResult struct {
	VersionID     int64                 `json:"version_id"`
	OrderID       int64                 `json:"order_id"`
	Verdict       string                `json:"verdict"`        // verified|suspended|failed|partial_landed
	VersionStatus string                `json:"version_status"` // 复验收口后版本状态（DB 现值重读）
	Slices        []ReverifySliceResult `json:"slices"`
	Note          string                `json:"note,omitempty"`
}

// reverifyHostView 订单 steps 内单主机的分片分类视图（复验目标圈定）。
type reverifyHostView struct {
	hr       *model.HostRun
	landed   bool // write_file 步 succeeded（写盘成功=落地——runDispatchSlice 同一口径）
	verified bool // final_verdict 步 succeeded（三步全过——原单已 verified）
}

// ReverifyVersion verifying 挂起版本复验入口（同步执行：证据查询有界——VM 查询 5s 超时×
// 步二/步三与 module 数，观察窗判定不等待采集周期——挂起版本落地已久，样本窗取「订单起跑
// 时刻为窗下界、回看窗截到观察窗」：effectiveLookback 既有口径天然收敛，未动分片不执行、
// 生效动作不重放、备份/落盘零触碰——本入口只读证据+状态机迁移，禁隐式主机写动作）。
func (e *Engine) ReverifyVersion(ctx context.Context, versionID int64, actor repo.AuditActor) (*ReverifyResult, error) {
	// ③ 同版本单飞守卫（进程内；跨进程残余窗口与订单执行器 active 守卫同口径，如实登记）
	e.mu.Lock()
	if e.stopping {
		e.mu.Unlock()
		return nil, &UserError{Code: "conflict", Msg: "部署引擎停机中，复验拒绝"}
	}
	if e.rvActive == nil {
		e.rvActive = map[int64]bool{}
	}
	if e.rvActive[versionID] {
		e.mu.Unlock()
		st := ""
		if v, err := e.db.GetConfigVersion(versionID); err == nil && v != nil {
			st = v.Status
		}
		return nil, &ReverifyInFlightError{VersionID: versionID, Status: st}
	}
	e.rvActive[versionID] = true
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.rvActive, versionID)
		e.mu.Unlock()
	}()

	// ① 版本状态闸：只对 verifying 开放（其余态拒绝——状态机其余迁移各有其入口，禁横跳）
	ver, err := e.db.GetConfigVersion(versionID)
	if err != nil || ver == nil {
		return nil, &UserError{Code: "not_found", Msg: fmt.Sprintf("配置版本 %d 不存在", versionID)}
	}
	if ver.Status != model.CVStatusVerifying {
		return nil, &UserError{Code: "conflict", Msg: fmt.Sprintf(
			"版本 %d 状态 %s 不可复验（复验入口只对 verifying 挂起态开放；8.2 状态机各态迁移各有其入口，禁横跳）", versionID, ver.Status)}
	}
	if ver.DeployOrderID == nil || *ver.DeployOrderID == 0 {
		return nil, &UserError{Code: "conflict", Msg: fmt.Sprintf(
			"版本 %d 无下发单关联（verifying 迁移由下发单首片落地触发）——复验无从圈定分片", versionID)}
	}
	orderID := *ver.DeployOrderID
	o, err := e.db.GetOrder(orderID)
	if err != nil || o == nil {
		return nil, &UserError{Code: "not_found", Msg: fmt.Sprintf("下发订单 %d 不可读（复验依据缺失）", orderID)}
	}
	var plan model.DispatchTargetPlan
	if err := json.Unmarshal(o.Targets, &plan); err != nil {
		return nil, fmt.Errorf("订单 %d targets 解析失败: %w", orderID, err)
	}
	if plan.OrderType != model.OrderTypeConfigUpdate {
		return nil, &UserError{Code: "conflict", Msg: fmt.Sprintf(
			"订单 %d 类型 %s 非下发单——复验入口只服务 config_update 挂起版本（回滚单收口语义归 11.7）", orderID, plan.OrderType)}
	}
	if plan.ExecMode == model.ExecModeDryRun {
		return nil, &UserError{Code: "conflict", Msg: fmt.Sprintf(
			"订单 %d 为 dry-run 单（未落地，版本不应处 verifying）——复验拒绝", orderID)}
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		return nil, fmt.Errorf("订单 %d steps 解析失败: %w", orderID, err)
	}

	// 分片分类：landed=write_file succeeded（落地）；verified=final_verdict succeeded（原单三步全过）；
	// unlanded=未落地（未动分片/落地前失败——归订单续装入口，非复验对象）
	views := make([]reverifyHostView, 0, len(steps.Hosts))
	sliceByHost := map[int64]*model.DispatchSlice{}
	for i := range plan.Slices {
		sliceByHost[plan.Slices[i].HostID] = &plan.Slices[i]
	}
	unlanded := 0
	for i := range steps.Hosts {
		hr := &steps.Hosts[i]
		w := lastStepOf(hr, model.StageWriteFile)
		fv := lastStepOf(hr, model.StageFinalVerdict)
		v := reverifyHostView{hr: hr,
			landed:   w >= 0 && hr.Steps[w].Status == model.StepSucceeded,
			verified: fv >= 0 && hr.Steps[fv].Status == model.StepSucceeded,
		}
		if !v.landed {
			unlanded++
		}
		views = append(views, v)
	}
	landedN := len(views) - unlanded
	if landedN == 0 {
		return nil, &UserError{Code: "conflict", Msg: fmt.Sprintf(
			"版本 %d 订单 %d 无已落地分片可复验——verifying 迁移由首片落地触发，状态不一致", versionID, orderID)}
	}

	// ② 触发审计（复验已被接受、即将执行——拒绝型触发不落审计，避免刷屏；拒绝结论由 API 响应承载）
	e.recordReverifyAudit(actor, versionID, orderID, "trigger", "accepted", nil,
		fmt.Sprintf("复验触发（landed=%d unlanded=%d）；终判状态只能由平台侧写——复验重跑证据不直接改状态放行", landedN, unlanded))

	// 复验窗口：窗下界=订单起跑时刻（≤各分片生效完成时刻——只会更严不放水：窗内样本全为
	// 生效后样本）；无起跑时刻兜底=触发时刻回看一个观察窗。回看窗由 effectiveLookback 既有
	// 口径截到观察窗（2×最慢周期档，无周期档 180s 兜底）。
	vin0 := e.dispatchVerifyInput(&plan)
	window := observationWindow(vin0.PollSecs, vin0.ModulePollSecs)
	since := time.Now().Add(-time.Duration(window) * time.Second)
	if o.StartedAt != nil && *o.StartedAt > 0 {
		since = time.UnixMilli(*o.StartedAt)
	}

	// ② 逐落地分片重跑步二/步三（沿用原三步终判逻辑 verifySlice：reload 变体=规则组可见性，
	// 非 reload=步二抓取级+步三数据级；D4 空清单挂起闸与 WP-07 期望对账口径全承继）。
	res := &ReverifyResult{VersionID: versionID, OrderID: orderID, Slices: []ReverifySliceResult{}}
	failedAny, suspendedAny := false, false
	for i := range views {
		v := &views[i]
		out := ReverifySliceResult{HostID: v.hr.HostID, HostName: v.hr.HostName, Landed: v.landed}
		switch {
		case !v.landed:
			out.Verdict = "unlanded"
			out.Detail = mustJSON(map[string]string{"note": "未落地分片（未动片/落地前失败）——归订单续装入口，非复验对象（8.2.7 灰度序不压缩）"})
		default:
			sl := sliceByHost[v.hr.HostID]
			if sl == nil {
				out.Verdict = "suspended"
				out.Detail = mustJSON(map[string]string{"note": "分片与计划失配（steps 有而 plan 无）——证据不可得，如实挂起"})
				suspendedAny = true
				break
			}
			vin := vin0
			vin.Since = since
			// ：旗标类分片复验走生效复核（只读通道）；其余分片三步终判不变。
			var verdict verdict
			if isFlagsVerdictCase(&plan, sl, vin) {
				verdict = e.verifyFlagsReverify(ctx, v.hr, &plan, sl)
			} else {
				verdict = e.verifySlice(ctx, &plan, sl, o, vin)
			}
			switch {
			case verdict.err != nil:
				out.Verdict = "failed"
				out.Detail = verdict.detail
				failedAny = true
			case verdict.suspended:
				out.Verdict = "suspended"
				out.Detail = verdict.detail
				suspendedAny = true
			default:
				out.Verdict = "verified"
				out.Detail = verdict.detail
			}
		}
		res.Slices = append(res.Slices, out)
	}

	// 判定出口（合法迁移守卫在库；「不许直接改状态放行」=证据恢复了才许沿状态机推进）
	switch {
	case failedAny:
		res.Verdict = "failed"
		res.Note = "复验判败：verifying→verify_failed（合法迁移）；不自动建回滚单（回滚语义归既有公开配置回滚入口，复验链禁隐式主机写动作）"
		if err := e.db.TransitionConfigVersion(versionID, model.CVStatusVerifying, model.CVStatusVerifyFailed, actor,
			map[string]any{"order_id": orderID, "reverify": true}); err != nil {
			return nil, fmt.Errorf("复验判败迁移 verifying→verify_failed 未落: %w", err)
		}
	case suspendedAny:
		res.Verdict = "suspended"
		res.Note = "证据仍不可得：版本保持 verifying（不推进 active、不涂绿——8.2 第 8 条）；挂起原因随本轮结论留痕（审计/订单事件/版本记录三面），环境恢复后再触发复验"
	case unlanded > 0:
		res.Verdict = "partial_landed"
		res.Note = fmt.Sprintf("已落地分片重证全过，但未动分片 %d 个——active 不许推进（8.2 第 8 条：全部分片 verified 才许推进）；未动分片按灰度序待订单 %d 续装（续装入口，非复验入口）", unlanded, orderID)
	default:
		res.Verdict = "verified"
		res.Note = "复验全过：全部分片（含原 verified 分片整体重证）三步终判通过——active 推进沿合法迁移执行（8.2 第 8 条）"
		if _, err := e.db.ActivateConfigVersion(versionID, actor); err != nil {
			return nil, fmt.Errorf("复验全过 active 推进未落: %w", err)
		}
	}

	// ④ 留痕三面：结论审计 + 订单任务事件 + 版本记录（reverify_history 只增追加）
	vf, err := e.db.GetConfigVersion(versionID)
	if err != nil || vf == nil {
		return nil, fmt.Errorf("复验收口后版本 %d 状态重读失败: %v", versionID, err)
	}
	res.VersionStatus = vf.Status
	e.recordReverifyAudit(actor, versionID, orderID, "result", res.Verdict, res.Slices,
		fmt.Sprintf("复验收口：verdict=%s，版本现值 %s——%s", res.Verdict, res.VersionStatus, res.Note))
	e.taskEvent(orderID, model.TaskEventLog, map[string]any{
		"kind": "verify", "reverify": true, "config_version_id": versionID,
		"verdict": res.Verdict, "version_status": res.VersionStatus,
		"slices": reverifySliceSummary(res.Slices), "note": res.Note,
	})
	hist := map[string]any{
		"at":                   time.Now().UTC().UnixMilli(),
		"actor":                actor.Name,
		"order_id":             orderID,
		"verdict":              res.Verdict,
		"version_status_after": res.VersionStatus,
		"note":                 res.Note,
		"slices":               reverifySliceSummary(res.Slices),
	}
	if err := e.db.AppendReverifyHistory(versionID, hist); err != nil {
		// 留痕面故障不改变判定出口（版本状态机迁移已落）；如实显形不吞
		log.Printf("[dispatch] 版本 %d 复验历史追加失败（判定出口已落，留痕面显形）: %v", versionID, err)
	}
	log.Printf("[dispatch] 版本 %d 复验收口：verdict=%s 状态=%s（订单 %d）", versionID, res.Verdict, res.VersionStatus, orderID)
	return res, nil
}

// recordReverifyAudit config_reverify 审计（触发/结论两条；detail 携分片级结论留证）。
func (e *Engine) recordReverifyAudit(actor repo.AuditActor, versionID, orderID int64, phase, verdict string, slices []ReverifySliceResult, note string) {
	detail := map[string]any{
		"phase": phase, "verdict": verdict, "version_id": versionID, "order_id": orderID, "note": note,
	}
	if slices != nil {
		detail["slices"] = reverifySliceSummary(slices)
	}
	if err := e.db.AppendAudit(repo.AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigReverify,
		TargetType: model.AuditTargetConfigVersion, TargetID: fmt.Sprintf("%d", versionID),
		Detail: mustJSON(detail),
	}); err != nil {
		log.Printf("[dispatch] 版本 %d 复验审计（%s）落库失败: %v", versionID, phase, err)
	}
}

// reverifySliceSummary 留痕用分片摘要（裁 detail 为字符串——禁凭据材料的回执面与任务事件同纪律）。
func reverifySliceSummary(slices []ReverifySliceResult) []map[string]any {
	out := make([]map[string]any, 0, len(slices))
	for _, s := range slices {
		out = append(out, map[string]any{
			"host_id": s.HostID, "host_name": s.HostName, "landed": s.Landed,
			"verdict": s.Verdict, "detail": reverifyDetailText(s.Detail),
		})
	}
	return out
}

// reverifyDetailText 分片 detail → 文本（JSON 单键 detail/纯文本两形态；留痕面可读性）。
func reverifyDetailText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var obj struct {
		Detail string `json:"detail"`
		Note   string `json:"note"`
	}
	if json.Unmarshal(raw, &obj) == nil && (obj.Detail != "" || obj.Note != "") {
		if obj.Detail != "" {
			return obj.Detail
		}
		return obj.Note
	}
	return string(raw)
}

// Package dispatch —— 配置下发校验与门禁层（WP-04 批次二；SPEC 8.2/8.3/8.4/10.3）：
//
//	下发建单前硬拦链——三闸+闸四（gates.go）、五项 P0 校验+抽验（validate.go）、高危四类门禁（gates.go），
//	全过才建单（deploy_orders，order_type=config_update，复用部署订单体系禁第二套——SPEC 10.3）；
//	执行链在 service/deploy 引擎（runDispatchOrder：逐片滚动 + 三步终判 + 判败自动回滚一次）。
//	一期口径：未核 OID 默认拦截（无「知情强制下发」活口）；终判状态只能由平台侧写。
package dispatch

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/sshx"
)

// Deps 装配参数（cmd/server 注入；通道材料与部署引擎同源——hostSem 全局约束对两链同样生效）。
type Deps struct {
	DB         *repo.DB
	MK         *masterkey.Manager
	Pool       *sshx.Pool
	Whitelist  *sshx.SudoWhitelist
	DeployRoot string // 目标机部署根（本机靶机 /opt/mibui-testbed；落盘路径归一化基准）
	// ChanOpen 通道开启注入点（单测 fake 通道；nil=SSH 通道）。
	ChanOpen func(hostID int64) (sshx.Channel, func(), error)
	// Sampler 抽验执行口注入（单测 fake；nil=snmpx 默认直连设备）。
	Sampler Sampler
	// TrialExporterBin 目标机 exporter 二进制的部署约定路径（试加载用目标机实际版本；
	// 空则按部署约定 <deploy_root>/bin/<component_key>/component-binary 解析）。
	TrialExporterBin string
}

// Service 下发校验与建单服务（进程内单例；无状态，通道每次现开）。
type Service struct {
	db      *repo.DB
	mk      *masterkey.Manager
	wl      *sshx.SudoWhitelist
	cfg     Deps
	sampler Sampler // 抽验执行口（单测注入；nil=snmpx 默认）
}

func NewService(deps Deps) *Service {
	if deps.DeployRoot == "" {
		deps.DeployRoot = "/opt/mibui-testbed"
	}
	return &Service{db: deps.DB, mk: deps.MK, wl: deps.Whitelist, cfg: deps, sampler: deps.Sampler}
}

// ExtraSlice 扩展下发分片入参（同组件多实例灰度滚动；主分片=版本所属 target）。
type ExtraSlice struct {
	HostID int64 `json:"host_id"`
}

// DispatchRequest POST /api/config-versions/:id/dispatch 入参（三闸/闸四/高危确认位）。
type DispatchRequest struct {
	ContentHash        string       `json:"content_hash"`         // 闸一：校验针对当前 content_hash，改一字即失效重验
	ExpectedActiveHash string       `json:"expected_active_hash"` // 闸二：乐观锁（目标无 active 时可空）
	Gate4Confirm       bool         `json:"gate4_confirm"`        // 闸四：base 非现行 active 时的差异清单逐项确认
	DeletionConfirm    bool         `json:"deletion_confirm"`     // 高危：删 module/改 module 名/删 auth 二次确认
	ExecMode           string       `json:"exec_mode"`            // dry_run|execute（与部署链同一口径；缺省 execute）
	ExtraSlices        []ExtraSlice `json:"extra_slices,omitempty"`
}

// CheckResult 校验/闸单项回执（出参与订单留档共用）。
type CheckResult struct {
	Code   string `json:"code"`
	Result string `json:"result"` // pass|warn|fail
	Detail string `json:"detail,omitempty"`
}

// DispatchCheckReport 建单前全链校验报告（API 出参；拦截时随错误体回差异清单）。
type DispatchCheckReport struct {
	Checks      []CheckResult           `json:"checks"`
	Diff        *configgen.ModuleDiff   `json:"diff,omitempty"` // 闸四/删 OID 显形清单（active 基准）
	Version     *repo.ConfigVersionMeta `json:"version,omitempty"`
	PlanPreview json.RawMessage         `json:"plan_preview,omitempty"`
}

// Plan 建单主链（闸→校验→高危→建单→版本 dispatched 同事务——FT-3 后者为真事务：
// 登记半途失败建单整体回滚，零 queued 孤儿单）。返回（orderID, 幂等回放?, 报告, error）。
// 拦截语义：可预期的闸/校验拦截返回 *GateError（API 层映射 422/409，报告随 details 回显差异清单）；
// 版本状态机拒绝 dispatched 登记（superseded 等终态重下发）同经 *GateError 映射 409
// version_state_rejected（原普通 error 裸漏 500 dispatch_failed——FT-3 连带偏差）。
func (s *Service) Plan(versionID int64, req *DispatchRequest, actor repo.AuditActor) (int64, bool, *DispatchCheckReport, error) {
	return s.planWithContext(context.Background(), versionID, req, actor)
}

// PlanContext 同 Plan，另透传请求上下文：HTTP 侧传 c.Request.Context()，请求
// 取消/断开时抽验等长操作随之收手；内部链调用走 Plan（Background）。
func (s *Service) PlanContext(ctx context.Context, versionID int64, req *DispatchRequest, actor repo.AuditActor) (int64, bool, *DispatchCheckReport, error) {
	return s.planWithContext(ctx, versionID, req, actor)
}

// memberBuild 单版本建单材料（planWithContext 与 GroupPlan 共用同一条闸/校验链——
// 禁第二套建单逻辑：分组只是把多个成员计划合成一张订单，成员前置与单发逐字一致）。
type memberBuild struct {
	plan      *model.DispatchTargetPlan
	steps     json.RawMessage
	report    *DispatchCheckReport
	ver       *model.ConfigVersion
	diffJSON  json.RawMessage
	deltaJSON json.RawMessage
	replayID  int64 // >0：世系幂等回放既有订单（分组模式拒绝混入——组单必须全员新建）
}

func (s *Service) buildMemberPlan(runCtx context.Context, versionID int64, req *DispatchRequest, actor repo.AuditActor) (*memberBuild, error) {
	report := &DispatchCheckReport{Checks: []CheckResult{}}
	mb := &memberBuild{report: report}

	// ---- 版本与目标读取 ----
	ver, err := s.db.GetConfigVersion(versionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// 假 id 归 404（既定 not_found 语义；R5 复核前 ErrNoRows 裸漏 500 dispatch_failed——
			// ver==nil 分支因 repo 层 ErrNoRows 不映射 (nil,nil) 而不可达）。
			return mb, &GateError{Code: "not_found", HTTP: 404, Message: "配置版本不存在"}
		}
		return mb, err
	}
	if ver == nil {
		return mb, &GateError{Code: "not_found", HTTP: 404, Message: "配置版本不存在"}
	}
	report.Version = &repo.ConfigVersionMeta{ID: ver.ID, VersionNo: ver.VersionNo, Origin: ver.Origin,
		Status: ver.Status, ContentHash: ver.ContentHash}

	// ---- 尝试世系（P0-1 治本，2026-11-27）：版本最新一单若在途/已成→幂等回放
	// 该单（SPEC 10.2.1 本意=同计划不重复执行）；若已终态失败→不许再回放假接受：
	// 版本仍可下发时以新尝试建单（哈希含世系、自然不同）；终态失败版本（rolled_back/
	// verify_failed）经受控复活走新尝试（缺陷 35，2026-11-29——UNIQUE 哈希下同内容
	// 生不出新版本，旧口径 409 是死锁）；其余不可下发状态如实 409。
	// 历史教训：旧链先按 plan_hash 短路回放、后做版本状态登记，失败单被当受理
	// 返回，四品牌包收敛期多次撞锁（缺陷登记「plan_hash 幂等回放锁死」）。
	var supersede *model.DeployOrder
	if ver.DeployOrderID != nil && *ver.DeployOrderID > 0 {
		if lo, lerr := s.db.GetOrder(*ver.DeployOrderID); lerr == nil && lo != nil && lo.OrderType == model.OrderTypeConfigUpdate {
			if replayID, sup := lineageDecision(lo); replayID > 0 {
				report.append(CheckResult{Code: "order_replay", Result: "pass",
					Detail: fmt.Sprintf("版本最新订单 %d 状态 %s——幂等回放该单，不重复建单、不重跑闸（SPEC 10.2.1）", lo.ID, lo.Status)})
				report.PlanPreview = lo.Targets
				mb.replayID = lo.ID
				return mb, nil
			} else if sup != nil {
				supersede = sup
				switch ver.Status {
				case model.CVStatusGenerated, model.CVStatusDraft:
					// 可下发态：直接走下方新尝试建单。
				case model.CVStatusRolledBack, model.CVStatusVerifyFailed, model.CVStatusDispatched:
					// 缺陷 35 受控重试（2026-11-29）：终态版本＋最新订单终态失败＝回滚已收尾、
					// 主机已恢复上一版。UNIQUE(target_id,content_hash) 下同内容永远生不出新版本，
					// 旧口径 409 等于正确内容永久锁死——改为复活 generated 后走新尝试全闸下发
					// （不回放旧失败单、闸一闸二抽验终判全跑，与首发无别）。复活走状态机审计。
					fromStatus := ver.Status
					if terr := s.db.TransitionConfigVersion(ver.ID, fromStatus, model.CVStatusGenerated, actor, map[string]any{
						"retry_of_order": lo.ID,
						"note":           "终态版本受控重试复活：最新订单已终态失败、回滚已收尾——复活 generated 走新尝试全闸下发（缺陷 35）",
					}); terr != nil {
						return mb, terr
					}
					ver.Status = model.CVStatusGenerated
					if report.Version != nil {
						report.Version.Status = model.CVStatusGenerated
					}
					report.append(CheckResult{Code: "version_retry_revive", Result: "pass",
						Detail: fmt.Sprintf("版本 %d 原终态 %s（最新订单 %d 已失败、回滚已收尾）——已复活为 generated，本次按新尝试全闸下发（不回放旧失败单）", ver.ID, fromStatus, lo.ID)})
				case model.CVStatusDispatchFailed:
					//  实证修复（2026-11-30）：dispatch_failed 有两种来源——
					// ①判败自动回滚在途：原单已落地，回滚单收尾后版本自迁
					// rolled_back，此窗口不许抢跑复活（回滚未收尾前主机状态未定）；
					// ②落地前失败收口释放（引擎 runDispatchOrder 落地前失败分支）：
					// 原单一步未落、无回滚单——与终态失败版本同路受控复活。
					// 判别=原单步进有无 write_file/effect succeeded。
					if orderStepsLanded(lo) {
						return mb, &GateError{Code: "version_terminal", HTTP: 409,
							Message: fmt.Sprintf("版本 %d 状态 dispatch_failed 且最新订单 %d 已落地——自动回滚收尾中或双败挂起，不许抢跑重试下发，请先处置版本状态", ver.ID, lo.ID)}
					}
					fromStatus := ver.Status
					if terr := s.db.TransitionConfigVersion(ver.ID, fromStatus, model.CVStatusGenerated, actor, map[string]any{
						"retry_of_order": lo.ID,
						"note":           "落地前失败释放版本受控重试复活：最新订单未落地任何分片、无回滚在途——复活 generated 走新尝试全闸下发",
					}); terr != nil {
						return mb, terr
					}
					ver.Status = model.CVStatusGenerated
					if report.Version != nil {
						report.Version.Status = model.CVStatusGenerated
					}
					report.append(CheckResult{Code: "version_retry_revive", Result: "pass",
						Detail: fmt.Sprintf("版本 %d 原状态 dispatch_failed（最新订单 %d 落地前失败、主机未动）——已复活为 generated，本次按新尝试全闸下发（不回放旧失败单）", ver.ID, lo.ID)})
				default:
					return mb, &GateError{Code: "version_terminal", HTTP: 409,
						Message: fmt.Sprintf("版本 %d 状态 %s 不可下发、最新订单 %d 已失败——同内容不回放旧失败单；终态失败版本（rolled_back/verify_failed）可直接重试下发，其余状态请先处置版本状态", ver.ID, ver.Status, lo.ID)}
				}
				report.append(CheckResult{Code: "order_supersede", Result: "pass",
					Detail: fmt.Sprintf("最新订单 %d 已终态失败——本次以新尝试（attempt %d）建单，取代旧单，不回放", lo.ID, nextAttempt(lo))})
			}
		}
	}
	target, err := s.db.GetConfigTarget(ver.TargetID)
	if err != nil {
		return mb, err
	}
	var ctxInst *model.ComponentInstance // 生效动作/试加载/落盘对象实例（external 载体经归属解析补齐——）
	if target == nil {
		return mb, &GateError{Code: "target_missing", HTTP: 422, Message: "版本所属配置目标不可读"}
	}
	if target.ComponentKey == "" {
		// external_generation_target 载体（ 送达路径修复，2026-11-29）：载体本身不挂
		// 实例行，dispatch 归属从生成时落库的产物元数据解析——artifact.anchor_instance_id
		// （ 生成链的锚实例=生成入参的 collector 实例）。有锚=以该实例为下发目的地
		// 走完全链；无锚（生成时无 collector 实例入参的载体）仍被 no_instance_target 拦截
		// （TASK 验收 4 闸不拆——本修复是补归属解析，不是拆闸）。
		effTarget, inst, gerr := s.resolveExternalCarrierTarget(ver, target)
		if gerr != nil {
			return mb, gerr
		}
		target = effTarget
		ctxInst = inst
	}
	if ctxInst == nil && target.InstanceID != nil {
		// 组件实例载体：下发对象实例一并装入 ctx（试加载的 docker 分支与生效面
		// 都以 ctx.inst 为准——此前只有 external 载体经归属解析填充，普通实例
		// 目标 ctx.inst 恒空、docker 实例被误赶到主机二进制试加载路径：
		// 缺陷 A 的根因， 收编 vmstorage 下发时实证）。
		if inst, ierr := s.db.GetInstanceByID(*target.InstanceID); ierr == nil && inst != nil {
			ctxInst = inst
		}
	}

	// ---- 现行 active（闸二/闸四/diff 基准）----
	activeID, err := s.db.GetActiveVersionID(ver.TargetID)
	if err != nil {
		return mb, err
	}
	var activeMeta *repo.ConfigVersionMeta
	if activeID != 0 {
		if activeMeta, err = s.db.GetConfigVersionMeta(activeID); err != nil {
			return mb, err
		}
	}

	// ---- diff（active 基准；闸四差异清单与 diff_summary 共用此结果）----
	diff, err := s.diffAgainstActive(versionID, activeMeta)
	if err != nil {
		return mb, err
	}
	report.Diff = diff

	// ---- planCtx（闸→校验→建单共用上下文；产物元数据一次解析）----
	ctx := &planCtx{ver: ver, target: target, inst: ctxInst, req: req, report: report, diff: diff, activeMeta: activeMeta, db: s.db, runCtx: runCtx}
	ctx.artifact = loadArtifact(ver)
	ctx.newAuths = ctx.artifact.Auths
	ctx.newModules = ctx.artifact.Modules
	if activeMeta != nil {
		activeFull, err := s.db.GetConfigVersion(activeMeta.ID)
		if err != nil {
			return mb, err
		}
		baseArt := loadArtifact(activeFull)
		ctx.baseAuths = baseArt.Auths
		ctx.baseModules = baseArt.Modules
	}

	// ----  已部署闸（先于三闸：目标没部署时其余校验都无意义）----
	if err := gateInstanceDeployed(ctx); err != nil {
		return mb, err
	}

	// ---- 三闸（8.3）----
	if err := gate1ContentHash(ver, req, report); err != nil {
		return mb, err
	}
	if err := gate2ExpectedActiveHash(activeMeta, req, report); err != nil {
		return mb, err
	}

	// ---- 闸四 + 高危四类门禁（8.4）----
	if err := gate4BaseConfirm(ctx); err != nil {
		return mb, err
	}
	if err := highRiskGates(ctx); err != nil {
		return mb, err
	}

	// ---- 编辑面一致性闸（WP-06：承继元数据的 edited 版本——内容 module/auth 面与元数据逐项对上才放行）----
	if err := editFaceGate(ctx); err != nil {
		return mb, err
	}

	// ---- 五项 P0 校验 + 抽验（8.3；通道实测，试加载禁真抓取语义在其实现内保证）----
	if err := s.runValidations(ctx); err != nil {
		return mb, err
	}

	// ---- 生效矩阵锁定闸（DESIGN §6：verified=0 下发锁定）----
	effect, err := s.effectFor(target)
	if err != nil {
		return mb, err
	}
	if effect == nil {
		return mb, &GateError{Code: "effect_matrix_missing", HTTP: 422,
			Message: fmt.Sprintf("组件 %s×%s 无生效矩阵条目——未核实组件下发锁定（8.5 宁可慢不假装热加载）", target.ComponentKey, "snmp.yml")}
	}
	if effect.Verified == 0 {
		return mb, &GateError{Code: "effect_matrix_locked", HTTP: 422,
			Message: fmt.Sprintf("组件 %s×%s 生效方式 pending_verify（未核实）——下发锁定，核实回填前不许写「热重载」进验收（8.5）",
				target.ComponentKey, effect.ConfigKind)}
	}
	report.append(CheckResult{Code: "effect_matrix", Result: "pass",
		Detail: fmt.Sprintf("生效方式 %s/%s（verified=1，矩阵行 id=%d）", effect.EffectAction, effect.EffectMode, effect.ID)})

	// ---- 建单材料（计划哈希/步骤骨架在此定型；落单由 planWithContext（单发）或
	//      GroupPlan（分组）完成——FT-3 同事务口径在各自的 repo 组合写里保证）----
	plan, steps, err := s.buildPlanAndSteps(ctx, effect, actor)
	if err != nil {
		return mb, err
	}
	if supersede != nil {
		// 世系落进计划本体：哈希随之不同（idempotency_key 随哈希），建单不再撞旧单回放。
		plan.Attempt = nextAttempt(supersede)
		plan.SupersedesOrderID = supersede.ID
	}
	planJSON, _ := json.Marshal(plan)
	report.PlanPreview = planJSON
	diffJSON, _ := json.Marshal(diff)
	deltaJSON, _ := json.Marshal(diff.SampleDelta)
	mb.plan, mb.steps = plan, steps
	mb.ver, mb.diffJSON, mb.deltaJSON = ver, diffJSON, deltaJSON
	return mb, nil
}

// planWithContext 单发建单：成员材料（buildMemberPlan，全闸全校验与分组共用）→
// 建单+版本 dispatched 同事务落库（FT-3 口径不变）。
func (s *Service) planWithContext(runCtx context.Context, versionID int64, req *DispatchRequest, actor repo.AuditActor) (int64, bool, *DispatchCheckReport, error) {
	mb, err := s.buildMemberPlan(runCtx, versionID, req, actor)
	if err != nil {
		return 0, false, mb.report, err
	}
	report := mb.report
	if mb.replayID > 0 {
		return mb.replayID, true, report, nil
	}
	planJSON, _ := json.Marshal(mb.plan)
	sum := sha256.Sum256(planJSON)
	orderID, replay, err := s.db.CreateOrderAndDispatchVersion(versionID, repo.CreateOrderParams{
		OrderType: mb.plan.OrderType, PlanHash: hex.EncodeToString(sum[:]),
		Targets: planJSON, Steps: mb.steps, CreatedBy: actor.ID, Actor: actor,
	}, mb.diffJSON, mb.deltaJSON, actor)
	if err != nil {
		var vse *repo.VersionStateError
		if errors.As(err, &vse) {
			// FT-3 连带偏差：状态机拒绝=请求语义冲突，映射 409（事务已整体回滚——无孤儿单）。
			return 0, false, report, &GateError{Code: "version_state_rejected", HTTP: 409, Message: vse.Error()}
		}
		return 0, false, report, err
	}
	if !replay {
		report.append(CheckResult{Code: "order_created", Result: "pass",
			Detail: fmt.Sprintf("下发订单 %d（幂等键=计划哈希）；建单+版本 dispatched + diff 摘要/期望样本变化同事务落库（半途失败整体回滚——FT-3）", orderID)})
	} else {
		report.append(CheckResult{Code: "order_replay", Result: "pass",
			Detail: fmt.Sprintf("同计划哈希幂等回放既有订单 %d（SPEC 10.2.1 第 4 步）", orderID)})
	}
	return orderID, replay, report, nil
}

// append 追加检查行。
func (r *DispatchCheckReport) append(c CheckResult) { r.Checks = append(r.Checks, c) }

// failAllFailures 报告内是否存在 fail 行。
func (r *DispatchCheckReport) hasFail() bool {
	for _, c := range r.Checks {
		if c.Result == "fail" {
			return true
		}
	}
	return false
}

// GateError 可预期拦截（API 层映射 HTTP；details 随报告回显差异清单）。
type GateError struct {
	Code    string
	HTTP    int
	Message string
	Details []string
}

func (e *GateError) Error() string { return e.Message }

// lineageDecision 依据版本最新 config_update 订单状态决定本次 Plan 走向（纯函数）：
// 在途（queued/running）或已成（succeeded）→回放该单；终态失败（failed）→取代它
// 建新尝试单；其余状态（rollback 等异类）→两者皆不走旧链。
// orderStepsLanded 原单是否已有任一分片真落地（write_file/effect 步 succeeded）。
// dispatch_failed 双来源判别用：判败自动回滚路径的原单必已落地；落地前失败
// 收口释放的原单一步未落（ 实证，2026-11-30）。
func orderStepsLanded(lo *model.DeployOrder) bool {
	var steps model.OrderSteps
	if err := json.Unmarshal(lo.Steps, &steps); err != nil {
		return true // 解析不了按已落地从严（不放行复活）
	}
	for _, h := range steps.Hosts {
		for _, st := range h.Steps {
			if (st.Stage == model.StageWriteFile || st.Stage == model.StageEffect) && st.Status == "succeeded" {
				return true
			}
		}
	}
	return false
}

func lineageDecision(lo *model.DeployOrder) (replayID int64, supersede *model.DeployOrder) {
	switch lo.Status {
	case "queued", "running", "succeeded":
		return lo.ID, nil
	case "failed", "partial_failed":
		// partial_failed：组单联合终判判败（整组已回滚收尾）与单发失败同属终态失败——
		// 其成员版本已 rolled_back，不认 supersede 会使复活分支走不到、版本在
		// markVersionDispatchedTx 处被 409 拒（订单 586 负例复跑实锤）。
		return 0, lo
	}
	return 0, nil
}

// nextAttempt 由被取代订单的计划解析下一次尝试号（首发计划无 attempt 字段=第 1 次）。
func nextAttempt(prev *model.DeployOrder) int {
	var p model.DispatchTargetPlan
	if err := json.Unmarshal(prev.Targets, &p); err == nil && p.Attempt > 0 {
		return p.Attempt + 1
	}
	return 2
}

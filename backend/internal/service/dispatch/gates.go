// gates.go —— 三闸 + 闸四 + 高危四类门禁（SPEC 8.3/8.4；建单前硬拦，禁留活口）。
package dispatch

import (
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// gate1ContentHash 闸一：校验针对当前 content_hash，改一字即失效重验（8.3）。
// gateInstanceDeployed  已部署闸（用户 2026-12-03 亲定）：配置只能下放到已部署
// 该组件的主机——目标实例 status=undeployed（从未部署/已退役）时在校验链最前面拦下，
// 给明确口径，不让请求死在后面的二进制探测等间接闸上（口径不清）。
// ctx.inst 为 nil 的 external 无锚载体由 buildPlanAndSteps 的 no_instance_target 兜底。
func gateInstanceDeployed(ctx *planCtx) error {
	if ctx.inst != nil && ctx.inst.Status == model.InstanceUndeployed {
		return &GateError{Code: "instance_not_deployed", HTTP: 422,
			Message: fmt.Sprintf("目标实例 %d（%s @ 主机 %d）尚未部署（status=undeployed）——配置只能下放到已部署该组件的主机，拦截", ctx.inst.ID, ctx.inst.ComponentKey, ctx.inst.HostID)}
	}
	return nil
}

func gate1ContentHash(ver *model.ConfigVersion, req *DispatchRequest, report *DispatchCheckReport) error {
	if req.ContentHash == "" {
		return &GateError{Code: "gate1_content_hash_required", HTTP: 422,
			Message: "闸一：content_hash 必填（校验针对当前内容哈希，改一字即失效重验——8.3）"}
	}
	if req.ContentHash != ver.ContentHash {
		return &GateError{Code: "gate1_content_hash_mismatch", HTTP: 409,
			Message: "闸一未过：content_hash 与版本现行内容不符（版本可能已重新生成）——重新 diff 后再下发",
			Details: []string{fmt.Sprintf("请求 %s… ≠ 现行 %s…", trunc16(req.ContentHash), trunc16(ver.ContentHash))}}
	}
	report.append(CheckResult{Code: "gate1_content_hash", Result: "pass",
		Detail: "校验针对当前 content_hash（" + trunc16(ver.ContentHash) + "…）"})
	return nil
}

// gate2ExpectedActiveHash 闸二：乐观锁（目标无 active 时跳过——从未下发/未推进）。
func gate2ExpectedActiveHash(active *repo.ConfigVersionMeta, req *DispatchRequest, report *DispatchCheckReport) error {
	if active == nil {
		report.append(CheckResult{Code: "gate2_expected_active_hash", Result: "pass",
			Detail: "目标无现行 active 版本（首次下发），乐观锁空场通过"})
		return nil
	}
	if req.ExpectedActiveHash == "" {
		return &GateError{Code: "gate2_expected_active_hash_required", HTTP: 422,
			Message: fmt.Sprintf("闸二：目标现行 active 为 v%d（hash %s…），expected_active_hash 必填——乐观锁不符拒绝并提示重新 diff（8.3）",
				active.VersionNo, trunc16(active.ContentHash))}
	}
	if req.ExpectedActiveHash != active.ContentHash {
		return &GateError{Code: "gate2_expected_active_hash_mismatch", HTTP: 409,
			Message: "闸二未过：expected_active_hash 与现行 active 不符（active 已被他人推进）——重新 diff 后再下发",
			Details: []string{fmt.Sprintf("请求 %s… ≠ 现行 active(v%d) %s…",
				trunc16(req.ExpectedActiveHash), active.VersionNo, trunc16(active.ContentHash))}}
	}
	report.append(CheckResult{Code: "gate2_expected_active_hash", Result: "pass",
		Detail: fmt.Sprintf("乐观锁与现行 active(v%d) 一致", active.VersionNo)})
	return nil
}

// gate4BaseConfirm 闸四（生成覆盖确认，6.4.4/8.3）：base 非现行 active 时，
// 无逐项确认不建单并返回差异清单（将停采 OID、将变更 auth、受影响设备数）。
func gate4BaseConfirm(ctx *planCtx) error {
	active := ctx.activeMeta
	if active == nil {
		ctx.report.append(CheckResult{Code: "gate4_base_confirm", Result: "pass", Detail: "无现行 active（首次下发），闸四不适用"})
		return nil
	}
	if ctx.ver.BaseVersionID != nil && *ctx.ver.BaseVersionID == active.ID {
		ctx.report.append(CheckResult{Code: "gate4_base_confirm", Result: "pass",
			Detail: fmt.Sprintf("生成基准=现行 active(v%d)，闸四不适用", active.VersionNo)})
		return nil
	}
	if !ctx.req.Gate4Confirm {
		return &GateError{Code: "gate4_confirm_required", HTTP: 422,
			Message: "闸四未过：本版本的生成基准不是现行 active——须逐项确认差异清单后带 gate4_confirm=true 重建单（6.4.4 不锁定不回写，强制显形）",
			Details: gate4DiffLines(ctx)}
	}
	ctx.report.append(CheckResult{Code: "gate4_base_confirm", Result: "pass",
		Detail: fmt.Sprintf("闸四已确认（基准 v%d ≠ active v%d）", ctx.baseVersionNo(), active.VersionNo)})
	return nil
}

// gate4DiffLines 闸四差异清单三件套（将停采 OID / 将变更 auth / 受影响设备数）。
func gate4DiffLines(ctx *planCtx) []string {
	diff := ctx.diff
	lines := []string{fmt.Sprintf("版本 v%d（hash %s…） vs 现行 active v%d（hash %s…）",
		ctx.ver.VersionNo, trunc16(ctx.ver.ContentHash), ctx.activeMeta.VersionNo, trunc16(ctx.activeMeta.ContentHash))}
	if len(diff.StoppedCollection) > 0 {
		lines = append(lines, fmt.Sprintf("将停止采集 OID %d 个（删 OID 显形）:", len(diff.StoppedCollection)))
		for _, so := range diff.StoppedCollection {
			lines = append(lines, fmt.Sprintf("  - %s（module=%s，估算行/台 %d，受影响设备 %d）", so.OID, so.Module, so.EstRows, so.Devices))
		}
	} else {
		lines = append(lines, "将停止采集 OID：无")
	}
	if len(diff.RemovedModules) > 0 {
		lines = append(lines, fmt.Sprintf("将删除 module: %v", diff.RemovedModules))
	}
	lines = append(lines, fmt.Sprintf("将变更 auth: %v", ctx.authChangedNames()))
	lines = append(lines, fmt.Sprintf("受影响设备数: %d；期望样本变化: %s", diff.AffectedDevices, fmtDelta(diff.SampleDelta)))
	return lines
}

func fmtDelta(m map[string]int) string {
	b, _ := json.Marshal(m)
	return string(b)
}

func trunc16(s string) string {
	if len(s) > 16 {
		return s[:16]
	}
	return s
}

// ---- 高危四类门禁（8.4）----

// highRiskGates 四类：凭据类 / 采样周期改动 / 大表开关 / 删 module·改 module 名·删 auth。
func highRiskGates(ctx *planCtx) error {
	// ① 凭据类（auth 定义增删改/社区串/v3 参数）：全量预验 + 强制灰度（8.4）
	added, removed, changed := compareAuths(ctx.baseAuths, ctx.newAuths)
	if len(added)+len(removed)+len(changed) > 0 {
		ctx.credentialFullPreverify = true // 抽验编排升级为全量预验（validate.go 消费）
		ctx.report.append(CheckResult{Code: "highrisk_credential_change", Result: "warn",
			Detail: fmt.Sprintf("凭据类改动（8.4）：auth 新增 %v/删除 %v/变更 %v——抽验升级全量预验（受影响每台实测必有对象）+ 强制灰度（逐片滚动 H3 不压缩）",
				added, removed, changed)})
	}
	// v3 无实测登记产物：禁默认下发（6.1.2.2 一期无活口）
	if pendingV3 := pendingV3Auths(ctx.newAuths); len(pendingV3) > 0 {
		return &GateError{Code: "v3_pending_blocked", HTTP: 422,
			Message: "v3 auth 无逐型号实测登记（[待验证标红] 产物）——禁默认下发（6.1.2.2，一期无活口）",
			Details: pendingV3}
	}

	// ② 采样周期改动：开销账复核 + 档次底线（8.4②）
	if ctx.activeMeta != nil {
		if blocked, detail := intervalGate(ctx); blocked {
			return &GateError{Code: "interval_overhead_blocked", HTTP: 422, Message: detail}
		}
		ctx.report.append(CheckResult{Code: "highrisk_interval", Result: "pass",
			Detail: "采样周期无改动或改动过开销账复核（分档离散集 60/120/300/600；timeout/周期配比随抓取配置链核）"})
	}

	// ③ 大表开关：新增 walk 子树默认拒绝（8.4③/8.3⑤；一期无例外审批通道）
	if name, blocked := ctx.bigTableAdded(); blocked {
		return &GateError{Code: "big_table_blocked", HTTP: 422,
			Message: fmt.Sprintf("新增 walk 子树命中大表黑名单（%s）——默认拒绝（8.4：大表全量拉取是低端设备管理口打满的头号形态，只许拓扑专项低频 600s 量级）", name)}
	}

	// ④ 删 module / 改 module 名 / 删 auth：影响面清单 + 二次确认 + 强制灰度（8.4）
	if len(ctx.diff.RemovedModules) > 0 || len(removed) > 0 {
		if !ctx.req.DeletionConfirm {
			return &GateError{Code: "deletion_confirm_required", HTTP: 422,
				Message: "高危改动（删 module/删 auth）须二次确认：确认将消失的指标清单后带 deletion_confirm=true 重建单（8.4：效果等同一批指标静默消失且不报错）",
				Details: []string{
					fmt.Sprintf("将删除 module: %v（消失指标随 module 清单）", ctx.diff.RemovedModules),
					fmt.Sprintf("将删除 auth: %v（引用设备全部停止认证采集）", removed),
					fmt.Sprintf("受影响设备数: %d", ctx.diff.AffectedDevices),
				}}
		}
		ctx.report.append(CheckResult{Code: "highrisk_deletion_confirm", Result: "warn",
			Detail: "删 module/auth 二次确认已给出（8.4）；强制灰度沿逐片滚动执行（H3 不压缩）"})
	}
	return nil
}

// pendingV3Auths 无实测登记的 v3 auth 清单（[待验证标红] 产物——禁默认下发）。
func pendingV3Auths(auths []AuthMeta) []string {
	out := []string{}
	for _, a := range auths {
		if a.Version == "v3" && a.V3Status == model.V3StatusPending {
			out = append(out, fmt.Sprintf("auth %s（credential %d，无 v3_verifications 登记）", a.Name, a.CredentialID))
		}
	}
	return out
}

// intervalGate 采样周期改动门禁：底线（任何对象不许快于 60s——6.3.4）+ 分档离散集复核（8.4②）。
func intervalGate(ctx *planCtx) (bool, string) {
	baseInt := map[string]int{}
	for _, m := range ctx.baseModules {
		baseInt[m.Name] = m.IntervalSec
	}
	for _, m := range ctx.newModules {
		old, had := baseInt[m.Name]
		if !had || old == m.IntervalSec {
			continue
		}
		if m.IntervalSec < 60 {
			return true, fmt.Sprintf("module %s 采样周期 %ds < 60s 底线（6.3.4：任何对象不许快于 60s）——拦截", m.Name, m.IntervalSec)
		}
		if m.IntervalSec < old && !allowedInterval(m.IntervalSec) {
			return true, fmt.Sprintf("module %s 采样周期 %d→%ds 不在分档离散集 {60,120,300,600}（8.4②：提频必须过开销账复核并落分档；timeout/周期配比随抓取配置链）——拦截",
				m.Name, old, m.IntervalSec)
		}
	}
	return false, ""
}

func allowedInterval(sec int) bool {
	switch sec {
	case 60, 120, 300, 600:
		return true
	}
	return false
}

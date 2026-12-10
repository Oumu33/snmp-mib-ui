// plan.go —— 下发订单构建（SPEC 10.3：与部署共用 deploy_orders 体系禁第二套；粒度定版点 3：
// 版本/diff 以 module 为粒度，下发与回滚以整文件为粒度）。步骤骨架复用 OrderSteps 载体
// （词表见 model 下发专用阶段）；执行归 service/deploy 引擎（逐片滚动 + 三步终判）。
package dispatch

import (
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
)

// buildPlanAndSteps 计划载体 + 步骤骨架（闸与校验全过后的建单材料）。
// 路径归一化（DESIGN §3.5：相对路径在目标机解析会错位——已知坑）：绝对路径按原值；
// 相对路径（生成链按文件名登记，如 snmp.yml）按部署约定归一为 <deploy_root>/etc/<component_key>/config
// （与部署引擎部署期配置落盘同一约定——实例 unit 加载的就是该文件）。
func (s *Service) buildPlanAndSteps(ctx *planCtx, effect *model.EffectMatrixRow, actor repo.AuditActor) (*model.DispatchTargetPlan, json.RawMessage, error) {
	if ctx.target.InstanceID == nil {
		return nil, nil, &GateError{Code: "no_instance_target", HTTP: 422,
			Message: "目标无实例载体（external_generation_target）——本批下发链按实例组件分派，无实例目标拦截（TASK 验收 4）"}
	}
	inst, err := s.db.GetInstanceByID(*ctx.target.InstanceID)
	if err != nil || inst == nil {
		return nil, nil, &GateError{Code: "instance_missing", HTTP: 422, Message: "目标实例不可读"}
	}
	//  已部署闸（用户 2026-12-03 亲定）：配置只能下放到已部署该组件的主机——
	// 目标实例 status=undeployed（从未部署/已退役）时拦截，防生成后退役再下发的漏网。
	if inst.Status == model.InstanceUndeployed {
		return nil, nil, &GateError{Code: "instance_not_deployed", HTTP: 422,
			Message: fmt.Sprintf("目标实例 %d（%s @ 主机 %d）尚未部署（status=undeployed）——配置只能下放到已部署该组件的主机，拦截", inst.ID, inst.ComponentKey, inst.HostID)}
	}

	primary := model.DispatchSlice{
		HostID:        inst.HostID,
		InstanceID:    &inst.ID,
		InstanceName:  inst.Name,
		FilePath:      s.sliceFilePath(ctx.target, ctx.inst),
		UnitName:      unitNameOf(*inst),
		ContainerName: inst.ContainerName, // docker 通道实例非空——生效动作走容器重启
	}
	if primary.UnitName == "" {
		return nil, nil, &GateError{Code: "unit_missing", HTTP: 422,
			Message: "实例无 unit_name（生效动作对象缺失）——按生效矩阵重启无对象，拦截"}
	}

	plan := &model.DispatchTargetPlan{
		OrderType:             model.OrderTypeConfigUpdate,
		ExecMode:              execModeOf(ctx.req),
		ConfigVersionID:       ctx.ver.ID,
		TargetID:              ctx.target.ID,
		ComponentKey:          ctx.target.ComponentKey,
		ComponentID:           inst.ComponentID,
		Carrier:               ctx.target.Carrier,
		CredentialBearing:     ctx.artifact.CredentialBearing || strings.Contains(ctx.ver.Content, "cred://"),
		ContentHash:           ctx.ver.ContentHash,
		Effect:                model.EffectActionPlan{ConfigKind: effect.ConfigKind, EffectAction: effect.EffectAction, EffectMode: effect.EffectMode, EffectSignal: effect.EffectSignal, Verified: effect.Verified},
		RollbackBaseVersionID: 0,
		ExpectedSampleDelta:   mustJSONRaw(ctx.diff.SampleDelta),
		Slices:                []model.DispatchSlice{primary},
	}
	if ctx.activeMeta != nil {
		plan.RollbackBaseVersionID = ctx.activeMeta.ID
	}
	// 扩展分片（灰度滚动序由执行引擎保证：上一片 verified 才动下一片——8.2.4/8.2.7）
	for _, ex := range ctx.req.ExtraSlices {
		slice, err := s.sliceForHost(ex.HostID, inst.ComponentID, ctx.target, ctx.inst)
		if err != nil {
			return nil, nil, err
		}
		plan.Slices = append(plan.Slices, *slice)
	}
	plan.Notes = append(plan.Notes,
		"粒度定版点 3：下发与回滚以整文件为粒度（module 粒度只在生成与 diff）",
		"回滚目标=建单时点 active 版本 id "+fmt.Sprint(plan.RollbackBaseVersionID)+"（判败自动回滚一次——8.2.6）")

	steps := BuildDispatchSteps(plan)
	return plan, steps, nil
}

// sliceForHost 扩展分片解析（同组件在该主机的实例；无实例=无生效对象，拦截）。
func (s *Service) sliceForHost(hostID, componentID int64, target *model.ConfigTarget, primary *model.ComponentInstance) (*model.DispatchSlice, error) {
	insts, err := s.db.ListInstancesOfHost(hostID)
	if err != nil {
		return nil, err
	}
	for _, inst := range insts {
		if inst.ComponentID != componentID {
			continue
		}
		// ：扩展分片同样只落已部署实例——undeployed 占位行不算「有实例」。
		if inst.Status == model.InstanceUndeployed {
			continue
		}
		return &model.DispatchSlice{
			HostID:        hostID,
			InstanceID:    &inst.ID,
			InstanceName:  inst.Name,
			FilePath:      s.sliceFilePath(target, primary),
			UnitName:      unitNameOf(inst),
			ContainerName: inst.ContainerName,
		}, nil
	}
	return nil, &GateError{Code: "extra_slice_no_instance", HTTP: 422,
		Message: fmt.Sprintf("扩展分片主机 %d 无组件 %s 实例——无生效对象，拦截（灰度分片必须落在已部署实例上）", hostID, target.ComponentKey)}
}

// sliceFilePath 分片落盘路径（主分片/扩展分片同一派生）：
// 缺省=NormalizeDeployPath 归一化；categraf external 载体=插件主机路径
// <deploy_root>/etc/categraf/<插件相对路径>——与 docker 通道 config.toml 落盘同根，
// 容器侧目录挂载映射到 /etc/categraf/conf/<插件相对路径>（加载口径一致）。
// primary=主分片实例（external 载体归属解析实例；nil=非 external 链）。
func (s *Service) sliceFilePath(target *model.ConfigTarget, primary *model.ComponentInstance) string {
	if target.Carrier == model.ConfigTargetCarrierExternal && target.ComponentKey == "categraf" && primary != nil {
		return configgen.CategrafPluginHostPath(s.cfg.DeployRoot, target.FilePath)
	}
	return s.normalizePath(target.FilePath, target.ComponentKey)
}

// normalizePath 落盘路径归一化（绝对=原值；相对=<deploy_root>/etc/<key>/<登记基名>）。
// 真机实测发现即修：原实现把相对登记名一律折叠为 …/config——vmalert 的 rules.yml
// （config_targets.file_path 生成链登记名）被改写为不存在的 …/etc/vmalert/config，
// 备份步存在性探测即判败。登记名即目标机文件名（单元 ExecStart 消费同名文件）；
// 只取基名（禁路径穿越）；空/异常名回落旧约定 …/config（snmp-exporter 历史形态兼容）。
func (s *Service) normalizePath(p, componentKey string) string {
	return NormalizeDeployPath(s.cfg.DeployRoot, p, componentKey)
}

// NormalizeDeployPath 落盘路径归一化（包级导出：WP-06 漂移对账/收编链对同一目标算同一主机路径——
// 禁两套归一化实现造成哈希对账错位）。
func NormalizeDeployPath(deployRoot, p, componentKey string) string {
	if strings.HasPrefix(p, "/") {
		return p
	}
	base := path.Base(strings.TrimSpace(p))
	if base == "" || base == "." || base == "/" || base == ".." {
		return fmt.Sprintf("%s/etc/%s/config", deployRoot, componentKey)
	}
	return fmt.Sprintf("%s/etc/%s/%s", deployRoot, componentKey, base)
}

func unitNameOf(inst model.ComponentInstance) string {
	if inst.UnitName != "" {
		return inst.UnitName
	}
	return ""
}

func execModeOf(req *DispatchRequest) string {
	if req.ExecMode == model.ExecModeDryRun {
		return model.ExecModeDryRun
	}
	return model.ExecModeExec
}

// BuildDispatchSteps 每分片步骤骨架（全 pending；执行引擎逐片推进——滚动序=分片数组序）：
// gate_precheck（闸三执行前复核）→ backup（最近 5 份）→ write_file（cred:// 回填 0600 + 临时文件 + 原子 rename）
// → effect（生效矩阵动作）→ final_verdict（三步终判标记步——平台侧写，8.2 第 1 条）。
func BuildDispatchSteps(plan *model.DispatchTargetPlan) json.RawMessage {
	out := model.OrderSteps{Hosts: []model.HostRun{}}
	for i, sl := range plan.Slices {
		hr := model.HostRun{HostID: sl.HostID, SliceIndex: i, MgmtIP: sl.MgmtIP, Status: model.HostRunPending, Steps: []model.OrderStep{}}
		seq := int64(1)
		step := func(stage, action string) {
			hr.Steps = append(hr.Steps, model.OrderStep{Seq: seq, Stage: stage, Action: action, Status: model.StepPending})
			seq++
		}
		step(model.StageGatePrecheck, "gate_precheck_channel")
		step(model.StageBackup, "backup_current_file")
		step(model.StageWriteFile, "materialize_atomic")
		step(model.StageEffect, "apply_effect_"+plan.Effect.EffectMode)
		step(model.StageFinalVerdict, "three_step_verdict")
		out.Hosts = append(out.Hosts, hr)
	}
	b, _ := json.Marshal(out)
	return b
}

// BuildGroupDispatchSteps 分组订单步骤骨架：与 BuildDispatchSteps 同构，唯生效步
// 动作名按各分片自己的生效矩阵（成员组件不同、effect_mode 可不同）。
func BuildGroupDispatchSteps(plan *model.DispatchTargetPlan) json.RawMessage {
	out := model.OrderSteps{Hosts: []model.HostRun{}}
	for i, sl := range plan.Slices {
		hr := model.HostRun{HostID: sl.HostID, SliceIndex: i, MgmtIP: sl.MgmtIP, Status: model.HostRunPending, Steps: []model.OrderStep{}}
		effectMode := plan.Effect.EffectMode
		if sl.Effect != nil && sl.Effect.EffectMode != "" {
			effectMode = sl.Effect.EffectMode
		}
		seq := int64(1)
		step := func(stage, action string) {
			hr.Steps = append(hr.Steps, model.OrderStep{Seq: seq, Stage: stage, Action: action, Status: model.StepPending})
			seq++
		}
		step(model.StageGatePrecheck, "gate_precheck_channel")
		step(model.StageBackup, "backup_current_file")
		step(model.StageWriteFile, "materialize_atomic")
		step(model.StageEffect, "apply_effect_"+effectMode)
		step(model.StageFinalVerdict, "three_step_verdict")
		out.Hosts = append(out.Hosts, hr)
	}
	b, _ := json.Marshal(out)
	return b
}

func mustJSONRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

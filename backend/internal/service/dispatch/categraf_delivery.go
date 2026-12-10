// categraf_delivery.go —— external 载体下发归属解析与落盘/生效派生（，2026-11-29）。
//
// 根因（专线上证 2026-11-29 执行段）：configgen 为 categraf 生成的 input.snmp/snmp.toml
// 版本（external_generation_target 载体）生成✓/validate✓，但 dispatch 全链无实例可分派——
// 闸门按 target.ComponentKey=="" 一刀拦截（TASK 验收 4），而生成链的 collector 实例归属
// 信息（锚实例）在生成时已落 artifact.anchor_instance_id，只是 dispatch 从未消费。
//
// 本文件补「归属解析」：有锚版本 → 有效目标=锚实例（组件键/主机/实例行齐备）走完全链；
// 无锚版本 → 保持 no_instance_target 拦截（TASK 验收 4 闸不拆，禁运行时按设备反查凑数）。
package dispatch

import (
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/configgen"
)

// artifactOf 版本产物元数据原文（validation_result.artifact——生成链落库口径；
// dispatch.loadArtifact 的原文形态，供锚读取等窄字段解析复用）。
func artifactOf(v *model.ConfigVersion) json.RawMessage {
	if v == nil || len(v.ValidationResult) == 0 {
		return nil
	}
	var vr struct {
		Artifact json.RawMessage `json:"artifact"`
	}
	if json.Unmarshal(v.ValidationResult, &vr) == nil {
		return vr.Artifact
	}
	return nil
}

// resolveExternalCarrierTarget external 载体版本归属解析（Plan 闸位消费）：
//  1. 读版本 artifact.anchor_instance_id——无锚=保持无实例目标拦截（守卫不拆）；
//  2. 锚实例必须真实存在且属 categraf 组件（external 载体登记面只产 categraf 插件配置；
//     非categraf 锚=数据异常，如实拦截不静默改派）；
//  3. 返回有效目标视图（实例/组件键/主机补齐，target.ID/carrier 保持原值——active 指针
//     推进、diff 基准、回滚基准仍锚定原 external 载体目标）与实例行。
func (s *Service) resolveExternalCarrierTarget(ver *model.ConfigVersion, target *model.ConfigTarget) (*model.ConfigTarget, *model.ComponentInstance, error) {
	if target.Carrier != model.ConfigTargetCarrierExternal {
		// 非 external 载体的无组件键目标（理论上不存在）：保持原拦截口径。
		return nil, nil, &GateError{Code: "no_instance_target", HTTP: 422,
			Message: "目标无组件实例归属——无实例目标拦截下发（TASK 验收 4）"}
	}
	anchorID := configgen.VersionAnchorInstanceID(artifactOf(ver))
	if anchorID <= 0 {
		return nil, nil, &GateError{Code: "no_instance_target", HTTP: 422,
			Message: "目标无组件实例归属（external_generation_target 载体无实例；版本产物元数据无生成锚 anchor_instance_id——生成时无 collector 实例入参）——无实例目标拦截下发（TASK 验收 4）"}
	}
	inst, err := s.db.GetInstanceByID(anchorID)
	if err != nil || inst == nil {
		return nil, nil, &GateError{Code: "instance_missing", HTTP: 422,
			Message: fmt.Sprintf("归属解析失败：生成锚实例 %d 不可读（实例已退役/悬空引用）——归属必须是生成时落库的锚实例，禁运行时改派", anchorID)}
	}
	comp, err := s.db.GetComponentByKey("categraf")
	if err != nil {
		return nil, nil, err
	}
	if comp == nil || inst.ComponentID != comp.ID {
		return nil, nil, &GateError{Code: "carrier_component_mismatch", HTTP: 422,
			Message: fmt.Sprintf("归属解析失败：生成锚实例 %d 组件非 categraf（external 载体登记面只产 categraf 插件配置）——归属数据异常，拦截不静默改派", anchorID)}
	}
	eff := *target // 浅拷贝：仅补归属面，ID/carrier/file_path 原值不动
	eff.InstanceID = &inst.ID
	eff.InstanceName = inst.Name
	eff.ComponentKey = comp.Key
	eff.HostID = inst.HostID
	return &eff, inst, nil
}

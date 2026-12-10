// steps.go —— 步骤序列构建（SPEC 10.2.3：每台主机每组件的执行步骤序列）。
// 步骤骨架在建单时落 steps JSON（全 pending），引擎逐台执行时做状态迁移。
// stage 六阶段标记随 SPEC 10.2.3 原文（预检→拉取/载入镜像→渲染配置→起停容器→健康检查→数据验证）。
package deploy

import (
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// BuildOrderSteps 构建每台主机的步骤骨架（预检一步 + 每组件执行段；全 pending）。
// 组件按拓扑序（deps 先行）；骨架按订单类型：
//   - install（既有口径零回归）：产物核验/投递（docker 通道=镜像按锁定摘要拉取核验）
//     → 部署期配置落盘 → 服务启动 → 健康检查 → 数据验证。
//   - upgrade（生命周期线 2026-11-01 返工书 4）：旧版二进制备份（恢复锚点）→ 停旧版 →
//     投递新版二进制 → 服务启动 → 三步终判（start_stop=进程在 / health_check=探活过 /
//     data_verify=数据面按组件性质抽验）；判败恢复走引擎内恢复（不经回滚端点），
//     回执并入失败步骤与事件流，不落独立步骤。
//   - uninstall（同线）：停服务 → disable+删 mibui-*.service 单元 → 删平台托管目录
//     （数据目录默认保留，purge_data 口径随单明示）。
//
// modeFor 逐组件通道模式（nil=全 systemd；混合部署线 2026-11-01）——docker 通道组件的
// image_fetch/start_stop 动作名随通道显形（回执可读），render_config/health_check 动作名两通道
// 同名（同口径判定，向导落盘对账逻辑复用）。生命周期单本批只点亮 systemd 通道（建单闸拦截 docker）。
func BuildOrderSteps(orderType string, resolved []string, hosts []model.Host, modeFor func(string) string) model.OrderSteps {
	out := model.OrderSteps{Hosts: []model.HostRun{}}
	for _, h := range hosts {
		hr := model.HostRun{
			HostID: h.ID, HostName: h.Name, MgmtIP: h.MgmtIP,
			Status: model.HostRunPending, Steps: []model.OrderStep{},
		}
		seq := int64(1)
		hr.Steps = append(hr.Steps, model.OrderStep{
			Seq: seq, Stage: model.StagePreflight, Action: "preflight",
			Status: model.StepPending,
		})
		seq++
		for _, key := range resolved {
			for _, s := range componentStepTemplates(orderType, key, seq, modeFor) {
				hr.Steps = append(hr.Steps, s)
				seq++
			}
		}
		out.Hosts = append(out.Hosts, hr)
	}
	return out
}

// componentStepTemplates 单组件执行段模板（stage/动作语义定版点见 TASK 定版点 2/4/6）。
// install（既有口径零回归）：五步；docker 通道 image_fetch=image_pull_and_verify、
// start_stop=docker_compose_up。upgrade：备份→停旧→换二进制→起新→终判三步（共 7 步含预检外段）。
// uninstall：停服务→删单元→清文件（3 步）。
func componentStepTemplates(orderType, key string, startSeq int64, modeFor func(string) string) []model.OrderStep {
	switch orderType {
	case model.OrderTypeUpgrade:
		return []model.OrderStep{
			{Seq: startSeq, ComponentKey: key, Stage: model.StageBinaryBackup, Action: "backup_old_binary",
				Status: model.StepPending},
			{Seq: startSeq + 1, ComponentKey: key, Stage: model.StageServiceStop, Action: "service_stop_old",
				Status: model.StepPending},
			{Seq: startSeq + 2, ComponentKey: key, Stage: model.StageBinarySwap, Action: "artifact_verify_and_deliver",
				Status: model.StepPending},
			{Seq: startSeq + 3, ComponentKey: key, Stage: model.StageStartStop, Action: "service_start",
				Status: model.StepPending},
			{Seq: startSeq + 4, ComponentKey: key, Stage: model.StageHealthCheck, Action: "health_probe",
				Status: model.StepPending},
			{Seq: startSeq + 5, ComponentKey: key, Stage: model.StageDataVerify, Action: "data_plane_sample",
				Status: model.StepPending},
		}
	case model.OrderTypeUninstall:
		// 件4：docker 通道实例卸载——停服=docker compose down，删单元位=删 compose 文件（动作名随通道显形）
		stopAction, unitAction := "service_stop", "disable_and_remove_unit"
		if modeFor != nil && modeFor(key) == model.DeployModeDocker {
			stopAction, unitAction = "docker_compose_down", "remove_compose_file"
		}
		return []model.OrderStep{
			{Seq: startSeq, ComponentKey: key, Stage: model.StageServiceStop, Action: stopAction,
				Status: model.StepPending},
			{Seq: startSeq + 1, ComponentKey: key, Stage: model.StageUnitRemove, Action: unitAction,
				Status: model.StepPending},
			{Seq: startSeq + 2, ComponentKey: key, Stage: model.StageFileClean, Action: "remove_managed_files",
				Status: model.StepPending},
		}
	}
	imageAction := "artifact_verify_and_deliver"
	startAction := "service_start"
	if modeFor != nil && modeFor(key) == model.DeployModeDocker {
		imageAction = "image_pull_and_verify"
		startAction = "docker_compose_up"
	}
	return []model.OrderStep{
		{Seq: startSeq, ComponentKey: key, Stage: model.StageImageFetch, Action: imageAction,
			Status: model.StepPending},
		{Seq: startSeq + 1, ComponentKey: key, Stage: model.StageRenderConfig, Action: "deploy_time_config",
			Status: model.StepPending},
		{Seq: startSeq + 2, ComponentKey: key, Stage: model.StageStartStop, Action: startAction,
			Status: model.StepPending},
		{Seq: startSeq + 3, ComponentKey: key, Stage: model.StageHealthCheck, Action: "health_probe",
			Status: model.StepPending},
		{Seq: startSeq + 4, ComponentKey: key, Stage: model.StageDataVerify, Action: "data_plane_verify",
			Status: model.StepPending},
	}
}

// stepFailureClass 步骤 → 失败五分类映射（SPEC 10.2.3 回执必须带类别）。
// 注：SPEC 五分类表无「渲染配置失败」类——部署期配置落盘失败折叠进 container_start_failed
// （无配置无法启动），精确原因随 Error 文本；此解释性映射已在 PROGRESS 登记。
// 生命周期线（返工书 4）：binary_backup/binary_swap 归产物获取类（可重试口径与投递一致）；
// service_stop/unit_remove/file_clean 归启动失败类（起停面失败，精确原因随 Error 文本）。
func stepFailureClass(stage string) string {
	switch stage {
	case model.StagePreflight:
		return model.FailEnvPreflight
	case model.StageImageFetch, model.StageBinaryBackup, model.StageBinarySwap:
		return model.FailImageFetch
	case model.StageStartStop, model.StageRenderConfig, model.StageServiceStop, model.StageUnitRemove, model.StageFileClean:
		return model.FailStart
	case model.StageOrphanReclaim:
		// ZV392 缺口3：回收失败归启动失败类（起停面动作；精确原因随 Error 文本）
		return model.FailStart
	case model.StageHealthCheck:
		return model.FailHealthCheck
	case model.StageDataVerify:
		return model.FailDataVerify
	}
	return ""
}

// retryableClass 可重试失败（SPEC 10.2.4：镜像获取、临时网络错误按 5s→15s→45s 三档退避；
// 不可重试失败——预检、校验、版本冲突——不重试直接停）。生命周期线：旧版备份/新版投递
// 与产物投递同口径可重试；停服/删单元/清文件不可重试。
func retryableClass(stage string) bool {
	return stage == model.StageImageFetch || stage == model.StageBinaryBackup || stage == model.StageBinarySwap
}

var _ = fmt.Sprintf

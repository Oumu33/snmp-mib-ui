// lifecycle.go —— 部署生命周期线建单闸与执行辅助（2026-11-01 返工书 4；生产门 P0-2/P0-1 部署侧）：
//
//	upgrade：选已有实例 → 选目标锁版（component_versions 未落库拦截并注明原因）→ 停旧版 →
//	换二进制 → 起新版 → 三步终判（进程在/探活过/数据面按组件性质抽验）；判败自动恢复旧版
//	二进制并留痕（引擎内即时恢复）；恢复未达成时自动建件2整单回滚单（order_rollback.go）。
//	uninstall：停服务 → disable 并删 mibui-*.service 单元 → 删平台托管目录；数据目录默认保留
//	并随单明示，显式携 purge_data 才删（前端二次确认后传入）。
//	config_update 不在本文件——建单路由复用既有 dispatch 配置下发链（service/dispatch），
//	禁第二套下发实现（SPEC 10.3）。升级单只点亮 systemd 通道（docker 通道实例拦截并注明）；
//	卸载单件4（2026-11-25）起两通道都点亮：docker 实例=docker compose down + 删 compose 文件目录。
package deploy

import (
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// LifecycleOrderKeys 生命周期单的计划键集：只含请求组件（拓扑序保持），不自动补依赖——
// 升级/卸载的对象是既有实例，install 的 depends_on 自动补齐语义在此不适用（依赖缺失由
// 实例在场闸如实拦截，不静默改为装依赖）。
func LifecycleOrderKeys(resolved *ResolvedPlan, requested []string) []string {
	req := map[string]bool{}
	for _, k := range requested {
		req[k] = true
	}
	out := make([]string, 0, len(requested))
	for _, k := range resolved.OrderKeys {
		if req[k] {
			out = append(out, k)
		}
	}
	return out
}

// ValidateUpgradePlan 升级单建单闸（逐请求组件 × 逐主机）：
//   - 版本钉定必填：未钉版 → 分因拦截——组件版本库空集=「版本未落库」（先走版本对照入库
//     VS-3，无锁版不许升级）；有库未选=「未选目标版本」。
//   - 所钉版本必须锁定（digest_pending=0 且制品摘要非空）——错版上机闸的建单侧。
//   - 既有实例在场：升级对象必须是已部署实例（新装走 install）。行在而 status=undeployed
//     （卸载回写置态保留行）同样拦 no_instance——行存在≠已部署，闸内按状态判定
//     （lifecycle 缺口清单 B1：原实现只查行存在，undeployed 行 201 建单成功，执行面
//     缺锚点拒盲升级才兜底；闸意图在建单侧收口）。
//   - 通道：本批升级只 systemd（docker 通道实例拦截并注明；compose 升级口径随后续批次）。
//   - 同版拦截：实例登记版本与目标版本相同 → 422（升级必须换版；重装走 uninstall→install）。
func ValidateUpgradePlan(db *repo.DB, requested []string, hosts []model.Host, resolved *ResolvedPlan) error {
	for _, key := range requested {
		comp, ok := resolved.Components[key]
		if !ok {
			return &UserError{Code: "unknown_component", Msg: "组件不在注册表: " + key}
		}
		pin, pinned := resolved.Versions[key]
		if !pinned {
			has, err := db.HasAnyVersion(comp.ID)
			if err != nil {
				return err
			}
			if !has {
				return &UserError{Code: "version_not_landed",
					Msg: fmt.Sprintf("组件 %s 版本未落库（component_versions 空集）——先经版本对照入库（VS-3：版本号+官方来源+sha256 三元组）再升级，无锁版不许上机", key)}
			}
			return &UserError{Code: "version_required",
				Msg: fmt.Sprintf("组件 %s 升级必须钉定目标锁定版本（versions.%s=component_versions.id）——升级无目标版即盲替，拦截", key, key)}
		}
		if pin.DigestPending == 1 || pin.ImageDigest == "" {
			return &UserError{Code: "version_not_locked",
				Msg: fmt.Sprintf("组件 %s 所选版本 %s 未锁定制品摘要（digest_pending 或 sha256 空）——先补锁再升级（无锁版不许上机）", key, pin.Version)}
		}
		for _, h := range hosts {
			inst, err := db.InstanceForDeployCheck(comp.ID, h.ID)
			if err != nil {
				return err
			}
			if inst == nil {
				return &UserError{Code: "no_instance",
					Msg: fmt.Sprintf("组件 %s 在主机 %s 无既有实例——升级对象必须是已部署实例（新装走 install 单）", key, h.Name)}
			}
			// 行在而未部署（卸载回写置态保留行）≠已部署实例——B1 收口：登记语义
			// 「升级对象必须是已部署实例」按实例状态判定，不只看行存在。
			if inst.Status == model.InstanceUndeployed {
				return &UserError{Code: "no_instance",
					Msg: fmt.Sprintf("组件 %s 在主机 %s 实例已登记卸载（status=undeployed）——升级对象必须是已部署实例（重装走 install 单）", key, h.Name)}
			}
			// ：docker 通道升级已点亮（锚点=现行镜像、换版=拉新镜像＋
			// compose 按目标钉版重渲＋重建、判败按锚点恢复），不再拦截。
			if inst.ExpectedVersion != "" && inst.ExpectedVersion == pin.Version {
				return &UserError{Code: "version_unchanged",
					Msg: fmt.Sprintf("组件 %s 在主机 %s 目标版本 %s 与实例当前登记版本相同——升级必须换版（重装请走 uninstall→install 或 install 重跑）", key, h.Name, pin.Version)}
			}
		}
	}
	return nil
}

// ValidateUninstallPlan 卸载单建单闸（逐请求组件 × 逐主机）：
//   - 既有实例在场（卸载对象=已部署实例）。同源特性登记（lifecycle 缺口清单 B1）：
//     行在而 status=undeployed 时此处放行=合法对账态——卸载回写置态保留行，重复卸载到达
//     同口径（停服未跑/单元缺席均如实注记、托管目录幂等清），无害，登记不改行为。
//   - 通道：件4（2026-11-25）点亮 docker 通道卸载（docker compose down + 删 compose 文件），
//     通道按实例登记判（container_name 非空=docker）；同一组件跨主机通道不一致由 UninstallChannelModes 拦截。
func ValidateUninstallPlan(db *repo.DB, requested []string, hosts []model.Host, resolved *ResolvedPlan) error {
	_, err := UninstallChannelModes(db, requested, hosts, resolved)
	return err
}

// UninstallChannelModes 卸载单逐组件通道（件4）：按既有实例登记判通道——container_name 非空=docker，
// 否则 systemd；返回 docker 组件的 DeployModes 覆盖（key→docker，systemd 不入 map=既有口径零回归）。
// 无实例 → no_instance；同一组件在本单多台主机上通道不一致 → lifecycle_channel_mixed（拆单分别卸载）。
func UninstallChannelModes(db *repo.DB, requested []string, hosts []model.Host, resolved *ResolvedPlan) (map[string]string, error) {
	modes := map[string]string{}
	for _, key := range requested {
		comp, ok := resolved.Components[key]
		if !ok {
			return nil, &UserError{Code: "unknown_component", Msg: "组件不在注册表: " + key}
		}
		channel := ""
		for _, h := range hosts {
			inst, err := db.InstanceForDeployCheck(comp.ID, h.ID)
			if err != nil {
				return nil, err
			}
			if inst == nil {
				return nil, &UserError{Code: "no_instance",
					Msg: fmt.Sprintf("组件 %s 在主机 %s 无既有实例——卸载对象必须是已部署实例（无物可卸，拦截）", key, h.Name)}
			}
			ch := model.DeployModeSystemd
			if inst.ContainerName != "" {
				ch = model.DeployModeDocker
			}
			if channel != "" && channel != ch {
				return nil, &UserError{Code: "lifecycle_channel_mixed",
					Msg: fmt.Sprintf("组件 %s 在本单主机间部署方式不一致（有 systemd 也有 docker）——请按主机分开退役", key)}
			}
			channel = ch
		}
		if channel == model.DeployModeDocker {
			modes[key] = model.DeployModeDocker
		}
	}
	return modes, nil
}

// LifecycleExecSteps 判败恢复的触发段集合（upgrade）：换二进制后（含换制步本身）任一步判败
// 即恢复旧版。binary_backup 前置成功是恢复前提（无锚点不恢复，现场保留待人工——恢复自身
// 失败同样如实留痕，不覆盖原始判败原因）。
func lifecycleRestoreStages() map[string]bool {
	return map[string]bool{
		model.StageBinarySwap:   true,
		model.StageRenderConfig: true, // 件5：带配置升级的配置落盘步（在换二进制之后）判败同样恢复
		model.StageStartStop:    true,
		model.StageHealthCheck:  true,
		model.StageDataVerify:   true,
	}
}

// UpgradeRestoreInput 判败恢复输入（binary_backup 步骤留档）。
type UpgradeRestoreInput struct {
	ComponentKey string
	BackupPath   string // 旧版二进制备份（恢复源）
	OldSHA256    string // 旧版制品摘要（恢复后对账键）
}

// upgradeRestoreInputOf 从主机步骤回执提取恢复输入（binary_backup detail；无锚点=不可恢复）。
func upgradeRestoreInputOf(hr *model.HostRun, componentKey string) *UpgradeRestoreInput {
	for i := len(hr.Steps) - 1; i >= 0; i-- {
		s := &hr.Steps[i]
		if s.ComponentKey == componentKey && s.Stage == model.StageBinaryBackup && s.Detail != nil {
			var d struct {
				BackupPath string `json:"backup_path"`
				OldSHA256  string `json:"old_sha256"`
			}
			if json.Unmarshal(s.Detail, &d) == nil && d.BackupPath != "" {
				return &UpgradeRestoreInput{ComponentKey: componentKey, BackupPath: d.BackupPath, OldSHA256: d.OldSHA256}
			}
			return nil
		}
	}
	return nil
}

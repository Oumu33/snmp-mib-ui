// categraf_plugin_delivery.go —— docker 安装单随单送达 SNMP 插件配置（，2026-11-29）：
//
// categraf 的 docker 安装单携 categraf 实例时，自动解析该实例锚定的 external 载体已生成
// 版本（artifact.anchor_instance_id——生成时落库的 collector 实例归属， 起），随单
// 携入 model.OrderTargetPlan.PluginConfigs：部署期与 config.toml 同单落盘（cred:// 回填、
// credential_bearing→0600、哈希对账）＋ compose 目录挂载进容器 conf 目录。无已生成版本=
// 零携入（既有单行为逐位不变）。随单引用进计划哈希（plugin_configs 键）——同组件同主机
// 不同插件版本=不同计划，幂等回放不串单。
package api

import (
	"fmt"
	"sort"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/service/deploy"
)

// resolveCategrafPluginCarries docker 安装单的 categraf 插件配置随单解析（建单时点快照）：
// 逐（主机×docker categraf 组件）找实例行 → LatestDeliverableExternalVersionForAnchor
// （归属=生成锚实例；可送达状态 generated|active 最新版）→ PluginConfigCarry。
// systemd categraf 不携入（systemd 通道 conf 目录非平台定版，加载口径不可证——任务口径
// 只补 docker 通道）。
func (s *Server) resolveCategrafPluginCarries(resolved *deploy.ResolvedPlan, hostIDs []int64, isDocker func(string) bool) ([]model.PluginConfigCarry, error) {
	out := []model.PluginConfigCarry{}
	deployRoot := s.Deploy.DeployRoot()
	// 逐主机解析实例（主机×组件唯一——UpsertInstanceForDeploy 同键 upsert 口径），
	// 实例行缺失=实例未部署，无随单对象（安装单装完后实例行才落，届时 re-deploy 单携入）。
	instByHostComp := map[string]*model.ComponentInstance{}
	for _, hostID := range hostIDs {
		insts, err := s.DB.InstancesForHost(hostID)
		if err != nil {
			return nil, fmt.Errorf("主机 %d 实例清单不可读: %w", hostID, err)
		}
		for i := range insts {
			inst := &insts[i]
			instByHostComp[fmt.Sprintf("%d/%d", hostID, inst.ComponentID)] = inst
		}
	}
	// 组件实例缓存（同组件多主机免重复读组件行）
	compIDByKey := map[string]int64{}
	for _, k := range resolved.OrderKeys {
		comp, ok := resolved.Components[k]
		if !ok || k != "categraf" || !isDocker(k) {
			continue
		}
		compIDByKey[k] = comp.ID
		for _, hostID := range hostIDs {
			inst, ok := instByHostComp[fmt.Sprintf("%d/%d", hostID, comp.ID)]
			if !ok {
				continue // 实例行缺席（首装单）：无归属对象，零携入
			}
			ver, filePath, err := s.DB.LatestDeliverableExternalVersionForAnchor(inst.ID)
			if err != nil {
				return nil, fmt.Errorf("实例 %d 的 SNMP 插件配置版本解析失败: %w", inst.ID, err)
			}
			if ver == nil {
				continue // 无已生成版本：零携入（行为不变）
			}
			anchorID, credBearing := configgen.VersionCategrafAttribution(ver.Artifact)
			if anchorID != inst.ID {
				continue // 双保险：解析面与写入面同键（异常形态不携入不猜测）
			}
			hostPath := configgen.CategrafPluginHostPath(deployRoot, filePath)
			if hostPath == "" {
				return nil, fmt.Errorf("版本 %d 所属 external 载体登记路径不可派生落盘路径（file_path=%q）", ver.ID, filePath)
			}
			out = append(out, model.PluginConfigCarry{
				HostID:            hostID,
				ComponentKey:      "categraf",
				ConfigVersionID:   ver.ID,
				HostPath:          hostPath,
				// ContainerDir 是挂载目录（model 字段口径），经 configgen 唯一派生
				// （：此前直填容器文件路径，compose 挂载目标多出 /snmp.toml
				// 一段、容器内 input.snmp 成不了目录、配置不可见——执行段活证）。
				ContainerDir:      configgen.CategrafPluginContainerDir(filePath),
				CredentialBearing: credBearing,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].HostID != out[j].HostID {
			return out[i].HostID < out[j].HostID
		}
		return out[i].ConfigVersionID < out[j].ConfigVersionID
	})
	return out, nil
}

// pluginCarryHashView 插件随单引用进哈希原文的视图（host/component/version/path 全量——
// 任一变化=不同计划，幂等回放不串单）。
func pluginCarryHashView(carries []model.PluginConfigCarry) []map[string]any {
	if len(carries) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(carries))
	for _, c := range carries {
		out = append(out, map[string]any{
			"host_id":           c.HostID,
			"component_key":     c.ComponentKey,
			"config_version_id": c.ConfigVersionID,
			"host_path":         c.HostPath,
			"container_dir":     c.ContainerDir,
		})
	}
	return out
}

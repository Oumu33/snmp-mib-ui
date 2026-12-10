// retire.go —— 件4 卸载下线「一键退役」预览（2026-11-25）：二次确认面板的数据源。
//
// 一键退役=建 uninstall 订单走现有引擎（停服务 → 删单元/compose 文件 → 清安装与配置目录 → 数据目录
// 按选项 → 实例销登记 + 配置纳管退出 + 链路图节点与边移除）。本文件只读：按实例登记与注册表算出
// 「将停的服务 / 将删的文件 / 数据目录 / 将退出纳管的配置 / 将从链路图消失的节点与边」，
// 与执行段（lifecycle_exec.go）同一路径口径，不预演、不猜。
package deploy

import (
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// RetireService 将停的服务。
type RetireService struct {
	Kind   string `json:"kind"` // systemd_unit|compose_project
	Name   string `json:"name"`
	Action string `json:"action"`
}

// RetireGraphView 链路图上将消失的部分。
type RetireGraphView struct {
	NodeID    int64 `json:"node_id"`
	EdgeCount int   `json:"edge_count"`
}

// RetirePreview 一键退役预览。Blocked 非空=不能退役（人话原因）。
type RetirePreview struct {
	HostID         int64                     `json:"host_id"`
	HostName       string                    `json:"host_name"`
	ComponentKey   string                    `json:"component_key"`
	InstanceID     int64                     `json:"instance_id"`
	InstanceStatus string                    `json:"instance_status"`
	Version        string                    `json:"version"`
	Channel        string                    `json:"channel"` // systemd|docker
	Services       []RetireService           `json:"services"`
	RemoveFiles    []string                  `json:"remove_files"`
	DataDirs       []string                  `json:"data_dirs"`
	ConfigTargets  []repo.ActiveConfigTarget `json:"config_targets"`
	Graph          *RetireGraphView          `json:"graph"`
	Blocked        string                    `json:"blocked,omitempty"`
}

// ResolveRetirePreview 退役预览（主机×组件）。主机/组件不存在走 UserError（API 404/422）。
func (e *Engine) ResolveRetirePreview(hostID int64, key string) (*RetirePreview, error) {
	return e.resolveRetirePreview(hostID, key, nil)
}

// ResolveRetirePreviewForPlan 集群隔离组退役预览：plan 带隔离基时按
// 落位名解析本组实例行（同主机同组件多行并存，无序单查会取到他组/存量行——
// 活验实锤：组回滚被存量 undeployed 行挡回 rollback_no_orders）。
func (e *Engine) ResolveRetirePreviewForPlan(hostID int64, key string, plan *model.OrderTargetPlan) (*RetirePreview, error) {
	return e.resolveRetirePreview(hostID, key, plan)
}

func (e *Engine) resolveRetirePreview(hostID int64, key string, plan *model.OrderTargetPlan) (*RetirePreview, error) {
	h, err := e.db.GetHost(hostID)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, &UserError{Code: "not_found", Msg: fmt.Sprintf("主机 %d 不存在", hostID)}
	}
	comp, err := e.db.GetComponentByKey(key)
	if err != nil {
		return nil, err
	}
	if comp == nil {
		return nil, &UserError{Code: "unknown_component", Msg: "组件不在注册表: " + key}
	}
	slug := key
	scoped := plan != nil && plan.ClusterBase > 0 && IsClusterComponentKey(key)
	if scoped {
		slug = PlanSlug(plan, key)
	}
	pv := &RetirePreview{HostID: h.ID, HostName: h.Name, ComponentKey: key, Channel: model.DeployModeSystemd,
		Services: []RetireService{}, RemoveFiles: []string{}, DataDirs: lifecycleDataDirs(e.cfg.DeployRoot, slug),
		ConfigTargets: []repo.ActiveConfigTarget{}}
	var inst *model.ComponentInstance
	if scoped {
		inst, err = e.db.InstanceForDeployCheckScoped(comp.ID, h.ID, "mibui-"+slug, "mibui-"+slug+".service")
	} else {
		inst, err = e.db.InstanceForDeployCheck(comp.ID, h.ID)
	}
	if err != nil {
		return nil, err
	}
	if inst == nil {
		pv.Blocked = fmt.Sprintf("主机 %s 上没有 %s 的部署登记，无物可退役", h.Name, key)
		return pv, nil
	}
	pv.InstanceID, pv.InstanceStatus, pv.Version = inst.ID, inst.Status, inst.ExpectedVersion
	if inst.Status == model.InstanceUndeployed {
		pv.Blocked = fmt.Sprintf("主机 %s 上的 %s 已经卸载过（实例 #%d 状态 undeployed），无需再退役", h.Name, key, inst.ID)
		return pv, nil
	}
	if inst.ContainerName != "" {
		pv.Channel = model.DeployModeDocker
		pv.Services = append(pv.Services, RetireService{Kind: "compose_project", Name: "mibui-" + slug,
			Action: "docker compose down（容器 " + inst.ContainerName + "）"})
		pv.RemoveFiles = append(pv.RemoveFiles, e.composeDirOf(slug))
	} else {
		unit := lifecycleUnitName(slug)
		pv.Services = append(pv.Services, RetireService{Kind: "systemd_unit", Name: unit,
			Action: "systemctl stop + disable，删除单元文件并 daemon-reload"})
		pv.RemoveFiles = append(pv.RemoveFiles, "/etc/systemd/system/"+unit)
	}
	pv.RemoveFiles = append(pv.RemoveFiles, lifecycleManagedDirs(e.cfg.DeployRoot, slug)...)
	targets, err := e.db.ActiveConfigTargetsForInstance(inst.ID)
	if err != nil {
		return nil, err
	}
	pv.ConfigTargets = targets
	nodeID, err := e.db.GraphNodeIDByRef("component_instance", fmt.Sprintf("component_instance:%d", inst.ID))
	if err != nil {
		return nil, err
	}
	if nodeID > 0 {
		n, err := e.db.GraphEdgeCountForNode(nodeID)
		if err != nil {
			return nil, err
		}
		pv.Graph = &RetireGraphView{NodeID: nodeID, EdgeCount: n}
	}
	return pv, nil
}

// InstanceSlugOf 实例落位 slug（容器名＞unit 名推导；皆无回落组件键）。
// 隔离落位形如 vmstorage-g2（容器 mibui-vmstorage-g2 / unit 同名 .service）。
func InstanceSlugOf(inst *model.ComponentInstance, key string) string {
	if inst.ContainerName != "" {
		return strings.TrimPrefix(inst.ContainerName, "mibui-")
	}
	if inst.UnitName != "" {
		return strings.TrimSuffix(strings.TrimPrefix(inst.UnitName, "mibui-"), ".service")
	}
	return key
}

// ResolveRetirePreviewForInstance ：按实例行本身解析退役预览——批量
// 下线按 id 选行，预览必须对准这一行（同主机同组件多行并存时主机×组件
// 解析会取到别行， 实锤）。口径与 resolveRetirePreview 一致：服务、
// 文件、数据目录按本行落位 slug；已 undeployed 即 Blocked。
func (e *Engine) ResolveRetirePreviewForInstance(inst *model.ComponentInstance) (*RetirePreview, error) {
	h, err := e.db.GetHost(inst.HostID)
	if err != nil {
		return nil, err
	}
	if h == nil {
		return nil, &UserError{Code: "not_found", Msg: fmt.Sprintf("主机 %d 不存在", inst.HostID)}
	}
	comp, err := e.db.GetComponentByID(inst.ComponentID)
	if err != nil {
		return nil, err
	}
	if comp == nil {
		return nil, &UserError{Code: "unknown_component", Msg: fmt.Sprintf("组件 %d 不在注册表", inst.ComponentID)}
	}
	key := comp.Key
	slug := InstanceSlugOf(inst, key)
	pv := &RetirePreview{HostID: h.ID, HostName: h.Name, ComponentKey: key, Channel: model.DeployModeSystemd,
		Services: []RetireService{}, RemoveFiles: []string{}, DataDirs: lifecycleDataDirs(e.cfg.DeployRoot, slug),
		ConfigTargets: []repo.ActiveConfigTarget{}}
	pv.InstanceID, pv.InstanceStatus, pv.Version = inst.ID, inst.Status, inst.ExpectedVersion
	if inst.Status == model.InstanceUndeployed {
		pv.Blocked = fmt.Sprintf("%s 上的 %s（实例 #%d）已经下线，无需再退役", h.Name, key, inst.ID)
		return pv, nil
	}
	if inst.ContainerName != "" {
		pv.Channel = model.DeployModeDocker
		pv.Services = append(pv.Services, RetireService{Kind: "compose_project", Name: "mibui-" + slug,
			Action: "docker compose down（容器 " + inst.ContainerName + "）"})
		pv.RemoveFiles = append(pv.RemoveFiles, e.composeDirOf(slug))
	} else {
		unit := lifecycleUnitName(slug)
		pv.Services = append(pv.Services, RetireService{Kind: "systemd_unit", Name: unit,
			Action: "systemctl stop + disable，删除单元文件并 daemon-reload"})
		pv.RemoveFiles = append(pv.RemoveFiles, "/etc/systemd/system/"+unit)
	}
	pv.RemoveFiles = append(pv.RemoveFiles, lifecycleManagedDirs(e.cfg.DeployRoot, slug)...)
	targets, err := e.db.ActiveConfigTargetsForInstance(inst.ID)
	if err != nil {
		return nil, err
	}
	pv.ConfigTargets = targets
	nodeID, err := e.db.GraphNodeIDByRef("component_instance", fmt.Sprintf("component_instance:%d", inst.ID))
	if err != nil {
		return nil, err
	}
	if nodeID > 0 {
		n, err := e.db.GraphEdgeCountForNode(nodeID)
		if err != nil {
			return nil, err
		}
		pv.Graph = &RetireGraphView{NodeID: nodeID, EdgeCount: n}
	}
	return pv, nil
}

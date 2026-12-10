// configmanage.go —— 件1 独立配置管理（2026-11-25）：部署完成自动纳管 config-target + 存量补纳管。
//
// 三通道同一函数：部署向导（systemd）、Docker 通道组件、集群部署组逐节点单，执行成功后一律经
// runOrder → writeBackInstances 收口（集群组复用 install 订单链、Docker 是同一订单内的通道），
// 在实例回写成功处调用 autoManageAfterDeploy，落库统一走 repo.AutoManageConfigTargets。
//
// 纳管候选口径（不编造文件）：
//  1. 订单 configs 携配置版本的组件 → 部署期真落盘路径（与 stepDeployConfig/stepRenderConfigDocker
//     同一缺省：空 file_path=<deploy_root>/etc/<key>/config），source=deploy_landed；
//  2. 否则回落组件注册表受管配置文件清单（剔除 format=example 模板与 README 说明文件——扫描产物
//     非运行配置），source=registry_declared，file_path 按登记名落库（下发/对账归一化为
//     <deploy_root>/etc/<key>/<文件名>，与配置生成链登记口径一致）；
//  3. 两者皆空（vminsert/vmselect/vmstorage 等纯启动旗标组件）=无受管文件，不建目标，清单如实显示。
//
// 幂等：同实例同归一化路径已在册即跳过（dispatch.NormalizeDeployPath 同一实现）。
package deploy

import (
	"encoding/json"
	"fmt"
	"log"
	"path"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/dispatch"
)

// 纳管触发来源（审计 detail.trigger）。
const (
	AutoManageTriggerDeploy  = "deploy_writeback"
	AutoManageTriggerStartup = "backfill_startup"
	AutoManageTriggerManual  = "backfill_manual"
)

// landedConfigPath 部署期配置落盘路径（与 stepDeployConfig 同一缺省口径）。
func landedConfigPath(deployRoot, key string, ref model.ConfigPayloadRef) string {
	if ref.FilePath != "" {
		return ref.FilePath
	}
	return fmt.Sprintf("%s/etc/%s/config", deployRoot, key)
}

// registryManagedFiles 注册表受管配置文件（剔除 example 模板与 README 说明）。
func registryManagedFiles(comp model.Component) []repo.AutoManageFile {
	out := []repo.AutoManageFile{}
	for _, f := range comp.ConfigFiles {
		name := strings.TrimSpace(f.Name)
		if name == "" || strings.EqualFold(f.Format, "example") || strings.HasSuffix(strings.ToLower(name), ".example") {
			continue
		}
		if strings.HasPrefix(strings.ToLower(path.Base(name)), "readme") {
			continue
		}
		out = append(out, repo.AutoManageFile{FilePath: name, Format: f.Format, Source: model.ConfigManagedSourceRegistry})
	}
	return out
}

// formatOfLanded 落盘文件格式：取所钉配置版本所属目标的 format；读不到回落注册表同名文件格式，再回落 text。
func (e *Engine) formatOfLanded(versionID int64, comp model.Component, filePath string) string {
	if cv, err := e.db.GetConfigVersion(versionID); err == nil && cv != nil {
		if t, err := e.db.GetConfigTarget(cv.TargetID); err == nil && t != nil && t.Format != "" {
			return t.Format
		}
	}
	base := path.Base(filePath)
	for _, f := range comp.ConfigFiles {
		if path.Base(f.Name) == base && f.Format != "" {
			return f.Format
		}
	}
	return "text"
}

// autoManageCandidates 纳管候选（落盘优先；无落盘回落注册表清单）。
func (e *Engine) autoManageCandidates(key string, comp model.Component, ref *model.ConfigPayloadRef) []repo.AutoManageFile {
	if ref != nil && ref.ConfigVersionID != 0 {
		fp := landedConfigPath(e.cfg.DeployRoot, key, *ref)
		return []repo.AutoManageFile{{FilePath: fp, Format: e.formatOfLanded(ref.ConfigVersionID, comp, fp), Source: model.ConfigManagedSourceDeployLanded}}
	}
	return registryManagedFiles(comp)
}

// pathNormalizer 归一化（与下发/漂移对账同一实现，禁两套口径造成重复纳管）。
func (e *Engine) pathNormalizer(key string) func(string) string {
	root := e.cfg.DeployRoot
	return func(p string) string { return dispatch.NormalizeDeployPath(root, p, key) }
}

// orderVia 部署通道归类（审计 detail.via）：集群组逐节点单 / Docker 通道 / 向导（systemd）。
func orderVia(plan *model.OrderTargetPlan, key string) string {
	for _, n := range plan.Notes {
		if strings.HasPrefix(n, "集群部署组 ") {
			return "cluster"
		}
	}
	if ChannelFor(plan, key) == model.DeployModeDocker {
		return "docker"
	}
	return "wizard"
}

// orderActor 纳管审计操作者=建单人（读不到用户名回落 system:deploy-engine，ID 照记）。
func (e *Engine) orderActor(o *model.DeployOrder) repo.AuditActor {
	a := repo.AuditActor{Name: "system:deploy-engine"}
	if o == nil || o.CreatedBy == nil {
		return a
	}
	a.ID = o.CreatedBy
	if o.CreatedByName != "" {
		a.Name = o.CreatedByName
		return a
	}
	if u, err := e.db.GetUserAuthByID(*o.CreatedBy); err == nil && u != nil && u.Username != "" {
		a.Name = u.Username
	}
	return a
}

// autoManageAfterDeploy 部署成功收口自动纳管（三通道同一函数；失败只记日志不改订单终态——
// 纳管是台账动作，部署事实已成立；漏纳管由启动补纳管/手动补纳管兜底）。
func (e *Engine) autoManageAfterDeploy(o *model.DeployOrder, plan *model.OrderTargetPlan, key string, comp model.Component, instID int64) {
	var ref *model.ConfigPayloadRef
	if r, ok := plan.Configs[key]; ok {
		rr := r
		ref = &rr
	}
	files := e.autoManageCandidates(key, comp, ref)
	if len(files) == 0 {
		log.Printf("[deploy] 自动纳管：组件 %s 实例 %d 无受管配置文件（启动旗标型或注册表未登记），不建目标", key, instID)
		return
	}
	mc := repo.AutoManageContext{
		Trigger: AutoManageTriggerDeploy, Channel: ChannelFor(plan, key), Via: orderVia(plan, key), Actor: e.orderActor(o),
	}
	if o != nil {
		mc.OrderID = o.ID
	}
	created, err := e.db.AutoManageConfigTargets(instID, files, e.pathNormalizer(key), mc)
	if err != nil {
		log.Printf("[deploy] 自动纳管失败（组件 %s 实例 %d）: %v", key, instID, err)
		return
	}
	for _, c := range created {
		log.Printf("[deploy] 自动纳管：组件 %s 实例 %d 新建配置目标 #%d %s（通道 %s，来源 %s）", key, instID, c.TargetID, c.FilePath, mc.Via, c.Source)
	}
}

// BackfillCreated 补纳管新建明细。
type BackfillCreated struct {
	InstanceID   int64  `json:"instance_id"`
	TargetID     int64  `json:"target_id"`
	HostName     string `json:"host_name"`
	ComponentKey string `json:"component_key"`
	FilePath     string `json:"file_path"`
	Source       string `json:"source"`
}

// BackfillReport 一轮补纳管报告（计数全部来自本轮实扫）。
type BackfillReport struct {
	Trigger           string            `json:"trigger"`
	ScannedInstances  int               `json:"scanned_instances"`
	SkippedUndeployed int               `json:"skipped_undeployed"`
	SkippedDemo       int               `json:"skipped_demo"`
	NoConfigFiles     int               `json:"no_config_files"`
	AlreadyManaged    int               `json:"already_managed"`
	CreatedTargets    int               `json:"created_targets"`
	Created           []BackfillCreated `json:"created"`
	Errors            []string          `json:"errors"`
}

type landedRef struct {
	ref     model.ConfigPayloadRef
	orderID int64
}

// landedConfigIndex 历史 install 订单的部署期落盘索引（host_id/组件键 → 最近一次成功落盘的配置引用）：
// 只认 execute 模式、该台主机执行成功的订单（dry_run 与失败台未落盘，不作依据）。
func (e *Engine) landedConfigIndex() (map[string]landedRef, error) {
	idx := map[string]landedRef{}
	for page := 1; ; page++ {
		orders, total, err := e.db.ListOrders("", page, 200)
		if err != nil {
			return nil, err
		}
		for _, o := range orders { // id 降序：先见者为最近
			if o.OrderType != model.OrderTypeInstall {
				continue
			}
			var plan model.OrderTargetPlan
			if json.Unmarshal(o.Targets, &plan) != nil || plan.ExecMode != model.ExecModeExec || len(plan.Configs) == 0 {
				continue
			}
			var steps model.OrderSteps
			if json.Unmarshal(o.Steps, &steps) != nil {
				continue
			}
			for _, h := range steps.Hosts {
				if h.Status != model.HostRunSucceeded {
					continue
				}
				for key, ref := range plan.Configs {
					if ref.ConfigVersionID == 0 {
						continue
					}
					k := fmt.Sprintf("%d/%s", h.HostID, key)
					if _, seen := idx[k]; !seen {
						idx[k] = landedRef{ref: ref, orderID: o.ID}
					}
				}
			}
		}
		if len(orders) == 0 || page*200 >= total {
			break
		}
	}
	return idx, nil
}

// BackfillConfigTargets 存量补纳管（只补缺：已在册的同实例同文件不重建）。启动时幂等执行一次
// （trigger=backfill_startup，有新建才记汇总审计），手动触发（trigger=backfill_manual）必记汇总审计；
// 逐目标新建另记 config_target_auto_manage 审计。演示数据实例与已卸载实例不纳管。
func (e *Engine) BackfillConfigTargets(actor repo.AuditActor, trigger string) (*BackfillReport, error) {
	if trigger == "" {
		trigger = AutoManageTriggerManual
	}
	rep := &BackfillReport{Trigger: trigger, Created: []BackfillCreated{}, Errors: []string{}}
	idx, err := e.landedConfigIndex()
	if err != nil {
		return nil, fmt.Errorf("历史订单落盘索引失败: %w", err)
	}
	insts, err := e.db.ListInstances()
	if err != nil {
		return nil, err
	}
	comps := map[string]*model.Component{}
	for _, inst := range insts {
		rep.ScannedInstances++
		if inst.Status == model.InstanceUndeployed {
			rep.SkippedUndeployed++
			continue
		}
		if model.IsDemoLabel(inst.Name) || model.IsDemoLabel(inst.HostName) {
			rep.SkippedDemo++
			continue
		}
		comp, ok := comps[inst.ComponentKey]
		if !ok {
			c, err := e.db.GetComponentByKey(inst.ComponentKey)
			if err != nil {
				rep.Errors = append(rep.Errors, fmt.Sprintf("实例 %d 组件 %s 注册表读取失败: %v", inst.ID, inst.ComponentKey, err))
				continue
			}
			comps[inst.ComponentKey] = c
			comp = c
		}
		if comp == nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("实例 %d 组件 %s 不在注册表", inst.ID, inst.ComponentKey))
			continue
		}
		var ref *model.ConfigPayloadRef
		var orderID int64
		if lr, ok := idx[fmt.Sprintf("%d/%s", inst.HostID, inst.ComponentKey)]; ok {
			rr := lr.ref
			ref, orderID = &rr, lr.orderID
		}
		files := e.autoManageCandidates(inst.ComponentKey, *comp, ref)
		if len(files) == 0 {
			rep.NoConfigFiles++
			continue
		}
		created, err := e.db.AutoManageConfigTargets(inst.ID, files, e.pathNormalizer(inst.ComponentKey), repo.AutoManageContext{
			Trigger: trigger, Via: "backfill", OrderID: orderID, Actor: actor,
		})
		if err != nil {
			rep.Errors = append(rep.Errors, fmt.Sprintf("实例 %d 纳管失败: %v", inst.ID, err))
			continue
		}
		if len(created) == 0 {
			rep.AlreadyManaged++
			continue
		}
		for _, c := range created {
			rep.Created = append(rep.Created, BackfillCreated{InstanceID: inst.ID, TargetID: c.TargetID, HostName: inst.HostName,
				ComponentKey: inst.ComponentKey, FilePath: c.FilePath, Source: c.Source})
		}
		rep.CreatedTargets += len(created)
	}
	if trigger != AutoManageTriggerStartup || rep.CreatedTargets > 0 {
		detail, _ := json.Marshal(rep)
		result := model.AuditResultSuccess
		if len(rep.Errors) > 0 {
			result = "partial"
		}
		if err := e.db.AppendAudit(repo.AuditEntry{
			ActorID: actor.ID, ActorName: actorNameOrSystem(actor), Action: model.AuditActionConfigTargetBackfill,
			TargetType: model.AuditTargetConfigTarget, TargetID: "backfill", Result: result, Detail: detail,
		}); err != nil {
			return rep, fmt.Errorf("补纳管汇总审计写入失败: %w", err)
		}
	}
	return rep, nil
}

func actorNameOrSystem(a repo.AuditActor) string {
	if a.Name != "" {
		return a.Name
	}
	return "system"
}

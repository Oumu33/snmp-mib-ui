// Package api —— 部署订单写 API（WP-04 点亮；SPEC 10.2.1 第 4-5 步：计划确认生成幂等订单、
// 异步执行回报）。建单幂等键=计划哈希（同计划重复提交只认同一订单）；执行归引擎异步，
// 进度以订单详情轮询承载（SSE 归 B4 批次）。
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
	"mibui-fusion/backend/internal/service/dispatch"
)

type createOrderRequest struct {
	ComponentKeys []string         `json:"component_keys"`
	Versions      map[string]int64 `json:"versions"` // component_key → 所选 component_versions.id（落单钉 version_id；可空）
	HostIDs       []int64          `json:"host_ids"`
	OrderType     string           `json:"order_type"`
	ExecMode      string           `json:"exec_mode"`
	// 部署通道模式（混合部署线）：DeployMode=整单缺省（空=systemd）；DeployModes=逐组件覆盖
	// （component_key → systemd|docker）。模式进计划哈希（同组件同主机不同模式=不同计划）。
	DeployMode  string                            `json:"deploy_mode"`
	DeployModes map[string]string                 `json:"deploy_modes"`
	Artifacts   map[string]model.ArtifactRef      `json:"artifacts"`
	Configs     map[string]model.ConfigPayloadRef `json:"configs"`
	// 卸载单数据目录口径（生命周期线）：默认保留；true=连数据一并清（前端二次确认后传入）。
	PurgeData bool `json:"purge_data"`
	// config_update 路由位（生命周期线 2026-11-01 返工书 4）：建单复用既有 dispatch 配置下发链
	// （三闸/闸四/高危/五项 P0/生效矩阵锁定全同源——禁第二套下发实现），下列字段透传 DispatchRequest。
	ConfigVersionID    int64                 `json:"config_version_id"`
	ContentHash        string                `json:"content_hash"`         // 闸一：校验针对当前内容哈希
	ExpectedActiveHash string                `json:"expected_active_hash"` // 闸二：乐观锁
	Gate4Confirm       bool                  `json:"gate4_confirm"`        // 闸四：base 非现行 active 差异逐项确认
	DeletionConfirm    bool                  `json:"deletion_confirm"`     // 高危：删 module/改 module 名/删 auth 二次确认
	ExtraSlices        []dispatch.ExtraSlice `json:"extra_slices"`         // 灰度扩展分片
	// 件5 升级带配置（2026-11-25）：升级预览（POST /api/deploy-plans/upgrade-preview）确认后的取舍；
	// 空=只换二进制（既有口径）。
	ConfigCarry *upgradeCarryIn `json:"config_carry,omitempty"`

	// 件4 一键退役（POST /api/deploy-orders/retire 内部转入，不经 JSON）：大动作前备份原因与退役审计明细。
	backupReason string
	retireDetail map[string]any
}

// handleCreateOrder POST /api/deploy-orders（幂等建单 + 引擎异步执行）。
// 订单类型路由（生命周期线 2026-11-01 返工书 4）：install=既有主链；upgrade/uninstall=
// 生命周期链（同状态机同回执体系）；config_update=复用既有 dispatch 配置下发链建单（禁第二套）；
// rollback 不经本入口建单（判败自动回滚单由引擎内部生成；部署单整单回滚走 POST /api/deploy-orders/:id/rollback）。
// renderCreateOrderError 建单错误渲染：同实例在途互斥回 409（请求语义
// 不成立——等在途单终结即可），其余维持 db_error 500。
func (s *Server) renderCreateOrderError(c *gin.Context, err error) {
	var conflict *repo.OrderInflightConflictError
	if errors.As(err, &conflict) {
		errBody(c, http.StatusConflict, "order_inflight_conflict", err.Error(),
			gin.H{"blocking_order_id": conflict.OrderID, "blocking_order_type": conflict.OrderType,
				"host_id": conflict.HostID, "component_key": conflict.ComponentKey})
		return
	}
	errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
}

func (s *Server) handleCreateOrder(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req createOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if req.OrderType == "" {
		req.OrderType = model.OrderTypeInstall
	}
	// 部署封锁闸（四席复判口径，见 deploy_blocked.go）：未登记产物不可建单，
	// install 建单直接拒；登记完成（带摘要版本行在册）后自动放行，使真部署
	// 验证有路可走——呈现封锁另由 deployBlockedReason 按双事实派生。
	if req.OrderType == model.OrderTypeInstall {
		for _, k := range req.ComponentKeys {
			if reason := s.deployGateReason(k); reason != "" {
				errBody(c, http.StatusUnprocessableEntity, "component_not_deployable",
					fmt.Sprintf("组件 %s 未登记可部署产物，不可部署：%s", k, reason),
					gin.H{"component_key": k})
				return
			}
		}
	}
	// （老鲁复验补修）：通用建单口的 uninstall/upgrade 与退役口等效
	// （uninstall 还带 PurgeData 清数据分支）——路径闸判不了请求体分型，
	// 故免登录模式下在此按型同过二次确认闸，堵等效绕行。
	if AuthDisabled && (req.OrderType == model.OrderTypeUpgrade || req.OrderType == model.OrderTypeUninstall) {
		if !s.enforceDangerGate(c, u) {
			return
		}
	}
	switch req.OrderType {
	case model.OrderTypeInstall:
		s.createInstallOrder(c, u, &req)
	case model.OrderTypeUpgrade, model.OrderTypeUninstall:
		s.createLifecycleOrder(c, u, &req)
	case model.OrderTypeConfigUpdate:
		s.createConfigUpdateOrder(c, u, &req)
	default:
		errBody(c, http.StatusUnprocessableEntity, "order_type_not_lit",
			fmt.Sprintf("订单类型 %s 不经本入口建单（整单回滚请用 POST /api/deploy-orders/:id/rollback；判败自动回滚单由引擎内部生成）", req.OrderType),
			gin.H{"order_type": req.OrderType})
	}
}

// createConfigUpdateOrder config_update 建单：整体路由进既有 dispatch 配置下发链
// （dispatch.Service.Plan——三闸/闸四/高危四类/五项 P0/生效矩阵锁定/建单幂等/版本 dispatched
// 同事务全同源），本函数只做入口透传与响应映射，不含任何下发判断逻辑（禁第二套实现）。
func (s *Server) createConfigUpdateOrder(c *gin.Context, u *model.UserAuth, req *createOrderRequest) {
	if req.ConfigVersionID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "config_update 建单必须携 config_version_id（下发对象=配置版本）", nil)
		return
	}
	// 件7 大动作前自动备份闸（配置更新单接入；仅 execute——dry_run 不落盘不备份）：
	// 闸不过（备份失败）已写 pre_action_backup_failed，建单拒绝；闸过备份行即留痕
	// （reason 含配置版本号，备份列表可查），与 install/回滚/生命周期同一闸实现。
	// 第二包第 5 件（ZV392 基线修复补齐面）：配置更新单拦截态改 409（请求语义不成立族），
	// reason 收敛为「配置版本 #N」——经 preActionBackupGateStatus 变体；其余大动作维持 503 原状。
	if req.ExecMode == model.ExecModeExec {
		if !s.preActionBackupGateStatus(c, fmt.Sprintf("配置版本 #%d", req.ConfigVersionID), repo.AuditActor{ID: &u.ID, Name: u.Username}, http.StatusConflict) {
			return
		}
	}
	dreq := &dispatch.DispatchRequest{
		ContentHash:        req.ContentHash,
		ExpectedActiveHash: req.ExpectedActiveHash,
		Gate4Confirm:       req.Gate4Confirm,
		DeletionConfirm:    req.DeletionConfirm,
		ExecMode:           req.ExecMode,
		ExtraSlices:        req.ExtraSlices,
	}
	orderID, replay, report, err := s.dispatchService().PlanContext(c.Request.Context(), req.ConfigVersionID, dreq, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if ge, ok := err.(*dispatch.GateError); ok {
			details := gin.H{"report": report}
			if len(ge.Details) > 0 {
				details["details"] = ge.Details
			}
			errBody(c, ge.HTTP, ge.Code, ge.Message, details)
			return
		}
		errBody(c, http.StatusInternalServerError, "dispatch_failed", err.Error(), nil)
		return
	}
	if !replay {
		s.Deploy.Enqueue(orderID)
	}
	c.JSON(http.StatusAccepted, gin.H{
		"data": gin.H{
			"order_id": orderID, "replay": replay, "report": report,
			"note": "config_update 经部署订单入口路由进既有下发链（同一建单实现）；执行归引擎异步：逐片滚动 + 三步终判",
		},
		"generated_at": nowMs(),
	})
}

// createLifecycleOrder upgrade/uninstall 建单（生命周期线）：与 install 同一计划解析器、
// 同一幂等（计划哈希）与同一订单/状态机；生命周期专属闸（实例在场/版本锁定/通道口径/
// 数据目录确认）在 deploy.ValidateUpgradePlan / ValidateUninstallPlan。
func (s *Server) createLifecycleOrder(c *gin.Context, u *model.UserAuth, req *createOrderRequest) {
	if len(req.ComponentKeys) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "component_keys 不可为空", nil)
		return
	}
	if len(req.HostIDs) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_ids 不可为空", nil)
		return
	}
	if req.ExecMode == "" {
		req.ExecMode = model.ExecModeDryRun
	}
	if req.ExecMode != model.ExecModeDryRun && req.ExecMode != model.ExecModeExec {
		errBody(c, http.StatusBadRequest, "bad_request", "exec_mode 只许 dry_run|execute", nil)
		return
	}
	if req.DeployMode != "" || len(req.DeployModes) > 0 {
		errBody(c, http.StatusUnprocessableEntity, "lifecycle_channel_fixed",
			"升级/卸载单不携部署通道覆盖——按既有实例通道执行（本批 systemd；docker 通道实例建单即拦截并注明）", nil)
		return
	}
	// 计划解析（与 install 共用同一解析器；版本钉定/主机校验同源）
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	// 生命周期键集：只含请求组件（不自动补依赖——升级/卸载对象是既有实例）
	keys := deploy.LifecycleOrderKeys(resolved, req.ComponentKeys)
	if len(keys) == 0 {
		errBody(c, http.StatusUnprocessableEntity, "bad_request", "计划解析后无请求组件", nil)
		return
	}
	hosts := resolved.Hosts
	var uninstallModes map[string]string // 件4：docker 方式实例的卸载通道（按实例登记判）
	var upgradeModes map[string]string   // ：升级通道同源（按实例登记判，注入 plan.DeployModes 供执行段分派）
	switch req.OrderType {
	case model.OrderTypeUpgrade:
		if err := deploy.ValidateUpgradePlan(s.DB, keys, hosts, resolved); err != nil {
			s.renderUserError(c, err)
			return
		}
		// 通道按实例登记判（与卸载同源）：升级请求不带 deploy_modes，执行段
		// ChannelFor 缺省 systemd——docker 实例的升级单旧口径会走二进制锚点
		// 路径误报「旧版二进制缺失」（ 抽验单 466 实锤）。
		modes, err := deploy.UninstallChannelModes(s.DB, keys, hosts, resolved)
		if err != nil {
			s.renderUserError(c, err)
			return
		}
		upgradeModes = modes
		if len(req.Configs) > 0 {
			errBody(c, http.StatusUnprocessableEntity, "lifecycle_no_config_payload",
				"升级单不携 configs 部署期配置——要把配置带到新版请先做升级预览再携 config_carry 确认；单纯改配置走 config_update 下发链", nil)
			return
		}
	case model.OrderTypeUninstall:
		modes, err := deploy.UninstallChannelModes(s.DB, keys, hosts, resolved)
		if err != nil {
			s.renderUserError(c, err)
			return
		}
		uninstallModes = modes
		if len(req.Versions) > 0 {
			errBody(c, http.StatusUnprocessableEntity, "bad_request", "卸载单不携版本钉定（卸载对象=在装版本，无目标版本语义）", nil)
			return
		}
		if len(req.Artifacts) > 0 || len(req.Configs) > 0 {
			errBody(c, http.StatusUnprocessableEntity, "bad_request", "卸载单无产物/配置语义（只做停服/删单元/清托管文件）", nil)
			return
		}
	}
	// upgrade：产物校验与钉版对账（execute 模式逐组件必须登记产物；sha256 与锁定 digest 逐位一致）
	artifacts := map[string]model.ArtifactRef{}
	if req.OrderType == model.OrderTypeUpgrade {
		if req.ExecMode == model.ExecModeExec {
			missing := []string{}
			for _, k := range keys {
				if _, ok := req.Artifacts[k]; ok {
					continue
				}
				// docker 通道豁免（ 活验补齐，与 install 建单闸 line 561 同
				// 口径）：镜像即制品、锁定摘要在 image_fetch/换版步核验，不登记
				// local_file 产物——旧口径对 docker 实例也强索产物，普通升级单
				// 对 docker 实例根本下不了。目标主机实例全为 docker 登记才豁免。
				if comp, ok := resolved.Components[k]; ok {
					allDocker := len(hosts) > 0
					for _, h := range hosts {
						inst, ierr := s.DB.InstanceForDeployCheck(comp.ID, h.ID)
						if ierr != nil || inst == nil || inst.ContainerName == "" {
							allDocker = false
							break
						}
					}
					if allDocker {
						continue
					}
				}
				missing = append(missing, k)
			}
			if len(missing) > 0 {
				errBody(c, http.StatusUnprocessableEntity, "artifact_required",
					"execute 模式升级单必须逐组件登记产物引用（local_file；目标版本制品 sha256 建单对账）——缺产物: "+strings.Join(missing, "、"), nil)
				return
			}
		}
		for key, art := range req.Artifacts {
			valid, verr := deploy.ValidateArtifact(s.Deploy.ArtifactsRoot(), key, art)
			if verr != nil {
				s.renderUserError(c, verr)
				return
			}
			inPlan := false
			for _, k := range keys {
				if k == key {
					inPlan = true
					break
				}
			}
			if !inPlan {
				errBody(c, http.StatusUnprocessableEntity, "unknown_component", "产物引用的组件不在计划内: "+key, nil)
				return
			}
			artifacts[key] = valid
		}
	}
	// 卸载单破坏性变体入计划哈希（修复条目 L2，order 8 幂等回放实测暴露）：purge_data=true 的
	// 「连数据一并清」是不同意图的不同计划——不入哈希则 keep 变体在场后 purge 变体永远被幂等
	// 回放吞掉（同升级单 artifacts 入哈希先例；默认保留口径哈希不变，既有单回放不破）。
	if req.OrderType == model.OrderTypeUninstall && req.PurgeData {
		resolved, err = (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs,
			map[string]any{"purge_data": true})
		if err != nil {
			s.renderUserError(c, err)
			return
		}
	}
	versionPins := map[string]model.OrderVersionPin{}
	for k, v := range resolved.Versions {
		versionPins[k] = model.OrderVersionPin{VersionID: v.ID, Version: v.Version, ImageDigest: v.ImageDigest, ImageDigestOCI: v.ImageDigestOCI}
	}
	for key, art := range artifacts {
		pin, pinned := versionPins[key]
		if !pinned || pin.ImageDigest == "" {
			continue
		}
		if art.SHA256 != pin.ImageDigest {
			errBody(c, http.StatusUnprocessableEntity, "version_artifact_mismatch",
				fmt.Sprintf("组件 %s 携带产物 sha256 与钉定版本 %s 的锁定摘要不一致（产物 %s ≠ 锁定 %s）——所选版本必须等于实跑产物，禁错版上机",
					key, pin.Version, art.SHA256, pin.ImageDigest),
				gin.H{"component_key": key, "version_id": pin.VersionID, "version": pin.Version})
			return
		}
	}
	// 产物进哈希原文（与 install 同口径：内容变则计划变）
	if len(artifacts) > 0 {
		resolved, err = (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs,
			map[string]any{"artifacts": artifactHashView(artifacts)})
		if err != nil {
			s.renderUserError(c, err)
			return
		}
		versionPins = map[string]model.OrderVersionPin{}
		for k, v := range resolved.Versions {
			versionPins[k] = model.OrderVersionPin{VersionID: v.ID, Version: v.Version, ImageDigest: v.ImageDigest, ImageDigestOCI: v.ImageDigestOCI}
		}
	}
	// 件6 建单前预检（升级=磁盘；卸载=docker 方式实例查 Docker 在否）：不过即 422 precheck_failed
	var lifecycleArtBytes int64
	for _, a := range artifacts {
		lifecycleArtBytes += a.SizeBytes
	}
	if !s.orderPrecheckGate(c, deploy.OrderPrecheckInput{
		OrderType: req.OrderType, Requested: keys, Keys: keys, Components: resolved.Components, Hosts: hosts,
		ModeFor: func(k string) string { return uninstallModes[k] }, ArtifactBytes: lifecycleArtBytes,
	}) {
		return
	}
	// 件7 大动作前自动备份（仅 execute；备份失败已写 503，动作拦截）
	if req.ExecMode == model.ExecModeExec {
		reason := req.backupReason
		if reason == "" {
			reason = "部署建单（" + req.OrderType + "）"
		}
		if !s.preActionBackupGate(c, reason, repo.AuditActor{ID: &u.ID, Name: u.Username}) {
			return
		}
	}
	// 件5 升级带配置：按预览确认的取舍落成新配置版本，进计划哈希，换二进制后、起新版前落盘
	var carries []model.UpgradeConfigCarry
	if req.OrderType == model.OrderTypeUpgrade && req.ConfigCarry != nil {
		carry, ok := s.prepareUpgradeCarry(c, u, req, keys, hosts)
		if !ok {
			return
		}
		if carry != nil {
			carries = append(carries, *carry)
			resolved, err = (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs,
				map[string]any{"artifacts": artifactHashView(artifacts), "upgrade_config": carry.VersionID})
			if err != nil {
				s.renderUserError(c, err)
				return
			}
			versionPins = map[string]model.OrderVersionPin{}
			for k, v := range resolved.Versions {
				versionPins[k] = model.OrderVersionPin{VersionID: v.ID, Version: v.Version, ImageDigest: v.ImageDigest, ImageDigestOCI: v.ImageDigestOCI}
			}
		}
	}
	notes := []string{}
	if req.OrderType == model.OrderTypeUpgrade {
		notes = append(notes,
			"升级单（生命周期线）：停旧版→换二进制→起新版→三步终判（进程在 / 探活过 / 数据按组件性质抽验）。",
			"判败自动恢复旧版二进制并留痕（引擎内恢复：按备份锚点回拷+哈希比对+重起旧版）；恢复未达成时自动建整单回滚单回到升级前版本与配置。",
			"执行成功后回写实例的当前版本为所选版本。")
		if len(versionPins) > 0 {
			ks := make([]string, 0, len(versionPins))
			for k := range versionPins {
				ks = append(ks, k)
			}
			sort.Strings(ks)
			notes = append(notes, "目标版本已钉定（"+strings.Join(ks, "、")+"）：execute 模式携产物 sha256 与锁定 digest 建单对账，错版 422 拦截。")
		}
	} else {
		purge := "默认保留（purge_data=false）"
		if req.PurgeData {
			purge = "连数据一并清（purge_data=true，前端二次确认后传入）"
		}
		notes = append(notes,
			"卸载单（生命周期线）：停服务→disable 并删 mibui-*.service 单元→删平台托管目录（<deploy_root>/bin|etc/<key>）。",
			"数据目录（<deploy_root>/data|var/<key>）口径："+purge+"——删除不可逆，保留态重装后数据仍在。",
			"执行成功实例置 undeployed、链路图节点同步移除（含出入边）、配置目标退出纳管（历史版本与审计保留）；重装走 install 单。",
			"卸载单无产物/配置/版本语义（只做停服/删单元/清托管文件）。")
		if len(uninstallModes) > 0 {
			dk := make([]string, 0, len(uninstallModes))
			for k := range uninstallModes {
				dk = append(dk, k)
			}
			sort.Strings(dk)
			notes = append(notes, "docker 方式实例（"+strings.Join(dk, "、")+"）：停服=docker compose down，删承载=删 <deploy_root>/compose/<key>。")
		}
	}
	plan := model.OrderTargetPlan{
		OrderType: req.OrderType, ExecMode: req.ExecMode,
		ComponentKeys: req.ComponentKeys, ResolvedKeys: keys,
		HostIDs: req.HostIDs, Artifacts: artifacts,
		Versions: versionPins, PurgeData: req.PurgeData,
		Components: resolved.Components, Notes: notes,
		BinaryVersion: deploy.BinaryVersion, // F-C1b：建单时平台构建版本随计划固化
	}
	plan.AutoAdded = []string{} // 空集一律空数组禁 null（SPEC 13.4 出参口径）
	if len(uninstallModes) > 0 {
		plan.DeployModes = uninstallModes // 件4：通道来自实例登记（不是请求覆盖），执行段按此分派 docker 卸载
	}
	if len(upgradeModes) > 0 {
		plan.DeployModes = upgradeModes // ：升级执行段按实例登记通道分派（docker 走镜像锚点）
	}
	if len(carries) > 0 {
		plan.UpgradeConfigs = carries
		for _, cc := range carries {
			plan.Notes = append(plan.Notes, fmt.Sprintf("配置带过去：配置目标 #%d（%s）→ 新配置版本 #%d（升级前配置 #%d）；换二进制后、起新版前落盘，三步终判全过才推为生效，判败先写回旧配置再恢复旧版二进制。",
				cc.TargetID, cc.FilePath, cc.VersionID, cc.BaseVersionID))
		}
	} else if req.OrderType == model.OrderTypeUpgrade {
		plan.Notes = append(plan.Notes, "本单不带配置（只换二进制，主机上的配置保持现状）。")
	}
	targets, _ := json.Marshal(plan)
	builtSteps := deploy.BuildOrderSteps(req.OrderType, keys, hosts, func(k string) string { return deploy.ChannelFor(&plan, k) })
	if len(carries) > 0 {
		builtSteps = deploy.WithUpgradeConfigSteps(builtSteps, carries)
	}
	steps, _ := json.Marshal(builtSteps)
	gateEcho := "" //  实机闸放行说明（闸开路真建新单时随 201 回执显形）
	orderID, replay, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: req.OrderType, PlanHash: resolved.PlanHash,
		Targets: targets, Steps: steps, CreatedBy: &u.ID,
		Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
	})
	if err != nil {
		s.renderCreateOrderError(c, err)
		return
	}
	if replay {
		// 幂等回放判定（ 实机状态闸）：一律按最新行裁决——实机闸开路后同哈希可并存
		// 历史行与实机纪元行，最新行=最近一次真实世界状态对应的那单。
		existing, _ := s.DB.GetLatestOrderByPlanHash(resolved.PlanHash)
		if existing != nil && existing.Status != "" {
			var existPlan model.OrderTargetPlan
			_ = json.Unmarshal(existing.Targets, &existPlan)
			if existPlan.ExecMode != req.ExecMode {
				errBody(c, http.StatusConflict, "plan_exists_mode_conflict",
					"同一计划已存在为 "+existPlan.ExecMode+" 订单（id="+strconv.FormatInt(existing.ID, 10)+"）；执行模式不同的请求不回放，请显式使用不同主机组合或先处置既有订单",
					gin.H{"order_id": existing.ID, "existing_mode": existPlan.ExecMode, "requested_mode": req.ExecMode})
				return
			}
			// 实机状态闸：在途单（queued/running）幂等语义不变，直接回放既有单；
			// 终态单按实机账面裁决——退役/卸载面见 retireReplayGateDecision。
			if existing.Status == model.OrderQueued || existing.Status == model.OrderRunning {
				c.JSON(http.StatusOK, gin.H{
					"data": existing, "idempotent_replay": true, "generated_at": nowMs(),
					"note": "同一计划重复提交只认同一订单（在途单幂等回放，未产生第二行）",
				})
				return
			}
			if req.OrderType == model.OrderTypeUninstall {
				handled, newID, gateNote := s.retireReplayGateDecision(c, u, req, &plan, resolved.PlanHash, targets, steps, existing)
				if handled {
					return
				}
				orderID = newID // 闸放行真建新单：审计/入队/回执随新单，不挂历史单
				gateEcho = gateNote
			} else {
				// F-C1b 二进制闸（upgrade 面与 install 同病）：历史失败单且执行二进制
				// 已变更 → 真建新单重跑全步（幂等键=计划哈希#bin-<二进制纪元>）；其余
				// 终态维持既有回放语义（B.9 只实证退役/卸载族）。
				if deploy.FailedOrderBinaryChanged(existing) {
					gOrderID, gReplay, gerr := s.DB.CreateOrder(repo.CreateOrderParams{
						OrderType: req.OrderType, PlanHash: resolved.PlanHash,
						IdempotencyKey: deploy.BinaryGatedIdempotencyKey(resolved.PlanHash, deploy.BinaryVersion),
						Targets:        targets, Steps: steps, CreatedBy: &u.ID,
						Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
					})
					if gerr != nil {
						errBody(c, http.StatusInternalServerError, "db_error", gerr.Error(), nil)
						return
					}
					if gReplay {
						gExisting, _ := s.DB.GetOrder(gOrderID)
						if gExisting != nil {
							c.JSON(http.StatusOK, gin.H{
								"data": gExisting, "idempotent_replay": true, "generated_at": nowMs(),
								"note": "同二进制纪元重复提交（F-C1b）：同计划同二进制纪元已有订单 #" + strconv.FormatInt(gOrderID, 10) +
									"（状态 " + gExisting.Status + "）——只认此单，不产生双单（幂等键=计划哈希#bin-纪元）",
							})
							return
						}
					}
					orderID = gOrderID
					gateEcho = "二进制闸放行（F-C1b）：历史失败单执行二进制已变更（现行 " + deploy.BinaryVersion +
						"）——旧失败步检查点不可复用，已按同计划真建新单真执行；同二进制纪元重复提交只认本单（幂等键=计划哈希#bin-纪元）"
				} else {
					// upgrade 回放语义本件不动（B.9 只实证退役/卸载族）
					c.JSON(http.StatusOK, gin.H{
						"data": existing, "idempotent_replay": true, "generated_at": nowMs(),
						"note": "同一计划重复提交只认同一订单（幂等回放，未产生第二行）",
					})
					return
				}
			}
		}
	}
	if req.retireDetail != nil {
		det := map[string]any{"order_id": orderID}
		for k, v := range req.retireDetail {
			det[k] = v
		}
		_ = s.DB.AppendAudit(repo.AuditEntry{
			ActorID: &u.ID, ActorName: u.Username, Action: auditActionDeployRetire,
			TargetType: model.AuditTargetDeployOrder, TargetID: strconv.FormatInt(orderID, 10), Detail: retireJSON(det),
		})
	}
	s.Deploy.Enqueue(orderID)
	order, _ := s.DB.GetOrder(orderID)
	note := "订单已建并进入执行队列；状态/步骤以 GET /api/deploy-orders/:id 轮询"
	if gateEcho != "" {
		note = gateEcho + "；" + note
	}
	c.JSON(http.StatusCreated, gin.H{
		"data": order, "idempotent_replay": false, "generated_at": nowMs(), "note": note,
	})
}

// retireReplayGateDecision 退役/卸载回放面实机状态闸：命中历史终态单后先核实机账面
// 再裁决回放与否——
//   - 实机确已不在场（账面与历史单效果一致）→ 已退役口径收口：回放最新历史单，回执显形
//     「已退役、无新执行」，不冒充新退役的执行成功；
//   - 实机仍在场 → 历史单不得回放，真建新单（幂等键=plan_hash#实机纪元，同纪元重复提交
//     回放既有行不产生双单）；返回 handled=false 且 gatedOrderID=新单号，调用方按既有
//     入队+201+审计面收口（retireDetail 审计随新单落账，不挂历史单）。
//
// 返回 handled=true 表示响应已写完，调用方直接 return；handled=false 时 gatedOrderID=真建新单号、
// note=闸放行说明（随 201 回执显形）。
func (s *Server) retireReplayGateDecision(c *gin.Context, u *model.UserAuth, req *createOrderRequest,
	plan *model.OrderTargetPlan, planHash string, targets, steps json.RawMessage, existing *model.DeployOrder) (handled bool, gatedOrderID int64, note string) {
	gate, gerr := deploy.RetireReplayGate(s.DB, plan)
	if gerr != nil {
		errBody(c, http.StatusInternalServerError, "db_error", "实机状态闸读取失败: "+gerr.Error(), nil)
		return true, 0, ""
	}
	if gate.Replay {
		c.JSON(http.StatusOK, gin.H{
			"data": existing, "idempotent_replay": true, "generated_at": nowMs(),
			"note": "已退役口径收口：" + gate.Reason + "（回放历史单 #" + strconv.FormatInt(existing.ID, 10) +
				"；已退役、无新执行；幂等回放，未产生第二行）",
		})
		return true, 0, ""
	}
	// 闸放行：真建新单真执行（幂等键=plan_hash#实机纪元；同纪元重复提交回放既有行，禁双单）
	gOrderID, gReplay, gerr := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: req.OrderType, PlanHash: planHash,
		IdempotencyKey: deploy.GatedIdempotencyKey(planHash, gate.Epoch, gate.BoundInstanceIDs),
		Targets:        targets, Steps: steps, CreatedBy: &u.ID,
		Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
	})
	if gerr != nil {
		errBody(c, http.StatusInternalServerError, "db_error", gerr.Error(), nil)
		return true, 0, ""
	}
	if gReplay {
		// 同实机纪元已有单（并发/重复提交抢建）：按幂等回放收口，不产生双单、不重复入队
		//（该单由抢建方入队执行；其终态/在途以订单详情轮询为准）。
		gExisting, _ := s.DB.GetOrder(gOrderID)
		if gExisting != nil {
			c.JSON(http.StatusOK, gin.H{
				"data": gExisting, "idempotent_replay": true, "generated_at": nowMs(),
				"note": "同实机纪元重复提交：同计划同实机纪元已有订单 #" + strconv.FormatInt(gOrderID, 10) +
					"（状态 " + gExisting.Status + "）——只认此单，不产生双单（幂等键=计划哈希#实机纪元）",
			})
			return true, 0, ""
		}
	}
	return false, gOrderID, "实机闸放行：" + gate.Reason + "——已按同计划真建新单真执行；同实机纪元重复提交只认本单（幂等键=计划哈希#实机纪元）"
}
func (s *Server) createInstallOrder(c *gin.Context, u *model.UserAuth, req *createOrderRequest) {
	if len(req.ComponentKeys) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "component_keys 不可为空", nil)
		return
	}
	if len(req.HostIDs) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_ids 不可为空", nil)
		return
	}
	if req.ExecMode == "" {
		req.ExecMode = model.ExecModeDryRun
	}
	if req.ExecMode != model.ExecModeDryRun && req.ExecMode != model.ExecModeExec {
		errBody(c, http.StatusBadRequest, "bad_request", "exec_mode 只许 dry_run|execute", nil)
		return
	}
	// 计划解析（与 preview 共用同一解析器；未纳管/依赖环/未知组件/钉版归属 422）。
	// 先解析做组件/主机/版本校验，再以产物/配置包内容重出哈希——配置包与版本钉定都是计划内容
	// （SPEC 10.2.1 第 2/4 步），以 sha256/版本 ID 进哈希原文（WP-02 交接注记的自然扩展）。
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	//  夜莺成组建单闸：夜莺的 install 必须经成组端点出单（MySQL＋Redis 与夜莺一单三服务、
	// 组参数凭据引用与 VM 数据源快照随单固化）——裸 install 单缺组规格即拦（禁绕过成组语义）。
	if req.OrderType == model.OrderTypeInstall {
		for _, k := range resolved.OrderKeys {
			if k == "nightingale" {
				errBody(c, http.StatusUnprocessableEntity, "nightingale_group_required",
					"夜莺 install 须经成组端点建单（POST /api/nightingale-deploy-groups）：MySQL＋Redis 与夜莺成组一单部署，组规格（管理员改密凭据/MySQL 口令凭据/VM 数据源快照）缺位即拦——禁绕过成组语义", nil)
				return
			}
		}
	}
	// 通道模式校验与 docker 建单闸（混合部署线）：docker 组件必须钉定锁定版本且镜像 manifest
	// 摘要已锁定（无锁定镜像不许部署）、容器模板已覆盖。
	planMode, planModes, merr := deploy.ValidateDeployModes(resolved, req.DeployMode, req.DeployModes)
	if merr != nil {
		s.renderUserError(c, merr)
		return
	}
	isDocker := func(key string) bool {
		return deploy.ChannelFor(
			&model.OrderTargetPlan{DeployMode: planMode, DeployModes: planModes}, key) == model.DeployModeDocker
	}
	// DK-4 建单闸（task-hostdocker）：compose 通道选型前必须读 docker_state——目标主机
	// absent/unknown 即拦截并给明确原因（承接向导置灰/注因，禁静默改走 systemd）。
	// installed 直放过（daemon 可用性由执行面预检第 ⑥ 项如实判）。
	hasDockerComp := false
	for _, k := range resolved.OrderKeys {
		if isDocker(k) {
			hasDockerComp = true
			break
		}
	}
	if blocked := s.dockerStateGate(req.HostIDs, hasDockerComp); len(blocked) > 0 {
		errBody(c, http.StatusUnprocessableEntity, "docker_state_blocked",
			"目标主机 docker 状态不满足 compose 通道要求："+strings.Join(blocked, "；"),
			gin.H{"hosts": blocked})
		return
	}
	//  storage 端点硬拦：单组件部署 vminsert/vmselect 时，每台目标
	// 主机必须有真实 storage 端点来源（storage_nodes 关联／同单共装
	// vmstorage／同机在册 vmstorage 实例）——无源即 422，不许落回环假
	// 默认静默错配（旧模板 127.0.0.1:8480/8481 即此类）。
	if req.OrderType == model.OrderTypeInstall {
		if blocked := s.storageEndpointGate(resolved, req.HostIDs); len(blocked) > 0 {
			errBody(c, http.StatusUnprocessableEntity, "storage_endpoint_missing",
				"缺 storage 端点（请先在目标主机部署 vmstorage，或为该组件建 storage_nodes 关联）："+strings.Join(blocked, "；"),
				gin.H{"hosts": blocked})
			return
		}
	}
	// execute 模式产物闸改为逐组件（混合部署线）：systemd 组件必须登记产物；docker 组件镜像即
	// 制品（锁定摘要核验在 image_fetch 步），免除 local_file 产物登记。
	if req.ExecMode == model.ExecModeExec {
		missing := []string{}
		for _, k := range resolved.OrderKeys {
			if !isDocker(k) {
				if _, ok := req.Artifacts[k]; !ok {
					// 已在全部目标主机部署的依赖组件免产物（不重装、只满足依赖；
					// telegraf 依赖 VM 已在 真机 运行却被索 systemd 产物实锤）。
					if comp, ok := resolved.Components[k]; ok && len(req.HostIDs) > 0 {
						allDeployed := true
						for _, hid := range req.HostIDs {
							inst, ierr := s.DB.InstanceForDeployCheck(comp.ID, hid)
							if ierr != nil || inst == nil || inst.Status == "undeployed" {
								allDeployed = false
								break
							}
						}
						if allDeployed {
							continue
						}
					}
					missing = append(missing, k)
				}
			}
		}
		if len(missing) > 0 {
			errBody(c, http.StatusUnprocessableEntity, "artifact_required",
				"execute 模式 systemd 组件必须登记产物引用（本机靶机形态 local_file；镜像源 digest_pending 拦截、禁编造 digest）；docker 模式组件免除（镜像即制品）——缺产物: "+strings.Join(missing, "、"), nil)
			return
		}
	}
	artifacts := map[string]model.ArtifactRef{}
	for key, art := range req.Artifacts {
		valid, verr := deploy.ValidateArtifact(s.Deploy.ArtifactsRoot(), key, art)
		if verr != nil {
			s.renderUserError(c, verr)
			return
		}
		if _, inPlan := resolved.Components[key]; !inPlan {
			errBody(c, http.StatusUnprocessableEntity, "unknown_component", "产物引用的组件不在计划内: "+key, nil)
			return
		}
		artifacts[key] = valid
	}
	// 钉定版本 × 产物对账（所选版本=实跑产物的建单闸）：携产物的钉版组件，sha256 必须与锁定 digest 逐位一致。
	// （docker 通道组件无 local_file 产物——镜像对账走锁定 OCI 摘要，不经本闸。）
	versionPins := map[string]model.OrderVersionPin{}
	for k, v := range resolved.Versions {
		versionPins[k] = model.OrderVersionPin{VersionID: v.ID, Version: v.Version, ImageDigest: v.ImageDigest, ImageDigestOCI: v.ImageDigestOCI}
	}
	for key, art := range artifacts {
		pin, pinned := versionPins[key]
		if !pinned || pin.ImageDigest == "" {
			continue
		}
		if art.SHA256 != pin.ImageDigest {
			errBody(c, http.StatusUnprocessableEntity, "version_artifact_mismatch",
				fmt.Sprintf("组件 %s 携带产物 sha256 与钉定版本 %s 的锁定摘要不一致（产物 %s ≠ 锁定 %s）——所选版本必须等于实跑产物，禁错版上机",
					key, pin.Version, art.SHA256, pin.ImageDigest),
				gin.H{"component_key": key, "version_id": pin.VersionID, "version": pin.Version})
			return
		}
	}
	configs := map[string]model.ConfigPayloadRef{}
	for key, ref := range req.Configs {
		if _, inPlan := resolved.Components[key]; !inPlan {
			errBody(c, http.StatusUnprocessableEntity, "unknown_component", "配置引用的组件不在计划内: "+key, nil)
			return
		}
		cv, gerr := s.DB.GetConfigVersion(ref.ConfigVersionID)
		if gerr != nil || cv == nil {
			errBody(c, http.StatusUnprocessableEntity, "invalid_reference",
				"配置版本不存在: "+key+" #"+strconv.FormatInt(ref.ConfigVersionID, 10), nil)
			return
		}
		// wizardcfg 线建单闸（2026-10-31）：编辑草稿（origin=edited）必须经 WP-06 validate 校验通过、
		// 且校验对象=当前内容（validate 子键带 content_hash 时点快照；改后未重验即换内容绕闸一律拦）。
		// 校验不过不许落单并显形原因；生成原文（origin=generated）不在此闸——生成链已过存储硬闸。
		if cv.Origin == model.CVOriginEdited && cv.Status == model.CVStatusDraft {
			var vr struct {
				Validate *struct {
					OK          bool             `json:"ok"`
					ContentHash string           `json:"content_hash"`
					Errors      []map[string]any `json:"errors"`
				} `json:"validate"`
			}
			_ = json.Unmarshal(cv.ValidationResult, &vr)
			switch {
			case vr.Validate == nil:
				errBody(c, http.StatusUnprocessableEntity, "config_draft_unvalidated",
					fmt.Sprintf("组件 %s 携带的编辑草稿 #%d 未经校验（POST /api/config-versions/%d/validate）：校验不过不许落单", key, cv.ID, cv.ID), nil)
				return
			case !vr.Validate.OK:
				errBody(c, http.StatusUnprocessableEntity, "config_draft_validation_failed",
					fmt.Sprintf("组件 %s 携带的编辑草稿 #%d 校验未过：校验不过不许落单（原因见 details.errors 结构化项）", key, cv.ID),
					gin.H{"errors": vr.Validate.Errors})
				return
			case vr.Validate.ContentHash == "" || vr.Validate.ContentHash != cv.ContentHash:
				errBody(c, http.StatusUnprocessableEntity, "config_draft_validation_stale",
					fmt.Sprintf("组件 %s 携带的编辑草稿 #%d 校验对象非当前内容（校验后又改动）：重新 validate 后方可落单", key, cv.ID), nil)
				return
			}
		}
		configs[key] = ref
	}
	// 无配置自动落模板默认版（2026-12-11 categraf/promtail 实锤）：API 直建单不经向导
	// 配置步时 configs 为空，容器将跑镜像自带默认配置（categraf writer 指 127.0.0.1:17000
	// 死地址、promtail 指 loki:3100 解析不了）且探活必挂。凡有平台模板登记且本单未携
	// 配置的组件，按所选主机渲染模板默认版落版并携入本单（与向导配置步同口径）。
	for _, key := range resolved.OrderKeys {
		if _, has := configs[key]; has {
			continue
		}
		desc, ok := wizardDescriptorOf(key)
		if !ok || desc.Render == nil {
			continue
		}
		tid, terr := s.DB.EnsureConfigTarget(nil, model.ConfigTargetCarrierDeployPlan, desc.FileName, desc.Format)
		if terr != nil {
			errBody(c, http.StatusInternalServerError, "db_error", terr.Error(), nil)
			return
		}
		hosts := make([]wizardTplHost, 0, len(resolved.Hosts))
		for _, h := range resolved.Hosts {
			hosts = append(hosts, wizardTplHost{Name: h.Name, IP: h.MgmtIP})
		}
		credID := int64(0)
		if len(resolved.Hosts) > 0 {
			credID = s.wizardWriteCredID(resolved.Hosts[0].ID)
		}
		content := desc.Render(wizardTplCtx{Key: key, DeployRoot: s.Deploy.DeployRoot(), Hosts: hosts, PlanHash: resolved.PlanHash, WriteCredID: credID})
		vr, _ := json.Marshal(map[string]any{
			"engine": desc.Engine,
			"artifact": map[string]any{
				"engine": desc.Engine, "credential_bearing": strings.Contains(content, "cred://"), "wizard_template": true,
			},
			"wizard_template": map[string]any{"component_key": key, "plan_hash": resolved.PlanHash, "auto_default": true},
		})
		vid, _, cerr := s.DB.CreateGeneratedVersion(tid, content, "wizard-template", nil, vr, &u.ID, actorOf(u))
		if cerr != nil {
			errBody(c, http.StatusInternalServerError, "db_error", cerr.Error(), nil)
			return
		}
		configs[key] = model.ConfigPayloadRef{ConfigVersionID: vid, CredentialBearing: strings.Contains(content, "cred://")}
	}
	//  插件配置随单送达：docker 安装单携 categraf 实例时自动携入该实例锚定的
	// 已生成 snmp.toml 版本（与 config.toml 同单落盘挂载；无已生成版本=零携入行为不变）。
	// 随单引用进计划哈希——同主机不同插件版本=不同计划，幂等回放不串单。
	pluginCarries, perr := s.resolveCategrafPluginCarries(resolved, req.HostIDs, isDocker)
	if perr != nil {
		errBody(c, http.StatusUnprocessableEntity, "plugin_config_resolve_failed",
			"categraf SNMP 插件配置随单解析失败（ 送达线）: "+perr.Error(), nil)
		return
	}
	modesView := deploy.DeployModesView(planMode, planModes)
	// 一键关联进计划哈希：关联变更（尤其旗标型字段不改配置文件）必须形成新计划，
	// 不许被同计划幂等回放吞掉；无关联时视图为空、不进哈希原文（既有单回放不破）。
	linksView := s.linksHashView(req.HostIDs, resolved.OrderKeys)
	if len(artifacts) > 0 || len(configs) > 0 || len(modesView) > 0 || len(linksView) > 0 || len(pluginCarries) > 0 {
		hashExtras := map[string]any{"artifacts": artifactHashView(artifacts), "configs": configVersionView(configs),
			"modes": modesView}
		if len(linksView) > 0 {
			hashExtras["links"] = linksView
		}
		if len(pluginCarries) > 0 {
			hashExtras["plugin_configs"] = pluginCarryHashView(pluginCarries)
		}
		resolved, err = (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs,
			hashExtras)
		if err != nil {
			s.renderUserError(c, err)
			return
		}
		// 以重解析结果刷新钉定（幂等：同入参版本解析结果不变）
		versionPins = map[string]model.OrderVersionPin{}
		for k, v := range resolved.Versions {
			versionPins[k] = model.OrderVersionPin{VersionID: v.ID, Version: v.Version, ImageDigest: v.ImageDigest, ImageDigestOCI: v.ImageDigestOCI}
		}
	}
	// 件6 建单前预检（端口登记表+实听/磁盘/Docker/同名组件）：不过即 422 precheck_failed，逐项人话原因
	var installArtBytes int64
	for _, a := range artifacts {
		installArtBytes += a.SizeBytes
	}
	if !s.orderPrecheckGate(c, deploy.OrderPrecheckInput{
		OrderType: req.OrderType, Requested: req.ComponentKeys, Keys: resolved.OrderKeys,
		Components: resolved.Components, Hosts: resolved.Hosts, ArtifactBytes: installArtBytes,
		ModeFor: func(k string) string {
			if isDocker(k) {
				return model.DeployModeDocker
			}
			return model.DeployModeSystemd
		},
	}) {
		return
	}
	// 件7 大动作前自动备份（仅 execute；备份失败已写 503，动作拦截）
	if req.ExecMode == model.ExecModeExec && !s.preActionBackupGate(c, "部署建单（"+req.OrderType+"）", repo.AuditActor{ID: &u.ID, Name: u.Username}) {
		return
	}
	notes := []string{
		"幂等键=计划哈希（同计划重复提交只认同一订单，SPEC 10.2.1 第 4 步）；执行归引擎异步，进度以本接口详情轮询（SSE 归 B4 批次）。",
		"执行模式 " + req.ExecMode + "：dry_run=真预检+只读动作，副作用步骤显式 skipped；execute=真实投递/落盘/启动/探活。",
	}
	if len(versionPins) > 0 {
		keys := make([]string, 0, len(versionPins))
		for k := range versionPins {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		notes = append(notes, "所选版本已钉定（"+strings.Join(keys, "、")+"）：落单随单固化 version_id 与制品摘要；携产物组件 sha256 与锁定 digest 建单对账，错版 422 拦截。")
	}
	if resolved.DigestPending {
		notes = append(notes, "计划内组件存在 digest_pending（真无锁定版本）：镜像源正式部署前必须补锁 digest（SPEC 10.1.0）；本单产物形态 local_file 不冒充镜像部署、不编造 digest。")
	}
	if len(modesView) > 0 {
		modeKeys := make([]string, 0, len(modesView))
		for k := range modesView {
			if k != "*" {
				modeKeys = append(modeKeys, k)
			}
		}
		sort.Strings(modeKeys)
		whole := ""
		if modesView["*"] == model.DeployModeDocker {
			whole = "整单 docker；"
		}
		notes = append(notes, "部署通道模式（混合部署线）："+whole+"逐组件 docker："+strings.Join(modeKeys, "、")+
			"（其余组件 systemd）。docker 组件镜像按版本库锁定 manifest 摘要引用（无锁定镜像不许部署）；模式进计划哈希——同组件同主机不同模式=不同计划，幂等回放不串单。")
	}
	if len(pluginCarries) > 0 {
		ids := make([]string, 0, len(pluginCarries))
		for _, pc := range pluginCarries {
			ids = append(ids, fmt.Sprintf("主机 %d→版本 %d（%s）", pc.HostID, pc.ConfigVersionID, pc.HostPath))
		}
		notes = append(notes, "SNMP 插件配置随单送达：categraf 实例锚定的已生成 input.snmp/snmp.toml 版本与 config.toml 同单落盘挂载——"+strings.Join(ids, "、")+
			"；落盘路径与容器加载口径（conf/<input.*>/）一致，归属=生成时落库的 collector 实例锚。")
	}
	plan := model.OrderTargetPlan{
		OrderType: req.OrderType, ExecMode: req.ExecMode,
		ComponentKeys: req.ComponentKeys, ResolvedKeys: resolved.OrderKeys,
		HostIDs: req.HostIDs, Artifacts: artifacts, Configs: configs,
		PluginConfigs: pluginCarries,
		DeployMode:    planMode, DeployModes: planModes,
		Versions:   versionPins,
		Components: resolved.Components, Notes: notes,
		BinaryVersion: deploy.BinaryVersion, // F-C1b：建单时平台构建版本随计划固化
	}
	plan.AutoAdded = []string{} // 空集一律空数组禁 null（SPEC 13.4 出参口径）
	if plan.DeployModes == nil {
		plan.DeployModes = map[string]string{} // 空集空数组/空 map 禁 null（SPEC 13.4 同口径）
	}
	for _, aa := range resolved.AutoAdded {
		plan.AutoAdded = append(plan.AutoAdded, aa["key"])
	}
	targets, _ := json.Marshal(plan)
	modeFor := func(key string) string { return deploy.ChannelFor(&plan, key) }
	steps, _ := json.Marshal(deploy.BuildOrderSteps(req.OrderType, resolved.OrderKeys, resolved.Hosts, modeFor))
	gateEcho := "" //  实机闸放行说明（安装面闸开路真建新单时随 201 回执显形）
	orderID, replay, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: req.OrderType, PlanHash: resolved.PlanHash,
		Targets: targets, Steps: steps, CreatedBy: &u.ID,
		Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
	})
	if err != nil {
		s.renderCreateOrderError(c, err)
		return
	}
	if replay {
		// 幂等回放判定（ 实机状态闸）：一律按最新行裁决（同哈希可并存历史行与实机纪元行）。
		existing, _ := s.DB.GetLatestOrderByPlanHash(resolved.PlanHash)
		if existing != nil && existing.Status != "" {
			// 同计划已存在：幂等回放；执行模式不同 → 409（禁静默把真部署请求吞成 dry-run 回放）
			var existPlan model.OrderTargetPlan
			_ = json.Unmarshal(existing.Targets, &existPlan)
			if existPlan.ExecMode != req.ExecMode {
				errBody(c, http.StatusConflict, "plan_exists_mode_conflict",
					"同一计划已存在为 "+existPlan.ExecMode+" 订单（id="+strconv.FormatInt(existing.ID, 10)+"）；执行模式不同的请求不回放，请显式使用不同主机组合或先处置既有订单",
					gin.H{"order_id": existing.ID, "existing_mode": existPlan.ExecMode, "requested_mode": req.ExecMode})
				return
			}
			// 实机状态闸：在途单（queued/running）幂等语义不变；历史 succeeded 安装单
			// 在实例已被退役（账面不在场）后不得回放冒充——真建新单重装；其余终态（failed/
			// partial_failed）维持既有检查点续装语义，本闸不介入。
			if existing.Status == model.OrderQueued || existing.Status == model.OrderRunning {
				c.JSON(http.StatusOK, gin.H{
					"data": existing, "idempotent_replay": true, "generated_at": nowMs(),
					"note": "同一计划重复提交只认同一订单（在途单幂等回放，未产生第二行）",
				})
				return
			}
			gate, gerr := deploy.InstallReplayGate(s.DB, &plan, existing)
			if gerr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", "实机状态闸读取失败: "+gerr.Error(), nil)
				return
			}
			if gate.Replay {
				c.JSON(http.StatusOK, gin.H{
					"data": existing, "idempotent_replay": true, "generated_at": nowMs(),
					"note": "同一计划重复提交只认同一订单（幂等回放，未产生第二行）",
				})
				return
			}
			// 闸放行：真建新单重装（实机纪元闸：幂等键=plan_hash#实机纪元；F-C1b 二进制闸：
			// 幂等键=plan_hash#bin-<二进制纪元>；同纪元重复提交回放既有行，禁双单）
			gKey := deploy.GatedIdempotencyKey(resolved.PlanHash, gate.Epoch, gate.BoundInstanceIDs)
			if gate.BinaryGate {
				gKey = deploy.BinaryGatedIdempotencyKey(resolved.PlanHash, deploy.BinaryVersion)
			}
			gOrderID, gReplay, gerr := s.DB.CreateOrder(repo.CreateOrderParams{
				OrderType: req.OrderType, PlanHash: resolved.PlanHash,
				IdempotencyKey: gKey,
				Targets:        targets, Steps: steps, CreatedBy: &u.ID,
				Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
			})
			if gerr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", gerr.Error(), nil)
				return
			}
			orderID = gOrderID
			gateEcho = ""
			if gReplay {
				// 同实机纪元已有单（并发/重复提交抢建）：按幂等回放收口，不产生双单、不重复入队。
				gExisting, _ := s.DB.GetOrder(gOrderID)
				if gExisting != nil {
					c.JSON(http.StatusOK, gin.H{
						"data": gExisting, "idempotent_replay": true, "generated_at": nowMs(),
						"note": "同实机纪元重复提交：同计划同实机纪元已有订单 #" + strconv.FormatInt(gOrderID, 10) +
							"（状态 " + gExisting.Status + "）——只认此单，不产生双单（幂等键=计划哈希#实机纪元）",
					})
					return
				}
			}
			gateEcho = "实机闸放行：" + gate.Reason + "——已按同计划真建新单真执行；同实机纪元重复提交只认本单（幂等键=计划哈希#实机纪元）"
		}
	}
	// 引擎异步执行（queued→running 由引擎迁移；失败入引擎日志与订单终态）
	s.Deploy.Enqueue(orderID)
	order, _ := s.DB.GetOrder(orderID)
	installNote := "订单已建并进入执行队列；状态/步骤以 GET /api/deploy-orders/:id 轮询"
	if gateEcho != "" {
		installNote = gateEcho + "；" + installNote
	}
	c.JSON(http.StatusCreated, gin.H{
		"data": order, "idempotent_replay": false, "generated_at": nowMs(), "note": installNote,
	})
}

// handleListOrders GET /api/deploy-orders。
func (s *Server) handleListOrders(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	page, size := parsePage(c)
	status := c.Query("status")
	// summary=1：摘要投影（不带 targets/steps 重载荷，列表页专用；详情走 /:id 全量）。
	var orders []model.DeployOrder
	var total int
	var err error
	if c.Query("summary") == "1" {
		orders, total, err = s.DB.ListOrdersSummary(status, page, size)
		// 摘要投影附现算小字段：步骤进度＋目标摘要（进度条/目标列数据面）。
		if err == nil {
			for i := range orders {
				s.enrichOrderSummary(&orders[i])
			}
		}
	} else {
		orders, total, err = s.DB.ListOrders(status, page, size)
	}
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, err := s.DB.OrdersDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": orders, "page": page, "page_size": size, "total": total,
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "订单列表（部署与配置下发同列表同状态机——B4 任务中心点亮后同列表可见）",
	})
	_ = u
}

// handleGetOrder GET /api/deploy-orders/:id（详情含步骤级状态/检查点/失败分类）。
func (s *Server) handleGetOrder(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "订单 ID 非法", nil)
		return
	}
	o, err := s.DB.GetOrder(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if o == nil {
		errBody(c, http.StatusNotFound, "not_found", "订单不存在", nil)
		return
	}
	dataTime, err := s.DB.OrdersDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	out := gin.H{"order": o}
	// 结构化摘要（targets/steps 已是 JSON，随行给出步骤级统计便于前端渲染）
	var steps model.OrderSteps
	if json.Unmarshal(o.Steps, &steps) == nil {
		summary := make([]gin.H, 0, len(steps.Hosts))
		for _, h := range steps.Hosts {
			scnt := map[string]int{"pending": 0, "running": 0, "succeeded": 0, "failed": 0, "skipped": 0}
			for _, st := range h.Steps {
				scnt[st.Status]++
			}
			summary = append(summary, gin.H{
				"host_id": h.HostID, "host_name": h.HostName, "mgmt_ip": h.MgmtIP,
				"status": h.Status, "failure_class": h.FailureClass, "failure_msg": h.FailureMsg,
				"preflight": h.Preflight, "step_counts": scnt, "steps": h.Steps,
			})
		}
		out["hosts"] = summary
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
	_ = u
}

// handleResumeOrder POST /api/deploy-orders/:id/resume（检查点续装：失败台修因后从最后成功
// 检查点续装同订单，不新建订单、不重跑已成功步骤——SPEC 10.2.3）。
func (s *Server) handleResumeOrder(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "订单 ID 非法", nil)
		return
	}
	if err := s.Deploy.Resume(id, repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
		s.renderUserError(c, err)
		return
	}
	o, _ := s.DB.GetOrder(id)
	c.JSON(http.StatusAccepted, gin.H{
		"data": o, "generated_at": nowMs(),
		"note": "续装已受理：失败步骤复位 pending，已成功检查点保留；同订单继续执行",
	})
}

// artifactHashView 产物进哈希原文的视图（key → sha256；无产物返回空 map 不进哈希）。
func artifactHashView(artifacts map[string]model.ArtifactRef) map[string]any {
	m := map[string]any{}
	for k, a := range artifacts {
		m[k] = a.SHA256
	}
	return m
}

// configVersionView 配置引用进哈希原文的视图（key → config_version_id）。
func configVersionView(configs map[string]model.ConfigPayloadRef) map[string]any {
	m := map[string]any{}
	for k, c := range configs {
		m[k] = c.ConfigVersionID
	}
	return m
}

// renderUserError 业务校验错误 → 4xx（UserError 映射；其余 500）。
func (s *Server) renderUserError(c *gin.Context, err error) {
	if ue, ok := err.(*deploy.UserError); ok {
		status := http.StatusUnprocessableEntity
		switch ue.Code {
		case "not_found":
			status = http.StatusNotFound
		case "conflict":
			status = http.StatusConflict
		case "bad_request":
			status = http.StatusBadRequest
		}
		errBody(c, status, ue.Code, ue.Msg, nil)
		return
	}
	errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
}

// storageEndpointGate ：install 单里 vminsert/vmselect 的逐主机
// storage 端点来源核查，返回缺源清单（"<主机> 的 <组件>"）。来源三：
// storage_nodes 关联、同单共装 vmstorage、同机在册 running 的
// vmstorage 实例——与引擎渲染期派生（sameHostStorageNodes）同口径。
func (s *Server) storageEndpointGate(resolved *deploy.ResolvedPlan, hostIDs []int64) []string {
	needs := []string{}
	for _, k := range resolved.OrderKeys {
		if k == "vminsert" || k == "vmselect" {
			needs = append(needs, k)
		}
	}
	if len(needs) == 0 {
		return nil
	}
	coInstall := false
	for _, k := range resolved.OrderKeys {
		if k == "vmstorage" {
			coInstall = true
		}
	}
	storageComp, _ := s.DB.GetComponentByKey("vmstorage")
	var blocked []string
	for _, hid := range hostIDs {
		h, herr := s.DB.GetHost(hid)
		hname := fmt.Sprintf("#%d", hid)
		if herr == nil && h != nil && h.Name != "" {
			hname = h.Name
		}
		for _, k := range needs {
			if coInstall {
				continue
			}
			if links, lerr := s.DB.ListLinksForField(hid, k, "storage_nodes"); lerr == nil && len(links) > 0 {
				continue
			}
			found := false
			if storageComp != nil {
				if insts, ierr := s.DB.ListInstancesOfHost(hid); ierr == nil {
					for _, in := range insts {
						if in.ComponentID == storageComp.ID && in.Status == model.InstanceRunning {
							found = true
							break
						}
					}
				}
			}
			if !found {
				blocked = append(blocked, hname+" 的 "+k)
			}
		}
	}
	return blocked
}

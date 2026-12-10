// upgrade_carry.go —— 件5 升级换版「配置带过去」API（2026-11-25）：
//
//	POST /api/deploy-plans/upgrade-preview  {component_key, host_id, version_id}
//	  → 升级建单闸先过（同 ValidateUpgradePlan）→ 新版模板重渲染 → 与当前配置（含人工改动）三方比对，
//	    返回差异块（人工改动 clean/conflict、模板变化）、缺省带过去的内容与 inputs_hash；
//	POST /api/deploy-orders  {order_type:upgrade, …, config_carry:{target_id, inputs_hash, accept:[块号]}}
//	  → 同一输入重算（inputs_hash 不符=预览后有变化 409）→ 按确认的块生成配置 → 格式回读校验 →
//	    落成新配置版本 → 升级单在换二进制后落盘（deploy/upgrade_carry.go）。
//
// 不重渲染的情形如实说明原因、升级照常只换二进制：配置生成链按设备产出的组件（与组件版本无关）、
// 无平台模板的组件、配置文件未纳管、平台没有当前配置内容记录。
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/service/deploy"
	"mibui-fusion/backend/internal/service/dispatch"
)

// upgradeCarryIn 建单携带的「配置带过去」确认（来自升级预览）。
type upgradeCarryIn struct {
	TargetID   int64  `json:"target_id"`
	InputsHash string `json:"inputs_hash"`
	Accept     []int  `json:"accept"` // 确认带过去的差异块号
}

// upgradeCarryInputs 三方比对的输入与结果（预览与建单同一实现）。
type upgradeCarryInputs struct {
	TargetID        int64
	FilePath        string // 目标机绝对路径（归一化）
	Format          string
	Engine          string
	Current         *model.ConfigVersion
	CurrentIsActive bool
	Base            *model.ConfigVersion // nil=基线不可知（两方比对）
	Render          string
	Plan            *deploy.CarryPlan
}

// carryBaseOf 追溯当前配置的原始模板渲染（沿 base_version_id 找 origin=generated 的版本；追不到=nil）。
func (s *Server) carryBaseOf(cur *model.ConfigVersion) *model.ConfigVersion {
	v := cur
	for hop := 0; v != nil && hop < 16; hop++ {
		if v.Origin == model.CVOriginGenerated {
			return v
		}
		if v.BaseVersionID == nil {
			return nil
		}
		nv, err := s.DB.GetConfigVersion(*v.BaseVersionID)
		if err != nil {
			return nil
		}
		v = nv
	}
	return nil
}

// carryRenderHosts 模板渲染用主机集：该组件全部在册实例所在主机（集群类模板按组件的全体节点展开），
// 保证目标主机在内。
func (s *Server) carryRenderHosts(key string, target *model.Host) []wizardTplHost {
	ids := map[int64]bool{target.ID: true}
	if insts, err := s.DB.ListInstances(); err == nil {
		for _, in := range insts {
			if in.ComponentKey == key && in.Status != model.InstanceUndeployed {
				ids[in.HostID] = true
			}
		}
	}
	sorted := make([]int64, 0, len(ids))
	for id := range ids {
		sorted = append(sorted, id)
	}
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	out := make([]wizardTplHost, 0, len(sorted))
	for _, id := range sorted {
		if id == target.ID {
			out = append(out, wizardTplHost{Name: target.Name, IP: target.MgmtIP})
			continue
		}
		if h, err := s.DB.GetHost(id); err == nil && h != nil {
			out = append(out, wizardTplHost{Name: h.Name, IP: h.MgmtIP})
		}
	}
	return out
}

// upgradeCarryInputsFor 组装三方比对输入。reason 非空=不重渲染配置（人话原因，升级照常只换二进制）。
func (s *Server) upgradeCarryInputsFor(key string, host *model.Host, inst *model.ComponentInstance) (*upgradeCarryInputs, string, error) {
	if _, _, _, hasEng := wizardEngineOf(key); hasEng {
		return nil, "该组件的配置由「配置生成」按设备产出，与组件版本无关：升级不重渲染，主机上的配置保持现状", nil
	}
	desc, ok := wizardDescriptorOf(key)
	if !ok || desc.Render == nil {
		return nil, "该组件没有平台配置模板：升级不重渲染配置，主机上的配置保持现状", nil
	}
	root := s.Deploy.DeployRoot()
	targets, err := s.DB.ConfigTargetsForInstance(inst.ID)
	if err != nil {
		return nil, "", err
	}
	landed := fmt.Sprintf("%s/etc/%s/config", root, key)
	pick := -1
	for i, t := range targets {
		if dispatch.NormalizeDeployPath(root, t.FilePath, key) == landed {
			pick = i
			break
		}
	}
	if pick < 0 {
		for i, t := range targets {
			if path.Base(t.FilePath) == path.Base(desc.FileName) {
				pick = i
				break
			}
		}
	}
	if pick < 0 {
		return nil, "该实例的配置文件未纳管（可在配置管理页补纳管）：升级不带配置，主机上的配置保持现状", nil
	}
	t := targets[pick]
	in := &upgradeCarryInputs{TargetID: t.ID, FilePath: dispatch.NormalizeDeployPath(root, t.FilePath, key), Format: t.Format, Engine: desc.Engine}
	if t.ActiveVersion != nil && *t.ActiveVersion != 0 {
		v, gerr := s.DB.GetConfigVersion(*t.ActiveVersion)
		if gerr != nil || v == nil {
			return nil, "", fmt.Errorf("配置目标 #%d 的生效版本 #%d 不可读", t.ID, *t.ActiveVersion)
		}
		in.Current, in.CurrentIsActive = v, true
	} else {
		vid, _, lerr := s.Deploy.LandedConfigVersionFor(host.ID, key)
		if lerr != nil {
			return nil, "", lerr
		}
		if vid != 0 {
			v, gerr := s.DB.GetConfigVersion(vid)
			if gerr == nil && v != nil {
				in.Current = v
			}
		}
	}
	if in.Current == nil {
		return nil, "平台没有该配置文件当前内容的版本记录（从未下发或收编），无法比对人工改动：升级不带配置；可先在配置管理里漂移对账并收编主机现况", nil
	}
	in.Base = s.carryBaseOf(in.Current)
	in.Render = desc.Render(wizardTplCtx{Key: key, DeployRoot: root, Hosts: s.carryRenderHosts(key, host), WriteCredID: s.wizardWriteCredID(host.ID)})
	base := ""
	if in.Base != nil {
		base = in.Base.Content
	}
	plan, err := deploy.CarryMerge(base, in.Current.Content, in.Render, in.Base != nil)
	if err != nil {
		return nil, "配置比对无法进行：" + err.Error() + "；升级不带配置", nil
	}
	in.Plan = plan
	return in, "", nil
}

type upgradePreviewRequest struct {
	ComponentKey string `json:"component_key"`
	HostID       int64  `json:"host_id"`
	VersionID    int64  `json:"version_id"`
}

// handleUpgradePreview POST /api/deploy-plans/upgrade-preview（不落库：只算、不建版本不建单）。
func (s *Server) handleUpgradePreview(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	var req upgradePreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.ComponentKey == "" || req.HostID <= 0 || req.VersionID <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "component_key / host_id / version_id 必填", nil)
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配", nil)
		return
	}
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan([]string{req.ComponentKey},
		map[string]int64{req.ComponentKey: req.VersionID}, nil, []int64{req.HostID})
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	if err := deploy.ValidateUpgradePlan(s.DB, []string{req.ComponentKey}, resolved.Hosts, resolved); err != nil {
		s.renderUserError(c, err)
		return
	}
	comp := resolved.Components[req.ComponentKey]
	inst, err := s.DB.InstanceForDeployCheck(comp.ID, req.HostID)
	if err != nil || inst == nil || len(resolved.Hosts) == 0 {
		errBody(c, http.StatusUnprocessableEntity, "no_instance", "该主机上没有该组件的在册实例", nil)
		return
	}
	host := resolved.Hosts[0]
	pin := resolved.Versions[req.ComponentKey]
	out := gin.H{
		"component_key": req.ComponentKey, "host_id": host.ID, "host_name": host.Name, "instance_id": inst.ID,
		"current_version": inst.ExpectedVersion, "target_version": pin.Version, "target_version_id": pin.ID,
	}
	ci, reason, err := s.upgradeCarryInputsFor(req.ComponentKey, &host, inst)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if reason != "" {
		out["carry"] = nil
		out["carry_unavailable_reason"] = reason
	} else {
		baseOut := gin.H{"known": ci.Base != nil}
		if ci.Base != nil {
			baseOut["version_id"], baseOut["version_no"], baseOut["content"] = ci.Base.ID, ci.Base.VersionNo, ci.Base.Content
		}
		out["carry"] = gin.H{
			"target_id": ci.TargetID, "file_path": ci.FilePath, "format": ci.Format,
			"current": gin.H{"version_id": ci.Current.ID, "version_no": ci.Current.VersionNo, "status": ci.Current.Status,
				"origin": ci.Current.Origin, "is_active": ci.CurrentIsActive, "content": ci.Current.Content},
			"base":            baseOut,
			"render":          ci.Render,
			"mode":            ci.Plan.Mode,
			"hunks":           ci.Plan.Hunks,
			"template_changes": ci.Plan.TemplateChanges,
			"inputs_hash":     ci.Plan.InputsHash,
			"default_content": ci.Plan.Build(ci.Plan.DefaultAccept()),
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs()})
}

// prepareUpgradeCarry 建单侧：重算比对 → 按确认块生成内容 → 格式回读 → 落成新配置版本。
// 返回 (nil, true)=确认后内容与当前配置一致，本单不带配置；ok=false 时已写错误响应。
func (s *Server) prepareUpgradeCarry(c *gin.Context, u *model.UserAuth, req *createOrderRequest, keys []string, hosts []model.Host) (*model.UpgradeConfigCarry, bool) {
	in := req.ConfigCarry
	if len(keys) != 1 || len(hosts) != 1 {
		errBody(c, http.StatusUnprocessableEntity, "upgrade_carry_scope", "带配置升级一次只针对一台主机上的一个组件（多台请逐台升级）", nil)
		return nil, false
	}
	key, host := keys[0], hosts[0]
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil || comp == nil {
		errBody(c, http.StatusUnprocessableEntity, "unknown_component", "组件不在注册表: "+key, nil)
		return nil, false
	}
	inst, err := s.DB.InstanceForDeployCheck(comp.ID, host.ID)
	if err != nil || inst == nil {
		errBody(c, http.StatusUnprocessableEntity, "no_instance", "该主机上没有该组件的在册实例", nil)
		return nil, false
	}
	ci, reason, err := s.upgradeCarryInputsFor(key, &host, inst)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return nil, false
	}
	if reason != "" {
		errBody(c, http.StatusUnprocessableEntity, "upgrade_carry_unavailable", reason, nil)
		return nil, false
	}
	if in.TargetID != ci.TargetID || in.InputsHash != ci.Plan.InputsHash {
		errBody(c, http.StatusConflict, "upgrade_carry_stale",
			"配置在预览之后发生了变化（当前生效配置、模板或基线变了），请重新预览后再确认", gin.H{"target_id": ci.TargetID})
		return nil, false
	}
	accept := map[int]bool{}
	for _, id := range in.Accept {
		accept[id] = true
	}
	content := ci.Plan.Build(accept)
	if content == ci.Current.Content {
		return nil, true // 确认后与当前配置一致：不带配置（主机上的配置保持现状）
	}
	if err := configgen.ValidateArtifactParse(ci.Engine, content); err != nil {
		var ve *configgen.ValidationError
		details := []string{err.Error()}
		if errors.As(err, &ve) && len(ve.Details) > 0 {
			details = ve.Details
		}
		errBody(c, http.StatusUnprocessableEntity, "upgrade_carry_invalid",
			fmt.Sprintf("带过去的配置按 %s 格式回读失败，不许落版：请调整差异块取舍后重试", ci.Format), gin.H{"errors": details})
		return nil, false
	}
	cred := strings.Contains(content, "cred://")
	vr, _ := json.Marshal(map[string]any{
		"engine":   ci.Engine,
		"artifact": map[string]any{"engine": ci.Engine, "credential_bearing": cred},
		"upgrade_carry": map[string]any{
			"component_key": key, "host_id": host.ID, "target_version_id": req.Versions[key],
			"base_version_id": ci.Current.ID, "mode": ci.Plan.Mode, "accepted": in.Accept, "inputs_hash": ci.Plan.InputsHash,
		},
	})
	var basePtr *int64
	if ci.Current.TargetID == ci.TargetID {
		id := ci.Current.ID
		basePtr = &id
	}
	vid, created, err := s.DB.CreateGeneratedVersion(ci.TargetID, content, "upgrade-carry", basePtr, vr, &u.ID, actorOf(u))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return nil, false
	}
	if !created {
		if v, gerr := s.DB.GetConfigVersion(vid); gerr == nil && v != nil && v.Status != model.CVStatusGenerated && v.Status != model.CVStatusDraft {
			errBody(c, http.StatusUnprocessableEntity, "upgrade_carry_version_reuse",
				fmt.Sprintf("带过去的配置与历史版本 v%d（状态 %s）内容完全相同，版本状态机不允许复用旧版本；请调整差异块取舍，或不带配置升级", v.VersionNo, v.Status), nil)
			return nil, false
		}
	}
	return &model.UpgradeConfigCarry{
		HostID: host.ID, ComponentKey: key, TargetID: ci.TargetID, FilePath: ci.FilePath,
		VersionID: vid, BaseVersionID: ci.Current.ID, BaseIsActive: ci.CurrentIsActive, CredentialBearing: cred,
	}, true
}

// deploy_wizard_config.go —— 部署向导配置步（wizardcfg 线，2026-10-31 用户亲定需求）：
// POST /api/deploy-plans/config-preview —— 选完组件与主机后，按所选组件逐个展示「将要下发的
// 配置文件全文」（文件名+内容+每台所选主机落盘路径）。同源口径：展示内容=config_versions
// 某一行，建单携同一 config_version_id（POST /api/deploy-orders 的 configs），引擎
// stepDeployConfig 逐字落盘——预览所见与最终下发是同一 config_versions 行，前端禁止另拼
// 内容。编辑只走 WP-06 草稿通道（drafts→validate），落单闸在 deploy_orders.go：edited
// 草稿未校验或校验对象非当前内容一律 422。
//
// H9 增补（2026-11-23 用户亲令「全部要补」）：解析顺序三段——①实例目标已有版本优先钉
// （configgen 正式产物）；②deploy_plan 目标已有版本钉之；③都没有时按平台模板当场渲染
// 落版钉定（wizard_config_templates.go 注册表，全部 25 组件覆盖），向导开箱即见文件，
// 不再出现 no_engine/no_target/no_version 的空步。模板版在 Note 与 validation_result
// 双处显形（wizard_template 标记），正式产物出现后自动让位（第①段优先）。
//
// H13 增补（2026-11-24 用户亲令）：模板模式（template_mode=true）——不选主机也能进
// 配置步：按平台默认值渲染模板版、落 wizard_template 专用载体（不进绑主机钉定候选
// 池），条目带 template_mode 标记与「模板版·未绑主机」Note，validation_result 带
// unbound 标记；模板模式只生成模板、不建单（建单仍须选主机走原路径）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/deploy"
)

// wizardEngineOf 组件 key → configgen 引擎与其产物文件名（6.4.1 五引擎装配面，与
// resolveTarget 的载体文件名登记同源）。ok=false 即该组件无 configgen 生成语义。
func wizardEngineOf(key string) (engine, fileName, format string, ok bool) {
	switch key {
	case "snmp-exporter":
		return model.GenEngineSnmpYml, "snmp.yml", "yaml", true
	case "vmagent":
		return model.GenEngineVMAgent, "prometheus.yml", "yaml", true
	case "telegraf":
		return model.GenEngineTelegraf, "telegraf.conf", "conf", true
	case "telegraf-gnmi":
		return model.GenEngineTelegraf, "telegraf-gnmi.conf", "conf", true
	case "vmalert":
		return model.GenEngineVMAlert, "rules.yml", "yaml", true
		// categraf 不在此列（2026-11-25 本体升格为可部署组件）：向导配置步落主配置 config.toml
		// （平台模板，见 wizard_config_templates.go）；其 SNMP 插件配置 input.snmp/snmp.toml 仍由
		// 「配置生成」页按设备产出（external_generation_target 载体），不进部署单配置步。
	}
	return "", "", "", false
}

// credentialBearingOf 从版本 validation_result 的 artifact 外壳读 credential_bearing
// （生成链 buildArtifact 写入；0600 落盘判定与建单 ConfigPayloadRef.CredentialBearing 同一口径）。
func credentialBearingOf(vr json.RawMessage) bool {
	if len(vr) == 0 {
		return false
	}
	var doc struct {
		Artifact *struct {
			CredentialBearing bool `json:"credential_bearing"`
		} `json:"artifact"`
	}
	if json.Unmarshal(vr, &doc) == nil && doc.Artifact != nil {
		return doc.Artifact.CredentialBearing
	}
	return false
}

// versionIsWizardTemplate 版本是否为向导模板版（validation_result 双标记判定）。
func versionIsWizardTemplate(v *model.ConfigVersion) bool {
	if v == nil || len(v.ValidationResult) == 0 {
		return false
	}
	var doc struct {
		Artifact struct {
			WizardTemplate bool `json:"wizard_template"`
		} `json:"artifact"`
	}
	return json.Unmarshal(v.ValidationResult, &doc) == nil && doc.Artifact.WizardTemplate
}

// versionIsUnboundTemplate 版本是否为模板模式（未绑主机）渲染的模板版（H13）。
func versionIsUnboundTemplate(v *model.ConfigVersion) bool {
	if v == nil || len(v.ValidationResult) == 0 {
		return false
	}
	var doc struct {
		Artifact struct {
			Unbound bool `json:"unbound"`
		} `json:"artifact"`
	}
	return json.Unmarshal(v.ValidationResult, &doc) == nil && doc.Artifact.Unbound
}

// wizardWriteCredID 向导模板渲染的写入凭据解析：主机上 VM 入口
// （victoria-metrics/vmauth）实例的数据源 → 写入凭据档案 id；无则 0（模板不加凭据行）。
func (s *Server) wizardWriteCredID(hostID int64) int64 {
	for _, key := range []string{"victoria-metrics", "vmauth"} {
		inst, err := s.DB.InstanceByHostKey(hostID, key)
		if err != nil || inst == nil {
			continue
		}
		ds, err := s.DB.GetDatasourceByInstance(inst.ID)
		if err != nil || ds == nil {
			continue
		}
		if id, ok := s.DB.ResolveDatasourceWriteCredentialID(ds); ok {
			return id
		}
	}
	return 0
}

// handleDeployPlanConfigPreview 向导配置步预览（角色闸 operator/admin；viewer 403 走通用角色闸）。
// 注意：本端点自 H9 起带写副作用——无既有版本可钉时当场落模板版（审计经
// CreateGeneratedVersion 落账），这是「开箱即见文件」的定版实现，非纯读预览。
// templateSourceOf 以占位符上下文渲染「模板原文」（第 5 步双视图只读页签的数据源）：
// 主机名/主机地址/部署根目录/计划哈希全部用 {{…}} 哨兵值代入，渲染产物即未替换的
// 模板形状；flags 收集产物中实际出现的占位符种类。desc.Render 为 nil 时返回空。
func templateSourceOf(key string, desc wizardConfigDescriptor) (string, []string) {
	if desc.Render == nil {
		return "", nil
	}
	ctx := wizardTplCtx{
		Key:        key,
		DeployRoot: "{{部署根目录}}",
		PlanHash:   "{{计划哈希}}",
		Hosts: []wizardTplHost{
			{Name: "{{主机名}}", IP: "{{主机地址}}"},
			{Name: "{{主机名}}", IP: "{{主机地址}}"},
		},
	}
	src := desc.Render(ctx)
	flags := []string{}
	for _, probe := range []struct{ token, label string }{
		{"{{主机地址}}", "主机地址"},
		{"{{主机名}}", "主机名"},
		{"{{部署根目录}}", "部署根目录"},
		{"{{计划哈希}}", "计划哈希"},
	} {
		if strings.Contains(src, probe.token) {
			flags = append(flags, probe.label)
		}
	}
	return src, flags
}

// handleDeployPlanConfigFieldsParse POST /api/deploy-plans/config-fields
// 编辑器当前全文 → 右侧面板字段重解析（向导配置步左右同步）：config-preview 的
// fields 是进配置步时的一次性快照，左侧手改后不重解析面板永远停在旧值——本端点
// 与预览共用 extractWizardFields 提取器，纯读无副作用，前端防抖调用刷新面板。
func (s *Server) handleDeployPlanConfigFieldsParse(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	var req struct {
		ComponentKey string   `json:"component_key"`
		Content      string   `json:"content"`
		PlanKeys     []string `json:"plan_keys"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if req.ComponentKey == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "component_key 不可为空", nil)
		return
	}
	inPlan := map[string]bool{req.ComponentKey: true}
	for _, k := range req.PlanKeys {
		inPlan[k] = true
	}
	instKeys := map[string]bool{}
	if insts, ierr := s.DB.ListInstances(); ierr == nil {
		for _, in := range insts {
			instKeys[in.ComponentKey] = true
		}
	}
	fields := extractWizardFields(req.ComponentKey, req.Content, inPlan, instKeys)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"fields": fields}, "generated_at": nowMs()})
}

func (s *Server) handleDeployPlanConfigPreview(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req deployPlanPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if len(req.ComponentKeys) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "component_keys 不可为空", nil)
		return
	}
	if !req.TemplateMode && len(req.HostIDs) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_ids 不可为空（模板模式可免选主机：template_mode=true）", nil)
		return
	}
	var resolved *deploy.ResolvedPlan
	var err error
	if req.TemplateMode {
		// 模板模式：无主机解析（计划哈希=空主机集），版本钉定入参不生效（恒按平台默认值渲染）。
		resolved, err = (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, nil, nil, nil)
	} else {
		resolved, err = (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs)
	}
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	selHosts := map[int64]bool{}
	for _, h := range resolved.Hosts {
		selHosts[h.ID] = true
	}
	targets, err := s.DB.ListConfigTargets()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}

	type hostPath struct {
		HostID     int64  `json:"host_id"`
		HostName   string `json:"host_name"`
		RemotePath string `json:"remote_path"`
	}
	type cfgEntry struct {
		ComponentKey   string               `json:"component_key"`
		Engine         string               `json:"engine,omitempty"`
		FileName       string               `json:"file_name,omitempty"`
		Format         string               `json:"format,omitempty"`
		Coverage       string               `json:"coverage"` // pinned|no_engine|no_version（H9 后正常路径恒 pinned）
		TargetID       int64                `json:"target_id,omitempty"`
		Note           string               `json:"note,omitempty"`
		Version        *model.ConfigVersion `json:"version,omitempty"`
		Hosts          []hostPath           `json:"hosts"`
		Fields         []wizardFieldOut     `json:"fields,omitempty"`          // H10 右侧面板结构化字段（从钉定内容提取）
		TemplateMode   bool                 `json:"template_mode,omitempty"`   // H13：本条目为模板模式（未绑主机）产物
		TemplateSource string               `json:"template_source,omitempty"` // 第 5 步双视图：模板原文（占位符未替换，只读对照）
		TemplateFlags  []string             `json:"template_flags,omitempty"`  // 模板原文中出现的占位符标记
	}
	// pickVersion 目标下选版：active 优先，否则最新（version_no 降序首行）。
	pickVersion := func(targetID int64) (*model.ConfigVersion, bool, error) {
		vers, verr := s.DB.ListConfigVersionsOfTarget(targetID)
		if verr != nil {
			return nil, false, verr
		}
		if len(vers) == 0 {
			return nil, false, nil
		}
		meta := &vers[0]
		for i := range vers {
			if vers[i].Status == model.CVStatusActive {
				meta = &vers[i]
				break
			}
		}
		ver, gerr := s.DB.GetConfigVersion(meta.ID)
		if gerr != nil || ver == nil {
			return nil, false, fmt.Errorf("配置版本 %d 不可读", meta.ID)
		}
		return ver, true, nil
	}

	// H10：下一跳目标三态判定材料——本单组件集＋已有实例组件集。
	inPlan := map[string]bool{}
	for _, k := range resolved.OrderKeys {
		inPlan[k] = true
	}
	instKeys := map[string]bool{}
	if insts, ierr := s.DB.ListInstances(); ierr == nil {
		for _, in := range insts {
			instKeys[in.ComponentKey] = true
		}
	}

	entries := []cfgEntry{}
	for _, key := range resolved.OrderKeys {
		entry := cfgEntry{ComponentKey: key}
		hostRows := make([]hostPath, 0, len(resolved.Hosts))
		for _, h := range resolved.Hosts {
			hostRows = append(hostRows, hostPath{HostID: h.ID, HostName: h.Name,
				RemotePath: fmt.Sprintf("%s/etc/%s/config", s.Deploy.DeployRoot(), key)})
		}
		entry.Hosts = hostRows

		desc, hasDesc := wizardDescriptorOf(key)
		if !hasDesc {
			entry.Coverage = "no_engine"
			entry.Note = "该组件无 configgen 生成语义且无平台模板登记：本单不携配置落盘（引擎配置步如实跳过）"
			entries = append(entries, entry)
			continue
		}
		fileName, format := desc.FileName, desc.Format
		hasEngine := false
		if engine, _, _, hasEng := wizardEngineOf(key); hasEng {
			entry.Engine = engine
			hasEngine = true
		} else {
			entry.Engine = desc.Engine
		}
		entry.FileName, entry.Format = fileName, format
		// 双视图模板原文：模板登记即生成路径的组件（无 configgen 引擎）直接给出；
		// 五引擎组件的钉定内容来自 configgen 正式产物，其「原文」是引擎代码而非文本
		// 模板，不在此冒充——模板模式分支里内容确由 desc.Render 生成时再行给出。
		if !hasEngine {
			if src, flags := templateSourceOf(key, desc); src != "" {
				entry.TemplateSource, entry.TemplateFlags = src, flags
			}
		}

		// H13 模板模式：跳过①②③段——不查实例/计划目标，只在 wizard_template 专用
		// 载体上取或当场渲染未绑主机模板版（参数=平台默认值，主机上下文为空）。
		if req.TemplateMode {
			entry.TemplateMode = true
			// 模板模式下条目内容确由 desc.Render 生成，模板原文如实给出（五引擎组件同理）
			if src, flags := templateSourceOf(key, desc); src != "" {
				entry.TemplateSource, entry.TemplateFlags = src, flags
			}
			if desc.Render == nil {
				entry.Coverage = "no_version"
				entry.Note = "模板版·未绑主机：该组件无平台模板登记，无法生成模板版"
				entries = append(entries, entry)
				continue
			}
			tid, terr := s.DB.EnsureConfigTarget(nil, model.ConfigTargetCarrierWizardTemplate, fileName, format)
			if terr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", terr.Error(), nil)
				return
			}
			ver, found, perr := pickVersion(tid)
			if perr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", perr.Error(), nil)
				return
			}
			if !found {
				content := desc.Render(wizardTplCtx{Key: key, DeployRoot: s.Deploy.DeployRoot(), Hosts: nil, PlanHash: resolved.PlanHash})
				vr, _ := json.Marshal(map[string]any{
					"engine": desc.Engine,
					"artifact": map[string]any{
						"engine": desc.Engine, "credential_bearing": false, "wizard_template": true, "unbound": true,
					},
					"wizard_template": map[string]any{"component_key": key, "plan_hash": resolved.PlanHash, "unbound": true},
				})
				vid, _, cerr := s.DB.CreateGeneratedVersion(tid, content, "wizard-template", nil, vr, &u.ID, actorOf(u))
				if cerr != nil {
					errBody(c, http.StatusInternalServerError, "db_error", cerr.Error(), nil)
					return
				}
				nv, gerr := s.DB.GetConfigVersion(vid)
				if gerr != nil || nv == nil {
					errBody(c, http.StatusInternalServerError, "db_error", fmt.Sprintf("配置版本 %d 不可读", vid), nil)
					return
				}
				ver = nv
			}
			entry.Coverage = "pinned"
			entry.TargetID = tid
			entry.Version = ver
			entry.Note = "模板版·未绑主机：按平台默认值生成，未绑定任何主机，不可直接建单下发；选主机后重进本步生成绑主机渲染版"
			entry.Fields = extractWizardFields(key, ver.Content, inPlan, instKeys)
			entries = append(entries, entry)
			continue
		}

		// 第①段：实例目标已有版本 → 钉既有版本。候选=实例落在所选主机上的实例目标
		//（ 修 1：候选限同主机——跨主机「携同内容合法」旧口径即错投根因：主机身份
		// 承载配置（hostname/上报地址）跨主机携同必然身份错挂，他实例的 authored 配置
		// 禁作本主机部署的钉定候选）；同主机候选钉定前过装配与身份校验（validateWizard_
		// PinnedConfig， 修 2/修 3），不过=422 明确报因拒绝，禁静默钉定坏配置。
		var pinnedVer *model.ConfigVersion
		var pinnedTargetID int64
		candidates := []*model.ConfigTarget{}
		for i := range targets {
			t := &targets[i]
			if t.ComponentKey != key || t.FilePath != fileName || t.InstanceID == nil {
				continue
			}
			if inst, ierr := s.DB.GetInstanceByID(*t.InstanceID); ierr == nil && inst != nil && selHosts[inst.HostID] {
				candidates = append(candidates, t)
			}
		}
		for _, cand := range candidates {
			ver, found, perr := pickVersion(cand.ID)
			if perr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", perr.Error(), nil)
				return
			}
			if found {
				if verr := s.validateWizardPinnedConfig(key, desc, ver, resolved.Hosts, *cand.InstanceID); verr != nil {
					errBody(c, http.StatusUnprocessableEntity, verr.Code, verr.Message, verr.Details)
					return
				}
				pinnedVer, pinnedTargetID = ver, cand.ID
				break
			}
		}

		// 第②③段：deploy_plan 目标——已有版本钉之；没有且模板可渲染则当场落模板版。
		//  修 2/修 3：钉定前过装配与身份校验；共享载体上的他机渲染残留（未过身份/
		// 结构校验）不作钉定——按当前所选主机重新渲染落版并在 Note 显形拒绝原因（非静默）。
		if pinnedVer == nil {
			tid, terr := s.DB.EnsureConfigTarget(nil, model.ConfigTargetCarrierDeployPlan, fileName, format)
			if terr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", terr.Error(), nil)
				return
			}
			ver, found, perr := pickVersion(tid)
			if perr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", perr.Error(), nil)
				return
			}
			carrierRejected := ""
			if found {
				if verr := s.validateWizardPinnedConfig(key, desc, ver, resolved.Hosts, 0); verr != nil {
					carrierRejected = fmt.Sprintf("载体既有版本 #%d 未过装配/身份校验（%s）——不作钉定，已按当前所选主机重新渲染", ver.ID, verr.Message)
				} else {
					pinnedVer, pinnedTargetID = ver, tid
					if versionIsWizardTemplate(ver) {
						entry.Note = "平台模板默认版（已落版）：内容按所选主机与部署根目录渲染，可在本步编辑（草稿校验后建单）；正式版经「配置生成」页生成后重进本步优先钉定"
					}
				}
			}
			if pinnedVer == nil && desc.Render != nil {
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
						// ：模板产物含 cred:// 引用即凭据承载（落盘 0600），
						// 不许写死 false——回填后文件里是明文口令。
						"engine": desc.Engine, "credential_bearing": strings.Contains(content, "cred://"), "wizard_template": true,
					},
					"wizard_template": map[string]any{"component_key": key, "plan_hash": resolved.PlanHash},
				})
				vid, _, cerr := s.DB.CreateGeneratedVersion(tid, content, "wizard-template", nil, vr, &u.ID, actorOf(u))
				if cerr != nil {
					errBody(c, http.StatusInternalServerError, "db_error", cerr.Error(), nil)
					return
				}
				nv, gerr := s.DB.GetConfigVersion(vid)
				if gerr != nil || nv == nil {
					errBody(c, http.StatusInternalServerError, "db_error", fmt.Sprintf("配置版本 %d 不可读", vid), nil)
					return
				}
				pinnedVer, pinnedTargetID = nv, tid
				if carrierRejected != "" {
					entry.Note = "平台模板默认版：" + carrierRejected + "，可在本步编辑（草稿校验后建单）；正式版经「配置生成」页生成后重进本步优先钉定"
				} else {
					entry.Note = "平台模板默认版：已按所选主机与部署根目录生成并落版，可在本步编辑（草稿校验后建单）；正式版经「配置生成」页生成后重进本步优先钉定"
				}
			}
		}

		if pinnedVer == nil {
			entry.Coverage = "no_version"
			entry.Note = "该组件尚无可钉定版本且无模板登记：本单不携配置落盘"
			entries = append(entries, entry)
			continue
		}
		entry.Coverage = "pinned"
		entry.TargetID = pinnedTargetID
		entry.Version = pinnedVer
		entry.Fields = extractWizardFields(key, pinnedVer.Content, inPlan, instKeys)
		entries = append(entries, entry)
	}

	respNote := ""
	if req.TemplateMode {
		respNote = "模板模式：全部条目为「模板版·未绑主机」（落 wizard_template 专用载体，validation_result 带 unbound 标记），" +
			"参数为平台默认值、主机上下文为空；模板版只供查看/编辑参考，不可直接建单下发，建单须选主机走绑主机路径。"
	}
	c.JSON(http.StatusOK, gin.H{
		"plan_hash":     resolved.PlanHash,
		"configs":       entries,
		"template_mode": req.TemplateMode,
		"generated_at":  nowMs(),
		"template_note": respNote,
		"note": "同源口径：pinned 项展示的版本即建单 configs 钉定的 config_version_id，引擎对单内每台主机逐字落盘" +
			"（含凭据产物落盘为 cred:// 回填态，平台账面与哈希以引用记法为准）；修改只走 WP-06 草稿通道并经 validate，" +
			"edited 草稿未校验或校验对象非当前内容，建单 422 拦截。无既有版本可钉的组件由平台模板当场生成默认版" +
			"（validation_result 带 wizard_template 标记、条目 Note 显形），正式产物生成后优先于模板版钉定",
	})
}

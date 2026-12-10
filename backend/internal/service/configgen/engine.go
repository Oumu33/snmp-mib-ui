// engine.go —— 配置生成引擎入口与校验编排（T13；DESIGN §9 + SPEC 6.4 逐条）。
// 分两类语义禁混（6.4.1）：原生采集类 ×3（snmp.yml→snmp_exporter；采集配置→telegraf/categraf）
// + 抓取类 ×1（vmagent 只产 scrape，目标指向已选 exporter 实例带 module/auth 参数，缺实例校验拦截禁悬空配置）。
// 生成永远只产新 draft（origin=generated，status=generated），不直达 active；dispatch 归 WP-04。
package configgen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/upstream"
)

// shortFingerprint sha256 短指纹（12 位；与 api 层同尺）。
func shortFingerprint(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// Service 生成引擎服务。
type Service struct {
	DB              *repo.DB
	ExporterVersion string // 生成引擎基准版本（定版点 1：v0.31.0；换版联动复核见 CheckVersionCompat）
	Modules         []string
	// VMBaseURL 入库验证的 VictoriaMetrics 查询基址——与部署终判证据源同一
	// 配置面（server.yaml deploy.verify_vm_base_url），装配侧经 SetVMBaseURL 注入；
	// 空=缺省本机共置 127.0.0.1:8428（与 deploy.defaultVMBaseURL 同值同口径）。
	VMBaseURL string
}

// SetVMBaseURL 注入 VM 查询基址（main 装配：cfg.Deploy.VerifyVMBaseURL）。
func (s *Service) SetVMBaseURL(u string) { s.VMBaseURL = u }

// New 构造（modules 缺省全量）。
func New(db *repo.DB, exporterVersion string, modules []string) *Service {
	if exporterVersion == "" {
		exporterVersion = model.BaselineExporterVersion
	}
	return &Service{DB: db, ExporterVersion: exporterVersion, Modules: modules}
}

// Request 生成请求（POST /api/configgen）。
type Request struct {
	Engine           string    `json:"engine"`             // snmp_yml|vmagent|telegraf|categraf|vmalert
	DeviceIDs        []int64   `json:"device_ids"`         // 生成覆盖的设备（engine=vmalert 不适用——告警规则不按设备装配）
	TargetInstanceID *int64    `json:"target_instance_id"` // snmp_yml/vmagent/telegraf/vmalert 载体实例
	ExternalTarget   *struct { // categraf 载体（external_generation_target——0006 迁移差异上报口径）
		FilePath string `json:"file_path"`
		Format   string `json:"format"`
	} `json:"external_target"`
	ExporterVersion string   `json:"exporter_version"` // 缺省 v0.31.0；与 version_id 并给时以 version_id 为准（VS-5）
	VersionID       *int64   `json:"version_id"`       // 所用组件版本（VS-5 选版即生效：VersionPicker 选定，禁手填版本号）
	Modules         []string `json:"modules"`          // 缺省=设备涉及全模块
	UseDefaultSet   *bool    `json:"use_default_set"`  // 缺省 true
	DryRun          bool     `json:"dry_run"`          // 只校验+预览，不落版本
	RulesYAML       string   `json:"rules_yaml"`       // engine=vmalert 必填：告警规则原文（产物=作者原文逐字，生成链不代改一字——14.1.4）
}

// ComponentVersionUsed 生成所用组件版本全表（VS-5：生成结果页头呈现——版本号/官方来源/sha256
// 短指纹/默认标/入库时刻，后端落账真值，不由前端拼装冒充）。
type ComponentVersionUsed struct {
	VersionID    int64  `json:"version_id"`
	ComponentKey string `json:"component_key"`
	Version      string `json:"version"`
	SourceURL    string `json:"source_url"`
	SHA256Short  string `json:"sha256_short"`
	IsDefault    int    `json:"is_default"`
	CreatedAt    int64  `json:"created_at"`
}

// Result 生成结果（content=整文件组装预览（凭据引用记法）；artifact=产物元数据）。
type Result struct {
	Engine           string                  `json:"engine"`
	DryRun           bool                    `json:"dry_run"`
	Target           *model.ConfigTarget     `json:"target,omitempty"`
	Version          *repo.ConfigVersionMeta `json:"version,omitempty"`
	ComponentVersion *ComponentVersionUsed   `json:"component_version,omitempty"` // 所用组件版本全表（VS-5 页头呈现）
	Content          string                  `json:"content"`
	ContentHash      string                  `json:"content_hash"`
	Artifact         json.RawMessage         `json:"artifact"`
	Diff             *ModuleDiff             `json:"diff,omitempty"`
	Overhead         *OverheadAccount        `json:"overhead"`
	Created          bool                    `json:"created"` // false=同内容幂等返回既有版本
	Notes            []string                `json:"notes"`
	// WriteDest REWORK-ASSOC.md 口径二：engine=vmagent 时同批产出的写入指向旗标版本
	// （remoteWrite.url，源=已注册的 vmagent/remote_write component_links；非 vmagent
	// 引擎时为空）。Missing=true 表示未选写入目的地——订单计划/前端必须显形此态，不许
	// 静默当作"按缺省处理"。
	WriteDest *WriteDestResult `json:"write_dest,omitempty"`
	// WriterDest 向导改造包（2026-12-05）：engine=categraf 时同批产出的写入
	// 指向第二产物（本体 config.toml 的 [[writers]] 段按 categraf/writer_url
	// 关联渲染的新版本）；无关联/无本体基线时为空（Notes 说明），非 categraf
	// 引擎时为空。结构复用 WriteDestResult（URLs=writer 地址集）。
	WriterDest *WriteDestResult `json:"writer_dest,omitempty"`
}

// WriteDestResult 写入指向旗标产物（REWORK-ASSOC.md 口径二）。
type WriteDestResult struct {
	Target  *model.ConfigTarget     `json:"target,omitempty"`
	Version *repo.ConfigVersionMeta `json:"version,omitempty"`
	Content string                  `json:"content"`
	URLs    []string                `json:"remote_write_urls"`
	Missing bool                    `json:"missing"` // true=未选写入目的地，数据不会推送到任何 VM
	Created bool                    `json:"created"`
}

// engineComponentKey 生成引擎→组件 key（VS-5：生成入参必须钉所用组件版本；
// vmalert 产物=作者原文、不按组件装配版本参数——version_id 可选，给了即校验并落全表）。
var engineComponentKey = map[string]string{
	model.GenEngineSnmpYml:  "snmp-exporter",
	model.GenEngineVMAgent:  "vmagent",
	model.GenEngineTelegraf: "telegraf",
	model.GenEngineCategraf: "categraf",
	model.GenEngineVMAlert:  "vmalert",
}

// resolveComponentVersion VS-5 选版即生效：version_id 解析为已锁版（必须存在且归属引擎对应
// 组件；可选项唯一口径=GET /api/components/:key/versions）。四采集引擎在组件有锁版时必填
// （版本影响模板/参数与 version_compat 基准）；无可钉之版两类——组件零锁版（浮动 tag 不入
// 版本库口径）与引擎定版不入注册表（categraf：SPEC 10.1.3 禁造组件记录 → external_
// generation_target 载体）——硬卡即生成链回退，version_id 缺省放行并由调用注记显形（差异
// 登记报告）；定版入注册表引擎的组件行缺失属登记面损坏，保持 invalid_reference 不静默；
// vmalert 产物=作者原文，version_id 可选。
func (s *Service) resolveComponentVersion(req *Request) (*model.ComponentVersion, string, error) {
	key := engineComponentKey[req.Engine]
	if key == "" {
		return nil, "", nil
	}
	if req.VersionID == nil {
		if req.Engine == model.GenEngineVMAlert {
			return nil, "", nil
		}
		comp, err := s.DB.GetComponentByKey(key)
		if err != nil {
			return nil, "", err
		}
		if comp == nil {
			if req.Engine == model.GenEngineCategraf {
				// categraf 定版不在组件注册表（禁造组件记录，external_generation_target 载体）：
				// 组件行必缺非登记面损坏——零锁版无可钉之版，缺省放行（调用注记显形）
				return nil, key, nil
			}
			return nil, "", &ValidationError{Code: "invalid_reference", Message: "组件不存在: " + key}
		}
		if req.Engine == model.GenEngineCategraf {
			// 2026-11-25 categraf 本体升格为可部署组件后组件行在册：其 SNMP 插件配置生成不依赖
			// 本体版本（引擎按基准版本 BaselineCategrafVersion 产出），未传 version_id 照旧放行，
			// 采集配置生成链行为不变（调用注记显形）。
			return nil, key, nil
		}
		n, err := s.DB.CountVersions(comp.ID)
		if err != nil {
			return nil, "", err
		}
		if n == 0 {
			return nil, key, nil // 零锁版组件：无可钉之版，缺省放行（调用注记显形）
		}
		return nil, "", &ValidationError{Code: "bad_request", Message: fmt.Sprintf(
			"version_id 必填（VS-5 选版即生效：生成入参必须钉所用 %s 组件版本——版本经 VersionPicker 下拉选定，禁手填版本号；可选项=GET /api/components/%s/versions）", key, key)}
	}
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil {
		return nil, "", err
	}
	if comp == nil {
		if req.Engine == model.GenEngineCategraf {
			// 定版不入注册表 → 不存在可钉之版：传 version_id 即误用，如实拒绝不静默忽略
			//（选版即生效纪律：给了即校验，禁悄悄丢弃）
			return nil, "", &ValidationError{Code: "invalid_reference", Message: fmt.Sprintf(
				"组件 %s 不在注册表（定版禁造组件记录，零锁版无可钉之版）——version_id 缺省生成，不得传 version_id", key)}
		}
		return nil, "", &ValidationError{Code: "invalid_reference", Message: "组件不存在: " + key}
	}
	v, err := s.DB.GetVersionByID(comp.ID, *req.VersionID)
	if err != nil {
		return nil, "", err
	}
	if v == nil {
		return nil, "", &ValidationError{Code: "invalid_reference", Message: fmt.Sprintf(
			"version_id %d 不存在或不归属组件 %s（可选项=已锁版唯一口径 versions 接口；官方已发未锁版须先走入库，D1 锁版闸不放开）", *req.VersionID, key)}
	}
	return v, key, nil
}

// Generate 生成主流程：设备计划 → 引擎装配 → 校验 → diff → 落版本（draft）。
func (s *Service) Generate(req *Request, actor repo.AuditActor) (*Result, error) {
	switch req.Engine {
	case model.GenEngineSnmpYml, model.GenEngineTelegraf, model.GenEngineCategraf:
		if len(req.DeviceIDs) == 0 {
			return nil, &ValidationError{Code: "bad_request", Message: "device_ids 必填（生成总是对具体设备的勾选集/默认集负责）"}
		}
	case model.GenEngineVMAgent:
		// vmagent 允许零设备生成（纯组件输出抓取面——R-5 补齐）：零设备且零组件 job 在装配层
		// 拦截（禁零 job 空抓取配置）；混装（设备 job + 组件 job）同样合法。
	case model.GenEngineVMAlert:
		// 告警规则产物（round12 14.1）：不按设备装配——device_ids 传入即拒（防误用口径漂移）
		if strings.TrimSpace(req.RulesYAML) == "" {
			return nil, &ValidationError{Code: "bad_request", Message: "engine=vmalert 必须提供 rules_yaml（告警规则原文；生成链只校验与落版本，不代写规则——14.1.4 只拦截不代修）"}
		}
		if len(req.DeviceIDs) > 0 {
			return nil, &ValidationError{Code: "bad_request", Message: "engine=vmalert 不接受 device_ids（告警规则不按设备装配；规则引用哪台设备由规则作者以 device_id 标签匹配器决定）"}
		}
	default:
		return nil, &ValidationError{Code: "bad_request", Message: "engine 只许 snmp_yml|vmagent|telegraf|categraf|vmalert（6.4.1 四采集目标 + round12 14.1 告警规则增补，语义分三类禁混）"}
	}
	if req.ExporterVersion != "" {
		s.ExporterVersion = req.ExporterVersion
	}
	if req.Modules != nil {
		s.Modules = req.Modules
	}
	// VS-5 选版即生效：version_id 钉版（已锁版唯一口径）优先于 exporter_version 手填——
	// version_compat 基准与产物 artifact.exporter_version 随所用组件版本走
	compVer, compKey, err := s.resolveComponentVersion(req)
	if err != nil {
		return nil, err
	}
	versionOverrideNote := ""
	if compVer != nil {
		if req.ExporterVersion != "" && req.ExporterVersion != compVer.Version {
			versionOverrideNote = fmt.Sprintf("exporter_version=%s 与 version_id 钉版并给：以 version_id 为准（VS-5 选版即生效）", req.ExporterVersion)
		}
		s.ExporterVersion = compVer.Version
	}
	// 设备计划（含 ④pending/⑤黑名单/定义数上限/归属校验；engine=vmalert 无设备计划）
	plans := make([]*DevicePlan, 0, len(req.DeviceIDs))
	seen := map[int64]bool{}
	for _, id := range req.DeviceIDs {
		if seen[id] {
			return nil, &ValidationError{Code: "bad_request", Message: "device_ids 含重复设备"}
		}
		seen[id] = true
		dev, err := s.DB.GetDeviceFull(id)
		if err != nil {
			return nil, err
		}
		if dev == nil {
			return nil, &ValidationError{Code: "invalid_reference", Message: fmt.Sprintf("设备 %d 不存在", id)}
		}
		var credFull *repo.CredentialFull
		if dev.CredentialID != nil {
			credFull, err = s.DB.GetCredentialFullByID(*dev.CredentialID)
			if err != nil {
				return nil, err
			}
		}
		dp, err := s.planForDevice(dev, credFull, req.Engine)
		if err != nil {
			return nil, err
		}
		plans = append(plans, dp)
	}
	//  修 1 设备分配闸：engine=categraf 生成时设备集必须锚定目标实例所属主机——
	// 全体设备共享唯一采集归属实例（锚实例），且每台设备 host_id == 锚实例所属主机；
	// 跨实例/跨主机混装一律拒绝，禁借用其他实例的设备集。
	var anchor *CategrafAnchor
	if req.Engine == model.GenEngineCategraf {
		anchor, err = s.deriveCategrafAnchor(plans)
		if err != nil {
			return nil, err
		}
	}
	// 引擎级目标校验（缺 exporter 实例拦截/载体匹配）
	target, err := s.resolveTarget(req, plans)
	if err != nil {
		return nil, err
	}
	// 装配（分引擎；assembler 第二返回值是预留位，产物元数据统一由 buildArtifact 承载）
	var content string
	switch req.Engine {
	case model.GenEngineSnmpYml:
		content, _, err = s.assembleSnmpYml(plans)
	case model.GenEngineVMAgent:
		content, _, err = s.assembleVMAgent(plans, target)
	case model.GenEngineTelegraf:
		content, _, err = s.assembleTelegraf(plans, target)
	case model.GenEngineCategraf:
		content, _, err = s.assembleCategraf(plans)
	case model.GenEngineVMAlert:
		content = req.RulesYAML // 产物=作者原文逐字（装配即原文；生成链不代改一字——14.1.4）
	}
	if err != nil {
		return nil, err
	}
	// 产物回读解析（指令项 1：装配后按目标语法回读；解析失败=版本禁落库，dry-run 同样拦截——
	// 不可解析的产物既不许入库也不许以「可生成」假象放行预览）
	if err := ValidateArtifactParse(req.Engine, content); err != nil {
		return nil, err
	}
	//  修 3 身份自洽闸（装配时点）：categraf 产物身份字段必须指向锚实例自身，产物文本
	// 无他机主机名/他实例名；任一不过=拒绝落版（dry-run 同样拦截——身份污染产物不许以
	// 「可生成」假象放行预览）
	if req.Engine == model.GenEngineCategraf {
		if err := s.ValidateCategrafProductIdentity(content, anchor, plans); err != nil {
			return nil, err
		}
	}
	// 告警规则绑定校验（round12 14.1：生成装配后、落版本前，与回读解析同层、共用校验报告；
	// 事实源固定三处；**无放行口**——Request 无跳过字段，storeDraft 存储硬闸二次无条件复跑）
	var binding *AlertBindingReport
	if req.Engine == model.GenEngineVMAlert {
		src, err := s.AlertBindingSources()
		if err != nil {
			return nil, err
		}
		binding = ValidateAlertRuleBindings(content, src)
		if !binding.Pass {
			return nil, bindingViolationError(binding)
		}
	}
	// ② module 引用闭合（vmagent 对 exporter 现有 snmp.yml 产物）
	if req.Engine == model.GenEngineVMAgent {
		if err := s.checkModuleClosure(plans, target); err != nil {
			return nil, err
		}
		// REWORK-ASSOC.md 口径一：抓取指向真消费——核验设备集共享的采集归属 exporter
		// 的 scraped_by_vmagent 关联是否已指向另一台 vmagent（冲突即拒绝，不静默代写）。
		if err := s.checkScrapedByVMAgentAssocConflict(plans, target); err != nil {
			return nil, err
		}
	}
	// diff（module 粒度，对现行 active/最新版本）；告警规则无 module 粒度——diff=nil（整文件
	// 内容哈希对账归 dispatch 闸一，规则语义 diff 靠下发前人工确认兜底——SPEC 8.2 vmalert 变体）。
	//  修 1（基底锚过滤）：categraf 外部载体目标按 file_path 全局共享，基底只许取
	// 同锚（同目标实例）版本——其他实例的 authored 基底禁入本实例生成链。
	base := s.latestVersionForAnchor(target, req.Engine, anchor)
	var diff *ModuleDiff
	if req.Engine != model.GenEngineVMAlert {
		diff = diffAgainst(content, s.engineModules(plans, req.Engine), base)
		// ③ 删 OID 显形（将停止采集清单+受影响设备数）
		if len(diff.StoppedCollection) > 0 {
			affected := diff.AffectedDevices
			if affected == 0 && len(plans) > 0 {
				affected = len(plans)
			}
			diff.StoppedNote = fmt.Sprintf("本产物相对基准将停止采集 %d 个对象定义，受影响设备 %d 台（8.3 ③ 内容完整性；下发前强制 diff 显形——闸四归 WP-04）",
				len(diff.StoppedCollection), affected)
		}
	}
	// 开销账（勾的那一刻算）；告警规则无采集开销账
	var overhead *OverheadAccount
	if req.Engine != model.GenEngineVMAlert {
		overhead = s.overhead(plans)
	}
	notes := s.engineNotes(req, plans)
	// 组件输出抓取面元数据（R-5 补齐面）：vmagent 产物附 job 名清单进 artifact 与随行注记
	var compJobs []vmCompJob
	if req.Engine == model.GenEngineVMAgent {
		compJobs, err = s.vmagentComponentJobs(target)
		if err != nil {
			return nil, err
		}
		if len(compJobs) > 0 {
			names := make([]string, 0, len(compJobs))
			for _, j := range compJobs {
				names = append(names, fmt.Sprintf("%s:%d", j.JobName, j.Port))
			}
			notes = append(notes, fmt.Sprintf("组件输出抓取面（R-5 补齐）%d 个 job：%s——job 名与端口按 真机实测口径（内部台账 R-5），目标=载体实例同主机 127.0.0.1；blackbox 探测目标=同主机 victoria-metrics", len(compJobs), strings.Join(names, "、")))
		}
	}
	// validation_result={checks:[五项 P0 可做项结果], artifact:{产物元数据}}（DESIGN §3.5 列语义）
	rawArtifact := s.buildArtifact(req.Engine, plans, content, notes, compJobs, anchor)
	checks := []map[string]string{
		{"code": "pending_oid", "result": "pass", "note": "④ 待核 OID 不进生成集（拦截在计划层）"},
		{"code": "blacklist_walk", "result": "pass", "note": "⑤ 大表黑名单/整树 walk 拦截在计划层"},
		{"code": "object_defs_budget", "result": "pass", "note": "单设备定义数 ≤60（6.3.4）"},
		{"code": "attribution_unique", "result": "pass", "note": "采集归属唯一（单实例字段结构防双采，6.3.3）"},
		{"code": "version_compat", "result": "pass", "note": "auth 组合在 " + s.ExporterVersion + " 矩阵内（6.4.2.4）"},
		{"code": "artifact_readback_parse", "result": "pass", "note": "产物回读解析通过（snmp.yml/vmagent/vmalert=YAML、telegraf/categraf=TOML；解析失败版本禁落库）"},
	}
	if req.Engine == model.GenEngineCategraf {
		checks = append(checks, map[string]string{"code": "identity_selfcheck", "result": "pass",
			"note": fmt.Sprintf("categraf 产物身份自洽通过（ 修 3）：锚实例=%d（%s，主机=%s/%s）——collector_instance 标签/agents 设备集/产物文本三方自检，他机主机名/身份字样出现即判失败拒绝落版（装配时点+存储硬闸双保险）",
				anchor.InstanceID, anchor.InstanceName, anchor.HostName, anchor.HostIP)})
	}
	if req.Engine == model.GenEngineVMAgent {
		checks = append(checks, map[string]string{"code": "module_closure", "result": "pass", "note": "② module 引用闭合（对 exporter 现有 snmp.yml 产物）"})
	}
	if binding != nil {
		checks = append(checks, map[string]string{"code": "alert_rule_binding", "result": "pass",
			"note": fmt.Sprintf("告警规则绑定校验通过（round12 14.1）：%d 条规则、引用指标 %d 个/标签 %d 个；未声明引用在落版本前硬拦，无放行口", binding.RulesScanned, binding.MetricRefs, binding.LabelRefs)})
	}
	if diff != nil && len(diff.StoppedCollection) > 0 {
		checks = append(checks, map[string]string{"code": "content_integrity", "result": "pass_with_deletions", "note": diff.StoppedNote})
	}
	wrapped, _ := json.Marshal(map[string]any{"checks": checks, "artifact": json.RawMessage(rawArtifact)})
	res := &Result{Engine: req.Engine, DryRun: req.DryRun, Target: target, Content: content,
		Artifact: wrapped, Diff: diff, Overhead: overhead, Notes: notes}
	// VS-5 页头版本全表：后端落账真值（版本号/官方来源/sha256 短指纹/默认标/入库时刻）
	if compVer != nil {
		res.ComponentVersion = &ComponentVersionUsed{
			VersionID: compVer.ID, ComponentKey: compKey, Version: compVer.Version,
			SourceURL:   upstream.ReleaseURL(compKey, compVer.Version),
			SHA256Short: shortFingerprint(compVer.ImageDigest), IsDefault: compVer.IsDefault,
			CreatedAt: compVer.CreatedAt,
		}
		res.Notes = append(res.Notes, fmt.Sprintf(
			"选版即生效（VS-5）：所用 %s 组件版本 %s（version_id=%d，sha256 %s，默认版标记=%d）；版本间模板/参数差异（若组件有）经 diff 通道呈现",
			compKey, compVer.Version, compVer.ID, shortFingerprint(compVer.ImageDigest), compVer.IsDefault))
		if versionOverrideNote != "" {
			res.Notes = append(res.Notes, versionOverrideNote)
		}
	} else if compKey != "" && req.VersionID == nil && req.Engine != model.GenEngineVMAlert {
		if req.Engine == model.GenEngineCategraf {
			if comp, _ := s.DB.GetComponentByKey(compKey); comp != nil {
				res.Notes = append(res.Notes, fmt.Sprintf(
					"%s SNMP 插件配置不钉本体版本（external_generation_target 载体）——version_id 缺省生成；引擎基准版本 %s", compKey, model.BaselineCategrafVersion))
			} else {
				res.Notes = append(res.Notes, fmt.Sprintf(
					"%s 不在组件注册表（定版禁造组件记录，external_generation_target 载体）——零锁版 version_id 缺省生成；引擎基准版本 %s", compKey, model.BaselineCategrafVersion))
			}
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf(
				"%s 组件零锁版（浮动 tag 不入版本库口径）——version_id 缺省生成；版本线锁版入库后，生成须钉版（VS-5）", compKey))
		}
	}
	// REWORK-ASSOC.md 口径二：写入指向同批产出（真进配置版本，不降级为只改旗标关联行）。
	// target.InstanceID 对 vmagent 引擎必非空（resolveTarget 的 target_required 校验已挡）。
	if req.Engine == model.GenEngineVMAgent && target.InstanceID != nil {
		wd, werr := s.generateVMAgentWriteDest(*target.InstanceID, actor, req.DryRun)
		if werr != nil {
			return nil, werr
		}
		res.WriteDest = wd
		if wd.Missing {
			res.Notes = append(res.Notes, "写入指向：未选写入目的地——这台 vmagent 当前不会把数据推送到任何 VM（显式留空，非缺省静默）")
		} else {
			res.Notes = append(res.Notes, fmt.Sprintf("写入指向：%s", strings.Join(wd.URLs, "、")))
		}
	}
	// 向导改造包：categraf 写入指向第二产物（本体 config.toml [[writers]] 按关联渲染）。
	if req.Engine == model.GenEngineCategraf && anchor != nil {
		wd, werr := s.generateCategrafWriteDest(anchor, actor, req.DryRun)
		if werr != nil {
			return nil, werr
		}
		if wd != nil {
			res.WriterDest = wd
			res.Notes = append(res.Notes, fmt.Sprintf("写入指向：categraf 本体 [[writers]] 已按关联渲染（%s）——第二产物落本体 config.toml 新版本，下发走本体 target", strings.Join(wd.URLs, "、")))
		} else {
			res.Notes = append(res.Notes, "写入指向：未选 categraf/writer_url 关联或本体 config.toml 尚无版本基线——[[writers]] 维持部署模板现状（在确认关联步选定后重新生成即出第二产物）")
		}
	}
	if req.DryRun {
		return res, nil
	}
	vid, created, err := s.storeDraft(req, target, base, content, wrapped, actor)
	if err != nil {
		return nil, err
	}
	ver, err := s.DB.ListConfigVersionsOfTarget(target.ID)
	if err != nil {
		return nil, err
	}
	for i := range ver {
		if ver[i].ID == vid {
			res.Version = &ver[i]
			break
		}
	}
	res.Created = created
	res.ContentHash = res.Version.ContentHash
	return res, nil
}

// storeDraft 落版本（draft）——**存储硬闸**：入库前再执行一次产物回读解析（与装配后的 fail-fast 双保险），
// 解析失败即拒绝且不留任何版本行（指令项 1 的可单测闸门）。告警规则（engine=vmalert）同闸加跑一次
// 绑定校验（round12 14.1：**无放行口**——不依赖调用方是否跑过链上校验，存储层无条件复跑；
// 绑定不过同样拒绝且不留任何版本行）。 修 3：categraf 同闸按 DeviceIDs 现取重推锚并
// 复跑身份自洽闸（与装配时点独立重推——装配与落库之间设备归属/主机档案若变更，以落库时点
// 口径判败拒绝，禁带污染落版）。幂等：同目标同内容返回既有版本。
func (s *Service) storeDraft(req *Request, target *model.ConfigTarget, base *repo.ConfigVersionMeta,
	content string, artifact json.RawMessage, actor repo.AuditActor) (int64, bool, error) {
	if err := ValidateArtifactParse(req.Engine, content); err != nil {
		return 0, false, err
	}
	if req.Engine == model.GenEngineVMAlert {
		if err := s.requireAlertBindingsPass(content); err != nil {
			return 0, false, err
		}
	}
	if req.Engine == model.GenEngineCategraf && len(req.DeviceIDs) > 0 {
		plansLite := make([]*DevicePlan, 0, len(req.DeviceIDs))
		for _, id := range req.DeviceIDs {
			dev, err := s.DB.GetDeviceFull(id)
			if err != nil {
				return 0, false, err
			}
			if dev == nil {
				return 0, false, &ValidationError{Code: "invalid_reference", Message: fmt.Sprintf("设备 %d 不存在（存储硬闸现取重推）", id)}
			}
			plansLite = append(plansLite, &DevicePlan{Device: dev})
		}
		anchor, err := s.deriveCategrafAnchor(plansLite)
		if err != nil {
			return 0, false, err
		}
		if err := s.ValidateCategrafProductIdentity(content, anchor, plansLite); err != nil {
			return 0, false, err
		}
	}
	return s.DB.CreateGeneratedVersion(target.ID, content, req.Engine, versionIDOf(base), artifact, nil, actor)
}

// requireAlertBindingsPass 存储硬闸的绑定校验复跑（事实源现取——字典在装配与落库之间若有变更，
// 以落库时点口径为准；不通过返回 ValidationError{code=alert_binding_violations}）。
func (s *Service) requireAlertBindingsPass(content string) error {
	src, err := s.AlertBindingSources()
	if err != nil {
		return err
	}
	rep := ValidateAlertRuleBindings(content, src)
	if !rep.Pass {
		return bindingViolationError(rep)
	}
	return nil
}

// resolveTarget 目标解析（载体两形态；引擎-载体匹配校验）。
func (s *Service) resolveTarget(req *Request, plans []*DevicePlan) (*model.ConfigTarget, error) {
	switch req.Engine {
	case model.GenEngineSnmpYml:
		if req.TargetInstanceID == nil {
			return nil, &ValidationError{Code: "target_required", Message: "snmp.yml 生成必须指定 target_instance_id（snmp-exporter 实例）——禁生成悬空配置（6.4.1）"}
		}
		return s.instanceTarget(*req.TargetInstanceID, "snmp-exporter", "snmp.yml", "yaml",
			"缺 snmp-exporter 实例：校验拦截（6.4.1 缺 exporter 实例禁悬空配置）")
	case model.GenEngineVMAgent:
		if req.TargetInstanceID == nil {
			return nil, &ValidationError{Code: "target_required", Message: "vmagent 生成必须指定 target_instance_id（vmagent 实例）"}
		}
		return s.instanceTarget(*req.TargetInstanceID, "vmagent", "prometheus.yml", "yaml",
			"vmagent 实例不匹配（抓取类产物只落 vmagent 实例；vmagent 无原生 SNMP——6.4.1 禁混）")
	case model.GenEngineVMAlert:
		// 告警规则载体（round12 14.1）：vmalert 实例，config_kind=告警规则（生效矩阵 reload 行在册）
		if req.TargetInstanceID == nil {
			return nil, &ValidationError{Code: "target_required", Message: "vmalert 规则生成必须指定 target_instance_id（vmalert 实例）"}
		}
		return s.instanceTarget(*req.TargetInstanceID, "vmalert", "rules.yml", "yaml",
			"vmalert 实例不匹配（告警规则产物只落 vmalert 实例；config_kind=告警规则）")
	case model.GenEngineTelegraf:
		if req.TargetInstanceID == nil {
			return nil, &ValidationError{Code: "target_required", Message: "telegraf 生成必须指定 target_instance_id（telegraf 实例）"}
		}
		return s.telegrafCarrierTarget(*req.TargetInstanceID)
	case model.GenEngineCategraf:
		// categraf 本体不在注册表（config_generation_targets 定版）：external_generation_target 载体（0006 差异上报口径）
		if req.TargetInstanceID != nil {
			return nil, &ValidationError{Code: "carrier_mismatch", Message: "categraf 生成用 external_target 载体（本体不在组件注册表，无实例可挂——0006 迁移差异上报口径）；不得传 target_instance_id"}
		}
		if req.ExternalTarget == nil || req.ExternalTarget.FilePath == "" {
			return nil, &ValidationError{Code: "target_required", Message: "categraf 生成必须指定 external_target{file_path,format}（如 conf/input.snmp/snmp.toml）"}
		}
		tid, err := s.DB.EnsureConfigTarget(nil, "external_generation_target", req.ExternalTarget.FilePath, orDefault(req.ExternalTarget.Format, "toml"))
		if err != nil {
			return nil, err
		}
		return s.DB.GetConfigTarget(tid)
	}
	return nil, &ValidationError{Code: "bad_request", Message: "未知引擎"}
}

// telegrafCarrierTarget telegraf 系采集类载体（实例存在 + 组件 key ∈ {telegraf, telegraf-gnmi}）。
// telegraf-gnmi 与 telegraf 同上游产品、独立部署单元（注册表口径），生成引擎同链复用；
// 配置文件名按注册表 config_files 登记（telegraf.conf / telegraf-gnmi.conf）。
func (s *Service) telegrafCarrierTarget(instanceID int64) (*model.ConfigTarget, error) {
	inst, err := s.DB.GetInstanceByID(instanceID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, &ValidationError{Code: "instance_missing", Message: fmt.Sprintf("实例 %d 不存在——缺采集类实例校验拦截，禁生成悬空配置（6.4.1）", instanceID)}
	}
	filePath := "telegraf.conf"
	switch inst.ComponentKey {
	case "telegraf":
	case "telegraf-gnmi":
		filePath = "telegraf-gnmi.conf"
	default:
		return nil, &ValidationError{Code: "instance_mismatch",
			Message: fmt.Sprintf("telegraf 实例不匹配（原生采集类产物落 telegraf/telegraf-gnmi 实例；实得 %s）", inst.ComponentKey)}
	}
	//  已部署闸（同 instanceTarget）：undeployed 占位行禁生成。
	if inst.Status == model.InstanceUndeployed {
		return nil, &ValidationError{Code: "instance_not_deployed", Message: fmt.Sprintf(
			"实例 %d（%s @ 主机 %d）尚未部署（status=undeployed）——配置只能下放到已部署该组件的主机，请先在部署中心完成部署后再生成", instanceID, inst.ComponentKey, inst.HostID)}
	}
	tid, err := s.DB.EnsureConfigTarget(&instanceID, "component_instance", filePath, "conf")
	if err != nil {
		return nil, err
	}
	return s.DB.GetConfigTarget(tid)
}

// instanceTarget 实例载体校验（实例存在 + 组件 key 匹配）。
func (s *Service) instanceTarget(instanceID int64, wantKey, filePath, format, mismatchMsg string) (*model.ConfigTarget, error) {
	inst, err := s.DB.GetInstanceByID(instanceID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, &ValidationError{Code: "instance_missing", Message: fmt.Sprintf("实例 %d 不存在——缺 exporter 实例校验拦截，禁生成悬空配置（6.4.1）", instanceID)}
	}
	if inst.ComponentKey != wantKey {
		return nil, &ValidationError{Code: "instance_mismatch", Message: fmt.Sprintf("%s（实得 %s）", mismatchMsg, inst.ComponentKey)}
	}
	//  已部署闸（用户 2026-12-03 亲定）：配置只能下放到已部署该组件的主机——
	// status=undeployed 的实例行只是登记占位（组件从未在该主机装过/已退役），
	// 往它生成配置=把配置下放到没有该组件的主机，禁。
	if inst.Status == model.InstanceUndeployed {
		return nil, &ValidationError{Code: "instance_not_deployed", Message: fmt.Sprintf(
			"实例 %d（%s @ 主机 %d）尚未部署（status=undeployed）——配置只能下放到已部署该组件的主机，请先在部署中心完成部署后再生成", instanceID, wantKey, inst.HostID)}
	}
	tid, err := s.DB.EnsureConfigTarget(&instanceID, "component_instance", filePath, format)
	if err != nil {
		return nil, err
	}
	return s.DB.GetConfigTarget(tid)
}

// checkModuleClosure ② module 引用闭合：vmagent 产物 params.module ⊆ exporter 实例现有 snmp.yml 产物模块集。
func (s *Service) checkModuleClosure(plans []*DevicePlan, target *model.ConfigTarget) error {
	if len(plans) == 0 {
		return nil // 零设备产物（纯组件抓取面）无 module 引用可闭合
	}
	exporterInst := plans[0].Device.CollectorInstanceID
	if exporterInst == nil {
		return &ValidationError{Code: "collector_missing", Message: "设备未设采集归属，vmagent 产物无从闭合（6.3.3）"}
	}
	mods, err := s.exporterModules(*exporterInst)
	if err != nil {
		return err
	}
	missing := []string{}
	for _, dp := range plans {
		for _, mp := range dp.Modules {
			if mp.IntervalSec == 0 {
				continue // asset 模块不进 scrape
			}
			if !mods[mp.Name] {
				missing = append(missing, mp.Name)
			}
		}
	}
	if len(missing) > 0 {
		return &ValidationError{Code: "module_closure", Message: "module 引用闭合校验失败（8.3 ②）：vmagent 产物引用的模块在目标 exporter 实例的 snmp.yml 产物中不存在——先生成 snmp.yml 再生成抓取配置", Details: missing}
	}
	return nil
}

// checkScrapedByVMAgentAssocConflict REWORK-ASSOC.md 口径一③：生成 vmagent 抓取配置时，
// 对设备计划集涉及的每台采集归属 exporter（去重后逐台）核验其 scraped_by_vmagent 关联——
// 已存在且指向另一台 vmagent 即拒绝生成并点名冲突（哪台 exporter、现指向谁、本次目标是
// 谁）；无关联时按本次生成目标放行，不静默代写关联（关联落库交确认关联步的
// applyComponentLinks，不在生成期代劳）。字段仅登记在 source=snmp-exporter 上
// （component_links.go linkSpecs），非 snmp-exporter 采集器类型跳过本检查。
func (s *Service) checkScrapedByVMAgentAssocConflict(plans []*DevicePlan, target *model.ConfigTarget) error {
	if len(plans) == 0 || target == nil || target.InstanceID == nil {
		return nil // 纯组件输出抓取面（零设备）或载体未知：无 exporter 可核验
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(plans))
	for _, dp := range plans {
		id := dp.Device.CollectorInstanceID
		if id == nil || seen[*id] {
			continue // nil 已由 checkModuleClosure 先行拦住，这里不重复判定
		}
		seen[*id] = true
		ids = append(ids, *id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, exporterInstID := range ids {
		if err := s.checkOneScrapedByVMAgentAssoc(exporterInstID, *target.InstanceID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) checkOneScrapedByVMAgentAssoc(exporterInstID, targetInstID int64) error {
	exporterInst, err := s.DB.GetInstanceByID(exporterInstID)
	if err != nil {
		return err
	}
	if exporterInst == nil || exporterInst.ComponentKey != "snmp-exporter" {
		return nil // 字段只登记在 snmp-exporter 源上，其余采集器类型不适用本检查
	}
	existing, err := s.DB.ListLinksForField(exporterInst.HostID, "snmp-exporter", "scraped_by_vmagent")
	if err != nil {
		return err
	}
	if len(existing) == 0 || existing[0].TargetInstanceID == targetInstID {
		return nil // 无关联（按本次目标放行）或关联已与本次目标一致
	}
	link := existing[0] // Multi=false，至多一条
	targetLabel := fmt.Sprintf("实例 %d", targetInstID)
	if inst, ierr := s.DB.GetInstanceByID(targetInstID); ierr == nil && inst != nil {
		targetLabel = fmt.Sprintf("%s@%s", inst.ComponentKey, inst.HostName)
	}
	currentLabel := fmt.Sprintf("实例 %d", link.TargetInstanceID)
	if cur, cerr := s.DB.GetInstanceByID(link.TargetInstanceID); cerr == nil && cur != nil {
		currentLabel = fmt.Sprintf("%s@%s", cur.ComponentKey, cur.HostName)
	}
	return &ValidationError{Code: "scrape_assoc_conflict", Message: fmt.Sprintf(
		"抓取指向冲突：snmp-exporter@%s 的数据现关联指向 %s，本次生成目标是 %s——两者不一致，"+
			"不许静默改写现有关联。请先在向导「确认关联」步改选一致的 vmagent，或先解绑旧关联后再生成。",
		exporterInst.HostName, currentLabel, targetLabel)}
}

// exporterModules 目标 exporter 实例最新 snmp.yml 产物的模块集（引用闭合依据）。
func (s *Service) exporterModules(instanceID int64) (map[string]bool, error) {
	tid, err := s.DB.EnsureConfigTarget(&instanceID, "component_instance", "snmp.yml", "yaml")
	if err != nil {
		return nil, err
	}
	vers, err := s.DB.ListConfigVersionsOfTarget(tid)
	if err != nil {
		return nil, err
	}
	// 并集口径（缺口① C 案跟进修）：取该 exporter 目标全部版本产物模块的并集，而非
	// 仅最新一版。成对生成时 snmp.yml 新版（含新模块 entity_health 之类）与 vmagent
	// 在同一流程内先后生成——新模块只在刚生成的 snmp 版本里、尚未 active；仅读最新
	// 一版会把合法配对误拦（422 module_closure）。真守门是联合终判（模块落地后无
	// 样本即判败回滚），此处只做快拦：从未在任何版本出现过的模块才拦。
	// 另修信封拆包：现行 validation_result 是 {"artifact": {...}, "checks": [...]}
	// 两层，artifactMeta 的 modules 在内层；旧版扁平存放的顶层 modules 仍兼容。
	mods := map[string]bool{}
	for _, v := range vers {
		if len(v.Artifact) == 0 {
			continue
		}
		var env struct {
			Artifact artifactMeta `json:"artifact"`
			Modules  []ModuleMeta `json:"modules"`
		}
		if json.Unmarshal(v.Artifact, &env) != nil {
			continue
		}
		for _, m := range env.Artifact.Modules {
			mods[m.Name] = true
		}
		for _, m := range env.Modules {
			mods[m.Name] = true
		}
	}
	if len(mods) == 0 {
		return nil, &ValidationError{Code: "module_closure", Message: fmt.Sprintf("exporter 实例 %d 尚无 snmp.yml 生成产物：模块引用无从闭合（先生成 snmp.yml）", instanceID)}
	}
	return mods, nil
}

// latestVersionForAnchor 目标现行版本（active 优先，否则最新；基底锚过滤版）。
//  修 1（基底锚过滤）：categraf 外部载体目标按 file_path 全局共享，基底只许取同锚
// （同目标实例）版本——其他实例的 authored 基底禁入本实例生成链（基底只影响 diff 与
// base_version_id 留痕，内容恒为本链新装配；无同锚版本=基底 nil，diff 以全新首次生成口径）。
func (s *Service) latestVersionForAnchor(t *model.ConfigTarget, engine string, anchor *CategrafAnchor) *repo.ConfigVersionMeta {
	vers, err := s.DB.ListConfigVersionsOfTarget(t.ID)
	if err != nil || len(vers) == 0 {
		return nil
	}
	if engine != model.GenEngineCategraf || anchor == nil {
		return pickLatestVersion(vers)
	}
	mine := make([]repo.ConfigVersionMeta, 0, len(vers))
	for i := range vers {
		if artifactAnchorOf(vers[i].Artifact) == anchor.InstanceID {
			mine = append(mine, vers[i])
		}
	}
	if len(mine) == 0 {
		return nil
	}
	return pickLatestVersion(mine)
}

// artifactAnchorOf 版本 artifact 中的锚实例 id（ 起 categraf 生成落 anchor_instance_id；
// 旧版本无该字段=锚不可证——一律不算同锚，不作基底候选）。
func artifactAnchorOf(art json.RawMessage) int64 {
	return VersionAnchorInstanceID(art)
}

// pickLatestVersion 版本行取最新（active 优先，否则 version_no 降序首行）。
func pickLatestVersion(vers []repo.ConfigVersionMeta) *repo.ConfigVersionMeta {
	for i := range vers {
		if vers[i].Status == model.CVStatusActive {
			return &vers[i]
		}
	}
	return &vers[0]
}

// latestVersion 目标现行版本（active 优先，否则最新）。
func (s *Service) latestVersion(t *model.ConfigTarget) *repo.ConfigVersionMeta {
	vers, err := s.DB.ListConfigVersionsOfTarget(t.ID)
	if err != nil || len(vers) == 0 {
		return nil
	}
	for i := range vers {
		if vers[i].Status == model.CVStatusActive {
			return &vers[i]
		}
	}
	return &vers[0]
}

func versionIDOf(m *repo.ConfigVersionMeta) *int64 {
	if m == nil {
		return nil
	}
	id := m.ID
	return &id
}

// overhead 全计划开销账（6.3.4）。
func (s *Service) overhead(plans []*DevicePlan) *OverheadAccount {
	defs := 0
	tier, deviceType := "access", ""
	if len(plans) > 0 {
		if plans[0].Device.CollectTier != "" {
			tier = plans[0].Device.CollectTier
		}
		deviceType = plans[0].Device.DeviceType
	}
	for _, dp := range plans {
		defs += dp.ObjectDefsCount()
	}
	maxRep := 25
	if tier == model.CollectTierCore {
		maxRep = 50
	}
	return ComputeOverhead(len(plans), defs, deviceType, tier, maxRep)
}

// engineNotes 引擎随行注记（如实标注待核/边界）。
func (s *Service) engineNotes(req *Request, plans []*DevicePlan) []string {
	notes := []string{
		"生成永远只产新 draft（origin=generated，status=generated），不直达 active；下发与回滚整文件粒度归 WP-04（6.4.2.1）",
		fmt.Sprintf("引擎基准版本 %s（定版点 1）；digest 锁定与换版联动复核不因基线定版豁免（6.4.2.4）", s.ExporterVersion),
	}
	v3Pending := false
	for _, dp := range plans {
		if dp.Auth != nil && dp.Auth.V3Status == model.V3StatusPending {
			v3Pending = true
		}
	}
	if v3Pending {
		notes = append(notes, "含 v3 无实测登记型号：auth 段以「待验证」状态生成并标红（artifact.v3_pending_verification=true），禁默认下发（6.1.2.2；本包 dispatch 恒 501）")
	}
	for _, dp := range plans {
		if dp.Auth != nil {
			notes = append(notes, fmt.Sprintf("auth 段存在（credential_bearing=true，设备 %d）：监控主机落盘一律 0600（定版点 7）；产物内凭据为引用记法 cred://%d，明文仅 WP-04 通道层注入", dp.Device.ID, dp.Auth.CredentialID))
			break
		}
	}
	if req.Engine == model.GenEngineCategraf {
		notes = append(notes, "categraf 载体=external_generation_target（0006 迁移差异上报口径，待 PM/DESIGN 对齐）；push 模式 remote write 在本体 config.toml [[writers]] 段——同批第二产物按 writer_url 关联渲染（writer_dest），本产物只含插件配置")
	}
	if req.Engine == model.GenEngineTelegraf {
		notes = append(notes, "telegraf push 模式来源标签未定型（DESIGN §9）：remote write 边显未知；标签注入位见 artifact.tag_contract")
		// ZV392 包件三：gNMI 订阅面注记（有配订阅设备才出——生成依据=设备档案 gnmi_* 三列）。
		gnmiDevs := 0
		for _, dp := range plans {
			if dp.Gnmi != nil {
				gnmiDevs++
			}
		}
		if gnmiDevs > 0 {
			notes = append(notes, fmt.Sprintf(
				"gNMI 订阅面（ZV392 包件三）：%d 台设备按设备档案 gnmi_* 三列生成 [[inputs.gnmi]]（地址/路径/采样周期/编码；载体须 telegraf-gnmi——错载体装配层拦截禁静默丢弃；档案无 gNMI 凭据列，产物不写认证，注释显形）",
				gnmiDevs))
		}
	}
	if req.Engine == model.GenEngineVMAgent {
		notes = append(notes, "scrape_interval/scrape_offset 为 vmagent 官方文档核对参数（docs.victoriametrics.com/vmagent；定版点 6）；错峰偏移按设备 ID 哈希在周期内计算")
	}
	if req.Engine == model.GenEngineVMAlert {
		notes = append(notes,
			"告警规则产物=作者原文逐字落版本（生成链不代写不代改一字——14.1.4 只拦截不代修）；绑定校验拦截显形到组/规则/引用，重走生成前先改规则或先登记指标",
			"绑定校验事实源固定三处：mibsem 登记表、metric_dictionary 登记层、生成侧标签契约（6.3.2+索引/lookup/enum 状态标签）；平台外指标先登记后引用（14.1.4），无知情强制通过活口",
			"规则语义（阈值/表达式正确性）平台验不出来——语义改动靠下发前 diff 人工确认兜底（SPEC 8.2 vmalert 变体；8.4 高危）")
	}
	return notes
}

// buildArtifact 产物元数据（validation_result.artifact 承载；含模块清单/凭据引用/错峰偏移/标签契约态；
// compJobs=vmagent 组件输出抓取面 job 集（R-5 补齐），其余引擎传 nil；anchor=categraf 生成锚
// （：落 anchor_instance_id 留痕，基底锚过滤与身份自检的事实源），其余引擎传 nil）。
func (s *Service) buildArtifact(engine string, plans []*DevicePlan, content string, notes []string, compJobs []vmCompJob, anchor *CategrafAnchor) json.RawMessage {
	modules := s.engineModules(plans, engine)
	auths := []*AuthPlan{}
	devices := []deviceMeta{}
	for _, dp := range plans {
		if dp.Auth != nil {
			auths = append(auths, dp.Auth)
		}
		dm := deviceMeta{DeviceID: dp.Device.ID, Name: dp.Device.Name, OffsetSec: dp.Offset, PollSec: dp.PollSec}
		for _, mp := range dp.Modules {
			if mp.IntervalSec > 0 {
				dm.Modules = append(dm.Modules, mp.Name)
			} else if engine == model.GenEngineSnmpYml {
				// asset 档模块随 snmp.yml 产物在场（exporter 按需取）——抽验面须按勾选集全覆盖
				// （8.3 每 module×设备组合至少 1 台），随 devices 行显形供闸面直读；轮询类产物
				// 不含 asset 模块（engineModules 同一口径），不携带。
				dm.AssetModules = append(dm.AssetModules, mp.Name)
			}
		}
		if dp.SelectionNarrowed {
			dm.SelectionMode = "checked"
		} else {
			dm.SelectionMode = "default"
		}
		devices = append(devices, dm)
	}
	cb := false
	for _, a := range auths {
		if a.CredentialBearing() {
			cb = true
		}
	}
	// ：产物含 cred:// 引用（写入端 Basic 凭据等）即凭据承载——落盘 0600
	// 判定不许只看设备 auth 段（telegraf push 的 outputs 凭据不在 auths 里）。
	if strings.Contains(content, "cred://") {
		cb = true
	}
	tc := "pull_via_scrape_relabel"
	if engine == model.GenEngineTelegraf || engine == model.GenEngineCategraf {
		tc = "pending_verification" // push 来源标签未定型（DESIGN §9）——对应 remote write 边显未知
	}
	if engine == model.GenEngineSnmpYml || engine == model.GenEngineVMAlert {
		tc = "n_a" // snmp.yml 无标签契约语义；告警规则消费契约（校验侧）而非发射侧
	}
	a := artifactMeta{
		Engine: engine, ExporterVersion: s.ExporterVersion, GeneratedAt: time.Now().UTC().UnixMilli(),
		Modules: modules, Auths: auths, Devices: devices,
		CredentialBearing: cb, TagContract: tc, Notes: notes,
	}
	if (engine == model.GenEngineVMAgent || engine == model.GenEngineSnmpYml) && len(plans) > 0 && plans[0].Device.CollectorInstanceID != nil {
		// 全量口径判定：请求设备集 ⊇ 该 exporter 名下全部在册设备即全量。查库失败时
		// 保守留 false（合并走保留口径——误删比多留一个旧 job 更伤）。
		if live, err := s.DB.ListDeviceIDsByCollector(*plans[0].Device.CollectorInstanceID); err == nil {
			inReq := map[int64]bool{}
			for _, dp := range plans {
				inReq[dp.Device.ID] = true
			}
			full := true
			for _, id := range live {
				if !inReq[id] {
					full = false
					break
				}
			}
			a.FullScope = full
		}
	}
	if engine == model.GenEngineCategraf && anchor != nil {
		a.AnchorInstanceID = &anchor.InstanceID
		a.AnchorHostName = anchor.HostName
	}
	if len(compJobs) > 0 {
		a.ComponentJobs = make([]string, 0, len(compJobs))
		for _, j := range compJobs {
			a.ComponentJobs = append(a.ComponentJobs, fmt.Sprintf("%s:%d", j.JobName, j.Port))
		}
	}
	b, _ := json.Marshal(a)
	return b
}

type deviceMeta struct {
	DeviceID      int64    `json:"device_id"`
	Name          string   `json:"name"`
	OffsetSec     int      `json:"offset_sec"`
	PollSec       int      `json:"poll_sec"`
	Modules       []string `json:"modules"`
	AssetModules  []string `json:"asset_modules,omitempty"`  // asset 档在场模块（仅 snmp_yml 产物携带，engineModules 同口径）——下发闸抽验面按勾选集全覆盖直读
	SelectionMode string   `json:"selection_mode,omitempty"` // checked=勾选收窄 | default=默认集（勾选收窄机制 G-B2-1/P4 产物注记）
}

type artifactMeta struct {
	Engine            string       `json:"engine"`
	ExporterVersion   string       `json:"exporter_version"`
	GeneratedAt       int64        `json:"generated_at"`
	Modules           []ModuleMeta `json:"modules"`
	Auths             []*AuthPlan  `json:"auths"`
	Devices           []deviceMeta `json:"devices"`
	CredentialBearing bool         `json:"credential_bearing"`
	TagContract       string       `json:"tag_contract"`
	ComponentJobs     []string     `json:"component_jobs,omitempty"` // vmagent 组件输出抓取面（R-5 补齐；job:port）
	// FullScope 全量口径（vmagent/snmp_yml）：本次生成覆盖该 exporter 名下全部在册设备。
	// 两处消费：①合并时区分“整组再生（缺失的平台 job=已撤设备，可清）”与“子集生成
	// （缺失的平台 job=他设备未覆盖，须保留）”——缺口①活验：订单 576/577 先后落地
	// 单设备 vmagent 版本，旧清除规则把对方设备的 job 互删（设备 15 的 job 被 577
	// 清掉）；②终判删除面派生只认全量版——子集版里 active 有、新版本无的设备只是
	// 未覆盖，不算删除（订单 582 实锤）。
	FullScope bool `json:"full_scope,omitempty"`
	//  修 1/修 3：categraf 生成锚留痕（anchor_instance_id=目标实例 ID，基底锚过滤与
	// 身份自检的事实源；anchor_host_name=锚实例所属主机名）。旧版本无该字段=锚不可证，
	// 不作基底候选（latestVersionForAnchor）。
	AnchorInstanceID *int64   `json:"anchor_instance_id,omitempty"`
	AnchorHostName   string   `json:"anchor_host_name,omitempty"`
	Notes            []string `json:"notes"`
}

// ModuleMeta 模块清单（diff/闭合/抽验依据；hash=模块内容哈希）。
type ModuleMeta struct {
	Name        string   `json:"name"`
	IntervalSec int      `json:"interval_sec"`
	Tier        string   `json:"tier"`
	WalkRoots   []string `json:"walk_roots"`
	GetOids     []string `json:"get_oids"`
	OIDs        []string `json:"oids"` // 对象定义 OID 集（含列）
	Hash        string   `json:"hash"`
	Note        string   `json:"note,omitempty"`
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

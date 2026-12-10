// validate.go —— 下发前五项 P0 校验 + 抽验编排（SPEC 8.3，缺一拦截）：
//
//	① 回读解析（复用生成链 ValidateArtifactParse 同一实现）+ 目标机实际 exporter 试加载
//	   （通道执行；试加载只许解析与加载校验——校验进程不指向任何真实采集目标，禁真抓取，8.3①/11.11.2）；
//	② module 引用闭合（同主机 vmagent 抓取配置引用的 module 必须在本 snmp.yml 中存在）；
//	③ module 内容完整性（walk/get 非空、删 OID 显形清单已随 diff 落库）；
//	④ 新增 OID 出处（平台 MIB 语义登记表解析不到 = 未核 OID，默认拦截，一期无活口）；
//	⑤ walk 范围护栏（大表黑名单——闸层已硬拦，此处复核既有 module 全量 walk 根）；
//	抽验（P0）：每 module×受影响设备组合至少 1 台、只 GET 改动 OID（标量 .0 / 表列首行抽点）、
//	经 snmpx 实测；凭据类改动升级全量预验（每台实测必有对象 sysUpTime.0——8.4①）。
package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/snmpx"
)

// runValidations 五项 P0 + 抽验（ctx.credentialFullPreverify 升级全量预验）。
func (s *Service) runValidations(ctx *planCtx) error {
	// ① 回读解析（同一实现复用——生成链入库闸与下发闸同一把尺）
	if err := configgen.ValidateArtifactParse(engineOf(ctx.ver), ctx.ver.Content); err != nil {
		return &GateError{Code: "artifact_parse_failed", HTTP: 422, Message: "五项校验①回读解析未过：" + err.Error()}
	}
	ctx.report.append(CheckResult{Code: "p0_readback_parse", Result: "pass",
		Detail: "回读解析通过（复用生成链 ValidateArtifactParse 同一实现）"})

	// ① 目标机实际 exporter 试加载（通道执行；禁真抓取——校验进程不携带任何采集目标）
	if err := s.trialLoadOnTarget(ctx); err != nil {
		return err
	}

	// ②-⑤ + 抽验属 OID/采集面检查：仅对携带 module 语义的产物适用（snmp.yml/抓取配置等——
	// 产物元数据 modules 非空）。告警规则形态无 module/walk/OID 语义（真机实测发现：
	// vmalert 规则版本在此被 ③ 内容完整性误拦）——OID 面检查不适用，①回读解析+试加载已覆盖，
	// 抽验空集按「无受影响设备可抽」通过注记；有 module 语义的产物维持五项全跑，不为任何形态开口子。
	if len(ctx.newModules) == 0 && len(ctx.baseModules) == 0 {
		ctx.report.append(CheckResult{Code: "p0_oid_face_not_applicable", Result: "pass",
			Detail: "产物无 module 语义（告警规则形态）——②module 闭合/③内容完整性/④OID 出处/⑤walk 护栏/抽验不适用（8.3① 回读解析+目标机试加载已覆盖）"})
		return nil
	}

	// ② module 引用闭合
	if err := s.moduleClosureCheck(ctx); err != nil {
		return err
	}

	// ③ 内容完整性
	if err := contentIntegrityCheck(ctx); err != nil {
		return err
	}

	// ④ 新增 OID 出处
	if err := addedOIDProvenanceCheck(ctx); err != nil {
		return err
	}

	// ⑤ walk 范围护栏（新增根已在闸层拦截；此处复核全部 walk 根——防既有根漏网）
	if err := walkGuardCheck(ctx); err != nil {
		return err
	}

	// 抽验（P0；凭据类改动升级全量预验）
	return s.sampling(ctx)
}

// trialLoadOnTarget 目标机实际 exporter 版本试加载（8.3①）：
// 候选内容（cred:// 引用态，与落库版本逐字节一致；引用记法本身可解析，凭据明文不出平台）→
// 0600 临时文件投递 → `<目标机 exporter 二进制> --config.file=<候选>` 带 timeout 短跑——
// 存活至超时（exit 124）= 严格 schema 加载通过；提前退出=解析/加载失败（stderr 回显）。
// 全程禁真抓取：试加载进程只做解析与监听，不指向任何设备（11.11.2 第 3 条/11.13.8）。
// ：docker 通道实例无主机侧二进制（<deploy_root>/bin/<key>/component-binary 不存在）
// ——试加载改经该实例锁定摘要的容器镜像执行（同一闸：真二进制、摘要锁定、无生产语义、
// timeout 短跑；只是执行通道与实例部署形态一致），实现见 trialLoadDocker（channel.go）。
func (s *Service) trialLoadOnTarget(ctx *planCtx) error {
	ch, closeCh, err := s.openChannel(ctx.primaryHostID())
	if err != nil {
		return &GateError{Code: "trial_load_channel", HTTP: 422,
			Message: "试加载前置（闸三同款通道）不可用: " + err.Error()}
	}
	defer closeCh()
	if ctx.inst != nil && ctx.inst.ContainerName != "" {
		return s.trialLoadDocker(ctx, ch)
	}
	bin := s.exporterBinFor(ctx.target)
	if bin == "" {
		return &GateError{Code: "trial_load_binary_missing", HTTP: 422,
			Message: "试加载不可执行：目标机 exporter 二进制路径无法定位（部署约定 <deploy_root>/bin/<key>/component-binary）——校验环境坏了就停单报错，不许「先下发再说」（11.13.15）"}
	}
	// 组件二进制 digest 复核（P5/G-B2-2）：试加载前同通道实算目标机 exporter 二进制 sha256，
	// 与版本注册表默认版锁定值比对——不一致即阻断（试加载与三步终判的信任对象必须是注册表
	// 登记过的制品；原链不复核为 G-B2-2 缺口，2026-11-06 P5 补）。
	if err := s.verifyComponentBinaryDigest(ctx, ch, bin); err != nil {
		return err
	}
	res, err := trialLoadViaChannel(ch, bin, ctx.ver.ID, ctx.ver.Content, engineOf(ctx.ver))
	if err != nil {
		return &GateError{Code: "trial_load_failed", HTTP: 422,
			Message: "五项校验①目标机试加载未过（目标机实际 exporter 版本；加载不过不许下发——8.3①）", Details: []string{err.Error()}}
	}
	ctx.report.append(*res)
	return nil
}

// contentIntegrityCheck ③ 内容完整性：walk/get 非空、删 OID 显形（清单已随 diff 生成）。
func contentIntegrityCheck(ctx *planCtx) error {
	if len(ctx.newModules) == 0 {
		return &GateError{Code: "content_integrity", HTTP: 422,
			Message: "五项校验③：产物无 module（walk/get 集空）——内容完整性拦截（8.3③）"}
	}
	for _, m := range ctx.newModules {
		if len(m.OIDs) == 0 {
			return &GateError{Code: "content_integrity", HTTP: 422,
				Message: fmt.Sprintf("五项校验③：module %s OID 集为空（walk/get 不许空集）——内容完整性拦截（8.3③）", m.Name)}
		}
	}
	if len(ctx.diff.StoppedCollection) > 0 && len(ctx.diff.ChangedModules) == 0 && len(ctx.diff.RemovedModules) == 0 {
		return &GateError{Code: "content_integrity", HTTP: 422,
			Message: "五项校验③：存在删 OID 但 module 差异未显形——删减 OID 必须在 diff 中显形（将停采清单）才许下发（8.3③）"}
	}
	ctx.report.append(CheckResult{Code: "p0_content_integrity", Result: "pass",
		Detail: fmt.Sprintf("module %d 个 OID 集非空；删 OID 显形清单 %d 条随 diff 落库（受影响设备 %d）",
			len(ctx.newModules), len(ctx.diff.StoppedCollection), ctx.diff.AffectedDevices)})
	return nil
}

// addedOIDProvenanceCheck ④ 新增 OID 出处：平台 MIB 语义登记表解析不到 = 未核 OID，默认拦截。
func addedOIDProvenanceCheck(ctx *planCtx) error {
	baseOIDs := map[string]bool{}
	for _, m := range ctx.baseModules {
		for _, o := range m.OIDs {
			baseOIDs[o] = true
		}
	}
	unresolved := []string{}
	for _, m := range ctx.newModules {
		for _, o := range m.OIDs {
			if baseOIDs[o] {
				continue
			}
			if ok, _ := configgen.ResolveOIDInRegistry(o); !ok {
				unresolved = append(unresolved, o+"（module "+m.Name+"）")
			}
		}
	}
	if len(unresolved) > 0 {
		return &GateError{Code: "unverified_oid_blocked", HTTP: 422,
			Message: "五项校验④：新增 OID 无法在平台 MIB 库解析出对象定义（未核 OID）——默认拦截下发，一期无「知情强制下发」活口（8.3④/6.2.3.2）",
			Details: unresolved}
	}
	ctx.report.append(CheckResult{Code: "p0_oid_provenance", Result: "pass",
		Detail: "新增 OID 全部在平台 MIB 语义登记表解析出对象定义（未核 OID 拦截在案：一期无活口）"})
	return nil
}

// walkGuardCheck ⑤ walk 范围护栏（全量 walk 根复核——新增根闸层已拦）。
func walkGuardCheck(ctx *planCtx) error {
	for _, m := range ctx.newModules {
		for _, root := range m.WalkRoots {
			if name, blocked := configgen.BlacklistedWalkRoot(root); blocked {
				return &GateError{Code: "walk_guard_blocked", HTTP: 422,
					Message: fmt.Sprintf("五项校验⑤：module %s walk 根命中大表黑名单（%s）——直接拦截（8.3⑤）", m.Name, name)}
			}
		}
	}
	ctx.report.append(CheckResult{Code: "p0_walk_guard", Result: "pass",
		Detail: fmt.Sprintf("walk 根 %d 个全部不命中大表黑名单（路由/ARP/FDB/整树/大文本）", countWalkRoots(ctx.newModules))})
	return nil
}

func countWalkRoots(mods []ModuleMetaLight) int {
	n := 0
	for _, m := range mods {
		n += len(m.WalkRoots)
	}
	return n
}

func engineOf(v *model.ConfigVersion) string {
	// 版本引擎随 validation_result.engine 落库（生成链口径）；缺省 snmp_yml（本链首对象）。
	// 真机实测发现即修：生成链把 engine 落在 validation_result.artifact.engine（元数据随行），
	// 顶层无 engine 键——vmagent/telegraf/vmalert 版本会被误判为 snmp_yml 拦死于回读解析。
	return VersionEngine(v)
}

// VersionEngine 版本引擎解析（包级导出：WP-06 编辑链 validate 与下发链同一解析——
// 自身 validation_result → artifact.engine → validate.engine → 缺省 snmp_yml；禁两套解析造成校验分叉）。
func VersionEngine(v *model.ConfigVersion) string {
	var vr struct {
		Engine   string `json:"engine"`
		Artifact struct {
			Engine string `json:"engine"`
		} `json:"artifact"`
		Validate struct {
			Engine string `json:"engine"`
		} `json:"validate"`
	}
	if len(v.ValidationResult) > 0 {
		_ = json.Unmarshal(v.ValidationResult, &vr)
	}
	if vr.Engine != "" {
		return vr.Engine
	}
	if vr.Artifact.Engine != "" {
		return vr.Artifact.Engine
	}
	//  试点实证（2026-11-29）：无生成祖先的 edited 草稿（如 vmauth.yml
	// 首次建草稿）validation_result 只有 {"validate":{...}} 一段——编辑链
	// validate 已按文件名/组件口径把引擎修正落进 validate.engine，下发链
	// 不认这段就会回退 snmp_yml、把合法模板产物误杀于回读解析闸（v220 实证）。
	if vr.Validate.Engine != "" {
		return vr.Validate.Engine
	}
	return model.GenEngineSnmpYml
}

// ---- 抽验（P0）----

// SamplingTotalTimeout 抽验整轮总时限（，复审补遗 B.11 修复）：单 PDU 已有
// 3s×重试 1 的单点上限，但整轮（改动 OID×受影响设备逐台实测）此前无总时限——
// v205 两次挂死 25 分钟以上靠重启后端脱困。整轮以此为界：超限回 sampling_timeout
// 干净失败（文案带已耗时间与已完成设备数），不许挂死、不许静默跳过。
// 包级变量一处定值：单测可注入小值验触发，生产改值只改这一处。
var SamplingTotalTimeout = 120 * time.Second

// Sampler 抽验执行口（单测注入；nil=snmpx 默认实现——平台 SNMP 客户端直连设备）。
// 实现方自行解析凭据（masterkey 解密必进审计——13.2）；返回失败明细（空=全过）。
// ctx 为整轮抽验的预算/取消上下文：实现方须在每步网络操作前检查 ctx.Err()，
// 上下文结束即收手（单步在途 PDU 无取消口，由其 3s 单点超时兜底，越界有界）。
type Sampler interface {
	VerifyDevice(ctx context.Context, dev deviceRef, scalars, columns []string, fullPreverify bool) []string
}

// sampling 每 module×受影响设备组合至少 1 台、只 GET 改动 OID（标量 .0 / 表列首行抽点）；
// 凭据类改动升级全量预验（每台 sysUpTime.0——8.4①）。
// 抽验面按勾选集（G-B2-1/P4 闸面修正，2026-11-06）：单设备抽验集=该设备产物采集面
// （勾选收窄后的 module 集 + asset 档在场模块）×改动 OID——生成面收窄后产物只带勾选模块，
// 闸面照产物抽，默认集不随闸扩散（同单他台设备的 module 改动不扩散进本台抽验集）；
// asset 档首抽补齐「每 module×设备组合至少 1 台」。禁降级放行口径不变：改动 OID 全量实抽，
// 不因收窄跳过任何将下发的 OID；旧产物（无 asset_modules/selection_mode 标注）按轮询模块
// 集抽验——口径如实注记，不回溯改写历史产物语义。
func (s *Service) sampling(ctx *planCtx) error {
	devices, err := ctx.devices(s.db)
	if err != nil {
		return err
	}
	if len(devices) == 0 {
		return &GateError{Code: "sampling_no_device", HTTP: 422,
			Message: "抽验无受影响设备（产物 devices 空集）——生成链设备计划缺失，禁无抽验下发（8.3 抽验 P0）"}
	}
	changed := ctx.changedOIDsByModule()
	if len(changed) == 0 && !ctx.credentialFullPreverify {
		ctx.report.append(CheckResult{Code: "sampling", Result: "pass",
			Detail: "无改动 OID（内容与基准一致或仅参数变化）——抽验按改动集为空通过；凭据未变更不触发全量预验"})
		return nil
	}
	var sampler Sampler = s.sampler
	if sampler == nil {
		sampler = &snmpSampler{db: s.db, mk: s.mk}
	}
	// 整轮总时限：父上下文=下发请求上下文（PlanContext 透传；内部
	// 调用为 Background），叠加 SamplingTotalTimeout 预算。设备间与每台抽验
	// 后都查期限——超限即 sampling_timeout 干净失败，版本停在原地不推进。
	parent := ctx.runCtx
	if parent == nil {
		parent = context.Background()
	}
	sctx, cancel := context.WithTimeout(parent, SamplingTotalTimeout)
	defer cancel()
	started := time.Now()
	completed := 0
	failed := []string{}
	sampled := 0
	modes := map[string]int{"checked": 0, "default": 0, "": 0}
	for _, dev := range devices {
		if sctx.Err() != nil {
			return samplingTimeoutError(started, completed, len(devices), sctx.Err())
		}
		scalars, cols := deviceSampleSet(ctx, dev, changed)
		fails := sampler.VerifyDevice(sctx, dev, scalars, cols, ctx.credentialFullPreverify)
		if sctx.Err() != nil {
			return samplingTimeoutError(started, completed, len(devices), sctx.Err())
		}
		completed++
		sampled += len(scalars) + len(cols)
		if ctx.credentialFullPreverify {
			sampled++
		}
		failed = append(failed, fails...)
		if _, ok := modes[dev.SelectionMode]; ok {
			modes[dev.SelectionMode]++
		} else {
			modes[""]++
		}
	}
	if len(failed) > 0 {
		return &GateError{Code: "sampling_failed", HTTP: 422,
			Message: "抽验未过——整单拦截（8.3：任一组合抽验不过整单拦截；分清配置写错/MIB 与固件不匹配/型号不支持，再改再验；禁「先下发看数据再说」）",
			Details: failed}
	}
	ctx.report.append(CheckResult{Code: "sampling", Result: "pass",
		Detail: fmt.Sprintf("抽验通过（实测 %d 项：抽验面=设备产物采集面〔勾选收窄 %d 台/默认集 %d 台/旧产物未标注 %d 台〕，只 GET 改动 OID，标量 .0/表列首行抽点；全量预验=%v）",
			sampled, modes["checked"], modes["default"], modes[""], ctx.credentialFullPreverify)})
	return nil
}

// samplingTimeoutError 抽验超总时限/父上下文取消的干净失败：文案必须带
// 已耗时间与已完成设备数（禁只写 timeout）；dispatch 侧按失败处理、版本不推进。
func samplingTimeoutError(started time.Time, completed, total int, cause error) *GateError {
	elapsed := time.Since(started).Round(time.Millisecond)
	head := fmt.Sprintf("抽验超总时限 %s（已耗 %s，已完成 %d/%d 台设备）",
		SamplingTotalTimeout.Round(time.Millisecond), elapsed, completed, total)
	if cause != nil && cause != context.DeadlineExceeded {
		head = fmt.Sprintf("抽验被取消（已耗 %s，已完成 %d/%d 台设备）", elapsed, completed, total)
	}
	return &GateError{Code: "sampling_timeout", HTTP: 422,
		Message: head + "——整单拦截：抽验面过大或设备响应慢，缩小下发面或排查慢设备后重试；禁无抽验下发（补遗 B.11）"}
}

// deviceSampleSet 单设备抽验集（标量/表列分装；改动 OID 只按该设备产物采集面收放）：
// 轮询模块集（devices[].modules）∪ asset 档在场模块（devices[].asset_modules，snmp.yml 产物；
// 旧产物无此字段=nil=按既有轮询集口径）× changed[module]。跨设备 module 并集不进本台抽验面：
// 本台不引用的 module（如同单他台勾选的 entity_health）不对本台抽点——防他台改动集扩散造成
// 本台误拦；本台采集面内的改动 OID 一项不漏（禁降级放行）。
func deviceSampleSet(ctx *planCtx, dev deviceRef, changed map[string][]string) (scalars, cols []string) {
	moduleNames := make([]string, 0, len(dev.ModuleNames)+len(dev.AssetModules))
	moduleNames = append(moduleNames, dev.ModuleNames...)
	moduleNames = append(moduleNames, dev.AssetModules...)
	for _, mName := range moduleNames {
		for _, o := range changed[mName] {
			if ctx.isColumnOID(mName, o) {
				cols = append(cols, o)
			} else {
				scalars = append(scalars, o+".0")
			}
		}
	}
	return scalars, cols
}

// snmpSampler 默认抽验实现（snmpx 直连设备；凭据解密必进审计）。
type snmpSampler struct {
	db *repo.DB
	mk *masterkey.Manager
}

func (s *snmpSampler) VerifyDevice(ctx context.Context, dev deviceRef, scalars, columns []string, fullPreverify bool) []string {
	if err := ctx.Err(); err != nil {
		return []string{fmt.Sprintf("设备 %d 抽验未执行：抽验上下文已结束（%v）", dev.ID, err)}
	}
	auth, err := (&Service{db: s.db, mk: s.mk}).snmpAuthFor(dev.ID)
	if err != nil {
		return []string{fmt.Sprintf("设备 %d 抽验凭据不可用: %s（禁以「未校验」放行——11.13.15）", dev.ID, err)}
	}
	tgt := snmpx.Target{Address: dev.MgmtIP, Port: dev.Port}
	params := snmpx.Params{Timeout: 3 * time.Second, Retries: 1}
	failed := []string{}
	// 全量预验（凭据类改动 8.4①）：每台实测必有对象 sysUpTime.0（开销 ≤200 台 × 1 GET）
	if fullPreverify {
		pdus, err := snmpx.Get(tgt, params, auth, []string{"1.3.6.1.2.1.1.3.0"})
		if err != nil || len(pdus) == 0 || isNullPDU(pdus[0]) {
			failed = append(failed, fmt.Sprintf("设备 %d 全量预验 sysUpTime.0 未过（%s）", dev.ID, errTextOr(err)))
		}
	}
	if len(scalars) > 0 {
		if err := ctx.Err(); err != nil {
			return []string{fmt.Sprintf("设备 %d 标量抽验未执行：抽验上下文已结束（%v）", dev.ID, err)}
		}
		pdus, err := snmpx.Get(tgt, snmpx.Params{Timeout: 3 * time.Second, Retries: 1, MaxOids: 16}, auth, scalars)
		if err != nil {
			failed = append(failed, fmt.Sprintf("设备 %d 标量抽验失败: %v", dev.ID, err))
		} else {
			for _, p := range pdus {
				if isNullPDU(p) {
					failed = append(failed, fmt.Sprintf("设备 %d 新增 OID %s 无返回（设备不支持或写错）", dev.ID, p.OID))
				}
			}
		}
	}
	for _, c := range columns {
		if err := ctx.Err(); err != nil {
			failed = append(failed, fmt.Sprintf("设备 %d 表列抽验未执行：抽验上下文已结束（%v）", dev.ID, err))
			break
		}
		pdus, err := snmpx.Walk(tgt, snmpx.Params{Timeout: 3 * time.Second, Retries: 1, MaxRepetitions: 2}, auth, c)
		if err != nil || len(pdus) == 0 {
			failed = append(failed, fmt.Sprintf("设备 %d 表列 %s 首行抽点无返回（%s）", dev.ID, c, errTextOr(err)))
		}
	}
	return failed
}

func isNullPDU(p snmpx.PDU) bool {
	return p.Type == "NoSuchInstance" || p.Type == "NoSuchObject" || p.Type == "Null"
}

func errTextOr(err error) string {
	if err == nil {
		return "无返回数据"
	}
	return err.Error()
}

// snmpAuthFor 设备凭据 → snmpx 会话凭据（masterkey 解密只驻内存，必进审计——13.2）。
func (s *Service) snmpAuthFor(deviceID int64) (*snmpx.Auth, error) {
	dev, err := s.db.GetDeviceFull(deviceID)
	if err != nil || dev == nil {
		return nil, fmt.Errorf("设备档案不可读")
	}
	if dev.CredentialID == nil {
		return nil, fmt.Errorf("设备未引用凭据档案")
	}
	row, err := s.db.GetCredentialFullByID(*dev.CredentialID)
	if err != nil || row == nil {
		return nil, fmt.Errorf("凭据档案 %d 不可读", *dev.CredentialID)
	}
	plain, err := s.mk.DecryptWithAudit(s.db, nil, "dispatch-validator",
		model.AuditTargetCredential, fmt.Sprintf("%d", *dev.CredentialID), row.SecretEnc)
	if err != nil {
		return nil, fmt.Errorf("凭据解密失败（已审计）")
	}
	switch row.Kind {
	case model.CredentialKindSNMPv2c:
		return snmpx.NewV2C(string(plain)), nil
	case model.CredentialKindSNMPv3:
		var slots map[string]string
		_ = json.Unmarshal(plain, &slots)
		return snmpx.NewV3(deref(row.V3Username), deref(row.V3SecurityLevel),
			deref(row.V3AuthProtocol), slots["auth"], deref(row.V3PrivProtocol), slots["priv"], deref(row.V3Context)), nil
	}
	return nil, fmt.Errorf("凭据 kind %s 不适用 SNMP 采集", row.Kind)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

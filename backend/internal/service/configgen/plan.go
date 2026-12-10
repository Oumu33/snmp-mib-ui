// plan.go —— 生成计划构建：设备/凭据/勾选集/默认集 → 各引擎共用的模块化生成计划（含生成前校验）。
// 校验口径（8.3 五项 P0 中本包可做的 ②③④⑤；①目标机试加载归 WP-04）：
//
//	② module 引用闭合（vmagent 产物 params.module ⊆ exporter 现有 snmp.yml 产物模块集）
//	③ 内容完整性（删 OID 显形为「将停止采集清单 + 受影响设备数」）
//	④ 新增 OID 出处校验（pending 拦死，一期无「知情强制」活口）
//	⑤ walk 范围护栏（大表黑名单/整树 walk/文本轮询化拦截）
package configgen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// AuthPlan 凭据引用计划（**不含任何明文**——引用记法定版点 7）。
type AuthPlan struct {
	Name          string `json:"name"` // 导出器 auths 键（cred_<id>）
	CredentialID  int64  `json:"credential_id"`
	Version       string `json:"version"`                 // v2c|v3
	CommunityRef  string `json:"community_ref,omitempty"` // cred://<id>
	Username      string `json:"username,omitempty"`      // v3（非机密，档案列明文）
	SecurityLevel string `json:"security_level,omitempty"`
	AuthProtocol  string `json:"auth_protocol,omitempty"` // 平台枚举（生成层映射导出器记法）
	AuthPassRef   string `json:"auth_pass_ref,omitempty"` // cred://<id>#auth
	PrivProtocol  string `json:"priv_protocol,omitempty"`
	PrivPassRef   string `json:"priv_pass_ref,omitempty"` // cred://<id>#priv
	Context       string `json:"context,omitempty"`
	V3Status      string `json:"v3_status,omitempty"`    // verified|pending（无登记=pending）
	CorrectedBy   string `json:"corrected_by,omitempty"` // 逐型号登记修正来源（model/firmware/登记行 id）
}

// CredentialBearing auth 段存在即 true（→ 监控主机落盘一律 0600；元数据随行，落盘实现归 WP-04）。
func (a *AuthPlan) CredentialBearing() bool { return a != nil }

// ModulePlan 单模块生成计划。
type ModulePlan struct {
	Name         string
	IntervalSec  int
	Def          *ModuleDef
	SelectedOID  map[string]bool // 本模块纳入生成的对象 OID（表=表 OID，标量/列=列 OID）
	HasSelection bool            // 设备勾选集是否覆盖本模块（勾选优先于默认集）
}

// DevicePlan 单设备生成输入。
type DevicePlan struct {
	Device            *model.Device
	Auth              *AuthPlan
	Modules           []*ModulePlan
	Offset            int  // 主周期内错峰偏移（6.3.4，进产物注释与元数据）
	PollSec           int  // 主周期（traffic 档）
	SelectionNarrowed bool // 勾选收窄：设备存在显式勾选行，模块集=勾选集（默认集未并入）——随产物 devices[].selection_mode 显形供下发闸口径注记
	// Gnmi 设备 gNMI 订阅档案计划（ZV392 包件三；nil=设备无 gNMI 订阅，SNMP 生成链零回归）。
	// 依据=devices.gnmi_* 三列（0032 迁移，原 0030 撞号改号），解析/值域闸走 repo.ParseDeviceGnmi（写闸同函数）。
	// 只被 telegraf 引擎装配消费（inputs.gnmi 段；载体须 telegraf-gnmi），其余引擎不消费。
	Gnmi *repo.DeviceGnmiProfile
}

// ObjectDefsCount 对象定义数（标量+表列合计，不含实例展开——6.3.4 上限 60 的计数口径）。
func (dp *DevicePlan) ObjectDefsCount() int {
	n := 0
	for _, mp := range dp.Modules {
		n += len(mp.Def.Scalars)
		for _, t := range mp.Def.Tables {
			n += len(t.Columns)
		}
	}
	return n
}

// ModuleOIDs 本计划模块的对象 OID 集（walk 根=get 标量 OID∪表 OID）。
func (mp *ModulePlan) WalkRoots() []string {
	roots := []string{}
	for _, s := range mp.Def.Scalars {
		if mp.SelectedOID[s.OID] {
			roots = append(roots, s.OID)
		}
	}
	for _, t := range mp.Def.Tables {
		if len(tableSelectedCols(mp, t)) > 0 {
			roots = append(roots, t.OID)
		}
	}
	sort.Strings(roots)
	return roots
}

// tableSelectedCols 表内纳入生成的列（勾选过滤后）。
func tableSelectedCols(mp *ModulePlan, t TableDef) []ColDef {
	out := []ColDef{}
	for _, c := range t.Columns {
		if mp.SelectedOID[c.OID] {
			out = append(out, c)
		}
	}
	return out
}

// scalarSelected 标量纳入生成。
func scalarSelected(mp *ModulePlan, s ScalarDef) bool { return mp.SelectedOID[s.OID] }

// planForDevice 组装单设备计划（含 ④⑤ 校验与勾选/默认集聚合）。
func (s *Service) planForDevice(dev *model.Device, credFull *repo.CredentialFull, engine string) (*DevicePlan, error) {
	// N3 口径归一：档案不完整=引用实体数据态问题，走 ValidationError（422 族）与
	// 同族业务校验同口径——同函数修复记录 #4（invalid_collect_tier）「精确报因 + 422」先例 +
	// configedit cred_map_incomplete 族命名先例；原裸 error 经 API 层兜底 500 generate_failed
	// 与同族不一致（ N3 登记）。触发条件/报文文案零改。
	if dev.SnmpVersion == nil {
		return nil, &ValidationError{Code: "device_profile_incomplete", Message: fmt.Sprintf(
			"设备 %d 档案不完整：snmp_version 必填（6.1.1 采集组一次落全）", dev.ID)}
	}
	// 采集档位值域与写侧枚举闸同权威（修复记录 #4，fulltest-mib）：值非法≠必填缺失，
	// 精确报因 + ValidationError（422）——存量垃圾档位（写侧闸前入库）不再以 500「必填」误导
	if dev.CollectTier != model.CollectTierCore && dev.CollectTier != model.CollectTierAgg && dev.CollectTier != model.CollectTierAccess {
		return nil, &ValidationError{Code: "invalid_collect_tier", Message: fmt.Sprintf(
			"设备 %d collect_tier 值非法 %q（合法 core|aggregation|access，6.1.1）", dev.ID, dev.CollectTier)}
	}
	// N3 口径归一：凭据缺失=设备档案数据态问题（6.1.2.1 凭据禁逐台散存），走
	// ValidationError（422 族）与同族业务校验同口径——同条件同码先例零自造第二套：
	// onboard.go no_credential（dev.CredentialID==nil → 422「设备未引用凭据档案」）+
	// oidtest.go 同条件同码同文族；原裸 error 经 API 层兜底 500 generate_failed 与同族
	// 不一致（ N3 同族观察、 登记备查）。触发条件/报文文案零改。
	if dev.CredentialID == nil || credFull == nil {
		return nil, &ValidationError{Code: "no_credential", Message: fmt.Sprintf(
			"设备 %d 未引用凭据档案（凭据禁逐台散存，6.1.2.1）", dev.ID)}
	}
	// 采集归属唯一性（6.3.3 防双采）：结构上单值字段，此处校验非空 + 与生成目标一致（引擎层再校验实例匹配）
	// N3 口径归一：同条件同码——vmagent.go collector_missing（6.3.3 同文）先例，
	// plan 层同条件提早拦也走 ValidationError（422 族）；原裸 error 经 API 兜底 500 口径不一致
	//（ N3 登记）。触发条件/报文文案零改。
	if dev.CollectorInstanceID == nil {
		return nil, &ValidationError{Code: "collector_missing", Message: fmt.Sprintf(
			"设备 %d 未设置采集归属（collector_instance_id）——不生成悬空配置（6.3.3）", dev.ID)}
	}
	auth, err := s.buildAuthPlan(dev, credFull)
	if err != nil {
		return nil, err
	}
	// ZV392 包件三：gNMI 订阅档案入计划（nil=无订阅；解析失败=档案值域未过，422 同族拦截
	// ——写闸（repo.ValidateDeviceGnmi）与生成计划层同函数复跑，禁两处分叉）。
	gnmiProf, gerr := repo.ParseDeviceGnmi(dev)
	if gerr != nil {
		return nil, &ValidationError{Code: "invalid_gnmi", Message: gerr.Error()}
	}
	// 勾选集聚合：module → oid 集
	selByModule := map[string]map[string]bool{}
	selRows, err := s.DB.ListOIDSelections(dev.ID, "")
	if err != nil {
		return nil, err
	}
	for _, r := range selRows {
		if r.Enabled == 0 {
			continue // enabled=0 不生成
		}
		if selByModule[r.Module] == nil {
			selByModule[r.Module] = map[string]bool{}
		}
		selByModule[r.Module][r.OID] = true
	}
	// ④ pending OID 拦死（6.2.3.2：待核不许进默认集/生成集，一期无活口）
	pending := []string{}
	for _, r := range selRows {
		if r.Enabled == 1 && r.VerifyStatus != nil && *r.VerifyStatus == model.OIDVerifyPending {
			pending = append(pending, fmt.Sprintf("%s(module=%s,source=%s)", r.OID, r.Module, ptrStr(r.Source)))
		}
	}
	if len(pending) > 0 {
		return nil, &ValidationError{Code: "pending_oid_blocked", Message: "勾选集中含待核 OID（verify_status=pending）：待核不进生成集，只许可选集并明示状态（6.2.3.2；一期无「知情强制」活口）", Details: pending}
	}
	// 模块集收窄（G-B2-1/P4 修复，2026-11-06）：设备存在显式勾选行（oid_selections 任一行，
	// 含 enabled=0 停用行）即「勾选模式」——模块集=有 enabled 勾选的模块，默认集不再并入：
	// 勾选可清空默认集、仅下发勾选模块（snmpd-only 设备勾 system_poll 即可避开 entPhySensor
	// 首行抽点必拦的 entity_health——原语义默认集∪勾选只增不减，勾选无法清空默认集，部署链
	// 在 snmpd-only 形态不可达）。无任何勾选行=未作选择 → 全默认集（存量语义零变化）。
	// 恢复默认集=清空该设备全部勾选行（PUT 空集逐模块删行）；组维度勾选（6.2.9）不进本判定
	// （planForDevice 一期只读设备维度行——口径不变，组收窄归后续任务）。
	// 全部停用（有行无 enabled）=勾选集为空 → 拒绝生成零模块计划（空产物只会把错误推给下游闸）。
	explicitSelections := len(selRows) > 0
	moduleNames := map[string]bool{}
	if explicitSelections {
		for m := range selByModule {
			moduleNames[m] = true
		}
		if len(moduleNames) == 0 {
			return nil, &ValidationError{Code: "empty_selection", Message: fmt.Sprintf(
				"设备 %d 勾选集为空（存在勾选行但无 enabled 勾选）——勾选收窄模式下禁生成零模块计划：至少勾选一个模块，或清空该设备全部勾选行恢复默认集", dev.ID)}
		}
	} else {
		for _, m := range DefaultSetModules(dev.DeviceType) {
			moduleNames[m] = true
		}
	}
	if engine == model.GenEngineVMAgent || engine == model.GenEngineTelegraf || engine == model.GenEngineCategraf {
		// 抓取/采集配置只含轮询模块；asset 模块不进轮询（纳管拉一次+每日低频刷新）
		// snmp.yml 仍完整包含 asset 模块（exporter 侧按需取）。
	}
	if len(s.Modules) > 0 {
		filter := map[string]bool{}
		for _, m := range s.Modules {
			filter[m] = true
		}
		for m := range moduleNames {
			if !filter[m] {
				delete(moduleNames, m)
			}
		}
	}
	dp := &DevicePlan{Device: dev, Auth: auth, PollSec: moduleInterval("traffic", dev.CollectTier), SelectionNarrowed: explicitSelections, Gnmi: gnmiProf}
	dp.Offset = DeviceOffsetSeed(dev.ID, dp.PollSec) // 错峰偏移（6.3.4：设备哈希在周期内均匀错峰）
	var unmatched []unmatchedOID
	for m := range moduleNames {
		def, ok := registry[m]
		if !ok {
			// 未知模块：只有勾选集里出现的模块名——语义登记表未登记 → 生成层拒（禁对未知模块编造语义）
			return nil, &ValidationError{Code: "unknown_module", Message: fmt.Sprintf("模块 %s 不在 MIB 语义登记表（内置登记表覆盖必采 41 对象；厂商私有对象归 T7 包管理链登记后启用）", m), Details: []string{m}}
		}
		mp := &ModulePlan{Name: m, IntervalSec: moduleInterval(def.Tier, dev.CollectTier), Def: def, SelectedOID: map[string]bool{}}
		// 默认：全量登记对象
		for _, sc := range def.Scalars {
			mp.SelectedOID[sc.OID] = true
		}
		for _, t := range def.Tables {
			for _, c := range t.Columns {
				mp.SelectedOID[c.OID] = true
			}
		}
		if sel, ok := selByModule[m]; ok && len(sel) > 0 {
			mp.HasSelection = true
			// 勾选过滤：仅勾选 OID；登记表外勾选逐条记 unmatched（禁静默跳过——含黑名单对象必须显形拦截）
			for oid := range mp.SelectedOID {
				if !sel[oid] {
					delete(mp.SelectedOID, oid)
				}
			}
			// 关联键必采（6.3.5 B 组：ifName 关联键必采；6.3.6.3 接口以 ifName 为关联键）：
			// 表有勾选列即强制纳入其 lookup 列（不作数值指标，作标签关联）。
			// 2026-11-26 华为品牌包实证扩展：关联键与业务列分属同模块不同表时（如
			// entPhysicalName 在 entPhysicalTable、业务列在 hwEntityStateTable），
			// 按 INDEX 签名跨表强制纳入——与 snmpyml 渲染层 modLookups 的签名分组
			// 同口径；同表情形（ifName）行为不变。
			sigOf := func(ixs []IndexCol) string {
				names := make([]string, 0, len(ixs))
				for _, ix := range ixs {
					names = append(names, ix.Name)
				}
				return strings.Join(names, ",")
			}
			sigSelected := map[string]bool{}
			sigLookups := map[string][]string{}
			for _, t := range def.Tables {
				sig := sigOf(t.Indexes)
				for _, c := range t.Columns {
					if mp.SelectedOID[c.OID] && !c.IsLookup {
						sigSelected[sig] = true
					}
					if c.IsLookup {
						sigLookups[sig] = append(sigLookups[sig], c.OID)
					}
				}
			}
			for sig, oids := range sigLookups {
				if sigSelected[sig] {
					for _, oid := range oids {
						mp.SelectedOID[oid] = true
					}
				}
			}
			for oid := range sel {
				if !mp.SelectedOID[oid] {
					unmatched = append(unmatched, unmatchedOID{OID: oid, Module: m})
				}
			}
			if len(mp.SelectedOID) == 0 {
				continue
			}
		}
		if mp.IntervalSec == 0 && def.Tier == "asset" {
			// asset 模块保留（供纳管拉取/低频），不进 vmagent 轮询
		}
		dp.Modules = append(dp.Modules, mp)
	}
	sort.Slice(dp.Modules, func(i, j int) bool { return dp.Modules[i].Name < dp.Modules[j].Name })
	// ⑤ 黑名单/整树/文本轮询化护栏（先于未知 OID 报错——黑名单命中必须点名说明）
	if err := ValidateBlacklist(dp); err != nil {
		return nil, err
	}
	// 登记表外勾选：黑名单 OID 显形拦截（点名+说明），其余未知 OID 拒绝（禁对登记表外对象编造语义；厂商私有对象归 T7 链）
	if len(unmatched) > 0 {
		blk := map[string]string{}
		for _, t := range blacklistTables {
			blk[t.OID] = t.Name
		}
		var blocked, unknown []string
		for _, u := range unmatched {
			hit := ""
			for base, name := range blk {
				if u.OID == base || strings.HasPrefix(u.OID, base+".") {
					hit = fmt.Sprintf("%s（%s：大表黑名单对象——禁入默认集与常规轮询集，6.3.4；勾选被拒并说明）", u.OID, name)
					break
				}
			}
			if hit != "" {
				blocked = append(blocked, hit)
			} else {
				unknown = append(unknown, fmt.Sprintf("%s(module=%s)", u.OID, u.Module))
			}
		}
		if len(blocked) > 0 {
			sort.Strings(blocked)
			return nil, &ValidationError{Code: "blacklist_blocked", Message: "walk 范围护栏拦截：勾选集含大表黑名单对象（6.3.4/8.4）", Details: blocked}
		}
		if len(unknown) > 0 {
			sort.Strings(unknown)
			return nil, &ValidationError{Code: "oid_not_in_registry", Message: "勾选 OID 不在 MIB 语义登记表（内置登记表覆盖必采 41 对象；厂商私有对象经 T7 包管理链登记编译后启用——6.2.1/6.2.2）", Details: unknown}
		}
	}
	// 定义数上限（6.3.4）
	if n := dp.ObjectDefsCount(); n > MaxObjectDefsPerDevice {
		return nil, &ValidationError{Code: "over_budget", Message: fmt.Sprintf("对象定义数 %d 超单设备默认集上限 60（6.3.4；勾选需收敛）", n), Details: []string{dev.Name}}
	}
	return dp, nil
}

// buildAuthPlan 凭据档案 → 引用记法计划（v3 按登记修正；无登记型号 pending）。
func (s *Service) buildAuthPlan(dev *model.Device, credFull *repo.CredentialFull) (*AuthPlan, error) {
	c := credFull.Credential
	ap := &AuthPlan{Name: fmt.Sprintf("cred_%d", c.ID), CredentialID: c.ID}
	switch c.Kind {
	case model.CredentialKindSNMPv2c:
		if dev.SnmpVersion != nil && *dev.SnmpVersion == "v3" {
			return nil, fmt.Errorf("设备 %d 为 v3 但引用了 v2c 档案（kind 不匹配）", dev.ID)
		}
		ap.Version = "v2c"
		ap.CommunityRef = fmt.Sprintf("cred://%d", c.ID)
		return ap, nil
	case model.CredentialKindSNMPv3:
		if dev.SnmpVersion == nil || *dev.SnmpVersion != "v3" {
			return nil, fmt.Errorf("设备 %d 引用了 v3 档案但 SNMP 版本非 v3", dev.ID)
		}
		ap.Version = "v3"
		if c.V3Username != nil {
			ap.Username = *c.V3Username
		}
		if c.V3SecurityLevel != nil {
			ap.SecurityLevel = *c.V3SecurityLevel
		}
		if c.V3AuthProtocol != nil {
			ap.AuthProtocol = *c.V3AuthProtocol
		}
		if c.V3PrivProtocol != nil {
			ap.PrivProtocol = *c.V3PrivProtocol
		}
		if c.V3Context != nil {
			ap.Context = *c.V3Context
		}
		ap.AuthPassRef = fmt.Sprintf("cred://%d#auth", c.ID)
		ap.PrivPassRef = fmt.Sprintf("cred://%d#priv", c.ID)
		// v3 逐型号登记（2.1）：推导状态 + 登记行参数修正（6.1.2.2 两级取值）
		status, err := s.DB.DeriveV3Status(dev)
		if err != nil {
			return nil, err
		}
		ap.V3Status = status
		regs, err := s.DB.ListV3Verifications(dev.Model)
		if err != nil {
			return nil, err
		}
		for _, r := range regs {
			// N1 跟进修复（，2026-11-17）：exporter_version 比对双方按 repo.CanonicalVersion
			// 归一（版本库台账单一前缀口径，与  CheckVersionCompat 同口径）——登记行以登记人
			// 传入形态入库（存量 v 形「v0.31.0」），钉版面 s.ExporterVersion 取库面 canonical 字面
			// 「0.31.0」（VS-5），基线缺省面又是官方 tag 形「v0.31.0」，裸串比对两方向恒失配 →
			// verified 推导落待验证标红（ §7 未验项第一条）。归一只消除同版本异形字面，
			// 矩阵外版本（0.29.0 等）依旧失配 → 待验证路径不变，拦截语义零放宽。
			if r.Result != model.V3ResultVerified ||
				repo.CanonicalVersion(r.ExporterVersion) != repo.CanonicalVersion(s.ExporterVersion) {
				continue
			}
			if dev.Firmware != nil && *dev.Firmware != "" && r.Firmware != *dev.Firmware {
				continue
			}
			var tp map[string]string
			if err := json.Unmarshal(r.TestedParams, &tp); err != nil {
				continue
			}
			ap.WithModelCorrectionStrings(tp)
			ap.CorrectedBy = fmt.Sprintf("v3_verifications#%d(%s/%s)", r.ID, r.Model, r.Firmware)
			break
		}
		return ap, nil
	default:
		// N3 口径归一（，2026-11-17）：凭据 kind 值在档（SPEC 3.7 枚举含 SSH 族
		// ssh_key|ssh_password|device_config_ssh——合法档值非写侧非法枚举）但 SNMP 生成链
		// 不支持（A9/SSH 模板归 T15 批次），与同族业务校验同口径走 ValidationError（422 族）；
		// 原裸 error 经 API 层 writeGenError 兜底 500 generate_failed 与同族不一致
		// （ 未验项④登记备查，本线即改此一处）。触发条件（default 臂：kind 非
		// v2c/v3）/报文文案逐字零改＝业务判定零改。同条件精确码先例经全库检索不存在
		// （auth_unsupported=v3 协议不在矩阵、no_credential=凭据缺失、写侧 kind 闸=400
		// bad_request 非法枚举值、credentials.go 会话面同文族裸 error——均非本条件）：
		// 立码 credential_kind_unsupported 循 _unsupported 422 族命名族先例
		// （auth_unsupported/edge_series_unsupported/sse_unsupported）与  立码模式
		// （精确报因+422，device_profile_incomplete 先例）；票面禁硬套 no_credential
		// （凭据缺失是不同业务条件）遵守。
		return nil, &ValidationError{Code: "credential_kind_unsupported", Message: fmt.Sprintf("凭据 kind %s 不支持生成（A9/SSH 模板归 T15 批次）", c.Kind)}
	}
}

// WithModelCorrectionStrings tested_params 键位覆盖（与 snmpx.WithModelCorrection 同口径，只覆盖非空键）。
func (a *AuthPlan) WithModelCorrectionStrings(tp map[string]string) {
	if v, ok := tp["security_level"]; ok && v != "" {
		a.SecurityLevel = v
	}
	if v, ok := tp["auth_protocol"]; ok && v != "" {
		a.AuthProtocol = v
	}
	if v, ok := tp["priv_protocol"]; ok && v != "" {
		a.PrivProtocol = v
	}
	if v, ok := tp["username"]; ok && v != "" {
		a.Username = v
	}
	if v, ok := tp["context"]; ok {
		a.Context = v
	}
}

type unmatchedOID struct {
	OID    string
	Module string
}

// ValidationError 生成前校验错误（422 出参；details 逐条可读）。
type ValidationError struct {
	Code    string
	Message string
	Details []string
}

func (e *ValidationError) Error() string {
	if len(e.Details) > 0 {
		return fmt.Sprintf("%s: %s（明细 %d 条）", e.Code, e.Message, len(e.Details))
	}
	return e.Message
}

func ptrStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ValidateBlacklist ⑤ walk 范围护栏（大表黑名单/整树 walk/文本轮询化；对一切路径生效——6.3.4/8.4）。
func ValidateBlacklist(dp *DevicePlan) error {
	blocked := []string{}
	bl := map[string]string{}
	for _, t := range blacklistTables {
		bl[t.OID] = t.Name
	}
	for _, mp := range dp.Modules {
		if mp.IntervalSec == 0 {
			continue // asset 模块不进轮询，不在本护栏语义内（低频拉取路径另有护栏归纳管链）
		}
		for _, root := range mp.WalkRoots() {
			for _, pre := range wholeTreePrefixes {
				if root == pre {
					blocked = append(blocked, fmt.Sprintf("整树 walk %s（模块 %s）", root, mp.Name))
				}
			}
			if name, ok := bl[root]; ok {
				blocked = append(blocked, fmt.Sprintf("大表黑名单 %s（模块 %s，禁入常规轮询集——只许拓扑专项低频/按需定点查）", name, mp.Name))
			}
		}
		// 文本轮询化拦截（6.3.6.4 轮询集纯度）：文本类列进非 asset 档轮询被拒
		for _, t := range mp.Def.Tables {
			for _, c := range t.Columns {
				if mp.SelectedOID[c.OID] && c.Type == "OctetString" && !c.IsLookup && mp.IntervalSec > 0 {
					if reason, ok := bigTextOIDPrefixes[c.OID]; ok {
						blocked = append(blocked, fmt.Sprintf("文本对象 %s(%s) 轮询化（模块 %s）——只许纳管/资产低频拉取", reason, c.OID, mp.Name))
					}
				}
			}
		}
	}
	if len(blocked) > 0 {
		sort.Strings(blocked)
		return &ValidationError{Code: "blacklist_blocked", Message: "walk 范围护栏拦截：请求集含黑名单对象（6.3.4 大表黑名单；8.4 高危门禁）", Details: blocked}
	}
	return nil
}

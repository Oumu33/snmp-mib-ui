// meta.go —— 下发链的版本产物元数据解析与 planCtx（一次 Plan 调用的上下文状态；
// Service 本身无跨请求状态）。产物元数据（artifact.auths/modules）为生成链（WP-03）落库事实，
// 本包按 JSON 直读——不依赖上游内部类型。
package dispatch

import (
	"context"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
)

// AuthMeta 产物 auth 段元数据（validation_result.artifact.auths 行）。
type AuthMeta struct {
	Name          string `json:"name"`
	CredentialID  int64  `json:"credential_id"`
	Version       string `json:"version"`
	SecurityLevel string `json:"security_level,omitempty"`
	AuthProtocol  string `json:"auth_protocol,omitempty"`
	PrivProtocol  string `json:"priv_protocol,omitempty"`
	V3Status      string `json:"v3_status,omitempty"`
	CommunityRef  string `json:"community_ref,omitempty"`
}

// ModuleMetaLight 产物 module 元数据（validation_result.artifact.modules 行）。
type ModuleMetaLight struct {
	Name        string   `json:"name"`
	IntervalSec int      `json:"interval_sec"`
	OIDs        []string `json:"oids"`
	GetOids     []string `json:"get_oids"`
	WalkRoots   []string `json:"walk_roots"`
	Hash        string   `json:"hash,omitempty"`
}

type deviceMetaLight struct {
	DeviceID      int64    `json:"device_id"`
	Name          string   `json:"name"`
	OffsetSec     int      `json:"offset_sec"`
	PollSec       int      `json:"poll_sec"`
	Modules       []string `json:"modules"`
	AssetModules  []string `json:"asset_modules"`  // asset 档在场模块（snmp.yml 产物；抽验面按勾选集全覆盖——G-B2-1/P4）
	SelectionMode string   `json:"selection_mode"` // checked=勾选收窄 | default=默认集 | ""=旧产物未标注
}

type artifactShape struct {
	Auths             []AuthMeta        `json:"auths"`
	Modules           []ModuleMetaLight `json:"modules"`
	Devices           []deviceMetaLight `json:"devices"`
	CredentialBearing bool              `json:"credential_bearing"`
}

// planCtx 一次 Plan 调用的上下文（闸→校验→建单共用）。
type planCtx struct {
	ver        *model.ConfigVersion
	target     *model.ConfigTarget
	inst       *model.ComponentInstance // 生效动作/试加载/落盘对象实例（external 载体经  归属解析补齐）
	activeMeta *repo.ConfigVersionMeta
	req        *DispatchRequest
	report     *DispatchCheckReport
	diff       *configgen.ModuleDiff

	newAuths    []AuthMeta
	baseAuths   []AuthMeta
	newModules  []ModuleMetaLight
	baseModules []ModuleMetaLight
	artifact    artifactShape // 本版本产物元数据（devices 抽验来源）

	primaryHost             int64 // 主分片主机（延迟解析缓存）
	credentialFullPreverify bool  // 凭据类改动 → 抽验升级全量预验（8.4①）

	db *repo.DB // Plan 调用内共享（Service 的 db 别名，供 ctx 方法用）

	runCtx context.Context // 下发请求上下文（PlanContext 透传；nil=Background）——抽验总时限的父上下文
}

func dbOf(c *planCtx) *repo.DB { return c.db }

// baseVersionNo 基准版本号（文案用）。
func (c *planCtx) baseVersionNo() int64 { return c.diff.BaseVersionNo }

// authChangedNames 闸四差异清单用（auth 变更名清单）。
func (c *planCtx) authChangedNames() []string {
	_, _, changed := compareAuths(c.baseAuths, c.newAuths)
	return changed
}

// bigTableAdded 新增 module 的 walk 根黑名单判定（8.4③）。
func (c *planCtx) bigTableAdded() (string, bool) {
	baseSet := map[string]bool{}
	for _, m := range c.baseModules {
		baseSet[m.Name] = true
	}
	for _, m := range c.newModules {
		if !baseSet[m.Name] {
			for _, root := range m.WalkRoots {
				if name, blocked := configgen.BlacklistedWalkRoot(root); blocked {
					return name + "（module " + m.Name + "）", true
				}
			}
		}
	}
	// 既有 module 新增 walk 根同样过闸（扩 walk 子树=新增采集范围）
	baseRoots := map[string]bool{}
	for _, m := range c.baseModules {
		for _, r := range m.WalkRoots {
			baseRoots[m.Name+"|"+r] = true
		}
	}
	for _, m := range c.newModules {
		for _, r := range m.WalkRoots {
			if !baseRoots[m.Name+"|"+r] {
				if name, blocked := configgen.BlacklistedWalkRoot(r); blocked {
					return name + "（module " + m.Name + "）", true
				}
			}
		}
	}
	return "", false
}

// compareAuths auth 段差异（增/删/改——8.4 凭据类与删 auth 门禁的判定键：
// 版本/安全级别/协议/凭据引用任一变化即「改」）。
func compareAuths(base, new []AuthMeta) (added, removed, changed []string) {
	baseSet := map[string]AuthMeta{}
	for _, a := range base {
		baseSet[a.Name] = a
	}
	newSet := map[string]AuthMeta{}
	for _, a := range new {
		newSet[a.Name] = a
	}
	for _, a := range new {
		if _, ok := baseSet[a.Name]; !ok {
			added = append(added, a.Name)
			continue
		}
		b := baseSet[a.Name]
		if b.Version != a.Version || b.SecurityLevel != a.SecurityLevel ||
			b.AuthProtocol != a.AuthProtocol || b.PrivProtocol != a.PrivProtocol ||
			b.CredentialID != a.CredentialID {
			changed = append(changed, a.Name)
		}
	}
	for _, a := range base {
		if _, ok := newSet[a.Name]; !ok {
			removed = append(removed, a.Name)
		}
	}
	return added, removed, changed
}

// loadArtifact 解析版本产物元数据（无 artifact 的版本——空集如实）。
func loadArtifact(v *model.ConfigVersion) artifactShape {
	var out artifactShape
	if len(v.ValidationResult) > 0 {
		var vr struct {
			Artifact artifactShape `json:"artifact"`
		}
		if json.Unmarshal(v.ValidationResult, &vr) == nil {
			out = vr.Artifact
		}
	}
	return out
}

// diffAgainstActive 与现行 active 的 module diff（active=nil=全新首次）。
func (s *Service) diffAgainstActive(versionID int64, active *repo.ConfigVersionMeta) (*configgen.ModuleDiff, error) {
	gen := configgen.New(s.db, model.BaselineExporterVersion, nil)
	return gen.DiffBetween(versionID, active)
}

// effectFor 生效矩阵行（锁定闸与生效动作依据）。config_kind 按组件键派生（snmp.yml/抓取配置/告警规则
// ——DESIGN §6 首批三行；其余组件无行=未登记按锁定处理）。
func (s *Service) effectFor(target *model.ConfigTarget) (*model.EffectMatrixRow, error) {
	return EffectForConfigTarget(s.db, target)
}

// EffectForConfigTarget 生效矩阵行派生（包级导出：WP-06 公开回滚建单用同一派生——禁第二套
// config_kind 派生实现造成矩阵判定分叉）。
func EffectForConfigTarget(db *repo.DB, target *model.ConfigTarget) (*model.EffectMatrixRow, error) {
	if target.InstanceID == nil {
		return nil, nil
	}
	inst, err := db.GetInstanceByID(*target.InstanceID)
	if err != nil || inst == nil {
		return nil, err
	}
	// ：旗标型目标（format=flags）的配置种类=组件「各自配置」（种子矩阵
	// 既有行：restart 生效）；缺省 snmp.yml 只适用于 snmp-exporter 抓取面。
	if target.Format == "flags" {
		return db.GetEffectMatrixRow(inst.ComponentID, "各自配置")
	}
	// config_kind 派生与种子 configKindByComponent 逐键对齐（2026-12-04 修复：
	// 此前缺省 "snmp.yml" 只对 snmp-exporter 成立，telegraf 等组件的配置目标
	// 永远查不到矩阵行、被 effect_matrix_missing 误锁——种子给每组件恰一行，
	// 派生必须同口径）。
	kind := "各自配置"
	switch target.ComponentKey {
	case "snmp-exporter":
		kind = "snmp.yml"
	case "vmagent":
		kind = "抓取配置"
	case "vmalert":
		kind = "告警规则"
	case "victoria-metrics":
		kind = "自身参数"
	case "alertmanager":
		kind = "路由配置"
	case "grafana":
		kind = "provisioning/各自配置"
	case "categraf":
		// ：categraf SNMP 插件配置（input.snmp/snmp.toml）——external 载体经归属解析
		// 后派生到锚实例的组件；矩阵行=组件种子 kind（插件配置）。
		kind = "插件配置"
	}
	return db.GetEffectMatrixRow(inst.ComponentID, kind)
}

// primaryHostID 主分片主机（试加载/闭合检查的目标机）。
func (c *planCtx) primaryHostID() int64 {
	if c.primaryHost == 0 {
		// 延迟解析：主 target → instance → host
		if c.target.InstanceID != nil {
			if inst, err := dbOf(c).GetInstanceByID(*c.target.InstanceID); err == nil && inst != nil {
				c.primaryHost = inst.HostID
			}
		}
	}
	return c.primaryHost
}

// deviceRef 抽验设备行（设备档案 + 产物 module 归属；AssetModules=asset 档在场模块，
// SelectionMode=勾选集口径注记——抽验面与报告口径的产物事实源）。
type deviceRef struct {
	ID            int64
	MgmtIP        string
	Port          int
	ModuleNames   []string
	AssetModules  []string
	SelectionMode string
}

// devices 受影响设备（产物 devices × 设备档案交叉；档案缺失 = 抽验无凭据来源，如实报错）。
func (c *planCtx) devices(db *repo.DB) ([]deviceRef, error) {
	out := []deviceRef{}
	for _, dm := range c.artifact.Devices {
		dev, err := db.GetDeviceFull(dm.DeviceID)
		if err != nil || dev == nil {
			return nil, &GateError{Code: "sampling_device_missing", HTTP: 422,
				Message: fmt.Sprintf("产物设备 %d 档案不可读——抽验无据，禁无抽验下发（8.3）", dm.DeviceID)}
		}
		out = append(out, deviceRef{ID: dev.ID, MgmtIP: dev.MgmtIP, Port: dev.Port,
			ModuleNames: dm.Modules, AssetModules: dm.AssetModules, SelectionMode: dm.SelectionMode})
	}
	return out, nil
}

// changedOIDsByModule 改动 OID 集（module → 新增 OID；删除 OID 不可抽验——其效果由三步终判
// 样本数对账闭合，8.2 步三）。纯改动 module（hash 变但无新增）返回空集。
func (c *planCtx) changedOIDsByModule() map[string][]string {
	baseOIDs := map[string]map[string]bool{}
	for _, m := range c.baseModules {
		set := map[string]bool{}
		for _, o := range m.OIDs {
			set[o] = true
		}
		baseOIDs[m.Name] = set
	}
	out := map[string][]string{}
	for _, m := range c.newModules {
		base, had := baseOIDs[m.Name]
		for _, o := range m.OIDs {
			if !had || !base[o] {
				out[m.Name] = append(out[m.Name], o)
			}
		}
	}
	return out
}

// isColumnOID OID 是否表列（walk 语义——抽验走首行抽点）。
func (c *planCtx) isColumnOID(module, oid string) bool {
	for _, m := range c.newModules {
		if m.Name != module {
			continue
		}
		for _, g := range m.GetOids {
			if g == oid {
				return false
			}
		}
		return true
	}
	return false
}

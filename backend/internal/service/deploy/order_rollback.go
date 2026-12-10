// order_rollback.go —— 件2 部署单整单回滚（2026-11-25），同时是件5 升级判败自动回滚的共用底座。
//
// 整单回滚 = 以原订单为基准，对单内每台主机每个组件回到「原订单之前」的状态：
//   - 版本：回到该主机该组件上一个成功订单（install/upgrade/整单回滚单；execute 模式且该台成功）
//     钉定的版本与其二进制产物；没有上一版、上一版无产物、产物已不可用的项给出人话原因，不回滚该项；
//   - 配置：原订单携带过配置（安装单 configs / 升级单带过去的配置）才写回上一版配置内容，
//     上一版曾是平台生效版本则收口推回 active（ActivateRestoredVersion，与配置回滚链同一收口）；
//     配置下发单（config_update）整单回滚走既有 config-versions 回滚链（configedit.RollbackLinked，
//     经 SetConfigRestorer 注入；rollback_of_order 关联原单）。
//
// 回滚本身建成新订单：deploy_orders.order_type=rollback，plan.OrderType=upgrade（执行段=以上一版
// 为目标的反向升级：备份→停服→投上一版二进制→[写回旧配置]→起服→三步终判），复用同一引擎、
// 同一判败恢复、任务中心与审计。同一原订单已有进行中的回滚单时拒绝；回滚单自身不再自动回滚
// （判败=引擎内恢复到回滚前状态，不在两版本之间横跳）。
package deploy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// ConfigRestorer 配置下发单的整单回滚通道（api 层注入 configedit.RollbackLinked——deploy 包不反向
// 依赖 configedit）。只建单不入队（入队由引擎统一做）；返回回滚单号与是否幂等回放。
type ConfigRestorer func(versionID, rollbackOfOrder int64, actor repo.AuditActor) (orderID int64, replay bool, err error)

// SetConfigRestorer 装配配置回滚通道（router 装配时注入；nil=未装配，配置下发单整单回滚如实报错）。
func (e *Engine) SetConfigRestorer(f ConfigRestorer) {
	e.mu.Lock()
	e.configRestorer = f
	e.mu.Unlock()
}

// 整单回滚模式与单项动作。
const (
	RollbackModeDeployOrder   = "deploy_order"   // 安装/升级单：版本（+配置）回到上一版
	RollbackModeConfigVersion = "config_version" // 配置下发单：配置回到下发前的生效版本

	RollbackActionRestore = "restore"
	RollbackActionSkip    = "skip"
	RollbackActionKeep    = "keep" // 配置不动（附原因）
	RollbackActionReclaim = "reclaim" // ZV392 缺口3：失败台 docker 项按订单标签回收本单容器（清理语义，非版本回滚）
)

// RollbackPreviewConfig 单项的配置回写预览。
type RollbackPreviewConfig struct {
	TargetID      int64  `json:"target_id,omitempty"`
	FilePath      string `json:"file_path,omitempty"`
	FromVersionID int64  `json:"from_version_id,omitempty"`
	ToVersionID   int64  `json:"to_version_id,omitempty"`
	ToVersionNo   int64  `json:"to_version_no,omitempty"`
	PromoteActive bool   `json:"promote_active"`
	Action        string `json:"action"` // restore|keep
	Reason        string `json:"reason,omitempty"`
}

// RollbackPreviewItem 单项（一台主机上一个组件）的回滚预览。
type RollbackPreviewItem struct {
	HostID       int64                  `json:"host_id"`
	HostName     string                 `json:"host_name"`
	ComponentKey string                 `json:"component_key"`
	Action       string                 `json:"action"` // restore|skip|reclaim
	Reason       string                 `json:"reason,omitempty"`
	ReclaimOrderID int64                `json:"reclaim_order_id,omitempty"` // ZV392 缺口3：reclaim 项指向的失败原单号
	FromVersion  string                 `json:"from_version,omitempty"`
	ToVersion    string                 `json:"to_version,omitempty"`
	ToVersionID  int64                  `json:"to_version_id,omitempty"`
	PrevOrderID  int64                  `json:"prev_order_id,omitempty"`
	Config       *RollbackPreviewConfig `json:"config,omitempty"`

	pin *model.RollbackItemPin // 建单载体（不出 API）
}

// ConfigVersionRollbackRef 配置下发单整单回滚目标（config-versions 回滚链入参）。
type ConfigVersionRollbackRef struct {
	TargetID      int64  `json:"target_id"`
	ComponentKey  string `json:"component_key"`
	FromVersionID int64  `json:"from_version_id"`
	ToVersionID   int64  `json:"to_version_id"`
	ToVersionNo   int64  `json:"to_version_no"`
}

// OrderRollbackPreview 整单回滚预览（二次确认面板的数据源；建单前同一解析结果再算一遍）。
type OrderRollbackPreview struct {
	OrderID         int64                     `json:"order_id"`
	OrderType       string                    `json:"order_type"`
	OrderStatus     string                    `json:"order_status"`
	Mode            string                    `json:"mode,omitempty"`
	Blocked         string                    `json:"blocked,omitempty"` // 非空=整单不可回滚（人话原因）
	InFlightOrderID int64                     `json:"in_flight_order_id,omitempty"`
	Items           []RollbackPreviewItem     `json:"items"`
	Restorable      int                       `json:"restorable"`
	Reclaimable     int                       `json:"reclaimable,omitempty"` // ZV392 缺口3：回收项数（全败 docker 安装单的清理面）
	ConfigRollback  *ConfigVersionRollbackRef `json:"config_rollback,omitempty"`
}

// OrderRollbackResult 整单回滚建单回执。
type OrderRollbackResult struct {
	OrderID int64                 `json:"order_id"`
	TaskID  *int64                `json:"task_id"`
	Replay  bool                  `json:"replay"`
	Mode    string                `json:"mode"`
	Preview *OrderRollbackPreview `json:"preview"`
}

// ---- 计划判别与取用辅助（引擎执行段共用）----

// IsDeployRollbackOrder 是否部署单整单回滚单（order_type=rollback 且 targets.rollback_kind=deploy_order）。
func IsDeployRollbackOrder(o *model.DeployOrder) bool {
	if o == nil || o.OrderType != model.OrderTypeRollback {
		return false
	}
	var head struct {
		RollbackKind string `json:"rollback_kind"`
	}
	return json.Unmarshal(o.Targets, &head) == nil && head.RollbackKind == model.RollbackKindDeployOrder
}

// rollbackOfOrderOf 回滚单指向的原订单（部署单整单回滚与下发链回滚单同名字段 rollback_of_order）。
func rollbackOfOrderOf(o *model.DeployOrder) int64 {
	var head struct {
		RollbackOfOrder int64 `json:"rollback_of_order"`
	}
	if json.Unmarshal(o.Targets, &head) != nil {
		return 0
	}
	return head.RollbackOfOrder
}

// isUpgradeExec 是否按升级执行段跑（升级单 / 部署单整单回滚单）。
func isUpgradeExec(o *model.DeployOrder, plan *model.OrderTargetPlan) bool {
	if o != nil && o.OrderType == model.OrderTypeUpgrade {
		return true
	}
	return plan != nil && plan.RollbackKind == model.RollbackKindDeployOrder
}

func rollbackItemFor(plan *model.OrderTargetPlan, hostID int64, key string) *model.RollbackItemPin {
	if plan == nil {
		return nil
	}
	for i := range plan.RollbackItems {
		if plan.RollbackItems[i].HostID == hostID && plan.RollbackItems[i].ComponentKey == key {
			return &plan.RollbackItems[i]
		}
	}
	return nil
}

func upgradeCarryFor(plan *model.OrderTargetPlan, hostID int64, key string) *model.UpgradeConfigCarry {
	if plan == nil {
		return nil
	}
	for i := range plan.UpgradeConfigs {
		if plan.UpgradeConfigs[i].HostID == hostID && plan.UpgradeConfigs[i].ComponentKey == key {
			return &plan.UpgradeConfigs[i]
		}
	}
	return nil
}

// artifactFor binary_swap 产物取用：整单回滚单按逐主机项取上一版产物；其余按组件取。
func artifactFor(plan *model.OrderTargetPlan, hostID int64, key string) (model.ArtifactRef, bool) {
	if it := rollbackItemFor(plan, hostID, key); it != nil {
		return it.Artifact, it.Artifact.Path != ""
	}
	art, ok := plan.Artifacts[key]
	return art, ok
}

// configStepRef 升级执行段的配置落盘依据（件5 带过去的新配置 / 件2 写回的旧配置）。
type configStepRef struct {
	VersionID         int64
	FilePath          string
	CredentialBearing bool
	MarkDispatched    bool // 落盘后版本 generated→dispatched（件5 带过去的新配置；写回旧配置不动状态）
}

func configStepFor(plan *model.OrderTargetPlan, hostID int64, key string) *configStepRef {
	if c := upgradeCarryFor(plan, hostID, key); c != nil {
		return &configStepRef{VersionID: c.VersionID, FilePath: c.FilePath, CredentialBearing: c.CredentialBearing, MarkDispatched: true}
	}
	if it := rollbackItemFor(plan, hostID, key); it != nil && it.Config != nil {
		return &configStepRef{VersionID: it.Config.RestoreVersionID, FilePath: it.Config.FilePath, CredentialBearing: it.Config.CredentialBearing}
	}
	return nil
}

// InsertConfigSteps 在指定组件的 binary_swap 之后插入 render_config 步（换二进制后、起服前落盘配置），
// 并按插入后顺序重排 seq。keys 为需落盘配置的组件集；action 为步骤动作名。
func InsertConfigSteps(hr *model.HostRun, keys map[string]bool, action string) {
	if len(keys) == 0 {
		return
	}
	out := make([]model.OrderStep, 0, len(hr.Steps)+len(keys))
	for _, s := range hr.Steps {
		out = append(out, s)
		if s.Stage == model.StageBinarySwap && keys[s.ComponentKey] {
			out = append(out, model.OrderStep{ComponentKey: s.ComponentKey, Stage: model.StageRenderConfig,
				Action: action, Status: model.StepPending})
		}
	}
	for i := range out {
		out[i].Seq = int64(i + 1)
	}
	hr.Steps = out
}

// WithUpgradeConfigSteps 升级单步骤骨架补配置落盘步（件5：每条带过去的配置一步）。
func WithUpgradeConfigSteps(steps model.OrderSteps, carries []model.UpgradeConfigCarry) model.OrderSteps {
	for i := range steps.Hosts {
		keys := map[string]bool{}
		for _, c := range carries {
			if c.HostID == steps.Hosts[i].HostID {
				keys[c.ComponentKey] = true
			}
		}
		InsertConfigSteps(&steps.Hosts[i], keys, "upgrade_config_carry")
	}
	return steps
}

// ---- 解析：上一版从哪来 ----

func (e *Engine) listAllOrders() ([]model.DeployOrder, error) {
	var all []model.DeployOrder
	for page := 1; ; page++ {
		orders, total, err := e.db.ListOrders("", page, 200)
		if err != nil {
			return nil, err
		}
		all = append(all, orders...)
		if len(orders) == 0 || page*200 >= total {
			break
		}
	}
	return all, nil
}

func hostRunStatus(o *model.DeployOrder, hostID int64) string {
	var steps model.OrderSteps
	if json.Unmarshal(o.Steps, &steps) != nil {
		return ""
	}
	for _, h := range steps.Hosts {
		if h.HostID == hostID {
			return h.Status
		}
	}
	return ""
}

func containsKey(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}

// orderTouch 一个成功订单在某主机某组件上留下的版本/产物/配置事实。
type orderTouch struct {
	OrderID           int64
	Pin               *model.OrderVersionPin
	Artifact          *model.ArtifactRef
	ConfigVersionID   int64 // 本单在该主机该组件落盘的配置版本（0=未携带配置）
	ConfigActiveAfter bool  // 该配置版本在本单成功后为平台生效版本
}

// touchOf 订单 o 是否在 hostID×key 上成功改过版本（install/upgrade/整单回滚单；execute；该台成功）。
func (e *Engine) touchOf(o *model.DeployOrder, hostID int64, key string) *orderTouch {
	deployRollback := IsDeployRollbackOrder(o)
	if o.OrderType != model.OrderTypeInstall && o.OrderType != model.OrderTypeUpgrade && !deployRollback {
		return nil
	}
	var plan model.OrderTargetPlan
	if json.Unmarshal(o.Targets, &plan) != nil || plan.ExecMode != model.ExecModeExec {
		return nil
	}
	if hostRunStatus(o, hostID) != model.HostRunSucceeded {
		return nil
	}
	t := &orderTouch{OrderID: o.ID}
	if deployRollback {
		it := rollbackItemFor(&plan, hostID, key)
		if it == nil {
			return nil
		}
		pin, art := it.To, it.Artifact
		t.Pin, t.Artifact = &pin, &art
		if it.Config != nil {
			t.ConfigVersionID, t.ConfigActiveAfter = it.Config.RestoreVersionID, it.Config.PromoteActive
		}
		return t
	}
	if !containsKey(plan.ResolvedKeys, key) {
		return nil
	}
	if pin, ok := plan.Versions[key]; ok {
		p := pin
		t.Pin = &p
	}
	if art, ok := plan.Artifacts[key]; ok {
		a := art
		t.Artifact = &a
	}
	if c := upgradeCarryFor(&plan, hostID, key); c != nil {
		t.ConfigVersionID, t.ConfigActiveAfter = c.VersionID, true
	} else if ref, ok := plan.Configs[key]; ok && ref.ConfigVersionID != 0 && o.OrderType == model.OrderTypeInstall {
		t.ConfigVersionID = ref.ConfigVersionID
	}
	return t
}

// LandedConfigVersionFor 该主机该组件最近一次成功订单落盘的配置版本（件5「当前配置」兜底：
// 安装单携配置只落盘不推进 active，平台生效指针为空时以此为当前内容依据）。0=无记录。
func (e *Engine) LandedConfigVersionFor(hostID int64, key string) (versionID, orderID int64, err error) {
	all, err := e.listAllOrders()
	if err != nil {
		return 0, 0, err
	}
	for i := range all { // id 降序：先见者为最近
		if t := e.touchOf(&all[i], hostID, key); t != nil {
			if t.ConfigVersionID != 0 {
				return t.ConfigVersionID, t.OrderID, nil
			}
			return 0, t.OrderID, nil // 最近一次部署没带配置：其后落盘内容平台无记录
		}
	}
	return 0, 0, nil
}

// ResolveOrderRollback 整单回滚解析（预览与建单同一实现）。autoHosts 非 nil=件5 自动回滚模式：
// 只解析这些主机，且不要求原单该台成功（升级判败、引擎内恢复未达成的台）。
func (e *Engine) ResolveOrderRollback(origID int64, autoHosts map[int64]bool) (*OrderRollbackPreview, error) {
	orig, err := e.db.GetOrder(origID)
	if err != nil {
		return nil, err
	}
	if orig == nil {
		return nil, &UserError{Code: "not_found", Msg: "订单不存在"}
	}
	pv := &OrderRollbackPreview{OrderID: orig.ID, OrderType: orig.OrderType, OrderStatus: orig.Status, Items: []RollbackPreviewItem{}}
	all, err := e.listAllOrders()
	if err != nil {
		return nil, err
	}
	for i := range all {
		o := &all[i]
		if o.OrderType != model.OrderTypeRollback || o.ID == orig.ID {
			continue
		}
		if (o.Status == model.OrderQueued || o.Status == model.OrderRunning) && rollbackOfOrderOf(o) == orig.ID {
			pv.InFlightOrderID = o.ID
			break
		}
	}
	auto := autoHosts != nil
	switch orig.OrderType {
	case model.OrderTypeRollback:
		pv.Blocked = "回滚单本身不再整单回滚（避免在两个版本之间来回横跳）；需要再变更请走升级或配置下发"
		return pv, nil
	case model.OrderTypeUninstall:
		pv.Blocked = "卸载单不支持整单回滚：已卸载的组件请走安装重新部署"
		return pv, nil
	case model.OrderTypeConfigUpdate:
		pv.Mode = RollbackModeConfigVersion
		e.resolveConfigOrderRollback(orig, pv)
		return pv, nil
	case model.OrderTypeInstall, model.OrderTypeUpgrade:
		pv.Mode = RollbackModeDeployOrder
	default:
		pv.Blocked = fmt.Sprintf("订单类型 %s 不支持整单回滚", orig.OrderType)
		return pv, nil
	}
	if !auto {
		switch orig.Status {
		case model.OrderQueued, model.OrderRunning:
			pv.Blocked = fmt.Sprintf("原订单仍在执行（%s），等它结束后再回滚", orig.Status)
			return pv, nil
		case model.OrderFailed:
			// ZV392 缺口3：全败 docker 安装单不拦死——失败台 docker 项有本单遗留（孤儿容器：
			// 实例行只在成功收口回写，DB 无 instance 行，卸载单与版本回滚都够不着），逐项
			// 解析出「按订单标签回收本单容器」清理项（RollbackActionReclaim）；其余形态维持
			// 原拦（systemd 判败台残留归卸载单；升级判败引擎内已恢复）。
			var peek model.OrderTargetPlan
			if !(json.Unmarshal(orig.Targets, &peek) == nil && peek.ExecMode == model.ExecModeExec &&
				peek.OrderType == model.OrderTypeInstall && PlanHasDocker(&peek)) {
				pv.Blocked = "原订单全部失败：主机上没有本单造成的有效变更（升级判败时引擎已自动恢复旧版；非 docker 安装单的判败台残留归卸载单清理），无需整单回滚"
				return pv, nil
			}
		}
	}
	var plan model.OrderTargetPlan
	if err := json.Unmarshal(orig.Targets, &plan); err != nil {
		return nil, fmt.Errorf("订单 %d targets 解析失败: %w", orig.ID, err)
	}
	if plan.ExecMode != model.ExecModeExec {
		pv.Blocked = "原订单是 dry_run（只做了预检，没有改动主机），无需回滚"
		return pv, nil
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(orig.Steps, &steps); err != nil {
		return nil, fmt.Errorf("订单 %d steps 解析失败: %w", orig.ID, err)
	}
	for _, h := range steps.Hosts {
		if auto && !autoHosts[h.HostID] {
			continue
		}
		for _, key := range plan.ResolvedKeys {
			it := e.resolveRollbackItem(orig, &plan, h, key, all, auto)
			if it.Action == RollbackActionRestore {
				pv.Restorable++
			}
			if it.Action == RollbackActionReclaim {
				pv.Reclaimable++
			}
			pv.Items = append(pv.Items, it)
		}
	}
	return pv, nil
}

func versionSuffix(v string) string {
	if v == "" {
		return ""
	}
	return "（版本 " + v + "）"
}

// resolveRollbackItem 单项解析：在册实例 → 本单之后无新变更 → 上一版（版本+产物）→ 配置。
func (e *Engine) resolveRollbackItem(orig *model.DeployOrder, plan *model.OrderTargetPlan, h model.HostRun, key string,
	all []model.DeployOrder, auto bool) RollbackPreviewItem {

	it := RollbackPreviewItem{HostID: h.HostID, HostName: h.HostName, ComponentKey: key, Action: RollbackActionSkip}
	origPin, origPinned := plan.Versions[key]
	if origPinned {
		it.FromVersion = origPin.Version
	}
	if !auto && h.Status != model.HostRunSucceeded {
		// ZV392 缺口3：失败台 docker 项出「按订单标签回收本单容器」清理项——孤儿容器
		// （compose up 成功后健康步判败等）实例行只在成功收口回写，DB 无 instance 行，
		// 卸载单与版本回滚都够不着；按订单标签回收（mibui.order_id=<原单号>）是唯一收口。
		// 容器是否真在场执行时如实判定（不在场=零动作注记，不冒充清理完成）。
		if orig.OrderType == model.OrderTypeInstall && ChannelFor(plan, key) == model.DeployModeDocker {
			it.Action = RollbackActionReclaim
			it.ReclaimOrderID = orig.ID
			it.Reason = fmt.Sprintf("本台在原单 #%d 失败：docker 通道容器若已由本单创建，回滚单执行段按订单标签回收（mibui.order_id=%d）；容器不在场时如实注记，不冒充清理", orig.ID, orig.ID)
			return it
		}
		it.Reason = "该台在本单没有执行成功（失败或跳过），主机上的该组件没有被本单改动（升级判败时已自动恢复旧版），无需回滚"
		return it
	}
	comp, err := e.db.GetComponentByKey(key)
	if err != nil || comp == nil {
		it.Reason = "组件已不在注册表，无法回滚"
		return it
	}
	inst, err := e.db.InstanceForDeployCheck(comp.ID, h.HostID)
	if err != nil || inst == nil || inst.Status == model.InstanceUndeployed {
		it.Reason = "该主机上已没有该组件的在册实例（可能已卸载），无法回滚"
		return it
	}
	if inst.ContainerName != "" {
		it.Reason = fmt.Sprintf("docker 通道实例（容器 %s）暂不支持版本回滚：升级/回滚动作目前只覆盖 systemd 通道", inst.ContainerName)
		return it
	}
	if auto && inst.ExpectedVersion != "" {
		it.FromVersion = inst.ExpectedVersion
	}
	// 先定上一版：本单就是首次部署（无更早成功记录）时直接给无上一版原因——此时
	// 「本单之后又有变更」不成立为拒绝理由（回滚目标根本不存在，见 order_rollback_test 口径）。
	var prev *orderTouch
	for i := range all { // id 降序：先见者为最近
		o := &all[i]
		if o.ID >= orig.ID {
			continue
		}
		if t := e.touchOf(o, h.HostID, key); t != nil {
			prev = t
			break
		}
	}
	if prev == nil {
		it.Reason = "该组件在此主机上没有比本单更早的成功部署记录（本单就是首次安装），没有可回到的上一版；如需撤掉请用卸载"
		return it
	}
	for i := range all {
		o := &all[i]
		if o.ID <= orig.ID {
			continue
		}
		if t := e.touchOf(o, h.HostID, key); t != nil {
			v := ""
			if t.Pin != nil {
				v = t.Pin.Version
			}
			it.Reason = fmt.Sprintf("本单之后该组件在此主机上又有成功订单 #%d%s，整单回滚只能回退最近一次变更；请对订单 #%d 发起回滚", o.ID, versionSuffix(v), o.ID)
			return it
		}
	}
	it.PrevOrderID = prev.OrderID
	if prev.Pin == nil {
		it.Reason = fmt.Sprintf("上一次成功部署（订单 #%d）没有钉定版本，无法确定要回到哪个版本", prev.OrderID)
		return it
	}
	it.ToVersion, it.ToVersionID = prev.Pin.Version, prev.Pin.VersionID
	if prev.Artifact == nil || prev.Artifact.Path == "" {
		it.Reason = fmt.Sprintf("上一次成功部署（订单 #%d）没有登记二进制产物（docker 通道或未登记产物），平台没有可回投的旧版二进制", prev.OrderID)
		return it
	}
	art, verr := ValidateArtifact(e.cfg.ArtifactsRoot, key, *prev.Artifact)
	if verr != nil {
		it.Reason = fmt.Sprintf("旧版 %s 的二进制产物已不可用（%s）：%s", prev.Pin.Version, prev.Artifact.Path, verr.Error())
		return it
	}
	if prev.Artifact.SHA256 != "" && art.SHA256 != prev.Artifact.SHA256 {
		it.Reason = fmt.Sprintf("旧版 %s 的产物文件在登记后被改动（sha256 %.12s… ≠ 登记 %.12s…），拒绝回投", prev.Pin.Version, art.SHA256, prev.Artifact.SHA256)
		return it
	}
	if prev.Pin.ImageDigest != "" && art.SHA256 != prev.Pin.ImageDigest {
		it.Reason = fmt.Sprintf("旧版 %s 的产物 sha256 与版本库锁定摘要不一致，拒绝回投（禁错版上机）", prev.Pin.Version)
		return it
	}
	cfgView, cfgPin := e.resolveRollbackConfig(plan, h.HostID, key, prev, auto)
	it.Config = cfgView
	if origPinned && origPin.VersionID == prev.Pin.VersionID && cfgPin == nil {
		it.Reason = fmt.Sprintf("上一版与本单版本相同（%s），且本单没有改动需要写回的配置，无需回滚", prev.Pin.Version)
		return it
	}
	it.Action = RollbackActionRestore
	it.pin = &model.RollbackItemPin{
		HostID: h.HostID, ComponentKey: key, FromVersion: it.FromVersion,
		To: *prev.Pin, Artifact: art, PrevOrderID: prev.OrderID, Config: cfgPin,
	}
	return it
}

// resolveRollbackConfig 单项配置：只有原单改过配置才写回；返回预览与建单载体（nil=不动配置）。
func (e *Engine) resolveRollbackConfig(plan *model.OrderTargetPlan, hostID int64, key string, prev *orderTouch, auto bool) (*RollbackPreviewConfig, *model.ConfigRestorePin) {
	if c := upgradeCarryFor(plan, hostID, key); c != nil {
		v := &RollbackPreviewConfig{TargetID: c.TargetID, FilePath: c.FilePath, FromVersionID: c.VersionID, Action: RollbackActionKeep}
		if c.BaseVersionID == 0 {
			v.Reason = "升级前该配置文件在平台没有版本记录，无法按版本写回旧配置（配置保持升级后的内容）"
			return v, nil
		}
		if !auto && c.TargetID != 0 {
			if act, err := e.db.GetActiveVersionID(c.TargetID); err == nil && act != 0 && act != c.VersionID {
				v.Reason = fmt.Sprintf("本单之后该配置又有变更（现行生效版本 #%d），配置不随整单回滚；需要时请在配置管理里对该文件单独回滚", act)
				return v, nil
			}
		}
		base, err := e.db.GetConfigVersion(c.BaseVersionID)
		if err != nil || base == nil {
			v.Reason = fmt.Sprintf("升级前的配置版本 #%d 已不可读，无法写回", c.BaseVersionID)
			return v, nil
		}
		v.Action, v.ToVersionID, v.ToVersionNo, v.PromoteActive = RollbackActionRestore, base.ID, base.VersionNo, c.BaseIsActive
		return v, &model.ConfigRestorePin{
			TargetID: c.TargetID, FilePath: c.FilePath, RestoreVersionID: base.ID, PromoteActive: c.BaseIsActive,
			FailedVersionID: c.VersionID, CredentialBearing: c.CredentialBearing || HasCredRefs(base.Content),
		}
	}
	ref, ok := plan.Configs[key]
	if !ok || ref.ConfigVersionID == 0 {
		return nil, nil // 本单未改动配置
	}
	fp := landedConfigPath(e.cfg.DeployRoot, key, ref)
	v := &RollbackPreviewConfig{FilePath: fp, FromVersionID: ref.ConfigVersionID, Action: RollbackActionKeep}
	if prev.ConfigVersionID == 0 {
		v.Reason = fmt.Sprintf("上一次部署（订单 #%d）没有携带配置文件，平台没有可写回的旧配置（配置保持本单落盘的内容）", prev.OrderID)
		return v, nil
	}
	if prev.ConfigVersionID == ref.ConfigVersionID {
		v.Reason = "上一次部署落盘的是同一配置版本，配置无需写回"
		return v, nil
	}
	pver, err := e.db.GetConfigVersion(prev.ConfigVersionID)
	if err != nil || pver == nil {
		v.Reason = fmt.Sprintf("上一次部署落盘的配置版本 #%d 已不可读，无法写回", prev.ConfigVersionID)
		return v, nil
	}
	v.Action, v.ToVersionID, v.ToVersionNo, v.PromoteActive = RollbackActionRestore, pver.ID, pver.VersionNo, prev.ConfigActiveAfter
	return v, &model.ConfigRestorePin{
		FilePath: fp, RestoreVersionID: pver.ID, PromoteActive: prev.ConfigActiveAfter,
		CredentialBearing: ref.CredentialBearing || HasCredRefs(pver.Content),
	}
}

// resolveConfigOrderRollback 配置下发单：回到下发前的生效版本（建单时点 RollbackBaseVersionID）。
func (e *Engine) resolveConfigOrderRollback(orig *model.DeployOrder, pv *OrderRollbackPreview) {
	var dp model.DispatchTargetPlan
	if err := json.Unmarshal(orig.Targets, &dp); err != nil {
		pv.Blocked = "原订单内容不可解析，无法回滚"
		return
	}
	if orig.Status != model.OrderSucceeded {
		pv.Blocked = fmt.Sprintf("原配置下发单未成功生效（%s）：判败时下发链已自动回滚或没有落地，无需整单回滚", orig.Status)
		return
	}
	if dp.ExecMode == model.ExecModeDryRun {
		pv.Blocked = "原配置下发单是 dry_run，没有改动主机"
		return
	}
	if dp.RollbackBaseVersionID == 0 {
		pv.Blocked = "下发前该配置文件没有生效版本（首次下发），没有可回到的上一版配置"
		return
	}
	act, err := e.db.GetActiveVersionID(dp.TargetID)
	if err != nil {
		pv.Blocked = "配置目标不可读：" + err.Error()
		return
	}
	if act != dp.ConfigVersionID {
		pv.Blocked = fmt.Sprintf("本单之后该配置又有变更（现行生效版本 #%d），整单回滚只能回退最近一次变更", act)
		return
	}
	base, err := e.db.GetConfigVersion(dp.RollbackBaseVersionID)
	if err != nil || base == nil {
		pv.Blocked = fmt.Sprintf("下发前的生效版本 #%d 已不可读，无法回滚", dp.RollbackBaseVersionID)
		return
	}
	pv.ConfigRollback = &ConfigVersionRollbackRef{TargetID: dp.TargetID, ComponentKey: dp.ComponentKey,
		FromVersionID: dp.ConfigVersionID, ToVersionID: base.ID, ToVersionNo: base.VersionNo}
	for i, sl := range dp.Slices {
		it := RollbackPreviewItem{HostID: sl.HostID, HostName: sl.HostName, ComponentKey: dp.ComponentKey, Action: RollbackActionRestore,
			Config: &RollbackPreviewConfig{TargetID: dp.TargetID, FilePath: sl.FilePath, FromVersionID: dp.ConfigVersionID,
				ToVersionID: base.ID, ToVersionNo: base.VersionNo, PromoteActive: true, Action: RollbackActionRestore}}
		if i > 0 {
			it.Action = RollbackActionSkip
			it.Config.Action = RollbackActionKeep
			it.Reason = "配置回滚链按配置目标所属实例执行，扩展灰度分片主机不在回滚范围；需要时请对该主机的配置文件单独回滚"
		} else {
			pv.Restorable++
		}
		pv.Items = append(pv.Items, it)
	}
}

func skipReasons(pv *OrderRollbackPreview) string {
	parts := []string{}
	for _, it := range pv.Items {
		if it.Action == RollbackActionSkip && it.Reason != "" {
			parts = append(parts, fmt.Sprintf("%s/%s：%s", it.HostName, it.ComponentKey, it.Reason))
		}
	}
	if len(parts) == 0 {
		return "单内没有组件项"
	}
	return strings.Join(parts, "；")
}

// ---- 建单 ----

// CreateOrderRollback 整单回滚建单（手动=API；自动=升级判败恢复未达成）。拒绝：进行中的回滚单（409
// rollback_in_progress）、整单不可回滚（rollback_blocked）、无可回滚项（rollback_nothing，附逐项原因）。
func (e *Engine) CreateOrderRollback(origID int64, actor repo.AuditActor, trigger string, autoHosts map[int64]bool) (*OrderRollbackResult, error) {
	pv, err := e.ResolveOrderRollback(origID, autoHosts)
	if err != nil {
		return nil, err
	}
	if pv.InFlightOrderID != 0 {
		return nil, &UserError{Code: "rollback_in_progress",
			Msg: fmt.Sprintf("原订单 #%d 已有进行中的回滚单 #%d，等它结束后再操作", origID, pv.InFlightOrderID)}
	}
	if pv.Blocked != "" {
		return nil, &UserError{Code: "rollback_blocked", Msg: pv.Blocked}
	}
	if pv.Restorable == 0 && pv.Reclaimable == 0 {
		return nil, &UserError{Code: "rollback_nothing", Msg: "本单没有可回滚的项：" + skipReasons(pv)}
	}
	if trigger == "" {
		trigger = model.RollbackTriggerManual
	}
	res := &OrderRollbackResult{Mode: pv.Mode, Preview: pv}
	if pv.Mode == RollbackModeConfigVersion {
		e.mu.Lock()
		restorer := e.configRestorer
		e.mu.Unlock()
		if restorer == nil {
			return nil, fmt.Errorf("配置回滚通道未装配（无法经 config-versions 回滚链建单）")
		}
		id, replay, err := restorer(pv.ConfigRollback.ToVersionID, origID, actor)
		if err != nil {
			return nil, err
		}
		res.OrderID, res.Replay = id, replay
	} else {
		id, replay, err := e.createDeployRollbackOrder(origID, pv, actor, trigger)
		if err != nil {
			return nil, err
		}
		res.OrderID, res.Replay = id, replay
	}
	if !res.Replay {
		e.Enqueue(res.OrderID)
	}
	if o, err := e.db.GetOrder(res.OrderID); err == nil && o != nil {
		res.TaskID = o.TaskID
	}
	items := make([]map[string]any, 0, len(pv.Items))
	for _, it := range pv.Items {
		row := map[string]any{"host_id": it.HostID, "component_key": it.ComponentKey, "action": it.Action,
			"from_version": it.FromVersion, "to_version": it.ToVersion, "prev_order_id": it.PrevOrderID, "reason": it.Reason}
		if it.Action == RollbackActionReclaim {
			row["reclaim_order_id"] = it.ReclaimOrderID
		}
		if it.Config != nil {
			row["config"] = map[string]any{"action": it.Config.Action, "from_version_id": it.Config.FromVersionID,
				"to_version_id": it.Config.ToVersionID, "reason": it.Config.Reason}
		}
		items = append(items, row)
	}
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorID: actor.ID, ActorName: actorNameOrSystem(actor), Action: model.AuditActionDeployOrderRollback,
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", origID),
		Detail: mustJSON(map[string]any{
			"rollback_order_id": res.OrderID, "mode": pv.Mode, "trigger": trigger, "replay": res.Replay,
			"restorable": pv.Restorable, "items": items,
			"note": "整单回滚建单：版本回到上一个成功订单的钉定版本、配置写回上一版（配置下发单走 config-versions 回滚链）；回滚单走同一引擎与三步终判",
		}),
	})
	e.taskEvent(origID, model.TaskEventLog, map[string]any{
		"kind": "rollback", "rollback_triggered": true, "rollback_order_id": res.OrderID, "trigger": trigger,
		"note": fmt.Sprintf("整单回滚已建单 #%d（%s，可回滚 %d 项）；执行进度见回滚单任务详情", res.OrderID, pv.Mode, pv.Restorable),
	})
	return res, nil
}

// createDeployRollbackOrder 部署单整单回滚单落库（order_type=rollback；逐主机按本台项构建升级步骤骨架）。
func (e *Engine) createDeployRollbackOrder(origID int64, pv *OrderRollbackPreview, actor repo.AuditActor, trigger string) (int64, bool, error) {
	items := []model.RollbackItemPin{}
	hostOrder := []int64{}
	hostName := map[int64]string{}
	byHost := map[int64][]string{}
	keys := []string{}
	keySeen := map[string]bool{}
	comps := map[string]model.Component{}
	arts := map[string]model.ArtifactRef{}
	// ZV392 缺口3：reclaim 项收集（失败台×docker 项的按订单标签回收目标；与 restore 项并行落计划）。
	reclaims := []model.RollbackReclaimPin{}
	reclaimByHost := map[int64][]string{}
	for _, it := range pv.Items {
		if it.Action == RollbackActionReclaim {
			reclaims = append(reclaims, model.RollbackReclaimPin{HostID: it.HostID, ComponentKey: it.ComponentKey,
				ReclaimOrderID: it.ReclaimOrderID, Reason: it.Reason})
			if _, seen := hostName[it.HostID]; !seen {
				hostOrder = append(hostOrder, it.HostID)
				hostName[it.HostID] = it.HostName
			}
			if !containsKey(reclaimByHost[it.HostID], it.ComponentKey) {
				reclaimByHost[it.HostID] = append(reclaimByHost[it.HostID], it.ComponentKey)
			}
			continue
		}
		if it.Action != RollbackActionRestore || it.pin == nil {
			continue
		}
		items = append(items, *it.pin)
		if _, ok := byHost[it.HostID]; !ok {
			hostOrder = append(hostOrder, it.HostID)
			hostName[it.HostID] = it.HostName
		}
		byHost[it.HostID] = append(byHost[it.HostID], it.ComponentKey)
		if !keySeen[it.ComponentKey] {
			keySeen[it.ComponentKey] = true
			keys = append(keys, it.ComponentKey)
			if comp, err := e.db.GetComponentByKey(it.ComponentKey) ; err == nil && comp != nil {
				comps[it.ComponentKey] = *comp
			}
			arts[it.ComponentKey] = it.pin.Artifact // 预检磁盘余量口径（逐主机投递按 rollback_items 取）
		}
	}
	steps := model.OrderSteps{Hosts: []model.HostRun{}}
	for _, hid := range hostOrder {
		host := model.Host{ID: hid, Name: hostName[hid]}
		if h, err := e.db.GetHost(hid); err == nil && h != nil {
			host = *h
		}
		if restoreKeys, hasRestore := byHost[hid]; hasRestore {
			// restore 面：既有升级骨架（备份→停服→投旧版→[写回配置]→起服→三步终判），
			// 配置步插入同前；ZV392 缺口3：本台 reclaim 项作为附加段缀后（restore 判败停台时
			// reclaim 步如实 skipped——回收优先级让位恢复，事件流/审计显形）。
			built := BuildOrderSteps(model.OrderTypeUpgrade, restoreKeys, []model.Host{host}, nil)
			hr := built.Hosts[0]
			cfgKeys := map[string]bool{}
			for _, it := range items {
				if it.HostID == hid && it.Config != nil {
					cfgKeys[it.ComponentKey] = true
				}
			}
			InsertConfigSteps(&hr, cfgKeys, "rollback_config_restore")
			seq := int64(len(hr.Steps)) + 1
			for _, rk := range reclaimByHost[hid] {
				hr.Steps = append(hr.Steps, model.OrderStep{Seq: seq, ComponentKey: rk,
					Stage: model.StageOrphanReclaim, Action: "reclaim_orphan_containers", Status: model.StepPending})
				seq++
			}
			steps.Hosts = append(steps.Hosts, hr)
			continue
		}
		// ZV392 缺口3：reclaim-only 主机（全败 docker 安装单的失败台）——最小骨架
		//（preflight + 逐组件 orphan_reclaim 段；无 restore 项可执行，禁虚挂升级步骤）。
		hr := model.HostRun{HostID: hid, HostName: hostName[hid], Status: model.HostRunPending, Steps: []model.OrderStep{}}
		seq := int64(1)
		hr.Steps = append(hr.Steps, model.OrderStep{Seq: seq, Stage: model.StagePreflight, Action: "preflight", Status: model.StepPending})
		seq++
		for _, rk := range reclaimByHost[hid] {
			hr.Steps = append(hr.Steps, model.OrderStep{Seq: seq, ComponentKey: rk,
				Stage: model.StageOrphanReclaim, Action: "reclaim_orphan_containers", Status: model.StepPending})
			seq++
		}
		steps.Hosts = append(steps.Hosts, hr)
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUpgrade, ExecMode: model.ExecModeExec,
		ComponentKeys: keys, ResolvedKeys: keys, AutoAdded: []string{}, HostIDs: hostOrder,
		Artifacts: arts, Components: comps,
		RollbackKind: model.RollbackKindDeployOrder, RollbackOfOrder: origID, RollbackTrigger: trigger, RollbackItems: items,
		// ZV392 缺口3：回收项随单落计划（执行段按 mibui.order_id 标签回收本单容器）。
		RollbackReclaims: reclaims,
		Notes: []string{
			fmt.Sprintf("整单回滚原订单 #%d（触发：%s）：逐主机×组件回到原订单之前的版本与配置。", origID, trigger),
			"执行段=以上一版为目标的反向升级：备份现二进制→停服→投上一版二进制（sha256 对账）→写回旧配置（如有）→起服→三步终判（进程在/探活过/数据面抽验）。",
			"回滚判败：引擎内恢复到回滚前状态并留痕；回滚单不再自动回滚（不在两版本间横跳）。",
			"成功收口：实例版本回写为上一版；写回的配置版本曾生效则推回 active（回滚恢复特例）。",
			fmt.Sprintf("ZV392 缺口3 收口面：%d 个失败台 docker 项按订单标签回收本单容器（orphan_reclaim 段；只回收 mibui.order_id=%d 标签容器，不碰他单；容器不在场如实注记）", len(reclaims), origID),
		},
	}
	targets, err := json.Marshal(plan)
	if err != nil {
		return 0, false, err
	}
	stepsJSON, err := json.Marshal(steps)
	if err != nil {
		return 0, false, err
	}
	sum := sha256.Sum256(targets)
	id, replay, err := e.db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeRollback, PlanHash: fmt.Sprintf("rb-order-%d-%s", origID, hex.EncodeToString(sum[:])),
		Targets: targets, Steps: stepsJSON, CreatedBy: actor.ID, Actor: actor,
	})
	if err != nil {
		return 0, false, fmt.Errorf("整单回滚建单失败: %w", err)
	}
	return id, replay, nil
}

// ---- 收口 ----

// finishLifecycleExtras runOrder execute 收口挂点：整单回滚单收口 / 升级带配置版本状态机收尾 /
// 升级判败且引擎内恢复未达成时自动建整单回滚单（件5 失败自动退回旧版）。
func (e *Engine) finishLifecycleExtras(o *model.DeployOrder, plan *model.OrderTargetPlan, hosts []model.HostRun, final string) {
	if plan.ExecMode != model.ExecModeExec {
		return
	}
	if plan.RollbackKind == model.RollbackKindDeployOrder {
		e.finishDeployRollback(o, plan, hosts, final)
		return
	}
	if o.OrderType != model.OrderTypeUpgrade {
		return
	}
	for i := range hosts {
		e.finishUpgradeConfigs(o, plan, &hosts[i])
	}
	if final != model.OrderSucceeded {
		e.autoRollbackFailedUpgrade(o, hosts)
	}
}

// writeBackRollbackInstances 整单回滚成功台回写实例版本（逐项=上一版钉定版本）。
func (e *Engine) writeBackRollbackInstances(plan *model.OrderTargetPlan, hr *model.HostRun) {
	for _, it := range plan.RollbackItems {
		if it.HostID != hr.HostID {
			continue
		}
		comp, ok := plan.Components[it.ComponentKey]
		if !ok {
			continue
		}
		if err := e.db.UpdateInstanceVersionForUpgrade(comp.ID, hr.HostID, it.To.VersionID, it.To.Version); err != nil {
			log.Printf("[deploy] 整单回滚实例版本回写失败（组件 %s 主机 %d）: %v", it.ComponentKey, hr.HostID, err)
		}
	}
}

// retireFailedConfigVersion 被回滚的配置版本收尾（dispatched/dispatch_failed → rolled_back；
// 已生效后被恢复版本顶替的由 ActivateRestoredVersion 同事务置 superseded，此处不动）。
func (e *Engine) retireFailedConfigVersion(versionID, orderID int64, note string) {
	actor := repo.AuditActor{Name: "deploy-engine"}
	ver, err := e.db.GetConfigVersion(versionID)
	if err != nil || ver == nil {
		return
	}
	extra := map[string]any{"order_id": orderID, "note": note}
	switch ver.Status {
	case model.CVStatusDispatched:
		if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatched, model.CVStatusDispatchFailed, actor, extra); err != nil {
			log.Printf("[deploy] 配置版本 %d dispatch_failed 迁移未落: %v", ver.ID, err)
			return
		}
		fallthrough
	case model.CVStatusDispatchFailed:
		if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatchFailed, model.CVStatusRolledBack, actor, extra); err != nil {
			log.Printf("[deploy] 配置版本 %d rolled_back 迁移未落: %v", ver.ID, err)
		}
	}
}

// finishDeployRollback 整单回滚单收口：成功台写回的旧配置曾生效则推回 active；被回滚的配置版本收尾；
// 审计 + 原单/回滚单任务事件留痕（原单号关联）。
func (e *Engine) finishDeployRollback(o *model.DeployOrder, plan *model.OrderTargetPlan, hosts []model.HostRun, final string) {
	actor := repo.AuditActor{Name: "deploy-engine"}
	hostOut := make([]map[string]any, 0, len(hosts))
	for _, h := range hosts {
		hostOut = append(hostOut, map[string]any{"host_id": h.HostID, "status": h.Status, "failure_msg": h.FailureMsg})
		if h.Status != model.HostRunSucceeded {
			continue
		}
		for _, it := range plan.RollbackItems {
			if it.HostID != h.HostID || it.Config == nil {
				continue
			}
			if it.Config.PromoteActive && it.Config.RestoreVersionID != 0 {
				if _, err := e.db.ActivateRestoredVersion(it.Config.RestoreVersionID, actor, map[string]any{
					"rollback_order_id": o.ID, "rollback_of_order": plan.RollbackOfOrder,
					"note": "整单回滚收口：旧配置已写回主机并随上一版三步终判通过，恢复版本推回 active（回滚恢复特例）",
				}); err != nil {
					log.Printf("[deploy] 整单回滚单 %d 恢复配置版本 %d active 推进未落: %v", o.ID, it.Config.RestoreVersionID, err)
				} else {
					e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
						"kind": "config_version", "config_version_id": it.Config.RestoreVersionID, "to": model.CVStatusActive,
						"note": "整单回滚：旧配置版本推回生效",
					})
				}
			}
			if it.Config.FailedVersionID != 0 {
				e.retireFailedConfigVersion(it.Config.FailedVersionID, o.ID, "整单回滚：主机配置已写回上一版")
			}
		}
	}
	detail := mustJSON(map[string]any{
		"rollback_order_id": o.ID, "rollback_of_order": plan.RollbackOfOrder, "trigger": plan.RollbackTrigger,
		"final": final, "hosts": hostOut,
		"note": "整单回滚单收口（成功台实例版本已回写上一版；失败台已由引擎内恢复到回滚前状态）",
	})
	for _, target := range []int64{o.ID, plan.RollbackOfOrder} {
		if target == 0 {
			continue
		}
		_ = e.db.AppendAudit(repo.AuditEntry{
			ActorName: "deploy-engine", Action: model.AuditActionDeployOrderRollbackDone,
			TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", target), Detail: detail,
		})
	}
	if plan.RollbackOfOrder != 0 {
		e.taskEvent(plan.RollbackOfOrder, model.TaskEventLog, map[string]any{
			"kind": "rollback_finished", "rollback_order_id": o.ID, "final": final,
			"note": fmt.Sprintf("整单回滚单 #%d 收口：%s", o.ID, final),
		})
	}
}

// finishUpgradeConfigs 升级带配置的版本状态机收尾（件5）：成功台 dispatched→verifying→active
// （三步终判全过才推进，旧生效版本让位 superseded）；判败台 dispatched→dispatch_failed，
// 引擎内已写回升级前配置的再 →rolled_back。
func (e *Engine) finishUpgradeConfigs(o *model.DeployOrder, plan *model.OrderTargetPlan, hr *model.HostRun) {
	actor := repo.AuditActor{Name: "deploy-engine"}
	for _, c := range plan.UpgradeConfigs {
		if c.HostID != hr.HostID {
			continue
		}
		ver, err := e.db.GetConfigVersion(c.VersionID)
		if err != nil || ver == nil || ver.Status != model.CVStatusDispatched {
			continue // 未落盘（判败在配置落盘前）或已收尾
		}
		if hr.Status == model.HostRunSucceeded {
			if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatched, model.CVStatusVerifying, actor, map[string]any{
				"order_id": o.ID, "note": "升级单三步终判全过（进程在/探活过/数据面抽验）：带过去的配置进入生效",
			}); err != nil {
				log.Printf("[deploy] 升级带配置版本 %d verifying 迁移未落: %v", ver.ID, err)
				continue
			}
			if _, err := e.db.ActivateConfigVersion(ver.ID, actor); err != nil {
				log.Printf("[deploy] 升级带配置版本 %d active 推进未落: %v", ver.ID, err)
				continue
			}
			e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
				"kind": "config_version", "config_version_id": ver.ID, "to": model.CVStatusActive,
				"note": "升级成功：带过去的配置版本推为生效（旧生效版本让位 superseded）",
			})
			continue
		}
		if err := e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatched, model.CVStatusDispatchFailed, actor, map[string]any{
			"order_id": o.ID, "note": "升级判败：带过去的配置不生效",
		}); err != nil {
			log.Printf("[deploy] 升级带配置版本 %d dispatch_failed 迁移未落: %v", ver.ID, err)
			continue
		}
		if configRestoredOnHost(hr, c.ComponentKey) {
			_ = e.db.TransitionConfigVersion(ver.ID, model.CVStatusDispatchFailed, model.CVStatusRolledBack, actor, map[string]any{
				"order_id": o.ID, "note": "升级判败：主机配置已由引擎写回升级前内容",
			})
		}
		e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
			"kind": "config_version", "config_version_id": ver.ID, "to": model.CVStatusDispatchFailed,
			"note": "升级判败：带过去的配置版本不生效（主机配置写回结果见失败步骤回执 config_restore）",
		})
	}
}

// configRestoredOnHost 失败步骤回执里该组件的配置是否已写回（config_restore.result=restored）。
func configRestoredOnHost(hr *model.HostRun, key string) bool {
	for _, s := range hr.Steps {
		if s.ComponentKey != key || s.Status != model.StepFailed || s.Detail == nil {
			continue
		}
		var d struct {
			ConfigRestore *struct {
				Result string `json:"result"`
			} `json:"config_restore"`
		}
		if json.Unmarshal(s.Detail, &d) == nil && d.ConfigRestore != nil && d.ConfigRestore.Result == "restored" {
			return true
		}
	}
	return false
}

// upgradeRestoreAchieved 判败恢复是否达成：旧版二进制回位且重起后 is-active=active，配置写回（如有）未失败。
func upgradeRestoreAchieved(detail json.RawMessage) bool {
	var d map[string]any
	if len(detail) == 0 || json.Unmarshal(detail, &d) != nil {
		return false
	}
	if d["restore"] != "attempted" {
		return false
	}
	st, _ := d["start"].(string)
	if !strings.HasPrefix(st, "旧版已起（is-active=active") {
		return false
	}
	if cr, ok := d["config_restore"].(map[string]any); ok {
		if r, _ := cr["result"].(string); r == "failed" {
			return false
		}
	}
	return true
}

// autoRollbackFailedUpgrade 件5 失败自动退回旧版：升级判败且引擎内恢复未达成的台，自动建件2 整单回滚单
// （回到升级前版本的上一成功订单产物＋升级前配置）；建不出来如实留痕原因，现场保留待人工。
func (e *Engine) autoRollbackFailedUpgrade(o *model.DeployOrder, hosts []model.HostRun) {
	need := map[int64]bool{}
	reasons := []string{}
	for _, h := range hosts {
		if h.Status == model.HostRunSucceeded {
			continue
		}
		for _, s := range h.Steps {
			if s.Status != model.StepFailed || !lifecycleRestoreStages()[s.Stage] {
				continue
			}
			if s.ErrorClass == "" {
				continue // 用户取消中断（非五分类失败）：不替用户自动动作，现场保留
			}
			if upgradeRestoreAchieved(s.Detail) {
				continue
			}
			need[h.HostID] = true
			reasons = append(reasons, fmt.Sprintf("主机 %s（#%d）组件 %s 在 %s 判败（%s），引擎内恢复未达成", h.HostName, h.HostID, s.ComponentKey, s.Stage, s.Error))
		}
	}
	if len(need) == 0 {
		return
	}
	detail := map[string]any{"order_id": o.ID, "reasons": reasons}
	res, err := e.CreateOrderRollback(o.ID, repo.AuditActor{Name: "deploy-engine"}, model.RollbackTriggerUpgradeFailed, need)
	if err != nil {
		detail["rollback_created"] = false
		detail["reason"] = err.Error()
		detail["note"] = "升级判败且引擎内恢复未达成：自动整单回滚未能建单（原因见 reason），现场保留待人工"
		e.taskEvent(o.ID, model.TaskEventLog, map[string]any{
			"kind": "rollback", "rollback_triggered": false, "reason": err.Error(), "failures": reasons,
			"note": "升级判败且引擎内恢复未达成：自动回滚未能建单，现场保留待人工",
		})
	} else {
		detail["rollback_created"] = true
		detail["rollback_order_id"] = res.OrderID
		detail["note"] = "升级判败且引擎内恢复未达成：已自动建整单回滚单回到升级前版本与配置"
	}
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorName: "deploy-engine", Action: model.AuditActionUpgradeAutoRollback,
		TargetType: model.AuditTargetDeployOrder, TargetID: fmt.Sprintf("%d", o.ID), Detail: mustJSON(detail),
	})
	log.Printf("[deploy] 升级单 %d 判败恢复未达成 → 自动整单回滚：%v", o.ID, detail["rollback_created"])
}

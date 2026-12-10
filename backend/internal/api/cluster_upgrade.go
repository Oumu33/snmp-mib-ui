package api

// cluster_upgrade.go ——  集群整群滚动升级：
//   - 入口只落状态（组行 upgrade_state）＋回滚点快照，逐节点建单由扫描器推进
//     （与  自动终判同形态：20s 一轮、进程内单工、状态落组行可追溯）；
//   - 逐节点滚：节点内组件序按 VM 集群语义定死 vmstorage → vminsert →
//     vmselect → vmauth（新版 storage 先行：存储协议向后兼容、旧版读写面
//     连新版存储无碍；反序旧 storage 可能不识新版 insert 的请求形态）；
//     含 auth 角色的节点最后滚（组对外入口在滚动全程保持旧版稳定，
//     数据面先行）；
//   - 节点单 succeeded 才推进下一节点；失败立即停滚，状态如实落
//     stopped＋原因（已升节点保持新版——混合版本如实呈现，不假装一致）；
//   - 回滚点：开滚前逐节点逐组件快照实例登记版本（pre_versions），
//     upgrade-rollback 按逆序逐节点降回快照版本（同一滚动机器反向跑）。
//   - 全程不经整群回滚（退役重装）冒充版本回滚。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// ClusterUpgradeState 组行 upgrade_state 的结构（0036）。
type ClusterUpgradeState struct {
	Status        string                                  `json:"status"` // rolling|stopped|done|rolling_back|rolled_back|rollback_stopped
	Direction     string                                  `json:"direction"`
	TargetVersion string                                  `json:"target_version"`
	ExecMode      string                                  `json:"exec_mode"`
	Nodes         []ClusterUpgradeNode                    `json:"nodes"`
	Current       int                                     `json:"current"`
	OrderIDs      []int64                                 `json:"order_ids"`
	PreVersions   map[string]map[string]ClusterPinSnap    `json:"pre_versions,omitempty"`
	StopReason    string                                  `json:"stop_reason,omitempty"`
	StartedAt     int64                                   `json:"started_at"`
	FinishedAt    int64                                   `json:"finished_at,omitempty"`
}

// ClusterUpgradeNode 滚动中的一个节点（pins=该节点各组件目标 version_id）。
type ClusterUpgradeNode struct {
	HostID  int64            `json:"host_id"`
	Pins    map[string]int64 `json:"pins"`
	OrderID int64            `json:"order_id,omitempty"`
}

// ClusterPinSnap 回滚点快照一项（实例登记版本）。
type ClusterPinSnap struct {
	VersionID int64  `json:"version_id"`
	Version   string `json:"version"`
}

// clusterRoleRank 节点内升级安全序（见文件头）：storage 先行、auth 殿后。
var clusterRoleRank = map[string]int{"vmstorage": 0, "vminsert": 1, "vmselect": 2, "vmauth": 3}

func parseClusterUpgradeState(g *model.ClusterDeployGroup) *ClusterUpgradeState {
	if len(g.UpgradeState) == 0 {
		return nil
	}
	var st ClusterUpgradeState
	if json.Unmarshal(g.UpgradeState, &st) != nil {
		return nil
	}
	return &st
}

func (s *Server) saveClusterUpgradeState(g *model.ClusterDeployGroup, st *ClusterUpgradeState) error {
	raw, _ := json.Marshal(st)
	if err := s.DB.SaveClusterGroupUpgradeState(g.ID, raw); err != nil {
		return err
	}
	g.UpgradeState = raw
	return nil
}

// groupScopedInstance 组内（主机×组件）实例行：隔离组按落位名、存量组按既有口径。
func (s *Server) groupScopedInstance(g *model.ClusterDeployGroup, hostID int64, key string) (*model.ComponentInstance, error) {
	comp, err := s.DB.GetComponentByKey(key)
	if err != nil || comp == nil {
		return nil, fmt.Errorf("组件 %s 不在注册表", key)
	}
	if g.IsolationBase > 0 {
		slug := deploy.InstanceSlug(g.IsolationBase, key)
		return s.DB.InstanceForDeployCheckScoped(comp.ID, hostID, "mibui-"+slug, "mibui-"+slug+".service")
	}
	return s.DB.InstanceForDeployCheck(comp.ID, hostID)
}

// snapshotGroupVersions 逐节点逐组件快照当前登记版本（回滚点）。
func (s *Server) snapshotGroupVersions(g *model.ClusterDeployGroup, spec *model.ClusterSpec) (map[string]map[string]ClusterPinSnap, error) {
	// 安装单版本钉定（回落源）：安装回写未落 version_id 的实例行以组安装单
	// 的整群锁版钉定补齐——旧口径快照缺钉定静默过、回滚时才被完整性闸拒。
	installPins := map[string]ClusterPinSnap{}
	for _, oid := range g.OrderIDs {
		o, oerr := s.DB.GetOrder(oid)
		if oerr != nil || o == nil {
			continue
		}
		var op model.OrderTargetPlan
		if json.Unmarshal(o.Targets, &op) != nil {
			continue
		}
		for k, pin := range op.Versions {
			if _, ok := installPins[k]; !ok && pin.VersionID > 0 {
				installPins[k] = ClusterPinSnap{VersionID: pin.VersionID, Version: pin.Version}
			}
		}
	}
	out := map[string]map[string]ClusterPinSnap{}
	for _, n := range spec.Nodes {
		per := map[string]ClusterPinSnap{}
		for _, role := range n.Roles {
			key := model.ClusterRoleComponent[role]
			inst, err := s.groupScopedInstance(g, n.HostID, key)
			if err != nil {
				return nil, err
			}
			if inst == nil {
				return nil, fmt.Errorf("主机 %d 组件 %s 无实例登记——回滚点快照不完整，拒绝开滚（先核查组部署状态）", n.HostID, key)
			}
			snap := ClusterPinSnap{Version: inst.ExpectedVersion}
			if inst.VersionID != nil {
				snap.VersionID = *inst.VersionID
			}
			if snap.VersionID == 0 {
				if pin, ok := installPins[key]; ok {
					snap = pin
				}
			}
			per[key] = snap
		}
		out[strconv.FormatInt(n.HostID, 10)] = per
	}
	return out, nil
}

// rollNodeOrder 节点滚动序：含 auth 角色的节点最后（组入口最后动），其余按 spec 序。
func rollNodeOrder(spec *model.ClusterSpec) []model.ClusterNodeSpec {
	nodes := append([]model.ClusterNodeSpec{}, spec.Nodes...)
	sort.SliceStable(nodes, func(i, j int) bool {
		authI, authJ := hasRole(nodes[i], model.ClusterRoleAuth), hasRole(nodes[j], model.ClusterRoleAuth)
		if authI != authJ {
			return authJ // 无 auth 者在前
		}
		return false
	})
	return nodes
}

func hasRole(n model.ClusterNodeSpec, role string) bool {
	for _, r := range n.Roles {
		if r == role {
			return true
		}
	}
	return false
}

// handleStartClusterUpgrade POST /api/cluster-deploy-groups/:id/upgrade
func (s *Server) handleStartClusterUpgrade(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_id", "组 id 不合法", nil)
		return
	}
	var req struct {
		Version  string `json:"version"`
		ExecMode string `json:"exec_mode"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Version) == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "整群升级须给目标版本（整群锁一版）", nil)
		return
	}
	if req.ExecMode == "" {
		req.ExecMode = model.ExecModeExec
	}
	if req.ExecMode != model.ExecModeExec {
		errBody(c, http.StatusUnprocessableEntity, "exec_mode_not_supported",
			"整群滚动升级只许 execute（dry-run 单不产生真实版本变化，滚动状态机会误判已升级）", nil)
		return
	}
	g, err := s.DB.GetClusterDeployGroup(id)
	if err != nil || g == nil {
		errBody(c, http.StatusNotFound, "group_not_found", "集群组不存在", nil)
		return
	}
	switch g.Status {
	case model.ClusterGroupPlanning, model.ClusterGroupFailedPlanning, model.ClusterGroupRolledBack:
		errBody(c, http.StatusUnprocessableEntity, "group_not_deployed",
			"组未处于已部署状态（"+g.Status+"），无可升级实例", nil)
		return
	}
	if st := parseClusterUpgradeState(g); st != nil &&
		(st.Status == "rolling" || st.Status == "rolling_back") {
		errBody(c, http.StatusConflict, "upgrade_in_progress", "该组已有滚动升级在途（状态 "+st.Status+"）", nil)
		return
	}
	var spec model.ClusterSpec
	if err := json.Unmarshal(g.SpecSnapshot, &spec); err != nil || len(spec.Nodes) == 0 {
		errBody(c, http.StatusUnprocessableEntity, "spec_missing", "组规格快照缺失，无法确定节点与角色", nil)
		return
	}
	// 整群锁一版：四组件目标钉版逐一解析（缺一即拦，禁半群升级）。
	pins := map[string]int64{}
	for _, key := range []string{"vmstorage", "vminsert", "vmselect", "vmauth"} {
		vid, _, err := s.resolveClusterVersion(key, req.Version)
		if err != nil {
			errBody(c, http.StatusUnprocessableEntity, "version_unresolvable",
				fmt.Sprintf("组件 %s 目标版本 %s 解析失败: %v", key, req.Version, err), nil)
			return
		}
		pins[key] = vid
	}
	pre, err := s.snapshotGroupVersions(g, &spec)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "snapshot_failed", err.Error(), nil)
		return
	}
	// 全节点已是目标版 → 无可滚。
	changed := false
	for _, per := range pre {
		for key, snap := range per {
			if snap.VersionID != pins[key] {
				changed = true
			}
		}
	}
	if !changed {
		errBody(c, http.StatusUnprocessableEntity, "version_unchanged",
			"组内全部实例已是目标版本 "+req.Version+"——升级必须换版", nil)
		return
	}
	st := &ClusterUpgradeState{
		Status: "rolling", Direction: "upgrade", TargetVersion: req.Version,
		ExecMode: req.ExecMode, PreVersions: pre, StartedAt: time.Now().UnixMilli(),
		OrderIDs: []int64{},
	}
	for _, n := range rollNodeOrder(&spec) {
		node := ClusterUpgradeNode{HostID: n.HostID, Pins: map[string]int64{}}
		for _, role := range n.Roles {
			node.Pins[model.ClusterRoleComponent[role]] = pins[model.ClusterRoleComponent[role]]
		}
		st.Nodes = append(st.Nodes, node)
	}
	if err := s.saveClusterUpgradeState(g, st); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	s.emitClusterGroupEvent(id, "cluster_group_upgrade", "info",
		fmt.Sprintf("集群部署组 %d 整群滚动升级已启动（目标 %s，%d 节点逐个滚）", id, req.Version, len(st.Nodes)),
		"节点内序：vmstorage→vminsert→vmselect→vmauth；含 auth 节点最后；节点探活过才推进；回滚点=开滚前版本快照")
	go s.scanClusterUpgrades(context.Background())
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"group_id": id, "upgrade_state": st},
		"generated_at": nowMs(),
		"note":         "滚动升级已落状态，扫描器逐节点建单推进；进度看组行 upgrade_state 与逐单步进"})
	_ = u
}

// handleRollbackClusterUpgrade POST /api/cluster-deploy-groups/:id/upgrade-rollback
// 按开滚前快照逆序逐节点降回（同一滚动机器反向）。
func (s *Server) handleRollbackClusterUpgrade(c *gin.Context) {
	_, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_id", "组 id 不合法", nil)
		return
	}
	g, err := s.DB.GetClusterDeployGroup(id)
	if err != nil || g == nil {
		errBody(c, http.StatusNotFound, "group_not_found", "集群组不存在", nil)
		return
	}
	prev := parseClusterUpgradeState(g)
	if prev == nil || len(prev.PreVersions) == 0 {
		errBody(c, http.StatusUnprocessableEntity, "no_rollback_point",
			"该组没有整群升级回滚点（未做过滚动升级或快照缺失）", nil)
		return
	}
	if prev.Status != "stopped" && prev.Status != "done" && prev.Status != "rollback_stopped" {
		errBody(c, http.StatusConflict, "upgrade_state_conflict",
			"当前升级状态 "+prev.Status+" 不许发起升级回滚（滚动中须先等其停稳）", nil)
		return
	}
	var spec model.ClusterSpec
	if err := json.Unmarshal(g.SpecSnapshot, &spec); err != nil {
		errBody(c, http.StatusUnprocessableEntity, "spec_missing", "组规格快照不可解析", nil)
		return
	}
	st := &ClusterUpgradeState{
		Status: "rolling_back", Direction: "rollback", TargetVersion: prev.TargetVersion,
		ExecMode: model.ExecModeExec, PreVersions: prev.PreVersions,
		StartedAt: time.Now().UnixMilli(), OrderIDs: []int64{},
	}
	ordered := rollNodeOrder(&spec)
	for i := len(ordered) - 1; i >= 0; i-- {
		n := ordered[i]
		node := ClusterUpgradeNode{HostID: n.HostID, Pins: map[string]int64{}}
		per := prev.PreVersions[strconv.FormatInt(n.HostID, 10)]
		missing := false
		for _, role := range n.Roles {
			key := model.ClusterRoleComponent[role]
			snap, ok := per[key]
			if !ok || snap.VersionID == 0 {
				missing = true
				break
			}
			node.Pins[key] = snap.VersionID
		}
		if missing {
			errBody(c, http.StatusUnprocessableEntity, "snapshot_incomplete",
				fmt.Sprintf("主机 %d 回滚点快照缺版本钉定——拒绝半套回滚", n.HostID), nil)
			return
		}
		st.Nodes = append(st.Nodes, node)
	}
	if err := s.saveClusterUpgradeState(g, st); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	s.emitClusterGroupEvent(id, "cluster_group_upgrade_rollback", "warn",
		fmt.Sprintf("集群部署组 %d 升级回滚已启动（按开滚前快照逆序降回）", id),
		"逐节点降回 pre_versions 快照版本；节点内序同升级")
	go s.scanClusterUpgrades(context.Background())
	c.JSON(http.StatusAccepted, gin.H{"data": gin.H{"group_id": id, "upgrade_state": st},
		"generated_at": nowMs(), "note": "升级回滚已落状态，扫描器逐节点推进"})
}

// StartClusterUpgradeWorker 滚动升级扫描（20s 一轮；与自动终判同形态）。
func (s *Server) StartClusterUpgradeWorker(ctx context.Context) {
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				s.scanClusterUpgrades(ctx)
			}
		}
	}()
}

func (s *Server) scanClusterUpgrades(ctx context.Context) {
	groups, err := s.DB.ListClusterDeployGroups(0)
	if err != nil {
		return
	}
	for i := range groups {
		g := &groups[i]
		st := parseClusterUpgradeState(g)
		if st == nil || (st.Status != "rolling" && st.Status != "rolling_back") {
			continue
		}
		s.advanceClusterUpgrade(ctx, g, st)
	}
}

// advanceClusterUpgrade 推进一个组一步（建当前节点单／看单状态／收口落判）。
func (s *Server) advanceClusterUpgrade(ctx context.Context, g *model.ClusterDeployGroup, st *ClusterUpgradeState) {
	if st.Current >= len(st.Nodes) {
		// 收口：落终判（trigger 区分方向）＋事件。
		st.FinishedAt = time.Now().UnixMilli()
		trigger := "auto_upgrade"
		if st.Direction == "rollback" {
			st.Status = "rolled_back"
			trigger = "auto_rollback"
		} else {
			st.Status = "done"
		}
		_ = s.saveClusterUpgradeState(g, st)
		su := &model.UserAuth{User: model.User{Username: "system:auto-upgrade"}}
		if _, err := s.runClusterVerdict(ctx, g, su, trigger); err != nil {
			s.emitClusterGroupEvent(g.ID, "cluster_group_upgrade", "warn",
				fmt.Sprintf("集群部署组 %d 滚动%s完成但自动终判失败", g.ID, st.Direction),
				err.Error())
			return
		}
		s.emitClusterGroupEvent(g.ID, "cluster_group_upgrade", "info",
			fmt.Sprintf("集群部署组 %d 整群滚动%s完成（%d 节点）", g.ID, st.Direction, len(st.Nodes)),
			"已自动触发终判（"+trigger+"）")
		return
	}
	node := &st.Nodes[st.Current]
	if node.OrderID == 0 {
		oid, err := s.createClusterNodeUpgradeOrder(g, st, node)
		if err != nil {
			st.Status = "stopped"
			if st.Direction == "rollback" {
				st.Status = "rollback_stopped"
			}
			st.StopReason = fmt.Sprintf("节点 %d 升级单建单失败: %v", node.HostID, err)
			st.FinishedAt = time.Now().UnixMilli()
			_ = s.saveClusterUpgradeState(g, st)
			s.emitClusterGroupEvent(g.ID, "cluster_group_upgrade", "warn",
				fmt.Sprintf("集群部署组 %d 滚动升级停滚（节点 %d 建单失败）", g.ID, node.HostID), st.StopReason)
			return
		}
		node.OrderID = oid
		st.OrderIDs = append(st.OrderIDs, oid)
		_ = s.saveClusterUpgradeState(g, st)
		if s.Deploy != nil {
			s.Deploy.Enqueue(oid)
		}
		return
	}
	o, err := s.DB.GetOrder(node.OrderID)
	if err != nil || o == nil {
		return
	}
	switch o.Status {
	case model.OrderSucceeded:
		st.Current++
		_ = s.saveClusterUpgradeState(g, st)
	case model.OrderFailed, model.OrderPartialFail, "cancelled":
		st.Status = "stopped"
		if st.Direction == "rollback" {
			st.Status = "rollback_stopped"
		}
		st.StopReason = fmt.Sprintf("节点 %d 升级单 #%d 状态 %s——已升节点保持当前版本，未升节点未动，混合版本如实呈现",
			node.HostID, node.OrderID, o.Status)
		st.FinishedAt = time.Now().UnixMilli()
		_ = s.saveClusterUpgradeState(g, st)
		s.emitClusterGroupEvent(g.ID, "cluster_group_upgrade", "warn",
			fmt.Sprintf("集群部署组 %d 滚动升级停滚（节点 %d 单 #%d %s）", g.ID, node.HostID, node.OrderID, o.Status),
			st.StopReason+"；处置：修复后重新发起整群升级，或走升级回滚降回快照版本")
	}
}

// createClusterNodeUpgradeOrder 单节点升级单（该节点全部角色组件、同单顺序执行）。
func (s *Server) createClusterNodeUpgradeOrder(g *model.ClusterDeployGroup, st *ClusterUpgradeState, node *ClusterUpgradeNode) (int64, error) {
	var spec model.ClusterSpec
	if err := json.Unmarshal(g.SpecSnapshot, &spec); err != nil {
		return 0, fmt.Errorf("组规格快照不可解析: %w", err)
	}
	host, err := s.DB.GetHost(node.HostID)
	if err != nil || host == nil {
		return 0, fmt.Errorf("主机 %d 不存在", node.HostID)
	}
	keys := make([]string, 0, len(node.Pins))
	for k := range node.Pins {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return clusterRoleRank[keys[i]] < clusterRoleRank[keys[j]] })
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(keys, node.Pins, nil, []int64{node.HostID})
	if err != nil {
		return 0, err
	}
	versionPins := map[string]model.OrderVersionPin{}
	for k, v := range resolved.Versions {
		versionPins[k] = model.OrderVersionPin{VersionID: v.ID, Version: v.Version, ImageDigest: v.ImageDigest, ImageDigestOCI: v.ImageDigestOCI}
	}
	// 通道沿用组部署通道：从组首单计划读 DeployModes，缺省按实例容器登记判。
	modes := map[string]string{}
	if len(g.OrderIDs) > 0 {
		if first, ferr := s.DB.GetOrder(g.OrderIDs[0]); ferr == nil && first != nil {
			var fp model.OrderTargetPlan
			if json.Unmarshal(first.Targets, &fp) == nil {
				for _, k := range keys {
					if m, ok := fp.DeployModes[k]; ok {
						modes[k] = m
					}
				}
			}
		}
	}
	if len(modes) == 0 {
		for _, k := range keys {
			if inst, ierr := s.groupScopedInstance(g, node.HostID, k); ierr == nil && inst != nil && inst.ContainerName != "" {
				modes[k] = model.DeployModeDocker
			}
		}
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUpgrade, ExecMode: st.ExecMode,
		ComponentKeys: keys, ResolvedKeys: keys, AutoAdded: []string{},
		HostIDs: []int64{node.HostID}, Versions: versionPins, Components: resolved.Components,
		DeployModes: modes, ClusterSpec: &spec, ClusterBase: g.IsolationBase,
		Notes: []string{fmt.Sprintf("集群部署组 %d 整群滚动升级·节点 %d（%s）：节点内序 vmstorage→vminsert→vmselect→vmauth；本单失败即整组停滚",
			g.ID, node.HostID, st.Direction)},
	}
	// 隔离组端口偏移（ 活验修复三）：ResolvePlan 产注册表原端口，升级单
	// 必须与安装单同口径 applyClusterIsolation——漏偏移时 compose 重生成绑回
	// 84xx 基准口，与同机存量组冲突、up 与判败恢复双双失败。
	applyClusterIsolation(&plan, g.IsolationBase)
	// planHash 混入本轮 StartedAt：CreateOrder 按 plan_hash 幂等回放——不混轮次
	// 时，上一轮已成功的同向单会被回放成「瞬间成功」而实机未动（ 活验
	// 实锤：回滚后再升级必须真执行）。轮内扫描重试 StartedAt 不变、仍幂等。
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|cluster-upgrade:%d:%d:%s:%d", resolved.PlanHash, g.ID, node.HostID, st.Direction, st.StartedAt)))
	planHash := hex.EncodeToString(sum[:])
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeUpgrade, keys, []model.Host{*host},
		func(k string) string { return deploy.ChannelFor(&plan, k) }))
	actor := repo.AuditActor{Name: "system:auto-upgrade"}
	oid, _, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeUpgrade, PlanHash: planHash,
		Targets: targets, Steps: steps, Actor: actor,
	})
	if err != nil {
		return 0, err
	}
	return oid, nil
}

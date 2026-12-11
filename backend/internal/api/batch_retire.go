// batch_retire.go ——  批量组件下线（组件级批量退役，用户 2026-11-29
// 21:58 亲提）：主机还在、只下线勾选的组件实例。后端照  批量主机退役
// 同路：逐件复用单件退役同一引擎口径（停服→删承载→实例置 undeployed→关联
// 清理）＋逐件审计；逐项回结果，部分失败不回滚已成功件。
//
// 与单件退役的差异（均为本件定版口径）：
//   - 按实例 id 定位（主机行内展开区逐实例勾选）——同主机同组件多行并存时
//     不许取错行（ 实锤：主机×组件无序解析会够不着现行行）；
//   - 批量面只许缺省保留数据（keep_data=true 固定），清数据走单件二次确认；
//   - 集群成员守卫逐件明示：隔离落位（-gN）与集群成员（未回滚组登记在册）
//     一律拦下、请走整群回滚，不许静默跳过、也不许把组拆散。
//      起成员判定改行级化身口径：基础行仅当归属组为 base==0 存量组时
//     才是其化身；归属隔离组（base>0）的化身是 -gN 落位行，基础行不拦。
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

type batchRetireRequest struct {
	InstanceIDs []int64 `json:"instance_ids"`
	ExecMode    string  `json:"exec_mode"` // 缺省 execute；只许 execute（批量真下线不做 dry-run 演练面）
}

type batchInstanceRetireItem struct {
	InstanceID   int64  `json:"instance_id"`
	ComponentKey string `json:"component_key,omitempty"`
	HostID       int64  `json:"host_id,omitempty"`
	HostName     string `json:"host_name,omitempty"`
	OK           bool   `json:"ok"`
	OrderID      int64  `json:"order_id,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// handleBatchRetireInstances POST /api/component-instances/batch-retire。
func (s *Server) handleBatchRetireInstances(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配，无法批量下线", nil)
		return
	}
	var req batchRetireRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if len(req.InstanceIDs) == 0 {
		errBody(c, http.StatusBadRequest, "empty_ids", "instance_ids 必填（非空数组）", nil)
		return
	}
	if len(req.InstanceIDs) > 50 {
		errBody(c, http.StatusBadRequest, "too_many", "单批至多 50 件", nil)
		return
	}
	seen := map[int64]bool{}
	ids := make([]int64, 0, len(req.InstanceIDs))
	for _, id := range req.InstanceIDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	membership, _ := s.DB.ClusterMembershipDetailed()
	results := make([]batchInstanceRetireItem, 0, len(ids))
	okCount := 0
	for _, id := range ids {
		item := s.retireOneInstance(u, id, membership)
		if item.OK {
			okCount++
		}
		results = append(results, item)
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"results": results, "ok_count": okCount, "total": len(results)},
		"generated_at": nowMs(),
		"note":         "逐件独立建单执行：成功件已入队下线、失败件逐件带原因、互不回滚；数据目录一律保留（清数据走单件退役二次确认）",
	})
}

// retireOneInstance 单件执行体：守卫→预览→建单→审计→入队，逐项回结果。
func (s *Server) retireOneInstance(u *model.UserAuth, instID int64, membership map[string]repo.ClusterMembershipClaim) batchInstanceRetireItem {
	item := batchInstanceRetireItem{InstanceID: instID}
	inst, err := s.DB.GetInstanceByID(instID)
	if err != nil || inst == nil {
		item.Reason = fmt.Sprintf("实例 #%d 不存在", instID)
		return item
	}
	comp, err := s.DB.GetComponentByID(inst.ComponentID)
	if err != nil || comp == nil {
		item.Reason = fmt.Sprintf("实例 #%d 的组件不在注册表", instID)
		return item
	}
	key := comp.Key
	item.ComponentKey = key
	item.HostID = inst.HostID
	if h, herr := s.DB.GetHost(inst.HostID); herr == nil && h != nil {
		item.HostName = h.Name
	}
	slug := deploy.InstanceSlugOf(inst, key)
	base := instanceSlugBase(slug, key)
	// 集群成员守卫（ 行级化身口径）：成员判定只认本行身份——隔离落位行
	// （-gN）必是其隔离组成员；基础行仅当归属组是 base==0 存量组时才是该组
	// 化身。归属组为隔离组（base>0）时其化身是 -gN 落位行、基础行不是它的
	// 成员，不许按（主机,组件）对级误拦（inst 19 死锁活证：基础行被组 #15
	// 对级成员表误判、组回滚又按落位行解析无单可建，两路互指）。
	if base > 0 && deploy.IsClusterComponentKey(key) {
		item.Reason = fmt.Sprintf("%s 是集群隔离组成员（落位 %s），请走整群回滚，不在批量下线范围", key, slug)
		return item
	}
	if claim, isMember := membership[fmt.Sprintf("%d|%s", inst.HostID, key)]; isMember && base == 0 && claim.IsolationBase == 0 {
		item.Reason = fmt.Sprintf("%s 是集群组 #%d 成员，请走整群回滚，不在批量下线范围", key, claim.GroupID)
		return item
	}
	pv, err := s.Deploy.ResolveRetirePreviewForInstance(inst)
	if err != nil {
		item.Reason = err.Error()
		return item
	}
	if pv.Blocked != "" {
		item.Reason = pv.Blocked
		return item
	}
	orderID, err := s.createInstanceRetireOrder(u, inst, pv, base)
	if err != nil {
		item.Reason = err.Error()
		return item
	}
	item.OK = true
	item.OrderID = orderID
	return item
}

// instanceSlugBase 从落位 slug 解析隔离基（vmstorage-g2 → 2；非隔离落位 0）。
func instanceSlugBase(slug, key string) int {
	if !strings.HasPrefix(slug, key+"-g") {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimPrefix(slug, key+"-g"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// createInstanceRetireOrder 按实例建 uninstall 单（照 createClusterMemberRetire
// 的编程建单路：ResolvePlan→通道按实例登记→计划→建单→入队），plan_hash 混入
// 实例 id——回放只可能命中本实例自己的旧单，绝不重蹈「回放别行旧单冒充执行」。
func (s *Server) createInstanceRetireOrder(u *model.UserAuth, inst *model.ComponentInstance, pv *deploy.RetirePreview, base int) (int64, error) {
	key := pv.ComponentKey
	hostID := inst.HostID
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan([]string{key}, nil, nil, []int64{hostID})
	if err != nil {
		return 0, err
	}
	keys := deploy.LifecycleOrderKeys(resolved, []string{key})
	if len(keys) == 0 {
		return 0, fmt.Errorf("计划解析后无请求组件")
	}
	modes, err := deploy.UninstallChannelModes(s.DB, keys, resolved.Hosts, resolved)
	if err != nil {
		return 0, err
	}
	// 通道以本实例登记为准（预览同源）：docker 登记走 docker，其余 systemd。
	if pv.Channel == model.DeployModeDocker {
		modes[key] = model.DeployModeDocker
	} else {
		delete(modes, key)
	}
	notes := []string{
		fmt.Sprintf("批量组件下线实例 #%d：停服务→删单元/容器→清平台托管文件；数据目录保留（purge_data=false）。", inst.ID),
		"执行成功实例置 undeployed、链路图节点同步移除、配置目标退出纳管（历史版本与审计保留）。",
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUninstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{key}, ResolvedKeys: keys, AutoAdded: []string{},
		HostIDs: []int64{hostID}, Components: resolved.Components, Notes: notes,
		ClusterBase: base,
	}
	if len(modes) > 0 {
		plan.DeployModes = modes
	}
	// 盐含实例 UpdatedAt（纪元）：退役→重装后实例行复用，旧终态退役单不得挡新退役
	// （2026-12-11 夜莺 systemd 真测实锤）；同纪元重复提交仍幂等回放。
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|instance-retire:%d:%d", resolved.PlanHash, inst.ID, inst.UpdatedAt)))
	planHash := hex.EncodeToString(sum[:])
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(deploy.BuildOrderSteps(model.OrderTypeUninstall, keys, resolved.Hosts, func(k string) string { return deploy.ChannelFor(&plan, k) }))
	orderID, replay, err := s.DB.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeUninstall, PlanHash: planHash,
		Targets: targets, Steps: steps, CreatedBy: &u.ID,
		Actor: repo.AuditActor{ID: &u.ID, Name: u.Username},
	})
	if err != nil {
		return 0, err
	}
	if replay {
		existing, _ := s.DB.GetOrder(orderID)
		if existing == nil {
			return 0, fmt.Errorf("幂等回放命中但订单不可读——如实报错，不冒充执行")
		}
		if existing.Status == model.OrderQueued || existing.Status == model.OrderRunning {
			return orderID, nil // 本实例的退役单已在途，认此单
		}
		if inst.Status != model.InstanceUndeployed {
			return 0, fmt.Errorf("实例 #%d 已有终态退役单 #%d（状态 %s）但实例仍在册——须先处置该单（续装或人工），不重复建单冒充", inst.ID, existing.ID, existing.Status)
		}
		return 0, fmt.Errorf("实例 #%d 已下线（退役单 #%d）", inst.ID, existing.ID)
	}
	targetIDs := make([]int64, 0, len(pv.ConfigTargets))
	for _, t := range pv.ConfigTargets {
		targetIDs = append(targetIDs, t.TargetID)
	}
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: auditActionDeployRetire,
		TargetType: model.AuditTargetDeployOrder, TargetID: strconv.FormatInt(orderID, 10),
		Detail: retireJSON(map[string]any{
			"order_id": orderID, "batch": true, "host_id": hostID, "host_name": pv.HostName,
			"component_key": key, "instance_id": inst.ID, "channel": pv.Channel,
			"keep_data": true, "purge_confirmed": false,
			"data":     "保留数据目录：" + strings.Join(pv.DataDirs, "、"),
			"services": pv.Services, "remove_files": pv.RemoveFiles,
			"config_targets_to_retire": targetIDs,
			"note":                     "批量组件下线：按实例 id 建单，停服务 → 清安装与配置文件 → 数据目录保留 → 实例销登记、配置退出纳管、链路图节点移除",
		}),
	})
	if s.Deploy != nil {
		s.Deploy.Enqueue(orderID)
	}
	return orderID, nil
}

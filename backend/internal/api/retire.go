// retire.go —— 件4 卸载下线「一键退役」API（2026-11-25）：
//
//	GET  /api/deploy-plans/retire-preview?host_id=&component_key=  二次确认面板数据（将停的服务/将删的文件/
//	                                                               数据目录/将退出纳管的配置/链路图将消失的节点与边）
//	POST /api/deploy-orders/retire                                  发起退役（= 建 uninstall 订单走现有引擎）
//
// 退役入参：keep_data 缺省 true（默认不删数据）；keep_data=false 必须同时携 purge_confirm=<组件键>
// （二次确认，防误删），否则 422 purge_confirm_required。建单走 createLifecycleOrder 同一实现：
// 同一建单闸、件6 建单前预检、件7 大动作前自动备份（原因「卸载下线 …」）、幂等计划哈希；
// 建单成功另落审计 deploy_retire_request（数据目录保留/删除口径写明）。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

const auditActionDeployRetire = "deploy_retire_request"

func retireJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`null`)
	}
	return b
}

type retireRequest struct {
	HostID       int64  `json:"host_id"`
	ComponentKey string `json:"component_key"`
	KeepData     *bool  `json:"keep_data"`     // 缺省 true
	PurgeConfirm string `json:"purge_confirm"` // keep_data=false 时必须等于 component_key
	ExecMode     string `json:"exec_mode"`     // 缺省 execute
}

// handleRetirePreview GET /api/deploy-plans/retire-preview。
func (s *Server) handleRetirePreview(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配，无法解析退役范围", nil)
		return
	}
	hostID, err := strconv.ParseInt(c.Query("host_id"), 10, 64)
	key := strings.TrimSpace(c.Query("component_key"))
	if err != nil || hostID <= 0 || key == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "host_id 与 component_key 必填", nil)
		return
	}
	pv, err := s.Deploy.ResolveRetirePreview(hostID, key)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": pv, "generated_at": nowMs()})
}

// handleRetireOrder POST /api/deploy-orders/retire。
func (s *Server) handleRetireOrder(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配，无法建退役单", nil)
		return
	}
	var req retireRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	req.ComponentKey = strings.TrimSpace(req.ComponentKey)
	if req.HostID <= 0 || req.ComponentKey == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "host_id 与 component_key 必填", nil)
		return
	}
	keep := true
	if req.KeepData != nil {
		keep = *req.KeepData
	}
	if !keep && req.PurgeConfirm != req.ComponentKey {
		errBody(c, http.StatusUnprocessableEntity, "purge_confirm_required",
			fmt.Sprintf("选择了删除数据目录：删除不可逆，需二次确认——purge_confirm 须填组件名 %s", req.ComponentKey), nil)
		return
	}
	pv, err := s.Deploy.ResolveRetirePreview(req.HostID, req.ComponentKey)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	if pv.Blocked != "" {
		errBody(c, http.StatusUnprocessableEntity, "retire_blocked", pv.Blocked, gin.H{"preview": pv})
		return
	}
	if req.ExecMode == "" {
		req.ExecMode = model.ExecModeExec
	}
	dataNote := "保留数据目录：" + strings.Join(pv.DataDirs, "、")
	if !keep {
		dataNote = "删除数据目录（已二次确认，不可逆）：" + strings.Join(pv.DataDirs, "、")
	}
	targetIDs := make([]int64, 0, len(pv.ConfigTargets))
	for _, t := range pv.ConfigTargets {
		targetIDs = append(targetIDs, t.TargetID)
	}
	creq := &createOrderRequest{
		ComponentKeys: []string{req.ComponentKey}, HostIDs: []int64{req.HostID},
		OrderType: model.OrderTypeUninstall, ExecMode: req.ExecMode, PurgeData: !keep,
		backupReason: fmt.Sprintf("卸载下线 %s@%s", req.ComponentKey, pv.HostName),
		retireDetail: map[string]any{
			"host_id": req.HostID, "host_name": pv.HostName, "component_key": req.ComponentKey,
			"instance_id": pv.InstanceID, "channel": pv.Channel, "keep_data": keep, "purge_confirmed": !keep,
			"data": dataNote, "services": pv.Services, "remove_files": pv.RemoveFiles,
			"config_targets_to_retire": targetIDs,
			"note": "一键退役：停服务 → 清安装与配置文件 → 数据目录按选项 → 实例销登记、配置退出纳管、链路图节点移除（执行成功台才销账）",
		},
	}
	s.createLifecycleOrder(c, u, creq)
}

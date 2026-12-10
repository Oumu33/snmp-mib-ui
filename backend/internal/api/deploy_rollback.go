// deploy_rollback.go —— 件2 部署单整单回滚 API（2026-11-25；原 501 占位点亮）：
//
//	GET  /api/deploy-orders/:id/rollback-preview  整单回滚预览（逐主机×组件：回到的版本/配置、不回滚项的原因）
//	POST /api/deploy-orders/:id/rollback          建整单回滚单（order_type=rollback；同一引擎/任务中心/审计）
//
// 解析与建单全在 deploy.Engine（ResolveOrderRollback / CreateOrderRollback）；本文件只做角色闸、
// 参数与错误映射。只读角色 403；同一原订单已有进行中的回滚单 409；整单不可回滚/无可回滚项 422（人话原因）。
package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configedit"
	"mibui-fusion/backend/internal/service/deploy"
)

func (s *Server) handleOrderRollbackPreview(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "订单 ID 非法", nil)
		return
	}
	if !s.rollbackOrderExists(c, id) {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配，无法解析回滚目标", nil)
		return
	}
	pv, err := s.Deploy.ResolveOrderRollback(id, nil)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": pv, "generated_at": nowMs()})
}

func (s *Server) handleOrderRollback(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "订单 ID 非法", nil)
		return
	}
	if !s.rollbackOrderExists(c, id) {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配，无法建回滚单", nil)
		return
	}
	// 件6 建单前预检（回滚=重投上一版：查磁盘）；解析失败留给 CreateOrderRollback 如实报错
	if pv, perr := s.Deploy.ResolveOrderRollback(id, nil); perr == nil && pv != nil && pv.Blocked == "" && pv.InFlightOrderID == 0 {
		in, ierr := s.rollbackPrecheckInput(pv)
		if ierr != nil {
			errBody(c, http.StatusInternalServerError, "db_error", ierr.Error(), nil)
			return
		}
		if len(in.Hosts) > 0 && !s.orderPrecheckGate(c, in) {
			return
		}
	}
	// 件7 大动作前自动备份（备份失败已写 503，动作拦截）
	if !s.preActionBackupGate(c, fmt.Sprintf("整单回滚 订单#%d", id), repo.AuditActor{ID: &u.ID, Name: u.Username}) {
		return
	}
	res, err := s.Deploy.CreateOrderRollback(id, repo.AuditActor{ID: &u.ID, Name: u.Username}, model.RollbackTriggerManual, nil)
	if err != nil {
		var ee *configedit.EditError
		if errors.As(err, &ee) {
			writeEditError(c, err)
			return
		}
		if ue, ok := err.(*deploy.UserError); ok && ue.Code == "rollback_in_progress" {
			errBody(c, http.StatusConflict, ue.Code, ue.Msg, nil)
			return
		}
		s.renderUserError(c, err)
		return
	}
	status := http.StatusAccepted
	if res.Replay {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{
		"data": res, "generated_at": nowMs(),
		"note": "整单回滚单已建并入执行队列（幂等键=计划哈希；同一计划重复提交沿用原回滚单）；进度见任务中心",
	})
}

// rollbackOrderExists 原订单在场校验（不存在 404；引擎未装配时也先给出订单级结论）。
// GetOrder 对缺行返回 sql.ErrNoRows（非 (nil,nil)），须与 o==nil 一并归 404（同 deploy_reports 口径）。
func (s *Server) rollbackOrderExists(c *gin.Context, id int64) bool {
	o, err := s.DB.GetOrder(id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return false
	}
	if o == nil {
		errBody(c, http.StatusNotFound, "not_found", "订单不存在", nil)
		return false
	}
	return true
}

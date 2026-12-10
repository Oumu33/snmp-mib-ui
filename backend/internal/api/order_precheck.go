// order_precheck.go —— 件6 部署前预检 API（2026-11-25）：
//
//	POST /api/deploy-plans/precheck  单独预检（入参同 POST /api/deploy-orders；不建单、不落库）
//
// 建单入口共用同一函数 orderPrecheckGate：install / upgrade / uninstall（含一键退役）在
// api/deploy_orders.go，整单回滚在 api/deploy_rollback.go。检查逻辑全在 deploy.RunOrderPrecheck。
package api

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/deploy"
)

// runOrderPrecheck 跑预检（引擎已装配走引擎通道；未装配=实测项未知，不发起网络）。
func (s *Server) runOrderPrecheck(c *gin.Context, in deploy.OrderPrecheckInput) (*deploy.OrderPrecheckReport, error) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 90*time.Second)
	defer cancel()
	if s.Deploy != nil {
		return s.Deploy.OrderPrecheck(ctx, in)
	}
	return deploy.RunOrderPrecheck(ctx, s.DB, nil, "", in)
}

// orderPrecheckGate 建单前预检闸：通过返回 true；不过已写 422 precheck_failed（details.precheck=逐项报告），
// 调用方直接 return。库读失败写 500。
func (s *Server) orderPrecheckGate(c *gin.Context, in deploy.OrderPrecheckInput) bool {
	rep, err := s.runOrderPrecheck(c, in)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "precheck_error", "建单前预检读取失败："+err.Error(), nil)
		return false
	}
	if !rep.OK {
		errBody(c, http.StatusUnprocessableEntity, "precheck_failed",
			"建单前预检未通过："+strings.Join(rep.FailReasons, "；"), gin.H{"precheck": rep})
		return false
	}
	c.Set("order_precheck", rep)
	return true
}

// handleOrderPrecheck POST /api/deploy-plans/precheck。
func (s *Server) handleOrderPrecheck(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	var req createOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if req.OrderType == "" {
		req.OrderType = model.OrderTypeInstall
	}
	if len(req.ComponentKeys) == 0 || len(req.HostIDs) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "component_keys 与 host_ids 不可为空", nil)
		return
	}
	resolved, err := (&deploy.PlanResolver{DB: s.DB}).ResolvePlan(req.ComponentKeys, req.Versions, nil, req.HostIDs)
	if err != nil {
		s.renderUserError(c, err)
		return
	}
	in := deploy.OrderPrecheckInput{OrderType: req.OrderType, Requested: req.ComponentKeys,
		Components: resolved.Components, Hosts: resolved.Hosts}
	switch req.OrderType {
	case model.OrderTypeInstall:
		planMode, planModes, merr := deploy.ValidateDeployModes(resolved, req.DeployMode, req.DeployModes)
		if merr != nil {
			s.renderUserError(c, merr)
			return
		}
		in.Keys = resolved.OrderKeys
		in.ModeFor = func(k string) string {
			return deploy.ChannelFor(&model.OrderTargetPlan{DeployMode: planMode, DeployModes: planModes}, k)
		}
	case model.OrderTypeUpgrade:
		in.Keys = deploy.LifecycleOrderKeys(resolved, req.ComponentKeys)
	case model.OrderTypeUninstall:
		in.Keys = deploy.LifecycleOrderKeys(resolved, req.ComponentKeys)
		modes, merr := deploy.UninstallChannelModes(s.DB, in.Keys, resolved.Hosts, resolved)
		if merr != nil {
			s.renderUserError(c, merr)
			return
		}
		in.ModeFor = func(k string) string { return modes[k] }
	default:
		errBody(c, http.StatusUnprocessableEntity, "bad_request", "预检只支持 install / upgrade / uninstall（整单回滚在回滚建单时自动预检）", nil)
		return
	}
	if len(req.Artifacts) > 0 && s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配，无法核对产物", nil)
		return
	}
	for key, art := range req.Artifacts {
		valid, verr := deploy.ValidateArtifact(s.Deploy.ArtifactsRoot(), key, art)
		if verr != nil {
			s.renderUserError(c, verr)
			return
		}
		in.ArtifactBytes += valid.SizeBytes
	}
	rep, err := s.runOrderPrecheck(c, in)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "precheck_error", "预检读取失败："+err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs()})
}

// rollbackPrecheckInput 整单回滚的预检输入（回滚=按上一版重投二进制：只查磁盘；逐项取 action=restore 的主机）。
func (s *Server) rollbackPrecheckInput(pv *deploy.OrderRollbackPreview) (deploy.OrderPrecheckInput, error) {
	in := deploy.OrderPrecheckInput{OrderType: model.OrderTypeRollback}
	seenHost := map[int64]bool{}
	seenKey := map[string]bool{}
	for _, it := range pv.Items {
		if it.Action != deploy.RollbackActionRestore {
			continue
		}
		if !seenKey[it.ComponentKey] {
			seenKey[it.ComponentKey] = true
			in.Keys = append(in.Keys, it.ComponentKey)
		}
		if seenHost[it.HostID] {
			continue
		}
		seenHost[it.HostID] = true
		h, err := s.DB.GetHost(it.HostID)
		if err != nil {
			return in, err
		}
		if h != nil {
			in.Hosts = append(in.Hosts, *h)
		}
	}
	return in, nil
}

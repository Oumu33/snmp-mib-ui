// reconcile.go —— 件13 实例状态复探对账 API：
//   POST /api/reconcile/run   手动触发一轮（admin/operator；body 可带 {"host_id":N} 只复探该主机）
//   GET  /api/reconcile/last  最近一轮运行账 + 对账行（全角色；?host_id=N 只取该主机）
//
// 路由注册在 router.go（本件不改 router.go，注册行见件13 汇报）。服务实例由 main 经
// SetReconcileService 装配（与周期调度共用同一实例，手动轮与周期轮串行）；未装配时按
// DB+主密钥+连接池缺省直建（EndpointSvc 同款兜底），缺通道材料时复探如实落「通道不可用」。
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/reconcile"
	"mibui-fusion/backend/internal/sshx"
)

var (
	reconcileMu  sync.Mutex
	reconcileSvc *reconcile.Service
)

// SetReconcileService main 装配复探服务（与 reconcile.Scheduler 共用同一实例）。
func SetReconcileService(svc *reconcile.Service) {
	reconcileMu.Lock()
	defer reconcileMu.Unlock()
	reconcileSvc = svc
}

// reconcileService 取已装配实例；未装配按缺省直建并缓存。
func (s *Server) reconcileService() *reconcile.Service {
	reconcileMu.Lock()
	defer reconcileMu.Unlock()
	if reconcileSvc == nil {
		var pool *sshx.Pool
		if s.HostInfo != nil {
			pool = s.HostInfo.Pool
		}
		reconcileSvc = &reconcile.Service{DB: s.DB, MK: s.MK, Pool: pool}
	}
	return reconcileSvc
}

type reconcileRunReq struct {
	HostID int64 `json:"host_id"`
}

// handleReconcileRun POST /api/reconcile/run：同步跑一轮，出参=运行报告（逐实例真实状态/平台登记/原因）。
func (s *Server) handleReconcileRun(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req reconcileRunReq
	if c.Request.ContentLength > 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "请求体须为 JSON：{\"host_id\": 主机ID（可省）}", nil)
			return
		}
	}
	if req.HostID < 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_id 非法", nil)
		return
	}
	if req.HostID > 0 {
		h, err := s.DB.GetHost(req.HostID)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		if h == nil {
			errBody(c, http.StatusNotFound, "host_not_found", "主机不存在或已退役", gin.H{"host_id": req.HostID})
			return
		}
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	actor := actorOf(u)
	rep, err := s.reconcileService().Run(ctx, reconcile.RunOptions{
		Trigger: reconcile.TriggerManual, Actor: actor, HostID: req.HostID,
	})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "reconcile_failed", err.Error(), nil)
		return
	}
	detail, _ := json.Marshal(map[string]any{
		"run_id": rep.RunID, "host_id": req.HostID, "total": rep.Total, "mismatched": rep.Mismatched,
		"flipped": rep.Flipped, "unknown": rep.Unknown, "skipped": rep.Skipped,
	})
	targetID := "all"
	if req.HostID > 0 {
		targetID = strconv.FormatInt(req.HostID, 10)
	}
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: repo.ReconcileAuditActionRun,
		TargetType: model.AuditTargetHost, TargetID: targetID, Detail: detail,
	})
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs()})
}

// handleReconcileLast GET /api/reconcile/last：最近一轮运行账（无=null）+ 对账行（从未复探=空集，如实）。
func (s *Server) handleReconcileLast(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	var hostID int64
	if v := c.Query("host_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n <= 0 {
			errBody(c, http.StatusBadRequest, "bad_request", "host_id 须为正整数", nil)
			return
		}
		hostID = n
	}
	view, err := s.reconcileService().Last(hostID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	var dataTime int64
	for _, st := range view.States {
		if st.CheckedAt > dataTime {
			dataTime = st.CheckedAt
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": view, "data_time": dataTimeOut(dataTime), "generated_at": nowMs()})
}

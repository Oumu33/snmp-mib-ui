// Package api —— 执行令牌仲裁面（WP-10 缺口 A-4 点亮；SPEC 11.8 人工强制接管审计形态与
// Agent 离线改道条款）。入口只在平台任务中心（前端任务中心页挂本三路由；后端不设其他通道）：
//
//	GET  /api/exec-tokens/:hostId           确认视图（当前持有者+未决订单清单——二次确认面）
//	POST /api/exec-tokens/:hostId/takeover  人工强制接管（必填接管原因；行不删+审计互链）
//	POST /api/exec-tokens/:hostId/grant-ssh 人工授权改道发牌（holder=ssh_fallback；原因进审计）
//
// 角色闸：视图 viewer+，接管/发牌 admin/operator（写路径与 handleCreateAgentOrder 同闸）。
// 接管不许抹掉旧持有者执行痕迹：本文件零触碰 agent_orders/receipts/journal 面。
// 出占位表口径：新增点亮路由不进占位表（先例）。
package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentup"
	"mibui-fusion/backend/internal/service/exectoken"
)

// execTokenSvc 缺省装配（EndpointSvc 同款 nil-兜底口径）。
func (s *Server) execTokenSvc() *exectoken.Service {
	if s.ExecTokens != nil {
		return s.ExecTokens
	}
	return exectoken.New(s.DB)
}

// parseHostParam :hostId 路径参数解析（非法=400）。
func parseHostParam(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("hostId"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_id 非法", nil)
		return 0, false
	}
	return id, true
}

// handleExecTokenView GET /api/exec-tokens/:hostId —— 接管二次确认视图（当前持有者+未决订单清单）。
func (s *Server) handleExecTokenView(c *gin.Context) {
	if s.DB == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "DB 未装配", nil)
		return
	}
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	hostID, ok := parseHostParam(c)
	if !ok {
		return
	}
	out, err := s.execTokenSvc().View(hostID)
	if err != nil {
		mapSvcErr(c, err)
		return
	}
	c.JSON(http.StatusOK, out)
}

// handleExecTokenTakeover POST /api/exec-tokens/:hostId/takeover —— 人工强制接管
// （必填接管原因；旧令牌行不删置 revoked+独立审计事件 target_type=exec_token 与订单审计互链）。
func (s *Server) handleExecTokenTakeover(c *gin.Context) {
	if s.DB == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "DB 未装配", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	hostID, ok := parseHostParam(c)
	if !ok {
		return
	}
	b, ok := agentUplinkBody(c, 4<<10)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	tok, err := s.execTokenSvc().Takeover(hostID, actorFromUser(u), in.Reason)
	if err != nil {
		mapSvcErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"revoked":      true,
		"token_id":     tok.TokenID(),
		"holder":       tok.Holder,
		"epoch":        tok.Epoch,
		"order_id":     nullInt64Out(tok.OrderID),   // 裸值/null（NullInt64 直 marshal 落 {"Int64":..} 噪声）
		"revoked_by":   nullStringOut(tok.RevokedBy), // 同上
		"revoked_at":   nullInt64Out(tok.RevokedAt),
		"reason":       nullStringOut(tok.RevokeReason),
		"note":         "旧令牌行不删（revoked 留痕）；epoch+1 于下一次发放兑现；接管不许抹掉旧持有者执行痕迹（SPEC 11.8）",
		"generated_at": nowMs(),
	})
}

// handleExecTokenGrantSSH POST /api/exec-tokens/:hostId/grant-ssh —— 人工授权改道发牌
// （agent 持牌未过期→409 指向接管入口；发牌+改道审计同事务）。
func (s *Server) handleExecTokenGrantSSH(c *gin.Context) {
	if s.DB == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "DB 未装配", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	hostID, ok := parseHostParam(c)
	if !ok {
		return
	}
	b, ok := agentUplinkBody(c, 4<<10)
	if !ok {
		return
	}
	var in struct {
		Reason       string `json:"reason"`
		OrderUID     string `json:"order_uid"`
		LeaseMinutes int64  `json:"lease_minutes"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	tok, err := s.execTokenSvc().GrantToSSH(hostID, actorFromUser(u), exectoken.GrantIn{
		Reason: in.Reason, OrderUID: in.OrderUID, LeaseMinutes: in.LeaseMinutes,
	})
	if err != nil {
		mapSvcErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"granted":      true,
		"token_id":     tok.TokenID(),
		"holder":       tok.Holder,
		"epoch":        tok.Epoch,
		"order_id":     nullInt64Out(tok.OrderID), // 裸值/null（NullInt64 直 marshal 落 {"Int64":..} 噪声）
		"issued_at":    tok.IssuedAt,
		"expires_at":   tok.ExpiresAt,
		"granted_by":   tok.GrantedBy,
		"note":         "令牌发放 SSH 兜底通道（同一订单同一版本口径）；救场结束按租约自然失效，不许长期占牌（SPEC 11.8）",
		"generated_at": nowMs(),
	})
}

// nullInt64Out / nullStringOut 可空列出参裸值化（null=显式空，禁 Go 结构噪声混语义）。
func nullInt64Out(v sql.NullInt64) any {
	if !v.Valid {
		return nil
	}
	return v.Int64
}

func nullStringOut(v sql.NullString) any {
	if !v.Valid {
		return nil
	}
	return v.String
}

// actorFromUser 会话用户→审计主体。
func actorFromUser(u *model.UserAuth) repo.AuditActor {
	id := u.ID
	return repo.AuditActor{ID: &id, Name: u.Username}
}

// mapSvcErr 服务层类型化错误透传（agentup.ServiceError；其余 500 internal 不冒充真因）。
func mapSvcErr(c *gin.Context, err error) {
	var se *agentup.ServiceError
	if errors.As(err, &se) {
		errBody(c, se.Status, se.Code, se.Message, se.Details)
		return
	}
	errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
}

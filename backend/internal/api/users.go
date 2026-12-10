// Package api —— 用户管理（B1/B2；仅 admin——TASK 定版点与占位登记口径）。
// DELETE /api/users/:id 语义为「停用」（软停用，DESIGN §3.1 status 枚举），非物理删行。
package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

const minPasswordLen = 8

func actorOf(u *model.UserAuth) repo.AuditActor {
	return repo.AuditActor{ID: &u.ID, Name: u.Username}
}

// requireAdmin 用户管理四条全部仅 admin。
func (s *Server) requireAdmin(c *gin.Context) (*model.UserAuth, bool) {
	return s.requireRole(c, model.RoleAdmin)
}

func (s *Server) handleListUsers(c *gin.Context) {
	if _, ok := s.requireAdmin(c); !ok {
		return
	}
	page, size := parsePage(c)
	users, total, err := s.DB.ListUsers(page, size)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": users, "page": page, "page_size": size, "total": total,
		"generated_at": nowMs(),
		"note":         "口令哈希不出参（DESIGN §3.1）；DELETE 语义=停用（status=disabled），非物理删行",
	})
}

type createUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

func validRole(r string) bool {
	return r == model.RoleAdmin || r == model.RoleOperator || r == model.RoleViewer
}

func (s *Server) handleCreateUser(c *gin.Context) {
	u, ok := s.requireAdmin(c)
	if !ok {
		return
	}
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "username 必填", nil)
		return
	}
	if len(req.Password) < minPasswordLen {
		errBody(c, http.StatusBadRequest, "bad_request",
			fmt.Sprintf("password 至少 %d 位（一期无复杂度策略，DESIGN §3.1 未定）", minPasswordLen), nil)
		return
	}
	if !validRole(req.Role) {
		errBody(c, http.StatusBadRequest, "bad_request", "role 只许 admin|operator|viewer", nil)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	id, err := s.DB.CreateUserWithAudit(repo.UserCreateParams{
		Username: req.Username, PasswordHash: string(hash), Role: req.Role,
	}, actorOf(u))
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			errBody(c, http.StatusConflict, "conflict", "用户名已存在", nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"data":         gin.H{"id": id, "username": req.Username, "role": req.Role, "status": model.UserStatusActive},
		"generated_at": nowMs(),
	})
}

type updateUserRequest struct {
	Role     *string `json:"role"`
	Password *string `json:"password"`
	Status   *string `json:"status"`
}

// handleUpdateUser 改用户（role / password / status 三选可组合；各自动作审计 + 停用/改密吊销会话）。
func (s *Server) handleUpdateUser(c *gin.Context) {
	u, ok := s.requireAdmin(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "用户 ID 非法", nil)
		return
	}
	var req updateUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if req.Role == nil && req.Password == nil && req.Status == nil {
		errBody(c, http.StatusBadRequest, "bad_request", "无可更新字段（role/password/status 至少一项）", nil)
		return
	}
	if req.Role != nil {
		if !validRole(*req.Role) {
			errBody(c, http.StatusBadRequest, "bad_request", "role 只许 admin|operator|viewer", nil)
			return
		}
		if id == u.ID && *req.Role != model.RoleAdmin {
			errBody(c, http.StatusConflict, "conflict", "不许降级自己的角色（防自锁出管理面）", nil)
			return
		}
		if err := s.DB.UpdateUserRoleWithAudit(id, *req.Role, actorOf(u)); err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
	}
	if req.Password != nil {
		if len(*req.Password) < minPasswordLen {
			errBody(c, http.StatusBadRequest, "bad_request",
				fmt.Sprintf("password 至少 %d 位", minPasswordLen), nil)
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(*req.Password), bcrypt.DefaultCost)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
			return
		}
		if err := s.DB.UpdateUserPasswordWithAudit(id, string(hash), actorOf(u)); err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
	}
	if req.Status != nil {
		if *req.Status != model.UserStatusActive && *req.Status != model.UserStatusDisabled {
			errBody(c, http.StatusBadRequest, "bad_request", "status 只许 active|disabled", nil)
			return
		}
		if id == u.ID && *req.Status == model.UserStatusDisabled {
			errBody(c, http.StatusConflict, "conflict", "不许停用自己（防自锁）", nil)
			return
		}
		if err := s.DB.SetUserStatusWithAudit(id, *req.Status, actorOf(u)); err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": "updated", "generated_at": nowMs()})
}

// handleDisableUser DELETE 语义=停用（status=disabled + 吊销全部会话），非物理删行。
func (s *Server) handleDisableUser(c *gin.Context) {
	u, ok := s.requireAdmin(c)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "用户 ID 非法", nil)
		return
	}
	if id == u.ID {
		errBody(c, http.StatusConflict, "conflict", "不许停用自己（防自锁）", nil)
		return
	}
	if err := s.DB.SetUserStatusWithAudit(id, model.UserStatusDisabled, actorOf(u)); err != nil {
		if strings.Contains(err.Error(), "不存在") {
			errBody(c, http.StatusNotFound, "not_found", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"id": id, "status": model.UserStatusDisabled, "revoked_sessions": "all"},
		"generated_at": nowMs(),
		"note":         "停用即吊销该用户全部会话（DESIGN §3.1）；物理删行不做（审计与外键历史保留）",
	})
}

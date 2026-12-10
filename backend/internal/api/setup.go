// Package api —— 首启向导（B18：设主密钥 + 建管理员两步强制；WP-02 T5）。
//
// setup 闸（setupGate，前置在认证闸之前）：首启两步（设主密钥+建管理员）未全完成时，
// 除 /api/health、/api/auth/login、/api/setup/* 外全部 /api 返回 403 setup_required
// （501 占位路由同样被挡——首启未完成平台不可用）；两步完成后 /api/setup/* 永久关闭（403 setup_completed）。
package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// metaMasterKeyDone 主密钥已初始化标记（seed_meta 复用为平台元数据键位；文件本体为事实源，标记为闸门依据）。
const metaMasterKeyDone = "master_key_initialized"

// masterKeyDone 主密钥步骤是否完成。
func (s *Server) masterKeyDone() bool {
	v, has, err := s.DB.GetMeta(metaMasterKeyDone)
	return err == nil && has && v == "1"
}

// setupRequired 首启两步是否未完成（B18：两步强制——「设主密钥 + 建管理员」任一步未完成即 true，
// 闸门保持到两步全过；users 空且密钥未初始化只是其初始触发态）。
func (s *Server) setupRequired() bool {
	n, err := s.DB.CountUsers()
	if err != nil {
		// 查询失败保守放行到认证闸（禁因瞬态故障把已上线平台锁死）；启动校验已保证库可用
		return false
	}
	return !(s.masterKeyDone() && n > 0)
}

// setupGate 首启闸（中间件链第一位）。
func (s *Server) setupGate() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if !strings.HasPrefix(path, "/api/") && path != "/api" {
			c.Next() // 静态 UI（单容器托管）不走 API 闸
			return
		}
		if path == "/api/health" || path == "/api/auth/login" {
			c.Next()
			return
		}
		if strings.HasPrefix(path, "/api/setup/") {
			if !s.setupRequired() {
				// 两步完成后 setup 端点永久关闭（WP-02 验收：setup 端点事后访问被拒）
				errBody(c, http.StatusForbidden, "setup_completed", "首启向导已完成，setup 端点永久关闭", nil)
				c.Abort()
				return
			}
			c.Next()
			return
		}
		if s.setupRequired() {
			errBody(c, http.StatusForbidden, "setup_required",
				"平台首启未完成：须先走完「设主密钥 + 建管理员」两步（B18 强制）",
				gin.H{"setup": gin.H{"master_key_done": s.masterKeyDone(), "admin_needed": true}})
			c.Abort()
			return
		}
		c.Next()
	}
}

// handleSetupStatus 向导状态查询（仅 setup 未完成时可达——闸门控制）。
func (s *Server) handleSetupStatus(c *gin.Context) {
	users, err := s.DB.CountUsers()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	mkDone := s.masterKeyDone()
	fingerprint := ""
	if mkDone {
		fingerprint, _ = s.MK.ReadFingerprint()
	}
	c.JSON(http.StatusOK, gin.H{
		"setup_required":         users == 0 && !mkDone,
		"master_key_done":        mkDone,
		"admin_needed":           users == 0,
		"master_key_fingerprint": fingerprint, // 指纹掩码，无密钥材料
		"generated_at":           nowMs(),
	})
}

type setupMasterKeyRequest struct {
	Mode   string `json:"mode"`    // generate|import
	KeyB64 string `json:"key_b64"` // import 必填
}

// handleSetupMasterKey 第一步：设主密钥（可平台生成或用户提供；明文只在 generate 响应中出现一次）。
func (s *Server) handleSetupMasterKey(c *gin.Context) {
	if s.masterKeyDone() {
		errBody(c, http.StatusConflict, "master_key_initialized", "主密钥已初始化，本入口已关闭", nil)
		return
	}
	var req setupMasterKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	var fingerprint, plaintext string
	switch req.Mode {
	case "generate":
		var err error
		plaintext, fingerprint, err = s.MK.Generate()
		if err != nil {
			errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
			return
		}
	case "import":
		if req.KeyB64 == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "import 模式须提供 key_b64（base64 的 32 字节）", nil)
			return
		}
		var err error
		fingerprint, err = s.MK.Import(req.KeyB64)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", err.Error(), nil)
			return
		}
	default:
		errBody(c, http.StatusBadRequest, "bad_request", "mode 只许 generate|import", nil)
		return
	}
	if err := s.DB.SetMetaKey(metaMasterKeyDone, "1"); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 审计：首启两步完成埋点之一；只记指纹，禁记任何密钥材料（SPEC 13.2）
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorName: "setup", Action: model.AuditActionMasterKeyInit,
		TargetType: model.AuditTargetPlatform, TargetID: "master_key",
		Detail: []byte(mustJSON(map[string]any{"fingerprint": fingerprint, "mode": req.Mode})),
	})
	out := gin.H{"fingerprint": fingerprint, "generated_at": nowMs()}
	if req.Mode == "generate" {
		// 明文只此一次（供导出）；第二步后 setup 端点整体关闭，无回显通道
		out["plaintext_b64"] = plaintext
		out["note"] = "主密钥明文只展示这一次，请立即导出保存（密钥文件托管为待定项默认值：独立密钥文件、与备份分开保管，WP-07 备份段前关闭）"
	}
	c.JSON(http.StatusOK, out)
}

type setupAdminRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleSetupAdmin 第二步：建管理员（两步完成后永久关闭——闸门 + handler 双重防护）。
func (s *Server) handleSetupAdmin(c *gin.Context) {
	if n, _ := s.DB.CountUsers(); n > 0 {
		errBody(c, http.StatusConflict, "admin_exists", "管理员已存在，建管理员入口已永久关闭", nil)
		return
	}
	if !s.masterKeyDone() {
		errBody(c, http.StatusConflict, "master_key_required", "须先完成主密钥设置（两步强制顺序）", nil)
		return
	}
	var req setupAdminRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if req.Username == "" || len(req.Password) < 8 {
		errBody(c, http.StatusBadRequest, "bad_request", "username 必填且 password 至少 8 位", nil)
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	id, err := s.DB.CreateUserWithAudit(repo.UserCreateParams{
		Username: req.Username, PasswordHash: string(hash), Role: model.RoleAdmin,
	}, repo.AuditActor{Name: "setup"})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			errBody(c, http.StatusConflict, "conflict", "用户名已存在", nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{
		"data":         gin.H{"id": id, "username": req.Username, "role": model.RoleAdmin, "status": model.UserStatusActive},
		"generated_at": nowMs(),
		"note":         "首启两步完成：请使用该管理员登录；本入口已永久关闭",
	})
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

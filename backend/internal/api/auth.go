// Package api —— 认证与会话（B1）+ 角色权限 API 层拦截（B2，TASK 定版点 2/3）。
//
// 访问控制两层（中间件 accessControl）：
//  1. 认证闸：除 /api/health、/api/auth/login、/api/setup/*（T5 追加 setup 闸）外全部 /api 需会话，
//     未登录 401（含 501 占位路由——501 判定在会话之后）。
//  2. 角色闸：写方法（POST/PUT/DELETE）operator/admin 可用，viewer 一律 403（API 层拦截，
//     不靠前端藏按钮）；例外：/api/auth/logout 登录即可用；细粒度越权（users 仅 admin、审计导出仅 admin）
//     在 handler 内以 requireRole 收口。
package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// 会话与锁定参数（TASK 定版点 3：设计值/经验值标注，DESIGN §3.1 无锁定字段故不落库不建表）。
const (
	sessionTTL    = 24 * time.Hour   // 会话有效期（设计值 24h）
	lockWindow    = 15 * time.Minute // 失败计数窗（经验值）
	lockThreshold = 5                // 窗内失败阈值（经验值）
	lockDuration  = 15 * time.Minute // 触发后锁定时长（经验值）
)

// dummyBcryptHash 登录时用户不存在所比的哑哈希（口令 "dummy-password-for-timing-alignment"，
// 恒不匹配）：使用户不存在与口令错误的响应耗时一致，不暴露账号存在性。
const dummyBcryptHash = "$2a$10$z9XMsTi.dNeZVwI6D0mAK.K41KGDFytNTXgN6p044c5oYk0EPWMCC"

// loginGuard 进程内登录失败锁定（用户名维度；重启即清零——锁定是限速手段非处罚记录）。
type loginGuard struct {
	mu    sync.Mutex
	state map[string]*lockState
}

type lockState struct {
	failCount   int
	windowStart int64
	lockedUntil int64
}

var theLoginGuard = &loginGuard{state: map[string]*lockState{}}

// checkLocked 返回是否处于锁定态（锁定中不校验口令，直接拒绝）。
func (g *loginGuard) checkLocked(username string) (locked bool, remainingSec int64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	st, ok := g.state[username]
	if !ok {
		return false, 0
	}
	if st.lockedUntil > nowMs() {
		return true, (st.lockedUntil - nowMs()) / 1000
	}
	return false, 0
}

// recordFailure 记一次失败；窗内达阈值即锁定并返回 true。
func (g *loginGuard) recordFailure(username string) (locked bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	n := nowMs()
	st, ok := g.state[username]
	if !ok || n-st.windowStart > lockWindow.Milliseconds() {
		st = &lockState{windowStart: n}
		g.state[username] = st
	}
	st.failCount++
	if st.failCount >= lockThreshold {
		st.lockedUntil = n + lockDuration.Milliseconds()
		st.failCount = 0 // 锁定窗口重新起算
		return true
	}
	return false
}

func (g *loginGuard) clear(username string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.state, username)
}

// ---- 会话签发与校验 ----

// newSessionToken 32 字节 crypto/rand → hex（64 字符）；库只存 SHA-256 哈希（DESIGN §3.1）。
func newSessionToken() (token, tokenHash string, err error) {
	b := make([]byte, 32)
	if _, err = rand.Read(b); err != nil {
		return "", "", fmt.Errorf("会话令牌生成失败: %w", err)
	}
	token = hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// bearerToken 从 Authorization: Bearer 取令牌。
func bearerToken(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}

// currentUser 中间件解析出的登录用户（handler 内经 requireRole 消费）。
func currentUser(c *gin.Context) *model.UserAuth {
	if v, ok := c.Get("user"); ok {
		if u, ok := v.(*model.UserAuth); ok {
			return u
		}
	}
	return nil
}

// AuthDisabled 免登录模式（MIBUI_AUTH_DISABLED=1；2026-11-22 用户拍板去除登录页）：
// 会话闸改为以库内首个 active admin 身份放行，审计仍记该真实 actor。默认关闭，
// 开启必须显式设环境变量并在启动日志留痕（见 cmd/server）。库内尚无用户
// （首启向导未完成）时不放行，/api/setup/* 仍先行完成建号。
var AuthDisabled = os.Getenv("MIBUI_AUTH_DISABLED") == "1"

// DangerConfirmCode 免登录模式高危口二次确认码（，复判 C.6 处置）：
// 由部署方经环境变量 MIBUI_DANGER_CONFIRM_CODE 注入，只存在于服务端进程与
// 操作者之间，平台不落库、不经任何接口回吐。免登录模式下高危口（批量退役/
// 单件退役/整群回滚/升级回滚/配置回滚/备份恢复等）必须带请求头
// X-Mibui-Confirm-Code 且与该值恒定时间比对一致才放行；未配置确认码时
// 高危口一律拒绝（fail-closed）。会话认证模式下本闸不生效（会话+角色闸已在）。
var DangerConfirmCode = os.Getenv("MIBUI_DANGER_CONFIRM_CODE")

// DangerConfirmHeader 高危口二次确认码请求头名。
const DangerConfirmHeader = "X-Mibui-Confirm-Code"

// isDangerPath 高危口判定（方法+路径）：2026-11-29 事故面（免登录裸 POST
// /api/hosts/batch-retire 退役四台真机）全覆盖——退役/回滚/恢复类写口。
func isDangerPath(method, path string) bool {
	if method == http.MethodPost {
		switch path {
		case "/api/hosts/batch-retire",
			"/api/component-instances/batch-retire",
			"/api/deploy-orders/retire",
			"/api/agent-orders":
			// agent-orders（ 补）：平台侧 agent 发单口——签发即给真机
			// agent 下达执行步，与退役同事故面。
			return true
		}
	}
	seg := strings.Split(strings.Trim(path, "/"), "/")
	if len(seg) == 3 && seg[0] == "api" && seg[1] == "hosts" && method == http.MethodDelete {
		return true // DELETE /api/hosts/:id 单件退役
	}
	// SSH 一键启用 SNMP execute（2026-12-10）：向真机下发写命令，与退役同事故面。
	if len(seg) == 5 && seg[0] == "api" && seg[1] == "devices" && seg[3] == "ssh-snmp" && seg[4] == "execute" {
		return method == http.MethodPost
	}
	if len(seg) != 4 || seg[0] != "api" {
		return false
	}
	switch seg[1] {
	case "deploy-orders":
		return method == http.MethodPost && seg[3] == "rollback"
	case "cluster-deploy-groups":
		// upgrade（ 补）：滚动升级会重启在役集群组件，与 upgrade-rollback 同面。
		return method == http.MethodPost && (seg[3] == "rollback" || seg[3] == "upgrade-rollback" || seg[3] == "upgrade")
	case "config-versions":
		return method == http.MethodPost && seg[3] == "rollback"
	case "backups":
		return method == http.MethodPost && (seg[3] == "restore" || seg[3] == "restore-on-boot")
	}
	return false
}

// dangerGate 免登录模式高危闸：返回 (放行, 错误码, 说明)。确认码未配置时
// fail-closed；比对走恒定时间，错误码不区分「缺头/错码」以免给试探反馈。
func dangerGate(c *gin.Context) (bool, string, string) {
	if DangerConfirmCode == "" {
		return false, "danger_code_unset",
			"免登录模式下高危操作已锁定：服务端未配置二次确认码（MIBUI_DANGER_CONFIRM_CODE），请部署方配置后重启服务"
	}
	got := c.GetHeader(DangerConfirmHeader)
	if subtle.ConstantTimeCompare([]byte(got), []byte(DangerConfirmCode)) != 1 {
		return false, "danger_confirm_required",
			"免登录模式下高危操作须带二次确认码（请求头 " + DangerConfirmHeader + "；确认码在系统设置页填写、由部署方持有）"
	}
	return true, "", ""
}

// enforceDangerGate 过二次确认闸（ 抽出共用）：未过时落审计
// danger_confirm_blocked＋403 并返回 false，调用方直接中止。路径闸
// （accessControl）与请求体分型闸（handleCreateOrder 的 uninstall/upgrade）共用。
func (s *Server) enforceDangerGate(c *gin.Context, u *model.UserAuth) bool {
	ok, code, msg := dangerGate(c)
	if ok {
		return true
	}
	s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: model.AuditActionDangerBlocked,
		TargetType: model.AuditTargetPlatform, TargetID: c.Request.URL.Path,
		Result: model.AuditResultFailed, ErrorClass: code,
		Detail: []byte(fmt.Sprintf(`{"method":%q,"path":%q,"remote":%q}`, c.Request.Method, c.Request.URL.Path, c.ClientIP())),
	})
	errBody(c, http.StatusForbidden, code, msg, nil)
	return false
}

// localAdminUser 免登录模式的放行身份：库内首个 active admin（无则 nil）。
func (s *Server) localAdminUser() *model.UserAuth {
	users, _, err := s.DB.ListUsers(1, 100)
	if err != nil {
		return nil
	}
	for _, u := range users {
		if u.Role == model.RoleAdmin && u.Status == model.UserStatusActive {
			ua := u
			return &model.UserAuth{User: ua}
		}
	}
	return nil
}

// accessControl 认证闸 + 角色闸（B1/B2；setup 闸在链上先于此运行，setup/* 路径预认证放行）。
func (s *Server) accessControl() gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if !strings.HasPrefix(path, "/api/") && path != "/api" {
			c.Next() // 静态 UI（单容器托管）不走 API 闸
			return
		}
		if path == "/api/health" || path == "/api/auth/login" || strings.HasPrefix(path, "/api/setup/") {
			c.Next()
			return
		}
		// Agent 上报面（WP-05）：机器侧自证（一次性注册码 / Agent 令牌哈希比对 + machine-id
		// 围栏，见 agent.go）——不走会话闸，也不属角色闸管辖的会话写路径。
		if strings.HasPrefix(path, "/api/agent/v1/") {
			c.Next()
			return
		}
		// 免登录模式：以本机 admin 身份放行（角色闸对 admin 不拦写，一并跳过）；
		// 高危口另过二次确认闸：2026-11-29 免登录裸调用批量退役四台
		// 真机的事故面，靠「先取码、再带头」两步把脚本直调挡在闸外。
		if AuthDisabled {
			if u := s.localAdminUser(); u != nil {
				c.Set("user", u)
				if isDangerPath(c.Request.Method, path) {
					if !s.enforceDangerGate(c, u) {
						c.Abort()
						return
					}
				}
				c.Next()
				return
			}
		}
		u := s.authenticate(c)
		if u == nil {
			errBody(c, http.StatusUnauthorized, "unauthorized", "未登录（会话缺失或已失效）", nil)
			c.Abort()
			return
		}
		c.Set("user", u)
		// 角色闸：写方法 operator/admin 可用，viewer 403；logout 例外（登录即可登出）
		if c.Request.Method != http.MethodGet && path != "/api/auth/logout" {
			if u.Role == model.RoleViewer {
				errBody(c, http.StatusForbidden, "forbidden",
					"只读账号（viewer）无写权限（B2：API 层拦截）", gin.H{"role": u.Role, "method": c.Request.Method, "path": path})
				c.Abort()
				return
			}
		}
		c.Next()
	}
}

// authenticate Bearer token → 有效会话 → 用户（停用用户令牌即时失效：行已吊销）。
func (s *Server) authenticate(c *gin.Context) *model.UserAuth {
	token := bearerToken(c)
	if token == "" {
		return nil
	}
	sw, err := s.DB.SessionByTokenHash(hashToken(token))
	if err != nil || sw == nil {
		return nil
	}
	if sw.User.Status != model.UserStatusActive {
		return nil // 双保险：会话行存在但账号停用（停用路径已删行）
	}
	return &sw.User
}

// ---- handlers ----

type loginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// handleLogin 登录（B1）：失败锁定（定版点 3）→ bcrypt 校验 → 会话签发 → 审计。
func (s *Server) handleLogin(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.Username == "" || req.Password == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "username/password 必填", nil)
		return
	}
	if locked, remain := theLoginGuard.checkLocked(req.Username); locked {
		s.DB.AppendAudit(repo.AuditEntry{
			ActorName: req.Username, Action: model.AuditActionLoginLocked,
			TargetType: model.AuditTargetUser, TargetID: req.Username,
			Result: model.AuditResultFailed, ErrorClass: "login_locked",
			Detail: []byte(fmt.Sprintf(`{"locked_remaining_sec":%d}`, remain)),
		})
		errBody(c, http.StatusTooManyRequests, "login_locked",
			fmt.Sprintf("登录失败次数达阈值（%d 次/%d 分钟），账号已锁定 %d 分钟（经验值，进程内计数）",
				lockThreshold, lockWindow/time.Minute, lockDuration/time.Minute),
			gin.H{"retry_after_sec": remain})
		return
	}
	u, err := s.DB.GetUserByUsername(req.Username)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 用户不存在与口令错误同文案（不暴露账号存在性）：无用户时比对固定哑哈希，耗时对齐
	hash := ""
	if u != nil {
		hash = u.PasswordHash
	} else {
		hash = dummyBcryptHash
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)); u == nil || err != nil {
		if locked := theLoginGuard.recordFailure(req.Username); locked {
			s.DB.AppendAudit(repo.AuditEntry{
				ActorName: req.Username, Action: model.AuditActionLoginLocked,
				TargetType: model.AuditTargetUser, TargetID: req.Username,
				Result: model.AuditResultFailed, ErrorClass: "login_locked",
				Detail: []byte(fmt.Sprintf(`{"threshold":%d,"window_min":%d}`, lockThreshold, lockWindow/time.Minute)),
			})
		}
		s.DB.AppendAudit(repo.AuditEntry{
			ActorName: req.Username, Action: model.AuditActionLoginFailed,
			TargetType: model.AuditTargetUser, TargetID: req.Username,
			Result: model.AuditResultFailed, ErrorClass: "bad_credentials",
		})
		errBody(c, http.StatusUnauthorized, "unauthorized", "用户名或口令错误", nil)
		return
	}
	if u.Status != model.UserStatusActive {
		errBody(c, http.StatusForbidden, "account_disabled", "账号已停用", nil)
		return
	}
	token, tokenHash, err := newSessionToken()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	_ = s.DB.DeleteExpiredSessions() // 顺手 GC，失败不阻断登录
	expiresAt := nowMs() + sessionTTL.Milliseconds()
	if err := s.DB.CreateSession(u.ID, tokenHash, expiresAt, c.ClientIP(), c.Request.UserAgent()); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	_ = s.DB.TouchLastLogin(u.ID)
	theLoginGuard.clear(req.Username)
	s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: model.AuditActionLogin,
		TargetType: model.AuditTargetUser, TargetID: u.Username,
		Detail: []byte(fmt.Sprintf(`{"session_expires_at":%d}`, expiresAt)),
	})
	c.JSON(http.StatusOK, gin.H{
		"token":        token,
		"token_type":   "bearer",
		"expires_at":   expiresAt,
		"user":         gin.H{"id": u.ID, "username": u.Username, "role": u.Role, "status": u.Status},
		"generated_at": nowMs(),
	})
}

// handleLogout 登出（吊销当前会话 + 审计）。
func (s *Server) handleLogout(c *gin.Context) {
	u := currentUser(c)
	token := bearerToken(c)
	if token != "" {
		_ = s.DB.DeleteSession(hashToken(token))
	}
	if u != nil {
		s.DB.AppendAudit(repo.AuditEntry{
			ActorID: &u.ID, ActorName: u.Username, Action: model.AuditActionLogout,
			TargetType: model.AuditTargetUser, TargetID: u.Username,
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": "logged_out", "generated_at": nowMs()})
}

// handleMe 当前会话（B1；前端登录态与角色渲染依据）。
func (s *Server) handleMe(c *gin.Context) {
	u := currentUser(c)
	if u == nil {
		errBody(c, http.StatusUnauthorized, "unauthorized", "未登录", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"id": u.ID, "username": u.Username, "role": u.Role, "status": u.Status, "last_login_at": u.LastLoginAt},
		"generated_at": nowMs(),
	})
}

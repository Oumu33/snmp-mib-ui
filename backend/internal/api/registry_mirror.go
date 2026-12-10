package api

// registry_mirror.go —— 镜像拉取加速前缀设置（2026-12-10 用户拍板）：
// 官方源永远默认与事实源；此处只存一个可填的加速前缀（留空=官方直连），
// 不写死任何公共镜像地址。部署引擎拉取时先走前缀、按锁定摘要强制核验、
// 失败自动回退官方（deploy.pullDigestImage）。

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// handleGetRegistryMirror GET /api/settings/registry-mirror（登录即可）。
func (s *Server) handleGetRegistryMirror(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	v, has, err := s.DB.GetMeta(deploy.RegistryMirrorMetaKey)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if !has {
		v = ""
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"prefix": v, "is_set": strings.TrimSpace(v) != "",
		"note": "留空=目标机直连官方仓库；填写后拉取先走此前缀、摘要核验不过或拉取失败自动回退官方源",
	}, "generated_at": nowMs()})
}

// handlePutRegistryMirror PUT /api/settings/registry-mirror（仅 admin）。
func (s *Server) handlePutRegistryMirror(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	var req struct {
		Prefix string `json:"prefix"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	norm, err := deploy.NormalizeMirrorPrefix(req.Prefix)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_mirror_prefix", err.Error(), nil)
		return
	}
	if err := s.DB.SetMetaKey(deploy.RegistryMirrorMetaKey, norm); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	diff, _ := json.Marshal(map[string]any{"prefix": norm})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: "registry_mirror_set",
		TargetType: "setting", TargetID: deploy.RegistryMirrorMetaKey, DiffSummary: diff,
	})
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"prefix": norm, "is_set": norm != ""},
		"message": "镜像加速前缀已保存", "generated_at": nowMs()})
}

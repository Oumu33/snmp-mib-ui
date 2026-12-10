// seed_checksum.go —— 种子器校验和显式接受口（修复残留 (a)）。
// 守规矩约（spec 3.4 启动守卫不受影响）：守卫在 seed.Load 装入时判
// has && stored != 文件实算 && 有旧组件数据 → 拒绝启动；本口只负责「把库内校验和
// 更新为新种子文件实算值」的显式步骤——落库经 seed.AcceptChecksum（seed_meta upsert
// + 审计 action=seed_checksum_accept），不许静默跳过守卫、不许造假摘要（所报对账值不符即拒）。
package api

import (
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/seed"
)

// handleAcceptSeedChecksum POST /api/system/seed-checksum/accept（修复残留 (a)）。
// 角色闸 admin（单口）；读种子文件实算 sha256——body 可带 expected_sha256 对账值，
// 与实算不符即 400 拒（不许造假摘要）。本口不碰启动守卫：接受后仍需正常启动流程按新值复核。
func (s *Server) handleAcceptSeedChecksum(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	if s.SeedYAML == "" {
		errBody(c, http.StatusInternalServerError, "not_configured",
			"种子文件路径未装配（Server.SeedYAML 空）", nil)
		return
	}
	var req struct {
		Expected string `json:"expected_sha256"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && err != io.EOF {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败: "+err.Error(), nil)
		return
	}
	old, new, err := seed.AcceptChecksum(s.DB, s.SeedYAML, req.Expected, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if strings.Contains(err.Error(), "种子校验和不符") {
			errBody(c, http.StatusBadRequest, "checksum_mismatch", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"old_checksum":      old,
			"accepted_checksum": new,
			"seed_file":         s.SeedYAML,
		},
		"generated_at": nowMs(),
		"note":         "新种子器校验和已显式落库（审计 action=seed_checksum_accept）；下次启动守卫按新值核对",
	})
}

// Package api —— 统一审计查询（B3；admin/operator 可查，viewer 403——TASK 定版点 5）。
// GET /api/audit-log：按人 / 对象（target_type+target_id）/ 时间窗过滤 + 分页；
// GET /api/audit：同 handler 同响应别名（R7 低项收尾，双口径对齐，见 router.go 注）；
// GET /api/audit-log/export：与列表同口径 CSV，仅 admin（B20 审计导出随 B3 MVP 前先行）。
package api

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func parseAuditFilter(c *gin.Context) repo.AuditFilter {
	f := repo.AuditFilter{
		Actor:      c.Query("actor"),
		TargetType: c.Query("target_type"),
		TargetID:   c.Query("target_id"),
		Action:     c.Query("action"),
	}
	if v, err := strconv.ParseInt(c.Query("from"), 10, 64); err == nil && v > 0 {
		f.From = v
	}
	if v, err := strconv.ParseInt(c.Query("to"), 10, 64); err == nil && v > 0 {
		f.To = v
	}
	return f
}

// auditRowsOut 列表出参（data_time=审计底层数据最新时刻=MAX(created_at)，DESIGN §4 统一约定）。
func (s *Server) auditRowsOut(c *gin.Context, page, size int) {
	rows, total, err := s.DB.ListAudit(parseAuditFilter(c), page, size)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, err := s.DB.AuditDataTime()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": rows, "page": page, "page_size": size, "total": total,
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "审计只增不改：查询接口无任何更新/删除入口",
	})
}

func (s *Server) handleListAudit(c *gin.Context) {
	// 定版点 5：admin/operator 可查，viewer 403（API 层拦截，不靠前端藏按钮）
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	page, size := parsePage(c)
	s.auditRowsOut(c, page, size)
}

// handleExportAudit CSV 导出（与列表同过滤口径、同排序；行数=total；csv.Writer 自带 RFC4180 转义）。
// 定版点 5：仅 admin。
func (s *Server) handleExportAudit(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin); !ok {
		return
	}
	rows, err := s.DB.ListAuditAll(parseAuditFilter(c))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="audit-log-%s.csv"`,
		time.Now().UTC().Format("20060102-150405")))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	w := csv.NewWriter(c.Writer)
	_ = w.Write([]string{"id", "created_at_utc", "actor_name", "action", "target_type", "target_id",
		"result", "error_class", "diff_summary", "detail"})
	for _, a := range rows {
		diff := ""
		if a.DiffSummary != nil {
			diff = string(a.DiffSummary)
		}
		detail := ""
		if a.Detail != nil {
			detail = string(a.Detail)
		}
		_ = w.Write([]string{
			strconv.FormatInt(a.ID, 10),
			time.UnixMilli(a.CreatedAt).UTC().Format(time.RFC3339),
			a.ActorName, a.Action, a.TargetType, a.TargetID,
			a.Result, a.ErrorClass, diff, detail,
		})
	}
	w.Flush()
}

// requireRole 当前登录用户角色校验（401 未登录 / 403 角色不足；统一错误结构）。
// 会话解析由访问控制中间件（auth.go）完成并注入 gin 上下文 user 键。
func (s *Server) requireRole(c *gin.Context, roles ...string) (*model.UserAuth, bool) {
	v, ok := c.Get("user")
	if !ok || v == nil {
		errBody(c, http.StatusUnauthorized, "unauthorized", "未登录（会话缺失或已失效）", nil)
		return nil, false
	}
	u, ok := v.(*model.UserAuth)
	if !ok || u == nil {
		errBody(c, http.StatusUnauthorized, "unauthorized", "未登录（会话缺失或已失效）", nil)
		return nil, false
	}
	for _, r := range roles {
		if u.Role == r {
			return u, true
		}
	}
	errBody(c, http.StatusForbidden, "forbidden",
		fmt.Sprintf("角色 %s 无权访问（需 %v）", u.Role, roles), nil)
	return nil, false
}

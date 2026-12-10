// healthsynth.go —— 健康四源合成 API（SPEC 7.1：状态由后端健康任务按周期批量计算落库；
// 本端点=手动触发一轮）。周期调度归后续批次（引擎为库形态，可直接被调度器消费）——
// 如实登记，不冒充常驻任务。
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// handleHealthSynthesisRun POST /api/health/synthesis/run（admin/operator）。
// 同步执行一轮四源合成并落 health_observations；出参=运行报告（VM 可达性、逐节点状态、计数）。
func (s *Server) handleHealthSynthesisRun(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.HealthSynth == nil {
		errBody(c, http.StatusServiceUnavailable, "synthesis_not_configured", "合成引擎未装配", nil)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 120*time.Second)
	defer cancel()
	report, err := s.HealthSynth.Run(ctx)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "synthesis_failed", err.Error(), nil)
		return
	}
	detail, _ := json.Marshal(map[string]any{
		"vm_reachable": report.VMReachable,
		"vm_note":      report.VMNote,
		"grey_all":     report.GreyAll,
		"counts":       report.Counts,
		"nodes":        len(report.Nodes),
	})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID:    &u.ID,
		ActorName:  u.Username,
		Action:     model.AuditActionHealthSynthRun,
		TargetType: model.AuditTargetHealthSynth,
		TargetID:   "run",
		Result:     "success",
		Detail:     detail,
	})
	c.JSON(http.StatusOK, gin.H{"data": report, "generated_at": nowMs()})
}

// handleHealthSynthesisLast GET /api/health/synthesis/last：最近一轮合成结果
// （health_observations 全节点最新行 + 状态计数；无记录如实空集——查询侧铁律：无记录 unknown）。
func (s *Server) handleHealthSynthesisLast(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	rows, err := s.DB.LatestHealthAll()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if rows == nil {
		rows = []model.HealthObservation{}
	}
	counts := map[string]int{}
	var lastAt int64
	for _, r := range rows {
		counts[r.State]++
		if r.ComputedAt > lastAt {
			lastAt = r.ComputedAt
		}
	}
	var lastAtPtr *int64
	if lastAt > 0 {
		lastAtPtr = &lastAt
	}
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"nodes":       rows,
			"counts":      counts,
			"computed_at": lastAtPtr,
		},
		"generated_at": nowMs(),
	})
}

// metricdict.go —— 指标字典 API（round12 手册 14.1.4 正常登记流程）：GET 列表（viewer 及以上可读）；
// POST 登记（admin——出处审查动作，先登记后引用；审计随写同事务）。绑定校验消费侧见 configgen.AlertBindingSources。
package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
)

// handleListMetricDictionary GET /api/metric-dictionary（V12 字典清单；登记层 type 为 6.2.5 四值）。
func (s *Server) handleListMetricDictionary(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	rows, err := s.DB.ListMetricDictionary()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rows, "total": len(rows), "generated_at": nowMs(),
		"note": "指标字典（SPEC 6.2.5/3.11）：可视化与判定取数前置；round12 14.1 起同时是告警规则绑定校验登记层——平台外指标先登记后引用"})
}

// handleRegisterMetricDictionary POST /api/metric-dictionary（14.1.4：登记流程本身即出处审查——
// source_component+description 必填留痕；同键异内容拒绝，不许无声覆盖；同键同内容幂等）。
func (s *Server) handleRegisterMetricDictionary(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	var in configgen.MetricRegistration
	if err := c.ShouldBindJSON(&in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	entry, created, err := s.configgenService().RegisterMetric(&in, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeGenError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": entry, "created": created, "generated_at": nowMs(),
		"note": "登记即出处审查（14.1.4）：登记完成前该指标在告警规则绑定校验中仍为未声明引用；幂等回放不重复登记"})
}

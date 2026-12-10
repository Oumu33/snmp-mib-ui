package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/service"
)

// edge_series.go —— 边指标曲线下钻 handler（DESIGN §4.2 #10 点亮，WP-08 占位转正）。
// GET /api/graph/edges/:id/series?from=&to=&step=：入参只有边 id + 时间窗 + 采样步长；
// 查询语句一律服务端按边派生（与 L1 下钻同口径，前端禁传原生查询语言——出现 query 入参
// 直接 400 显形护栏）。VM 不可达/坏响应一律 502 诚实上抛，绝不以空序列冒充。
func (s *Server) handleGraphEdgeSeries(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "边 ID 非法", nil)
		return
	}
	// 查询语句护栏：本口不收任何查询语句入参（DESIGN §4.2「前端禁传原生查询语言」）。
	if q := c.Query("query"); q != "" {
		errBody(c, http.StatusBadRequest, "query_forbidden",
			"本端点禁传查询语句：曲线由服务端按边派生（与 L1 下钻同口径）；请只传 from/to/step", nil)
		return
	}
	svc := s.EdgeSeries
	if svc == nil {
		svc = &service.EdgeSeriesService{DB: s.DB}
	}
	win, werr := svc.NormalizeWindow(c.Query("from"), c.Query("to"), c.Query("step"))
	if werr != nil {
		errBody(c, werr.Status, werr.Code, werr.Message, werr.Details)
		return
	}
	out, err := svc.Series(c.Request.Context(), id, win)
	if err != nil {
		var ee *service.EdgeSeriesError
		if errors.As(err, &ee) {
			errBody(c, ee.Status, ee.Code, ee.Message, ee.Details)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs()})
}

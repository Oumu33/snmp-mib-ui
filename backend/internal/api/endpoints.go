// Package api —— 端点指向（endpoints 线）：平台侧可编辑的部署后地址指向。
// GET /api/endpoints（解析视图）、PUT /api/endpoints（设指向：格式+可达性预检+审计）、
// DELETE /api/endpoints/:id（清指向恢复派生）、POST /api/endpoints/precheck（编辑前预检）。
// 写路径角色闸 operator/admin（同主机写路径）；指向只许经平台 API 改——平台唯一事实源，
// 无主机侧手改后门。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/endpoints"
)

// Endpoints 端点指向服务（cmd/server 装配；nil=handler 内按 DB 缺省装配——与 EdgeSeries 同法）。
// 字段挂 Server 结构体归 router.go（本文件只挂 handler）。

func (s *Server) epSvc() *endpoints.Service {
	if s.EndpointSvc != nil {
		return s.EndpointSvc
	}
	return &endpoints.Service{DB: s.DB}
}

// handleListEndpoints GET /api/endpoints —— 解析视图（四处消费面所见同一份数据的只读口）。
// 可选 host_id 过滤（主机详情页嵌入用）。
func (s *Server) handleListEndpoints(c *gin.Context) {
	rows, err := s.epSvc().ResolveView()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if hs := c.Query("host_id"); hs != "" {
		hid, perr := strconv.ParseInt(hs, 10, 64)
		if perr != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "host_id 须为整数", nil)
			return
		}
		filtered := rows[:0]
		for _, r := range rows {
			if r.HostID == hid {
				filtered = append(filtered, r)
			}
		}
		rows = filtered
	}
	pointings, err := s.DB.ListEndpointPointings()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": rows, "overrides": pointings, "total": len(rows),
		"generated_at": nowMs(),
		"note":         "source=derived（默认端点，随实例派生）/overridden（主机级覆盖）/overridden_deploy（部署级覆盖）；指向只许经平台 API 改（格式校验+可达性预检+审计）",
	})
}

// handleSetEndpoint PUT /api/endpoints —— 设指向。
func (s *Server) handleSetEndpoint(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req endpoints.SetRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	out, err := s.epSvc().Set(&req, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEndpointErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs()})
}

// handleClearEndpoint DELETE /api/endpoints/:id —— 清指向（恢复派生默认）。
func (s *Server) handleClearEndpoint(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "指向 ID 非法", nil)
		return
	}
	row, err := s.epSvc().Clear(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEndpointErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         row,
		"generated_at": nowMs(),
		"note":         "清除指向=恢复默认端点，随实例派生（各消费面现口径）；审计 endpoint_clear 留痕",
	})
}

// handleEndpointPrecheck POST /api/endpoints/precheck —— 编辑前预检（格式+可达性，不落库）。
func (s *Server) handleEndpointPrecheck(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	out, err := s.epSvc().Precheck(req.Endpoint)
	if err != nil {
		writeEndpointErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs()})
}

// writeEndpointErr 端点域错误映射（ServiceError/表识错误统一，禁裸 500）。
func writeEndpointErr(c *gin.Context, err error) {
	if se, ok := err.(*endpoints.ServiceError); ok {
		errBody(c, se.Status, se.Code, se.Message, se.Details)
		return
	}
	errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
}

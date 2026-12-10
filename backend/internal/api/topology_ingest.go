package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service"
)

// topology_ingest.go —— 拓扑快照导入 handler（C5 唯一事实源点亮；WP-04 占位转正）。
// POST /api/topology/ingest 主路径 + POST /api/topology/snapshots 别名——同一 handler 同一
// schema（DESIGN §4 禁两套实现）。请求原文整体留痕 topology_snapshots.payload；导入结果计数
// 如实透出（快照 ID/设备节点数/边 confirmed/存量衰减 expired）。
func (s *Server) handleTopologyIngest(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	raw, err := c.GetRawData()
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体读取失败: "+err.Error(), nil)
		return
	}
	var req service.TopologyIngestRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败: "+err.Error(), nil)
		return
	}
	res, err := s.Topo.Ingest(raw, req, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		var ie *service.IngestError
		if errors.As(err, &ie) {
			errBody(c, ie.Status, ie.Code, ie.Message, ie.Details)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// data_time=图域最新写入时刻（本次导入即写），禁拿响应生成时刻冒充
	dt, derr := s.DB.GraphDataTime()
	if derr != nil {
		errBody(c, http.StatusInternalServerError, "db_error", derr.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs(), "data_time": dataTimeOut(dt)})
}

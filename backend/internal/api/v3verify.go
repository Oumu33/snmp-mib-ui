// v3verify.go —— v3 逐型号实测登记 API（2.1 前置 P0；证据引用必填，failed 留痕不删）。
package api

import (
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// handleListV3Verifications GET /api/v3-verifications?model=
func (s *Server) handleListV3Verifications(c *gin.Context) {
	rows, err := s.DB.ListV3Verifications(c.Query("model"))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("v3_verifications")
	c.JSON(http.StatusOK, gin.H{
		"data": rows, "total": len(rows),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "空集为合法状态（本机靶机无 v3 用户）：无登记型号的 v3 配置只许「待验证」生成并标红、禁默认下发（2.1）",
	})
}

// handleCreateV3Verification POST /api/v3-verifications
func (s *Server) handleCreateV3Verification(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req struct {
		Model           string          `json:"model"`
		Firmware        string          `json:"firmware"`
		ExporterVersion string          `json:"exporter_version"`
		TestedParams    json.RawMessage `json:"tested_params"`
		Result          string          `json:"result"`
		EvidenceRef     string          `json:"evidence_ref"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	v := model.V3Verification{
		Model: req.Model, Firmware: req.Firmware, ExporterVersion: req.ExporterVersion,
		TestedParams: req.TestedParams, Result: req.Result, EvidenceRef: req.EvidenceRef,
	}
	id, err := s.DB.CreateV3VerificationWithAudit(v, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_verification", err.Error(), nil)
		return
	}
	rows, _ := s.DB.ListV3Verifications(req.Model)
	for _, r := range rows {
		if r.ID == id {
			c.JSON(http.StatusCreated, gin.H{"data": r, "generated_at": nowMs(),
				"note": "登记后该型号 v3 生成解除「待验证」标红；v3_verify_status 由本表推导，devices 直改无效"})
			return
		}
	}
	c.JSON(http.StatusCreated, gin.H{"data": gin.H{"id": id}, "generated_at": nowMs()})
}

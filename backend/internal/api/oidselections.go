// oidselections.go —— 勾选集 API（A2）：按 device 或 group 维度保存/查询（change-017 P1 group_id 维度，SPEC 6.2.9）；出处三列随行。
// OID 树（/api/oid-tree）依赖 MIB 编译结果建树（T7），维持 501。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// handleListOIDSelections GET /api/oid-selections?device_id=&group_id=&module=（device_id XOR group_id 恰一）
func (s *Server) handleListOIDSelections(c *gin.Context) {
	did, devErr := strconv.ParseInt(c.Query("device_id"), 10, 64)
	gid, grpErr := strconv.ParseInt(c.Query("group_id"), 10, 64)
	if (devErr != nil && grpErr != nil) || (did == 0 && gid == 0) || (did != 0 && gid != 0) {
		errBody(c, http.StatusBadRequest, "bad_request", "device_id 与 group_id 恰填一个（change-017 P1 group_id 维度）", nil)
		return
	}
	var rows []model.OIDSelection
	var err error
	if gid != 0 {
		rows, err = s.DB.ListOIDSelectionsByGroup(gid, c.Query("module"))
	} else {
		rows, err = s.DB.ListOIDSelections(did, c.Query("module"))
	}
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("oid_selections")
	c.JSON(http.StatusOK, gin.H{"data": rows, "total": len(rows), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "pending OID 只许可选集并明示状态，不进默认集（6.2.3.2）；生成校验层对 pending 拦死"})
}

// handleSaveOIDSelections POST /api/oid-selections（device+module 整组替换）。
func (s *Server) handleSaveOIDSelections(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req struct {
		DeviceID   int64                    `json:"device_id"`
		GroupID    int64                    `json:"group_id"`
		Module     string                   `json:"module"`
		Selections []repo.OIDSelectionInput `json:"selections"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	// device_id XOR group_id 恰一维度（change-017 P1；SPEC 6.2.9）
	if (req.DeviceID == 0) == (req.GroupID == 0) {
		errBody(c, http.StatusBadRequest, "bad_request", "device_id 与 group_id 恰填一个（恰一维度，禁双空/双填）", nil)
		return
	}
	if req.Module == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "module 必填", nil)
		return
	}
	if req.DeviceID != 0 {
		if dev, err := s.DB.GetDeviceFull(req.DeviceID); err != nil || dev == nil {
			errBody(c, http.StatusUnprocessableEntity, "invalid_reference", "设备不存在（422 invalid_reference）", nil)
			return
		}
	} else {
		var cnt int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM device_groups WHERE id=?`, req.GroupID).Scan(&cnt); err != nil || cnt == 0 {
			errBody(c, http.StatusUnprocessableEntity, "invalid_reference", "设备组不存在（422 invalid_reference）", nil)
			return
		}
	}
	// 点测台账闸（P0-2，2026-11-27）：设备级勾选标 verified 必须先在平台内
	// 对该设备点测通过（台账最近一笔 ok 且有出值）——命令行 walk 只作旁证，
	// 不许再绕过平台直接标 verified。组级选集无单一设备、暂不设闸（留痕注记）。
	if req.DeviceID != 0 {
		var verified []string
		for _, sel := range req.Selections {
			if sel.VerifyStatus != nil && *sel.VerifyStatus == "verified" && !(sel.SourceRef != nil && len(*sel.SourceRef) >= 9 && (*sel.SourceRef)[:9] == "user_kept") {
				verified = append(verified, sel.OID)
			}
		}
		if len(verified) > 0 {
			missing, merr := s.DB.MissingOIDTests(req.DeviceID, verified)
			if merr != nil {
				errBody(c, http.StatusInternalServerError, "db_error", merr.Error(), nil)
				return
			}
			if len(missing) > 0 {
				errBody(c, http.StatusUnprocessableEntity, "oid_not_tested",
					"以下 OID 未在平台内对本设备点测通过（或最近一笔未出值），不许标 verified：先 POST /api/devices/:id/oid-test 点测留台账",
					gin.H{"missing": missing})
				return
			}
		}
	}
	var n int
	var err error
	if req.GroupID != 0 {
		n, err = s.DB.ReplaceOIDSelectionsByGroup(req.GroupID, req.Module, req.Selections, repo.AuditActor{ID: &u.ID, Name: u.Username})
	} else {
		n, err = s.DB.ReplaceOIDSelections(req.DeviceID, req.Module, req.Selections, repo.AuditActor{ID: &u.ID, Name: u.Username})
	}
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_selection", err.Error(), nil)
		return
	}
	var rows []model.OIDSelection
	if req.GroupID != 0 {
		rows, _ = s.DB.ListOIDSelectionsByGroup(req.GroupID, req.Module)
	} else {
		rows, _ = s.DB.ListOIDSelections(req.DeviceID, req.Module)
	}
	c.JSON(http.StatusOK, gin.H{"data": rows, "total": n, "generated_at": nowMs()})
}

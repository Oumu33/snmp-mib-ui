// mib_deep.go —— MIB/OID 深挖五项 API（2026-12-11）：
// GET  /api/mib/semantic-coverage  ①语义覆盖显形
// POST /api/mib/resolve-index      ②表索引人性化解析
// POST /api/mib/drift-diff         ③固件漂移 diff（high 漂移落 platform_events 报警）
// POST /api/mib/selection-cost     ④勾选采集代价预估
// GET  /api/mib/traps              ⑤最近 trap 事件（traprx 落库读侧）
package api

import (
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
)

func (s *Server) handleMibSemanticCoverage(c *gin.Context) {
	rep := configgen.SemanticCoverage()
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs()})
}

type resolveIndexReq struct {
	TableOID    string `json:"table_oid"`
	IndexSuffix []int  `json:"index_suffix"`
}

func (s *Server) handleMibResolveIndex(c *gin.Context) {
	var req resolveIndexReq
	if err := c.ShouldBindJSON(&req); err != nil || req.TableOID == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "table_oid 必填，index_suffix 为索引子标识数组", nil)
		return
	}
	res := configgen.ResolveTableIndex(req.TableOID, req.IndexSuffix)
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs()})
}

type driftDiffReq struct {
	Before []configgen.DriftObject `json:"before"`
	After  []configgen.DriftObject `json:"after"`
	// UseRegistryBefore=true 时 before 取当前语义登记表投影（固件快照与平台登记对比）。
	UseRegistryBefore bool   `json:"use_registry_before"`
	Label             string `json:"label"` // 报警事件标题后缀（设备/固件标识）
}

func (s *Server) handleMibDriftDiff(c *gin.Context) {
	var req driftDiffReq
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体解析失败: "+err.Error(), nil)
		return
	}
	before := req.Before
	if req.UseRegistryBefore {
		before = configgen.RegistryDriftObjects()
	}
	if len(before) == 0 && len(req.After) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "before/after 至少一组非空（或 use_registry_before=true）", nil)
		return
	}
	rep := configgen.DiffDrift(before, req.After)
	// high 漂移落事件报警（type/enum 语义已变）；落库失败不吞报告，显形 note。
	eventID := int64(0)
	if rep.High > 0 && s.DB != nil {
		title := fmt.Sprintf("MIB 固件漂移报警：%d 处 high（type %d/enum %d）", rep.High, rep.TypeChanged, rep.EnumChanged)
		if req.Label != "" {
			title += "（" + req.Label + "）"
		}
		id, err := s.DB.InsertPlatformEvent(repo.PlatformEvent{
			Kind: "mib_drift", Severity: "warn", Title: title,
			Detail: fmt.Sprintf("added=%d removed=%d type_changed=%d enum_changed=%d unit_changed=%d name_changed=%d",
				rep.Added, rep.Removed, rep.TypeChanged, rep.EnumChanged, rep.UnitChanged, rep.NameChanged),
			Source: "mib-drift-diff",
		})
		if err == nil {
			eventID = id
		} else {
			rep.Note += "；报警事件落库失败: " + err.Error()
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": rep, "alarm_event_id": eventID, "generated_at": nowMs()})
}

func (s *Server) handleMibSelectionCost(c *gin.Context) {
	var req configgen.SelectionCostRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体解析失败: "+err.Error(), nil)
		return
	}
	rep := configgen.EstimateSelectionCost(req)
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs()})
}

func (s *Server) handleMibTraps(c *gin.Context) {
	if s.DB == nil {
		errBody(c, http.StatusServiceUnavailable, "db_unavailable", "数据库未装配", nil)
		return
	}
	events, total, err := s.DB.ListPlatformEvents(repo.PlatformEventFilter{Kind: "snmp_trap"}, 1, 50)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": events, "total": total, "generated_at": nowMs(),
		"note": "trap 接收监听 UDP（默认1162，env MIBUI_TRAP_PORT，0=关闭）；detail 为 TrapEvent JSON",
	})
}

// ⑥⑦⑧ 附带三项
type identifyVendorReq struct {
	OID string `json:"oid"`
}

func (s *Server) handleMibIdentifyVendor(c *gin.Context) {
	var req identifyVendorReq
	if err := c.ShouldBindJSON(&req); err != nil || req.OID == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "oid 必填", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": configgen.IdentifyVendor(req.OID), "generated_at": nowMs()})
}

type compileCheckReq struct {
	Content string `json:"content"`
}

func (s *Server) handleMibCompileCheck(c *gin.Context) {
	var req compileCheckReq
	if err := c.ShouldBindJSON(&req); err != nil || req.Content == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "content 必填（MIB 文件全文）", nil)
		return
	}
	errs := configgen.CompileCheck(req.Content)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"ok": len(errs) == 0, "errors": errs}, "generated_at": nowMs()})
}

type baselineCompareReq struct {
	Baseline []configgen.BaselineSample `json:"baseline"`
	Current  []configgen.BaselineSample `json:"current"`
}

func (s *Server) handleMibBaselineCompare(c *gin.Context) {
	var req baselineCompareReq
	if err := c.ShouldBindJSON(&req); err != nil || (len(req.Baseline) == 0 && len(req.Current) == 0) {
		errBody(c, http.StatusBadRequest, "bad_request", "baseline/current 至少一组非空", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": configgen.BaselineCompare(req.Baseline, req.Current), "generated_at": nowMs()})
}

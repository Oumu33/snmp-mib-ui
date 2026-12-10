// configedit_api.go —— 配置管理写侧 API（WP-06 点亮：§4.5 契约十二条件本包名下剩余八条）：
//
//	建草稿/改草稿/校验/漂移对账/收编两步/公开回滚/版本列表。语义出处 SPEC 9.3 与 DESIGN §8
//	（平台为唯一事实源：编辑永远在平台侧版本上；主机现况只作对账与收编素材）。
//	错误映射：EditError{HTTP}/ErrNotDraft→409/ErrContentHashConflict→409/ErrAdoptOnlyImported→422。
//	红线：部署单回滚 POST /api/deploy-orders/:id/rollback 维持 501（另一条线红线，不属本包）；
//	配置回滚只走 config-versions 通道（建 rollback 单复用同一订单/状态机体系）。
package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configedit"
)

// configEditService 配置写侧服务（通道材料与部署/下发链同源——同一 SSH 池与部署根口径）。
func (s *Server) configEditService() *configedit.Service {
	return configedit.New(configedit.Deps{
		DB: s.DB, MK: s.MK, Pool: s.Deploy.Pool(), DeployRoot: s.Deploy.DeployRoot(),
	})
}

// writeEditError 写侧语义错误 → HTTP（EditError 家族 + repo 状态机冲突家族）。
func writeEditError(c *gin.Context, err error) {
	var ee *configedit.EditError
	if errors.As(err, &ee) {
		details := any(nil)
		if len(ee.Details) > 0 {
			details = gin.H{"details": ee.Details}
		}
		errBody(c, ee.HTTP, ee.Code, ee.Message, details)
		return
	}
	var nd *repo.ErrNotDraft
	if errors.As(err, &nd) {
		errBody(c, http.StatusConflict, "not_draft", nd.Error(),
			gin.H{"version_id": nd.VersionID, "status": nd.Status})
		return
	}
	var hc *repo.ErrContentHashConflict
	if errors.As(err, &hc) {
		errBody(c, http.StatusConflict, "content_hash_conflict", hc.Error(),
			gin.H{"existing_version_id": hc.ExistingVersionID, "existing_version_no": hc.ExistingVersionNo})
		return
	}
	var ao *repo.ErrAdoptOnlyImported
	if errors.As(err, &ao) {
		errBody(c, http.StatusUnprocessableEntity, "adopt_only_imported", ao.Error(),
			gin.H{"version_id": ao.VersionID, "origin": ao.Origin})
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		errBody(c, http.StatusNotFound, "not_found", "对象不存在", nil)
		return
	}
	errBody(c, http.StatusInternalServerError, "configedit_failed", err.Error(), nil)
}

func pathID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "ID 非法", nil)
		return 0, false
	}
	return id, true
}

// handleConfigTargetVersions GET /api/config-targets/:id/versions（§4.5 版本列表；读侧——
// 与 handleGetConfigTarget 内嵌 versions 同一 repo 实现，此处为目标维独立一口）。
func (s *Server) handleConfigTargetVersions(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	t, err := s.DB.GetConfigTarget(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if t == nil {
		errBody(c, http.StatusNotFound, "not_found", "配置目标不存在", nil)
		return
	}
	vers, err := s.DB.ListConfigVersionsOfTarget(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.ConfigDomainDataTime()
	c.JSON(http.StatusOK, gin.H{"data": vers, "total": len(vers), "generated_at": nowMs(),
		"data_time": dataTimeOut(dataTime),
		"note":      "版本列表（version_no 降序；含 active/draft/rolled_back 状态与哈希；content 走 GET /api/config-versions/:id）"})
}

type draftCreateReq struct {
	Content       string `json:"content"`
	BaseVersionID *int64 `json:"base_version_id"`
}

// handleConfigTargetDraftCreate POST /api/config-targets/:id/drafts（§4.5 建草稿：
// base_version_id+content；base 存在时承继产物元数据+edited_inherit 标记）。
func (s *Server) handleConfigTargetDraftCreate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req draftCreateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "content 必填（平台为唯一事实源：编辑在平台侧版本上进行）", nil)
		return
	}
	ver, created, err := s.configEditService().DraftCreate(id, req.Content, req.BaseVersionID, &u.ID,
		repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEditError(c, err)
		return
	}
	status := http.StatusCreated
	note := "edited draft 已建（origin=edited status=draft；同哈希幂等——同内容不重复计版本）"
	if !created {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{"data": ver, "created": created, "generated_at": nowMs(), "note": note})
}

type draftUpdateReq struct {
	Content string `json:"content"`
}

// handleConfigVersionDraftUpdate PUT /api/config-versions/:id（§4.5 改 draft：
// 仅 draft 可改，非 draft 返 409；内容重算哈希，版本号不变）。
func (s *Server) handleConfigVersionDraftUpdate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	var req draftUpdateReq
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "content 必填（清空内容请显式给空串以外的新内容——禁误清空）", nil)
		return
	}
	ver, err := s.configEditService().DraftUpdate(id, req.Content, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEditError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": ver, "generated_at": nowMs(),
		"note": "draft 已改（content_hash 重算；版本号不变；validated_at 归 validate 端点）"})
}

// handleConfigVersionValidate POST /api/config-versions/:id/validate（§4.5 校验：
// 结构化 errors 行号/字段/原因；只读动作——结果以 validate 子键并入 validation_result）。
func (s *Server) handleConfigVersionValidate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	rep, err := s.configEditService().Validate(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEditError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rep, "generated_at": nowMs(),
		"note": "校验=回读解析+编辑面一致性+cred:// 引用存在性（与下发链同一把尺）；ok=false 不改状态——修复后重验，拦截发生在下发闸"})
}

// handleConfigTargetDriftCheck POST /api/config-targets/:id/drift-check（§4.5 漂移对账：
// 只比哈希、看差异才拉全文（算完即弃只留 diff 摘要）、只标不自动覆盖；host_unreachable 也是合法结果态——
// 对账动作已发生、结果行已落库，HTTP 200 如实回执）。
func (s *Server) handleConfigTargetDriftCheck(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	res, err := s.configEditService().DriftCheck(id, "manual:"+u.Username, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEditError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs(),
		"note": "对账基线=平台 active 的 cred:// 回填态哈希（与主机落盘同口径）；只标不自动覆盖——处置二选一归人（收编经人确认生效 / 按版本回滚收敛）"})
}

// handleConfigTargetAdopt POST /api/config-targets/:id/adopt（§4.5 收编第一步：
// SSH 拉主机现存配置全文→凭据材料反向映射 cred:// 引用（明文禁入库）→建 origin=imported_from_host 的 draft）。
func (s *Server) handleConfigTargetAdopt(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	res, err := s.configEditService().Adopt(id, &u.ID, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEditError(c, err)
		return
	}
	status := http.StatusCreated
	if !res.Created {
		status = http.StatusOK
	}
	c.JSON(status, gin.H{"data": res, "generated_at": nowMs(),
		"note": "收编 draft 已建（人确认前不生效）；确认走 POST /api/config-versions/:id/adopt-confirm（特例直置 active，action=adopt）"})
}

// handleConfigVersionAdoptConfirm POST /api/config-versions/:id/adopt-confirm（§4.5 收编第二步
// 人确认：仅 imported 来源、draft 状态；特例直置 active——SPEC 9.3 action=adopt 全程审计）。
func (s *Server) handleConfigVersionAdoptConfirm(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	previousActive, ver, err := s.configEditService().AdoptConfirm(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEditError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"version": ver, "previous_active_version_id": previousActive},
		"generated_at": nowMs(),
		"note":         "收编确认生效（特例直置 active；旧 active superseded 让位；指针推进+drift_status=in_sync——收编内容=主机现况）",
	})
}

// handleConfigVersionRollback POST /api/config-versions/:id/rollback（§4.5 公开配置回滚：
// 建 rollback 单显式指向历史版本（SPEC 10.3 版本单调唯一例外）——同一下发通道同一状态机，
// restore 落地+按矩阵重新生效+三步终判过→恢复版本推回 active。红线：deploy-orders/:id/rollback
// 维持 501；配置回滚只走本通道）。
func (s *Server) handleConfigVersionRollback(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, ok := pathID(c)
	if !ok {
		return
	}
	res, err := s.configEditService().Rollback(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeEditError(c, err)
		return
	}
	if !res.Replay {
		s.Deploy.Enqueue(res.OrderID)
	}
	status := http.StatusAccepted
	if res.Replay {
		status = http.StatusOK
	}
	b, _ := json.Marshal(res.Plan)
	c.JSON(status, gin.H{"data": res, "plan_bytes": len(b), "generated_at": nowMs(),
		"note": "回滚订单已建（幂等键=计划哈希）；执行归引擎异步：备份→cred:// 回填落盘→生效矩阵动作→三步终判→restore 达成推回 active"})
}

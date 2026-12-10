// devcfg_templates.go —— 设备配置模板资产 API（T15，变更 014.2/014.3）：
// 模板 CRUD（kind 五类封顶 400 / engine 单值 / 版本单调递增）+ 变量账 CRUD（四级作用域配对校验、
// credential_id 只存引用、is_secret 键出参/审计一律掩码）。
// **渲染禁实现（014.2 硬门禁）**：本文件不含任何 text/template 引用，渲染管线归 WP-11。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func tplOut(t *model.DeviceConfigTemplate) gin.H {
	return gin.H{
		"id": t.ID, "name": t.Name, "kind": t.Kind, "vendor": t.Vendor,
		"applicable_models": t.ApplicableModels, "body": t.Body, "engine": t.Engine,
		"version": t.Version, "enabled": t.Enabled == 1, "description": t.Description,
		"created_by": t.CreatedBy, "created_at": t.CreatedAt, "updated_at": t.UpdatedAt,
		"note": "模板资产只登记不渲染（014.2）；渲染管线+厂商组合登记随 WP-11 启用",
	}
}

// varOut 变量出参（is_secret=1 的 var_value 一律掩码，明文永不回显——014.2）。
func varOut(v *model.TemplateVariable) gin.H {
	val := (*string)(nil)
	if v.VarValue != nil {
		s := *v.VarValue
		if v.IsSecret == 1 {
			masked := "●●●●(len=" + strconv.Itoa(len(s)) + ")"
			val = &masked
		} else {
			val = &s
		}
	}
	refKind := v.RefKind
	return gin.H{
		"id": v.ID, "scope": v.Scope, "ref_kind": refKind, "ref_id": v.RefID,
		"var_key": v.VarKey, "var_value": val, "credential_id": v.CredentialID,
		"is_secret": v.IsSecret == 1, "description": v.Description,
		"created_by": v.CreatedBy, "created_at": v.CreatedAt, "updated_at": v.UpdatedAt,
	}
}

// handleListTemplates GET /api/device-config-templates?kind=&vendor=
func (s *Server) handleListTemplates(c *gin.Context) {
	tpls, err := s.DB.ListTemplates(c.Query("kind"), c.Query("vendor"))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("device_config_templates")
	data := make([]gin.H, 0, len(tpls))
	for i := range tpls {
		data = append(data, tplOut(&tpls[i]))
	}
	c.JSON(http.StatusOK, gin.H{
		"data": data, "total": len(data),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"kinds": model.TplKinds,
		"note":  "同名模板多版本共存在账（版本单调递增）；A9/B33 snmp_enable 模板库统一落此表，禁另立模板账（014.2）",
	})
}

type tplWriteRequest struct {
	Name             string  `json:"name"`
	Kind             string  `json:"kind"`
	Vendor           *string `json:"vendor"`
	ApplicableModels *string `json:"applicable_models"`
	Body             string  `json:"body"`
	Engine           string  `json:"engine"`
	Enabled          *int    `json:"enabled"`
	Description      *string `json:"description"`
}

func (s *Server) handleCreateTemplate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req tplWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.Kind != "" && !tplKindValid(req.Kind) {
		errBody(c, http.StatusBadRequest, "bad_request", "kind 只许五类封顶 snmp_enable|trap_target|syslog|ntp|mgmt_network（014.2 片段级封顶，越界打回）", gin.H{"got": req.Kind})
		return
	}
	t, err := s.DB.CreateTemplate(repo.TplWriteParams{
		Name: req.Name, Kind: req.Kind, Vendor: req.Vendor, ApplicableModels: req.ApplicableModels,
		Body: req.Body, Engine: req.Engine, Enabled: req.Enabled, Description: req.Description,
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_template", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": tplOut(t), "generated_at": nowMs()})
}

func tplKindValid(k string) bool {
	for _, v := range model.TplKinds {
		if k == v {
			return true
		}
	}
	return false
}

func (s *Server) handleUpdateTemplate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "模板 ID 非法", nil)
		return
	}
	var req tplWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.Kind != "" && !tplKindValid(req.Kind) {
		errBody(c, http.StatusBadRequest, "bad_request", "kind 只许五类封顶 snmp_enable|trap_target|syslog|ntp|mgmt_network", gin.H{"got": req.Kind})
		return
	}
	t, err := s.DB.UpdateTemplate(id, repo.TplWriteParams{
		Name: req.Name, Kind: req.Kind, Vendor: req.Vendor, ApplicableModels: req.ApplicableModels,
		Body: req.Body, Engine: req.Engine, Enabled: req.Enabled, Description: req.Description,
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_template", err.Error(), nil)
		return
	}
	if t == nil {
		errBody(c, http.StatusNotFound, "not_found", "模板不存在", nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("device_config_templates")
	c.JSON(http.StatusOK, gin.H{"data": tplOut(t), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "改版=落新版本行（版本单调递增，旧行保留可回查）"})
}

func (s *Server) handleDeleteTemplate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "模板 ID 非法", nil)
		return
	}
	ok2, err := s.DB.DeleteTemplate(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if !ok2 {
		errBody(c, http.StatusNotFound, "not_found", "模板不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true, "id": id}, "generated_at": nowMs(),
		"note": "软删（deleted_at 置位，登记行可回查）"})
}

// ---- 变量账 ----

// handleListVariables GET /api/template-variables?scope=&ref_kind=&ref_id=
func (s *Server) handleListVariables(c *gin.Context) {
	var refID *int64
	if v := c.Query("ref_id"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "ref_id 非法", nil)
			return
		}
		refID = &n
	}
	vars, err := s.DB.ListVariables(c.Query("scope"), c.Query("ref_kind"), refID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("template_variables")
	data := make([]gin.H, 0, len(vars))
	for i := range vars {
		data = append(data, varOut(&vars[i]))
	}
	c.JSON(http.StatusOK, gin.H{
		"data": data, "total": len(data),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"scopes": model.TplScopes,
		"note":   "四级作用域解析优先级 target > host/device > group > global 只落数据口径（014.2）；渲染引擎禁实现",
	})
}

type varWriteRequest struct {
	Scope        string  `json:"scope"`
	RefKind      *string `json:"ref_kind"`
	RefID        *int64  `json:"ref_id"`
	VarKey       string  `json:"var_key"`
	VarValue     *string `json:"var_value"`
	CredentialID *int64  `json:"credential_id"`
	IsSecret     *int    `json:"is_secret"`
	Description  *string `json:"description"`
}

func (s *Server) handleCreateVariable(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req varWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.Scope != "" && !tplScopeValid(req.Scope) {
		errBody(c, http.StatusBadRequest, "bad_request", "scope 只许 global|group|host|device|target（014.2 四级作用域）", gin.H{"got": req.Scope})
		return
	}
	v, err := s.DB.CreateVariable(repo.VarWriteParams{
		Scope: req.Scope, RefKind: req.RefKind, RefID: req.RefID, VarKey: req.VarKey,
		VarValue: req.VarValue, CredentialID: req.CredentialID, IsSecret: req.IsSecret, Description: req.Description,
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_variable", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": varOut(v), "generated_at": nowMs(),
		"note": "credential_id 只存引用，真实值仅下发通道层回填（§10.4.2）；is_secret 键出参/审计一律掩码"})
}

func tplScopeValid(sc string) bool {
	for _, v := range model.TplScopes {
		if sc == v {
			return true
		}
	}
	return false
}

func (s *Server) handleUpdateVariable(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "变量 ID 非法", nil)
		return
	}
	var req varWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.Scope != "" && !tplScopeValid(req.Scope) {
		errBody(c, http.StatusBadRequest, "bad_request", "scope 只许 global|group|host|device|target", gin.H{"got": req.Scope})
		return
	}
	v, err := s.DB.UpdateVariable(id, repo.VarWriteParams{
		Scope: req.Scope, RefKind: req.RefKind, RefID: req.RefID, VarKey: req.VarKey,
		VarValue: req.VarValue, CredentialID: req.CredentialID, IsSecret: req.IsSecret, Description: req.Description,
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_variable", err.Error(), nil)
		return
	}
	if v == nil {
		errBody(c, http.StatusNotFound, "not_found", "变量不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": varOut(v), "generated_at": nowMs()})
}

func (s *Server) handleDeleteVariable(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "变量 ID 非法", nil)
		return
	}
	ok2, err := s.DB.DeleteVariable(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if !ok2 {
		errBody(c, http.StatusNotFound, "not_found", "变量不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true, "id": id}, "generated_at": nowMs()})
}

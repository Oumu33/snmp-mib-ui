// datasources.go —— 数据源管理 API（0027）：手动登记外部数据源、编辑、
// 删除、探活。platform 行（平台部署自动登记）只读：改地址请改实例端点指向，
// 删行请卸载实例——在此处手改会与同步器打架，直接 409 明示。
package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	dssvc "mibui-fusion/backend/internal/service/datasources"
)

func validDatasourceKind(k string) bool {
	for _, v := range model.DatasourceKinds {
		if v == k {
			return true
		}
	}
	return false
}

func validHTTPURL(raw string) bool {
	return strings.HasPrefix(raw, "http://") || strings.HasPrefix(raw, "https://")
}

// deriveWriteURL 手动登记指标类数据源未给写入地址时按单机口径派生
// （base + /api/v1/write，VM 单机与 Prometheus 通用）；给了就尊重原值。
func deriveWriteURL(kind, base, write string) string {
	if write != "" {
		return write
	}
	if kind == model.DatasourceKindVictoriaMetrics || kind == model.DatasourceKindPrometheus {
		return strings.TrimRight(base, "/") + "/api/v1/write"
	}
	return ""
}

// enrichDatasource 补 platform 行的实例宿主/状态展示。
func (s *Server) enrichDatasource(ds *model.Datasource) {
	if ds.InstanceID == nil {
		return
	}
	if inst, err := s.DB.GetInstanceByID(*ds.InstanceID); err == nil && inst != nil {
		ds.InstanceHostName = inst.HostName
		ds.InstanceStatus = inst.Status
	}
}

// handleDatasourcesList GET /api/datasources
func (s *Server) handleDatasourcesList(c *gin.Context) {
	all, err := s.DB.ListDatasources()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	for i := range all {
		s.enrichDatasource(&all[i])
	}
	c.JSON(http.StatusOK, gin.H{"data": all})
}

type datasourceUpsertRequest struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	BaseURL      string `json:"base_url"`
	WriteURL     string `json:"write_url"`
	AuthType     string `json:"auth_type"`
	CredentialID *int64 `json:"credential_id"`
	Note         string `json:"note"`
}

func (r *datasourceUpsertRequest) validate() string {
	if strings.TrimSpace(r.Name) == "" {
		return "名称必填"
	}
	if !validDatasourceKind(r.Kind) {
		return "类型不合法（victoriametrics/prometheus/victoria-logs/loki）"
	}
	if !validHTTPURL(strings.TrimSpace(r.BaseURL)) {
		return "地址须以 http:// 或 https:// 开头"
	}
	if r.WriteURL != "" && !validHTTPURL(strings.TrimSpace(r.WriteURL)) {
		return "写入地址须以 http:// 或 https:// 开头"
	}
	switch r.AuthType {
	case "", "none", "basic", "bearer":
	default:
		return "认证类型不合法（none/basic/bearer）"
	}
	if r.AuthType != "" && r.AuthType != "none" && r.CredentialID == nil {
		return "选了认证类型必须指定凭据"
	}
	return ""
}

// handleDatasourceCreate POST /api/datasources 登记后立即探活一次，
// 状态当场见分晓（探不到如实标 down/unknown，不挡登记）。
func (s *Server) handleDatasourceCreate(c *gin.Context) {
	var req datasourceUpsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体不合法", nil)
		return
	}
	if msg := req.validate(); msg != "" {
		errBody(c, http.StatusBadRequest, "bad_request", msg, nil)
		return
	}
	if clash, _ := s.DB.GetDatasourceByName(strings.TrimSpace(req.Name)); clash != nil {
		errBody(c, http.StatusConflict, "conflict", "同名数据源已存在", nil)
		return
	}
	now := time.Now().UnixMilli()
	auth := req.AuthType
	if auth == "" {
		auth = "none"
	}
	ds := &model.Datasource{
		Name: strings.TrimSpace(req.Name), Kind: req.Kind,
		BaseURL:  strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"),
		WriteURL: deriveWriteURL(req.Kind, strings.TrimRight(strings.TrimSpace(req.BaseURL), "/"), strings.TrimRight(strings.TrimSpace(req.WriteURL), "/")),
		AuthType: auth, CredentialID: req.CredentialID, Note: req.Note,
		Origin: model.DatasourceOriginManual, Status: model.DatasourceStatusUnknown,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.DB.CreateDatasource(ds); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dssvc.ProbeOne(c.Request.Context(), s.DB, s.MK, ds, time.Now().UnixMilli())
	saved, _ := s.DB.GetDatasource(ds.ID)
	if saved != nil {
		s.enrichDatasource(saved)
		ds = saved
	}
	c.JSON(http.StatusCreated, gin.H{"data": ds})
}

// handleDatasourceUpdate PUT /api/datasources/:id（platform 行仅 note 可改）
func (s *Server) handleDatasourceUpdate(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "id 不合法", nil)
		return
	}
	ds, err := s.DB.GetDatasource(id)
	if err != nil || ds == nil {
		errBody(c, http.StatusNotFound, "not_found", "数据源不存在", nil)
		return
	}
	var req datasourceUpsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体不合法", nil)
		return
	}
	if ds.Origin == model.DatasourceOriginPlatform {
		ds.Note = req.Note
		ds.UpdatedAt = time.Now().UnixMilli()
		if err := s.DB.UpdateDatasource(ds); err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		s.enrichDatasource(ds)
		c.JSON(http.StatusOK, gin.H{"data": ds, "note": "平台登记的数据源仅备注可改；地址随实例端点走"})
		return
	}
	if msg := req.validate(); msg != "" {
		errBody(c, http.StatusBadRequest, "bad_request", msg, nil)
		return
	}
	if clash, _ := s.DB.GetDatasourceByName(strings.TrimSpace(req.Name)); clash != nil && clash.ID != id {
		errBody(c, http.StatusConflict, "conflict", "同名数据源已存在", nil)
		return
	}
	auth := req.AuthType
	if auth == "" {
		auth = "none"
	}
	ds.Name = strings.TrimSpace(req.Name)
	ds.Kind = req.Kind
	ds.BaseURL = strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
	ds.WriteURL = deriveWriteURL(req.Kind, ds.BaseURL, strings.TrimRight(strings.TrimSpace(req.WriteURL), "/"))
	ds.AuthType = auth
	ds.CredentialID = req.CredentialID
	ds.Note = req.Note
	ds.UpdatedAt = time.Now().UnixMilli()
	// 地址变了，旧探活结论作废：回 unknown 等下一轮探活，不许拿旧状态冒充
	ds.Status = model.DatasourceStatusUnknown
	if err := s.DB.UpdateDatasource(ds); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	_ = s.DB.UpdateDatasourceProbe(ds.ID, model.DatasourceStatusUnknown, "", ds.UpdatedAt)
	c.JSON(http.StatusOK, gin.H{"data": ds})
}

// handleDatasourceDelete DELETE /api/datasources/:id（被关联占用时 409 明示占用面）
func (s *Server) handleDatasourceDelete(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "id 不合法", nil)
		return
	}
	ds, err := s.DB.GetDatasource(id)
	if err != nil || ds == nil {
		errBody(c, http.StatusNotFound, "not_found", "数据源不存在", nil)
		return
	}
	if ds.Origin == model.DatasourceOriginPlatform {
		errBody(c, http.StatusConflict, "conflict", "平台登记的数据源不可在此删除（随实例卸载自动摘除）", nil)
		return
	}
	links, _ := s.DB.ListLinksForDatasource(id)
	if len(links) > 0 {
		errBody(c, http.StatusConflict, "conflict",
			"该数据源仍被组件关联占用，请先在对应组件的配置里解绑", gin.H{"links": links})
		return
	}
	if err := s.DB.DeleteDatasource(id); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": id}})
}

// handleDatasourceProbe POST /api/datasources/:id/probe 立即探活一次。
func (s *Server) handleDatasourceProbe(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "id 不合法", nil)
		return
	}
	ds, err := s.DB.GetDatasource(id)
	if err != nil || ds == nil {
		errBody(c, http.StatusNotFound, "not_found", "数据源不存在", nil)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	dssvc.ProbeOne(ctx, s.DB, s.MK, ds, time.Now().UnixMilli())
	saved, _ := s.DB.GetDatasource(id)
	if saved != nil {
		s.enrichDatasource(saved)
		ds = saved
	}
	c.JSON(http.StatusOK, gin.H{"data": ds})
}

// handleDatasourcesSync POST /api/datasources/sync 手动触发一轮同步+探活。
func (s *Server) handleDatasourcesSync(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 60*time.Second)
	defer cancel()
	if err := dssvc.ProbeAll(ctx, s.DB, s.MK, time.Now().UnixMilli()); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	all, _ := s.DB.ListDatasources()
	for i := range all {
		s.enrichDatasource(&all[i])
	}
	c.JSON(http.StatusOK, gin.H{"data": all})
}

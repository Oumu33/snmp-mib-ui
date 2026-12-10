// component_bundles.go —— 件8② 常用组合包（2026-11-25）：存组合 + 一键全下发。
//
// 不另起新表：组合包落在既有 deploy_plan_templates（0018；B23「部署组合存为带版本的方案模板」、
// 014.1「plan_skeleton=组件×版本×目标选择器的计划骨架」——本需求正是其消费面），以 plan_skeleton.kind=
// component_bundle 识别；同名再存=新版本行（B23 版本单调递增，旧行保留可回查），审计沿用 job_template_* 三动作。
// 骨架字段：components[{component_key,version_id,version}]（各组件钉定版本；version 串随存快照）、
// deploy_mode/deploy_modes（部署通道模式，与建单同口径）、host_ids（可空=下发时再选）。
//
//	GET    /api/component-bundles               组合包清单（每个名称取最高版本；钉定版本是否仍在册逐项实查）
//	GET    /api/component-bundles/:id           单个组合包
//	POST   /api/component-bundles               存组合（组件/版本/主机全部实查校验）
//	DELETE /api/component-bundles/:id           删除该名称全部版本（软删，逐行审计）
//	POST   /api/component-bundles/:id/preview   按组合+所选主机出计划预览（原样转交 POST /api/deploy-plans/preview）
//	POST   /api/component-bundles/:id/dispatch  一键全下发：原样转交 POST /api/deploy-orders（install 建单链：
//	                                             计划解析/通道闸/docker 闸/产物闸/幂等/审计全同源，不绕过）
package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

const (
	bundleSkeletonKind   = "component_bundle"
	bundleSkeletonSchema = 1
	// auditActionBundleDispatch 组合包一键下发留痕（订单本身的 deploy_order_create 审计由建单链同事务落）。
	auditActionBundleDispatch = "component_bundle_dispatch"
)

type bundleComponent struct {
	ComponentKey string `json:"component_key"`
	VersionID    *int64 `json:"version_id"`
	Version      string `json:"version,omitempty"`
}

type bundleSkeleton struct {
	Kind        string            `json:"kind"`
	Schema      int               `json:"schema"`
	Components  []bundleComponent `json:"components"`
	DeployMode  string            `json:"deploy_mode,omitempty"`
	DeployModes map[string]string `json:"deploy_modes,omitempty"`
	HostIDs     []int64           `json:"host_ids"`
}

type bundleSaveRequest struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Components  []bundleComponent `json:"components"`
	DeployMode  string            `json:"deploy_mode"`
	DeployModes map[string]string `json:"deploy_modes"`
	HostIDs     []int64           `json:"host_ids"`
}

// bundleTargetRequest 预览/下发入参：host_ids 空=用组合内保存的主机集；exec_mode/artifacts 仅下发用
// （与 POST /api/deploy-orders 同字段同口径：execute 模式 systemd 组件须登记产物）。
type bundleTargetRequest struct {
	HostIDs   []int64                      `json:"host_ids"`
	ExecMode  string                       `json:"exec_mode"`
	Artifacts map[string]model.ArtifactRef `json:"artifacts"`
}

// bundleUserError 存组合校验失败（422，原因平铺）。
type bundleUserError struct{ msg string }

func (e *bundleUserError) Error() string { return e.msg }

// parseBundleSkeleton 识别组合包骨架（非组合包的部署方案模板返回 false——其它用途零干扰）。
func parseBundleSkeleton(t *model.DeployPlanTemplate) (*bundleSkeleton, bool) {
	if t == nil || t.PlanSkeleton == nil || *t.PlanSkeleton == "" {
		return nil, false
	}
	var sk bundleSkeleton
	if json.Unmarshal([]byte(*t.PlanSkeleton), &sk) != nil || sk.Kind != bundleSkeletonKind {
		return nil, false
	}
	if sk.HostIDs == nil {
		sk.HostIDs = []int64{}
	}
	if sk.Components == nil {
		sk.Components = []bundleComponent{}
	}
	return &sk, true
}

func validBundleMode(m string) bool {
	return m == "" || m == model.DeployModeSystemd || m == model.DeployModeDocker
}

// normalizeBundle 存组合校验（全部实查）：组件在册；有版本的组件必须钉定版本，且版本归属该组件、已锁定
// （digest_pending=0——未锁版本不许被选，D1 锁版闸）；部署模式取值合法且只覆盖组合内组件；主机在册。
func (s *Server) normalizeBundle(req *bundleSaveRequest) (*bundleSkeleton, error) {
	if strings.TrimSpace(req.Name) == "" {
		return nil, &bundleUserError{"组合名称必填"}
	}
	if len(req.Components) == 0 {
		return nil, &bundleUserError{"组合至少包含一个组件"}
	}
	sk := &bundleSkeleton{Kind: bundleSkeletonKind, Schema: bundleSkeletonSchema,
		Components: []bundleComponent{}, HostIDs: []int64{}}
	seen := map[string]bool{}
	for _, bc := range req.Components {
		key := strings.TrimSpace(bc.ComponentKey)
		if key == "" {
			return nil, &bundleUserError{"组件 key 不能为空"}
		}
		if seen[key] {
			return nil, &bundleUserError{"组件重复: " + key}
		}
		seen[key] = true
		comp, err := s.DB.GetComponentByKey(key)
		if err != nil {
			return nil, err
		}
		if comp == nil {
			return nil, &bundleUserError{"组件不在册: " + key}
		}
		out := bundleComponent{ComponentKey: key}
		if bc.VersionID == nil {
			has, err := s.DB.HasAnyVersion(comp.ID)
			if err != nil {
				return nil, err
			}
			if has {
				return nil, &bundleUserError{"组件 " + key + " 未钉定版本（该组件版本库有版本，组合必须钉定）"}
			}
		} else {
			v, err := s.DB.GetVersionByID(comp.ID, *bc.VersionID)
			if err != nil {
				return nil, err
			}
			if v == nil {
				return nil, &bundleUserError{"组件 " + key + " 钉定的版本不存在或不归属该组件（version_id=" + strconv.FormatInt(*bc.VersionID, 10) + "）"}
			}
			if v.DigestPending != 0 {
				return nil, &bundleUserError{"组件 " + key + " 钉定的版本 " + v.Version + " 尚未锁定摘要，不能存入组合"}
			}
			id := v.ID
			out.VersionID = &id
			out.Version = v.Version
		}
		sk.Components = append(sk.Components, out)
	}
	if !validBundleMode(req.DeployMode) {
		return nil, &bundleUserError{"deploy_mode 只许 systemd|docker"}
	}
	sk.DeployMode = req.DeployMode
	if len(req.DeployModes) > 0 {
		sk.DeployModes = map[string]string{}
		for k, m := range req.DeployModes {
			if !seen[k] {
				return nil, &bundleUserError{"deploy_modes 引用了组合外组件: " + k}
			}
			if !validBundleMode(m) || m == "" {
				return nil, &bundleUserError{"deploy_modes[" + k + "] 只许 systemd|docker"}
			}
			sk.DeployModes[k] = m
		}
	}
	hostSeen := map[int64]bool{}
	for _, hid := range req.HostIDs {
		if hostSeen[hid] {
			continue
		}
		hostSeen[hid] = true
		h, err := s.DB.GetHost(hid)
		if err != nil {
			return nil, err
		}
		if h == nil {
			return nil, &bundleUserError{"主机不在册（host_id=" + strconv.FormatInt(hid, 10) + "）"}
		}
		sk.HostIDs = append(sk.HostIDs, hid)
	}
	return sk, nil
}

// bundleOut 组合包出参：逐组件实查钉定版本现况（被删/未锁即列入 issues，下发前拦截）。
func (s *Server) bundleOut(t *model.DeployPlanTemplate, sk *bundleSkeleton) gin.H {
	plan := &model.OrderTargetPlan{DeployMode: sk.DeployMode, DeployModes: sk.DeployModes}
	comps := make([]gin.H, 0, len(sk.Components))
	issues := []string{}
	for _, bc := range sk.Components {
		row := gin.H{"component_key": bc.ComponentKey, "version_id": bc.VersionID, "version": bc.Version,
			"deploy_mode": deploy.ChannelFor(plan, bc.ComponentKey)}
		issue := ""
		comp, err := s.DB.GetComponentByKey(bc.ComponentKey)
		switch {
		case err != nil:
			issue = "组件读取失败: " + err.Error()
		case comp == nil:
			issue = "组件已不在册"
		case bc.VersionID != nil:
			v, verr := s.DB.GetVersionByID(comp.ID, *bc.VersionID)
			switch {
			case verr != nil:
				issue = "版本读取失败: " + verr.Error()
			case v == nil:
				issue = "钉定版本已不在版本库"
			case v.DigestPending != 0:
				issue = "钉定版本未锁定摘要"
			}
		}
		if issue != "" {
			row["issue"] = issue
			issues = append(issues, bc.ComponentKey+"："+issue)
		}
		comps = append(comps, row)
	}
	desc := ""
	if t.Description != nil {
		desc = *t.Description
	}
	modes := sk.DeployModes
	if modes == nil {
		modes = map[string]string{}
	}
	return gin.H{
		"id": t.ID, "name": t.Name, "version": t.Version, "description": desc,
		"components": comps, "deploy_mode": sk.DeployMode, "deploy_modes": modes,
		"host_ids": sk.HostIDs, "issues": issues,
		"created_by": t.CreatedBy, "created_at": t.CreatedAt, "updated_at": t.UpdatedAt,
	}
}

// loadBundle :id → 组合包（不存在或不是组合包 404）。
func (s *Server) loadBundle(c *gin.Context) (*model.DeployPlanTemplate, *bundleSkeleton, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "组合包 ID 非法", nil)
		return nil, nil, false
	}
	t, err := s.DB.GetDeployPlanTemplate(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return nil, nil, false
	}
	sk, ok := parseBundleSkeleton(t)
	if !ok {
		errBody(c, http.StatusNotFound, "not_found", "组合包不存在", nil)
		return nil, nil, false
	}
	return t, sk, true
}

// handleListBundles GET /api/component-bundles（每个名称取最高版本——ListDeployPlanTemplates 已按 name,version DESC 排序）。
func (s *Server) handleListBundles(c *gin.Context) {
	tpls, err := s.DB.ListDeployPlanTemplates("")
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	seen := map[string]bool{}
	data := []gin.H{}
	for i := range tpls {
		sk, ok := parseBundleSkeleton(&tpls[i])
		if !ok || seen[tpls[i].Name] {
			continue
		}
		seen[tpls[i].Name] = true
		data = append(data, s.bundleOut(&tpls[i], sk))
	}
	dataTime, _ := s.DB.TableDataTime("deploy_plan_templates")
	c.JSON(http.StatusOK, gin.H{"data": data, "total": len(data), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}

// handleGetBundle GET /api/component-bundles/:id。
func (s *Server) handleGetBundle(c *gin.Context) {
	t, sk, ok := s.loadBundle(c)
	if !ok {
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": s.bundleOut(t, sk), "generated_at": nowMs()})
}

// handleSaveBundle POST /api/component-bundles（admin/operator）。同名再存=新版本行。
func (s *Server) handleSaveBundle(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req bundleSaveRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	sk, err := s.normalizeBundle(&req)
	if err != nil {
		if ue, ok := err.(*bundleUserError); ok {
			errBody(c, http.StatusUnprocessableEntity, "invalid_bundle", ue.msg, nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 同名已有「非组合包」的部署方案模板：拒绝（版本号单调按名称递增，混用会串版本线）
	same, err := s.DB.ListDeployPlanTemplates(req.Name)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	for i := range same {
		if _, isBundle := parseBundleSkeleton(&same[i]); !isBundle {
			errBody(c, http.StatusConflict, "name_taken", "该名称已被其它部署方案模板占用: "+req.Name, nil)
			return
		}
	}
	raw, _ := json.Marshal(sk)
	skeleton := string(raw)
	enabled := 1
	var desc *string
	if d := strings.TrimSpace(req.Description); d != "" {
		desc = &d
	}
	t, err := s.DB.CreateDeployPlanTemplate(repo.DptWriteParams{
		Name: req.Name, PlanSkeleton: &skeleton, Enabled: &enabled, Description: desc,
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_bundle", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": s.bundleOut(t, sk), "generated_at": nowMs()})
}

// handleDeleteBundle DELETE /api/component-bundles/:id（删除该名称全部版本；逐行软删+审计）。
func (s *Server) handleDeleteBundle(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	t, _, ok := s.loadBundle(c)
	if !ok {
		return
	}
	rows, err := s.DB.ListDeployPlanTemplates(t.Name)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	deleted := []int64{}
	for i := range rows {
		if _, isBundle := parseBundleSkeleton(&rows[i]); !isBundle {
			continue
		}
		done, err := s.DB.DeleteDeployPlanTemplate(rows[i].ID, repo.AuditActor{ID: &u.ID, Name: u.Username})
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), gin.H{"deleted": deleted})
			return
		}
		if done {
			deleted = append(deleted, rows[i].ID)
		}
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"name": t.Name, "deleted_ids": deleted}, "generated_at": nowMs()})
}

// bundleTargets 预览/下发共用：读入参、主机兜底组合内主机集、组合现况闸（钉定版本被删/未锁即拦）。
func (s *Server) bundleTargets(c *gin.Context) (*model.DeployPlanTemplate, *bundleSkeleton, *bundleTargetRequest, bool) {
	t, sk, ok := s.loadBundle(c)
	if !ok {
		return nil, nil, nil, false
	}
	var req bundleTargetRequest
	if c.Request.Body != nil {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "读取请求体失败: "+err.Error(), nil)
			return nil, nil, nil, false
		}
		if len(bytes.TrimSpace(body)) > 0 {
			if err := json.Unmarshal(body, &req); err != nil {
				errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
				return nil, nil, nil, false
			}
		}
	}
	if len(req.HostIDs) == 0 {
		req.HostIDs = sk.HostIDs
	}
	if len(req.HostIDs) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "请选择目标主机（该组合未保存主机集）", nil)
		return nil, nil, nil, false
	}
	if out := s.bundleOut(t, sk); len(out["issues"].([]string)) > 0 {
		errBody(c, http.StatusUnprocessableEntity, "bundle_stale",
			"组合内容已失效："+strings.Join(out["issues"].([]string), "；")+"——请重新保存组合", gin.H{"issues": out["issues"]})
		return nil, nil, nil, false
	}
	return t, sk, &req, true
}

func bundleKeysAndVersions(sk *bundleSkeleton) ([]string, map[string]int64) {
	keys := make([]string, 0, len(sk.Components))
	versions := map[string]int64{}
	for _, bc := range sk.Components {
		keys = append(keys, bc.ComponentKey)
		if bc.VersionID != nil {
			versions[bc.ComponentKey] = *bc.VersionID
		}
	}
	return keys, versions
}

// forwardJSONBody 把请求体换成 payload 后交既有 handler 处理（同一 gin.Context：角色闸/响应格式原样）。
func forwardJSONBody(c *gin.Context, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(b))
	c.Request.ContentLength = int64(len(b))
	c.Request.Header.Set("Content-Type", "application/json")
	return nil
}

// handleBundlePreview POST /api/component-bundles/:id/preview → 既有计划预览接口。
func (s *Server) handleBundlePreview(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	_, sk, req, ok := s.bundleTargets(c)
	if !ok {
		return
	}
	keys, versions := bundleKeysAndVersions(sk)
	if err := forwardJSONBody(c, deployPlanPreviewRequest{
		ComponentKeys: keys, Versions: versions, HostIDs: req.HostIDs,
		DeployMode: sk.DeployMode, DeployModes: sk.DeployModes,
	}); err != nil {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	s.handleDeployPlanPreview(c)
}

// bundleCaptureWriter 旁路记录转交 handler 的响应体（取订单号写组合下发审计；响应原样透传）。
type bundleCaptureWriter struct {
	gin.ResponseWriter
	buf bytes.Buffer
}

func (w *bundleCaptureWriter) Write(b []byte) (int, error) {
	w.buf.Write(b)
	return w.ResponseWriter.Write(b)
}

func (w *bundleCaptureWriter) WriteString(str string) (int, error) {
	w.buf.WriteString(str)
	return w.ResponseWriter.WriteString(str)
}

// handleBundleDispatch POST /api/component-bundles/:id/dispatch → 既有建单接口（order_type=install）。
func (s *Server) handleBundleDispatch(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	if s.Deploy == nil {
		errBody(c, http.StatusServiceUnavailable, "engine_unavailable", "部署引擎未装配（一键下发不可用）", nil)
		return
	}
	t, sk, req, ok := s.bundleTargets(c)
	if !ok {
		return
	}
	keys, versions := bundleKeysAndVersions(sk)
	if err := forwardJSONBody(c, createOrderRequest{
		ComponentKeys: keys, Versions: versions, HostIDs: req.HostIDs,
		OrderType: model.OrderTypeInstall, ExecMode: req.ExecMode,
		DeployMode: sk.DeployMode, DeployModes: sk.DeployModes, Artifacts: req.Artifacts,
	}); err != nil {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	orig := c.Writer
	cw := &bundleCaptureWriter{ResponseWriter: orig}
	c.Writer = cw
	s.handleCreateOrder(c)
	c.Writer = orig
	status := cw.Status()
	if status != http.StatusCreated && status != http.StatusOK {
		return // 建单链拒绝（422/409/400…）原样回给前端，不另写组合审计
	}
	var resp struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
		Replay bool `json:"idempotent_replay"`
	}
	if json.Unmarshal(cw.buf.Bytes(), &resp) != nil || resp.Data.ID == 0 {
		return
	}
	detail, _ := json.Marshal(map[string]any{
		"bundle_id": t.ID, "bundle_name": t.Name, "bundle_version": t.Version,
		"order_id": resp.Data.ID, "idempotent_replay": resp.Replay,
		"host_ids": req.HostIDs, "exec_mode": req.ExecMode,
	})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: auditActionBundleDispatch,
		TargetType: model.AuditTargetJobTemplate, TargetID: strconv.FormatInt(t.ID, 10), Detail: detail,
	})
}

// deploy_plan_templates.go —— 部署方案模板登记 API（A3 点亮，0018 迁移转正；B23 版本先行/014.1 作业模板扩展）：
// 方案模板 CRUD（版本单调递增）+ 变量账 job_template 联动的引用对象侧。
// **计划生成/骨架展开/step 执行一行禁实现**（014.1：归 WP-02 计划生成、WP-04 执行面、B23 二期）；
// 凭据明文禁入方案模板——变量一律 credential_id 引用挂 template_variables（scope=target/ref_kind=job_template）。
package api

import (
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func dptOut(t *model.DeployPlanTemplate) gin.H {
	return gin.H{
		"id": t.ID, "name": t.Name, "plan_skeleton": t.PlanSkeleton, "step_manifest": t.StepManifest,
		"version": t.Version, "enabled": t.Enabled == 1, "description": t.Description,
		"created_by": t.CreatedBy, "created_at": t.CreatedAt, "updated_at": t.UpdatedAt,
		"cluster_spec": t.ClusterSpec, // 集群档位（M-03 缺口批，0019）：空=非集群模板
		"note": "登记账（B23 版本先行）；计划生成/骨架展开随 WP-02/WP-04 启用；变量集挂 template_variables scope=target ref_kind=job_template",
	}
}

// handleListDeployPlanTemplates GET /api/deploy-plan-templates?name=
func (s *Server) handleListDeployPlanTemplates(c *gin.Context) {
	tpls, err := s.DB.ListDeployPlanTemplates(c.Query("name"))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("deploy_plan_templates")
	data := make([]gin.H, 0, len(tpls))
	for i := range tpls {
		data = append(data, dptOut(&tpls[i]))
	}
	c.JSON(http.StatusOK, gin.H{
		"data": data, "total": len(data),
		"generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "同名方案模板多版本共存在账（B23 版本字段先行，版本单调递增）；禁另立 job_templates 新表族（014.1）",
	})
}

type dptWriteRequest struct {
	Name         string  `json:"name"`
	PlanSkeleton *string `json:"plan_skeleton"`
	StepManifest *string `json:"step_manifest"`
	Enabled      *int    `json:"enabled"`
	Description  *string `json:"description"`
	// ClusterSpec 集群档位（M-03 缺口批 ①）：JSON 形参数与拓扑（节点/分片/副本/角色）；
	// repo 层登记闸归一校验（凭据零入模板），空=非集群模板。
	ClusterSpec *string `json:"cluster_spec"`
}

func (s *Server) handleCreateDeployPlanTemplate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req dptWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	t, err := s.DB.CreateDeployPlanTemplate(repo.DptWriteParams{
		Name: req.Name, PlanSkeleton: req.PlanSkeleton, StepManifest: req.StepManifest,
		Enabled: req.Enabled, Description: req.Description, ClusterSpec: req.ClusterSpec,
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_template", err.Error(), nil)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": dptOut(t), "generated_at": nowMs(),
		"note": "凭据明文禁入方案模板（SPEC B23）；变量集挂 template_variables（scope=target ref_kind=job_template，credential_id 只存引用）"})
}

func (s *Server) handleUpdateDeployPlanTemplate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "方案模板 ID 非法", nil)
		return
	}
	var req dptWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	t, err := s.DB.UpdateDeployPlanTemplate(id, repo.DptWriteParams{
		Name: req.Name, PlanSkeleton: req.PlanSkeleton, StepManifest: req.StepManifest,
		Enabled: req.Enabled, Description: req.Description, ClusterSpec: req.ClusterSpec,
	}, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_template", err.Error(), nil)
		return
	}
	if t == nil {
		errBody(c, http.StatusNotFound, "not_found", "方案模板不存在", nil)
		return
	}
	dataTime, _ := s.DB.TableDataTime("deploy_plan_templates")
	c.JSON(http.StatusOK, gin.H{"data": dptOut(t), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime),
		"note": "改版=落新版本行（B23 版本字段先行，版本单调递增，旧行保留可回查）"})
}

func (s *Server) handleDeleteDeployPlanTemplate(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "方案模板 ID 非法", nil)
		return
	}
	ok2, err := s.DB.DeleteDeployPlanTemplate(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if !ok2 {
		errBody(c, http.StatusNotFound, "not_found", "方案模板不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"deleted": true, "id": id}, "generated_at": nowMs(),
		"note": "软删（deleted_at 置位，登记行可回查）；变量账 job_template 软引用不级联（写入侧校验自然显形）"})
}

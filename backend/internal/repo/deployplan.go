// deployplan.go —— 部署方案模板登记写路径（A3 点亮，0018 迁移转正）：
// deploy_plan_templates CRUD（B23 版本字段先行：同名版本单调递增；软删可回查）+ 登记闸
// （plan_skeleton/step_manifest 须 JSON 形；step_manifest 步骤 action 六值白名单——§13.4 同纪律，
// 禁自由 shell 文本）。**计划生成/骨架展开一行禁实现**（014.1：归 WP-02 计划生成、WP-04 执行面、B23 二期）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// DptWriteParams 方案模板建档/改版入参（name 必填；JSON 形与 action 六值闸在 repo 层为权威闸，API 层预检 400）。
type DptWriteParams struct {
	Name         string
	PlanSkeleton *string
	StepManifest *string
	Enabled      *int
	Description  *string
	// ClusterSpec 集群档位（M-03 缺口批，0019 迁移）：nil/空=非集群档位（既有单机口径零回归）；
	// 非空时 repo 层为权威闸（JSON 形 + 档位结构校验 + 扩容标注定版文本归一）。
	ClusterSpec *string
}

const dptCols = `id,name,plan_skeleton,step_manifest,version,enabled,description,created_by,created_at,updated_at,cluster_spec`

func scanDpt(scan func(...any) error) (*model.DeployPlanTemplate, error) {
	var t model.DeployPlanTemplate
	var skeleton, manifest, descr sql.NullString
	var clusterSpec sql.NullString
	var enabled int
	err := scan(&t.ID, &t.Name, &skeleton, &manifest, &t.Version, &enabled, &descr, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt, &clusterSpec)
	if err != nil {
		return nil, err
	}
	t.Enabled = enabled
	if skeleton.Valid {
		t.PlanSkeleton = &skeleton.String
	}
	if manifest.Valid {
		t.StepManifest = &manifest.String
	}
	if descr.Valid {
		t.Description = &descr.String
	}
	if clusterSpec.Valid {
		t.ClusterSpec = &clusterSpec.String
	}
	return &t, nil
}

// normalizeClusterSpec 集群档位登记闸（M-03 ①；空值放行=非集群模板）：
// JSON 形 → 档位结构校验（model.ClusterSpec.Validate）→ ④扩容标注归一定版文本（禁自定义改写，
// 口径统一）→ 重序列化落库（存归一形）。凭据零入模板（节点只挂 host_id——结构校验只收 host_id/roles）。
func normalizeClusterSpec(spec *string) (*string, error) {
	if spec == nil || *spec == "" {
		return spec, nil
	}
	parsed, err := model.ClusterSpecOf(spec)
	if err != nil {
		return nil, err
	}
	parsed.ScaleNote = model.ClusterScaleAnnotation
	out := string(mustJSON(parsed))
	return &out, nil
}

// validateDptManifests 登记闸（014.1 口径）：骨架/编排须 JSON 形；step_manifest 若含步骤数组，
// 每步 action 只许六值白名单（复用 Agent 订单 model.LegalStepAction——同一套原语纪律），禁自由 shell 文本。
// 步骤参数的字段级 schema 校验（path/unit/argv 等）归消费面（WP-02/WP-04），登记层不越界。
func validateDptManifests(planSkeleton, stepManifest *string) error {
	if planSkeleton != nil && *planSkeleton != "" && !json.Valid([]byte(*planSkeleton)) {
		return fmt.Errorf("plan_skeleton 须为合法 JSON（组件×版本×目标选择器的计划骨架；014.1 扩展字段口径）")
	}
	if stepManifest == nil || *stepManifest == "" {
		return nil
	}
	if !json.Valid([]byte(*stepManifest)) {
		return fmt.Errorf("step_manifest 须为合法 JSON（步骤编排；禁自由 shell 文本——§13.4 同纪律）")
	}
	var steps []any
	raw := []byte(*stepManifest)
	var asArray []any
	var asObject struct {
		Steps []any `json:"steps"`
	}
	switch {
	case json.Unmarshal(raw, &asArray) == nil:
		steps = asArray
	case json.Unmarshal(raw, &asObject) == nil && asObject.Steps != nil:
		steps = asObject.Steps
	default:
		return fmt.Errorf("step_manifest 须为步骤数组或含 steps 数组的对象（§13.4 步骤序列口径）")
	}
	for i, s := range steps {
		m, ok := s.(map[string]any)
		if !ok {
			return fmt.Errorf("step_manifest 步骤 steps[%d] 须为结构化对象（禁自由文本）", i)
		}
		action, _ := m["action"].(string)
		if !model.LegalStepAction(action) {
			return fmt.Errorf("step_manifest 步骤 steps[%d].action=%q 越界：只许六值 write_file|service_action|run_validate|http_probe|sleep|capture_hash（§13.4，禁自由脚本/自由 shell）", i, action)
		}
	}
	return nil
}

// CreateDeployPlanTemplate 建档（同名首版 version=1，同名再建版本单调递增——B23 版本字段先行；全库写与审计同事务）。
func (d *DB) CreateDeployPlanTemplate(p DptWriteParams, actor AuditActor) (*model.DeployPlanTemplate, error) {
	if p.Name == "" {
		return nil, fmt.Errorf("name 必填")
	}
	if err := validateDptManifests(p.PlanSkeleton, p.StepManifest); err != nil {
		return nil, err
	}
	clusterSpec, err := normalizeClusterSpec(p.ClusterSpec)
	if err != nil {
		return nil, err
	}
	var id int64
	err = d.Write(func(tx *sql.Tx) error {
		var maxVer sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(version) FROM deploy_plan_templates WHERE name=? AND deleted_at IS NULL`, p.Name).Scan(&maxVer); err != nil {
			return err
		}
		ver := int64(1)
		if maxVer.Valid && maxVer.Int64 > 0 {
			ver = maxVer.Int64 + 1
		}
		ts := now()
		var actorID any
		if actor.ID != nil {
			actorID = *actor.ID
		}
		res, err := tx.Exec(`INSERT INTO deploy_plan_templates(name,plan_skeleton,step_manifest,version,enabled,description,created_by,created_at,updated_at,cluster_spec)
		    VALUES(?,?,?,?,?,?,?,?,?,?)`,
			p.Name, p.PlanSkeleton, p.StepManifest, ver, enabledOr(p.Enabled), p.Description, actorID, ts, ts, clusterSpec)
		if err != nil {
			return fmt.Errorf("建方案模板 %s: %w", p.Name, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": p.Name, "version": ver,
			"note": "部署方案模板登记（B23 版本先行/014.1 作业模板；凭据明文禁入方案模板——变量一律 credential_id 引用挂变量账）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionJobTemplateCreate,
			TargetType: model.AuditTargetJobTemplate, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	if err != nil {
		return nil, err
	}
	return d.GetDeployPlanTemplate(id)
}

// UpdateDeployPlanTemplate 改版（版本单调递增：更新落新版本行，旧行保留可回查；enabled 允许只翻位）。
func (d *DB) UpdateDeployPlanTemplate(id int64, p DptWriteParams, actor AuditActor) (*model.DeployPlanTemplate, error) {
	old, err := d.GetDeployPlanTemplate(id)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, nil
	}
	np := DptWriteParams{Name: old.Name, PlanSkeleton: old.PlanSkeleton, StepManifest: old.StepManifest,
		Description: old.Description, ClusterSpec: old.ClusterSpec}
	if p.Name != "" {
		np.Name = p.Name
	}
	if p.PlanSkeleton != nil {
		np.PlanSkeleton = p.PlanSkeleton
	}
	if p.StepManifest != nil {
		np.StepManifest = p.StepManifest
	}
	if p.ClusterSpec != nil {
		np.ClusterSpec = p.ClusterSpec
	}
	if err := validateDptManifests(np.PlanSkeleton, np.StepManifest); err != nil {
		return nil, err
	}
	normSpec, err := normalizeClusterSpec(np.ClusterSpec)
	if err != nil {
		return nil, err
	}
	np.ClusterSpec = normSpec
	if p.Description != nil {
		np.Description = p.Description
	}
	// enabled 缺省承旧值（与姊妹表 UpdateTemplate「缺省落 0」刻意不同：翻位只显式给 enabled 时生效，
	// 防只改 description 的改版把 enabled 静默归零；差异点如实注记）。
	if p.Enabled != nil {
		np.Enabled = p.Enabled
	} else {
		np.Enabled = &old.Enabled
	}
	newID := int64(0)
	err = d.Write(func(tx *sql.Tx) error {
		var maxVer sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(version) FROM deploy_plan_templates WHERE name=? AND deleted_at IS NULL`, np.Name).Scan(&maxVer); err != nil {
			return err
		}
		ver := old.Version + 1
		if maxVer.Valid && maxVer.Int64 >= ver {
			ver = maxVer.Int64 + 1
		}
		var actorID any
		if actor.ID != nil {
			actorID = *actor.ID
		}
		res, err := tx.Exec(`INSERT INTO deploy_plan_templates(name,plan_skeleton,step_manifest,version,enabled,description,created_by,created_at,updated_at,cluster_spec)
		    VALUES(?,?,?,?,?,?,?,?,?,?)`,
			np.Name, np.PlanSkeleton, np.StepManifest, ver, enabledOr(np.Enabled), np.Description, actorID, now(), now(), np.ClusterSpec)
		if err != nil {
			return fmt.Errorf("落新版本方案模板 %s v%d: %w", np.Name, ver, err)
		}
		if newID, err = res.LastInsertId(); err != nil {
			return err
		}
		diff := map[string]any{"version": map[string]any{"from": old.Version, "to": ver}}
		if old.Name != np.Name {
			diff["name"] = map[string]any{"from": old.Name, "to": np.Name}
		}
		if old.StepManifest != nil && np.StepManifest != nil && *old.StepManifest != *np.StepManifest {
			diff["step_manifest"] = map[string]any{"changed": true, "note": "步骤编排变更（结构化字段，action 六值闸已过）"}
		}
		if old.ClusterSpec != nil && np.ClusterSpec != nil && *old.ClusterSpec != *np.ClusterSpec {
			diff["cluster_spec"] = map[string]any{"changed": true, "note": "集群档位变更（分片/副本/节点拓扑；扩容标注定版文本随档归一）"}
		}
		if old.Enabled != enabledOr(np.Enabled) {
			diff["enabled"] = map[string]any{"from": old.Enabled, "to": enabledOr(np.Enabled)}
		}
		detail, _ := json.Marshal(map[string]any{"from_id": old.ID, "to_id": newID, "fields": diff,
			"note": "改版=新版本行（B23 版本字段先行，旧行保留）；计划生成禁实现（014.1）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionJobTemplateUpdate,
			TargetType: model.AuditTargetJobTemplate, TargetID: fmt.Sprintf("%d", newID),
			Detail: detail, DiffSummary: mustJSON(diff),
		})
	})
	if err != nil {
		return nil, err
	}
	return d.GetDeployPlanTemplate(newID)
}

// DeleteDeployPlanTemplate 软删（deleted_at 置位；登记行可回查；变量账引用不作级联——软引用无 FK，引用方下次校验自然显形）。
func (d *DB) DeleteDeployPlanTemplate(id int64, actor AuditActor) (bool, error) {
	old, err := d.GetDeployPlanTemplate(id)
	if err != nil {
		return false, err
	}
	if old == nil {
		return false, nil
	}
	err = d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE deploy_plan_templates SET deleted_at=? WHERE id=? AND deleted_at IS NULL`, now(), id); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": old.Name, "version": old.Version,
			"note": "软删（变量账 job_template 软引用不级联——0004 DDL 禁改动，引用校验在写入侧）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionJobTemplateDelete,
			TargetType: model.AuditTargetJobTemplate, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return err == nil, err
}

// GetDeployPlanTemplate 单方案模板（非删除行）。
func (d *DB) GetDeployPlanTemplate(id int64) (*model.DeployPlanTemplate, error) {
	row := d.QueryRow(`SELECT `+dptCols+` FROM deploy_plan_templates WHERE id=? AND deleted_at IS NULL`, id)
	t, err := scanDpt(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ListDeployPlanTemplates 方案模板清单（name 过滤；同名多版本共存在账，name asc + version desc）。
func (d *DB) ListDeployPlanTemplates(name string) ([]model.DeployPlanTemplate, error) {
	q := `SELECT ` + dptCols + ` FROM deploy_plan_templates WHERE deleted_at IS NULL`
	args := []any{}
	if name != "" {
		q += ` AND name=?`
		args = append(args, name)
	}
	q += ` ORDER BY name, version DESC`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.DeployPlanTemplate{}
	for rows.Next() {
		t, err := scanDpt(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

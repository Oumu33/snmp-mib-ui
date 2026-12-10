// devcfg.go —— 设备配置模板资产写路径（T15，变更 014.2/014.3）：
// 只落表结构 + 模板资产 CRUD + 变量账 CRUD；**渲染/推送一行禁实现**（014.2 禁令——本文件无 text/template 任何引用）。
// kind 五类封顶、engine 单值、版本单调递增、is_secret 键掩码纪律在本层与 API 层共同强制。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// TplWriteParams 模板建档/改版入参（kind/engine 合法性在 repo 层为权威闸，API 层预检 400）。
type TplWriteParams struct {
	Name             string
	Kind             string
	Vendor           *string
	ApplicableModels *string
	Body             string
	Engine           string
	Enabled          *int
	Description      *string
}

func validTplKind(k string) bool {
	for _, v := range model.TplKinds {
		if k == v {
			return true
		}
	}
	return false
}

const tplCols = `id,name,kind,vendor,applicable_models,body,engine,version,enabled,description,created_by,created_at,updated_at`

func scanTpl(scan func(...any) error) (*model.DeviceConfigTemplate, error) {
	var t model.DeviceConfigTemplate
	var vendor, models, descr sql.NullString
	var enabled int
	err := scan(&t.ID, &t.Name, &t.Kind, &vendor, &models, &t.Body, &t.Engine, &t.Version, &enabled, &descr, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt)
	if err != nil {
		return nil, err
	}
	t.Enabled = enabled
	if vendor.Valid {
		t.Vendor = &vendor.String
	}
	if models.Valid {
		t.ApplicableModels = &models.String
	}
	if descr.Valid {
		t.Description = &descr.String
	}
	return &t, nil
}

// CreateTemplate 建档（同名首版 version=1，同名再建版本单调递增；全库写与审计同事务）。
func (d *DB) CreateTemplate(p TplWriteParams, actor AuditActor) (*model.DeviceConfigTemplate, error) {
	if p.Name == "" || p.Body == "" {
		return nil, fmt.Errorf("name 与 body 必填")
	}
	if !validTplKind(p.Kind) {
		return nil, fmt.Errorf("kind 只许五类封顶（snmp_enable|trap_target|syslog|ntp|mgmt_network），禁自由类别——014.2 片段级封顶")
	}
	if p.Engine == "" {
		p.Engine = model.TplEngineGoTextTemplate
	}
	if p.Engine != model.TplEngineGoTextTemplate {
		return nil, fmt.Errorf("engine 一期只许 go_text_template（禁自由脚本引擎）")
	}
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		var maxVer sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(version) FROM device_config_templates WHERE name=? AND deleted_at IS NULL`, p.Name).Scan(&maxVer); err != nil {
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
		res, err := tx.Exec(`INSERT INTO device_config_templates(name,kind,vendor,applicable_models,body,engine,version,enabled,description,created_by,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			p.Name, p.Kind, p.Vendor, p.ApplicableModels, p.Body, p.Engine, ver, enabledOr(p.Enabled), p.Description, actorID, ts, ts)
		if err != nil {
			return fmt.Errorf("建模板 %s: %w", p.Name, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": p.Name, "kind": p.Kind, "version": ver, "engine": p.Engine,
			"note": "模板资产登记（014.2）：一期只登记不渲染，渲染管线随 WP-11"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionTemplateCreate,
			TargetType: model.AuditTargetDeviceConfigTemplate, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	if err != nil {
		return nil, err
	}
	return d.GetTemplate(id)
}

// UpdateTemplate 改版（版本单调递增：更新落新版本行，旧行保留可回查；enabled 允许只翻位）。
func (d *DB) UpdateTemplate(id int64, p TplWriteParams, actor AuditActor) (*model.DeviceConfigTemplate, error) {
	old, err := d.GetTemplate(id)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, nil
	}
	np := TplWriteParams{Name: old.Name, Kind: old.Kind, Vendor: old.Vendor, ApplicableModels: old.ApplicableModels,
		Body: old.Body, Engine: old.Engine, Description: old.Description}
	if p.Name != "" {
		np.Name = p.Name
	}
	if p.Kind != "" {
		np.Kind = p.Kind
	}
	if !validTplKind(np.Kind) {
		return nil, fmt.Errorf("kind 只许五类封顶（snmp_enable|trap_target|syslog|ntp|mgmt_network）")
	}
	if p.Body != "" {
		np.Body = p.Body
	}
	if p.Engine != "" {
		np.Engine = p.Engine
	}
	if np.Engine != model.TplEngineGoTextTemplate {
		return nil, fmt.Errorf("engine 一期只许 go_text_template（禁自由脚本引擎）")
	}
	if p.Vendor != nil {
		np.Vendor = p.Vendor
	}
	if p.ApplicableModels != nil {
		np.ApplicableModels = p.ApplicableModels
	}
	if p.Description != nil {
		np.Description = p.Description
	}
	if p.Enabled != nil {
		np.Enabled = p.Enabled
	}
	newID := int64(0)
	err = d.Write(func(tx *sql.Tx) error {
		var maxVer sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(version) FROM device_config_templates WHERE name=? AND deleted_at IS NULL`, np.Name).Scan(&maxVer); err != nil {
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
		res, err := tx.Exec(`INSERT INTO device_config_templates(name,kind,vendor,applicable_models,body,engine,version,enabled,description,created_by,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
			np.Name, np.Kind, np.Vendor, np.ApplicableModels, np.Body, np.Engine, ver, enabledOr(np.Enabled), np.Description, actorID, now(), now())
		if err != nil {
			return fmt.Errorf("落新版本模板 %s v%d: %w", np.Name, ver, err)
		}
		if newID, err = res.LastInsertId(); err != nil {
			return err
		}
		diff := map[string]any{"version": map[string]any{"from": old.Version, "to": ver}}
		if old.Body != np.Body {
			diff["body"] = map[string]any{"changed": true, "note": "模板正文变更（摘要级，正文全文不进审计防泄密）"}
		}
		if old.Kind != np.Kind {
			diff["kind"] = map[string]any{"from": old.Kind, "to": np.Kind}
		}
		if old.Enabled != enabledOr(np.Enabled) {
			diff["enabled"] = map[string]any{"from": old.Enabled, "to": enabledOr(np.Enabled)}
		}
		detail, _ := json.Marshal(map[string]any{"from_id": old.ID, "to_id": newID, "fields": diff,
			"note": "改版=新版本行（版本单调递增，旧行保留）；渲染禁实现（014.2）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionTemplateUpdate,
			TargetType: model.AuditTargetDeviceConfigTemplate, TargetID: fmt.Sprintf("%d", newID),
			Detail: detail, DiffSummary: mustJSON(diff),
		})
	})
	if err != nil {
		return nil, err
	}
	return d.GetTemplate(newID)
}

func enabledOr(p *int) int {
	if p == nil {
		return 0 // enabled 默认 0（014.2；enabled 只改登记状态不触发任何渲染）
	}
	if *p != 0 {
		return 1
	}
	return 0
}

// DeleteTemplate 软删（deleted_at 置位；登记行可回查）。
func (d *DB) DeleteTemplate(id int64, actor AuditActor) (bool, error) {
	old, err := d.GetTemplate(id)
	if err != nil {
		return false, err
	}
	if old == nil {
		return false, nil
	}
	err = d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE device_config_templates SET deleted_at=? WHERE id=? AND deleted_at IS NULL`, now(), id); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": old.Name, "kind": old.Kind, "version": old.Version})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionTemplateDelete,
			TargetType: model.AuditTargetDeviceConfigTemplate, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return err == nil, err
}

// GetTemplate 单模板（非删除行）。
func (d *DB) GetTemplate(id int64) (*model.DeviceConfigTemplate, error) {
	row := d.QueryRow(`SELECT `+tplCols+` FROM device_config_templates WHERE id=? AND deleted_at IS NULL`, id)
	t, err := scanTpl(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return t, nil
}

// ListTemplates 模板清单（kind/vendor 过滤；同名多版本共存在账，name asc + version desc）。
func (d *DB) ListTemplates(kind, vendor string) ([]model.DeviceConfigTemplate, error) {
	q := `SELECT ` + tplCols + ` FROM device_config_templates WHERE deleted_at IS NULL`
	args := []any{}
	if kind != "" {
		q += ` AND kind=?`
		args = append(args, kind)
	}
	if vendor != "" {
		q += ` AND (vendor=? OR vendor IS NULL)`
		args = append(args, vendor)
	}
	q += ` ORDER BY name, version DESC`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.DeviceConfigTemplate{}
	for rows.Next() {
		t, err := scanTpl(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ---- 模板变量（014.1 变量集 + 014.2 四级作用域一本账）----

// VarWriteParams 变量写入入参（scope/ref_kind/ref_id 配对合法性为权威闸）。
type VarWriteParams struct {
	Scope        string
	RefKind      *string
	RefID        *int64
	VarKey       string
	VarValue     *string
	CredentialID *int64
	IsSecret     *int
	Description  *string
}

// refKindForScope 作用域→引用类型配对（DDL 注释：ref_kind=group|host|device|job_template|device_config_template）。
func refKindForScope(scope, refKind string) (string, error) {
	switch scope {
	case model.TplScopeGlobal:
		if refKind != "" {
			return "", fmt.Errorf("scope=global 不许带 ref_kind（全局变量无引用对象）")
		}
		return "", nil
	case model.TplScopeGroup:
		if refKind != "group" {
			return "", fmt.Errorf("scope=group 的 ref_kind 只许 group")
		}
		return "group", nil
	case model.TplScopeHost:
		if refKind != "host" {
			return "", fmt.Errorf("scope=host 的 ref_kind 只许 host")
		}
		return "host", nil
	case model.TplScopeDevice:
		if refKind != "device" {
			return "", fmt.Errorf("scope=device 的 ref_kind 只许 device")
		}
		return "device", nil
	case model.TplScopeTarget:
		if refKind != "job_template" && refKind != "device_config_template" {
			return "", fmt.Errorf("scope=target 的 ref_kind 只许 job_template|device_config_template")
		}
		return refKind, nil
	default:
		return "", fmt.Errorf("scope 只许 global|group|host|device|target（014.2 四级作用域；host/device 同层两值）")
	}
}

// varKeyDupCheck 变量键唯一性显式校验（DDL 的部分唯一索引对 NULL ref_kind 不去重——SQLite UNIQUE 将 NULL
// 视为互异；0004 DDL 为 014.3 原文禁改动，故全局作用域的键唯一在本层显式强制，UNIQUE 索引作非空作用域兜底）。
func varKeyDupCheck(tx *sql.Tx, scope, refKind string, refID int64, varKey string, excludeID int64) error {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM template_variables
	    WHERE scope=? AND var_key=? AND ref_id=? AND deleted_at IS NULL
	      AND ((ref_kind IS NULL AND ?='') OR ref_kind=?) AND id<>?`,
		scope, varKey, refID, refKind, refKind, excludeID).Scan(&n)
	if err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("变量键已存在（scope=%s ref_kind=%s ref_id=%d var_key=%s 活跃行唯一）", scope, refKind, refID, varKey)
	}
	return nil
}

func (d *DB) validateVarRef(tx *sql.Tx, scope, refKind string, refID int64, credentialID *int64) error {
	if credentialID != nil {
		var status string
		err := tx.QueryRow(`SELECT status FROM credentials WHERE id=?`, *credentialID).Scan(&status)
		if err == sql.ErrNoRows {
			return fmt.Errorf("凭据档案 %d 不存在（凭据只按引用，422 invalid_reference）", *credentialID)
		}
		if err != nil {
			return err
		}
		if status != model.CredentialStatusActive {
			return fmt.Errorf("凭据档案 %d 已吊销（不可引用）", *credentialID)
		}
	}
	switch scope {
	case model.TplScopeGlobal:
		return nil
	case model.TplScopeGroup:
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM device_groups WHERE id=?`, refID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("分组 %d 不存在（422 invalid_reference）", refID)
		}
	case model.TplScopeHost:
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM hosts WHERE id=? AND deleted_at IS NULL`, refID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("主机 %d 不存在或已退役（422 invalid_reference）", refID)
		}
	case model.TplScopeDevice:
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM devices WHERE id=? AND deleted_at IS NULL`, refID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("设备 %d 不存在（422 invalid_reference）", refID)
		}
	case model.TplScopeTarget:
		switch refKind {
		case "device_config_template":
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM device_config_templates WHERE id=? AND deleted_at IS NULL`, refID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("模板 %d 不存在（422 invalid_reference）", refID)
			}
		case "job_template":
			// A3 点亮（0018 迁移转正）：deploy_plan_templates 表已启用，软引用实查存在性（原「表未启用」硬封移除）。
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM deploy_plan_templates WHERE id=? AND deleted_at IS NULL`, refID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("作业模板 %d 不存在（422 invalid_reference；引用 deploy_plan_templates，软引用无 FK——写入侧实查）", refID)
			}
		}
	}
	return nil
}

// CreateVariable 建变量（同键唯一：(scope,ref_kind,ref_id,var_key) 活跃行去重；
// 凭据按引用：credential_id 与 var_value 互斥——凭据值禁入 var_value，真实值通道层回填）。
func (d *DB) CreateVariable(p VarWriteParams, actor AuditActor) (*model.TemplateVariable, error) {
	if p.VarKey == "" {
		return nil, fmt.Errorf("var_key 必填")
	}
	refKind, err := refKindForScope(p.Scope, deref(p.RefKind))
	if err != nil {
		return nil, err
	}
	refID := int64(0)
	if p.RefID != nil {
		refID = *p.RefID
	}
	if p.Scope != model.TplScopeGlobal && refID <= 0 {
		return nil, fmt.Errorf("scope=%s 必须带 ref_id（>0）", p.Scope)
	}
	if p.CredentialID != nil && p.VarValue != nil && *p.VarValue != "" {
		return nil, fmt.Errorf("credential_id 与 var_value 互斥：凭据只按引用取值，凭据值禁入 var_value（014.2 通道层回填口径）")
	}
	var id int64
	err = d.Write(func(tx *sql.Tx) error {
		if err := d.validateVarRef(tx, p.Scope, refKind, refID, p.CredentialID); err != nil {
			return err
		}
		if err := varKeyDupCheck(tx, p.Scope, refKind, refID, p.VarKey, 0); err != nil {
			return err
		}
		var actorID any
		if actor.ID != nil {
			actorID = *actor.ID
		}
		var rk any
		if refKind != "" {
			rk = refKind
		}
		var vv any
		if p.VarValue != nil {
			vv = *p.VarValue
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO template_variables(scope,ref_kind,ref_id,var_key,var_value,credential_id,is_secret,description,created_by,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
			p.Scope, rk, refID, p.VarKey, vv, p.CredentialID, secretOr(p.IsSecret), p.Description, actorID, ts, ts)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return fmt.Errorf("变量键已存在（scope=%s ref_kind=%s ref_id=%d var_key=%s 活跃行唯一）", p.Scope, refKind, refID, p.VarKey)
			}
			return fmt.Errorf("建变量 %s: %w", p.VarKey, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"scope": p.Scope, "ref_kind": refKind, "ref_id": refID,
			"var_key": p.VarKey, "is_secret": secretOr(p.IsSecret), "credential_id": p.CredentialID,
			"var_value": maskedVarValue(p.IsSecret, p.VarValue),
			"note":      "变量登记（014.1/014.2）：is_secret 键审计一律掩码；解析优先级 target>host/device>group>global 只落数据口径，渲染禁实现"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionVariableCreate,
			TargetType: model.AuditTargetVariableSet, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	if err != nil {
		return nil, err
	}
	return d.GetVariable(id)
}

// UpdateVariable 改变量（原行就地更新；is_secret/凭据引用可改；审计掩码口径同建档）。
func (d *DB) UpdateVariable(id int64, p VarWriteParams, actor AuditActor) (*model.TemplateVariable, error) {
	old, err := d.GetVariable(id)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, nil
	}
	np := VarWriteParams{Scope: old.Scope, VarKey: old.VarKey, RefID: &old.RefID,
		VarValue: old.VarValue, CredentialID: old.CredentialID, IsSecret: &old.IsSecret, Description: old.Description,
		RefKind: old.RefKind}
	if p.Scope != "" {
		np.Scope = p.Scope
	}
	if p.RefKind != nil {
		np.RefKind = p.RefKind
	}
	if p.RefID != nil {
		np.RefID = p.RefID
	}
	if p.VarKey != "" {
		np.VarKey = p.VarKey
	}
	if p.VarValue != nil {
		np.VarValue = p.VarValue
	}
	if p.CredentialID != nil {
		np.CredentialID = p.CredentialID
	}
	if p.IsSecret != nil {
		np.IsSecret = p.IsSecret
	}
	if p.Description != nil {
		np.Description = p.Description
	}
	refKind, err := refKindForScope(np.Scope, deref(np.RefKind))
	if err != nil {
		return nil, err
	}
	if np.CredentialID != nil && np.VarValue != nil && *np.VarValue != "" {
		return nil, fmt.Errorf("credential_id 与 var_value 互斥：凭据只按引用取值，凭据值禁入 var_value（014.2 通道层回填口径）")
	}
	err = d.Write(func(tx *sql.Tx) error {
		if err := d.validateVarRef(tx, np.Scope, refKind, *np.RefID, np.CredentialID); err != nil {
			return err
		}
		if err := varKeyDupCheck(tx, np.Scope, refKind, *np.RefID, np.VarKey, id); err != nil {
			return err
		}
		var rk any
		if refKind != "" {
			rk = refKind
		}
		var vv any
		if np.VarValue != nil {
			vv = *np.VarValue
		}
		res, err := tx.Exec(`UPDATE template_variables SET scope=?,ref_kind=?,ref_id=?,var_key=?,var_value=?,credential_id=?,is_secret=?,description=?,updated_at=?
		    WHERE id=? AND deleted_at IS NULL`,
			np.Scope, rk, *np.RefID, np.VarKey, vv, np.CredentialID, secretOr(np.IsSecret), np.Description, now(), id)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return fmt.Errorf("变量键已存在（scope=%s ref_kind=%s ref_id=%d var_key=%s 活跃行唯一）", np.Scope, refKind, *np.RefID, np.VarKey)
			}
			return fmt.Errorf("改变量 %d: %w", id, err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		detail, _ := json.Marshal(map[string]any{"scope": np.Scope, "var_key": np.VarKey,
			"is_secret": secretOr(np.IsSecret), "credential_id": np.CredentialID,
			"var_value": maskedVarValue(np.IsSecret, np.VarValue)})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionVariableUpdate,
			TargetType: model.AuditTargetVariableSet, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	return d.GetVariable(id)
}

// DeleteVariable 软删。
func (d *DB) DeleteVariable(id int64, actor AuditActor) (bool, error) {
	old, err := d.GetVariable(id)
	if err != nil {
		return false, err
	}
	if old == nil {
		return false, nil
	}
	err = d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE template_variables SET deleted_at=? WHERE id=? AND deleted_at IS NULL`, now(), id); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"scope": old.Scope, "var_key": old.VarKey, "ref_id": old.RefID})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionVariableDelete,
			TargetType: model.AuditTargetVariableSet, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return err == nil, err
}

func secretOr(p *int) int {
	if p == nil {
		return 0
	}
	if *p != 0 {
		return 1
	}
	return 0
}

// maskedVarValue is_secret 键掩码（渲染输出/日志/审计一律掩码——014.2；掩码形态与凭据指纹同风格）。
func maskedVarValue(isSecret *int, v *string) any {
	if v == nil {
		return nil
	}
	if isSecret != nil && *isSecret != 0 {
		return fmt.Sprintf("●●●●(len=%d)", len(*v))
	}
	return *v
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

const varCols = `id,scope,ref_kind,ref_id,var_key,var_value,credential_id,is_secret,description,created_by,created_at,updated_at`

func scanVar(scan func(...any) error) (*model.TemplateVariable, error) {
	var v model.TemplateVariable
	var refKind, varValue, descr sql.NullString
	var credID sql.NullInt64
	var isSecret int
	err := scan(&v.ID, &v.Scope, &refKind, &v.RefID, &v.VarKey, &varValue, &credID, &isSecret, &descr, &v.CreatedBy, &v.CreatedAt, &v.UpdatedAt)
	if err != nil {
		return nil, err
	}
	v.IsSecret = isSecret
	if refKind.Valid {
		v.RefKind = &refKind.String
	}
	if varValue.Valid {
		v.VarValue = &varValue.String
	}
	if credID.Valid {
		v.CredentialID = &credID.Int64
	}
	if descr.Valid {
		v.Description = &descr.String
	}
	return &v, nil
}

// GetVariable 单变量（非删除行）。
func (d *DB) GetVariable(id int64) (*model.TemplateVariable, error) {
	row := d.QueryRow(`SELECT `+varCols+` FROM template_variables WHERE id=? AND deleted_at IS NULL`, id)
	v, err := scanVar(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return v, nil
}

// ListVariables 变量清单（scope/ref_kind/ref_id 过滤；合并优先级只落数据口径，本层不做解析）。
func (d *DB) ListVariables(scope, refKind string, refID *int64) ([]model.TemplateVariable, error) {
	q := `SELECT ` + varCols + ` FROM template_variables WHERE deleted_at IS NULL`
	args := []any{}
	if scope != "" {
		q += ` AND scope=?`
		args = append(args, scope)
	}
	if refKind != "" {
		q += ` AND ref_kind=?`
		args = append(args, refKind)
	}
	if refID != nil {
		q += ` AND ref_id=?`
		args = append(args, *refID)
	}
	q += ` ORDER BY scope, ref_kind, ref_id, var_key`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TemplateVariable{}
	for rows.Next() {
		v, err := scanVar(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, rows.Err()
}

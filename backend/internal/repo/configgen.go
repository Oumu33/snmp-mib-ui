// configgen.go —— 配置域写路径（config_targets/config_versions；DESIGN §3.5 状态机）：
// 生成永远只产新 draft（origin=generated，status=generated），不直达 active；版本单调递增；
// UNIQUE(target_id, content_hash)——同内容重复生成返回既有版本（不覆盖、不重复计版本）。
package repo

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// EnsureConfigTarget 取或建配置目标（instance 载体按 instance+file 定位；external 载体按 carrier+file 定位）。
func (d *DB) EnsureConfigTarget(instanceID *int64, carrier, filePath, format string) (int64, error) {
	if carrier == "" {
		carrier = model.DataModeNA
	}
	if carrier != "component_instance" && carrier != "external_generation_target" && carrier != model.ConfigTargetCarrierDeployPlan && carrier != model.ConfigTargetCarrierWizardTemplate {
		return 0, fmt.Errorf("carrier 只许 component_instance|external_generation_target|deploy_plan|wizard_template")
	}
	if carrier == "component_instance" && instanceID == nil {
		return 0, fmt.Errorf("component_instance 载体必须提供 instance_id")
	}
	if carrier != "component_instance" && instanceID != nil {
		return 0, fmt.Errorf("%s 载体不得携带 instance_id（file_path 为唯一目标口径）", carrier)
	}
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		q := `SELECT id FROM config_targets WHERE carrier=? AND file_path=?`
		args := []any{carrier, filePath}
		if instanceID != nil {
			q += ` AND instance_id=?`
			args = append(args, *instanceID)
		} else {
			q += ` AND instance_id IS NULL`
		}
		err := tx.QueryRow(q, args...).Scan(&id)
		if err == nil {
			return nil
		}
		if err != sql.ErrNoRows {
			return err
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO config_targets(instance_id,carrier,file_path,format,drift_status,created_at,updated_at)
		    VALUES(?,?,?,?, 'never_dispatched',?,?)`, instanceID, carrier, filePath, format, ts, ts)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// GetConfigTarget 目标详情（联实例/组件键）。
func (d *DB) GetConfigTarget(id int64) (*model.ConfigTarget, error) {
	row := d.QueryRow(`SELECT t.id,t.instance_id,t.carrier,COALESCE(c.key,''),COALESCE(i.name,''),t.file_path,t.format,
	    t.active_version_id,t.drift_status,t.last_drift_check_at,t.created_at,t.updated_at,COALESCE(i.host_id,0)
	    FROM config_targets t
	    LEFT JOIN component_instances i ON i.id=t.instance_id
	    LEFT JOIN components c ON c.id=i.component_id
	    WHERE t.id=?`, id)
	return scanConfigTarget(row.Scan)
}

func scanConfigTarget(scan func(...any) error) (*model.ConfigTarget, error) {
	var t model.ConfigTarget
	var inst sql.NullInt64
	var av, ldc sql.NullInt64
	err := scan(&t.ID, &inst, &t.Carrier, &t.ComponentKey, &t.InstanceName, &t.FilePath, &t.Format,
		&av, &t.DriftStatus, &ldc, &t.CreatedAt, &t.UpdatedAt, &t.HostID)
	if err != nil {
		return nil, err
	}
	if inst.Valid {
		v := inst.Int64
		t.InstanceID = &v
	}
	if av.Valid {
		v := av.Int64
		t.ActiveVersionID = &v
	}
	if ldc.Valid {
		v := ldc.Int64
		t.LastDriftCheckAt = &v
	}
	return &t, nil
}

// ListConfigTargets 目标清单。
func (d *DB) ListConfigTargets() ([]model.ConfigTarget, error) {
	rows, err := d.Query(`SELECT t.id,t.instance_id,t.carrier,COALESCE(c.key,''),COALESCE(i.name,''),t.file_path,t.format,
	    t.active_version_id,t.drift_status,t.last_drift_check_at,t.created_at,t.updated_at,COALESCE(i.host_id,0)
	    FROM config_targets t
	    LEFT JOIN component_instances i ON i.id=t.instance_id
	    LEFT JOIN components c ON c.id=i.component_id
	    ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.ConfigTarget{}
	for rows.Next() {
		t, err := scanConfigTarget(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// CreateGeneratedVersion 落生成草稿版本（origin=generated，status=generated；同内容幂等返回既有版本）。
// validationResult 承载 {checks:[五项 P0 结果], artifact:{模块/凭据引用/错峰偏移等产物元数据}}。
func (d *DB) CreateGeneratedVersion(targetID int64, content, engine string, baseVersionID *int64,
	validationResult json.RawMessage, createdBy *int64, actor AuditActor) (versionID int64, created bool, err error) {
	sum := sha256.Sum256([]byte(content))
	hash := hex.EncodeToString(sum[:])
	// 幂等：同目标同内容已存在 → 返回既有版本
	err = d.QueryRow(`SELECT id FROM config_versions WHERE target_id=? AND content_hash=?`, targetID, hash).Scan(&versionID)
	if err == nil {
		return versionID, false, nil
	}
	if err != sql.ErrNoRows {
		return 0, false, err
	}
	err = d.Write(func(tx *sql.Tx) error {
		var maxNo sql.NullInt64
		if err := tx.QueryRow(`SELECT MAX(version_no) FROM config_versions WHERE target_id=?`, targetID).Scan(&maxNo); err != nil {
			return err
		}
		next := maxNo.Int64 + 1
		ts := now()
		res, err := tx.Exec(`INSERT INTO config_versions(target_id,version_no,origin,base_version_id,content,content_hash,
		    validation_result,validated_at,status,created_by,created_at)
		    VALUES(?,?,?,?,?,?,?,?,'generated',?,?)`,
			targetID, next, model.CVOriginGenerated, baseVersionID, content, hash,
			string(validationResult), ts, createdBy, ts)
		if err != nil {
			return fmt.Errorf("落配置版本: %w", err)
		}
		if versionID, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"engine": engine, "version_no": next, "content_hash": hash[:16] + "…",
			"note": "生成永远只产新 draft（status=generated），不直达 active；下发归 WP-04",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionConfigGenerate,
			TargetType: model.AuditTargetConfigTarget, TargetID: fmt.Sprintf("%d", targetID), Detail: detail,
		})
	})
	return versionID, err == nil, err
}

// GetConfigVersion 版本详情（含 content——引用记法，无凭据明文）。
func (d *DB) GetConfigVersion(id int64) (*model.ConfigVersion, error) {
	row := d.QueryRow(`SELECT id,target_id,version_no,origin,base_version_id,content,content_hash,diff_summary,
	    validation_result,validated_at,status,deploy_order_id,expected_sample_delta,created_by,created_at
	    FROM config_versions WHERE id=?`, id)
	return scanConfigVersion(row.Scan)
}

func scanConfigVersion(scan func(...any) error) (*model.ConfigVersion, error) {
	var v model.ConfigVersion
	var base, depOrder, createdBy sql.NullInt64
	var validated sql.NullInt64
	var diff, validation, delta sql.NullString
	err := scan(&v.ID, &v.TargetID, &v.VersionNo, &v.Origin, &base, &v.Content, &v.ContentHash, &diff,
		&validation, &validated, &v.Status, &depOrder, &delta, &createdBy, &v.CreatedAt)
	if err != nil {
		return nil, err
	}
	if base.Valid {
		x := base.Int64
		v.BaseVersionID = &x
	}
	if validated.Valid {
		x := validated.Int64
		v.ValidatedAt = &x
	}
	if depOrder.Valid {
		x := depOrder.Int64
		v.DeployOrderID = &x
	}
	if createdBy.Valid {
		x := createdBy.Int64
		v.CreatedBy = &x
	}
	rawOrNull := func(s sql.NullString) json.RawMessage {
		if s.Valid && s.String != "" {
			return json.RawMessage(s.String)
		}
		return nil
	}
	v.DiffSummary, v.ValidationResult, v.ExpectedSampleDelta = rawOrNull(diff), rawOrNull(validation), rawOrNull(delta)
	return &v, nil
}

// ListConfigVersionsOfTarget 目标版本清单（元数据出参，content 只回哈希——列表禁携带全文）。
type ConfigVersionMeta struct {
	ID          int64           `json:"id"`
	VersionNo   int64           `json:"version_no"`
	Origin      string          `json:"origin"`
	Status      string          `json:"status"`
	ContentHash string          `json:"content_hash"`
	Engine      string          `json:"engine"`
	CreatedAt   int64           `json:"created_at"`
	Artifact    json.RawMessage `json:"artifact"`
}

func (d *DB) ListConfigVersionsOfTarget(targetID int64) ([]ConfigVersionMeta, error) {
	rows, err := d.Query(`SELECT id,version_no,origin,status,content_hash,validation_result,created_at
	    FROM config_versions WHERE target_id=? ORDER BY version_no DESC`, targetID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ConfigVersionMeta{}
	for rows.Next() {
		var m ConfigVersionMeta
		var vr sql.NullString
		if err := rows.Scan(&m.ID, &m.VersionNo, &m.Origin, &m.Status, &m.ContentHash, &vr, &m.CreatedAt); err != nil {
			return nil, err
		}
		if vr.Valid && vr.String != "" {
			var parsed struct {
				Artifact json.RawMessage `json:"artifact"`
				Engine   string          `json:"engine"`
			}
			if json.Unmarshal([]byte(vr.String), &parsed) == nil {
				m.Artifact = parsed.Artifact
				m.Engine = parsed.Engine
			}
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ExternalCarrierTargetRef external 载体目标引用（送达解析范围行——）。
type ExternalCarrierTargetRef struct {
	TargetID int64  `json:"target_id"`
	FilePath string `json:"file_path"`
}

// ListExternalCarrierTargets external_generation_target 载体目标清单（送达解析用：
// external 载体按 file_path 全局共享，同锚版本可散在多个登记路径下，解析须全扫）。
func (d *DB) ListExternalCarrierTargets() ([]ExternalCarrierTargetRef, error) {
	rows, err := d.Query(`SELECT id,file_path FROM config_targets WHERE carrier=? ORDER BY id`, model.ConfigTargetCarrierExternal)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ExternalCarrierTargetRef{}
	for rows.Next() {
		var r ExternalCarrierTargetRef
		if err := rows.Scan(&r.TargetID, &r.FilePath); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// LatestDeliverableExternalVersionForAnchor 送达解析：external_generation_target
// 载体中，生成锚=该实例（validation_result.artifact.anchor_instance_id——生成时落库的产物
// 元数据， 起）、状态=可送达（generated|active）的最新版本。归属事实源=生成侧产物
// 元数据，运行时不按设备反查、不按主机猜；无同锚可送达版本= nil（部署单零携入，行为不变）。
// 回执附带该版本所属登记路径（file_path）供落盘路径派生。
// 注：锚读取在本层内联实现（repo 是 configgen 的下游依赖，禁反向 import 造成环）——
// 解析口径与 service/configgen.VersionAnchorInstanceID 同一字段（anchor_instance_id），
// 字段名变更须两处同步。
func (d *DB) LatestDeliverableExternalVersionForAnchor(instanceID int64) (*ConfigVersionMeta, string, error) {
	targets, err := d.ListExternalCarrierTargets()
	if err != nil {
		return nil, "", err
	}
	var best *ConfigVersionMeta
	bestPath := ""
	for _, t := range targets {
		vers, err := d.ListConfigVersionsOfTarget(t.TargetID)
		if err != nil {
			return nil, "", err
		}
		for i := range vers {
			v := &vers[i]
			if v.Status != model.CVStatusGenerated && v.Status != model.CVStatusActive {
				continue // dispatched/verifying 在途与终态（rolled_back/superseded）不随单携入
			}
			if artifactAnchorInstanceID(v.Artifact) != instanceID {
				continue // 其他实例锚定的版本不进本实例部署单
			}
			if best == nil || v.ID > best.ID {
				best = v
				bestPath = t.FilePath
			}
		}
	}
	return best, bestPath, nil
}

// artifactAnchorInstanceID 版本 artifact 生成锚字段读取（repo 层内联——导入方向约束，
// 解析口径与 service/configgen.VersionAnchorInstanceID 同字段同语义）。
func artifactAnchorInstanceID(art json.RawMessage) int64 {
	if len(art) == 0 {
		return 0
	}
	var a struct {
		AnchorInstanceID int64 `json:"anchor_instance_id"`
	}
	if json.Unmarshal(art, &a) == nil {
		return a.AnchorInstanceID
	}
	return 0
}

// AlertRuleVersionRef 告警规则版本引用（存量回扫范围行——round12 14.1）。
type AlertRuleVersionRef struct {
	VersionID int64  `json:"version_id"`
	TargetID  int64  `json:"target_id"`
	VersionNo int64  `json:"version_no"`
	Origin    string `json:"origin"`
	Status    string `json:"status"`
	FilePath  string `json:"file_path"`
	CreatedAt int64  `json:"created_at"`
}

// ListAlertRuleVersionRefs 已落库的全部告警规则产物版本（vmalert 组件实例载体的 config_versions 全量，
// 不论 origin/status——存量回扫范围口径：不许新校验只管新产物、存量问题静默放行）。
func (d *DB) ListAlertRuleVersionRefs() ([]AlertRuleVersionRef, error) {
	rows, err := d.Query(`SELECT v.id,v.target_id,v.version_no,v.origin,v.status,t.file_path,v.created_at
	    FROM config_versions v
	    JOIN config_targets t ON t.id=v.target_id
	    JOIN component_instances i ON i.id=t.instance_id
	    JOIN components c ON c.id=i.component_id
	    WHERE c.key='vmalert' ORDER BY v.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AlertRuleVersionRef{}
	for rows.Next() {
		var r AlertRuleVersionRef
		if err := rows.Scan(&r.VersionID, &r.TargetID, &r.VersionNo, &r.Origin, &r.Status, &r.FilePath, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ConfigDomainDataTime 配置域数据时刻。
func (d *DB) ConfigDomainDataTime() (int64, error) {
	return d.dataTimeOf("config_targets", "config_versions")
}

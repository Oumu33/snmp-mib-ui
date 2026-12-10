// configmanage.go —— 件1 独立配置管理（2026-11-25）数据层：
//
//	① AutoManageConfigTargets：部署成功自动纳管 / 存量补纳管共用的同一写函数——同实例同文件
//	   （按调用方注入的归一化路径比对，与下发/漂移对账同一归一化实现）幂等，已在册不重建；
//	   新建行与审计（config_target_auto_manage）同事务。
//	② ListConfigManagementRows：配置管理首屏全量清单（实例驱动：每个在场实例 × 其受管文件一行，
//	   无受管文件的实例也出一行 target 为空）。各列只取库内真实来源：漂移=drift_status 原值、
//	   健康=健康合成最近一轮原值（无记录=unknown）、最后变更=审计行真值——不推断不涂绿。
package repo

import (
	"database/sql"
	"encoding/json"
	"strings"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// AutoManageFile 自动纳管候选文件（file_path 原样落库：部署落盘为绝对路径，注册表登记为文件名，
// 下发/对账时经同一归一化规则解析为主机路径）。
type AutoManageFile struct {
	FilePath string
	Format   string
	Source   string // model.ConfigManagedSourceDeployLanded | model.ConfigManagedSourceRegistry
}

// AutoManageContext 纳管审计语境（谁、因何触发、哪条通道、哪张订单）。
type AutoManageContext struct {
	Trigger string // deploy_writeback | backfill_startup | backfill_manual
	Channel string // systemd | docker（部署收口时有值）
	Via     string // wizard | docker | cluster | backfill
	OrderID int64  // 0=无关联订单
	Actor   AuditActor
}

// AutoManageCreated 本次新建的目标明细。
// Reactivated=true：件4 退役后重装同实例同文件，原退出纳管的行复位为在管（不重建新行）。
type AutoManageCreated struct {
	TargetID    int64
	FilePath    string
	Source      string
	Reactivated bool
}

func actorNameOr(a AuditActor, fallback string) string {
	if a.Name != "" {
		return a.Name
	}
	return fallback
}

// AutoManageConfigTargets 为实例纳管配置目标（carrier=component_instance，drift_status 起步
// never_dispatched——纳管不等于已下发，禁涂绿）。normalize 为 nil 时按原值比对。
// 返回本次新建的目标明细（全部已在册=空切片，非错误）。
func (d *DB) AutoManageConfigTargets(instanceID int64, files []AutoManageFile, normalize func(string) string, mc AutoManageContext) ([]AutoManageCreated, error) {
	if normalize == nil {
		normalize = func(p string) string { return p }
	}
	created := []AutoManageCreated{}
	err := d.Write(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM component_instances WHERE id=?`, instanceID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("实例 %d 不存在（纳管载体缺失）", instanceID)
		}
		rows, err := tx.Query(`SELECT id, file_path, retired_at FROM config_targets WHERE instance_id=? AND carrier='component_instance'`, instanceID)
		if err != nil {
			return err
		}
		have := map[string]bool{}
		retiredByKey := map[string]int64{} // 件4：已退出纳管的同文件行（重装时复位，不重建）
		for rows.Next() {
			var fp string
			var tid int64
			var retiredAt sql.NullInt64
			if err := rows.Scan(&tid, &fp, &retiredAt); err != nil {
				rows.Close()
				return err
			}
			if retiredAt.Valid {
				retiredByKey[normalize(fp)] = tid
				continue
			}
			have[normalize(fp)] = true
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		ts := now()
		for _, f := range files {
			if f.FilePath == "" {
				continue
			}
			key := normalize(f.FilePath)
			if have[key] {
				continue
			}
			if tid, ok := retiredByKey[key]; ok {
				if _, err := tx.Exec(`UPDATE config_targets SET retired_at=NULL, retired_reason='', retired_order_id=NULL, updated_at=? WHERE id=?`, ts, tid); err != nil {
					return fmt.Errorf("纳管复位（目标 #%d）: %w", tid, err)
				}
				rdet := map[string]any{"instance_id": instanceID, "file_path": f.FilePath, "trigger": mc.Trigger, "via": mc.Via,
					"note": "退役后重装：原退出纳管的同文件目标复位为在管（历史版本沿用，不重建新行）"}
				if mc.OrderID != 0 {
					rdet["deploy_order_id"] = mc.OrderID
				}
				rdetail, _ := json.Marshal(rdet)
				if err := appendAuditTx(tx, AuditEntry{
					ActorID: mc.Actor.ID, ActorName: actorNameOr(mc.Actor, "system"),
					Action: AuditActionConfigTargetReactivate, TargetType: model.AuditTargetConfigTarget,
					TargetID: fmt.Sprintf("%d", tid), Detail: rdetail,
				}); err != nil {
					return err
				}
				have[key] = true
				delete(retiredByKey, key)
				created = append(created, AutoManageCreated{TargetID: tid, FilePath: f.FilePath, Source: f.Source, Reactivated: true})
				continue
			}
			format := f.Format
			if format == "" {
				format = "text"
			}
			res, err := tx.Exec(`INSERT INTO config_targets(instance_id,carrier,file_path,format,drift_status,created_at,updated_at)
			    VALUES(?,'component_instance',?,?,?,?,?)`, instanceID, f.FilePath, format, model.DriftNeverDispatched, ts, ts)
			if err != nil {
				return fmt.Errorf("纳管落库（实例 %d 文件 %s）: %w", instanceID, f.FilePath, err)
			}
			id, err := res.LastInsertId()
			if err != nil {
				return err
			}
			det := map[string]any{
				"instance_id": instanceID, "file_path": f.FilePath, "host_path": key, "format": format,
				"source": f.Source, "trigger": mc.Trigger, "via": mc.Via,
				"note": "纳管只登记目标（drift_status=never_dispatched），不产版本、不推进 active；内容经漂移对账/收编/下发收敛",
			}
			if mc.Channel != "" {
				det["channel"] = mc.Channel
			}
			if mc.OrderID != 0 {
				det["deploy_order_id"] = mc.OrderID
			}
			detail, _ := json.Marshal(det)
			if err := appendAuditTx(tx, AuditEntry{
				ActorID: mc.Actor.ID, ActorName: actorNameOr(mc.Actor, "system"),
				Action: model.AuditActionConfigTargetAutoManage, TargetType: model.AuditTargetConfigTarget,
				TargetID: fmt.Sprintf("%d", id), Detail: detail,
			}); err != nil {
				return err
			}
			have[key] = true
			created = append(created, AutoManageCreated{TargetID: id, FilePath: f.FilePath, Source: f.Source})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return created, nil
}

// ConfigManagementRow 配置管理清单行（GET /api/config-management 出参）。
// 空值语义：TargetID=nil=该实例无受管配置文件；ActiveVersionNo=nil=尚无生效版本；
// Health="unknown" 且 HealthComputedAt=nil=健康合成无记录；LastChangeAt=nil=无变更审计。
type ConfigManagementRow struct {
	InstanceID          int64  `json:"instance_id"`
	InstanceName        string `json:"instance_name"`
	InstanceStatus      string `json:"instance_status"`
	HostID              int64  `json:"host_id"`
	HostName            string `json:"host_name"`
	HostMgmtIP          string `json:"host_mgmt_ip"`
	ComponentKey        string `json:"component_key"`
	ComponentName       string `json:"component_name"`
	ComponentVersion    string `json:"component_version"` // 实例登记版本（expected_version / version_id 所指版本行；空=未登记）
	TargetID            *int64 `json:"target_id"`
	FilePath            string `json:"file_path"`
	Format              string `json:"format"`
	ActiveVersionID     *int64 `json:"active_version_id"`
	ActiveVersionNo     *int64 `json:"active_version_no"`
	ActiveContentHash   string `json:"active_content_hash"`
	VersionCount        int    `json:"version_count"`
	LatestVersionID     *int64 `json:"latest_version_id"`
	LatestVersionNo     *int64 `json:"latest_version_no"`
	LatestVersionStatus string `json:"latest_version_status"`
	DriftStatus         string `json:"drift_status"` // config_targets.drift_status 原值；无目标=空串
	LastDriftCheckAt    *int64 `json:"last_drift_check_at"`
	Health              string `json:"health"` // 健康合成最近一轮 state 原值（ok/warn/down/grey/unknown）；无记录=unknown
	HealthComputedAt    *int64 `json:"health_computed_at"`
	LastChangeAt        *int64 `json:"last_change_at"`
	LastChangeBy        string `json:"last_change_by"`
	LastChangeAction    string `json:"last_change_action"`
	Demo                bool   `json:"demo"`
	// 读侧注解（不落库）：所属集群部署组（方案 B 成组呈现；列表接口填充）。
	ClusterGroupID *int64 `json:"cluster_group_id,omitempty"`
	// ：与本行实例显式关联的载体目标（真版本不在行自身目标上时呈现，
	// 不许行绑空目标冒充已纳管）。LinkBasis=anchor_instance（external 载体版本
	// 生成锚）| deploy_plan_name（deploy_plan 载体按注册表文件名全局定位）。
	LinkedTargets []LinkedConfigTarget `json:"linked_targets"`
}

// CountUndeployedInstances 已下线实例数（未软删主机口径； 配置管理页
// 口径注解用：在装清单为 0 时页面据此明示「另有 N 件已下线」，不让 0 冒充无历史）。
func (d *DB) CountUndeployedInstances() (int, error) {
	var n int
	err := d.QueryRow(`SELECT COUNT(*) FROM component_instances i
		JOIN hosts h ON h.id=i.host_id
		WHERE i.status='undeployed' AND h.deleted_at IS NULL`).Scan(&n)
	return n, err
}

// LinkedConfigTarget 行关联载体目标。
type LinkedConfigTarget struct {
	TargetID        int64  `json:"target_id"`
	Carrier         string `json:"carrier"`
	FilePath        string `json:"file_path"`
	Format          string `json:"format"`
	VersionCount    int    `json:"version_count"`
	ActiveVersionNo *int64 `json:"active_version_no"`
	LinkBasis       string `json:"link_basis"`
}

// ListConfigManagementRows 配置管理全量清单（已卸载实例与软删主机不列；非实例载体——
// external_generation_target/deploy_plan/wizard_template——不属部署组件，不进本清单）。
func (d *DB) ListConfigManagementRows() ([]ConfigManagementRow, error) {
	rows, err := d.Query(`SELECT i.id, COALESCE(i.name,''), i.status, i.host_id, COALESCE(h.name,''), COALESCE(h.mgmt_ip,''),
	      c.key, COALESCE(NULLIF(c.display_name,''), c.name),
	      COALESCE(NULLIF(i.expected_version,''), cv.version, ''),
	      t.id, COALESCE(t.file_path,''), COALESCE(t.format,''), t.active_version_id, COALESCE(t.drift_status,''), t.last_drift_check_at,
	      av.version_no, COALESCE(av.content_hash,''),
	      (SELECT COUNT(*) FROM config_versions x WHERE x.target_id=t.id),
	      (SELECT x.id FROM config_versions x WHERE x.target_id=t.id ORDER BY x.version_no DESC LIMIT 1),
	      (SELECT x.version_no FROM config_versions x WHERE x.target_id=t.id ORDER BY x.version_no DESC LIMIT 1),
	      COALESCE((SELECT x.status FROM config_versions x WHERE x.target_id=t.id ORDER BY x.version_no DESC LIMIT 1),'')
	    FROM component_instances i
	    JOIN components c ON c.id=i.component_id
	    JOIN hosts h ON h.id=i.host_id
	    LEFT JOIN component_versions cv ON cv.id=i.version_id
	    LEFT JOIN config_targets t ON t.instance_id=i.id AND t.carrier='component_instance' AND t.retired_at IS NULL
	    LEFT JOIN config_versions av ON av.id=t.active_version_id
	    WHERE i.status<>? AND h.deleted_at IS NULL
	    ORDER BY h.name, c.key, i.id, t.id`, model.InstanceUndeployed)
	if err != nil {
		return nil, err
	}
	out := []ConfigManagementRow{}
	for rows.Next() {
		var r ConfigManagementRow
		var tid, av, ldc, avNo, latestID, latestNo sql.NullInt64
		if err := rows.Scan(&r.InstanceID, &r.InstanceName, &r.InstanceStatus, &r.HostID, &r.HostName, &r.HostMgmtIP,
			&r.ComponentKey, &r.ComponentName, &r.ComponentVersion,
			&tid, &r.FilePath, &r.Format, &av, &r.DriftStatus, &ldc,
			&avNo, &r.ActiveContentHash, &r.VersionCount, &latestID, &latestNo, &r.LatestVersionStatus); err != nil {
			rows.Close()
			return nil, err
		}
		r.TargetID, r.ActiveVersionID, r.LastDriftCheckAt = nullInt64Ptr(tid), nullInt64Ptr(av), nullInt64Ptr(ldc)
		r.ActiveVersionNo, r.LatestVersionID, r.LatestVersionNo = nullInt64Ptr(avNo), nullInt64Ptr(latestID), nullInt64Ptr(latestNo)
		r.Demo = model.IsDemoLabel(r.InstanceName) || model.IsDemoLabel(r.HostName)
		r.Health = model.HealthUnknown
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// ：载体目标关联（external 按版本生成锚、deploy_plan 按注册表文件名）——
	// 行自身目标为空壳时把真版本所在目标显式挂到行上，处置口径见任务书并入项。
	if err := d.attachLinkedTargets(out); err != nil {
		return nil, err
	}

	// 健康：健康合成最近一轮（graph_node / component_instance:<id> 同键）；无记录保持 unknown。
	obs, err := d.LatestHealthAll()
	if err != nil {
		return nil, err
	}
	byNode := map[string]model.HealthObservation{}
	for _, o := range obs {
		if o.NodeKind == "graph_node" {
			byNode[o.NodeID] = o
		}
	}
	for i := range out {
		if o, ok := byNode[fmt.Sprintf("component_instance:%d", out[i].InstanceID)]; ok && o.State != "" {
			out[i].Health = o.State
			at := o.ComputedAt
			out[i].HealthComputedAt = &at
		}
		if out[i].TargetID == nil {
			continue
		}
		at, by, action, err := d.lastConfigChange(*out[i].TargetID)
		if err != nil {
			return nil, err
		}
		out[i].LastChangeAt, out[i].LastChangeBy, out[i].LastChangeAction = at, by, action
	}
	return out, nil
}

// lastConfigChange 目标最后变更（审计真值：目标行本身 + 该目标全部版本行的审计，取最新一条）。
// 只读动作（漂移对账/校验/复验）不算「变更」。无审计行返回 nil。
func (d *DB) lastConfigChange(targetID int64) (*int64, string, string, error) {
	var by, action string
	var at int64
	err := d.QueryRow(`SELECT actor_name, action, created_at FROM audit_log
	    WHERE ((target_type=? AND target_id=?)
	       OR (target_type=? AND target_id IN (SELECT CAST(id AS TEXT) FROM config_versions WHERE target_id=?)))
	      AND action NOT IN (?,?,?)
	    ORDER BY created_at DESC, id DESC LIMIT 1`,
		model.AuditTargetConfigTarget, fmt.Sprintf("%d", targetID), model.AuditTargetConfigVersion, targetID,
		model.AuditActionConfigDriftCheck, model.AuditActionConfigValidate, model.AuditActionConfigReverify).Scan(&by, &action, &at)
	if err == sql.ErrNoRows {
		return nil, "", "", nil
	}
	if err != nil {
		return nil, "", "", err
	}
	return &at, by, action, nil
}

// attachLinkedTargets  行↔载体目标显式关联：
//   - external_generation_target：任一版本的生成锚（validation_result.artifact
//     .anchor_instance_id， 同一口径）指向本行实例 → 关联（实例专属）；
//   - deploy_plan：目标文件名与本行组件注册表受管文件同名（deploy_plan 按文件
//     名全局唯一定位，deploy_wizard_config 同一口径）且行自身目标无版本 → 关联
//     （呈现部署期配置源，不冒充实例版本）。
func (d *DB) attachLinkedTargets(rows []ConfigManagementRow) error {
	for i := range rows {
		rows[i].LinkedTargets = []LinkedConfigTarget{}
	}
	if len(rows) == 0 {
		return nil
	}
	trows, err := d.Query(`SELECT t.id, t.carrier, COALESCE(t.file_path,''), COALESCE(t.format,''),
	      (SELECT COUNT(*) FROM config_versions x WHERE x.target_id=t.id),
	      (SELECT x.version_no FROM config_versions x WHERE x.id=t.active_version_id)
	    FROM config_targets t
	    WHERE t.carrier IN ('external_generation_target','deploy_plan') AND t.retired_at IS NULL
	    ORDER BY t.id`)
	if err != nil {
		return err
	}
	type cand struct {
		link    LinkedConfigTarget
		anchors map[int64]bool
	}
	cands := []cand{}
	for trows.Next() {
		var c cand
		var avNo sql.NullInt64
		if err := trows.Scan(&c.link.TargetID, &c.link.Carrier, &c.link.FilePath, &c.link.Format, &c.link.VersionCount, &avNo); err != nil {
			trows.Close()
			return err
		}
		c.link.ActiveVersionNo = nullInt64Ptr(avNo)
		cands = append(cands, c)
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return err
	}
	if len(cands) == 0 {
		return nil
	}
	// external 载体锚集合（逐版本解析 artifact；解析失败的版本不作锚证据，跳过）。
	for ci := range cands {
		if cands[ci].link.Carrier != "external_generation_target" {
			continue
		}
		cands[ci].anchors = map[int64]bool{}
		vrows, err := d.Query(`SELECT COALESCE(validation_result,'') FROM config_versions WHERE target_id=?`, cands[ci].link.TargetID)
		if err != nil {
			return err
		}
		for vrows.Next() {
			var vr string
			if err := vrows.Scan(&vr); err != nil {
				vrows.Close()
				return err
			}
			var parsed struct {
				Artifact struct {
					AnchorInstanceID int64 `json:"anchor_instance_id"`
				} `json:"artifact"`
			}
			if json.Unmarshal([]byte(vr), &parsed) == nil && parsed.Artifact.AnchorInstanceID > 0 {
				cands[ci].anchors[parsed.Artifact.AnchorInstanceID] = true
			}
		}
		vrows.Close()
		if err := vrows.Err(); err != nil {
			return err
		}
	}
	// 组件注册表文件名集合（deploy_plan 匹配用）。
	compFiles := map[string]map[string]bool{}
	keys := map[string]bool{}
	for _, r := range rows {
		keys[r.ComponentKey] = true
	}
	for k := range keys {
		comp, err := d.GetComponentByKey(k)
		if err != nil || comp == nil {
			continue
		}
		set := map[string]bool{}
		for _, f := range comp.ConfigFiles {
			base := f.Name
			if idx := strings.LastIndex(base, "/"); idx >= 0 {
				base = base[idx+1:]
			}
			if base != "" {
				set[base] = true
			}
		}
		compFiles[k] = set
	}
	for i := range rows {
		for _, c := range cands {
			switch c.link.Carrier {
			case "external_generation_target":
				if c.anchors[rows[i].InstanceID] {
					l := c.link
					l.LinkBasis = "anchor_instance"
					rows[i].LinkedTargets = append(rows[i].LinkedTargets, l)
				}
			case "deploy_plan":
				if rows[i].VersionCount > 0 {
					continue
				}
				base := c.link.FilePath
				if idx := strings.LastIndex(base, "/"); idx >= 0 {
					base = base[idx+1:]
				}
				if compFiles[rows[i].ComponentKey][base] {
					l := c.link
					l.LinkBasis = "deploy_plan_name"
					rows[i].LinkedTargets = append(rows[i].LinkedTargets, l)
				}
			}
		}
	}
	return nil
}

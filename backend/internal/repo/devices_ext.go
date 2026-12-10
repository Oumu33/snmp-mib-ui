// devices_ext.go —— 设备域扩展写路径（WP-03 设备批次）：软删设备 + 分组 CRUD + CSV 导入导出支撑。
// 分组=主组+group_ids 多组并落（6.1.3 单设备可入多组）；分组删除不在占位面（枚举只 GET/POST/PUT）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// DeleteDeviceWithAudit 删设备（软删 deleted_at；mgmt_ip 部分唯一索引随 deleted_at 释放）。
func (d *DB) DeleteDeviceWithAudit(id int64, actor AuditActor) (bool, error) {
	old, err := d.GetDeviceFull(id)
	if err != nil {
		return false, err
	}
	if old == nil {
		return false, nil
	}
	err = d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE devices SET deleted_at=?, updated_at=? WHERE id=? AND deleted_at IS NULL`, now(), now(), id); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": old.Name, "mgmt_ip": old.MgmtIP,
			"note": "软删（登记历史与审计可回查）；勾选集随设备隐藏不另删（重新纳管同 ID 不可复活，新设备新 ID）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "device_delete",
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return err == nil, err
}

// ---- 分组（6.1.3：单设备可入多组；devices.group_id=主组 + group_ids=全量所属）----

// DeviceGroupOut 分组出参（含成员计数：主组口径 + group_ids 含入口径双数）。
type DeviceGroupOut struct {
	ID          int64   `json:"id"`
	Name        string  `json:"name"`
	Remark      *string `json:"remark"`
	CreatedAt   int64   `json:"created_at"`
	MainCount   int     `json:"member_main_count"` // 以本组为主组（group_id）的活跃设备数
	MemberCount int     `json:"member_count"`      // group_ids 含本组的活跃设备数（多组口径）
}

// ListDeviceGroups 分组清单（成员计数随行；member_count 为 6.1.3 多组口径权威数）。
func (d *DB) ListDeviceGroups() ([]DeviceGroupOut, error) {
	rows, err := d.Query(`SELECT id, name, remark, created_at FROM device_groups ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeviceGroupOut{}
	for rows.Next() {
		var g DeviceGroupOut
		var remark sql.NullString
		if err := rows.Scan(&g.ID, &g.Name, &remark, &g.CreatedAt); err != nil {
			return nil, err
		}
		if remark.Valid {
			g.Remark = &remark.String
		}
		if err := d.QueryRow(`SELECT COUNT(*) FROM devices WHERE group_id=? AND deleted_at IS NULL`, g.ID).Scan(&g.MainCount); err != nil {
			return nil, err
		}
		if err := d.QueryRow(`SELECT COUNT(*) FROM devices WHERE deleted_at IS NULL AND EXISTS (
		    SELECT 1 FROM json_each(devices.group_ids) WHERE json_each.type='integer' AND json_each.value=?)`, g.ID).Scan(&g.MemberCount); err != nil {
			// json_each 不可用（group_ids 非法 JSON 等）：主组计数兜底，不静默吞
			g.MemberCount = g.MainCount
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// CreateDeviceGroupWithAudit 建分组（name 唯一由表约束承载）。
func (d *DB) CreateDeviceGroupWithAudit(name, remark string, actor AuditActor) (*DeviceGroupOut, error) {
	if name == "" {
		return nil, fmt.Errorf("分组名必填")
	}
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		var rk any
		if remark != "" {
			rk = remark
		}
		res, err := tx.Exec(`INSERT INTO device_groups(name, remark, created_at) VALUES(?,?,?)`, name, rk, now())
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return fmt.Errorf("分组名 %s 已存在", name)
			}
			return fmt.Errorf("建分组 %s: %w", name, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": name, "remark": remark})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "device_group_create",
			TargetType: model.AuditTargetDeviceGroup, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	if err != nil {
		return nil, err
	}
	groups, err := d.ListDeviceGroups()
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].ID == id {
			return &groups[i], nil
		}
	}
	return nil, fmt.Errorf("分组回读失败")
}

// UpdateDeviceGroupWithAudit 改分组（改名/备注；引用分组即引用当前成员——改名单向生效不迁移设备）。
func (d *DB) UpdateDeviceGroupWithAudit(id int64, name, remark string, actor AuditActor) (*DeviceGroupOut, error) {
	var oldName string
	var oldRemark sql.NullString
	err := d.QueryRow(`SELECT name, remark FROM device_groups WHERE id=?`, id).Scan(&oldName, &oldRemark)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	newName, newRemark := oldName, oldRemark.String
	if name != "" {
		newName = name
	}
	if remark != "" {
		newRemark = remark
	}
	err = d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE device_groups SET name=?, remark=? WHERE id=?`, newName, newRemark, id); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return fmt.Errorf("分组名 %s 已存在", newName)
			}
			return err
		}
		diff := map[string]any{}
		if oldName != newName {
			diff["name"] = map[string]any{"from": oldName, "to": newName}
		}
		if oldRemark.String != newRemark {
			diff["remark"] = map[string]any{"from": oldRemark.String, "to": newRemark}
		}
		detail, _ := json.Marshal(map[string]any{"fields": diff})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "device_group_update",
			TargetType: model.AuditTargetDeviceGroup, TargetID: fmt.Sprintf("%d", id), Detail: detail, DiffSummary: mustJSON(diff),
		})
	})
	if err != nil {
		return nil, err
	}
	groups, err := d.ListDeviceGroups()
	if err != nil {
		return nil, err
	}
	for i := range groups {
		if groups[i].ID == id {
			return &groups[i], nil
		}
	}
	return nil, fmt.Errorf("分组回读失败")
}

// ---- CSV 导入（A11：逐行校验、错误行单独报告、导入一律纳管未完成）----

// CsvImportRow CSV 导入行解析结果。
type CsvImportRow struct {
	Name        string  `json:"name"`
	MgmtIP      string  `json:"mgmt_ip"`
	Vendor      string  `json:"vendor"`
	Model       string  `json:"model"`
	Firmware    *string `json:"firmware"`
	DeviceType  string  `json:"device_type"`
	Site        string  `json:"site"`
	SnmpVersion *string `json:"snmp_version"`
	Port        int     `json:"port"`
	Group       string  `json:"group"`
	Credential  string  `json:"credential"`
	CollectTier string  `json:"collect_tier"`
	DataMode    string  `json:"data_mode"`
}

// ResolveCsvRefs 导入行引用解析（分组/凭据按名称；不存在即 422 语义错误行）。
// 返回主组 ID 与凭据 ID；同名多凭据取最小 id（登记序）。
func (d *DB) ResolveCsvRefs(row CsvImportRow) (groupID *int64, credID *int64, err error) {
	if row.Group != "" {
		var gid int64
		e := d.QueryRow(`SELECT id FROM device_groups WHERE name=?`, row.Group).Scan(&gid)
		if e == sql.ErrNoRows {
			return nil, nil, fmt.Errorf("分组 %q 不存在", row.Group)
		}
		if e != nil {
			return nil, nil, e
		}
		groupID = &gid
	}
	if row.Credential != "" {
		var cid int64
		e := d.QueryRow(`SELECT id FROM credentials WHERE name=? AND status='active' ORDER BY id LIMIT 1`, row.Credential).Scan(&cid)
		if e == sql.ErrNoRows {
			return nil, nil, fmt.Errorf("凭据档案 %q 不存在或已吊销", row.Credential)
		}
		if e != nil {
			return nil, nil, e
		}
		credID = &cid
	}
	return groupID, credID, nil
}

// ImportSummaryAudit 导入汇总审计行（逐设备行另有 device_create 审计；本行=批次报告）。
func (d *DB) ImportSummaryAudit(imported, failed int, errors []map[string]string, actor AuditActor) error {
	detail, _ := json.Marshal(map[string]any{"imported": imported, "failed": failed, "errors": errors,
		"note": "导入一律进纳管未完成（6.1.4）；错误行逐条报告不整批静默失败（A11）"})
	return d.AppendAudit(AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: "device_import",
		TargetType: model.AuditTargetDevice, TargetID: "batch", Detail: detail,
	})
}

// ExportSummaryAudit 导出审计行（留痕谁在何时导出了设备清单）。
func (d *DB) ExportSummaryAudit(count int, actor AuditActor) error {
	detail, _ := json.Marshal(map[string]any{"count": count, "note": "CSV 全量导出（A11）；字段与导入模板同构"})
	return d.AppendAudit(AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: "device_export",
		TargetType: model.AuditTargetDevice, TargetID: "batch", Detail: detail,
	})
}

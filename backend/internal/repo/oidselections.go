// oidselections.go —— 勾选集（A2 最小集）：按 device 或 group 维度整组替换；出处三列随行（6.2.3.2 硬门槛）。
// 2026-11-04 change-017 P1「勾选集 group_id 维度」补齐（0016 迁移 + SPEC 6.2.9）：
// device_id XOR group_id 恰一非空（行属于某设备或某设备组）；分组行 device_id 为空、group_id 指向 device_groups。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// OIDSelectionInput 勾选行入参（出处三选一硬门槛在生成校验层拦截 pending；保存层只校验枚举合法）。
type OIDSelectionInput struct {
	OID          string  `json:"oid"`
	OIDName      *string `json:"oid_name"`
	MetricKey    *string `json:"metric_key"`
	Enabled      *int    `json:"enabled"`
	Source       *string `json:"source"`
	SourceRef    *string `json:"source_ref"`
	VerifyStatus *string `json:"verify_status"`
}

// ListOIDSelections 勾选集查询。
func (d *DB) ListOIDSelections(deviceID int64, module string) ([]model.OIDSelection, error) {
	q := `SELECT id,device_id,group_id,module,oid,oid_name,metric_key,enabled,source,source_ref,verify_status,created_at
	    FROM oid_selections WHERE device_id=?`
	args := []any{deviceID}
	if module != "" {
		q += ` AND module=?`
		args = append(args, module)
	}
	q += ` ORDER BY module,oid`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.OIDSelection{}
	for rows.Next() {
		var s model.OIDSelection
		var deviceID, groupID sql.NullInt64
		var name, mk, src, ref, vs sql.NullString
		if err := rows.Scan(&s.ID, &deviceID, &groupID, &s.Module, &s.OID, &name, &mk, &s.Enabled, &src, &ref, &vs, &s.CreatedAt); err != nil {
			return nil, err
		}
		np := func(n sql.NullInt64) *int64 {
			if n.Valid {
				v := n.Int64
				return &v
			}
			return nil
		}
		ns := func(n sql.NullString) *string {
			if n.Valid {
				v := n.String
				return &v
			}
			return nil
		}
		s.DeviceID, s.GroupID = np(deviceID), np(groupID)
		s.OIDName, s.MetricKey, s.Source, s.SourceRef, s.VerifyStatus = ns(name), ns(mk), ns(src), ns(ref), ns(vs)
		out = append(out, s)
	}
	return out, rows.Err()
}

// ListOIDSelectionsByGroup 勾选集查询（group 维度；A2 分组勾选集，SPEC 6.2.9）。
func (d *DB) ListOIDSelectionsByGroup(groupID int64, module string) ([]model.OIDSelection, error) {
	q := `SELECT id,device_id,group_id,module,oid,oid_name,metric_key,enabled,source,source_ref,verify_status,created_at
	    FROM oid_selections WHERE group_id=?`
	args := []any{groupID}
	if module != "" {
		q += ` AND module=?`
		args = append(args, module)
	}
	q += ` ORDER BY module,oid`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.OIDSelection{}
	for rows.Next() {
		var s model.OIDSelection
		var deviceID, groupID sql.NullInt64
		var name, mk, src, ref, vs sql.NullString
		if err := rows.Scan(&s.ID, &deviceID, &groupID, &s.Module, &s.OID, &name, &mk, &s.Enabled, &src, &ref, &vs, &s.CreatedAt); err != nil {
			return nil, err
		}
		np := func(n sql.NullInt64) *int64 {
			if n.Valid {
				v := n.Int64
				_ = v
				return &v
			}
			return nil
		}
		ns := func(n sql.NullString) *string {
			if n.Valid {
				v := n.String
				return &v
			}
			return nil
		}
		s.DeviceID, s.GroupID = np(deviceID), np(groupID)
		s.OIDName, s.MetricKey, s.Source, s.SourceRef, s.VerifyStatus = ns(name), ns(mk), ns(src), ns(ref), ns(vs)
		out = append(out, s)
	}
	return out, rows.Err()
}

// ReplaceOIDSelections 整组替换（device+module 维度；审计同事务）。
func (d *DB) ReplaceOIDSelections(deviceID int64, module string, rows []OIDSelectionInput, actor AuditActor) (int, error) {
	if module == "" {
		return 0, fmt.Errorf("module 必填")
	}
	for _, r := range rows {
		if r.OID == "" {
			return 0, fmt.Errorf("oid 必填")
		}
		if r.Source != nil && *r.Source != model.OIDSourceVendorMib && *r.Source != model.OIDSourceRFC && *r.Source != model.OIDSourceMeasured {
			return 0, fmt.Errorf("source 只许 vendor_mib|rfc|measured（6.2.3.2 三选一）")
		}
		if r.VerifyStatus != nil && *r.VerifyStatus != model.OIDVerifyVerified && *r.VerifyStatus != model.OIDVerifyPending {
			return 0, fmt.Errorf("verify_status 只许 verified|pending")
		}
	}
	n := 0
	err := d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM oid_selections WHERE device_id=? AND module=?`, deviceID, module); err != nil {
			return err
		}
		ts := now()
		for _, r := range rows {
			en := 1
			if r.Enabled != nil {
				en = *r.Enabled
			}
			if _, err := tx.Exec(`INSERT INTO oid_selections(device_id,module,oid,oid_name,metric_key,enabled,source,source_ref,verify_status,created_at)
			    VALUES(?,?,?,?,?,?,?,?,?,?)`, deviceID, module, r.OID, r.OIDName, r.MetricKey, en, r.Source, r.SourceRef, r.VerifyStatus, ts); err != nil {
				return fmt.Errorf("写勾选 %s: %w", r.OID, err)
			}
			n++
		}
		detail, _ := json.Marshal(map[string]any{"device_id": deviceID, "module": module, "count": n,
			"pending": countPending(rows)})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionOIDSelectionSave,
			TargetType: model.AuditTargetOIDSelection, TargetID: fmt.Sprintf("device:%d:module:%s", deviceID, module), Detail: detail,
		})
	})
	return n, err
}

// ReplaceOIDSelectionsByGroup 整组替换（group 维度；A2 分组勾选集，SPEC 6.2.9；审计同事务）。
func (d *DB) ReplaceOIDSelectionsByGroup(groupID int64, module string, rows []OIDSelectionInput, actor AuditActor) (int, error) {
	if groupID == 0 {
		return 0, fmt.Errorf("group_id 必填")
	}
	if module == "" {
		return 0, fmt.Errorf("module 必填")
	}
	for _, r := range rows {
		if r.OID == "" {
			return 0, fmt.Errorf("oid 必填")
		}
		if r.Source != nil && *r.Source != model.OIDSourceVendorMib && *r.Source != model.OIDSourceRFC && *r.Source != model.OIDSourceMeasured {
			return 0, fmt.Errorf("source 只许 vendor_mib|rfc|measured（6.2.3.2 三选一）")
		}
		if r.VerifyStatus != nil && *r.VerifyStatus != model.OIDVerifyVerified && *r.VerifyStatus != model.OIDVerifyPending {
			return 0, fmt.Errorf("verify_status 只许 verified|pending")
		}
	}
	n := 0
	err := d.Write(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM oid_selections WHERE group_id=? AND module=?`, groupID, module); err != nil {
			return err
		}
		ts := now()
		for _, r := range rows {
			en := 1
			if r.Enabled != nil {
				en = *r.Enabled
			}
			// device_id 恒 NULL（XOR 恰一维度；0016 CHECK 与部分唯一索引闸重）
			if _, err := tx.Exec(`INSERT INTO oid_selections(device_id,group_id,module,oid,oid_name,metric_key,enabled,source,source_ref,verify_status,created_at)
			    VALUES(NULL,?,?,?,?,?,?,?,?,?,?)`, groupID, module, r.OID, r.OIDName, r.MetricKey, en, r.Source, r.SourceRef, r.VerifyStatus, ts); err != nil {
				return fmt.Errorf("写勾选 %s: %w", r.OID, err)
			}
			n++
		}
		detail, _ := json.Marshal(map[string]any{"group_id": groupID, "module": module, "count": n,
			"pending": countPending(rows)})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionOIDSelectionSave,
			TargetType: model.AuditTargetOIDSelection, TargetID: fmt.Sprintf("group:%d:module:%s", groupID, module), Detail: detail,
		})
	})
	return n, err
}

func countPending(rows []OIDSelectionInput) int {
	c := 0
	for _, r := range rows {
		if r.VerifyStatus != nil && *r.VerifyStatus == model.OIDVerifyPending {
			c++
		}
	}
	return c
}

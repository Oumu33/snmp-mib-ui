package repo

import (
	"database/sql"
	"fmt"
	"time"
)

// UpdateDeviceSSHBinding 设备 SSH 绑定写面（0038；SSH 一键启用 SNMP）。
// credID=nil 清除绑定；port<=0 保持原值。
func (d *DB) UpdateDeviceSSHBinding(id int64, credID *int64, port int, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		var oldCred sql.NullInt64
		var oldPort int
		err := tx.QueryRow(`SELECT ssh_credential_id, COALESCE(ssh_port,22) FROM devices WHERE id=? AND deleted_at IS NULL`, id).Scan(&oldCred, &oldPort)
		if err == sql.ErrNoRows {
			return fmt.Errorf("设备 %d 不存在", id)
		}
		if err != nil {
			return err
		}
		if port <= 0 {
			port = oldPort
		}
		if _, err := tx.Exec(`UPDATE devices SET ssh_credential_id=?, ssh_port=?, updated_at=? WHERE id=?`,
			credID, port, time.Now().UnixMilli(), id); err != nil {
			return fmt.Errorf("设备 SSH 绑定更新: %w", err)
		}
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "device_ssh_binding_update",
			TargetType: "device", TargetID: fmt.Sprintf("%d", id),
			Result: "success",
			Detail: []byte(fmt.Sprintf(`{"ssh_credential_id":%s,"ssh_port":%d}`, nullIntJSON(credID), port)),
		})
	})
}

// PinDeviceSSHFingerprint 首次连接登记主机指纹（TOFU；已登记不覆盖）。
func (d *DB) PinDeviceSSHFingerprint(id int64, fingerprint string) error {
	return d.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE devices SET ssh_host_fingerprint=?, updated_at=? WHERE id=? AND (ssh_host_fingerprint IS NULL OR ssh_host_fingerprint='')`,
			fingerprint, time.Now().UnixMilli(), id)
		return err
	})
}

func nullIntJSON(v *int64) string {
	if v == nil {
		return "null"
	}
	return fmt.Sprintf("%d", *v)
}

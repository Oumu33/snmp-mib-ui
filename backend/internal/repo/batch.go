// batch.go —— 设备批量动作（D1）支撑（WP-03 T12）：tasks 表任务行留痕 + 改分组/换凭据档案的逐台写路径。
// 五护栏（SPEC 6.1.6）中数据面两项在此承载：范围快照进 task payload、逐台分类与汇总计数进 task result；
// 并发/超时/分片/错峰在 service 执行层（api/batch.go 编排）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// CreateBatchTask 落批量任务行（queued → 调用方随执行推进 running/终态）。
func (d *DB) CreateBatchTask(kind, title string, payload json.RawMessage, actor AuditActor) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		var actorID any
		if actor.ID != nil {
			actorID = *actor.ID
		}
		res, err := tx.Exec(`INSERT INTO tasks(kind,title,status,payload,created_by,created_at) VALUES(?,?, 'queued',?,?,?)`,
			kind, title, payload, actorID, now())
		if err != nil {
			return err
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionBatchAction,
			TargetType: model.AuditTargetDevice, TargetID: "batch",
			Detail: mustJSON(map[string]any{"task_id": id, "kind": kind, "title": title, "phase": "queued"}),
		})
	})
	return id, err
}

// TaskStatusOf 任务行状态读取（host-docker-install 任务的取消语义检查口：逐台执行前查，
// cancelled 即真停剩余台）。
func (d *DB) TaskStatusOf(id int64) (string, error) {
	var st string
	err := d.QueryRow(`SELECT status FROM tasks WHERE id=?`, id).Scan(&st)
	return st, err
}

// UpdateBatchTask 任务行推进（running/终态 + result 汇总；幂等键不用——批量动作无重放语义）。
func (d *DB) UpdateBatchTask(id int64, status string, result json.RawMessage, errClass, errMsg string) error {
	return d.Write(func(tx *sql.Tx) error {
		ts := now()
		var started any
		if status == model.TaskStatusRunning {
			started = ts
		}
		var finished any
		switch status {
		case model.TaskStatusSucceeded, model.TaskStatusFailed, model.TaskStatusPartial:
			finished = ts
		}
		var ec, em any
		if errClass != "" {
			ec = errClass
		}
		if errMsg != "" {
			em = errMsg
		}
		set := `status=?, progress=?`
		args := []any{status, 100}
		if started != nil {
			set += `, started_at=COALESCE(started_at,?)`
			args = append(args, started)
		}
		if finished != nil {
			set += `, finished_at=?`
			args = append(args, finished)
		}
		if result != nil {
			set += `, result=?`
			args = append(args, string(result))
		}
		if ec != nil {
			set += `, error_class=?`
			args = append(args, ec)
		}
		if em != nil {
			set += `, error_msg=?`
			args = append(args, em)
		}
		args = append(args, id)
		_, err := tx.Exec(`UPDATE tasks SET `+set+` WHERE id=?`, args...)
		return err
	})
}

// BatchSetDeviceGroup 批量改分组（单台写路径：主组 group_id 改落 + group_ids 同步 + 审计）。
func (d *DB) BatchSetDeviceGroup(deviceID, groupID int64, actor AuditActor) error {
	if _, err := d.GetDeviceFull(deviceID); err != nil {
		return err
	}
	return d.Write(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM device_groups WHERE id=?`, groupID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("分组 %d 不存在", groupID)
		}
		b, _ := json.Marshal([]int64{groupID})
		if _, err := tx.Exec(`UPDATE devices SET group_id=?, group_ids=?, updated_at=? WHERE id=? AND deleted_at IS NULL`,
			groupID, string(b), now(), deviceID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"group_id": groupID, "via": "device_batch"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionDeviceUpdate,
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", deviceID), Detail: detail,
			DiffSummary: mustJSON(map[string]any{"group_id": map[string]any{"to": groupID}}),
		})
	})
}

// BatchSetDeviceCredential 批量换凭据档案（单台写路径：kind 与设备 SNMP 版本匹配校验同建档口径 + 审计）。
func (d *DB) BatchSetDeviceCredential(deviceID, credentialID int64, snmpVersion *string, actor AuditActor) error {
	return d.Write(func(tx *sql.Tx) error {
		var kind, status string
		err := tx.QueryRow(`SELECT kind, status FROM credentials WHERE id=?`, credentialID).Scan(&kind, &status)
		if err == sql.ErrNoRows {
			return fmt.Errorf("凭据档案 %d 不存在", credentialID)
		}
		if err != nil {
			return err
		}
		if status != model.CredentialStatusActive {
			return fmt.Errorf("凭据档案 %d 已吊销", credentialID)
		}
		if kind != model.CredentialKindSNMPv2c && kind != model.CredentialKindSNMPv3 {
			return fmt.Errorf("设备采集凭据只许 SNMP 档案（kind=%s）", kind)
		}
		if snmpVersion != nil {
			want := model.CredentialKindSNMPv2c
			if *snmpVersion == "v3" {
				want = model.CredentialKindSNMPv3
			}
			if kind != want {
				return fmt.Errorf("凭据 kind=%s 与设备 SNMP 版本 %s 不匹配", kind, *snmpVersion)
			}
		}
		if _, err := tx.Exec(`UPDATE devices SET credential_id=?, updated_at=? WHERE id=? AND deleted_at IS NULL`,
			credentialID, now(), deviceID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"credential_id": credentialID, "via": "device_batch",
			"note": "改档案一处全网生效：设备下次采集即用新凭据（6.1.2 轮换口径）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionDeviceUpdate,
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", deviceID), Detail: detail,
			DiffSummary: mustJSON(map[string]any{"credential_id": map[string]any{"to": credentialID}}),
		})
	})
}

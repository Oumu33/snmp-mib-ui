// linked.go —— 双配置联动下发单数据层（P0-1，0030）：只存编排状态，
// 生成/下发动作仍走 configgen/dispatch 既有链（禁第二套执行链）。
package repo

import (
	"database/sql"
	"fmt"
)

// LinkedJob 联动单行（字段与 0030 表一一对应）。
type LinkedJob struct {
	ID                      int64  `json:"id"`
	DeviceIDs               string `json:"device_ids"`
	TargetInstanceID        int64  `json:"target_instance_id"`
	SNMPComponentVersion    int64  `json:"snmp_component_version"`
	VMagentComponentVersion int64  `json:"vmagent_component_version"`
	SNMPConfigVersionID     *int64 `json:"snmp_config_version_id"`
	VMagentConfigVersionID  *int64 `json:"vmagent_config_version_id"`
	VMagentOrderID          *int64 `json:"vmagent_order_id"`
	SNMPOrderID             *int64 `json:"snmp_order_id"`
	State                   string `json:"state"`
	Detail                  string `json:"detail"`
	CreatedBy               string `json:"created_by"`
	CreatedAt               int64  `json:"created_at"`
	UpdatedAt               int64  `json:"updated_at"`
}

const linkedCols = `id,device_ids,target_instance_id,snmp_component_version,vmagent_component_version,
	snmp_config_version_id,vmagent_config_version_id,vmagent_order_id,snmp_order_id,state,detail,created_by,created_at,updated_at`

func scanLinked(scan func(...any) error) (*LinkedJob, error) {
	j := &LinkedJob{}
	err := scan(&j.ID, &j.DeviceIDs, &j.TargetInstanceID, &j.SNMPComponentVersion, &j.VMagentComponentVersion,
		&j.SNMPConfigVersionID, &j.VMagentConfigVersionID, &j.VMagentOrderID, &j.SNMPOrderID,
		&j.State, &j.Detail, &j.CreatedBy, &j.CreatedAt, &j.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return j, nil
}

// CreateLinkedJob 建联动单（生成与首发完成后落行，状态由调用方给）。
func (d *DB) CreateLinkedJob(j *LinkedJob) (int64, error) {
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`INSERT INTO linked_dispatch_jobs(device_ids,target_instance_id,snmp_component_version,
			vmagent_component_version,snmp_config_version_id,vmagent_config_version_id,vmagent_order_id,snmp_order_id,
			state,detail,created_by,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			j.DeviceIDs, j.TargetInstanceID, j.SNMPComponentVersion, j.VMagentComponentVersion,
			j.SNMPConfigVersionID, j.VMagentConfigVersionID, j.VMagentOrderID, j.SNMPOrderID,
			j.State, j.Detail, j.CreatedBy, now(), now())
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// GetLinkedJob 读一单。
func (d *DB) GetLinkedJob(id int64) (*LinkedJob, error) {
	row := d.QueryRow(`SELECT `+linkedCols+` FROM linked_dispatch_jobs WHERE id=?`, id)
	j, err := scanLinked(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return j, err
}

// ListLinkedJobsByStates 取处于给定状态集的联动单（时序机轮询用，按 id 升序串行处理）。
func (d *DB) ListLinkedJobsByStates(states []string) ([]*LinkedJob, error) {
	if len(states) == 0 {
		return nil, nil
	}
	q := `SELECT ` + linkedCols + ` FROM linked_dispatch_jobs WHERE state IN (`
	args := make([]any, 0, len(states))
	for i, st := range states {
		if i > 0 {
			q += ","
		}
		q += "?"
		args = append(args, st)
	}
	q += `) ORDER BY id ASC`
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*LinkedJob
	for rows.Next() {
		j, err := scanLinked(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// UpdateLinkedJob 时序机推进：状态＋说明＋（可选）snmp 订单号同写。
func (d *DB) UpdateLinkedJob(id int64, state, detail string, snmpOrderID *int64) error {
	return d.Write(func(tx *sql.Tx) error {
		var err error
		if snmpOrderID != nil {
			_, err = tx.Exec(`UPDATE linked_dispatch_jobs SET state=?, detail=?, snmp_order_id=?, updated_at=? WHERE id=?`,
				state, detail, *snmpOrderID, now(), id)
		} else {
			_, err = tx.Exec(`UPDATE linked_dispatch_jobs SET state=?, detail=?, updated_at=? WHERE id=?`,
				state, detail, now(), id)
		}
		if err != nil {
			return fmt.Errorf("联动单 %d 推进失败: %w", id, err)
		}
		return nil
	})
}

// UpdateLinkedJobVM 推进联动单并回填 vmagent 订单号。
func (d *DB) UpdateLinkedJobVM(id int64, state, detail string, vmOrderID *int64) error {
	return d.Write(func(tx *sql.Tx) error {
		var err error
		if vmOrderID != nil {
			_, err = tx.Exec(`UPDATE linked_dispatch_jobs SET state=?, detail=?, vmagent_order_id=?, updated_at=? WHERE id=?`,
				state, detail, *vmOrderID, now(), id)
		} else {
			_, err = tx.Exec(`UPDATE linked_dispatch_jobs SET state=?, detail=?, updated_at=? WHERE id=?`,
				state, detail, now(), id)
		}
		if err != nil {
			return fmt.Errorf("联动单 %d 推进失败: %w", id, err)
		}
		return nil
	})
}

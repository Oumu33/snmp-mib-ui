package repo

import (
	"database/sql"

	"mibui-fusion/backend/internal/model"
)

// devices_probe.go —— H15 设备探活证据表读写（0021 device_probe_states）。

const deviceProbeCols = `device_id,method,last_probe_at,last_result,last_note,sys_uptime_ticks,consecutive_failures,updated_at`

func scanDeviceProbeState(row interface{ Scan(...any) error }) (*model.DeviceProbeState, error) {
	var st model.DeviceProbeState
	var ticks sql.NullInt64
	if err := row.Scan(&st.DeviceID, &st.Method, &st.LastProbeAt, &st.LastResult, &st.LastNote,
		&ticks, &st.ConsecutiveFailures, &st.UpdatedAt); err != nil {
		return nil, err
	}
	if ticks.Valid {
		v := ticks.Int64
		st.SysUpTimeTicks = &v
	}
	return &st, nil
}

// GetDeviceProbeState 单设备最近探活（无记录=nil,nil：从未探活，与「探活失败」严格区分）。
func (d *DB) GetDeviceProbeState(deviceID int64) (*model.DeviceProbeState, error) {
	row := d.QueryRow(`SELECT `+deviceProbeCols+` FROM device_probe_states WHERE device_id=?`, deviceID)
	st, err := scanDeviceProbeState(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return st, nil
}

// ListDeviceProbeStates 全部探活状态（调度到期判定与批量呈现用）。
func (d *DB) ListDeviceProbeStates() (map[int64]*model.DeviceProbeState, error) {
	rows, err := d.Query(`SELECT ` + deviceProbeCols + ` FROM device_probe_states`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*model.DeviceProbeState{}
	for rows.Next() {
		st, err := scanDeviceProbeState(rows)
		if err != nil {
			return nil, err
		}
		out[st.DeviceID] = st
	}
	return out, rows.Err()
}

// UpsertDeviceProbeState 落一次探活结果（consecutive_failures 由服务层按上次状态算好传入）。
func (d *DB) UpsertDeviceProbeState(st *model.DeviceProbeState) error {
	return d.Write(func(tx *sql.Tx) error {
		var ticks any
		if st.SysUpTimeTicks != nil {
			ticks = *st.SysUpTimeTicks
		}
		_, err := tx.Exec(`INSERT INTO device_probe_states(`+deviceProbeCols+`)
			VALUES(?,?,?,?,?,?,?,?)
			ON CONFLICT(device_id) DO UPDATE SET method=excluded.method,last_probe_at=excluded.last_probe_at,
			last_result=excluded.last_result,last_note=excluded.last_note,sys_uptime_ticks=excluded.sys_uptime_ticks,
			consecutive_failures=excluded.consecutive_failures,updated_at=excluded.updated_at`,
			st.DeviceID, st.Method, st.LastProbeAt, st.LastResult, st.LastNote, ticks,
			st.ConsecutiveFailures, st.UpdatedAt)
		return err
	})
}

// UpdateDeviceStatusFromProbe 探活结果回填 devices.status/last_seen_at（F-D2）：
// 设备页读 devices 存储字段，此前探活结果只落证据表、无人回填，设备状态恒未知。
// status 恒写；last_seen_at 仅在设备被确认存活时（seenAt 非 nil）推进，失败轮次
// 不覆盖既有值。不动 updated_at（探活是观测回填、非档案编辑）。
func (d *DB) UpdateDeviceStatusFromProbe(deviceID int64, status string, seenAt *int64) error {
	return d.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE devices SET status=?, last_seen_at=COALESCE(?, last_seen_at) WHERE id=? AND deleted_at IS NULL`,
			status, seenAt, deviceID)
		return err
	})
}

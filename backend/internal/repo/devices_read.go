// devices_read.go —— 设备档案读取（6.1.1 全列出参；WP-03）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// deviceFullCols 设备档案全列 SELECT 清单（与 0001 devices 表列序一致；禁 SELECT *）。
// 0032 起追加 gnmi_* 三列（原 0030 撞号改号）（ZV392 包件三，设备级 gNMI 订阅档案；全可空，NULL→nil 零回归）。
const deviceFullCols = `id,name,mgmt_ip,business_ip,sys_object_id,sys_descr,COALESCE(vendor,''),COALESCE(model,''),firmware,serial_number,
COALESCE(device_type,''),group_id,group_ids,COALESCE(site,''),snmp_version,credential_id,host_id,collector_instance_id,COALESCE(data_mode,''),
collect_interval_sec,COALESCE(collect_tier,''),mib_match_status,v3_verify_status,ifindex_persistent,
maintenance_start_at,maintenance_end_at,maintenance_reason,trap_target,trap_enabled,syslog_transport,
syslog_configured,last_log_received_at,COALESCE(onboarding_status,'incomplete'),onboarding_missing_steps,onboarding_baseline_ref,
last_walk_ref,config_backup_ref,gnmi_address,gnmi_encoding,gnmi_subscriptions,COALESCE(port,161),COALESCE(status,'unknown'),first_seen_at,last_seen_at,created_at,updated_at,COALESCE(offline_by_design,0),COALESCE(offline_cycle_sec,0),ssh_credential_id,COALESCE(ssh_port,22),ssh_host_fingerprint`

// scanDeviceFull 全列扫描（含 NULL→指针归一；GroupIDs/OnboardingMissing 结构化 JSON 空出 null）。
func scanDeviceFull(scan func(...any) error) (*model.Device, error) {
	var dev model.Device
	var bi, objid, descr, fw, serial sql.NullString
	var gid, credID, hid, instID sql.NullInt64
	var groupIDs, missing sql.NullString
	var snmpVer, mibMatch, v3Verify, ifidx sql.NullString
	var mReason, trapTarget, syslogTr, baselineRef, walkRef, backupRef, gnmiAddr, gnmiEnc sql.NullString
	var gnmiSubs sql.NullString
	var mStart, mEnd, lastLog sql.NullInt64
	var interval sql.NullInt64
	var firstSeen, lastSeen sql.NullInt64
	var offlineByDesign, offlineCycleSec int
	var sshCredID sql.NullInt64
	var sshFingerprint sql.NullString
	err := scan(&dev.ID, &dev.Name, &dev.MgmtIP, &bi, &objid, &descr, &dev.Vendor, &dev.Model, &fw, &serial,
		&dev.DeviceType, &gid, &groupIDs, &dev.Site, &snmpVer, &credID, &hid, &instID, &dev.DataMode,
		&interval, &dev.CollectTier, &mibMatch, &v3Verify, &ifidx,
		&mStart, &mEnd, &mReason, &trapTarget, &dev.TrapEnabled, &syslogTr,
		&dev.SyslogConfigured, &lastLog, &dev.OnboardingStatus, &missing, &baselineRef,
		&walkRef, &backupRef, &gnmiAddr, &gnmiEnc, &gnmiSubs, &dev.Port, &dev.Status, &firstSeen, &lastSeen, &dev.CreatedAt, &dev.UpdatedAt,
		&offlineByDesign, &offlineCycleSec, &sshCredID, &dev.SSHPort, &sshFingerprint)
	if err != nil {
		return nil, err
	}
	nullStr := func(n sql.NullString) *string {
		if n.Valid {
			s := n.String
			return &s
		}
		return nil
	}
	nullI64 := func(n sql.NullInt64) *int64 {
		if n.Valid {
			v := n.Int64
			return &v
		}
		return nil
	}
	dev.BusinessIP, dev.SysObjectID, dev.SysDescr, dev.Firmware, dev.SerialNumber = nullStr(bi), nullStr(objid), nullStr(descr), nullStr(fw), nullStr(serial)
	dev.GroupID, dev.CredentialID, dev.HostID, dev.CollectorInstanceID = nullI64(gid), nullI64(credID), nullI64(hid), nullI64(instID)
	if groupIDs.Valid && groupIDs.String != "" {
		dev.GroupIDs = json.RawMessage(groupIDs.String)
	}
	dev.SnmpVersion, dev.MibMatchStatus, dev.V3VerifyStatus, dev.IfindexPersistent = nullStr(snmpVer), nullStr(mibMatch), nullStr(v3Verify), nullStr(ifidx)
	dev.MaintenanceStartAt, dev.MaintenanceEndAt, dev.MaintenanceReason = nullI64(mStart), nullI64(mEnd), nullStr(mReason)
	dev.TrapTarget, dev.SyslogTransport, dev.LastLogReceivedAt = nullStr(trapTarget), nullStr(syslogTr), nullI64(lastLog)
	dev.OnboardingBaselineRef, dev.LastWalkRef, dev.ConfigBackupRef = nullStr(baselineRef), nullStr(walkRef), nullStr(backupRef)
	// 0030：gNMI 订阅档案三列（NULL→nil；订阅集 JSON 空出 null，与 GroupIDs 同法）
	dev.GnmiAddress, dev.GnmiEncoding = nullStr(gnmiAddr), nullStr(gnmiEnc)
	if gnmiSubs.Valid && gnmiSubs.String != "" {
		dev.GnmiSubscriptions = json.RawMessage(gnmiSubs.String)
	}
	if len(dev.GnmiSubscriptions) == 0 {
		dev.GnmiSubscriptions = json.RawMessage("null")
	}
	if interval.Valid {
		v := int(interval.Int64)
		dev.CollectIntervalSec = &v
	}
	// 0037：设计下线登记（/B.10；0/未登记 → false/0 零回归）
	dev.OfflineByDesign = offlineByDesign != 0
	dev.OfflineCycleSec = offlineCycleSec
	dev.SSHCredentialID = nullI64(sshCredID)
	dev.SSHHostFingerprint = nullStr(sshFingerprint)
	dev.FirstSeenAt, dev.LastSeenAt = nullI64(firstSeen), nullI64(lastSeen)
	if len(dev.GroupIDs) == 0 {
		dev.GroupIDs = json.RawMessage("null")
	}
	if missing.Valid && missing.String != "" {
		dev.OnboardingMissing = json.RawMessage(missing.String)
	}
	if len(dev.OnboardingMissing) == 0 {
		dev.OnboardingMissing = json.RawMessage("null")
	}
	return &dev, nil
}

// GetDeviceFull 单设备档案查询（6.1.1 全列）。
func (d *DB) GetDeviceFull(id int64) (*model.Device, error) {
	row := d.QueryRow(`SELECT `+deviceFullCols+` FROM devices WHERE id=? AND deleted_at IS NULL`, id)
	dev, err := scanDeviceFull(row.Scan)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return dev, nil
}

// ListDevicesFull 设备清单（6.1.1 全列；T6 完整分页随其批次扩展）。
func (d *DB) ListDevicesFull() ([]model.Device, error) {
	rows, err := d.Query(`SELECT ` + deviceFullCols + ` FROM devices WHERE deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Device{}
	for rows.Next() {
		dev, err := scanDeviceFull(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *dev)
	}
	return out, rows.Err()
}

// ListDeviceIDsByCollector 某采集实例名下现存设备 ID（未软删；合并口径的 full-scope
// 判定事实源——vmagent 版本是否覆盖该 exporter 全部在册设备）。
func (d *DB) ListDeviceIDsByCollector(instanceID int64) ([]int64, error) {
	rows, err := d.Query(`SELECT id FROM devices WHERE collector_instance_id=? AND deleted_at IS NULL ORDER BY id`, instanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// DevicesDataTime 设备域数据时刻（devices/device_ports/oid_selections 三表最新写入）。
func (d *DB) DevicesDataTime() (int64, error) {
	return d.dataTimeOf("devices", "device_ports", "oid_selections")
}

// CredentialsDataTime 凭据域数据时刻。
func (d *DB) CredentialsDataTime() (int64, error) {
	return d.dataTimeOf("credentials")
}

// V3VerificationDataTime / OIDSelectionDataTime 出参用数据时刻（包外可用包装）。
func (d *DB) TableDataTime(table string, more ...string) (int64, error) {
	return d.dataTimeOf(table, more...)
}

// dataTimeOf 通用数据时刻（取表集最新 created_at/updated_at 大者；与 RegistryDataTime 同口径）。
// 逐表按实际列探测（device_ports 无 created_at、oid_selections 无 updated_at 等——缺失列跳过）。
func (d *DB) dataTimeOf(table string, more ...string) (int64, error) {
	ts := []sql.NullInt64{}
	tables := append([]string{table}, more...)
	for _, t := range tables {
		cols := map[string]bool{}
		rows, err := d.Query(`SELECT name FROM pragma_table_info('` + t + `')`)
		if err != nil {
			return 0, err
		}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err == nil {
				cols[n] = true
			}
		}
		rows.Close()
		sel, args := []string{}, []any{}
		if cols["created_at"] {
			sel = append(sel, "COALESCE(MAX(created_at),0)")
		}
		if cols["updated_at"] {
			sel = append(sel, "COALESCE(MAX(updated_at),0)")
		}
		if len(sel) == 0 {
			continue
		}
		qrows, err := d.Query(`SELECT `+strings.Join(sel, ",")+` FROM `+t, args...)
		if err != nil {
			return 0, err
		}
		if qrows.Next() {
			vals := make([]sql.NullInt64, len(sel))
			ptrs := make([]any, len(sel))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := qrows.Scan(ptrs...); err != nil {
				qrows.Close()
				return 0, err
			}
			ts = append(ts, vals...)
		}
		qrows.Close()
	}
	return maxNonNull(ts...), nil
}

// HostMgmtIP 主机管理 IP（生成引擎端点产出用）。
func (d *DB) HostMgmtIP(hostID int64) (string, error) {
	var ip sql.NullString
	err := d.QueryRow(`SELECT mgmt_ip FROM hosts WHERE id=? AND deleted_at IS NULL`, hostID).Scan(&ip)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("主机 %d 不存在", hostID)
	}
	if err != nil {
		return "", err
	}
	if !ip.Valid || ip.String == "" {
		return "", fmt.Errorf("主机 %d 未登记管理 IP", hostID)
	}
	return ip.String, nil
}

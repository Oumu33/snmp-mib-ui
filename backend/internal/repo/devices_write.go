// devices_write.go —— 设备档案写路径（A10 最小集：建档 + 采集归属编辑；完整 CRUD/CSV 归 T6 完整批次）。
// 采集归属唯一性（6.3.3）：host_id + collector_instance_id 单值字段，结构上防双采；
// 归属编辑校验：主机须已纳管、实例须采集类组件实例、凭据须存在且 kind 匹配 SNMP 版本。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// DeviceWriteParams 设备建档/改档入参（字段=6.1.1 分组；v3_verify_status 只由登记表推导，不收写参数）。
type DeviceWriteParams struct {
	Name         string
	MgmtIP       string
	BusinessIP   *string
	Vendor       string
	Model        string
	Firmware     *string
	DeviceType   string
	Site         string
	GroupID      *int64
	SnmpVersion  *string
	CredentialID *int64
	Port         int
	// 采集归属（可编辑字段）
	HostID              *int64
	CollectorInstanceID *int64
	DataMode            string
	CollectTier         string
	CollectIntervalSec  *int
	// 设计下线登记（0037，/B.10；nil=不改——最小集语义与全文件一致）
	OfflineByDesign *bool
	OfflineCycleSec *int
}

// CreateDeviceWithAudit 建档（导入侧最小集；CSV/向导归 T6/T9 完整批次；新建一律纳管未完成 + 状态 unknown）。
func (d *DB) CreateDeviceWithAudit(p DeviceWriteParams, actor AuditActor) (int64, error) {
	if p.Name == "" || p.MgmtIP == "" {
		return 0, fmt.Errorf("设备名与管理 IP 必填")
	}
	if p.Port == 0 {
		p.Port = 161
	}
	if p.SnmpVersion != nil && *p.SnmpVersion != "v1" && *p.SnmpVersion != "v2c" && *p.SnmpVersion != "v3" {
		return 0, fmt.Errorf("SNMP 版本只许 v1|v2c|v3")
	}
	// 采集档位枚举闸（修复记录 #4，fulltest-mib）：写侧三口（create/update/CSV）同一权威，
	// 垃圾档位禁入库——故障不许延迟到生成链再爆（configgen 只认 core|aggregation|access，6.1.1）
	if p.CollectTier != "" && !collectTierLegal(p.CollectTier) {
		return 0, fmt.Errorf("collect_tier 值非法 %q（合法 core|aggregation|access，6.1.1）", p.CollectTier)
	}
	var id int64
	err := d.Write(func(tx *sql.Tx) error {
		if p.CredentialID != nil {
			var kind string
			err := tx.QueryRow(`SELECT kind FROM credentials WHERE id=? AND status='active'`, *p.CredentialID).Scan(&kind)
			if err == sql.ErrNoRows {
				return fmt.Errorf("凭据档案 %d 不存在或已吊销（422 invalid_reference）", *p.CredentialID)
			}
			if err != nil {
				return err
			}
			if kind != model.CredentialKindSNMPv2c && kind != model.CredentialKindSNMPv3 {
				return fmt.Errorf("设备采集凭据只许引用 SNMP 档案（kind=%s）", kind)
			}
			if p.SnmpVersion != nil {
				want := model.CredentialKindSNMPv2c
				if *p.SnmpVersion == "v3" {
					want = model.CredentialKindSNMPv3
				}
				if kind != want {
					return fmt.Errorf("凭据档案 kind=%s 与设备 SNMP 版本 %s 不匹配", kind, *p.SnmpVersion)
				}
			}
		}
		if p.GroupID != nil {
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM device_groups WHERE id=?`, *p.GroupID).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				return fmt.Errorf("分组 %d 不存在（422 invalid_reference）", *p.GroupID)
			}
		}
		// 修复记录 #3（fulltest-mib）：归属字段写闸（建档/改档共用 validateDeviceAttribution），
		// 原先 create 漏校验+INSERT 漏三列：归属参数静默丢弃且非法引用 201 落库，与 PUT 422 口径不一致。
		if err := validateDeviceAttribution(d, tx, p); err != nil {
			return err
		}
		var groupIDs any
		if p.GroupID != nil {
			b, _ := json.Marshal([]int64{*p.GroupID})
			groupIDs = string(b)
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO devices(name,mgmt_ip,business_ip,vendor,model,firmware,device_type,group_id,group_ids,site,
		    snmp_version,credential_id,port,collect_tier,data_mode,host_id,collector_instance_id,collect_interval_sec,onboarding_status,status,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,'incomplete',?,?,?)`,
			p.Name, p.MgmtIP, p.BusinessIP, p.Vendor, p.Model, p.Firmware, p.DeviceType, p.GroupID, groupIDs, p.Site,
			p.SnmpVersion, p.CredentialID, p.Port, tierOrDefault(p.CollectTier), tierOrDefaultDataMode(p.DataMode),
			p.HostID, p.CollectorInstanceID, p.CollectIntervalSec, model.DeviceUnknown, ts, ts)
		if err != nil {
			return fmt.Errorf("建设备 %s: %w（管理 IP 重复会被部分唯一索引拒绝）", p.Name, err)
		}
		if id, err = res.LastInsertId(); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"name": p.Name, "mgmt_ip": p.MgmtIP,
			"onboarding_status": model.OnboardingIncomplete, "note": "导入/建档一律纳管未完成（6.1.4）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "device_create",
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", id), Detail: detail,
		})
	})
	return id, err
}

// UpdateDeviceWithAudit 改档（身份组 + 采集归属；固件变更另落 firmware_change 审计行——DESIGN §3.10）。
func (d *DB) UpdateDeviceWithAudit(id int64, p DeviceWriteParams, actor AuditActor) (*model.Device, error) {
	old, err := d.GetDeviceFull(id)
	if err != nil {
		return nil, err
	}
	if old == nil {
		return nil, nil
	}
	if p.SnmpVersion != nil && *p.SnmpVersion != "v1" && *p.SnmpVersion != "v2c" && *p.SnmpVersion != "v3" {
		return nil, fmt.Errorf("SNMP 版本只许 v1|v2c|v3")
	}
	// 采集档位枚举闸（修复记录 #4，fulltest-mib）：与建档同口径，显式传值才校验（空=不改）
	if p.CollectTier != "" && !collectTierLegal(p.CollectTier) {
		return nil, fmt.Errorf("collect_tier 值非法 %q（合法 core|aggregation|access，6.1.1）", p.CollectTier)
	}
	err = d.Write(func(tx *sql.Tx) error {
		if p.CredentialID != nil {
			var kind string
			err := tx.QueryRow(`SELECT kind FROM credentials WHERE id=? AND status='active'`, *p.CredentialID).Scan(&kind)
			if err == sql.ErrNoRows {
				return fmt.Errorf("凭据档案 %d 不存在或已吊销（422 invalid_reference）", *p.CredentialID)
			}
			if err != nil {
				return err
			}
			if p.SnmpVersion != nil {
				want := model.CredentialKindSNMPv2c
				if *p.SnmpVersion == "v3" {
					want = model.CredentialKindSNMPv3
				}
				if kind != want {
					return fmt.Errorf("凭据档案 kind=%s 与设备 SNMP 版本 %s 不匹配", kind, *p.SnmpVersion)
				}
			}
		}
		// 修复记录 #3（fulltest-mib）：与建档同闸（原 Update 内联校验原样搬移，语义零变化）。
		if err := validateDeviceAttribution(d, tx, p); err != nil {
			return err
		}
		set, args := []string{}, []any{}
		add := func(col string, v any) { set = append(set, col+"=?"); args = append(args, v) }
		addStr := func(col string, p *string, old string) {
			if p != nil {
				add(col, *p)
			} else if old != "" && p == nil {
				// 未传不覆盖（最小集语义：显式字段才改）
			}
		}
		_ = addStr
		if p.Name != "" {
			add("name", p.Name)
		}
		if p.MgmtIP != "" {
			add("mgmt_ip", p.MgmtIP)
		}
		if p.BusinessIP != nil {
			add("business_ip", *p.BusinessIP)
		}
		if p.Vendor != "" {
			add("vendor", p.Vendor)
		}
		if p.Model != "" {
			add("model", p.Model)
		}
		if p.Firmware != nil {
			add("firmware", *p.Firmware)
		}
		if p.DeviceType != "" {
			add("device_type", p.DeviceType)
		}
		if p.Site != "" {
			add("site", p.Site)
		}
		if p.GroupID != nil {
			add("group_id", *p.GroupID)
			b, _ := json.Marshal([]int64{*p.GroupID})
			add("group_ids", string(b))
		}
		if p.SnmpVersion != nil {
			add("snmp_version", *p.SnmpVersion)
		}
		if p.CredentialID != nil {
			add("credential_id", *p.CredentialID)
		}
		if p.Port != 0 {
			add("port", p.Port)
		}
		if p.HostID != nil {
			add("host_id", *p.HostID)
		}
		if p.CollectorInstanceID != nil {
			add("collector_instance_id", *p.CollectorInstanceID)
		}
		if p.DataMode != "" {
			add("data_mode", p.DataMode)
		}
		if p.CollectTier != "" {
			add("collect_tier", p.CollectTier)
		}
		if p.CollectIntervalSec != nil {
			add("collect_interval_sec", *p.CollectIntervalSec)
		}
		if p.OfflineByDesign != nil {
			v := 0
			if *p.OfflineByDesign {
				v = 1
			}
			add("offline_by_design", v)
		}
		if p.OfflineCycleSec != nil {
			add("offline_cycle_sec", *p.OfflineCycleSec)
		}
		if len(set) == 0 {
			return fmt.Errorf("无可更新字段")
		}
		set = append(set, "updated_at=?")
		args = append(args, now(), id)
		if _, err := tx.Exec(`UPDATE devices SET `+joinComma(set)+` WHERE id=? AND deleted_at IS NULL`, args...); err != nil {
			return fmt.Errorf("改设备 %d: %w", id, err)
		}
		// 字段级 diff_summary（同 hosts 口径）
		nd, err := scanDeviceFullTx(tx, id)
		if err != nil {
			return err
		}
		diff := deviceDiff(old, nd)
		detail, _ := json.Marshal(map[string]any{"fields": diff})
		if err := appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionDeviceUpdate,
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", id), Detail: detail,
			DiffSummary: mustJSON(diff),
		}); err != nil {
			return err
		}
		// 固件变更留历史（DESIGN §3.10：firmware 现值 + audit action=firmware_change 留历史）
		if p.Firmware != nil && old.Firmware != nil && *p.Firmware != *old.Firmware {
			fw, _ := json.Marshal(map[string]any{"from": *old.Firmware, "to": *p.Firmware,
				"note": "固件版本变化时刻是漂移检测与根因定位的触发证据（6.1.1）"})
			return appendAuditTx(tx, AuditEntry{
				ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionFirmwareChange,
				TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", id), Detail: fw,
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return d.GetDeviceFull(id)
}

// collectTierLegal 采集档位枚举（修复记录 #4，fulltest-mib）：写侧三口共用权威，
// 合法值与 configgen plan 层一致（core|aggregation|access——6.1.1）。
func collectTierLegal(t string) bool {
	return t == model.CollectTierCore || t == model.CollectTierAgg || t == model.CollectTierAccess
}

func tierOrDefault(t string) string {
	if t == "" {
		return model.CollectTierAccess
	}
	return t
}

func tierOrDefaultDataMode(t string) string {
	if t == "" {
		return model.DataModePull
	}
	return t
}

func joinComma(ss []string) string {
	out := ""
	for i, s := range ss {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out
}

func scanDeviceFullTx(tx *sql.Tx, id int64) (*model.Device, error) {
	row := tx.QueryRow(`SELECT `+deviceFullCols+` FROM devices WHERE id=?`, id)
	return scanDeviceFull(row.Scan)
}

// deviceDiff 字段级 from/to（演示与真实档案同口径；只记业务字段）。
func deviceDiff(old, new *model.Device) map[string]any {
	d := map[string]any{}
	pair := func(col string, a, b any, changed bool) {
		if changed {
			d[col] = map[string]any{"from": a, "to": b}
		}
	}
	pair("name", old.Name, new.Name, old.Name != new.Name)
	pair("mgmt_ip", old.MgmtIP, new.MgmtIP, old.MgmtIP != new.MgmtIP)
	pair("vendor", old.Vendor, new.Vendor, old.Vendor != new.Vendor)
	pair("model", old.Model, new.Model, old.Model != new.Model)
	str := func(s *string) any {
		if s == nil {
			return nil
		}
		return *s
	}
	pair("firmware", str(old.Firmware), str(new.Firmware), str(old.Firmware) != str(new.Firmware))
	pair("snmp_version", str(old.SnmpVersion), str(new.SnmpVersion), str(old.SnmpVersion) != str(new.SnmpVersion))
	i64 := func(p *int64) any {
		if p == nil {
			return nil
		}
		return *p
	}
	pair("credential_id", i64(old.CredentialID), i64(new.CredentialID), i64(old.CredentialID) != i64(new.CredentialID))
	pair("host_id", i64(old.HostID), i64(new.HostID), i64(old.HostID) != i64(new.HostID))
	pair("collector_instance_id", i64(old.CollectorInstanceID), i64(new.CollectorInstanceID), i64(old.CollectorInstanceID) != i64(new.CollectorInstanceID))
	pair("data_mode", old.DataMode, new.DataMode, old.DataMode != new.DataMode)
	pair("collect_tier", old.CollectTier, new.CollectTier, old.CollectTier != new.CollectTier)
	i := func(p *int) any {
		if p == nil {
			return nil
		}
		return *p
	}
	pair("collect_interval_sec", i(old.CollectIntervalSec), i(new.CollectIntervalSec), i(old.CollectIntervalSec) != i(new.CollectIntervalSec))
	pair("offline_by_design", old.OfflineByDesign, new.OfflineByDesign, old.OfflineByDesign != new.OfflineByDesign)
	pair("offline_cycle_sec", old.OfflineCycleSec, new.OfflineCycleSec, old.OfflineCycleSec != new.OfflineCycleSec)
	return d
}

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// validateDeviceAttribution 设备归属写闸（修复记录 #3，fulltest-mib）：建档/改档共用同一权威——主机已纳管未退役、实例采集类。
func validateDeviceAttribution(d *DB, tx *sql.Tx, p DeviceWriteParams) error {
	if p.HostID != nil {
		exists, retired, err := d.HostExistsAny(*p.HostID)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("采集主机 %d 不存在（未纳管主机不可引用，422 host_not_managed）", *p.HostID)
		}
		if retired {
			return fmt.Errorf("采集主机 %d 已退役（不可引用）", *p.HostID)
		}
	}
	if p.CollectorInstanceID != nil {
		var cat string
		var dma int
		err := tx.QueryRow(`SELECT c.category, c.data_mode_applies FROM component_instances i
		    JOIN components c ON c.id=i.component_id WHERE i.id=?`, *p.CollectorInstanceID).Scan(&cat, &dma)
		if err == sql.ErrNoRows {
			return fmt.Errorf("采集器实例 %d 不存在（422 invalid_reference）", *p.CollectorInstanceID)
		}
		if err != nil {
			return err
		}
		// 采集类判定：SNMP exporter（category=snmp）或双模采集器（data_mode_applies=1）
		if cat != model.CategorySNMP && dma != 1 {
			return fmt.Errorf("实例 %d 非采集类组件实例（category=%s，data_mode_applies=%d），不可作采集归属（422）",
				*p.CollectorInstanceID, cat, dma)
		}
	}
	return nil
}

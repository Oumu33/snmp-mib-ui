// onboard.go —— 设备纳管向导 + 端口级视图 repo 侧（WP-03 遗留补完线 devicepage）：
// ① onboarding 落档写通道（onboarding_status/onboarding_missing_steps/留底组引用/mib_match_status/
//
//	ifindex_persistent/身份回填——建档与 CSV 导入恒 incomplete（6.1.4），完成态只许经向导落档链写入）；
//
// ② device_ports 端口快照 upsert 与查询（B12；ifLastChange→真实时刻换算在 API 层完成后落库）；
// ③ MIB—固件基线匹配查询（6.1.5 步4：匹配不上标红阻断默认集生成）。
package repo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// ErrDeviceNotFound 设备不存在或已软删（调用方映射 404）。
var ErrDeviceNotFound = errors.New("device_not_found")

// OnboardingWriteParams 向导落档写参（只覆盖纳管链字段；身份/采集组常规字段走既有 UpdateDeviceWithAudit）。
type OnboardingWriteParams struct {
	Status       string   // complete|incomplete（缺步清单非空禁落 complete——6.1.5 七步全过才算完成）
	MissingSteps []string // 缺步清单（服务端逐项实测推导，不收客户端报文）
	BaselineRef  *string  // 第七步基线 walk 留底引用（存引用不存正文——6.1.1 留底组）
	WalkRef      *string
	MibMatch     *string // matched|unmatched（recheck_pending 留给固件变更复核链）
	Ifindex      *string // enabled|disabled|unconfirmed（步3 确认动作落档）
	Identity     *IdentityBackfill
}

// IdentityBackfill 身份组回填（6.1.5 步3：GET sysObjectID+sysDescr 实测值回填；厂商仅在档案为空时补）。
type IdentityBackfill struct {
	SysObjectID *string
	SysDescr    *string
	Vendor      *string // 仅当档案 vendor 为空才写（人工已填优先，不许实测值静默覆盖）
}

// SetDeviceOnboardingWithAudit 落档写通道（业务写与审计同事务；missing_steps 序列化 JSON）。
func (d *DB) SetDeviceOnboardingWithAudit(deviceID int64, p OnboardingWriteParams, actor AuditActor) (*model.Device, error) {
	if p.Status != model.OnboardingComplete && p.Status != model.OnboardingIncomplete {
		return nil, fmt.Errorf("onboarding_status 只许 complete|incomplete")
	}
	if p.Status == model.OnboardingComplete && len(p.MissingSteps) > 0 {
		return nil, fmt.Errorf("缺步清单非空禁落 complete（6.1.5：七步全过才算纳管完成）")
	}
	missing := json.RawMessage("null")
	if len(p.MissingSteps) > 0 {
		b, _ := json.Marshal(p.MissingSteps)
		missing = b
	}
	err := d.Write(func(tx *sql.Tx) error {
		set := []string{"onboarding_status=?", "onboarding_missing_steps=?"}
		args := []any{p.Status, string(missing)}
		if p.BaselineRef != nil {
			set = append(set, "onboarding_baseline_ref=?")
			args = append(args, *p.BaselineRef)
		}
		if p.WalkRef != nil {
			set = append(set, "last_walk_ref=?")
			args = append(args, *p.WalkRef)
		}
		if p.MibMatch != nil {
			set = append(set, "mib_match_status=?")
			args = append(args, *p.MibMatch)
		}
		if p.Ifindex != nil {
			set = append(set, "ifindex_persistent=?")
			args = append(args, *p.Ifindex)
		}
		if p.Identity != nil {
			if p.Identity.SysObjectID != nil {
				set = append(set, "sys_object_id=?")
				args = append(args, *p.Identity.SysObjectID)
			}
			if p.Identity.SysDescr != nil {
				set = append(set, "sys_descr=?")
				args = append(args, *p.Identity.SysDescr)
			}
			if p.Identity.Vendor != nil {
				set = append(set, "vendor=?")
				args = append(args, *p.Identity.Vendor)
			}
		}
		set = append(set, "updated_at=?")
		args = append(args, now(), deviceID)
		res, err := tx.Exec(`UPDATE devices SET `+strings.Join(set, ",")+` WHERE id=? AND deleted_at IS NULL`, args...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrDeviceNotFound
		}
		detail, _ := json.Marshal(map[string]any{
			"onboarding_status": p.Status, "onboarding_missing_steps": p.MissingSteps,
			"identity_backfilled": p.Identity != nil, "source": "onboard_wizard"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "device_onboard",
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", deviceID), Detail: detail,
		})
	})
	if err != nil {
		if errors.Is(err, ErrDeviceNotFound) {
			return nil, err
		}
		return nil, err
	}
	return d.GetDeviceFull(deviceID)
}

// DevicePortRow device_ports 行（DESIGN §3.3 全列口径；无 id——唯一键 device_id+if_index 承载）。
type DevicePortRow struct {
	DeviceID     int64
	IfIndex      int64
	IfName       *string // 归一化后；归一化失败留 nil 并留痕（禁静默改名）
	IfDescr      *string
	OperStatus   *string // up|down|testing|unknown|dormant|notPresent|lowerLayerDown
	AdminStatus  *string // up|down|testing
	SpeedBPS     *int64  // NULL 允许；缺失禁 0（DESIGN §3.3）
	LastChangeAt *int64  // ifLastChange×sysUpTime 换算后的 Unix 毫秒；boot 前变更无从换算→NULL
	UpdatedAt    int64
}

// UpsertDevicePorts 端口快照落库（唯一键 device_id+if_index 整行覆盖）。
func (d *DB) UpsertDevicePorts(deviceID int64, rows []DevicePortRow) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	n := 0
	err := d.Write(func(tx *sql.Tx) error {
		ts := now()
		for _, r := range rows {
			_, err := tx.Exec(`INSERT INTO device_ports(device_id,if_index,if_name,if_descr,oper_status,admin_status,speed_bps,last_change_at,updated_at)
			    VALUES(?,?,?,?,?,?,?,?,?)
			    ON CONFLICT(device_id,if_index) DO UPDATE SET
			      if_name=excluded.if_name, if_descr=excluded.if_descr, oper_status=excluded.oper_status,
			      admin_status=excluded.admin_status, speed_bps=excluded.speed_bps,
			      last_change_at=excluded.last_change_at, updated_at=excluded.updated_at`,
				r.DeviceID, r.IfIndex, r.IfName, r.IfDescr, r.OperStatus, r.AdminStatus, r.SpeedBPS, r.LastChangeAt, ts)
			if err != nil {
				return fmt.Errorf("upsert device_ports ifIndex=%d: %w", r.IfIndex, err)
			}
			n++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

// ListDevicePorts 存量端口快照查询（status 过滤：all|up|down|testing|other）。
func (d *DB) ListDevicePorts(deviceID int64, status string) ([]DevicePortRow, error) {
	q := `SELECT device_id,if_index,if_name,if_descr,oper_status,admin_status,speed_bps,last_change_at,updated_at
	    FROM device_ports WHERE device_id=?`
	switch status {
	case "", "all":
	case "up", "down", "testing":
		q += fmt.Sprintf(` AND oper_status='%s'`, status)
	case "other":
		q += ` AND oper_status IS NOT NULL AND oper_status NOT IN ('up','down','testing')`
	default:
		return nil, fmt.Errorf("status 只许 all|up|down|testing|other（got %q）", status)
	}
	q += ` ORDER BY if_index`
	rows, err := d.Query(q, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DevicePortRow{}
	for rows.Next() {
		var r DevicePortRow
		var name, descr, oper, admin sql.NullString
		var speed, lastChange sql.NullInt64
		if err := rows.Scan(&r.DeviceID, &r.IfIndex, &name, &descr, &oper, &admin, &speed, &lastChange, &r.UpdatedAt); err != nil {
			return nil, err
		}
		ns := func(n sql.NullString) *string {
			if n.Valid {
				v := n.String
				return &v
			}
			return nil
		}
		ni := func(n sql.NullInt64) *int64 {
			if n.Valid {
				v := n.Int64
				return &v
			}
			return nil
		}
		r.IfName, r.IfDescr, r.OperStatus, r.AdminStatus = ns(name), ns(descr), ns(oper), ns(admin)
		r.SpeedBPS, r.LastChangeAt = ni(speed), ni(lastChange)
		out = append(out, r)
	}
	return out, rows.Err()
}

// MatchMibBaseline MIB—固件基线匹配（6.1.5 步4）：按（厂商,型号）查登记表；
// 设备固件非空且登记行 firmware_range 非空时做包含匹配（firmware_range 为文本口径，非区间）。
// 命中多行取优先级：固件范围限定且命中 > 不限固件；同优先级 measured 证据等级优先
// （禁拿文档列冒充实测列——6.2.4），再同级取最新。
// 型号未回填返回 ErrModelMissing（调用方按 pending_identity 呈现）。
func (d *DB) MatchMibBaseline(vendor, modelName, firmware string) (*model.MibFirmwareBaseline, error) {
	if vendor == "" || modelName == "" {
		return nil, ErrModelMissing
	}
	rows, err := d.Query(`SELECT id,vendor,model,firmware_range,mib_package_id,source_level,doc_evidence,measured_evidence,measured_filled,created_at
	    FROM mib_firmware_baselines WHERE vendor=? AND model=? ORDER BY id DESC`, vendor, modelName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var best *model.MibFirmwareBaseline
	bestScoped := false
	rank := func(sourceLevel string, scoped bool) int {
		r := 0
		if scoped {
			r += 2
		}
		if sourceLevel == "measured" {
			r++
		}
		return r
	}
	for rows.Next() {
		var b model.MibFirmwareBaseline
		var fw, doc, measured sql.NullString
		var pkg sql.NullInt64
		if err := rows.Scan(&b.ID, &b.Vendor, &b.Model, &fw, &pkg, &b.SourceLevel, &doc, &measured, &b.MeasuredFilled, &b.CreatedAt); err != nil {
			return nil, err
		}
		b.FirmwareRange, b.MibPackageID = nullStrPtr(fw), nullInt64Ptr(pkg)
		b.DocEvidence, b.MeasuredEvidence = nullStrPtr(doc), nullStrPtr(measured)
		scoped := false
		if fw.Valid && fw.String != "" {
			if firmware == "" || !strings.Contains(fw.String, firmware) {
				continue // 固件范围声明了但本机固件未回填/不含——该行不匹配
			}
			scoped = true
		}
		if best == nil || rank(b.SourceLevel, scoped) > rank(best.SourceLevel, bestScoped) {
			cp := b
			bestScoped = scoped
			best = &cp
		}
	}
	return best, rows.Err()
}

// ErrModelMissing MIB 匹配前置缺失：厂商/型号未回填（身份识别未完成）。
var ErrModelMissing = errors.New("model_missing")

func nullStrPtr(n sql.NullString) *string {
	if n.Valid {
		v := n.String
		return &v
	}
	return nil
}

func nullInt64Ptr(n sql.NullInt64) *int64 {
	if n.Valid {
		v := n.Int64
		return &v
	}
	return nil
}

// gnmi.go —— 设备级 gNMI 订阅档案（ZV392 包件三，0030 迁移三列）：类型、解析与写面。
// 档案是 configgen telegraf 引擎 inputs.gnmi 的生成依据（正式生成器结构：设备档案 →
// 生成计划 → 装配 → 回读校验 → 落版本）。三列全可空：任一空=该设备无 gNMI 订阅，
// SNMP 生成链零回归。写面=PUT /api/devices/:id/gnmi（api 层转 SetDeviceGnmi）。
// 值域闸在本层权威（api 层预检、configgen 计划层同闸复跑——同函数单一出处，禁两处分叉）。
package repo

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// DeviceGnmiSubscription 单条 gNMI 订阅（devices.gnmi_subscriptions JSON 元素定版）。
type DeviceGnmiSubscription struct {
	Name              string `json:"name"`                // 订阅名（telegraf inputs.gnmi.subscription name）
	Path              string `json:"path"`                // gNMI path（斜杠起头）
	SubscriptionMode  string `json:"subscription_mode"`   // sample|on_change|target_defined
	SampleIntervalSec int    `json:"sample_interval_sec"` // 采样周期秒（mode=sample 必填）
}

// DeviceGnmiProfile 设备 gNMI 订阅档案（解析+校验后的计划形态；nil=设备无 gNMI 订阅）。
type DeviceGnmiProfile struct {
	Address       string                   `json:"address"`  // host:port（缺端口补 9339 官方缺省）
	Encoding      string                   `json:"encoding"` // 空串=缺省 proto
	Subscriptions []DeviceGnmiSubscription `json:"subscriptions"`
}

// GnmiDefaultPort gNMI 官方缺省端口（RFC 8010… 实为 gNMI/gNMI over gRPC 官方注册口）。
const GnmiDefaultPort = 9339

// gnmiEncodings gnmi_encoding 合法值域（telegraf inputs.gnmi encoding 合法值）。
var gnmiEncodings = map[string]bool{
	"proto": true, "json": true, "json_gpb": true, "json_ietf": true, "ascii": true,
}

// gnmiModes subscription_mode 合法值域（telegraf inputs.gnmi.subscription subscription_mode）。
var gnmiModes = map[string]bool{
	"sample": true, "on_change": true, "target_defined": true,
}

// ValidateDeviceGnmi 档案值域闸（写面与生成计划层共用同一权威——禁两处分叉）。
// 任一非法即返回带明细的错误（api 层 422、configgen 计划层 ValidationError 转化归各自层）。
func ValidateDeviceGnmi(address, encoding string, subs []DeviceGnmiSubscription) error {
	if address == "" {
		return fmt.Errorf("gnmi_address 必填（gNMI 目标 host:port）")
	}
	if len(address) > 128 {
		return fmt.Errorf("gnmi_address 过长（≤128）")
	}
	if encoding != "" && !gnmiEncodings[encoding] {
		return fmt.Errorf("gnmi_encoding %q 不在值域（proto|json|json_gpb|json_ietf|ascii）", encoding)
	}
	if len(subs) == 0 {
		return fmt.Errorf("gNMI 订阅集为空：至少一条订阅（path 是订阅的最小单位）")
	}
	if len(subs) > 32 {
		return fmt.Errorf("gNMI 订阅集过大（≤32 条）——流式遥测每条订阅一路流，须收敛")
	}
	seen := map[string]bool{}
	for i, s := range subs {
		if s.Name == "" || len(s.Name) > 64 {
			return fmt.Errorf("订阅 #%d name 必填且 ≤64 字符", i+1)
		}
		if seen[s.Name] {
			return fmt.Errorf("订阅 #%d name %q 重复（订阅名是遥测流键，禁重名）", i+1, s.Name)
		}
		seen[s.Name] = true
		if s.Path == "" || !strings.HasPrefix(s.Path, "/") {
			return fmt.Errorf("订阅 %q path 必填且以 / 起头", s.Name)
		}
		if len(s.Path) > 256 {
			return fmt.Errorf("订阅 %q path 过长（≤256）", s.Name)
		}
		if !gnmiModes[s.SubscriptionMode] {
			return fmt.Errorf("订阅 %q subscription_mode %q 不在值域（sample|on_change|target_defined）", s.Name, s.SubscriptionMode)
		}
		if s.SubscriptionMode == "sample" && (s.SampleIntervalSec < 1 || s.SampleIntervalSec > 86400) {
			return fmt.Errorf("订阅 %q sample_interval_sec 须 1..86400（mode=sample 必填）", s.Name)
		}
	}
	return nil
}

// NormalizeGnmiAddress 地址规范化：无端口补官方缺省 9339（生成层统一在此归一后落配置）。
func NormalizeGnmiAddress(addr string) string {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return ""
	}
	if strings.Contains(addr, ":") && !strings.HasSuffix(addr, ":") {
		return addr
	}
	return addr + ":" + strconv.Itoa(GnmiDefaultPort)
}

// ParseDeviceGnmi 设备档案 → 计划形态（nil, nil = 设备无 gNMI 订阅；值域闸同函数复跑）。
func ParseDeviceGnmi(dev *model.Device) (*DeviceGnmiProfile, error) {
	if dev == nil || dev.GnmiAddress == nil || *dev.GnmiAddress == "" {
		return nil, nil
	}
	var subs []DeviceGnmiSubscription
	if len(dev.GnmiSubscriptions) > 0 && string(dev.GnmiSubscriptions) != "null" {
		if err := json.Unmarshal(dev.GnmiSubscriptions, &subs); err != nil {
			return nil, fmt.Errorf("设备 %d gnmi_subscriptions 不可解析: %w", dev.ID, err)
		}
	}
	if err := ValidateDeviceGnmi(*dev.GnmiAddress, deref(dev.GnmiEncoding), subs); err != nil {
		return nil, fmt.Errorf("设备 %d gNMI 档案值域未过（写闸外非法值在生成链同样拦——闸外值只可能来自绕闸写入）: %w", dev.ID, err)
	}
	return &DeviceGnmiProfile{
		Address:       NormalizeGnmiAddress(*dev.GnmiAddress),
		Encoding:      deref(dev.GnmiEncoding),
		Subscriptions: subs,
	}, nil
}

// DeviceGnmiWriteParams gNMI 订阅档案写面入参（全字段可选；空档案=清除该设备 gNMI 订阅）。
type DeviceGnmiWriteParams struct {
	Address       string
	Encoding      string
	Subscriptions []DeviceGnmiSubscription
}

// SetDeviceGnmi 设备 gNMI 订阅档案写入（全量覆盖语义；空档案=清列，回 unknown 未知态）。
// 与设备档案写同事务纪律：写列＋审计同事务；审计无任何订阅内容以外的明文（订阅地址非机密）。
func (d *DB) SetDeviceGnmi(deviceID int64, p DeviceGnmiWriteParams, actor AuditActor) error {
	// 空档案=清除（address 空即清三列；订阅集非空但地址空=非法——地址是订阅的落点）
	if p.Address == "" {
		if len(p.Subscriptions) > 0 {
			return fmt.Errorf("清空 gNMI 订阅须整档案清（address 空时订阅集须空）")
		}
		return d.Write(func(tx *sql.Tx) error {
			res, err := tx.Exec(`UPDATE devices SET gnmi_address=NULL, gnmi_encoding=NULL, gnmi_subscriptions=NULL, updated_at=? WHERE id=? AND deleted_at IS NULL`, now(), deviceID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return fmt.Errorf("设备 %d 不存在", deviceID)
			}
			detail, _ := json.Marshal(map[string]any{"device_id": deviceID, "cleared": true,
				"note": "设备 gNMI 订阅档案已清（configgen 不再生成 inputs.gnmi；重新生成后生效）"})
			return appendAuditTx(tx, AuditEntry{
				ActorID: actor.ID, ActorName: actor.Name, Action: "device_gnmi_update",
				TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", deviceID), Detail: detail,
			})
		})
	}
	if err := ValidateDeviceGnmi(p.Address, p.Encoding, p.Subscriptions); err != nil {
		return err
	}
	subsJSON, err := json.Marshal(p.Subscriptions)
	if err != nil {
		return err
	}
	return d.Write(func(tx *sql.Tx) error {
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM devices WHERE id=? AND deleted_at IS NULL`, deviceID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("设备 %d 不存在（422 invalid_reference）", deviceID)
		}
		if _, err := tx.Exec(`UPDATE devices SET gnmi_address=?, gnmi_encoding=NULLIF(?,''), gnmi_subscriptions=?, updated_at=? WHERE id=? AND deleted_at IS NULL`,
			strings.TrimSpace(p.Address), p.Encoding, string(subsJSON), now(), deviceID); err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{"device_id": deviceID, "address": strings.TrimSpace(p.Address),
			"encoding": deref(func() *string {
				s := p.Encoding
				if s == "" {
					return nil
				}
				return &s
			}()),
			"subscriptions": len(p.Subscriptions),
			"note":          "设备 gNMI 订阅档案写入（configgen telegraf 引擎 inputs.gnmi 生成依据；重新生成后生效）"})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "device_gnmi_update",
			TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", deviceID), Detail: detail,
		})
	})
}

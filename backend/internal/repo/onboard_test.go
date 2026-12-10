// onboard_test.go —— 纳管落档写通道 + 端口快照 + MIB 基线匹配单测（devicepage 线）。
package repo

import (
	"database/sql"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
)

func TestOnboardingWriteGuards(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	devID, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "ob1", MgmtIP: "10.2.0.1", DataMode: model.DataModePull, CollectTier: model.CollectTierAccess}, actor)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	// 缺步清单非空禁落 complete（6.1.5）
	if _, err := db.SetDeviceOnboardingWithAudit(devID, OnboardingWriteParams{
		Status: model.OnboardingComplete, MissingSteps: []string{"凭据绑定"},
	}, actor); err == nil {
		t.Fatal("缺步清单非空落 complete 应被拒")
	}
	// 非法状态值拒绝
	if _, err := db.SetDeviceOnboardingWithAudit(devID, OnboardingWriteParams{Status: "half"}, actor); err == nil {
		t.Fatal("非法 onboarding_status 应被拒")
	}
	// 正常落档 incomplete：缺步清单序列化 + mib/ifindex 落列 + 审计
	dev, err := db.SetDeviceOnboardingWithAudit(devID, OnboardingWriteParams{
		Status:       model.OnboardingIncomplete,
		MissingSteps: []string{"连通与分类巡检——落档重验未过（timeout_unreachable：超时）"},
		MibMatch:     strPtr(model.MibMatchUnmatched),
		Ifindex:      strPtr("unconfirmed"),
		Identity:     &IdentityBackfill{SysObjectID: strPtr("1.3.6.1.4.1.8072.3.2.10"), SysDescr: strPtr("Linux test"), Vendor: strPtr("Net-SNMP")},
	}, actor)
	if err != nil {
		t.Fatalf("incomplete 落档: %v", err)
	}
	if dev.OnboardingStatus != model.OnboardingIncomplete || !strings.Contains(string(dev.OnboardingMissing), "timeout_unreachable") {
		t.Fatalf("缺步清单未落库: %s %s", dev.OnboardingStatus, dev.OnboardingMissing)
	}
	if dev.SysObjectID == nil || *dev.SysObjectID != "1.3.6.1.4.1.8072.3.2.10" || dev.Vendor != "Net-SNMP" {
		t.Fatalf("身份回填未落库: %+v", dev)
	}
	if dev.MibMatchStatus == nil || *dev.MibMatchStatus != model.MibMatchUnmatched || dev.IfindexPersistent == nil || *dev.IfindexPersistent != "unconfirmed" {
		t.Fatalf("mib/ifindex 未落库: %+v %+v", dev.MibMatchStatus, dev.IfindexPersistent)
	}
	auditActions(t, db, model.AuditTargetDevice, []string{"device_onboard"})
	// 全过落 complete
	dev, err = db.SetDeviceOnboardingWithAudit(devID, OnboardingWriteParams{Status: model.OnboardingComplete,
		MibMatch: strPtr(model.MibMatchMatched), Ifindex: strPtr("enabled")}, actor)
	if err != nil {
		t.Fatalf("complete 落档: %v", err)
	}
	if dev.OnboardingStatus != model.OnboardingComplete {
		t.Fatalf("complete 未生效: %s", dev.OnboardingStatus)
	}
}

func TestDevicePortsUpsertAndFilter(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	devID, _ := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "p1", MgmtIP: "10.2.0.2", DataMode: model.DataModePull, CollectTier: model.CollectTierAccess}, actor)
	ts := time.Now().UnixMilli()
	up, down := "up", "down"
	speed := int64(1_000_000_000)
	n, err := db.UpsertDevicePorts(devID, []DevicePortRow{
		{DeviceID: devID, IfIndex: 1, IfName: strPtr("lo"), OperStatus: &up, SpeedBPS: nil, UpdatedAt: ts},
		{DeviceID: devID, IfIndex: 2, IfName: strPtr("eth0"), IfDescr: strPtr("eth0"), OperStatus: &up, AdminStatus: &up, SpeedBPS: &speed, UpdatedAt: ts},
		{DeviceID: devID, IfIndex: 3, IfName: strPtr("eth1"), OperStatus: &down, UpdatedAt: ts},
	})
	if err != nil || n != 3 {
		t.Fatalf("upsert: n=%d err=%v", n, err)
	}
	// 二次 upsert 整行覆盖（同键不重复）
	lastChange := ts - 60_000
	if _, err := db.UpsertDevicePorts(devID, []DevicePortRow{
		{DeviceID: devID, IfIndex: 1, IfName: strPtr("lo"), OperStatus: &up, LastChangeAt: &lastChange, UpdatedAt: ts + 1},
	}); err != nil {
		t.Fatalf("re-upsert: %v", err)
	}
	all, err := db.ListDevicePorts(devID, "all")
	if err != nil || len(all) != 3 {
		t.Fatalf("all rows: %d err=%v", len(all), err)
	}
	ups, _ := db.ListDevicePorts(devID, "up")
	if len(ups) != 2 {
		t.Fatalf("up filter: %d", len(ups))
	}
	downs, _ := db.ListDevicePorts(devID, "down")
	if len(downs) != 1 || downs[0].IfIndex != 3 {
		t.Fatalf("down filter: %+v", downs)
	}
	others, _ := db.ListDevicePorts(devID, "other")
	if len(others) != 0 {
		t.Fatalf("other filter 应空: %d", len(others))
	}
	if all[0].LastChangeAt == nil || *all[0].LastChangeAt != lastChange {
		t.Fatalf("last_change_at 未随覆盖更新")
	}
	if _, err := db.ListDevicePorts(devID, "bogus"); err == nil {
		t.Fatal("非法 status 过滤应被拒")
	}
}

func TestMatchMibBaseline(t *testing.T) {
	db := openTestDB(t)
	if _, err := db.MatchMibBaseline("", "", ""); err != ErrModelMissing {
		t.Fatalf("型号缺失应返回 ErrModelMissing: %v", err)
	}
	if b, err := db.MatchMibBaseline("NoSuchVendor", "NoSuchModel", ""); err != nil || b != nil {
		t.Fatalf("无登记应返回 nil 行: %v %v", b, err)
	}
	// 登记行（doc 级夹具登记——与 E2E 隔离实例同口径）
	ts := time.Now().UnixMilli()
	if err := db.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO mib_firmware_baselines(vendor,model,firmware_range,source_level,doc_evidence,measured_filled,created_at) VALUES(?,?,?,?,?,?,?)",
			"Net-SNMP", "v3-testbench", "", "doc", "RFC 3418/2863（测试）", 0, ts)
		return err
	}); err != nil {
		t.Fatalf("seed baseline: %v", err)
	}
	b, err := db.MatchMibBaseline("Net-SNMP", "v3-testbench", "")
	if err != nil || b == nil || b.SourceLevel != "doc" {
		t.Fatalf("匹配失败: %+v %v", b, err)
	}
	// 固件限定行不含本机固件 → 该行不参与；不限固件行仍命中（优先级规则见 MatchMibBaseline）
	if err := db.Write(func(tx *sql.Tx) error {
		_, err := tx.Exec("INSERT INTO mib_firmware_baselines(vendor,model,firmware_range,source_level,doc_evidence,measured_filled,created_at) VALUES(?,?,?,?,?,?,?)",
			"Net-SNMP", "v3-testbench", "V5.1-V5.9", "doc", "测试", 0, ts+1)
		return err
	}); err != nil {
		t.Fatalf("seed baseline 2: %v", err)
	}
	if b, _ := db.MatchMibBaseline("Net-SNMP", "v3-testbench", "V9.9"); b == nil || (b.FirmwareRange != nil && *b.FirmwareRange != "") {
		t.Fatalf("应回退命中不限固件行: %+v", b)
	}
	if b, _ := db.MatchMibBaseline("Net-SNMP", "v3-testbench", "V5.1"); b == nil || b.FirmwareRange == nil || *b.FirmwareRange != "V5.1-V5.9" {
		t.Fatalf("固件限定命中行应优先: %+v", b)
	}
}

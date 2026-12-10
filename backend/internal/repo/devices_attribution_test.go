// devices_attribution_test.go —— 设备建档归属字段写闸与落库单测（修复记录 #3，fulltest-mib）。
// 专家复审 expert-review-20261104 §6 缺口 9 移交项：fix-attr 线修复（commit 30ce653：Create INSERT
// 补 host_id/collector_instance_id/collect_interval_sec 三列 + validateDeviceAttribution 建档/改档共用，
// 非法引用 201 静默落库→422）入库时未补 repo 层回归用例（fix-attr 报告观察项 7 显名移交），本件补齐。
package repo

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// attrI64Ptr 归属测试专用 *int64（独立命名防撞名）。
func attrI64Ptr(v int64) *int64 { return &v }

// mustCollectorInstanceFixture 采集类实例夹具：category=snmp 组件实例（validateDeviceAttribution
// 采集类判定之一：category=snmp 或 data_mode_applies=1）。key 须全库 DISTINCT（components.key UNIQUE）。
func mustCollectorInstanceFixture(t *testing.T, db *DB, hostID int64, key string) int64 {
	t.Helper()
	ts := now()
	res, err := db.Exec(`INSERT INTO components(key,name,origin,category,data_mode_applies,created_at)
	    VALUES(?,?,?,?,0,?)`, key, key, "seed", model.CategorySNMP, ts)
	if err != nil {
		t.Fatalf("夹具组件: %v", err)
	}
	cid, _ := res.LastInsertId()
	res, err = db.Exec(`INSERT INTO component_instances(component_id,host_id,name,status,created_at,updated_at)
	    VALUES(?,?,?,'running',?,?)`, cid, hostID, key+"-inst", ts, ts)
	if err != nil {
		t.Fatalf("夹具实例: %v", err)
	}
	iid, _ := res.LastInsertId()
	return iid
}

// mustNonCollectorInstanceFixture 非采集类实例夹具：category=storage 且 data_mode_applies=0
// （validateDeviceAttribution 判非采集类，归属引用必须拒绝）。
func mustNonCollectorInstanceFixture(t *testing.T, db *DB, hostID int64, key string) int64 {
	t.Helper()
	ts := now()
	res, err := db.Exec(`INSERT INTO components(key,name,origin,category,data_mode_applies,created_at)
	    VALUES(?,?,?,?,0,?)`, key, key, "seed", "storage", ts)
	if err != nil {
		t.Fatalf("夹具组件: %v", err)
	}
	cid, _ := res.LastInsertId()
	res, err = db.Exec(`INSERT INTO component_instances(component_id,host_id,name,status,created_at,updated_at)
	    VALUES(?,?,?,'running',?,?)`, cid, hostID, key+"-inst", ts, ts)
	if err != nil {
		t.Fatalf("夹具实例: %v", err)
	}
	iid, _ := res.LastInsertId()
	return iid
}

// mustRetiredHostFixture 已退役主机夹具：hosts 行带 deleted_at（HostExistsAny retired=true 判定依据）。
func mustRetiredHostFixture(t *testing.T, db *DB, name string) int64 {
	t.Helper()
	ts := now()
	res, err := db.Exec(`INSERT INTO hosts(name,mgmt_ip,status,agent_expected,created_at,updated_at,deleted_at)
	    VALUES(?,?,'unknown',0,?,?,?)`, name, "192.0.2.9", ts, ts, ts)
	if err != nil {
		t.Fatalf("夹具退役主机: %v", err)
	}
	id, _ := res.LastInsertId()
	return id
}

// TestDeviceCreateAttributionPersisted 建档归属三字段落库读回断言（缺口 9 核心回归锁）：
// 带归属建档 → host_id/collector_instance_id/collect_interval_sec 三处非空且等于入参；
// 对照建档（不带归属）→ 三字段 NULL——证明 INSERT 列与入参一一对应，非恒置值。
func TestDeviceCreateAttributionPersisted(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	hostID := mustCreateHost(t, db, "attr-host")
	instID := mustCollectorInstanceFixture(t, db, hostID, "attr-snmp-comp")

	interval := 300
	id, err := db.CreateDeviceWithAudit(DeviceWriteParams{
		Name: "d-attr", MgmtIP: "192.0.2.50",
		HostID: &hostID, CollectorInstanceID: &instID, CollectIntervalSec: &interval,
	}, actor)
	if err != nil {
		t.Fatalf("建档带归属应成功: %v", err)
	}
	dev, err := db.GetDeviceFull(id)
	if err != nil || dev == nil {
		t.Fatalf("建档后读回应成功: %v", err)
	}
	if dev.HostID == nil || *dev.HostID != hostID {
		t.Fatalf("host_id 应落库读回非空且等于入参 %d, got %v", hostID, dev.HostID)
	}
	if dev.CollectorInstanceID == nil || *dev.CollectorInstanceID != instID {
		t.Fatalf("collector_instance_id 应落库读回非空且等于入参 %d, got %v", instID, dev.CollectorInstanceID)
	}
	if dev.CollectIntervalSec == nil || *dev.CollectIntervalSec != 300 {
		t.Fatalf("collect_interval_sec 应落库读回非空且等于入参 300, got %v", dev.CollectIntervalSec)
	}

	// 对照：建档不带归属 → 三字段 NULL（INSERT 列与入参一一对应，非恒置值）
	id2, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d-attr-none", MgmtIP: "192.0.2.51"}, actor)
	if err != nil {
		t.Fatalf("对照建档（不带归属）应成功: %v", err)
	}
	dev2, _ := db.GetDeviceFull(id2)
	if dev2 == nil {
		t.Fatal("对照设备读回失败")
	}
	if dev2.HostID != nil || dev2.CollectorInstanceID != nil || dev2.CollectIntervalSec != nil {
		t.Fatalf("不带归属建档三字段应全 NULL: host=%v inst=%v interval=%v",
			dev2.HostID, dev2.CollectorInstanceID, dev2.CollectIntervalSec)
	}
}

// TestDeviceCreateAttributionInvalidReferenceRejected 非法引用建档拒绝（422）断言：
// 不存在主机/已退役主机/不存在实例/非采集类实例四形态全拒且报因精确；
// 全拒后设备计数不变——锁死「非法引用 201 静默落库」不得复发（API 层将 repo 错误映射 422 invalid_device）。
func TestDeviceCreateAttributionInvalidReferenceRejected(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	hostID := mustCreateHost(t, db, "attr-host2")
	_ = mustCollectorInstanceFixture(t, db, hostID, "attr-snmp-comp2")
	storageInstID := mustNonCollectorInstanceFixture(t, db, hostID, "attr-storage-comp")
	retiredID := mustRetiredHostFixture(t, db, "attr-retired-host")

	devCount := func() int64 {
		var n int64
		if err := db.QueryRow(`SELECT COUNT(*) FROM devices`).Scan(&n); err != nil {
			t.Fatalf("设备计数: %v", err)
		}
		return n
	}
	before := devCount()

	if _, err := db.CreateDeviceWithAudit(DeviceWriteParams{
		Name: "d-badhost", MgmtIP: "192.0.2.60", HostID: attrI64Ptr(424242)}, actor); err == nil {
		t.Fatal("不存在主机建档应被拒绝")
	} else if !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("报因应点明不存在: %v", err)
	}

	if _, err := db.CreateDeviceWithAudit(DeviceWriteParams{
		Name: "d-retired", MgmtIP: "192.0.2.61", HostID: &retiredID}, actor); err == nil {
		t.Fatal("已退役主机建档应被拒绝")
	} else if !strings.Contains(err.Error(), "已退役") {
		t.Fatalf("报因应点明已退役: %v", err)
	}

	if _, err := db.CreateDeviceWithAudit(DeviceWriteParams{
		Name: "d-badinst", MgmtIP: "192.0.2.62", CollectorInstanceID: attrI64Ptr(424242)}, actor); err == nil {
		t.Fatal("不存在实例建档应被拒绝")
	} else if !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("报因应点明不存在: %v", err)
	}

	if _, err := db.CreateDeviceWithAudit(DeviceWriteParams{
		Name: "d-noncollect", MgmtIP: "192.0.2.63", CollectorInstanceID: &storageInstID}, actor); err == nil {
		t.Fatal("非采集类实例建档应被拒绝")
	} else if !strings.Contains(err.Error(), "非采集类") {
		t.Fatalf("报因应点明非采集类: %v", err)
	}

	if after := devCount(); after != before {
		t.Fatalf("非法引用建档全拒后设备数应不变（禁 201 静默落库复发）: before=%d after=%d", before, after)
	}
}

// TestDeviceUpdateAttributionGateShared 改档口同闸不回归（建档/改档共用 validateDeviceAttribution）：

// TestDeviceUpdateAttributionGateShared 改档口同闸不回归（建档/改档共用 validateDeviceAttribution）：
// 改档坏引用拒绝且库内现值不被半途污染、有效归属改档生效读回非空（与建档同闸同权威）。
func TestDeviceUpdateAttributionGateShared(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	hostID := mustCreateHost(t, db, "attr-host3")
	instID := mustCollectorInstanceFixture(t, db, hostID, "attr-snmp-comp3")
	storageInstID := mustNonCollectorInstanceFixture(t, db, hostID, "attr-storage-comp3")

	// 建档不带归属
	id, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d-upd", MgmtIP: "192.0.2.70"}, actor)
	if err != nil {
		t.Fatalf("建档应成功: %v", err)
	}

	// 改档：不存在主机拒绝，库内 host_id 保持 NULL
	if _, err := db.UpdateDeviceWithAudit(id, DeviceWriteParams{HostID: attrI64Ptr(424242)}, actor); err == nil {
		t.Fatal("改档不存在主机应被拒绝")
	} else if !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("报因应点明不存在: %v", err)
	}
	dev, _ := db.GetDeviceFull(id)
	if dev.HostID != nil {
		t.Fatalf("拒绝后库内 host_id 应保持 NULL, got %v", dev.HostID)
	}

	// 改档：非采集类实例拒绝，现值不被半途污染
	if _, err := db.UpdateDeviceWithAudit(id, DeviceWriteParams{CollectorInstanceID: &storageInstID}, actor); err == nil {
		t.Fatal("改档非采集类实例应被拒绝")
	} else if !strings.Contains(err.Error(), "非采集类") {
		t.Fatalf("报因应点明非采集类: %v", err)
	}
	dev, _ = db.GetDeviceFull(id)
	if dev.CollectorInstanceID != nil {
		t.Fatalf("拒绝后库内 collector_instance_id 应保持 NULL, got %v", dev.CollectorInstanceID)
	}

	// 改档：有效归属生效并读回非空
	if _, err := db.UpdateDeviceWithAudit(id, DeviceWriteParams{
		HostID: &hostID, CollectorInstanceID: &instID, CollectIntervalSec: intPtr(300)}, actor); err != nil {
		t.Fatalf("有效归属改档应生效: %v", err)
	}
	dev, _ = db.GetDeviceFull(id)
	if dev.HostID == nil || *dev.HostID != hostID ||
		dev.CollectorInstanceID == nil || *dev.CollectorInstanceID != instID ||
		dev.CollectIntervalSec == nil || *dev.CollectIntervalSec != 300 {
		t.Fatalf("有效归属改档三字段应读回非空且等于入参: host=%v inst=%v interval=%v",
			dev.HostID, dev.CollectorInstanceID, dev.CollectIntervalSec)
	}
}

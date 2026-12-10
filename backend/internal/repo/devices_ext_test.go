// devices_ext_test.go —— 设备域扩展写路径单测（软删/IP 释放/分组唯一与计数/采集档位枚举闸）。
package repo

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestDeviceSoftDeleteAndGroups(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	devID, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d1", MgmtIP: "10.1.1.1", DataMode: model.DataModePull, CollectTier: model.CollectTierAccess}, actor)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	// 软删后同 mgmt_ip 可重建（部分唯一索引随 deleted_at 释放）
	if ok, err := db.DeleteDeviceWithAudit(devID, actor); err != nil || !ok {
		t.Fatalf("delete: %v", err)
	}
	if _, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d1-recreate", MgmtIP: "10.1.1.1", DataMode: model.DataModePull, CollectTier: model.CollectTierAccess}, actor); err != nil {
		t.Fatalf("软删后同 IP 重建应成功（索引释放）: %v", err)
	}
	if dev, _ := db.GetDeviceFull(devID); dev != nil {
		t.Fatal("软删设备 GetDeviceFull 应为 nil")
	}
	auditActions(t, db, model.AuditTargetDevice, []string{"device_create", "device_delete"})

	// 分组：建/重名/计数
	g1, err := db.CreateDeviceGroupWithAudit("grp-a", "", actor)
	if err != nil {
		t.Fatalf("create group: %v", err)
	}
	if _, err := db.CreateDeviceGroupWithAudit("grp-a", "", actor); err == nil {
		t.Fatal("重名分组应被拒")
	}
	// 设备挂主组 → member_main_count/member_count 均计 1
	gid := g1.ID
	if _, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d2", MgmtIP: "10.1.1.2", GroupID: &gid, DataMode: model.DataModePull, CollectTier: model.CollectTierAccess}, actor); err != nil {
		t.Fatalf("create device in group: %v", err)
	}
	groups, err := db.ListDeviceGroups()
	if err != nil {
		t.Fatalf("list groups: %v", err)
	}
	var found *DeviceGroupOut
	for i := range groups {
		if groups[i].ID == g1.ID {
			found = &groups[i]
		}
	}
	if found == nil || found.MemberCount != 1 || found.MainCount != 1 {
		t.Fatalf("分组计数应各为 1，got %+v", found)
	}
	// 改名
	upd, err := db.UpdateDeviceGroupWithAudit(g1.ID, "grp-a2", "remark-x", actor)
	if err != nil || upd == nil || upd.Name != "grp-a2" {
		t.Fatalf("update group: %v %+v", err, upd)
	}
	auditActions(t, db, model.AuditTargetDeviceGroup, []string{"device_group_create", "device_group_update"})
}

// TestCollectTierEnumGate 采集档位写侧枚举闸（修复记录 #4，fulltest-mib）：
// create/update 两口拒非法值（CSV 导入逐行走 create 同闸），合法值入库、空值=不覆盖不受影响；
// 垃圾档位禁入库（故障不许延迟到生成链再爆，6.1.1）。
func TestCollectTierEnumGate(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}

	// 建档：非法档位拒绝且报因精确
	if _, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d-tier", MgmtIP: "10.9.0.1", CollectTier: "agg"}, actor); err == nil {
		t.Fatal("建档 collect_tier=agg 应被枚举闸拒绝")
	} else if !strings.Contains(err.Error(), "值非法") {
		t.Fatalf("建档报因应精确到值非法: %v", err)
	}
	// 建档：合法值入库、缺省空串走 tierOrDefault 兜底
	id, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d-tier", MgmtIP: "10.9.0.1", CollectTier: model.CollectTierAgg}, actor)
	if err != nil {
		t.Fatalf("建档 collect_tier=aggregation 应入库: %v", err)
	}
	if dev, _ := db.GetDeviceFull(id); dev == nil || dev.CollectTier != model.CollectTierAgg {
		t.Fatalf("合法档位应落库: %+v", dev)
	}
	// 改档：非法值拒绝、库内现值不被半途污染
	if _, err := db.UpdateDeviceWithAudit(id, DeviceWriteParams{CollectTier: "agg"}, actor); err == nil {
		t.Fatal("改档 collect_tier=agg 应被枚举闸拒绝")
	} else if !strings.Contains(err.Error(), "值非法") {
		t.Fatalf("改档报因应精确到值非法: %v", err)
	}
	if dev, _ := db.GetDeviceFull(id); dev == nil || dev.CollectTier != model.CollectTierAgg {
		t.Fatalf("拒绝后库内档位应保持原值: %+v", dev)
	}
	// 改档：合法值生效、空串=不覆盖（最小集语义）
	if _, err := db.UpdateDeviceWithAudit(id, DeviceWriteParams{CollectTier: model.CollectTierCore}, actor); err != nil {
		t.Fatalf("改档 collect_tier=core 应生效: %v", err)
	}
	if _, err := db.UpdateDeviceWithAudit(id, DeviceWriteParams{Name: "d-tier2"}, actor); err != nil {
		t.Fatalf("空串档位=不覆盖，不应被闸: %v", err)
	}
	if dev, _ := db.GetDeviceFull(id); dev == nil || dev.CollectTier != model.CollectTierCore {
		t.Fatalf("改档后档位应为 core: %+v", dev)
	}
}

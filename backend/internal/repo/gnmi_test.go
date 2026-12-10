// gnmi_test.go —— ZV392 包件三缺口1a 单测：gNMI 档案值域闸/地址规范化/写面（覆盖+清除）。
package repo

import (
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestValidateDeviceGnmiDomain(t *testing.T) {
	ok := []DeviceGnmiSubscription{
		{Name: "interfaces", Path: "/interfaces/interface/state/counters", SubscriptionMode: "sample", SampleIntervalSec: 60},
		{Name: "bgp", Path: "/network-instances/.../state", SubscriptionMode: "on_change"},
	}
	if err := ValidateDeviceGnmi("10.0.0.1:9339", "json_ietf", ok); err != nil {
		t.Fatalf("合法档案应过闸: %v", err)
	}
	bad := func(addr, enc string, subs []DeviceGnmiSubscription) {
		t.Helper()
		if err := ValidateDeviceGnmi(addr, enc, subs); err == nil {
			t.Fatalf("非法档案应拦: addr=%q enc=%q subs=%v", addr, enc, subs)
		}
	}
	bad("", "proto", ok)                                                                                                                                                                  // 地址必填
	bad("10.0.0.1:9339", "xml", ok)                                                                                                                                                       // 编码出域
	bad("10.0.0.1:9339", "", nil)                                                                                                                                                         // 订阅集空
	bad("10.0.0.1:9339", "", []DeviceGnmiSubscription{{Name: "a", Path: "interfaces", SubscriptionMode: "sample", SampleIntervalSec: 1}})                                                 // path 无斜杠
	bad("10.0.0.1:9339", "", []DeviceGnmiSubscription{{Name: "a", Path: "/a", SubscriptionMode: "stream"}})                                                                               // mode 出域
	bad("10.0.0.1:9339", "", []DeviceGnmiSubscription{{Name: "a", Path: "/a", SubscriptionMode: "sample", SampleIntervalSec: 0}})                                                         // sample 无周期
	bad("10.0.0.1:9339", "", []DeviceGnmiSubscription{{Name: "a", Path: "/a", SubscriptionMode: "sample", SampleIntervalSec: -5}})                                                        // 负周期
	bad("10.0.0.1:9339", "", []DeviceGnmiSubscription{{Name: "a", Path: "/a", SubscriptionMode: "sample", SampleIntervalSec: 90001}})                                                     // 超上限
	bad("10.0.0.1:9339", "", []DeviceGnmiSubscription{{Name: "a", Path: "/a", SubscriptionMode: "sample", SampleIntervalSec: 1}, {Name: "a", Path: "/b", SubscriptionMode: "on_change"}}) // 重名
}

func TestNormalizeGnmiAddress(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"10.0.0.1:9339", "10.0.0.1:9339"},
		{"10.0.0.1", "10.0.0.1:9339"}, // 无端口补官方缺省
		{" 10.0.0.1:9339 ", "10.0.0.1:9339"},
		{"", ""},
	} {
		if got := NormalizeGnmiAddress(tc.in); got != tc.want {
			t.Fatalf("NormalizeGnmiAddress(%q)=%q，want %q", tc.in, got, tc.want)
		}
	}
}

func TestSetDeviceGnmiRoundtrip(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	devID, err := db.CreateDeviceWithAudit(DeviceWriteParams{Name: "d-gnmi", MgmtIP: "10.2.2.2", DataMode: model.DataModePull, CollectTier: model.CollectTierAccess}, actor)
	if err != nil {
		t.Fatalf("create device: %v", err)
	}
	// 无档案设备出 null 订阅集（既有行为零回归）
	d0, _ := db.GetDeviceFull(devID)
	if d0.GnmiAddress != nil || d0.GnmiSubscriptions == nil || string(d0.GnmiSubscriptions) != "null" {
		t.Fatalf("无档案设备应 GnmiAddress=nil 且订阅集 null，实得 %+v", d0.GnmiSubscriptions)
	}
	// 写入
	subs := []DeviceGnmiSubscription{{Name: "interfaces", Path: "/interfaces/interface/state/counters", SubscriptionMode: "sample", SampleIntervalSec: 60}}
	if err := db.SetDeviceGnmi(devID, DeviceGnmiWriteParams{Address: "10.3.3.3:9339", Encoding: "json_ietf", Subscriptions: subs}, actor); err != nil {
		t.Fatalf("SetDeviceGnmi: %v", err)
	}
	d1, _ := db.GetDeviceFull(devID)
	if d1.GnmiAddress == nil || *d1.GnmiAddress != "10.3.3.3:9339" {
		t.Fatalf("地址未落: %+v", d1.GnmiAddress)
	}
	if d1.GnmiEncoding == nil || *d1.GnmiEncoding != "json_ietf" {
		t.Fatalf("编码未落: %+v", d1.GnmiEncoding)
	}
	var got []DeviceGnmiSubscription
	if err := json.Unmarshal(d1.GnmiSubscriptions, &got); err != nil || len(got) != 1 || got[0].Name != "interfaces" {
		t.Fatalf("订阅集未落或不可解析: %s (%v)", d1.GnmiSubscriptions, err)
	}
	// 值域闸在写面复跑（绕过 api 预检的非法值入库前拦截）
	if err := db.SetDeviceGnmi(devID, DeviceGnmiWriteParams{Address: "10.3.3.3:9339", Subscriptions: []DeviceGnmiSubscription{{Name: "x", Path: "nopath", SubscriptionMode: "sample", SampleIntervalSec: 1}}}, actor); err == nil {
		t.Fatalf("写面值域闸应拦非法订阅")
	}
	// 清除：address 空 + 订阅集空 → 三列清空；address 空 + 订阅集非空 → 拦
	if err := db.SetDeviceGnmi(devID, DeviceGnmiWriteParams{Address: "", Subscriptions: subs}, actor); err == nil {
		t.Fatalf("半清应拦")
	}
	if err := db.SetDeviceGnmi(devID, DeviceGnmiWriteParams{}, actor); err != nil {
		t.Fatalf("整档案清除应成功: %v", err)
	}
	d2, _ := db.GetDeviceFull(devID)
	if d2.GnmiAddress != nil || d2.GnmiEncoding != nil || string(d2.GnmiSubscriptions) != "null" {
		t.Fatalf("清除后三列应全空: %+v / %+v / %s", d2.GnmiAddress, d2.GnmiEncoding, d2.GnmiSubscriptions)
	}
	auditActions(t, db, model.AuditTargetDevice, []string{"device_create", "device_gnmi_update"})
}

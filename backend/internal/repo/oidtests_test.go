package repo

import "testing"

func TestMissingOIDTestsGate(t *testing.T) {
	d := dispatchTestDB(t)
	// 无台账 → 全缺
	miss, err := d.MissingOIDTests(36, []string{"1.3.6.1.4.1.1", "1.3.6.1.4.1.2"})
	if err != nil || len(miss) != 2 {
		t.Fatalf("无台账应全缺: %v %v", miss, err)
	}
	// 落一笔通过 → 不再缺；另一笔失败（无出值）→ 仍缺
	if err := d.RecordOIDTest(&OIDTestRecord{DeviceID: 36, OID: "1.3.6.1.4.1.1", Classification: "ok", ValueCount: 3, ValueSample: "42"}); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordOIDTest(&OIDTestRecord{DeviceID: 36, OID: "1.3.6.1.4.1.2", Classification: "ok", ValueCount: 0}); err != nil {
		t.Fatal(err)
	}
	miss, err = d.MissingOIDTests(36, []string{"1.3.6.1.4.1.1", "1.3.6.1.4.1.2", ".1.3.6.1.4.1.1"})
	if err != nil || len(miss) != 1 || miss[0] != "1.3.6.1.4.1.2" {
		t.Fatalf("通过口径（ok+有出值，去重/去点前缀）不符: %v %v", miss, err)
	}
	// 别台设备的台账不顶数
	miss, err = d.MissingOIDTests(35, []string{"1.3.6.1.4.1.1"})
	if err != nil || len(miss) != 1 {
		t.Fatalf("台账须按设备隔离: %v %v", miss, err)
	}
	// 标量实例形台账（基 OID + .0）顶原形之数（向导实测落账形）
	if err := d.RecordOIDTest(&OIDTestRecord{DeviceID: 37, OID: "1.3.6.1.2.1.1.3.0", Classification: "ok", ValueCount: 1, ValueSample: "12345"}); err != nil {
		t.Fatal(err)
	}
	miss, err = d.MissingOIDTests(37, []string{"1.3.6.1.2.1.1.3"})
	if err != nil || len(miss) != 0 {
		t.Fatalf("标量 .0 实例形台账应顶原形: %v %v", miss, err)
	}
	// 实例形最近一笔未出值 → 原形仍缺（最近一笔口径不让位给旧通过笔）
	if err := d.RecordOIDTest(&OIDTestRecord{DeviceID: 37, OID: "1.3.6.1.2.1.1.3.0", Classification: "ok", ValueCount: 0}); err != nil {
		t.Fatal(err)
	}
	miss, err = d.MissingOIDTests(37, []string{"1.3.6.1.2.1.1.3"})
	if err != nil || len(miss) != 1 {
		t.Fatalf("实例形最近一笔无出值应判缺: %v %v", miss, err)
	}
}

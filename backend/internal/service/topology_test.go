// topology_test.go —— 拓扑快照导入服务单测（图回填批次，C5 点亮验收）：
//
//	全量快照语义：discovery 边随快照 confirmed + last_seen=采集时刻；重复导入幂等（不翻倍）；
//	缺席边衰减 expired；快照原文留痕 topology_snapshots；设备类节点由导入落图（ref 与 devices
//	行同 ID 体系）；导入不代建设备档案行、不代建组件实例节点（先回写后导入的顺序契约）。
//	校验词表：host_id 必填、未知设备/组件端点 422、实例节点未落图 422、relation 词表拦截。
//
// 库为临时库（migrations 真跑），种子数据 raw SQL 直插，零真实网络。
package service

import (
	"path/filepath"
	"strconv"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func topologyTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "topology.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

// seedTopologyWorld 最小导入世界：主机 7 + 组件五件 + 实例行 + 实例图节点（部署回写先行）+ 设备 2。
func seedTopologyWorld(t *testing.T, db *repo.DB) {
	t.Helper()
	ts := "1700000000000"
	mustExec(t, db, `INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
	   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',`+ts+`,`+ts+`)`)
	for i, key := range []string{"victoria-metrics", "vmagent", "snmp-exporter", "vmalert", "alertmanager"} {
		mustExec(t, db, `INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at)
		   VALUES(`+itoa(40+i)+",'"+key+"','"+key+"','seed','snmp','standard','restart',"+ts+`)`)
		mustExec(t, db, `INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(`+itoa(50+i)+","+itoa(40+i)+",7,'mibui-"+key+".service','na','mibui-"+key+".service','running',"+ts+`,`+ts+`)`)
		mustExec(t, db, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(`+itoa(60+i)+",'component_instance','component_instance:"+itoa(50+i)+"','"+key+"','component',7,"+ts+`,`+ts+`)`)
	}
	mustExec(t, db, `INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,created_at,updated_at)
	   VALUES(2,'snmpd-target','192.0.2.120','server','incomplete','unknown',`+ts+`,`+ts+`)`)
	mustExec(t, db, `INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,created_at,updated_at)
	   VALUES(3,'sw-testbed-01','192.0.2.1','switch','incomplete','unknown',`+ts+`,`+ts+`)`)
}

func itoa(i int) string { return strconv.Itoa(i) }

func ingestReq(hostID int64, edges []TopologyEdgeRef, devices ...TopologyDeviceRef) ([]byte, TopologyIngestRequest) {
	req := TopologyIngestRequest{
		HostID: hostID, BatchID: "test-batch", CapturedAt: 1700000010000,
		Devices: devices, Edges: edges,
	}
	return []byte(`{"host_id":7,"batch_id":"test-batch"}`), req
}

// factTableEdges 事实表 §2.2 五条真实关系（方向/词表照录）。
func factTableEdges() []TopologyEdgeRef {
	ci := func(comp string) TopologyEndpointRef {
		return TopologyEndpointRef{Kind: "component_instance", Component: comp}
	}
	dev := func(name string) TopologyEndpointRef { return TopologyEndpointRef{Kind: "device", DeviceName: name} }
	return []TopologyEdgeRef{
		{Src: ci("vmagent"), Dst: ci("victoria-metrics"), Relation: "remote_write"},
		{Src: ci("vmagent"), Dst: ci("snmp-exporter"), Relation: "scrape"},
		{Src: ci("snmp-exporter"), Dst: dev("snmpd-target"), Relation: "dispatch"},
		{Src: ci("vmalert"), Dst: ci("victoria-metrics"), Relation: "query"},
		{Src: ci("vmalert"), Dst: ci("alertmanager"), Relation: "dispatch"},
	}
}

func TestTopologyIngestFactTableParity(t *testing.T) {
	db := topologyTestDB(t)
	seedTopologyWorld(t, db)
	s := &TopologyService{DB: db}
	actor := repo.AuditActor{Name: "tester"}

	raw, req := ingestReq(7, factTableEdges(), TopologyDeviceRef{Name: "snmpd-target"})
	res, err := s.Ingest(raw, req, actor)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if res.SnapshotID <= 0 || res.EdgesConfirmed != 5 || res.DevicesUpserted != 1 || res.EdgesExpired != 0 {
		t.Fatalf("导入结果不符: %+v", res)
	}

	// 设备节点由导入落图（ref 与 devices 行同 ID 体系，layer=collect，挂快照宿主）
	nodeID, err := db.GraphNodeIDByRef("device", "device:2")
	if err != nil || nodeID == 0 {
		t.Fatalf("设备节点应落图: %v %d", err, nodeID)
	}
	var label, layer string
	var hostID int64
	if err := db.QueryRow(`SELECT label,layer,host_id FROM graph_nodes WHERE id=?`, nodeID).Scan(&label, &layer, &hostID); err != nil {
		t.Fatalf("设备节点回查: %v", err)
	}
	if label != "snmpd-target" || layer != "collect" || hostID != 7 {
		t.Fatalf("设备节点字段不符: %s/%s/host=%d", label, layer, hostID)
	}

	// 五条 discovery 边：confirmed + last_seen=采集时刻；快照原文留痕
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_edges WHERE origin='discovery' AND state='confirmed'`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("应 5 条 confirmed discovery 边: %v %d", err, n)
	}
	var lastSeen int64
	if err := db.QueryRow(`SELECT last_seen_at FROM graph_edges WHERE relation='remote_write'`).Scan(&lastSeen); err != nil || lastSeen != 1700000010000 {
		t.Fatalf("last_seen 应为快照采集时刻: %v %d", err, lastSeen)
	}
	var payload string
	if err := db.QueryRow(`SELECT payload FROM topology_snapshots WHERE id=?`, res.SnapshotID).Scan(&payload); err != nil || payload == "" {
		t.Fatalf("快照原文应留痕: %v %q", err, payload)
	}
	var status string
	if err := db.QueryRow(`SELECT status FROM topology_snapshots WHERE id=?`, res.SnapshotID).Scan(&status); err != nil || status != "applied" {
		t.Fatalf("快照状态应 applied: %v %s", err, status)
	}

	// 重复导入幂等：同快照再导不翻倍，last_seen 刷新
	res2, err := s.Ingest(raw, req, actor)
	if err != nil {
		t.Fatalf("重复导入失败: %v", err)
	}
	if res2.EdgesConfirmed != 5 || res2.EdgesExpired != 0 {
		t.Fatalf("重复导入应幂等: %+v", res2)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_edges WHERE origin='discovery'`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("重复导入后仍应 5 条: %v %d", err, n)
	}

	// 全量快照衰减：缺席边（只导 1 条）→ 其余 4 条 expired、在席 1 条 confirmed
	raw3, req3 := ingestReq(7, factTableEdges()[:1], TopologyDeviceRef{Name: "snmpd-target"})
	if _, err := s.Ingest(raw3, req3, actor); err != nil {
		t.Fatalf("衰减导入失败: %v", err)
	}
	var confirmed, expired int
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_edges WHERE origin='discovery' AND state='confirmed'`).Scan(&confirmed); err != nil {
		t.Fatalf("confirmed 计数: %v", err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_edges WHERE origin='discovery' AND state='expired'`).Scan(&expired); err != nil {
		t.Fatalf("expired 计数: %v", err)
	}
	if confirmed != 1 || expired != 4 {
		t.Fatalf("衰减语义不符: confirmed=%d expired=%d", confirmed, expired)
	}
}

func TestTopologyIngestEdgeEndpointAutoDeviceAndErrors(t *testing.T) {
	db := topologyTestDB(t)
	seedTopologyWorld(t, db)
	s := &TopologyService{DB: db}
	actor := repo.AuditActor{Name: "tester"}

	// 边端点设备未在 devices 声明 → 自动并入落图（去重语义）
	raw, req := ingestReq(7, factTableEdges())
	res, err := s.Ingest(raw, req, actor)
	if err != nil {
		t.Fatalf("导入失败: %v", err)
	}
	if res.DevicesUpserted != 1 {
		t.Fatalf("端点设备应自动并入: %+v", res)
	}

	// 未知设备（未建档）→ 422 unknown_device，不代建
	badReq := TopologyIngestRequest{HostID: 7, Edges: []TopologyEdgeRef{
		{Src: TopologyEndpointRef{Kind: "component_instance", Component: "vmagent"},
			Dst:      TopologyEndpointRef{Kind: "device", DeviceName: "no-such-device"},
			Relation: "scrape"},
	}}
	_, err = s.Ingest([]byte(`{}`), badReq, actor)
	ie, ok := err.(*IngestError)
	if !ok || ie.Status != 422 || ie.Code != "unknown_device" {
		t.Fatalf("未建档设备应 422 unknown_device: %v", err)
	}

	// 未知组件端点（主机上无实例）→ 422 unknown_component_endpoint
	raw, req = ingestReq(7, []TopologyEdgeRef{
		{Src: TopologyEndpointRef{Kind: "component_instance", Component: "telegraf"}, Dst: TopologyEndpointRef{Kind: "component_instance", Component: "victoria-metrics"}, Relation: "push"},
	})
	_, err = s.Ingest(raw, req, actor)
	if ie, ok := err.(*IngestError); !ok || ie.Status != 422 || ie.Code != "unknown_component_endpoint" {
		t.Fatalf("未知组件端点应 422: %v", err)
	}

	// 实例节点未落图（先删边与节点模拟回写缺失）→ 422 instance_node_missing，导入不代建
	mustExec(t, db, `DELETE FROM graph_edges WHERE src_node_id=(SELECT id FROM graph_nodes WHERE ref_id='component_instance:51')
	   OR dst_node_id=(SELECT id FROM graph_nodes WHERE ref_id='component_instance:51')`)
	mustExec(t, db, `DELETE FROM graph_nodes WHERE ref_id='component_instance:51'`)
	raw, req = ingestReq(7, []TopologyEdgeRef{
		{Src: TopologyEndpointRef{Kind: "component_instance", Component: "vmagent"}, Dst: TopologyEndpointRef{Kind: "component_instance", Component: "victoria-metrics"}, Relation: "remote_write"},
	})
	_, err = s.Ingest(raw, req, actor)
	if ie, ok := err.(*IngestError); !ok || ie.Status != 422 || ie.Code != "instance_node_missing" {
		t.Fatalf("实例节点缺失应 422 instance_node_missing: %v", err)
	}

	// host 不存在 → 422 unknown_host
	raw, req = ingestReq(99, nil)
	_, err = s.Ingest(raw, req, actor)
	if ie, ok := err.(*IngestError); !ok || ie.Status != 422 || ie.Code != "unknown_host" {
		t.Fatalf("未知宿主应 422: %v", err)
	}

	// relation 词表拦截（大写/空/超长）
	raw, req = ingestReq(7, []TopologyEdgeRef{
		{Src: TopologyEndpointRef{Kind: "component_instance", Component: "vmagent"}, Dst: TopologyEndpointRef{Kind: "component_instance", Component: "victoria-metrics"}, Relation: "Remote-Write"},
	})
	_, err = s.Ingest(raw, req, actor)
	if ie, ok := err.(*IngestError); !ok || ie.Status != 422 || ie.Code != "invalid_relation" {
		t.Fatalf("relation 词表外应 422 invalid_relation: %v", err)
	}

	// 宿主缺省 → 422 invalid_snapshot
	_, err = s.Ingest([]byte(`{}`), TopologyIngestRequest{Edges: nil}, actor)
	if ie, ok := err.(*IngestError); !ok || ie.Status != 422 || ie.Code != "invalid_snapshot" {
		t.Fatalf("host_id 缺省应 422 invalid_snapshot: %v", err)
	}
}

func TestTopologyIngestDeviceRefVariants(t *testing.T) {
	db := topologyTestDB(t)
	seedTopologyWorld(t, db)
	s := &TopologyService{DB: db}
	actor := repo.AuditActor{Name: "tester"}

	// device_id 引用 + 名实不符拦截
	id64 := int64(2)
	raw, req := ingestReq(7, factTableEdges(), TopologyDeviceRef{DeviceID: &id64, Name: "wrong-name"})
	_, err := s.Ingest(raw, req, actor)
	if ie, ok := err.(*IngestError); !ok || ie.Code != "device_name_mismatch" {
		t.Fatalf("名实不符应 422 device_name_mismatch: %v", err)
	}

	// device_id 引用（不带名）→ 正常落图
	raw, req = ingestReq(7, factTableEdges(), TopologyDeviceRef{DeviceID: &id64})
	res, err := s.Ingest(raw, req, actor)
	if err != nil {
		t.Fatalf("device_id 引用导入失败: %v", err)
	}
	if res.DevicesUpserted != 1 || res.EdgesConfirmed != 5 {
		t.Fatalf("device_id 引用导入结果不符: %+v", res)
	}
	// label 取档案名（非快照自称）
	var label string
	if err := db.QueryRow(`SELECT label FROM graph_nodes WHERE ref_id='device:2'`).Scan(&label); err != nil || label != "snmpd-target" {
		t.Fatalf("设备节点 label 应取档案名: %v %q", err, label)
	}

	// 第二台设备仅作边端点引用 → 自动并入
	raw, req = ingestReq(7, append(factTableEdges(), TopologyEdgeRef{
		Src:      TopologyEndpointRef{Kind: "device", DeviceName: "sw-testbed-01"},
		Dst:      TopologyEndpointRef{Kind: "device", DeviceName: "snmpd-target"},
		Relation: "lldp_neighbor",
	}))
	if _, err := s.Ingest(raw, req, actor); err != nil {
		t.Fatalf("设备间边导入失败: %v", err)
	}
	nodeID, err := db.GraphNodeIDByRef("device", "device:3")
	if err != nil || nodeID == 0 {
		t.Fatalf("sw-testbed-01 节点应自动落图: %v %d", err, nodeID)
	}
	// 审计留痕
	var auditN int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`, model.AuditActionTopologyIngest).Scan(&auditN); err != nil || auditN == 0 {
		t.Fatalf("topology_ingest 审计应留痕: %v %d", err, auditN)
	}
}

package repo

import (
	"testing"
)

// 真机校验锚点（TASK 验收 7）：部署回写图投影——host 节点 + 组件实例节点（真实键名，
// 无演示前缀）+ 依赖边（origin=config_ref）；幂等重放不重复落行；依赖端不在批内不虚构边。
func TestUpsertGraphProjectionForDeploy(t *testing.T) {
	db := dispatchTestDB(t)
	instances := []GraphProjectionInstance{
		{InstanceID: 101, ComponentKey: "victoria-metrics"},
		{InstanceID: 102, ComponentKey: "vmagent"},
		{InstanceID: 103, ComponentKey: "snmp-exporter"},
	}
	edges := []GraphProjectionEdge{
		{FromKey: "victoria-metrics", ToKey: "vmagent", Relation: "remote_write"},
		{FromKey: "victoria-metrics", ToKey: "vmagent", Relation: "remote_write"}, // 重复边去重
		{FromKey: "snmp-exporter", ToKey: "vmagent", Relation: "scrape"},
		{FromKey: "loki", ToKey: "promtail", Relation: "depends_on"}, // 依赖端不在批内——不虚构
	}
	if err := db.UpsertGraphProjectionForDeploy(7, "testbed-host", instances, edges); err != nil {
		t.Fatalf("投影: %v", err)
	}
	// 幂等重放
	if err := db.UpsertGraphProjectionForDeploy(7, "testbed-host", instances, edges); err != nil {
		t.Fatalf("重放: %v", err)
	}
	var hostCount, instCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_nodes WHERE kind='host' AND label='testbed-host'`).Scan(&hostCount); err != nil || hostCount != 1 {
		t.Fatalf("host 节点=%d err=%v（须恰 1 且为真实主机名）", hostCount, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_nodes WHERE kind='component_instance'`).Scan(&instCount); err != nil || instCount != 3 {
		t.Fatalf("实例节点=%d err=%v", instCount, err)
	}
	var edgeCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_edges`).Scan(&edgeCount); err != nil || edgeCount != 2 {
		t.Fatalf("边=%d err=%v（重复去重+批外依赖不虚构）", edgeCount, err)
	}
	var demo int
	if err := db.QueryRow(`SELECT COUNT(*) FROM graph_nodes WHERE label LIKE '[演示]%'`).Scan(&demo); err != nil || demo != 0 {
		t.Fatalf("演示前缀节点=%d（真数据投影禁演示标）", demo)
	}
	var rel string
	if err := db.QueryRow(`SELECT relation FROM graph_edges ORDER BY relation LIMIT 1`).Scan(&rel); err != nil || (rel != "remote_write" && rel != "scrape") {
		t.Fatalf("边 relation=%q err=%v", rel, err)
	}
}

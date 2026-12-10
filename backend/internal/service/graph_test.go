// graph_test.go —— 链路图服务单测（副线 B 2026-10-30，TASK 验收 7/副线 B 点名）：
//
//	状态合成口径：节点状态唯一来源=health_observations 最近一次合成记录，无记录一律
//	unknown（全局铁律①：禁默认绿）；下钻四源依据未合成时全部显 unknown。
//	演示打标：[演示] 前缀节点 node.demo=true、任一节点演示则整体 demo_seeded+demo_note、
//	边随两端节点任一演示即标。
//	空集口径：nodes/edges 空集一律 []（禁 null，SPEC 10.1.0），空态 available=false+reason
//	（禁白屏、禁拿别的对象垫数据）；topology 视图只装 discovery 边与 device/device_port 节点。
//	下钻/边详情：主绑定的 primary 判定依据（含 verified=0 待核口径拦截语义）。
//
// 库为临时库（migrations 真跑），种子数据 raw SQL 直插，零真实网络。
package service

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func graphTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "graph.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func mustExec(t *testing.T, db *repo.DB, q string) {
	t.Helper()
	if _, err := db.Exec(q); err != nil {
		t.Fatalf("种子: %v\nSQL: %s", err, q)
	}
}

// seedGraphWorld 最小图世界：演示主机节点（[演示] 前缀）+ 真实主机节点 + 组件实例节点；
// discovery 边（两 device 语义位借 host 节点承载亦合法——按 origin 过滤而非 kind）、
// config_ref 边；一条主绑定；演示节点带合成记录。
// 节点：1=[演示] host-a（host）、2=host-b（host）、3=component_instance、4=device（topology 用）。
// 边：11=1→3（config_ref，端点在 component 视图）、12=4→4（discovery，topology 视图自环合法）。
func seedGraphWorld(t *testing.T, db *repo.DB) {
	t.Helper()
	ts := "1700000000000"
	for _, q := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(5,'[演示] host-a','127.0.0.1',22,'ops','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(6,'host-b','127.0.0.2',22,'ops','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at)
		   VALUES(9,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(41,9,5,'snmp-exporter@a','pull','mibui-snmp-exporter.service','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(1,'host','host:5','[演示] host-a','access',5,` + ts + `,` + ts + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(2,'host','host:6','host-b','access',6,` + ts + `,` + ts + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(3,'component_instance','component_instance:41','[演示] snmp-exporter@a','component',5,` + ts + `,` + ts + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(4,'device','device:2','switch-2','access',NULL,` + ts + `,` + ts + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(11,1,3,'config_ref','deployed_on','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(12,4,4,'discovery','lldp_neighbor','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO edge_metric_bindings(id,edge_id,metric_key,role,unit,source_table,verified,created_at)
		   VALUES(101,11,'ifHCInOctets','primary','bps','vm',1,` + ts + `)`,
		`INSERT INTO health_observations(id,node_kind,node_id,state,sources,probe_conflict,basis,computed_at,created_at)
		   VALUES(201,'graph_node','host:5','degraded','{"deploy_record":{"state":"warn","applicable":true,"at":1700000000000,"note":"部署记录：degraded"},"probe_ext":{"state":"down","applicable":true,"at":1700000000500,"note":"平台探活：不通"},"probe_local":{"state":"unknown","applicable":false,"note":"Agent 未接入"},"data_plane":{"state":"unknown","applicable":false,"note":"无抓取面"},"freshness":{"state":"unknown","applicable":false,"note":"主机聚合节点不适用"}}',0,'{"worst_source":"probe_ext","summary":"最差源=probe_ext(down)：两路探活冲突见 probe_conflict 标记","vm_reachable":true}',1700000001000,` + ts + `)`,
	} {
		mustExec(t, db, q)
	}
}

func findNode(out *GraphOut, id int64) *GraphNodeOut {
	for i := range out.Nodes {
		if out.Nodes[i].ID == id {
			return &out.Nodes[i]
		}
	}
	return nil
}

func findEdge(out *GraphOut, id int64) *GraphEdgeOut {
	for i := range out.Edges {
		if out.Edges[i].ID == id {
			return &out.Edges[i]
		}
	}
	return nil
}

// ---- 空集口径 ----

func TestGraphBuildEmptySetsAreEmptyArrays(t *testing.T) {
	db := graphTestDB(t)
	s := &GraphService{DB: db}
	out, err := s.Build("component")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// 空集一律 [] 禁 null（SPEC 10.1.0）——序列化层断言
	b, _ := json.Marshal(out.Nodes)
	if string(b) != "[]" {
		t.Fatalf("空库 nodes 应序列化为 []: %s", b)
	}
	b, _ = json.Marshal(out.Edges)
	if string(b) != "[]" {
		t.Fatalf("空库 edges 应序列化为 []: %s", b)
	}
	// 空态如实显形：available=false + reason（禁白屏、禁拿别的对象垫数据）
	if out.Available {
		t.Fatalf("空库 available 应为 false")
	}
	if !strings.Contains(out.Reason, "图数据为空") {
		t.Fatalf("component 空态 reason 应为图数据为空: %s", out.Reason)
	}
	if out.DataTime != nil {
		t.Fatalf("空库 data_time 应为 null: %v", out.DataTime)
	}
	if out.DemoSeeded {
		t.Fatalf("空库不得冒充演示数据")
	}

	// topology 空态 reason 为拓扑边语义（非图数据为空）
	out, err = s.Build("topology")
	if err != nil {
		t.Fatalf("Build(topology): %v", err)
	}
	if out.Available || !strings.Contains(out.Reason, "拓扑边数据") {
		t.Fatalf("topology 空态应 available=false + 拓扑 reason: %v / %s", out.Available, out.Reason)
	}
}

// ---- 视图装配与状态合成口径 ----

func TestGraphBuildStateSynthesisAndViews(t *testing.T) {
	db := graphTestDB(t)
	seedGraphWorld(t, db)
	s := &GraphService{DB: db}

	out, err := s.Build("component")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if out.Available != true || out.View != "component" {
		t.Fatalf("component 视图应 available: %+v", out)
	}
	if len(out.Nodes) != 4 || len(out.Edges) != 2 {
		t.Fatalf("component 视图应 4 节点 2 边: %d/%d", len(out.Nodes), len(out.Edges))
	}

	// 状态合成口径①：有合成记录 → state/时刻/依据取记录（健康合成唯一事实源）
	n1 := findNode(out, 1)
	if n1 == nil {
		t.Fatalf("节点 1 缺失")
	}
	if n1.State != "degraded" || n1.StateComputedAt == nil || *n1.StateComputedAt != 1700000001000 {
		t.Fatalf("演示节点应取 health_observations 最近记录: %+v", n1)
	}
	if n1.HealthBasis == "" || !strings.Contains(n1.HealthBasis, "probe_conflict") {
		t.Fatalf("合成依据应透出: %q", n1.HealthBasis)
	}
	// 状态合成口径②：无合成记录 → 一律 unknown，computed_at=nil（禁默认绿——全局铁律①）
	n2 := findNode(out, 2)
	if n2 == nil || n2.State != model.HealthUnknown || n2.StateComputedAt != nil || n2.HealthBasis != "" {
		t.Fatalf("无记录节点应 unknown 置灰: %+v", n2)
	}
	// 实例节点无记录同样 unknown
	n3 := findNode(out, 3)
	if n3 == nil || n3.State != model.HealthUnknown {
		t.Fatalf("实例节点无记录应 unknown: %+v", n3)
	}
	if out.DataTime == nil || *out.DataTime != 1700000000000 {
		t.Fatalf("data_time 应为图域最新写入时刻: %v", out.DataTime)
	}

	// topology 视图：只装 device/device_port 节点 + discovery 边（端点不在视图的边跳过）
	out, err = s.Build("topology")
	if err != nil {
		t.Fatalf("Build(topology): %v", err)
	}
	if len(out.Nodes) != 1 || out.Nodes[0].ID != 4 {
		t.Fatalf("topology 视图只装 device 节点: %+v", out.Nodes)
	}
	if len(out.Edges) != 1 || out.Edges[0].ID != 12 {
		t.Fatalf("topology 视图只装 discovery 边: %+v", out.Edges)
	}
	if !out.Available {
		t.Fatalf("topology 有数据应 available: %+v", out)
	}

	// 视图词表外参数由 API 层拦（service 层 Build 只认三种，原样透传）
	out, err = s.Build("")
	if err != nil {
		t.Fatalf("Build(empty): %v", err)
	}
	if out.View != "component" {
		t.Fatalf("空 view 缺省 component: %s", out.View)
	}
}

// ---- 演示打标 ----

func TestGraphBuildDemoMarking(t *testing.T) {
	db := graphTestDB(t)
	seedGraphWorld(t, db)
	s := &GraphService{DB: db}
	out, err := s.Build("component")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// 节点级：[演示] 前缀即 demo；无前缀不标
	n1 := findNode(out, 1)
	if n1 == nil || !n1.Demo {
		t.Fatalf("[演示] 前缀节点应 demo=true: %+v", n1)
	}
	n2 := findNode(out, 2)
	if n2 == nil || n2.Demo {
		t.Fatalf("无前缀节点不得标 demo: %+v", n2)
	}
	// 整体提示：任一节点演示 → demo_seeded + demo_note（演示数据显式打标，禁冒充真实状态）
	if !out.DemoSeeded || out.DemoNote == "" {
		t.Fatalf("含演示节点应整体打标: %+v", out)
	}
	if !strings.Contains(out.DemoNote, "演示") {
		t.Fatalf("demo_note 应说明演示语义: %s", out.DemoNote)
	}

	// 边级：随两端节点任一演示即标（config_ref 边 1→3 两端均演示）；纯真实端点不标
	e11 := findEdge(out, 11)
	if e11 == nil || !e11.Demo {
		t.Fatalf("演示端点的边应 demo=true: %+v", e11)
	}
	e12 := findEdge(out, 12)
	if e12 == nil || e12.Demo {
		t.Fatalf("真实端点的边不得标 demo: %+v", e12)
	}

	// 全真实库：无演示数据时整体不打标
	db2 := graphTestDB(t)
	mustExec(t, db2, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
	   VALUES(20,'host','host:6','host-b','access',NULL,1700000000000,1700000000000)`)
	out2, err := (&GraphService{DB: db2}).Build("component")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if out2.DemoSeeded || out2.DemoNote != "" {
		t.Fatalf("全真实库不得打演示标: %+v", out2)
	}
}

// ---- 节点下钻（404 语义与四源依据） ----

func TestGraphNodeDetail(t *testing.T) {
	db := graphTestDB(t)
	seedGraphWorld(t, db)
	s := &GraphService{DB: db}

	// 不存在 → nil（API 层映射 404，禁 500 冒充）
	detail, err := s.NodeDetail(99999)
	if err != nil {
		t.Fatalf("假节点应 nil,nil 而非错误: %v", err)
	}
	if detail != nil {
		t.Fatalf("假节点应 nil: %+v", detail)
	}

	// host 节点下钻：有合成记录 → 状态与四源依据取记录（health_observations 唯一事实源）；
	// 无记录节点 → 维持 unknown 占位（禁涂绿铁律①）。演示标记随节点。
	detail, err = s.NodeDetail(1)
	if err != nil {
		t.Fatalf("NodeDetail: %v", err)
	}
	if detail["demo"] != true {
		t.Fatalf("演示节点下钻应带 demo 标记: %v", detail["demo"])
	}
	if detail["health_state"] != "degraded" {
		t.Fatalf("有记录节点下钻 health_state 应取合成记录: %v", detail["health_state"])
	}
	sources, ok := detail["health_sources"].(map[string]any)
	if !ok {
		t.Fatalf("health_sources 应为对象: %T", detail["health_sources"])
	}
	for _, k := range []string{"deploy_record", "probe_ext", "probe_local", "data_plane", "freshness"} {
		if _, ok := sources[k].(map[string]any); !ok {
			t.Fatalf("四源缺 %s: %+v", k, sources)
		}
	}
	if pe := sources["probe_ext"].(map[string]any); pe["state"] != model.HealthDown {
		t.Fatalf("有记录节点 probe_ext 应取记录值 down: %v", pe["state"])
	}
	if detail["health_computed_at"] != int64(1700000001000) {
		t.Fatalf("下钻应透出合成时刻: %v", detail["health_computed_at"])
	}

	// 无记录节点（host:6）：五源占位全 unknown（查询侧无记录一律 unknown）
	detail2, err := s.NodeDetail(2)
	if err != nil {
		t.Fatalf("NodeDetail(2): %v", err)
	}
	if detail2["health_state"] != model.HealthUnknown {
		t.Fatalf("无记录节点下钻 health_state 应 unknown（四源未合成）: %v", detail2["health_state"])
	}
	sources2, ok := detail2["health_sources"].(map[string]any)
	if !ok {
		t.Fatalf("health_sources 应为对象: %T", detail2["health_sources"])
	}
	for _, k := range []string{"deploy_record", "probe_ext", "probe_local", "data_plane", "freshness"} {
		src, ok := sources2[k].(map[string]any)
		if !ok {
			t.Fatalf("四源缺 %s: %+v", k, sources2)
		}
		if src["state"] != model.HealthUnknown {
			t.Fatalf("四源 %s 应 unknown: %v", k, src["state"])
		}
	}
	if h, ok := detail["host"].(*model.Host); !ok || h == nil || h.ID != 5 {
		t.Fatalf("host 下钻应携主机档案: %T", detail["host"])
	}
	if _, ok := detail["instances"]; !ok {
		t.Fatalf("host 下钻应携实例清单")
	}

	// component_instance 节点下钻：实例+组件档案
	detail, err = s.NodeDetail(3)
	if err != nil {
		t.Fatalf("NodeDetail(3): %v", err)
	}
	inst, ok := detail["instance"].(*model.ComponentInstance)
	if !ok || inst == nil || inst.ID != 41 {
		t.Fatalf("实例节点下钻应携实例: %T", detail["instance"])
	}
	comp, ok := detail["component"].(*model.Component)
	if !ok || comp == nil || comp.Key != "snmp-exporter" {
		t.Fatalf("实例节点下钻应携组件档案: %T", detail["component"])
	}
}

// ---- 边详情（primary 判定依据与演示标记） ----

func TestGraphEdgeDetail(t *testing.T) {
	db := graphTestDB(t)
	seedGraphWorld(t, db)
	s := &GraphService{DB: db}

	// 不存在 → nil（API 层映射 404）
	detail, err := s.EdgeDetail(99999)
	if err != nil || detail != nil {
		t.Fatalf("假边应 nil,nil: %v / %+v", err, detail)
	}

	// 边 11：有 primary 绑定（verified=1，vm 抓取面）→ 判定依据透出
	detail, err = s.EdgeDetail(11)
	if err != nil {
		t.Fatalf("EdgeDetail: %v", err)
	}
	basis, ok := detail["primary_basis"].(map[string]any)
	if !ok {
		t.Fatalf("primary_basis 应为对象: %T", detail["primary_basis"])
	}
	if basis["metric_key"] != "ifHCInOctets" {
		t.Fatalf("primary 判定依据应携 metric_key: %+v", basis)
	}
	note, _ := basis["note"].(string)
	if !strings.Contains(note, "抓取面") {
		t.Fatalf("vm 来源 primary 的 note 应为抓取面口径: %s", note)
	}
	if detail["demo"] != true {
		t.Fatalf("演示端点的边详情应 demo=true: %v", detail["demo"])
	}
	if _, ok := detail["demo_note"]; !ok {
		t.Fatalf("演示边应携 demo_note: %+v", detail)
	}

	// 无 primary 绑定的边：恒显未知口径（边不渲染状态色）
	mustExec(t, db, `INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
	   VALUES(13,2,2,'config_ref','deployed_on','unknown',1700000000000,1700000000000)`)
	detail, err = s.EdgeDetail(13)
	if err != nil {
		t.Fatalf("EdgeDetail(13): %v", err)
	}
	basis = detail["primary_basis"].(map[string]any)
	note, _ = basis["note"].(string)
	if !strings.Contains(note, "恒显未知") {
		t.Fatalf("无 primary 绑定应显恒未知口径: %s", note)
	}
	if detail["demo"] != false {
		t.Fatalf("真实端点边不得标 demo: %v", detail["demo"])
	}

	// primary 待核口径（verified=0）：禁入判定链、边态显未知
	mustExec(t, db, `INSERT INTO edge_metric_bindings(id,edge_id,metric_key,role,unit,source_table,verified,created_at)
	   VALUES(102,13,'some_metric','primary','',  'vm',0,1700000000000)`)
	detail, err = s.EdgeDetail(13)
	if err != nil {
		t.Fatalf("EdgeDetail(13): %v", err)
	}
	basis = detail["primary_basis"].(map[string]any)
	note, _ = basis["note"].(string)
	if !strings.Contains(note, "待核口径") || !strings.Contains(note, "禁入判定链") {
		t.Fatalf("verified=0 primary 应显待核口径拦截语义: %s", note)
	}
}

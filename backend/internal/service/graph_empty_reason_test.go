// graph_empty_reason_test.go —— 图空态 reason 如实措辞单测（图回填批次）：
// graph-reality-check-b §2.1 接口错教训——档案在库、空的只是图时，reason 不得把「图未回填」
// 误报成「尚无主机/实例/设备档案入库」误导排障方向；topology 视图同理（导入已运行时不得
// 再称「导入 API 未运行」）。空库措辞维持原口径（既有 graph_test.go 断言兼容）。
package service

import (
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
)

func reasonTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "reason.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func TestGraphEmptyReasonWithProfilesInDB(t *testing.T) {
	db := reasonTestDB(t)
	ts := "1700000000000"
	mustExec(t, db, `INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
	   VALUES(8,'testbed-host','192.0.2.120',22,'root','unknown',`+ts+`,`+ts+`)`)
	mustExec(t, db, `INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,created_at,updated_at)
	   VALUES(9,'snmpd-target','192.0.2.120','server','incomplete','unknown',`+ts+`,`+ts+`)`)
	s := &GraphService{DB: db}

	out, err := s.Build("component")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if out.Available {
		t.Fatalf("图节点空时应 available=false")
	}
	// 误报修正：档案在库时不得称「尚无…入库」，须指向回填通道
	if strings.Contains(out.Reason, "尚无主机") {
		t.Fatalf("档案在库不得误报无档案: %s", out.Reason)
	}
	for _, want := range []string{"图数据为空", "已在库", "未回填"} {
		if !strings.Contains(out.Reason, want) {
			t.Fatalf("reason 应含 %q: %s", want, out.Reason)
		}
	}
}

func TestGraphEmptyReasonEmptyDBUnchanged(t *testing.T) {
	db := reasonTestDB(t)
	s := &GraphService{DB: db}
	out, err := s.Build("component")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !strings.Contains(out.Reason, "尚无主机/实例/设备档案入库") {
		t.Fatalf("真空库应维持原措辞: %s", out.Reason)
	}
}

func TestGraphTopologyReasonAfterImport(t *testing.T) {
	db := reasonTestDB(t)
	ts := "1700000000000"
	// discovery 边存在但端点均为组件面（两个 host 节点承载）——导入已运行、设备面为空的实况
	mustExec(t, db, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,created_at,updated_at)
	   VALUES(30,'host','host:8','h8','',`+ts+`,`+ts+`)`)
	mustExec(t, db, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,created_at,updated_at)
	   VALUES(31,'host','host:9','h9','',`+ts+`,`+ts+`)`)
	mustExec(t, db, `INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
	   VALUES(40,30,31,'discovery','remote_write','confirmed',`+ts+`,`+ts+`)`)
	s := &GraphService{DB: db}

	out, err := s.Build("topology")
	if err != nil {
		t.Fatalf("Build(topology): %v", err)
	}
	if out.Available {
		t.Fatalf("设备面无边应 available=false")
	}
	// 导入已运行：不得再误报「导入 API 未运行、无 origin=discovery 记录」
	if strings.Contains(out.Reason, "未运行") {
		t.Fatalf("导入已运行不得误报未运行: %s", out.Reason)
	}
	for _, want := range []string{"无拓扑边数据", "discovery 边 1 条"} {
		if !strings.Contains(out.Reason, want) {
			t.Fatalf("reason 应含 %q: %s", want, out.Reason)
		}
	}

	// 设备面节点在（快照导入过设备）+ 无设备面边 → 措辞指向组件面端点
	mustExec(t, db, `INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
	   VALUES(32,'device','device:9','snmpd-target','collect',8,`+ts+`,`+ts+`)`)
	out, err = s.Build("topology")
	if err != nil {
		t.Fatalf("Build(topology) with device: %v", err)
	}
	if out.Available || len(out.Nodes) != 1 {
		t.Fatalf("设备节点应显形且仍无边: %+v", out)
	}
	if !strings.Contains(out.Reason, "端点均在组件面") {
		t.Fatalf("reason 应指向组件面端点实况: %s", out.Reason)
	}
}

package api

// cluster_progress_test.go —— 组进度聚合：steps 展平计数与终态口径。

import (
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestClusterGroupProgressCounts(t *testing.T) {
	s := clusterAPITestServer(t)
	gid, orders := autoVerdictGroup(t, s)
	// 单 A：3 步全成；单 B：4 步中 2 成 1 败 1 待（展平序号 2 为失败步）。
	stepsA := `{"hosts":[{"host_id":1,"steps":[{"status":"succeeded"},{"status":"succeeded"},{"status":"skipped"}]}]}`
	stepsB := `{"hosts":[{"host_id":1,"steps":[{"status":"succeeded"},{"status":"succeeded"}]},{"host_id":2,"steps":[{"status":"failed"},{"status":"pending"}]}]}`
	if _, err := s.DB.Exec(`UPDATE deploy_orders SET steps=?, status='succeeded' WHERE id=?`, stepsA, orders[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE deploy_orders SET steps=?, status='running' WHERE id=?`, stepsB, orders[1]); err != nil {
		t.Fatal(err)
	}
	g := groupRow(t, s, gid)
	p := s.clusterGroupProgress(g)
	if p.StepsTotal != 7 || p.StepsDone != 5 {
		t.Fatalf("总步数/完成步数应为 7/5: %+v", p)
	}
	if !p.Active || p.State != "in_flight" {
		t.Fatalf("有 running 单应为 in_flight: %+v", p)
	}
	var b *model.ClusterOrderProgress
	for i := range p.Orders {
		if p.Orders[i].OrderID == orders[1] {
			b = &p.Orders[i]
		}
	}
	if b == nil || b.FailedStep != 2 {
		t.Fatalf("单 B 失败步展平序号应为 2: %+v", b)
	}
	// B 落失败终态后：整组 failed、无在途。
	if _, err := s.DB.Exec(`UPDATE deploy_orders SET status='failed' WHERE id=?`, orders[1]); err != nil {
		t.Fatal(err)
	}
	p = s.clusterGroupProgress(groupRow(t, s, gid))
	if p.Active || p.State != "failed" {
		t.Fatalf("全单落定且有失败应为 failed: %+v", p)
	}
}

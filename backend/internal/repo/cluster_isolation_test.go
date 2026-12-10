package repo

import (
	"testing"

	"mibui-fusion/backend/internal/model"
)

//  隔离基分配：第一组 0（存量口径）、其后依次 1、2（只增不复用）。
func TestIsolationBaseAssignment(t *testing.T) {
	db := clusterTestDB(t)
	actor := AuditActor{Name: "tester"}
	mk := func() int64 {
		gid, err := db.CreateClusterDeployGroup(CreateClusterDeployGroupParams{
			TemplateID: 7, TemplateName: "vm-cluster", TemplateVersion: 2, Tier: "mixed",
			SpecSnapshot: []byte(`{"tier":"mixed","shards":1,"replication_factor":1,"nodes":[]}`),
			ScaleNote:    model.ClusterScaleAnnotation, Actor: actor,
		})
		if err != nil {
			t.Fatalf("建组: %v", err)
		}
		return gid
	}
	g1, g2, g3 := mk(), mk(), mk()
	for gid, want := range map[int64]int{g1: 0, g2: 1, g3: 2} {
		g, err := db.GetClusterDeployGroup(gid)
		if err != nil || g == nil {
			t.Fatalf("回读组 %d: %v", gid, err)
		}
		if g.IsolationBase != want {
			t.Fatalf("组 %d 隔离基=%d，期望 %d", gid, g.IsolationBase, want)
		}
	}
}

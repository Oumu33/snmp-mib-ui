package deploy

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// TestSameHostStorageNodes ：单组件 storageNode 派生只认真实
// 端点——同机无 vmstorage 不派生（旧口径无条件拼本机 IP:8400 已废）；
// 在册 vmstorage 派生其发布口；隔离组成员按 -gN 偏移；同单共装派生。
func TestSameHostStorageNodes(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h519", MgmtIP: "192.0.2.120", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(401,'vmstorage','vmstorage','metrics',1),(402,'vminsert','vminsert','metrics',1)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	plan := &model.OrderTargetPlan{ResolvedKeys: []string{"vminsert"}, HostIDs: []int64{hostID}}

	// 无 vmstorage 实例 → 不派生（模板已无假默认，落空即无 storageNode）。
	if got := e.sameHostStorageNodes(plan, hostID, "vminsert", "8400"); len(got) != 0 {
		t.Fatalf("无 storage 时不应派生: %v", got)
	}
	if ov := e.dockerArgOverrides(plan, hostID, "vminsert"); ov != nil {
		if _, ok := ov["-storageNode="]; ok {
			t.Fatalf("无 storage 时不应产 storageNode 覆盖: %v", ov)
		}
	}

	// 同单共装 vmstorage → 派生本机计划口。
	planCo := &model.OrderTargetPlan{ResolvedKeys: []string{"vminsert", "vmstorage"}, HostIDs: []int64{hostID}}
	if got := e.sameHostStorageNodes(planCo, hostID, "vminsert", "8400"); len(got) != 1 || got[0] != "192.0.2.120:8400" {
		t.Fatalf("同单共装派生不对: %v", got)
	}

	// 在册 vmstorage（单机落位）→ 派生 8400/8401。
	if _, err := db.UpsertInstanceForDeploy(401, hostID, "na", "mibui-vmstorage.service", "", model.InstanceRunning, "/opt/mibui-test"); err != nil {
		t.Fatalf("种 vmstorage 实例: %v", err)
	}
	if got := e.sameHostStorageNodes(plan, hostID, "vminsert", "8400"); len(got) != 1 || got[0] != "192.0.2.120:8400" {
		t.Fatalf("在册派生不对: %v", got)
	}
	if got := e.sameHostStorageNodes(plan, hostID, "vmselect", "8401"); len(got) != 1 || got[0] != "192.0.2.120:8401" {
		t.Fatalf("在册派生（select）不对: %v", got)
	}

	// 隔离组落位 vmstorage-g2 → 端口按基 2 偏移（8600）。
	db2 := engineTestDB(t)
	e2 := &Engine{db: db2, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	host2, err := db2.CreateHostWithAudit(repo.HostWriteParams{Name: "h519b", MgmtIP: "192.0.2.120", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机2: %v", err)
	}
	if _, err := db2.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(401,'vmstorage','vmstorage','metrics',1),(402,'vminsert','vminsert','metrics',1)`); err != nil {
		t.Fatalf("种组件2: %v", err)
	}
	if _, err := db2.UpsertInstanceForDeployScoped(401, host2, "na", "", "mibui-vmstorage-g2", model.InstanceRunning, "/opt/mibui-test"); err != nil {
		t.Fatalf("种隔离 vmstorage 实例: %v", err)
	}
	plan2 := &model.OrderTargetPlan{ResolvedKeys: []string{"vminsert"}, HostIDs: []int64{host2}}
	got := e2.sameHostStorageNodes(plan2, host2, "vminsert", "8400")
	if len(got) != 1 || got[0] != "192.0.2.120:8600" {
		t.Fatalf("隔离落位派生不对: %v", got)
	}
	if !strings.HasPrefix(got[0], "192.0.2.120:") {
		t.Fatalf("派生形态不对: %v", got)
	}
}

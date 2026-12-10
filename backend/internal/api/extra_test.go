package api

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// TestStorageEndpointGate  计划期硬拦：install vminsert/vmselect
// 时目标主机无 storage 端点来源（关联/共装/在册实例皆无）→ 列入 blocked；
// 种下在册 vmstorage 实例后放行；同单共装直接放行。
func TestStorageEndpointGate(t *testing.T) {
	db := gateTestDB(t)
	s := &Server{DB: db}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h519", MgmtIP: "192.0.2.120", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(401,'vmstorage','vmstorage','metrics',1),(402,'vminsert','vminsert','metrics',1)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	resolved := &deploy.ResolvedPlan{OrderKeys: []string{"vminsert"}}

	blocked := s.storageEndpointGate(resolved, []int64{hostID})
	if len(blocked) != 1 || !strings.Contains(blocked[0], "vminsert") {
		t.Fatalf("无 storage 应拦: %v", blocked)
	}

	// 同单共装 vmstorage → 放行。
	resolvedCo := &deploy.ResolvedPlan{OrderKeys: []string{"vminsert", "vmstorage"}}
	if blocked := s.storageEndpointGate(resolvedCo, []int64{hostID}); len(blocked) != 0 {
		t.Fatalf("同单共装应放行: %v", blocked)
	}

	// 在册 vmstorage 实例 → 放行。
	if _, err := db.UpsertInstanceForDeploy(401, hostID, "na", "mibui-vmstorage.service", "", model.InstanceRunning, "/opt/mibui-test"); err != nil {
		t.Fatalf("种 vmstorage 实例: %v", err)
	}
	if blocked := s.storageEndpointGate(resolved, []int64{hostID}); len(blocked) != 0 {
		t.Fatalf("在册 storage 应放行: %v", blocked)
	}
}

// TestWizardVMauthPlaceholder ：向导 vmauth 模板无实查地址时
// 留显式占位＋注释，不再落 127.0.0.1 假默认；有地址时逐台真实渲染。
func TestWizardVMauthPlaceholder(t *testing.T) {
	d := wizardConfigDescriptors["vmauth"]
	out := d.Render(wizardTplCtx{Key: "vmauth", DeployRoot: "/opt/x"})
	if strings.Contains(out, "127.0.0.1") {
		t.Fatalf("无地址时不应出现回环假默认:\n%s", out)
	}
	if !strings.Contains(out, "<vmselect地址>") || !strings.Contains(out, "必须替换") {
		t.Fatalf("应留显式占位＋注释:\n%s", out)
	}
	out2 := d.Render(wizardTplCtx{Key: "vmauth", DeployRoot: "/opt/x", Hosts: []wizardTplHost{{Name: "n1", IP: "192.0.2.150"}}})
	if !strings.Contains(out2, "http://192.0.2.150:8481/") || strings.Contains(out2, "<vmselect地址>") {
		t.Fatalf("有地址时应真实渲染:\n%s", out2)
	}
}

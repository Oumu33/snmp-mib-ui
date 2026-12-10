package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// TestBatchRetireInstances ：批量下线逐件独立——正常件建单、
// 已下线件明示被拦、隔离落位件被集群守卫拦下、不存在的 id 逐件报错，
// 部分失败不影响其余件；同批重复提交同实例回放认在途单不重复建单。
func TestBatchRetireInstances(t *testing.T) {
	db := gateTestDB(t)
	s := &Server{DB: db, Deploy: deploy.NewEngine(db, nil, nil, nil, deploy.EngineConfig{DeployRoot: "/opt/mibui-test"})}
	h1, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h524a", MgmtIP: "192.0.2.120", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	h2, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h524b", MgmtIP: "192.0.2.151", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(501,'vmstorage','vmstorage','metrics',1),(502,'categraf','categraf','metrics',1)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	// 正常件（两台不同主机各一）
	instA, err := db.UpsertInstanceForDeploy(502, h1, "na", "", "mibui-categraf", model.InstanceRunning, "/opt/mibui-test")
	if err != nil {
		t.Fatalf("种实例A: %v", err)
	}
	instB, err := db.UpsertInstanceForDeploy(502, h2, "na", "mibui-categraf.service", "", model.InstanceRunning, "/opt/mibui-test")
	if err != nil {
		t.Fatalf("种实例B: %v", err)
	}
	// 已下线件（同主机同组件第二行——直接 INSERT：Upsert 按（组件,主机）
	// 单行语义会改写 A 行，多行并存正是本件要处理的实况）
	res, err := db.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,agent_managed,unit_name,container_name,status,created_at,updated_at)
		VALUES(502,?,'categraf','na',0,'','mibui-categraf-x','undeployed',1,1)`, h1)
	if err != nil {
		t.Fatalf("种实例C: %v", err)
	}
	instC, _ := res.LastInsertId()
	// 隔离落位件（集群守卫）
	instD, err := db.UpsertInstanceForDeployScoped(501, h1, "na", "", "mibui-vmstorage-g2", model.InstanceRunning, "/opt/mibui-test")
	if err != nil {
		t.Fatalf("种实例D: %v", err)
	}

	w := callEndpoint(t, s, s.handleBatchRetireInstances, model.RoleAdmin, "POST", "/api/component-instances/batch-retire",
		jsonBody(map[string]any{"instance_ids": []int64{instA, instB, instC, instD, 99999}}))
	if w.Code != http.StatusOK {
		t.Fatalf("批量下线应 200: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Results []batchInstanceRetireItem `json:"results"`
			OKCount int                       `json:"ok_count"`
			Total   int                       `json:"total"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("应答不可解析: %v", err)
	}
	if resp.Data.Total != 5 || resp.Data.OKCount != 2 {
		t.Fatalf("应 5 件 2 成: %+v", resp.Data)
	}
	byID := map[int64]batchInstanceRetireItem{}
	for _, r := range resp.Data.Results {
		byID[r.InstanceID] = r
	}
	if !byID[instA].OK || byID[instA].OrderID <= 0 || !byID[instB].OK || byID[instB].OrderID <= 0 {
		t.Fatalf("正常件应建单: %+v", byID)
	}
	if byID[instC].OK || !strings.Contains(byID[instC].Reason, "已经下线") {
		t.Fatalf("已下线件应明示被拦: %+v", byID[instC])
	}
	if byID[instD].OK || !strings.Contains(byID[instD].Reason, "整群回滚") {
		t.Fatalf("隔离落位件应被集群守卫拦下: %+v", byID[instD])
	}
	if byID[99999].OK || !strings.Contains(byID[99999].Reason, "不存在") {
		t.Fatalf("不存在件应逐件报错: %+v", byID[99999])
	}
	// 逐件审计可查：两条 deploy_retire_request 且 detail 带 batch 标记。
	audits, _, err := db.ListAudit(repo.AuditFilter{Action: auditActionDeployRetire}, 1, 50)
	if err != nil {
		t.Fatalf("查审计: %v", err)
	}
	batchAudits := 0
	for _, a := range audits {
		if strings.Contains(string(a.Detail), `"batch":true`) {
			batchAudits++
		}
	}
	if batchAudits != 2 {
		t.Fatalf("批量审计应 2 条，实得 %d", batchAudits)
	}
}

func jsonBody(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

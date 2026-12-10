package deploy

import (
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
)

// F-D4 关联缺陷：install 单服务已起后健康检查判败——容器在场却无实例行，
// 组回滚退役预览 Blocked「无物可退役」、0 张退役单。失败收口须把已起实例
// 以 unknown 留痕（绝不涂 running），退役预览才能凭行 compose down 清容器。
func TestFailedInstallRecordsUnknownInstances(t *testing.T) {
	db := engineTestDB(t)
	ts := time.Now().UnixMilli()
	if _, err := db.Exec(`INSERT INTO components(id,key,name,display_name,role,origin,optional,tier,category,
		digest_pending,data_mode_applies,health_probe,ports,depends_on,config_files,effect_mode,scan_evidence,created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		93, "vmstorage", "vmstorage", "vmstorage", "VictoriaMetrics 集群", "platform_extension", 1, "extension", "storage",
		0, 0, `{"type":"http_endpoint","endpoint":"/health","verified":false}`, `[{"port":8482,"protocol":"http","exposure":"t"}]`, `[]`, `[]`, "pending_verify", `{"primary_compose_refs":[]}`, ts); err != nil {
		t.Fatalf("夹具组件: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,agent_expected,status,created_at,updated_at)
		VALUES(?,?,?,22,'mibdeploy',0,'unknown',?,?)`, 41, "host-a", "192.0.2.150", ts, ts); err != nil {
		t.Fatalf("夹具主机: %v", err)
	}
	e := NewEngine(db, nil, nil, nil, EngineConfig{MaxHostConcurrency: HostConcurrencyInit})
	plan := &model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"vmstorage"}, ResolvedKeys: []string{"vmstorage"},
		HostIDs:     []int64{41},
		Components:  map[string]model.Component{"vmstorage": {ID: 93, Key: "vmstorage"}},
		DeployModes: map[string]string{"vmstorage": model.DeployModeDocker},
		ClusterSpec: &model.ClusterSpec{}, ClusterBase: 12,
	}
	o := &model.DeployOrder{ID: 727}
	// 启动步成功、健康检查步失败——组 26 形态。
	hr := &model.HostRun{HostID: 41, HostName: "host-a", Status: model.HostRunFailed,
		Steps: []model.OrderStep{
			{Seq: 4, Stage: model.StageStartStop, Status: model.StepSucceeded},
			{Seq: 5, Stage: model.StageHealthCheck, Status: model.StepFailed},
		}}
	e.recordStartedInstancesOnFail(o, plan, hr)
	inst, err := db.InstanceForDeployCheckScoped(93, 41, "mibui-vmstorage-g12", "mibui-vmstorage-g12.service")
	if err != nil {
		t.Fatalf("查实例: %v", err)
	}
	if inst == nil {
		t.Fatal("失败单已起实例应留痕 unknown 行")
	}
	if inst.Status != model.InstanceUnknown {
		t.Fatalf("留痕状态应为 unknown，实得 %s（绝不涂 running）", inst.Status)
	}
	if inst.ContainerName != "mibui-vmstorage-g12" {
		t.Fatalf("留痕须带容器名，实得 %q", inst.ContainerName)
	}
	// 退役预览须能凭此行清容器（组回滚不再 0 单）。
	pv, err := e.ResolveRetirePreviewForPlan(41, "vmstorage", plan)
	if err != nil {
		t.Fatalf("退役预览: %v", err)
	}
	if pv.Blocked != "" {
		t.Fatalf("留痕后退役预览不应 Blocked，实得 %q", pv.Blocked)
	}
	if pv.Channel != model.DeployModeDocker {
		t.Fatalf("退役通道应为 docker，实得 %s", pv.Channel)
	}
	// 反向：启动步未成功（健康检查前即败）——无物在场，不留痕。
	if _, err := db.Exec(`DELETE FROM component_instances WHERE component_id=93 AND host_id=41`); err != nil {
		t.Fatalf("清行: %v", err)
	}
	hr2 := &model.HostRun{HostID: 41, HostName: "host-a", Status: model.HostRunFailed,
		Steps: []model.OrderStep{
			{Seq: 4, Stage: model.StageStartStop, Status: model.StepFailed},
		}}
	e.recordStartedInstancesOnFail(o, plan, hr2)
	inst2, err := db.InstanceForDeployCheckScoped(93, 41, "mibui-vmstorage-g12", "mibui-vmstorage-g12.service")
	if err != nil {
		t.Fatalf("查实例: %v", err)
	}
	if inst2 != nil {
		t.Fatal("启动步未成功时不许留痕")
	}
}

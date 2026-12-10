package deploy

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// panicChannel 在 PutFile 处 panic，模拟通道层内部错误。
type panicChannel struct{ *dockerFakeChannel }

func (p *panicChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	panic("simulated channel panic")
}

// 通道 panic 必须被隔离：订单落 failed 终态、主机带 internal_error 类别，
// 进程不死（本测试能跑完即证明隔离成立；修复前此用例直接 panic 崩测试进程）。
func TestEnginePanicIsolation(t *testing.T) {
	db := engineTestDB(t)
	seedComponents(t, db, map[string]model.Component{"blackbox-exporter": {ID: 5, Key: "blackbox-exporter"}})
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"blackbox-exporter"}, ResolvedKeys: []string{"blackbox-exporter"},
		HostIDs:    []int64{1},
		DeployMode: model.DeployModeDocker, DeployModes: map[string]string{},
		Components: map[string]model.Component{
			"blackbox-exporter": {Key: "blackbox-exporter", ID: 5, ImageRef: "prom/blackbox-exporter",
				HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: boolPtr(true)},
				Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}},
		},
		Versions: map[string]model.OrderVersionPin{"blackbox-exporter": {
			VersionID: 11, Version: "v0.29.1", ImageDigestOCI: testOCIDigest}},
	}
	hosts := []model.Host{{ID: 1, Name: "rhel-01", MgmtIP: "127.0.0.1"}}
	if _, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "rhel-01", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "root"}, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatalf("建档: %v", err)
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeInstall, plan.ResolvedKeys, hosts, func(k string) string { return ChannelFor(&plan, k) }))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: "panic-test-hash", Targets: targets, Steps: steps,
		Actor: repo.AuditActor{Name: "panic-test"},
	})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	e := NewEngine(db, nil, nil, nil, EngineConfig{DeployRoot: "/opt/mibui-testbed"})
	pc := &panicChannel{dockerFakeChannel: newDockerFake("27.5.1")}
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return pc, func() {}, nil
	}
	e.Enqueue(id)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		o, err := db.GetOrder(id)
		if err != nil {
			t.Fatalf("读单: %v", err)
		}
		if o.Status == model.OrderFailed || o.Status == model.OrderPartialFail || o.Status == model.OrderSucceeded {
			if o.Status == model.OrderSucceeded {
				t.Fatalf("panic 单不应成功")
			}
			var got model.OrderSteps
			if err := json.Unmarshal(o.Steps, &got); err != nil {
				t.Fatalf("steps 解析: %v", err)
			}
			hr := got.Hosts[0]
			if hr.FailureClass != model.FailInternal {
				t.Fatalf("主机失败类别=%q want %q（msg=%s）", hr.FailureClass, model.FailInternal, hr.FailureMsg)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("订单未在时限内终态（panic 隔离失效或订单永挂）")
}

// order_rollback_test.go —— 件2 部署单整单回滚 / 件5 升级判败自动回滚单测（零真实网络：scripted 通道
// + 临时库 migrations 真跑，夹具沿用 lifecycle_test.go / engine_test.go）。
// 覆盖：回滚目标解析（上一成功订单版本+产物）、无上一版的拒绝原因、本单之后又有变更的拒绝、
// 整单不可回滚类型、进行中回滚单的幂等拒绝、回滚单执行回写上一版、升级判败恢复未达成触发自动回滚。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

const rbBin = "/opt/mibui-testbed/bin/bb/component-binary"

type rbFix struct {
	db                 *repo.DB
	root               string
	hostID             int64
	oldVID, newVID     int64
	oldArt, newArt     model.ArtifactRef
	oldBytes, newBytes []byte
}

// rbFixture 组件 bb + 主机 + 实例 + 两个锁定版本（摘要=产物真实 sha256）+ 产物文件（位于产物根目录内）。
func rbFixture(t *testing.T) *rbFix {
	t.Helper()
	db := engineTestDB(t)
	f := &rbFix{db: db, root: t.TempDir(), oldBytes: []byte("old-binary-v0.26"), newBytes: []byte("new-binary-v0.29")}
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,health_probe,ports,created_at) VALUES
	    (1,'bb','bb','probe','{"type":"http_endpoint","endpoint":"/-/healthy","verified":false}','[{"port":9115,"protocol":"http","exposure":"t"}]',strftime('%s','now')*1000)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	hid, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "rhel-01", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	f.hostID = hid
	if _, err := db.UpsertInstanceForDeploy(1, hid, "na", "mibui-bb.service", "", model.InstanceRunning, "/opt/mibui-testbed"); err != nil {
		t.Fatalf("种实例: %v", err)
	}
	mk := func(name string, b []byte, ver string) (int64, model.ArtifactRef) {
		path := filepath.Join(f.root, name)
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatalf("写产物: %v", err)
		}
		sum := lcSum(b)
		vid, err := db.ImportVersionWithAudit(1, repo.ImportVersionInput{Version: ver, ImageDigest: sum, Note: "t"}, repo.AuditActor{Name: "t"})
		if err != nil {
			t.Fatalf("入库 %s: %v", ver, err)
		}
		return vid, model.ArtifactRef{Source: model.ArtifactSourceLocalFile, Path: path, SHA256: sum, SizeBytes: int64(len(b))}
	}
	f.oldVID, f.oldArt = mk("bb-old.bin", f.oldBytes, "v0.26.0")
	f.newVID, f.newArt = mk("bb-new.bin", f.newBytes, "v0.29.1")
	return f
}

func rbComponents() map[string]model.Component {
	return map[string]model.Component{"bb": {Key: "bb", ID: 1,
		HealthProbe: model.HealthProbe{Type: "http_endpoint", Endpoint: "/-/healthy"},
		Ports:       []model.PortEntry{{Port: 9115, Protocol: "http"}}}}
}

// rbOrder 落一张已终态的订单（单主机；hostStatus/orderStatus 直写——模拟历史订单）。
func (f *rbFix) rbOrder(t *testing.T, orderType, ver string, vid int64, art model.ArtifactRef, hostStatus, orderStatus string) int64 {
	t.Helper()
	plan := model.OrderTargetPlan{
		OrderType: orderType, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{f.hostID},
		Artifacts:  map[string]model.ArtifactRef{"bb": art},
		Versions:   map[string]model.OrderVersionPin{"bb": {VersionID: vid, Version: ver, ImageDigest: art.SHA256}},
		Components: rbComponents(),
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(model.OrderSteps{Hosts: []model.HostRun{{HostID: f.hostID, HostName: "rhel-01", Status: hostStatus, Steps: []model.OrderStep{}}}})
	id, _, err := f.db.CreateOrder(repo.CreateOrderParams{OrderType: orderType, PlanHash: fmt.Sprintf("rb-test-%s-%d", orderType, time.Now().UnixNano()),
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "rb-test"}})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	if _, err := f.db.Exec(`UPDATE deploy_orders SET status=? WHERE id=?`, orderStatus, id); err != nil {
		t.Fatalf("置终态: %v", err)
	}
	return id
}

func (f *rbFix) engine(chFn func() sshx.Channel) *Engine {
	e := NewEngine(f.db, nil, nil, nil, EngineConfig{ArtifactsRoot: f.root})
	if chFn == nil {
		e.mu.Lock()
		e.stopping = true // 不执行：只验建单（Enqueue 早退，订单停在 queued）
		e.mu.Unlock()
		return e
	}
	ch := chFn()
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) { return ch, func() {}, nil }
	return e
}

func waitOrderFinal(t *testing.T, db *repo.DB, id int64, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		o, err := db.GetOrder(id)
		if err == nil && o != nil {
			switch o.Status {
			case model.OrderSucceeded, model.OrderPartialFail, model.OrderFailed, model.OrderRolledBack:
				return o.Status
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	o, _ := db.GetOrder(id)
	t.Fatalf("订单 %d 未在 %v 内到终态（现 %s）", id, timeout, o.Status)
	return ""
}

func TestResolveOrderRollbackTargetsPreviousVersion(t *testing.T) {
	f := rbFixture(t)
	a := f.rbOrder(t, model.OrderTypeInstall, "v0.26.0", f.oldVID, f.oldArt, model.HostRunSucceeded, model.OrderSucceeded)
	b := f.rbOrder(t, model.OrderTypeUpgrade, "v0.29.1", f.newVID, f.newArt, model.HostRunSucceeded, model.OrderSucceeded)
	e := f.engine(nil)

	pv, err := e.ResolveOrderRollback(b, nil)
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if pv.Blocked != "" || pv.Mode != RollbackModeDeployOrder || pv.Restorable != 1 || len(pv.Items) != 1 {
		t.Fatalf("升级单应可整单回滚 1 项: %+v", pv)
	}
	it := pv.Items[0]
	if it.Action != RollbackActionRestore || it.ToVersion != "v0.26.0" || it.ToVersionID != f.oldVID || it.PrevOrderID != a || it.FromVersion != "v0.29.1" {
		t.Fatalf("回滚目标应=上一成功订单 #%d 的 v0.26.0: %+v", a, it)
	}
	if it.pin == nil || it.pin.Artifact.SHA256 != f.oldArt.SHA256 || it.Config != nil {
		t.Fatalf("回投产物应为旧版产物且本单未改配置: %+v", it.pin)
	}

	// 无上一版：首次安装单 → 该项不回滚并给出人话原因；建单拒绝 rollback_nothing
	pa, err := e.ResolveOrderRollback(a, nil)
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if pa.Restorable != 0 || len(pa.Items) != 1 || pa.Items[0].Action != RollbackActionSkip ||
		!strings.Contains(pa.Items[0].Reason, "没有比本单更早的成功部署记录") {
		t.Fatalf("首次安装应给出无上一版原因: %+v", pa)
	}
	_, err = e.CreateOrderRollback(a, repo.AuditActor{Name: "t"}, model.RollbackTriggerManual, nil)
	if ue, ok := err.(*UserError); !ok || ue.Code != "rollback_nothing" || !strings.Contains(ue.Msg, "没有比本单更早") {
		t.Fatalf("无上一版应 rollback_nothing 带原因: %v", err)
	}

	// 本单之后又有成功变更：只能回退最近一次
	c := f.rbOrder(t, model.OrderTypeUpgrade, "v0.26.0", f.oldVID, f.oldArt, model.HostRunSucceeded, model.OrderSucceeded)
	pb, _ := e.ResolveOrderRollback(b, nil)
	if pb.Restorable != 0 || !strings.Contains(pb.Items[0].Reason, fmt.Sprintf("又有成功订单 #%d", c)) {
		t.Fatalf("后续有变更应拒绝并指明订单 #%d: %+v", c, pb.Items)
	}

	// 上一版产物已不可用（C 的上一版=B 的 v0.29.1，删掉其产物文件）→ 该项不回滚并说明
	if err := os.Remove(f.newArt.Path); err != nil {
		t.Fatal(err)
	}
	pc, _ := e.ResolveOrderRollback(c, nil)
	if pc.Restorable != 0 || !strings.Contains(pc.Items[0].Reason, "产物已不可用") {
		t.Fatalf("产物缺失应说明原因: %+v", pc.Items)
	}
}

func TestOrderRollbackBlockedTypesAndIdempotent(t *testing.T) {
	f := rbFixture(t)
	f.rbOrder(t, model.OrderTypeInstall, "v0.26.0", f.oldVID, f.oldArt, model.HostRunSucceeded, model.OrderSucceeded)
	b := f.rbOrder(t, model.OrderTypeUpgrade, "v0.29.1", f.newVID, f.newArt, model.HostRunSucceeded, model.OrderSucceeded)
	e := f.engine(nil)

	res, err := e.CreateOrderRollback(b, repo.AuditActor{Name: "t"}, model.RollbackTriggerManual, nil)
	if err != nil {
		t.Fatalf("整单回滚建单: %v", err)
	}
	rb, err := f.db.GetOrder(res.OrderID)
	if err != nil || rb == nil {
		t.Fatalf("回滚单不可读: %v", err)
	}
	if rb.OrderType != model.OrderTypeRollback || !IsDeployRollbackOrder(rb) || orderTaskKindOf(rb) != model.TaskKindDeploy {
		t.Fatalf("回滚单应 order_type=rollback 且走部署链: %+v", rb)
	}
	var plan model.OrderTargetPlan
	if err := json.Unmarshal(rb.Targets, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.RollbackOfOrder != b || len(plan.RollbackItems) != 1 || plan.RollbackItems[0].To.Version != "v0.26.0" || plan.OrderType != model.OrderTypeUpgrade {
		t.Fatalf("回滚计划应关联原单并以 v0.26.0 为目标: %+v", plan)
	}
	var steps model.OrderSteps
	_ = json.Unmarshal(rb.Steps, &steps)
	hasSwap := false
	for _, s := range steps.Hosts[0].Steps {
		if s.Stage == model.StageBinarySwap {
			hasSwap = true
		}
	}
	if !hasSwap {
		t.Fatalf("回滚单应含换二进制步骤（反向升级）: %s", string(rb.Steps))
	}
	var n int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target_id=?`, model.AuditActionDeployOrderRollback, fmt.Sprint(b)).Scan(&n); err != nil || n != 1 {
		t.Fatalf("整单回滚建单审计应 1 行（原单号关联）: n=%d err=%v", n, err)
	}

	// 幂等：同一原单已有进行中的回滚单 → 拒绝
	_, err = e.CreateOrderRollback(b, repo.AuditActor{Name: "t"}, model.RollbackTriggerManual, nil)
	if ue, ok := err.(*UserError); !ok || ue.Code != "rollback_in_progress" || !strings.Contains(ue.Msg, fmt.Sprintf("#%d", res.OrderID)) {
		t.Fatalf("进行中回滚单应拒绝 rollback_in_progress: %v", err)
	}

	// 回滚单本身不再整单回滚；卸载单不支持；执行中的单不许回滚
	if pv, _ := e.ResolveOrderRollback(res.OrderID, nil); !strings.Contains(pv.Blocked, "回滚单本身不再整单回滚") {
		t.Fatalf("回滚单应拒绝再回滚: %+v", pv)
	}
	un := f.rbOrder(t, model.OrderTypeUninstall, "", 0, model.ArtifactRef{}, model.HostRunSucceeded, model.OrderSucceeded)
	if pv, _ := e.ResolveOrderRollback(un, nil); !strings.Contains(pv.Blocked, "卸载单不支持整单回滚") {
		t.Fatalf("卸载单应拒绝: %+v", pv)
	}
	run := f.rbOrder(t, model.OrderTypeUpgrade, "v0.29.1", f.newVID, f.newArt, model.HostRunRunning, model.OrderRunning)
	if pv, _ := e.ResolveOrderRollback(run, nil); !strings.Contains(pv.Blocked, "仍在执行") {
		t.Fatalf("执行中订单应拒绝: %+v", pv)
	}
	if _, err := e.CreateOrderRollback(999999, repo.AuditActor{Name: "t"}, model.RollbackTriggerManual, nil); err == nil {
		t.Fatalf("不存在订单应报错")
	}
}

// rbChannel 升级链 scripted 通道：startFail=新版起服失败次数（之后成功）；restoreActive=恢复后 is-active。
func rbChannel(startFailures int, restoreActive bool) *scriptedChannel {
	ch := &scriptedChannel{}
	isActive, starts := 0, 0
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active"):
			isActive++
			switch {
			case isActive == 1:
				return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
			case isActive == 2:
				return &sshx.RunResult{ExitCode: 3, Stdout: "inactive\n"}, nil
			case restoreActive || starts > startFailures:
				return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
			default:
				return &sshx.RunResult{ExitCode: 3, Stdout: "failed\n"}, nil
			}
		case strings.HasPrefix(cmd, "/usr/bin/systemctl start"):
			starts++
			if starts <= startFailures {
				return &sshx.RunResult{ExitCode: 1, Stderr: "Job failed\n"}, nil
			}
			return &sshx.RunResult{ExitCode: 0}, nil
		case strings.HasPrefix(cmd, "/usr/bin/systemctl"), strings.HasPrefix(cmd, "/bin/cp"), strings.HasPrefix(cmd, "/usr/bin/test"), strings.HasPrefix(cmd, "/bin/rm"):
			return &sshx.RunResult{ExitCode: 0}, nil
		case strings.Contains(cmd, "-o /dev/null"):
			return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil
		case strings.HasPrefix(cmd, "/usr/bin/curl"):
			return &sshx.RunResult{ExitCode: 0, Stdout: "bb_build_info 1\n"}, nil
		}
		return nil, nil
	}
	ch.hashFn = func(path string) string {
		if b := ch.puts[path]; b != nil {
			return lcSum(b)
		}
		return "3333333333333333333333333333333333333333333333333333333333333333"
	}
	return ch
}

func TestDeployRollbackOrderExecutesAndWritesBack(t *testing.T) {
	f := rbFixture(t)
	f.rbOrder(t, model.OrderTypeInstall, "v0.26.0", f.oldVID, f.oldArt, model.HostRunSucceeded, model.OrderSucceeded)
	b := f.rbOrder(t, model.OrderTypeUpgrade, "v0.29.1", f.newVID, f.newArt, model.HostRunSucceeded, model.OrderSucceeded)
	if err := f.db.UpdateInstanceVersionForUpgrade(1, f.hostID, f.newVID, "v0.29.1"); err != nil {
		t.Fatal(err)
	}
	ch := rbChannel(0, true)
	e := f.engine(func() sshx.Channel { return ch })
	res, err := e.CreateOrderRollback(b, repo.AuditActor{Name: "t"}, model.RollbackTriggerManual, nil)
	if err != nil {
		t.Fatalf("整单回滚建单: %v", err)
	}
	if st := waitOrderFinal(t, f.db, res.OrderID, 30*time.Second); st != model.OrderRolledBack {
		o, _ := f.db.GetOrder(res.OrderID)
		t.Fatalf("回滚单全成应 rolled_back，实得 %s（steps=%s）", st, string(o.Steps))
	}
	if string(ch.puts[rbBin]) != string(f.oldBytes) {
		t.Fatalf("应回投上一版二进制，实投 %q", string(ch.puts[rbBin]))
	}
	deadline := time.Now().Add(2 * time.Second)
	var inst *model.ComponentInstance
	for time.Now().Before(deadline) {
		inst, _ = f.db.InstanceForDeployCheck(1, f.hostID)
		if inst != nil && inst.ExpectedVersion == "v0.26.0" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if inst == nil || inst.ExpectedVersion != "v0.26.0" || inst.VersionID == nil || *inst.VersionID != f.oldVID {
		t.Fatalf("实例版本应回写为 v0.26.0: %+v", inst)
	}
	var n int
	for time.Now().Before(deadline.Add(2 * time.Second)) {
		_ = f.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target_id=?`, model.AuditActionDeployOrderRollbackDone, fmt.Sprint(b)).Scan(&n)
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if n == 0 {
		t.Fatalf("回滚收口审计应关联原单 #%d", b)
	}
}

func TestUpgradeFailureTriggersAutoRollback(t *testing.T) {
	f := rbFixture(t)
	f.rbOrder(t, model.OrderTypeInstall, "v0.26.0", f.oldVID, f.oldArt, model.HostRunSucceeded, model.OrderSucceeded)
	if err := f.db.UpdateInstanceVersionForUpgrade(1, f.hostID, f.oldVID, "v0.26.0"); err != nil {
		t.Fatal(err)
	}
	// 升级单：新版起服失败，且引擎内恢复后旧版也起不来（is-active 非 active）→ 恢复未达成
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUpgrade, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{f.hostID},
		Artifacts:  map[string]model.ArtifactRef{"bb": f.newArt},
		Versions:   map[string]model.OrderVersionPin{"bb": {VersionID: f.newVID, Version: "v0.29.1", ImageDigest: f.newArt.SHA256}},
		Components: rbComponents(),
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeUpgrade, []string{"bb"}, []model.Host{{ID: f.hostID, Name: "rhel-01"}}, nil))
	u, _, err := f.db.CreateOrder(repo.CreateOrderParams{OrderType: model.OrderTypeUpgrade, PlanHash: "rb-auto-up",
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "t"}})
	if err != nil {
		t.Fatal(err)
	}
	ch := rbChannel(100, false)
	e := f.engine(func() sshx.Channel { return ch })
	e.Enqueue(u)
	if st := waitOrderFinal(t, f.db, u, 30*time.Second); st != model.OrderFailed {
		t.Fatalf("升级判败应 failed，实得 %s", st)
	}
	// 自动建件2 整单回滚单（rollback_of_order=升级单，trigger=auto_upgrade_failed）
	var rbID int64
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && rbID == 0 {
		orders, _, _ := f.db.ListOrders("", 1, 50)
		for i := range orders {
			if IsDeployRollbackOrder(&orders[i]) && rollbackOfOrderOf(&orders[i]) == u {
				rbID = orders[i].ID
				var p model.OrderTargetPlan
				_ = json.Unmarshal(orders[i].Targets, &p)
				if p.RollbackTrigger != model.RollbackTriggerUpgradeFailed || len(p.RollbackItems) != 1 || p.RollbackItems[0].To.Version != "v0.26.0" {
					t.Fatalf("自动回滚单应回到升级前 v0.26.0: %+v", p)
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if rbID == 0 {
		t.Fatalf("升级判败且恢复未达成应自动建整单回滚单")
	}
	var n int
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target_id=?`, model.AuditActionUpgradeAutoRollback, fmt.Sprint(u)).Scan(&n); err == nil && n > 0 {
			break
		}
	}
	if n != 1 {
		t.Fatalf("自动回滚审计应 1 行: n=%d", n)
	}
	// 回滚单同样起不来 → 判败，不再自动回滚（不横跳）
	waitOrderFinal(t, f.db, rbID, 30*time.Second)
	time.Sleep(100 * time.Millisecond)
	orders, _, _ := f.db.ListOrders("", 1, 50)
	cnt := 0
	for i := range orders {
		if orders[i].OrderType == model.OrderTypeRollback {
			cnt++
		}
	}
	if cnt != 1 {
		t.Fatalf("回滚单判败不应再自动回滚（应只有 1 张回滚单），实得 %d", cnt)
	}
}

func TestUpgradeRestoreAchievedDetection(t *testing.T) {
	ok := mustJSON(map[string]any{"restore": "attempted", "start": "旧版已起（is-active=active）"})
	if !upgradeRestoreAchieved(ok) {
		t.Fatalf("旧版已起且 active 应判恢复达成")
	}
	for _, d := range []map[string]any{
		{"restore": "not_attempted"},
		{"restore": "attempted", "start": "旧版已起（is-active=failed）"},
		{"restore": "attempted", "copyback": "失败"},
		{"restore": "attempted", "start": "旧版已起（is-active=active）", "config_restore": map[string]any{"result": "failed"}},
	} {
		if upgradeRestoreAchieved(mustJSON(d)) {
			t.Fatalf("应判恢复未达成: %v", d)
		}
	}
}

// rbDockerOrder 落一张已终态的 docker 安装单（DeployModes 随单；hostStatus/orderStatus 直写）。
func (f *rbFix) rbDockerOrder(t *testing.T, hostStatus, orderStatus string) int64 {
	t.Helper()
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{f.hostID},
		DeployModes: map[string]string{"bb": model.DeployModeDocker},
		Components:  rbComponents(),
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(model.OrderSteps{Hosts: []model.HostRun{{HostID: f.hostID, HostName: "rhel-01", Status: hostStatus, Steps: []model.OrderStep{
		{Seq: 1, ComponentKey: "bb", Stage: model.StageStartStop, Action: "docker_compose_up", Status: model.StepSucceeded},
		{Seq: 2, ComponentKey: "bb", Stage: model.StageHealthCheck, Action: "health_probe", Status: model.StepFailed},
	}}}})
	id, _, err := f.db.CreateOrder(repo.CreateOrderParams{OrderType: model.OrderTypeInstall, PlanHash: fmt.Sprintf("rb-docker-%d", time.Now().UnixNano()),
		Targets: targets, Steps: steps, Actor: repo.AuditActor{Name: "rb-test"}})
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	if _, err := f.db.Exec(`UPDATE deploy_orders SET status=? WHERE id=?`, orderStatus, id); err != nil {
		t.Fatalf("置终态: %v", err)
	}
	return id
}

// ZV392 缺口3：全败 docker 安装单不再被一刀拦死——失败台 docker 项出 reclaim 清理项；
// 建单后回滚单骨架对失败台挂 orphan_reclaim 段（reclaim-only 主机=最小骨架）；非 docker
// 全败单维持原拦。
func TestRollbackFailedDockerInstallReclaims(t *testing.T) {
	f := rbFixture(t)
	orderID := f.rbDockerOrder(t, model.HostRunFailed, model.OrderFailed)

	// 非失败台语义对照：成功台在案（另有单）不影响本测试；本单失败台 → reclaim
	e := f.engine(nil)
	pv, err := e.ResolveOrderRollback(orderID, nil)
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if pv.Blocked != "" {
		t.Fatalf("全败 docker 安装单不应被一刀拦死: %s", pv.Blocked)
	}
	if pv.Reclaimable != 1 {
		t.Fatalf("应 1 个 reclaim 项，实得 %d（items=%+v）", pv.Reclaimable, pv.Items)
	}
	found := false
	for _, it := range pv.Items {
		if it.Action == RollbackActionReclaim && it.ComponentKey == "bb" && it.ReclaimOrderID == orderID {
			found = true
		}
	}
	if !found {
		t.Fatalf("应出 bb 的 reclaim 项: %+v", pv.Items)
	}

	// 建单：回滚单骨架含 orphan_reclaim 段（reclaim-only 主机=preflight+回收段）
	res, err := e.CreateOrderRollback(orderID, repo.AuditActor{Name: "t"}, model.RollbackTriggerManual, nil)
	if err != nil {
		t.Fatalf("建单: %v", err)
	}
	ro, err := f.db.GetOrder(res.OrderID)
	if err != nil || ro == nil {
		t.Fatalf("回滚单不可读: %v", err)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(ro.Steps, &steps); err != nil {
		t.Fatalf("步骤不可解析: %v", err)
	}
	if len(steps.Hosts) != 1 || steps.Hosts[0].HostID != f.hostID {
		t.Fatalf("失败台应在回滚单内: %+v", steps.Hosts)
	}
	hasReclaim := false
	for _, st := range steps.Hosts[0].Steps {
		if st.Stage == model.StageOrphanReclaim && st.ComponentKey == "bb" {
			hasReclaim = true
		}
	}
	if !hasReclaim {
		t.Fatalf("失败台骨架应含 orphan_reclaim 段: %+v", steps.Hosts[0].Steps)
	}
}

// 非失败 docker 单（成功单）走正常版本回滚语义；全败 systemd 单维持原拦（回收面只对 docker）。
func TestRollbackFailedSystemdInstallStillBlocked(t *testing.T) {
	f := rbFixture(t)
	orderID := f.rbOrder(t, model.OrderTypeInstall, "v0.29.1", f.newVID, f.newArt, model.HostRunFailed, model.OrderFailed)
	e := f.engine(nil)
	pv, err := e.ResolveOrderRollback(orderID, nil)
	if err != nil {
		t.Fatalf("解析: %v", err)
	}
	if pv.Blocked == "" {
		t.Fatalf("全败 systemd 安装单应维持原拦（无 docker 遗留清理面）: %+v", pv)
	}
}

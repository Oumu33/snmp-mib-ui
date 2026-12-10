// upgrade_carry_test.go —— 件5 升级「配置带过去」单测：三方比对（人工改动 clean/conflict、模板变化）、
// 两方退化、按确认块生成内容；执行链：配置在换二进制后落盘、成功推为生效、判败先写回旧配置
// 再恢复旧版二进制（零真实网络：scripted 通道 + 临时库）。
package deploy

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

func TestCarryMergeThreeWayCleanAndConflict(t *testing.T) {
	base := "a\nb\nc\nd\ne\n"
	current := "a\nB\nc\nD\ne\n"     // 人工改了 b、d
	render := "a\nb\nc\nd2\ne\nf\n" // 新模板改了 d、末尾加 f
	p, err := CarryMerge(base, current, render, true)
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != CarryModeThreeWay || len(p.Hunks) != 2 {
		t.Fatalf("应识别 2 处人工改动: %+v", p.Hunks)
	}
	h1, h2 := p.Hunks[0], p.Hunks[1]
	if h1.Kind != "manual" || h1.Status != "clean" || strings.Join(h1.MineLines, "|") != "B" || strings.Join(h1.BaseLines, "|") != "b" {
		t.Fatalf("b→B 新模板未动，应 clean: %+v", h1)
	}
	if h2.Status != "conflict" || strings.Join(h2.MineLines, "|") != "D" || strings.Join(h2.NewLines, "|") != "d2" {
		t.Fatalf("d 处人工与模板都改了，应 conflict 并给出新模板内容: %+v", h2)
	}
	if len(p.TemplateChanges) != 2 {
		t.Fatalf("模板变化应 2 处（d→d2、新增 f）: %+v", p.TemplateChanges)
	}
	if got := p.Build(p.DefaultAccept()); got != "a\nB\nc\nD\ne\nf\n" {
		t.Fatalf("缺省全带过去: %q", got)
	}
	if got := p.Build(map[int]bool{h1.ID: true}); got != "a\nB\nc\nd2\ne\nf\n" {
		t.Fatalf("冲突块不带过去应取新模板: %q", got)
	}
	if got := p.Build(map[int]bool{}); got != render {
		t.Fatalf("一块不带=新渲染原文: %q", got)
	}
	if p.InputsHash == "" {
		t.Fatalf("inputs_hash 必须给出（建单防预览后变化）")
	}
	p2, _ := CarryMerge(base, current+"x\n", render, true)
	if p2.InputsHash == p.InputsHash {
		t.Fatalf("当前配置变化 inputs_hash 必须变化")
	}
}

func TestCarryMergeNoManualEditsTakesRender(t *testing.T) {
	p, err := CarryMerge("a\nb\n", "a\nb\n", "a\nb2\n", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Hunks) != 0 || p.Build(p.DefaultAccept()) != "a\nb2\n" {
		t.Fatalf("无人工改动应直接取新渲染: %+v", p)
	}
}

func TestCarryMergeTwoWayKeepsCurrentByDefault(t *testing.T) {
	p, err := CarryMerge("ignored", "x\ny\n", "x\nz\n", false)
	if err != nil {
		t.Fatal(err)
	}
	if p.Mode != CarryModeTwoWay || p.BaseKnown || len(p.Hunks) != 1 || p.Hunks[0].Kind != "difference" || len(p.TemplateChanges) != 0 {
		t.Fatalf("基线不可知应两方比对: %+v", p)
	}
	if p.Build(p.DefaultAccept()) != "x\ny\n" || p.Build(nil) != "x\nz\n" {
		t.Fatalf("两方比对缺省保留当前、全不带=新渲染")
	}
}

func TestCarryMergeInsertionConflict(t *testing.T) {
	p, _ := CarryMerge("a\n", "a\nmine\n", "a\nnew\n", true)
	if len(p.Hunks) != 1 || p.Hunks[0].Status != "conflict" {
		t.Fatalf("同一位置人工与模板都插入应 conflict: %+v", p.Hunks)
	}
}

func TestInsertConfigStepsAfterSwap(t *testing.T) {
	steps := WithUpgradeConfigSteps(BuildOrderSteps(model.OrderTypeUpgrade, []string{"bb"}, lifecycleTestHosts(), nil),
		[]model.UpgradeConfigCarry{{HostID: 1, ComponentKey: "bb"}})
	var stages []string
	for i, s := range steps.Hosts[0].Steps {
		if s.Seq != int64(i+1) {
			t.Fatalf("seq 应连续重排: %+v", steps.Hosts[0].Steps)
		}
		stages = append(stages, s.Stage)
	}
	want := []string{model.StagePreflight, model.StageBinaryBackup, model.StageServiceStop, model.StageBinarySwap,
		model.StageRenderConfig, model.StageStartStop, model.StageHealthCheck, model.StageDataVerify}
	if strings.Join(stages, ",") != strings.Join(want, ",") {
		t.Fatalf("配置落盘应在换二进制后、起服前: %v", stages)
	}
}

const carryCfgPath = "/opt/mibui-testbed/etc/bb/config"

// carryFixture rbFixture + 实例配置目标 + 升级前生效版本 + 带过去的新版本 + 升级单（带配置）。
func carryFixture(t *testing.T) (f *rbFix, orderID, baseID, carryID int64) {
	t.Helper()
	f = rbFixture(t)
	a := f.rbOrder(t, model.OrderTypeInstall, "v0.26.0", f.oldVID, f.oldArt, model.HostRunSucceeded, model.OrderSucceeded)
	inst, err := f.db.InstanceForDeployCheck(1, f.hostID)
	if err != nil || inst == nil {
		t.Fatalf("实例: %v", err)
	}
	tid, err := f.db.EnsureConfigTarget(&inst.ID, "component_instance", carryCfgPath, "yaml")
	if err != nil {
		t.Fatal(err)
	}
	actor := repo.AuditActor{Name: "t"}
	baseID, _, err = f.db.CreateGeneratedVersion(tid, "old: 1\n", "t", nil, nil, nil, actor)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.MarkVersionDispatched(baseID, a, nil, nil, actor); err != nil {
		t.Fatal(err)
	}
	if err := f.db.TransitionConfigVersion(baseID, model.CVStatusDispatched, model.CVStatusVerifying, actor, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ActivateConfigVersion(baseID, actor); err != nil {
		t.Fatal(err)
	}
	carryID, _, err = f.db.CreateGeneratedVersion(tid, "new: 2\n", "upgrade-carry", &baseID, nil, nil, actor)
	if err != nil {
		t.Fatal(err)
	}
	carries := []model.UpgradeConfigCarry{{HostID: f.hostID, ComponentKey: "bb", TargetID: tid, FilePath: carryCfgPath,
		VersionID: carryID, BaseVersionID: baseID, BaseIsActive: true}}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeUpgrade, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"bb"}, ResolvedKeys: []string{"bb"}, HostIDs: []int64{f.hostID},
		Artifacts:      map[string]model.ArtifactRef{"bb": f.newArt},
		Versions:       map[string]model.OrderVersionPin{"bb": {VersionID: f.newVID, Version: "v0.29.1", ImageDigest: f.newArt.SHA256}},
		Components:     rbComponents(),
		UpgradeConfigs: carries,
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(WithUpgradeConfigSteps(BuildOrderSteps(model.OrderTypeUpgrade, []string{"bb"},
		[]model.Host{{ID: f.hostID, Name: "rhel-01"}}, nil), carries))
	orderID, _, err = f.db.CreateOrder(repo.CreateOrderParams{OrderType: model.OrderTypeUpgrade, PlanHash: fmt.Sprintf("carry-%d", time.Now().UnixNano()),
		Targets: targets, Steps: steps, Actor: actor})
	if err != nil {
		t.Fatal(err)
	}
	return f, orderID, baseID, carryID
}

func carryEngine(f *rbFix, ch sshx.Channel) *Engine {
	e := NewEngine(f.db, nil, nil, nil, EngineConfig{ArtifactsRoot: f.root})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) { return ch, func() {}, nil }
	return e
}

func waitVersionStatus(t *testing.T, db *repo.DB, id int64, want string) string {
	t.Helper()
	var st string
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if v, err := db.GetConfigVersion(id); err == nil && v != nil {
			st = v.Status
			if st == want {
				return st
			}
		}
	}
	return st
}

func TestUpgradeCarryLandsAndActivates(t *testing.T) {
	f, orderID, baseID, carryID := carryFixture(t)
	ch := rbChannel(0, true)
	e := carryEngine(f, ch)
	e.Enqueue(orderID)
	if st := waitOrderFinal(t, f.db, orderID, 30*time.Second); st != model.OrderSucceeded {
		o, _ := f.db.GetOrder(orderID)
		t.Fatalf("带配置升级应 succeeded，实得 %s（steps=%s）", st, string(o.Steps))
	}
	if string(ch.puts[carryCfgPath]) != "new: 2\n" {
		t.Fatalf("带过去的配置应落盘: %q", string(ch.puts[carryCfgPath]))
	}
	backedUp := false
	for _, cmd := range ch.commands {
		if cmd == "/bin/cp -p "+carryCfgPath+" "+carryCfgPath+".upgrade-prev" {
			backedUp = true
		}
	}
	if !backedUp {
		t.Fatalf("落盘前应先备份现配置为恢复锚点: %v", ch.commands)
	}
	if st := waitVersionStatus(t, f.db, carryID, model.CVStatusActive); st != model.CVStatusActive {
		t.Fatalf("三步终判全过后带过去的配置应生效，实得 %s", st)
	}
	if st := waitVersionStatus(t, f.db, baseID, model.CVStatusSuperseded); st != model.CVStatusSuperseded {
		t.Fatalf("旧生效版本应让位 superseded，实得 %s", st)
	}
}

func TestUpgradeCarryFailureRestoresConfigFirst(t *testing.T) {
	f, orderID, baseID, carryID := carryFixture(t)
	ch := rbChannel(1, true) // 新版起服失败一次；恢复后旧版起得来
	restoredBin, restoredCfg := false, false
	inner := ch.runFn
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		if cmd == "/bin/cp -p "+carryCfgPath+".upgrade-prev "+carryCfgPath {
			restoredCfg = true
		}
		if cmd == "/bin/cp -p "+rbBin+".prev "+rbBin {
			restoredBin = true
		}
		return inner(cmd)
	}
	ch.hashFn = func(path string) string {
		switch {
		case path == rbBin && restoredBin, path == carryCfgPath && restoredCfg:
			return "3333333333333333333333333333333333333333333333333333333333333333"
		}
		if b := ch.puts[path]; b != nil {
			return lcSum(b)
		}
		return "3333333333333333333333333333333333333333333333333333333333333333"
	}
	e := carryEngine(f, ch)
	e.Enqueue(orderID)
	if st := waitOrderFinal(t, f.db, orderID, 30*time.Second); st != model.OrderFailed {
		t.Fatalf("起新判败应 failed，实得 %s", st)
	}
	cfgIdx, binIdx := -1, -1
	for i, cmd := range ch.commands {
		if cmd == "/bin/cp -p "+carryCfgPath+".upgrade-prev "+carryCfgPath && cfgIdx < 0 {
			cfgIdx = i
		}
		if cmd == "/bin/cp -p "+rbBin+".prev "+rbBin && binIdx < 0 {
			binIdx = i
		}
	}
	if cfgIdx < 0 || binIdx < 0 {
		t.Fatalf("判败应写回旧配置并恢复旧版二进制: %v", ch.commands)
	}
	if cfgIdx > binIdx {
		t.Fatalf("应先写回旧配置、再恢复旧版二进制并重起（配置 #%d 二进制 #%d）", cfgIdx, binIdx)
	}
	o, _ := f.db.GetOrder(orderID)
	var steps model.OrderSteps
	_ = json.Unmarshal(o.Steps, &steps)
	found := false
	for _, s := range steps.Hosts[0].Steps {
		if s.Status == model.StepFailed && s.Stage == model.StageStartStop {
			var d map[string]any
			_ = json.Unmarshal(s.Detail, &d)
			cr, _ := d["config_restore"].(map[string]any)
			if d["restore"] == "attempted" && cr != nil && cr["result"] == "restored" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("失败步骤回执应含二进制恢复与配置写回结果: %s", string(o.Steps))
	}
	if st := waitVersionStatus(t, f.db, carryID, model.CVStatusRolledBack); st != model.CVStatusRolledBack {
		t.Fatalf("判败且配置已写回，带过去的版本应 rolled_back，实得 %s", st)
	}
	if v, _ := f.db.GetConfigVersion(baseID); v == nil || v.Status != model.CVStatusActive {
		t.Fatalf("升级前生效版本应保持 active: %+v", v)
	}
	time.Sleep(100 * time.Millisecond)
	orders, _, _ := f.db.ListOrders("", 1, 50)
	for i := range orders {
		if orders[i].OrderType == model.OrderTypeRollback {
			t.Fatalf("引擎内恢复已达成，不应再自动建回滚单: #%d", orders[i].ID)
		}
	}
}

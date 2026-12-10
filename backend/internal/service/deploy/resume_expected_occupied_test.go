// resume_expected_occupied_test.go —— R-19a 豁免集纯函数锚点
// （resumeExpectedOccupied 判据真值表：首跑零回归 / 检查点豁免 / 失败不豁免 / nil 护栏）。
package deploy

import (
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestResumeExpectedOccupiedExemptionMap(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"c1": {Key: "c1", Ports: []model.PortEntry{{Port: 9116, Protocol: "http"}}},
			"c2": {Key: "c2", Ports: []model.PortEntry{{Port: 9117, Protocol: "http"}}},
		},
	}
	hr := &model.HostRun{Steps: []model.OrderStep{
		{Seq: 1, Stage: model.StageStartStop, ComponentKey: "c1", Status: model.StepSucceeded, Checkpoint: true},
		{Seq: 2, Stage: model.StageStartStop, ComponentKey: "c2", Status: model.StepFailed},
	}}
	got := resumeExpectedOccupied(plan, hr)
	if len(got) != 1 {
		t.Fatalf("仅 start_stop 成功检查点的组件豁免: %v", got)
	}
	if got[9116] == "" {
		t.Fatalf("c1 的 9116 应带豁免理由: %v", got)
	}
	if _, has := got[9117]; has {
		t.Fatalf("start_stop 失败（c2）不得豁免——第三方占用诚实判败口径维持: %v", got)
	}
	fresh := &model.HostRun{Steps: []model.OrderStep{
		{Seq: 1, Stage: model.StageStartStop, ComponentKey: "c1", Status: model.StepPending},
	}}
	if got := resumeExpectedOccupied(plan, fresh); len(got) != 0 {
		t.Fatalf("首跑全 pending 应空集（既有 install 预检口径零回归）: %v", got)
	}
	failed := &model.HostRun{Steps: []model.OrderStep{
		{Seq: 1, Stage: model.StageStartStop, ComponentKey: "c1", Status: model.StepFailed},
	}}
	if got := resumeExpectedOccupied(plan, failed); len(got) != 0 {
		t.Fatalf("start_stop 失败不豁免: %v", got)
	}
	if got := resumeExpectedOccupied(nil, hr); len(got) != 0 {
		t.Fatalf("nil plan 护栏: %v", got)
	}
	if got := resumeExpectedOccupied(plan, nil); len(got) != 0 {
		t.Fatalf("nil hr 护栏: %v", got)
	}
	// 续装豁免不覆盖既有升级/卸载预期占用理由（runHost 侧 add-if-absent 语义的判据面）
	upPlan := &model.OrderTargetPlan{
		OrderType:    model.OrderTypeUpgrade,
		ResolvedKeys: []string{"c1"},
		Components: map[string]model.Component{
			"c1": {Key: "c1", Ports: []model.PortEntry{{Port: 9115, Protocol: "http"}}},
		},
	}
	e := &Engine{}
	d := e.preflightDeps(upPlan)
	if d.ExpectedOccupied[9115] != "目标组件旧版预期持有（upgrade 单）" {
		t.Fatalf("upgrade 既有豁免理由应原样保留: %v", d.ExpectedOccupied)
	}
}

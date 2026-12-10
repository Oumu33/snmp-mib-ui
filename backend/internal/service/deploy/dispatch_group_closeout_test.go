package deploy

// dispatch_group_closeout_test.go —— 组单终局扫尾单测（2026-12-05，订单 589
// 陈旧 running 行根因修复）：未终结成员 HostRun 在组单终局必须落终态——
// 已落地成员落 failed（未跑步 skipped＋注记），未起跑成员落 skipped，
// 已终态成员零改动。

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func groupHostRun(status string, stepStatuses ...string) *model.HostRun {
	hr := &model.HostRun{HostID: 3, Status: status}
	stages := []string{"gate_precheck", "backup", "write_file", "effect", "final_verdict"}
	for i, ss := range stepStatuses {
		hr.Steps = append(hr.Steps, model.OrderStep{Seq: int64(i + 1), Stage: stages[i], Status: ss})
	}
	return hr
}

func TestCloseOutGroupHostLandedMember(t *testing.T) {
	// 589 第二成员形态：步 1–4 succeeded、final_verdict pending、HostRun running。
	hr := groupHostRun(model.HostRunRunning,
		model.StepSucceeded, model.StepSucceeded, model.StepSucceeded, model.StepSucceeded, model.StepPending)
	if !closeOutGroupHost(hr, "联合终判未轮到") {
		t.Fatal("未终结成员应被收口")
	}
	if hr.Status != model.HostRunFailed {
		t.Fatalf("已落地成员应落 failed，实得 %s", hr.Status)
	}
	if hr.Steps[4].Status != model.StepSkipped || !strings.Contains(string(hr.Steps[4].Detail), "联合终判未轮到") {
		t.Fatalf("未跑步应 skipped＋注记，实得 %s / %s", hr.Steps[4].Status, hr.Steps[4].Detail)
	}
	if hr.Steps[0].Status != model.StepSucceeded {
		t.Fatalf("已执行步不得改动，实得 %s", hr.Steps[0].Status)
	}
}

func TestCloseOutGroupHostNeverStarted(t *testing.T) {
	hr := groupHostRun(model.HostRunRunning,
		model.StepPending, model.StepPending, model.StepPending, model.StepPending, model.StepPending)
	if !closeOutGroupHost(hr, "落地相位未起跑") {
		t.Fatal("未起跑成员应被收口")
	}
	if hr.Status != model.HostRunSkipped {
		t.Fatalf("一步未跑应落 skipped，实得 %s", hr.Status)
	}
	for _, s := range hr.Steps {
		if s.Status != model.StepSkipped {
			t.Fatalf("全部步应 skipped，实得 %s", s.Status)
		}
	}
}

func TestCloseOutGroupHostTerminalUntouched(t *testing.T) {
	for _, st := range []string{model.HostRunSucceeded, model.HostRunFailed, model.HostRunSkipped} {
		hr := groupHostRun(st, model.StepSucceeded, model.StepPending)
		if closeOutGroupHost(hr, "不应生效") {
			t.Fatalf("已终态 %s 不得收口", st)
		}
		if hr.Steps[1].Status != model.StepPending {
			t.Fatalf("已终态成员的步不得改动（%s）", st)
		}
	}
}

package deploy

// systemd_enable_test.go —— 部署自启立项（2026-12-05）：stepServiceStart 必须
// 在起服前 systemctl enable、起服后回读 is-enabled 作终判一环。背景实锤：
// 平台此前从不 enable，host-a 上 vmagent/node-exporter 重启后均不自启、
// 两次靠人工拉。

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

func enableTestChannel(isEnabled string, isEnabledCode int) *scriptedChannel {
	return &scriptedChannel{responses: map[string]sshx.RunResult{
		"/usr/bin/systemctl enable":     {ExitCode: 0},
		"/usr/bin/systemctl stop":       {ExitCode: 0},
		"/usr/bin/systemctl start":      {ExitCode: 0},
		"/usr/bin/systemctl is-active":  {ExitCode: 0, Stdout: "active\n"},
		"/usr/bin/systemctl is-enabled": {ExitCode: isEnabledCode, Stdout: isEnabled},
	}}
}

func enableTestPlan() (*model.OrderTargetPlan, *model.OrderStep) {
	plan := &model.OrderTargetPlan{Components: map[string]model.Component{
		"widget": {Key: "widget"},
	}}
	return plan, &model.OrderStep{ComponentKey: "widget"}
}

func TestServiceStartEnablesAndReadsBack(t *testing.T) {
	e := &Engine{db: engineTestDB(t)}
	ch := enableTestChannel("enabled\n", 0)
	plan, step := enableTestPlan()
	raw, err := e.stepServiceStart(context.Background(), ch, plan, 1, step)
	if err != nil {
		t.Fatalf("起服步应通过: %v", err)
	}
	// enable 必须在 start 之前发出
	enIdx, stIdx := -1, -1
	for i, c := range ch.commands {
		if strings.HasPrefix(c, "/usr/bin/systemctl enable") {
			enIdx = i
		}
		if strings.HasPrefix(c, "/usr/bin/systemctl start") {
			stIdx = i
		}
	}
	if enIdx < 0 || stIdx < 0 || enIdx > stIdx {
		t.Fatalf("enable 应先于 start 发出: enable=%d start=%d commands=%v", enIdx, stIdx, ch.commands)
	}
	var detail map[string]any
	if err := json.Unmarshal(raw, &detail); err != nil {
		t.Fatalf("detail 解析: %v", err)
	}
	if detail["is_enabled"] != "enabled" {
		t.Fatalf("detail 应带 is_enabled=enabled 回读实证: %v", detail)
	}
}

func TestServiceStartFailsWhenNotEnabled(t *testing.T) {
	e := &Engine{db: engineTestDB(t)}
	ch := enableTestChannel("disabled\n", 1)
	plan, step := enableTestPlan()
	if _, err := e.stepServiceStart(context.Background(), ch, plan, 1, step); err == nil {
		t.Fatalf("is-enabled 回读非 enabled 必须判败（不许报部署成功）")
	} else if !strings.Contains(err.Error(), "is-enabled") {
		t.Fatalf("判败原因应点名 is-enabled: %v", err)
	}
}

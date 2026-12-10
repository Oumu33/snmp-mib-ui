// agentup_test.go —— Agent 上报面服务层单测（WP-05）。
// 钉死：未知枚举整单回执 rejected_proto、event_uid 必填、proto 次版本兼容窗、
// want_full_report 陈旧判定、时钟偏差口径。
package agentup

import (
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestValidSnapshotInEnumReject(t *testing.T) {
	pid := int64(1)
	ok := []model.AgentSnapshotInstance{
		{InstanceKey: "mibui-vmagent.service", ProcessState: model.ProcStateRunning, PortState: model.PortStateListening, PID: &pid},
		{InstanceKey: "mibui-down.service", ProcessState: model.ProcStateAbsent, PortState: model.PortStateNotListening},
	}
	if _, err := ValidSnapshotIn(ok); err != nil {
		t.Fatalf("合法快照不应拒: %v", err)
	}
	bad := []model.AgentSnapshotInstance{
		{InstanceKey: "mibui-x.service", ProcessState: "green", PortState: model.PortStateUnknown}, // 未知枚举不许猜
	}
	if _, err := ValidSnapshotIn(bad); err == nil {
		t.Fatalf("未知 process_state 应整单回执")
	}
	empty := []model.AgentSnapshotInstance{{InstanceKey: "", ProcessState: model.ProcStateRunning, PortState: model.PortStateUnknown}}
	if _, err := ValidSnapshotIn(empty); err == nil {
		t.Fatalf("空 instance_key 应拒")
	}
}

func TestValidEventsInReject(t *testing.T) {
	ok := []model.AgentEventItem{{EventUID: "u-1", Kind: model.AgentEventProcStop, InstanceKey: "mibui-vmagent.service"}}
	if _, err := ValidEventsIn(ok); err != nil {
		t.Fatalf("合法事件不应拒: %v", err)
	}
	if _, err := ValidEventsIn([]model.AgentEventItem{{Kind: model.AgentEventProcStop}}); err == nil {
		t.Fatalf("缺 event_uid 应拒（幂等去重键）")
	}
	if _, err := ValidEventsIn([]model.AgentEventItem{{EventUID: "u-2", Kind: "self_heal"}}); err == nil {
		t.Fatalf("未知 kind 应整单回执（禁自合成语义外延）")
	}
}

func TestProtoMinorWindowAndFullReport(t *testing.T) {
	if !ProtoMinorOk(model.AgentProtoMinorCur) || !ProtoMinorOk(model.AgentProtoMinorCur-1) {
		t.Fatalf("当前与前一次 minor 必须同收")
	}
	if ProtoMinorOk(model.AgentProtoMinorCur + 1) {
		t.Fatalf("未来 minor 应拒")
	}
	const nowMs = int64(1_700_000_000_000)
	if !WantFullReport(0, nowMs) {
		t.Fatalf("从未上报应要求全量")
	}
	if !WantFullReport(nowMs-601_000, nowMs) {
		t.Fatalf("超时陈旧应要求全量（断连恢复先报全量收敛）")
	}
	if WantFullReport(nowMs-60_000, nowMs) {
		t.Fatalf("新鲜快照不应要求全量")
	}
	if ClockSkewMs(5000, 0) != 5000 || ClockSkewMs(0, 5000) != -5000 {
		t.Fatalf("偏差口径: sent_at - ts_recv")
	}
}

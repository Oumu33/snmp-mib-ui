package dispatch

import (
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestLineageDecision(t *testing.T) {
	for _, st := range []string{"queued", "running", "succeeded"} {
		id, sup := lineageDecision(&model.DeployOrder{ID: 7, Status: st})
		if id != 7 || sup != nil {
			t.Fatalf("status %s: want replay 7, got id=%d sup=%v", st, id, sup)
		}
	}
	id, sup := lineageDecision(&model.DeployOrder{ID: 9, Status: "failed"})
	if id != 0 || sup == nil || sup.ID != 9 {
		t.Fatalf("failed: want supersede 9, got id=%d sup=%v", id, sup)
	}
	id, sup = lineageDecision(&model.DeployOrder{ID: 11, Status: "partial_failed"})
	if id != 0 || sup == nil || sup.ID != 11 {
		t.Fatalf("partial_failed: want supersede 11, got id=%d sup=%v", id, sup)
	}
	id, sup = lineageDecision(&model.DeployOrder{ID: 3, Status: "rolled_back"})
	if id != 0 || sup != nil {
		t.Fatalf("rolled_back: want neither, got id=%d sup=%v", id, sup)
	}
}

func TestNextAttempt(t *testing.T) {
	raw, _ := json.Marshal(model.DispatchTargetPlan{})
	if got := nextAttempt(&model.DeployOrder{Targets: raw}); got != 2 {
		t.Fatalf("first-plan supersede: want 2, got %d", got)
	}
	raw2, _ := json.Marshal(model.DispatchTargetPlan{Attempt: 2, SupersedesOrderID: 5})
	if got := nextAttempt(&model.DeployOrder{Targets: raw2}); got != 3 {
		t.Fatalf("attempt2 supersede: want 3, got %d", got)
	}
	// 首发计划哈希兼容：Attempt/Supersedes 缺省时序列化与旧结构逐字一致（无新键）。
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	if _, ok := m["attempt"]; ok {
		t.Fatal("attempt 缺省不应出现在计划 JSON 中（哈希兼容）")
	}
	if _, ok := m["supersedes_order_id"]; ok {
		t.Fatal("supersedes_order_id 缺省不应出现在计划 JSON 中（哈希兼容）")
	}
}

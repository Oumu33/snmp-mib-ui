package dispatch

// group_test.go —— 分组下发（缺口① C 案）建单侧单测：组级约束在成员全闸之前
// 先行拦截（尺寸/重复），组步骤骨架按各分片自己的生效矩阵命名生效步。

import (
	"context"
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func TestGroupPlanRejectsBadShapes(t *testing.T) {
	s := &Service{}
	actor := repo.AuditActor{Name: "test"}
	cases := []struct {
		name string
		req  *GroupPlanRequest
		code string
	}{
		{"one_member", &GroupPlanRequest{Members: []GroupMemberRequest{{VersionID: 1}}}, "group_size"},
		{"four_members", &GroupPlanRequest{Members: []GroupMemberRequest{
			{VersionID: 1}, {VersionID: 2}, {VersionID: 3}, {VersionID: 4}}}, "group_size"},
		{"dup_version", &GroupPlanRequest{Members: []GroupMemberRequest{
			{VersionID: 7}, {VersionID: 7}}}, "group_member_dup"},
		{"extra_slices", &GroupPlanRequest{Members: []GroupMemberRequest{
			{VersionID: 1, DispatchRequest: DispatchRequest{ExtraSlices: []ExtraSlice{{HostID: 9}}}},
			{VersionID: 2}}}, "group_extra_slices"},
	}
	for _, c := range cases {
		_, _, _, err := s.GroupPlan(context.Background(), c.req, actor)
		ge, ok := err.(*GateError)
		if !ok || ge.Code != c.code {
			t.Fatalf("%s: 期望 GateError %s，实得 %v", c.name, c.code, err)
		}
	}
}

func TestBuildGroupDispatchStepsPerSliceEffect(t *testing.T) {
	reload := model.EffectActionPlan{ConfigKind: "抓取配置", EffectAction: "signal", EffectMode: "reload"}
	restart := model.EffectActionPlan{ConfigKind: "snmp.yml", EffectAction: "restart", EffectMode: "restart"}
	plan := &model.DispatchTargetPlan{
		OrderType: model.OrderTypeConfigUpdate, GroupMode: true,
		Effect: reload,
		Slices: []model.DispatchSlice{
			{HostID: 3, FilePath: "/x/snmp.yml", Effect: &restart},
			{HostID: 3, FilePath: "/x/prometheus.yml", Effect: &reload},
			{HostID: 3, FilePath: "/x/remote-write.flags"},
		},
	}
	raw := BuildGroupDispatchSteps(plan)
	var steps model.OrderSteps
	if err := json.Unmarshal(raw, &steps); err != nil {
		t.Fatal(err)
	}
	if len(steps.Hosts) != 3 {
		t.Fatalf("期望 3 个分片步骤组，实得 %d", len(steps.Hosts))
	}
	wantActions := []string{"apply_effect_restart", "apply_effect_reload", "apply_effect_reload"}
	for i, want := range wantActions {
		found := ""
		for _, st := range steps.Hosts[i].Steps {
			if st.Stage == model.StageEffect {
				found = st.Action
			}
		}
		if found != want {
			t.Fatalf("分片 %d 生效步动作期望 %s，实得 %s", i, want, found)
		}
	}
}

// TestBuildGroupDispatchStepsSliceIndex 同主机多分片的步骤骨架须带互异 SliceIndex——
// saveSteps 按 (HostID, SliceIndex) 定位，缺了它订单 576 的两条 HostRun 会被写成
// 同一份（vmagent 片进度在账面“消失”，执行本身未错、账面先错）。
func TestBuildGroupDispatchStepsSliceIndex(t *testing.T) {
	plan := &model.DispatchTargetPlan{
		OrderType: model.OrderTypeConfigUpdate, GroupMode: true,
		Effect: model.EffectActionPlan{EffectMode: "reload"},
		Slices: []model.DispatchSlice{
			{HostID: 3, FilePath: "/x/snmp.yml", Effect: &model.EffectActionPlan{EffectMode: "restart"}},
			{HostID: 3, FilePath: "/x/prometheus.yml", Effect: &model.EffectActionPlan{EffectMode: "reload"}},
		},
	}
	raw := BuildGroupDispatchSteps(plan)
	var steps model.OrderSteps
	if err := json.Unmarshal(raw, &steps); err != nil {
		t.Fatal(err)
	}
	if len(steps.Hosts) != 2 || steps.Hosts[0].SliceIndex != 0 || steps.Hosts[1].SliceIndex != 1 {
		t.Fatalf("分片序号须为 0/1，实得 %+v", steps.Hosts)
	}
	if steps.Hosts[0].HostID != 3 || steps.Hosts[1].HostID != 3 {
		t.Fatal("同主机两分片的 HostID 须同为 3")
	}
}

// TestGroupSliceBindingsJSONCompat 旧计划 JSON（无分组字段）解出 GroupMode=false、
// 分片绑定全零——存量订单执行路径逐字不变。
func TestGroupSliceBindingsJSONCompat(t *testing.T) {
	old := []byte(`{"order_type":"config_update","config_version_id":42,"slices":[{"host_id":3,"file_path":"/x/snmp.yml","unit_name":"mibui-snmp-exporter.service"}]}`)
	var plan model.DispatchTargetPlan
	if err := json.Unmarshal(old, &plan); err != nil {
		t.Fatal(err)
	}
	if plan.GroupMode {
		t.Fatal("旧计划不得解出 GroupMode=true")
	}
	if plan.Slices[0].ConfigVersionID != 0 || plan.Slices[0].Effect != nil {
		t.Fatal("旧分片绑定必须全零（memberPlanFor 据此沿用 plan 级字段）")
	}
}

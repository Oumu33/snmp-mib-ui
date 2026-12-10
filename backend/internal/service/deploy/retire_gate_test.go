// retire_gate_test.go ——  退役/卸载回放面实机状态闸单测：
// 实机在场闸开（不得回放历史终态单）、实机不在场按已退役口径收口、组合计划部分在场同闸开、
// 安装面反向闸（succeeded+账面不在场=不回放；在场=幂等回放；历史非 succeeded=既有续装语义）、
// 幂等键纪元来源。库为临时库（migrations 真跑），零真实网络。
package deploy

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// rgPlan 构造闸用计划（组件快照带 ID；键集/主机集同退役/安装计划形态）。
func rgPlan(hostID int64, comps ...model.Component) *model.OrderTargetPlan {
	cmap := map[string]model.Component{}
	keys := make([]string, 0, len(comps))
	for _, c := range comps {
		cmap[c.Key] = c
		keys = append(keys, c.Key)
	}
	return &model.OrderTargetPlan{
		OrderType: model.OrderTypeUninstall, ExecMode: model.ExecModeExec,
		ComponentKeys: keys, ResolvedKeys: keys, AutoAdded: []string{},
		HostIDs: []int64{hostID}, Components: cmap,
	}
}

func rgComponent(id int64, key string) model.Component {
	return model.Component{ID: id, Key: key, Name: key,
		Ports: []model.PortEntry{{Port: 9115, Protocol: "http"}}}
}

func rgInstance(t *testing.T, db *repo.DB, compID, hostID int64, status string, updatedAt int64) {
	t.Helper()
	if _, err := db.UpsertInstanceForDeploy(compID, hostID, "na", "mibui-bb.service", "", status, "/opt/mibui-testbed"); err != nil {
		t.Fatalf("种实例: %v", err)
	}
	if updatedAt > 0 {
		if _, err := db.Exec(`UPDATE component_instances SET updated_at=? WHERE component_id=? AND host_id=?`, updatedAt, compID, hostID); err != nil {
			t.Fatalf("钉实例 updated_at: %v", err)
		}
	}
}

// TestRetireGateLiveOpensForceNewOrder 实机在场（running）：闸开——不得回放历史终态单，
// 纪元=在场行 updated_at。
func TestRetireGateLiveOpensForceNewOrder(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgInstance(t, db, 1, hostID, model.InstanceRunning, 1700000000123)
	plan := rgPlan(hostID, rgComponent(1, "bb"))
	v, err := RetireReplayGate(db, plan)
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay {
		t.Fatalf("实机在场闸应开（Replay=false）: %+v", v)
	}
	if v.Epoch != 1700000000123 {
		t.Fatalf("纪元应取在场行 updated_at，实得 %d", v.Epoch)
	}
	if len(v.Pairs) != 1 || !v.Pairs[0].Live || v.Pairs[0].InstanceID == 0 {
		t.Fatalf("逐对账面应显形在场实例: %+v", v.Pairs)
	}
	if !strings.Contains(v.Reason, "不得回放") {
		t.Fatalf("裁决理由应写明不得回放: %s", v.Reason)
	}
	if len(v.BoundInstanceIDs) != 1 {
		t.Fatalf("裁决应绑定在场行 id 集，实得 %v", v.BoundInstanceIDs)
	}
	wantKey := "abc123#1700000000123#i" + fmt.Sprint(v.BoundInstanceIDs[0])
	if k := GatedIdempotencyKey("abc123", v.Epoch, v.BoundInstanceIDs); k != wantKey {
		t.Fatalf("幂等键=计划哈希#实机纪元#i化身行，实得 %s，期望 %s", k, wantKey)
	}
}

// TestRetireGateUndeployedClosesToAlreadyRetired 实机确已不在场（undeployed 行/无行）：
// 闸关——按已退役口径收口回放（Replay=true），理由显形「已退役、无新执行」。
func TestRetireGateUndeployedClosesToAlreadyRetired(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgInstance(t, db, 1, hostID, model.InstanceUndeployed, 1700000000456)
	plan := rgPlan(hostID, rgComponent(1, "bb"))
	v, err := RetireReplayGate(db, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Replay {
		t.Fatalf("已退役应闸关按收口回放: %+v", v)
	}
	if v.Epoch != 0 {
		t.Fatalf("收口回放不携纪元，实得 %d", v.Epoch)
	}
	if !strings.Contains(v.Reason, "已退役") || !strings.Contains(v.Reason, "无新执行") {
		t.Fatalf("裁决理由应显形已退役口径: %s", v.Reason)
	}
	// 无实例行（组件从未在装）同口径
	if _, err := db.Exec(`DELETE FROM component_instances`); err != nil {
		t.Fatal(err)
	}
	v, err = RetireReplayGate(db, plan)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Replay || len(v.Pairs) != 1 || v.Pairs[0].InstanceID != 0 {
		t.Fatalf("无行同按已退役收口: %+v", v)
	}
}

// TestRetireGateComboAnyLiveOpens 组合计划（两组件×同主机）：任一对在场闸即开（整单真执行），
// 纪元取在场行 updated_at 最大值；不在场对如实显形。
func TestRetireGateComboAnyLiveOpens(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(2,'dep','dep','probe',strftime('%s','now')*1000)`); err != nil {
		t.Fatalf("种依赖组件: %v", err)
	}
	rgInstance(t, db, 1, hostID, model.InstanceRunning, 1700000000111)
	rgInstance(t, db, 2, hostID, model.InstanceUndeployed, 1700000000999)
	plan := rgPlan(hostID, rgComponent(1, "bb"), rgComponent(2, "dep"))
	v, err := RetireReplayGate(db, plan)
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay {
		t.Fatalf("任一对在场闸应开: %+v", v)
	}
	if v.Epoch != 1700000000111 {
		t.Fatalf("纪元应取在场行最大 updated_at（不含不在场行），实得 %d", v.Epoch)
	}
	if len(v.Pairs) != 2 {
		t.Fatalf("逐对账面应两组件齐全: %+v", v.Pairs)
	}
}

// TestInstallGateSucceededGoneOpens 安装面反向闸：历史 succeeded + 实例账面已不在场（退役后重提
// 同 payload）→ 闸开真建新单重装，纪元取不在场行 updated_at。
func TestInstallGateSucceededGoneOpens(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgInstance(t, db, 1, hostID, model.InstanceUndeployed, 1700000000777)
	plan := rgPlan(hostID, rgComponent(1, "bb"))
	plan.OrderType = model.OrderTypeInstall
	existing := &model.DeployOrder{ID: 7, Status: model.OrderSucceeded}
	v, err := InstallReplayGate(db, plan, existing)
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay {
		t.Fatalf("succeeded+账面不在场应闸开: %+v", v)
	}
	if v.Epoch != 1700000000777 {
		t.Fatalf("纪元应取不在场行 updated_at，实得 %d", v.Epoch)
	}
	if !strings.Contains(v.Reason, "重装") {
		t.Fatalf("裁决理由应写明真建新单重装: %s", v.Reason)
	}
}

// TestInstallGateLiveReplays 历史效果仍在（实例在场）：幂等回放（既有语义不变）。
func TestInstallGateLiveReplays(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgInstance(t, db, 1, hostID, model.InstanceRunning, 1700000000222)
	plan := rgPlan(hostID, rgComponent(1, "bb"))
	plan.OrderType = model.OrderTypeInstall
	existing := &model.DeployOrder{ID: 7, Status: model.OrderSucceeded}
	v, err := InstallReplayGate(db, plan, existing)
	if err != nil {
		t.Fatal(err)
	}
	if !v.Replay {
		t.Fatalf("实例在场应幂等回放: %+v", v)
	}
	// 无实例行同口径（新主机、无行——历史效果无从谈起？不：install 计划对象=无行主机，
	// 历史单若 succeeded 必有行；无行=被销登记/换主机，同属「效果不在」→ 闸开）
	if _, err := db.Exec(`DELETE FROM component_instances`); err != nil {
		t.Fatal(err)
	}
	v, err = InstallReplayGate(db, plan, existing)
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay {
		t.Fatalf("无行（效果不在）应闸开真建新单: %+v", v)
	}
}

// TestInstallGateNonSucceededKeepsResume 历史单非 succeeded（failed/partial）：闸不介入，
// 维持既有检查点续装语义（Replay=true）。
func TestInstallGateNonSucceededKeepsResume(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgInstance(t, db, 1, hostID, model.InstanceUndeployed, 1700000000333)
	plan := rgPlan(hostID, rgComponent(1, "bb"))
	plan.OrderType = model.OrderTypeInstall
	for _, st := range []string{model.OrderFailed, model.OrderPartialFail} {
		v, err := InstallReplayGate(db, plan, &model.DeployOrder{ID: 7, Status: st})
		if err != nil {
			t.Fatal(err)
		}
		if !v.Replay {
			t.Fatalf("历史 %s 应维持续装语义: %+v", st, v)
		}
	}
}

// rgTwoRows 清掉夹具自带实例行后直插两行同（组件×主机）实例（基础行＋隔离落位行形态，）。
func rgTwoRows(t *testing.T, db *repo.DB, hostID int64, baseStatus string, baseUpd int64, scopedStatus string, scopedUpd int64) {
	t.Helper()
	if _, err := db.Exec(`DELETE FROM component_instances WHERE component_id=1 AND host_id=?`, hostID); err != nil {
		t.Fatalf("清夹具实例行: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,container_name,status,created_at,updated_at)
		VALUES(9001,1,?,'bb','na','mibui-bb.service','',?,1,?)`, hostID, baseStatus, baseUpd); err != nil {
		t.Fatalf("种基础行: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,container_name,status,created_at,updated_at)
		VALUES(9002,1,?,'bb','na','','mibui-bb-g2',?,1,?)`, hostID, scopedStatus, scopedUpd); err != nil {
		t.Fatalf("种落位行: %v", err)
	}
}

// TestRetireGateBaseLiveScopedGone  inst 19 活证形态：基础行 running、
// 落位行 undeployed（id 更大）——旧单行覆盖读法误判不在场回放旧单；聚合后闸必开，
// 主行/纪元/绑定集全取基础在场行。
func TestRetireGateBaseLiveScopedGone(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgTwoRows(t, db, hostID, model.InstanceRunning, 1700000000111, model.InstanceUndeployed, 1700000000222)
	v, err := RetireReplayGate(db, rgPlan(hostID, rgComponent(1, "bb")))
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay {
		t.Fatalf("基础行在场闸应开（Replay=false），旧覆盖读法误判不在场: %+v", v)
	}
	if v.Epoch != 1700000000111 {
		t.Fatalf("纪元应取在场行 updated_at 最大值 111，实得 %d", v.Epoch)
	}
	if len(v.Pairs) != 1 || v.Pairs[0].InstanceID != 9001 || !v.Pairs[0].Live {
		t.Fatalf("主行应为在场基础行 9001: %+v", v.Pairs)
	}
	if len(v.BoundInstanceIDs) != 1 || v.BoundInstanceIDs[0] != 9001 {
		t.Fatalf("绑定化身应为 [9001]，实得 %v", v.BoundInstanceIDs)
	}
	if len(v.Pairs[0].GoneInstanceIDs) != 1 || v.Pairs[0].GoneInstanceIDs[0] != 9002 {
		t.Fatalf("落位行应入不在场行集 [9002]，实得 %v", v.Pairs[0].GoneInstanceIDs)
	}
}

// TestRetireGateScopedLive 反向：基础行 undeployed、落位行 running——在场取落位行。
func TestRetireGateScopedLive(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgTwoRows(t, db, hostID, model.InstanceUndeployed, 1700000000111, model.InstanceRunning, 1700000000222)
	v, err := RetireReplayGate(db, rgPlan(hostID, rgComponent(1, "bb")))
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay || v.Epoch != 1700000000222 {
		t.Fatalf("落位行在场闸应开且纪元=222: %+v", v)
	}
	if len(v.BoundInstanceIDs) != 1 || v.BoundInstanceIDs[0] != 9002 {
		t.Fatalf("绑定化身应为 [9002]，实得 %v", v.BoundInstanceIDs)
	}
}

// TestRetireGateAllGone 两行均 undeployed——按已退役口径收口（Replay=true）。
func TestRetireGateAllGone(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgTwoRows(t, db, hostID, model.InstanceUndeployed, 1700000000111, model.InstanceUndeployed, 1700000000222)
	v, err := RetireReplayGate(db, rgPlan(hostID, rgComponent(1, "bb")))
	if err != nil {
		t.Fatal(err)
	}
	if !v.Replay {
		t.Fatalf("全行不在场应收口回放: %+v", v)
	}
}

// TestGatedKeyBindsIncarnation 同哈希同纪元、化身行不同 → 键必不同；无绑定行退化旧形。
func TestGatedKeyBindsIncarnation(t *testing.T) {
	k1 := GatedIdempotencyKey("abc123", 555, []int64{9001})
	k2 := GatedIdempotencyKey("abc123", 555, []int64{9002})
	if k1 == k2 {
		t.Fatalf("换化身行键必须不同: %s vs %s", k1, k2)
	}
	if k := GatedIdempotencyKey("abc123", 555, nil); k != "abc123#555" {
		t.Fatalf("无绑定行应退化  旧形，实得 %s", k)
	}
	if k := GatedIdempotencyKey("abc123", 555, []int64{9002, 9001}); k != "abc123#555#i9002.9001" {
		t.Fatalf("多化身键形不符（调用方已排序）: %s", k)
	}
}

// TestInstallGateFailedBinaryChanged F-C1b：历史 failed 安装单＋执行二进制已变更
// → 闸开真建新单（纪元=二进制版本哈希；幂等键=计划哈希#bin-纪元）；同二进制、
// 现行未注入版本、partial_failed 终态均维持既有续装语义。
func TestInstallGateFailedBinaryChanged(t *testing.T) {
	db := engineTestDB(t)
	_, hostID, _, _ := lifecycleExecFixture(t, db)
	rgInstance(t, db, 1, hostID, model.InstanceUndeployed, 1700000000333)
	plan := rgPlan(hostID, rgComponent(1, "bb"))
	plan.OrderType = model.OrderTypeInstall
	oldBV := BinaryVersion
	BinaryVersion = "25a76d8e"
	t.Cleanup(func() { BinaryVersion = oldBV })

	mkExisting := func(status, ver string) *model.DeployOrder {
		raw, _ := json.Marshal(&model.OrderTargetPlan{OrderType: model.OrderTypeInstall, BinaryVersion: ver})
		return &model.DeployOrder{ID: 7, Status: status, Targets: raw}
	}
	// ① 旧二进制失败单（建单版本 1c5e336b）→ 闸开
	v, err := InstallReplayGate(db, plan, mkExisting(model.OrderFailed, "1c5e336b"))
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay || !v.BinaryGate {
		t.Fatalf("旧二进制失败单应闸开真建新单（BinaryGate=true），实得 %+v", v)
	}
	if v.Epoch != BinaryVersionEpoch("25a76d8e") {
		t.Fatalf("纪元应为现行二进制版本哈希，实得 %d", v.Epoch)
	}
	if !strings.Contains(v.Reason, "二进制已变更") {
		t.Fatalf("裁决理由应写明二进制变更：%s", v.Reason)
	}
	// ② 建单于版本记录功能之前（版本空）→ 视为旧二进制，闸开
	v, err = InstallReplayGate(db, plan, mkExisting(model.OrderFailed, ""))
	if err != nil {
		t.Fatal(err)
	}
	if v.Replay || !v.BinaryGate {
		t.Fatalf("无版本记录的失败单应视为旧二进制闸开，实得 %+v", v)
	}
	// ③ 同二进制失败单 → 维持续装语义
	v, err = InstallReplayGate(db, plan, mkExisting(model.OrderFailed, "25a76d8e"))
	if err != nil {
		t.Fatal(err)
	}
	if !v.Replay {
		t.Fatalf("同二进制失败单应维持续装语义，实得 %+v", v)
	}
	// ④ partial_failed＋二进制变更 → 维持续装（本闸只动 failed）
	v, err = InstallReplayGate(db, plan, mkExisting(model.OrderPartialFail, "1c5e336b"))
	if err != nil {
		t.Fatal(err)
	}
	if !v.Replay {
		t.Fatalf("partial_failed 应维持续装语义，实得 %+v", v)
	}
	// ⑤ 现行未注入版本（BinaryVersion 空）→ 闸不生效，维持续装
	BinaryVersion = ""
	v, err = InstallReplayGate(db, plan, mkExisting(model.OrderFailed, "1c5e336b"))
	if err != nil {
		t.Fatal(err)
	}
	if !v.Replay {
		t.Fatalf("现行版本未注入时闸不应生效，实得 %+v", v)
	}
}

// TestBinaryGatedIdempotencyKey 二进制闸幂等键：同一版本恒同键、不同版本必异键、
// 键形带 bin- 前缀（与实机纪元键区分）。
func TestBinaryGatedIdempotencyKey(t *testing.T) {
	k1 := BinaryGatedIdempotencyKey("abc123", "25a76d8e")
	k2 := BinaryGatedIdempotencyKey("abc123", "25a76d8e")
	k3 := BinaryGatedIdempotencyKey("abc123", "1c5e336b")
	if k1 != k2 {
		t.Fatalf("同一版本幂等键应恒定：%s vs %s", k1, k2)
	}
	if k1 == k3 {
		t.Fatalf("不同版本幂等键应不同：%s vs %s", k1, k3)
	}
	if !strings.Contains(k1, "#bin-") || !strings.HasPrefix(k1, "abc123#bin-") {
		t.Fatalf("键形应为 plan_hash#bin-<纪元>：%s", k1)
	}
}

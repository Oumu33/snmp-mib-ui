// verify_scope_test.go ——  步二终判范围收敛单测（专线 2026-11-29，单 384/386/388/389
// 连环判败根因修复）：增量外设备 up=0 不判败/增量内仍判败（判据不放宽）；active 侧元数据
// 缺失回退全量（fallback-full）；增量为空集（等价变更）通过且 detail 明示；删除设备面期望
// miss、新鲜 up 判败；纯删除/纯 poll 变化空面注记跳过（非 D4）；派生失败 D4 挂起。
// 库为临时库（migrations 真跑）；VM 为 httptest 假体（按查询形态分答）。
package deploy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
)

// ---- 假 VM（按查询形态分答）----

// scopeFakeVM 步二/步三查询分答：upValues[deviceID]=增量面 up 应答值（缺省=设备无 up 系列）；
// removedUpValues[deviceID]=删除面查询应答 up 值（缺省=空向量=删除面期望 miss）。
// 增量面/删除面查询按 device_id 正则内容分流（删除面夹具固定用设备 3/5 圈定）。
type scopeFakeVM struct {
	srv             *httptest.Server
	upValues        map[int64]float64
	removedUpValues map[int64]float64
}

func newScopeFakeVM(t *testing.T, up, removed map[int64]float64) *scopeFakeVM {
	t.Helper()
	fv := &scopeFakeVM{upValues: up, removedUpValues: removed}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		now := float64(time.Now().Unix())
		var entries []string
		if strings.Contains(q, "last_over_time(up") {
			if strings.Contains(q, "device_id=~\"3") || strings.Contains(q, "device_id=~\"5") {
				for id, v := range fv.removedUpValues {
					entries = append(entries, upEntry(fmt.Sprint(id), fmt.Sprint(int(v)), now))
				}
			} else {
				for id, v := range fv.upValues {
					entries = append(entries, upEntry(fmt.Sprint(id), fmt.Sprint(int(v)), now))
				}
			}
		} else {
			entries = []string{fmt.Sprintf(`{"metric":{},"value":[%v,"5"]}`, now)}
		}
		_, _ = w.Write([]byte(upVector(entries...)))
	})
	fv.srv = httptest.NewServer(mux)
	t.Cleanup(fv.srv.Close)
	return fv
}

// ---- 夹具：临时库真迁移，host/component/instance/target/versions 直插 ----

type scopeFixture struct {
	e        *Engine
	targetID int64
}

// mkScopeFixture 建目标（activeID=nil=无 active 指针/首下发形态）与版本行（meta 原文进
// config_versions.validation_result）。
func mkScopeFixture(t *testing.T, activeID *int64, activeMeta, newMeta string) scopeFixture {
	t.Helper()
	db := engineTestDB(t)
	now := time.Now().UnixMilli()
	mustExec := func(sql string, args ...any) {
		if _, err := db.Exec(sql, args...); err != nil {
			t.Fatalf("夹具 SQL 失败: %v（%s）", err, sql)
		}
	}
	mustExec(`INSERT INTO hosts(id,name,mgmt_ip,status,created_at,updated_at) VALUES(900,'scope-host','127.0.0.1','up',?,?)`, now, now)
	mustExec(`INSERT INTO components(id,key,name,category,created_at) VALUES(9,'vmagent','vmagent','snmp',?)`, now)
	mustExec(`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at) VALUES(90,9,900,'vmagent-1','up',?,?)`, now, now)
	if activeID != nil {
		mustExec(`INSERT INTO config_targets(id,instance_id,file_path,format,active_version_id,drift_status,created_at,updated_at) VALUES(91,90,'/etc/vmagent/scrape.yml','yaml',?, 'in_sync',?,?)`, *activeID, now, now)
	} else {
		mustExec(`INSERT INTO config_targets(id,instance_id,file_path,format,active_version_id,drift_status,created_at,updated_at) VALUES(91,90,'/etc/vmagent/scrape.yml','yaml',NULL,'in_sync',?,?)`, now, now)
	}
	mkVer := func(id, no int64, meta string) {
		mustExec(`INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,status,validation_result,created_at) VALUES(?,?,?,'generate','content',?, 'draft',?,?)`,
			id, 91, no, fmt.Sprintf("hash-%d", id), meta, now)
	}
	if activeMeta != "" {
		mkVer(8001, 1, activeMeta)
	}
	if newMeta != "" {
		mkVer(8002, 2, newMeta)
	}
	return scopeFixture{e: NewEngine(db, nil, nil, nil, EngineConfig{VerifyVMBaseURL: ""}), targetID: 91}
}

func scopePlan(configVersionID int64) *model.DispatchTargetPlan {
	return &model.DispatchTargetPlan{
		OrderType: model.OrderTypeConfigUpdate, ExecMode: model.ExecModeExec,
		ConfigVersionID: configVersionID, TargetID: 91, ComponentKey: "vmagent",
	}
}

// scopeMeta 组 artifact 元数据 JSON（configgen buildArtifact 同构：engine+artifact.devices/modules）。
func scopeMeta(devices, modules string) string {
	return fmt.Sprintf(`{"engine":"vmagent","checks":[],"artifact":{"engine":"vmagent","modules":[%s],"devices":[%s]}}`, modules, devices)
}

// scopeMetaFull 同 scopeMeta，另带 full_scope（全量口径——新版本覆盖全部在册设备，
// 删除面派生只认全量版；缺口①跟进修5：子集版里 active 有、新版本无的设备只是不在
// 本次覆盖范围，不算删除）。
func scopeMetaFull(devices, modules string) string {
	return fmt.Sprintf(`{"engine":"vmagent","checks":[],"artifact":{"engine":"vmagent","full_scope":true,"modules":[%s],"devices":[%s]}}`, modules, devices)
}

// scopeDev 单设备行（configgen deviceMeta JSON 同构：device_id/poll_sec/modules）。
func scopeDev(id int64, poll int, modules string) string {
	return fmt.Sprintf(`{"device_id":%d,"name":"d%d","poll_sec":%d,"modules":[%s]}`, id, id, poll, modules)
}

// ---- ① 增量外设备 up=0 不判败、增量内设备 up=0 仍判败（判据不放宽） ----

func TestVerifyScopeIncrementalSkipsUnaffectedUpZero(t *testing.T) {
	ctx := context.Background()
	active := scopeMeta(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	// 新版本新增设备 42（单 384 形态）：device 1 的 up=0 与本变更无关——不再绑架全单。
	next := scopeMeta(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`)+","+scopeDev(42, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	activeID := int64(8001)
	fx := mkScopeFixture(t, &activeID, active, next)
	vm := newScopeFakeVM(t, map[int64]float64{1: 0, 2: 1, 42: 1}, nil)
	fx.e.evidence = newVMEvidence(vm.srv.URL)
	vin := fx.e.dispatchVerifyInput(scopePlan(8002))
	if vin.VerdictScope != verifyScopeIncremental {
		t.Fatalf("应增量派生 incremental，实得 %q", vin.VerdictScope)
	}
	if len(vin.DeviceIDs) != 1 || vin.DeviceIDs[0] != 42 {
		t.Fatalf("增量面应仅设备 42（无关设备不进判定面），实得 %v", vin.DeviceIDs)
	}
	if len(vin.ModuleNames) != 1 || vin.ModuleNames[0] != "if_mib" {
		t.Fatalf("模块面应=新增设备 42 涉及模块 [if_mib]，实得 %v", vin.ModuleNames)
	}
	o := &model.DeployOrder{ID: 901}
	sl := &model.DispatchSlice{HostID: 900}
	v := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if v.err != nil || v.suspended || !v.pass {
		t.Fatalf("增量外设备 1 up=0 不得判败（根因收敛），实得 pass=%v suspended=%v err=%v detail=%s", v.pass, v.suspended, v.err, v.detail)
	}
	if !strings.Contains(string(v.detail), "【口径标】incremental") || !strings.Contains(string(v.detail), "受影响设备面 1 台") {
		t.Fatalf("终判 detail 应带 incremental 口径标与设备数，实得 %s", v.detail)
	}
	// 对照：增量内设备 42 up=0 仍判败（步二 up=1 硬判据不放宽）
	vm2 := newScopeFakeVM(t, map[int64]float64{1: 0, 2: 1, 42: 0}, nil)
	fx.e.evidence = newVMEvidence(vm2.srv.URL)
	v2 := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if v2.err == nil || v2.pass {
		t.Fatalf("增量内设备 up=0 仍应判败（判据不放宽），实得 pass=%v err=%v", v2.pass, v2.err)
	}
	if !strings.Contains(string(v2.detail), "设备 [42]") || strings.Contains(string(v2.detail), "设备 [1") {
		t.Fatalf("判败面应仅增量内设备 42，实得 %s", v2.detail)
	}
}

// ---- ② 元数据缺失回退全量（fallback-full 口径标，回退纪律） ----

func TestVerifyScopeFallbackFullOnMissingActive(t *testing.T) {
	ctx := context.Background()
	next := scopeMeta(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`)+","+scopeDev(42, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	// 形态一：首下发（无 active）→ 回退全量：设备 1/2/42 全进判定面（不许收敛）
	fx := mkScopeFixture(t, nil, "", next)
	vm := newScopeFakeVM(t, map[int64]float64{1: 0, 2: 1, 42: 1}, nil)
	fx.e.evidence = newVMEvidence(vm.srv.URL)
	vin := fx.e.dispatchVerifyInput(scopePlan(8002))
	if vin.VerdictScope != verifyScopeFallbackFull {
		t.Fatalf("无 active 应回退 fallback-full，实得 %q", vin.VerdictScope)
	}
	if len(vin.DeviceIDs) != 3 {
		t.Fatalf("fallback-full 应回全量设备 3 台，实得 %v", vin.DeviceIDs)
	}
	o := &model.DeployOrder{ID: 902}
	sl := &model.DispatchSlice{HostID: 900}
	v := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if v.err == nil {
		t.Fatalf("fallback-full 下设备 1 up=0 应照旧判败（回退=修复前口径，不许收敛）")
	}
	if !strings.Contains(string(v.detail), "fallback-full") || !strings.Contains(string(v.detail), "设备 [1") {
		t.Fatalf("fallback-full 口径标与全量判败面应在 detail，实得 %s", v.detail)
	}

	// 形态二：active 版本元数据不可解析 → 回退全量
	fx2 := mkScopeFixture(t, func() *int64 { id := int64(8001); return &id }(), `{"artifact":{"broken`, next)
	vm2 := newScopeFakeVM(t, map[int64]float64{1: 1, 2: 1, 42: 1}, nil)
	fx2.e.evidence = newVMEvidence(vm2.srv.URL)
	vin2 := fx2.e.dispatchVerifyInput(scopePlan(8002))
	if vin2.VerdictScope != verifyScopeFallbackFull {
		t.Fatalf("active 元数据不可解析应回退 fallback-full，实得 %q", vin2.VerdictScope)
	}
	if len(vin2.DeviceIDs) != 3 {
		t.Fatalf("fallback-full 应回全量设备 3 台，实得 %v", vin2.DeviceIDs)
	}
	v2 := fx2.e.verifySlice(ctx, scopePlan(8002), sl, o, vin2)
	if !v2.pass {
		t.Fatalf("fallback-full 全量 up=1 应通过，实得 err=%v detail=%s", v2.err, v2.detail)
	}
	if !strings.Contains(string(v2.detail), "fallback-full") {
		t.Fatalf("通过 detail 也应带 fallback-full 口径标，实得 %s", v2.detail)
	}
}

// ---- ③ 等价变更（增量空集）通过且 detail 明示，与派生失败严格区分 ----

func TestVerifyScopeEmptyIncrementPassesWithNote(t *testing.T) {
	ctx := context.Background()
	active := scopeMeta(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	next := scopeMeta(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	activeID := int64(8001)
	fx := mkScopeFixture(t, &activeID, active, next)
	vin := fx.e.dispatchVerifyInput(scopePlan(8002))
	if vin.VerdictScope != verifyScopeIncremental {
		t.Fatalf("等价变更应仍走增量口径（等价≠派生失败），实得 %q", vin.VerdictScope)
	}
	if len(vin.DeviceIDs) != 0 || len(vin.RemovedDeviceIDs) != 0 || len(vin.ModuleNames) != 0 {
		t.Fatalf("等价变更三面应全空，实得 dev=%v rm=%v mod=%v", vin.DeviceIDs, vin.RemovedDeviceIDs, vin.ModuleNames)
	}
	o := &model.DeployOrder{ID: 903}
	sl := &model.DispatchSlice{HostID: 900}
	v := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if !v.pass || v.suspended || v.err != nil {
		t.Fatalf("等价变更应通过（与派生失败严格区分），实得 pass=%v suspended=%v err=%v detail=%s", v.pass, v.suspended, v.err, v.detail)
	}
	if !strings.Contains(string(v.detail), "增量为空、等价变更") {
		t.Fatalf("detail 应明示「增量为空、等价变更」，实得 %s", v.detail)
	}
	if !strings.Contains(string(v.detail), "【口径标】incremental") {
		t.Fatalf("等价变更 detail 应带口径标，实得 %s", v.detail)
	}
}

// ---- ③b 子集版无删除面（缺口①跟进修5，订单 582 实锤）：新版本只覆盖部分设备时，
// active 有、新版本无的设备只是不在本次覆盖范围（落盘合并保留其定义与抓取链、数据
// 照常在流），不算删除；即使它仍现新鲜 up=1 也不得判败。----
func TestVerifyScopeSubsetVersionHasNoRemovedFace(t *testing.T) {
	ctx := context.Background()
	active := scopeMeta(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	// 子集版（无 full_scope）：只覆盖设备 2——设备 1 不在覆盖范围，不算删除。
	next := scopeMeta(
		scopeDev(2, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	activeID := int64(8001)
	fx := mkScopeFixture(t, &activeID, active, next)
	vin := fx.e.dispatchVerifyInput(scopePlan(8002))
	if vin.VerdictScope != verifyScopeIncremental {
		t.Fatalf("应增量派生 incremental，实得 %q", vin.VerdictScope)
	}
	if len(vin.RemovedDeviceIDs) != 0 {
		t.Fatalf("子集版删除面应为空（设备 1 只是未覆盖），实得 %v", vin.RemovedDeviceIDs)
	}
	// 设备 1 仍现新鲜 up=1 时终判也不得因此判败（只剩新增设备 2 的增量面）。
	vm := newScopeFakeVM(t, map[int64]float64{2: 1}, map[int64]float64{1: 1})
	fx.e.evidence = newVMEvidence(vm.srv.URL)
	o := &model.DeployOrder{ID: 905}
	sl := &model.DispatchSlice{HostID: 900}
	v := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if !v.pass || v.err != nil {
		t.Fatalf("子集版终判不得因未覆盖设备仍在采而判败，实得 pass=%v err=%v detail=%s", v.pass, v.err, v.detail)
	}
}

// ---- ④ 删除设备面：期望 miss 通过、新鲜 up 样本仍现判败 ----

func TestVerifyScopeRemovedDeviceFace(t *testing.T) {
	ctx := context.Background()
	active := scopeMeta(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`)+","+scopeDev(3, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	// 全量版：新版本覆盖整组剩余设备，设备 3 是真删除（向导整组再生形态）。
	next := scopeMetaFull(
		scopeDev(1, 60, `"if_mib"`)+","+scopeDev(2, 60, `"if_mib"`),
		`{"name":"if_mib"}`)
	activeID := int64(8001)
	fx := mkScopeFixture(t, &activeID, active, next)
	vin := fx.e.dispatchVerifyInput(scopePlan(8002))
	if vin.VerdictScope != verifyScopeIncremental || len(vin.RemovedDeviceIDs) != 1 || vin.RemovedDeviceIDs[0] != 3 {
		t.Fatalf("设备 3 应入删除面，实得 scope=%q rm=%v", vin.VerdictScope, vin.RemovedDeviceIDs)
	}
	if len(vin.DeviceIDs) != 0 {
		t.Fatalf("纯删除增量设备面应空，实得 %v", vin.DeviceIDs)
	}
	o := &model.DeployOrder{ID: 904}
	sl := &model.DispatchSlice{HostID: 900}
	// 形态一：删除生效（期望 miss：设备 3 生效后无新鲜 up）→ 通过；模块面空注记跳过（非 D4）
	vm := newScopeFakeVM(t, nil, nil)
	fx.e.evidence = newVMEvidence(vm.srv.URL)
	v := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if !v.pass || v.suspended || v.err != nil {
		t.Fatalf("删除生效（up 缺席）应通过，实得 pass=%v suspended=%v err=%v detail=%s", v.pass, v.suspended, v.err, v.detail)
	}
	if !strings.Contains(string(v.detail), "删除面通过") || !strings.Contains(string(v.detail), "步三跳过") {
		t.Fatalf("删除面通过+步三空面注记应在 detail，实得 %s", v.detail)
	}

	// 形态二：删除未生效（设备 3 生效后仍现新鲜 up=1）→ 判败（工单：出现新鲜 up=1 反而异常）
	vm2 := newScopeFakeVM(t, nil, map[int64]float64{3: 1})
	fx.e.evidence = newVMEvidence(vm2.srv.URL)
	v2 := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if v2.err == nil || v2.pass {
		t.Fatalf("删除设备仍现新鲜 up=1 应判败（删除未应用），实得 pass=%v err=%v", v2.pass, v2.err)
	}
	if !strings.Contains(string(v2.detail), "删除面判败") || !strings.Contains(string(v2.detail), "删除未应用") {
		t.Fatalf("删除面判败文案应显删除未应用，实得 %s", v2.detail)
	}

	// 形态三：新鲜 up=0 同为仍被抓取证据 → 判败（与 up=1 分文案）
	vm3 := newScopeFakeVM(t, nil, map[int64]float64{3: 0})
	fx.e.evidence = newVMEvidence(vm3.srv.URL)
	v3 := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if v3.err == nil || v3.pass {
		t.Fatalf("删除设备新鲜 up=0（仍在抓取）应判败，实得 pass=%v err=%v", v3.pass, v3.err)
	}
	if !strings.Contains(string(v3.detail), "抓取链仍在") {
		t.Fatalf("up=0 态应显「抓取链仍在」分文案，实得 %s", v3.detail)
	}
}

// ---- ⑦ poll_sec 变化入增量面、模块面空注记跳过（非 D4 派生退化） ----

func TestVerifyScopePollChangeFace(t *testing.T) {
	ctx := context.Background()
	active := scopeMeta(scopeDev(1, 60, `"if_mib"`), `{"name":"if_mib"}`)
	next := scopeMeta(scopeDev(1, 300, `"if_mib"`), `{"name":"if_mib"}`)
	activeID := int64(8001)
	fx := mkScopeFixture(t, &activeID, active, next)
	vin := fx.e.dispatchVerifyInput(scopePlan(8002))
	if len(vin.DeviceIDs) != 1 || vin.DeviceIDs[0] != 1 {
		t.Fatalf("poll 变化设备应入增量面，实得 %v", vin.DeviceIDs)
	}
	if len(vin.ModuleNames) != 0 {
		t.Fatalf("poll 变化无模块集变化，模块面应空，实得 %v", vin.ModuleNames)
	}
	vm := newScopeFakeVM(t, map[int64]float64{1: 1}, nil)
	fx.e.evidence = newVMEvidence(vm.srv.URL)
	o := &model.DeployOrder{ID: 907}
	sl := &model.DispatchSlice{HostID: 900}
	v := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if !v.pass || v.err != nil || v.suspended {
		t.Fatalf("poll 变化 up=1 应通过（步三空面注记跳过），实得 pass=%v suspended=%v err=%v detail=%s", v.pass, v.suspended, v.err, v.detail)
	}
	if !strings.Contains(string(v.detail), "步三跳过") {
		t.Fatalf("模块面空应注记跳过（非 D4），实得 %s", v.detail)
	}
}

// ---- ⑥ 派生失败（新版本元数据不可解析）→ D4 挂起，与等价变更严格区分 ----

func TestVerifyScopeDegradedMetadataSuspends(t *testing.T) {
	ctx := context.Background()
	fx := mkScopeFixture(t, nil, "", `{"artifact":{"broken`)
	vin := fx.e.dispatchVerifyInput(scopePlan(8002))
	if vin.VerdictScope != "" || len(vin.DeviceIDs) != 0 || len(vin.ModuleNames) != 0 {
		t.Fatalf("元数据不可解析应落派生失败（scope 空、清单空），实得 scope=%q dev=%v mod=%v", vin.VerdictScope, vin.DeviceIDs, vin.ModuleNames)
	}
	o := &model.DeployOrder{ID: 906}
	sl := &model.DispatchSlice{HostID: 900}
	v := fx.e.verifySlice(ctx, scopePlan(8002), sl, o, vin)
	if !v.suspended || v.err != nil {
		t.Fatalf("派生失败应 D4 挂起，实得 suspended=%v err=%v detail=%s", v.suspended, v.err, v.detail)
	}
	if !strings.Contains(string(v.detail), "终判输入派生失败") {
		t.Fatalf("挂起留痕应显派生失败口径，实得 %s", v.detail)
	}
}

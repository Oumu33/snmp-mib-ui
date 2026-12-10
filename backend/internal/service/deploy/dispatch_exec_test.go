// dispatch_exec_test.go —— 下发执行链单测（WP-04 批次二 T7）：fake 通道 + fake 证据源，
// 零真实网络/零真实 VM——逐片滚动 H3（上一片 verified 才动下一片）、判败停滚整单 partial_failed、
// VM 缺席挂起（已落地未验活、不推进 active、不涂绿）、判败自动回滚一次（rollback 单同状态机）、
// 双败挂起（停止一切自动动作）、active 推进只发生在全片 verified 后。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/dispatch"
	"mibui-fusion/backend/internal/sshx"
)

// ---- fake 通道（下发链命令族）----

type dispatchFakeChannel struct {
	files       map[string]string
	restartExit int  // systemctl restart 注入退出码（0=成功）
	probeFail   bool // 闸三复核注入失败
	// reload 链注入（FT-1 修复测试）：MainPID/cmdline/validate 退出码
	mainPID      string // systemctl show -p MainPID --value 返回（空=默认 "4321"）
	cmdline      string // /proc/<pid>/cmdline 经 tr 的输出（空=默认无 -remoteWrite.url）
	validateExit int    // validate 短跑注入退出码（0=默认 124 通过；非 0=注入判败）
	// FT-1 线C2 增量注入：environ 可读性与 validate 命令捕获
	envReadable     bool   // /usr/bin/test -r /proc/<pid>/environ 注入（false=默认不可读→短跑不裹环境）
	lastValidateCmd string // 捕获 validate 命令串（断言环境同源包裹形态）
}

func (f *dispatchFakeChannel) Probe(ctx context.Context) error {
	if f.probeFail {
		return &sshx.Error{Kind: sshx.ErrKindConnect, Detail: "injected unreachable"}
	}
	return nil
}

func (f *dispatchFakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	switch {
	case strings.HasPrefix(cmd, "/usr/bin/systemctl restart "):
		return &sshx.RunResult{ExitCode: f.restartExit}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl is-active "):
		if f.restartExit == 0 {
			return &sshx.RunResult{ExitCode: 0, Stdout: "active\n"}, nil
		}
		return &sshx.RunResult{ExitCode: 3, Stdout: "failed\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl kill"):
		return &sshx.RunResult{ExitCode: 0}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl start "):
		return &sshx.RunResult{ExitCode: f.restartExit}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl show -p MainPID --value "):
		pid := f.mainPID
		if pid == "" {
			pid = "4321"
		}
		return &sshx.RunResult{ExitCode: 0, Stdout: pid + "\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/tr "):
		return &sshx.RunResult{ExitCode: 0, Stdout: f.cmdline}, nil
	case strings.HasPrefix(cmd, "/usr/bin/test -r /proc/"):
		if f.envReadable {
			return &sshx.RunResult{ExitCode: 0}, nil
		}
		return &sshx.RunResult{ExitCode: 1}, nil
	case strings.Contains(cmd, "--rule=") && (strings.HasPrefix(cmd, "/usr/bin/timeout 8 ") || strings.Contains(cmd, "exec /usr/bin/timeout 8 ")):
		f.lastValidateCmd = cmd
		code := f.validateExit
		if code == 0 {
			code = 124
		}
		return &sshx.RunResult{ExitCode: code, Stdout: ""}, nil
	case strings.HasPrefix(cmd, "/usr/bin/journalctl"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "journal-line\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/test -f "):
		p := strings.TrimSpace(strings.TrimPrefix(cmd, "/usr/bin/test -f "))
		if _, ok := f.files[p]; ok {
			return &sshx.RunResult{ExitCode: 0}, nil
		}
		return &sshx.RunResult{ExitCode: 1}, nil
	}
	// mkdir/cp/ls/tail/xargs/rm 等 canned 成功
	return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
}

func (f *dispatchFakeChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	f.files[remotePath] = string(content)
	return nil
}
func (f *dispatchFakeChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return []byte(f.files[remotePath]), nil
}
func (f *dispatchFakeChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	if c, ok := f.files[remotePath]; ok {
		s := sha256.Sum256([]byte(c))
		return hex.EncodeToString(s[:]), nil
	}
	return "", fmt.Errorf("not found: %s", remotePath)
}
func (f *dispatchFakeChannel) Close() error { return nil }

// ---- fake 证据源（三步终判注入）----

type fakeEvidence struct {
	step2 map[string]string // hostID → "pass"|"fail"
	step3 map[string]string
}

func (f *fakeEvidence) Step2(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	return f.judge(f.step2, "步二")
}
func (f *fakeEvidence) Step3(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	return f.judge(f.step3, "步三")
}
func (f *fakeEvidence) judge(m map[string]string, step string) (bool, bool, string) {
	// 单分片场景：全部按 pass/fail 语义给（多分片滚动用分片序控制——测试里逐片切换 map）
	for _, v := range m {
		switch v {
		case "fail":
			return false, false, step + " 注入判败"
		default:
			return true, false, step + " 注入通过"
		}
	}
	// 无注入 = VM 缺席挂起
	return false, true, step + " VM 缺席挂起（测试注入）"
}

// rollingEvidence 逐调用序列控制（每次 Step2/Step3 调用消费一项；引擎级证据源跨订单共享，
// 序列覆盖「原单判败 → 回滚单验活」全链）。
type rollingEvidence struct {
	perCall []string // "pass"|"fail"|"suspend"（缺省=挂起）
	calls   int64
}

func (f *rollingEvidence) judgeFor(step string) (bool, bool, string) {
	i := int(atomic.AddInt64(&f.calls, 1)) - 1
	if i >= len(f.perCall) {
		return false, true, step + " 序列外挂起"
	}
	switch f.perCall[i] {
	case "fail":
		return false, false, step + " 注入判败（调用 " + fmt.Sprint(i+1) + "）"
	case "pass":
		return true, false, step + " 注入通过（调用 " + fmt.Sprint(i+1) + "）"
	default:
		return false, true, step + " 注入挂起"
	}
}

func (f *rollingEvidence) Step2(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	return f.judgeFor("步二")
}
func (f *rollingEvidence) Step3(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	return f.judgeFor("步三")
}

// ---- 下发世界夹具 ----

const dispatchContent = "auths:\n  cred_2:\n    version: 2\nmodules:\n  m:\n    get: [1.2.3.0]\n"

type dispatchWorld struct {
	db        *repo.DB
	e         *Engine
	versionID int64
	hostA     int64
	hostB     int64
	chA, chB  *dispatchFakeChannel
}

func newDispatchWorld(t *testing.T) *dispatchWorld {
	t.Helper()
	db := engineTestDB(t)
	ts := nowMs64()
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at) VALUES(9,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart',` + ts + `)`,
		`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,effect_signal,verified,note,updated_at)
		   VALUES(9,'snmp.yml','restart','restart','metrics 可读',1,'定版',` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(41,'slice-a','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(42,'slice-b','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(41,9,41,'snmp-exporter@a','pull','mibui-snmp-exporter.service','running',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(42,9,42,'snmp-exporter@b','pull','mibui-snmp-exporter.service','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("下发世界种子: %v\nSQL: %s", err, q)
		}
	}
	tid, err := db.EnsureConfigTarget(int64Ptr(41), "component_instance", "snmp.yml", "yaml")
	if err != nil {
		t.Fatalf("建目标: %v", err)
	}
	vid, _, err := db.CreateGeneratedVersion(tid, dispatchContent, "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{"devices":[{"device_id":2,"poll_sec":300,"modules":["m"]}],"modules":[{"name":"m"}]}}`),
		nil, repo.AuditActor{Name: "dispatch-exec-test"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	actor := repo.AuditActor{Name: "dispatch-exec-test"}
	if err := db.TransitionConfigVersion(vid, model.CVStatusGenerated, model.CVStatusDispatched, actor, nil); err != nil {
		t.Fatalf("版本前置 dispatched: %v", err)
	}
	chA := &dispatchFakeChannel{files: map[string]string{}}
	chB := &dispatchFakeChannel{files: map[string]string{}}
	e := NewEngine(db, nil, nil, nil, EngineConfig{MaxHostConcurrency: HostConcurrencyInit})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		if hr.HostID == 41 {
			return chA, func() {}, nil
		}
		return chB, func() {}, nil
	}
	return &dispatchWorld{db: db, e: e, versionID: vid, hostA: 41, hostB: 42, chA: chA, chB: chB}
}

func nowMs64() string { return fmt.Sprint(time.Now().UTC().UnixMilli()) }

func int64Ptr(v int64) *int64 { return &v }

// pauseVerifySettle 终判等满周期注入缝（WP-07：生效后等满第一个完整采集周期再判——
// 集成测试注入即时返回，等满逻辑由 verifySettle 缺省实现承载，行为测试不拖 300s 周期档）。
func pauseVerifySettle(t *testing.T) {
	t.Helper()
	orig := verifySettle
	verifySettle = func(ctx context.Context, d time.Duration) error { return nil }
	t.Cleanup(func() { verifySettle = orig })
}

// buildDispatchOrder 建 config_update 下发单（分片=hostA,hostB；dryRun=false 执行口径）。
func (w *dispatchWorld) buildDispatchOrder(t *testing.T, dryRun bool, extra map[string]any) int64 {
	t.Helper()
	contentHash := sha256Hex([]byte(dispatchContent))
	plan := model.DispatchTargetPlan{
		OrderType: model.OrderTypeConfigUpdate, ExecMode: execModeStr(dryRun),
		ConfigVersionID: w.versionID, TargetID: 1, ComponentKey: "snmp-exporter", ComponentID: 9,
		Carrier: "component_instance", ContentHash: contentHash,
		Effect:                model.EffectActionPlan{ConfigKind: "snmp.yml", EffectAction: "restart", EffectMode: "restart", Verified: 1},
		RollbackBaseVersionID: 0,
		ExpectedSampleDelta:   json.RawMessage(`{"m":0}`),
		Slices: []model.DispatchSlice{
			{HostID: w.hostA, FilePath: "/opt/mibui-testbed/etc/snmp-exporter/config", UnitName: "mibui-snmp-exporter.service", InstanceID: int64Ptr(41)},
			{HostID: w.hostB, FilePath: "/opt/mibui-testbed/etc/snmp-exporter/config", UnitName: "mibui-snmp-exporter.service", InstanceID: int64Ptr(42)},
		},
	}
	for k, v := range extra {
		switch k {
		case "rollback_base":
			plan.RollbackBaseVersionID = v.(int64)
		}
	}
	planJSON, _ := json.Marshal(plan)
	steps := dispatch.BuildDispatchSteps(&plan)
	id, _, err := w.db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeConfigUpdate, PlanHash: "disp-" + contentHash[:16] + fmt.Sprint(time.Now().UnixNano()),
		Targets: planJSON, Steps: steps, Actor: repo.AuditActor{Name: "dispatch-exec-test"},
	})
	if err != nil {
		t.Fatalf("建下发单: %v", err)
	}
	w.e.Enqueue(id)
	return id
}

func execModeStr(dryRun bool) string {
	if dryRun {
		return model.ExecModeDryRun
	}
	return model.ExecModeExec
}

func waitOrderTerminal(t *testing.T, db *repo.DB, orderID int64, timeout time.Duration) *model.DeployOrder {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		o, err := db.GetOrder(orderID)
		if err != nil {
			t.Fatalf("读订单: %v", err)
		}
		switch o.Status {
		case model.OrderSucceeded, model.OrderPartialFail, model.OrderFailed, model.OrderRolledBack:
			return o
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("订单 %d 未在 %s 内达终态", orderID, timeout)
	return nil
}

func hostStep(t *testing.T, o *model.DeployOrder, hostID int64, stage string) *model.OrderStep {
	t.Helper()
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		t.Fatalf("steps 解析: %v", err)
	}
	for _, h := range steps.Hosts {
		if h.HostID == hostID {
			for i := range h.Steps {
				if h.Steps[i].Stage == stage {
					return &h.Steps[i]
				}
			}
		}
	}
	t.Fatalf("主机 %d 无 %s 步骤", hostID, stage)
	return nil
}

// ---- 用例 ----

// T7：多片滚动——上一片 verified 才动下一片；全过 → active 推进 + 旧 active 让位。
func TestDispatchRollingAllVerifiedActivates(t *testing.T) {
	w := newDispatchWorld(t)
	// 基线 active（v0），下发的 v1 全过后应 active、v0 superseded
	actor := repo.AuditActor{Name: "dispatch-exec-test"}
	tid := w.verTargetID(t)
	v0, _, err := w.db.CreateGeneratedVersion(tid, "v0-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{}}`), nil, actor)
	if err != nil {
		t.Fatalf("落 v0: %v", err)
	}
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		if err := w.db.TransitionConfigVersion(v0, mv[0], mv[1], actor, nil); err != nil {
			t.Fatalf("v0 推进: %v", err)
		}
	}
	if _, err := w.db.ActivateConfigVersion(v0, actor); err != nil {
		t.Fatalf("v0 激活: %v", err)
	}
	pauseVerifySettle(t) // WP-07：等满周期注入即时返回（行为语义由 verifySettle 缺省实现承载）
	w.e.SetEvidence(&rollingEvidence{perCall: []string{"pass", "pass", "pass", "pass"}})
	orderID := w.buildDispatchOrder(t, false, map[string]any{"rollback_base": v0})
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderSucceeded {
		t.Fatalf("全片 verified 应 succeeded: %s", o.Status)
	}
	if st := hostStep(t, o, w.hostB, model.StageFinalVerdict); st.Status != model.StepSucceeded {
		t.Fatalf("第二片应被执行且 verified（H3 放行）: %+v", st)
	}
	v1, _ := w.db.GetConfigVersion(w.versionID)
	if v1.Status != model.CVStatusActive {
		t.Fatalf("全片 verified 应推进 active: %s", v1.Status)
	}
	v0row, _ := w.db.GetConfigVersion(v0)
	if v0row.Status != model.CVStatusSuperseded {
		t.Fatalf("旧 active 应 superseded: %s", v0row.Status)
	}
	av, _ := w.db.GetActiveVersionID(tid)
	if av != w.versionID {
		t.Fatalf("active 指针应指向 v1: %d", av)
	}
}

func (w *dispatchWorld) verTargetID(t *testing.T) int64 {
	t.Helper()
	v, err := w.db.GetConfigVersion(w.versionID)
	if err != nil || v == nil {
		t.Fatalf("读版本: %v", err)
	}
	return v.TargetID
}

// T7：判败停滚——第一片 fail → 第二片未动（pending）→ 整单 partial_failed + 自动回滚一次
// （restore 落地 → 被回滚版本 rolled_back；回滚单终态 rolled_back）。
func TestDispatchFailStopsRollingAndAutoRollsBackOnce(t *testing.T) {
	w := newDispatchWorld(t)
	actor := repo.AuditActor{Name: "dispatch-exec-test"}
	tid := w.verTargetID(t)
	v0, _, _ := w.db.CreateGeneratedVersion(tid, "v0-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{}}`), nil, actor)
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		_ = w.db.TransitionConfigVersion(v0, mv[0], mv[1], actor, nil)
	}
	_, _ = w.db.ActivateConfigVersion(v0, actor)

	pauseVerifySettle(t) // WP-07：等满周期注入即时返回
	w.e.SetEvidence(&rollingEvidence{perCall: []string{"fail", "suspend", "suspend"}})
	orderID := w.buildDispatchOrder(t, false, map[string]any{"rollback_base": v0})
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderPartialFail {
		t.Fatalf("判败停滚应 partial_failed: %s", o.Status)
	}
	if st := hostStep(t, o, w.hostB, model.StageGatePrecheck); st.Status != model.StepPending {
		t.Fatalf("第二片必须未动（H3 停滚——8.2.4）: %+v", st)
	}
	// 自动回滚单出现并执行到终态（ListOrders 首参=状态过滤；按单类型客户端过滤）
	var rbOrder *model.DeployOrder
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		orders, _, _ := w.db.ListOrders("", 1, 50)
		for i := range orders {
			if orders[i].OrderType == model.OrderTypeRollback &&
				orders[i].Status != model.OrderQueued && orders[i].Status != model.OrderRunning {
				rbOrder = &orders[i]
			}
		}
		if rbOrder != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rbOrder == nil {
		t.Fatalf("判败应自动建 rollback 单并执行")
	}
	if rbOrder.Status != model.OrderRolledBack {
		t.Fatalf("回滚单终态应 rolled_back（SPEC 10.3）: %s", rbOrder.Status)
	}
	failed, _ := w.db.GetConfigVersion(w.versionID)
	if failed.Status != model.CVStatusRolledBack {
		t.Fatalf("被回滚版本应 rolled_back（主机已恢复上一版）: %s", failed.Status)
	}
	av, _ := w.db.GetActiveVersionID(tid)
	if av != v0 {
		t.Fatalf("active 指针应保持基线 v0: %d", av)
	}
}

// T7：VM 缺席挂起——已落地未验活、不推进 active、不涂绿；未动片不动。
func TestDispatchSuspendsWhenVMAbsent(t *testing.T) {
	w := newDispatchWorld(t)
	pauseVerifySettle(t)             // WP-07：等满周期注入即时返回（挂起来自 VM 缺席注入）
	w.e.SetEvidence(&fakeEvidence{}) // 全部挂起（VM 缺席注入）
	orderID := w.buildDispatchOrder(t, false, nil)
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderPartialFail {
		t.Fatalf("挂起单应 partial_failed（落地片 succeeded+未动片 pending）: %s", o.Status)
	}
	fv := hostStep(t, o, w.hostA, model.StageFinalVerdict)
	if fv.Status != model.StepSkipped {
		t.Fatalf("VM 缺席时 final_verdict 应 skipped（不冒充 verified）: %+v", fv)
	}
	if !strings.Contains(string(fv.Detail), "已落地未验活") {
		t.Fatalf("挂起回执应显「已落地未验活」: %s", fv.Detail)
	}
	v, _ := w.db.GetConfigVersion(w.versionID)
	if v.Status != model.CVStatusVerifying {
		t.Fatalf("版本应持续 verifying（不推进 active、不涂绿）: %s", v.Status)
	}
}

// T7：双败挂起——回滚单也判败 → 停止一切自动动作（不再有第三单），被回滚版本不横跳。
func TestDispatchDoubleFailHangs(t *testing.T) {
	w := newDispatchWorld(t)
	actor := repo.AuditActor{Name: "dispatch-exec-test"}
	tid := w.verTargetID(t)
	v0, _, _ := w.db.CreateGeneratedVersion(tid, "v0-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{}}`), nil, actor)
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		_ = w.db.TransitionConfigVersion(v0, mv[0], mv[1], actor, nil)
	}
	_, _ = w.db.ActivateConfigVersion(v0, actor)

	// 第一片终判判败（生成回滚单）；回滚单执行时 restart 失败（双败）
	pauseVerifySettle(t) // WP-07：等满周期注入即时返回
	w.e.SetEvidence(&rollingEvidence{perCall: []string{"fail", "suspend", "suspend"}})
	w.chA.restartExit = 1
	w.chB.restartExit = 1
	orderID := w.buildDispatchOrder(t, false, map[string]any{"rollback_base": v0})
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderPartialFail {
		t.Fatalf("判败单应 partial_failed: %s", o.Status)
	}
	// 等 rollback 单终态（ListOrders 首参=状态过滤；按单类型客户端过滤）
	var rbStatus string
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		orders, _, _ := w.db.ListOrders("", 1, 50)
		for i := range orders {
			if orders[i].OrderType != model.OrderTypeRollback {
				continue
			}
			switch orders[i].Status {
			case model.OrderSucceeded, model.OrderPartialFail, model.OrderFailed, model.OrderRolledBack:
				rbStatus = orders[i].Status
			}
		}
		if rbStatus != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if rbStatus == "" || rbStatus == model.OrderRolledBack {
		t.Fatalf("双败场景回滚单不得 rolled_back（restore 未达成）: %q", rbStatus)
	}
	failed, _ := w.db.GetConfigVersion(w.versionID)
	if failed.Status != model.CVStatusDispatchFailed && failed.Status != model.CVStatusVerifyFailed {
		t.Fatalf("双败后版本必须停在失败态（禁横跳）: %s", failed.Status)
	}
	// 双败挂起审计在案
	var hang int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='dispatch_double_fail_hang'`).Scan(&hang); err != nil || hang == 0 {
		t.Fatalf("双败挂起应审计留痕: n=%d err=%v", hang, err)
	}
}

// T7：双主机 dry-run 下发单（真预检 + 副作用跳过，不冒充已落地；注明单机局限）。
func TestDispatchDualHostDryRun(t *testing.T) {
	w := newDispatchWorld(t)
	w.e.SetEvidence(&fakeEvidence{})
	orderID := w.buildDispatchOrder(t, true, nil)
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderSucceeded {
		t.Fatalf("dry-run 单（真预检+副作用跳过）应 succeeded: %s", o.Status)
	}
	fv := hostStep(t, o, w.hostA, model.StageFinalVerdict)
	if fv.Status != model.StepSkipped || !strings.Contains(string(fv.Detail), "dry-run") {
		t.Fatalf("dry-run 副作用步应如实 skipped: %+v", fv)
	}
	v, _ := w.db.GetConfigVersion(w.versionID)
	if v.Status != model.CVStatusDispatched {
		t.Fatalf("dry-run 单不得推进版本状态（不冒充已落地）: %s", v.Status)
	}
	if _, err := w.db.GetActiveVersionID(1); err != nil {
		t.Fatalf("active 查询: %v", err)
	}
}

// ---- 修复条目 L1（lifecycle 线 2026-11-01）：存在性探测非零退出误判通道故障 ——

// TestStepBackupFirstLandingSkipped 现文件不存在（首次落地）应 missing=true 设计性 skipped，
// 不冒充备份成功、不误判通道故障（sshx.Run 对远端非零退出回传 (result, err) 双值；
// 原实现先判 err 使「首次落地 skipped」分支不可达——order 5 首次下发实测发现即修）。
func TestStepBackupFirstLandingSkipped(t *testing.T) {
	ch := &scriptedChannel{}
	ch.runFn = func(cmd string) (*sshx.RunResult, error) {
		switch {
		case strings.HasPrefix(cmd, "/usr/bin/test -f /opt/mibui-testbed/etc/vm/rules.yml"):
			return &sshx.RunResult{ExitCode: 1}, &sshx.Error{Kind: sshx.ErrKindExit, Detail: "远端退出码 1"}
		case strings.HasPrefix(cmd, "/bin/mkdir -p"):
			return &sshx.RunResult{ExitCode: 0}, nil
		}
		return nil, nil
	}
	e := &Engine{}
	detail, missing, err := e.stepBackup(context.Background(), ch,
		&model.DispatchSlice{FilePath: "/opt/mibui-testbed/etc/vm/rules.yml"})
	if err != nil {
		t.Fatalf("首次落地不应报通道故障: %v", err)
	}
	if !missing {
		t.Fatalf("首次落地应 missing=true（设计性 skipped）")
	}
	if !strings.Contains(string(detail), "首次落地") {
		t.Fatalf("回执应如实注记首次落地: %s", detail)
	}
}

// ---- FT-1 修复测试：vmalert reload 变体（flags 对齐 + 规则组可见性终判） ----

// alertRulesContent vmalert 规则文件夹具（组+alert+record——record 规则×真进程无
// -remoteWrite.url 即 FT-1 假绿原始场景，对齐后短跑必拒）。
const alertRulesContent = "groups:\n- name: ft1-g1\n  rules:\n  - alert: Ft1G1Alert\n    expr: up == 0\n  - record: ft1_g1_record\n    expr: sum(up) by (device_id)\n"

// fakeReloadEvidence reload 变体终判证据注入（Step2/3 恒过；RuleGroupsVisible 按注入态给）。
type fakeReloadEvidence struct {
	visOK      bool // 规则组可见性判定（true=通过，false=判败）
	visSuspend bool // 证据不可得注入（true=挂起）
}

func (f *fakeReloadEvidence) Step2(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	return true, false, "步二注入通过"
}

func (f *fakeReloadEvidence) Step3(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	return true, false, "步三注入通过"
}

func (f *fakeReloadEvidence) RuleGroupsVisible(ctx context.Context, baseURL string, expected []RuleGroupSpec) (bool, bool, string) {
	if f.visSuspend {
		return false, true, "规则组可见性注入挂起"
	}
	if f.visOK {
		return true, false, "规则组可见性注入通过"
	}
	return false, false, "规则组可见性注入判败"
}

// newAlertDispatchWorld vmalert reload 变体下发世界（FT-1 修复测试夹具）。
func newAlertDispatchWorld(t *testing.T) *dispatchWorld {
	t.Helper()
	db := engineTestDB(t)
	ts := nowMs64()
	compInsert := `INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at) VALUES(7,'vmalert','vmalert','seed','alerting','standard','reload',` + ts + `)`
	fxInsert := `INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,effect_signal,verified,note,updated_at)
		   VALUES(7,'rules.yml','signal','reload','validate+SIGHUP',1,'FT-1 测试夹具',` + ts + `)`
	hostInsert := `INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(41,'vmalert-host','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`
	instInsert := `INSERT INTO component_instances(id,component_id,host_id,name,unit_name,health_probe,status,created_at,updated_at)
		   VALUES(41,7,41,'vmalert@a','mibui-vmalert.service','{"type":"http","port":"18880"}','running',` + ts + `,` + ts + `)`
	for _, q := range []string{compInsert, fxInsert, hostInsert, instInsert} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("vmalert 世界种子: %v\nSQL: %s", err, q)
		}
	}
	tid, err := db.EnsureConfigTarget(int64Ptr(41), "component_instance", "rules.yml", "yaml")
	if err != nil {
		t.Fatalf("建目标: %v", err)
	}
	vid, _, err := db.CreateGeneratedVersion(tid, alertRulesContent, "vmalert", nil,
		json.RawMessage(`{"engine":"vmalert","artifact":{}}`),
		nil, repo.AuditActor{Name: "ft1-fix-test"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	actor := repo.AuditActor{Name: "ft1-fix-test"}
	if err := db.TransitionConfigVersion(vid, model.CVStatusGenerated, model.CVStatusDispatched, actor, nil); err != nil {
		t.Fatalf("版本前置 dispatched: %v", err)
	}
	chA := &dispatchFakeChannel{files: map[string]string{}}
	e := NewEngine(db, nil, nil, nil, EngineConfig{MaxHostConcurrency: HostConcurrencyInit})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return chA, func() {}, nil
	}
	return &dispatchWorld{db: db, e: e, versionID: vid, hostA: 41, chA: chA}
}

// buildReloadOrder 建 reload 变体 config_update 下发单（单分片 hostA；EffectMode=reload）。
func (w *dispatchWorld) buildReloadOrder(t *testing.T) int64 {
	t.Helper()
	contentHash := sha256Hex([]byte(alertRulesContent))
	plan := model.DispatchTargetPlan{
		OrderType: model.OrderTypeConfigUpdate, ExecMode: model.ExecModeExec,
		ConfigVersionID: w.versionID, TargetID: 1, ComponentKey: "vmalert", ComponentID: 7,
		Carrier: "component_instance", ContentHash: contentHash,
		Effect:                model.EffectActionPlan{ConfigKind: "rules.yml", EffectAction: "signal", EffectMode: "reload", Verified: 1},
		RollbackBaseVersionID: 0,
		ExpectedSampleDelta:   json.RawMessage(`{}`),
		Slices: []model.DispatchSlice{
			{HostID: w.hostA, FilePath: "/opt/mibui-testbed/etc/vmalert/rules.yml", UnitName: "mibui-vmalert.service", InstanceID: int64Ptr(41)},
		},
	}
	planJSON, _ := json.Marshal(plan)
	steps := dispatch.BuildDispatchSteps(&plan)
	id, _, err := w.db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeConfigUpdate, PlanHash: "ft1-" + contentHash[:16] + fmt.Sprint(time.Now().UnixNano()),
		Targets: planJSON, Steps: steps, Actor: repo.AuditActor{Name: "ft1-fix-test"},
	})
	if err != nil {
		t.Fatalf("建 reload 下发单: %v", err)
	}
	w.e.Enqueue(id)
	return id
}

// TestEffectReloadAlignsValidateFlags FT-1 修复 A 锚点：validate 短跑 flags 随真进程
// cmdline 对齐（有 -remoteWrite.url 才带；MainPID 不在场=显形对齐失败；validate 非零退出=判败）。
// 线C2 增量形态⑤⑥：environ 可读→validate 裹环境同源包裹（远端侧 export，值零过平台）；
// environ 不可读→不裹环境、env_aligned=off 注记放行（最佳努力不阻断）。
func TestEffectReloadAlignsValidateFlags(t *testing.T) {
	w := newAlertDispatchWorld(t)
	ctx := context.Background()
	plan := &model.DispatchTargetPlan{ComponentKey: "vmalert"}
	sl := &model.DispatchSlice{UnitName: "mibui-vmalert.service", FilePath: "/opt/mibui-testbed/etc/vmalert/rules.yml"}

	// ① 真进程带 -remoteWrite.url → 短跑同带（黑洞值），SIGHUP 后存活=通过
	ch1 := &dispatchFakeChannel{files: map[string]string{}, cmdline: "-rule=/opt/x/rules.yml\n-remoteWrite.url=http://10.0.0.9:8428\n"}
	detail, err := w.e.effectReload(ctx, ch1, plan, sl)
	if err != nil {
		t.Fatalf("带 remoteWrite 的 reload 应过: %v", err)
	}
	var d1 map[string]string
	_ = json.Unmarshal(detail, &d1)
	if !strings.Contains(d1["flags_aligned_remoteWrite_url"], "on") {
		t.Fatalf("回执应记 flags 对齐=on，实得 %v", d1)
	}

	// ② 真进程无 -remoteWrite.url → 短跑同不带（对齐=off）
	ch2 := &dispatchFakeChannel{files: map[string]string{}, cmdline: "-rule=/opt/x/rules.yml\n"}
	detail2, err2 := w.e.effectReload(ctx, ch2, plan, sl)
	if err2 != nil {
		t.Fatalf("不带 remoteWrite 的 reload 应过: %v", err2)
	}
	var d2 map[string]string
	_ = json.Unmarshal(detail2, &d2)
	if !strings.Contains(d2["flags_aligned_remoteWrite_url"], "off") {
		t.Fatalf("回执应记 flags 对齐=off，实得 %v", d2)
	}

	// ③ MainPID=0（进程不在场）→ 对齐显形失败，禁冒充校验
	ch3 := &dispatchFakeChannel{files: map[string]string{}, mainPID: "0"}
	if _, err3 := w.e.effectReload(ctx, ch3, plan, sl); err3 == nil || !strings.Contains(err3.Error(), "对齐失败") {
		t.Fatalf("MainPID=0 应显形对齐失败，实得 %v", err3)
	}

	// ④ validate 短跑非零退出 → 规则校验未过（显形判败）
	ch4 := &dispatchFakeChannel{files: map[string]string{}, validateExit: 1}
	if _, err4 := w.e.effectReload(ctx, ch4, plan, sl); err4 == nil || !strings.Contains(err4.Error(), "规则校验未过") {
		t.Fatalf("validate 判败应上抛，实得 %v", err4)
	}

	// ⑤ environ 可读 → validate 命令裹环境同源包裹（远端侧 export，值零过平台），回执 env_aligned=on
	ch5 := &dispatchFakeChannel{files: map[string]string{}, cmdline: "-rule=/opt/x/rules.yml\n", envReadable: true}
	detail5, err5 := w.e.effectReload(ctx, ch5, plan, sl)
	if err5 != nil {
		t.Fatalf("environ 可读态 reload 应过（环境同源包裹不破坏 validate 链），实得 %v", err5)
	}
	var d5 map[string]string
	_ = json.Unmarshal(detail5, &d5)
	if !strings.Contains(d5["env_aligned"], "on") {
		t.Fatalf("回执应记 env_aligned=on，实得 %v", d5)
	}
	if !strings.Contains(ch5.lastValidateCmd, "/proc/4321/environ") || !strings.Contains(ch5.lastValidateCmd, "export") || !strings.Contains(ch5.lastValidateCmd, "exec /usr/bin/timeout 8") {
		t.Fatalf("validate 命令应裹环境同源包裹（environ 远端侧 export→exec 短跑），实得 %s", ch5.lastValidateCmd)
	}

	// ⑥ environ 不可读 → 不裹环境、回执 env_aligned=off 注记放行（最佳努力不阻断；值零过平台不变）
	ch6 := &dispatchFakeChannel{files: map[string]string{}, cmdline: "-rule=/opt/x/rules.yml\n"}
	detail6, err6 := w.e.effectReload(ctx, ch6, plan, sl)
	if err6 != nil {
		t.Fatalf("environ 不可读态 reload 应注记放行（不阻断），实得 %v", err6)
	}
	var d6 map[string]string
	_ = json.Unmarshal(detail6, &d6)
	if !strings.Contains(d6["env_aligned"], "off") {
		t.Fatalf("回执应记 env_aligned=off，实得 %v", d6)
	}
	if strings.Contains(ch6.lastValidateCmd, "/bin/bash -c") || strings.Contains(ch6.lastValidateCmd, "environ") {
		t.Fatalf("environ 不可读不得裹环境包裹，实得 %s", ch6.lastValidateCmd)
	}
}

// TestDispatchReloadVariantRulesVisibilityFail FT-1 修复 B 锚点（端到端）：reload 变体
// 规则组可见性判败 → 整单真判败（final_verdict failed）+ 自动回滚，禁假绿。
func TestDispatchReloadVariantRulesVisibilityFail(t *testing.T) {
	w := newAlertDispatchWorld(t)
	w.e.SetEvidence(&fakeReloadEvidence{visOK: false})
	orderID := w.buildReloadOrder(t)
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderFailed {
		t.Fatalf("规则组可见性判败应整单 failed（禁假绿），实得 %s", o.Status)
	}
	step := hostStep(t, o, w.hostA, model.StageFinalVerdict)
	if step.Status != model.StepFailed {
		t.Fatalf("final_verdict 步应 failed，实得 %s", step.Status)
	}
	if !strings.Contains(string(step.Detail), "rules_visibility") {
		t.Fatalf("终判留痕应含 rules_visibility 步标识，实得 %s", string(step.Detail))
	}
}

// TestDispatchReloadVariantRulesVisibilityPass 端到端正形态：可见性过+步二/三过 → 整单
// succeeded、final_verdict succeeded（真绿才有真绿）。
func TestDispatchReloadVariantRulesVisibilityPass(t *testing.T) {
	w := newAlertDispatchWorld(t)
	w.e.SetEvidence(&fakeReloadEvidence{visOK: true})
	orderID := w.buildReloadOrder(t)
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderSucceeded {
		t.Fatalf("可见性+步二/三全过应整单 succeeded，实得 %s", o.Status)
	}
	step := hostStep(t, o, w.hostA, model.StageFinalVerdict)
	if step.Status != model.StepSucceeded {
		t.Fatalf("final_verdict 步应 succeeded，实得 %s", step.Status)
	}
}

// TestDispatchReloadVariantRulesVisibilitySuspend 端到端挂起形态：证据不可得=挂起
// （已落地未验活，不推进 active、不涂绿）。
func TestDispatchReloadVariantRulesVisibilitySuspend(t *testing.T) {
	w := newAlertDispatchWorld(t)
	w.e.SetEvidence(&fakeReloadEvidence{visOK: true, visSuspend: true})
	orderID := w.buildReloadOrder(t)
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	step := hostStep(t, o, w.hostA, model.StageFinalVerdict)
	if step.Status != model.StepSkipped {
		t.Fatalf("证据不可得应挂起（final_verdict skipped），实得 %s（单态 %s）", step.Status, o.Status)
	}
}

// R7（WP-07 集成注入差分）：vmagent 在场但 auth 断（VM 对受影响目标报 up=0）→ 终判真判败
// ＋自动回滚一次（8.2.6）。证据源=真 vmEvidence 打假 VM（差分面在 up 值解析层——接口层
// fake 绕过解析，原粗判「up 行存在即过」形态下本场景假绿直达 verified/active）。
func TestDispatchUpZeroVerdictFailsAndRollsBack(t *testing.T) {
	w := newDispatchWorld(t)
	actor := repo.AuditActor{Name: "dispatch-exec-test"}
	tid := w.verTargetID(t)
	v0, _, _ := w.db.CreateGeneratedVersion(tid, "v0-content", "snmp_yml", nil,
		json.RawMessage(`{"engine":"snmp_yml","artifact":{}}`), nil, actor)
	for _, mv := range [][2]string{{model.CVStatusGenerated, model.CVStatusDispatched}, {model.CVStatusDispatched, model.CVStatusVerifying}} {
		_ = w.db.TransitionConfigVersion(v0, mv[0], mv[1], actor, nil)
	}
	_, _ = w.db.ActivateConfigVersion(v0, actor)

	pauseVerifySettle(t) // WP-07：等满周期注入即时返回
	withResampleDelay0(t) // ：步二复采等待置 0（复采语义保留、只免真实等待）
	// 假 VM：步二 up 查询前两答 up=0（auth 断形态，device=夹具 artifact 设备 2）——
	// /B.4 后首片终判含复采（首采+复采共两查），两答皆 0 才构成真判败；其后 up=1
	//（次片首采即过、回滚单验活可收敛——本场景只验「判败→回滚一次」，不制造双败）；
	// 步三计数查询恒回 5。分片由执行器顺序跑（dispatch_exec 串行循环），调用序确定。
	var upCalls int64
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		now := float64(time.Now().Unix())
		var body string
		if strings.Contains(r.URL.Query().Get("query"), "last_over_time(up") {
			if atomic.AddInt64(&upCalls, 1) <= 2 {
				body = fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"up","device_id":"2"},"value":[%v,"0"]}]}}`, now)
			} else {
				body = fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":"up","device_id":"2"},"value":[%v,"1"]}]}}`, now)
			}
		} else {
			body = fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[%v,"5"]}]}}`, now)
		}
		_, _ = w.Write([]byte(body))
	})
	vmSrv := httptest.NewServer(mux)
	defer vmSrv.Close()
	w.e.SetEvidence(newVMEvidence(vmSrv.URL))

	orderID := w.buildDispatchOrder(t, false, map[string]any{"rollback_base": v0})
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderPartialFail {
		t.Fatalf("up=0 判败停滚应 partial_failed: %s", o.Status)
	}
	fv := hostStep(t, o, w.hostA, model.StageFinalVerdict)
	if fv.Status != model.StepFailed {
		t.Fatalf("up=0 终判应 failed（原粗判假绿形态），实得 %s detail=%s", fv.Status, fv.Detail)
	}
	if !strings.Contains(string(fv.Detail), "up=0") {
		t.Fatalf("终判留痕应显 up=0 判败证据，实得 %s", fv.Detail)
	}
	// 自动回滚一次：恰一张 rollback 单、执行到 rolled_back；被回滚版本 rolled_back；active 保持 v0
	var rbOrders []model.DeployOrder
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		rbOrders = nil
		orders, _, _ := w.db.ListOrders("", 1, 50)
		done := false
		for i := range orders {
			if orders[i].OrderType != model.OrderTypeRollback {
				continue
			}
			rbOrders = append(rbOrders, orders[i])
			switch orders[i].Status {
			case model.OrderSucceeded, model.OrderPartialFail, model.OrderFailed, model.OrderRolledBack:
				done = true
			}
		}
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if len(rbOrders) != 1 {
		t.Fatalf("判败应自动回滚恰一次（8.2.6），实得 rollback 单 %d 张", len(rbOrders))
	}
	if rbOrders[0].Status != model.OrderRolledBack {
		t.Fatalf("回滚单终态应 rolled_back（SPEC 10.3）: %s", rbOrders[0].Status)
	}
	failed, _ := w.db.GetConfigVersion(w.versionID)
	if failed.Status != model.CVStatusRolledBack {
		t.Fatalf("被回滚版本应 rolled_back: %s", failed.Status)
	}
	if av, _ := w.db.GetActiveVersionID(tid); av != v0 {
		t.Fatalf("active 指针应保持基线 v0: %d", av)
	}
}

// ---- dry_run 副作用零执行回归（U1 线疵点修复；FT-3 复跑报告 §六-1）----

// recordingChannel 命令记录包裹通道（回归观测面）：记录全部 Run 命令原文与 PutFile 落盘路径，
// 其余方法透传 dispatchFakeChannel（canned 语义不变）——dry_run「通道层零外部调用」断言的观测缝。
type recordingChannel struct {
	*dispatchFakeChannel
	cmds []string // Run 命令原文序列（含只读探测；dry_run 下应为空）
	puts []string // PutFile 落盘路径序列（dry_run 下应为空）
}

func (r *recordingChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	r.cmds = append(r.cmds, cmd)
	return r.dispatchFakeChannel.Run(ctx, cmd, opts)
}

func (r *recordingChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	r.puts = append(r.puts, remotePath)
	return r.dispatchFakeChannel.PutFile(ctx, remotePath, content, fileMode)
}

// TestDispatchDryRunZeroSideEffects dry_run 下发零副作用回归（U1 线登记疵点：原拦截点位于
// 备份/落盘之后——dry_run 单先真备份真落盘〔PutFile 写靶机、cred:// 通道层回填〕再整段回标
// skipped，回执与物理相反）。修复后拦截在闸三复核（只读探活）之后、一切副作用步之前，断言四面：
// ① 通道层零 Run 命令、零 PutFile（备份 mkdir/cp/rm 与落盘写靶机全不发生——目标机文件树零扰动）；
// ② 预置目标文件逐字节原样（不被版本内容覆写、无 cred:// 回填物化）；
// ③ 备份/落盘/生效/终判四步回执显式 skipped（不冒充执行也不假跳过）；
// ④ 整单 succeeded、版本停留 dispatched（landed=false 口径，FT-3 建单面同事务不受影响）。
func TestDispatchDryRunZeroSideEffects(t *testing.T) {
	w := newDispatchWorld(t)
	const origContent = "pre-existing-original-content\n"
	target := "/opt/mibui-testbed/etc/snmp-exporter/config"
	for _, ch := range []*dispatchFakeChannel{w.chA, w.chB} {
		ch.files[target] = origContent // 预置目标机现文件（非首次落地——备份步在缺陷态下会真起跑）
	}
	recA := &recordingChannel{dispatchFakeChannel: w.chA}
	recB := &recordingChannel{dispatchFakeChannel: w.chB}
	w.e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		if hr.HostID == w.hostA {
			return recA, func() {}, nil
		}
		return recB, func() {}, nil
	}
	orderID := w.buildDispatchOrder(t, true, nil)
	o := waitOrderTerminal(t, w.db, orderID, 30*time.Second)
	if o.Status != model.OrderSucceeded {
		t.Fatalf("dry_run 单应 succeeded（真预检+副作用跳过）: %s", o.Status)
	}
	if len(recA.cmds) != 0 || len(recB.cmds) != 0 {
		t.Fatalf("dry_run 通道层应零 Run 命令（拦截须在一切副作用/外部调用之前），实得 A=%v B=%v", recA.cmds, recB.cmds)
	}
	if len(recA.puts) != 0 || len(recB.puts) != 0 {
		t.Fatalf("dry_run 通道层应零 PutFile 落盘，实得 A=%v B=%v", recA.puts, recB.puts)
	}
	if got := w.chA.files[target]; got != origContent {
		t.Fatalf("dry_run 目标文件必须零改动（U1 疵点：缺陷态 PutFile 真落盘覆写），实得 %q", got)
	}
	if got := w.chB.files[target]; got != origContent {
		t.Fatalf("第二片目标文件必须零改动，实得 %q", got)
	}
	for _, stage := range []string{model.StageBackup, model.StageWriteFile, model.StageEffect, model.StageFinalVerdict} {
		st := hostStep(t, o, w.hostA, stage)
		if st.Status != model.StepSkipped || !strings.Contains(string(st.Detail), "dry-run") {
			t.Fatalf("dry_run 副作用步 %s 应显式 skipped，实得 %s detail=%s", stage, st.Status, st.Detail)
		}
	}
	v, _ := w.db.GetConfigVersion(w.versionID)
	if v.Status != model.CVStatusDispatched {
		t.Fatalf("dry_run 版本须停留 dispatched（landed=false 口径不变）: %s", v.Status)
	}
}

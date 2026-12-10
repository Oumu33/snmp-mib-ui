package deploy

// verify_activation_chain_test.go —— 激活回写链补齐单测（2026-12-05）：
// ① vmagent 组件型配置（artifact 无 devices/modules、有 component_jobs）派生
//    不再 D4——scope=component-jobs、job 名集入终判输入；
// ② 步二组件 job 面：job up 全 1 通过、缺席挂起（证据未到）、up=0 判败；
// ③ push 形态递延：步二 push 挂起（形态不适用）在步三有面时递延至步三裁决
//    （步三过=全过、步三挂起=挂起），步三无面时维持步二挂起（不放宽）。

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

// ---- ① 派生分流 ----

func TestDispatchVerifyInputComponentJobsScope(t *testing.T) {
	meta := `{"engine":"vmagent","checks":[],"artifact":{"engine":"vmagent","modules":[],"devices":[],"component_jobs":["node-exporter:9100","telegraf:9273"]}}`
	fx := mkScopeFixture(t, nil, "", meta)
	in := fx.e.dispatchVerifyInput(scopePlan(8002))
	if in.VerdictScope != verifyScopeComponentJobs {
		t.Fatalf("组件型配置应派生 component-jobs 口径，实得 %q（note=%s）", in.VerdictScope, in.ScopeNote)
	}
	if len(in.ComponentJobs) != 2 || in.ComponentJobs[0] != "node-exporter" || in.ComponentJobs[1] != "telegraf" {
		t.Fatalf("job 名集应剥端口入面，实得 %v", in.ComponentJobs)
	}
}

func TestDispatchVerifyInputNoJobsStillD4(t *testing.T) {
	// 无 component_jobs 的空面 artifact 仍走 D4（scope 空）——分流不放宽派生失败口径。
	meta := `{"engine":"vmagent","checks":[],"artifact":{"engine":"vmagent","modules":[],"devices":[]}}`
	fx := mkScopeFixture(t, nil, "", meta)
	in := fx.e.dispatchVerifyInput(scopePlan(8002))
	if in.VerdictScope != "" {
		t.Fatalf("无 job 面空 artifact 应维持派生失败（scope 空），实得 %q", in.VerdictScope)
	}
}

// ---- ② 步二组件 job 面 ----

func jobsVMFake(upVal string, present bool) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/query":
			if !present {
				_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
				return
			}
			_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"metric":{"__name__":"up","job":"node-exporter"},"value":[` +
				fmtInt64(time.Now().Unix()) + `,"` + upVal + `"]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

func jobsQuery() ScrapeQuery {
	return ScrapeQuery{
		ComponentJobs: []string{"node-exporter"}, WindowSec: 300,
		Since: time.Now().Add(-2 * time.Second),
	}
}

func TestStep2ComponentJobsPass(t *testing.T) {
	srv := jobsVMFake("1", true)
	defer srv.Close()
	ok, susp, d := newVMEvidence(srv.URL).Step2(context.Background(), jobsQuery())
	if !ok || susp {
		t.Fatalf("job up=1 应通过: ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "组件 job 面") {
		t.Fatalf("通过文案应显 job 面口径: %s", d)
	}
}

func TestStep2ComponentJobsAbsentSuspends(t *testing.T) {
	withResampleDelay0(t)
	srv := jobsVMFake("", false)
	defer srv.Close()
	ok, susp, d := newVMEvidence(srv.URL).Step2(context.Background(), jobsQuery())
	if ok || !susp {
		t.Fatalf("job 样本缺席应挂起（证据未到）: ok=%v susp=%v d=%s", ok, susp, d)
	}
}

func TestStep2ComponentJobsZeroFails(t *testing.T) {
	withResampleDelay0(t)
	srv := jobsVMFake("0", true)
	defer srv.Close()
	ok, susp, d := newVMEvidence(srv.URL).Step2(context.Background(), jobsQuery())
	if ok || susp {
		t.Fatalf("job up=0 应判败（真负证据）: ok=%v susp=%v d=%s", ok, susp, d)
	}
}

// ---- ③ push 形态递延（verifySlice 聚合） ----

type deferralEvidence struct {
	step2Detail string // 非空：Step2 以此文案挂起；空：Step2 通过
	step3Mode   string // pass|suspend|fail
	step3Calls  int
}

func (f *deferralEvidence) Step2(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	if f.step2Detail != "" {
		return false, true, f.step2Detail
	}
	return true, false, "步二注入通过"
}

func (f *deferralEvidence) Step3(ctx context.Context, q ScrapeQuery) (bool, bool, string) {
	f.step3Calls++
	switch f.step3Mode {
	case "pass":
		return true, false, "步三注入通过（业务样本 fresh）"
	case "fail":
		return false, false, "步三注入判败"
	default:
		return false, true, "步三注入挂起"
	}
}

const pushSuspDetail = "步二挂起（push 模式证据形态不适用——）：up{device_id} 为 pull 抓取链活性证据，push 链（remote write 直推）无此序列；设备 [14] 窗内无 up 样本=形态缺席非抓取失败——如实挂起（判败需要证据，缺证据不是判败）；采集活性由步三业务样本对账承担（口径不变）"

func deferralSlice(t *testing.T, ev *deferralEvidence, modules []string) verdict {
	t.Helper()
	e := &Engine{evidence: ev}
	plan := &model.DispatchTargetPlan{
		OrderType: model.OrderTypeConfigUpdate, ExecMode: model.ExecModeExec, ComponentKey: "telegraf",
	}
	plan.Effect.EffectMode = "restart"
	sl := &model.DispatchSlice{HostID: 900}
	o := &model.DeployOrder{ID: 4242}
	in := verifyInput{
		VerdictScope: verifyScopeFallbackFull, Engine: model.GenEngineTelegraf,
		DeviceIDs: []int64{14}, ModuleNames: modules, Since: time.Now(),
	}
	return e.verifySlice(context.Background(), plan, sl, o, in)
}

func TestVerifySlicePushDeferralStep3Passes(t *testing.T) {
	ev := &deferralEvidence{step2Detail: pushSuspDetail, step3Mode: "pass"}
	v := deferralSlice(t, ev, []string{"if_mib"})
	if !v.pass || v.suspended {
		t.Fatalf("步二递延+步三通过应全过: pass=%v susp=%v detail=%s", v.pass, v.suspended, v.detail)
	}
	if ev.step3Calls != 1 {
		t.Fatalf("递延后步三必须真跑一次，实跑 %d 次", ev.step3Calls)
	}
	if !strings.Contains(string(v.detail), "步二递延") {
		t.Fatalf("通过 detail 应留递延注记: %s", v.detail)
	}
}

func TestVerifySlicePushDeferralStep3Suspends(t *testing.T) {
	ev := &deferralEvidence{step2Detail: pushSuspDetail, step3Mode: "suspend"}
	v := deferralSlice(t, ev, []string{"if_mib"})
	if v.pass || !v.suspended {
		t.Fatalf("步三挂起应整单挂起: pass=%v susp=%v detail=%s", v.pass, v.suspended, v.detail)
	}
}

func TestVerifySlicePushDeferralStep3Fails(t *testing.T) {
	ev := &deferralEvidence{step2Detail: pushSuspDetail, step3Mode: "fail"}
	v := deferralSlice(t, ev, []string{"if_mib"})
	if v.pass || v.suspended || v.err == nil {
		t.Fatalf("步三判败应整单判败: pass=%v susp=%v err=%v", v.pass, v.suspended, v.err)
	}
}

func TestVerifySlicePushSuspensionNoStep3FaceStaysSuspended(t *testing.T) {
	ev := &deferralEvidence{step2Detail: pushSuspDetail, step3Mode: "pass"}
	v := deferralSlice(t, ev, nil)
	if v.pass || !v.suspended {
		t.Fatalf("步三无面时步二挂起应维持（不放宽）: pass=%v susp=%v detail=%s", v.pass, v.suspended, v.detail)
	}
	if ev.step3Calls != 0 {
		t.Fatalf("无面时步三不应被调用，实跑 %d 次", ev.step3Calls)
	}
}

var _ = fmt.Sprintf // 防 fmt 未用（jobsVMFake 用 fmtInt64 同包）

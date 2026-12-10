package deploy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
)

// 真机实测锚点：生成器 module 标签为多模块合并值（"if_mib,system_poll"，
// 6.3.2 每设备每周期一个 scrape_config）——步三匹配须按逗号边界子串，精确等值漏配。
func TestModuleLabelRegex(t *testing.T) {
	label := "if_mib,system_poll"
	for _, m := range []string{"if_mib", "system_poll"} {
		re := moduleLabelRegex(m)
		if !metricsQLRegexMatch(re, label) {
			t.Fatalf("module %s 正则 %s 未匹配实值 %q", m, re, label)
		}
	}
	if metricsQLRegexMatch(moduleLabelRegex("if_mib"), "system_poll") {
		t.Fatalf("if_mib 误匹配 system_poll")
	}
	// 单模块 job 的纯值形态（向下兼容）
	if !metricsQLRegexMatch(moduleLabelRegex("system_poll"), "system_poll") {
		t.Fatalf("单模块纯值未匹配")
	}
}

// metricsQLRegexMatch 用 RE2 语义验证锚定正则（与 MetricsQL regex 匹配子串语义对齐的锚定测试）。
func metricsQLRegexMatch(pattern, s string) bool {
	re, err := compileForTest(pattern)
	if err != nil {
		return false
	}
	return re.MatchString(s)
}

// compileForTest 独立测试辅助（RE2 编译；锚定语义与 MetricsQL regex 匹配一致——
// MetricsQL 对 label matcher 正则做完全锚定，(^|.*,)...(,.*|$) 的完整串匹配即等价）。
func compileForTest(pattern string) (*regexp.Regexp, error) {
	return regexp.Compile("^(?:" + pattern + ")$")
}

// R-19b/FT-4 修复锚点：终判证据源 VM 基址可配化——newVMEvidence 空入参兜底缺省、
// 显式入参原样生效；EngineConfig.VerifyVMBaseURL 经 NewEngine 装配进默认证据源
// （多机部署按实际 VM 取值覆盖；入口=server.yaml deploy.verify_vm_base_url /
// 环境变量 MIBUI_VERIFY_VM_BASE_URL，见 cmd/server 装配）。
func TestVMEvidenceBaseURLConfigurable(t *testing.T) {
	if v := newVMEvidence("").BaseURL; v != defaultVMBaseURL {
		t.Fatalf("空入参应落缺省基址 %s，实得 %s", defaultVMBaseURL, v)
	}
	if v := newVMEvidence("http://192.0.2.9:8428").BaseURL; v != "http://192.0.2.9:8428" {
		t.Fatalf("显式入参应原样生效，实得 %s", v)
	}
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{VerifyVMBaseURL: "http://192.0.2.9:8428"})
	vm, ok := e.evidence.(*vmEvidence)
	if !ok || vm.BaseURL != "http://192.0.2.9:8428" {
		t.Fatalf("EngineConfig.VerifyVMBaseURL 应装配进默认证据源，实得 %v", e.evidence)
	}
	e2 := NewEngine(db, nil, nil, nil, EngineConfig{})
	if vm2, ok := e2.evidence.(*vmEvidence); !ok || vm2.BaseURL != defaultVMBaseURL {
		t.Fatalf("缺省装配应落缺省基址 %s，实得 %v", defaultVMBaseURL, e2.evidence)
	}
	// SetEvidence 覆盖注入不受缺省创建影响（单测 fake 通道语义保持）
	fake := &fakeEvidence{}
	e2.SetEvidence(fake)
	if e2.evidence != fake {
		t.Fatalf("SetEvidence 应覆盖默认证据源")
	}
}

// ---- FT-1 修复测试：parseRuleGroups 与 vmEvidence.RuleGroupsVisible ----

func TestParseRuleGroups(t *testing.T) {
	content := "groups:\n- name: g1\n  rules:\n  - alert: A1\n    expr: up == 0\n  - record: r1\n    expr: sum(up)\n- name: g2\n  rules:\n  - alert: A2\n    expr: up > 1\n"
	groups, err := parseRuleGroups(content)
	if err != nil {
		t.Fatalf("合法规则文件应解析通过: %v", err)
	}
	if len(groups) != 2 || groups[0].Name != "g1" || groups[1].Name != "g2" {
		t.Fatalf("组集不符: %+v", groups)
	}
	if len(groups[0].Rules) != 2 || groups[0].Rules[0] != "A1" || groups[0].Rules[1] != "r1" {
		t.Fatalf("组内规则名不符: %+v", groups[0].Rules)
	}
	if _, err := parseRuleGroups("groups: []"); err == nil {
		t.Fatalf("空 groups 应报错（期望集不可得）")
	}
	if _, err := parseRuleGroups("groups:\n- rules:\n  - alert: A\n"); err == nil {
		t.Fatalf("缺组名应报错")
	}
	if _, err := parseRuleGroups("groups:\n- name: g\n  rules:\n  - expr: up\n"); err == nil {
		t.Fatalf("规则缺 alert/record 名应报错（期望集不可得）")
	}
}

func TestVMEvidenceRuleGroupsVisible(t *testing.T) {
	body := `{"status":"success","data":{"groups":[
		{"name":"g1","rules":[{"name":"A1"},{"name":"r1"}]},
		{"name":"g2","rules":[{"name":"A2"}]}]}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/rules" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	ctx := context.Background()

	// ① 全部可见+规则名相符=通过
	ok, susp, d := v.RuleGroupsVisible(ctx, srv.URL, []RuleGroupSpec{
		{Name: "g1", Rules: []string{"A1", "r1"}}, {Name: "g2", Rules: []string{"A2"}}})
	if !ok || susp {
		t.Fatalf("全可见应通过，实得 ok=%v susp=%v d=%s", ok, susp, d)
	}
	// ② 期望组缺失=判败（有证据的真判败）
	ok2, susp2, d2 := v.RuleGroupsVisible(ctx, srv.URL, []RuleGroupSpec{{Name: "g3", Rules: []string{"A3"}}})
	if ok2 || susp2 {
		t.Fatalf("组缺失应判败，实得 ok=%v susp=%v", ok2, susp2)
	}
	if !strings.Contains(d2, "g3") {
		t.Fatalf("判败详情应点名缺失组，实得 %s", d2)
	}
	// ③ 同组名异规则名=判败（重载被拒仍现旧组的实锤形态）
	ok3, susp3, _ := v.RuleGroupsVisible(ctx, srv.URL, []RuleGroupSpec{{Name: "g1", Rules: []string{"A1", "NEW"}}})
	if ok3 || susp3 {
		t.Fatalf("组内规则名缺失应判败，实得 ok=%v susp=%v", ok3, susp3)
	}
	// ④ 空期望集=挂起（禁空期望放行）
	ok4, susp4, _ := v.RuleGroupsVisible(ctx, srv.URL, nil)
	if ok4 || !susp4 {
		t.Fatalf("空期望集应挂起，实得 ok=%v susp=%v", ok4, susp4)
	}
	// ⑤ 不可达=挂起（缺证据不是判败）
	v2 := newVMEvidence("http://127.0.0.1:1")
	ok5, susp5, _ := v2.RuleGroupsVisible(ctx, "http://127.0.0.1:1", []RuleGroupSpec{{Name: "g1", Rules: []string{"A1"}}})
	if ok5 || !susp5 {
		t.Fatalf("不可达应挂起，实得 ok=%v susp=%v", ok5, susp5)
	}
	// ⑥ 非 200=挂起
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusNotFound)
	}))
	defer srv404.Close()
	ok6, susp6, _ := v.RuleGroupsVisible(ctx, srv404.URL, []RuleGroupSpec{{Name: "g1", Rules: []string{"A1"}}})
	if ok6 || !susp6 {
		t.Fatalf("非 200 应挂起，实得 ok=%v susp=%v", ok6, susp6)
	}
	// ⑦ 不可解析=挂起
	srvBad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("not-json"))
	}))
	defer srvBad.Close()
	ok7, susp7, _ := v.RuleGroupsVisible(ctx, srvBad.URL, []RuleGroupSpec{{Name: "g1", Rules: []string{"A1"}}})
	if ok7 || !susp7 {
		t.Fatalf("不可解析应挂起，实得 ok=%v susp=%v", ok7, susp7)
	}
	// ⑧ 同名组多实例（vmalert v1.155.0 跨文件同名组合法形态——50b-scenarioC-finding 实测）：
	// 任一同名组实例含全部期望规则名即过（禁按组名折叠单集合造成双向误判）
	bodyDup := `{"status":"success","data":{"groups":[
		{"name":"g1","rules":[{"name":"OLD"}]},
		{"name":"g1","rules":[{"name":"A1"},{"name":"r1"}]}]}}`
	srvDup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(bodyDup))
	}))
	defer srvDup.Close()
	ok8, susp8, _ := v.RuleGroupsVisible(ctx, srvDup.URL, []RuleGroupSpec{{Name: "g1", Rules: []string{"A1", "r1"}}})
	if !ok8 || susp8 {
		t.Fatalf("同名组多实例任一匹配应通过，实得 ok=%v susp=%v", ok8, susp8)
	}
	ok9, susp9, _ := v.RuleGroupsVisible(ctx, srvDup.URL, []RuleGroupSpec{{Name: "g1", Rules: []string{"NEW"}}})
	if ok9 || susp9 {
		t.Fatalf("同名组多实例均不含期望规则名应判败（重载被拒仍现旧组内容），实得 ok=%v susp=%v", ok9, susp9)
	}
}

// recordingVM 内嵌 httptest 服务冒充 VictoriaMetrics（/health 200 + /api/v1/query 按查询
// 形态分答），逐请求留痕（RequestURI）供断言取证。WP-07 值感知判定后响应带实时时间戳
// （生效时刻窗下界过滤——固定旧时间戳会被 D3 排除）：步二 up 查询回受影响设备 1/2 全覆盖
// up=1（D1 全覆盖口径）；步三计数查询回业务样本计数 5（合成系已排除形态）。
type recordingVM struct {
	srv  *httptest.Server
	mu   sync.Mutex
	uris []string
}

func newRecordingVM(t *testing.T) *recordingVM {
	t.Helper()
	vm := &recordingVM{}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		vm.record(r)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		vm.record(r)
		now := float64(time.Now().Unix())
		var body string
		switch {
		case strings.Contains(r.URL.Query().Get("query"), "last_over_time(up"):
			body = fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[`+
				`{"metric":{"__name__":"up","device_id":"1"},"value":[%v,"1"]},`+
				`{"metric":{"__name__":"up","device_id":"2"},"value":[%v,"1"]}]}}`, now, now)
		default:
			body = fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[%v,"5"]}]}}`, now)
		}
		_, _ = w.Write([]byte(body))
	})
	vm.srv = httptest.NewServer(mux)
	t.Cleanup(vm.srv.Close)
	return vm
}

func (vm *recordingVM) record(r *http.Request) {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	vm.uris = append(vm.uris, r.URL.RequestURI())
}

func (vm *recordingVM) hits() []string {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	return append([]string(nil), vm.uris...)
}

// R-19b/FT-4 验收（代码层）：多机形态终判不再恒挂起——证据源基址取自配置而非写死
// 127.0.0.1:8428。假 VM 绑 httptest 随机端口（≠缺省基址即锁定「非写死地址」；真实
// 跨主机拓扑由多机复验覆盖）：配置覆盖后步二/步三真收敛判 pass；配置源真不可达仍如实
// 挂起（8.2 语义未动）。本用例为代码级证据，不替代多机真机/隔离实例复验（计划见
// 内部台账 报告复验准备节）。
func TestVerifySliceMultiMachineConfiguredSource(t *testing.T) {
	ctx := context.Background()
	in := verifyInput{DeviceIDs: []int64{1, 2}, PollSecs: []int{60}, ModuleNames: []string{"if_mib"}}
	o := &model.DeployOrder{ID: 901}
	sl := &model.DispatchSlice{HostID: 7}

	// 形态一：直构 Engine（绕过 NewEngine，evidence=nil——原病灶行 verifySlice 兜底创建
	// 路径）。修复前此处恒落 127.0.0.1:8428→恒挂起；修复后按 cfg 基址查询→真收敛 pass。
	// plan 传空结构体（非 nil）：并线后 verifySlice 首行读 plan.Effect.EffectMode
	// （FT-1 规则组可见性闸），nil 会 panic；空 EffectMode 不触发 reload 闸，步二/步三照常走。
	vm := newRecordingVM(t)
	e := &Engine{cfg: EngineConfig{VerifyVMBaseURL: vm.srv.URL}}
	v := e.verifySlice(ctx, &model.DispatchTargetPlan{}, sl, o, in)
	if v.err != nil || v.suspended || !v.pass {
		t.Fatalf("多机形态配置覆盖后终判应真收敛 pass，实得 pass=%v suspended=%v err=%v detail=%s",
			v.pass, v.suspended, v.err, v.detail)
	}
	for _, want := range []string{"/health", "/api/v1/query"} {
		found := false
		for _, h := range vm.hits() {
			if strings.HasPrefix(h, want) {
				found = true
			}
		}
		if !found {
			t.Fatalf("假 VM 未收到 %s 请求（留痕 %v）——证据源未按配置基址查询", want, vm.hits())
		}
	}

	// 形态二：NewEngine 装配链（cfg→默认证据源）同指向假 VM → pass，且留痕含步二 up /
	// 步三 module 两段查询表达式（取值链贯通到真实查询面）。
	vm2 := newRecordingVM(t)
	e2 := NewEngine(engineTestDB(t), nil, nil, nil, EngineConfig{VerifyVMBaseURL: vm2.srv.URL})
	v2 := e2.verifySlice(ctx, &model.DispatchTargetPlan{}, sl, o, in)
	if v2.err != nil || v2.suspended || !v2.pass {
		t.Fatalf("装配链配置覆盖后终判应真收敛 pass，实得 pass=%v suspended=%v err=%v detail=%s",
			v2.pass, v2.suspended, v2.err, v2.detail)
	}
	joined := strings.Join(vm2.hits(), "\n")
	// 查询表达式经 url.QueryEscape 上线（wire 形态 %28up%7B…），解码后按表达式锚点断言：
	// 步二=up 值感知查询；步三=合成系排除后的业务样本计数（WP-07 D2——负向名匹配在案）
	gotUp, gotModule := false, false
	for _, h := range vm2.hits() {
		u, err := url.ParseRequestURI("http://vm" + h)
		if err != nil {
			continue
		}
		if expr := u.Query().Get("query"); strings.Contains(expr, "last_over_time(up{device_id") {
			gotUp = true
		} else if strings.Contains(expr, `count_over_time({__name__!~"up|scrape_.*", module=`) {
			gotModule = true
		}
	}
	if !gotUp || !gotModule {
		t.Fatalf("步二/步三查询表达式未按预期发出（留痕 %s）", joined)
	}

	// 形态三（对照）：配置源真不可达（已关闭端口）→ 如实挂起——挂起来自配置源自身不可达，
	// 不是硬编码地址缺席；8.2「VM 不在场如实挂起、判败需要证据」语义不变。
	dead := httptest.NewServer(http.NewServeMux())
	deadURL := dead.URL
	dead.Close()
	e3 := &Engine{cfg: EngineConfig{VerifyVMBaseURL: deadURL}}
	v3 := e3.verifySlice(ctx, &model.DispatchTargetPlan{}, sl, o, in)
	if !v3.suspended {
		t.Fatalf("配置源真不可达应如实挂起，实得 pass=%v suspended=%v err=%v detail=%s",
			v3.pass, v3.suspended, v3.err, v3.detail)
	}
}

// ---- WP-07 终判精度对齐回归（P6/G-B2-5——expert-review-20261106 §6 P6；R1–R6）----

// stubVM 按查询形态给响应的假 VM（差分面在值解析层：步二 up 查询/步三计数查询分别给体）。
type stubVM struct {
	srv *httptest.Server
}

func newStubVM(t *testing.T, bodyFn func(query string) string) *stubVM {
	t.Helper()
	s := &stubVM{}
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(bodyFn(r.URL.Query().Get("query"))))
	})
	s.srv = httptest.NewServer(mux)
	t.Cleanup(s.srv.Close)
	return s
}

func upVector(entries ...string) string {
	return `{"status":"success","data":{"resultType":"vector","result":[` + strings.Join(entries, ",") + `]}}`
}

func upEntry(deviceID, val string, ts float64) string {
	return fmt.Sprintf(`{"metric":{"__name__":"up","device_id":%q},"value":[%v,%q]}`, deviceID, ts, val)
}

// R1（D1 两态文案）：假 VM 返回 up=0 单系列 → 步二判败（原粗判「up 行存在即过」=假绿差分面）；
// 文案区分「up=0（抓取失败）」与「up 样本缺席（无数据）」两态。
func TestStep2ValueAwareUpZero(t *testing.T) {
	withResampleDelay0(t) // ：复采等待置 0（判定语义不变，只免真实 20s 等待）
	ctx := context.Background()
	now := float64(time.Now().Unix())
	s := newStubVM(t, func(query string) string {
		return upVector(upEntry("1", "0", now)) // 抓取失败：up=0（原实现此处假绿通过）
	})
	v := newVMEvidence(s.srv.URL)
	ok, susp, d := v.Step2(ctx, ScrapeQuery{DeviceIDs: []int64{1}, WindowSec: 120, Since: time.Now().Add(-2 * time.Second)})
	if ok || susp {
		t.Fatalf("up=0 应判败（原粗判假绿），实得 ok=%v susp=%v", ok, susp)
	}
	if !strings.Contains(d, "up=0（抓取失败）") || !strings.Contains(d, "设备 [1]") {
		t.Fatalf("判败文案应点名 up=0（抓取失败）与设备号，实得 %s", d)
	}

	// up 样本缺席（无数据）态：向量空 → 缺席文案
	s2 := newStubVM(t, func(query string) string {
		return upVector() // 空向量
	})
	ok2, susp2, d2 := newVMEvidence(s2.srv.URL).Step2(ctx, ScrapeQuery{DeviceIDs: []int64{1}, WindowSec: 120, Since: time.Now().Add(-2 * time.Second)})
	if ok2 || susp2 {
		t.Fatalf("空向量应判败（缺席态），实得 ok=%v susp=%v", ok2, susp2)
	}
	if !strings.Contains(d2, "up 样本缺席（无数据）") {
		t.Fatalf("缺席态文案应区分于 up=0，实得 %s", d2)
	}
	if strings.Contains(d2, "up=0（抓取失败）设备 [1]") || !strings.Contains(d2, "设备 [1]") {
		t.Fatalf("缺席设备应按号点名，实得 %s", d2)
	}
}

// D5（瞬态豁免口径）：按设备取窗内最新 up 值——[0 旧,1 新]=过；[1 旧,0 新]=判败
// （不得弱化为「任一 up=1 即过」——多系列并发下任一值=1 仍假绿）。
func TestStep2LatestValueWins(t *testing.T) {
	withResampleDelay0(t) // ：复采等待置 0（判定语义不变，只免真实 20s 等待）
	ctx := context.Background()
	now := time.Now().Unix()
	// 竞态正向：首查 up=0 → 翻转 up=1（scrape-fill 实测形态）→ 最新=1 过
	passVM := newStubVM(t, func(query string) string {
		return upVector(upEntry("1", "0", float64(now-5)), upEntry("1", "1", float64(now-2)))
	})
	ok, susp, _ := newVMEvidence(passVM.srv.URL).Step2(ctx, ScrapeQuery{DeviceIDs: []int64{1}, WindowSec: 120, Since: time.Now().Add(-10 * time.Second)})
	if !ok || susp {
		t.Fatalf("最新值=1 应通过（瞬态豁免——D5），实得 ok=%v susp=%v", ok, susp)
	}
	// 反向：任一 up=1 在场但最新=0 → 判败
	failVM := newStubVM(t, func(query string) string {
		return upVector(upEntry("1", "1", float64(now-5)), upEntry("1", "0", float64(now-2)))
	})
	ok2, susp2, d2 := newVMEvidence(failVM.srv.URL).Step2(ctx, ScrapeQuery{DeviceIDs: []int64{1}, WindowSec: 120, Since: time.Now().Add(-10 * time.Second)})
	if ok2 || susp2 {
		t.Fatalf("最新值=0 应判败（禁「任一 up=1 即过」弱化——D5），实得 ok=%v susp=%v", ok2, susp2)
	}
	if !strings.Contains(d2, "up=0（抓取失败）") {
		t.Fatalf("判败应按最新值定态，实得 %s", d2)
	}
}

// R4（D3 时间界）：生效前 up=1＋生效后无样本 → 判败（原实现查询时刻回看窗——生效前旧样本
// 充数=FT-3 现象 A 假绿差分面）。
func TestStep2SinceBoundary(t *testing.T) {
	withResampleDelay0(t) // ：复采等待置 0（判定语义不变，只免真实 20s 等待）
	ctx := context.Background()
	now := time.Now().Unix()
	preVM := newStubVM(t, func(query string) string {
		return upVector(upEntry("1", "1", float64(now-600))) // 生效前 10 分钟的旧 up=1
	})
	ok, susp, d := newVMEvidence(preVM.srv.URL).Step2(ctx, ScrapeQuery{DeviceIDs: []int64{1}, WindowSec: 120, Since: time.Now().Add(-2 * time.Second)})
	if ok || susp {
		t.Fatalf("生效前旧样本不得充当证据（D3 窗下界），实得 ok=%v susp=%v", ok, susp)
	}
	if !strings.Contains(d, "up 样本缺席（无数据）") {
		t.Fatalf("应按缺席态判败，实得 %s", d)
	}
	// 对照：生效后（ts≥Since）同值样本 → 过
	postVM := newStubVM(t, func(query string) string {
		return upVector(upEntry("1", "1", float64(now)))
	})
	ok2, susp2, _ := newVMEvidence(postVM.srv.URL).Step2(ctx, ScrapeQuery{DeviceIDs: []int64{1}, WindowSec: 120, Since: time.Now().Add(-2 * time.Second)})
	if !ok2 || susp2 {
		t.Fatalf("生效后 up=1 应通过，实得 ok=%v susp=%v", ok2, susp2)
	}
}

// R2（D2 合成系排除）：up=0＋合成系在场、业务系零产出 → 步三判败（失败标记行自带 module
// 标签不得自证「新样本到达」——原实现无指标名过滤=假绿差分面）；业务样本在场 → 通过。
func TestStep3SyntheticSeriesExcluded(t *testing.T) {
	ctx := context.Background()
	now := float64(time.Now().Unix())
	q := ScrapeQuery{DeviceIDs: []int64{1}, ModuleNames: []string{"if_mib"}, WindowSec: 120, Since: time.Now().Add(-2 * time.Second)}

	// 差分面：服务端未执行负向名匹配（假 VM 直回 up=0 行）时，客户端二次排除兜底
	failVM := newStubVM(t, func(query string) string {
		return upVector(fmt.Sprintf(`{"metric":{"__name__":"up","device_id":"1","module":"if_mib,system_poll"},"value":[%v,"0"]}`, now))
	})
	ok, susp, d := newVMEvidence(failVM.srv.URL).Step3(ctx, q)
	if ok || susp {
		t.Fatalf("合成系排除后业务样本零产出应判败（原实现假绿），实得 ok=%v susp=%v", ok, susp)
	}
	if !strings.Contains(d, "业务样本零产出") || !strings.Contains(d, "合成系已排除") {
		t.Fatalf("判败文案应显合成系排除口径，实得 %s", d)
	}
	// 对照：业务系列在场（计数 42）→ 通过
	passVM := newStubVM(t, func(query string) string {
		return upVector(fmt.Sprintf(`{"metric":{},"value":[%v,"42"]}`, now))
	})
	ok2, susp2, d2 := newVMEvidence(passVM.srv.URL).Step3(ctx, q)
	if !ok2 || susp2 {
		t.Fatalf("业务样本在场应通过，实得 ok=%v susp=%v d=%s", ok2, susp2, d2)
	}
}

// R5（期望对账——F3a 设备基线标定口径，真机 §24.4）：期望增量>0 的 module 仍入对账面，
// 期望值=生效前基线窗实测（非 MIB 名义模型）：实测<基线×70% → 突降判败（30% 阈值不变）；
// 小设备基线达标 → 通过（名义模型脱节形态不判败——F3a 实锤：名义 135 vs 实测 51）；无基线
// 首轮只建基线不判降幅；期望增量≤0（收缩/持平）只做到达性判断；无基线+零产出仍判败
// （8.2「无新样本判败」不豁免——禁洗真判败）。
func TestStep3BaselineDrop(t *testing.T) {
	ctx := context.Background()
	now := float64(time.Now().Unix())
	// 差分面假 VM：生效后窗查询与生效前基线窗查询（表达式含 offset）分体应答。
	mkVM := func(post, base string) *stubVM {
		return newStubVM(t, func(query string) string {
			if strings.Contains(query, "offset") {
				return upVector(fmt.Sprintf(`{"metric":{},"value":[%v,%q]}`, now, base))
			}
			return upVector(fmt.Sprintf(`{"metric":{},"value":[%v,%q]}`, now, post))
		})
	}
	mkQ := func(delta string) ScrapeQuery {
		return ScrapeQuery{
			DeviceIDs: []int64{1, 2}, ModuleNames: []string{"m"}, WindowSec: 120,
			PollSecs: []int{60}, ExpectedDelta: delta, Since: time.Now().Add(-30 * time.Second),
		}
	}
	// 真突降：基线实测 200、窗内实测 10 → 降幅 95%>30% 判败（真回落仍抓）
	ok, susp, d := newVMEvidence(mkVM("10", "200").srv.URL).Step3(ctx, mkQ(`{"m":135}`))
	if ok || susp {
		t.Fatalf("基线突降应判败（8.2 步三），实得 ok=%v susp=%v", ok, susp)
	}
	if !strings.Contains(d, "突降") || !strings.Contains(d, ">30%") || !strings.Contains(d, "基线") {
		t.Fatalf("判败文案应显基线对账口径，实得 %s", d)
	}
	// 达标：基线 200、实测 141 ≥ 70%×200=140 → 通过（30% 阈值语义与旧口径一致）
	ok2, susp2, _ := newVMEvidence(mkVM("141", "200").srv.URL).Step3(ctx, mkQ(`{"m":135}`))
	if !ok2 || susp2 {
		t.Fatalf("实测≥基线 70%% 应通过，实得 ok=%v susp=%v", ok2, susp2)
	}
	// F3a 回归锚点：小设备基线口径不判败——名义增量 135、基线实测 51、窗内实测 51
	// （名义模型口径降幅 62.2%>30% 判败形态；基线口径降幅 0% → 通过）
	ok3, susp3, d3 := newVMEvidence(mkVM("51", "51").srv.URL).Step3(ctx, mkQ(`{"m":135}`))
	if !ok3 || susp3 {
		t.Fatalf("小设备基线口径应通过（名义脱节非真突降），实得 ok=%v susp=%v d=%s", ok3, susp3, d3)
	}
	if !strings.Contains(d3, "已对账") || !strings.Contains(d3, "名义增量 135") {
		t.Fatalf("通过文案应含对账注记与名义增量参考留痕，实得 %s", d3)
	}
	// 无基线（生效前窗零业务样本）→ 首轮只建基线不判降幅（显式注记）
	ok4, susp4, d4 := newVMEvidence(mkVM("51", "0").srv.URL).Step3(ctx, mkQ(`{"m":135}`))
	if !ok4 || susp4 {
		t.Fatalf("无基线首轮应只建基线不判败，实得 ok=%v susp=%v d=%s", ok4, susp4, d4)
	}
	if !strings.Contains(d4, "基线未建立") || !strings.Contains(d4, "只建基线") {
		t.Fatalf("建基线形态应显式注记，实得 %s", d4)
	}
	// 期望增量≤0（收缩/持平，含回滚单恢复旧版的设计收缩）→ 只做到达性判断
	ok5, susp5, d5 := newVMEvidence(mkVM("3", "0").srv.URL).Step3(ctx, mkQ(`{"m":0}`))
	if !ok5 || susp5 {
		t.Fatalf("期望持平（增量 0）应只做到达性判断，实得 ok=%v susp=%v d=%s", ok5, susp5, d5)
	}
	if !strings.Contains(d5, "不判突降") {
		t.Fatalf("收缩/持平应如实注记（不冒充已对账），实得 %s", d5)
	}
	// 无基线+窗内零产出仍判败（首轮建基线不豁免 8.2「无新样本判败」）
	ok6, susp6, d6 := newVMEvidence(mkVM("0", "0").srv.URL).Step3(ctx, mkQ(`{"m":135}`))
	if ok6 || susp6 {
		t.Fatalf("无基线零产出应判败（8.2 无新样本判败不变），实得 ok=%v susp=%v", ok6, susp6)
	}
	if !strings.Contains(d6, "零产出") {
		t.Fatalf("零产出判败文案应保留，实得 %s", d6)
	}
}

// R6（D4 输入退化）：Step2/Step3 对空清单如实挂起（禁空判放行）；verifySlice 对派生退化
// （非 reload 变体空清单）挂起；deviceIDRegex 空入参不再落 ".*" 全设备 over-match。
func TestVerifyInputDegradedSuspends(t *testing.T) {
	ctx := context.Background()
	v := newVMEvidence("http://127.0.0.1:1") // 不可达地址——挂起须来自 D4 闸而非 VM 缺席

	ok2, susp2, d2 := v.Step2(ctx, ScrapeQuery{DeviceIDs: nil, WindowSec: 120, Since: time.Now()})
	if ok2 || !susp2 {
		t.Fatalf("Step2 空设备清单应挂起（D4），实得 ok=%v susp=%v", ok2, susp2)
	}
	if !strings.Contains(d2, "受影响设备清单为空") || !strings.Contains(d2, "D4") {
		t.Fatalf("挂起文案应显 D4 退化口径，实得 %s", d2)
	}
	ok3, susp3, d3 := v.Step3(ctx, ScrapeQuery{ModuleNames: nil, WindowSec: 120, Since: time.Now()})
	if ok3 || !susp3 {
		t.Fatalf("Step3 空 module 清单应挂起（D4），实得 ok=%v susp=%v", ok3, susp3)
	}
	if !strings.Contains(d3, "受影响 module 清单为空") {
		t.Fatalf("挂起文案应显 D4 退化口径，实得 %s", d3)
	}
	// deviceIDRegex 空入参不再落 ".*"（无关健康设备 up=1 不得充当受影响目标证据；
	// D4 纵深防御：空串不匹配任何系列）
	if got := deviceIDRegex(nil); got != "" || got == ".*" {
		t.Fatalf("deviceIDRegex 空入参应落空串且禁落 .*（D4），实得 %q", got)
	}
	if got := deviceIDRegex([]int64{1, 2}); got != "1|2" {
		t.Fatalf("deviceIDRegex 多设备应逐台枚举，实得 %q", got)
	}
	// verifySlice 级：非 reload 变体 + 派生退化（空清单）→ 挂起（证据不可得，不冒充判败/通过）
	e := &Engine{}
	vs := e.verifySlice(ctx, &model.DispatchTargetPlan{}, &model.DispatchSlice{HostID: 7},
		&model.DeployOrder{ID: 902}, verifyInput{})
	if !vs.suspended || vs.err != nil {
		t.Fatalf("派生退化应如实挂起（verifySlice D4 闸），实得 suspended=%v err=%v detail=%s", vs.suspended, vs.err, vs.detail)
	}
	if !strings.Contains(string(vs.detail), "终判输入派生失败") {
		t.Fatalf("挂起留痕应显派生失败口径，实得 %s", vs.detail)
	}
}

// TestStep3SlowCycleVerdict 608 终判口径（校验线定性 2026-12-07）：步三硬判败只认
// ①抓取失败（步二承担）②回归（基线 ≥2 周期有样本、变更后 ≥2 倍自身周期窗内归零）；
// 慢周期模块短窗零样本记「慢周期在途」注记、不判败。周期未知沿用旧口径（R5 锚点）。
func TestStep3SlowCycleVerdict(t *testing.T) {
	ctx := context.Background()
	now := float64(time.Now().Unix())
	winRe := regexp.MustCompile(`\[(\d+)s\]`)
	mkVM := func(post, twoCycle, base string) *stubVM {
		return newStubVM(t, func(query string) string {
			if strings.Contains(query, "offset") {
				return upVector(fmt.Sprintf(`{"metric":{}, "value":[%v,%q]}`, now, base))
			}
			m := winRe.FindStringSubmatch(query)
			if len(m) == 2 && m[1] == "600" {
				return upVector(fmt.Sprintf(`{"metric":{}, "value":[%v,%q]}`, now, twoCycle))
			}
			return upVector(fmt.Sprintf(`{"metric":{}, "value":[%v,%q]}`, now, post))
		})
	}
	mkQ := func(sinceAgo time.Duration, cycles map[string]int) ScrapeQuery {
		return ScrapeQuery{
			DeviceIDs: []int64{12}, ModuleNames: []string{"entity_health"}, WindowSec: 1200,
			PollSecs: []int{120}, Since: time.Now().Add(-sinceAgo), ModuleCycles: cycles,
		}
	}
	cycles := map[string]int{"entity_health": 300}

	// ① 608 回放：生效后仅 121s（<2×300s），窗内零样本、2 周期窗内有样本 →
	// 慢周期在途注记、通过（不判败）
	ok, susp, d := newVMEvidence(mkVM("0", "14", "14").srv.URL).Step3(ctx, mkQ(121*time.Second, cycles))
	if !ok || susp {
		t.Fatalf("慢周期短窗零样本应记在途通过，实得 ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "慢周期在途") || !strings.Contains(d, "entity_health") {
		t.Fatalf("通过文案应显慢周期在途注记，实得 %s", d)
	}
	// ② 真回归：生效后 700s（≥2 周期），变更后窗归零、基线有样本 → 判败「回归」
	ok2, susp2, d2 := newVMEvidence(mkVM("0", "0", "20").srv.URL).Step3(ctx, mkQ(700*time.Second, cycles))
	if ok2 || susp2 {
		t.Fatalf("回归（基线有样本、变更后 2 周期窗归零）应判败，实得 ok=%v susp=%v", ok2, susp2)
	}
	if !strings.Contains(d2, "回归") || !strings.Contains(d2, "entity_health") {
		t.Fatalf("判败文案应显回归口径，实得 %s", d2)
	}
	// ③ 足窗零样本＋基线亦零样本 → 判败（模块在 ≥2 周期内从未产出）
	ok3, susp3, d3 := newVMEvidence(mkVM("0", "0", "0").srv.URL).Step3(ctx, mkQ(700*time.Second, cycles))
	if ok3 || susp3 {
		t.Fatalf("足窗零样本且无基线应判败，实得 ok=%v susp=%v", ok3, susp3)
	}
	if !strings.Contains(d3, "从未产出") {
		t.Fatalf("判败文案应显从未产出，实得 %s", d3)
	}
	// ⑤ 文案统一：慢周期模块样本已到达（到达性分支）→ 注记尾带「慢周期在途」口径标
	ok5, susp5, d5 := newVMEvidence(mkVM("14", "14", "14").srv.URL).Step3(ctx, mkQ(121*time.Second, cycles))
	if !ok5 || susp5 {
		t.Fatalf("慢周期模块样本已到达应通过，实得 ok=%v susp=%v d=%s", ok5, susp5, d5)
	}
	if !strings.Contains(d5, "慢周期在途口径：周期 300s") || !strings.Contains(d5, "到达性已验") {
		t.Fatalf("到达性注记应带慢周期口径标，实得 %s", d5)
	}
	// ④ 周期未知 → 沿用旧口径零产出判败（R5 锚点不破）
	q4 := mkQ(121*time.Second, nil)
	q4.ModuleNames = []string{"m"}
	ok4, susp4, d4 := newVMEvidence(mkVM("0", "14", "14").srv.URL).Step3(ctx, q4)
	if ok4 || susp4 {
		t.Fatalf("周期未知零产出应沿用旧口径判败，实得 ok=%v susp=%v", ok4, susp4)
	}
	if !strings.Contains(d4, "零产出") {
		t.Fatalf("判败文案应显零产出，实得 %s", d4)
	}
}

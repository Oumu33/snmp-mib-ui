package deploy

//  终判窗相位族（B.1/B.4/B.10）回归锚点：
//   B.1 步三观察窗按最慢模块 ≥2 周期折算（模块周期并入 observationWindow）；
//   B.4 步二单台瞬时 up=0/缺席给复采一次（复采仍败才判败；形态异常不复采）；
//   B.10 设计下线登记设备（offline_by_design）终判豁免（步二 up=0/缺席不判败、
//        步三样本面剔除；值形态异常不豁免；未登记者零容错不变）。

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
)

// ---- B.1：观察窗折算 ----

func TestObservationWindowIncludesModulePeriods(t *testing.T) {
	cases := []struct {
		name     string
		dev, mod []int
		want     int
	}{
		{"旧口径设备周期", []int{150}, nil, 300},
		{"health模块300大于设备150", []int{150}, []int{300}, 600},
		{"neighbor模块600", []int{60}, []int{600}, 1200},
		{"模块快于设备不缩窗", []int{300}, []int{60}, 600},
		{"全缺失兜底180", nil, nil, 180},
		{"仅模块周期", nil, []int{300}, 600},
	}
	for _, c := range cases {
		if got := observationWindow(c.dev, c.mod); got != c.want {
			t.Errorf("%s: observationWindow(%v,%v)=%d，期望 %d", c.name, c.dev, c.mod, got, c.want)
		}
	}
}

// ---- fake VM（up 查询可编排时序；计数查询记录原文） ----

type VM struct {
	upCalls    atomic.Int32
	countCalls atomic.Int32
	queries    atomic.Value // []string 累积（count 查询原文）
	upFn       func(call int32) string
	countVal   string
}

func (f *VM) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		q := r.URL.Query().Get("query")
		switch {
		case strings.Contains(q, "last_over_time(up"):
			n := f.upCalls.Add(1)
			_, _ = w.Write([]byte(f.upFn(n)))
		case strings.Contains(q, "count_over_time"):
			f.countCalls.Add(1)
			prev, _ := f.queries.Load().([]string)
			f.queries.Store(append(prev, q))
			_, _ = w.Write([]byte(f.countVal))
		default:
			_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
		}
	})
}

func UpVector(pairs ...string) string {
	// pairs: "deviceID:value" —— 时间戳取当前秒（Since 由用例锚到过去，恒新鲜）
	ts := time.Now().Unix()
	var sb strings.Builder
	sb.WriteString(`{"status":"success","data":{"resultType":"vector","result":[`)
	for i, p := range pairs {
		kv := strings.SplitN(p, ":", 2)
		if i > 0 {
			sb.WriteString(",")
		}
		fmt.Fprintf(&sb, `{"metric":{"__name__":"up","device_id":"%s"},"value":[%d,"%s"]}`, kv[0], ts, kv[1])
	}
	sb.WriteString(`]}}`)
	return sb.String()
}

func CountVector(v string) string {
	return fmt.Sprintf(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[%d,"%s"]}]}}`, time.Now().Unix(), v)
}

func Query(ids ...int64) ScrapeQuery {
	return ScrapeQuery{
		DeviceIDs:   ids,
		ModuleNames: []string{"if_mib"},
		WindowSec:   600,
		Since:       time.Now().Add(-time.Hour),
	}
}

func withResampleDelay0(t *testing.T) {
	t.Helper()
	old := step2ResampleDelay
	step2ResampleDelay = 0
	t.Cleanup(func() { step2ResampleDelay = old })
}

// ---- B.4：步二复采 ----

func TestStep2ResampleRecoversTransientZero(t *testing.T) {
	withResampleDelay0(t)
	vm := &VM{upFn: func(call int32) string {
		if call == 1 {
			return UpVector("7:0") // 首采瞬时失败
		}
		return UpVector("7:1") // 复采恢复
	}}
	srv := httptest.NewServer(vm.handler())
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	ok, susp, d := v.Step2(context.Background(), Query(7))
	if !ok || susp {
		t.Fatalf("复采恢复应通过，实得 ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "复采通过") {
		t.Fatalf("通过文案应含复采注记，实得 %s", d)
	}
	if vm.upCalls.Load() != 2 {
		t.Fatalf("应恰好查询两次（首采+复采），实得 %d", vm.upCalls.Load())
	}
}

func TestStep2ResampleStillFails(t *testing.T) {
	withResampleDelay0(t)
	vm := &VM{upFn: func(call int32) string { return UpVector("7:0") }}
	srv := httptest.NewServer(vm.handler())
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	ok, susp, d := v.Step2(context.Background(), Query(7))
	if ok || susp {
		t.Fatalf("复采仍败应判败，实得 ok=%v susp=%v", ok, susp)
	}
	if !strings.Contains(d, "复采已执行") {
		t.Fatalf("判败文案应含复采注记，实得 %s", d)
	}
	if vm.upCalls.Load() != 2 {
		t.Fatalf("应复采一次（共两次查询），实得 %d", vm.upCalls.Load())
	}
}

func TestStep2BadValueNoResample(t *testing.T) {
	withResampleDelay0(t)
	vm := &VM{upFn: func(call int32) string { return UpVector("7:2") }}
	srv := httptest.NewServer(vm.handler())
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	ok, susp, _ := v.Step2(context.Background(), Query(7))
	if ok || susp {
		t.Fatalf("形态异常应直接判败，实得 ok=%v susp=%v", ok, susp)
	}
	if vm.upCalls.Load() != 1 {
		t.Fatalf("形态异常不复采（应仅一次查询），实得 %d", vm.upCalls.Load())
	}
}

// ---- B.10：步二豁免 ----

func TestStep2ExemptDeviceDownPasses(t *testing.T) {
	withResampleDelay0(t)
	vm := &VM{upFn: func(call int32) string { return UpVector("7:1", "21:0") }}
	srv := httptest.NewServer(vm.handler())
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	q := Query(7, 21)
	q.ExemptDeviceIDs = []int64{21}
	ok, susp, d := v.Step2(context.Background(), q)
	if !ok || susp {
		t.Fatalf("登记豁免设备下线相应通过，实得 ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "设计下线豁免") {
		t.Fatalf("通过文案应含豁免注记，实得 %s", d)
	}
	// 未登记同形态=照旧判败（零容错不因豁免机制整体松动）
	ok2, susp2, _ := v.Step2(context.Background(), Query(7, 21))
	if ok2 || susp2 {
		t.Fatalf("未登记设备 up=0 应判败，实得 ok=%v susp=%v", ok2, susp2)
	}
}

func TestStep2ExemptBadValueStillFails(t *testing.T) {
	withResampleDelay0(t)
	vm := &VM{upFn: func(call int32) string { return UpVector("7:1", "21:2") }}
	srv := httptest.NewServer(vm.handler())
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	q := Query(7, 21)
	q.ExemptDeviceIDs = []int64{21}
	ok, susp, _ := v.Step2(context.Background(), q)
	if ok || susp {
		t.Fatalf("豁免设备的形态异常不豁免、应判败，实得 ok=%v susp=%v", ok, susp)
	}
}

// ---- B.10：步三样本面剔除 ----

func TestStep3ExemptDeviceExcludedFromCountFace(t *testing.T) {
	vm := &VM{countVal: CountVector("120")}
	srv := httptest.NewServer(vm.handler())
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	q := Query(7, 21)
	q.ExemptDeviceIDs = []int64{21}
	ok, susp, d := v.Step3(context.Background(), q)
	if !ok || susp {
		t.Fatalf("步三应通过，实得 ok=%v susp=%v d=%s", ok, susp, d)
	}
	qs, _ := vm.queries.Load().([]string)
	if len(qs) == 0 {
		t.Fatal("步三应发出计数查询")
	}
	for _, s := range qs {
		if strings.Contains(s, "21") {
			t.Fatalf("计数查询不应圈定豁免设备 21，实得 %s", s)
		}
		if !strings.Contains(s, "7") {
			t.Fatalf("计数查询应圈定设备 7，实得 %s", s)
		}
	}
	if !strings.Contains(d, "已剔除步三样本面") {
		t.Fatalf("通过文案应含剔除注记，实得 %s", d)
	}
}

func TestStep3AllExemptPassesWithoutQuery(t *testing.T) {
	vm := &VM{countVal: CountVector("0")}
	srv := httptest.NewServer(vm.handler())
	defer srv.Close()
	v := newVMEvidence(srv.URL)
	q := Query(21)
	q.ExemptDeviceIDs = []int64{21}
	ok, susp, d := v.Step3(context.Background(), q)
	if !ok || susp {
		t.Fatalf("判定面全豁免应通过带注记，实得 ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "全为设计下线登记设备") {
		t.Fatalf("文案应明示全豁免，实得 %s", d)
	}
	if vm.countCalls.Load() != 0 {
		t.Fatalf("全豁免不应发计数查询，实得 %d 次", vm.countCalls.Load())
	}
}

// ---- B.1+B.10 派生：attachVerdictDeviceFacts ----

func TestAttachVerdictDeviceFacts(t *testing.T) {
	db, err := repo.Open(filepath.Join(t.TempDir(), ".db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	actor := repo.AuditActor{Name: "-test"}
	idA, err := db.CreateDeviceWithAudit(repo.DeviceWriteParams{
		Name: "sim-flap", MgmtIP: "10.0.0.21", DeviceType: "switch", CollectTier: "access",
	}, actor)
	if err != nil {
		t.Fatal(err)
	}
	idB, err := db.CreateDeviceWithAudit(repo.DeviceWriteParams{
		Name: "sim-normal", MgmtIP: "10.0.0.7", DeviceType: "switch", CollectTier: "access",
	}, actor)
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	cyc := 600
	if _, err := db.UpdateDeviceWithAudit(idA, repo.DeviceWriteParams{
		OfflineByDesign: &yes, OfflineCycleSec: &cyc,
	}, actor); err != nil {
		t.Fatal(err)
	}
	e := &Engine{db: db}
	in := verifyInput{
		DeviceIDs:   []int64{idA, idB},
		ModuleNames: []string{"hr_storage", "lldp_neighbor"},
	}
	devModules := map[int64][]string{
		idA: {"hr_storage", "lldp_neighbor"},
		idB: {"hr_storage"},
	}
	e.attachVerdictDeviceFacts(&in, devModules)
	if len(in.ExemptDeviceIDs) != 1 || in.ExemptDeviceIDs[0] != idA {
		t.Fatalf("豁免集应恰为登记设备 %d，实得 %v", idA, in.ExemptDeviceIDs)
	}
	// hr_storage=health 300s（两台各一）+ lldp_neighbor=neighbor 600s（一台）→ max 600
	maxP := 0
	for _, p := range in.ModulePollSecs {
		if p > maxP {
			maxP = p
		}
	}
	if maxP != 600 {
		t.Fatalf("模块周期集最大值应为 600（neighbor 档），实得集 %v", in.ModulePollSecs)
	}
	if w := observationWindow(in.PollSecs, in.ModulePollSecs); w != 1200 {
		t.Fatalf("折算窗应为 1200s（最慢模块 600×2），实得 %d", w)
	}
	// 档案往返：登记字段经全列读回一致
	dev, err := db.GetDeviceByID(idA)
	if err != nil || dev == nil {
		t.Fatalf("读回登记设备失败: %v", err)
	}
	if !dev.OfflineByDesign || dev.OfflineCycleSec != 600 {
		t.Fatalf("登记字段读回不一致：%+v", dev)
	}
	devB, _ := db.GetDeviceByID(idB)
	if devB == nil || devB.OfflineByDesign {
		t.Fatalf("未登记设备不应带豁免标记：%+v", devB)
	}
}

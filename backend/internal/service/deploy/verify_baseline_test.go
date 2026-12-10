package deploy

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// dispatch F3 修复（真机 §24.4）单测：F3b asset 档移出步三判定面 + 步三查询面锚点
// （device_id 圈定受影响设备集/基线窗 offset 回拨——F3a 设备基线标定的查询形态）。

// recordingStubVM 按查询形态分体应答并逐请求留痕（表达式原文）：
// 生效后窗查询回 post 值；生效前基线窗查询（表达式含 offset）回 base 值。
type recordingStubVM struct {
	srv  *httptest.Server
	mu   sync.Mutex
	uris []string
}

func newRecordingStubVM(t *testing.T, post, base string) *recordingStubVM {
	t.Helper()
	vm := &recordingStubVM{}
	now := float64(time.Now().Unix())
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("query")
		vm.mu.Lock()
		vm.uris = append(vm.uris, q)
		vm.mu.Unlock()
		v := post
		if strings.Contains(q, "offset") {
			v = base
		}
		_, _ = w.Write([]byte(upVector(fmt.Sprintf(`{"metric":{},"value":[%v,%q]}`, now, v))))
	})
	vm.srv = httptest.NewServer(mux)
	t.Cleanup(vm.srv.Close)
	return vm
}

func (vm *recordingStubVM) queries() []string {
	vm.mu.Lock()
	defer vm.mu.Unlock()
	return append([]string(nil), vm.uris...)
}

// F3b：asset 档移出步三判定面——混合清单中 asset 档不发起任何查询（零查询留痕）且通过
// 文案显式注记（非静默跳过）；全 asset 清单判定面对象为空，无需 VM 在场（数据级无对象
// 可判，抓取链活性由步二 up=1 承担）。
func TestStep3AssetTierRemovedFromSurface(t *testing.T) {
	ctx := context.Background()
	// 形态一：全 asset 清单——VM 不可达也通过（无数据级证据面可查）
	ok, susp, d := newVMEvidence("http://127.0.0.1:1").Step3(ctx, ScrapeQuery{
		DeviceIDs: []int64{1}, ModuleNames: []string{"system_assets", "entity_assets"}, WindowSec: 120})
	if !ok || susp {
		t.Fatalf("全 asset 清单应通过（判定面对象为空——F3b），实得 ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "asset 档") || !strings.Contains(d, "不适用") {
		t.Fatalf("通过文案应显式注记 asset 档不适用（非静默跳过），实得 %s", d)
	}
	// 形态二：混合清单——轮询档照常判定（基线对账），asset 档零查询+点名注记
	vm := newRecordingStubVM(t, "51", "51")
	ok2, susp2, d2 := newVMEvidence(vm.srv.URL).Step3(ctx, ScrapeQuery{
		DeviceIDs: []int64{1}, ModuleNames: []string{"if_mib", "system_assets"},
		WindowSec: 120, ExpectedDelta: `{"if_mib":135}`, Since: time.Now().Add(-30 * time.Second)})
	if !ok2 || susp2 {
		t.Fatalf("混合清单应通过（if_mib 基线对账+system_assets 移出），实得 ok=%v susp=%v d=%s", ok2, susp2, d2)
	}
	for _, q := range vm.queries() {
		if strings.Contains(q, "system_assets") {
			t.Fatalf("asset 档模块不得发起步三查询（留痕 %v）", vm.queries())
		}
	}
	if !strings.Contains(d2, "system_assets") || !strings.Contains(d2, "移出") {
		t.Fatalf("通过文案应点名 asset 档移出注记，实得 %s", d2)
	}
	// 查询面锚点：轮询档查询带 device_id 圈定（受影响设备集——基线/实测同口径），
	// 后窗查询与基线查询（offset 回拨）各恰一次。
	postQ, baseQ := 0, 0
	for _, q := range vm.queries() {
		if !strings.Contains(q, `device_id=~"1"`) {
			t.Fatalf("步三查询应带 device_id 圈定受影响设备集（留痕 %s）", q)
		}
		if strings.Contains(q, "offset") {
			baseQ++
		} else {
			postQ++
		}
	}
	if postQ != 1 || baseQ != 1 {
		t.Fatalf("应恰一后窗查询+一基线查询（留痕 %v）", vm.queries())
	}
}

// F3b 判定面不缩口：登记表外模块名不豁免（仍入判定面——未知名照常发起查询与判定，
// 禁借道开假绿口子）。
func TestStep3UnknownModuleNotExempted(t *testing.T) {
	ctx := context.Background()
	vm := newRecordingStubVM(t, "7", "7")
	ok, susp, _ := newVMEvidence(vm.srv.URL).Step3(ctx, ScrapeQuery{
		DeviceIDs: []int64{1}, ModuleNames: []string{"not_in_registry"},
		WindowSec: 120, Since: time.Now().Add(-30 * time.Second)})
	if !ok || susp {
		t.Fatalf("登记表外模块应照常判定不豁免，实得 ok=%v susp=%v", ok, susp)
	}
	if len(vm.queries()) == 0 {
		t.Fatalf("登记表外模块应照常发起步三查询（判定面不缩口）")
	}
}

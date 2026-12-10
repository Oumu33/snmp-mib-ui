// verify_pushmode_test.go —— push 模式步二判据形态适配单测：
// push 链（categraf/telegraf remote write 直推）无 up{device_id} 序列——up 缺席=证据形态
// 不适用 → 如实挂起（非判败）；up=0/形态异常仍判败（真负证据）；pull 模式（PushMode=false）
// 缺席照旧判败（口径零变化）。
package deploy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func fmtInt64(v int64) string { return strconv.FormatInt(v, 10) }

func pushModeVMFake(upPresent bool, upValue string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			w.WriteHeader(http.StatusOK)
		case "/api/v1/query":
			if !upPresent {
				_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
				return
			}
			// 样本时刻=现在（D3：生效时刻窗下界——旧样本不算数）
			_, _ = w.Write([]byte(`{"status":"success","data":{"result":[{"metric":{"__name__":"up","device_id":"2"},"value":[` + fmtInt64(time.Now().Unix()) + `,"` + upValue + `"]}]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
}

// TestStep2PushModeUpAbsentSuspends push 模式：up 缺席 → 挂起（形态不适用），不判败。
func TestStep2PushModeUpAbsentSuspends(t *testing.T) {
	srv := pushModeVMFake(false, "")
	defer srv.Close()
	ok, susp, d := newVMEvidence(srv.URL).Step2(context.Background(), ScrapeQuery{
		DeviceIDs: []int64{2}, ModuleNames: []string{"m"}, PushMode: true, WindowSec: 300,
	})
	if ok || !susp {
		t.Fatalf("push 模式 up 缺席应挂起: ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "形态不适用") {
		t.Fatalf("挂起文案应显形态不适用: %s", d)
	}
}

// TestStep2PushModeUpZeroStillFails push 模式：up=0（真负证据）仍判败。
func TestStep2PushModeUpZeroStillFails(t *testing.T) {
	withResampleDelay0(t) // ：复采等待置 0（判定语义不变，只免真实 20s 等待）
	srv := pushModeVMFake(true, "0")
	defer srv.Close()
	ok, susp, d := newVMEvidence(srv.URL).Step2(context.Background(), ScrapeQuery{
		DeviceIDs: []int64{2}, ModuleNames: []string{"m"}, PushMode: true, WindowSec: 300,
	})
	if ok || susp {
		t.Fatalf("push 模式 up=0 应判败: ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "up=0") {
		t.Fatalf("判败文案应显 up=0: %s", d)
	}
}

// TestStep2PullModeUpAbsentStillFails pull 模式：up 缺席照旧判败（口径零变化）。
func TestStep2PullModeUpAbsentStillFails(t *testing.T) {
	withResampleDelay0(t) // ：复采等待置 0（判定语义不变，只免真实 20s 等待）
	srv := pushModeVMFake(false, "")
	defer srv.Close()
	ok, susp, d := newVMEvidence(srv.URL).Step2(context.Background(), ScrapeQuery{
		DeviceIDs: []int64{2}, ModuleNames: []string{"m"}, PushMode: false, WindowSec: 300,
	})
	if ok || susp {
		t.Fatalf("pull 模式 up 缺席应照旧判败: ok=%v susp=%v d=%s", ok, susp, d)
	}
	if !strings.Contains(d, "判败") {
		t.Fatalf("判败文案: %s", d)
	}
}

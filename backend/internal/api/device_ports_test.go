// device_ports_test.go —— 端口级视图 API 取值面锚点测试（R-19b 票外残留修复）：
// vmRangeDelta 采集面 VM 查询基址可配化（原 :220 整串硬编码 127.0.0.1:8428）——
// env 覆盖原样生效（尾斜杠容错）、未设落缺省本机共置口径、差分计算与 vmFlow 状态机不回归。
package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// stubVMQueryServer 罐装 VM query_range 应答桩（记录收到的 path/rawQuery 供断言基址真正参与请求）。
func stubVMQueryServer(t *testing.T, body string, got *struct{ path, rawQuery string }) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got != nil {
			got.path, got.rawQuery = r.URL.Path, r.URL.RawQuery
		}
		_, _ = w.Write([]byte(body))
	}))
}

const stubVMBody = `{"status":"success","data":{"result":[` +
	`{"metric":{"if_name":"eth0","device_id":"1"},"values":[[1000,"100"],[1002,"700"]]}]}}`

func TestVMQueryURLBaseURLConfigurable(t *testing.T) {
	// env 覆盖原样生效（尾斜杠容错——upstream envBase 同口径）
	t.Setenv(vmQueryBaseURLEnv, "http://192.0.2.9:8428/")
	u := vmQueryURL(`ifHCInOctets{device_id="1"}`, 100, 200)
	if !strings.HasPrefix(u, "http://192.0.2.9:8428/api/v1/query_range?") {
		t.Fatalf("环境变量覆盖应原样生效（尾斜杠容错），实得 %s", u)
	}
	if !strings.Contains(u, "query=ifHCInOctets%7Bdevice_id%3D%221%22%7D") ||
		!strings.Contains(u, "start=100") || !strings.Contains(u, "end=200") || !strings.Contains(u, "step=60") {
		t.Fatalf("查询串与 range 参数应在位，实得 %s", u)
	}
	// 未设环境变量=落缺省本机共置（R-19b 票外残留修复的缺省口径不变）
	t.Setenv(vmQueryBaseURLEnv, "")
	u2 := vmQueryURL(`ifHCInOctets{device_id="1"}`, 100, 200)
	if !strings.HasPrefix(u2, vmQueryBaseURLDefault+"/api/v1/query_range?") {
		t.Fatalf("未设环境变量应落缺省基址 %s，实得 %s", vmQueryBaseURLDefault, u2)
	}
}

func TestVMRangeDeltaConfigurableBaseAndDelta(t *testing.T) {
	got := &struct{ path, rawQuery string }{}
	ts := stubVMQueryServer(t, stubVMBody, got)
	defer ts.Close()
	t.Setenv(vmQueryBaseURLEnv, ts.URL)
	out, err := vmRangeDelta(context.Background(), `ifHCInOctets{device_id="1"}`)
	if err != nil {
		t.Fatalf("罐装应答应成功：err=%v", err)
	}
	if got.path != "/api/v1/query_range" {
		t.Fatalf("应打 query_range 端点，实得 %s", got.path)
	}
	if !strings.Contains(got.rawQuery, "start=") || !strings.Contains(got.rawQuery, "step=60") {
		t.Fatalf("range 参数应在位，实得 %s", got.rawQuery)
	}
	// 差分口径：单调序列 (700-100)/(1002-1000)=300 octets/s（×8 换算 bit/s 归前端）
	if v := out["eth0"]; v != 300 {
		t.Fatalf("差分速率应为 300 octets/s，实得 %v", v)
	}
}

func TestVMFlowStatusTransitions(t *testing.T) {
	name := "eth0"
	// vm_rate_ok：罐装两列应答 → 速率入行、状态 vm_rate_ok
	ts := stubVMQueryServer(t, stubVMBody, nil)
	defer ts.Close()
	t.Setenv(vmQueryBaseURLEnv, ts.URL)
	r := &portsResult{Rows: []portOutRow{{IfIndex: 1, IfName: &name}}}
	r.vmFlow(context.Background(), 1)
	if r.VMFlowStatus != "vm_rate_ok" {
		t.Fatalf("罐装有序列应 vm_rate_ok，实得 %s（notes=%v）", r.VMFlowStatus, r.Notes)
	}
	if r.Rows[0].VMRateInBPS == nil || *r.Rows[0].VMRateInBPS != 300 ||
		r.Rows[0].VMRateOutBPS == nil || *r.Rows[0].VMRateOutBPS != 300 {
		t.Fatalf("in/out 速率应各得 300 octets/s，实得 in=%v out=%v", r.Rows[0].VMRateInBPS, r.Rows[0].VMRateOutBPS)
	}
	// vm_unreachable：基址指向必拒端口 → 如实注记不冒充有数
	t.Setenv(vmQueryBaseURLEnv, "http://127.0.0.1:1")
	r2 := &portsResult{Rows: []portOutRow{{IfIndex: 1, IfName: &name}}}
	r2.vmFlow(context.Background(), 1)
	if r2.VMFlowStatus != "vm_unreachable" {
		t.Fatalf("不可达应 vm_unreachable，实得 %s", r2.VMFlowStatus)
	}
	noted := false
	for _, n := range r2.Notes {
		if strings.Contains(n, "采集面 VM 不可达") {
			noted = true
		}
	}
	if !noted {
		t.Fatalf("不可达应留过程注记（不吞证据），notes=%v", r2.Notes)
	}
	// no_series：VM 可达但无该设备序列 → 如实空值注记
	ts2 := stubVMQueryServer(t, `{"status":"success","data":{"result":[]}}`, nil)
	defer ts2.Close()
	t.Setenv(vmQueryBaseURLEnv, ts2.URL)
	r3 := &portsResult{Rows: []portOutRow{{IfIndex: 1, IfName: &name}}}
	r3.vmFlow(context.Background(), 1)
	if r3.VMFlowStatus != "no_series" {
		t.Fatalf("无序列应 no_series，实得 %s", r3.VMFlowStatus)
	}
}

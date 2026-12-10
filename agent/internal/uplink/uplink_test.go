// uplink_test.go —— 上报客户端单测：httptest 假平台钉死通用头/鉴权头/路径与响应解析。
package uplink

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegisterAndSend(t *testing.T) {
	var gotPath, gotAuth, gotID, gotSeq, gotMachine string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotID = r.Header.Get("X-Agent-Id")
		gotSeq = r.Header.Get("X-Agent-Seq")
		gotMachine = r.Header.Get("X-Agent-Machine-Id")
		gotBody, _ = io.ReadAll(r.Body)
		if r.URL.Path == "/api/agent/v1/register" {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"agent_id":9,"token":"tok-xyz","host_id":7,"server_time":123}`))
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"server_time":456,"acked_seq":3,"want_full_report":true}`))
	}))
	defer srv.Close()

	// 注册：无鉴权头、路径与载荷（host_facts=nil=不带，向后兼容口径）
	resp, err := Register(srv.URL, "one-time-code", Identity{
		Hostname: "h", MachineID: "mid", BootID: "boot", OS: "Rocky", Arch: "amd64", AgentVersion: "t",
	}, nil, 2*time.Second)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if resp.AgentID != 9 || resp.Token != "tok-xyz" || resp.HostID != 7 {
		t.Fatalf("register 回执: %+v", resp)
	}
	if gotPath != "/api/agent/v1/register" || gotAuth != "" {
		t.Fatalf("注册路径/头: %s auth=%q", gotPath, gotAuth)
	}
	if string(gotBody) == "" || !strings.Contains(string(gotBody), `"registration_code":"one-time-code"`) || !strings.Contains(string(gotBody), `"machine_id":"mid"`) {
		t.Fatalf("注册载荷: %s", gotBody)
	}

	// 三通道通用上报：头齐（agent_id/seq/sent_at/boot_id/machine_id + Bearer）
	c := New(srv.URL, 9, "tok-xyz", "boot", "mid", "t")
	out, err := c.Send("/api/agent/v1/heartbeat", 3, map[string]any{"proto_minor": 1})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if out.AckedSeq != 3 || !out.WantFullReport || out.ServerTime != 456 {
		t.Fatalf("回执解析: %+v", out)
	}
	if gotAuth != "Bearer tok-xyz" || gotID != "9" || gotSeq != "3" || gotMachine != "mid" {
		t.Fatalf("通用头: auth=%s id=%s seq=%s mid=%s", gotAuth, gotID, gotSeq, gotMachine)
	}
	if gotPath != "/api/agent/v1/heartbeat" || !strings.Contains(string(gotBody), `"proto_minor":1`) {
		t.Fatalf("路径/载荷: %s %s", gotPath, gotBody)
	}

	// 非 200 带错误体
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"agent_rebound"}`))
	}))
	defer srv2.Close()
	c2 := New(srv2.URL, 9, "tok", "b", "m", "t")
	if _, err := c2.Send("/api/agent/v1/events", 4, map[string]any{}); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("非 200 应报错含状态码, got %v", err)
	}
}

// TestSendParsesOrdersExtension WP-10 缺口 A-2（SPEC 11.7「响应体扩展」）：heartbeat/reports 响应的
// 执行面扩展位 {pending_orders, min_proto_required} 解析显形；本包只解析不消费——拉单触发归
// B-1 executor、min_proto_required 不许据此自改行为（SPEC 11.6）。旧平台响应（无两位）零值向后兼容。
func TestSendParsesOrdersExtension(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"server_time":1,"acked_seq":2,"want_full_report":false,"pending_orders":2,"min_proto_required":0}`))
	}))
	defer srv.Close()
	c := New(srv.URL, 9, "tok-a2", "boot", "mid", "t")
	out, err := c.Send("/api/agent/v1/heartbeat", 4, map[string]any{"proto_minor": 1})
	if err != nil {
		t.Fatalf("send: %v", err)
	}
	if out.PendingOrders != 2 || out.MinProtoRequired != 0 {
		t.Fatalf("A-2 扩展位解析: %+v", out)
	}

	// 旧平台/事件响应：两位缺席 → 零值（向后兼容）
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"server_time":5,"acked_seq":6}`))
	}))
	defer srv2.Close()
	c2 := New(srv2.URL, 9, "tok-a2", "boot", "mid", "t")
	out2, err := c2.Send("/api/agent/v1/reports", 5, map[string]any{"proto_minor": 1, "instances": []any{}})
	if err != nil {
		t.Fatalf("send2: %v", err)
	}
	if out2.PendingOrders != 0 || out2.MinProtoRequired != 0 || out2.AckedSeq != 6 {
		t.Fatalf("缺席扩展位应零值兼容: %+v", out2)
	}
}

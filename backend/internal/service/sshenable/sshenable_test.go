package sshenable

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"
)

// fakeDevice 录制式假设备 SSH 服务端：按脚本应答 CLI（模拟靶，验执行器推进/
// 品牌检测/报错停步；不冒充真机验证）。
type fakeDevice struct {
	banner   string
	prompt   string
	replies  map[string]string // 命令子串 → 回显
	received []string
}

func startFake(t *testing.T, fd *fakeDevice) (addr string, port int) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &gossh.ServerConfig{
		PasswordCallback: func(_ gossh.ConnMetadata, password []byte) (*gossh.Permissions, error) {
			if string(password) == "testpass123" {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go fd.serve(conn, cfg)
		}
	}()
	host, p, _ := net.SplitHostPort(ln.Addr().String())
	var pn int
	fmt.Sscanf(p, "%d", &pn)
	return host, pn
}

func (fd *fakeDevice) serve(nc net.Conn, cfg *gossh.ServerConfig) {
	sc, chans, reqs, err := gossh.NewServerConn(nc, cfg)
	if err != nil {
		return
	}
	defer sc.Close()
	go gossh.DiscardRequests(reqs)
	for chReq := range chans {
		if chReq.ChannelType() != "session" {
			_ = chReq.Reject(gossh.UnknownChannelType, "only session")
			continue
		}
		ch, reqs, err := chReq.Accept()
		if err != nil {
			continue
		}
		go func() {
			for r := range reqs {
				_ = r.Reply(r.Type == "pty-req" || r.Type == "shell", nil)
			}
		}()
		go fd.shell(ch)
	}
}

func (fd *fakeDevice) shell(ch gossh.Channel) {
	defer ch.Close()
	fmt.Fprintf(ch, "%s\r\n%s", fd.banner, fd.prompt)
	buf := make([]byte, 1)
	var line strings.Builder
	for {
		n, err := ch.Read(buf)
		if n == 0 || err != nil {
			return
		}
		c := buf[0]
		if c == '\n' || c == '\r' {
			cmd := strings.TrimSpace(line.String())
			line.Reset()
			fmt.Fprintf(ch, "\r\n")
			if cmd != "" {
				fd.received = append(fd.received, cmd)
				reply := ""
				for k, v := range fd.replies {
					if strings.Contains(cmd, k) {
						reply = v
						break
					}
				}
				if reply != "" {
					fmt.Fprintf(ch, "%s\r\n", reply)
				}
			}
			fmt.Fprint(ch, fd.prompt)
			continue
		}
		line.WriteByte(c)
		_, _ = ch.Write(buf[:1]) // 回显输入（真设备行为）
	}
}

func huaweiFake() *fakeDevice {
	return &fakeDevice{
		banner: "Welcome to HUAWEI device",
		prompt: "<HUAWEI>",
		replies: map[string]string{
			"display version":      "Huawei Versatile Routing Platform Software\r\nVRP (R) software, Version 8.180",
			"display snmp-agent":   "SNMP version running in the system: v2c\r\nCommunity name: public",
			"screen-length":        "",
			"system-view":          "Enter system view, return user view with Ctrl+Z.",
			"snmp-agent community": "Error: Wrong parameter found at '^' position.",
		},
	}
}

func TestDetectHuaweiFake(t *testing.T) {
	fd := huaweiFake()
	host, port := startFake(t, fd)
	res, err := Detect(DialTarget{Host: host, Port: port, User: "admin", Password: "testpass123"})
	if err != nil {
		t.Fatalf("detect: %v", err)
	}
	if res.Brand != "huawei" {
		t.Fatalf("brand=%q want huawei (raw=%q)", res.Brand, res.DetectRaw)
	}
	if res.Verified {
		t.Fatal("huawei 未真机验证，Verified 必须为 false（待生产校准）")
	}
	if res.SNMPEnabled == nil || !*res.SNMPEnabled {
		t.Fatalf("snmp_enabled=%v want true", res.SNMPEnabled)
	}
	if res.Fingerprint == "" {
		t.Fatal("fingerprint empty")
	}
}

func TestExecuteStopsOnDeviceError(t *testing.T) {
	fd := huaweiFake()
	host, port := startFake(t, fd)
	p := Params{Version: "v2c", Community: "mibui_ro"}
	plan, err := BuildPlan("huawei", p)
	if err != nil {
		t.Fatal(err)
	}
	res, err := Execute(DialTarget{Host: host, Port: port, User: "admin", Password: "testpass123"},
		"huawei", p, plan.Hash, 161)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if res.VerifyOK {
		t.Fatal("设备报错后不得标验证成功")
	}
	// system-view ok, sys-info version ok, community 报错停步 → 共 3 步
	if len(res.Steps) != 3 || res.Steps[2].OK {
		t.Fatalf("steps=%+v want 3 steps, last failed", res.Steps)
	}
}

func TestExecutePlanHashGuard(t *testing.T) {
	p := Params{Version: "v2c", Community: "mibui_ro"}
	_, err := Execute(DialTarget{Host: "127.0.0.1", Port: 1, User: "x", Password: "y"},
		"huawei", p, "deadbeef", 161)
	if err == nil || !strings.Contains(err.Error(), "哈希不一致") {
		t.Fatalf("want plan hash guard error, got %v", err)
	}
}

func TestParamsValidateInjection(t *testing.T) {
	bad := []Params{
		{Version: "v2c", Community: "public; rm -rf /"},
		{Version: "v2c", Community: "a b"},
		{Version: "v3", V3User: "u", V3AuthProto: "SHA", V3AuthPass: "short"},
		{Version: "v3", V3User: "u;quit"},
		{Version: "v2c", Community: "ok_ro", SysLocation: "x`reboot`"},
	}
	for i, p := range bad {
		if err := p.Validate(); err == nil {
			t.Fatalf("case %d should be rejected: %+v", i, p)
		}
	}
	good := Params{Version: "v3", V3User: "mibui", V3AuthProto: "SHA", V3AuthPass: "authpass123", V3PrivProto: "AES", V3PrivPass: "privpass123"}
	if err := good.Validate(); err != nil {
		t.Fatalf("good params rejected: %v", err)
	}
}

func TestAuthFailureClassified(t *testing.T) {
	fd := huaweiFake()
	host, port := startFake(t, fd)
	_, err := Detect(DialTarget{Host: host, Port: port, User: "admin", Password: "wrongpass"})
	if err == nil || !strings.Contains(err.Error(), "认证失败") {
		t.Fatalf("want auth failed, got %v", err)
	}
}

// TestPhase2BrandPlans 二期六品牌命令计划快照断言（无真机：只验命令生成与
// 待生产校准标记，不冒充真机验证）。
func TestPhase2BrandPlans(t *testing.T) {
	cases := map[string][]string{
		"juniper":  {"set snmp community mibui_ro authorization read-only", "commit and-quit"},
		"arista":   {"snmp-server community mibui_ro ro", "write memory"},
		"fortinet": {"config system snmp sysinfo", "set status enable", "set name mibui_ro"},
		"mikrotik": {"/snmp set enabled=yes", "/snmp community add name=mibui_ro read-access=yes"},
		"dell":     {"snmp-server community mibui_ro ro", "write memory"},
		"hp":       {"snmp-server community mibui_ro operator", "write memory"},
	}
	for brand, wants := range cases {
		plan, err := BuildPlan(brand, Params{Version: "v2c", Community: "mibui_ro"})
		if err != nil {
			t.Fatalf("%s plan: %v", brand, err)
		}
		if plan.Verified {
			t.Fatalf("%s 未真机验证，Verified 必须为 false", brand)
		}
		joined := strings.Join(plan.Commands, "\n")
		for _, w := range wants {
			if !strings.Contains(joined, w) {
				t.Fatalf("%s plan missing %q in:\n%s", brand, w, joined)
			}
		}
		// v3 计划同样可生成
		v3, err := BuildPlan(brand, Params{Version: "v3", V3User: "mibui",
			V3AuthProto: "SHA", V3AuthPass: "authpass123", V3PrivProto: "AES", V3PrivPass: "privpass123"})
		if err != nil || len(v3.Commands) == 0 {
			t.Fatalf("%s v3 plan: %v", brand, err)
		}
	}
	if got := len(Profiles()); got != 10 {
		t.Fatalf("profiles=%d want 10", got)
	}
}

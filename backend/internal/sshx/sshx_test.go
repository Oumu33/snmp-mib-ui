// sshx_test.go —— HostChannel 靶机集成用例（门禁 MIBUI_SSH_TESTBED=1；凭据经环境变量读入内存禁写死）。
// 靶机=本机 localhost（平台宿主兼任测试靶机，WP-04 批次口径）；专用部署账户见 PROGRESS WP-04 T6 登记。
package sshx

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testbedConfig(t *testing.T) DialConfig {
	t.Helper()
	if os.Getenv("MIBUI_SSH_TESTBED") != "1" {
		t.Skip("MIBUI_SSH_TESTBED!=1：SSH 靶机集成用例跳过（单元门禁）")
	}
	keyPath := os.Getenv("MIBUI_SSH_TESTBED_KEYFILE")
	if keyPath == "" {
		t.Fatal("MIBUI_SSH_TESTBED_KEYFILE 未设置（私钥路径；值不入档）")
	}
	pem, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("读私钥失败: %v", err)
	}
	host := os.Getenv("MIBUI_SSH_TESTBED_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	port := 22
	if p := os.Getenv("MIBUI_SSH_TESTBED_PORT"); p != "" {
		if _, err := fmt.Sscanf(p, "%d", &port); err != nil {
			t.Fatalf("端口非法: %v", err)
		}
	}
	user := os.Getenv("MIBUI_SSH_TESTBED_USER")
	if user == "" {
		t.Fatal("MIBUI_SSH_TESTBED_USER 未设置（专用部署账户）")
	}
	fp := os.Getenv("MIBUI_SSH_TESTBED_FINGERPRINT")
	if fp == "" {
		t.Fatal("MIBUI_SSH_TESTBED_FINGERPRINT 未设置（登记指纹；禁未验指纹连接）")
	}
	return DialConfig{Host: host, Port: port, User: user, PrivateKeyPEM: pem, HostKeyFingerprint: fp}
}

// TestTestbedProbeAndRun 探测 + 命令执行（超时/输出上限/退出码三类各一）。
func TestTestbedProbeAndRun(t *testing.T) {
	cfg := testbedConfig(t)
	p := NewPool()
	defer p.ShutdownAll()
	c, err := p.Get(cfg)
	if err != nil {
		t.Fatalf("建连失败: %v", err)
	}
	ctx := context.Background()
	if err := c.Probe(ctx); err != nil {
		t.Fatalf("Probe 失败: %v", err)
	}
	// echo 回执
	r, err := c.Run(ctx, "/bin/echo hello-channel", RunOpts{})
	if err != nil || r.ExitCode != 0 || strings.TrimSpace(r.Stdout) != "hello-channel" {
		t.Fatalf("echo 回执异常: r=%+v err=%v", r, err)
	}
	// 非零退出分类
	_, err = c.Run(ctx, "/bin/false", RunOpts{})
	if KindOf(err) != ErrKindExit {
		t.Fatalf("非零退出应分类 non_zero_exit，实得 %v（%v）", KindOf(err), err)
	}
	// 命令超时分类
	_, err = c.Run(ctx, "/bin/sleep 5", RunOpts{Timeout: 800 * time.Millisecond})
	if KindOf(err) != ErrKindTimeout {
		t.Fatalf("超时应分类 command_timeout，实得 %v", KindOf(err))
	}
	// 输出上限截断
	big := "/bin/sh -c 'i=0; while [ $i -lt 1000 ]; do echo 0123456789012345678901234567890123456789; i=$((i+1)); done'"
	r, err = c.Run(ctx, big, RunOpts{MaxOutputKB: 4})
	if err != nil {
		t.Fatalf("大输出执行失败: %v", err)
	}
	if !r.Truncated {
		t.Fatalf("40KB 输出在 4KB 上限下应标记截断（实得 %d 字节）", len(r.Stdout))
	}
	if len(r.Stdout) > 8*1024 {
		t.Fatalf("输出未收敛在上限附近: %d 字节", len(r.Stdout))
	}
}

// TestTestbedPutFileHashFetch 投递（临时文件+原子改名+权限）→ 远端哈希 → 拉取对账。
func TestTestbedPutFileHashFetch(t *testing.T) {
	cfg := testbedConfig(t)
	p := NewPool()
	defer p.ShutdownAll()
	c, err := p.Get(cfg)
	if err != nil {
		t.Fatalf("建连失败: %v", err)
	}
	ctx := context.Background()
	dir := t.TempDir() // 本机靶机：临时目录可由测试用户写
	base := filepath.Base(dir)
	remote := "/tmp/" + base + "-channeled.txt"
	content := []byte("line1: deploy-channel-content\nline2: 凭据材料若存在也禁入日志\n")
	if err := c.PutFile(ctx, remote, content, 0o600); err != nil {
		t.Fatalf("PutFile 失败: %v", err)
	}
	defer func() { _, _ = c.Run(ctx, "/bin/rm -f "+remote, RunOpts{}) }()

	// 权限实测（0600 判定依据）
	r, err := c.Run(ctx, "/usr/bin/stat -c %a "+remote, RunOpts{})
	if err != nil || r.ExitCode != 0 || strings.TrimSpace(r.Stdout) != "600" {
		t.Fatalf("落盘权限应 600，实得 %q err=%v", strings.TrimSpace(r.Stdout), err)
	}
	// 远端哈希对账
	hash, err := c.RemoteHash(ctx, remote)
	if err != nil {
		t.Fatalf("RemoteHash 失败: %v", err)
	}
	if len(hash) != 64 {
		t.Fatalf("sha256 形态异常: %q", hash)
	}
	// 拉取对账（内容一致）
	got, err := c.FetchFile(ctx, remote, 1024*1024)
	if err != nil || string(got) != string(content) {
		t.Fatalf("FetchFile 内容不一致: err=%v", err)
	}
	// 不存在的文件 → Exit 分类（检查点对账的「未落地」依据）
	if _, err := c.RemoteHash(ctx, remote+".absent"); err == nil || KindOf(err) != ErrKindExit {
		t.Fatalf("缺失文件应 non_zero_exit，实得 %v", KindOf(err))
	}
}

// TestTestbedFingerprint 指纹纪律：未登记禁连；错指纹立即断开（禁一键信任）。
func TestTestbedFingerprint(t *testing.T) {
	cfg := testbedConfig(t)
	p := NewPool()
	defer p.ShutdownAll()
	// 未登记指纹 → 拒绝连接（不出网）
	noFP := cfg
	noFP.HostKeyFingerprint = ""
	if _, err := p.Get(noFP); err == nil || KindOf(err) != ErrKindFingerprint {
		t.Fatalf("未登记指纹应拒绝（fingerprint_mismatch），实得 %v", err)
	}
	// 错指纹 → 立即断开
	badFP := cfg
	badFP.HostKeyFingerprint = "SHA256:AAAA0000AAAA0000AAAA0000AAAA0000AAAA0000AAA="
	if _, err := p.Get(badFP); err == nil || KindOf(err) != ErrKindFingerprint {
		t.Fatalf("错指纹应 fingerprint_mismatch，实得 %v", err)
	}
}

// TestSudoWhitelist 白名单闸（平台侧第一道；禁 ALL）。
func TestSudoWhitelist(t *testing.T) {
	wl := NewSudoWhitelist(
		SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"start", "mibui-*"}},
		SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"stop", "mibui-*"}},
	)
	if _, err := wl.Check("/usr/bin/systemctl start mibui-snmp-exporter.service"); err != nil {
		t.Fatalf("白名单内命令被误拒: %v", err)
	}
	if _, err := wl.Check("/usr/bin/systemctl reboot"); err == nil {
		t.Fatal("白名单外命令未被拒")
	}
	if _, err := wl.Check("/usr/bin/systemctl start other-unit.service"); err == nil {
		t.Fatal("通配前缀外的单元未被拒")
	}
	if _, err := wl.Check("/bin/rm -rf /"); err == nil {
		t.Fatal("危险命令未被拒")
	}
	relative := "/usr/bin/systemctl start mibui-x"
	if _, err := wl.Check(relative); err != nil {
		t.Fatalf("回归: %v", err)
	}
}

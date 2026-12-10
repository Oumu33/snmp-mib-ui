package dispatch

import (
	"strings"
	"testing"
)

// ：旗标试加载命令——候选逐字、监听/数据覆试加载位、引号行显形拒绝。
func TestFlagsTrialCommand(t *testing.T) {
	cmd, err := flagsTrialCommand("/opt/x/bin/vmstorage/component-binary", "/tmp/trial-9.flags",
		"# 注记\n-storageDataPath=/storage\n-httpListenAddr=:8482\n-retentionPeriod=33d\n", 19209)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"-retentionPeriod=33d", "-httpListenAddr=127.0.0.1:19209", "-storageDataPath=/tmp/trial-9.flags-data", "timeout 8"} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("命令缺 %s: %s", want, cmd)
		}
	}
	if strings.Contains(cmd, ":8482") || strings.Contains(cmd, "'-storageDataPath=/storage'") {
		t.Fatalf("生产值未被覆盖: %s", cmd)
	}
	if _, err := flagsArgsOf("-x='bad'\n"); err == nil {
		t.Fatal("含单引号应显形拒绝")
	}
	if _, err := flagsArgsOf("# 只有注释\n"); err == nil {
		t.Fatal("无旗标行应拒绝")
	}
}

// 写入指向部分旗标集（仅 -remoteWrite.url）：vmagent 试加载必须强制补齐
// httpListenAddr/tmpDataPath/promscrape.config 到试加载位（2026-12-04 实测：
// 缺省 :8429 与生产 vmagent 撞口 exit 255）。
func TestVMAgentPartialFlagsTrialCommand(t *testing.T) {
	cmd, err := flagsTrialCommandFor("/opt/x/bin/vmagent/component-binary", "/tmp/trial-5.flags",
		"# 写入指向\n-remoteWrite.url=http://127.0.0.1:8428/api/v1/write\n", 19205, "vmagent")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"-remoteWrite.url=http://127.0.0.1:8428/api/v1/write",
		"-httpListenAddr=127.0.0.1:19205",
		"-remoteWrite.tmpDataPath=/tmp/trial-5.flags-rwdata",
		"-promscrape.config=/tmp/trial-5.flags-scrape.yml",
	} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("命令缺 %s: %s", want, cmd)
		}
	}
	// 非 vmagent 组件不强加 vmagent 旗标
	cmd2, err := flagsTrialCommandFor("/opt/x/bin/vmstorage/component-binary", "/tmp/trial-5.flags",
		"-storageDataPath=/s\n", 19205, "vmstorage")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(cmd2, "promscrape") || strings.Contains(cmd2, "remoteWrite") {
		t.Fatalf("非 vmagent 不应带 vmagent 旗标: %s", cmd2)
	}
	if got := componentKeyOfBin("/opt/x/bin/vmagent/component-binary"); got != "vmagent" {
		t.Fatalf("componentKeyOfBin: %s", got)
	}
}

package deploy

import (
	"context"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/sshx"
)

// TestReaderGIDWhitelist 白名单装配：模板登记的 GID（999）+ 部署根 etc/ 前缀放行，
// 其余组/路径/权限形态一律拒绝（平台侧第一道闸）。
func TestReaderGIDWhitelist(t *testing.T) {
	wl := readerGIDWhitelist(DefaultWhitelist(), "/opt/mibui-testbed")
	pass := []string{
		"/usr/bin/chgrp 999 /opt/mibui-testbed/etc/telegraf/telegraf.conf",
		"/usr/bin/chmod 0640 /opt/mibui-testbed/etc/telegraf/telegraf.conf",
		"/usr/bin/chmod 0640 /opt/mibui-testbed/etc/categraf/input.snmp/snmp.toml",
	}
	for _, cmd := range pass {
		if _, err := wl.Check(cmd); err != nil {
			t.Fatalf("应放行 %q: %v", cmd, err)
		}
	}
	reject := []string{
		"/usr/bin/chgrp 0 /opt/mibui-testbed/etc/telegraf/telegraf.conf",    // 未登记的组
		"/usr/bin/chgrp 999 /etc/passwd",                                    // 部署根外路径
		"/usr/bin/chgrp 999 /opt/mibui-testbed/data/telegraf/telegraf.conf", // etc/ 前缀外
		"/usr/bin/chmod 0777 /opt/mibui-testbed/etc/telegraf/telegraf.conf", // 只许 0640
		"/usr/bin/chmod 0640 /opt/mibui-testbed/etc/a.conf /etc/passwd",     // 多路径（参数超限）
		// 注：缺路径的 "/usr/bin/chgrp 999" 在 Check 的前缀语义下放行（与 systemctl
		// daemon-reload 裸形态同口径），由目标机 sudoers 全参数匹配作第二道闸拦下；
		// 平台自身只从 applyConfigReaderGID 发全参数形态。
	}
	for _, cmd := range reject {
		if _, err := wl.Check(cmd); err == nil {
			t.Fatalf("应拒绝 %q", cmd)
		}
	}
}

// gidRecordingChannel 记录 Run 命令的 fake 通道（applyConfigReaderGID 行为测试用；与 dispatch_exec_test 的 recordingChannel 区分）。
type gidRecordingChannel struct {
	runs     []string
	exitCode int
}

func (c *gidRecordingChannel) Probe(ctx context.Context) error { return nil }
func (c *gidRecordingChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	if opts.Sudo {
		c.runs = append(c.runs, "sudo "+cmd)
	} else {
		c.runs = append(c.runs, cmd)
	}
	return &sshx.RunResult{ExitCode: c.exitCode}, nil
}
func (c *gidRecordingChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	return nil
}
func (c *gidRecordingChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}
func (c *gidRecordingChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return "", nil
}
func (c *gidRecordingChannel) Close() error { return nil }

// TestApplyConfigReaderGID 适配行为：telegraf+0600 才发两条 sudo 命令；0644 与
// 未声明 GID 的组件零动作；远端非零退出显形报错。
func TestApplyConfigReaderGID(t *testing.T) {
	e := &Engine{wl: readerGIDWhitelist(DefaultWhitelist(), "/opt/mibui-testbed")}
	const p = "/opt/mibui-testbed/etc/telegraf/telegraf.conf"

	ch := &gidRecordingChannel{}
	detail, err := e.applyConfigReaderGID(context.Background(), ch, "telegraf", p, 0o600)
	if err != nil {
		t.Fatalf("telegraf+0600 应适配成功: %v", err)
	}
	if detail == nil || detail["reader_gid"] != 999 {
		t.Fatalf("detail 应含 reader_gid=999: %v", detail)
	}
	if len(ch.runs) != 2 || !strings.Contains(ch.runs[0], "/usr/bin/chgrp 999 "+p) || !strings.Contains(ch.runs[1], "/usr/bin/chmod 0640 "+p) {
		t.Fatalf("应依次 chgrp+chmod: %v", ch.runs)
	}

	ch2 := &gidRecordingChannel{}
	detail, err = e.applyConfigReaderGID(context.Background(), ch2, "telegraf", p, 0o644)
	if err != nil || detail != nil || len(ch2.runs) != 0 {
		t.Fatalf("0644 本就可读、应零动作: detail=%v err=%v runs=%v", detail, err, ch2.runs)
	}

	ch3 := &gidRecordingChannel{}
	detail, err = e.applyConfigReaderGID(context.Background(), ch3, "vmagent", "/opt/mibui-testbed/etc/vmagent/prometheus.yml", 0o600)
	if err != nil || detail != nil || len(ch3.runs) != 0 {
		t.Fatalf("未声明 GID 的组件应零动作: detail=%v err=%v runs=%v", detail, err, ch3.runs)
	}

	ch4 := &gidRecordingChannel{exitCode: 1}
	if _, err = e.applyConfigReaderGID(context.Background(), ch4, "telegraf", p, 0o600); err == nil {
		t.Fatal("远端非零退出应显形报错")
	}
}

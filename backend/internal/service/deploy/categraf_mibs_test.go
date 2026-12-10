package deploy

// categraf_mibs_test.go —— 缺陷 36 回归：categraf 标准 MIB 集供给。
// 资产完整性（关键模块在队、内容为真 MIB 文本）＋投递面（ensureCategrafMIBs
// 逐件落盘到 <deploy_root>/etc/categraf/mibs、件数与资产一致）＋挂载串口径。

import (
	"context"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/sshx"
)

type mibRecordChannel struct {
	puts map[string][]byte
}

func (c *mibRecordChannel) Probe(ctx context.Context) error { return nil }
func (c *mibRecordChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	return &sshx.RunResult{ExitCode: 0}, nil
}
func (c *mibRecordChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	if c.puts == nil {
		c.puts = map[string][]byte{}
	}
	c.puts[remotePath] = append([]byte(nil), content...)
	return nil
}
func (c *mibRecordChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return c.puts[remotePath], nil
}
func (c *mibRecordChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return "", nil
}
func (c *mibRecordChannel) Close() error { return nil }

func TestStandardSNMPMIBSetComplete(t *testing.T) {
	files, err := StandardSNMPMIBFiles()
	if err != nil {
		t.Fatalf("读内嵌 MIB 集: %v", err)
	}
	if len(files) < 60 {
		t.Fatalf("标准 MIB 集应 ≥60 件，实得 %d", len(files))
	}
	for _, must := range []string{"IF-MIB.txt", "SNMPv2-SMI.txt", "SNMPv2-TC.txt", "SNMPv2-CONF.txt",
		"SNMPv2-MIB.txt", "IANAifType-MIB.txt", "HOST-RESOURCES-MIB.txt", "IP-MIB.txt"} {
		b, ok := files[must]
		if !ok || len(b) == 0 {
			t.Fatalf("关键 MIB 缺失或为空: %s", must)
		}
	}
	if !strings.Contains(string(files["IF-MIB.txt"]), "IF-MIB DEFINITIONS") {
		t.Fatalf("IF-MIB.txt 内容不是 IF-MIB 原文")
	}
}

func TestEnsureCategrafMIBsDeliversSet(t *testing.T) {
	e := &Engine{}
	e.cfg.DeployRoot = "/opt/mibui-testbed"
	ch := &mibRecordChannel{}
	n, err := e.ensureCategrafMIBs(context.Background(), ch)
	if err != nil {
		t.Fatalf("供给失败: %v", err)
	}
	files, _ := StandardSNMPMIBFiles()
	if n != len(files) || len(ch.puts) != len(files) {
		t.Fatalf("落盘件数应与资产一致：n=%d puts=%d assets=%d", n, len(ch.puts), len(files))
	}
	for name := range files {
		p := "/opt/mibui-testbed/etc/categraf/mibs/" + name
		if _, ok := ch.puts[p]; !ok {
			t.Fatalf("未落盘: %s", p)
		}
	}
}

func TestCategrafMIBMountShape(t *testing.T) {
	if got := categrafMIBMount("/opt/mibui-testbed"); got != "/opt/mibui-testbed/etc/categraf/mibs:/root/.snmp/mibs:ro" {
		t.Fatalf("挂载串口径不符: %s", got)
	}
	if got := CategrafMIBHostDir("/opt/x"); got != "/opt/x/etc/categraf/mibs" {
		t.Fatalf("主机目录口径不符: %s", got)
	}
}

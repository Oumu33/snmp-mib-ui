package deploy

import (
	"strings"
	"testing"
)

// ：旗标解析与 compose command 节点级改写（纯函数面）。
func TestFlagsParseAndComposeSwap(t *testing.T) {
	args := parseFlagsArgs("# 注释行\n-httpListenAddr=:8400\n\n  -storageDataPath=/storage  \n-retentionPeriod=7d\n")
	if len(args) != 3 || args[0] != "-httpListenAddr=:8400" || args[1] != "-storageDataPath=/storage" {
		t.Fatalf("旗标解析不符: %v", args)
	}
	compose := "name: mibui-vmstorage\nservices:\n  vmstorage:\n    image: victoriametrics/vmstorage@sha256:abc\n    container_name: mibui-vmstorage\n    command: \"-httpListenAddr=:8400\"\n    ports:\n      - \"8400:8400\"\n  other:\n    image: x/y@sha256:def\n    command: \"-keep\"\n"
	out, err := composeCommandSwap([]byte(compose), "vmstorage", args)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, "-retentionPeriod=7d") || !strings.Contains(s, "-storageDataPath=/storage") {
		t.Fatalf("新旗标未进 compose:\n%s", s)
	}
	if !strings.Contains(s, "image: victoriametrics/vmstorage@sha256:abc") || !strings.Contains(s, "\"8400:8400\"") {
		t.Fatalf("非 command 段被动:\n%s", s)
	}
	if !strings.Contains(s, "-keep") {
		t.Fatalf("其他服务被动:\n%s", s)
	}
	if _, err := composeCommandSwap([]byte(compose), "nosuch", args); err == nil {
		t.Fatal("不存在的服务应显形报错")
	}
	// 无 command 的服务应追加
	out2, err := composeCommandSwap([]byte("services:\n  vmselect:\n    image: x/y@sha256:1\n"), "vmselect", args)
	if err != nil || !strings.Contains(string(out2), "command:") {
		t.Fatalf("追加 command 失败: %v\n%s", err, out2)
	}
}

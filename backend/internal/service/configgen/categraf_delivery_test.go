// categraf_delivery_test.go —— categraf 送达共享件单测（，2026-11-29）：
// 路径派生（登记路径两种拼法归一、主机/容器路径、目录挂载串）与锚读取。
package configgen

import (
	"encoding/json"
	"testing"
)

func TestCategrafPluginRelOf(t *testing.T) {
	cases := map[string]string{
		"conf/input.snmp/snmp.toml":  "input.snmp/snmp.toml", // 0006 登记口径（conf 前缀）
		"input.snmp/snmp.toml":       "input.snmp/snmp.toml", // 无前缀拼法归一
		"conf/input.snmp/snmp.toml/": "input.snmp/snmp.toml", // 尾斜杠归一（path.Clean）
		"conf/":                      "",                     // 纯前缀=异常形态如实空（调用方拒）
	}
	for in, want := range cases {
		if got := CategrafPluginRelOf(in); got != want {
			t.Fatalf("RelOf(%q)=%q want %q", in, got, want)
		}
	}
}

func TestCategrafPluginHostPath(t *testing.T) {
	got := CategrafPluginHostPath("/opt/mibui-testbed", "conf/input.snmp/snmp.toml")
	if got != "/opt/mibui-testbed/etc/categraf/input.snmp/snmp.toml" {
		t.Fatalf("主机侧落盘路径: %s", got)
	}
	if got := CategrafPluginHostPath("/opt/mibui-testbed", ""); got != "" {
		t.Fatalf("空登记路径应空: %s", got)
	}
}

func TestCategrafPluginContainerPath(t *testing.T) {
	got := CategrafPluginContainerPath("conf/input.snmp/snmp.toml")
	if got != "/etc/categraf/conf/input.snmp/snmp.toml" {
		t.Fatalf("容器侧加载路径: %s", got)
	}
}

func TestCategrafPluginContainerDir(t *testing.T) {
	//  回归钉：挂载目录必须是容器文件路径的父目录，不许带文件名一段。
	if got := CategrafPluginContainerDir("conf/input.snmp/snmp.toml"); got != "/etc/categraf/conf/input.snmp" {
		t.Fatalf("挂载目录派生: %s", got)
	}
	if got := CategrafPluginContainerDir(""); got != "" {
		t.Fatalf("空登记路径应空: %s", got)
	}
}

func TestCategrafPluginMountDirVolume(t *testing.T) {
	got := CategrafPluginMountDirVolume("/opt/mibui-testbed/etc/categraf/input.snmp/snmp.toml", "conf/input.snmp/snmp.toml")
	if got != "/opt/mibui-testbed/etc/categraf/input.snmp:/etc/categraf/conf/input.snmp:ro" {
		t.Fatalf("目录挂载串: %s", got)
	}
	if got := CategrafPluginMountDirVolume("", "conf/input.snmp/snmp.toml"); got != "" {
		t.Fatalf("空主机路径应空: %s", got)
	}
}

func TestVersionAnchorInstanceID(t *testing.T) {
	if got := VersionAnchorInstanceID(json.RawMessage(`{"anchor_instance_id":51}`)); got != 51 {
		t.Fatalf("锚读取: %d", got)
	}
	if got := VersionAnchorInstanceID(json.RawMessage(`{}`)); got != 0 {
		t.Fatalf("无锚=0: %d", got)
	}
	if got := VersionAnchorInstanceID(nil); got != 0 {
		t.Fatalf("空=0: %d", got)
	}
	if got := VersionAnchorInstanceID(json.RawMessage(`not-json`)); got != 0 {
		t.Fatalf("不可解析=0: %d", got)
	}
}

func TestVersionCategrafAttribution(t *testing.T) {
	anchor, cred := VersionCategrafAttribution(json.RawMessage(`{"anchor_instance_id":51,"credential_bearing":true}`))
	if anchor != 51 || !cred {
		t.Fatalf("归属面读取: %d %v", anchor, cred)
	}
	a2, c2 := VersionCategrafAttribution(nil)
	if a2 != 0 || c2 {
		t.Fatalf("空=零值: %d %v", a2, c2)
	}
}

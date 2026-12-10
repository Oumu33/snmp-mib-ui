package deploy

// snmp_merge_test.go —— snmp.yml 并集合并（缺口①活验跟进修3）：单设备版本落地
// 不得丢掉他设备的 auth/module 定义（订单 580：public_v2 被盖掉致 up=0）。

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const snmpExisting = `auths:
  cred_20:
    version: 2
    community: cred://20
modules:
  if_mib:
    walk:
      - 1.3.6.1.2.1.2.2
  entity_health:
    walk:
      - 1.3.6.1.2.1.25.3.3
`

const snmpGenerated = `auths:
  public_v2:
    version: 2
    community: public
  cred_20:
    version: 2
    community: cred://20
modules:
  if_mib:
    walk:
      - 1.3.6.1.2.1.2.2
      - 1.3.6.1.2.1.31.1.1
  system_poll:
    walk:
      - 1.3.6.1.2.1.1
`

func snmpKeys(t *testing.T, content, section string) map[string]bool {
	t.Helper()
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatal(err)
	}
	root := doc.Content[0]
	sec := yamlMapValue(root, section)
	if sec == nil {
		return map[string]bool{}
	}
	out := map[string]bool{}
	for i := 0; i+1 < len(sec.Content); i += 2 {
		out[sec.Content[i].Value] = true
	}
	return out
}

func TestMergeSnmpYmlUnionsAuthsAndModules(t *testing.T) {
	out, err := mergeSnmpYml(snmpExisting, snmpGenerated)
	if err != nil {
		t.Fatal(err)
	}
	auths := snmpKeys(t, out, "auths")
	if !auths["cred_20"] || !auths["public_v2"] {
		t.Fatalf("auths 须取并集（cred_20＋public_v2），实得 %v", auths)
	}
	mods := snmpKeys(t, out, "modules")
	for _, m := range []string{"if_mib", "entity_health", "system_poll"} {
		if !mods[m] {
			t.Fatalf("modules 须取并集，缺 %s（实得 %v）", m, mods)
		}
	}
	// 同名 module 以生成为准（if_mib 多一条 walk）。
	if !strings.Contains(out, "1.3.6.1.2.1.31.1.1") {
		t.Fatal("同名 module 须以生成内容覆盖")
	}
}

func TestMergeSnmpYmlKeepsOtherTopLevelKeys(t *testing.T) {
	ex := "version: 2\n" + snmpExisting
	out, err := mergeSnmpYml(ex, snmpGenerated)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "version: 2") {
		t.Fatal("其他顶层键须沿用现场文件")
	}
}

func TestMergeSnmpYmlRejectsGarbage(t *testing.T) {
	if _, err := mergeSnmpYml(":\n  - [", snmpGenerated); err == nil {
		t.Fatal("现场文件解不出 YAML 时须拒绝合并、不许整份覆盖兜底")
	}
	if _, err := mergeSnmpYml(snmpExisting, ":\n  - ["); err == nil {
		t.Fatal("生成内容解不出 YAML 时须拒绝合并")
	}
}

func TestMergeSnmpYmlEmptyExistingUsesGenerated(t *testing.T) {
	out, err := mergeSnmpYml("", snmpGenerated)
	if err != nil || out != snmpGenerated {
		t.Fatalf("现场无文件时直接用生成内容，err=%v", err)
	}
}

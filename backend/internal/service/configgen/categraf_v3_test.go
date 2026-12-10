// categraf_v3_test.go —— categraf v3 参数面产出回归（2026-11-09 v3 空壳修复；ZV2 线）：
// 键名与枚举按 categraf v0.5.19 模块源钉死（inputs/snmp/snmp.go ClientConfig toml 标签 +
// inputs/snmp/wrapper.go 消费语义），口令只落 cred:// 槽位引用（定版点 7，明文禁入产物）。
// 下发面锁闸（v3_pending_blocked）不随生成面修复解锁——本文件只验生成面。
package configgen

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// v3 设备计划夹具（authPriv；auth/priv 口令槽位引用、SHA-256/AES-128 平台枚举带连字符）。
func v3PlanFixture(securityLevel string) *DevicePlan {
	dev := &model.Device{ID: 7, Name: "v3-switch", MgmtIP: "192.168.10.9", DeviceType: "switch",
		SnmpVersion: strPtr("v3"), DataMode: model.DataModePush, CollectTier: model.CollectTierAccess,
		Port: 161, CollectorInstanceID: int64Ptr(6), Status: model.InstanceUnknown}
	auth := &AuthPlan{Name: "cred_2", CredentialID: 2, Version: "v3", Username: "monitoring",
		SecurityLevel: securityLevel, AuthProtocol: "SHA-256", AuthPassRef: "cred://2#auth",
		PrivProtocol: "AES-128", PrivPassRef: "cred://2#priv", Context: "", V3Status: model.V3StatusPending}
	return goldenPlan(dev, auth)
}

// TestCategrafV3AuthPrivParamsEmitted authPriv 组合：七参数组全落（键名按 v0.5.19 官方记法）、
// 口令只落 cred:// 槽位引用、平台带连字符枚举映射到 wrapper 接受值、pending 标红行保持。
func TestCategrafV3AuthPrivParamsEmitted(t *testing.T) {
	content, _, err := new(Service).assembleCategraf([]*DevicePlan{v3PlanFixture("authPriv")})
	if err != nil {
		t.Fatalf("v3 authPriv 装配: %v", err)
	}
	for _, want := range []string{
		"version = 3",
		"sec_name = \"monitoring\"",
		"sec_level = \"authPriv\"",
		"auth_protocol = \"SHA256\"", // 平台 SHA-256 → wrapper.go:123 接受值
		"auth_password = \"cred://2#auth\"",
		"priv_protocol = \"AES\"", // 平台 AES-128 → gosnmp.AES（wrapper.go:136-137）
		"priv_password = \"cred://2#priv\"",
		"# [待验证标红] 无 v3 实测登记",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("v3 产物缺参数行 %q\n%s", want, content)
		}
	}
	if strings.Contains(content, "context_name") {
		t.Fatalf("context 为空不应落 context_name 行\n%s", content)
	}
	for _, banned := range []string{"authpass", "privpass", "plaintext", "SHA-256\"", "AES-128\""} {
		if strings.Contains(content, banned) {
			t.Fatalf("v3 产物不得出现 %q（平台枚举须映射/明文禁入）\n%s", banned, content)
		}
	}
	if err := ValidateArtifactParse(model.GenEngineCategraf, content); err != nil {
		t.Fatalf("v3 产物应过回读解析闸: %v\n%s", err, content)
	}
}

// TestCategrafV3AuthNoPrivParams authNoPriv 组合：auth 组落、priv 组不落。
func TestCategrafV3AuthNoPrivParams(t *testing.T) {
	content, _, err := new(Service).assembleCategraf([]*DevicePlan{v3PlanFixture("authNoPriv")})
	if err != nil {
		t.Fatalf("v3 authNoPriv 装配: %v", err)
	}
	for _, want := range []string{"sec_level = \"authNoPriv\"", "auth_password = \"cred://2#auth\""} {
		if !strings.Contains(content, want) {
			t.Fatalf("authNoPriv 产物缺 %q\n%s", want, content)
		}
	}
	for _, banned := range []string{"priv_protocol", "priv_password"} {
		if strings.Contains(content, banned) {
			t.Fatalf("authNoPriv 不应落 %q（wrapper.go 语义：仅 authPriv 消费 priv 槽）\n%s", banned, content)
		}
	}
}

// TestCategrafV3ContextNameEmitted context 非空落 context_name（官方键名 wrapper.go:95 gs.ContextName 消费）。
func TestCategrafV3ContextNameEmitted(t *testing.T) {
	dp := v3PlanFixture("authPriv")
	dp.Auth.Context = "linksys"
	content, _, err := new(Service).assembleCategraf([]*DevicePlan{dp})
	if err != nil {
		t.Fatalf("v3 context 装配: %v", err)
	}
	if !strings.Contains(content, "context_name = \"linksys\"") {
		t.Fatalf("context 非空应落 context_name 行\n%s", content)
	}
}

// TestCategrafV3NoProtoWhenNoAuthNoPriv noAuthNoPriv 组合：仅 sec_name/sec_level，auth/priv 组全不落。
func TestCategrafV3NoProtoWhenNoAuthNoPriv(t *testing.T) {
	content, _, err := new(Service).assembleCategraf([]*DevicePlan{v3PlanFixture("noAuthNoPriv")})
	if err != nil {
		t.Fatalf("v3 noAuthNoPriv 装配: %v", err)
	}
	for _, want := range []string{"sec_name = \"monitoring\"", "sec_level = \"noAuthNoPriv\""} {
		if !strings.Contains(content, want) {
			t.Fatalf("noAuthNoPriv 产物缺 %q\n%s", want, content)
		}
	}
	for _, banned := range []string{"auth_protocol", "auth_password", "priv_protocol", "priv_password"} {
		if strings.Contains(content, banned) {
			t.Fatalf("noAuthNoPriv 不应落 %q\n%s", banned, content)
		}
	}
}

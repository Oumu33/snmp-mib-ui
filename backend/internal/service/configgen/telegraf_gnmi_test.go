// telegraf_gnmi_test.go —— ZV392 包件三缺口1 单测：inputs.gnmi 装配/载体分派/解析闸。
package configgen

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// gnmiPlan 金样计划＋gNMI 档案（订阅 2 条：sample 60s ＋ on_change 无周期；地址无端口→生成层补 9339）。
func gnmiPlan(dev *model.Device, auth *AuthPlan) *DevicePlan {
	dp := goldenPlan(dev, auth)
	dp.Gnmi = &repo.DeviceGnmiProfile{
		Address:  "10.9.9.9",
		Encoding: "json_ietf",
		Subscriptions: []repo.DeviceGnmiSubscription{
			{Name: "interfaces", Path: "/interfaces/interface/state/counters", SubscriptionMode: "sample", SampleIntervalSec: 60},
			{Name: "bgp", Path: "/network-instances/network-instance/protocol/bgp/neighbors/neighbor/state", SubscriptionMode: "on_change"},
		},
	}
	return dp
}

// TestTelegrafGnmiAssembleOnGnmiCarrier telegraf-gnmi 载体装配：段要素齐全（地址补缺省口、
// encoding、redial、订阅三要素）、pull 输出段 :9274 完整、回读闸过、pull 模式无 tags 段。
func TestTelegrafGnmiAssembleOnGnmiCarrier(t *testing.T) {
	svc, _ := compJobsSvc(t)
	gnTarget, err := svc.telegrafCarrierTarget(5) // host1 telegraf-gnmi 实例
	if err != nil {
		t.Fatalf("telegraf-gnmi 载体: %v", err)
	}
	plan := gnmiPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())
	content, _, err := svc.assembleTelegraf([]*DevicePlan{plan}, gnTarget)
	if err != nil {
		t.Fatalf("telegraf-gnmi 载体装配失败: %v", err)
	}
	for _, want := range []string{
		"[[inputs.gnmi]]",
		`addresses = ["10.9.9.9:9339"]`, // 无端口补官方缺省
		`encoding = "json_ietf"` + "\n",
		`redial = "10s"`,
		"[[inputs.gnmi.subscription]]",
		`name = "interfaces"`,
		`path = "/interfaces/interface/state/counters"`,
		`subscription_mode = "sample"`,
		`sample_interval = "60s"`,
		`name = "bgp"`,
		`subscription_mode = "on_change"`,
		"[[outputs.prometheus_client]]", // pull 输出段仍完整
		`listen = ":9274"`,
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("产物缺 gNMI 要素 %q\n%s", want, content)
		}
	}
	if err := ValidateArtifactParse(model.GenEngineTelegraf, content); err != nil {
		t.Fatalf("gNMI 产物应过回读闸: %v", err)
	}
	if strings.Contains(content, "[inputs.gnmi.tags]") {
		t.Fatalf("pull 模式不应出 [inputs.gnmi.tags]\n%s", content)
	}
}

// TestTelegrafGnmiCarrierMismatchRejected 配订阅设备撞 telegraf（非 gnmi）载体：装配层拦截
// （gnmi_carrier_mismatch），禁静默丢弃。
func TestTelegrafGnmiCarrierMismatchRejected(t *testing.T) {
	svc, _ := compJobsSvc(t)
	tgTarget, err := svc.telegrafCarrierTarget(4) // host1 telegraf 实例
	if err != nil {
		t.Fatalf("telegraf 载体: %v", err)
	}
	plan := gnmiPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())
	_, _, err = svc.assembleTelegraf([]*DevicePlan{plan}, tgTarget)
	if err == nil {
		t.Fatalf("配订阅设备撞 telegraf 载体应拦截（禁静默丢弃）")
	}
	ve, ok := err.(*ValidationError)
	if !ok || ve.Code != "gnmi_carrier_mismatch" {
		t.Fatalf("应 gnmi_carrier_mismatch，实得 %v", err)
	}
}

// TestTelegrafGnmiPushTagsAndZeroProfile 无订阅设备=零新增文本；push 模式出 tags 段（与 snmp tags 同机制）。
func TestTelegrafGnmiPushTagsAndZeroProfile(t *testing.T) {
	svc, _ := compJobsSvc(t)
	gnTarget, err := svc.telegrafCarrierTarget(5)
	if err != nil {
		t.Fatalf("telegraf-gnmi 载体: %v", err)
	}
	// push 模式：tags 段出 device_id；输出段为 outputs.http（push 型）
	plan := gnmiPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePush, 1), goldenAuthV2c())
	content, _, err := svc.assembleTelegraf([]*DevicePlan{plan}, gnTarget)
	if err != nil {
		t.Fatalf("push 装配失败: %v", err)
	}
	for _, want := range []string{
		"  [inputs.gnmi.tags]\n    device_id = \"1\"",
		"[[outputs.http]]",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("push 产物缺 %q\n%s", want, content)
		}
	}
	// 无订阅设备：不得出现 gNMI 段（零新增文本口径）
	plain := goldenPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePush, 1), goldenAuthV2c())
	plainContent, _, err := svc.assembleTelegraf([]*DevicePlan{plain}, gnTarget)
	if err != nil {
		t.Fatalf("无订阅装配失败: %v", err)
	}
	if strings.Contains(plainContent, "inputs.gnmi") {
		t.Fatalf("无订阅设备不得出现 gNMI 段\n%s", plainContent)
	}
}

// TestParseTelegrafGnmiOnly 解析闸：gnmi-only 过、outputs 缺失拦、snmp/gnmi 双空拦（telegraf 引擎）。
func TestParseTelegrafGnmiOnly(t *testing.T) {
	ok := "# test\n[[inputs.gnmi]]\n  addresses = [\"10.0.0.1:9339\"]\n  [[inputs.gnmi.subscription]]\n" +
		"    name = \"interfaces\"\n    path = \"/interfaces/interface/state/counters\"\n" +
		"    subscription_mode = \"sample\"\n    sample_interval = \"60s\"\n\n" +
		"[[outputs.prometheus_client]]\n  listen = \":9274\"\n"
	if err := ValidateArtifactParse(model.GenEngineTelegraf, ok); err != nil {
		t.Fatalf("gnmi-only 产物应过闸: %v", err)
	}
	noOut := strings.Replace(ok, "[[outputs.prometheus_client]]\n  listen = \":9274\"\n", "", 1)
	if err := ValidateArtifactParse(model.GenEngineTelegraf, noOut); err == nil {
		t.Fatalf("outputs 缺失应拦")
	}
	both := strings.Replace(ok, "[[inputs.gnmi]]", "[[inputs.other]]", 1)
	if err := ValidateArtifactParse(model.GenEngineTelegraf, both); err == nil {
		t.Fatalf("snmp/gnmi 双空应拦")
	}
}

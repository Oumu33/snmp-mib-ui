// telegraf_carrier_test.go —— telegraf 系采集类载体扩展（telegraf-gnmi）与 pull 监听口分派单测：
// 载体 key ∈ {telegraf, telegraf-gnmi}（注册表同上游独立部署单元口径）；配置文件名按注册表
// config_files 登记；监听口 telegraf :9273 / telegraf-gnmi :9274（真机实测钉值，R-5）；
// 空载体（单测直调/金样路径）缺省 :9273 字节稳定。
package configgen

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// TestTelegrafGnmiCarrierAccepted telegraf-gnmi 实例可作采集类载体，配置文件名按注册表登记。
func TestTelegrafGnmiCarrierAccepted(t *testing.T) {
	svc, _ := compJobsSvc(t)
	tg, err := svc.telegrafCarrierTarget(4) // host1 telegraf 实例
	if err != nil {
		t.Fatalf("telegraf 载体应接受: %v", err)
	}
	if tg.FilePath != "telegraf.conf" {
		t.Fatalf("telegraf 载体配置文件名应 telegraf.conf，实得 %s", tg.FilePath)
	}
	gn, err := svc.telegrafCarrierTarget(5) // host1 telegraf-gnmi 实例
	if err != nil {
		t.Fatalf("telegraf-gnmi 载体应接受: %v", err)
	}
	if gn.FilePath != "telegraf-gnmi.conf" {
		t.Fatalf("telegraf-gnmi 载体配置文件名应 telegraf-gnmi.conf，实得 %s", gn.FilePath)
	}
	if _, err := svc.telegrafCarrierTarget(1); err == nil {
		t.Fatalf("snmp-exporter 实例不得作采集类载体")
	}
}

// TestTelegrafPullListenPortByCarrier pull 监听口按载体分派：telegraf :9273 / telegraf-gnmi :9274 /
// 空载体缺省 :9273（金样字节稳定）；产物可回读解析。
func TestTelegrafPullListenPortByCarrier(t *testing.T) {
	svc, _ := compJobsSvc(t)
	plan := goldenPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())
	tgTarget, err := svc.telegrafCarrierTarget(4)
	if err != nil {
		t.Fatalf("telegraf 载体: %v", err)
	}
	gnTarget, err := svc.telegrafCarrierTarget(5)
	if err != nil {
		t.Fatalf("telegraf-gnmi 载体: %v", err)
	}
	cases := []struct {
		name   string
		target *model.ConfigTarget
		want   string
	}{
		{"telegraf载体9273", tgTarget, `listen = ":9273"`},
		{"telegraf-gnmi载体9274", gnTarget, `listen = ":9274"`},
		{"空载体缺省9273", &model.ConfigTarget{}, `listen = ":9273"`},
	}
	for _, tc := range cases {
		content, _, err := svc.assembleTelegraf([]*DevicePlan{plan}, tc.target)
		if err != nil {
			t.Fatalf("%s 装配失败: %v", tc.name, err)
		}
		if !strings.Contains(content, tc.want) {
			t.Fatalf("%s 产物缺 %q\n%s", tc.name, tc.want, content)
		}
		if err := ValidateArtifactParse(model.GenEngineTelegraf, content); err != nil {
			t.Fatalf("%s 产物应可回读解析: %v", tc.name, err)
		}
	}
}

package deploy

// verify_content_derive_test.go —— F-D1 内容派生单测（2026-12-07）：
// ① 解析器：v315 同构 vmagent YAML → 设备/模块/周期清单；
// ② 派生口径：终判输入从空 artifact 版本的内容派生（fallback-full、设备 12/15、
//    entity_health 周期 300s、「慢周期在途」可观测），空内容仍 D4。

import (
	"strings"
	"testing"
)

// v315YAML v315 同构内容（device 12 两 job 120s/300s、device 15 一 job 295s；
// 手工探针/telegraf 端点无 device_id 标签，不入面）。
const v315YAML = `global:
  scrape_interval: 60s
scrape_configs:
  - job_name: 'handwritten-probe2'
    scrape_interval: 15s
    static_configs:
      - targets: ['192.0.2.120:9116']
  - job_name: telegraf
    metrics_path: /metrics
    scrape_interval: 60s
    static_configs:
      - targets: ["127.0.0.1:9273"]
        labels:
          component: telegraf
  - job_name: snmp-dev-12-120s
    metrics_path: /snmp
    params:
      module: [if_mib, system_poll]
    scrape_interval: 120s
    static_configs:
      - targets: ["192.0.2.120"]
        labels:
          device_id: "12"
          device_name: "rocky-snmp-01"
          module: "if_mib,system_poll"
          collector_instance: "10"
  - job_name: snmp-dev-12-300s
    metrics_path: /snmp
    params:
      module: [entity_health]
    scrape_interval: 300s
    static_configs:
      - targets: ["192.0.2.120"]
        labels:
          device_id: "12"
          device_name: "rocky-snmp-01"
          module: "entity_health"
          collector_instance: "10"
  - job_name: snmp-dev-15-300s
    metrics_path: /snmp
    params:
      module: [if_mib, system_poll]
    scrape_interval: 295s
    static_configs:
      - targets: ["192.0.2.123:1163"]
        labels:
          device_id: "15"
          device_name: "SIM-ACC-01"
          module: "if_mib,system_poll"
          collector_instance: "10"
`

func TestParseVMAgentContentDevices(t *testing.T) {
	devs, mods, ok := parseVMAgentContentDevices(v315YAML)
	if !ok {
		t.Fatal("v315 同构内容应解析出设备面")
	}
	if len(devs) != 2 || devs[0].DeviceID != 12 || devs[1].DeviceID != 15 {
		t.Fatalf("设备集应为 [12 15]，实得 %v", devs)
	}
	if devs[0].PollSec != 120 {
		t.Fatalf("设备 12 周期应取两 job 最小值 120s，实得 %d", devs[0].PollSec)
	}
	if devs[1].PollSec != 295 {
		t.Fatalf("设备 15 周期应为 295s，实得 %d", devs[1].PollSec)
	}
	if len(devs[0].Modules) != 3 || devs[0].Modules[0] != "entity_health" {
		t.Fatalf("设备 12 模块集应为三模块，实得 %v", devs[0].Modules)
	}
	want := []string{"entity_health", "if_mib", "system_poll"}
	if len(mods) != 3 {
		t.Fatalf("模块并集应为 %v，实得 %v", want, mods)
	}
	for i, m := range want {
		if mods[i] != m {
			t.Fatalf("模块并集应为 %v，实得 %v", want, mods)
		}
	}
}

func TestParseVMAgentContentDevicesNoDeviceJobs(t *testing.T) {
	// 无 device_id 标签的纯探针内容 → 派生失败（调用方维持 D4）
	if _, _, ok := parseVMAgentContentDevices("global:\n  scrape_interval: 60s\nscrape_configs:\n  - job_name: probe\n    scrape_interval: 15s\n    static_configs:\n      - targets: ['127.0.0.1:8429']\n"); ok {
		t.Fatal("无设备 job 的内容不应派生出设备面")
	}
	if _, _, ok := parseVMAgentContentDevices("not: [valid yaml"); ok {
		t.Fatal("不可解析的 YAML 不应派生出设备面")
	}
	// job 未声明周期时继承 global
	devs, _, ok := parseVMAgentContentDevices("global:\n  scrape_interval: 90s\nscrape_configs:\n  - job_name: snmp-dev-12-x\n    static_configs:\n      - targets: ['192.0.2.120']\n        labels:\n          device_id: \"12\"\n          module: \"if_mib\"\n")
	if !ok || len(devs) != 1 || devs[0].PollSec != 90 {
		t.Fatalf("未声明周期的设备 job 应继承 global 90s，实得 %v ok=%v", devs, ok)
	}
}

func TestDispatchVerifyInputContentDerived(t *testing.T) {
	// v315 形态：空 artifact 的 vmagent 版本（edited 草稿承继自 imported active），
	// 无 active 指针 → fallback-full 口径；内容派生后终判输入应完整且带注记。
	meta := `{"engine":"vmagent","checks":[],"artifact":{"engine":"vmagent","modules":[],"devices":[]}}`
	fx := mkScopeFixture(t, nil, "", meta)
	if _, err := fx.e.db.Exec(`INSERT INTO devices(id,name,mgmt_ip,collect_tier,created_at,updated_at) VALUES(12,'rocky-snmp-01','192.0.2.120','core',1700000000000,1700000000000),(15,'SIM-ACC-01','192.0.2.123','core',1700000000000,1700000000000)`); err != nil {
		t.Fatalf("种设备档案: %v", err)
	}
	if _, err := fx.e.db.Exec(`UPDATE config_versions SET content=? WHERE id=8002`, v315YAML); err != nil {
		t.Fatalf("置版本内容: %v", err)
	}
	in := fx.e.dispatchVerifyInput(scopePlan(8002))
	if in.VerdictScope != verifyScopeFallbackFull {
		t.Fatalf("内容派生后应走 fallback-full（无 active），实得 %q（note=%s）", in.VerdictScope, in.ScopeNote)
	}
	if len(in.DeviceIDs) != 2 || in.DeviceIDs[0] != 12 || in.DeviceIDs[1] != 15 {
		t.Fatalf("设备面应为 [12 15]，实得 %v", in.DeviceIDs)
	}
	if len(in.ModuleNames) != 3 || in.ModuleNames[0] != "entity_health" {
		t.Fatalf("模块面应为三模块，实得 %v", in.ModuleNames)
	}
	if in.ModuleCycles["entity_health"] != 300 {
		t.Fatalf("entity_health 周期应折算 300s（慢周期可观测），实得 %v", in.ModuleCycles)
	}
	if !strings.Contains(in.ScopeNote, "内容派生 F-D1") {
		t.Fatalf("ScopeNote 应显内容派生来源：%s", in.ScopeNote)
	}
}

func TestDispatchVerifyInputContentDerivedEmptyStillD4(t *testing.T) {
	// 内容亦无设备面 → 维持 D4（scope 空），不放宽。
	meta := `{"engine":"vmagent","checks":[],"artifact":{"engine":"vmagent","modules":[],"devices":[]}}`
	fx := mkScopeFixture(t, nil, "", meta)
	if _, err := fx.e.db.Exec(`UPDATE config_versions SET content=? WHERE id=8002`, "global:\n  scrape_interval: 60s\nscrape_configs: []\n"); err != nil {
		t.Fatalf("置版本内容: %v", err)
	}
	in := fx.e.dispatchVerifyInput(scopePlan(8002))
	if in.VerdictScope != "" {
		t.Fatalf("内容无设备面应维持派生失败（scope 空），实得 %q", in.VerdictScope)
	}
}

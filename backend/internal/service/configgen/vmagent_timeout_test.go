// vmagent_timeout_test.go --  scrape_timeout 分档回归钉值（ 观察项立案）：
// ①重实体 job 生成 timeout=重档 60s（函数级＋装配级）；②轻量 job 维持 10s；③短间隔 job 被
// 不变式封顶（timeout < interval 严格成立）；④分档映射表全量扫描：登记表每个模块 × 真实周期档
// 不变式成立、键必须在 MIB 语义登记表在册（防拼写漂移成死条目）、档位值必须取档位常量（禁魔法数）。
// 默认集聚合口径的 300s 重实体 job 落 60s 由金样承载
// （testdata/golden/vmagent_two_devices.golden，TestGoldenArtifacts 逐字节比对）。
package configgen

import (
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// vmTimeoutModPlan 装配级夹具：单设备单周期组 DevicePlan -- IntervalSec 直接取传入周期
//（装配只消费 Name/IntervalSec 两列；60s 重实体 job 是不变式封顶的合成场景——真实
// moduleInterval 对 health 档恒产 300s，封顶场景须合成构造），exporter 端点解析走 goldenDB 夹具实例。
func vmTimeoutModPlan(mods []string, interval int) *DevicePlan {
	dev := goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1)
	dp := &DevicePlan{Device: dev, Auth: goldenAuthV2c(), PollSec: interval}
	for _, m := range mods {
		dp.Modules = append(dp.Modules, &ModulePlan{Name: m, IntervalSec: interval})
	}
	return dp
}

// TestVMAgentJobTimeoutTiers 分档函数纯单测（table-driven）：重实体名单逐个钉 60s、轻量钉 10s、
// 混组取最重、短间隔封顶、未登记模块落轻档。
func TestVMAgentJobTimeoutTiers(t *testing.T) {
	heavy := []string{"entity_health", "huawei_entity", "cisco_entity", "ruijie_entity", "entity_sensor_std"}
	for _, m := range heavy {
		if got := vmagentJobTimeout(300, []string{m}); got != vmTimeoutHeavyEntity {
			t.Fatalf("重实体模块 %s 300s job 应取重档 %ds，实得 %ds", m, vmTimeoutHeavyEntity, got)
		}
	}
	cases := []struct {
		name     string
		interval int
		mods     []string
		want     int
	}{
		{"轻量 300s 维持 10s", 300, []string{"if_mib", "system_poll"}, vmTimeoutLight},
		{"轻量 60s 维持 10s", 60, []string{"if_mib"}, vmTimeoutLight},
		{"轻量 600s 维持 10s", 600, []string{"lldp_neighbor"}, vmTimeoutLight},
		{"混组（重+轻）取最重 60s", 300, []string{"huawei_entity", "if_mib", "system_poll"}, vmTimeoutHeavyEntity},
		{"不变式封顶：重档 60s 周期 -> 30s", 60, []string{"huawei_entity", "if_mib"}, vmTimeoutHeavyEntity / 2},
		{"不变式封顶：重档 120s 封到 60s", 120, []string{"ruijie_entity"}, vmTimeoutHeavyEntity},
		{"不变式封顶：重档 600s -> 60s", 600, []string{"huawei_entity"}, vmTimeoutHeavyEntity},
		{"未登记模块落轻档", 300, []string{"poe_pse"}, vmTimeoutLight},
	}
	for _, tc := range cases {
		if got := vmagentJobTimeout(tc.interval, tc.mods); got != tc.want {
			t.Fatalf("%s: vmagentJobTimeout(%d, %v)=%d，应 %d", tc.name, tc.interval, tc.mods, got, tc.want)
		}
	}
}

// TestVMAgentTimeoutTierInvariantSweep 分档登记表全量扫描：每个登记模块 × 真实周期全档
// （60/120/300/600）-- timeout 严格小于 interval 且不超过档位值（不变式对整表成立，
// 未来新增登记 entry 自动被本测试覆盖）。
func TestVMAgentTimeoutTierInvariantSweep(t *testing.T) {
	intervals := []int{60, 120, 300, 600}
	for m, tier := range vmagentScrapeTimeoutTiers {
		for _, iv := range intervals {
			got := vmagentJobTimeout(iv, []string{m})
			if got >= iv {
				t.Fatalf("不变式破坏：模块 %s interval=%ds timeout=%ds 必须 < interval", m, iv, got)
			}
			if got > tier {
				t.Fatalf("档位越界：模块 %s interval=%ds timeout=%ds 超档位 %ds", m, iv, got, tier)
			}
		}
	}
}

// TestVMAgentTimeoutTierRegistryCoherence 分档登记表键一致性审计：键必须都在 MIB 语义
// 登记表在册（防拼写漂移成死条目），档位值必须取档位常量（禁魔法数散落）。
func TestVMAgentTimeoutTierRegistryCoherence(t *testing.T) {
	for m, tier := range vmagentScrapeTimeoutTiers {
		if _, ok := registry[m]; !ok {
			t.Fatalf("分档登记表键 %s 不在 MIB 语义登记表（拼写漂移成死条目）", m)
		}
		if tier != vmTimeoutHeavyEntity {
			t.Fatalf("分档登记表键 %s 档位值 %d 非档位常量（禁魔法数）", m, tier)
		}
	}
}

// vmFirstJobTimeout 提取产物首个设备 job 的 per-job scrape_timeout（秒）-- 4 空格缩进
// 精确区分于 global 行（2 空格）；空 target 装配无组件 job，首个即设备 job。
func vmFirstJobTimeout(t *testing.T, content string) int {
	t.Helper()
	for _, line := range strings.Split(content, "\n") {
		if s, ok := strings.CutPrefix(line, "    scrape_timeout: "); ok {
			v, err := strconv.Atoi(strings.TrimSuffix(s, "s"))
			if err != nil {
				t.Fatalf("per-job scrape_timeout 行不可解析: %q", line)
			}
			return v
		}
	}
	t.Fatalf("产物缺 per-job scrape_timeout 行\n%s", content)
	return 0
}

// TestVMAgentScrapeTimeoutAssembly 装配级三态钉值：重实体 300s job 落 60s、轻量 300s job
// 维持 10s、短间隔重实体被不变式封顶（60s 周期 -> 30s，严格 < interval）；另以真实登记表
// 默认集（entity_health 在册）集成钉同一事实（金样字节级钉同一面）。
func TestVMAgentScrapeTimeoutAssembly(t *testing.T) {
	svc, _ := compJobsSvc(t)
	cases := []struct {
		name     string
		mods     []string
		interval int
		want     int
	}{
		{"重实体 300s job 落 60s", []string{"huawei_entity"}, 300, vmTimeoutHeavyEntity},
		{"轻量 300s job 维持 10s", []string{"if_mib"}, 300, vmTimeoutLight},
		{"短间隔重实体封顶 60s -> 30s", []string{"huawei_entity"}, 60, vmTimeoutHeavyEntity / 2},
	}
	for _, tc := range cases {
		content, _, err := svc.assembleVMAgent([]*DevicePlan{vmTimeoutModPlan(tc.mods, tc.interval)}, &model.ConfigTarget{})
		if err != nil {
			t.Fatalf("%s: 装配失败: %v", tc.name, err)
		}
		got := vmFirstJobTimeout(t, content)
		if got != tc.want {
			t.Fatalf("%s: per-job scrape_timeout=%ds，应 %ds\n%s", tc.name, got, tc.want, content)
		}
		if got >= tc.interval {
			t.Fatalf("%s: 不变式破坏 timeout=%d >= interval=%d", tc.name, got, tc.interval)
		}
	}
	// 真实登记表集成：默认集（entity_health 在册）-> 300s job 抬到重档 60s（金样字节级钉同一事实）。
	content, _, err := svc.assembleVMAgent([]*DevicePlan{goldenPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())}, &model.ConfigTarget{})
	if err != nil {
		t.Fatalf("默认集 300s job 装配失败: %v", err)
	}
	if got := vmFirstJobTimeout(t, content); got != vmTimeoutHeavyEntity {
		t.Fatalf("默认集 300s job（含 entity_health）应落重档 60s，实得 %ds\n%s", got, content)
	}
}

// TestVMAgentComponentJobsTimeoutUnchanged 组件输出抓取 job 口径不变（轻量 /metrics 端点，
// 60s 周期 10s 超时维持现状 --  只改设备 job 分档，组件面零变动）。
func TestVMAgentComponentJobsTimeoutUnchanged(t *testing.T) {
	svc, _ := compJobsSvc(t)
	content, _, err := svc.assembleVMAgent(nil, compJobsTarget())
	if err != nil {
		t.Fatalf("纯组件面装配失败: %v", err)
	}
	for _, line := range []string{"    scrape_interval: 60s\n", "    scrape_timeout: 10s\n"} {
		if !strings.Contains(content, line) {
			t.Fatalf("组件 job 口径变动：缺 %q\n%s", line, content)
		}
	}
}

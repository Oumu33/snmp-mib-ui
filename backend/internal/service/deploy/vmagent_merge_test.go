package deploy

// vmagent_merge_test.go —— 合并口径（缺口①活验跟进修）：子集生成保留他设备平台 job，
// 整组再生才清除未生成平台 job。旧规则不分口径一律清除，订单 576/577 实锤互删。

import (
	"strings"
	"testing"
)

const mergeExisting = `global:
  scrape_interval: 60s
scrape_configs:
  - job_name: snmp-dev-12-120s
    static_configs:
      - targets: ['192.0.2.120:9116']
  - job_name: handwritten-probe2
    static_configs:
      - targets: ['192.0.2.120:9116']
`

const mergeGeneratedDev15 = `global:
  scrape_interval: 60s
scrape_configs:
  - job_name: snmp-dev-15-300s
    static_configs:
      - targets: ['192.0.2.120:9116']
`

func TestMergePreservesOtherDevicesJobsOnSubset(t *testing.T) {
	out, err := mergeVMAgentScrapeConfigs(mergeExisting, mergeGeneratedDev15, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "snmp-dev-12-120s") {
		t.Fatal("子集生成不得清除他设备（dev-12）的平台 job")
	}
	if !strings.Contains(out, "snmp-dev-15-300s") {
		t.Fatal("新生成的 dev-15 job 须追加")
	}
	if !strings.Contains(out, "handwritten-probe2") {
		t.Fatal("手写 job 须保留")
	}
}

func TestMergeRemovesAbsentPlatformJobsOnFullScope(t *testing.T) {
	out, err := mergeVMAgentScrapeConfigs(mergeExisting, mergeGeneratedDev15, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "snmp-dev-12-120s") {
		t.Fatal("整组再生时未生成的平台 job（dev-12 已撤）须清除")
	}
	if !strings.Contains(out, "snmp-dev-15-300s") {
		t.Fatal("新生成的 dev-15 job 须追加")
	}
	if !strings.Contains(out, "handwritten-probe2") {
		t.Fatal("手写 job 须保留（整组再生也不动用户配置）")
	}
}

func TestMergeReplacesSameNameJob(t *testing.T) {
	gen := strings.Replace(mergeGeneratedDev15, "snmp-dev-15-300s", "snmp-dev-12-120s", 1)
	out, err := mergeVMAgentScrapeConfigs(mergeExisting, gen, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "snmp-dev-12-120s") != 1 {
		t.Fatalf("同名 job 须原位替换为新内容、不重复，实得 %d 处", strings.Count(out, "snmp-dev-12-120s"))
	}
}

// mergeExistingDCGM 复刻 host-a 现场文件形态（2026-12-09 实况）：平台组件输出
// job＋手写探针＋受保护的 dcgm-sim 三 job（带注释头与 _gauge 改名 relabel）。
const mergeExistingDCGM = `global:
  scrape_interval: 60s
scrape_configs:
  - job_name: node-exporter
    static_configs:
      - targets: ['127.0.0.1:9100']
  - job_name: handwritten-probe-vn
    static_configs:
      - targets: ['127.0.0.1:19090']
  # dcgm-sim 抓取（2026-12-09 恢复）：DCGM 模拟源三台，指标名追加 _gauge 与 GPU 看板口径对齐
  - job_name: 'dcgm-sim-ai-01'
    scrape_interval: 30s
    static_configs:
      - targets: ['127.0.0.1:9400']
    metric_relabel_configs:
      - source_labels: [__name__]
        regex: '(.+)'
        replacement: '${1}_gauge'
        target_label: __name__
  - job_name: 'dcgm-sim-ai-02'
    scrape_interval: 30s
    static_configs:
      - targets: ['127.0.0.1:9401']
    metric_relabel_configs:
      - source_labels: [__name__]
        regex: '(.+)'
        replacement: '${1}_gauge'
        target_label: __name__
`

const mergeGeneratedPlatformOnly = `global:
  scrape_interval: 60s
scrape_configs:
  - job_name: node-exporter
    static_configs:
      - targets: ['127.0.0.1:9100']
`

// TestMergeProtectsDCGMJobs 受保护 job 回归（2026-12-05 断粮事故）：子集与整组
// 再生两种口径下，dcgm-sim 两 job 及其 _gauge relabel 与注释头必须逐字存活。
func TestMergeProtectsDCGMJobs(t *testing.T) {
	for _, fullScope := range []bool{false, true} {
		out, err := mergeVMAgentScrapeConfigs(mergeExistingDCGM, mergeGeneratedPlatformOnly, fullScope)
		if err != nil {
			t.Fatalf("fullScope=%v: %v", fullScope, err)
		}
		for _, want := range []string{
			"dcgm-sim-ai-01", "dcgm-sim-ai-02", "127.0.0.1:9400", "127.0.0.1:9401",
			"replacement: '${1}_gauge'", "# dcgm-sim 抓取", "handwritten-probe-vn",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("fullScope=%v: 合并结果丢失 %q", fullScope, want)
			}
		}
		if n := strings.Count(out, "metric_relabel_configs:"); n != 2 {
			t.Fatalf("fullScope=%v: relabel 块应存活 2 处，实得 %d", fullScope, n)
		}
	}
}

// TestMergeProtectedJobNameCollision 生成内容出现与受保护 job 同名的条目时，
// 以现场版本为准，不覆盖、不重复。
func TestMergeProtectedJobNameCollision(t *testing.T) {
	gen := mergeGeneratedPlatformOnly + `  - job_name: 'dcgm-sim-ai-01'
    static_configs:
      - targets: ['127.0.0.1:9999']
`
	out, err := mergeVMAgentScrapeConfigs(mergeExistingDCGM, gen, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "127.0.0.1:9999") {
		t.Fatal("受保护 job 不得被生成内容的同名条目覆盖")
	}
	if !strings.Contains(out, "127.0.0.1:9400") || strings.Count(out, "dcgm-sim-ai-01") != 1 {
		t.Fatal("受保护 job 须以现场版本存活且不重复")
	}
}

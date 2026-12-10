package deploy

// verify_content_derive.go —— F-D1：终判输入从配置内容本身派生（2026-12-07）。
//
// 缺陷形态：编辑草稿路径的版本不带设备/module 清单——edited 草稿承继 base 的
// artifact，base 若为 imported_from_host（收编来源，如 target 73 的 active
// v314）则 artifact 本就为空，承继得空；终判输入派生失败（D4）、版本永久挂
// verifying、不推进 active，而活文件已是新内容——账面与活文件再次漂移
// （v315 内容已在跑、active 仍 v314）。
//
// 修法：dispatchVerifyInput 在 artifact 清单为空且引擎为 vmagent 时，改从配置
// 内容本身派生——vmagent YAML 的 scrape job 自带 device_id/module 标签（标签
// 契约 6.3.2，固定落位）：static_configs.labels.device_id=设备档案 ID、
// labels.module=逗号分隔模块名、scrape_interval=该 job 轮询周期。派生成功则
// 合成 artifact 清单，下游（D4 闸/devModules/增量/全量）一律按合成清单走；
// 派生失败（非 vmagent 内容/无设备 job/YAML 不可解析）维持既有 D4 口径。
//
// 派生口径（与 configgen artifact 同构）：
//   - 设备：去重后的 device_id 集；单设备轮询周期=其各 job 的 scrape_interval
//     最小值（主周期——与 artifact「单设备单 poll_sec」同构；v308 的 (12,120)
//     即 device 12 两 job 120s/300s 的最小值）。
//   - 模块：各设备 job 的 module 标签并集（逗号分隔展开、去重、排序定序）。

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// contentDevice 内容派生出的单设备行（与 artifact device 行同构）。
type contentDevice struct {
	DeviceID int64
	PollSec  int
	Modules  []string
}

// parseVMAgentContentDevices 解析 vmagent 抓取配置内容，派生设备/module 清单。
// ok=false=内容无设备 job 或 YAML 不可解析（调用方维持既有 D4 口径）。
func parseVMAgentContentDevices(content string) (devices []contentDevice, modules []string, ok bool) {
	var doc struct {
		Global struct {
			ScrapeInterval string `yaml:"scrape_interval"`
		} `yaml:"global"`
		ScrapeConfigs []struct {
			JobName        string `yaml:"job_name"`
			ScrapeInterval string `yaml:"scrape_interval"`
			StaticConfigs  []struct {
				Targets []string `yaml:"targets"`
				Labels  struct {
					DeviceID string `yaml:"device_id"`
					Module   string `yaml:"module"`
				} `yaml:"labels"`
			} `yaml:"static_configs"`
		} `yaml:"scrape_configs"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, nil, false
	}
	globalInterval, _ := time.ParseDuration(strings.TrimSpace(doc.Global.ScrapeInterval))
	byDevice := map[int64]*contentDevice{}
	modSet := map[string]bool{}
	for _, job := range doc.ScrapeConfigs {
		iv, err := time.ParseDuration(strings.TrimSpace(job.ScrapeInterval))
		if err != nil || iv <= 0 {
			iv = globalInterval // job 未声明周期=继承 global（vmagent 语义）
		}
		if iv <= 0 {
			continue // 无有效周期=非设备 job（如手工探针/telegraf 端点），跳过
		}
		poll := int(iv.Seconds())
		for _, sc := range job.StaticConfigs {
			idStr := strings.TrimSpace(sc.Labels.DeviceID)
			if idStr == "" {
				continue // 无 device_id 标签=非设备 job，跳过
			}
			id, err := strconv.ParseInt(idStr, 10, 64)
			if err != nil || id <= 0 {
				continue
			}
			var jobMods []string
			for _, m := range strings.Split(sc.Labels.Module, ",") {
				if m = strings.TrimSpace(m); m != "" {
					jobMods = append(jobMods, m)
					modSet[m] = true
				}
			}
			dev, exists := byDevice[id]
			if !exists {
				dev = &contentDevice{DeviceID: id, PollSec: poll}
				byDevice[id] = dev
			}
			if poll < dev.PollSec {
				dev.PollSec = poll
			}
			dev.Modules = unionStrings(dev.Modules, jobMods)
		}
	}
	if len(byDevice) == 0 {
		return nil, nil, false
	}
	ids := make([]int64, 0, len(byDevice))
	for id := range byDevice {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	for _, id := range ids {
		dev := byDevice[id]
		sort.Strings(dev.Modules)
		devices = append(devices, *dev)
	}
	for m := range modSet {
		modules = append(modules, m)
	}
	sort.Strings(modules)
	return devices, modules, true
}

func unionStrings(base, extra []string) []string {
	seen := map[string]bool{}
	for _, s := range base {
		seen[s] = true
	}
	for _, s := range extra {
		if !seen[s] {
			base = append(base, s)
			seen[s] = true
		}
	}
	return base
}

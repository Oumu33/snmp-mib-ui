// vmagent.go —— vmagent scrape 配置生成（6.4.3 抓取类）：按 6.3.2 标签契约逐 target 落
// device_id/module/collector_instance 标签；scrape_interval 按模块四档 + scrape_offset 错峰（定版点 6，
// 参数名经 docs.victoriametrics.com/vmagent 官方文档核对：per-scrape_config 的 scrape_interval 与
// scrape_offset 均为文档参数；vmagent 缺省自带随机错峰，显式 offset 落平台计算值保证可复算）。
// **scrape_timeout 分档（，2026-11-29）**：按 job 内最重模块定档——重实体 walk 面 60s、
// 轻量维持 10s，min(档位, interval/2) 封顶（timeout < interval 不变式由代码强制，见
// vmagentJobTimeout）；per-scrape_config 的 scrape_timeout 亦为文档参数。
// **vmagent 无原生 SNMP**：目标一律指向已选 exporter 实例的 prober/指标端点，禁任何 SNMP 参数混入。
// **组件输出抓取面（R-5 补齐）**：除设备 job 外，对载体实例同主机上在库组件的输出端点
// （telegraf/telegraf-gnmi/topology/blackbox-exporter）补齐 scrape job——job 名与端口按 真机
// 实测口径钉值（内部台账 R-5：9273/9274/9700/9115；注册表对 telegraf/
// telegraf-gnmi 端口位标待核实，不作为生成依据）。job 仅对载体实例同主机的在库实例发射，目标
// 地址一律 127.0.0.1（同主机共置）；blackbox 探测目标=同主机 victoria-metrics 的 http 端口
// （缺 VM 实例则该 job 不发射，禁编造目标）。零设备生成（纯组件抓取面）允许；零设备且零组件
// job 在装配层拦截（禁零 job 空配置）。
package configgen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// vmCompJob 组件输出端点抓取 job 规格（R-5 补齐面）。
type vmCompJob struct {
	ComponentKey string
	JobName      string
	Port         int
	MetricsPath  string
	// ProbeTargetAddr 仅 blackbox 探测语义：同主机 victoria-metrics 探测目标（host:port）。
	ProbeTargetAddr string
}

// vmComponentScrapeSpecs 组件输出端点抓取面规格表：组件 key 为注册表键；job 名与端口为
// 真机实测钉值（内部台账 R-5——telegraf :9273、telegraf-gnmi
// :9274、topology :9700、blackbox :9115 探测口，四件 /metrics 实测 200 而未被采集）。
var vmComponentScrapeSpecs = []vmCompJob{
	{ComponentKey: "telegraf", JobName: "telegraf", Port: 9273, MetricsPath: "/metrics"},
	{ComponentKey: "telegraf-gnmi", JobName: "telegraf-gnmi", Port: 9274, MetricsPath: "/metrics"},
	{ComponentKey: "topology", JobName: "topology", Port: 9700, MetricsPath: "/metrics"},
	{ComponentKey: "blackbox-exporter", JobName: "blackbox-exporter", Port: 9115, MetricsPath: "/probe"},
	{ComponentKey: "node-exporter", JobName: "node-exporter", Port: 9100, MetricsPath: "/metrics"},
}

// snmpTargetAddr 设备抓取 target 地址：非缺省 SNMP 端口必须显式带端口——
// exporter 对无端口 target 一律按 161 轮询，设备档案 Port 非 161 时丢端口即
// 永远采不到数（平台下发前抽验按档案 Port 直连能过、与采集口径不一致）。
// 缺省 161 保持裸 IP，与既有生成物逐字一致；categraf/telegraf 生成器同口径
// （agents 恒带 :Port）。
func snmpTargetAddr(dev *model.Device) string {
	if dev.Port > 0 && dev.Port != 161 {
		return fmt.Sprintf("%s:%d", dev.MgmtIP, dev.Port)
	}
	return dev.MgmtIP
}

// assembleVMAgent 整文件组装（每设备每周期组一个 scrape_config——6.3.2 每设备一个抓取 target；
// 设备 job 之后附载体实例同主机的组件输出抓取 job——R-5 补齐面）。
func (s *Service) assembleVMAgent(plans []*DevicePlan, target *model.ConfigTarget) (string, json.RawMessage, error) {
	// 无设备计划（纯组件抓取面）允许：跳过 exporter 端点解析（其校验以设备计划为前提）。
	exporterAddr, exporterKey := "", ""
	if len(plans) > 0 {
		var err error
		exporterAddr, exporterKey, err = s.collectorEndpoint(plans)
		if err != nil {
			return "", nil, err
		}
	}
	compJobs, err := s.vmagentComponentJobs(target)
	if err != nil {
		return "", nil, err
	}
	if len(plans) == 0 && len(compJobs) == 0 {
		return "", nil, &ValidationError{Code: "bad_request",
			Message: "无设备计划且载体实例主机无组件输出抓取端点——禁生成零 job 空抓取配置"}
	}
	var b strings.Builder
	b.WriteString("# mibui-fusion 平台生成 vmagent 抓取配置（增量合并）（scrape only——vmagent 无原生 SNMP，6.3.1/6.4.1）\n")
	if exporterAddr != "" {
		b.WriteString(fmt.Sprintf("# 目标 exporter: %s\n", exporterAddr))
	} else {
		b.WriteString("# 无设备计划（纯组件输出抓取面——R-5 补齐）\n")
	}
	b.WriteString("# 标签契约（6.3.2 pull）：device_id=设备档案 ID、module=模块名、collector_instance=采集实例 ID——固定落位禁改名\n")
	b.WriteString("# scrape_interval/scrape_offset 为 vmagent 官方文档参数（定版点 6 核对）；offset=设备 ID 哈希在周期内的错峰位\n")
	b.WriteString("global:\n")
	b.WriteString("  scrape_interval: 60s\n")
	b.WriteString("  scrape_timeout: 10s\n")
	b.WriteString("scrape_configs:\n")
	for _, dp := range plans {
		dev := dp.Device
		if exporterKey == "snmp-exporter" {
			// snmp_exporter prober 语义：target=设备地址（relabel 转 __param_target），真实 HTTP 对端=exporter 地址
			b.WriteString(fmt.Sprintf("  # 设备 %s（%s）主周期 %ds，错峰偏移 %ds\n", dev.Name, dev.MgmtIP, dp.PollSec, dp.Offset))
		}
		// 周期分组：同周期模块合并一个 scrape_config（每设备每周期一个 target——6.3.2）
		groups := map[int][]string{}
		for _, mp := range dp.Modules {
			if mp.IntervalSec <= 0 {
				continue // asset 不进轮询（纳管拉一次+每日低频刷新）
			}
			groups[mp.IntervalSec] = append(groups[mp.IntervalSec], mp.Name)
		}
		ints := make([]int, 0, len(groups))
		for iv := range groups {
			ints = append(ints, iv)
		}
		sort.Ints(ints)
		for _, iv := range ints {
			mods := groups[iv]
			sort.Strings(mods)
			offset := dp.Offset % iv
			b.WriteString(fmt.Sprintf("  - job_name: snmp-dev-%d-%ds\n", dev.ID, iv))
			if exporterKey == "snmp-exporter" {
				b.WriteString("    metrics_path: /snmp\n")
				b.WriteString("    params:\n")
				b.WriteString("      module:\n")
				for _, m := range mods {
					b.WriteString("        - " + m + "\n")
				}
				if dp.Auth != nil {
					b.WriteString("      auth:\n")
					b.WriteString("        - " + dp.Auth.Name + "\n")
				}
			}
			b.WriteString(fmt.Sprintf("    scrape_interval: %ds\n", iv))
			b.WriteString(fmt.Sprintf("    scrape_offset: %ds\n", offset))
			b.WriteString(fmt.Sprintf("    scrape_timeout: %ds\n", vmagentJobTimeout(iv, mods)))
			b.WriteString("    static_configs:\n")
			b.WriteString(fmt.Sprintf("      - targets: [%q]\n", snmpTargetAddr(dev)))
			b.WriteString("        labels:\n")
			b.WriteString(fmt.Sprintf("          device_id: %q\n", fmt.Sprintf("%d", dev.ID)))
			b.WriteString(fmt.Sprintf("          device_name: %q\n", dev.Name))
			b.WriteString(fmt.Sprintf("          module: %q\n", strings.Join(mods, ",")))
			b.WriteString(fmt.Sprintf("          collector_instance: %q\n", fmt.Sprintf("%d", *dev.CollectorInstanceID)))
			if exporterKey == "snmp-exporter" {
				b.WriteString("    relabel_configs:\n")
				b.WriteString("      - source_labels: [__address__]\n")
				b.WriteString("        target_label: __param_target\n")
				b.WriteString("      - source_labels: [__param_target]\n")
				b.WriteString("        target_label: instance\n")
				b.WriteString("      - target_label: __address__\n")
				b.WriteString(fmt.Sprintf("        replacement: %q\n", exporterAddr))
			}
		}
	}
	// 组件输出抓取 job（R-5 补齐面；载体实例同主机共置——目标一律 127.0.0.1）。
	for _, j := range compJobs {
		if j.MetricsPath == "/probe" {
			b.WriteString(fmt.Sprintf("  # 组件输出端点（R-5 补齐）：blackbox 探测同主机 victoria-metrics %s\n", j.ProbeTargetAddr))
			b.WriteString(fmt.Sprintf("  - job_name: %s\n", j.JobName))
			b.WriteString("    metrics_path: /probe\n")
			b.WriteString("    params:\n")
			b.WriteString("      module:\n")
			b.WriteString("        - http_2xx\n")
			b.WriteString("    scrape_interval: 60s\n")
			b.WriteString("    scrape_timeout: 10s\n")
			b.WriteString("    static_configs:\n")
			b.WriteString(fmt.Sprintf("      - targets: [%q]\n", j.ProbeTargetAddr))
			b.WriteString("        labels:\n")
			b.WriteString(fmt.Sprintf("          component: %s\n", j.ComponentKey))
			b.WriteString("          probe_target: victoria-metrics\n")
			b.WriteString("    relabel_configs:\n")
			b.WriteString("      - source_labels: [__address__]\n")
			b.WriteString("        target_label: __param_target\n")
			b.WriteString("      - source_labels: [__param_target]\n")
			b.WriteString("        target_label: instance\n")
			b.WriteString("      - target_label: __address__\n")
			b.WriteString(fmt.Sprintf("        replacement: %q\n", fmt.Sprintf("127.0.0.1:%d", j.Port)))
			continue
		}
		b.WriteString("  # 组件输出端点（R-5 补齐；同主机共置 127.0.0.1）\n")
		b.WriteString(fmt.Sprintf("  - job_name: %s\n", j.JobName))
		b.WriteString(fmt.Sprintf("    metrics_path: %s\n", j.MetricsPath))
		b.WriteString("    scrape_interval: 60s\n")
		b.WriteString("    scrape_timeout: 10s\n")
		b.WriteString("    static_configs:\n")
		b.WriteString(fmt.Sprintf("      - targets: [%q]\n", fmt.Sprintf("127.0.0.1:%d", j.Port)))
		b.WriteString("        labels:\n")
		b.WriteString(fmt.Sprintf("          component: %s\n", j.ComponentKey))
	}
	return b.String(), nil, nil
}

// vmagentComponentJobs 载体实例同主机的组件输出抓取 job 集（R-5 补齐面）。
// target 无实例载体时返回空集（装配可被单测以空 target 调用——金样字节稳定性依此）；
// blackbox 探测依赖同主机 victoria-metrics 提供目标，缺失则该项不发射（禁编造探测目标）。
// 探测目标端点解析（endpoints 线）：VM 指向覆盖（repo.OverrideForInstance 唯一入口）优先，
// 无覆盖=现口径 127.0.0.1:注册表 http 口（同主机共置派生，金样字节不变）。
func (s *Service) vmagentComponentJobs(target *model.ConfigTarget) ([]vmCompJob, error) {
	if target == nil || target.InstanceID == nil {
		return nil, nil
	}
	inst, err := s.DB.GetInstanceByID(*target.InstanceID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, &ValidationError{Code: "instance_missing",
			Message: fmt.Sprintf("载体实例 %d 不存在，组件输出抓取面无从派生（6.4.1）", *target.InstanceID)}
	}
	insts, err := s.DB.ListInstancesOfHost(inst.HostID)
	if err != nil {
		return nil, err
	}
	comps, _, err := s.DB.ListComponents("", nil, 1, 500)
	if err != nil {
		return nil, err
	}
	keyByID := map[int64]string{}
	for _, c := range comps {
		keyByID[c.ID] = c.Key
	}
	onHost := map[string]bool{}
	vmInstID := int64(0)
	for _, i := range insts {
		// 只认活态实例：undeployed（已退役、软件已移除）与 unknown（从未部署）的实例行
		// 不算同主机共置——否则退役组件会被编造出抓取 job（实证：Rocky telegraf 已退役，
		// 生成产物仍带 telegraf job 指向不存在的 127.0.0.1:9273，v177 因此终判判败）。
		if i.Status == model.InstanceUndeployed || i.Status == model.InstanceUnknown {
			continue
		}
		if key, ok := keyByID[i.ComponentID]; ok {
			onHost[key] = true
			if key == "victoria-metrics" && vmInstID == 0 {
				vmInstID = i.ID
			}
		}
	}
	// blackbox 探测目标：同主机 victoria-metrics 实例在位才解析其登记 http 端口
	//（只看注册表不看实例在位会编造出不存在的探测目标）。
	// 端点指向覆盖优先（endpoints 线）：探测目标=覆盖值；无覆盖=同主机共置派生 127.0.0.1:口。
	vmHTTPPort := 0
	probeTargetOverride := ""
	if onHost["victoria-metrics"] && vmInstID > 0 {
		if p, oerr := s.DB.OverrideForInstance(inst.HostID, vmInstID, "victoria-metrics"); oerr != nil {
			return nil, oerr
		} else if p != nil {
			probeTargetOverride = p.Endpoint
		}
		for _, c := range comps {
			if c.Key != "victoria-metrics" {
				continue
			}
			for _, p := range c.Ports {
				if p.Protocol == "http" && p.Port > 0 {
					vmHTTPPort = p.Port
					break
				}
			}
			if vmHTTPPort > 0 {
				break
			}
		}
	}
	jobs := make([]vmCompJob, 0, len(vmComponentScrapeSpecs))
	for _, sp := range vmComponentScrapeSpecs {
		if !onHost[sp.ComponentKey] {
			continue
		}
		if sp.ComponentKey == "blackbox-exporter" {
			if vmHTTPPort == 0 && probeTargetOverride == "" {
				continue // 同主机无 VM：无探测目标可指，不发射（禁编造）
			}
			if probeTargetOverride != "" {
				sp.ProbeTargetAddr = probeTargetOverride
			} else {
				sp.ProbeTargetAddr = fmt.Sprintf("127.0.0.1:%d", vmHTTPPort)
			}
		}
		jobs = append(jobs, sp)
	}
	return jobs, nil
}

// ---- scrape_timeout 分档（，2026-11-29； 观察项立案） ----

// vmagent scrape_timeout 档位常量（唯一出处，禁魔法数散落）。
const (
	// vmTimeoutHeavyEntity 重实体 walk 面 job 的 scrape_timeout 档位（秒）。60s 给足重 walk
	// 余量（ 实证 10s 打穿）；对真实周期档（60/120/300/600s）经不变式封顶后仍严格小于周期。
	vmTimeoutHeavyEntity = 60
	// vmTimeoutLight 轻量 job 的 scrape_timeout 档位（秒）——维持现状 10s 口径不变。
	vmTimeoutLight = 10
)

// vmagentScrapeTimeoutTiers 模块 → scrape_timeout 档位（秒）显式登记表（ 分档依据，可审计）。
// 登记口径：job 对 entPhysicalIndex 索引的实体表整表 walk（传感器/DOM/风扇/电源/CPU/内存池表），
// 行数随设备物理实体数线性增长——大槽位 chassis 冷启动首 walk 可远超 10s（：华为 CE6857
// huawei_entity 300s job 单次 walk 打穿 10s 超时 → up=0、样本停旧）。未登记模块=轻量档
// （vmTimeoutLight）：walk 面不随实体数放大，10s 余量足够。新增重面模块只改本表（一处登记，
// vmagent_timeout_test.go 不变式扫描自动覆盖新 entry）。
var vmagentScrapeTimeoutTiers = map[string]int{
	// entity_health：RFC 3433 entPhySensorTable（行数=传感器实体数）＋ hrProcessorTable 整表 walk。
	"entity_health": vmTimeoutHeavyEntity,
	// huawei_entity：hwEntityState/hwEntityOpticalInfo/hwEntityFan 表＋entPhysicalTable 关联键整表
	// walk（行数=物理实体数； 实证模块）。
	"huawei_entity": vmTimeoutHeavyEntity,
	// cisco_entity：entSensorValue/EnvMon 温度/风扇/cempMemPool/cpmCPU 表＋关联键整表 walk。
	"cisco_entity": vmTimeoutHeavyEntity,
	// ruijie_entity：RUIJIE PROCESS/MEMORY/SYSTEM/FIBER 表整表 walk（行数随实体/端口数放大）。
	"ruijie_entity": vmTimeoutHeavyEntity,
	// entity_sensor_std：RFC 3433 entPhySensorTable＋entPhysicalTable 关联键整表 walk。
	"entity_sensor_std": vmTimeoutHeavyEntity,
}

// vmagentJobTimeout job 级 scrape_timeout（秒）—— 分档口径：
//  1. 档位=job 内最重模块的档位（同周期组把重实体模块与轻量模块并组——重模块在组即抬整 job）；
//     未登记模块落轻档（缺省保守：只对登记的重 walk 面放大，不误放大轻量面）。
//  2. 不变式（代码强制，非配置自觉）：timeout 必须严格小于 scrape_interval——按 interval/2 封顶
//     （min(档位, interval/2)）。300s job 重档落 60s；120s job 重档封到 60s；60s job 重档封到 30s。
//  3. 兜底：interval/2 整除为 0（interval<2 的退化输入，moduleInterval 实际产出 ≥60s）时钳 1s，
//     禁 timeout=0。
func vmagentJobTimeout(intervalSec int, modules []string) int {
	tier := vmTimeoutLight
	for _, m := range modules {
		if t, ok := vmagentScrapeTimeoutTiers[m]; ok && t > tier {
			tier = t
		}
	}
	if half := intervalSec / 2; tier > half {
		tier = half
	}
	if tier < 1 {
		tier = 1
	}
	return tier
}

// collectorEndpoint 采集器端点（目标实例所属主机管理 IP + 组件登记端口）。
// 端点指向覆盖优先（endpoints 线）：exporter 实例的指向覆盖（repo.OverrideForInstance 唯一
// 入口）压过派生——改指后重新生成即落新地址；无覆盖=现口径派生（mgmt_ip+注册表首口）。
// 平台只产「平台已知」的端点值；部署期可达性/端口归 WP-04 落盘预检。
func (s *Service) collectorEndpoint(plans []*DevicePlan) (string, string, error) {
	if len(plans) == 0 {
		return "", "", &ValidationError{Code: "bad_request", Message: "无设备计划"}
	}
	instID := plans[0].Device.CollectorInstanceID
	if instID == nil {
		return "", "", &ValidationError{Code: "collector_missing", Message: "设备未设采集归属（6.3.3）——禁生成悬空抓取配置"}
	}
	inst, err := s.DB.GetInstanceByID(*instID)
	if err != nil || inst == nil {
		return "", "", &ValidationError{Code: "instance_missing", Message: fmt.Sprintf("采集器实例 %d 不存在——缺 exporter 实例校验拦截（6.4.1）", *instID)}
	}
	if p, oerr := s.DB.OverrideForInstance(inst.HostID, inst.ID, inst.ComponentKey); oerr != nil {
		return "", "", oerr
	} else if p != nil {
		return p.Endpoint, inst.ComponentKey, nil
	}
	hostIP, err := s.DB.HostMgmtIP(inst.HostID)
	if err != nil {
		return "", "", err
	}
	comp, err := s.DB.GetComponentByKey(inst.ComponentKey)
	if err != nil || comp == nil {
		return "", "", &ValidationError{Code: "component_missing", Message: "采集器组件不在注册表"}
	}
	port := 0
	for _, p := range comp.Ports {
		if p.Port > 0 {
			port = p.Port
			break
		}
	}
	if port == 0 {
		return "", "", &ValidationError{Code: "port_missing", Message: fmt.Sprintf("组件 %s 未登记服务端口，无法产出对端地址（禁编造）", inst.ComponentKey)}
	}
	return fmt.Sprintf("%s:%d", hostIP, port), inst.ComponentKey, nil
}

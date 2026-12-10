package panelgen

// semantics.go —— 语义目录（《图元规格表》六节落码）。
//
// 语义 = 与采集器无关的「想看什么」（如主机 CPU 使用率）；每个语义按采集器
// 方言给一条查询配方：生成时拿所选数据源实查到的指标名核对 Requires，
// 底料不在就不提供该语义（不写死、不编造）。{job} 与 {rate} 在组装时替换。
// 首批以 node-exporter 指标名为锚，telegraf/categraf 给已确认同名/惯用名的
// 翻译；没有把握的方言条目宁可缺，不猜指标名。

import "strings"

// SemanticQuery 一个方言下的一条语义配方。
type SemanticQuery struct {
	Requires   []string // 必须真实存在的底料指标名
	Expr       string   // PromQL 模板（{job}、{rate} 占位）
	GroupLabel string   // 多对象分组标签（非空=可出 TopN/多仪表）
}

// Semantic 一条语义。
type Semantic struct {
	ID               string
	NameCN, NameEN   string
	Nature           Nature
	Unit             string // 覆盖 DecideFinish 的单位（空=按性质）
	Decimals         int    // -1=按性质缺省
	ThresholdProfile string // usage|fs|swap（百分比类覆盖缺省档案）
	Queries          map[string]SemanticQuery
}

// Semantics 首批语义目录（主机域，规格表六节 node-exporter 锚表＋两份翻译）。
var Semantics = []Semantic{
	{ID: "host_status", NameCN: "主机状态", NameEN: "Host Status", Nature: NatureStatus, Decimals: 0,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: nil, Expr: `up{job="{job}"}`},
			"telegraf":      {Requires: nil, Expr: `up{job="{job}"}`},
			"categraf":      {Requires: nil, Expr: `up{job="{job}"}`},
		}},
	{ID: "host_cpu_usage", NameCN: "CPU 使用率", NameEN: "CPU Usage", Nature: NaturePercent,
		Decimals: 1, ThresholdProfile: "usage",
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_cpu_seconds_total"},
				Expr: `100 * (1 - avg(rate(node_cpu_seconds_total{job="{job}",mode="idle"}[{rate}])))`},
			"telegraf": {Requires: []string{"cpu_usage_idle"},
				Expr: `100 - cpu_usage_idle{job="{job}",cpu="cpu-total"}`},
			"categraf": {Requires: []string{"cpu_usage_total"},
				Expr: `avg(cpu_usage_total{job="{job}"})`},
		}},
	{ID: "host_mem_usage", NameCN: "内存使用率", NameEN: "Memory Usage", Nature: NaturePercent,
		Decimals: 1, ThresholdProfile: "usage",
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_memory_MemAvailable_bytes", "node_memory_MemTotal_bytes"},
				Expr: `100 * (1 - (node_memory_MemAvailable_bytes{job="{job}"} / node_memory_MemTotal_bytes{job="{job}"}))`},
			"telegraf": {Requires: []string{"mem_used_percent"}, Expr: `mem_used_percent{job="{job}"}`},
			"categraf": {Requires: []string{"mem_used_percent"}, Expr: `mem_used_percent{job="{job}"}`},
		}},
	{ID: "host_mem_total", NameCN: "物理内存总量", NameEN: "Memory Total", Nature: NatureBytes, Decimals: 1,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_memory_MemTotal_bytes"},
				Expr: `node_memory_MemTotal_bytes{job="{job}"}`},
			"telegraf": {Requires: []string{"mem_total"}, Expr: `mem_total{job="{job}"}`},
		}},
	{ID: "host_mem_used", NameCN: "已用内存", NameEN: "Memory Used", Nature: NatureBytes, Decimals: 1,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_memory_MemAvailable_bytes", "node_memory_MemTotal_bytes"},
				Expr: `node_memory_MemTotal_bytes{job="{job}"} - node_memory_MemAvailable_bytes{job="{job}"}`},
			"telegraf": {Requires: []string{"mem_used"}, Expr: `mem_used{job="{job}"}`},
		}},
	{ID: "host_swap_usage", NameCN: "交换使用率", NameEN: "Swap Usage", Nature: NaturePercent,
		Decimals: 1, ThresholdProfile: "swap",
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_memory_SwapFree_bytes", "node_memory_SwapTotal_bytes"},
				Expr: `100 * (1 - (node_memory_SwapFree_bytes{job="{job}"} / node_memory_SwapTotal_bytes{job="{job}"}))`},
			"telegraf": {Requires: []string{"swap_used_percent"}, Expr: `swap_used_percent{job="{job}"}`},
		}},
	{ID: "host_disk_read_rate", NameCN: "磁盘读速率", NameEN: "Disk Read Rate", Nature: NatureRate, Decimals: 1,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_disk_read_bytes_total"},
				Expr: `sum(rate(node_disk_read_bytes_total{job="{job}"}[{rate}]))`},
			"telegraf": {Requires: []string{"diskio_read_bytes"},
				Expr: `sum(rate(diskio_read_bytes{job="{job}"}[{rate}]))`},
		}},
	{ID: "host_disk_write_rate", NameCN: "磁盘写速率", NameEN: "Disk Write Rate", Nature: NatureRate, Decimals: 1,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_disk_written_bytes_total"},
				Expr: `sum(rate(node_disk_written_bytes_total{job="{job}"}[{rate}]))`},
			"telegraf": {Requires: []string{"diskio_write_bytes"},
				Expr: `sum(rate(diskio_write_bytes{job="{job}"}[{rate}]))`},
		}},
	{ID: "host_net_recv_rate", NameCN: "网络接收速率", NameEN: "Network Receive Rate", Nature: NatureRate, Decimals: 1,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_network_receive_bytes_total"},
				Expr: `sum(rate(node_network_receive_bytes_total{job="{job}",device!~"lo|veth.*|docker.*|br-.*|cni.*|flannel.*"}[{rate}]))`},
			"telegraf": {Requires: []string{"net_bytes_recv"},
				Expr: `sum(rate(net_bytes_recv{job="{job}",interface!="lo"}[{rate}]))`},
		}},
	{ID: "host_net_send_rate", NameCN: "网络发送速率", NameEN: "Network Send Rate", Nature: NatureRate, Decimals: 1,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_network_transmit_bytes_total"},
				Expr: `sum(rate(node_network_transmit_bytes_total{job="{job}",device!~"lo|veth.*|docker.*|br-.*|cni.*|flannel.*"}[{rate}]))`},
			"telegraf": {Requires: []string{"net_bytes_sent"},
				Expr: `sum(rate(net_bytes_sent{job="{job}",interface!="lo"}[{rate}]))`},
		}},
	{ID: "host_fs_usage", NameCN: "文件系统使用率", NameEN: "Filesystem Usage", Nature: NaturePercent,
		Decimals: 1, ThresholdProfile: "fs",
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_filesystem_avail_bytes", "node_filesystem_size_bytes"},
				Expr:       `100 * (1 - (node_filesystem_avail_bytes{job="{job}",fstype!~"tmpfs|overlay|squashfs|vfat"} / node_filesystem_size_bytes{job="{job}",fstype!~"tmpfs|overlay|squashfs|vfat"}))`,
				GroupLabel: "mountpoint"},
			"telegraf": {Requires: []string{"disk_used_percent"},
				Expr: `disk_used_percent{job="{job}"}`, GroupLabel: "path"},
		}},
	{ID: "host_load1", NameCN: "系统负载（1 分钟）", NameEN: "Load (1m)", Nature: NaturePlain, Decimals: 2,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_load1"}, Expr: `node_load1{job="{job}"}`},
			"telegraf":      {Requires: []string{"system_load1"}, Expr: `system_load1{job="{job}"}`},
		}},
	{ID: "host_uptime", NameCN: "运行时长", NameEN: "Uptime", Nature: NatureSeconds, Decimals: 0,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_boot_time_seconds"},
				Expr: `time() - node_boot_time_seconds{job="{job}"}`},
			"telegraf": {Requires: []string{"system_uptime"}, Expr: `system_uptime{job="{job}"}`},
		}},
	{ID: "host_cpu_cores", NameCN: "CPU 核数", NameEN: "CPU Cores", Nature: NatureCounter, Decimals: 0,
		Queries: map[string]SemanticQuery{
			"node_exporter": {Requires: []string{"node_cpu_seconds_total"},
				Expr: `count(count(node_cpu_seconds_total{job="{job}",mode="idle"}) by (cpu))`},
			"telegraf": {Requires: []string{"system_n_cpus"}, Expr: `system_n_cpus{job="{job}"}`},
		}},
}

// LookupSemantic 按 ID 查语义。
func LookupSemantic(id string) (*Semantic, bool) {
	for i := range Semantics {
		if Semantics[i].ID == id {
			return &Semantics[i], true
		}
	}
	return nil, false
}

// DetectDialect 按一份实查指标名清单判采集器方言（判不出返回空）。
func DetectDialect(names []string) string {
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
		if strings.HasPrefix(n, "node_") {
			return "node_exporter"
		}
	}
	if set["cpu_usage_total"] && !set["cpu_usage_idle"] {
		return "categraf"
	}
	if set["cpu_usage_idle"] || set["mem_used_percent"] || set["system_load1"] {
		return "telegraf"
	}
	return ""
}

// AvailableSemantics 底料核对：方言配方存在且 Requires 全部实查在册才提供。
// 返回命中的语义与其方言配方（调用方据此拼语句）。
func AvailableSemantics(names []string) []struct {
	Semantic Semantic
	Dialect  string
	Query    SemanticQuery
} {
	dialect := DetectDialect(names)
	if dialect == "" {
		return nil
	}
	set := make(map[string]bool, len(names))
	for _, n := range names {
		set[n] = true
	}
	var out []struct {
		Semantic Semantic
		Dialect  string
		Query    SemanticQuery
	}
	for _, sem := range Semantics {
		q, ok := sem.Queries[dialect]
		if !ok {
			continue
		}
		miss := false
		for _, r := range q.Requires {
			if !set[r] {
				miss = true
				break
			}
		}
		if miss {
			continue
		}
		out = append(out, struct {
			Semantic Semantic
			Dialect  string
			Query    SemanticQuery
		}{sem, dialect, q})
	}
	return out
}

// FinishFor 语义的 finishing：性质缺省上叠语义自带单位/小数位/阈值档案。
func (s *Semantic) FinishFor(view string) Finish {
	f := DecideFinish(s.Nature, view)
	if s.Unit != "" {
		f.Unit = s.Unit
	}
	if s.Decimals >= 0 {
		f.Decimals = dec(s.Decimals)
	}
	if s.ThresholdProfile != "" && f.Kind == KindGaugePct {
		f.Thresholds = ThresholdProfile(s.ThresholdProfile)
	}
	return f
}

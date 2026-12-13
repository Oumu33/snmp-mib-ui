// seedgen —— 组件/关系清单生成器（WP-01 实物 1）。
//
// 职责：扫描源仓库 /root/zcode-run/src/Monitoring-deployment 的 config/ 实物目录，
// 与 docker-compose*.y*ml 交叉取证，生成 backend/seed/components.yaml。
//
// 对账口径（TASK.md）：扫出 15 = 入册 15，一件不许少；
// grafana、loki 标 optional；victoria-metrics 本体经 compose 在册；
// tempo 维持平台扩展注记条目（origin=platform_extension），登记于 DESIGN.md；
// pyroscope 随组件异常修复线（R-3）升格为完整注册条目（origin=platform_extension），
// 端口/探活/配置面为部署模板定版元数据，非源仓库实物扫描范围；
// categraf 2026-11-25 升格为平台扩展完整注册条目（本体可部署）；其采集插件配置仍由配置生成
// 四引擎产出，config_generation_targets 条目保留（采集配置生成链不变）。
//
// 组件清单本身来自目录扫描（SPEC 3.4：禁止手敲组件清单）；
// 每件组件的注册表元数据（display_name/role/category/tier/探活口径/生效方式）
// 按 SPEC 10.1 的定版口径逐件登记，compose 提供 image/ports/depends_on 实物证据。
//
// 服务→组件匹配策略（防串扰）：
//   - 主服务：registryMeta 显式指定（victoria-metrics → 服务名 victoriametrics），
//     或服务名与组件 key 精确相等；
//   - 伴生服务：其余因卷挂载/名称链接到该组件 config 目录的服务（如告警 webhook 适配器、
//     topology-exporter），只记入 scan_evidence 佐证，不并入组件的 image/ports/depends。
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// registryMeta —— SPEC 10.1 定版的组件注册表元数据（非实物数据，实物数据一律来自扫描）。
type registryMeta struct {
	DisplayName     string
	Role            string
	Category        string // storage|scrape|snmp|alert|log|tracing|profile|viz|probe|topology|agent_proxy
	Tier            string // core|standard|optional|extension
	Optional        bool
	DataModeApplies bool
	ProbeType       string // http_endpoint|tcp_port|process|metrics_up|none
	ProbeEndpoint   string
	ProbeVerified   bool // 探活口径是否已按官方原文核实（未核实一律 false）
	ProbeNote       string
	EffectMode      string // reload|restart|pending_verify（未核实一律 pending_verify）
	EffectNote      string
	PortsNote       string   // 端口口径备注（SPEC 10.1 各行注记）
	DependsNote     string   // 依赖口径备注（SPEC 语义依赖，与 compose 实物依赖合并呈现）
	ComposeServices []string // compose 主服务名显式指定（覆盖名称匹配）
	// ImageRef 官方容器镜像引用（扩展条目专用；2026-11-25 Docker 通道覆盖线登记，逐件实拉核验）。
	// 空=无官方镜像（如 topology 自研脚本、redfish-exporter 上游已更名），不许拿第三方镜像顶替。
	ImageRef string
	// PortProto 端口协议定版覆盖：compose 实物只给 tcp/udp 裸端口，HTTP 服务端点按探活口径
	// 定版标 http（selectHealthProbePort 取口依据）。与在库 components.yaml 2026-10-29 验收
	// 复审后的人工校准版逐位一致，生成器收编后不再手改。
	PortProto map[int]string
	// StaticPorts 静态端口定版（无 compose 实物端口处：扩展条目与源仓库 compose 未声明端口位的
	// 组件，端口为部署模板/平台生成产物定版元数据；buildComponent 与扫描端口合并去重落库）。
	StaticPorts []portEntry
	// StaticConfigFiles 扩展条目配置面（部署模板定版）。
	StaticConfigFiles []configFileEntry
	// DependsOnDrop 从 compose 实物合并来的依赖里剔除的组件键：源仓库 compose
	// 的 depends_on 是其演示栈口径，平台按组件独立部署、依赖面另有定版时在此
	// 剔除（如 vmagent 的写入目标 2026-11-25 起改由数据源关联决定，不再写死
	// 补齐 victoria-metrics——用户拍板「数据源统一」件）。
	DependsOnDrop []string
}

// registry —— SPEC 10.1 注册表口径（16 条实物：15 目录 + victoria-metrics）。
// tempo 维持扩展注记条目（designExtensionEntries）；pyroscope 为完整注册扩展条目（extensionRegistry）。
var registry = map[string]registryMeta{
	"victoria-metrics": {
		DisplayName: "VictoriaMetrics",
		Role:        "平台指标存储与查询底座（时序数据全部落此）",
		Category:    "storage", Tier: "core",
		ProbeType: "http_endpoint", ProbeEndpoint: "/health", ProbeVerified: true,
		ProbeNote:  "组件官方端点，GET /health 返回 OK",
		EffectMode: "pending_verify", EffectNote: "自身参数默认重启，不许假定热加载（SPEC 8.5）",
		PortProto:       map[int]string{8428: "http"},
		ComposeServices: []string{"victoriametrics"},
	},
	"vmagent": {
		DisplayName: "vmagent",
		Role:        "指标抓取与 remote write 转发：按平台下发的抓取配置周期抓取各 exporter 与组件端点，写入 VictoriaMetrics",
		Category:    "scrape", Tier: "core", DataModeApplies: false,
		ProbeType: "metrics_up", ProbeEndpoint: "/metrics",
		ProbeNote:  "自身 /metrics 可达且抓取目标 up 状态由 VM 侧核对",
		EffectMode: "reload", EffectNote: "2026-11-26 实测回填：改配置无自动重载（45s 未生效）、SIGHUP 后新 job 出现在 /targets——signal/SIGHUP 热重载（SPEC 8.5）",
		PortProto: map[int]string{8429: "http"},
		// 写入目标改由数据源关联（remote_write 选数据源）决定，向导不再自动
		// 补齐 victoria-metrics（2026-11-25 数据源统一，用户拍板）。
		DependsOnDrop: []string{"victoria-metrics"},
	},
	"snmp-exporter": {
		DisplayName: "SNMP Exporter",
		Role:        "SNMP 采集执行者：加载平台生成的 snmp.yml 采设备，被 vmagent 抓取（仅 pull 模式）",
		Category:    "snmp", Tier: "core",
		ProbeType: "http_endpoint", ProbeEndpoint: "/-/healthy",
		ProbeNote:  "待核实：未对齐官方文档前先用 TCP 9116 + /metrics 可读双条件",
		EffectMode: "restart", EffectNote: "snmp.yml 重启生效为定版；生成 diff 以 module 为粒度、下发与回滚以整文件为粒度（SPEC 8.5/6.4.2）",
		PortProto: map[int]string{9116: "http"},
	},
	"vmalert": {
		DisplayName: "vmalert",
		Role:        "读平台下发的规则文件周期评估，向 Alertmanager 发告警",
		Category:    "alert", Tier: "core",
		ProbeType: "http_endpoint", ProbeEndpoint: "/-/healthy",
		ProbeNote:  "待核实：规则状态面接口与指标名以实测原文对齐前不许写死进验收条件",
		EffectMode: "pending_verify", EffectNote: "规则重载行为待核实；规则改动的验证走 8.2 vmalert 变体",
		PortsNote: "8880 为状态面端口（待核实）",
		PortProto: map[int]string{8880: "http"},
	},
	"alertmanager": {
		DisplayName: "Alertmanager",
		Role:        "告警通知路由与发送（一期邮件/Webhook 渠道封顶）",
		Category:    "alert", Tier: "core",
		ProbeType: "http_endpoint", ProbeEndpoint: "/-/healthy",
		EffectMode: "pending_verify", EffectNote: "路由配置按重启处理至回填（SPEC 8.5）",
		PortProto: map[int]string{9093: "http"},
	},
	"telegraf": {
		DisplayName: "Telegraf",
		Role:        "通用采集器（SNMP 等多协议输入插件），平台为其生成采集配置；双模 pull/push 二选一",
		Category:    "scrape", Tier: "standard", DataModeApplies: true,
		ProbeType: "metrics_up", ProbeEndpoint: "/metrics",
		ProbeNote:  "pull 模式探活=输出端点 GET /metrics 200（真机/本机实测 2026-10-31：平台 configgen pull 产物 prometheus_client 监听 :9273，GET /metrics 200 真指标面；其余任意路径含 /health 均 200 返回插件横幅文本——兜底行为非健康语义，探活端点须钉 /metrics）；push 模式看 remote write 成功面",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortsNote: "9273（Prometheus 输出端点，pull 模式时启用——平台 configgen pull 产物定版 listen :9273，真机实测一致；源仓库 compose 无端口实物，静态登记）；push 模式无监听口",
		StaticPorts: []portEntry{
			{Port: 9273, Protocol: "http", Exposure: "平台生成配置定版（configgen pull 产物 outputs.prometheus_client listen :9273；源仓库 compose 无端口实物）——真机实测 2026-10-31 一致", Note: "prometheus_client 输出端点，GET /metrics"},
		},
		DependsNote: "数据面依赖按 data_mode 二选一：push→VictoriaMetrics；pull→vmagent（SPEC 10.1.5）",
	},
	"telegraf-gnmi": {
		DisplayName: "Telegraf gNMI",
		Role:        "gNMI 流式遥测采集（网络设备），与 telegraf 同系、独立部署单元；双模 pull/push 二选一",
		Category:    "scrape", Tier: "standard", DataModeApplies: true,
		ProbeType: "metrics_up", ProbeEndpoint: "/metrics",
		ProbeNote:  "pull 模式探活=输出端点 GET /metrics 200（探活语义同 telegraf：载体产物与 telegraf 逐字节全等、唯一差异 listen :9274——handover-data 线生成链取证；任意非 /metrics 路径同样 200 返回插件横幅文本，兜底行为非健康语义，探活端点钉 /metrics）；push 模式看 remote write 成功面",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortsNote: "9274（Prometheus 输出端点，pull 模式时启用——configgen 载体分派 telegraf :9273/telegraf-gnmi :9274（同机双件分口避免 bind 冲突）；真机实测钉值 内部台账 R-5、载体产物 diff 唯一差异 :9274，三证同向；源仓库 compose 无端口实物，静态登记）；push 模式无监听口",
		StaticPorts: []portEntry{
			{Port: 9274, Protocol: "http", Exposure: "平台生成配置定版（configgen 载体分派 outputs.prometheus_client listen :9274，与 telegraf :9273 同机分口；源仓库 compose 无端口实物）——真机实测钉值（R-5）+载体产物 diff 一致", Note: "prometheus_client 输出端点，GET /metrics"},
		},
		DependsNote: "数据面依赖按 data_mode 二选一（SPEC 10.1.5）",
	},
	"alloy": {
		DisplayName: "Alloy",
		Role:        "采集/转发管道（OTLP 等协议接收入口之一）",
		Category:    "agent_proxy", Tier: "standard",
		ProbeType: "http_endpoint", ProbeEndpoint: "/-/ready",
		ProbeNote:  "待核实",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortProto: map[int]string{12345: "http"},
		PortsNote: "4317（OTLP gRPC）、4318（OTLP HTTP）、12345（自身 UI/指标，待核实）；与 tempo 扩展条目 OTLP 接收同机互斥（部署预检必查）",
	},
	"blackbox-exporter": {
		DisplayName: "Blackbox Exporter",
		Role:        "主动拨测：HTTP/TCP/ICMP 探活目标可达性",
		Category:    "probe", Tier: "standard",
		ProbeType: "http_endpoint", ProbeEndpoint: "/-/healthy",
		ProbeNote:  "待核实",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortProto: map[int]string{9115: "http"},
	},
	// node-exporter：源仓库 compose 已有服务（prom/node-exporter，9100:9100，
	// host 卷挂载 /proc /sys / 供主机指标采集）——2026-11-26 用户拍板立为
	// 第 28 个组件，与其他 exporter 同规格。配置面=--web.config.file 的
	// web.yml（TLS/基础认证，可空跑）。
	"node-exporter": {
		DisplayName: "Node Exporter",
		Role:        "Linux 主机指标采集（CPU/内存/磁盘/网络/文件系统），Prometheus 官方 exporter",
		Category:    "scrape", Tier: "standard",
		ProbeType:  "metrics_up",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortsNote: "9100（源仓库 compose 实物 9100:9100）",
		PortProto: map[int]string{9100: "http"},
		StaticConfigFiles: []configFileEntry{
			{Name: "web.yml", Format: "yaml"},
		},
	},
	"ipmi-exporter": {
		DisplayName: "IPMI Exporter",
		Role:        "服务器 IPMI 带外采集（电源/温度/风扇等硬件遥测）",
		Category:    "scrape", Tier: "standard",
		ProbeType:  "metrics_up",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortsNote: "9290（待核实）",
		PortProto: map[int]string{9290: "http"},
	},
	"redfish-exporter": {
		DisplayName: "Redfish Exporter",
		Role:        "服务器 Redfish 带外采集（与 ipmi 同域、新接口）",
		Category:    "scrape", Tier: "standard",
		ProbeType:  "metrics_up",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortsNote: "9610（待核实）",
		PortProto: map[int]string{9610: "http"},
	},
	"topology": {
		DisplayName: "Topology Exporter",
		Role:        "LLDP/NDP/LNP 三源邻居发现，全量快照推送平台导入 API（拓扑唯一事实源为平台落库快照，SPEC 7.5）",
		Category:    "topology", Tier: "standard",
		ProbeType:  "process",
		ProbeNote:  "进程存活 + 平台侧收到快照的批次时间判活（快照新鲜度）",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortsNote:   "无对外监听（主动出站推送）；源仓库 compose 另含 topology-exporter 指标端点 9700（素材口径，登记时补录来源）",
		PortProto:   map[int]string{9700: "http"},
		DependsNote: "监控主机侧 SNMP 可达被发现设备；推送目标为平台导入 API",
	},
	"syslog-ng": {
		DisplayName: "syslog-ng",
		Role:        "日志接入主通道：接收设备 syslog、结构化落盘交接给平台摄入器（平台原生日志链的入口，与 promtail 文件采集定位不同）",
		Category:    "log", Tier: "standard",
		ProbeType:  "process",
		ProbeNote:  "进程存活 + 平台摄入器偏移推进可证",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
	},
	"promtail": {
		DisplayName: "Promtail",
		Role:        "文件日志采集转发；源定位为推 Loki，Loki 降为 optional 后写入目标悬空，处置口径见 SPEC 10.1.4（关闭前不许画成在用）",
		Category:    "log", Tier: "standard",
		ProbeType: "http_endpoint", ProbeEndpoint: "/ready",
		ProbeNote:  "待核实",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填",
		PortsNote: "9080（HTTP 状态/探活口，平台模板 http_listen_port 定版）",
		StaticPorts: []portEntry{
			{Port: 9080, Protocol: "http", Exposure: "平台模板定版（promtail.yml server.http_listen_port=9080；源仓库 compose 无端口实物）", Note: "HTTP 状态端点，GET /ready 探活"},
		},
		DependsNote: "写入目标悬空风险登记中（SPEC 10.1.4），关闭前部署单须带警告级提示",
	},
	"grafana": {
		DisplayName: "Grafana",
		Role:        "可视化看板组件（部署选项）；平台默认看图为原生实现，平台功能完整性不依赖本组件",
		Category:    "viz", Tier: "optional", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/api/health", ProbeVerified: true,
		EffectMode: "pending_verify", EffectNote: "待核实、按重启处理、下发锁定（SPEC 8.5）",
		PortProto:   map[int]string{3000: "http"},
		DependsNote: "数据源经 provisioning 声明式下发指向 VictoriaMetrics；凭据走引用注入不许明文",
	},
	"loki": {
		DisplayName: "Loki",
		Role:        "日志存储与查询组件（部署选项）；平台原生日志功能不依赖它（两层规则，SPEC 1.4）",
		Category:    "log", Tier: "optional", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/ready",
		EffectMode: "pending_verify", EffectNote: "待核实、按重启处理、下发锁定（SPEC 8.5）",
		PortProto: map[int]string{3100: "http"},
	},
}

// configGenerationTargets —— 配置生成目标（非组件注册表条目，SPEC 10.1.3）。
type genTarget struct {
	Key  string `yaml:"key"`
	Note string `yaml:"note"`
}

var configGenerationTargets = []genTarget{
	{Key: "categraf", Note: "平台生成配置可输出的采集器目标（snmp.yml/telegraf/categraf/vmagent scrape 四引擎之一）；2026-11-25 本体已升格为平台扩展完整注册条目（extensionRegistry，可经平台部署），本条保留为采集插件配置生成目标（conf/input.snmp/snmp.toml，external_generation_target 载体不变）；数据面双模口径与 telegraf 相同（SPEC 10.1.3/10.1.5）"},
}

// designExtensionEntries —— 平台扩展注记条目（origin=platform_extension，登记于 DESIGN.md，非本次实物）。
var designExtensionEntries = []genTarget{
	{Key: "tempo", Note: "分布式追踪后端（LGTMP 的 T 位），平台扩展条目、optional；在册仅表示可经平台部署引擎部署，平台不接入其数据、不开发其消费面；设计登记于 DESIGN.md"},
}

// extensionRegistry —— 升格为完整注册条目的平台扩展组件（origin=platform_extension，非源仓库实物）。
// 2026-11-18 用户拍板补注册 VictoriaMetrics 全家桶四件：集群三件套 vminsert/vmselect/vmstorage
// 与 vmauth（版本集与 victoria-metrics 锁版同集，digest 逐行实算回填前为 digest_pending）。
// 端口/探活/配置面为部署模板定版元数据：pyroscope 随组件异常修复线（R-3）补齐部署模板，
// gRPC 定版 9097（默认 9095 与 Loki gRPC 相撞——真机实测登记），metastore 地址指向自身 gRPC。
var extensionRegistry = map[string]registryMeta{
	// categraf（2026-11-25 用户拍板升格：从「只生成采集配置、本体自备」改为正式可部署组件）：
	// 官方镜像 flashcatcloud/categraf；端口 20090 为 [http] 段监听口（部署模板显式开启）。
	// 探活口径 2026-11-26 专线实测回填（host-a docker 单真部署）：该口径下 HTTP 服务仅
	// /ping 回 200，/、/metrics、/debug/pprof/、/health 均 404（/metrics 需另配 writer 才
	// 暴露，非本体存活信号）——探活端点定版 /ping，ProbeVerified=true。
	// 采集插件配置仍由配置生成链产出（config_generation_targets 保留）。
	"categraf": {
		DisplayName: "Categraf",
		ImageRef:    "flashcatcloud/categraf",
		Role:        "通用采集器（插件化，平台为其生成 SNMP 插件配置）；双模 pull/push 二选一（平台扩展条目）",
		Category:    "scrape", Tier: "extension", Optional: true, DataModeApplies: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/ping", ProbeVerified: true,
		ProbeNote:  "2026-11-26 实测回填：[http] :20090 仅 /ping 回 200（存活信号）；/metrics 在该口径下 404，不作探活端点",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）",
		PortsNote: "20090（HTTP 探活口，部署模板 [http] 段定版监听；2026-11-26 实测 /ping 200）",
		StaticPorts: []portEntry{
			{Port: 20090, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：[http] 段监听口，探活 /ping（2026-11-26 实测）"},
		},
		StaticConfigFiles: []configFileEntry{
			{Name: "config.toml", Format: "toml"},
		},
		DependsNote: "数据面依赖按 data_mode 二选一（SPEC 10.1.5）；push 写入目标在 config.toml [[writers]] 段",
	},
	"prometheus": {
		DisplayName: "Prometheus",
		ImageRef:    "prom/prometheus",
		Role:        "Prometheus 监控系统本体：抓取与存储指标、提供 PromQL 查询，并可作 remote-write 接收端（平台扩展条目）",
		Category:    "storage", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/-/healthy", ProbeVerified: true,
		ProbeNote:  "官方就绪端点 /-/healthy（2026-11-25 双通道部署实测：docker/systemd 均 200、平台探活双数据源 up，回填核实）",
		EffectMode: "pending_verify", EffectNote: "配置重载行为未回填前按重启处理（SPEC 8.5）",
		PortsNote: "9090（HTTP/UI/查询/remote-write 接收，官方默认）",
		StaticPorts: []portEntry{
			{Port: 9090, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：官方默认 HTTP 口"},
		},
		StaticConfigFiles: []configFileEntry{
			{Name: "prometheus-server.yml", Format: "yaml"},
		},
	},
	"pyroscope": {
		DisplayName: "Pyroscope",
		ImageRef:    "grafana/pyroscope",
		Role:        "持续剖析后端（LGTMP 的 P 位）：接收与查询应用性能剖析数据（平台扩展条目）；平台剖析功能由按需 pprof 原生实现，与此组件无关",
		Category:    "profile", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/ready",
		ProbeNote:  "待核实（probe-verification 核实表 16 件之外，部署后按实测回填）；/ready 为官方就绪端点，未核实前引擎按已登记 fallback（/metrics 200）执行",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）",
		PortsNote: "4040（HTTP/UI/接收，官方默认）；9097（gRPC，部署模板定版——默认 9095 与 Loki gRPC 相撞，R-3 实测登记；metastore 地址定版指向自身 gRPC 127.0.0.1:9097）",
		StaticPorts: []portEntry{
			{Port: 4040, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：官方默认 HTTP/UI/接收口"},
			{Port: 9097, Protocol: "tcp", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：gRPC 口——官方默认 9095 与 Loki gRPC 相撞，R-3 实测登记"},
		},
		StaticConfigFiles: []configFileEntry{
			{Name: "pyroscope.yaml", Format: "yaml"},
		},
	},
	"vminsert": {
		DisplayName: "vminsert",
		ImageRef:    "victoriametrics/vminsert",
		Role:        "VictoriaMetrics 集群写入组件：将 vmagent 等采集端的 remote-write 写入按租户与哈希分发至各 vmstorage 节点（平台扩展条目，集群包内 vminsert-prod）",
		Category:    "storage", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/health",
		ProbeNote:  "待核实（probe-verification 核实表之外，部署后按实测回填）；/health 为 VictoriaMetrics 族二进制通用就绪端点，未核实前引擎按已登记 fallback（/metrics 200）执行",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）",
		PortsNote: "8480（HTTP 写入/状态，官方默认）；与 vmstorage 的内部 RPC 口 8400 由 vmstorage 侧监听（见 vmstorage 条目）",
		StaticPorts: []portEntry{
			{Port: 8480, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：官方默认 HTTP 写入与状态口"},
		},
	},
	"vmselect": {
		DisplayName: "vmselect",
		ImageRef:    "victoriametrics/vmselect",
		Role:        "VictoriaMetrics 集群查询组件：接收 PromQL/MetricsQL 查询、向各 vmstorage 节点扇出并聚合结果（平台扩展条目，集群包内 vmselect-prod）",
		Category:    "storage", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/health",
		ProbeNote:  "待核实（probe-verification 核实表之外，部署后按实测回填）；/health 为 VictoriaMetrics 族二进制通用就绪端点，未核实前引擎按已登记 fallback（/metrics 200）执行",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）",
		PortsNote: "8481（HTTP 查询/UI，官方默认）；与 vmstorage 的内部 RPC 口 8401 由 vmstorage 侧监听（见 vmstorage 条目）",
		StaticPorts: []portEntry{
			{Port: 8481, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：官方默认 HTTP 查询口"},
		},
	},
	"vmstorage": {
		DisplayName: "vmstorage",
		ImageRef:    "victoriametrics/vmstorage",
		Role:        "VictoriaMetrics 集群存储组件：落盘保存时序数据，响应 vminsert 写入与 vmselect 查询（平台扩展条目，集群包内 vmstorage-prod）",
		Category:    "storage", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/health",
		ProbeNote:  "待核实（probe-verification 核实表之外，部署后按实测回填）；/health 为 VictoriaMetrics 族二进制通用就绪端点，未核实前引擎按已登记 fallback（/metrics 200）执行",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）；数据目录变更须走部署计划显式登记",
		PortsNote: "8482（HTTP 管理/探活，官方默认）；8400（vminsert 写入 RPC）；8401（vmselect 查询 RPC）",
		StaticPorts: []portEntry{
			{Port: 8482, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：官方默认 HTTP 管理口"},
			{Port: 8400, Protocol: "tcp", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：vminsert 写入 RPC 口"},
			{Port: 8401, Protocol: "tcp", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：vmselect 查询 RPC 口"},
		},
	},
	"vmauth": {
		DisplayName: "vmauth",
		ImageRef:    "victoriametrics/vmauth",
		Role:        "VictoriaMetrics 鉴权与负载代理：集群（及单机）的统一入口，按 auth 配置做用户鉴权、租户路由与后端负载均衡（平台扩展条目，vmutils 包内 vmauth-prod）",
		Category:    "agent_proxy", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/health",
		ProbeNote:  "待核实（probe-verification 核实表之外，部署后按实测回填）；/health 为 VictoriaMetrics 族二进制通用就绪端点，未核实前引擎按已登记 fallback（/metrics 200）执行",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）；auth 配置变更的热加载口径未核实前不假定",
		PortsNote: "8427（HTTP 代理入口，官方默认）",
		StaticPorts: []portEntry{
			{Port: 8427, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：官方默认 HTTP 代理入口"},
		},
	},
	"victoria-logs": {
		DisplayName: "VictoriaLogs",
		ImageRef:    "victoriametrics/victoria-logs",
		Role:        "VictoriaMetrics 族日志存储与查询后端（LogsQL）：接收日志写入、落盘存储与查询，VM 原生日志栈（平台扩展条目，独立仓 VictoriaMetrics/VictoriaLogs 的 victoria-logs-prod；独立版本线）",
		Category:    "log", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/health",
		ProbeNote:  "待核实（probe-verification 核实表之外，部署后按实测回填）；/health 为 VictoriaMetrics 族二进制通用就绪端点，未核实前引擎按已登记 fallback（/metrics 200）执行",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）",
		PortsNote: "9428（HTTP 写入/查询/UI，官方默认）",
		StaticPorts: []portEntry{
			{Port: 9428, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物）：官方默认 HTTP 写入/查询口"},
		},
	},
	"vmbackup": {
		DisplayName: "vmbackup",
		ImageRef:    "victoriametrics/vmbackup",
		Role:        "VictoriaMetrics 备份工具：将 vmstorage/单机版数据目录做快照备份至本地或 S3/GCS/Azure 兼容对象存储（平台扩展条目，vmutils 包内 vmbackup-prod）；一次性任务型工具、非常驻服务",
		Category:    "storage", Tier: "extension", Optional: true,
		ProbeType: "none", ProbeEndpoint: "",
		ProbeNote:  "无常驻进程与监听端口（一次性任务型工具）：存活/成功口径=任务退出码 0 与产物校验，不走端点探活",
		EffectMode: "pending_verify", EffectNote: "一次性任务型工具，无参数热加载语义；按任务执行处理（SPEC 8.5 不适用常驻口径）",
		PortsNote: "无监听端口（一次性任务型工具）",
	},
	"vmrestore": {
		DisplayName: "vmrestore",
		ImageRef:    "victoriametrics/vmrestore",
		Role:        "VictoriaMetrics 恢复工具：将 vmbackup 产物恢复至 vmstorage/单机版数据目录（平台扩展条目，vmutils 包内 vmrestore-prod）；一次性任务型工具、非常驻服务，恢复目标目录须为空目录口径按官方文档执行",
		Category:    "storage", Tier: "extension", Optional: true,
		ProbeType: "none", ProbeEndpoint: "",
		ProbeNote:  "无常驻进程与监听端口（一次性任务型工具）：存活/成功口径=任务退出码 0 与产物校验，不走端点探活",
		EffectMode: "pending_verify", EffectNote: "一次性任务型工具，无参数热加载语义；按任务执行处理（SPEC 8.5 不适用常驻口径）",
		PortsNote: "无监听端口（一次性任务型工具）",
	},
	"vmctl": {
		DisplayName: "vmctl",
		ImageRef:    "victoriametrics/vmctl",
		Role:        "VictoriaMetrics 数据迁移工具：在 VictoriaMetrics 单机/集群与 Prometheus/InfluxDB 等兼容后端之间迁移时序数据（平台扩展条目，vmutils 包内 vmctl-prod）；一次性任务型工具、非常驻服务",
		Category:    "storage", Tier: "extension", Optional: true,
		ProbeType: "none", ProbeEndpoint: "",
		ProbeNote:  "无常驻进程与监听端口（一次性任务型工具）：存活/成功口径=任务退出码 0 与产物校验，不走端点探活",
		EffectMode: "pending_verify", EffectNote: "一次性任务型工具，无参数热加载语义；按任务执行处理（SPEC 8.5 不适用常驻口径）",
		PortsNote: "无监听端口（一次性任务型工具）",
	},
	// nightingale（2026-11-27 用户拍板补注册， 第 29 个组件）：官方镜像 flashcatcloud/nightingale；
	// 端口/探活/配置面为部署模板定版元数据（官方 v9.4.0 发布物 etc/config.toml 与 compose-bridge 实物）。
	// 依赖关系定版：MySQL＋Redis 与夜莺成组一单部署（同单下发、整组回滚）——MySQL/Redis 为组伴生
	// 服务（组 compose 一单三服务），非独立注册组件（不计组件总数），依赖关系写入 depends_note。
	// 首启自动建表（n9e 自动迁移，无人工 SQL）；默认管理员口令强制改（官方默认 root.2020，
	// 发布物 initsql 实物在案）；部署完成后自动登记 VictoriaMetrics 数据源。
	"nightingale": {
		DisplayName: "Nightingale",
		ImageRef:    "flashcatcloud/nightingale",
		Role:        "观测告警一体化平台（指标告警/看板/事件）：以平台 VictoriaMetrics 为指标数据源，提供告警规则评估、通知路由与可视化（平台扩展条目）",
		Category:    "alert", Tier: "extension", Optional: true,
		ProbeType: "http_endpoint", ProbeEndpoint: "/metrics",
		ProbeNote:  "待核实（probe-verification 核实表之外，部署后按实测回填）；/metrics 为官方 ExposeMetrics 缺省暴露位（etc/config.toml 实物），未核实前引擎按已登记 fallback（/metrics 200）执行",
		EffectMode: "pending_verify", EffectNote: "按重启处理至回填（SPEC 8.5）",
		PortsNote: "17000（HTTP/UI/API，官方 etc/config.toml [HTTP] Port=17000）；20090（ibex RPC 接收，官方 compose-bridge 实物端口）",
		StaticPorts: []portEntry{
			{Port: 17000, Protocol: "http", Exposure: "部署模板定版（平台扩展条目，无 compose 实物登记）：官方 etc/config.toml [HTTP] 缺省监听口（探活 /metrics 口径待实测回填）"},
			{Port: 20090, Protocol: "tcp", Exposure: "部署模板定版（平台扩展条目）：官方 compose-bridge 实物端口（ibex RPC 接收，[Ibex] RPCListen 缺省段同值）"},
		},
		StaticConfigFiles: []configFileEntry{
			{Name: "config.toml", Format: "toml"},
		},
		DependsNote: "MySQL＋Redis 与夜莺成组一单部署（ 定版：同单下发、整组回滚，不留半成品）——MySQL/Redis 为组伴生服务（组 compose 内自动建库、首启自动建表），非独立注册组件；指标数据源=平台 VictoriaMetrics（部署完成后自动登记进夜莺，不许人工界面配置）",
	},
}

// serviceAlias —— compose 服务名 → 组件 key 别名（compose 服务名与组件 key 不一致处）。
var serviceAlias = map[string]string{
	"victoriametrics": "victoria-metrics",
}

// ---- compose 解析（最小结构） ----

type composeFile struct {
	Services map[string]composeService `yaml:"services"`
}

type composeService struct {
	Image string `yaml:"image"`
	Build *struct {
		Context    string `yaml:"context"`
		Dockerfile string `yaml:"dockerfile"`
	} `yaml:"build"`
	Ports     []string `yaml:"ports"`
	DependsOn []string `yaml:"depends_on"`
	Volumes   []string `yaml:"volumes"`
	Command   strList  `yaml:"command"`
}

// strList 兼容 compose 中 command 的标量与列表两种写法（Loki 等服务用标量）。
type strList []string

func (l *strList) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*l = []string{node.Value}
		return nil
	}
	var out []string
	if err := node.Decode(&out); err != nil {
		return err
	}
	*l = out
	return nil
}

// ---- 产出结构（components.yaml schema） ----

type outDoc struct {
	SchemaVersion           int                    `yaml:"schema_version"`
	GeneratedAt             string                 `yaml:"generated_at"`
	Generator               string                 `yaml:"generator"`
	ReconciliationRule      string                 `yaml:"reconciliation_rule"`
	Source                  sourceInfo             `yaml:"source"`
	Scan                    scanInfo               `yaml:"scan"`
	Components              []outComponent         `yaml:"components"`
	ComposeInventory        []composeInventoryItem `yaml:"compose_inventory"`
	ConfigGenerationTargets []genTarget            `yaml:"config_generation_targets"`
	DesignExtensionEntries  []genTarget            `yaml:"design_extension_entries"`
	Reconciliation          reconciliation         `yaml:"reconciliation"`
}

type sourceInfo struct {
	RepoRoot     string   `yaml:"repo_root"`
	ConfigDir    string   `yaml:"config_dir"`
	ComposeFiles []string `yaml:"compose_files"`
}

type scanInfo struct {
	ConfigDirCount       int      `yaml:"config_dir_count"`
	ConfigDirs           []string `yaml:"config_dirs"`
	ComposeFileCount     int      `yaml:"compose_file_count"`
	ComposeServiceCount  int      `yaml:"compose_service_count"`
	UnparsedComposeFiles []string `yaml:"unparsed_compose_files,omitempty"`
}

type portEntry struct {
	Port     int    `yaml:"port"`
	Protocol string `yaml:"protocol"`
	Exposure string `yaml:"exposure"`
	Note     string `yaml:"note,omitempty"`
}

type configFileEntry struct {
	Name   string `yaml:"name"`
	Format string `yaml:"format"`
}

type evidence struct {
	ConfigDir     string   `yaml:"config_dir,omitempty"`
	Files         []string `yaml:"files,omitempty"`
	PrimaryRefs   []string `yaml:"primary_compose_refs"`
	CompanionRefs []string `yaml:"companion_compose_refs,omitempty"`
	ComposeVols   []string `yaml:"compose_volume_links,omitempty"`
	Command       []string `yaml:"compose_command,omitempty"`
}

type outComponent struct {
	Key             string            `yaml:"key"`
	Name            string            `yaml:"name"`
	DisplayName     string            `yaml:"display_name"`
	Role            string            `yaml:"role"`
	Origin          string            `yaml:"origin"`
	Tier            string            `yaml:"tier"`
	Optional        bool              `yaml:"optional"`
	Category        string            `yaml:"category"`
	DataModeApplies bool              `yaml:"data_mode_applies"`
	Image           *imageInfo        `yaml:"image,omitempty"`
	SourceBuild     *buildInfo        `yaml:"source_build,omitempty"`
	ComposeServices []string          `yaml:"compose_services"`
	Ports           []portEntry       `yaml:"ports"`
	PortsNote       string            `yaml:"ports_note,omitempty"`
	DependsOn       []string          `yaml:"depends_on"`
	DependsNote     string            `yaml:"depends_note,omitempty"`
	HealthProbe     probeInfo         `yaml:"health_probe"`
	ConfigFiles     []configFileEntry `yaml:"config_files"`
	EffectMode      string            `yaml:"effect_mode"`
	EffectNote      string            `yaml:"effect_note"`
	Versions        []versionInfo     `yaml:"versions"`
	ScanEvidence    evidence          `yaml:"scan_evidence"`
}

type imageInfo struct {
	Ref        string `yaml:"ref"`
	SourceTag  string `yaml:"source_tag"`
	DigestPend bool   `yaml:"digest_pending"`
	Note       string `yaml:"note"`
}

type buildInfo struct {
	Context    string `yaml:"context"`
	Dockerfile string `yaml:"dockerfile"`
	Note       string `yaml:"note"`
}

type probeInfo struct {
	Type     string `yaml:"type"`
	Endpoint string `yaml:"endpoint,omitempty"`
	Verified bool   `yaml:"verified"`
	Note     string `yaml:"note"`
}

type versionInfo struct {
	Version     string `yaml:"version"`
	ImageDigest string `yaml:"image_digest"`
	// ImageDigestOCI 镜像 manifest 摘要锁定（混合部署线 2026-11-01；bare 64 位 hex，与
	// image_digest 同护栏。取值=docker pull 时 RepoDigests 记录的 manifest list 摘要，
	// 证据=registry API 双源 Docker-Content-Digest 实测；空=该版本未锁定镜像，docker 通道拒绝）。
	ImageDigestOCI string `yaml:"image_digest_oci,omitempty"`
	DigestPend     bool   `yaml:"digest_pending"`
	// VerifyStatus 三方验态（返工书 12；0015 列）：verified=版本号与 upstream release tag 存在性、
	// 资产文件名、落库 sha256 与官方资产实算值三对证据一致；pending_verify=未验或验不过
	// （原因入 note 逐行注记，禁整表批量翻转）。词表护栏下方统一执行。
	VerifyStatus string `yaml:"verify_status"`
	Note         string `yaml:"note"`
}

type composeInventoryItem struct {
	Service    string   `yaml:"service"`
	Image      string   `yaml:"image,omitempty"`
	Ports      []string `yaml:"ports,omitempty"`
	DependsOn  []string `yaml:"depends_on,omitempty"`
	LinkedDirs []string `yaml:"linked_config_dirs,omitempty"`
	PrimaryOf  string   `yaml:"primary_of,omitempty"`
	Note       string   `yaml:"note,omitempty"`
}

type reconciliation struct {
	ScannedDirs               int      `yaml:"scanned_config_dirs"`
	RegisteredFromDirs        int      `yaml:"registered_from_config_dirs"`
	SeedComponentsTotal       int      `yaml:"seed_components_total"`
	Match                     bool     `yaml:"match"`
	ComposeRegistered         []string `yaml:"compose_registered_components"`
	DesignExtensionRegistered []string `yaml:"design_extension_entries_in_design"`
	ConfigGenerationTargets   []string `yaml:"config_generation_targets"`
	Statement                 string   `yaml:"statement"`
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "seedgen:", err)
		os.Exit(1)
	}
}

// seedComponentsTotalExpected 组件总数对账断言（SPEC 3.4 对账口径； 第 29 组件
// nightingale 入册后 28→29——新增组件须同批改此断言，禁断言漂移）。
const seedComponentsTotalExpected = 29

// allowDigestPendingEntry digest_pending 行的台账准入（修复三·多版本未验位）：
// 验态必须 pending_verify（未验不冒充已验）、note 必须逐行注明 pending 原因；
// version 必填。无据的不许借道成 verified。
func allowDigestPendingEntry(key string, v versionInfo) error {
	if v.Version == "" {
		return fmt.Errorf("digest_pending 条目缺版本号: %s", key)
	}
	if v.VerifyStatus != "pending_verify" {
		return fmt.Errorf("digest_pending 条目验态必须 pending_verify（禁未验冒充已验）: %s %s %q", key, v.Version, v.VerifyStatus)
	}
	if strings.TrimSpace(v.Note) == "" {
		return fmt.Errorf("digest_pending 条目必须 note 注明原因: %s %s", key, v.Version)
	}
	return nil
}

// locksDoc 版本锁定台账（-locks 输入；与 components.yaml 同目录 version-locks.yaml）。
// 口径：每条必须有 版本号+官方来源+sha256 三元组且逐条对上 prep 台账证据，无据不编（文件头注记全文）。
type locksDoc struct {
	Locks []struct {
		Key      string        `yaml:"key"`
		Versions []versionInfo `yaml:"versions"`
	} `yaml:"locks"`
}

func main() {
	src := flag.String("src", "/root/zcode-run/src/Monitoring-deployment", "源仓库根目录")
	out := flag.String("out", "", "输出 components.yaml 路径（默认 backend/seed/components.yaml）")
	locksPath := flag.String("locks", "", "版本锁定台账路径（默认与输出同目录 version-locks.yaml；文件缺失即报错，防再生成丢锁）")
	flag.Parse()

	configDir := filepath.Join(*src, "config")
	entries, err := os.ReadDir(configDir)
	must(err)

	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	if len(dirs) == 0 {
		must(fmt.Errorf("config/ 下未扫到任何目录: %s", configDir))
	}

	// 扫 compose 文件（容错：源仓库个别 compose 文件实为含部署步骤散文的素材文档，
	// 非严格 YAML；解析失败的记入 unparsed_compose_files 台账，不影响以 config/ 目录为准的对账）
	composePaths, err := filepath.Glob(filepath.Join(*src, "docker-compose*.y*ml"))
	must(err)
	sort.Strings(composePaths)
	composes := map[string]composeFile{} // file → parsed
	serviceToFile := map[string]string{} // service → file
	var unparsedCompose []string
	// 固定顺序：主 compose 文件优先登记服务归属，其余文件按名排序（服务重名时以先登记者为准）
	ordered := orderComposeFirst(composePaths, filepath.Join(*src, "docker-compose.yaml"))
	for _, p := range ordered {
		b, err := os.ReadFile(p)
		must(err)
		var cf composeFile
		if err := yaml.Unmarshal(b, &cf); err != nil || len(cf.Services) == 0 {
			rel, _ := filepath.Rel(*src, p)
			unparsedCompose = append(unparsedCompose, rel)
			continue
		}
		rel, _ := filepath.Rel(*src, p)
		composes[rel] = cf
		for svc := range cf.Services {
			if _, taken := serviceToFile[svc]; !taken {
				serviceToFile[svc] = rel
			}
		}
	}

	// 卷挂载 → config 目录链接（佐证用）
	serviceDirs := map[string][]string{}
	for _, cf := range composes {
		for svc, s := range cf.Services {
			for _, v := range s.Volumes {
				for _, d := range dirs {
					if strings.Contains(v, "./config/"+d+"/") || strings.Contains(v, "./config/"+d+":") {
						serviceDirs[svc] = appendUnique(serviceDirs[svc], d)
					}
				}
			}
		}
	}
	// 名称直配兜底（最长前缀优先：telegraf-gnmi 优先于 telegraf）
	for svc := range serviceToFile {
		best := ""
		for _, d := range dirs {
			if svc == d || strings.HasPrefix(svc, d+"-") || strings.HasPrefix(svc, d+"_") {
				if len(d) > len(best) {
					best = d
				}
			}
		}
		if best != "" {
			serviceDirs[svc] = appendUnique(serviceDirs[svc], best)
		}
	}
	// 主服务判定：显式指定 > 精确同名 > 派生名（非其他组件 key、目录链接含本组件）> 单目录链接
	primaryOf := map[string]string{} // service → component key（仅主服务）
	claimed := map[string]bool{}
	for key, meta := range registry {
		if len(meta.ComposeServices) > 0 {
			for _, svc := range meta.ComposeServices {
				if _, ok := serviceToFile[svc]; ok && !claimed[svc] {
					primaryOf[svc] = key
					claimed[svc] = true
				}
			}
		}
	}
	for key := range registry {
		if _, ok := serviceToFile[key]; ok && !claimed[key] {
			primaryOf[key] = key
			claimed[key] = true
		}
	}
	for _, key := range sortedKeys(registry) {
		if primaryAssigned(primaryOf, key) {
			continue
		}
		best := ""
		for svc := range serviceToFile {
			if claimed[svc] {
				continue
			}
			if !(strings.HasPrefix(svc, key+"-") || strings.HasPrefix(svc, key+"_")) {
				continue
			}
			if isRegistryKey(svc) {
				continue // 是其他组件自己的 key，不许冒充本组件派生名
			}
			if !containsStr(serviceDirs[svc], key) {
				continue
			}
			if best == "" || len(svc) < len(best) || (len(svc) == len(best) && svc < best) {
				best = svc
			}
		}
		if best != "" {
			primaryOf[best] = key
			claimed[best] = true
		}
	}
	for _, key := range sortedKeys(registry) {
		if primaryAssigned(primaryOf, key) {
			continue
		}
		best := ""
		for svc := range serviceToFile {
			if claimed[svc] {
				continue
			}
			if len(serviceDirs[svc]) != 1 || serviceDirs[svc][0] != key {
				continue
			}
			if best == "" || svc < best {
				best = svc
			}
		}
		if best != "" {
			primaryOf[best] = key
			claimed[best] = true
		}
	}

	// 伴生服务佐证：凡链接到组件 config 目录但非其主服务者（含未被认领的服务，如 topology-discovery）
	companionRefs := map[string][]string{}
	for svc := range serviceToFile {
		rel := serviceToFile[svc]
		if primaryOf[svc] != "" {
			continue // 主服务的佐证由 buildComponent 记 PrimaryRefs
		}
		for _, d := range serviceDirs[svc] {
			companionRefs[d] = appendUnique(companionRefs[d], rel+"#"+svc)
		}
	}

	doc := outDoc{
		SchemaVersion:      1,
		GeneratedAt:        time.Now().UTC().Format(time.RFC3339),
		Generator:          "backend/cmd/seedgen",
		ReconciliationRule: "扫出 15 个 config/ 实物目录 = 目录实物入册 15 件，一件不少；清单由目录扫描生成，元数据按 SPEC 10.1 定版口径登记；版本登记=version-locks.yaml 台账合并（每条 版本号+官方来源+sha256+verify_status 四元组对齐 prep 台账证据，无据不锁；25 件全数有锁版——redfish-exporter 官方 release 0.11.0 资产实算、topology 源仓库自研 source_build 口径，返工书 12 补缺；verify_status=逐行三方验态结论，验不过保留 pending_verify 禁整表翻转）；平台扩展条目 pyroscope 以完整注册条目在册（origin=platform_extension，非源仓库实物，端口/探活/配置面为部署模板定版元数据）；2026-11-18 补注册 VictoriaMetrics 集群三件套 vminsert/vmselect/vmstorage 与 vmauth 共 4 件平台扩展完整注册条目（同为部署模板定版元数据，版本集与 victoria-metrics 同集、digest 待实算回填）；同日续补 VictoriaLogs（独立仓独立版本线）与 vmbackup/vmrestore/vmctl（vmutils 包内备份/恢复/迁移工具）共 4 件，注册表共 25 件",
		Source: sourceInfo{
			RepoRoot: *src, ConfigDir: "config", ComposeFiles: relPaths(composePaths, *src),
		},
		Scan: scanInfo{
			ConfigDirCount: len(dirs), ConfigDirs: dirs,
			ComposeFileCount: len(composePaths), UnparsedComposeFiles: unparsedCompose,
		},
	}

	// 目录实物组件
	for _, d := range dirs {
		meta, ok := registry[d]
		if !ok {
			must(fmt.Errorf("config 目录 %q 无注册表口径（SPEC 10.1），对账失败", d))
		}
		doc.Components = append(doc.Components, buildComponent(d, meta, *src, composes, serviceToFile, primaryOf, companionRefs[d], ""))
	}
	// compose 在册的额外组件（victoria-metrics；2026-11-26 补 node-exporter：
	// compose 有服务、无 config 目录，同为 compose-only 入册）
	for _, key := range []string{"victoria-metrics", "node-exporter"} {
		doc.Components = append(doc.Components, buildComponent(key, registry[key], *src, composes, serviceToFile, primaryOf, nil, "compose-only"))
	}
	// 平台扩展完整注册条目（origin=platform_extension；端口/探活/配置面为部署模板定版元数据）
	for _, key := range sortedKeys(extensionRegistry) {
		doc.Components = append(doc.Components, buildExtensionComponent(key, extensionRegistry[key]))
	}
	sort.Slice(doc.Components, func(i, j int) bool { return doc.Components[i].Key < doc.Components[j].Key })

	// 版本锁定合并（seedgen 唯一版本入口；台账缺失/键不匹配即报错，防再生成丢锁或错挂）。
	// 护栏：image_digest 必须 64 位小写 hex（禁编造 digest 的机器面检查）；digest_pending=true 不许入台账
	// （台账只收有据锁定版本，pending 位由 image.digest_pending 承载，不入版本库）。
	resolvedLocks := *locksPath
	if resolvedLocks == "" {
		resolvedLocks = filepath.Join(filepath.Dir(outOrDefault(*out)), "version-locks.yaml")
	}
	b, err := os.ReadFile(resolvedLocks)
	if err != nil {
		must(fmt.Errorf("版本锁定台账不可读 %s（再生成禁丢锁）: %w", resolvedLocks, err))
	}
	var locks locksDoc
	must(yaml.Unmarshal(b, &locks))
	locksByKey := map[string][]versionInfo{}
	for _, l := range locks.Locks {
		if _, dup := locksByKey[l.Key]; dup {
			must(fmt.Errorf("版本锁定台账键重复: %s", l.Key))
		}
		locksByKey[l.Key] = l.Versions
	}
	lockedComponents := 0
	lockedVersions := 0
	lockedVerified := 0
	for i := range doc.Components {
		vs, ok := locksByKey[doc.Components[i].Key]
		if !ok {
			continue
		}
		delete(locksByKey, doc.Components[i].Key)
		for _, v := range vs {
			if v.DigestPend {
				// 修复三·多版本未验位准入（本线口径）：版本存在性有据（官方 release 在案）但
				// 部署制品 sha256 无据时，带 digest_pending + pending_verify 入版本库，note 必须逐行
				// 注明原因；此类行不进入 docker/local 通道可选项（计划闸 digest_pending 拒绝——不只在前端藏）。
				must(allowDigestPendingEntry(doc.Components[i].Key, v))
				continue
			}
			if !isHex64(v.ImageDigest) {
				must(fmt.Errorf("image_digest 须为 64 位小写 hex（禁编造）: %s %s %q", doc.Components[i].Key, v.Version, v.ImageDigest))
			}
			if v.ImageDigestOCI != "" && !isHex64(v.ImageDigestOCI) {
				must(fmt.Errorf("image_digest_oci 须为 64 位小写 hex（禁编造）: %s %s %q", doc.Components[i].Key, v.Version, v.ImageDigestOCI))
			}
			if v.VerifyStatus != "" && v.VerifyStatus != "verified" && v.VerifyStatus != "pending_verify" {
				must(fmt.Errorf("verify_status 词表只许 verified|pending_verify: %s %s %q", doc.Components[i].Key, v.Version, v.VerifyStatus))
			}
		}
		doc.Components[i].Versions = vs
		lockedComponents++
		lockedVersions += len(vs)
		for _, v := range vs {
			if !v.DigestPend {
				lockedVerified++
			}
		}
	}
	if len(locksByKey) > 0 {
		keys := make([]string, 0, len(locksByKey))
		for k := range locksByKey {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		must(fmt.Errorf("版本锁定台账含未注册组件键: %v", keys))
	}

	// compose 全量服务清单（素材台账）
	for svc, f := range serviceToFile {
		item := composeInventoryItem{Service: svc}
		if s, ok := composes[f].Services[svc]; ok {
			item.Image = s.Image
			item.Ports = s.Ports
			item.DependsOn = s.DependsOn
			// linked_config_dirs 排序输出（混合部署线 2026-11-01 除噪）：serviceDirs 底层为 map
			// 收集，map 序直接出 YAML 会让再生成出现无关顺序漂移——排序保证再生成幂等可对账。
			ld := append([]string{}, serviceDirs[svc]...)
			sort.Strings(ld)
			item.LinkedDirs = ld
			if s.Build != nil {
				item.Note = "源码构建服务"
			}
		}
		item.PrimaryOf = primaryOf[svc]
		doc.ComposeInventory = append(doc.ComposeInventory, item)
	}
	sort.Slice(doc.ComposeInventory, func(i, j int) bool {
		return doc.ComposeInventory[i].Service < doc.ComposeInventory[j].Service
	})

	doc.ConfigGenerationTargets = configGenerationTargets
	doc.DesignExtensionEntries = designExtensionEntries
	doc.Scan.ComposeServiceCount = len(serviceToFile)

	reg := reconciliation{
		ScannedDirs:               len(dirs),
		RegisteredFromDirs:        len(dirs), // 每个扫出目录都必须有入册条目（下方逐一核验）
		SeedComponentsTotal:       len(doc.Components),
		ComposeRegistered:         []string{"victoria-metrics"},
		DesignExtensionRegistered: []string{"tempo"},
		ConfigGenerationTargets:   []string{"categraf"},
	}
	reg.Match = reg.ScannedDirs == 15 && reg.RegisteredFromDirs == 15 && reg.SeedComponentsTotal == seedComponentsTotalExpected
	for _, d := range dirs {
		found := false
		for _, c := range doc.Components {
			if c.Key == d {
				found = true
			}
		}
		if !found {
			reg.Match = false
			reg.RegisteredFromDirs--
		}
	}
	// 单版本组件清单（F1 闭合线 2026-11-16 口径）：锁版恰 1 条的组件逐件点名进对账叙述；
	// 逐件登记口径（含如实缺口）以台账逐行 note 与 prep 报告为准，叙述只点名单不代写理由。
	singleKeys := []string{}
	for i := range doc.Components {
		if len(doc.Components[i].Versions) == 1 {
			singleKeys = append(singleKeys, doc.Components[i].Key)
		}
	}
	sort.Strings(singleKeys)
	singleClause := "0 件"
	if len(singleKeys) > 0 {
		singleClause = fmt.Sprintf("%d 件（%s）", len(singleKeys), strings.Join(singleKeys, "、"))
	}
	topologyGapClause := ""
	for _, k := range singleKeys {
		if k == "topology" {
			topologyGapClause = "（topology 系源仓库自研 source_build 单制品：源文件现算与在册 digest 逐位同、无第二真实制品，缺口如实登记不凑数）"
			break
		}
	}
	reg.Statement = fmt.Sprintf(
		"对账结论：config/ 扫出 %d 个实物目录 = 目录实物入册 %d 件，全数入册、一件不少；"+
			"VictoriaMetrics 本体经 compose 在册（第 16 件实物，无独立 config 目录）；"+
			"grafana、loki 在册并标 optional（不进必需组件集、不进默认部署组合、平台功能完整性不依赖它们）；"+
			"第 17 条 pyroscope 为平台扩展条目的完整注册条目（origin=platform_extension、optional、tier=extension）——"+
			"组件异常修复线 R-3 补齐部署模板（端口 4040/9097、/ready 探活口径、pyroscope.yaml 配置面；"+
			"metastore 地址定版指向自身 gRPC 127.0.0.1:9097，不撞 Loki 9095），可经平台部署引擎下单；"+
			"第 18–21 条 vminsert/vmselect/vmstorage/vmauth 为 2026-11-18 用户拍板补注册的平台扩展完整注册条目（origin=platform_extension、optional、tier=extension）——VictoriaMetrics 全家桶补缺：集群三件套（集群包内 vminsert-prod/vmselect-prod/vmstorage-prod）与集群鉴权/负载入口 vmauth（vmutils 包内 vmauth-prod），版本集与 victoria-metrics 锁版同集（同仓同 release），digest 逐行实算回填前 digest_pending 不进部署通道；"+
			"第 22–25 条 victoria-logs/vmbackup/vmrestore/vmctl 为同日续补的平台扩展完整注册条目（origin=platform_extension、optional、tier=extension）：VictoriaLogs 为 VM 族日志后端（独立仓 VictoriaMetrics/VictoriaLogs、独立版本线，9428）；vmbackup/vmrestore/vmctl 为 vmutils 包内备份/恢复/迁移工具（一次性任务型、非常驻服务，无监听端口、不走端点探活），digest 逐行实算回填前 digest_pending 不进部署通道；"+
			"第 26 条 prometheus 为 2026-11-25 用户拍板补注册的平台扩展完整注册条目（origin=platform_extension、optional、tier=extension）：Prometheus 本体（抓取/存储/PromQL 查询，部署模板默认开 remote-write 接收，可作 vmagent remote_write 下一跳），v3.16.0 双锁已实算验证（官方 sha256sums 吻合＋镜像 OCI 摘要实拉锁定），前序版本 digest_pending 留存待回填；"+
			"tempo 维持设计注记条目（origin=platform_extension，登记于 DESIGN.md）；"+
			"第 27 条 categraf 为 2026-11-25 用户拍板升格的平台扩展完整注册条目（origin=platform_extension、optional、tier=extension）：本体可经平台部署（官方镜像 flashcatcloud/categraf，配置面 config.toml，20090 指标/探活口待实测回填），其 SNMP 采集插件配置仍由配置生成四引擎产出（config_generation_targets 保留、载体不变），版本行全部 digest_pending 待专线 digestfill 回填；"+
			"第 28 条 node-exporter 为 2026-11-26 用户拍板补注册条目：源仓库 compose 实物在册（prom/node-exporter、9100:9100、host 卷挂载 /proc /sys /），无独立 config 目录、经 compose-only 通道入册（origin=seed），配置面 web.yml 为部署模板定版补登；版本 v1.13.1/v1.13.0/v1.12.1 三版二进制摘要经 digestfill 三对证据 verified，OCI 摘要 v1.13.1/v1.12.1 实测回填（v1.13.0 官方无镜像、仅 systemd 通道）；"+
			"第 29 条 nightingale 为 2026-11-27 用户拍板补注册的平台扩展完整注册条目（ 第 29 个组件，origin=platform_extension、optional、tier=extension）：观测告警一体化平台（官方镜像 flashcatcloud/nightingale，配置面 config.toml，端口 17000 HTTP/20090 ibex RPC，探活 /metrics 口径待实测回填）；"+
			"其依赖关系定版＝MySQL＋Redis 与夜莺成组一单部署（同单下发、整组回滚，不留半成品）：MySQL/Redis 为组伴生服务（组 compose 一单三服务，经官方镜像环境变量位自动建库、夜莺首启自动建表，无人工 SQL），非独立注册组件（不计入组件总数）；部署完成闸＝默认管理员口令强制改（官方默认口令 root.2020，v9.4.0 发布物 initsql 实物在案，未改不算部署完成）＋VictoriaMetrics 数据源自动登记（不许人工在夜莺界面里配）；"+
			"版本锁定：%d 件组件 %d 条锁版入版本库（现行已验 %d 条：版本号+官方来源+sha256三元组对齐 prep 台账；前序未验位 %d 条 digest_pending=true 留存，未按②核验通道回填前不得进部署通道——口径见 seed/version-locks.yaml 头注 U241-9）；"+
			"单版本组件 %s，逐件登记口径见 seed/version-locks.yaml 逐行 note 与 内部台账、内部台账%s。",
		reg.ScannedDirs, reg.RegisteredFromDirs, lockedComponents, lockedVersions, lockedVerified, lockedVersions-lockedVerified, singleClause, topologyGapClause)
	doc.Reconciliation = reg

	if !reg.Match {
		must(fmt.Errorf("对账失败: scanned=%d fromDirs=%d total=%d", reg.ScannedDirs, reg.RegisteredFromDirs, reg.SeedComponentsTotal))
	}

	// 输出
	outPath := *out
	if outPath == "" {
		outPath = "components.yaml"
	}
	must(os.MkdirAll(filepath.Dir(outPath), 0o755))
	b, err = yaml.Marshal(&doc)
	must(err)
	header := "# components.yaml —— 组件/关系清单（WP-01 实物 1）\n" +
		"# 由 backend/cmd/seedgen 扫描源仓库实物自动生成，禁止手改；组件清单来自目录扫描（SPEC 3.4 禁止手敲清单），\n" +
		"# 元数据按 SPEC 10.1 定版口径登记。重新生成：go run ./cmd/seedgen -src <源仓库> -out <本文件>\n" +
		"# 版本锁定：-locks 台账（默认与输出同目录 version-locks.yaml）合并入各组件 versions；台账缺失即报错，防再生成丢锁。\n" +
		"# 逐行验态（返工书 12）：verify_status 只许 verified|pending_verify——verified 须 tag/资产名/sha256 实算三对证据在案，\n" +
		"# 验不过保留 pending_verify 并在台账 note 注明原因；禁整表批量置 verified。\n"
	must(os.WriteFile(outPath, append([]byte(header), b...), 0o644))
	fmt.Printf("seedgen: 生成 %s（scanned=%d fromDirs=%d total=%d match=%v）\n", outPath, reg.ScannedDirs, reg.RegisteredFromDirs, reg.SeedComponentsTotal, reg.Match)
}

func sortedKeys(m map[string]registryMeta) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// outOrDefault 与输出落盘段同口径的默认输出路径（版本锁定台账默认与其同目录）。
func outOrDefault(out string) string {
	if out == "" {
		return "components.yaml"
	}
	return out
}

// isHex64 sha256 十六进制串机器面护栏（64 位小写 hex）。
func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func primaryAssigned(primaryOf map[string]string, key string) bool {
	for _, v := range primaryOf {
		if v == key {
			return true
		}
	}
	return false
}

func containsStr(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// orderComposeFirst 把主 compose 文件排到最前，其余按文件名排序。
func orderComposeFirst(paths []string, main string) []string {
	var out []string
	for _, p := range paths {
		if p == main {
			out = append(out, p)
		}
	}
	for _, p := range paths {
		if p != main {
			out = append(out, p)
		}
	}
	return out
}

func relPaths(paths []string, root string) []string {
	var out []string
	for _, p := range paths {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			rel = p
		}
		out = append(out, rel)
	}
	return out
}

// buildComponent 组装一件组件：注册表元数据（SPEC 10.1）+ 扫描实物证据。
// 仅主服务（primaryOf 指向本组件者）的 image/ports/depends_on/command 并入组件记录；
// 其余链接到本组件目录的服务一律记伴生佐证，不并入（防告警适配器/聚合器串扰）。
func buildComponent(key string, meta registryMeta, srcRoot string, composes map[string]composeFile,
	serviceToFile map[string]string, primaryOf map[string]string,
	precomputedCompanions []string, extra string) outComponent {

	comp := outComponent{
		Key: key, Name: key,
		DisplayName: meta.DisplayName, Role: meta.Role,
		Origin: "seed", Tier: meta.Tier, Optional: meta.Optional,
		Category: meta.Category, DataModeApplies: meta.DataModeApplies,
		HealthProbe: probeInfo{Type: meta.ProbeType, Endpoint: meta.ProbeEndpoint, Verified: meta.ProbeVerified, Note: meta.ProbeNote},
		EffectMode:  meta.EffectMode, EffectNote: meta.EffectNote,
		PortsNote:       meta.PortsNote,
		DependsNote:     meta.DependsNote,
		Versions:        []versionInfo{},
		ComposeServices: []string{},
		ScanEvidence:    evidence{PrimaryRefs: []string{}},
	}

	// 实物证据：config 目录（compose-only 组件无目录）
	if extra != "compose-only" {
		dir := filepath.Join(srcRoot, "config", key)
		comp.ScanEvidence.ConfigDir = "config/" + key
		fileInfos, err := os.ReadDir(dir)
		if err != nil {
			must(fmt.Errorf("读取 config 目录失败 %s: %w", dir, err))
		}
		var files []string
		var cfs []configFileEntry
		for _, fi := range fileInfos {
			if fi.IsDir() {
				continue
			}
			files = append(files, fi.Name())
			cfs = append(cfs, configFileEntry{Name: fi.Name(), Format: formatOf(fi.Name())})
		}
		comp.ScanEvidence.Files = files
		comp.ConfigFiles = cfs
	}
	// 配置面补登：compose 实物无 config 目录但部署模板定版了配置面时
	// （node-exporter 的 web.yml——文件本身是旗标配置面、源仓库无样例文件），
	// 以 registry 的 StaticConfigFiles 为准，不让配置面在种子里凭空消失。
	if len(comp.ConfigFiles) == 0 && len(meta.StaticConfigFiles) > 0 {
		comp.ConfigFiles = meta.StaticConfigFiles
	}

	// 实物证据：compose 主服务；伴生服务只记佐证（precomputedCompanions 含全部非主服务）
	comp.ScanEvidence.CompanionRefs = precomputedCompanions
	for svc, keyOf := range primaryOf {
		rel, hasFile := serviceToFile[svc]
		if !hasFile {
			continue
		}
		if keyOf != key {
			continue
		}
		comp.ComposeServices = append(comp.ComposeServices, svc)
		comp.ScanEvidence.PrimaryRefs = appendUnique(comp.ScanEvidence.PrimaryRefs, rel+"#"+svc)
		svcDef := composes[rel].Services[svc]
		if len(svcDef.Volumes) > 0 {
			comp.ScanEvidence.ComposeVols = svcDef.Volumes
		}
		if len(svcDef.Command) > 0 {
			comp.ScanEvidence.Command = []string(svcDef.Command)
		}
		if comp.Image == nil && svcDef.Image != "" {
			ref, tag := splitImage(svcDef.Image)
			comp.Image = &imageInfo{
				Ref: ref, SourceTag: tag, DigestPend: true,
				Note: "源仓库 compose 引用为浮动 tag，不构成版本锁定；正式部署前必须锁 digest（SPEC 10.1.0），浮动 tag 不入版本库",
			}
		}
		if comp.SourceBuild == nil && svcDef.Build != nil {
			comp.SourceBuild = &buildInfo{
				Context: svcDef.Build.Context, Dockerfile: svcDef.Build.Dockerfile,
				Note: "源仓库自有服务定义（口径素材），新平台按新数据模型重写部署定义",
			}
		}
		for _, ps := range svcDef.Ports {
			if pe, ok := parsePort(ps); ok {
				// 协议定版覆盖：HTTP 服务端点按探活口径定版标 http（compose 实物默认 tcp）
				if proto, has := meta.PortProto[pe.Port]; has {
					pe.Protocol = proto
				}
				dup := false
				for _, p := range comp.Ports {
					if p.Port == pe.Port && p.Protocol == pe.Protocol {
						dup = true
					}
				}
				if !dup {
					comp.Ports = append(comp.Ports, pe)
				}
			}
		}
		for _, dep := range svcDef.DependsOn {
			if alias, ok := serviceAlias[dep]; ok {
				dep = alias
			}
			if isRegistryKey(dep) && dep != key {
				comp.DependsOn = appendUnique(comp.DependsOn, dep)
				continue
			}
			// 依赖服务名 → 其所属组件（主服务映射）
			if dk, ok := primaryOf[dep]; ok && dk != key {
				comp.DependsOn = appendUnique(comp.DependsOn, dk)
			}
		}
	}
	// 定版剔除（DependsOnDrop）：compose 实物依赖与平台定版口径冲突时以定版为准。
	if len(meta.DependsOnDrop) > 0 {
		drop := map[string]bool{}
		for _, dk := range meta.DependsOnDrop {
			drop[dk] = true
		}
		kept := comp.DependsOn[:0]
		for _, dk := range comp.DependsOn {
			if !drop[dk] {
				kept = append(kept, dk)
			}
		}
		comp.DependsOn = kept
	}
	// 静态端口定版合并（无 compose 实物端口位的组件：部署模板/生成产物定版元数据——
	// 与 pyroscope 扩展条目同构；与扫描端口去重后一并参与探活取口 selectHealthProbePort）
	for _, pe := range meta.StaticPorts {
		dup := false
		for _, p := range comp.Ports {
			if p.Port == pe.Port && p.Protocol == pe.Protocol {
				dup = true
			}
		}
		if !dup {
			comp.Ports = append(comp.Ports, pe)
		}
	}
	sort.Strings(comp.ComposeServices)
	sort.Strings(comp.ScanEvidence.PrimaryRefs)
	sort.Strings(comp.ScanEvidence.CompanionRefs)
	sort.Slice(comp.Ports, func(i, j int) bool { return comp.Ports[i].Port < comp.Ports[j].Port })
	// 版本登记：无可锁定版本 → 空列表；浮动 tag 不入版本库（image.digest_pending 承载标记）
	return comp
}

func isRegistryKey(s string) bool {
	_, ok := registry[s]
	return ok
}

// buildExtensionComponent 平台扩展完整注册条目（无源仓库实物，无扫描证据）：
// 端口/探活/配置面全部来自部署模板定版元数据（registryMeta.StaticPorts/StaticConfigFiles），
// origin=platform_extension 与 DESIGN 登记口径一致；scan_evidence 空集如实（不冒充扫描产物）。
// 语义依赖注记（DependsNote）随条目落库（ 夜莺线补齐：此前注册表语义依赖在扩展条目上
// 被静默丢弃——nightingale 依赖 MySQL/Redis 的成组关系必须写明，一并修复）。
func buildExtensionComponent(key string, meta registryMeta) outComponent {
	var img *imageInfo
	if meta.ImageRef != "" {
		img = &imageInfo{
			Ref: meta.ImageRef, SourceTag: "latest", DigestPend: true,
			Note: "平台扩展条目官方镜像（2026-11-25 Docker 通道覆盖线登记：官方镜像实拉核验；摘要按版本行 image_digest_oci 锁定，浮动 tag 不入版本库）",
		}
	}
	return outComponent{
		Key: key, Name: key,
		DisplayName: meta.DisplayName, Role: meta.Role,
		Origin: "platform_extension", Tier: meta.Tier, Optional: meta.Optional,
		Category: meta.Category, DataModeApplies: meta.DataModeApplies,
		Image:       img,
		Ports:       meta.StaticPorts,
		PortsNote:   meta.PortsNote,
		DependsNote: meta.DependsNote,
		HealthProbe: probeInfo{Type: meta.ProbeType, Endpoint: meta.ProbeEndpoint, Verified: meta.ProbeVerified, Note: meta.ProbeNote},
		ConfigFiles: meta.StaticConfigFiles,
		EffectMode:  meta.EffectMode, EffectNote: meta.EffectNote,
		Versions:        []versionInfo{},
		ComposeServices: []string{},
		ScanEvidence:    evidence{PrimaryRefs: []string{}},
	}
}

func splitImage(img string) (ref, tag string) {
	i := strings.LastIndex(img, ":")
	if i < 0 {
		return img, ""
	}
	return img[:i], img[i+1:]
}

func parsePort(ps string) (portEntry, bool) {
	// compose 裸端口映射（无 /proto 后缀）默认 TCP（compose 规范语义；此前误标 http，
	// 曾致 alloy 514 syslog 接收口被登记为 http——验收复审 2026-10-29 修正）
	pe := portEntry{Protocol: "tcp"}
	s := ps
	if i := strings.Index(s, "/"); i >= 0 {
		pe.Protocol = strings.ToLower(s[i+1:])
		s = s[:i]
	}
	if i := strings.Index(s, ":"); i >= 0 {
		s = s[i+1:] // 宿主:容器 取容器侧
	}
	var n int
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n <= 0 || n > 65535 {
		return pe, false
	}
	pe.Port = n
	pe.Exposure = "compose 实物端口（来源 " + ps + "）"
	return pe, true
}

func appendUnique(list []string, v string) []string {
	for _, x := range list {
		if x == v {
			return list
		}
	}
	return append(list, v)
}

func formatOf(name string) string {
	switch {
	case strings.HasSuffix(name, ".yml"), strings.HasSuffix(name, ".yaml"):
		return "yaml"
	case strings.HasSuffix(name, ".conf"):
		return "conf"
	case strings.HasSuffix(name, ".alloy"):
		return "alloy"
	case strings.HasSuffix(name, ".example"):
		return "example"
	default:
		return "text"
	}
}

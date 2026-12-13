// wizard_config_templates.go —— 部署向导配置步模板注册表（H9，2026-11-23 用户亲令「全部要补」）。
//
// 背景：向导配置步原先只展示五引擎组件已生成的 config_versions；其余组件回 no_engine、
// 有引擎但未生成过的回 no_target/no_version——用户在部署向导里看不到配置文件。
// 本注册表为注册表内全部 25 个组件各定一份「平台模板默认版」：进配置步时若既有版本
// （实例目标/configgen 产物）存在仍优先钉既有版本；否则按所选主机与部署根目录当场渲染
// 模板、落 config_versions（deploy_plan 载体，origin=generated，validation_result.engine
// 记 template_* 格式级引擎，不冒充五引擎装配产物），向导即见全文、可经 WP-06 草稿通道
// 编辑校验、建单按版本 id 钉定、引擎逐字落盘——与既有版本同一条下发链。
//
// 内容口径：模板是可运行的缺省配置（官方缺省形态＋平台定版参数：部署根目录、注册表
// 端口、90 天保留期、集群节点按所选主机展开），文件头逐份注明模板来源与核对要求；
// 凭据一律留空位并注明走凭据档案/配置生成页，禁写真实凭据、禁写 cred:// 悬空引用。
package api

import (
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// wizardTplHost 模板渲染用的主机视图（名称＋管理 IP）。
type wizardTplHost struct {
	Name string
	IP   string
}

// wizardTplCtx 模板渲染上下文（计划级事实：部署根目录、所选主机、计划哈希）。
type wizardTplCtx struct {
	Key        string
	DeployRoot string
	Hosts      []wizardTplHost
	PlanHash   string
	// WriteCredID ：目标端写入凭据档案 id（>0 时模板渲染 cred:// 引用，
	// 如 categraf [[writers]] 的 basic_auth_*；0=无凭据、产物逐字节不变）。
	WriteCredID int64
}

func (c wizardTplCtx) host0() string {
	if len(c.Hosts) > 0 && c.Hosts[0].IP != "" {
		return c.Hosts[0].IP
	}
	return "127.0.0.1"
}

// authLines ：WriteCredID>0 时按给定格式（须含两个 %d）渲染凭据引用行；
// 无凭据返回空串（产物逐字节不变）。明文由部署通道层落盘瞬间回填。
func (c wizardTplCtx) authLines(format string) string {
	if c.WriteCredID <= 0 {
		return ""
	}
	return fmt.Sprintf(format, c.WriteCredID, c.WriteCredID)
}

func (c wizardTplCtx) hostName0() string {
	if len(c.Hosts) > 0 && c.Hosts[0].Name != "" {
		return c.Hosts[0].Name
	}
	return "localhost"
}

// nodes 按端口拼集群节点表（所选主机逐台 <ip>:<port>，逗号连接）。
func (c wizardTplCtx) nodes(port int) string {
	parts := make([]string, 0, len(c.Hosts))
	for _, h := range c.Hosts {
		ip := h.IP
		if ip == "" {
			ip = "127.0.0.1"
		}
		parts = append(parts, fmt.Sprintf("%s:%d", ip, port))
	}
	if len(parts) == 0 {
		return fmt.Sprintf("127.0.0.1:%d", port)
	}
	return strings.Join(parts, ",")
}

func (c wizardTplCtx) dataDir(key string) string {
	return c.DeployRoot + "/data/" + key
}

// replicationFactor 集群写入副本因子：所选主机仅 1 台时只能为 1（vminsert 的 -replicationFactor
// 大于 vmstorage 节点数时写入会失败）；未绑主机（模板模式）与 ≥2 台时取平台定版 2。
func (c wizardTplCtx) replicationFactor() int {
	if len(c.Hosts) == 1 {
		return 1
	}
	return 2
}

// urlList vmauth 负载均衡后端列表（YAML 行内列表，所选主机逐台 http://<ip>:<port>/）。
func (c wizardTplCtx) urlList(port int) string {
	hosts := c.Hosts
	if len(hosts) == 0 {
		hosts = []wizardTplHost{{IP: "127.0.0.1"}}
	}
	parts := make([]string, 0, len(hosts))
	for _, h := range hosts {
		ip := h.IP
		if ip == "" {
			ip = "127.0.0.1"
		}
		parts = append(parts, fmt.Sprintf(`"http://%s:%d/"`, ip, port))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// wizardConfigDescriptor 组件 → 向导配置文件描述（文件名/格式/校验引擎/渲染函数）。
// Engine 记 template_* 格式级引擎：模板版回读校验只做格式解析（见 configgen
// ValidateArtifactParse 的 template_* 分支）；五引擎组件的正式产物仍走 configgen
// 生成链来本步钉定（优先级高于模板，见 deploy_wizard_config.go 的解析顺序）。
type wizardConfigDescriptor struct {
	FileName string
	Format   string
	Engine   string
	Render   func(wizardTplCtx) string
}

func tplHeader(hashComment, file string) string {
	return hashComment + " " + file + " —— mibui-fusion 平台模板默认版（部署向导生成）\n" +
		hashComment + " 按所选主机与部署根目录渲染；部署前请按实际环境核对，凭据请走凭据档案或「配置生成」页正式生成。\n"
}

// wizardConfigDescriptors 全部 25 个注册组件的向导配置文件登记（与 /api/components 清单同界）。
var wizardConfigDescriptors = map[string]wizardConfigDescriptor{
	// —— 五引擎组件的模板兜底（正式产物优先 configgen 生成链） ——
	"snmp-exporter": {
		FileName: "snmp.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "snmp.yml") + `auths:
  public_v2:
    version: 2
    community: public
modules:
  if_mib:
    walk:
      - 1.3.6.1.2.1.2
    metrics:
      - name: ifDescr
        oid: 1.3.6.1.2.1.2.2.1.2
        type: OctetString
        help: "接口描述"
        indexes:
          - labelname: ifIndex
            type: Integer32
      - name: ifOperStatus
        oid: 1.3.6.1.2.1.2.2.1.8
        type: gauge
        help: "接口运行状态"
        indexes:
          - labelname: ifIndex
            type: Integer32
`
		},
	},
	"vmagent": {
		FileName: "prometheus.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "prometheus.yml") + `global:
  scrape_interval: 60s
  scrape_timeout: 30s
scrape_configs:
  - job_name: vmagent
    static_configs:
      - targets: ["localhost:8429"]
`
		},
	},
	"telegraf": {
		FileName: "telegraf.conf", Format: "conf", Engine: model.GenEngineTemplateTOML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "telegraf.conf") + `[agent]
  interval = "60s"
  flush_interval = "10s"
  omit_hostname = true

[[inputs.snmp]]
  agents = ["udp://` + c.host0() + `:161"]
  version = 2
  community = "public"
  name = "snmp"

[[inputs.cpu]]
  percpu = true
  totalcpu = true

[[inputs.mem]]

[[outputs.prometheus_client]]
  listen = ":9273"

[[outputs.http]]
  url = "http://` + c.host0() + `:8428/api/v1/write"
` + c.authLines("  username = \"cred://%d#user\"\n  password = \"cred://%d#pass\"\n") + `  data_format = "prometheusremotewrite"
  timeout = "10s"
`
		},
	},
	// categraf 主配置 config.toml（2026-11-25 本体升格为可部署组件）：最小可跑形态——
	// [global] hostname/interval、providers=["local"]（local 提供方读 -configs 目录下 input.*
	// 插件配置，配置生成链产出的 input.snmp/snmp.toml 落在同目录即被加载）、[http] 段监听
	// :20090（注册表探活口）。写入目标与 telegraf 模板同口径指向首台主机 :8428；ibex 与
	// heartbeat 段需要夜莺（n9e）服务端地址，平台不写死外部地址——两段均关闭、地址留空。
	"categraf": {
		FileName: "config.toml", Format: "toml", Engine: model.GenEngineTemplateTOML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "config.toml") + `[global]
print_configs = false
hostname = "` + c.hostName0() + `"
omit_hostname = false
precision = "ms"
interval = 60
providers = ["local"]

[log]
file_name = "stdout"
level = "INFO"

[writer_opt]
batch = 1000
chan_size = 1000000

[[writers]]
url = "http://` + c.host0() + `:8428/api/v1/write"
` + c.authLines("basic_auth_user = \"cred://%d#user\"\nbasic_auth_pass = \"cred://%d#pass\"\n") + `timeout = 5000
dial_timeout = 2500

[http]
enable = true
address = ":20090"
print_access = false
run_mode = "release"

# 夜莺 ibex / 心跳：需要 n9e 服务端地址，平台不写死，保持关闭、地址留空
[ibex]
enable = false
servers = []

[heartbeat]
enable = false
url = ""
`
		},
	},
	"telegraf-gnmi": {
		FileName: "telegraf-gnmi.conf", Format: "conf", Engine: model.GenEngineTemplateTOML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "telegraf-gnmi.conf") + `# gNMI 采集：样例地址=首台主机（占位——真值=被采设备 gNMI 口 host:port，官方缺省口 9339）。
# 正式产物走「配置生成」页（engine=telegraf、载体=telegraf-gnmi 实例）：inputs.gnmi 按设备
# gNMI 订阅档案（地址/路径/采样周期/编码）逐台生成——本模板版仅供开箱/应急直改。
[agent]
  interval = "60s"
  flush_interval = "10s"
  omit_hostname = true

[[inputs.gnmi]]
  addresses = ["` + c.host0() + `:9339"]
  username = "admin"
  password = ""
  redial = "10s"

  [[inputs.gnmi.subscription]]
    name = "interfaces"
    path = "/interfaces/interface/state/counters"
    subscription_mode = "sample"
    sample_interval = "60s"

# 输出双模二选一（与注册表 role 双模口径一致；禁双写）：
# pull（默认态）：vmagent 抓取 :9274（注册表探针钉 /metrics，与 telegraf :9273 同机分口）。
[[outputs.prometheus_client]]
  listen = ":9274"
  path = "/metrics"

# push（备选）：remote write 直写 VictoriaMetrics——平台既有口径（telegraf 同款：outputs.http
# + prometheusremotewrite）。启用时注释上方 prometheus_client 段、放开本段并改 VM 地址。
# [[outputs.http]]
#   url = "http://` + c.host0() + `:8428/api/v1/write"
#   data_format = "prometheusremotewrite"
#   timeout = "10s"
`
		},
	},
	"vmalert": {
		FileName: "rules.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "rules.yml") + `groups:
  - name: platform-defaults
    interval: 60s
    rules:
      - alert: InstanceDown
        expr: up == 0
        for: 5m
        labels:
          severity: warning
        annotations:
          summary: "抓取目标不可达（{{ $labels.job }}/{{ $labels.instance }}）"
`
		},
	},
	// —— 有真实配置文件、原无生成引擎的组件 ——
	"prometheus": {
		// 文件名不用 prometheus.yml：该名已被 vmagent 的抓取配置占用（deploy_plan 目标
		// 按文件名定位须全局唯一）；本体配置落 etc/prometheus/prometheus-server.yml，
		// --config.file 指过去即可，容器内挂载点仍 /etc/prometheus/prometheus.yml。
		FileName: "prometheus-server.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "prometheus-server.yml") + `# 启动参数：--config.file=<本文件路径>（部署模板已带 --web.enable-remote-write-receiver，remote-write 接收默认开启，可作 vmagent 的 remote_write 下一跳）
global:
  scrape_interval: 15s
  evaluation_interval: 15s

scrape_configs:
  - job_name: "prometheus"
    static_configs:
      - targets: ["localhost:9090"]
`
		},
	},
	"alertmanager": {
		FileName: "alertmanager.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "alertmanager.yml") + `global:
  resolve_timeout: 5m
route:
  receiver: default
  group_by: ["alertname"]
  group_wait: 30s
  group_interval: 5m
  repeat_interval: 4h
receivers:
  - name: default
`
		},
	},
	"alloy": {
		FileName: "config.alloy", Format: "alloy", Engine: model.GenEngineTemplateAlloy,
		Render: func(c wizardTplCtx) string {
			return tplHeader("//", "config.alloy") + `logging {
  level  = "info"
  format = "logfmt"
}

prometheus.exporter.self "default" { }

prometheus.remote_write "vm" {
  endpoint {
    url = "http://` + c.host0() + `:8428/api/v1/write"
  }
}

prometheus.scrape "self" {
  targets    = prometheus.exporter.self.default.targets
  forward_to = [prometheus.remote_write.vm.receiver]
}
`
		},
	},
	"blackbox-exporter": {
		FileName: "blackbox.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "blackbox.yml") + `modules:
  http_2xx:
    prober: http
    timeout: 10s
    http:
      valid_status_codes: []
      follow_redirects: true
  tcp_connect:
    prober: tcp
    timeout: 10s
  icmp:
    prober: icmp
    timeout: 5s
`
		},
	},
	"grafana": {
		FileName: "grafana.ini", Format: "ini", Engine: model.GenEngineTemplateINI,
		Render: func(c wizardTplCtx) string {
			return tplHeader(";", "grafana.ini") + `[paths]
data = ` + c.dataDir("grafana") + `
logs = ` + c.DeployRoot + `/logs/grafana
plugins = ` + c.dataDir("grafana") + `/plugins
provisioning = ` + c.DeployRoot + `/etc/grafana/provisioning

[server]
http_addr = 0.0.0.0
http_port = 3000

[security]
allow_embedding = true

[users]
allow_sign_up = false

[auth.anonymous]
enabled = false
`
		},
	},
	"node-exporter": {
		FileName: "web.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "web.yml") + `# node_exporter --web.config.file 配置面：basic_auth_users 空表=无认证、明文 HTTP，
# 与不带 --web.config.file 等价。需要 TLS/基础认证时按下例填好后重新部署：
# tls_server_config:
#   cert_file: /etc/node-exporter/tls.crt
#   key_file: /etc/node-exporter/tls.key
# basic_auth_users:
#   monitor: <bcrypt 口令哈希>
basic_auth_users: {}
`
		},
	},
	// nightingale 主配置 config.toml（ 第 29 组件）：官方 v9.4.0 缺省形态（DBType=sqlite、
	// RedisType=miniredis——官方 etc/config.toml 实物同源，单机可跑）。
	// 注意：平台口径 MySQL＋Redis 与夜莺成组一单部署——成组部署单按所选主机与凭据档案
	// 另行渲染 DBType=mysql 的 DSN（MySQL 口令经凭据档案引用注入）与 Redis 地址（组内
	// mibui-nightingale-redis），本模板为向导缺省版与人工部署对照底稿；两形态均首启自动建表
	//（n9e 自动迁移），无人工 SQL 环节。
	"nightingale": {
		// 文件名不用 config.toml：该名已被 categraf 的部署期配置占用（deploy_plan 目标按文件名
		// 定位须全局唯一——prometheus/prometheus-server.yml 同先例）；本体配置落
		// etc/nightingale/config.toml，容器内挂载点仍 /app/etc/config.toml（官方缺省读取路径不变）。
		FileName: "nightingale-config.toml", Format: "toml", Engine: model.GenEngineTemplateTOML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "config.toml") + `[Global]
RunMode = "release"

[Log]
Dir = "logs"
Level = "INFO"
Output = "stdout"

[HTTP]
Host = "0.0.0.0"
Port = 17000
ExposeMetrics = true
PProf = false

[DB]
# 平台成组部署单改写为 mysql：DSN="n9e:<凭据档案引用注入>@tcp(mibui-nightingale-mysql:3306)/n9e?charset=utf8mb4&collation=utf8mb4_general_ci&parseTime=True&loc=Local"
# 首启自动建表（n9e 自动迁移），不许人工进 MySQL 执行 SQL
DBType = "sqlite"
DSN = "n9e.db"

[Redis]
# 平台成组部署单改写为 Address = "mibui-nightingale-redis:6379"、RedisType = "standalone"
Address = "127.0.0.1:6379"
RedisType = "miniredis"

[Alert.Heartbeat]
Interval = 1000
EngineName = "default"

[Center]
MetricsYamlFile = "./etc/metrics.yaml"

[Center.AnonymousAccess]
PromQuerier = false
AlertDetail = false

[Pushgw]
LabelRewrite = true
ForceUseServerTS = true

[EmbeddedTSDB]
# 平台口径关闭内嵌 TSDB：指标存储统一走平台 VictoriaMetrics（部署完成后自动登记为夜莺数据源）
Enable = false

[Ibex]
Enable = true
RPCListen = "0.0.0.0:20090"
`
		},
	},
	"ipmi-exporter": {
		FileName: "ipmi.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "ipmi.yml") + `modules:
  default:
    collectors:
      - bmc
      - ipmi
      - chassis
    timeout: 10
    driver: lanplus
`
		},
	},
	"loki": {
		FileName: "loki.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			base := c.dataDir("loki")
			return tplHeader("#", "loki.yml") + `auth_enabled: false
server:
  http_listen_port: 3100
common:
  instance_addr: 127.0.0.1
  path_prefix: ` + base + `
  storage:
    filesystem:
      chunks_directory: ` + base + `/chunks
      rules_directory: ` + base + `/rules
  replication_factor: 1
  ring:
    kvstore:
      store: inmemory
schema_config:
  configs:
    - from: 2024-01-01
      store: tsdb
      object_store: filesystem
      schema: v13
      index:
        prefix: index_
        period: 24h
limits_config:
  retention_period: 2160h
`
		},
	},
	"promtail": {
		FileName: "promtail.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "promtail.yml") + `server:
  http_listen_port: 9080
  grpc_listen_port: 0
positions:
  filename: ` + c.dataDir("promtail") + `/positions.yaml
clients:
  - url: http://` + c.host0() + `:3100/loki/api/v1/push
scrape_configs:
  - job_name: varlog
    static_configs:
      - targets: [localhost]
        labels:
          job: varlogs
          host: ` + c.hostName0() + `
          __path__: /var/log/*.log
`
		},
	},
	"pyroscope": {
		FileName: "pyroscope.yaml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "pyroscope.yaml") + `server:
  http_listen_address: 0.0.0.0
  http_listen_port: 4040
  # grpc 口默认 9095 与 loki 的 grpc 口撞（2026-11-24 真机 同机实锤），定版 9097 避让
  # （与种子端口登记一致）；metastore 客户端地址必须同步指向自身 grpc，否则默认
  # localhost:9095 连不上、/ready 503（2026-12-11 vn2 实锤）。
  grpc_listen_port: 9097
metastore:
  address: 127.0.0.1:9097
storage:
  # storage_prefix 是存储后端内的键前缀，禁带前导斜杠（绝对路径会让 pyroscope 启动即退出：
  # "storage prefix starts with a slash"——2026-11-24 真机 真部署实锤）；数据落盘目录由
  # systemd 单元 WorkingDirectory 下的相对路径承载，不走本字段。
  storage_prefix: pyroscope
`
		},
	},
	"redfish-exporter": {
		FileName: "redfish.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "redfish.yml") + `hosts:
  default:
    username: "admin"
    password: "password"
    scheme: https
    port: 443
metrics:
  all: true
`
		},
	},
	"syslog-ng": {
		FileName: "syslog-ng.conf", Format: "conf", Engine: model.GenEngineTemplateConf,
		Render: func(c wizardTplCtx) string {
			return `@version: 4.1
` + tplHeader("#", "syslog-ng.conf") + `options {
  chain_hostnames(off);
  flush_lines(0);
  use_dns(no);
  use_fqdn(no);
  create_dirs(yes);
  keep_hostname(yes);
};

source s_network {
  udp(ip(0.0.0.0) port(514));
  tcp(ip(0.0.0.0) port(514));
  syslog(ip(0.0.0.0) port(6514));
};

destination d_files {
  file("` + c.DeployRoot + `/logs/syslog-ng/$HOST/$YEAR-$MONTH-$DAY.log" create_dirs(yes));
};

log { source(s_network); destination(d_files); };
`
		},
	},
	"topology": {
		FileName: "devices.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			var b strings.Builder
			b.WriteString(tplHeader("#", "devices.yml"))
			b.WriteString("devices:\n")
			if len(c.Hosts) == 0 {
				b.WriteString("  []\n")
				return b.String()
			}
			for _, h := range c.Hosts {
				name := h.Name
				if name == "" {
					name = h.IP
				}
				fmt.Fprintf(&b, "  - name: %s\n    address: %s\n    type: server\n", name, h.IP)
			}
			return b.String()
		},
	},
	"vmauth": {
		FileName: "vmauth.yml", Format: "yaml", Engine: model.GenEngineTemplateYAML,
		Render: func(c wizardTplCtx) string {
			// 读写分流（Quick VERIFY-cluster-8 修正）：/insert/* → 全部 vminsert、/select/* → 全部 vmselect
			// 逐台 url_prefix 列表由 vmauth 负载均衡；顶层 url_prefix 保留首台 vmselect 兜底（H10 面板依赖）。
			var b strings.Builder
			b.WriteString(tplHeader("#", "vmauth.yml"))
			b.WriteString("# 启动参数：-auth.config=<本文件路径>（监听口缺省 :8427）\n")
			//  口径修正：unauthorized_user 只给查询面（/select）——写入面
			// （/insert）必须凭据（与 service/deploy RenderVMAuthConfig 注释口径
			// 一致；此前模板把 insert+select 全图给了未认证用户，等于没锁）。
			// 传输面口径（硬化⑤）：现行假设为内网可信段 HTTP；跨段部署必须 TLS。
			b.WriteString("# 未认证用户仅可查询（/select）；写入（/insert）须凭据。传输口径：内网可信段 HTTP 为现行假设，跨段必须 TLS。\n")
			// ：url_prefix 只认实查到的 vmselect 地址——主机 IP 缺位时
			// 不许再落 127.0.0.1 假默认（能跑通假象、查询面实际打到自己），
			// 留显式占位 <vmselect地址> 并在文件头注释写明下发前必须替换。
			selIP := ""
			for _, h := range c.Hosts {
				if h.IP != "" {
					selIP = h.IP
					break
				}
			}
			placeholder := selIP == ""
			if placeholder {
				selIP = "<vmselect地址>"
				b.WriteString("# 注意：url_prefix 中的 <vmselect地址> 是占位符——未取得实际 vmselect 主机地址，下发前必须替换为真实地址。\n")
			}
			b.WriteString("unauthorized_user:\n  url_prefix: \"http://" + selIP + ":8481/\"\n  url_map:\n")
			b.WriteString("    - src_paths:\n        - \"/select/.*\"\n      url_prefix:\n")
			wrote := false
			for _, h := range c.Hosts {
				if h.IP == "" {
					continue
				}
				fmt.Fprintf(&b, "        - \"http://%s:8481/\"\n", h.IP)
				wrote = true
			}
			if !wrote {
				b.WriteString("        - \"http://<vmselect地址>:8481/\"\n")
			}
			return b.String()
		},
	},
	// —— 无独立配置文件、配置即启动参数的组件：参数清单（flagfile 形态，一行一旗标） ——
	"victoria-metrics": {
		FileName: "victoria-metrics.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "victoria-metrics.flags") + `-storageDataPath=` + c.dataDir("victoria-metrics") + `
-httpListenAddr=:8428
-retentionPeriod=90d
-selfScrapeInterval=30s
`
		},
	},
	"victoria-logs": {
		FileName: "victoria-logs.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "victoria-logs.flags") + `-storageDataPath=` + c.dataDir("victoria-logs") + `
-httpListenAddr=:9428
-retentionPeriod=90d
`
		},
	},
	"vminsert": {
		FileName: "vminsert.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			rf := 2
			if len(c.Hosts) <= 1 {
				rf = 1 // 单台时副本因子不得大于节点数，否则写入被拒（Quick VERIFY-cluster-8 修正）
			}
			return tplHeader("#", "vminsert.flags") + `-httpListenAddr=:8480
-storageNode=` + c.nodes(8400) + `
-replicationFactor=` + fmt.Sprintf("%d", rf) + `
`
		},
	},
	"vmselect": {
		FileName: "vmselect.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			dedup := ""
			if len(c.Hosts) >= 2 {
				dedup = "-dedup.minScrapeInterval=1ms\n" // 多副本同一样本只返一条（Quick VERIFY-cluster-8 修正）
			}
			return tplHeader("#", "vmselect.flags") + `-httpListenAddr=:8481
-storageNode=` + c.nodes(8401) + `
-cacheDataPath=` + c.dataDir("vmselect") + `/cache
` + dedup
		},
	},
	"vmstorage": {
		FileName: "vmstorage.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "vmstorage.flags") + `-httpListenAddr=:8482
-vminsertAddr=:8400
-vmselectAddr=:8401
-storageDataPath=` + c.dataDir("vmstorage") + `
-retentionPeriod=90d
`
		},
	},
	"vmbackup": {
		FileName: "vmbackup.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			// 在线备份须先经 victoria-metrics 的快照接口建快照（缺 -snapshot.createURL / -snapshotName 时 vmbackup 拒绝运行）。
			return tplHeader("#", "vmbackup.flags") + `# 一次性任务：退出码 0 且备份目录生成即为成功
-storageDataPath=` + c.dataDir("victoria-metrics") + `
-snapshot.createURL=http://127.0.0.1:8428/snapshot/create
-dst=fs://` + c.DeployRoot + `/backups/vmbackup
-snapshot.createURL=http://127.0.0.1:8428/snapshot/create
`
		},
	},
	"vmrestore": {
		FileName: "vmrestore.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			return tplHeader("#", "vmrestore.flags") + `# 注意：执行前必须先停止 victoria-metrics，恢复完成后再启动。
-src=fs://` + c.DeployRoot + `/backups/vmbackup
-storageDataPath=` + c.dataDir("victoria-metrics") + `
`
		},
	},
	"vmctl": {
		FileName: "vmctl.flags", Format: "flags", Engine: model.GenEngineTemplateFlags,
		Render: func(c wizardTplCtx) string {
			dst := c.host0()
			if len(c.Hosts) > 1 && c.Hosts[1].IP != "" {
				dst = c.Hosts[1].IP
			}
			return tplHeader("#", "vmctl.flags") + `# 运行方式：vmctl vm-native <本文件旗标>（缺子命令会直接报错）。
-vm-native-src-addr=http://` + c.host0() + `:8428
-vm-native-dst-addr=http://` + dst + `:8428
`
		},
	},
}

// wizardDescriptorOf 组件 → 向导配置描述：模板注册表优先；注册表外组件回退既有引擎
// 映射（wizardEngineOf），保持原行为（categraf 2026-11-25 起有模板登记，走模板）。
func wizardDescriptorOf(key string) (wizardConfigDescriptor, bool) {
	if d, ok := wizardConfigDescriptors[key]; ok {
		return d, true
	}
	if engine, fileName, format, ok := wizardEngineOf(key); ok {
		_ = engine
		return wizardConfigDescriptor{FileName: fileName, Format: format, Engine: model.GenEngineTemplateTOML}, true
	}
	return wizardConfigDescriptor{}, false
}

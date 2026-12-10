package deploy

import (
	"bytes"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// platformTemplateMarkers 平台模板渲染的头部标记（任一命中即认平台
// 模板）：全部兜底模板与向导模板渲染的首行均含「平台模板默认版」或
// 「部署向导生成」字样。兜底刷新判定用：既有文件带此标记=平台模板渲染
// （可刷新为现行模板）；不带=操作者自备配置（永不覆盖）。
var platformTemplateMarkers = []string{"平台模板默认版", "部署向导生成"}

// isPlatformTemplateRender 既有文件是否为平台模板渲染——只看头部
// 1KB（标记恒在首行），防大文件误判/无谓扫描。
func isPlatformTemplateRender(b []byte) bool {
	head := b
	if len(head) > 1024 {
		head = head[:1024]
	}
	for _, m := range platformTemplateMarkers {
		if bytes.Contains(head, []byte(m)) {
			return true
		}
	}
	return false
}

// installDefaultConfig 部署期模板兜底（F-C1）：组件无配置版本可携时，按部署向导
// 同源模板渲染默认配置并落盘交付。内容与 internal/api/wizard_config_templates.go
// 的同名模板逐字一致——部署引擎不许 import api 层（api 层 import 部署引擎，
// 循环依赖），故此处留一份部署期副本；改动模板须两处同改，单测
// TestInstallDefaultConfigPrometheus 钉住关键行（自抓 job 与全局抓取间隔）。
//
// 兜底只覆盖「docker 模板声明了 configContainerPath、服务无配置起不来」的组件；
// 其余组件无模板=沿用旧口径静默跳过（不替未知组件编造配置）。
//
// F-V2：vmauth 是主机相关模板（默认后端=本机单节点 VM 地址，需目标主机管理 IP），
// 故另有 installDefaultConfigForHost；静态 installDefaultConfig 不覆盖它（不许
// 落 127.0.0.1 假默认——）。F-V3：telegraf-gnmi/telegraf 同理（仅 inputs.internal
// 的最小可跑形态，只保进程起得来、不进崩溃循环；设备订阅须经配置生成正式生成）。
// F-V4：alertmanager 同族——install 无配置即容器崩溃（缺 alertmanager.yml），故
// 静态兜底按向导模板渲染默认配置落盘＋挂载。F-V5：alloy 同族——run 缺位置参数
// （配置文件路径）即 exit 1，兜底为 alloy 主机相关模板（remote_write 指目标主机
// 单节点 VM :8428），走 installDefaultConfigForHost。
func installDefaultConfig(key string) (fileName, content string, ok bool) {
	switch key {
	case "prometheus":
		return "prometheus-server.yml", prometheusDefaultConfig, true
	case "alertmanager":
		return "alertmanager.yml", alertmanagerDefaultConfig, true
	case "telegraf":
		return "telegraf.conf", telegrafDefaultConfig, true
	case "telegraf-gnmi":
		return "telegraf-gnmi.conf", telegrafGnmiDefaultConfig, true
	case "redfish-exporter":
		return "redfish.yml", redfishDefaultConfig, true
	}
	return "", "", false
}

// installDefaultConfigFileName 模板兜底登记文件名（挂载源/unit 旗标只认文件名，
// 与内容渲染解耦——vmauth 的内容需主机 IP，但文件名固定）。
func installDefaultConfigFileName(key string) (string, bool) {
	switch key {
	case "prometheus":
		return "prometheus-server.yml", true
	case "alertmanager":
		return "alertmanager.yml", true
	case "alloy":
		return "config.alloy", true
	case "telegraf":
		return "telegraf.conf", true
	case "telegraf-gnmi":
		return "telegraf-gnmi.conf", true
	case "vmauth":
		return "vmauth.yml", true
	case "redfish-exporter":
		return "redfish.yml", true
	}
	return "", false
}

// installDefaultConfigForHost 主机相关模板兜底（F-V2/F-V5）：vmauth 默认后端=目标主机
// 单节点 VictoriaMetrics（http://<主机管理 IP>:8428）；alloy 默认 remote_write
// 同指该地址。hostIP 为空时不渲染（无真实后端地址宁可无兜底，不许落 127.0.0.1
// 假默认——容器内 localhost 是容器自身，）。其余组件走静态模板。
func installDefaultConfigForHost(key, hostIP string) (fileName, content string, ok bool) {
	if key == "vmauth" {
		if hostIP == "" {
			return "", "", false
		}
		return "vmauth.yml", vmauthDefaultConfig(hostIP), true
	}
	if key == "alloy" {
		if hostIP == "" {
			return "", "", false
		}
		return "config.alloy", alloyDefaultConfig(hostIP), true
	}
	return installDefaultConfig(key)
}

// fallbackConfigRef 模板兜底合成引用（ConfigVersionID=0 标记模板兜底、
// FilePath=向导登记名）：落盘位/挂载源/unit 旗标三处共用同一解析
// （resolveConfigHostPath），禁三处各拼一套。
func fallbackConfigRef(key string) (model.ConfigPayloadRef, bool) {
	fileName, ok := installDefaultConfigFileName(key)
	if !ok {
		return model.ConfigPayloadRef{}, false
	}
	return model.ConfigPayloadRef{FilePath: fileName}, true
}

// prometheusDefaultConfig prometheus 本体默认配置（与向导模板同文）：
// 自抓 localhost:9090（与部署模板 --web.enable-remote-write-receiver 同源，
// 可作 vmagent 的 remote_write 下一跳）。
const prometheusDefaultConfig = `# prometheus-server.yml —— mibui-fusion 平台模板默认版（部署向导生成）
# 按所选主机与部署根目录渲染；部署前请按实际环境核对，凭据请走凭据档案或「配置生成」页正式生成。
# 启动参数：--config.file=<本文件路径>（部署模板已带 --web.enable-remote-write-receiver，remote-write 接收默认开启，可作 vmagent 的 remote_write 下一跳）
global:
  scrape_interval: 15s
  evaluation_interval: 15s

scrape_configs:
  - job_name: "prometheus"
    static_configs:
      - targets: ["localhost:9090"]
`

// redfishDefaultConfig redfish-exporter 本体默认配置（2026-12-10 修复线补登，
// 与向导模板同文）：凭据为上游示例同款占位值（admin/password）——不可留空：
// exporter 0.11.0 的 gofish 0.4.1 在 Username 为空时不初始化 Service 句柄，
// 首次抓取必 panic（进程退出、systemd 反复拉起，真机＋VVP 双路实锤）；真实
// BMC 凭据须经凭据档案/配置生成正式下发替换。无此兜底时 install 单无配置
// 引用、unit 渲染判覆盖面外、冷装在 enable 步必败（订单 787 实锤）。
const redfishDefaultConfig = `# redfish.yml —— mibui-fusion 平台模板默认版（部署向导生成）
# 按所选主机与部署根目录渲染；部署前请按实际环境核对，凭据请走凭据档案或「配置生成」页正式生成。
hosts:
  default:
    username: "admin"
    password: "password"
    scheme: https
    port: 443
metrics:
  all: true
`

// alertmanagerDefaultConfig alertmanager 本体默认配置（F-V4，与向导模板同文）：
// 全局 resolve_timeout 5m、默认路由（receiver default、按 alertname 分组），
// 无接收方集成——只保容器起得来、不进崩溃循环；告警通道须经「配置生成」页正式生成。
const alertmanagerDefaultConfig = `# alertmanager.yml —— mibui-fusion 平台模板默认版（部署向导生成）
# 按所选主机与部署根目录渲染；部署前请按实际环境核对，凭据请走凭据档案或「配置生成」页正式生成。
global:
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

// alloyDefaultConfig alloy 默认配置（F-V5，与向导模板同文）：日志 info +
// 自抓 + remote_write 到目标主机单节点 VM（http://<hostIP>:8428/api/v1/write）。
// 只保 alloy run 带配置文件路径起得来；采集管线须经「配置生成」页正式生成。
func alloyDefaultConfig(hostIP string) string {
	return fmt.Sprintf(`// config.alloy —— mibui-fusion 平台模板默认版（部署向导生成）
// 按所选主机与部署根目录渲染；部署前请按实际环境核对，凭据请走凭据档案或「配置生成」页正式生成。
logging {
  level  = "info"
  format = "logfmt"
}

prometheus.exporter.self "default" { }

prometheus.remote_write "vm" {
  endpoint {
    url = "http://%s:8428/api/v1/write"
  }
}

prometheus.scrape "self" {
  targets    = prometheus.exporter.self.default.targets
  forward_to = [prometheus.remote_write.vm.receiver]
}
`, hostIP)
}

// telegrafDefaultConfig telegraf 最小可跑默认配置（与向导模板 pull 段同口）：
// 仅 outputs.prometheus_client（:9273/metrics，供探活与 vmagent 抓取），
// inputs 只有内建的 inputs.internal（telegraf 无 inputs 段拒绝启动，F-V3 复判）
// ——进程只保起得来、不进崩溃循环；采集输入须经「配置生成」页正式生成。
const telegrafDefaultConfig = `# telegraf.conf —— mibui-fusion 平台模板默认版（部署向导生成）
# 无写入关联首装兜底：仅 outputs.prometheus_client（:9273/metrics，供探活与 vmagent 抓取），inputs 只有内建的 inputs.internal。
# 采集输入（inputs.snmp/cpu/mem 等）须经「配置生成」页正式生成；本模板只保进程起得来、不进崩溃循环。
[agent]
  interval = "60s"
  flush_interval = "10s"
  omit_hostname = true

[[inputs.internal]]

[[outputs.prometheus_client]]
  listen = ":9273"
  path = "/metrics"
`

// telegrafGnmiDefaultConfig telegraf-gnmi 最小可跑默认配置（F-V3，与向导模板 pull
// 段同口）：仅 outputs.prometheus_client（:9274/metrics，供探活与 vmagent 抓取），
// inputs 只有内建的 inputs.internal（telegraf 无 inputs 段拒绝启动，F-V3 复判）
// ——设备 gNMI 订阅须经「配置生成」页正式生成（inputs.gnmi 按设备 gNMI 订阅档案逐台生成）；
// 本模板只保进程起得来、不进崩溃循环。
const telegrafGnmiDefaultConfig = `# telegraf-gnmi.conf —— mibui-fusion 平台模板默认版（部署向导生成）
# 无写入关联首装兜底：仅 outputs.prometheus_client（:9274/metrics，供探活与 vmagent 抓取），inputs 只有内建的 inputs.internal。
# 设备 gNMI 订阅须经「配置生成」页正式生成（inputs.gnmi 按设备 gNMI 订阅档案逐台生成）；本模板只保进程起得来、不进崩溃循环。
[agent]
  interval = "60s"
  flush_interval = "10s"
  omit_hostname = true

[[inputs.internal]]

[[outputs.prometheus_client]]
  listen = ":9274"
  path = "/metrics"
`

// vmauthDefaultConfig vmauth 独立部署默认配置（F-V2，与向导模板同口径）：
// 默认后端=目标主机单节点 VictoriaMetrics（http://<hostIP>:8428）；未认证用户
// 仅可查询（：写入面必须凭据——本模板不开放写入，写入须经「配置生成」页
// 正式生成带凭据的 auth 配置替换本模板）。
func vmauthDefaultConfig(hostIP string) string {
	return fmt.Sprintf(`# vmauth.yml —— mibui-fusion 平台模板默认版（部署向导生成）
# 启动参数：-auth.config=<本文件路径>（监听口缺省 :8427）
# 默认后端=本机单节点 VictoriaMetrics（http://%s:8428）。
# 未认证用户仅可查询（只读路径见下）；写入须凭据——请通过「配置生成」页正式生成带凭据的 auth 配置替换本模板。
unauthorized_user:
  url_map:
    - src_paths:
        - "/api/v1/query.*"
        - "/api/v1/query_range.*"
        - "/api/v1/labels.*"
        - "/api/v1/series.*"
        - "/api/v1/metadata.*"
        - "/api/v1/status/.*"
        - "/select/.*"
      url_prefix:
        - "http://%s:8428/"
`, hostIP, hostIP)
}

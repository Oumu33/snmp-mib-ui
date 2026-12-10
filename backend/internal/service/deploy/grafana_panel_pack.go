package deploy

// grafana_panel_pack.go —— PACK2 件二 grafana 组件面板包：
// 部署 grafana 时，除数据源 provisioning 外，按「指标数据源所连后端形态
// ＋同机已部署（running）组件」生成平台组件面板包，经 Grafana file
// provisioning 下发到文件夹「平台组件」（设备面板走 panelgen 的 API
// 下发、文件夹「设备面板」，两边不混）。
//
// 口径：
//   - 数据源一律经仪表盘模板变量 DS_METRICS（type=datasource）引用，
//     面板不写死 uid/地址；变量缺省值=provisioning 生成的指标源名。
//   - uid 前缀 mibui-plat-（与 panelgen 产物 uid 段分开）；重复部署同 uid
//     覆盖（file provisioning 按文件对账），不产生重复面板。
//   - 缺谁不带谁：后端形态识别不出就不出后端面板；同机没部署的组件不出。
//   - 无指标数据源关联：整包不生成，调用方在订单 detail 如实注记跳过原因。

import (
	"encoding/json"
	"fmt"
	"sort"

	"mibui-fusion/backend/internal/model"
)

// grafanaPanelPackDirName provisioning 内面板文件目录名（provider options.path 尾段）。
const grafanaPanelPackDirName = "platform"

// grafanaPanelFile 一份待下发文件（相对 provisioning 根的路径＋内容）。
type grafanaPanelFile struct {
	RelPath string
	Content string
}

// grafanaMetricsBackend 识别 grafana 指标数据源所连后端形态：
// vm_single|vm_cluster|prometheus；识别不出返回空串＋原因（不猜、不冒充）。
func (e *Engine) grafanaMetricsBackend(hostID int64) (string, string) {
	links, err := e.db.ListLinksForField(hostID, "grafana", "ds_metrics_url")
	if err != nil || len(links) == 0 {
		return "", "无指标数据源关联（ds_metrics_url 无 active 关联）"
	}
	l := links[0]
	key := l.TargetComponentKey
	if l.TargetKind == "datasource" && l.TargetDatasourceID != nil {
		ds, derr := e.db.GetDatasource(*l.TargetDatasourceID)
		if derr != nil || ds == nil {
			return "", "指标数据源实体不可读"
		}
		switch ds.Kind {
		case model.DatasourceKindPrometheus:
			return "prometheus", ""
		case model.DatasourceKindVictoriaMetrics:
			if ds.InstanceID != nil {
				if inst, ierr := e.db.GetInstanceByID(*ds.InstanceID); ierr == nil && inst != nil {
					key = inst.ComponentKey
				}
			}
			if key == "" {
				return "vm_single", ""
			}
		default:
			return "", "指标数据源类型为 " + ds.Kind + "（非指标后端）"
		}
	}
	switch key {
	case "vminsert", "vmselect", "vmauth":
		return "vm_cluster", ""
	case "victoria-metrics":
		return "vm_single", ""
	case "prometheus":
		return "prometheus", ""
	}
	return "", "指标数据源后端组件 " + key + " 形态未识别"
}

// grafanaHostComponents 同机已部署且 running 的组件键集合（缺谁不带谁的依据）。
func (e *Engine) grafanaHostComponents(hostID int64) map[string]bool {
	present := map[string]bool{}
	// InstancesForHost 带 components JOIN（ComponentKey 有值）；
	// ListInstancesOfHost 不填 ComponentKey，不许用它判组件在场。
	insts, err := e.db.InstancesForHost(hostID)
	if err != nil {
		return present
	}
	for _, in := range insts {
		if in.Status == model.InstanceRunning || in.Status == model.InstanceDegraded {
			present[in.ComponentKey] = true
		}
	}
	return present
}

// platPanel 一块 timeseries 面板（数据源经模板变量引用）。
func platPanel(id uint, title, expr, unit string, idx int) map[string]any {
	if unit == "" {
		unit = "short"
	}
	return map[string]any{
		"id":        id,
		"type":      "timeseries",
		"title":     title,
		"datasource": map[string]any{"type": "prometheus", "uid": "$DS_METRICS"},
		"gridPos":   map[string]any{"x": (idx % 3) * 8, "y": (idx / 3) * 8, "w": 8, "h": 8},
		"fieldConfig": map[string]any{
			"defaults": map[string]any{"unit": unit},
			"overrides": []any{},
		},
		"options": map[string]any{"legend": map[string]any{"displayMode": "list", "placement": "bottom"}},
		"targets": []any{map[string]any{"expr": expr, "refId": "A"}},
	}
}

// platDashboard 一块组件面板组（uid 带 mibui-plat- 前缀，与设备面板分段）。
func platDashboard(uid, title string, panels []map[string]any) map[string]any {
	return map[string]any{
		"title":         title,
		"uid":           uid,
		"schemaVersion": 39,
		"version":       1,
		"editable":      false,
		"refresh":       "30s",
		"time":          map[string]any{"from": "now-6h", "to": "now"},
		"templating": map[string]any{"list": []any{map[string]any{
			"name": "DS_METRICS", "label": "指标数据源", "type": "datasource",
			"query": "prometheus", "regex": "",
			"current": map[string]any{"text": "VictoriaMetrics", "value": "VictoriaMetrics"},
			"hide": 0, "multi": false, "includeAll": false,
		}}},
		"panels": panels,
	}
}

func platDashboardJSON(uid, title string, panels []map[string]any) string {
	raw, err := json.Marshal(platDashboard(uid, title, panels))
	if err != nil {
		return ""
	}
	return string(raw)
}

// grafanaPanelPack 按后端形态＋同机组件生成面板文件集（不含 provider 文件，
// provider 的 options.path 随通道不同，由 step 侧补）。返回空集时 reason 非空。
// 同批组件（与 grafana 同一张订单、拓扑序在后尚未落实例）也算在场——
// 首部署 grafana 与 vmagent 同单时实例行还没回写，只看同机会漏带。
func (e *Engine) grafanaPanelPack(plan *model.OrderTargetPlan, hostID int64) (files []grafanaPanelFile, uids []string, reason string) {
	shape, why := e.grafanaMetricsBackend(hostID)
	if shape == "" {
		// 无指标关联＝整包跳过；有关联但形态未识别＝只省后端面板，
		// 同机组件面板照常出（数据源变量在页面上可改选）。
		if links, lerr := e.db.ListLinksForField(hostID, "grafana", "ds_metrics_url"); lerr != nil || len(links) == 0 {
			return nil, nil, why
		}
	}
	present := e.grafanaHostComponents(hostID)
	if plan != nil {
		for _, k := range plan.ResolvedKeys {
			present[k] = true
		}
	}
	add := func(name, uid, title string, panels []map[string]any) {
		content := platDashboardJSON(uid, title, panels)
		if content == "" {
			return
		}
		files = append(files, grafanaPanelFile{
			RelPath: "dashboards/" + grafanaPanelPackDirName + "/" + name + ".json",
			Content: content,
		})
		uids = append(uids, uid)
	}
	if present["vmagent"] {
		add("vmagent", "mibui-plat-vmagent", "平台组件 · vmagent", []map[string]any{
			platPanel(1, "存活（up）", `max(up{job="vmagent"})`, "short", 0),
			platPanel(2, "远程写请求速率", "sum(rate(vmagent_remotewrite_requests_total[5m]))", "reqps", 1),
			platPanel(3, "远程写失败速率", "sum(rate(vmagent_remotewrite_errors_total[5m]))", "reqps", 2),
			platPanel(4, "待发数据量", "sum(vmagent_remotewrite_pending_data_bytes)", "bytes", 3),
			platPanel(5, "抓取目标数", "sum(vmagent_scrape_targets_total)", "short", 4),
		})
	}
	switch shape {
	case "vm_single", "vm_cluster":
		uid, title := "mibui-plat-vm", "平台组件 · VictoriaMetrics"
		if shape == "vm_cluster" {
			uid, title = "mibui-plat-vmcluster", "平台组件 · VictoriaMetrics 集群"
		}
		add("victoriametrics", uid, title, []map[string]any{
			platPanel(1, "写入速率（行/秒）", "sum(rate(vm_rows_inserted_total[5m]))", "rows/s", 0),
			platPanel(2, "查询速率", `sum(rate(vm_http_requests_total{path=~".*api/v1/query.*"}[5m]))`, "reqps", 1),
			platPanel(3, "存储占用", "sum(vm_data_size_bytes)", "bytes", 2),
		})
	case "prometheus":
		add("prometheus", "mibui-plat-prometheus", "平台组件 · Prometheus", prometheusPlatPanels())
	}
	if present["vmalert"] {
		rules := platPanel(1, "规则数", "sum(vmalert_alerting_rules)", "short", 0)
		rules["targets"] = []any{
			map[string]any{"expr": "sum(vmalert_alerting_rules)", "refId": "A", "legendFormat": "告警规则"},
			map[string]any{"expr": "sum(vmalert_recording_rules)", "refId": "B", "legendFormat": "记录规则"},
		}
		add("vmalert", "mibui-plat-vmalert", "平台组件 · vmalert", []map[string]any{
			rules,
			platPanel(2, "告警触发速率", "sum(rate(vmalert_alerts_fired_total[5m]))", "ops", 1),
			platPanel(3, "告警发送速率", "sum(rate(vmalert_alerts_sent_total[5m]))", "ops", 2),
			platPanel(4, "告警发送失败速率", "sum(rate(vmalert_alerts_send_errors_total[5m]))", "ops", 3),
		})
	}
	if shape != "prometheus" && present["prometheus"] {
		add("prometheus", "mibui-plat-prometheus", "平台组件 · Prometheus", prometheusPlatPanels())
	}
	if len(files) == 0 {
		if why != "" {
			return nil, nil, why + "；且同机无 vmagent/vmalert/prometheus 在跑"
		}
		return nil, nil, "同机无可带组件（vmagent/vmalert/prometheus 均未部署在跑），面板包不生成"
	}
	sort.Strings(uids)
	return files, uids, ""
}

// prometheusPlatPanels Prometheus 面板组（后端即 Prometheus 或同机部署了
// Prometheus 时共用同一组定义）。
func prometheusPlatPanels() []map[string]any {
	return []map[string]any{
		platPanel(1, "存活（up）", `max(up{job="prometheus"})`, "short", 0),
		platPanel(2, "远程写接收速率（样本/秒）", "sum(rate(prometheus_remote_storage_samples_in_total[5m]))", "ops", 1),
		platPanel(3, "TSDB 序列数", "prometheus_tsdb_head_series", "short", 2),
		platPanel(4, "TSDB 占用", "prometheus_tsdb_storage_blocks_bytes", "bytes", 3),
	}
}

// grafanaDashboardsProviderContent dashboards file provider 定义：
// 文件夹固定「平台组件」；options.path 是 Grafana 进程视角的路径——
// docker 通道 provisioning 目录 bind 在 /etc/grafana/provisioning，
// systemd 通道即主机真实路径。
func (e *Engine) grafanaDashboardsProviderContent(dockerMode bool) string {
	path := fmt.Sprintf("/etc/grafana/provisioning/dashboards/%s", grafanaPanelPackDirName)
	if !dockerMode {
		path = fmt.Sprintf("%s/etc/grafana/provisioning/dashboards/%s", e.cfg.DeployRoot, grafanaPanelPackDirName)
	}
	return fmt.Sprintf(`# 由 mibui-fusion 部署引擎生成（禁手改；平台组件面板包，文件夹与设备面板分开）
apiVersion: 1
providers:
  - name: mibui-platform
    orgId: 1
    folder: 平台组件
    type: file
    disableDeletion: true
    updateIntervalSeconds: 30
    allowUiUpdates: false
    options:
      path: %s
      foldersFromFilesStructure: false
`, path)
}

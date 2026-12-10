package deploy

// grafana_dashboards.go —— 第二包第 4 件：grafana 组件面板包。
// 部署 grafana 的订单在「渲染配置」附带的 provisioning 步，按该 grafana 关联的指标数据源
// 所连后端、同批（本单）与同机（该主机已部署实例）的组件，生成「平台组件」面板包并落盘：
//   - vmagent：up、remote_write 请求/失败速率、抓取目标数；
//   - VictoriaMetrics 单机或集群（按数据源后端二选一形态）：写入量、查询量、存储占用；
//   - vmalert：规则数、告警发送速率；
//   - Prometheus（部署了才带）：up、remote-write 接收量、TSDB 占用。
// 缺谁不带谁，回执里逐项写明未带原因。
// 数据源绑定：每张面板 datasource.uid = "${ds}"，ds 为 datasource 类型模板变量（缺省取
// Grafana 默认数据源，即 provisioning 的指标源）——不写死 uid、不写死地址。
// 文件夹：provisioning dashboards provider 固定落 Grafana 文件夹「平台组件」；设备面板（panelgen
// 经 API 下发）不走本通道，两边不混。
// 幂等：面板 uid 固定为 mibui-comp-<包名>（与 panelgen 的 mibui-dev- 前缀区分），重复部署同 uid
// 覆盖；落盘前清掉本目录旧的 mibui-comp-*.json，不再适用的包随之移除，不留重复面板。
// 指标名按各组件官方 /metrics 口径登记；面板出曲线的前提是这些组件自身的 /metrics 已被抓取进
// 所选数据源（专线验收时与源端指标对账）。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

const (
	platformDashboardFolder    = "平台组件"
	platformDashboardFolderUID = "mibui-platform-components"
	platformDashboardUIDPrefix = "mibui-comp-"
	platformDashboardSchema    = 39 // Grafana 11 锚点；低于目标版本时由 Grafana 侧自动迁移
)

// compPanel 面板定义（timeseries 或 stat）。
type compPanel struct {
	Title  string
	Expr   string
	Legend string
	Unit   string
	Stat   bool
}

// compDashboard 一个组件面板包。
type compDashboard struct {
	Key    string // 包名（进 uid 与文件名）
	Title  string
	Panels []compPanel
}

func vmagentDashboard() compDashboard {
	return compDashboard{Key: "vmagent", Title: "平台组件 · vmagent", Panels: []compPanel{
		{Title: "vmagent 在线（up）", Expr: `up{job="vmagent"}`, Legend: "{{instance}}", Stat: true},
		{Title: "抓取目标数（up）", Expr: `sum(vm_promscrape_targets{status="up"})`, Stat: true},
		{Title: "remote_write 请求速率", Expr: `sum(rate(vmagent_remotewrite_requests_total[5m]))`, Unit: "reqps"},
		{Title: "remote_write 失败速率", Expr: `sum(rate(vmagent_remotewrite_requests_total{status_code!~"2.."}[5m]))`, Unit: "reqps"},
	}}
}

func vmSingleDashboard() compDashboard {
	return compDashboard{Key: "victoria-metrics", Title: "平台组件 · VictoriaMetrics 单机", Panels: []compPanel{
		{Title: "写入量（行/秒）", Expr: `sum(rate(vm_rows_inserted_total[5m]))`, Unit: "short"},
		{Title: "查询量（请求/秒）", Expr: `sum(rate(vm_http_requests_total{path=~"/api/v1/query.*"}[5m]))`, Unit: "reqps"},
		{Title: "存储占用", Expr: `sum(vm_data_size_bytes)`, Unit: "bytes"},
	}}
}

func vmClusterDashboard() compDashboard {
	return compDashboard{Key: "vm-cluster", Title: "平台组件 · VictoriaMetrics 集群", Panels: []compPanel{
		{Title: "写入量（vminsert，行/秒）", Expr: `sum(rate(vm_rows_inserted_total[5m]))`, Unit: "short"},
		{Title: "查询量（vmselect，请求/秒）", Expr: `sum(rate(vm_http_requests_total{path=~".*/api/v1/query.*"}[5m]))`, Unit: "reqps"},
		{Title: "存储占用（vmstorage）", Expr: `sum(vm_data_size_bytes)`, Unit: "bytes"},
	}}
}

func vmalertDashboard() compDashboard {
	return compDashboard{Key: "vmalert", Title: "平台组件 · vmalert", Panels: []compPanel{
		{Title: "告警规则数", Expr: `count(vmalert_alerting_rules_last_evaluation_samples)`, Stat: true},
		{Title: "记录规则数", Expr: `count(vmalert_recording_rules_last_evaluation_samples)`, Stat: true},
		{Title: "告警发送速率", Expr: `sum(rate(vmalert_alerts_sent_total[5m]))`, Unit: "short"},
	}}
}

func prometheusDashboard() compDashboard {
	return compDashboard{Key: "prometheus", Title: "平台组件 · Prometheus", Panels: []compPanel{
		{Title: "Prometheus 在线（up）", Expr: `up{job="prometheus"}`, Legend: "{{instance}}", Stat: true},
		{Title: "remote-write 接收量（请求/秒）", Expr: `sum(rate(prometheus_http_requests_total{handler="/api/v1/write"}[5m]))`, Unit: "reqps"},
		{Title: "TSDB 块占用", Expr: `sum(prometheus_tsdb_storage_blocks_bytes)`, Unit: "bytes"},
		{Title: "TSDB 头部序列数", Expr: `sum(prometheus_tsdb_head_series)`, Unit: "short"},
	}}
}

// buildComponentDashboardJSON 生成单个面板包 JSON（数据源经 ${ds} 变量绑定）。
func buildComponentDashboardJSON(d compDashboard) ([]byte, error) {
	ds := map[string]any{"type": "prometheus", "uid": "${ds}"}
	panels := make([]any, 0, len(d.Panels))
	x, y := 0, 0
	for i, p := range d.Panels {
		w, h := 12, 8
		typ := "timeseries"
		if p.Stat {
			w, h, typ = 6, 4, "stat"
		}
		if x+w > 24 {
			x, y = 0, y+8
		}
		unit := p.Unit
		if unit == "" {
			unit = "short"
		}
		panels = append(panels, map[string]any{
			"id":         i + 1,
			"type":       typ,
			"title":      p.Title,
			"datasource": ds,
			"gridPos":    map[string]any{"x": x, "y": y, "w": w, "h": h},
			"targets": []any{map[string]any{
				"refId": "A", "datasource": ds, "expr": p.Expr, "legendFormat": p.Legend,
			}},
			"fieldConfig": map[string]any{"defaults": map[string]any{"unit": unit}, "overrides": []any{}},
		})
		x += w
		if x >= 24 {
			x, y = 0, y+8
		}
	}
	dash := map[string]any{
		"uid":           platformDashboardUIDPrefix + d.Key,
		"title":         d.Title,
		"tags":          []string{"mibui", "platform-component"},
		"schemaVersion": platformDashboardSchema,
		"version":       1,
		"editable":      false,
		"time":          map[string]any{"from": "now-6h", "to": "now"},
		"refresh":       "30s",
		"templating": map[string]any{"list": []any{map[string]any{
			"name": "ds", "label": "数据源", "type": "datasource", "query": "prometheus",
			"refresh": 1, "hide": 0, "current": map[string]any{},
		}}},
		"panels": panels,
	}
	return json.MarshalIndent(dash, "", "  ")
}

// platformDashboardProviderYAML dashboards provider：文件夹「平台组件」，path=面板 JSON 目录
// （systemd 为宿主绝对路径，docker 为容器内 /etc/grafana/provisioning 下同位）。
func platformDashboardProviderYAML(path string) string {
	var b strings.Builder
	b.WriteString("# 由 mibui-fusion 部署引擎生成（禁手改；重新部署 grafana 覆盖）\n")
	b.WriteString("apiVersion: 1\n")
	b.WriteString("providers:\n")
	b.WriteString("  - name: mibui-platform-components\n")
	b.WriteString("    orgId: 1\n")
	fmt.Fprintf(&b, "    folder: %s\n", platformDashboardFolder)
	fmt.Fprintf(&b, "    folderUid: %s\n", platformDashboardFolderUID)
	b.WriteString("    type: file\n")
	b.WriteString("    disableDeletion: false\n")
	b.WriteString("    allowUiUpdates: false\n")
	b.WriteString("    updateIntervalSeconds: 60\n")
	b.WriteString("    options:\n")
	fmt.Fprintf(&b, "      path: %s\n", path)
	return b.String()
}

// grafanaDashboardPlan 面板包选择结果。
type grafanaDashboardPlan struct {
	Dashboards []compDashboard
	Omitted    map[string]string // 包名 → 未带原因
	Backend    string            // 指标数据源所连后端组件键（推断不到为空）
}

// grafanaMetricsBackendKey 指标数据源关联所连后端：数据源目标按数据源类型/所属实例判定，
// 实例目标取目标组件键；推断不到返回空串（不猜）。返回 (key, ok)。
// ZV392 基线修复（2026-11-27 同步缺陷）：本文件与 grafana_panel_pack.go 曾各带一版同名
// grafanaMetricsBackend（本线 (key, ok)、panel_pack 线 (shape, why)），重复声明整包编译失败
// ——收口为两名单一出处：本函数改名保留 (key, ok) 语义，panel_pack 线版本为本包唯一定义；
// 两线调用侧零适配、语义零改。
func (e *Engine) grafanaMetricsBackendKey(hostID int64) (key string, ok bool) {
	links, err := e.db.ListLinksForField(hostID, "grafana", "ds_metrics_url")
	if err != nil || len(links) == 0 {
		return "", false
	}
	l := links[0]
	if l.TargetKind == "datasource" && l.TargetDatasourceID != nil {
		ds, derr := e.db.GetDatasource(*l.TargetDatasourceID)
		if derr == nil && ds != nil {
			if ds.InstanceID != nil {
				if insts, ierr := e.db.ListInstances(); ierr == nil {
					for _, in := range insts {
						if in.ID == *ds.InstanceID {
							return in.ComponentKey, true
						}
					}
				}
			}
			if ds.Kind == model.DatasourceKindPrometheus {
				return "prometheus", true
			}
			if strings.Contains(ds.BaseURL, "/select/") {
				return "vmselect", true
			}
			return "", true
		}
		return "", true
	}
	return l.TargetComponentKey, true
}

// planGrafanaDashboards 按指标数据源后端 + 同批 + 同机已部署组件选择面板包；无指标数据源返回 nil。
func (e *Engine) planGrafanaDashboards(plan *model.OrderTargetPlan, hostID int64) *grafanaDashboardPlan {
	backend, hasMetrics := e.grafanaMetricsBackendKey(hostID)
	if !hasMetrics {
		return nil
	}
	present := map[string]bool{}
	if plan != nil {
		for _, k := range plan.ResolvedKeys {
			present[k] = true
		}
		for _, k := range plan.ComponentKeys {
			present[k] = true
		}
	}
	if insts, err := e.db.InstancesForHost(hostID); err == nil {
		for _, in := range insts {
			if in.Status != model.InstanceUndeployed {
				present[in.ComponentKey] = true
			}
		}
	}
	if backend != "" {
		present[backend] = true
	}
	out := &grafanaDashboardPlan{Omitted: map[string]string{}, Backend: backend}
	if present["vmagent"] {
		out.Dashboards = append(out.Dashboards, vmagentDashboard())
	} else {
		out.Omitted["vmagent"] = "同批与同机均未部署 vmagent"
	}
	cluster := backend == "vmselect" || backend == "vmauth" || backend == "vminsert" ||
		present["vmselect"] || present["vminsert"] || present["vmstorage"]
	single := backend == "victoria-metrics" || present["victoria-metrics"]
	switch {
	case backend == "victoria-metrics":
		out.Dashboards = append(out.Dashboards, vmSingleDashboard())
		out.Omitted["vm-cluster"] = "指标数据源连的是 VictoriaMetrics 单机，按单机形态出面板"
	case cluster:
		out.Dashboards = append(out.Dashboards, vmClusterDashboard())
		out.Omitted["victoria-metrics"] = "指标数据源/同批同机为 VictoriaMetrics 集群，按集群形态出面板"
	case single:
		out.Dashboards = append(out.Dashboards, vmSingleDashboard())
		out.Omitted["vm-cluster"] = "未部署 VictoriaMetrics 集群组件"
	default:
		out.Omitted["victoria-metrics"] = "指标数据源未连 VictoriaMetrics，同批与同机也未部署"
		out.Omitted["vm-cluster"] = "指标数据源未连 VictoriaMetrics，同批与同机也未部署"
	}
	if present["vmalert"] {
		out.Dashboards = append(out.Dashboards, vmalertDashboard())
	} else {
		out.Omitted["vmalert"] = "同批与同机均未部署 vmalert"
	}
	if present["prometheus"] {
		out.Dashboards = append(out.Dashboards, prometheusDashboard())
	} else {
		out.Omitted["prometheus"] = "未部署 Prometheus（部署了才带）"
	}
	return out
}

// grafanaDashboardsDir 面板 JSON 宿主目录（provisioning 目录下，docker 通道随目录 bind 进容器）。
func (e *Engine) grafanaDashboardsDir() string {
	return e.grafanaProvisioningDir() + "/dashboards/platform"
}

// stepGrafanaDashboards 落盘 provider + 面板包（先清旧的 mibui-comp-*.json）。无指标数据源
// 关联时不生成，回执写明跳过原因（不报错、不拦单）。
func (e *Engine) stepGrafanaDashboards(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, hostID int64, docker bool) (map[string]any, error) {
	dp := e.planGrafanaDashboards(plan, hostID)
	if dp == nil {
		return map[string]any{"skipped": true, "reason": "该 grafana 无指标数据源关联，不生成平台组件面板包"}, nil
	}
	hostDir := e.grafanaDashboardsDir()
	providerPath := hostDir
	if docker {
		providerPath = "/etc/grafana/provisioning/dashboards/platform"
	}
	if r, err := ch.Run(ctx, "/bin/mkdir -p "+sshx.ShellQuote(hostDir)+" && /bin/rm -f "+sshx.ShellQuote(hostDir)+"/"+platformDashboardUIDPrefix+"*.json", sshx.RunOpts{}); err != nil {
		return nil, fmt.Errorf("平台组件面板目录准备失败: %w", err)
	} else if r != nil && r.ExitCode != 0 {
		return nil, fmt.Errorf("平台组件面板目录准备失败（退出码 %d）", r.ExitCode)
	}
	type fileRec struct {
		Path   string `json:"path"`
		SHA256 string `json:"sha256"`
	}
	files := []fileRec{}
	put := func(path string, content []byte) error {
		if err := ch.PutFile(ctx, path, content, 0o644); err != nil {
			return fmt.Errorf("%s 落盘失败: %w", path, err)
		}
		rh, err := ch.RemoteHash(ctx, path)
		if err != nil {
			return fmt.Errorf("%s 远端哈希对账失败: %w", path, err)
		}
		sum := sha256.Sum256(content)
		want := hex.EncodeToString(sum[:])
		if rh != want {
			return fmt.Errorf("%s 远端哈希与本地不符（落地不完整）", path)
		}
		files = append(files, fileRec{Path: path, SHA256: want})
		return nil
	}
	providerFile := e.grafanaProvisioningDir() + "/dashboards/mibui-platform.yaml"
	if err := put(providerFile, []byte(platformDashboardProviderYAML(providerPath))); err != nil {
		return nil, err
	}
	uids := []string{}
	for _, d := range dp.Dashboards {
		body, err := buildComponentDashboardJSON(d)
		if err != nil {
			return nil, fmt.Errorf("面板包 %s 生成失败: %w", d.Key, err)
		}
		if err := put(hostDir+"/"+platformDashboardUIDPrefix+d.Key+".json", body); err != nil {
			return nil, err
		}
		uids = append(uids, platformDashboardUIDPrefix+d.Key)
	}
	omitted := make([]string, 0, len(dp.Omitted))
	for k := range dp.Omitted {
		omitted = append(omitted, k)
	}
	sort.Strings(omitted)
	om := make([]map[string]string, 0, len(omitted))
	for _, k := range omitted {
		om = append(om, map[string]string{"pack": k, "reason": dp.Omitted[k]})
	}
	return map[string]any{
		"folder":             platformDashboardFolder,
		"dashboard_uids":     uids,
		"omitted":            om,
		"datasource_binding": "模板变量 ${ds}（datasource 类型，缺省取默认指标源）",
		"metrics_backend":    dp.Backend,
		"files":              files,
	}, nil
}

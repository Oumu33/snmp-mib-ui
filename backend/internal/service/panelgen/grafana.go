// grafana.go —— Grafana 下发（MIB 面板包范围第 4 件）。
//
// 解法口径（MIB-PANEL-PACKAGE.md「Bug 解法」2）：
//   - 下发前先读目标 Grafana 版本，按大版本选 Dashboard schemaVersion；
//   - 数据源按 UID 绑定，不写死名字；
//   - 同 UID 重复下发即更新（overwrite），不刷重复面板；
//   - 下发后按 UID 回读校验：面板数与每张面板的数据源 UID 必须与生成一致，
//     不一致判下发失败（UpsertAndVerify 返回错误），不算成功。
package panelgen

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

// SchemaForVersion Grafana 大版本 → Dashboard schemaVersion（锚点取各大版本发布值；
// 未知版本钳制到最近锚点，宁可低 schema 由 Grafana 侧迁移，不冒进用未来版本）。
func SchemaForVersion(version string) int {
	major := 0
	if v := strings.TrimPrefix(version, "v"); v != "" {
		parts := strings.SplitN(v, ".", 2)
		major, _ = strconv.Atoi(parts[0])
	}
	switch {
	case major <= 8:
		return 30
	case major == 9:
		return 36
	case major == 10:
		return 38
	case major == 11:
		return 39
	default: // 12+
		return 41
	}
}

// stateColor 状态名 → Grafana 色名：正常绿、故障红、过渡橙/黄、休眠紫，
// 未登记一律灰（未知不涂绿——平台红线）。
func stateColor(name string) string {
	switch name {
	case "up", "normal", "active", "ok", "online", "ready", "deliveringPower", "on":
		return "green"
	case "down", "abnormal", "deactive", "notFunctioning", "powerbutabnormal", "linefail", "fault", "otherFault", "faulty", "critical", "nonRecoverable", "failed", "offline", "failure",
		"postFailure", "entityAbsent", "stackError", "stackPortFailed", "sfpRecvError", "sfpSendError", "sfpBothError", "sfpRecvExceedUpperLimit", "sfpRecvBelowLowerLimit", "sfpSendExceedUpperLimit", "sfpSendBelowLowerLimit", "fanError", "psuError", "rpsError", "moduleFaulty", "sensorError", "hardwareFaulty":
		return "red"
	case "lowerLayerDown", "existnopower", "nonCritical", "degraded", "nearThresholdError", "poeError", "stackPortBlocked":
		return "orange"
	case "testing", "existreadypower", "searching", "test":
		return "yellow"
	case "dormant":
		return "purple"
	default:
		return "gray"
	}
}

// grafanaType 面板形态 → Grafana 面板类型与关键选项。
func grafanaType(k Kind) string {
	switch k {
	case KindStatus, KindTable:
		return "table"
	case KindGaugeScalar, KindStat:
		return "stat"
	case KindGaugePct:
		return "gauge"
	case KindBarGauge:
		return "bargauge"
	default:
		return "timeseries"
	}
}

// grafanaUnit 平台单位 → Grafana unit id（percent 本包口径为 0–100，用 percent；
 // Mbps/cps 无标准 id 时用字面 short 并在标题注记单位，见 Mapping.Note）。
func grafanaUnit(u string) string {
	switch u {
	case "bps", "Bps":
		return "Bps"
	case "percent":
		return "percent"
	case "s":
		return "s"
	case "bytes":
		return "bytes"
	case "ms":
		return "ms"
	default:
		return "short"
	}
}

// dashboardWindow 默认时间窗分档（用户裁定）：总览 3h 长窗、单机下钻 15m 短窗。
var dashboardWindow = "now-3h"

// SetDashboardWindow 下发前按看板形态设定默认窗（single=true 单机短窗）。
func SetDashboardWindow(single bool) {
	if single {
		dashboardWindow = "now-15m"
	} else {
		dashboardWindow = "now-3h"
	}
}

// BuildDashboard 生成 Dashboard JSON（map 形态，交由调用方序列化）。
// 布局：每行两张图（12/24 列），状态表整行宽。
// groupOf 自动配图面板的版式分组（规格表一节分组行）。
func groupOf(p *PanelSpec) string {
	switch p.Kind {
	case KindStat:
		if p.ColorMode == "background" && p.GraphMode == "area" {
			return "throughput"
		}
		return "overview"
	case KindGaugePct, KindGaugeScalar:
		return "utilization"
	case KindBarGauge:
		return "top"
	case KindStatus:
		return "overview"
	case KindTable:
		return "list"
	default:
		return "trends"
	}
}

var groupTitles = map[string]string{
	"overview":    "概览 · Overview",
	"utilization": "使用率 · Utilization",
	"throughput":  "吞吐 · Throughput",
	"top":         "排行 · Top",
	"list":        "清单 · Inventory",
	"trends":      "趋势 · Trends",
}

func BuildDashboard(title, uid, dsUID string, schemaVersion int, panels []*PanelSpec) map[string]any {
	out := make([]any, 0, len(panels))
	// 分组行仅在自动配图路径启用（全部面板带尺寸）；SNMP 面板包不带尺寸，
	// 布局与从前逐字一致。
	grouping := len(panels) > 0
	for _, p := range panels {
		if p.W <= 0 {
			grouping = false
			break
		}
	}
	x, y, rowH := 0, 0, 0
	statIdx := 0
	nextID := 0
	curGroup := ""
	for _, p := range panels {
		if grouping {
			if g := groupOf(p); g != curGroup {
				curGroup = g
				if x > 0 {
					x, y, rowH = 0, y+rowH, 0
				}
				nextID++
				out = append(out, map[string]any{
					"id": nextID, "type": "row", "title": groupTitles[g],
					"collapsed": false, "panels": []any{},
					"gridPos": map[string]any{"x": 0, "y": y, "w": 24, "h": 1},
				})
				y++
			}
		}
		w, h := p.W, p.H
		if w <= 0 {
			w = 12
			if p.Kind == KindStatus {
				w = 24
			}
		}
		if h <= 0 {
			h = 8
		}
		if x+w > 24 {
			x, y, rowH = 0, y+rowH, 0
		}
		// 大数字卡纯色字：无阈值时按色板轮转派强调色（规格表一节）。
		// KindGaugeScalar 同为 stat 图型，一并派色——否则 Grafana 默认色把
		// 运行时长这类中性量渲染成报警红（2026-11-26 单机页活验实证）。
		spec := p
		if (p.Kind == KindStat || p.Kind == KindGaugeScalar) && p.ColorMode == "value" && len(p.Thresholds) == 0 {
			cp := *p
			cp.Thresholds = []ThresholdStep{{nil, AccentPalette[statIdx%len(AccentPalette)]}}
			spec = &cp
		}
		if p.Kind == KindStat || p.Kind == KindGaugeScalar {
			statIdx++
		}
		nextID++
		panel := map[string]any{
			"id":    nextID,
			"type":  grafanaType(p.Kind),
			"title": p.Title,
			"datasource": map[string]any{
				"type": "prometheus",
				"uid":  dsUID,
			},
			"gridPos": map[string]any{"x": x, "y": y, "w": w, "h": h},
			"targets": []any{
				map[string]any{
					"refId":      "A",
					"expr":       p.PromQL,
					"legendFormat": legendFor(p),
					"instant":    p.Kind == KindStatus || p.Kind == KindStat || p.Kind == KindTable ||
						p.Kind == KindGaugePct || p.Kind == KindBarGauge,
					"format": targetFormat(p),
				},
			},
			"fieldConfig": fieldConfigFor(spec),
			"options":     optionsFor(spec),
		}
		if p.ExtraExpr != "" {
			// 合并表（ #10）：B 查询同为即时表格，与 A 在 Grafana 侧 merge。
			bInstant, bFormat := false, "time_series"
			if p.MergeTable {
				bInstant, bFormat = true, "table"
			}
			tg := panel["targets"].([]any)
			panel["targets"] = append(tg, map[string]any{
				"refId": "B", "expr": p.ExtraExpr,
				"legendFormat": p.ExtraLegend, "instant": bInstant, "format": bFormat,
			})
		}
		if p.Kind == KindTable && p.MergeTable {
			//  #10 汇总面：双查询先 merge（按共同标签 device_name 拼行），
			// 再 organize 定列名与列序——值列改双语对照名，不露 Value/Value 1 原名。
			panel["transformations"] = []any{
				map[string]any{"id": "merge", "options": map[string]any{}},
				map[string]any{
					"id": "organize",
					"options": map[string]any{
						"excludeByName": map[string]any{"Time": true},
						"renameByName": map[string]any{
							// merge 后双值列按 refId 命名（Value #A=主查询、Value #B=ExtraExpr，
							// 2026-11-28 Grafana 13.3 活验实证）。
							"Value #A": "入流量 · Inbound",
							"Value #B": "出流量 · Outbound",
						},
						"indexByName": map[string]any{"device_name": 0},
					},
				},
			}
		}
		if p.LinkField != "" {
			fc := panel["fieldConfig"].(map[string]any)
			ov := fc["overrides"].([]any)
			fc["overrides"] = append(ov, map[string]any{
				"matcher": map[string]any{"id": "byName", "options": p.LinkField},
				"properties": []any{
					map[string]any{"id": "links", "value": []any{
						map[string]any{"title": "打开单机页", "url": p.LinkURL, "targetBlank": false},
					}},
				},
			})
		}
		if p.Kind == KindTable || p.Kind == KindStatus {
			//  #17：表格列名本地化——列头走语义名（值列=符号语义名、
			// 标签列=双语语义名），原始字段名只留字段说明（description），
			// 不再让 hh3cDevMFanNum 这类原名直接当列头。
			fc := panel["fieldConfig"].(map[string]any)
			ov := fc["overrides"].([]any)
			fc["overrides"] = append(ov, tableColumnOverrides(p)...)
		}
		if p.Kind == KindTable && p.OID != "" && p.StringTable {
			// MIB 字符串表（XCC 式厂商字符串读数/状态）：值列恒为 1 无意义，
			// 真内容在同名标签（字符串原文）与关联键标签（名称列）里；
			// 隐去簿记标签与 Time/Value，只留索引＋名称＋值成表。
			idx := map[string]any{}
			if p.IndexLabel != "" {
				idx[p.IndexLabel] = 0
			}
			panel["transformations"] = []any{
				map[string]any{
					"id": "organize",
					"options": map[string]any{
						"excludeByName": map[string]any{
							"__name__": true, "collector_instance": true, "device_id": true,
							"device_name": true, "instance": true, "job": true, "module": true,
							"Time": true, "Value": true,
						},
						"renameByName": map[string]any{
							p.Symbol: "值",
						},
						"indexByName": idx,
					},
				},
			}
		}
		if p.Kind == KindTable && p.OID != "" && !p.StringTable && !p.MergeTable {
			// 数值清单表（如 #5 基数分流清单）：数据就在 Value 列——只隐去
			// 簿记标签与 Time，Value 必须保留（此前与字符串表共用一支、
			// excludeByName 含 Value，清单表渲染后只剩标签列、值列整列
			// 丢失，2026-11-28 device 32 光功率清单活验实证）。
			idx := map[string]any{}
			if p.IndexLabel != "" {
				idx[p.IndexLabel] = 0
			}
			panel["transformations"] = []any{
				map[string]any{
					"id": "organize",
					"options": map[string]any{
						"excludeByName": map[string]any{
							"__name__": true, "collector_instance": true, "device_id": true,
							"device_name": true, "instance": true, "job": true, "module": true,
							"Time": true,
						},
						"indexByName": idx,
					},
				},
			}
		}
		if p.StateSet && p.Kind == KindStatus {
			// 状态集表格：只留接口名＋状态两列（状态名在同名标签里），其余簿记标签全隐藏
			panel["transformations"] = []any{
				map[string]any{
					"id": "organize",
					"options": map[string]any{
						"excludeByName": map[string]any{
							"__name__": true, "collector_instance": true, "device_id": true,
							"device_name": true, "instance": true, "job": true, "module": true,
							"ifIndex": true, "Value": true,
						},
						"renameByName": map[string]any{
							"ifName": "接口", p.Symbol: "状态",
						},
					},
				},
			}
		}
		out = append(out, panel)
		x += w
		if h > rowH {
			rowH = h
		}
		if x >= 24 {
			x, y, rowH = 0, y+rowH, 0
		}
	}
	return map[string]any{
		"title":         title,
		"uid":           uid,
		"schemaVersion": schemaVersion,
		"version":       1,
		"time":          map[string]any{"from": dashboardWindow, "to": "now"},
		"refresh":       "30s",
		"panels":        out,
	}
}

// tableLabelNames 表格标签列的双语语义名（ #17）。只列采集面实证出现过的
// 索引/身份标签；未登记的标签列保持原名（不猜语义）。
var tableLabelNames = map[string]string{
	"entPhysicalName":  "实体名称 · Physical Name",
	"entPhysicalIndex": "实体索引 · Physical Index",
	"entPhysicalDescr": "实体描述 · Physical Description",
	"entPhysicalClass": "实体类型 · Physical Class",
	"ifName":           "接口名称 · Interface Name",
	"ifDescr":          "接口描述 · Interface Description",
	"ifIndex":          "接口索引 · Interface Index",
	"ifAlias":          "接口别名 · Interface Alias",
	"device_name":      "设备名称 · Device Name",
	"device_id":        "设备 ID · Device ID",
	"hrDeviceIndex":    "设备索引 · Device Index",
	"hrDeviceDescr":    "设备描述 · Device Description",
	"hrStorageIndex":   "存储索引 · Storage Index",
	"hrStorageDescr":   "存储描述 · Storage Description",
}

// tableColumnOverrides 表格/状态表列头本地化覆写（ #17）：值列与状态列
// 显示符号语义名、时间列与标签列显示双语语义名；原始字段名降为字段说明。
func tableColumnOverrides(p *PanelSpec) []any {
	mk := func(field, display, raw string) map[string]any {
		return map[string]any{
			"matcher": map[string]any{"id": "byName", "options": field},
			"properties": []any{
				map[string]any{"id": "displayName", "value": display},
				map[string]any{"id": "description", "value": raw},
			},
		}
	}
	out := []any{mk("Time", "时间 · Time", "Time")}
	if p.Title != "" && !p.MergeTable {
		// 合并表的双值列由 organize 定名（入/出对照），不走单值列覆写。
		out = append(out, mk("Value", p.Title, p.Symbol))
		if p.Symbol != "" {
			// 状态集形态下状态列以符号名为列名，同口径本地化。
			out = append(out, mk(p.Symbol, p.Title, p.Symbol))
		}
	}
	// 标签列覆写整表已知语义名：表中实际出现的标签列随查询结果定
	// （如实体表除 entPhysicalName 外还有 entPhysicalIndex 列），
	// byName 覆写对不存在的列无副作用——只认登记过的语义名、不猜。
	// 2026-11-28 活验教训：只覆写 IndexLabel 时 entPhysicalIndex 列头
	// 仍露原名，故整表发出。
	keys := make([]string, 0, len(tableLabelNames))
	for key := range tableLabelNames {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		out = append(out, mk(key, tableLabelNames[key], key))
	}
	return out
}

func legendFor(p *PanelSpec) string {
	if p.IndexLabel != "" {
		return "{{" + p.IndexLabel + "}}"
	}
	return p.Legend
}

func targetFormat(p *PanelSpec) string {
	if p.Kind == KindStatus || p.Kind == KindTable {
		return "table"
	}
	return "time_series"
}

// optionsFor 按面板形态给 Grafana options（规格表三节 finishing）：
// 趋势图图例底部表格带 Last/Max、多序列 tooltip 降序；仪表渐变弧；
// 大数字卡 reduce 取最新值；TopN 条形渐变横向。
func optionsFor(p *PanelSpec) map[string]any {
	reduce := map[string]any{
		"reduceOptions": map[string]any{
			"values": false, "calcs": []string{"lastNotNull"}, "fields": "",
		},
	}
	switch p.Kind {
	case KindTrend, KindGaugeSeries, KindRateBps, KindCounterRate, KindRatioPct, KindRatioSumPct, KindDiffRatioPct, KindDecimalPair:
		o := map[string]any{
			"tooltip": map[string]any{"mode": "multi", "sort": "desc"},
			"legend":  map[string]any{"displayMode": "list", "placement": "bottom", "showLegend": true},
		}
		if p.LegendCalcs {
			//  #18 补齐：图例统计列四件（当前/最大/最小/平均），与基准对齐。
			o["legend"] = map[string]any{
				"displayMode": "table", "placement": "bottom", "showLegend": true,
				"calcs": []string{"lastNotNull", "max", "min", "mean"},
			}
		}
		return o
	case KindGaugePct:
		o := map[string]any{
			"orientation":         "auto",
			"showThresholdLabels": false,
			"showThresholdMarkers": true,
		}
		for k, v := range reduce {
			o[k] = v
		}
		return o
	case KindStat, KindGaugeScalar:
		cm := p.ColorMode
		if cm == "" {
			cm = "value"
		}
		gm := p.GraphMode
		if gm == "" {
			gm = "none"
		}
		// 系列名即语义名时（图元 stat 两行标题口径）：强制值+名同显，语义名成卡内行。
		tm := "auto"
		if p.Legend != "" {
			tm = "value_and_name"
		}
		o := map[string]any{
			"colorMode":   cm,
			"graphMode":   gm,
			"justifyMode": "auto",
			"textMode":    tm,
		}
		for k, v := range reduce {
			o[k] = v
		}
		return o
	case KindBarGauge:
		o := map[string]any{
			"displayMode":     "gradient",
			"orientation":     "horizontal",
			"showUnfilledArea": true,
			"valueMode":       "color",
		}
		for k, v := range reduce {
			o[k] = v
		}
		return o
	}
	return map[string]any{}
}

// fieldConfigFor 单位与状态着色：down 红、up 绿、其余登记值灰/中性，未登记值
// 在 Grafana 侧无「其它」映射口子——平台预览侧由 EnumName 兜底显「未知」灰态。
// 自动配图字段（Decimals/Thresholds）在场时一并落：无数据显 N/A 不冒充 0。
func fieldConfigFor(p *PanelSpec) map[string]any {
	def := map[string]any{"unit": grafanaUnit(p.Unit)}
	if p.Decimals != nil {
		def["decimals"] = *p.Decimals
		def["noValue"] = "没采到" // 无数据三分：没采到(noValue)/为0(真0照显)/离线(up与状态面板红)
	}
	if len(p.Thresholds) > 0 {
		steps := make([]any, 0, len(p.Thresholds))
		for _, t := range p.Thresholds {
			s := map[string]any{"color": t.Color}
			if t.Value != nil {
				s["value"] = *t.Value
			}
			steps = append(steps, s)
		}
		def["thresholds"] = map[string]any{"mode": "absolute", "steps": steps}
		def["color"] = map[string]any{"mode": "thresholds"}
	}
	if p.Kind == KindTrend || p.Kind == KindGaugeSeries || p.Kind == KindRateBps ||
		p.Kind == KindCounterRate || p.Kind == KindRatioPct || p.Kind == KindRatioSumPct || p.Kind == KindDiffRatioPct || p.Kind == KindDecimalPair {
		def["custom"] = map[string]any{"fillOpacity": 10, "lineWidth": 1,
			"axisLabel": "", "spanNulls": false}
		def["noValue"] = "没采到"
		// 轴固定：百分比 0-100、速率/计数差分 min=0，防自动缩放夸大波动。
		if p.Unit == "percent" || p.Kind == KindRatioPct || p.Kind == KindRatioSumPct || p.Kind == KindDiffRatioPct {
			def["min"] = 0
			def["max"] = 100
		} else if p.Kind == KindRateBps || p.Kind == KindCounterRate {
			def["min"] = 0
		}
	}
	fc := map[string]any{
		"defaults":  def,
		"overrides": []any{},
	}
	if p.Kind == KindStatus && p.StateSet && len(p.Enum) > 0 {
		// 状态色块（P0-3 定版，Grafana 13.3 四变体实测收敛）：cellOptions 只认
		// defaults.custom（override 里给 cellOptions/byName 均不生效）；全列
		// 生效的副作用靠单步透明阈值兜底——无映射命中的列（时间/接口名）
		// 落透明不着色，只有状态列的值命中按名映射成整格色块（up 绿/down
		// 红/未登记灰）。timeline 两路线（labelsToFields 炸标签成行、byRegexp
		// 匹配不到展开行名）实测均不成立，故走表格色块。
		seen := map[string]bool{}
		opts := map[string]any{}
		for _, name := range p.Enum {
			if seen[name] {
				continue
			}
			seen[name] = true
			opts[name] = map[string]any{"text": name, "color": stateColor(name)}
		}
		def["mappings"] = []any{map[string]any{"type": "value", "options": opts}}
		def["thresholds"] = map[string]any{"mode": "absolute", "steps": []any{
			map[string]any{"color": "transparent", "value": nil},
		}}
		def["custom"] = map[string]any{"cellOptions": map[string]any{"type": "color-background", "mode": "basic"}}
		return fc
	}
	if (p.Kind == KindStatus || p.Kind == KindStat) && len(p.Enum) > 0 {
		mappings := make([]any, 0, len(p.Enum))
		for v, name := range p.Enum {
			color := "gray"
			switch name {
			case "up", "online", "ok", "ready":
				color = "green"
			case "down", "offline", "failed", "failure":
				color = "red"
			}
			mappings = append(mappings, map[string]any{
				"type": "value",
				"options": map[string]any{
					strconv.FormatInt(v, 10): map[string]any{"text": name, "color": color},
				},
			})
		}
		def := fc["defaults"].(map[string]any)
		def["mappings"] = mappings
		def["color"] = map[string]any{"mode": "thresholds"}
	}
	return fc
}

// GrafanaClient 目标 Grafana API 客户端（凭据由调用方解密后注入，禁落日志）。
type GrafanaClient struct {
	Base string // http://host:3000（尾斜杠可有可无）
	Auth string // 完整 Authorization 头值（Bearer <key> 或 Basic <b64>）
	HTTP *http.Client
}

func (g *GrafanaClient) httpClient() *http.Client {
	if g.HTTP != nil {
		return g.HTTP
	}
	return &http.Client{Timeout: 10 * time.Second}
}

func (g *GrafanaClient) base() string { return strings.TrimRight(g.Base, "/") }

func (g *GrafanaClient) do(ctx context.Context, method, path string, payload any) (int, []byte, error) {
	var body *bytes.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(b)
	} else {
		body = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.base()+path, body)
	if err != nil {
		return 0, nil, err
	}
	if g.Auth != "" {
		req.Header.Set("Authorization", g.Auth)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := g.httpClient().Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	buf := new(bytes.Buffer)
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, buf.Bytes(), nil
}

// Version GET /api/health → 版本字符串。
func (g *GrafanaClient) Version(ctx context.Context) (string, error) {
	code, body, err := g.do(ctx, http.MethodGet, "/api/health", nil)
	if err != nil {
		return "", fmt.Errorf("grafana 健康检查失败：%w", err)
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("grafana 健康检查 http %d", code)
	}
	var h struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(body, &h); err != nil || h.Version == "" {
		return "", fmt.Errorf("grafana 健康检查响应无 version 字段")
	}
	return h.Version, nil
}

// ListDatasources GET /api/datasources —— 目标 Grafana 现有数据源清单
// （构建器下发时选绑定 UID 用；原样返回状态码与响应体）。
func (g *GrafanaClient) ListDatasources(ctx context.Context) (int, []byte, error) {
	return g.do(ctx, http.MethodGet, "/api/datasources", nil)
}

// DatasourceExists 按 UID 确认数据源存在（下发前置校验，绑错 UID 不许蒙混下发）。
func (g *GrafanaClient) DatasourceExists(ctx context.Context, uid string) error {
	code, _, err := g.do(ctx, http.MethodGet, "/api/datasources/uid/"+uid, nil)
	if err != nil {
		return fmt.Errorf("grafana 数据源查询失败：%w", err)
	}
	if code != http.StatusOK {
		return fmt.Errorf("grafana 数据源 uid=%s 不存在（http %d）", uid, code)
	}
	return nil
}

// UpsertAndVerify 下发并回读校验。返回最终 dashboard UID。
// 回读不一致（面板数或任一数据面板数据源 UID 不符）→ 错误，判下发失败。
// 面板数以生成物顶层 panels 为准（含分组 row 行）；row 行无数据源，跳过 UID 校验。
func (g *GrafanaClient) UpsertAndVerify(ctx context.Context, dash map[string]any, wantPanels int, wantDSUID string) (string, error) {
	uid, _ := dash["uid"].(string)
	if uid == "" {
		return "", fmt.Errorf("dashboard 缺 uid")
	}
	code, body, err := g.do(ctx, http.MethodPost, "/api/dashboards/db", map[string]any{
		"dashboard": dash, "overwrite": true, "folderId": 0,
	})
	if err != nil {
		return "", fmt.Errorf("grafana 下发失败：%w", err)
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("grafana 下发 http %d：%s", code, truncate(string(body), 200))
	}
	// 回读校验
	code, body, err = g.do(ctx, http.MethodGet, "/api/dashboards/uid/"+uid, nil)
	if err != nil {
		return "", fmt.Errorf("grafana 回读失败：%w", err)
	}
	if code != http.StatusOK {
		return "", fmt.Errorf("grafana 回读 http %d", code)
	}
	var got struct {
		Dashboard struct {
			Panels []struct {
				Type       string `json:"type"`
				Datasource struct {
					UID string `json:"uid"`
				} `json:"datasource"`
			} `json:"panels"`
		} `json:"dashboard"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		return "", fmt.Errorf("grafana 回读解析失败：%w", err)
	}
	// 分组行（type=row）是布局结构、不是数据面板：计数与数据源核对都只算
	// 真面板。分组布局（全部面板带尺寸时 BuildDashboard 启用）下回读条目
	// 数 = 行数 + 面板数，按总数比对会把合法下发误判失败（ #5 实证）。
	real := 0
	for _, p := range got.Dashboard.Panels {
		if p.Type == "row" {
			continue
		}
		real++
		if p.Datasource.UID != wantDSUID {
			return "", fmt.Errorf("grafana 回读第 %d 张面板数据源 uid=%q 与绑定 %q 不一致，下发判失败", real, p.Datasource.UID, wantDSUID)
		}
	}
	if real != wantPanels {
		return "", fmt.Errorf("grafana 回读面板数 %d 与生成 %d 不一致，下发判失败", real, wantPanels)
	}
	return uid, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

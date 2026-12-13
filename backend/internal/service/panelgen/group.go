package panelgen

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// 跨设备组图配方（图元定版 2026-11-26：判型第 0 条——先看对象基数）。
// 几十台设备时总览页只出聚合形态：总量/均值大数字、整体在线率仪表、
// 跨设备 TopN 条形、设备清单表格；逐台细节靠单机页下钻，不平铺一台一张。

// GroupRecipe 一条组图配方（目录接口与组装共用）。
type GroupRecipe struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  Kind   `json:"kind"`
	Unit  string `json:"unit"`
	Note  string `json:"note"`
}

// GroupRecipes 组图配方目录（SNMP 设备群）。
var GroupRecipes = []GroupRecipe{
	{ID: "snmp_device_count", Title: "设备总数", Kind: KindStat, Unit: "short", Note: "范围内有采集数据的设备数"},
	{ID: "snmp_up_ratio", Title: "设备在线率", Kind: KindGaugePct, Unit: "percent", Note: "up=1 的设备占比（失联如实拉低，不涂绿）"},
	{ID: "snmp_total_in", Title: "全网入流量", Kind: KindStat, Unit: "bps", Note: "全部设备接口入速率合计"},
	{ID: "snmp_total_out", Title: "全网出流量", Kind: KindStat, Unit: "bps", Note: "全部设备接口出速率合计"},
	{ID: "snmp_top_traffic", Title: "上行 Top10（设备）", Kind: KindBarGauge, Unit: "bps", Note: "入速率最高的 10 台（基准分方向 Top10）"},
	{ID: "snmp_top_traffic_out", Title: "下行 Top10（设备）", Kind: KindBarGauge, Unit: "bps", Note: "出速率最高的 10 台（基准分方向 Top10）"},
	{ID: "snmp_top_errors", Title: "错误 TopN（设备）", Kind: KindBarGauge, Unit: "cps", Note: "入＋出错误率最高的 8 台；正常时应全零"},
	{ID: "snmp_top_discards", Title: "丢弃 TopN（设备）", Kind: KindBarGauge, Unit: "cps", Note: "入＋出丢弃率最高的 8 台"},
	{ID: "snmp_fleet_summary", Title: "设备汇总 · 流量对照", Kind: KindTable, Unit: "bps", Note: "看板内汇总面（ #10）：一台一行，入/出流量双列对照"},
	{ID: "snmp_device_table_in", Title: "设备清单 · 入流量", Kind: KindTable, Unit: "bps", Note: "一台一行，行内设备名可下钻单机页"},
	{ID: "snmp_device_table_err", Title: "设备清单 · 错误率", Kind: KindTable, Unit: "cps", Note: "一台一行，行内设备名可下钻单机页"},
	{ID: "snmp_ping_table", Title: "设备连通性 · PING", Kind: KindTable, Unit: "short", Note: "一台一行，1=正常（绿）0=离线（红），没采到显没采到"},
	{ID: "snmp_fleet_trend", Title: "全网流量趋势 · 上下行镜像", Kind: KindTrend, Unit: "bps", Note: "上行正轴绿、下行负值镜像黄（基准镜像面积图），不逐台画线"},
}

// CatalogSymbols 可出图的 SNMP 符号目录（已验真、非隐藏），供构建器目录接口。
func CatalogSymbols() []map[string]any {
	out := make([]map[string]any, 0, len(Mappings))
	for _, m := range Mappings {
		if m.Hidden || !m.Verified {
			continue
		}
		out = append(out, map[string]any{
			"symbol": m.Symbol, "title": m.Title, "kind": string(m.Kind), "unit": m.Unit,
		})
	}
	return out
}

// GroupRecipeByID 按 id 取配方。
func GroupRecipeByID(id string) (GroupRecipe, bool) {
	for _, r := range GroupRecipes {
		if r.ID == id {
			return r, true
		}
	}
	return GroupRecipe{}, false
}

// deviceMatcher 设备范围选择子：空=全部 SNMP 设备（按 job 名圈定）；
// 非空=指定 device_id 集合。
func deviceMatcher(deviceIDs []int64) string {
	if len(deviceIDs) == 0 {
		return `job=~"snmp-dev-.+"`
	}
	ids := append([]int64(nil), deviceIDs...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.FormatInt(id, 10)
	}
	return fmt.Sprintf(`device_id=~"%s"`, strings.Join(parts, "|"))
}

// BuildGroupPanel 按配方＋设备范围生成组图面板。
// 速率窗口 [15m]＝RateWindow(300)：组图横跨全部档位，窗口必须装下最慢档
// （access 300s）的至少两个样本——[4m] 时 300s 档设备逐点 rate 为空、
// 在总和与 TopN 里静默掉队（2026-11-26 活验实证后改）。
func BuildGroupPanel(recipeID string, deviceIDs []int64) (*PanelSpec, error) {
	r, ok := GroupRecipeByID(recipeID)
	if !ok {
		return nil, fmt.Errorf("组图配方 %s 不在目录中，拒绝生成", recipeID)
	}
	m := deviceMatcher(deviceIDs)
	win := "[15m]"
	var q, legend string
	var extraExpr, extraLegend string
	var mergeTable bool
	switch recipeID {
	case "snmp_device_count":
		q = fmt.Sprintf(`count(count by (device_id) (up{%s}))`, m)
	case "snmp_up_ratio":
		q = fmt.Sprintf(`count(count by (device_id) (up{%s} == 1)) / count(count by (device_id) (up{%s})) * 100`, m, m)
	case "snmp_total_in":
		q = fmt.Sprintf(`sum(rate(ifHCInOctets{%s}%s)) * 8`, m, win)
	case "snmp_total_out":
		q = fmt.Sprintf(`sum(rate(ifHCOutOctets{%s}%s)) * 8`, m, win)
	case "snmp_top_traffic":
		q = fmt.Sprintf(`topk(10, sum by (device_name) (rate(ifHCInOctets{%s}%s))) * 8`, m, win)
		legend = "上行 {{device_name}}"
	case "snmp_top_traffic_out":
		q = fmt.Sprintf(`topk(10, sum by (device_name) (rate(ifHCOutOctets{%s}%s))) * 8`, m, win)
		legend = "下行 {{device_name}}"
	case "snmp_top_errors":
		q = fmt.Sprintf(`topk(8, sum by (device_name) (rate(ifInErrors{%s}%s) + rate(ifOutErrors{%s}%s)))`, m, win, m, win)
		legend = "{{device_name}}"
	case "snmp_top_discards":
		q = fmt.Sprintf(`topk(8, sum by (device_name) (rate(ifInDiscards{%s}%s) + rate(ifOutDiscards{%s}%s)))`, m, win, m, win)
		legend = "{{device_name}}"
	case "snmp_fleet_summary":
		//  #10 汇总面：主查询=入流量、ExtraExpr=出流量，同标签集
		// （device_name）双查询，Grafana 侧 merge 成一台一行双列对照表。
		q = fmt.Sprintf(`sum by (device_name) (rate(ifHCInOctets{%s}%s)) * 8`, m, win)
		legend = "{{device_name}}"
		extraExpr = fmt.Sprintf(`sum by (device_name) (rate(ifHCOutOctets{%s}%s)) * 8`, m, win)
		extraLegend = "{{device_name}}"
		mergeTable = true
	case "snmp_device_table_in":
		q = fmt.Sprintf(`sum by (device_name) (rate(ifHCInOctets{%s}%s)) * 8`, m, win)
		legend = "{{device_name}}"
	case "snmp_device_table_err":
		q = fmt.Sprintf(`sum by (device_name) (rate(ifInErrors{%s}%s) + rate(ifOutErrors{%s}%s))`, m, win, m, win)
		legend = "{{device_name}}"
	case "snmp_ping_table":
		q = fmt.Sprintf(`max by (device_name) (up{%s})`, m)
		legend = "{{device_name}}"
	case "snmp_fleet_trend":
		q = fmt.Sprintf(`sum(rate(ifHCInOctets{%s}%s)) * 8`, m, win)
		legend = "上行"
	}
	spec := &PanelSpec{
		Symbol: recipeID, Title: r.Title, Kind: r.Kind, Unit: r.Unit,
		PromQL: q, Legend: legend, Note: r.Note, Group: true,
		ExtraExpr: extraExpr, ExtraLegend: extraLegend, MergeTable: mergeTable,
	}
	// finishing：尺寸与形态按图型定（规格表版式口径，与主机语义面板同档）
	switch r.Kind {
	case KindStat:
		spec.W, spec.H = 6, 4
		spec.ColorMode = "value"
		if recipeID == "snmp_total_in" || recipeID == "snmp_total_out" {
			spec.ColorMode, spec.GraphMode = "background", "area" // 渐变卡（对参考图 8）
		}
	case KindGaugePct:
		spec.W, spec.H = 6, 5
		// 在线率：≥90 绿、70–90 橙、<70 红（阈值升序着色）
		spec.Thresholds = []ThresholdStep{{nil, "red"}, {f64(70), "orange"}, {f64(90), "green"}}
	case KindBarGauge:
		spec.W, spec.H = 12, 6
	case KindTable:
		spec.W, spec.H = 12, 9
		if mergeTable {
			spec.W = 24 // 汇总面整行宽（一台一行双列对照）
		}
	case KindTrend:
		spec.W, spec.H = 24, 8
		spec.LegendCalcs = true
	}
	if r.Kind == KindTable {
		spec.IndexLabel = "device_name"
		spec.LinkField = "device_name"
		spec.LinkURL = "/d/mibui-snmp-device?var-device=${__value}"
	}
	if recipeID == "snmp_ping_table" {
		spec.Thresholds = []ThresholdStep{{nil, "red"}, {f64(1), "green"}}
	}
	if recipeID == "snmp_fleet_trend" {
		// 镜像双向（基准图 A）：下行取负值落在零轴下，上绿下黄面积填充。
		spec.ExtraExpr = fmt.Sprintf(`-sum(rate(ifHCOutOctets{%s}%s)) * 8`, m, win)
		spec.ExtraLegend = "下行"
	}
	return spec, nil
}

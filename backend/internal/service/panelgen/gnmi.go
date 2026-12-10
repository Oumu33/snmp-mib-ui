package panelgen

import "fmt"

// gnmi.go —— gNMI 数据源出图配方（图元规格表第六节 RoCE 配方，2026-11-27）。
// 指标名＝telegraf inputs.gnmi 落 VM 的路径扁平名（真机活验对账，SIM-GNMI 三台）；
// 设备选择子是 source 标签（采集目标地址），接口维度在 name 标签。
// 与 SNMP 映射的区别：无 OID/验真链，配方本身即标定——指标名与标签经活体
// 查询逐个对过（roce/dom/ifstate/system 四订阅面全量名录存 SIM 登记册注8）。
// 采样分档：roce 面 5s 采样，rate 窗口固定 [5m]（高频档口径，规格表六节）。

type GNMIMapping struct {
	Symbol      string
	Title       string
	Unit        string
	Expr        string // fmt 模板：恰一个 %s，填 source 选择子（如 source="x"）
	Legend      string
	ExtraExpr   string
	ExtraLegend string
}

var gnmiMappings = []GNMIMapping{
	{Symbol: "gnmi_pfc_lossless", Title: "PFC 无损优先级 pause 帧速率", Unit: "pps",
		Expr:   `sum by (name) (rate(roce_interfaces_interface_pfc_priority_state_rx_pause_frames{%s,priority="3"}[5m]))`,
		Legend: "{{name}} 接收",
		ExtraExpr:   `sum by (name) (rate(roce_interfaces_interface_pfc_priority_state_tx_pause_frames{%s,priority="3"}[5m]))`,
		ExtraLegend: "{{name}} 发送"},
	{Symbol: "gnmi_ecn_rate", Title: "ECN 标记速率", Unit: "pps",
		Expr: `rate(roce_interfaces_interface_state_ecn_marked_packets{%s}[5m])`, Legend: "{{name}}"},
	{Symbol: "gnmi_cnp_rate", Title: "CNP 速率", Unit: "pps",
		Expr:   `rate(roce_interfaces_interface_state_cnp_packets_sent{%s}[5m])`,
		Legend: "{{name}} 发送",
		ExtraExpr:   `rate(roce_interfaces_interface_state_cnp_packets_received{%s}[5m])`,
		ExtraLegend: "{{name}} 接收"},
	{Symbol: "gnmi_nack_rate", Title: "RoCEv2 NACK 速率", Unit: "pps",
		Expr: `rate(roce_interfaces_interface_state_nack_packets_received{%s}[5m])`, Legend: "{{name}}"},
	{Symbol: "gnmi_microburst_rate", Title: "微突发速率", Unit: "pps",
		Expr: `rate(roce_interfaces_interface_state_microbursts{%s}[5m])`, Legend: "{{name}}"},
	{Symbol: "gnmi_buffer_watermark", Title: "Buffer 水位（PG3 无损队列）", Unit: "bytes",
		Expr: `roce_interfaces_interface_buffer_priority_group_state_watermark_bytes{%s,pg="3"}`, Legend: "{{name}}"},
	{Symbol: "gnmi_buffer_util", Title: "Buffer 利用率", Unit: "%",
		Expr:   `roce_state_buffer_ingress_utilization{%s}`,
		Legend: "入方向",
		ExtraExpr:   `roce_state_buffer_egress_utilization{%s}`,
		ExtraLegend: "出方向"},
	{Symbol: "gnmi_dom_rx", Title: "光模块接收功率", Unit: "dBm",
		Expr: `dom_component_transceiver_state_input_power{%s}`, Legend: "{{name}}"},
	{Symbol: "gnmi_dom_temp", Title: "光模块温度", Unit: "celsius",
		Expr: `dom_component_transceiver_state_temperature{%s}`, Legend: "{{name}}"},
}

var gnmiBySymbol = func() map[string]GNMIMapping {
	m := make(map[string]GNMIMapping, len(gnmiMappings))
	for _, g := range gnmiMappings {
		m[g.Symbol] = g
	}
	return m
}()

// CatalogGNMISymbols 面板构建器目录用（符号＋标题＋单位）。
func CatalogGNMISymbols() []map[string]string {
	out := make([]map[string]string, 0, len(gnmiMappings))
	for _, g := range gnmiMappings {
		out = append(out, map[string]string{"symbol": g.Symbol, "title": g.Title, "unit": g.Unit})
	}
	return out
}

// BuildGNMIPanel 按 source 选择子（如 source="192.0.2.152" 或 source="$device"）生成面板。
func BuildGNMIPanel(symbol, sourceSel string) (*PanelSpec, error) {
	g, ok := gnmiBySymbol[symbol]
	if !ok {
		return nil, fmt.Errorf("gNMI 符号 %s 不在配方表中，拒绝生成", symbol)
	}
	spec := &PanelSpec{
		Symbol: g.Symbol, Title: g.Title, Kind: KindGaugeSeries, Unit: g.Unit,
		PromQL: fmt.Sprintf(g.Expr, sourceSel), Legend: g.Legend, LegendCalcs: true,
	}
	if g.ExtraExpr != "" {
		spec.ExtraExpr = fmt.Sprintf(g.ExtraExpr, sourceSel)
		spec.ExtraLegend = g.ExtraLegend
	}
	return spec, nil
}

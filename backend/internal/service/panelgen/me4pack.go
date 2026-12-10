// me4pack.go —— ME4 品牌包第二件·单机页默认面板集配方（→ 原文验真转正）。
//
// 配方对象：Dell PowerVault ME4（FC 存储）单机页（device_id 口径）默认面板集——
// 阵列状态卡组 / FC 端口组 / 传感器组，映射行登记在 panelgen.Mappings（FCMGMT-MIB connUnit 系，
//  已按官方原文（me4-A03.zip→内部台账）逐弧核对转 Verified=true——
// 生成闸放行口径与其它已验真品牌包一致；实机 walk 终验仍保留）。
//
// 出图基数口径（mibsem 2026-11-27 呈现终版在本包的落点）：
//   - 单对象拼名规则：
//     · 单对象面板（每设备每符号一实例，无索引段）：序列名=符号名本身（选择器仅 device_id）；
//     · 行对象面板（表行多实例）：序列名=符号名＋IndexLabel 标签展开（legend {{标签}}，
//     同既有 legendFor 口径）。ME4 行标签拼名：
//     conn_unit_id = connUnitTable 行（实例=connUnitId 16 字节索引段，双控各一序列）；
//     me4_port     = 端口行两段索引（connUnitPortUnitId+connUnitPortIndex）以 '.' 拼单标签
//     （采集侧取「单元 ID 摘要.端口序号」）；
//     me4_sensor   = 传感器行同理（connUnitSensorUnitId+connUnitSensorIndex）。
//   - 状态判型：状态族一律 Kind=status（Grafana table，instant），不出折线；枚举只认登记值
//     （官方原文已核——枚举原文逐值比对，与 mibsem ME4 符号集 EnumMap 同源），
//     未登记值显「未知」灰态（禁涂绿，EnumName 兜底）。
//   - 基数分档：ME4 单机 8 FC 口/8 传感器=小基数——同图多线/同屏状态卡（不聚合不 TopN；
//     多设备大基数口径归 mibsem Plan，不属单机页配方）。
package panelgen

import "fmt"

// Me4PanelGroup 单机页配方分组。
type Me4PanelGroup string

const (
	Me4GroupArrayStatus Me4PanelGroup = "array_status" // 阵列状态卡组
	Me4GroupFCPorts     Me4PanelGroup = "fc_ports"     // FC 端口组（状态＋速率）
	Me4GroupSensors     Me4PanelGroup = "sensors"      // 传感器组
)

// Me4Cardinality 出图基数口径（配方条目级）。
type Me4Cardinality string

const (
	Me4CardRows Me4Cardinality = "rows"    // 行对象多实例：按 IndexLabel 拼名展开
	Me4CardPend Me4Cardinality = "pending" // 占位：符号未登记（诚实边界显形，不产面板）
)

// Me4RecipeItem 配方条目（单机页默认面板集）。
type Me4RecipeItem struct {
	Symbol      string        // 映射符号（Mappings 主键；占位条目为空）
	Group       Me4PanelGroup // 所属组
	Cardinality Me4Cardinality
	Kind        Kind   // 与映射行一致（状态判型）
	Title       string // 面板标题（默认面板集定版标题）
	IndexLabel  string // 拼名标签（与映射行一致；占位为空）
	Note        string // 拼名/判型口径注记
}

// me4Recipe 单机页默认面板集（组序/面板序定版：阵列状态卡→FC 端口→传感器；
// 组内状态判型在前、趋势在后）。
var me4Recipe = []Me4RecipeItem{
	{Symbol: "connUnitStatus", Group: Me4GroupArrayStatus, Cardinality: Me4CardRows,
		Kind: KindStatus, Title: "阵列状态（connUnit）", IndexLabel: "conn_unit_id",
		Note: "阵列状态卡：双控各一序列按 conn_unit_id 拼名；ok→绿、failed→红、warning 灰（warn 色走阈值带）"},
	{Symbol: "connUnitState", Group: Me4GroupArrayStatus, Cardinality: Me4CardRows,
		Kind: KindStatus, Title: "阵列运行状态", IndexLabel: "conn_unit_id",
		Note: "online→绿、offline→红；与 connUnitStatus 同屏双卡（State=运行/Status=健康，两判据并存）"},
	{Symbol: "connUnitUpTime", Group: Me4GroupArrayStatus, Cardinality: Me4CardRows,
		Kind: KindGaugeScalar, Title: "阵列运行时长", IndexLabel: "conn_unit_id",
		Note: "标量卡：TimeTicks ÷100 秒（原文定版 centiseconds）；双控两序列按 conn_unit_id 拼名"},
	{Symbol: "connUnitPortStatus", Group: Me4GroupFCPorts, Cardinality: Me4CardRows,
		Kind: KindStatus, Title: "FC 端口协议状态", IndexLabel: "me4_port",
		Note: "8 口状态表按 me4_port 拼名（两段索引 '.' 拼）；ok→绿、failure→红；未登记值「未知」灰"},
	{Symbol: "connUnitPortState", Group: Me4GroupFCPorts, Cardinality: Me4CardRows,
		Kind: KindStatus, Title: "FC 端口硬件状态", IndexLabel: "me4_port",
		Note: "与协议状态同屏双卡（State=硬件/Status=协议）；bypassed 灰（偏离服务档，色走灰不臆断红绿）"},
	{Symbol: "connUnitPortSpeed", Group: Me4GroupFCPorts, Cardinality: Me4CardRows,
		Kind: KindGaugeSeries, Title: "FC 端口速率", IndexLabel: "me4_port",
		Note: "趋势：8 口小基数同图多线（2026-11-27 呈现口径）；单位原文定版 kilobytes per second（kB/s，照录不换算）"},
	{Symbol: "connUnitSensorStatus", Group: Me4GroupSensors, Cardinality: Me4CardRows,
		Kind: KindStatus, Title: "传感器状态", IndexLabel: "me4_sensor",
		Note: "传感器状态卡按 me4_sensor 拼名；ok→绿、failed→红；other→unknown 灰（禁涂绿）"},
}

// Me4PendingSlots 配方占位（诚实边界显形——不登记符号、不产面板）。
var Me4PendingSlots = []Me4RecipeItem{
	{Symbol: "", Group: Me4GroupSensors, Cardinality: Me4CardPend, Kind: KindGaugeSeries,
		Title: "传感器温度（数值面板·占位）",
		Note: "标准 connUnitSensorTable 无数值读数列（8 列全为状态/文本——官方原文核对）；" +
			"温度读数候选载体为 connUnitSensorMessage 文本（DESCRIPTION 原文含读数示例），" +
			"ME4 实机形态待实机 walk 核验后定；核验前不登记数值符号、不出数值面板（禁臆造数值列）"},
}

// ME4Recipe 单机页默认面板集配方（稳定序副本）。
func ME4Recipe() []Me4RecipeItem {
	out := make([]Me4RecipeItem, len(me4Recipe))
	copy(out, me4Recipe)
	return out
}

// ME4RecipeSymbols 配方全部映射符号（定版序）。
func ME4RecipeSymbols() []string {
	out := make([]string, 0, len(me4Recipe))
	for _, it := range me4Recipe {
		out = append(out, it.Symbol)
	}
	return out
}

// ME4BuildDefaultPanels 按配方生成某设备的默认面板集（逐张走 BuildPanel 同一闸）。
// 未验真条目逐张报错（当前 ME4 全组未验真——返回 (nil, 每张一个错误)，不出半成品）；
// 验真后按配方序全量生成。返回错误切片与配方条目一一对应（序稳定）。
func ME4BuildDefaultPanels(deviceID int64, scrapeIntervalSec int) ([]*PanelSpec, []error) {
	specs := make([]*PanelSpec, 0, len(me4Recipe))
	errs := make([]error, 0, len(me4Recipe))
	for _, it := range me4Recipe {
		p, err := BuildPanel(it.Symbol, deviceID, scrapeIntervalSec)
		if err != nil {
			errs = append(errs, fmt.Errorf("配方[%s] %s：%w", it.Group, it.Symbol, err))
			continue
		}
		specs = append(specs, p)
	}
	return specs, errs
}

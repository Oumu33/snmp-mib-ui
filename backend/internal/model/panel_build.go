package model

// panel_build.go —— Grafana 面板构建定义（0028，优先2）：构建器把用户勾选
// 的数据（组件指标 / SNMP 设备指标）在平台底层拼成 PromQL 面板，整份定义
// 以 JSON 存 definition；UID 稳定（mibui-build-<id>，重下发覆盖同一张
// Grafana 仪表盘，不产生重复。
//
// ZV392 基线修复（2026-11-28）：2026-11-27 基线同步把第四包件一线 api/panel_builder_v2.go
// 增量带进树、却漏了配套 model/panel_build.go 改版（PanelDef 新字段/三个小结构缺失）→ api
// 包编译失败，go build ./... 开工对账即红。本文件按 panel_builder_v2.go / panel_builder.go /
// panelgen/builder.go 三处既有消费方逐字段忠实重建合并形态（纯加可选字段，旧构建 definition
// JSON 反序列化零回归）：新增全可选、缺省零值即旧形态。JSON 键按包内测试断言（viz/layout/
// part/semantic_zh/object_zh/legend 均 snake_case）与 repo 既有风格定名；gridPos 随 Grafana
// 官方命名（面板定义与 Grafana gridPos 逐字对齐，RECEIPT-第四包 件一§6 口径）。字段类型/
// 语义由消费方用法反推，原始合并版 JSON 键名无法回溯核对——列为本包未验项（报告登记），
// 待件一合并线回库对账。
//
//  契约修复（2026-11-28）：ZV393 验码报告 D4/D5 实证 ZV392 重建的 JSON 键名错位两处
// ——①定义 JSON 外层键：GridPos tag 曾用 `gridPos`，前端契约全程 `grid_pos`（client.ts:2835、
// PanelBuilderPage.tsx:63/73/224/309），保存/读回两段均丢字段；②PanelGridPos X/Y 曾带
// omitempty，x=0/y=0（左上角合法坐标）序列化缺键。修复口径：定义 JSON 以「前端已发形状＋
// Grafana gridPos 标准字段（x/y/w/h）」为准——外层键 `grid_pos`（repo 蛇形风格、前端契约），
// 内层四字段 x/y/w/h 全必出；下发 Grafana 的 gridPos 键名由 panelgen/builder.go
// BuildBuilderDashboard 独立拼装，不受本文件 tag 影响。

// ThresholdStep 阈值台阶（与 panelgen.ThresholdStep 同构，组装层产出、下发层转换）。
type ThresholdStep struct {
	Value *float64 `json:"value,omitempty"`
	Color string   `json:"color"`
}

// PanelDef 一张面板的定义（预览与下发共用）。
type PanelDef struct {
	Title   string `json:"title"`
	Source  string `json:"source"` // component|snmp
	PromQL  string `json:"promql"`
	Unit    string `json:"unit,omitempty"`
	Kind    string `json:"kind,omitempty"` // panelgen Kind（snmp 面板带；组件面板为空=generic timeseries）
	Metric  string `json:"metric,omitempty"`
	Job     string `json:"job,omitempty"`
	DeviceID int64 `json:"device_id,omitempty"`
	Symbol  string `json:"symbol,omitempty"`
	OID     string `json:"oid,omitempty"`

	// —— 第四包件一改版构建面（全可选；旧构建 definition JSON 缺省零值即旧形态，零回归）——
	Viz        string            `json:"viz,omitempty"`         // panelgen.Viz（timeseries/gauge/stat/state/table）
	Layout     string            `json:"layout,omitempty"`      // panelgen.Layout（multi/single/aggregate）
	Part       string            `json:"part,omitempty"`        // 聚合形态分片（main/agg/topn/list）
	GroupKey   string            `json:"group_key,omitempty"`   // 同勾选分片分组键（source|job|module|metric）
	Nature     string            `json:"nature,omitempty"`      // panelgen.Nature（percent/counter/capacity/status/gauge）
	Instant    bool              `json:"instant,omitempty"`     // 即时值面板（状态色块/大数字）：不做区间查询
	Legend     string            `json:"legend,omitempty"`      // 图例模板（{{obj}}/{{ifIndex}}…）
	Enum       map[int64]string  `json:"enum,omitempty"`        // 状态枚举（状态色块值映射）
	Thresholds []PanelThreshold  `json:"thresholds,omitempty"`  // 阈值线
	GridPos    *PanelGridPos     `json:"grid_pos,omitempty"`    // 用户排版（原样下发，Grafana 可再拖；键名随前端契约 grid_pos，Grafana 侧由 panelgen 改拼 gridPos）
	Objects    []PanelObjectRef  `json:"objects,omitempty"`     // 選中对象引用（设备/实例）
	Module     string            `json:"module,omitempty"`      // SNMP MIB 模块（面板树定位）
	Facet      string            `json:"facet,omitempty"`       // 功能面（panelgen.FacetOf）
	SemanticZh string            `json:"semantic_zh,omitempty"` // 第二行语义名（中文）
	SemanticEn string            `json:"semantic_en,omitempty"` // 第二行语义名（英文）
	ObjectZh   string            `json:"object_zh,omitempty"`   // 第一行对象名（中文；面板说明＋图例）
	ObjectEn   string            `json:"object_en,omitempty"`   // 第一行对象名（英文）
	SeriesCount int              `json:"series_count,omitempty"` // 判型时点序列数（基数先于性质对账位）

	// —— v1 线并入字段（图元规则层 finishing 与组图/模板化；与上方第四包字段并存）——
	Semantic      string          `json:"semantic,omitempty"`
	Decimals      *int            `json:"decimals,omitempty"`
	ColorMode     string          `json:"color_mode,omitempty"`
	GraphMode     string          `json:"graph_mode,omitempty"`
	ThresholdSteps []ThresholdStep `json:"threshold_steps,omitempty"`
	LegendCalcs   bool            `json:"legend_calcs,omitempty"`
	IndexLabel    string          `json:"index_label,omitempty"`
	Group         bool            `json:"group,omitempty"`
	Template      bool            `json:"template,omitempty"`
	StateSet      bool            `json:"state_set,omitempty"`
	StringTable   bool            `json:"string_table,omitempty"` // 字符串表形态（ #17 修复：下发变换按此分流）
	MergeTable    bool            `json:"merge_table,omitempty"`  // 双查询合并表（ #10 汇总面：A/B 两查询 merge 成一表）
	LinkField     string          `json:"link_field,omitempty"`
	LinkURL       string          `json:"link_url,omitempty"`
	ExtraExpr     string          `json:"extra_expr,omitempty"`
	ExtraLegend   string          `json:"extra_legend,omitempty"`
	W             int             `json:"w,omitempty"`
	H             int             `json:"h,omitempty"`
}

// PanelThreshold 面板阈值线。
type PanelThreshold struct {
	Value float64 `json:"value"`
	Color string  `json:"color"`
}

// PanelGridPos 面板排版位（Grafana gridPos 同构，四字段全必出：x=0/y=0 是左上角合法坐标，
// 省略键会令前端 hasPos 判真但 toPx 得 NaN；缺 grid_pos 时 AutoPlace 顺排补位）。
type PanelGridPos struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

// PanelObjectRef 面板关联对象引用（kind=device|instance）。
type PanelObjectRef struct {
	Kind string `json:"kind"`
	ID   int64  `json:"id"`
}

// PanelBuildDef definition 列的 JSON 形态。
type PanelBuildDef struct {
	Panels []PanelDef `json:"panels"`
}

// PanelBuild 构建一行。
type PanelBuild struct {
	ID                    int64  `json:"id"`
	Name                  string `json:"name"`
	UID                   string `json:"uid"`
	DatasourceID          int64  `json:"datasource_id"`
	Definition            string `json:"definition"` // 原始 JSON（前端解析）
	LastGrafanaInstanceID *int64 `json:"last_grafana_instance_id,omitempty"`
	LastGrafanaDSUID      string `json:"last_grafana_ds_uid"`
	LastDispatchedAt      *int64 `json:"last_dispatched_at,omitempty"`
	LastError             string `json:"last_error"`
	CreatedBy             string `json:"created_by"`
	CreatedAt             int64  `json:"created_at"`
	UpdatedAt             int64  `json:"updated_at"`
}

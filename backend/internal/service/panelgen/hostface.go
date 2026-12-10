// hostface.go —— 主机三面出图符号集：共用规格、注册表与面板生成。
//
// 三面 = windows_exporter / mysqld_exporter（MySQL）/ redis_exporter（Redis）远程机座位采集面。
// SNMP 面的表（panelgen.go Mappings）以「OID 符号名」为主键、以 OID 为唯一性判据；
// exporter 面没有 OID，且同一 exporter 指标可喂多张面板（如 threads_connected 既出绝对值
// 又出「对 max_connections 的占比」），故本文件以「登记名 Name」为主键（面内唯一），
// exporter 指标名落 Symbol 字段、逐条携 Source 出处。
//
// 口径硬规矩（任务书 ＋本包既有规矩）：
//   - 指标名一律以 exporter 官方公开指标集为准，无据不编造：每条 Source 必须落出处
//     （钉版官方仓库源码/文档），ValidateHostFaces 强制非空。钉版：
//     windows_exporter v0.32.1（tag 源码＋tag docs；master 源码交叉核对）、
//     mysqld_exporter v0.21.0、redis_exporter v1.99.0（均经 goproxy.cn 拉入模块缓存逐一核对）。
//   - windows_exporter 版本地板 ≥ v0.30（memory/logical_disk 命名经 v0.30.9 tag docs 核实）；
//     0.32 改名（windows_cpu_time_total → windows_cpu_time_seconds_total，docs/upgrade/0.32.md
//     改名表）按「新名为主、旧名落 Aliases」登记；service_state 标签 0.32 起 name→service，见条目 Note。
//   - 阈值：CPU>80%、内存>85% 为既定口径；其余按行业惯例登记——有出处的在 Source 注明，
//     无权威公开出处的在 Note 注明「建议值」，不冒充有据。
//   - 状态类指标（Form=status）只认显式登记枚举值；未登记值显「未知」灰态（EnumName 兜底），
//     禁默认涂绿。阈值渲染基线带取中性灰，同样不预涂绿。
//   - PromQL 模板在本包内按 Compute 生成，不接受外部模板（与 SNMP 面同规矩）；
//     rate() 窗口沿用 RateWindow（由采集间隔推导，不写死）。
//   - 设备选择器沿用本包既有 device_id 标签口径（SNMP 面同款）；exporter 面采集侧若另有
//     设备标签约定，改 BuildHostPanel 的 selector 一处即可。
//
// 注册法：三套符号集各自独立文件（hostface_windows.go / hostface_mysql.go / hostface_redis.go），
// 经 init() 调 registerHostSymbols 自注册进本文件的注册表——既有文件零改动即生效；
// SNMP 面的 Mappings/Lookup/BuildPanel 路径不受影响。
package panelgen

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// ptrF64 阈值 Crit 档指针（三套符号集表内可读性用）。
func ptrF64(v float64) *float64 { return &v }

// HostFace 主机采集面标识。
type HostFace string

const (
	FaceWindows HostFace = "windows" // windows_exporter（Windows 主机）
	FaceMySQL   HostFace = "mysql"   // mysqld_exporter（MySQL 实例）
	FaceRedis   HostFace = "redis"   // redis_exporter（Redis 实例）
)

// HostForm 出图形态（任务口径：趋势/标量卡/状态）。
type HostForm string

const (
	HostFormTrend  HostForm = "trend"  // 趋势：时序图（Grafana timeseries）
	HostFormScalar HostForm = "scalar" // 标量卡：大数字（Grafana stat）
	HostFormStatus HostForm = "status" // 状态：枚举表（Grafana table；值→名/色只认登记值）
)

// HostCompute PromQL 计算口径（模板按本口径在本包内生成）。
type HostCompute string

const (
	ComputeGauge         HostCompute = "gauge"           // 原值（Gauge 序列/标量，不出 rate）
	ComputeRate          HostCompute = "rate"            // Counter → rate()（次/秒）
	ComputeRate8         HostCompute = "rate8"           // 字节 Counter → rate()×8（比特/秒，×8 在 PromQL 里显形）
	ComputeRateSumPair   HostCompute = "rate_sum_pair"   // (rate(主)+rate(对偶))（如磁盘读+写 IOPS）
	ComputeCPUUsedPct    HostCompute = "cpu_used_pct"    // 100 - rate(idle 计数器)×100（windows_exporter 官方口径）
	ComputeUsedPct       HostCompute = "used_pct"        // (对偶−主)/对偶×100（free/total 两 Gauge， 显式复合形态）
	ComputeGaugeRatioPct HostCompute = "gauge_ratio_pct" // 主/对偶×100（两 Gauge，如连接数/连接上限）
	ComputeCounterHitPct HostCompute = "counter_hit_pct" // rate(主)/(rate(主)+rate(对偶))×100（命中/命中+未命中）
	ComputeBufferHitPct  HostCompute = "buffer_hit_pct"  // 100×(1 - rate(主)/rate(对偶))（InnoDB 物理读/逻辑读求反）
	ComputeStatus        HostCompute = "status"          // 状态枚举（0/1 布尔序列或 label 分列枚举）
)

// ThresholdDir 阈值方向：above=越高越差；below=越低越差。
type ThresholdDir string

const (
	ThresholdAbove ThresholdDir = "above"
	ThresholdBelow ThresholdDir = "below"
)

// HostThreshold 阈值口径。Warn/Crit 为「严格越过即越界」的分界值（告警判据 value > Warn /
// value > Crit，方向按 Dir；Grafana 阈值带渲染按下界分带，与严格越过语义在边界点有 Cosmetic
// 差异，以严格越过为准）。Crit 为 nil 表示未登记严重档（不冒充有据）。
type HostThreshold struct {
	Warn float64      // 警戒界（既定口径 / 行业惯例 / 建议值，出处看条目 Source+Note）
	Crit *float64     // 严重界（可空）
	Dir  ThresholdDir // 方向
}

// HostSymbol 一条主机面出图符号（对照 SNMP 面的 Mapping；exporter 面无 OID/MIB/Syntax）。
type HostSymbol struct {
	Face        HostFace         // 所属采集面
	Name        string           // 登记名（面内唯一主键；面板构建器按此选择）
	Symbol      string           // exporter 真实指标名（查询主语；无据不编造）
	Aliases     []string         // 旧版本别名（如 windows_exporter ≤0.31 的 cpu 旧名；可空）
	Semantic    string           // 语义名·中文
	SemanticEN  string           // 语义名·英文（中英双轨）
	Form        HostForm         // 图型：趋势/标量卡/状态
	Compute     HostCompute      // PromQL 计算口径
	Unit        string           // 单位（Grafana unit id 口径：percent/bps/Bps/bytes/s/ops/short）
	Labels      []string         // 索引标签（图例/分组；标量为空）
	LabelFilter string           // 附加标签过滤（如 mode="idle"、state="running"；拼进选择器）
	Peer        string           // 计算对偶指标名（分母/求和项；Compute 需要时必填）
	Threshold   *HostThreshold   // 阈值口径；nil=无阈值（状态类与无既定口径的绝对量）
	Enum        map[int64]string // Form=status 的显式枚举表（值→显示名；未登记值显「未知」灰态）
	Verified    bool             // 指标名已经钉版官方公开指标集核对（未核对拒绝生成，同 SNMP 面规矩）
	Source      string           // 指标名出处（钉版官方仓库源码/文档；强制非空）
	Note        string           // 口径/版本/换算注记
}

// hostfaceRegistry 注册表：面 → 登记名 → 条目（init 自注册，既有文件零改动）。
var (
	hostFaceTables  = map[HostFace][]*HostSymbol{}
	hostFaceIndices = map[HostFace]map[string]*HostSymbol{}
	hostFaceOrder   []HostFace
)

// registerHostSymbols init 自注册入口（三套符号集文件各自调用）。
func registerHostSymbols(table []*HostSymbol) {
	for _, s := range table {
		if _, ok := hostFaceIndices[s.Face]; !ok {
			hostFaceIndices[s.Face] = map[string]*HostSymbol{}
			hostFaceOrder = append(hostFaceOrder, s.Face)
		}
		hostFaceIndices[s.Face][s.Name] = s
		hostFaceTables[s.Face] = append(hostFaceTables[s.Face], s)
	}
}

// HostFaces 返回已注册的采集面（注册序，稳定）。
func HostFaces() []HostFace {
	out := make([]HostFace, len(hostFaceOrder))
	copy(out, hostFaceOrder)
	return out
}

// HostSymbols 返回某面的全部条目（按登记名排序，稳定）。
func HostSymbols(face HostFace) []*HostSymbol {
	table := hostFaceTables[face]
	out := make([]*HostSymbol, 0, len(table))
	out = append(out, table...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LookupHost 按面＋登记名查符号；不存在返回 ok=false（表外统一判据，同 SNMP 面规矩）。
func LookupHost(face HostFace, name string) (*HostSymbol, bool) {
	m, ok := hostFaceIndices[face]
	if !ok {
		return nil, false
	}
	s, ok := m[name]
	return s, ok
}

// EnumName 状态值 → 显示名；未登记值一律「未知」（灰态兜底，禁涂绿——与 SNMP 面 EnumName 同规矩）。
func (s *HostSymbol) EnumName(v float64) string {
	if s.Enum != nil {
		if name, ok := s.Enum[int64(v)]; ok {
			return name
		}
	}
	return "未知"
}

// EnumColor 状态枚举显式着色：按登记名映射，未登记名灰——没有「默认绿」这条路径。
func (s *HostSymbol) EnumColor(v float64) string {
	return hostEnumColor(s.EnumName(v))
}

// hostEnumColor 登记名 → 色：running/yes/up 绿，not_running/no/down/stopped 红，其余灰。
func hostEnumColor(name string) string {
	switch name {
	case "running", "yes", "up":
		return "green"
	case "not_running", "no", "down", "stopped":
		return "red"
	default:
		return "gray"
	}
}

// hostfaceUnit 平台单位 → Grafana unit id（口径与 grafanaUnit 同风格；bytes/Bps/ops 为
// Grafana 标准 unit id；percent 本包口径 0–100）。
func hostfaceUnit(u string) string {
	switch u {
	case "percent", "bps", "Bps", "bytes", "s", "ops", "short":
		return u
	default:
		return "short"
	}
}

// GrafanaPanelType 图型 → Grafana 面板类型（与既有 grafanaType 同口径：状态→table、
// 标量卡→stat、趋势→timeseries）。
func (f HostForm) GrafanaPanelType() string {
	switch f {
	case HostFormStatus:
		return "table"
	case HostFormScalar:
		return "stat"
	default:
		return "timeseries"
	}
}

// LegendTemplate 图例模板（{{标签}} 串接；无索引标签返回空——与既有 legendFor 同口径）。
func (s *HostSymbol) LegendTemplate() string {
	parts := make([]string, 0, len(s.Labels))
	for _, l := range s.Labels {
		parts = append(parts, "{{"+l+"}}")
	}
	return strings.Join(parts, " ")
}

// FieldConfig Grafana fieldConfig 片段（单位＋阈值带＋状态映射，预览与下发共用同一口径）。
// 阈值带基线取中性灰/红（按方向），不预涂绿；状态映射逐登记值显式着色，未登记值由平台
// 预览侧 EnumName 兜底「未知」灰态（Grafana 侧无「其它」映射口子，与既有 fieldConfigFor 同口径）。
func (s *HostSymbol) FieldConfig() map[string]any {
	fc := map[string]any{
		"defaults":  map[string]any{"unit": hostfaceUnit(s.Unit)},
		"overrides": []any{},
	}
	def := fc["defaults"].(map[string]any)
	if s.Form == HostFormStatus && len(s.Enum) > 0 {
		mappings := make([]any, 0, len(s.Enum))
		for v, name := range s.Enum {
			mappings = append(mappings, map[string]any{
				"type": "value",
				"options": map[string]any{
					strconv.FormatInt(v, 10): map[string]any{"text": name, "color": hostEnumColor(name)},
				},
			})
		}
		def["mappings"] = mappings
		def["color"] = map[string]any{"mode": "thresholds"}
		return fc
	}
	if s.Threshold != nil {
		def["thresholds"] = map[string]any{
			"mode":  "absolute",
			"steps": hostThresholdSteps(s.Threshold),
		}
	}
	return fc
}

// thresholdSteps 阈值带（基线带不涂绿）：
//
//	above：灰(<warn) → 琥珀(≥warn) → 红(≥crit)；crit 未登记时无红档。
//	below：红(<crit) → 琥珀(≥crit) → 灰(≥warn)；crit 未登记时黄(<warn) → 灰(≥warn)。
//	阈值判据本身是「严格越过」（见 HostThreshold 注），Grafana 带按分界值下界渲染，边界点
//	归属以此处 steps 为准。
func hostThresholdSteps(t *HostThreshold) []any {
	steps := make([]any, 0, 3)
	base := "gray"
	if t.Dir == ThresholdBelow {
		base = "red" // below：最低带即严重带
		if t.Crit == nil {
			base = "yellow" // 只登记警戒档：低于 warn 整段琥珀
		}
	}
	steps = append(steps, map[string]any{"color": base, "value": nil})
	if t.Dir == ThresholdBelow {
		if t.Crit != nil {
			steps = append(steps, map[string]any{"color": "yellow", "value": *t.Crit})
		}
		steps = append(steps, map[string]any{"color": "gray", "value": t.Warn})
		return steps
	}
	steps = append(steps, map[string]any{"color": "yellow", "value": t.Warn})
	if t.Crit != nil {
		steps = append(steps, map[string]any{"color": "red", "value": *t.Crit})
	}
	return steps
}

// HostPanelSpec 一张主机面面板的生成结果（预览与 Grafana 下发共用同一口径；对照 SNMP 面 PanelSpec）。
type HostPanelSpec struct {
	Face       HostFace         `json:"face"`
	Name       string           `json:"name"`
	Symbol     string           `json:"symbol"`
	Semantic   string           `json:"semantic"`
	SemanticEN string           `json:"semantic_en"`
	Form       HostForm         `json:"form"`
	Unit       string           `json:"unit"`
	PromQL     string           `json:"promql"`
	Labels     []string         `json:"labels,omitempty"`
	Legend     string           `json:"legend,omitempty"`
	Threshold  *HostThreshold   `json:"threshold,omitempty"`
	Enum       map[int64]string `json:"enum,omitempty"`
	Note       string           `json:"note,omitempty"`
}

// BuildHostPanel 为某设备生成一张主机面面板。表外/未核对一律报错（不生成半成品，同 SNMP 面规矩）。
// deviceID 为平台设备 id（采集面 device_id 标签口径——沿用本包既有选择器；exporter 面采集侧
// 若另有设备标签约定，只改本函数 selector 一处）。
func BuildHostPanel(face HostFace, name string, deviceID int64, scrapeIntervalSec int) (*HostPanelSpec, error) {
	s, ok := LookupHost(face, name)
	if !ok {
		return nil, fmt.Errorf("符号 %s 不在 %s 面主机符号集，拒绝生成", name, face)
	}
	if !s.Verified {
		return nil, fmt.Errorf("符号 %s（%s 面指标 %s）尚未经官方指标集核对，拒绝生成", name, face, s.Symbol)
	}
	win := promDuration(RateWindow(scrapeIntervalSec))
	q, err := hostPromQL(s, deviceID, win)
	if err != nil {
		return nil, err
	}
	return &HostPanelSpec{
		Face: s.Face, Name: s.Name, Symbol: s.Symbol,
		Semantic: s.Semantic, SemanticEN: s.SemanticEN,
		Form: s.Form, Unit: s.Unit, PromQL: q,
		Labels: s.Labels, Legend: s.LegendTemplate(),
		Threshold: s.Threshold, Enum: s.Enum, Note: s.Note,
	}, nil
}

// hostPromQL 按 Compute 生成 PromQL。选择器统一 device_id＋条目 LabelFilter（同 SNMP 面
// RatioFilter 拼法：device_id 在前、过滤在后）。
func hostPromQL(s *HostSymbol, deviceID int64, win string) (string, error) {
	mkSel := func(extra ...string) string {
		parts := []string{fmt.Sprintf(`device_id="%d"`, deviceID)}
		if s.LabelFilter != "" {
			parts = append(parts, s.LabelFilter)
		}
		parts = append(parts, extra...)
		return "{" + strings.Join(parts, ",") + "}"
	}
	main, peer := s.Symbol, s.Peer
	switch s.Compute {
	case ComputeGauge, ComputeStatus:
		return main + mkSel(), nil
	case ComputeRate:
		return fmt.Sprintf("rate(%s%s[%s])", main, mkSel(), win), nil
	case ComputeRate8:
		return fmt.Sprintf("rate(%s%s[%s]) * 8", main, mkSel(), win), nil
	case ComputeRateSumPair:
		if peer == "" {
			return "", fmt.Errorf("符号 %s 的计算口径 %s 缺对偶指标 Peer", s.Name, s.Compute)
		}
		return fmt.Sprintf("(rate(%s%s[%s]) + rate(%s%s[%s]))", main, mkSel(), win, peer, mkSel(), win), nil
	case ComputeCPUUsedPct:
		// windows_exporter 官方口径：100 - idle 时间占比（官方 alert 示例用 irate[2m]，本包统一 rate+RateWindow）
		return fmt.Sprintf("100 - (rate(%s%s[%s]) * 100)", main, mkSel(), win), nil
	case ComputeUsedPct:
		// (总量−可用)/总量 显式复合形态（；与 1−free/total 等值）＋除零保护：
		// 分母为 0 的序列经 and (分母 > 0) 过滤为无数据，不出 +Inf/NaN（下同）。
		if peer == "" {
			return "", fmt.Errorf("符号 %s 的计算口径 %s 缺分母指标 Peer", s.Name, s.Compute)
		}
		return fmt.Sprintf("((%s%s - %s%s) / %s%s * 100) and (%s%s > 0)",
			peer, mkSel(), main, mkSel(), peer, mkSel(), peer, mkSel()), nil
	case ComputeGaugeRatioPct:
		if peer == "" {
			return "", fmt.Errorf("符号 %s 的计算口径 %s 缺分母指标 Peer", s.Name, s.Compute)
		}
		return fmt.Sprintf("(%s%s / %s%s * 100) and (%s%s > 0)",
			main, mkSel(), peer, mkSel(), peer, mkSel()), nil
	case ComputeCounterHitPct:
		// A/(A+B) 复合形态＋除零保护（分母=命中+未命中速率和）。
		if peer == "" {
			return "", fmt.Errorf("符号 %s 的计算口径 %s 缺未命中指标 Peer", s.Name, s.Compute)
		}
		return fmt.Sprintf("(rate(%s%s[%s]) / (rate(%s%s[%s]) + rate(%s%s[%s])) * 100) and ((rate(%s%s[%s]) + rate(%s%s[%s])) > 0)",
			main, mkSel(), win, main, mkSel(), win, peer, mkSel(), win, main, mkSel(), win, peer, mkSel(), win), nil
	case ComputeBufferHitPct:
		if peer == "" {
			return "", fmt.Errorf("符号 %s 的计算口径 %s 缺逻辑读指标 Peer", s.Name, s.Compute)
		}
		return fmt.Sprintf("(100 * (1 - rate(%s%s[%s]) / rate(%s%s[%s]))) and (rate(%s%s[%s]) > 0)",
			main, mkSel(), win, peer, mkSel(), win, peer, mkSel(), win), nil
	default:
		return "", fmt.Errorf("符号 %s 的计算口径 %s 未实现", s.Name, s.Compute)
	}
}

// ValidateHostFaces 主机面表自检（测试与启动自检共用，同 ValidateTable 定位）：
// 面/登记名/指标名合法且唯一；语义名（中英）、单位、出处、注记齐全；
// Compute 依赖的 Peer 在位；状态类条目枚举非空且无「默认绿」路径；阈值方向与档位自洽。
func ValidateHostFaces() error {
	validForms := map[HostForm]bool{HostFormTrend: true, HostFormScalar: true, HostFormStatus: true}
	validComputes := map[HostCompute]bool{
		ComputeGauge: true, ComputeRate: true, ComputeRate8: true, ComputeRateSumPair: true,
		ComputeCPUUsedPct: true, ComputeUsedPct: true, ComputeGaugeRatioPct: true,
		ComputeCounterHitPct: true, ComputeBufferHitPct: true, ComputeStatus: true,
	}
	validUnits := map[string]bool{"percent": true, "bps": true, "Bps": true, "bytes": true, "s": true, "ops": true, "short": true}
	for _, face := range HostFaces() {
		seen := map[string]bool{}
		for _, s := range HostSymbols(face) {
			switch {
			case s.Name == "" || s.Symbol == "":
				return fmt.Errorf("%s 面存在空登记名/空指标名条目", face)
			case seen[s.Name]:
				return fmt.Errorf("%s 面登记名重复：%s", face, s.Name)
			case s.Semantic == "" || s.SemanticEN == "":
				return fmt.Errorf("%s 面 %s 缺语义名（中英双轨必填）", face, s.Name)
			case s.Source == "":
				return fmt.Errorf("%s 面 %s 缺指标名出处（无据不编造）", face, s.Name)
			case s.Note == "":
				return fmt.Errorf("%s 面 %s 缺口径注记", face, s.Name)
			case !validForms[s.Form]:
				return fmt.Errorf("%s 面 %s 图形态非法：%s", face, s.Name, s.Form)
			case !validComputes[s.Compute]:
				return fmt.Errorf("%s 面 %s 计算口径非法：%s", face, s.Name, s.Compute)
			case !validUnits[s.Unit]:
				return fmt.Errorf("%s 面 %s 单位未登记：%s", face, s.Name, s.Unit)
			case s.Compute == ComputeStatus && s.Form != HostFormStatus:
				return fmt.Errorf("%s 面 %s 计算口径 status 与图形态不一致", face, s.Name)
			case s.Form == HostFormStatus && (s.Compute != ComputeStatus || len(s.Enum) == 0):
				return fmt.Errorf("%s 面 %s 状态类条目缺显式枚举表（禁默认涂绿）", face, s.Name)
			}
			peerNeeded := s.Compute == ComputeRateSumPair || s.Compute == ComputeUsedPct ||
				s.Compute == ComputeGaugeRatioPct || s.Compute == ComputeCounterHitPct || s.Compute == ComputeBufferHitPct
			if peerNeeded && s.Peer == "" {
				return fmt.Errorf("%s 面 %s 计算口径 %s 缺 Peer", face, s.Name, s.Compute)
			}
			if s.Threshold != nil {
				if s.Threshold.Dir != ThresholdAbove && s.Threshold.Dir != ThresholdBelow {
					return fmt.Errorf("%s 面 %s 阈值方向非法：%s", face, s.Name, s.Threshold.Dir)
				}
				if t := s.Threshold.Crit; t != nil {
					if s.Threshold.Dir == ThresholdAbove && *t <= s.Threshold.Warn {
						return fmt.Errorf("%s 面 %s above 方向 crit 应大于 warn", face, s.Name)
					}
					if s.Threshold.Dir == ThresholdBelow && *t >= s.Threshold.Warn {
						return fmt.Errorf("%s 面 %s below 方向 crit 应小于 warn", face, s.Name)
					}
				}
			}
			for _, a := range s.Aliases {
				if a == s.Symbol {
					return fmt.Errorf("%s 面 %s 别名与主指标名相同：%s", face, s.Name, a)
				}
			}
			seen[s.Name] = true
		}
	}
	return nil
}

// alertbinding.go —— 告警规则—指标绑定校验（round12 手册 14.1，生成链增补）：
// 位置=生成装配完成之后、config_versions 落版本之前，与产物回读解析校验同层、共用一份校验报告（validation_result）。
// 校验范围两项（存量回扫见 backscan.go）：
//
//	① 指标声明校验：规则引用的每个指标名必须在指标字典（mibsem 登记表 ∪ metric_dictionary 登记层）
//	   或同文件 record 规则产出中找到声明，否则=未声明引用（其后果是静默失效：规则语法正确、vmalert
//	   正常加载、界面如常，只是永远不会触发——14.1.1）。
//	② 标签契约校验：规则引用的标签键必须与生成侧标签契约一致（SPEC 6.3.2 pull 固定标签 + vmagent
//	   生成落位的采集机制标签 + snmp_exporter 产物附着的索引/lookup/enum 状态标签）；引用生成侧永远
//	   不会打上的标签同样判定为断链（条件永远不成立）。
//
// 口径与红线（14.1.4，逐条落码）：
//   - 只拦截、不代修：本校验器不改写规则、不自动往字典补登记（登记走 metric_dictionary 正常登记流程）；
//   - 不设放行口：无「知情强制通过」开关——校验在 Generate 链与 storeDraft 存储硬闸两处无条件执行，
//     Request 无任何可跳过字段；平台外指标唯一合法路径=先登记后引用；
//   - 事实源固定三处：mibsem 登记表、metric_dictionary 登记层、标签契约登记；不引入第四事实源。
package configgen

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ---- 事实源 ----

// 指标出处（provenance；violation 提示与回扫报告按此显形来源）。
const (
	bindingSrcMibsem    = "mibsem_registry"   // mibsem 内置 MIB 语义登记表（生成产物即由它发射）
	bindingSrcDict      = "metric_dictionary" // metric_dictionary 登记层（外部指标唯一合法入口——14.1.4）
	bindingSrcScrape    = "scrape_machinery"  // vmagent 抓取健康面（官方文档核对；在场复验归 WP-07）
	bindingSrcVMAlert   = "vmalert_builtin"   // vmalert 内建序列（ALERTS*）
	bindingSrcRecording = "recording_rule"    // 同文件 record 规则产出（规则文件自身声明）
)

// 标签出处。
const (
	bindingLblContract = "contract_632"     // 6.3.2 pull 固定标签（device_id/module/collector_instance）
	bindingLblScrape   = "scrape_machinery" // 采集机制标签（job/instance——vmagent 生成配置落位）
	bindingLblIndex    = "table_index"      // snmp_exporter 产物按 MIB INDEX 附着
	bindingLblLookup   = "lookup_label"     // snmp_exporter lookups 附着（ifName 补标签为典型）
	bindingLblStateSet = "enum_stateset"    // enum 列 EnumAsStateSet 状态标签（v0.31.0 collector.go:683：标签名=指标名）
)

// scrapeMachineryMetrics vmagent 抓取健康面固定发射的指标（Prometheus scrape 语义；官方文档核对级，
// 出处 docs.victoriametrics.com/vmagent——WP-07 组件在场后以 /metrics 原文实测复验，出入走指标字典
// 变更流程修订，不许代码静默改）。scrape_series_added 经查证仍在发射（仅 -promscrape.noStaleMarkers
// 可关停，非移除）。
var scrapeMachineryMetrics = map[string]string{
	"up":                                    bindingSrcScrape,
	"scrape_duration_seconds":               bindingSrcScrape,
	"scrape_samples_scraped":                bindingSrcScrape,
	"scrape_samples_post_metric_relabeling": bindingSrcScrape,
	"scrape_series_added":                   bindingSrcScrape,
}

// vmalertBuiltinSeries vmalert 评估侧内建序列（官方文档：ALERTS / ALERTS_FOR_STATE）。
var vmalertBuiltinSeries = map[string]string{
	"ALERTS":           bindingSrcVMAlert,
	"ALERTS_FOR_STATE": bindingSrcVMAlert,
}

// contractLabels 生成侧标签契约（14.1.2：规则引用的标签键以此为限）。
// 6.3.2 pull 固定三标签由 vmagent 生成配置 static_configs.labels 写死落位（vmagent.go）；
// job/instance 由抓取机制附着（job_name + relabel instance，同一生成配置落位）。
func contractLabels() map[string]string {
	return map[string]string{
		"device_id":          bindingLblContract,
		"module":             bindingLblContract,
		"collector_instance": bindingLblContract,
		"job":                bindingLblScrape,
		"instance":           bindingLblScrape,
	}
}

// AlertBindingSources 绑定校验事实源快照（三处，14.1.3：只读这三处）。
type AlertBindingSources struct {
	Metrics map[string]string // 指标名 → 出处
	Labels  map[string]string // 标签键 → 出处
	Notes   []string          // 事实源构建注记（如实显形边界）
}

// AlertBindingSources 构建事实源：mibsem 登记表（含产物侧标签契约）∪ metric_dictionary ∪ 采集机制集合。
// metric_dictionary 只补 mibsem 未登记的指标（登记层不覆盖生成侧出处）；字典 schema 无标签键列，
// 外部指标的标签键不可枚举——其选择器匹配器/分组标签校验按「登记流程即出处审查」降级跳过并注记（14.1.4）。
func (s *Service) AlertBindingSources() (*AlertBindingSources, error) {
	src := &AlertBindingSources{Metrics: map[string]string{}, Labels: contractLabels(), Notes: []string{}}
	for m, p := range scrapeMachineryMetrics {
		src.Metrics[m] = p
	}
	for m, p := range vmalertBuiltinSeries {
		src.Metrics[m] = p
	}
	// mibsem 登记表 = 生成产物指标集合的事实源（snmp.yml 产物 metrics 段即由 registry 发射）：
	// 非关联键列与标量为指标；关联键列（IsLookup）只作标签不作指标（作 lookup 补标签用——6.4.2.2）；
	// 索引段列与 enum 列为产物附着标签（enum 列同时是指标：EnumAsStateSet 逐状态出线）。
	for _, mod := range registryModulesSorted() {
		for _, sc := range mod.Scalars {
			src.Metrics[sc.Name] = bindingSrcMibsem
			if sc.Type == "enum" {
				src.Labels[sc.Name] = bindingLblStateSet
			}
		}
		for ti := range mod.Tables {
			tb := &mod.Tables[ti]
			for _, ix := range tb.Indexes {
				src.Labels[ix.Name] = bindingLblIndex
			}
			for _, c := range tb.Columns {
				if c.IsLookup {
					src.Labels[c.Name] = bindingLblLookup
					continue
				}
				src.Metrics[c.Name] = bindingSrcMibsem
				if c.Type == "enum" {
					src.Labels[c.Name] = bindingLblStateSet
				}
			}
		}
	}
	// metric_dictionary 登记层（含 sysUpTime 种子条与外部登记指标）
	rows, err := s.DB.ListMetricDictionary()
	if err != nil {
		return nil, err
	}
	externals := 0
	for _, r := range rows {
		if _, ok := src.Metrics[r.MetricKey]; ok {
			continue // 生成侧已登记：出处保持 mibsem（登记层不覆盖）
		}
		src.Metrics[r.MetricKey] = bindingSrcDict
		externals++
	}
	if externals > 0 {
		src.Notes = append(src.Notes, fmt.Sprintf("metric_dictionary 外部登记指标 %d 个：其标签键不可枚举（字典 schema 无标签列），引用该类指标的表达式内标签校验降级跳过（登记流程即出处审查——14.1.4）", externals))
	}
	return src, nil
}

func registryModulesSorted() []*ModuleDef {
	names := make([]string, 0, len(registry))
	for n := range registry {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]*ModuleDef, 0, len(names))
	for _, n := range names {
		out = append(out, registry[n])
	}
	return out
}

// ---- vmalert 规则文档结构解析（结构闸归 ValidateArtifactParse；此处为绑定校验的取数解析） ----

type alertRuleDoc struct {
	Groups []alertRuleGroup
}

type alertRuleGroup struct {
	Name  string
	Rules []alertRule
}

type alertRule struct {
	Alert       string            // 告警规则名（与 record 互斥）
	Record      string            // 记录规则产出指标名
	Expr        string            // alert 与 record 规则均必有（都引用指标）
	Labels      map[string]string // 规则附着标签（模板引用 $labels.X 仍校验）
	Annotations map[string]string // 注解（模板引用 $labels.X 校验）
}

// parseVMAlertRuleDoc 解析 vmalert 规则 YAML（groups→rules；alert/record 与 expr 结构必需）。
func parseVMAlertRuleDoc(content string) (*alertRuleDoc, error) {
	var doc struct {
		Groups []struct {
			Name  string           `yaml:"name"`
			Rules []map[string]any `yaml:"rules"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("YAML 解析失败: %w", err)
	}
	if len(doc.Groups) == 0 {
		return nil, fmt.Errorf("顶层 groups 须为非空列表（vmalert 规则文件结构）")
	}
	out := &alertRuleDoc{}
	for gi, g := range doc.Groups {
		gr := alertRuleGroup{Name: g.Name}
		if strings.TrimSpace(g.Name) == "" {
			return nil, fmt.Errorf("第 %d 组缺少 name（vmalert 规则组必填）", gi+1)
		}
		if len(g.Rules) == 0 {
			return nil, fmt.Errorf("规则组 %s 的 rules 须为非空列表", g.Name)
		}
		for ri, r := range g.Rules {
			ar := alertRule{Labels: map[string]string{}, Annotations: map[string]string{}}
			if v, ok := r["alert"].(string); ok {
				ar.Alert = v
			}
			if v, ok := r["record"].(string); ok {
				ar.Record = v
			}
			if ar.Alert != "" && ar.Record != "" {
				return nil, fmt.Errorf("组 %s 第 %d 条规则 alert 与 record 互斥（vmalert 语义）", g.Name, ri+1)
			}
			if ar.Alert == "" && ar.Record == "" {
				return nil, fmt.Errorf("组 %s 第 %d 条规则缺少 alert 或 record", g.Name, ri+1)
			}
			if v, ok := r["expr"].(string); ok {
				ar.Expr = v
			} else if v, ok := r["expr"]; ok && v != nil {
				return nil, fmt.Errorf("组 %s 第 %d 条规则 expr 须为字符串", g.Name, ri+1)
			}
			if strings.TrimSpace(ar.Expr) == "" {
				return nil, fmt.Errorf("组 %s 第 %d 条规则（%s）缺少 expr", g.Name, ri+1, ruleDisplayName(ar))
			}
			ar.Labels = stringMap(r["labels"])
			ar.Annotations = stringMap(r["annotations"])
			gr.Rules = append(gr.Rules, ar)
		}
		out.Groups = append(out.Groups, gr)
	}
	return out, nil
}

func stringMap(v any) map[string]string {
	m, ok := v.(map[string]any)
	if !ok {
		return map[string]string{}
	}
	out := map[string]string{}
	for k, val := range m {
		if s, ok := val.(string); ok {
			out[k] = s
		} else {
			out[k] = fmt.Sprint(val)
		}
	}
	return out
}

func ruleDisplayName(r alertRule) string {
	if r.Alert != "" {
		return r.Alert
	}
	return r.Record
}

// ---- 校验报告与拦截 ----

// 违规类别。
const (
	bindingKindUndeclaredMetric = "undeclared_metric" // 未声明指标引用
	bindingKindUndeclaredLabel  = "undeclared_label"  // 契约外标签引用
	bindingKindParseFailed      = "parse_failed"      // 规则文件结构解析失败（结构闸前置的兜底显形）
	bindingKindScanFailed       = "scan_failed"       // 表达式提取失败/record 名非法（fail-closed）
)

// AlertBindingViolation 单条违规（14.1.2：拦截原因精确显形到条——哪条规则、引用了哪个指标或标签）。
type AlertBindingViolation struct {
	Group string `json:"group"`
	Rule  string `json:"rule"` // alert/record 名（record 规则同样校验 expr）
	Kind  string `json:"kind"`
	Ref   string `json:"ref"`            // 指标名或标签键
	Where string `json:"where"`          // 引用位置（expr 选择器/分组/label_replace/注解模板）
	Note  string `json:"note,omitempty"` // 处置提示（外部指标→登记流程；契约外标签→改规则重走生成）
}

// AlertBindingReport 绑定校验报告（共用一份校验报告口径：通过/拦截 + 明细到条）。
type AlertBindingReport struct {
	Pass         bool                    `json:"pass"`
	RulesScanned int                     `json:"rules_scanned"`
	MetricRefs   int                     `json:"metric_refs"` // 去重后指标引用数
	LabelRefs    int                     `json:"label_refs"`  // 去重后标签引用数
	Violations   []AlertBindingViolation `json:"violations"`
	Notes        []string                `json:"notes"`
}

// ValidateAlertRuleBindings 绑定校验主入口（纯函数；事实源由 AlertBindingSources 构建）。
// record 规则产出计入同文件声明集（vmalert 同文件规则互引为官方语义；跨文件引用须先登记字典）。
func ValidateAlertRuleBindings(content string, src *AlertBindingSources) *AlertBindingReport {
	rep := &AlertBindingReport{Violations: []AlertBindingViolation{}, Notes: append([]string{}, src.Notes...)}
	doc, err := parseVMAlertRuleDoc(content)
	if err != nil {
		rep.Violations = append(rep.Violations, AlertBindingViolation{
			Kind: bindingKindParseFailed, Ref: "groups", Where: "规则文件结构", Note: err.Error()})
		return rep
	}
	// 先收全文件 record 产出（同文件互引 generous 口径——vmalert 官方语义支持组间引用）
	declared := map[string]string{}
	for k, v := range src.Metrics {
		declared[k] = v
	}
	for _, g := range doc.Groups {
		for _, r := range g.Rules {
			if r.Record != "" {
				declared[r.Record] = bindingSrcRecording
			}
		}
	}
	metricSeen, labelSeen := map[string]bool{}, map[string]bool{}
	for _, g := range doc.Groups {
		for _, r := range g.Rules {
			rep.RulesScanned++
			rep.validateRule(g.Name, r, declared, src, metricSeen, labelSeen)
		}
	}
	rep.MetricRefs = len(metricSeen)
	rep.LabelRefs = len(labelSeen)
	rep.Pass = len(rep.Violations) == 0
	return rep
}

// validateRule 单规则校验：expr 选择器/分组/label_fn + 注解与附着标签的 $labels 模板引用。
func (rep *AlertBindingReport) validateRule(group string, r alertRule, declared map[string]string,
	src *AlertBindingSources, metricSeen, labelSeen map[string]bool) {
	if r.Record != "" && !metricNameRe.MatchString(r.Record) {
		rep.Violations = append(rep.Violations, AlertBindingViolation{Group: group, Rule: r.Record,
			Kind: bindingKindScanFailed, Ref: r.Record, Where: "record 指标名",
			Note: "record 名须为合法指标名（[a-zA-Z_:][a-zA-Z0-9_:]*）"})
	}
	refs, err := scanExprRefs(r.Expr)
	if err != nil {
		rep.Violations = append(rep.Violations, AlertBindingViolation{Group: group, Rule: ruleDisplayName(r),
			Kind: bindingKindScanFailed, Ref: "expr", Where: "表达式提取", Note: err.Error()})
	}
	hasExternal := false
	for _, sel := range refs.Selectors {
		if sel.Dynamic {
			rep.Notes = append(rep.Notes, fmt.Sprintf("规则 %s（组 %s）：__name__ 正则匹配为动态选择器，指标声明不可静态校验（如实注记，非放行——处置人以规则原文复核为准）", ruleDisplayName(r), group))
			continue
		}
		if sel.Metric != "" && src.Metrics[sel.Metric] == bindingSrcDict {
			hasExternal = true
		}
	}
	if err == nil {
		for _, sel := range refs.Selectors {
			if sel.Dynamic || sel.Metric == "" {
				continue
			}
			metricSeen[sel.Metric] = true
			if _, ok := declared[sel.Metric]; !ok {
				rep.Violations = append(rep.Violations, AlertBindingViolation{Group: group, Rule: ruleDisplayName(r),
					Kind: bindingKindUndeclaredMetric, Ref: sel.Metric, Where: "expr 选择器",
					Note: "指标字典与生成产物集合均无声明——先在指标字典登记来源（14.1.4）或改用已声明指标，再重走生成"})
				continue
			}
			if src.Metrics[sel.Metric] == bindingSrcDict {
				continue // 外部登记指标：登记流程即出处审查，其标签键不可枚举，匹配器降级跳过（14.1.4）
			}
			for _, l := range sel.Matchers {
				labelSeen[l] = true
				if !src.hasLabel(l) {
					rep.Violations = append(rep.Violations, AlertBindingViolation{Group: group, Rule: ruleDisplayName(r),
						Kind: bindingKindUndeclaredLabel, Ref: l, Where: fmt.Sprintf("expr 选择器 {%s}", sel.Metric),
						Note: contractLabelHint()})
				}
			}
		}
		// 分组子句与 label_replace/label_join 源标签：表达式含外部登记指标时降级跳过并注记
		//（外部指标自带标签键不可枚举；逐子句归属不做——显形局限而非静默放行）
		if hasExternal {
			skipped := len(refs.Groups)
			for _, f := range refs.LabelFns {
				skipped += len(f.SrcLabels)
			}
			if skipped > 0 {
				rep.Notes = append(rep.Notes, fmt.Sprintf("规则 %s（组 %s）：引用外部登记指标，%d 处分组/源标签引用未校验（外部指标标签键不可枚举——登记流程即出处审查）", ruleDisplayName(r), group, skipped))
			}
		} else {
			for _, gref := range refs.Groups {
				for _, l := range gref.Labels {
					labelSeen[l] = true
					if !src.hasLabel(l) {
						rep.Violations = append(rep.Violations, AlertBindingViolation{Group: group, Rule: ruleDisplayName(r),
							Kind: bindingKindUndeclaredLabel, Ref: l, Where: fmt.Sprintf("expr %s 子句", gref.Keyword),
							Note: contractLabelHint()})
					}
				}
			}
			for _, f := range refs.LabelFns {
				for _, l := range f.SrcLabels {
					labelSeen[l] = true
					if !src.hasLabel(l) {
						rep.Violations = append(rep.Violations, AlertBindingViolation{Group: group, Rule: ruleDisplayName(r),
							Kind: bindingKindUndeclaredLabel, Ref: l, Where: fmt.Sprintf("expr %s 源标签", f.Fn),
							Note: contractLabelHint()})
					}
				}
			}
		}
	}
	// 注解/附着标签中的 $labels.X 模板引用（同为序列标签绑定；外部在场同样降级跳过）
	if !hasExternal {
		for _, m := range []map[string]string{r.Annotations, r.Labels} {
			for _, tmpl := range m {
				for _, l := range extractTemplateLabels(tmpl) {
					labelSeen[l] = true
					if !src.hasLabel(l) {
						rep.Violations = append(rep.Violations, AlertBindingViolation{Group: group,
							Rule: ruleDisplayName(r), Kind: bindingKindUndeclaredLabel, Ref: l,
							Where: "模板引用 $labels", Note: contractLabelHint()})
					}
				}
			}
		}
	}
}

func (src *AlertBindingSources) hasLabel(l string) bool {
	_, ok := src.Labels[l]
	return ok
}

func contractLabelHint() string {
	return "生成侧标签契约（6.3.2 + 产物附着）：device_id/module/collector_instance/job/instance + 索引/lookup/enum 状态标签；契约外标签永远不会被打上，条件永远不成立（14.1.2 断链）"
}

// bindingViolationError 校验报告 → 生成链拦截错误（422；明细逐条回显）。
func bindingViolationError(rep *AlertBindingReport) *ValidationError {
	details := make([]string, 0, len(rep.Violations))
	for _, v := range rep.Violations {
		details = append(details, fmt.Sprintf("组 %s 规则 %s：%s「%s」（%s）%s",
			v.Group, v.Rule, bindingKindText(v.Kind), v.Ref, v.Where, v.Note))
	}
	return &ValidationError{Code: "alert_binding_violations",
		Message: fmt.Sprintf("告警规则绑定校验拦截：%d 条断链引用——生成物不落版本（round12 14.1：只拦截不代修、无放行口；平台外指标走指标字典登记后重走生成）", len(rep.Violations)),
		Details: details}
}

func bindingKindText(kind string) string {
	switch kind {
	case bindingKindUndeclaredMetric:
		return "未声明指标引用"
	case bindingKindUndeclaredLabel:
		return "契约外标签引用"
	case bindingKindParseFailed:
		return "规则文件结构解析失败"
	default:
		return "表达式提取失败"
	}
}

// ---- 表达式引用提取（有界 PromQL/MetricsQL 词法扫描；不引第三方表达式库——依赖零新增纪律） ----

var metricNameRe = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)
var labelKeyRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
var matcherRe = regexp.MustCompile(`^\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*(=~|!~|!=|==|=)`)
var templateLabelRe = regexp.MustCompile(`\{\{\s*\$labels\.([a-zA-Z_][a-zA-Z0-9_]*)\s*(\|\s*[^}]+)?\}\}`)

// selectorRef 选择器（指标 + 匹配器标签键）。
type selectorRef struct {
	Metric   string // 空=无 __name__ 的裸 {}（不校验指标声明，匹配器仍校验）
	Matchers []string
	Dynamic  bool // __name__ 正则匹配（不可静态解析到单一指标——注记显形，不静默放行也不误拦）
}

// groupRef 分组/对齐子句（by/without/on/ignoring/group_left/group_right 的标签清单）。
type groupRef struct {
	Keyword string
	Labels  []string
}

// labelFnRef label_replace/label_join 源标签引用。
type labelFnRef struct {
	Fn        string
	SrcLabels []string
}

type exprRefs struct {
	Selectors []selectorRef
	Groups    []groupRef
	LabelFns  []labelFnRef
}

// PromQL 保留字（聚合器/函数/运算符/修饰符——不作指标处理）。未知名+`(` 亦按函数调用处理
// （PromQL 无用户函数，指标名不可后随 `(`；非法表达式由 vmalert validate 在下发链拦截）。
// 分组关键词的括号内容是标签清单，不按表达式扫描。
var promqlReserved = map[string]bool{
	"and": true, "or": true, "unless": true, "if": true, "atan2": true, "bool": true,
	"by": true, "without": true, "on": true, "ignoring": true, "group_left": true, "group_right": true,
	"offset": true, "start": true, "end": true,
	"sum": true, "avg": true, "count": true, "min": true, "max": true, "group": true,
	"stddev": true, "stdvar": true, "topk": true, "bottomk": true, "count_values": true, "quantile": true,
	"limitk": true, "limit_ratio": true,
	"abs": true, "absent": true, "absent_over_time": true, "acos": true, "acosh": true, "asin": true,
	"asinh": true, "atan": true, "atanh": true, "avg_over_time": true, "ceil": true, "changes": true,
	"clamp": true, "clamp_max": true, "clamp_min": true, "cos": true, "cosh": true, "count_over_time": true,
	"days_in_month": true, "deg": true, "delta": true, "deriv": true, "double_exponential_smoothing": true,
	"exp": true, "floor": true, "histogram_avg": true, "histogram_bucket": true, "histogram_count": true,
	"histogram_fraction": true, "histogram_quantile": true, "histogram_stddev": true, "histogram_stdvar": true,
	"histogram_sum": true, "holt_winters": true, "hour": true, "idelta": true, "increase": true, "info": true,
	"irate": true, "label_join": true, "label_replace": true, "last_over_time": true, "ln": true, "log2": true,
	"log10": true, "mad_over_time": true, "max_over_time": true, "min_over_time": true, "minute": true,
	"month": true, "pi": true, "predict_linear": true, "present_over_time": true, "quantile_over_time": true,
	"rad": true, "rate": true, "resets": true, "round": true, "scalar": true, "sgn": true, "sin": true,
	"sinh": true, "sort": true, "sort_desc": true, "sort_by_label": true, "sort_by_label_desc": true,
	"sqrt": true, "stddev_over_time": true, "stdvar_over_time": true, "sum_over_time": true, "tan": true,
	"tanh": true, "time": true, "timestamp": true, "vector": true, "year": true,
}

func isGroupingKeyword(w string) bool {
	switch w {
	case "by", "without", "on", "ignoring", "group_left", "group_right":
		return true
	}
	return false
}

func isLabelFn(w string) bool { return w == "label_replace" || w == "label_join" }

func isIdentStart(c byte) bool {
	return c == '_' || c == ':' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isIdentCont(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

// scanExprRefs 提取表达式中的选择器、分组子句与 label_replace/label_join 源标签。
// 语义要点：标识符是选择器候选，遇到 `{`（选择器）或 `[`（range）或运算符/结尾（裸选择器）时兑现；
// 函数体不跳过（内层选择器必须提取——sum(rate(x[5m])) 的 x 不能丢）；分组括号内容按标签清单整体消费；
// label_replace/label_join 的括号内容整体解析取字符串源标签，同时函数体照常逐字扫描（第 1 参是表达式）。
func scanExprRefs(expr string) (*exprRefs, error) {
	out := &exprRefs{}
	pendingMetric := ""
	i, n := 0, len(expr)
	for i < n {
		c := expr[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '#':
			for i < n && expr[i] != '\n' {
				i++
			}
		case c == '"' || c == '\'' || c == '`':
			ni, err := skipString(expr, i)
			if err != nil {
				return nil, err
			}
			i = ni
		case c == '{':
			end, err := matchDelim(expr, i, '{', '}')
			if err != nil {
				return nil, err
			}
			sel := selectorRef{Metric: pendingMetric}
			ms, nameVal, dynamic, perr := parseMatchers(expr[i+1 : end])
			if perr != nil {
				return nil, perr
			}
			sel.Matchers = ms
			if nameVal != "" {
				sel.Metric = nameVal
			}
			sel.Dynamic = dynamic
			out.Selectors = append(out.Selectors, sel)
			pendingMetric = ""
			i = end + 1
		case c == '(':
			switch {
			case pendingMetric != "" && isGroupingKeyword(pendingMetric):
				end, err := matchDelim(expr, i, '(', ')')
				if err != nil {
					return nil, err
				}
				labels, gerr := parseIdentList(expr[i+1 : end])
				if gerr != nil {
					return nil, gerr
				}
				out.Groups = append(out.Groups, groupRef{Keyword: pendingMetric, Labels: labels})
				pendingMetric = ""
				i = end + 1
			case pendingMetric != "" && isLabelFn(pendingMetric):
				end, err := matchDelim(expr, i, '(', ')')
				if err != nil {
					return nil, err
				}
				srcs, aerr := labelFnSrcLabels(pendingMetric, expr[i+1:end])
				if aerr != nil {
					return nil, aerr
				}
				out.LabelFns = append(out.LabelFns, labelFnRef{Fn: pendingMetric, SrcLabels: srcs})
				pendingMetric = "" // 函数名已兑现；函数体（第 1 参为表达式）由主循环照常逐字扫描
				i++
			default:
				pendingMetric = "" // 函数调用名（含未知名）已兑现——函数体照常扫描
				i++
			}
		case c == '[':
			if pendingMetric != "" {
				end, err := matchDelim(expr, i, '[', ']')
				if err != nil {
					return nil, err
				}
				if !promqlReserved[pendingMetric] {
					out.Selectors = append(out.Selectors, selectorRef{Metric: pendingMetric}) // range/子查询选择器
				}
				pendingMetric = ""
				i = end + 1
			} else {
				i++
			}
		case (c >= '0' && c <= '9') || c == '.':
			// 数字/时长/科学计数整体消费（5m、1e3、0.99——后缀不作标识符处理，防 m/h 成假指标）
			for i < n && (expr[i] == '.' || (expr[i] >= '0' && expr[i] <= '9') || isIdentCont(expr[i])) {
				i++
			}
		case isIdentStart(c):
			if pendingMetric != "" { // 标识符紧跟标识符（up and down 语境）：前一个兑现为裸选择器
				if !promqlReserved[pendingMetric] {
					out.Selectors = append(out.Selectors, selectorRef{Metric: pendingMetric})
				}
				pendingMetric = ""
			}
			start := i
			for i < n && isIdentCont(expr[i]) {
				i++
			}
			pendingMetric = expr[start:i]
		default:
			// 运算符与标点：悬空候选在此兑现
			if pendingMetric != "" {
				if !promqlReserved[pendingMetric] {
					out.Selectors = append(out.Selectors, selectorRef{Metric: pendingMetric})
				}
				pendingMetric = ""
			}
			i++
		}
	}
	if pendingMetric != "" && !promqlReserved[pendingMetric] { // 表达式以裸指标结尾（如 "up"）
		out.Selectors = append(out.Selectors, selectorRef{Metric: pendingMetric})
	}
	return out, nil
}

// skipString 消费字符串字面量（"..." 转义 / '...' / `...` 原始），返回结束后的下标。
func skipString(s string, i int) (int, error) {
	q := s[i]
	i++
	for i < len(s) {
		if q != '`' && s[i] == '\\' {
			i += 2
			continue
		}
		if s[i] == q {
			return i + 1, nil
		}
		i++
	}
	return 0, fmt.Errorf("字符串未闭合（引号 %c）", q)
}

// matchDelim 找到配对闭括号下标（字符串整体跳过；括号嵌套计数）。
func matchDelim(s string, i int, open, close byte) (int, error) {
	depth := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			ni, err := skipString(s, i)
			if err != nil {
				return 0, err
			}
			i = ni
			continue
		case c == open:
			depth++
		case c == close:
			depth--
			if depth == 0 {
				return i, nil
			}
		}
		i++
	}
	return 0, fmt.Errorf("括号 %c…%c 未闭合", open, close)
}

// parseMatchers 选择器花括号内容 → 匹配器标签键清单（顶层逗号切分，字符串感知）。
// __name__ 匹配器：等值 → 该值为指标名；正则 → 动态选择器（注记显形）。
func parseMatchers(body string) (labels []string, nameVal string, dynamic bool, err error) {
	parts := splitTopLevel(body, ',')
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		m := matcherRe.FindStringSubmatch(p)
		if m == nil {
			return nil, "", false, fmt.Errorf("匹配器无法解析: %q", p)
		}
		name := m[1]
		if name == "__name__" {
			val := unquoteMatcherValue(strings.TrimSpace(p[len(m[0]):]))
			if m[2] == "=~" || m[2] == "!~" {
				dynamic = true
			} else {
				nameVal = val
			}
			continue
		}
		labels = append(labels, name)
	}
	return labels, nameVal, dynamic, nil
}

func unquoteMatcherValue(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') || (v[0] == '`' && v[len(v)-1] == '`') {
			return v[1 : len(v)-1]
		}
	}
	return v
}

// splitTopLevel 顶层分隔切分（字符串与括号内不切）。
func splitTopLevel(s string, sep byte) []string {
	var out []string
	depth := 0
	last := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\'' || c == '`':
			if ni, err := skipString(s, i); err == nil {
				i = ni - 1
			}
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			depth--
		case c == sep && depth == 0:
			out = append(out, s[last:i])
			last = i + 1
		}
	}
	out = append(out, s[last:])
	return out
}

// parseIdentList 分组括号内容 → 标签键清单（空括号合法）。
func parseIdentList(body string) ([]string, error) {
	var out []string
	for _, p := range splitTopLevel(body, ',') {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if !labelKeyRe.MatchString(p) {
			return nil, fmt.Errorf("分组子句含非标签键项: %q", p)
		}
		out = append(out, p)
	}
	return out, nil
}

// labelFnSrcLabels label_replace/label_join 括号内容 → 源标签键
// （官方签名：label_replace(v, dst, replacement, src_label, regex)——第 4 参为源标签；
// label_join(v, dst_label, separator, src_label_1, ...)——分隔符为第 3 参，第 4 参起全为源标签）。
// 参数不足（语法错误归 vmalert validate）不猜。
func labelFnSrcLabels(fn, body string) ([]string, error) {
	args := splitTopLevel(body, ',')
	if len(args) == 1 && strings.TrimSpace(args[0]) == "" {
		return nil, nil
	}
	switch fn {
	case "label_replace":
		if len(args) >= 4 {
			return []string{unquoteMatcherValue(strings.TrimSpace(args[3]))}, nil
		}
	case "label_join":
		if len(args) >= 4 {
			out := make([]string, 0, len(args)-3)
			for _, a := range args[3:] {
				out = append(out, unquoteMatcherValue(strings.TrimSpace(a)))
			}
			return out, nil
		}
	}
	return nil, nil
}

// extractTemplateLabels 模板字符串中的 $labels.X 引用（注解/附着标签值）。
func extractTemplateLabels(s string) []string {
	ms := templateLabelRe.FindAllStringSubmatch(s, -1)
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m[1])
	}
	return out
}

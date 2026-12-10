// alertbinding_test.go —— 告警规则—指标绑定校验单测（round12 手册 14.1）：
// 验收要点 14.1.5 逐条对应——①未声明指标拦截精确到组/规则/指标且生成物零版本落库；
// ②契约外标签拦截；③现网合法规则样本零误拦；⑤两类断链样本为固定回归用例（人为回退校验逻辑
// 必须使本文件失败——用例断言口径同第二章测试床的回归纪律）。
package configgen

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

const ts0 = int64(1735488000)

// vmalertBindingDB 临时库 + vmalert 组件/实例种子（复用 goldenDB 的 snmp-exporter 基础种子）。
func vmalertBindingDB(t *testing.T) *repo.DB {
	t.Helper()
	db := goldenDB(t)
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(4,'vmalert','vmalert','seed','alert','standard','reload',
		   '[{"port":8880,"protocol":"tcp","exposure":"tcp"}]',` + strconv.FormatInt(ts0, 10) + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(2,4,1,'vmalert@golden','na',0,'unknown',` + strconv.FormatInt(ts0, 10) + `,` + strconv.FormatInt(ts0, 10) + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子 vmalert 临时库: %v\nSQL: %s", err, q)
		}
	}
	return db
}

func vmalertInstID() int64 { return 2 }

// 合法规则样本（14.1.5.3 现网合法口径）：指标全部在 mibsem/机制集合，标签全部在契约内，
// 含 record 互引、$labels 模板、enum 状态标签匹配。
const legalRulesYAML = `groups:
  - name: interface_health
    rules:
      - record: device:if_errors:rate5m
        expr: sum by (device_id) (rate(ifInErrors{device_id="7"}[5m]))
      - alert: InterfaceErrorsHigh
        expr: device:if_errors:rate5m > 100
        for: 5m
        labels:
          severity: warning
        annotations:
          summary: "设备 {{ $labels.device_id }} 接口错包速率过高"
      - alert: DeviceDown
        expr: up{device_id="7", module="if_mib", job="snmp-dev-7-300s"} == 0
        for: 3m
        annotations:
          summary: "设备 7 采集目标失联（instance={{ $externalLabels.instance }}）"
      - alert: InterfaceDown
        expr: ifOperStatus{device_id="7", ifName="eth0"} == 1
        annotations:
          summary: "接口 {{ $labels.ifName }} 离线"
  - name: health
    rules:
      - alert: DeviceRebooted
        expr: sysUpTime{device_id="7"} < 18000
        annotations:
          summary: "设备 7 疑似重启"
`

// 断链样本一（14.1.5.1 固定回归用例）：引用未声明指标 ifInErrrorss（字典与产物集合均无）。
const undeclaredMetricRulesYAML = `groups:
  - name: interface_health
    rules:
      - alert: InterfaceErrorsHigh
        expr: rate(ifInErrrorss{device_id="7"}[5m]) > 100
        annotations:
          summary: "错包速率过高"
`

// 断链样本二（14.1.5.2 固定回归用例）：引用契约外标签 rack（生成侧永远不会打上）。
const undeclaredLabelRulesYAML = `groups:
  - name: interface_health
    rules:
      - alert: InterfaceErrorsHigh
        expr: rate(ifInErrors{device_id="7", rack="A1"}[5m]) > 100
        annotations:
          summary: "错包速率过高"
`

// testSources 绑定校验事实源（mibsem 全量 + 机制集合；metric_dictionary 走迁移种子 sysUpTime）。
func testSources(t *testing.T, db *repo.DB) *AlertBindingSources {
	t.Helper()
	svc := New(db, model.BaselineExporterVersion, nil)
	src, err := svc.AlertBindingSources()
	if err != nil {
		t.Fatalf("构建事实源: %v", err)
	}
	return src
}

// TestScanExprRefs 表达式引用提取（选择器/匹配器/分组/label_fn；数字时长与函数名不误提）。
func TestScanExprRefs(t *testing.T) {
	cases := []struct {
		name     string
		expr     string
		metrics  []string
		matchers [][]string
		groups   []string
		labelFns []string
	}{
		{name: "selector_with_matcher_and_range", expr: `rate(ifInErrors{device_id="7"}[5m]) > 100`,
			metrics: []string{"ifInErrors"}, matchers: [][]string{{"device_id"}}},
		{name: "bare_metric_comparison", expr: `up == 0`, metrics: []string{"up"}},
		{name: "aggregation_grouping", expr: `sum by (device_id) (rate(ifHCInOctets[5m]))`,
			metrics: []string{"ifHCInOctets"}, groups: []string{"device_id"}},
		{name: "regex_matcher_comma_in_string", expr: `up{device_id=~"1|2,3", module!="assets"} == 0`,
			metrics: []string{"up"}, matchers: [][]string{{"device_id", "module"}}},
		{name: "name_matcher", expr: `{__name__="sysUpTime", device_id="3"} < 100`,
			metrics: []string{"sysUpTime"}, matchers: [][]string{{"device_id"}}},
		{name: "label_replace_src", expr: `label_replace(up{job="x"}, "d", "$1", "device_id", "(.*)") > 0`,
			metrics: []string{"up"}, matchers: [][]string{{"job"}}, labelFns: []string{"device_id"}},
		{name: "label_join_srcs", expr: `label_join(up, "dst", "-", "device_id", "module") == 1`,
			metrics: []string{"up"}, labelFns: []string{"device_id", "module"}},
		{name: "offset_duration_bool_no_false_metric", expr: `up offset 5m > bool 0`,
			metrics: []string{"up"}},
		{name: "nested_functions_keep_inner", expr: `max by (device_id) (hrProcessorLoad) / 100 > 90`,
			metrics: []string{"hrProcessorLoad"}, groups: []string{"device_id"}},
		{name: "binary_op_idents", expr: `up and (ifOperStatus{ifIndex="1"} == 2)`,
			metrics: []string{"up", "ifOperStatus"}, matchers: [][]string{nil, {"ifIndex"}}},
		{name: "quantile_and_scalar_fn", expr: `quantile_over_time(0.95, ifHCInOctets{device_id="1"}[1h:5m]) > scalar(vector(1))`,
			metrics: []string{"ifHCInOctets"}, matchers: [][]string{{"device_id"}}},
		{name: "comment_ignored", expr: "up # 延伸注释 ifGhost 不算指标\n== 0", metrics: []string{"up"}},
	}
	for _, tc := range cases {
		refs, err := scanExprRefs(tc.expr)
		if err != nil {
			t.Fatalf("%s: 提取失败: %v", tc.name, err)
		}
		var got []string
		for _, s := range refs.Selectors {
			got = append(got, s.Metric)
		}
		if len(got) != len(tc.metrics) {
			t.Fatalf("%s: 指标引用应为 %v，实得 %v（全部=%+v）", tc.name, tc.metrics, got, refs.Selectors)
		}
		for i, m := range tc.metrics {
			if got[i] != m {
				t.Fatalf("%s: 第 %d 个指标引用应 %q 实得 %q", tc.name, i, m, got[i])
			}
		}
		for i, want := range tc.matchers {
			if i >= len(refs.Selectors) {
				break
			}
			if strings.Join(refs.Selectors[i].Matchers, ",") != strings.Join(want, ",") {
				t.Fatalf("%s: 选择器 %d 匹配器应 %v 实得 %v", tc.name, i, want, refs.Selectors[i].Matchers)
			}
		}
		var gg []string
		for _, g := range refs.Groups {
			gg = append(gg, strings.Join(g.Labels, ","))
		}
		if strings.Join(gg, "|") != strings.Join(tc.groups, "|") {
			t.Fatalf("%s: 分组标签应 %v 实得 %v", tc.name, tc.groups, gg)
		}
		var lf []string
		for _, f := range refs.LabelFns {
			lf = append(lf, f.SrcLabels...)
		}
		if strings.Join(lf, ",") != strings.Join(tc.labelFns, ",") {
			t.Fatalf("%s: label_fn 源标签应 %v 实得 %v", tc.name, tc.labelFns, lf)
		}
	}
}

// TestScanExprRefFailClosed 表达式提取失败必须报错（fail-closed——不静默放行不可解析表达式）。
func TestScanExprRefFailClosed(t *testing.T) {
	if _, err := scanExprRefs(`up{device_id="7"`); err == nil {
		t.Fatalf("花括号未闭合必须报错")
	}
	if _, err := scanExprRefs(`up{device_id="7} == 0`); err == nil {
		t.Fatalf("字符串未闭合必须报错")
	}
}

// TestBindingSources 事实源三处齐备：mibsem 指标/契约标签、机制集合、字典种子（sysUpTime）。
func TestBindingSources(t *testing.T) {
	db := goldenDB(t)
	src := testSources(t, db)
	for _, m := range []string{"sysUpTime", "ifInErrors", "ifHCInOctets", "ifOperStatus", "upsBatteryStatus", "up", "scrape_duration_seconds", "ALERTS"} {
		if _, ok := src.Metrics[m]; !ok {
			t.Fatalf("指标 %s 应在事实源（mibsem/机制）", m)
		}
	}
	for _, l := range []string{"device_id", "module", "collector_instance", "job", "instance", "ifIndex", "ifName", "entPhySensorIndex", "hrDeviceIndex"} {
		if !src.hasLabel(l) {
			t.Fatalf("标签 %s 应在契约（6.3.2+索引/lookup/enum）", l)
		}
	}
	// 关联键列不作指标（ifName 是 lookup 标签，不是数值序列）
	if _, ok := src.Metrics["ifName"]; ok {
		t.Fatalf("ifName 为关联键 lookup，不应登记为指标")
	}
	// enum 列既是指标也是状态集标签（EnumAsStateSet）
	if _, ok := src.Labels["ifOperStatus"]; !ok {
		t.Fatalf("ifOperStatus 为 enum 状态集标签（v0.31.0 EnumAsStateSet 语义）")
	}
}

// TestBindingValidatorInterceptsUndeclaredMetric 验收 14.1.5.1（固定回归用例）：
// 未声明指标引用必须拦截，原因精确到组/规则/指标；record 产出可被同文件引用。
func TestBindingValidatorInterceptsUndeclaredMetric(t *testing.T) {
	db := goldenDB(t)
	src := testSources(t, db)
	rep := ValidateAlertRuleBindings(undeclaredMetricRulesYAML, src)
	if rep.Pass {
		t.Fatalf("未声明指标引用必须拦截（回归用例一失效——校验逻辑被回退？）")
	}
	found := false
	for _, v := range rep.Violations {
		if v.Kind == bindingKindUndeclaredMetric && v.Ref == "ifInErrrorss" && v.Group == "interface_health" && v.Rule == "InterfaceErrorsHigh" {
			found = true
			if v.Note == "" {
				t.Fatalf("违规必须带处置提示（登记流程或改规则）")
			}
		}
	}
	if !found {
		t.Fatalf("违规未精确显形到组/规则/指标: %+v", rep.Violations)
	}
	// 合法样本必须全过（同口径零误拦——record 产出 device:if_errors:rate5m 被同文件引用）
	legal := ValidateAlertRuleBindings(legalRulesYAML, src)
	if !legal.Pass {
		t.Fatalf("合法样本被误拦（零误拦口径破坏）: %+v", legal.Violations)
	}
	if legal.RulesScanned != 5 {
		t.Fatalf("合法样本应扫 5 条规则，实得 %d", legal.RulesScanned)
	}
}

// TestBindingValidatorInterceptsUndeclaredLabel 验收 14.1.5.2（固定回归用例）：
// 契约外标签引用必须拦截；合法模板引用（$labels.device_id/ifName）不拦；$externalLabels 不算序列标签。
func TestBindingValidatorInterceptsUndeclaredLabel(t *testing.T) {
	db := goldenDB(t)
	src := testSources(t, db)
	rep := ValidateAlertRuleBindings(undeclaredLabelRulesYAML, src)
	if rep.Pass {
		t.Fatalf("契约外标签引用必须拦截（回归用例二失效——校验逻辑被回退？）")
	}
	found := false
	for _, v := range rep.Violations {
		if v.Kind == bindingKindUndeclaredLabel && v.Ref == "rack" && v.Where == `expr 选择器 {ifInErrors}` {
			found = true
		}
	}
	if !found {
		t.Fatalf("违规未精确显形到标签 rack: %+v", rep.Violations)
	}
	legal := ValidateAlertRuleBindings(legalRulesYAML, src)
	for _, v := range legal.Violations {
		if v.Kind == bindingKindUndeclaredLabel {
			t.Fatalf("合法模板引用被误拦: %+v", v)
		}
	}
}

// TestBindingValidatorExternalRegistered 外部指标（字典登记出处）先登记后引用即通过；
// 引用外部指标的表达式内分组/匹配器标签校验降级跳过并注记（14.1.4 登记流程即出处审查）。
func TestBindingValidatorExternalRegistered(t *testing.T) {
	db := goldenDB(t)
	src := testSources(t, db)
	src.Metrics["node_load1"] = bindingSrcDict // 模拟登记层条目（登记链路归 subtask 三实测）
	rules := `groups:
  - name: external
    rules:
      - alert: NodeLoadHigh
        expr: sum by (cpu, device_id) (rate(node_load1{instance="x"}[5m])) > 1
        annotations:
          summary: "外部 exporter 负载 {{ $labels.cpu }}"
`
	rep := ValidateAlertRuleBindings(rules, src)
	if !rep.Pass {
		t.Fatalf("已登记外部指标引用不许拦（14.1.4 先登记后引用）: %+v", rep.Violations)
	}
	skipped := false
	for _, n := range rep.Notes {
		if strings.Contains(n, "未校验") {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("外部指标在场的分组标签跳过必须注记显形（不许静默）: %v", rep.Notes)
	}
	// 未登记的外部指标照拦
	unreg := ValidateAlertRuleBindings(`groups:
  - name: external
    rules:
      - alert: X
        expr: node_load999 > 1
`, src)
	if unreg.Pass {
		t.Fatalf("未登记外部指标必须拦截")
	}
}

// TestBindingValidatorParseAndScanFailClosed 结构解析失败/record 名非法必须拦截（不静默放行）。
func TestBindingValidatorParseAndScanFailClosed(t *testing.T) {
	db := goldenDB(t)
	src := testSources(t, db)
	rep := ValidateAlertRuleBindings("not_a_rules_file: true", src)
	if rep.Pass || len(rep.Violations) == 0 || rep.Violations[0].Kind != bindingKindParseFailed {
		t.Fatalf("结构解析失败必须显形: %+v", rep)
	}
	rep2 := ValidateAlertRuleBindings(`groups:
  - name: g
    rules:
      - record: "1bad name"
        expr: up == 0
`, src)
	if rep2.Pass {
		t.Fatalf("record 名非法必须拦截: %+v", rep2)
	}
}

// TestGenerateInterceptsAlertRuleBinding 全链验收 14.1.5.1：engine=vmalert 生成含未声明指标的
// 规则 → 422 拦截（code=alert_binding_violations）且**该生成物未落任何版本**。
func TestGenerateInterceptsAlertRuleBinding(t *testing.T) {
	db := vmalertBindingDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	instID := vmalertInstID()
	req := &Request{Engine: model.GenEngineVMAlert, TargetInstanceID: &instID, RulesYAML: undeclaredMetricRulesYAML}
	_, err := svc.Generate(req, repo.AuditActor{Name: "t"})
	if err == nil {
		t.Fatalf("含未声明指标的规则必须被生成链拦截")
	}
	ve, ok := err.(*ValidationError)
	if !ok || ve.Code != "alert_binding_violations" {
		t.Fatalf("拦截错误应为 alert_binding_violations: %v", err)
	}
	joined := strings.Join(ve.Details, "\n")
	if !strings.Contains(joined, "interface_health") || !strings.Contains(joined, "InterfaceErrorsHigh") || !strings.Contains(joined, "ifInErrrorss") {
		t.Fatalf("拦截原因必须精确到组/规则/指标: %v", ve.Details)
	}
	// 生成物未落任何版本
	tid, err := db.EnsureConfigTarget(&instID, "component_instance", "rules.yml", "yaml")
	if err != nil {
		t.Fatalf("目标解析: %v", err)
	}
	vers, err := db.ListConfigVersionsOfTarget(tid)
	if err != nil {
		t.Fatalf("版本清单: %v", err)
	}
	if len(vers) != 0 {
		t.Fatalf("拦截后必须零版本落库（14.1.5.1），实得 %d 条", len(vers))
	}
	// 同一内容 dry-run 同样拦截（不许以「可生成」假象放行预览）
	req.DryRun = true
	if _, err := svc.Generate(req, repo.AuditActor{Name: "t"}); err == nil {
		t.Fatalf("dry-run 也必须拦截绑定断链")
	}
}

// TestGenerateAcceptsLegalAlertRule 合法规则全链落版本：内容逐字保留、检查行在 artifact、
// 幂等（同内容回放同版本）。
func TestGenerateAcceptsLegalAlertRule(t *testing.T) {
	db := vmalertBindingDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	instID := vmalertInstID()
	req := &Request{Engine: model.GenEngineVMAlert, TargetInstanceID: &instID, RulesYAML: legalRulesYAML}
	res, err := svc.Generate(req, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("合法规则生成被误拦（14.1.5.3 零误拦破坏）: %v", err)
	}
	if res.Content != legalRulesYAML {
		t.Fatalf("产物必须=作者原文逐字（14.1.4 只拦截不代修）")
	}
	var vr struct {
		Checks []map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(res.Artifact, &vr); err != nil {
		t.Fatalf("validation_result 解析: %v", err)
	}
	bindingCheck := ""
	for _, c := range vr.Checks {
		if c["code"] == "alert_rule_binding" {
			bindingCheck = c["result"]
		}
	}
	if bindingCheck != "pass" {
		t.Fatalf("校验报告必须含 alert_rule_binding=pass 行（共用一份校验报告），实得 %q", bindingCheck)
	}
	// 幂等回放
	req2 := &Request{Engine: model.GenEngineVMAlert, TargetInstanceID: &instID, RulesYAML: legalRulesYAML}
	res2, err := svc.Generate(req2, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("幂等回放失败: %v", err)
	}
	if res2.Created || res2.Version.ID != res.Version.ID {
		t.Fatalf("同内容必须回放既有版本（%d vs %d）", res2.Version.ID, res.Version.ID)
	}
}

// TestGenerateAlertRuleInputGuards engine=vmalert 入参护栏：缺 rules_yaml / 带 device_ids /
// 载体实例不匹配 / 缺实例——全部 bad_request 或 target_required（防误用口径漂移）。
func TestGenerateAlertRuleInputGuards(t *testing.T) {
	db := vmalertBindingDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	instID := vmalertInstID()
	if _, err := svc.Generate(&Request{Engine: model.GenEngineVMAlert, TargetInstanceID: &instID}, repo.AuditActor{Name: "t"}); err == nil {
		t.Fatalf("缺 rules_yaml 必须拦截")
	}
	if _, err := svc.Generate(&Request{Engine: model.GenEngineVMAlert, TargetInstanceID: &instID,
		RulesYAML: legalRulesYAML, DeviceIDs: []int64{1}}, repo.AuditActor{Name: "t"}); err == nil {
		t.Fatalf("engine=vmalert 带 device_ids 必须拦截（不按设备装配）")
	}
	wrong := int64(1) // snmp-exporter 实例
	if _, err := svc.Generate(&Request{Engine: model.GenEngineVMAlert, TargetInstanceID: &wrong,
		RulesYAML: legalRulesYAML}, repo.AuditActor{Name: "t"}); err == nil {
		t.Fatalf("告警规则产物落非 vmalert 实例必须拦截")
	}
	if _, err := svc.Generate(&Request{Engine: model.GenEngineVMAlert, RulesYAML: legalRulesYAML}, repo.AuditActor{Name: "t"}); err == nil {
		t.Fatalf("缺 target_instance_id 必须拦截")
	}
}

// TestStoreDraftBindingGateHardRerun 存储硬闸无放行口：绕过 Generate 链直接调 storeDraft，
// 绑定断链内容同样被拒且零版本行（双保险第二闸的自证）。
func TestStoreDraftBindingGateHardRerun(t *testing.T) {
	db := vmalertBindingDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	instID := vmalertInstID()
	tid, err := db.EnsureConfigTarget(&instID, "component_instance", "rules.yml", "yaml")
	if err != nil {
		t.Fatalf("目标解析: %v", err)
	}
	target, err := db.GetConfigTarget(tid)
	if err != nil {
		t.Fatalf("目标读取: %v", err)
	}
	wrapped, _ := json.Marshal(map[string]any{"checks": []map[string]string{}})
	_, _, err = svc.storeDraft(&Request{Engine: model.GenEngineVMAlert, RulesYAML: undeclaredLabelRulesYAML},
		target, nil, undeclaredLabelRulesYAML, wrapped, repo.AuditActor{Name: "t"})
	if err == nil {
		t.Fatalf("存储硬闸必须无条件复跑绑定校验（无放行口）")
	}
	ve, ok := err.(*ValidationError)
	if !ok || ve.Code != "alert_binding_violations" {
		t.Fatalf("硬闸错误类型不符: %v", err)
	}
	vers, _ := db.ListConfigVersionsOfTarget(tid)
	if len(vers) != 0 {
		t.Fatalf("硬闸拦截后必须零版本落库，实得 %d", len(vers))
	}
}

// TestParseVMAlertRulesStructure 结构闸负向样本（缺 groups/缺 expr/alert+record 互斥/expr 非字符串）。
func TestParseVMAlertRulesStructure(t *testing.T) {
	for name, bad := range map[string]string{
		"missing_groups":    "foo: bar\n",
		"missing_name":      "groups:\n  - rules:\n      - alert: X\n        expr: up == 0\n",
		"missing_expr":      "groups:\n  - name: g\n    rules:\n      - alert: X\n",
		"both_alert_record": "groups:\n  - name: g\n    rules:\n      - alert: X\n        record: y\n        expr: up == 0\n",
		"expr_not_string":   "groups:\n  - name: g\n    rules:\n      - alert: X\n        expr: 42\n",
		"empty_rules":       "groups:\n  - name: g\n    rules: []\n",
	} {
		if err := parseVMAlertRules(bad); err == nil {
			t.Fatalf("%s: 结构缺陷必须拦截（版本禁落库）", name)
		} else if !strings.Contains(fmt.Sprint(err), "") {
			t.Fatal(err)
		}
	}
	for name, good := range map[string]string{
		"alert_rule":  "groups:\n  - name: g\n    rules:\n      - alert: X\n        expr: up == 0\n",
		"record_rule": "groups:\n  - name: g\n    rules:\n      - record: a:b\n        expr: sum(up)\n",
	} {
		if err := parseVMAlertRules(good); err != nil {
			t.Fatalf("%s: 合法结构被误拦: %v", name, err)
		}
	}
}

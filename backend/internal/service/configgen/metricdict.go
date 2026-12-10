// metricdict.go —— 指标字典登记服务（round12 手册 14.1.4：平台外指标「先登记、后引用」的唯一合法路径）。
// 红线落码：登记=出处审查动作——source_component 与 description 必填承载来源；同键异内容拒绝
// （字典登记不许无声覆盖，变更走变更流程留痕）；同键同内容幂等返回既有条目；校验器绝不自动补登记。
package configgen

import (
	"fmt"

	"mibui-fusion/backend/internal/repo"
)

// MetricDictTypes 字典登记层 type 枚举（SPEC 6.2.5 四值；DDL TEXT 不限、登记层封顶）。
var MetricDictTypes = map[string]bool{
	"gauge": true, "counter": true, "enum": true, "discrete-count": true,
}

// MetricRegistration 登记入参（POST /api/metric-dictionary）。
type MetricRegistration struct {
	MetricKey       string  `json:"metric_key"`
	Name            string  `json:"name"`
	SourceOID       *string `json:"source_oid"`
	Type            string  `json:"type"`
	Unit            string  `json:"unit"`
	WrapBits        *int    `json:"wrap_bits"`
	CollectTier     *string `json:"collect_tier"`
	SourceComponent string  `json:"source_component"`
	Description     string  `json:"description"`
}

// ValidateMetricRegistration 登记校验（6.2.5 字典字段一次落全 + 14.1.4 出处纪律）。
func ValidateMetricRegistration(in *MetricRegistration) error {
	if !metricNameRe.MatchString(in.MetricKey) {
		return &ValidationError{Code: "bad_request", Message: fmt.Sprintf("metric_key %q 非法（须为合法指标名 [a-zA-Z_:][a-zA-Z0-9_:]*）", in.MetricKey)}
	}
	if !MetricDictTypes[in.Type] {
		return &ValidationError{Code: "bad_request", Message: "type 必须为 6.2.5 四值之一：gauge|counter|enum|discrete-count（缺 type 不许上图、不许进判定模板）"}
	}
	if in.Unit == "" {
		return &ValidationError{Code: "bad_request", Message: "unit 必填（量纲缺省用「—」照 SPEC 6.2.5 示例格式）"}
	}
	if in.Type == "counter" && (in.WrapBits == nil || (*in.WrapBits != 32 && *in.WrapBits != 64)) {
		return &ValidationError{Code: "bad_request", Message: "counter 型必须登记回绕位数 wrap_bits∈{32,64}（6.2.5；回绕按位数模补偿，缺失=禁上图）"}
	}
	if in.WrapBits != nil && (*in.WrapBits != 32 && *in.WrapBits != 64) {
		return &ValidationError{Code: "bad_request", Message: "wrap_bits 只许 32|64（sysUpTime gauge-with-wrap 例外先例；超界走变更流程）"}
	}
	if in.SourceComponent == "" {
		return &ValidationError{Code: "bad_request", Message: "source_component 必填（指标来源组件——外部指标建议 external:<exporter 标识>；无来源的登记不予受理）"}
	}
	if in.Description == "" {
		return &ValidationError{Code: "bad_request", Message: "description 必填（出处纪律：来源与核实方式必须留痕——谁核的、依据什么，如 exporter /metrics 原文或厂商文档）"}
	}
	return nil
}

// RegisterMetric 登记（幂等同内容；同键异内容拒绝——不许无声覆盖）。
// 返回（条目, 是否新登记）；登记动作的审计由 repo.RegisterMetricDictionary 同事务承载。
func (s *Service) RegisterMetric(in *MetricRegistration, actor repo.AuditActor) (*repo.MetricDictEntry, bool, error) {
	if err := ValidateMetricRegistration(in); err != nil {
		return nil, false, err
	}
	existing, err := s.DB.GetMetricDictionaryByKey(in.MetricKey)
	if err != nil {
		return nil, false, err
	}
	if existing != nil {
		candidate := toEntry(in)
		if repo.MetricDictEntryChanged(existing, candidate) {
			return nil, false, &ValidationError{Code: "metric_registered_conflict",
				Message: fmt.Sprintf("指标 %s 已登记且内容与本次不同——字典登记不许无声覆盖（出处纪律）；口径变更走变更流程留痕后修订", in.MetricKey),
				Details: []string{fmt.Sprintf("既有: type=%s unit=%s source=%s", existing.Type, existing.Unit, existing.SourceComponent),
					fmt.Sprintf("本次: type=%s unit=%s source=%s", in.Type, in.Unit, in.SourceComponent)}}
		}
		return existing, false, nil
	}
	e := toEntry(in)
	id, _, err := s.DB.RegisterMetricDictionary(e, actor)
	if err != nil {
		return nil, false, err
	}
	e.ID = id
	return e, true, nil
}

func toEntry(in *MetricRegistration) *repo.MetricDictEntry {
	var descr *string
	if in.Description != "" {
		descr = &in.Description
	}
	name := in.MetricKey
	if in.Name != "" {
		name = in.Name
	}
	return &repo.MetricDictEntry{
		MetricKey: in.MetricKey, Name: name, SourceOID: in.SourceOID, Type: in.Type,
		Unit: in.Unit, WrapBits: in.WrapBits, CollectTier: in.CollectTier,
		SourceComponent: in.SourceComponent, Description: descr,
	}
}

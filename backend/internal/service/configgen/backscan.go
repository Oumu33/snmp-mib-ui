// backscan.go —— 存量告警规则绑定回扫（round12 手册 14.1.2 第 3 项）：本校验上线时对已落库的全部
// config_versions 中 vmalert 产物做全量回扫，断链清单显形成台账行（本报告 + 审计留痕），逐条处置
// （修订规则重走生成，或确认废弃留痕——处置勾销与台账呈现面随 ConfigGenPage 批次，未清零前本报告
// stock_cleared=false 即「存量断链未清」口径）。范围=vmalert 组件实例载体的全部版本（不论 origin/status
// ——不许新校验只管新产物、存量问题静默放行）。校验口径与生成链拦截器同一实现、同一事实源快照
// （以扫描时点为准）——口径一致性由共用 ValidateAlertRuleBindings 保证。
package configgen

import (
	"encoding/json"
	"fmt"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// AlertBindingScanItem 单版本回扫结果（台账行）。
type AlertBindingScanItem struct {
	VersionID  int64                   `json:"version_id"`
	TargetID   int64                   `json:"target_id"`
	VersionNo  int64                   `json:"version_no"`
	Origin     string                  `json:"origin"`
	Status     string                  `json:"status"`
	FilePath   string                  `json:"file_path"`
	Pass       bool                    `json:"pass"`
	ParseError string                  `json:"parse_error,omitempty"` // 非空=结构解析失败（历史产物不可回读——同样算断链未清）
	Violations []AlertBindingViolation `json:"violations"`
}

// AlertBindingScanReport 回扫报告（台账本体；处置进度按 items 逐条对账）。
type AlertBindingScanReport struct {
	ScannedAt           int64                  `json:"scanned_at"`
	Targets             int                    `json:"targets"`
	Versions            int                    `json:"versions"`
	PassVersions        int                    `json:"pass_versions"`
	ViolationVersions   int                    `json:"violation_versions"`
	UnparseableVersions int                    `json:"unparseable_versions"`
	TotalViolations     int                    `json:"total_violations"`
	StockCleared        bool                   `json:"stock_cleared"` // false=存量断链未清（14.1.3 如实标注口径）
	SourceCounts        map[string]int         `json:"source_counts"` // 事实源规模（字典条数/登记表指标数/契约标签数）
	Items               []AlertBindingScanItem `json:"items"`
	Notes               []string               `json:"notes"`
}

// BackscanAlertRuleBindings 存量回扫主入口：全量 vmalert 规则版本 × 当前事实源 → 报告 + 审计留痕
// （台账动作必须可追溯：谁在何时扫出多少断链——13.2 审计纪律）。
func (s *Service) BackscanAlertRuleBindings(actor repo.AuditActor) (*AlertBindingScanReport, error) {
	refs, err := s.DB.ListAlertRuleVersionRefs()
	if err != nil {
		return nil, err
	}
	src, err := s.AlertBindingSources()
	if err != nil {
		return nil, err
	}
	rep := &AlertBindingScanReport{
		ScannedAt: time.Now().UTC().UnixMilli(),
		Items:     []AlertBindingScanItem{},
		Notes:     append([]string{}, src.Notes...),
		SourceCounts: map[string]int{
			"metric_dictionary": 0, "mibsem_registry": len(src.Metrics), "label_contract": len(src.Labels),
		},
	}
	targets := map[int64]bool{}
	for _, r := range refs {
		targets[r.TargetID] = true
		item := AlertBindingScanItem{VersionID: r.VersionID, TargetID: r.TargetID, VersionNo: r.VersionNo,
			Origin: r.Origin, Status: r.Status, FilePath: r.FilePath, Violations: []AlertBindingViolation{}}
		v, err := s.DB.GetConfigVersion(r.VersionID)
		if err != nil {
			return nil, fmt.Errorf("回读版本 %d: %w", r.VersionID, err)
		}
		binding := ValidateAlertRuleBindings(v.Content, src)
		item.Pass = binding.Pass
		item.Violations = binding.Violations
		for _, vio := range binding.Violations {
			if vio.Kind == bindingKindParseFailed {
				item.ParseError = vio.Note
				break
			}
		}
		rep.Versions++
		if item.ParseError != "" {
			rep.UnparseableVersions++
		} else if item.Pass {
			rep.PassVersions++
		} else {
			rep.ViolationVersions++
		}
		for _, vio := range item.Violations {
			if vio.Kind != bindingKindParseFailed { // 结构解析失败单独计（UnparseableVersions），不计入断链引用数
				rep.TotalViolations++
			}
		}
		rep.Items = append(rep.Items, item)
	}
	rep.Targets = len(targets)
	dictRows, err := s.DB.ListMetricDictionary()
	if err != nil {
		return nil, err
	}
	rep.SourceCounts["metric_dictionary"] = len(dictRows)
	// 存量断链是否清零：断链版本与不可解析版本都为零才算清（空库=无存量=清，注记显形扫描范围）
	rep.StockCleared = rep.ViolationVersions == 0 && rep.UnparseableVersions == 0
	if rep.Versions == 0 {
		rep.Notes = append(rep.Notes, "扫描范围为零：库中尚无 vmalert 组件实例载体的规则版本（无存量可回扫——如实呈现，不冒充已扫描）")
	}
	if !rep.StockCleared {
		rep.Notes = append(rep.Notes, "存量断链未清（14.1.3）：断链/不可解析版本逐条处置（修订重走生成或确认废弃留痕）后方可转清；处置勾销台账呈现随 ConfigGenPage 批次")
	}
	if err := s.recordScan(rep, actor); err != nil {
		return nil, err
	}
	return rep, nil
}

// recordScan 回扫动作审计留痕（台账留痕：范围+结论+断链数；detail 承载逐版本结论摘要）。
func (s *Service) recordScan(rep *AlertBindingScanReport, actor repo.AuditActor) error {
	summary := make([]map[string]any, 0, len(rep.Items))
	for _, it := range rep.Items {
		summary = append(summary, map[string]any{
			"version_id": it.VersionID, "version_no": it.VersionNo, "status": it.Status,
			"pass": it.Pass, "violations": len(it.Violations), "parse_error": it.ParseError != "",
		})
	}
	detail, _ := json.Marshal(map[string]any{
		"scanned_at": rep.ScannedAt, "targets": rep.Targets, "versions": rep.Versions,
		"violation_versions": rep.ViolationVersions, "unparseable_versions": rep.UnparseableVersions,
		"total_violations": rep.TotalViolations, "stock_cleared": rep.StockCleared,
		"source_counts": rep.SourceCounts, "items": summary,
		"note": "存量告警规则绑定回扫（round12 14.1.2 第 3 项）——断链清单逐条处置，未清零前状态标注「存量断链未清」",
	})
	return s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionAlertBindingScan,
		TargetType: model.AuditTargetPlatform, TargetID: "config_versions", Detail: detail,
	})
}

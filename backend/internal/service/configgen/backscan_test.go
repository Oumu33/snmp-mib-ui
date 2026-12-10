// backscan_test.go —— 存量告警规则绑定回扫单测（round12 手册 14.1.2 第 3 项 / 验收 14.1.5.4）：
// 范围=vmalert 实例载体全部版本（不论 origin/status）；断链版本计数与逐条明细同口径可对账；
// 断链未清零前 stock_cleared=false；审计留痕在案；空库如实呈现「扫描范围为零」。
package configgen

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// seedRuleVersion 直接落一条 vmalert 规则版本（回扫范围行——绕过 Generate 直插，覆盖存量任意 origin/status）。
func seedRuleVersion(t *testing.T, db *repo.DB, targetID int64, content, status string) int64 {
	t.Helper()
	sum := sha256.Sum256([]byte(content + "|" + status))
	hash := hex.EncodeToString(sum[:])
	var maxNo int64
	if err := db.QueryRow(`SELECT COALESCE(MAX(version_no),0) FROM config_versions WHERE target_id=?`, targetID).Scan(&maxNo); err != nil {
		t.Fatalf("版本号探测: %v", err)
	}
	var id int64
	if err := db.QueryRow(`INSERT INTO config_versions(target_id,version_no,origin,content,content_hash,
	    validation_result,validated_at,status,created_at)
	    VALUES(?,?,?,?,?,NULL,NULL,?,strftime('%s','now')*1000) RETURNING id`,
		targetID, maxNo+1, "generated", content, hash, status).Scan(&id); err != nil {
		t.Fatalf("种子规则版本: %v", err)
	}
	return id
}

func vmalertRuleTarget(t *testing.T, db *repo.DB) int64 {
	t.Helper()
	instID := vmalertInstID()
	tid, err := db.EnsureConfigTarget(&instID, "component_instance", "rules.yml", "yaml")
	if err != nil {
		t.Fatalf("目标解析: %v", err)
	}
	return tid
}

// TestBackscanCountsMatchManualSpotCheck 验收 14.1.5.4：回扫台账条数与同口径人工对账一致——
// 2 合法 + 1 未声明指标 + 1 契约外标签 + 1 结构不可解析，逐条计数与明细显形。
func TestBackscanCountsMatchManualSpotCheck(t *testing.T) {
	db := vmalertBindingDB(t)
	tid := vmalertRuleTarget(t, db)
	seedRuleVersion(t, db, tid, legalRulesYAML, "generated")
	seedRuleVersion(t, db, tid, legalRulesYAML, "active")
	seedRuleVersion(t, db, tid, undeclaredMetricRulesYAML, "generated")
	seedRuleVersion(t, db, tid, undeclaredLabelRulesYAML, "verify_failed")
	seedRuleVersion(t, db, tid, "not_a_rules_file: true", "generated")

	svc := New(db, model.BaselineExporterVersion, nil)
	rep, err := svc.BackscanAlertRuleBindings(repo.AuditActor{Name: "scanner"})
	if err != nil {
		t.Fatalf("回扫: %v", err)
	}
	if rep.Versions != 5 || rep.PassVersions != 2 || rep.ViolationVersions != 2 || rep.UnparseableVersions != 1 {
		t.Fatalf("台账计数与人工口径不符: versions=%d pass=%d violation=%d unparseable=%d",
			rep.Versions, rep.PassVersions, rep.ViolationVersions, rep.UnparseableVersions)
	}
	if rep.TotalViolations != 2 {
		t.Fatalf("断链明细总数应 2（未声明指标+契约外标签各一），实得 %d", rep.TotalViolations)
	}
	if rep.StockCleared {
		t.Fatalf("断链未清零时 stock_cleared 必须为 false（存量断链未清口径）")
	}
	clearedNote := false
	for _, n := range rep.Notes {
		if strings.Contains(n, "存量断链未清") {
			clearedNote = true
		}
	}
	if !clearedNote {
		t.Fatalf("断链未清必须注记显形: %v", rep.Notes)
	}
	// 逐条明细可对账：断链版本须能定位到规则与引用
	foundMetric, foundLabel := false, false
	for _, it := range rep.Items {
		for _, v := range it.Violations {
			if v.Kind == bindingKindUndeclaredMetric && v.Ref == "ifInErrrorss" {
				foundMetric = true
			}
			if v.Kind == bindingKindUndeclaredLabel && v.Ref == "rack" {
				foundLabel = true
			}
		}
	}
	if !foundMetric || !foundLabel {
		t.Fatalf("断链明细未逐条显形（metric=%v label=%v）", foundMetric, foundLabel)
	}
}

// TestBackscanClearedAndEmpty 扫描范围为零（空库）如实呈现不冒充已扫描；全合法库存 stock_cleared=true。
func TestBackscanClearedAndEmpty(t *testing.T) {
	db := vmalertBindingDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	empty, err := svc.BackscanAlertRuleBindings(repo.AuditActor{Name: "scanner"})
	if err != nil {
		t.Fatalf("空库回扫: %v", err)
	}
	if empty.Versions != 0 || !empty.StockCleared {
		t.Fatalf("空库应 versions=0 且 stock_cleared=true: %+v", empty)
	}
	zeroNote := false
	for _, n := range empty.Notes {
		if strings.Contains(n, "扫描范围为零") {
			zeroNote = true
		}
	}
	if !zeroNote {
		t.Fatalf("空库必须注记「扫描范围为零」: %v", empty.Notes)
	}
	// 全合法存量 → 清零态
	tid := vmalertRuleTarget(t, db)
	seedRuleVersion(t, db, tid, legalRulesYAML, "active")
	clean, err := svc.BackscanAlertRuleBindings(repo.AuditActor{Name: "scanner"})
	if err != nil {
		t.Fatalf("合法存量回扫: %v", err)
	}
	if clean.Versions != 1 || !clean.StockCleared || clean.PassVersions != 1 {
		t.Fatalf("全合法存量应 versions=1 pass=1 cleared=true: %+v", clean)
	}
}

// TestBackscanAuditTrail 回扫动作审计留痕（谁/何时/范围/结论——台账动作可追溯）。
func TestBackscanAuditTrail(t *testing.T) {
	db := vmalertBindingDB(t)
	tid := vmalertRuleTarget(t, db)
	seedRuleVersion(t, db, tid, undeclaredMetricRulesYAML, "generated")
	svc := New(db, model.BaselineExporterVersion, nil)
	rep, err := svc.BackscanAlertRuleBindings(repo.AuditActor{Name: "scanner"})
	if err != nil {
		t.Fatalf("回扫: %v", err)
	}
	rows, err := db.Query(`SELECT actor_name,action,detail FROM audit_log WHERE action=? ORDER BY id DESC LIMIT 1`,
		model.AuditActionAlertBindingScan)
	if err != nil {
		t.Fatalf("审计查询: %v", err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var actorName, action, detail string
		if err := rows.Scan(&actorName, &action, &detail); err != nil {
			t.Fatalf("审计行读取: %v", err)
		}
		if actorName == "scanner" && strings.Contains(detail, "violation_versions") && strings.Contains(detail, `"pass":false`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("回扫必须留审计痕（actor/范围/断链计数在案）")
	}
	// 二次回扫：追加留痕（审计只增不改）
	before := countAudit(t, db, model.AuditActionAlertBindingScan)
	if _, err := svc.BackscanAlertRuleBindings(repo.AuditActor{Name: "scanner2"}); err != nil {
		t.Fatalf("二次回扫: %v", err)
	}
	if after := countAudit(t, db, model.AuditActionAlertBindingScan); after != before+1 {
		t.Fatalf("二次回扫应追加审计行 %d→%d", before, after)
	}
	_ = rep
}

func countAudit(t *testing.T, db *repo.DB, action string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=?`, action).Scan(&n); err != nil {
		t.Fatalf("审计计数: %v", err)
	}
	return n
}

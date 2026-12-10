// metricdict_test.go —— 指标字典登记路径单测（round12 手册 14.1.4）：
// 验收口径=先登记后引用闭环——登记完成前绑定校验拦截、登记后自然通过；同键异内容拒绝（不许无声
// 覆盖）；同键同内容幂等；登记校验逐项（type 四值/counter 回绕位数/来源字段必填/指标名合法性）。
package configgen

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func extReg(key string) *MetricRegistration {
	return &MetricRegistration{MetricKey: key, Type: "gauge", Unit: "ratio",
		SourceComponent: "external:node_exporter",
		Description:     "来源=node_exporter v1.8 /metrics 原文核对；用途=监控主机自身负载面告警（14.1.4 外部指标登记样例）"}
}

func intPtr(v int) *int { return &v }

// TestMetricRegistrationValidation 登记校验逐项（6.2.5 字典字段 + 14.1.4 出处纪律）。
func TestMetricRegistrationValidation(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	actor := repo.AuditActor{Name: "registrar"}
	bad := []*MetricRegistration{
		{MetricKey: "1bad", Type: "gauge", Unit: "1", SourceComponent: "external:x", Description: "y"},
		{MetricKey: "ok_name", Type: "histogram", Unit: "1", SourceComponent: "external:x", Description: "y"},
		{MetricKey: "ok_name", Type: "gauge", Unit: "", SourceComponent: "external:x", Description: "y"},
		{MetricKey: "ok_name", Type: "counter", Unit: "bytes", SourceComponent: "external:x", Description: "y"},
		{MetricKey: "ok_name", Type: "counter", Unit: "bytes", WrapBits: intPtr(33), SourceComponent: "external:x", Description: "y"},
		{MetricKey: "ok_name", Type: "gauge", Unit: "1", SourceComponent: "", Description: "y"},
		{MetricKey: "ok_name", Type: "gauge", Unit: "1", SourceComponent: "external:x", Description: ""},
	}
	for i, in := range bad {
		if _, _, err := svc.RegisterMetric(in, actor); err == nil {
			t.Fatalf("第 %d 个非法登记必须拒绝: %+v", i, in)
		}
	}
	// counter 合法（带 32/64 回绕位数）
	if _, _, err := svc.RegisterMetric(&MetricRegistration{MetricKey: "ext_octets_total", Type: "counter",
		Unit: "octets", WrapBits: intPtr(64), SourceComponent: "external:x", Description: "y"}, actor); err != nil {
		t.Fatalf("合法 counter 登记被误拒: %v", err)
	}
}

// TestRegisterThenReference 先登记后引用闭环（14.1.4）：登记前规则引用拦截（未声明）、
// 登记后同一事实源重建自然通过；拦截原因明确指向登记流程。
func TestRegisterThenReference(t *testing.T) {
	db := vmalertBindingDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	actor := repo.AuditActor{Name: "registrar"}
	rules := `groups:
  - name: external
    rules:
      - alert: HostLoadHigh
        expr: node_load1{device_id="1"} > 4
        annotations:
          summary: "监控主机负载过高"
`
	// 登记前：拦截且提示走登记流程
	src, err := svc.AlertBindingSources()
	if err != nil {
		t.Fatalf("事实源: %v", err)
	}
	if rep := ValidateAlertRuleBindings(rules, src); rep.Pass {
		t.Fatalf("未登记外部指标必须拦截（先登记后引用）")
	} else {
		ve := bindingViolationError(rep)
		if !strings.Contains(ve.Message, "指标字典登记") && !strings.Contains(ve.Details[0], "指标字典登记") {
			t.Fatalf("拦截提示必须指向登记流程: %v", ve.Details)
		}
	}
	// 登记（admin 出处审查）
	entry, created, err := svc.RegisterMetric(extReg("node_load1"), actor)
	if err != nil || !created {
		t.Fatalf("首次登记必须新建: %v created=%v", err, created)
	}
	if entry.ID == 0 {
		t.Fatalf("登记条目必须有 ID")
	}
	// 登记后：事实源重建，引用自然通过（14.1.4「校验自然通过」口径）
	src2, err := svc.AlertBindingSources()
	if err != nil {
		t.Fatalf("事实源重建: %v", err)
	}
	if rep := ValidateAlertRuleBindings(rules, src2); !rep.Pass {
		t.Fatalf("登记后引用必须通过: %+v", rep.Violations)
	}
	// 字典清单可见（台账面）
	rows, err := db.ListMetricDictionary()
	if err != nil {
		t.Fatalf("字典清单: %v", err)
	}
	found := false
	for _, r := range rows {
		if r.MetricKey == "node_load1" && r.SourceComponent == "external:node_exporter" {
			found = true
		}
	}
	if !found {
		t.Fatalf("登记条目必须在字典清单可见（含来源）")
	}
}

// TestRegisterIdempotentAndConflict 同键同内容幂等（created=false 同 ID）；同键异内容拒绝（不许无声覆盖）。
func TestRegisterIdempotentAndConflict(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	actor := repo.AuditActor{Name: "registrar"}
	first, created, err := svc.RegisterMetric(extReg("node_load1"), actor)
	if err != nil || !created {
		t.Fatalf("首次登记: %v created=%v", err, created)
	}
	again, created2, err := svc.RegisterMetric(extReg("node_load1"), actor)
	if err != nil {
		t.Fatalf("幂等登记被拒: %v", err)
	}
	if created2 || again.ID != first.ID {
		t.Fatalf("同内容登记必须幂等回放既有条目（created=%v id %d vs %d）", created2, again.ID, first.ID)
	}
	conflict := extReg("node_load1")
	conflict.Type = "counter"
	conflict.WrapBits = intPtr(64)
	if _, _, err := svc.RegisterMetric(conflict, actor); err == nil {
		t.Fatalf("同键异内容必须拒绝（不许无声覆盖）")
	} else if ve, ok := err.(*ValidationError); !ok || ve.Code != "metric_registered_conflict" {
		t.Fatalf("冲突错误类型不符: %v", err)
	}
}

// TestRegistrationAuditTrail 登记动作审计留痕（谁登记、登记了什么——出处审查可追溯）。
func TestRegistrationAuditTrail(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	if _, _, err := svc.RegisterMetric(extReg("node_load1"), repo.AuditActor{Name: "registrar"}); err != nil {
		t.Fatalf("登记: %v", err)
	}
	rows, err := db.Query(`SELECT actor_name,action,target_id,detail FROM audit_log WHERE action=?`,
		model.AuditActionMetricRegister)
	if err != nil {
		t.Fatalf("审计查询: %v", err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var actorName, action, targetID, detail string
		if err := rows.Scan(&actorName, &action, &targetID, &detail); err != nil {
			t.Fatalf("审计行读取: %v", err)
		}
		if actorName == "registrar" && targetID == "node_load1" && strings.Contains(detail, "node_load1") {
			found = true
		}
	}
	if !found {
		t.Fatalf("登记必须留审计痕（actor/条目/动作在案）")
	}
}

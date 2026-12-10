// deployplan_test.go —— A3 点亮单测：deploy_plan_templates 登记 CRUD（B23 版本单调/软删/审计留痕）+
// 登记闸（JSON 形/action 六值白名单）+ 变量账 job_template 联动（scope=target 软引用实查打通）。
// 计划生成/骨架展开禁实现（014.1）——不在单测内验证展开行为，归 WP-02/WP-04。
package repo

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestDeployPlanTemplateCRUD(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	dpt, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "site-boiler",
		Description: strPtr("B23 素材登记；变量集挂变量账")}, actor)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if dpt.Version != 1 || dpt.Enabled != 0 {
		t.Fatalf("首版字段不符: %+v", dpt)
	}
	// 同名再建：版本单调递增
	dpt2, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "site-boiler"}, actor)
	if err != nil {
		t.Fatalf("create v2: %v", err)
	}
	if dpt2.Version != 2 {
		t.Fatalf("版本应单调递增 2，got %d", dpt2.Version)
	}
	// 改版=新版本行，旧行保留；enabled 缺省承旧值（防静默归零——与姊妹表差异点如实注记于 repo 层）
	// 版本序：账面同名已有 v2（dpt2），对 v1 改版 → 新行 v3（版本单调递增取 max+1）
	upd, err := db.UpdateDeployPlanTemplate(dpt.ID, DptWriteParams{Description: strPtr("改版只动描述")}, actor)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.ID == dpt.ID || upd.Version != 3 || upd.Enabled != 0 {
		t.Fatalf("改版应落新行 v3 且 enabled 承旧值，got id=%d v%d enabled=%d", upd.ID, upd.Version, upd.Enabled)
	}
	// 显式翻位生效
	upd2, err := db.UpdateDeployPlanTemplate(upd.ID, DptWriteParams{Enabled: intPtr(1)}, actor)
	if err != nil {
		t.Fatalf("update enable: %v", err)
	}
	if upd2.Enabled != 1 {
		t.Fatal("enabled 显式翻位应生效")
	}
	// 软删：清单不再出现，行仍在库；软删后 Get 回 nil
	if ok, err := db.DeleteDeployPlanTemplate(dpt.ID, actor); err != nil || !ok {
		t.Fatalf("delete: %v", err)
	}
	if g, _ := db.GetDeployPlanTemplate(dpt.ID); g != nil {
		t.Fatal("软删行 Get 应回 nil")
	}
	list, _ := db.ListDeployPlanTemplates("")
	if len(list) != 3 {
		t.Fatalf("软删后清单应余 3 行（v2/v3/v4 活跃，v1 已软删），got %d", len(list))
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM deploy_plan_templates WHERE id=?`, dpt.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("软删行应仍在库（登记账可回查）: %v", err)
	}
	// 审计留痕（target_type=job_template，§014.3 登记扩值位）
	auditActions(t, db, model.AuditTargetJobTemplate,
		[]string{model.AuditActionJobTemplateCreate, model.AuditActionJobTemplateUpdate, model.AuditActionJobTemplateDelete})
}

func TestDeployPlanTemplateManifestGate(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	// plan_skeleton 非 JSON 形 → 拒
	if _, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "bad-skeleton", PlanSkeleton: strPtr("{组件:1}")}, actor); err == nil {
		t.Fatal("plan_skeleton 非 JSON 应被拒")
	}
	// step_manifest 非 JSON 形 → 拒
	if _, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "bad-manifest", StepManifest: strPtr("systemctl restart x")}, actor); err == nil {
		t.Fatal("step_manifest 自由文本应被拒（禁自由 shell 文本——§13.4 同纪律）")
	}
	// action 越界 → 拒
	if _, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "bad-action", StepManifest: strPtr(
		`[{"step_id":"s1","action":"run_shell","argv":["reboot"]}]`)}, actor); err == nil || !strings.Contains(err.Error(), "六值") {
		t.Fatalf("action 越界应被拒（六值白名单），got %v", err)
	}
	// 合法：action 六值内 + JSON 数组形 → 过；骨架 JSON 形 → 过
	ok, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "legal-manifest",
		PlanSkeleton: strPtr(`{"components":[{"name":"categraf","version":"v3"}],"targets":["hosts.role=edge"]}`),
		StepManifest: strPtr(`[{"step_id":"s1","action":"write_file","path":"/opt/x.conf"},
		    {"step_id":"s2","action":"service_action","unit":"categraf.service","op":"restart"},
		    {"step_id":"s3","action":"sleep","seconds":30}]`)}, actor)
	if err != nil {
		t.Fatalf("合法登记应过闸: %v", err)
	}
	if ok.Version != 1 {
		t.Fatalf("合法登记版本应为 1，got %d", ok.Version)
	}
	// 合法：对象含 steps 数组形 → 过
	if _, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "legal-obj-manifest", StepManifest: strPtr(
		`{"steps":[{"step_id":"s1","action":"capture_hash","path":"/opt/x.conf"}]}`)}, actor); err != nil {
		t.Fatalf("steps 对象形应过闸: %v", err)
	}
	// 改版把合法编排改成越界 action → 拒（合并后仍过闸）
	if _, err := db.UpdateDeployPlanTemplate(ok.ID, DptWriteParams{StepManifest: strPtr(
		`[{"step_id":"s1","action":"free_shell"}]`)}, actor); err == nil || !strings.Contains(err.Error(), "六值") {
		t.Fatalf("改版引入越界 action 应被拒，got %v", err)
	}
}

func TestVariableJobTemplateLinkage(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	// 前置：deploy_plan_templates 空账时引用必拒（联动实查，非放水）
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeTarget, RefKind: strPtr("job_template"),
		RefID: int64Ptr(1), VarKey: "k"}, actor); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("空账引用应拒，got %v", err)
	}
	// 登记方案模板后：scope=target ref_kind=job_template 软引用打通（A3 变量账联动主链）
	dpt, err := db.CreateDeployPlanTemplate(DptWriteParams{Name: "edge-rollout"}, actor)
	if err != nil {
		t.Fatalf("create dpt: %v", err)
	}
	v, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeTarget, RefKind: strPtr("job_template"),
		RefID: int64Ptr(dpt.ID), VarKey: "channel", VarValue: strPtr("stable")}, actor)
	if err != nil {
		t.Fatalf("job_template 软引用登记应打通（A3）: %v", err)
	}
	if v.RefID != dpt.ID || v.Scope != model.TplScopeTarget {
		t.Fatalf("变量行不符: %+v", v)
	}
	// 同 scope/ref/ref_id 同键唯一仍生效
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeTarget, RefKind: strPtr("job_template"),
		RefID: int64Ptr(dpt.ID), VarKey: "channel"}, actor); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("job_template 作用域同键唯一应生效，got %v", err)
	}
	// 方案模板软删后：引用该行的新变量登记如实拒绝（软引用无 FK——写入侧实查显形）
	if ok, err := db.DeleteDeployPlanTemplate(dpt.ID, actor); err != nil || !ok {
		t.Fatalf("delete dpt: %v", err)
	}
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeTarget, RefKind: strPtr("job_template"),
		RefID: int64Ptr(dpt.ID), VarKey: "channel2"}, actor); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("软删后引用应如实拒绝，got %v", err)
	}
}

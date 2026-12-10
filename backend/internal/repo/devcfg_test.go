// devcfg_test.go —— T15 模板资产 CRUD 单测（kind 封顶/engine 单值/版本单调/is_secret 掩码/审计留痕/软引用校验）。
// 渲染禁令（014.2）不在单测内验证渲染行为——以全库 grep 无 text/template 调用路径为复查证据（T16 口径）。
package repo

import (
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func TestTemplateKindCapAndVersionMonotonic(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	tpl, err := db.CreateTemplate(TplWriteParams{Name: "snmp-onboard", Kind: model.TplKindSNMPEnable,
		Body: "snmp-server community {{ .community }}", Description: strPtr("A9/B33 开通模板素材登记")}, actor)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if tpl.Version != 1 || tpl.Enabled != 0 || tpl.Engine != model.TplEngineGoTextTemplate {
		t.Fatalf("首版字段不符: %+v", tpl)
	}
	// 同名再建：版本单调递增
	tpl2, err := db.CreateTemplate(TplWriteParams{Name: "snmp-onboard", Kind: model.TplKindSNMPEnable, Body: "v2 body"}, actor)
	if err != nil {
		t.Fatalf("create v2: %v", err)
	}
	if tpl2.Version != 2 {
		t.Fatalf("版本应单调递增 2，got %d", tpl2.Version)
	}
	// kind 越界（400 权威闸在 repo 层）
	if _, err := db.CreateTemplate(TplWriteParams{Name: "free-form", Kind: "whole_config", Body: "x"}, actor); err == nil {
		t.Fatal("kind 越界应被拒绝（014.2 五类封顶）")
	}
	// engine 越界
	if _, err := db.CreateTemplate(TplWriteParams{Name: "script-eng", Kind: model.TplKindNTP, Body: "x", Engine: "python"}, actor); err == nil {
		t.Fatal("engine 越界应被拒绝（一期只许 go_text_template）")
	}
	// 改版=新版本行，旧行保留
	upd, err := db.UpdateTemplate(tpl.ID, TplWriteParams{Body: "updated body", Enabled: intPtr(1)}, actor)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if upd.ID == tpl.ID || upd.Version != 3 {
		t.Fatalf("改版应落新版本行 v3，got id=%d v%d", upd.ID, upd.Version)
	}
	old, _ := db.GetTemplate(tpl.ID)
	if old == nil || old.Body != "snmp-server community {{ .community }}" {
		t.Fatal("旧版本行应保留可回查")
	}
	if upd.Enabled != 1 {
		t.Fatal("enabled 翻位应生效")
	}
	// 软删：清单不再出现，行仍在库
	if ok, err := db.DeleteTemplate(tpl.ID, actor); err != nil || !ok {
		t.Fatalf("delete: %v", err)
	}
	list, _ := db.ListTemplates("", "")
	if len(list) != 2 {
		t.Fatalf("软删后清单应余 2 行，got %d", len(list))
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM device_config_templates WHERE id=?`, tpl.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("软删行应仍在库（登记账可回查）: %v", err)
	}
	// 审计留痕
	auditActions(t, db, model.AuditTargetDeviceConfigTemplate,
		[]string{model.AuditActionTemplateCreate, model.AuditActionTemplateUpdate, model.AuditActionTemplateDelete})
}

func TestVariableScopeRefValidation(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	// scope 配对：global 不许带 ref_kind
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeGlobal, RefKind: strPtr("device"),
		RefID: int64Ptr(1), VarKey: "k"}, actor); err == nil {
		t.Fatal("global 带引用应被拒")
	}
	// device 作用域引用不存在设备
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeDevice, RefKind: strPtr("device"),
		RefID: int64Ptr(999), VarKey: "k"}, actor); err == nil {
		t.Fatal("引用不存在设备应被拒（422 invalid_reference）")
	}
	// job_template 软引用：A3 点亮后实查 deploy_plan_templates 存在性——引用不存在行仍如实拒绝（422 invalid_reference）
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeTarget, RefKind: strPtr("job_template"),
		RefID: int64Ptr(999), VarKey: "k"}, actor); err == nil || !strings.Contains(err.Error(), "不存在") {
		t.Fatalf("job_template 引用不存在方案模板应如实拒绝，got %v", err)
	}
	// 凭据与明文互斥（凭据值禁入 var_value）
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeGlobal, VarKey: "ro",
		VarValue: strPtr("mibui-ro"), CredentialID: int64Ptr(1)}, actor); err == nil {
		t.Fatal("credential_id 与 var_value 互斥应被拒")
	}
	// 合法：global 变量 + is_secret 掩码
	v, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeGlobal, VarKey: "ntp_server",
		VarValue: strPtr("10.0.0.1")}, actor)
	if err != nil {
		t.Fatalf("create global var: %v", err)
	}
	sec, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeGlobal, VarKey: "snmp_write_view",
		VarValue: strPtr("super-secret-view"), IsSecret: intPtr(1)}, actor)
	if err != nil {
		t.Fatalf("create secret var: %v", err)
	}
	// 同键唯一
	if _, err := db.CreateVariable(VarWriteParams{Scope: model.TplScopeGlobal, VarKey: "ntp_server",
		VarValue: strPtr("x")}, actor); err == nil || !strings.Contains(err.Error(), "已存在") {
		t.Fatalf("同键唯一应被拒，got %v", err)
	}
	// 审计 detail：is_secret 值掩码、明文零命中
	var detail string
	if err := db.QueryRow(`SELECT detail FROM audit_log WHERE target_type='variable_set' AND action=? AND target_id=?`,
		model.AuditActionVariableCreate, sec.ID).Scan(&detail); err != nil {
		t.Fatalf("审计查询: %v", err)
	}
	if strings.Contains(detail, "super-secret-view") {
		t.Fatal("is_secret 键的明文禁入审计 detail（014.2 掩码纪律）")
	}
	if !strings.Contains(detail, "●●●●") {
		t.Fatal("is_secret 键审计应含掩码")
	}
	// 非 secret 变量明文可入审计（业务值非凭据）
	if err := db.QueryRow(`SELECT detail FROM audit_log WHERE target_type='variable_set' AND action=? AND target_id=?`,
		model.AuditActionVariableCreate, v.ID).Scan(&detail); err != nil {
		t.Fatalf("审计查询: %v", err)
	}
	if !strings.Contains(detail, "10.0.0.1") {
		t.Fatal("非 secret 业务变量审计应可查值")
	}
	auditActions(t, db, model.AuditTargetVariableSet,
		[]string{model.AuditActionVariableCreate})
}

func auditActions(t *testing.T, db *DB, targetType string, want []string) {
	t.Helper()
	rows, err := db.Query(`SELECT DISTINCT action FROM audit_log WHERE target_type=?`, targetType)
	if err != nil {
		t.Fatalf("audit query: %v", err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		got[a] = true
	}
	for _, w := range want {
		if !got[w] {
			t.Fatalf("target_type=%s 缺审计 action=%s（got %v）", targetType, w, got)
		}
	}
}

func strPtr(s string) *string { return &s }
func intPtr(i int) *int       { return &i }
func int64Ptr(i int64) *int64 { return &i }

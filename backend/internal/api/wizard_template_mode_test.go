package api

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
)

// H13 回归：模板模式（未绑主机）渲染——全部 25 组件在主机上下文为空时仍能渲染
// 非空内容并过格式回读（模板的 host0/nodes 缺省即平台默认值口径）。
func TestWizardTemplatesRenderWithoutHosts(t *testing.T) {
	want := []string{
		"alertmanager", "alloy", "blackbox-exporter", "categraf", "grafana", "ipmi-exporter",
		"loki", "promtail", "pyroscope", "redfish-exporter", "snmp-exporter",
		"syslog-ng", "telegraf", "telegraf-gnmi", "topology", "victoria-logs",
		"victoria-metrics", "vmagent", "vmalert", "vmauth", "vmbackup",
		"vmctl", "vminsert", "vmrestore", "vmselect", "vmstorage",
	}
	for _, key := range want {
		d, ok := wizardDescriptorOf(key)
		if !ok || d.Render == nil {
			t.Errorf("组件 %s 无模板渲染函数", key)
			continue
		}
		content := d.Render(wizardTplCtx{Key: key, DeployRoot: "/opt/mibui-testbed", Hosts: nil, PlanHash: "unbound"})
		if strings.TrimSpace(content) == "" {
			t.Errorf("组件 %s 未绑主机模板渲染为空", key)
			continue
		}
		if err := configgen.ValidateArtifactParse(d.Engine, content); err != nil {
			t.Errorf("组件 %s 未绑主机模板未过格式回读（engine=%s）: %v", key, d.Engine, err)
		}
		if strings.Contains(content, "cred://") {
			t.Errorf("组件 %s 未绑主机模板含 cred:// 引用", key)
		}
	}
}

// H13 回归：unbound 标记判定——只有 validation_result.artifact.unbound=true 才算
// 模板模式产物；普通 wizard_template（绑主机渲染）不算。
func TestVersionIsUnboundTemplate(t *testing.T) {
	mk := func(vr string) *model.ConfigVersion {
		return &model.ConfigVersion{ValidationResult: json.RawMessage(vr)}
	}
	if !versionIsUnboundTemplate(mk(`{"engine":"template_yaml","artifact":{"wizard_template":true,"unbound":true}}`)) {
		t.Error("unbound=true 应判定为模板模式产物")
	}
	if versionIsUnboundTemplate(mk(`{"engine":"template_yaml","artifact":{"wizard_template":true}}`)) {
		t.Error("绑主机模板版（无 unbound）不应判定为模板模式产物")
	}
	if versionIsUnboundTemplate(mk(``)) || versionIsUnboundTemplate(nil) {
		t.Error("空 validation_result / nil 版本不应判定为模板模式产物")
	}
}

// H13 回归：wizard_template 载体被 EnsureConfigTarget 接受且按 carrier+file 幂等，
// 与 deploy_plan 载体同名文件互不串扰。
func TestWizardTemplateCarrierAccepted(t *testing.T) {
	db, err := repo.Open(filepath.Join(t.TempDir(), "h13.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	defer db.Close()
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	id1, err := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierWizardTemplate, "vmagent.yml", "yaml")
	if err != nil {
		t.Fatalf("wizard_template 载体应被接受: %v", err)
	}
	id2, err := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierWizardTemplate, "vmagent.yml", "yaml")
	if err != nil || id2 != id1 {
		t.Fatalf("同载体同文件应幂等同 id: id1=%d id2=%d err=%v", id1, id2, err)
	}
	id3, err := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierDeployPlan, "vmagent.yml", "yaml")
	if err != nil {
		t.Fatalf("deploy_plan 载体回归: %v", err)
	}
	if id3 == id1 {
		t.Fatal("wizard_template 与 deploy_plan 载体同名文件不得共用同一目标行")
	}
}

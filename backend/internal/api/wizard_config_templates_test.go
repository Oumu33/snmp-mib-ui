package api

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/service/configgen"
)

// H9 回归：向导模板注册表必须覆盖 /api/components 全部 29 个组件（2026-11-27  夜莺
// nightingale 立项为第 29 个组件），且每份模板渲染后非空、能通过其登记引擎的格式级回读校验
// （与向导编辑链 validate 同一把尺）。
func TestWizardDescriptorsCoverAllComponents(t *testing.T) {
	want := []string{
		"alertmanager", "alloy", "blackbox-exporter", "categraf", "grafana", "ipmi-exporter",
		"loki", "nightingale", "node-exporter", "prometheus", "promtail", "pyroscope", "redfish-exporter", "snmp-exporter",
		"syslog-ng", "telegraf", "telegraf-gnmi", "topology", "victoria-logs",
		"victoria-metrics", "vmagent", "vmalert", "vmauth", "vmbackup",
		"vmctl", "vminsert", "vmrestore", "vmselect", "vmstorage",
	}
	ctx := wizardTplCtx{
		Key:        "x",
		DeployRoot: "/opt/mibui-testbed",
		Hosts: []wizardTplHost{
			{Name: "host-a", IP: "192.0.2.10"},
			{Name: "host-b", IP: "192.0.2.11"},
		},
		PlanHash: "testhash",
	}
	seenFiles := map[string]string{}
	for _, key := range want {
		d, ok := wizardDescriptorOf(key)
		if !ok {
			t.Errorf("组件 %s 无向导配置描述", key)
			continue
		}
		if d.Render == nil {
			t.Errorf("组件 %s 描述缺 Render", key)
			continue
		}
		if prev, dup := seenFiles[d.FileName]; dup {
			t.Errorf("文件名 %s 被 %s 与 %s 共用（deploy_plan 目标按文件名定位，须唯一）", d.FileName, prev, key)
		}
		seenFiles[d.FileName] = key
		c := ctx
		c.Key = key
		content := d.Render(c)
		if strings.TrimSpace(content) == "" {
			t.Errorf("组件 %s 模板渲染为空", key)
			continue
		}
		if err := configgen.ValidateArtifactParse(d.Engine, content); err != nil {
			t.Errorf("组件 %s 模板未过格式回读（engine=%s）: %v", key, d.Engine, err)
		}
		// 模板禁带凭据引用与真实凭据形态（口径：凭据走档案/生成链）。
		if strings.Contains(content, "cred://") {
			t.Errorf("组件 %s 模板含 cred:// 引用", key)
		}
	}
	if len(wizardConfigDescriptors) != len(want) {
		t.Errorf("模板注册表条数=%d，期望 %d（与组件清单同界）", len(wizardConfigDescriptors), len(want))
	}
}

// H9 回归：集群类模板须按所选主机展开节点表（计划级事实入内容，非写死单机）。
func TestWizardClusterTemplatesUseSelectedHosts(t *testing.T) {
	ctx := wizardTplCtx{
		Key: "vminsert", DeployRoot: "/opt/mibui-testbed",
		Hosts: []wizardTplHost{{Name: "a", IP: "192.0.2.10"}, {Name: "b", IP: "192.0.2.11"}, {Name: "c", IP: "192.0.2.12"}},
	}
	d, _ := wizardDescriptorOf("vminsert")
	got := d.Render(ctx)
	for _, ip := range []string{"192.0.2.10:8400", "192.0.2.11:8400", "192.0.2.12:8400"} {
		if !strings.Contains(got, ip) {
			t.Errorf("vminsert 模板未展开节点 %s:\n%s", ip, got)
		}
	}
	d2, _ := wizardDescriptorOf("topology")
	got2 := d2.Render(ctx)
	if !strings.Contains(got2, "192.0.2.11") || !strings.Contains(got2, "name: b") {
		t.Errorf("topology devices.yml 未按所选主机渲染:\n%s", got2)
	}
}

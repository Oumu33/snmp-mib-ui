package api

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/configgen"
)

// 第二包第 3 件：categraf 本体升格为可部署组件——向导配置步落主配置 config.toml（平台模板），
// 不再走 configgen 的 SNMP 插件产物；模板最小可跑形态与「不写死外部地址」口径钉死。
func TestCategrafWizardTemplate(t *testing.T) {
	if _, _, _, ok := wizardEngineOf("categraf"); ok {
		t.Fatal("categraf 向导配置步应走平台模板 config.toml，不再映射 configgen 引擎")
	}
	d, ok := wizardDescriptorOf("categraf")
	if !ok || d.Render == nil {
		t.Fatal("categraf 应有向导模板描述")
	}
	if d.FileName != "config.toml" || d.Engine != model.GenEngineTemplateTOML {
		t.Fatalf("categraf 模板应为 config.toml / template_toml，实得 %s / %s", d.FileName, d.Engine)
	}
	for _, hosts := range [][]wizardTplHost{nil, {{Name: "edge-1", IP: "192.0.2.21"}}} {
		content := d.Render(wizardTplCtx{Key: "categraf", DeployRoot: "/opt/mibui-testbed", Hosts: hosts, PlanHash: "t"})
		if err := configgen.ValidateArtifactParse(d.Engine, content); err != nil {
			t.Fatalf("categraf 模板未过 TOML 回读: %v\n%s", err, content)
		}
		for _, want := range []string{"[global]", "interval = 60", `providers = ["local"]`, "[http]", "enable = true", `address = ":20090"`, "[[writers]]"} {
			if !strings.Contains(content, want) {
				t.Errorf("categraf 模板缺 %q\n%s", want, content)
			}
		}
		// ibex / 心跳：不写死外部地址，保持关闭
		for _, banned := range []string{"17000", "n9e/heartbeat", "cred://"} {
			if strings.Contains(content, banned) {
				t.Errorf("categraf 模板不应含 %q\n%s", banned, content)
			}
		}
		if !strings.Contains(content, "[ibex]\nenable = false") || !strings.Contains(content, "[heartbeat]\nenable = false") {
			t.Errorf("ibex / heartbeat 段应关闭\n%s", content)
		}
	}
	got := d.Render(wizardTplCtx{Key: "categraf", DeployRoot: "/opt/x", Hosts: []wizardTplHost{{Name: "edge-1", IP: "192.0.2.21"}}})
	if !strings.Contains(got, `hostname = "edge-1"`) || !strings.Contains(got, "http://192.0.2.21:8428/api/v1/write") {
		t.Errorf("categraf 模板应按所选主机渲染 hostname 与写入地址\n%s", got)
	}
}

package api

import (
	"strings"
	"testing"
)

// H10 字段注册表全覆盖：每份 H9 模板渲染后提取字段，下一跳类必须命中且
// 目标三态正确；每个可编辑字段回写后重提取须得新值（双向同步机理）。
func TestWizardFieldsExtractAndApplyAllTemplates(t *testing.T) {
	ctx := wizardTplCtx{DeployRoot: "/opt/mibui-testbed", Hosts: []wizardTplHost{{Name: "h1", IP: "10.0.0.9"}}, PlanHash: "test"}
	inPlan := map[string]bool{"victoria-metrics": true, "vmstorage": true, "loki": true, "vmselect": true}
	for key, desc := range wizardConfigDescriptors {
		if desc.Render == nil {
			continue
		}
		ctx.Key = key
		content := desc.Render(ctx)
		fields := extractWizardFields(key, content, inPlan, map[string]bool{})
		byID := map[string]wizardFieldOut{}
		for _, f := range fields {
			byID[f.ID] = f
		}
		// 下一跳字段：模板里写了下一跳的组件必须提取到且值含目标地址。
		for _, def := range wizardFieldDefs[key] {
			if def.Kind != "nexthop" {
				continue
			}
			f, ok := byID[def.ID]
			if !ok {
				// vmagent 模板无 remote_write（正式产物才有）——唯一允许缺席。
				if key == "vmagent" && def.ID == "remote_write" {
					continue
				}
				t.Errorf("%s: nexthop field %s missing from template content", key, def.ID)
				continue
			}
			if f.Linkable && f.Value == "" {
				// 一键关联字段在模板里缺席时以空值出面（勾选对端后由关联通道
				// 写入，如 vmagent remote_write 段）——地址/三态/回写断言不适用。
				continue
			}
			if !strings.Contains(f.Value, "10.0.0.9") && !strings.Contains(f.Value, ":") {
				t.Errorf("%s: nexthop %s value %q lacks address", key, def.ID, f.Value)
			}
			if def.TargetKey != "" && inPlan[def.TargetKey] && f.TargetStatus != "in_plan" {
				t.Errorf("%s: nexthop %s target_status=%q want in_plan", key, def.ID, f.TargetStatus)
			}
		}
		// 可编辑字段回写往返。
		for _, f := range fields {
			if !f.Editable {
				continue
			}
			if f.Linkable && f.Value == "" {
				continue // 同上：空值关联字段走关联通道写入，不走字段回写
			}
			newVal := f.Value + "9"
			if isAllDigits(f.Value) {
				newVal = "12345"
			}
			next, ok := applyWizardField(key, content, f.ID, newVal)
			if !ok {
				t.Errorf("%s: apply field %s failed", key, f.ID)
				continue
			}
			refields := extractWizardFields(key, next, inPlan, map[string]bool{})
			found := false
			for _, rf := range refields {
				if rf.ID == f.ID {
					found = true
					if rf.Value != newVal {
						t.Errorf("%s: field %s roundtrip value=%q want %q", key, f.ID, rf.Value, newVal)
					}
				}
			}
			if !found {
				t.Errorf("%s: field %s vanished after apply", key, f.ID)
			}
		}
	}
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// 下一跳三态：不在本单且无实例 → missing；有实例 → existing。
func TestWizardFieldTargetStatus(t *testing.T) {
	ctx := wizardTplCtx{Key: "promtail", DeployRoot: "/opt/x", Hosts: []wizardTplHost{{Name: "h", IP: "10.0.0.1"}}}
	content := wizardConfigDescriptors["promtail"].Render(ctx)
	fs := extractWizardFields("promtail", content, map[string]bool{}, map[string]bool{})
	for _, f := range fs {
		if f.ID == "push_url" && f.TargetStatus != "missing" {
			t.Errorf("push_url status=%q want missing", f.TargetStatus)
		}
	}
	fs = extractWizardFields("promtail", content, map[string]bool{}, map[string]bool{"loki": true})
	for _, f := range fs {
		if f.ID == "push_url" && f.TargetStatus != "existing" {
			t.Errorf("push_url status=%q want existing", f.TargetStatus)
		}
	}
}

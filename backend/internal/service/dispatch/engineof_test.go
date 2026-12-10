package dispatch

import (
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// 真机实测锚点：生成链把 engine 落在 validation_result.artifact.engine（顶层无 engine 键），
// engineOf 须回落 artifact.engine，否则 vmagent/telegraf/vmalert 版本被误判 snmp_yml 拦死于回读解析。
func TestEngineOfFallsBackToArtifactEngine(t *testing.T) {
	vr, _ := json.Marshal(map[string]any{
		"checks": []any{},
		"artifact": map[string]any{
			"engine":  "vmagent",
			"modules": []any{},
		},
	})
	v := &model.ConfigVersion{ValidationResult: vr}
	if got := engineOf(v); got != "vmagent" {
		t.Fatalf("engineOf=%s want vmagent", got)
	}
	// 顶层 engine 优先（历史形态兼容）
	vr2, _ := json.Marshal(map[string]any{"engine": "snmp_yml"})
	if got := engineOf(&model.ConfigVersion{ValidationResult: vr2}); got != "snmp_yml" {
		t.Fatalf("engineOf=%s want snmp_yml", got)
	}
	// 双缺省 → snmp_yml
	if got := engineOf(&model.ConfigVersion{ValidationResult: nil}); got != "snmp_yml" {
		t.Fatalf("engineOf=%s want snmp_yml", got)
	}
}

//  试点锚点（v220 实证）：无生成祖先的 edited 草稿 validation_result 只有
// {"validate":{...,"engine":"template_yaml"}} 一段——编辑链 validate 已把引擎
// 修正落进 validate.engine，下发链须认这段，否则 vmauth.yml 被按 snmp_yml 误杀。
func TestEngineOfFallsBackToValidateEngine(t *testing.T) {
	vr, _ := json.Marshal(map[string]any{
		"validate": map[string]any{
			"version_id": 220, "engine": "template_yaml", "ok": true,
		},
	})
	v := &model.ConfigVersion{ValidationResult: vr}
	if got := engineOf(v); got != "template_yaml" {
		t.Fatalf("engineOf=%s want template_yaml", got)
	}
	// artifact.engine 优先于 validate.engine（生成祖先元数据更权威）
	vr2, _ := json.Marshal(map[string]any{
		"artifact": map[string]any{"engine": "template_toml"},
		"validate": map[string]any{"engine": "template_yaml"},
	})
	if got := engineOf(&model.ConfigVersion{ValidationResult: vr2}); got != "template_toml" {
		t.Fatalf("engineOf=%s want template_toml", got)
	}
}

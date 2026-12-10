package configgen

// 面一致性闸的引擎适用前提（2026-12-05 跟进修 8）：telegraf/categraf/vmalert 的
// ExtractContentFace 按设计返回空面，两闸（configedit validate ②、dispatch
// editFaceGate）若对空面照比承继元数据，edited 草稿必然全灭——实锤：telegraf
// 草稿 v283（内容与 base 仅差一行注释）派发被 edit_face_mismatch 拦下，报
// 「元数据 module if_mib 在内容中不存在」。EngineContentBearsFace 是两闸共用的
// 整闸适用判定（与 template_* 豁免同层），本文件锁其口径。
import (
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestEngineContentBearsFace(t *testing.T) {
	cases := []struct {
		engine string
		want   bool
	}{
		{model.GenEngineSnmpYml, true},   // auths/modules 键集真提取——面闸适用
		{model.GenEngineVMAgent, true},   // job 名编码 module 集真提取——面闸适用（auth 项另有豁免）
		{model.GenEngineTelegraf, false}, // ExtractContentFace 空面口径——整闸不适用
		{model.GenEngineCategraf, false}, // 同上
		{model.GenEngineVMAlert, false},  // 规则文件无面——整闸不适用
		{"unknown_engine", true},         // 未知引擎保守取适用（缺省拦，不放行；实际先在 ExtractContentFace 报错）
	}
	for _, c := range cases {
		if got := EngineContentBearsFace(c.engine); got != c.want {
			t.Errorf("EngineContentBearsFace(%q) = %v, want %v", c.engine, got, c.want)
		}
	}
}

func TestFaceMismatchesEmptyFaceCategoryError(t *testing.T) {
	// 类别错误实证：空面 vs 非空承继元数据必然报缺失——这正是两闸必须先过
	// EngineContentBearsFace 的原因；豁免形态（元数据置空）则零差异。
	empty := &ContentFace{}
	if got := FaceMismatches(empty, []string{"if_mib", "system_poll"}, nil); len(got) != 2 {
		t.Fatalf("空面 vs 元数据 modules 应逐项报缺失（类别错误实证），实得 %v", got)
	}
	if got := FaceMismatches(empty, nil, nil); len(got) != 0 {
		t.Fatalf("双空应对账零差异，实得 %v", got)
	}
}

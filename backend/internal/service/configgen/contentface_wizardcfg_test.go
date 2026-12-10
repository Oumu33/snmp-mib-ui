package configgen

// wizardcfg 线（2026-10-31）：面一致性 auth 项的引擎适用前提单测。
// 背景：vmagent/vmalert 产物内容结构上不承载 cred:// 引用（凭据在 exporter 侧 snmp.yml），
// 其产物元数据 Auths 仅为设备计划溯源——面闸若照比，edited 草稿必然假阳性 mismatch
// （E2E 实测踩中：vmagent prometheus.yml 草稿承继元数据 auth「cred_N」与零引用内容对不上）。
import (
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestEngineContentBearsAuths(t *testing.T) {
	cases := []struct {
		engine string
		want   bool
	}{
		{model.GenEngineSnmpYml, true},  // snmp.yml 内嵌 community（cred:// 引用）——auth 面适用
		{model.GenEngineTelegraf, true}, // telegraf.conf 内嵌 agents/community——auth 面适用
		{model.GenEngineCategraf, true}, // snmp.toml 内嵌 community——auth 面适用
		{model.GenEngineVMAgent, false}, // 抓取配置不含凭据——auth 面不适用（module 面照常）
		{model.GenEngineVMAlert, false}, // 规则原文不含凭据——auth 面不适用
		{"unknown_engine", true},        // 未知引擎保守取适用（缺省拦，不放行）
	}
	for _, c := range cases {
		if got := EngineContentBearsAuths(c.engine); got != c.want {
			t.Errorf("EngineContentBearsAuths(%q) = %v, want %v", c.engine, got, c.want)
		}
	}
}

func TestFaceMismatchesAuthExemptionShape(t *testing.T) {
	// 语义面核对：豁免由调用方置空 metaAuths 实现——FaceMismatches 对空元数据 auth 面
	// 与零引用内容应零差异（module 面不受影响）。
	face := &ContentFace{Modules: []string{"if_mib"}, Auths: nil}
	if got := FaceMismatches(face, []string{"if_mib"}, nil); len(got) != 0 {
		t.Errorf("空 auth 元数据 vs 零引用内容应零差异，实得 %v", got)
	}
	got := FaceMismatches(face, []string{"if_mib"}, []AuthFace{{Name: "cred_3"}})
	if len(got) != 1 {
		t.Fatalf("auth 面缺失应显形 1 条差异，实得 %v", got)
	}
}

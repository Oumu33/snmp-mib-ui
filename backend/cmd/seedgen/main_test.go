// main_test.go —— seedgen 生成器单元测试（ 第 29 组件线）：
// 夜莺扩展条目注册表口径（端口/探活/配置面/依赖注记）＋组件总数断言 29。
// 注意：完整再生成需源仓库（-src 扫描 config/ 目录），本座位无源仓库——再生成链的
// 目录扫描段不可执行，此处测注册表元数据与断言常量（生成器的定版面）。
package main

import (
	"strings"
	"testing"
)

// TestSeedComponentsTotalExpected29 组件总数断言 28→29（ 第 29 组件 nightingale 入册）。
func TestSeedComponentsTotalExpected29(t *testing.T) {
	if seedComponentsTotalExpected != 29 {
		t.Fatalf("组件总数断言应为 29（第 29 个组件 nightingale 入册后），实得 %d", seedComponentsTotalExpected)
	}
}

// TestNightingaleRegistryEntry 夜莺扩展条目定版面（端口/探活/配置面/依赖关系/通道形态）。
func TestNightingaleRegistryEntry(t *testing.T) {
	meta, ok := extensionRegistry["nightingale"]
	if !ok {
		t.Fatalf("extensionRegistry 未登记 nightingale（第 29 组件）")
	}
	if meta.DisplayName != "Nightingale" {
		t.Fatalf("display_name=%q", meta.DisplayName)
	}
	if meta.ImageRef != "flashcatcloud/nightingale" {
		t.Fatalf("官方镜像引用=%q（禁第三方镜像顶替）", meta.ImageRef)
	}
	if meta.Tier != "extension" || !meta.Optional {
		t.Fatalf("tier=%s optional=%v（扩展条目口径）", meta.Tier, meta.Optional)
	}
	// 端口：17000 http（官方 [HTTP] Port=17000）＋20090 tcp（官方 compose-bridge 实物）。
	if len(meta.StaticPorts) != 2 {
		t.Fatalf("端口登记数=%d（应 17000+20090 两条）", len(meta.StaticPorts))
	}
	if meta.StaticPorts[0].Port != 17000 || meta.StaticPorts[0].Protocol != "http" {
		t.Fatalf("17000 端口登记=%+v", meta.StaticPorts[0])
	}
	if meta.StaticPorts[1].Port != 20090 || meta.StaticPorts[1].Protocol != "tcp" {
		t.Fatalf("20090 端口登记=%+v", meta.StaticPorts[1])
	}
	// 探活：/metrics、verified=false（未实测不许涂绿——红线口径）。
	if meta.ProbeEndpoint != "/metrics" || meta.ProbeVerified {
		t.Fatalf("探活口径=%s verified=%v（未实测回填前必须 false）", meta.ProbeEndpoint, meta.ProbeVerified)
	}
	// 配置面：config.toml。
	if len(meta.StaticConfigFiles) != 1 || meta.StaticConfigFiles[0].Name != "config.toml" {
		t.Fatalf("配置面登记=%+v", meta.StaticConfigFiles)
	}
	// 依赖关系写明：MySQL＋Redis 成组一单部署（任务书口径——依赖关系必须写明在 depends_note）。
	if !strings.Contains(meta.DependsNote, "MySQL") || !strings.Contains(meta.DependsNote, "Redis") {
		t.Fatalf("depends_note 未写明 MySQL/Redis 依赖关系: %s", meta.DependsNote)
	}
	if !strings.Contains(meta.DependsNote, "成组一单部署") || !strings.Contains(meta.DependsNote, "整组回滚") {
		t.Fatalf("depends_note 未写明成组/回滚语义: %s", meta.DependsNote)
	}
}

// TestBuildExtensionComponentNightingale 生成器输出结构（与 components.yaml 落库条目同构）。
func TestBuildExtensionComponentNightingale(t *testing.T) {
	c := buildExtensionComponent("nightingale", extensionRegistry["nightingale"])
	if c.Key != "nightingale" || c.Origin != "platform_extension" {
		t.Fatalf("key=%s origin=%s", c.Key, c.Origin)
	}
	if c.Image == nil || c.Image.Ref != "flashcatcloud/nightingale" || !c.Image.DigestPend {
		t.Fatalf("镜像位=%+v（digest_pending 必须为 true——浮动 tag 不入版本库）", c.Image)
	}
	if c.DependsNote == "" {
		t.Fatalf("生成器须携带 DependsNote（MySQL/Redis 成组关系写明）")
	}
	if c.HealthProbe.Verified {
		t.Fatalf("探活 verified 必须为 false（未实测不涂绿）")
	}
	if c.Versions == nil || len(c.Versions) != 0 {
		t.Fatalf("扩展条目版本集初始为空（版本经台账合并），实得 %+v", c.Versions)
	}
	if len(c.ScanEvidence.PrimaryRefs) != 0 {
		t.Fatalf("scan_evidence 必须空集如实（不冒充扫描产物）")
	}
}

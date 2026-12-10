package deploy

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

//  隔离渲染：base>0 端口全偏移＋落位 slug；base=0 逐字存量口径。
func TestRenderIsolation(t *testing.T) {
	spec := model.ClusterSpec{Tier: "custom", Shards: 1, ReplicationFactor: 1, Nodes: []model.ClusterNodeSpec{
		{HostID: 1, Roles: []string{model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleStorage, model.ClusterRoleAuth}},
	}}
	hosts := []model.Host{{ID: 1, Name: "h1", MgmtIP: "10.0.0.1"}}

	f0 := RenderClusterFlags(spec, hosts, "/opt/mibui-testbed", 0)
	if !strings.Contains(f0["vminsert"], "-httpListenAddr=:8480") || !strings.Contains(f0["vmstorage"], ":8400") ||
		!strings.Contains(f0["vmstorage"], "data/vmstorage ") || !strings.Contains(f0["vmauth"], ":8427") ||
		!strings.Contains(f0["vmauth"], "etc/vmauth/vmauth.yml") {
		t.Fatalf("base0 应为存量口径: %v", f0)
	}
	f2 := RenderClusterFlags(spec, hosts, "/opt/mibui-testbed", 2)
	if !strings.Contains(f2["vminsert"], "-httpListenAddr=:8680") || !strings.Contains(f2["vminsert"], "10.0.0.1:8600") {
		t.Fatalf("vminsert base2 偏移不符: %s", f2["vminsert"])
	}
	if !strings.Contains(f2["vmselect"], "-httpListenAddr=:8681") || !strings.Contains(f2["vmselect"], "10.0.0.1:8601") {
		t.Fatalf("vmselect base2 偏移不符: %s", f2["vmselect"])
	}
	if !strings.Contains(f2["vmstorage"], "-httpListenAddr=:8682") || !strings.Contains(f2["vmstorage"], "-vminsertAddr=:8600") ||
		!strings.Contains(f2["vmstorage"], "data/vmstorage-g2 ") {
		t.Fatalf("vmstorage base2 偏移/slug 不符: %s", f2["vmstorage"])
	}
	if !strings.Contains(f2["vmauth"], "-httpListenAddr=:8627") || !strings.Contains(f2["vmauth"], "etc/vmauth-g2/vmauth.yml") {
		t.Fatalf("vmauth base2 偏移/slug 不符: %s", f2["vmauth"])
	}

	c1 := RenderVMAuthConfigSplit(spec, hosts, "w", "pw", "r", "pr", 1)
	if !strings.Contains(c1, "http://10.0.0.1:8580/") || !strings.Contains(c1, "http://10.0.0.1:8581/") ||
		strings.Contains(c1, ":8480") || strings.Contains(c1, ":8481") {
		t.Fatalf("vmauth 配置 base1 应全偏移: %s", c1)
	}
}

func TestSlug(t *testing.T) {
	if PlanSlug(nil, "vmstorage") != "vmstorage" {
		t.Fatal("nil plan 应原键")
	}
	p0 := &model.OrderTargetPlan{}
	if PlanSlug(p0, "vmstorage") != "vmstorage" {
		t.Fatal("base0 应原键")
	}
	p1 := &model.OrderTargetPlan{ClusterBase: 3}
	if PlanSlug(p1, "vmstorage") != "vmstorage-g3" || PlanSlug(p1, "vmagent") != "vmagent" {
		t.Fatalf("slug 口径不符: %s / %s", PlanSlug(p1, "vmstorage"), PlanSlug(p1, "vmagent"))
	}
}

// F-D4：compose 发布口须原样发布计划端口——建单时 applyClusterIsolation 已把
// 注册表端口偏移过一次（cluster_deploy.go），generateComposeFile 收到的是终值；
// 此处再调 ClusterPort 即双倍偏移（组 26 vmstorage 实锤：听 9682/9600/9601，
// 发布 10882/10800/10801，探针全拒）。测试必须用生产形态的计划（端口已偏移），
// 注册表端口原样入参的旧断言（e6c2f910）测的是现实中不存在的输入、拦不住双倍偏移。
func TestClusterComposePortOffset(t *testing.T) {
	mkPlan := func(base int, ports []model.PortEntry) *model.OrderTargetPlan {
		return &model.OrderTargetPlan{
			ClusterSpec: &model.ClusterSpec{},
			ClusterBase: base,
			Components: map[string]model.Component{
				"vmauth": {Key: "vmauth", ImageRef: "victoriametrics/vmauth", Ports: ports},
			},
		}
	}
	pin := model.OrderVersionPin{VersionID: 11, Version: "v1.0.0", ImageDigestOCI: testOCIDigest}
	// 组 26 同形态：vmauth base=11，建单后端口已是 9527——发布须原样 9527:9527，绝不许 10627。
	out, err := generateComposeFile(mkPlan(11, []model.PortEntry{{Port: 9527, Protocol: "http"}}), "vmauth", pin, "", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	if !strings.Contains(out, `- "9527:9527"`) {
		t.Fatalf("base11 应原样发布 9527:9527:\n%s", out)
	}
	if strings.Contains(out, "10627:10627") {
		t.Fatalf("base11 不许双倍偏移 10627:10627:\n%s", out)
	}
	// base=0 存量口径：注册表端口原样发布。
	out0, err := generateComposeFile(mkPlan(0, []model.PortEntry{{Port: 8427, Protocol: "http"}}), "vmauth", pin, "", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("base0 生成失败: %v", err)
	}
	if !strings.Contains(out0, `- "8427:8427"`) {
		t.Fatalf("base0 应原样 8427:8427:\n%s", out0)
	}
}

// TestClusterComposePortOffsetMultiPort 组 26 vmstorage 三端口同形态：
// 注册表 8400/8401/8482 经 base=12 隔离后为 9600/9601/9682，compose 须逐字发布
// 这三个值，任一端口出现 10800/10801/10882 即双倍偏移未修。
func TestClusterComposePortOffsetMultiPort(t *testing.T) {
	plan := &model.OrderTargetPlan{
		ClusterSpec: &model.ClusterSpec{},
		ClusterBase: 12,
		Components: map[string]model.Component{
			"vmstorage": {Key: "vmstorage", ImageRef: "victoriametrics/vmstorage",
				Ports: []model.PortEntry{{Port: 9600, Protocol: "http"}, {Port: 9601, Protocol: "http"}, {Port: 9682, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{VersionID: 11, Version: "v1.0.0", ImageDigestOCI: testOCIDigest}
	out, err := generateComposeFile(plan, "vmstorage", pin, "", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, want := range []string{`- "9600:9600"`, `- "9601:9601"`, `- "9682:9682"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("应发布 %s:\n%s", want, out)
		}
	}
	for _, bad := range []string{"10800:10800", "10801:10801", "10882:10882"} {
		if strings.Contains(out, bad) {
			t.Fatalf("不许双倍偏移 %s:\n%s", bad, out)
		}
	}
}

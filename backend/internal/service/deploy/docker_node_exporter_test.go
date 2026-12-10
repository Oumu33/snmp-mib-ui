package deploy

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// TestGenerateComposeNodeExporter node-exporter docker 通道：host 挂载
// （/proc /sys / 只读）进 compose volumes、容器参数走 /host/* 路径、
// 配置携行时挂载 web.yml 并追加 --web.config.file。
func TestGenerateComposeNodeExporter(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"node-exporter": {Key: "node-exporter", ImageRef: "prom/node-exporter",
				Ports: []model.PortEntry{{Port: 9100, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{VersionID: 999, Version: "v1.13.1", ImageDigestOCI: testOCIDigest}
	out, err := generateComposeFile(plan, "node-exporter", pin, "/opt/mibui-testbed/etc/node-exporter/web.yml", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, want := range []string{
		"image: prom/node-exporter@sha256:" + testOCIDigest,
		`"/proc:/host/proc:ro"`,
		`"/sys:/host/sys:ro"`,
		`"/:/rootfs:ro"`,
		`"/opt/mibui-testbed/etc/node-exporter/web.yml:/etc/node-exporter/web.yml:ro"`,
		"--path.procfs=/host/proc",
		"--web.config.file=/etc/node-exporter/web.yml",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("compose 缺 %q:\n%s", want, out)
		}
	}
}

// TestSystemdUnitNodeExporter node-exporter systemd 通道：ExecStart 用
// systemdArgs（宿主机原生 /proc /sys），不得带 docker 的 /host/* 路径；
// 配置旗标的容器路径改写为落盘主机路径。
func TestSystemdUnitNodeExporter(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{
		"node-exporter": {ConfigVersionID: 7, FilePath: "/opt/mibui-test/etc/node-exporter/web.yml"},
	}}
	r, ok := e.systemdUnitContent(plan, 3, "node-exporter")
	if !ok || r.Form != "direct" {
		t.Fatalf("node-exporter 应出 direct unit: ok=%v form=%q", ok, r.Form)
	}
	if !strings.Contains(r.Content, "--path.procfs=/proc") || strings.Contains(r.Content, "/host/proc") {
		t.Fatalf("systemd 参数应为宿主机原生路径:\n%s", r.Content)
	}
	if !strings.Contains(r.Content, "--web.config.file=/opt/mibui-test/etc/node-exporter/web.yml") {
		t.Fatalf("配置旗标应改写为主机落盘路径:\n%s", r.Content)
	}
	// 无配置时不加 --web.config.file（可空跑）
	plan2 := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{}}
	r2, ok := e.systemdUnitContent(plan2, 3, "node-exporter")
	if !ok || strings.Contains(r2.Content, "--web.config.file") {
		t.Fatalf("无配置时不应出现 web.config 旗标: ok=%v\n%s", ok, r2.Content)
	}
}

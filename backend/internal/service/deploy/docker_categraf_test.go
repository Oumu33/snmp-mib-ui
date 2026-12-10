package deploy

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// 第二包第 3 件：categraf docker 模板——配置挂 /etc/categraf/conf/config.toml；镜像 CMD
// 自带 entrypoint.sh（内置 -configs=/etc/categraf/conf），compose 禁写 command（写了会顶掉
// CMD、tini 把旗标当程序 exec，订单 97 实测）；无数据卷、不改运行身份；端口 20090 映射。
func TestGenerateComposeFileCategraf(t *testing.T) {
	plan := &model.OrderTargetPlan{
		Components: map[string]model.Component{
			"categraf": {Key: "categraf", ImageRef: "flashcatcloud/categraf",
				Ports: []model.PortEntry{{Port: 20090, Protocol: "http"}}},
		},
	}
	pin := model.OrderVersionPin{VersionID: 31, Version: "v0.5.19", ImageDigestOCI: testOCIDigest}
	out, err := generateComposeFile(plan, "categraf", pin, "/opt/mibui-testbed/etc/categraf/conf/config.toml", "abcdef123456", "/opt/mibui-testbed", 42, nil, "", "")
	if err != nil {
		t.Fatalf("生成失败: %v", err)
	}
	for _, want := range []string{
		"image: flashcatcloud/categraf@sha256:" + testOCIDigest,
		`- "20090:20090"`,
		`- "/opt/mibui-testbed/etc/categraf/conf/config.toml:/etc/categraf/conf/config.toml:ro"`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("compose 缺少 %q\n%s", want, out)
		}
	}
	if strings.Contains(out, "command:") {
		t.Fatalf("categraf compose 禁写 command（顶掉镜像 CMD /entrypoint.sh）\n%s", out)
	}
	if strings.Contains(out, "user:") || strings.Contains(out, "/data/categraf") {
		t.Fatalf("categraf 无持久化数据位，不应挂数据卷或改运行身份\n%s", out)
	}
	// 未锁定摘要照旧拒绝（摘要回填前不许下 docker 单）
	if _, err := generateComposeFile(plan, "categraf", model.OrderVersionPin{Version: "v0.5.19"}, "", "x", "/opt/mibui-testbed", 42, nil, "", ""); err == nil {
		t.Fatal("未锁定镜像摘要应拒")
	}
}

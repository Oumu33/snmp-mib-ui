// wizard_cluster_templates_test.go —— 整包第 2 件：集群 8 组件（victoria-logs、vmauth、vmbackup、vmctl、
// vminsert、vmrestore、vmselect、vmstorage）配置模板校验素材。钉死真部署会踩的点：
// 副本因子不超过节点数、多副本查询去重、vmauth 读写分流且逐台负载均衡、vmbackup 在线快照、
// vmrestore 停服提示、vmctl 子命令提示；0/1/3 台主机三种规模下全部过格式回读。
package api

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/service/configgen"
)

var clusterEight = []string{"victoria-logs", "vmauth", "vmbackup", "vmctl", "vminsert", "vmrestore", "vmselect", "vmstorage"}

func clusterCtx(key string, n int) wizardTplCtx {
	hosts := []wizardTplHost{}
	for i := 0; i < n; i++ {
		hosts = append(hosts, wizardTplHost{Name: "node" + string(rune('a'+i)), IP: "192.0.2." + string(rune('1'+i))})
	}
	return wizardTplCtx{Key: key, DeployRoot: "/opt/mibui-testbed", Hosts: hosts, PlanHash: "t"}
}

func renderKey(t *testing.T, key string, n int) string {
	t.Helper()
	d, ok := wizardDescriptorOf(key)
	if !ok || d.Render == nil {
		t.Fatalf("组件 %s 无模板", key)
	}
	return d.Render(clusterCtx(key, n))
}

func TestClusterEightTemplatesParseAtAllSizes(t *testing.T) {
	for _, key := range clusterEight {
		d, _ := wizardDescriptorOf(key)
		for _, n := range []int{0, 1, 3} {
			content := d.Render(clusterCtx(key, n))
			if err := configgen.ValidateArtifactParse(d.Engine, content); err != nil {
				t.Errorf("%s（%d 台）未过格式回读: %v\n%s", key, n, err, content)
			}
			if strings.Contains(content, "cred://") {
				t.Errorf("%s 模板不许带凭据引用", key)
			}
		}
	}
}

func TestVminsertReplicationFactorNotAboveNodes(t *testing.T) {
	if got := renderKey(t, "vminsert", 1); !strings.Contains(got, "-replicationFactor=1\n") {
		t.Errorf("单台主机副本因子应为 1:\n%s", got)
	}
	got := renderKey(t, "vminsert", 3)
	if !strings.Contains(got, "-replicationFactor=2\n") {
		t.Errorf("3 台主机副本因子应为 2:\n%s", got)
	}
	for _, addr := range []string{"192.0.2.1:8400", "192.0.2.2:8400", "192.0.2.3:8400"} {
		if !strings.Contains(got, addr) {
			t.Errorf("vminsert 应写入全部 vmstorage 节点 %s:\n%s", addr, got)
		}
	}
}

func TestVmselectDedupWithReplicas(t *testing.T) {
	if got := renderKey(t, "vmselect", 1); strings.Contains(got, "dedup.minScrapeInterval") {
		t.Errorf("单副本不需要去重旗标:\n%s", got)
	}
	if got := renderKey(t, "vmselect", 3); !strings.Contains(got, "-dedup.minScrapeInterval=1ms") {
		t.Errorf("多副本时 vmselect 必须去重:\n%s", got)
	}
}

func TestVmauthRoutesInsertAndSelect(t *testing.T) {
	got := renderKey(t, "vmauth", 3)
	//  定案：向导模板的 unauthorized_user 只给 /select（未认证只读）；
	// /insert 只出现在带凭据的 users 段，向导模板无凭据故不得出现 /insert 路由。
	for _, want := range []string{`"/select/.*"`, "http://192.0.2.3:8481/", "-auth.config="} {
		if !strings.Contains(got, want) {
			t.Errorf("vmauth 模板缺 %s:\n%s", want, got)
		}
	}
	if strings.Contains(got, `"/insert/.*"`) {
		t.Errorf("：未认证路由不得含 /insert（写入必须带凭据）:\n%s", got)
	}
	// H10 右侧面板的 url_prefix 字段取首个行内 url_prefix（兜底到 vmselect），须仍可提取
	if !strings.Contains(got, `url_prefix: "http://192.0.2.1:8481/"`) {
		t.Errorf("vmauth 兜底 url_prefix 行缺失（H10 字段提取依赖）:\n%s", got)
	}
}

func TestOneShotToolsCarryRunNotes(t *testing.T) {
	if got := renderKey(t, "vmbackup", 1); !strings.Contains(got, "-snapshot.createURL=") {
		t.Errorf("vmbackup 在线备份须带快照接口:\n%s", got)
	}
	if got := renderKey(t, "vmrestore", 1); !strings.Contains(got, "先停止") {
		t.Errorf("vmrestore 须注明执行前停服:\n%s", got)
	}
	if got := renderKey(t, "vmctl", 2); !strings.Contains(got, "vm-native") || !strings.Contains(got, "192.0.2.2:8428") {
		t.Errorf("vmctl 须注明子命令并以第二台为目标:\n%s", got)
	}
}

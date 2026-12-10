// cluster_test.go —— M-03 缺口批单测：集群档位校验/flags 渲染/集群级终判三条件合成
// （quorum 在线+分片覆盖+副本数达标；单节点未知整组非绿——任务书验收测试点 2/3）。
package deploy

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
)

func clusterSpecMixed(shards, rf int, hosts ...int64) model.ClusterSpec {
	spec := model.ClusterSpec{Tier: model.ClusterTierMixed, Shards: shards, ReplicationFactor: rf}
	for _, hid := range hosts {
		spec.Nodes = append(spec.Nodes, model.ClusterNodeSpec{
			HostID: hid, Roles: []string{model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleStorage},
		})
	}
	return spec
}

// TestRenderVMAuthConfigParses 方案 B vmauth.yml 渲染必须可被 YAML 解析且读写
// 分流齐全（订单 77 活体实证：users 列表项内 url_map 缩进错位致 vmauth 解析失败）。
func TestRenderVMAuthConfigParses(t *testing.T) {
	spec := clusterSpecMixed(2, 2, 11, 12)
	spec.Nodes[0].Roles = append(spec.Nodes[0].Roles, model.ClusterRoleAuth)
	out := RenderVMAuthConfig(spec, clusterHosts(spec), "mibui", "pw-test", 0)
	var parsed struct {
		UnauthorizedUser struct {
			URLMap []struct {
				SrcPaths  []string `yaml:"src_paths"`
				URLPrefix []string `yaml:"url_prefix"`
			} `yaml:"url_map"`
		} `yaml:"unauthorized_user"`
		Users []struct {
			Username string `yaml:"username"`
			Password string `yaml:"password"`
			URLMap   []struct {
				SrcPaths  []string `yaml:"src_paths"`
				URLPrefix []string `yaml:"url_prefix"`
			} `yaml:"url_map"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("vmauth.yml 渲染不可解析: %v\n%s", err, out)
	}
	if len(parsed.Users) != 1 || parsed.Users[0].Username != "mibui" || parsed.Users[0].Password != "pw-test" {
		t.Fatalf("users 段异常: %+v", parsed.Users)
	}
	if len(parsed.Users[0].URLMap) != 2 || len(parsed.Users[0].URLMap[0].URLPrefix) != 2 {
		t.Fatalf("users url_map 分流不全: %+v", parsed.Users[0].URLMap)
	}
	// ：unauthorized 只许 /select 一段（写入面不许未认证）。
	if len(parsed.UnauthorizedUser.URLMap) != 1 ||
		len(parsed.UnauthorizedUser.URLMap[0].SrcPaths) != 1 ||
		parsed.UnauthorizedUser.URLMap[0].SrcPaths[0] != "/select/.*" {
		t.Fatalf("unauthorized_user 必须只含 /select 段: %+v", parsed.UnauthorizedUser.URLMap)
	}
}

// TestRenderVMAuthConfigSplitParses 写/查分用户（ 硬化④）：写用户全图、
// 只读用户仅 /select、未认证仅 /select，三段均可 YAML 解析。
func TestRenderVMAuthConfigSplitParses(t *testing.T) {
	spec := clusterSpecMixed(2, 2, 11, 12)
	spec.Nodes[0].Roles = append(spec.Nodes[0].Roles, model.ClusterRoleAuth)
	out := RenderVMAuthConfigSplit(spec, clusterHosts(spec), "mibui", "pw-write", "mibui-ro", "pw-read", 0)
	var parsed struct {
		UnauthorizedUser struct {
			URLMap []struct {
				SrcPaths []string `yaml:"src_paths"`
			} `yaml:"url_map"`
		} `yaml:"unauthorized_user"`
		Users []struct {
			Username string `yaml:"username"`
			URLMap   []struct {
				SrcPaths []string `yaml:"src_paths"`
			} `yaml:"url_map"`
		} `yaml:"users"`
	}
	if err := yaml.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("split vmauth.yml 不可解析: %v\n%s", err, out)
	}
	if len(parsed.Users) != 2 || parsed.Users[0].Username != "mibui" || parsed.Users[1].Username != "mibui-ro" {
		t.Fatalf("split users 异常: %+v", parsed.Users)
	}
	if len(parsed.Users[0].URLMap) != 2 {
		t.Fatalf("写用户须全图（insert+select）: %+v", parsed.Users[0].URLMap)
	}
	if len(parsed.Users[1].URLMap) != 1 || parsed.Users[1].URLMap[0].SrcPaths[0] != "/select/.*" {
		t.Fatalf("只读用户须仅 /select: %+v", parsed.Users[1].URLMap)
	}
	if len(parsed.UnauthorizedUser.URLMap) != 1 {
		t.Fatalf("未认证须仅 /select: %+v", parsed.UnauthorizedUser.URLMap)
	}
}

func clusterHosts(spec model.ClusterSpec) []model.Host {
	hosts := []model.Host{}
	for i, n := range spec.Nodes {
		hosts = append(hosts, model.Host{ID: n.HostID, Name: fmt.Sprintf("vm-node-%d", n.HostID),
			MgmtIP: fmt.Sprintf("10.0.0.%d", i+1)})
	}
	return hosts
}

func TestClusterSpecValidate(t *testing.T) {
	good := clusterSpecMixed(2, 2, 1, 2)
	if err := good.Validate(); err != nil {
		t.Fatalf("合法 2 节点混布档位不应报错: %v", err)
	}
	cases := []struct {
		name string
		spec model.ClusterSpec
	}{
		{"分片数与 storage 节点数不一致", clusterSpecMixed(3, 2, 1, 2)},
		{"副本因子超分片数", clusterSpecMixed(2, 3, 1, 2)},
		{"缺 storage 角色", model.ClusterSpec{Tier: "mixed", Shards: 1, ReplicationFactor: 1, Nodes: []model.ClusterNodeSpec{
			{HostID: 1, Roles: []string{model.ClusterRoleInsert, model.ClusterRoleSelect}}}}},
		{"角色越界", model.ClusterSpec{Tier: "mixed", Shards: 1, ReplicationFactor: 1, Nodes: []model.ClusterNodeSpec{
			{HostID: 1, Roles: []string{"insert", "select", "storage", "worker"}}}}},
		{"host 重复", model.ClusterSpec{Tier: "mixed", Shards: 1, ReplicationFactor: 1, Nodes: []model.ClusterNodeSpec{
			{HostID: 1, Roles: []string{model.ClusterRoleInsert}}, {HostID: 1, Roles: []string{model.ClusterRoleSelect}}}}},
		{"档位越界", model.ClusterSpec{Tier: "unknown", Shards: 1, ReplicationFactor: 1, Nodes: []model.ClusterNodeSpec{
			{HostID: 1, Roles: []string{model.ClusterRoleInsert, model.ClusterRoleSelect, model.ClusterRoleStorage}}}}},
		{"节点空角色", model.ClusterSpec{Tier: "mixed", Shards: 1, ReplicationFactor: 1, Nodes: []model.ClusterNodeSpec{
			{HostID: 1, Roles: []string{}}}}},
	}
	for _, tc := range cases {
		if err := tc.spec.Validate(); err == nil {
			t.Fatalf("%s 应报错", tc.name)
		}
	}
	// 分层专职合法形态：insert×1/select×1/storage×2，shards=2 rf=1
	tiered := model.ClusterSpec{Tier: model.ClusterTierTiered, Shards: 2, ReplicationFactor: 1, Nodes: []model.ClusterNodeSpec{
		{HostID: 10, Roles: []string{model.ClusterRoleInsert}},
		{HostID: 11, Roles: []string{model.ClusterRoleSelect}},
		{HostID: 12, Roles: []string{model.ClusterRoleStorage}},
		{HostID: 13, Roles: []string{model.ClusterRoleStorage}},
	}}
	if err := tiered.Validate(); err != nil {
		t.Fatalf("分层专职合法形态不应报错: %v", err)
	}
}

func TestRenderClusterFlags(t *testing.T) {
	spec := clusterSpecMixed(3, 2, 1, 2, 3)
	flags := RenderClusterFlags(spec, clusterHosts(spec), "", 0)
	ins := flags["vminsert"]
	for _, want := range []string{"-httpListenAddr=:8480", "-replicationFactor=2",
		"-storageNode=10.0.0.1:8400,10.0.0.2:8400,10.0.0.3:8400"} {
		if !strings.Contains(ins, want) {
			t.Fatalf("vminsert 旗标缺 %q: %s", want, ins)
		}
	}
	sel := flags["vmselect"]
	if !strings.Contains(sel, "-storageNode=10.0.0.1:8401,10.0.0.2:8401,10.0.0.3:8401") || !strings.Contains(sel, "-httpListenAddr=:8481") {
		t.Fatalf("vmselect 旗标不对: %s", sel)
	}
	sto := flags["vmstorage"]
	for _, want := range []string{"-httpListenAddr=:8482", "-vminsertAddr=:8400", "-vmselectAddr=:8401",
		"-storageDataPath=/opt/mibui-testbed/data/vmstorage"} {
		if !strings.Contains(sto, want) {
			t.Fatalf("vmstorage 旗标缺 %q: %s", want, sto)
		}
	}
	// rf 随档位（副本因子在 vminsert 侧定——任务书①口径）
	spec2 := clusterSpecMixed(3, 3, 1, 2, 3)
	if f := RenderClusterFlags(spec2, clusterHosts(spec2), "", 0)["vminsert"]; !strings.Contains(f, "-replicationFactor=3") {
		t.Fatalf("rf=3 应渲染进 vminsert 旗标: %s", f)
	}
}

// fakeProber 按 URL 主机:端口回放指定三态（单测锚点；键形 "10.0.0.1:8482"）。
type fakeProber struct {
	byAddr map[string]string
}

func (f *fakeProber) Probe(_ context.Context, rawURL string) model.ClusterEndpointProbe {
	pr := model.ClusterEndpointProbe{URL: rawURL}
	state, ok := f.byAddr[hostPortOf(rawURL)]
	if !ok {
		state = model.ClusterProbeUp
	}
	pr.State = state
	return pr
}

func hostPortOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	return u.Host
}

func probeVerdict(t *testing.T, spec model.ClusterSpec, byAddr map[string]string) model.ClusterVerdict {
	t.Helper()
	return EvaluateClusterVerdict(spec, RunClusterProbes(context.Background(), spec, clusterHosts(spec), &fakeProber{byAddr: byAddr}, 0))
}

func TestEvaluateClusterVerdictGreen(t *testing.T) {
	spec := clusterSpecMixed(2, 2, 1, 2)
	v := probeVerdict(t, spec, nil) // 全部缺省 up
	if v.Overall != "green" {
		t.Fatalf("全绿形态应 green: %+v", v)
	}
	for _, key := range []string{model.ClusterCondQuorum, model.ClusterCondShardCover, model.ClusterCondReplicaOK} {
		if !v.Conditions[key].OK {
			t.Fatalf("条件 %s 应 OK: %+v", key, v.Conditions[key])
		}
	}
	if len(v.UnknownNodes) != 0 {
		t.Fatalf("无未知节点: %+v", v.UnknownNodes)
	}
}

// 任务书验收测试点 2：终判三条件合成——任一条件不成立即整组非绿且逐项命名。
func TestEvaluateClusterVerdictThreeConditions(t *testing.T) {
	// 形态一：停一台 storage（2 节点 rf=2 分片 2）——分片覆盖✗+副本✗、quorum✓（storage 1/2 仍过多数派 1）
	spec := clusterSpecMixed(2, 2, 1, 2)
	v := probeVerdict(t, spec, map[string]string{"10.0.0.2:8482": model.ClusterProbeDown})
	if v.Overall != "nongreen" {
		t.Fatalf("停一台 storage 应非绿: %+v", v)
	}
	if !v.Conditions[model.ClusterCondQuorum].OK {
		t.Fatalf("quorum 条件应仍 OK（storage 1/2 ≥ 多数派 1）")
	}
	if v.Conditions[model.ClusterCondShardCover].OK {
		t.Fatalf("分片覆盖应 ✗（1/2）")
	}
	if v.Conditions[model.ClusterCondReplicaOK].OK {
		t.Fatalf("副本达标应 ✗（在线 storage 1 < rf 2）")
	}
	if !strings.Contains(v.Note, "分片覆盖") || !strings.Contains(v.Note, "副本") {
		t.Fatalf("非绿原因应逐项命名: %s", v.Note)
	}
	// 形态二：rf=3 三节点停一台 storage——副本数单条件失败显形（在线 2 < rf 3）
	spec3 := clusterSpecMixed(3, 3, 1, 2, 3)
	v3 := probeVerdict(t, spec3, map[string]string{"10.0.0.1:8482": model.ClusterProbeDown})
	if v3.Overall != "nongreen" {
		t.Fatalf("rf=3 停一台 storage 应非绿")
	}
	if v3.Conditions[model.ClusterCondReplicaOK].OK {
		t.Fatalf("rf=3 在线 storage 2 < 3 副本条件应 ✗: %+v", v3.Conditions[model.ClusterCondReplicaOK])
	}
	// 形态三：insert 全下线（写路径零）——quorum 条件失败显形
	vI := probeVerdict(t, spec, map[string]string{
		"10.0.0.1:8480": model.ClusterProbeDown, "10.0.0.2:8480": model.ClusterProbeDown})
	if vI.Conditions[model.ClusterCondQuorum].OK {
		t.Fatalf("insert 0/2 quorum 应 ✗")
	}
}

// 任务书验收测试点 3：单节点状态未知整组非绿（未知不涂绿，且逐节点显形不冒充 down）。
func TestEvaluateClusterVerdictUnknownNotGreen(t *testing.T) {
	spec := clusterSpecMixed(2, 2, 1, 2)
	v := probeVerdict(t, spec, map[string]string{"10.0.0.2:8482": model.ClusterProbeUnknown})
	if v.Overall != "nongreen" {
		t.Fatalf("单节点状态未知应整组非绿: %+v", v)
	}
	if len(v.UnknownNodes) != 1 || v.UnknownNodes[0] != 2 {
		t.Fatalf("未知节点应显形 host_id=2: %+v", v.UnknownNodes)
	}
	if !strings.Contains(v.Note, "状态未知") {
		t.Fatalf("非绿注记应显形「状态未知」: %s", v.Note)
	}
	if v.Conditions[model.ClusterCondShardCover].OK {
		t.Fatalf("unknown 不计在线——分片覆盖应 ✗")
	}
}

// HTTPClusterProber 分类：200=up / 5xx=down / 拒连=down / 超时=unknown（不冒充 down）。
func TestHTTPClusterProberClassification(t *testing.T) {
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer ok.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer bad.Close()
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer hang.Close()
	hangAddr := hang.Listener.Addr().String()
	p := &HTTPClusterProber{Client: &http.Client{Timeout: 100 * time.Millisecond}}
	if st := p.Probe(context.Background(), ok.URL+"/health"); st.State != model.ClusterProbeUp || st.HTTPStatus != 200 {
		t.Fatalf("200 应 up: %+v", st)
	}
	if st := p.Probe(context.Background(), bad.URL+"/health"); st.State != model.ClusterProbeDown || st.HTTPStatus != 503 {
		t.Fatalf("503 应 down: %+v", st)
	}
	// 拒连：先取一个监听再关闭 → connect refused（主机可达服务不在=down）
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	closed := "http://" + l.Addr().String() + "/health"
	_ = l.Close()
	time.Sleep(50 * time.Millisecond)
	if st := p.Probe(context.Background(), closed); st.State != model.ClusterProbeDown {
		t.Fatalf("拒连应 down: %+v", st)
	}
	// 超时：unknown（状态未知不涂绿——不冒充 down）
	if st := p.Probe(context.Background(), "http://"+hangAddr+"/health"); st.State != model.ClusterProbeUnknown {
		t.Fatalf("超时应 unknown: %+v", st)
	}
}

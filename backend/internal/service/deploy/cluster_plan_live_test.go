// cluster_plan_live_test.go —— M-03 缺口批回归（活体  实抓缺陷钉死）：
// ① 规划器 flags 渲染必须携全部 storage 节点 IP（修正前把逐节点解析的单台 hosts 传给渲染器，
//
//	storageNode 列表塌缩为本机一项——活体订单 targets 账面与预置 flags 文件不一致实抓）；
//
// ② 健康探针 curl 非零退出（sshx ErrKindExit 包装，exit 7/28 + http_code 000）必须进 F1
//
//	重试窗（修正前落 fail_transport 立即判败，重试窗对准入集不可达——活体订单 2 实测暴露）。
package deploy

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

func clusterTestNow() int64 { return time.Now().UTC().UnixMilli() }

func clusterPlannerDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "cluster-plan.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	ts := clusterTestNow()
	for _, c := range []struct {
		id    int64
		key   string
		ports string
	}{
		{91, "vminsert", `[{"port":8480,"protocol":"http","exposure":"t"}]`},
		{92, "vmselect", `[{"port":8481,"protocol":"http","exposure":"t"}]`},
		{93, "vmstorage", `[{"port":8482,"protocol":"http","exposure":"t"}]`},
	} {
		if _, err := db.Exec(`INSERT INTO components(id,key,name,display_name,role,origin,optional,tier,category,
			digest_pending,data_mode_applies,health_probe,ports,depends_on,config_files,effect_mode,scan_evidence,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			c.id, c.key, c.key, c.key, "VictoriaMetrics 集群", "platform_extension", 1, "extension", "storage",
			0, 0, `{"type":"http_endpoint","endpoint":"/health","verified":false}`, c.ports, `[]`, `[]`, "pending_verify", `{"primary_compose_refs":[]}`, ts); err != nil {
			t.Fatalf("夹具组件: %v", err)
		}
	}
	for _, h := range []struct {
		id int64
		ip string
	}{{1, "192.0.2.120"}, {2, "192.0.2.143"}} {
		if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,agent_expected,status,created_at,updated_at)
			VALUES(?,?,?,22,'mibdeploy',0,'unknown',?,?)`, h.id, "vm-node", h.ip, ts, ts); err != nil {
			t.Fatalf("夹具主机: %v", err)
		}
	}
	return db
}

// 活体缺陷①回归：Plan 出的逐节点 flags 必须含全部 storage 节点 IP。
func TestClusterPlannerFlagsSpanAllStorageNodes(t *testing.T) {
	db := clusterPlannerDB(t)
	p := &ClusterPlanner{DB: db}
	specRaw := `{"tier":"mixed","shards":2,"replication_factor":2,"nodes":[
		{"host_id":1,"roles":["insert","select","storage"]},{"host_id":2,"roles":["insert","select","storage"]}]}`
	tpl := &model.DeployPlanTemplate{ID: 1, Name: "vm-cluster", Version: 1, ClusterSpec: &specRaw}
	plan, err := p.Plan(tpl, model.ExecModeDryRun, nil, nil, "/opt/mibui-testbed", 42, 0)
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	if len(plan.Nodes) != 2 {
		t.Fatalf("两节点应齐: %+v", plan.Nodes)
	}
	for _, n := range plan.Nodes {
		ins := n.Flags["vminsert"]
		if !strings.Contains(ins, "192.0.2.120:8400") || !strings.Contains(ins, "192.0.2.143:8400") {
			t.Fatalf("节点 %d vminsert flags 必须含全部 storage 节点: %s", n.NodeIndex, ins)
		}
		if !strings.Contains(ins, "-replicationFactor=2") {
			t.Fatalf("rf 应在 vminsert 侧渲染: %s", ins)
		}
		sel := n.Flags["vmselect"]
		if !strings.Contains(sel, "192.0.2.120:8401") || !strings.Contains(sel, "192.0.2.143:8401") {
			t.Fatalf("节点 %d vmselect flags 必须含全部 storage 节点: %s", n.NodeIndex, sel)
		}
	}
}

// probeRetryChannel curl 探针序列回放：前 failN 次返回 exit=7（sshx ErrKindExit 包装形态），
// 之后 200 成功——活体缺陷②回归锚点。
type probeRetryChannel struct {
	calls    int
	failN    int
	eventual bool
}

func (c *probeRetryChannel) Run(_ context.Context, cmd string, _ sshx.RunOpts) (*sshx.RunResult, error) {
	c.calls++
	if c.calls <= c.failN {
		res := &sshx.RunResult{ExitCode: 7, Stdout: "000"}
		return res, &sshx.Error{Kind: sshx.ErrKindExit, Detail: "远端退出码 7"}
	}
	return &sshx.RunResult{ExitCode: 0, Stdout: "200"}, nil
}
func (c *probeRetryChannel) Probe(context.Context) error                           { return nil }
func (c *probeRetryChannel) PutFile(context.Context, string, []byte, uint32) error { return nil }
func (c *probeRetryChannel) FetchFile(context.Context, string, int64) ([]byte, error) {
	return nil, nil
}
func (c *probeRetryChannel) RemoteHash(context.Context, string) (string, error) { return "", nil }
func (c *probeRetryChannel) Close() error                                       { return nil }

func TestHealthProbeRetriesCurlExitSeven(t *testing.T) {
	// 缩窗注入（先例：healthProbeRetryBudget 包级变量为单测缩窗而设）
	oldBudget, oldStart, oldMax := healthProbeRetryBudget, healthProbeRetryDelayStart, healthProbeRetryDelayMax
	healthProbeRetryBudget = 3 * time.Second
	healthProbeRetryDelayStart = 10 * time.Millisecond
	healthProbeRetryDelayMax = 20 * time.Millisecond
	t.Cleanup(func() {
		healthProbeRetryBudget, healthProbeRetryDelayStart, healthProbeRetryDelayMax = oldBudget, oldStart, oldMax
	})
	ch := &probeRetryChannel{failN: 2}
	raw, err := (&Engine{}).runCurlHealthProbe(context.Background(), ch, "/usr/bin/curl ...", "basis-test", "")
	if err != nil {
		t.Fatalf("exit 7 瞬时失败应进重试窗并最终通过: %v", err)
	}
	if !strings.Contains(string(raw), "重试窗内第 3 次尝试通过") {
		t.Fatalf("回执应显形重试通过: %s", raw)
	}
	// 预算耗尽形态：持续 exit 7 → 判败且证据=逐次尝试
	ch2 := &probeRetryChannel{failN: 999}
	_, err2 := (&Engine{}).runCurlHealthProbe(context.Background(), ch2, "/usr/bin/curl ...", "basis-test", "")
	if err2 == nil || !strings.Contains(err2.Error(), "预算") {
		t.Fatalf("预算耗尽应判败: %v", err2)
	}
	// 真链路故障（结果体不在场）不重试立即判败
	ch3 := &probeTransportFailChannel{}
	_, err3 := (&Engine{}).runCurlHealthProbe(context.Background(), ch3, "/usr/bin/curl ...", "basis-test", "")
	if err3 == nil || !strings.Contains(err3.Error(), "健康检查执行失败") {
		t.Fatalf("真链路故障应 fail_transport 立即判败: %v", err3)
	}
	if ch3.calls != 1 {
		t.Fatalf("链路故障不得重试: calls=%d", ch3.calls)
	}
}

// probeTransportFailChannel Run 恒返回链路故障（结果体 nil——SSH 断链形态）。
type probeTransportFailChannel struct{ calls int }

func (c *probeTransportFailChannel) Run(_ context.Context, _ string, _ sshx.RunOpts) (*sshx.RunResult, error) {
	c.calls++
	return nil, errors.New("ssh: connection lost")
}
func (c *probeTransportFailChannel) Probe(context.Context) error { return nil }
func (c *probeTransportFailChannel) PutFile(context.Context, string, []byte, uint32) error {
	return nil
}
func (c *probeTransportFailChannel) FetchFile(context.Context, string, int64) ([]byte, error) {
	return nil, nil
}
func (c *probeTransportFailChannel) RemoteHash(context.Context, string) (string, error) {
	return "", nil
}
func (c *probeTransportFailChannel) Close() error { return nil }

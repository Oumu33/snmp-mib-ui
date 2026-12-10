// engine_healthretry_test.go —— R-19c（lifecycle 缺口清单 A2）回归测试：health 步纳入
// retryBackoffs 三档退避。
//
// 缺口形态（前线三轮实证：fix-lifecycle-report.md §3 单 8/9/10 + 缺口清单 A2）：
// start 步 is-active 复核过 → health 步单发 curl 落在进程 fork→listen 窗口内 → exit 7
// （connection refused，未获 HTTP 判值）→ 单发即判败，health 步无重试（retryBackoffs
// 仅实装 stepArtifact）。同链路窗口外通过（O1/O6）=窗口竞态特征。
//
// 用例面：
//
//	① TestStepHealthCheckRetriesListenWindowExit7 —— exit 7 后续轮 200 → 步骤过、重试显形；
//	  未修复代码上单发即败（红）。
//	② TestStepHealthCheckRetriesTimeoutExit28 —— exit 28（超时未获判）同窗口类可重试。
//	③ TestStepHealthCheckExhaustsBackoffs —— 恒 exit 7 → 三档退避用尽判败（1+3 次探测），
//	  判败词面与 detail 如实带重试数与末轮现场。
//	④ TestStepHealthCheckNoRetryOnHTTPVerdict —— 已取得 HTTP 判值（-f 对 4xx/5xx 的 exit 22
//	  + 判码 503）不重试单发即判=真实应用态（修复不停在掩盖真实判败）。
//	⑤ TestStepHealthCheckChannelErrorRetryScopes —— 通道错误按 retryableChannel 同款口径：
//	  connect/timeout 类重试，auth 类单发即败。
//	⑥ TestHealthStepRecoversWithinRealBackoffs —— 引擎闭环（真退避 5s 档）：首探测落在
//	  listen 窗口（exit 7）、退避后进程监听就绪 → 订单首跑 succeeded（无 resume）；未修复
//	  代码上订单 failed/health_check_failed（红=缺口本形）。
//
// 单测退避用超短档（stash/restore 覆写 retryBackoffs，同 hostStartGap 夹具手法）；⑥ 用真档
// 验证真实数字链路。多主机错峰沿用既有夹具手法归零。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// r19cArtifactBytes 测试产物字节（fake 通道 RemoteHash 对账回值同源）。
const r19cArtifactBytes = "r19c-artifact-bytes"

// r19cArtifactSHA 测试产物 sha256。
var r19cArtifactSHA = func() string {
	sum := sha256.Sum256([]byte(r19cArtifactBytes))
	return hex.EncodeToString(sum[:])
}()

// healthSeqEntry 一次 curl 探测的脚本化回执（err 优先）。
type healthSeqEntry struct {
	exit int
	out  string
	err  error
}

// healthSeqChannel sshx.Channel 最小实现：curl 按次序回放 seq（越界重复末项）并计数；
// is-active 回 active（start 步复核口径）；其余命令回落 fakeChannel canned 预检回执。
type healthSeqChannel struct {
	fakeChannel
	mu  sync.Mutex
	seq []healthSeqEntry
	i   int
}

func (c *healthSeqChannel) Probe(ctx context.Context) error { return nil }

func (c *healthSeqChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	if strings.Contains(cmd, "is-active") {
		return &sshx.RunResult{ExitCode: 0, Stdout: "active"}, nil
	}
	if strings.HasPrefix(cmd, "/usr/bin/curl") {
		c.mu.Lock()
		e := c.seq[len(c.seq)-1]
		if c.i < len(c.seq) {
			e = c.seq[c.i]
		}
		c.i++
		c.mu.Unlock()
		if e.err != nil {
			return nil, e.err
		}
		return &sshx.RunResult{ExitCode: e.exit, Stdout: e.out}, nil
	}
	return c.fakeChannel.Run(ctx, cmd, opts)
}

func (c *healthSeqChannel) curlCalls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.i
}

func (c *healthSeqChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return r19cArtifactSHA, nil
}

// r19cShortBackoffs 单测超短退避档（stash/restore 覆写，同 hostStartGap 夹具手法）。
func r19cShortBackoffs(t *testing.T) {
	t.Helper()
	stash := retryBackoffs
	retryBackoffs = []time.Duration{5 * time.Millisecond, 5 * time.Millisecond, 5 * time.Millisecond}
	t.Cleanup(func() { retryBackoffs = stash })
}

// r19cHTTPPlan verified=true http_endpoint 组件的最小计划（单组件 c1，注册口 9116）。
func r19cHTTPPlan() (*model.OrderTargetPlan, *model.OrderStep) {
	verified := true
	comp := model.Component{
		Key: "c1", ID: 1,
		Ports:       []model.PortEntry{{Port: 9116, Protocol: "http", Exposure: "localhost", Note: "R-19c 测试组件登记口"}},
		HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: &verified, Endpoint: "/metrics"},
	}
	plan := &model.OrderTargetPlan{
		ExecMode:   model.ExecModeExec,
		Components: map[string]model.Component{"c1": comp},
	}
	step := &model.OrderStep{Seq: 4, ComponentKey: "c1", Stage: model.StageHealthCheck, Action: "health_probe"}
	return plan, step
}

// ① exit 7（listen 窗口症状）→ 退避重试后 200：步骤过、重试次数显形。
// ② exit 28（超时未获判）同窗口类可重试。
func TestStepHealthCheckRetriesTimeoutExit28(t *testing.T) {
	r19cShortBackoffs(t)
	e := &Engine{}
	ch := &healthSeqChannel{seq: []healthSeqEntry{
		{exit: 28, out: "000"},
		{exit: 0, out: "200"},
	}}
	plan, step := r19cHTTPPlan()
	if _, _, err := e.execStep(context.Background(), ch, nil, plan, nil, step); err != nil {
		t.Fatalf("exit 28 后续轮 200 应过: %v", err)
	}
	if ch.curlCalls() != 2 {
		t.Fatalf("curl 探测应恰 2 次: %d", ch.curlCalls())
	}
}

// ③ 恒 exit 7 → 三档退避用尽判败（1+3 次探测），判败词面/detail 如实带重试数与末轮现场。
// ④ 已取得 HTTP 判值（-f 对 4xx/5xx 的 exit 22 + 判码）不重试单发即判=真实应用态。
func TestStepHealthCheckNoRetryOnHTTPVerdict(t *testing.T) {
	r19cShortBackoffs(t)
	e := &Engine{}
	ch := &healthSeqChannel{seq: []healthSeqEntry{{exit: 22, out: "503"}}}
	plan, step := r19cHTTPPlan()
	_, _, err := e.execStep(context.Background(), ch, nil, plan, nil, step)
	if err == nil {
		t.Fatalf("HTTP 503 应判败")
	}
	if !strings.Contains(err.Error(), "503") {
		t.Fatalf("判败应带真实判码: %v", err)
	}
	if ch.curlCalls() != 1 {
		t.Fatalf("有判值不得重试（单发即判=真实应用态）: %d", ch.curlCalls())
	}
}

// ⑤ 通道错误按 retryableChannel 同款口径：connect 类重试，auth 类单发即败。
// ---- ⑥ 引擎闭环（真退避档）：listen 窗口竞态首跑即恢复，无需 resume ----

// buildHealthRetryOrder execute 模式 install 单（单主机；组件登记口 9117 与他线测试面错开）。
func buildHealthRetryOrder(t *testing.T, db *repo.DB, planHash string, hostIDs []int64) int64 {
	t.Helper()
	artPath := filepath.Join(t.TempDir(), "artifact.bin")
	artBytes := []byte(r19cArtifactBytes)
	if err := os.WriteFile(artPath, artBytes, 0o644); err != nil {
		t.Fatalf("写产物: %v", err)
	}
	sum := sha256.Sum256(artBytes)
	verified := true
	comp := model.Component{
		Key: "c1", ID: 1,
		Ports:       []model.PortEntry{{Port: 9117, Protocol: "http", Exposure: "localhost", Note: "R-19c 测试组件登记口"}},
		HealthProbe: model.HealthProbe{Type: "http_endpoint", Verified: &verified, Endpoint: "/metrics"},
	}
	hosts := make([]model.Host, 0, len(hostIDs))
	for _, id := range hostIDs {
		h := model.Host{}
		h.ID = id
		h.Name = fmt.Sprintf("host-%d", id)
		h.MgmtIP = "127.0.0.1"
		hosts = append(hosts, h)
	}
	plan := model.OrderTargetPlan{
		OrderType:     model.OrderTypeInstall,
		ExecMode:      model.ExecModeExec,
		ComponentKeys: []string{"c1"},
		ResolvedKeys:  []string{"c1"},
		HostIDs:       hostIDs,
		Artifacts: map[string]model.ArtifactRef{
			"c1": {
				Source:    model.ArtifactSourceLocalFile,
				Path:      artPath,
				SHA256:    hex.EncodeToString(sum[:]),
				SizeBytes: int64(len(artBytes)),
			},
		},
		Components: map[string]model.Component{"c1": comp},
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeInstall, []string{"c1"}, hosts, nil))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall,
		PlanHash:  planHash,
		Targets:   targets,
		Steps:     steps,
		Actor:     repo.AuditActor{Name: "r19c-test"},
	})
	if err != nil {
		t.Fatalf("建测试订单: %v", err)
	}
	return id
}

// TestHealthStepRecoversWithinRealBackoffs 缺口本形的引擎闭环回归：首探测落在 listen 窗口
// （exit 7）、真实退避档内进程监听就绪 → 订单首跑 succeeded（无 resume）。未修复代码上
// 单发即败 → 订单 failed/health_check_failed（红=缺口本形）。

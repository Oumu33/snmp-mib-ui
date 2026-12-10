// engine_test.go —— 部署执行引擎单测（G3 起步 + 批次二补充门禁 G1/G2）：
//
//	G1（老鲁 P1-1）：并发信号量为 Engine 级共享——3+3 双订单压测，跨订单同时执行主机数 ≤ 初始上限 3
//	  （SPEC 10.2.4 硬顶 5 的全局约束；信号量原建在 runOrder 内时两单各 3 台可同时跑 6 台，超顶）。
//	G2（老鲁 P1-2）：saveSteps 引擎级互斥——同单多台 goroutine 交错整单读改写，终态不丢台、检查点不丢。
//
// 通道为 fake（chanOpen 注入点），零真实网络；库为临时库（migrations 真跑）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// ---- fake 通道 ----

// fakeChannel 最小 sshx.Channel 实现：Probe 内记录「同时在跑的主机数」（并发观测点在信号量保护段内），
// Run 对预检命令回 canned 真值（df/ss/date/docker）。
type fakeChannel struct {
	hostID int64
	probe  *concurrencyProbe
}

type concurrencyProbe struct {
	inflight int64
	max      int64
}

func (p *concurrencyProbe) enter() {
	cur := atomic.AddInt64(&p.inflight, 1)
	for {
		old := atomic.LoadInt64(&p.max)
		if cur <= old || atomic.CompareAndSwapInt64(&p.max, old, cur) {
			break
		}
	}
	time.Sleep(120 * time.Millisecond) // 可观测窗口（并发探针驻留）
	atomic.AddInt64(&p.inflight, -1)
}

func (c *fakeChannel) Probe(ctx context.Context) error {
	if c.probe != nil {
		c.probe.enter()
	}
	return nil
}

func (c *fakeChannel) Run(ctx context.Context, cmd string, opts sshx.RunOpts) (*sshx.RunResult, error) {
	switch {
	case strings.HasPrefix(cmd, "/bin/df"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "/dev/mapper/test 40960 20480 18432 53% /\n"}, nil
	case strings.HasPrefix(cmd, "/bin/sh -c") && strings.Contains(cmd, "ss "):
		return &sshx.RunResult{ExitCode: 0, Stdout: "LISTEN 0 128 0.0.0.0:22\n"}, nil
	case strings.HasPrefix(cmd, "/bin/date"):
		return &sshx.RunResult{ExitCode: 0, Stdout: fmt.Sprintf("%d", time.Now().UnixMilli())}, nil
	case strings.HasPrefix(cmd, "/usr/bin/docker"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "29.1.3\n"}, nil
	case strings.HasPrefix(cmd, "/usr/bin/systemctl is-enabled"):
		return &sshx.RunResult{ExitCode: 0, Stdout: "enabled\n"}, nil // 部署自启回读（2026-12-05）
	}
	return &sshx.RunResult{ExitCode: 0, Stdout: ""}, nil
}

func (c *fakeChannel) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	return nil
}
func (c *fakeChannel) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	return nil, nil
}
func (c *fakeChannel) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	return "", nil
}
func (c *fakeChannel) Close() error { return nil }

// ---- 测试装配 ----

func engineTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "engine.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

// buildDryRunOrder 建 dry-run 测试订单（hosts 全部 pending 步骤骨架；产物=本地临时文件）。
func buildDryRunOrder(t *testing.T, db *repo.DB, planHash string, hostIDs []int64, resolved []string) int64 {
	t.Helper()
	artPath := filepath.Join(t.TempDir(), "artifact.bin")
	if err := os.WriteFile(artPath, []byte("artifact-bytes"), 0o644); err != nil {
		t.Fatalf("写产物: %v", err)
	}
	sum := sha256.Sum256([]byte("artifact-bytes"))
	hosts := make([]model.Host, 0, len(hostIDs))
	for i, id := range hostIDs {
		hosts = append(hosts, model.Host{ID: id, Name: fmt.Sprintf("host-%d", id), MgmtIP: "127.0.0.1"})
		_ = i
	}
	plan := model.OrderTargetPlan{
		OrderType: model.OrderTypeInstall, ExecMode: model.ExecModeDryRun,
		ComponentKeys: resolved, ResolvedKeys: resolved, HostIDs: hostIDs,
		Artifacts: map[string]model.ArtifactRef{"c1": {Source: model.ArtifactSourceLocalFile,
			Path: artPath, SHA256: hex.EncodeToString(sum[:]), SizeBytes: 15}},
		Components: map[string]model.Component{"c1": {Key: "c1", ID: 1}},
	}
	targets, _ := json.Marshal(plan)
	steps, _ := json.Marshal(BuildOrderSteps(model.OrderTypeInstall, resolved, hosts, nil))
	id, _, err := db.CreateOrder(repo.CreateOrderParams{
		OrderType: model.OrderTypeInstall, PlanHash: planHash, Targets: targets, Steps: steps,
		Actor: repo.AuditActor{Name: "engine-test"},
	})
	if err != nil {
		t.Fatalf("建测试订单: %v", err)
	}
	return id
}

func newTestEngine(db *repo.DB, probe *concurrencyProbe) *Engine {
	e := NewEngine(db, nil, nil, nil, EngineConfig{MaxHostConcurrency: HostConcurrencyInit})
	e.chanOpen = func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
		return &fakeChannel{hostID: hr.HostID, probe: probe}, func() {}, nil
	}
	return e
}

func waitTerminal(t *testing.T, db *repo.DB, orderID int64, timeout time.Duration) string {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		o, err := db.GetOrder(orderID)
		if err != nil {
			t.Fatalf("读订单: %v", err)
		}
		switch o.Status {
		case model.OrderSucceeded, model.OrderPartialFail, model.OrderFailed:
			return o.Status
		}
		time.Sleep(20 * time.Millisecond)
	}
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	t.Logf("超时时全部 goroutine 栈：\n%s", buf[:n])
	t.Fatalf("订单 %d 在 %s 内未达终态", orderID, timeout)
	return ""
}

// ---- G1：3+3 双订单压测（Engine 级共享信号量） ----

func TestEngineSharedSemaphoreCapsGlobalConcurrency(t *testing.T) {
	db := engineTestDB(t)
	probe := &concurrencyProbe{}
	e := newTestEngine(db, probe)
	orderA := buildDryRunOrder(t, db, "hash-g1-a", []int64{11, 12, 13}, []string{"c1"})
	orderB := buildDryRunOrder(t, db, "hash-g1-b", []int64{21, 22, 23}, []string{"c1"})
	stash := hostStartGap
	hostStartGap = 0 // 压测：归零错峰梯度（生产恒 1s）
	defer func() { hostStartGap = stash }()

	e.Enqueue(orderA)
	e.Enqueue(orderB)
	stA := waitTerminal(t, db, orderA, 30*time.Second)
	stB := waitTerminal(t, db, orderB, 30*time.Second)
	if stA != model.OrderSucceeded || stB != model.OrderSucceeded {
		t.Fatalf("双订单应全 succeeded，实得 %s / %s", stA, stB)
	}
	max := atomic.LoadInt64(&probe.max)
	if max > int64(HostConcurrencyInit) {
		t.Fatalf("G1 未关闭：跨订单同时执行主机数峰值 %d > 初始上限 %d（信号量必须 Engine 级共享，10.2.4 硬顶语义）",
			max, HostConcurrencyInit)
	}
	if max < 2 {
		t.Fatalf("并发观测异常：峰值 %d < 2，压测未形成并发（探针窗口或调度问题）", max)
	}
	t.Logf("G1 压测：6 台（3+3 双订单）跨订单并发峰值=%d（≤%d 共享上限）", max, HostConcurrencyInit)
}

// ---- G2：同单多台 saveSteps 交错（引擎级互斥，终态不丢台） ----

func TestSaveStepsConcurrentHostsNoLostUpdate(t *testing.T) {
	db := engineTestDB(t)
	probe := &concurrencyProbe{}
	e := newTestEngine(db, probe)
	orderID := buildDryRunOrder(t, db, "hash-g2", []int64{31, 32}, []string{"c1"})

	const iters = 40
	var wg sync.WaitGroup
	for hi, hid := range []int64{31, 32} {
		wg.Add(1)
		go func(hid int64, hi int) {
			defer wg.Done()
			// 每台自己的 HostRun 本地副本：迭代推进步骤状态后整单保存（与 runHost 同构）
			o, err := db.GetOrder(orderID)
			if err != nil {
				t.Errorf("读订单: %v", err)
				return
			}
			var steps model.OrderSteps
			_ = json.Unmarshal(o.Steps, &steps)
			var hr *model.HostRun
			for i := range steps.Hosts {
				if steps.Hosts[i].HostID == hid {
					hr = &steps.Hosts[i]
				}
			}
			if hr == nil {
				t.Errorf("主机 %d 不在订单步骤视图", hid)
				return
			}
			for it := 0; it < iters; it++ {
				hr.Status = model.HostRunRunning
				if it%2 == hi%2 { // 交错制造写覆盖窗口
					time.Sleep(time.Duration(it%3) * time.Millisecond)
				}
				if si := it % len(hr.Steps); si < len(hr.Steps) {
					hr.Steps[si].Status = model.StepSucceeded
					hr.Steps[si].Checkpoint = true
					hr.Steps[si].Detail = mustJSON(map[string]string{"iter": fmt.Sprintf("%d", it)})
				}
				if err := e.saveSteps(orderID, hr); err != nil {
					t.Errorf("saveSteps 主机 %d: %v", hid, err)
					return
				}
			}
			hr.Status = model.HostRunSucceeded
			_ = e.saveSteps(orderID, hr)
		}(hid, hi)
	}
	wg.Wait()

	// 终态断言：两台的全部迭代进度都不得丢失（无锁读改写时后写基于旧读，丢一台进度）
	o, err := db.GetOrder(orderID)
	if err != nil {
		t.Fatalf("读订单: %v", err)
	}
	var final model.OrderSteps
	if err := json.Unmarshal(o.Steps, &final); err != nil {
		t.Fatalf("终态 steps 解析: %v", err)
	}
	byHost := map[int64]*model.HostRun{}
	for i := range final.Hosts {
		byHost[final.Hosts[i].HostID] = &final.Hosts[i]
	}
	for _, hid := range []int64{31, 32} {
		hr, ok := byHost[hid]
		if !ok {
			t.Fatalf("主机 %d 步骤视图丢失（G2：整单写覆盖丢台）", hid)
		}
		if hr.Status != model.HostRunSucceeded {
			t.Fatalf("主机 %d 终态 %s ≠ succeeded（被并发写覆盖）", hid, hr.Status)
		}
		for _, s := range hr.Steps {
			if s.Status != model.StepSucceeded || !s.Checkpoint {
				t.Fatalf("主机 %d 步骤 seq=%d 状态 %s checkpoint=%v（进度被并发写覆盖——G2 未关闭）",
					hid, s.Seq, s.Status, s.Checkpoint)
			}
		}
	}
	t.Logf("G2 交错保存：2 台 × %d 次迭代终态无丢失（引擎级互斥生效）", iters)
}

// ---- G3 起步（列入后续批次门禁）：订单状态机守卫纯逻辑单测 ----

func TestLegalOrderTransitionGuard(t *testing.T) {
	legal := [][2]string{
		{model.OrderQueued, model.OrderRunning},
		{model.OrderQueued, model.OrderFailed},
		{model.OrderRunning, model.OrderSucceeded},
		{model.OrderRunning, model.OrderPartialFail},
		{model.OrderRunning, model.OrderFailed},
		{model.OrderSucceeded, model.OrderRunning},   // 检查点续装
		{model.OrderPartialFail, model.OrderRunning}, // 检查点续装
	}
	for _, tc := range legal {
		if !model.LegalOrderTransition(tc[0], tc[1]) {
			t.Fatalf("合法迁移被拒: %s → %s", tc[0], tc[1])
		}
	}
	illegal := [][2]string{
		{model.OrderSucceeded, model.OrderFailed},
		{model.OrderFailed, model.OrderSucceeded},
		{model.OrderPartialFail, model.OrderSucceeded},
		{model.OrderRolledBack, model.OrderRunning},
		{model.OrderDraft, model.OrderRunning},
		{model.OrderQueued, model.OrderSucceeded}, // 未跑不得直接终态成功
	}
	for _, tc := range illegal {
		if model.LegalOrderTransition(tc[0], tc[1]) {
			t.Fatalf("非法迁移被放行: %s → %s", tc[0], tc[1])
		}
	}
}

// ---- G3 起步：整单终态聚合 ----

func TestAggregateStatus(t *testing.T) {
	mk := func(statuses ...string) []model.HostRun {
		out := make([]model.HostRun, 0, len(statuses))
		for _, s := range statuses {
			out = append(out, model.HostRun{Status: s})
		}
		return out
	}
	cases := []struct {
		statuses []model.HostRun
		want     string
	}{
		{mk("succeeded", "succeeded"), model.OrderSucceeded},
		{mk("succeeded", "failed"), model.OrderPartialFail},
		{mk("succeeded", "skipped"), model.OrderPartialFail},
		{mk("failed", "failed"), model.OrderFailed},
		{mk("succeeded"), model.OrderSucceeded},
	}
	for _, tc := range cases {
		if got := aggregateStatus(tc.statuses); got != tc.want {
			t.Fatalf("aggregateStatus(%v)=%s want %s", tc.statuses, got, tc.want)
		}
	}
}

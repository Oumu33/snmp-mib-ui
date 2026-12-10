// orders_test.go —— 拉单执行器全链单测：httptest 假平台（pull/receipts/logs 三口）+ 假执行环境。
// 钉死：拉单→验签→执行→回执全链状态序、验签失败拒执行、重复单幂等不重执行、过期拒执、
// 同单异 plan_hash 回 plan_conflict、进程中断残留单回 interrupted 不重执行、probe_only 只读纪律。
package orders

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mibui-agent/internal/ordersig"
	"mibui-agent/internal/uplink"
)

var testSeed = [...]byte{0x9d, 0x61, 0xb1, 0x9d, 0xef, 0xfd, 0x5a, 0x60, 0xba, 0x84, 0x4a, 0xf4, 0x92, 0xec, 0x2c, 0xc4, 0x44, 0x49, 0xc5, 0x69, 0x7b, 0x32, 0x69, 0x19, 0x70, 0x3b, 0xac, 0x03, 0x1c, 0xae, 0x7f, 0x60}

func testPriv() ed25519.PrivateKey { return ed25519.NewKeyFromSeed(testSeed[:]) }
func testPub() ed25519.PublicKey   { return testPriv().Public().(ed25519.PublicKey) }

// signPkg 对包 map 按平台同式签名（ordersig.CanonicalJSON 载荷 + Ed25519）并回填 signature。
func signPkg(t *testing.T, m map[string]any) []byte {
	t.Helper()
	delete(m, "signature")
	c, err := ordersig.CanonicalJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	m["signature"] = base64.StdEncoding.EncodeToString(ed25519.Sign(testPriv(), c))
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func basePkg(orderID, planHash string, steps []any) map[string]any {
	return map[string]any{
		"order_schema": 1, "order_id": orderID, "order_type": "deploy", "host_id": 7,
		"plan_hash": planHash, "manifest_version": 1, "target_version": "1.0.0",
		"content_hash": "sha256:content", "issued_at": "2026-11-24T00:00:00Z",
		"expires_at":      "2099-01-01T00:00:00Z",
		"execution_token": map[string]any{"token_id": "tok-h7-e1", "epoch": 1},
		"steps":           steps,
	}
}

// fakePlatform 假平台三口（记录回执/分片；鉴权头缺失即 401，钉死客户端走 token 鉴权）。
type fakePlatform struct {
	mu         sync.Mutex
	orderRaw   []byte
	serverTime int64
	receipts   []Receipt
	shards     []LogShard
	authSeen   string
}

func (f *fakePlatform) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/agent/v1/orders/pull", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		f.mu.Lock()
		f.authSeen = r.Header.Get("Authorization")
		raw := f.orderRaw
		st := f.serverTime
		f.mu.Unlock()
		order := "null"
		if raw != nil {
			order = string(raw)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"server_time":%d,"acked_seq":1,"pending_orders":0,"order":%s,"revoked_token_ids":[]}`, st, order)
	})
	mux.HandleFunc("/api/agent/v1/orders/receipts", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Receipts []Receipt `json:"receipts"`
		}
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.receipts = append(f.receipts, in.Receipts...)
		f.mu.Unlock()
		fmt.Fprint(w, `{"server_time":1,"acked_seq":2,"accepted":1,"projections":{}}`)
	})
	mux.HandleFunc("/api/agent/v1/orders/logs", func(w http.ResponseWriter, r *http.Request) {
		var s LogShard
		b, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(b, &s); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.shards = append(f.shards, s)
		f.mu.Unlock()
		fmt.Fprint(w, `{"server_time":1,"inserted":true,"total_bytes":1}`)
	})
	return mux
}

func (f *fakePlatform) states() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.receipts))
	for _, r := range f.receipts {
		out = append(out, r.State)
	}
	return out
}

func (f *fakePlatform) lastReceipt() Receipt {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.receipts[len(f.receipts)-1]
}

// fakeEnv 假执行环境：service/run/http/sleep 计数不落系统，write/capture 用生产实现（真落盘可验）。
type fakeEnv struct {
	mu           sync.Mutex
	serviceCalls []string
	validateN    int
	probeCode    int
}

func (f *fakeEnv) env() StepEnv {
	e := DefaultStepEnv()
	e.ServiceAction = func(op, unit string) (string, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.serviceCalls = append(f.serviceCalls, op+" "+unit)
		return "ok", nil
	}
	e.RunValidate = func(ctx context.Context, argv []string) (string, int, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.validateN++
		return "validated", 0, nil
	}
	e.HTTPProbe = func(ctx context.Context, url string) (int, error) {
		if f.probeCode != 0 {
			return f.probeCode, nil
		}
		return 200, nil
	}
	e.Sleep = func(ctx context.Context, d time.Duration) error { return nil }
	return e
}

func (f *fakeEnv) serviceCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.serviceCalls)
}

func newTestExecutor(t *testing.T, fp *fakePlatform, env StepEnv) (*Executor, string) {
	t.Helper()
	srv := httptest.NewServer(fp.handler())
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	j, err := OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	var seq atomic.Int64
	ex := &Executor{
		Client: &Client{
			Poster:       uplink.New(srv.URL, 9, "tok-test", "boot", "mid", "test"),
			NextSeq:      func() int64 { return seq.Add(1) },
			AgentVersion: "test",
		},
		Pub: testPub(), Journal: j, HostID: 7, Env: env,
		Logf: func(string, ...any) {},
	}
	return ex, dir
}

func fullSteps(target string) []any {
	return []any{
		map[string]any{"step_id": "s1", "action": "write_file", "path": target,
			"content_b64": base64.StdEncoding.EncodeToString([]byte("hello=1\n")), "mode": "0640"},
		map[string]any{"step_id": "s2", "action": "capture_hash", "path": target},
		map[string]any{"step_id": "s3", "action": "service_action", "unit": "app.service", "op": "restart"},
		map[string]any{"step_id": "s4", "action": "http_probe", "url": "http://127.0.0.1/health", "expect_status": 200},
		map[string]any{"step_id": "s5", "action": "sleep", "seconds": 1},
	}
}

func TestFullChainPullVerifyExecuteReceipt(t *testing.T) {
	target := filepath.Join(t.TempDir(), "conf", "app.ini")
	fp := &fakePlatform{serverTime: time.Now().UnixMilli()}
	fp.orderRaw = signPkg(t, basePkg("ao-t1", "sha256:p1", fullSteps(target)))
	fe := &fakeEnv{}
	ex, _ := newTestExecutor(t, fp, fe.env())

	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	want := []string{StateFetched, StateVerified, StateLanded, StateVerifying, StateDone}
	if got := fp.states(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("回执状态序: 得 %v 期 %v", got, want)
	}
	b, err := os.ReadFile(target)
	if err != nil || string(b) != "hello=1\n" {
		t.Fatalf("落盘内容: %q err=%v", b, err)
	}
	if fe.serviceCount() != 1 {
		t.Fatalf("service_action 应执行 1 次, 得 %d", fe.serviceCount())
	}
	if len(fp.shards) == 0 {
		t.Fatal("日志分片应有上报")
	}
	done := fp.lastReceipt()
	if done.Evidence == nil || done.Evidence.LandedHash == "" || !strings.Contains(done.Evidence.LocalProbe, target) {
		t.Fatalf("DONE 证据位: %+v", done.Evidence)
	}
	rec, ok := ex.Journal.Get("ao-t1")
	if !ok || rec.Phase != PhaseFinished || rec.FinalState != StateDone {
		t.Fatalf("journal 终态: %+v ok=%v", rec, ok)
	}

	// 幂等：同单再拉到 → 不重复执行，只重送终态 DONE 收敛。
	before := len(fp.states())
	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce#2: %v", err)
	}
	if fe.serviceCount() != 1 {
		t.Fatalf("重复拉单不得重复执行, service=%d", fe.serviceCount())
	}
	got := fp.states()
	if len(got) != before+1 || got[len(got)-1] != StateDone {
		t.Fatalf("第二轮应只重送 DONE, 得 %v", got)
	}
}

func TestVerifyFailureRejectsWithoutExecution(t *testing.T) {
	target := filepath.Join(t.TempDir(), "app.ini")
	raw := signPkg(t, basePkg("ao-t2", "sha256:p2", fullSteps(target)))
	// 签后篡改 target_version（不重签）→ 验签必败。
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	m["target_version"] = "9.9.9"
	tampered, _ := json.Marshal(m)

	fp := &fakePlatform{serverTime: time.Now().UnixMilli(), orderRaw: tampered}
	fe := &fakeEnv{}
	ex, _ := newTestExecutor(t, fp, fe.env())

	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if got := fp.states(); strings.Join(got, ",") != StateFetched+","+StateRejected {
		t.Fatalf("验签失败回执序: %v", got)
	}
	last := fp.lastReceipt()
	if last.ErrorClass != "verify_failed" {
		t.Fatalf("error_class 应为 verify_failed, 得 %q (%s)", last.ErrorClass, last.ErrorDetail)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("验签失败绝不许落盘执行")
	}
	if fe.serviceCount() != 0 {
		t.Fatal("验签失败绝不许执行任何步")
	}
	rec, _ := ex.Journal.Get("ao-t2")
	if rec.FinalState != StateRejected {
		t.Fatalf("journal 终态应 REJECTED: %+v", rec)
	}
}

func TestExpiredOrderNotExecuted(t *testing.T) {
	target := filepath.Join(t.TempDir(), "app.ini")
	pkg := basePkg("ao-t3", "sha256:p3", fullSteps(target))
	pkg["expires_at"] = "2020-01-01T00:00:00Z"
	fp := &fakePlatform{serverTime: time.Now().UnixMilli(), orderRaw: signPkg(t, pkg)}
	fe := &fakeEnv{}
	ex, _ := newTestExecutor(t, fp, fe.env())

	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatalf("RunOnce: %v", err)
	}
	if got := fp.states(); strings.Join(got, ",") != StateFetched+","+StateExpiredNotExec {
		t.Fatalf("过期单回执序: %v", got)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("过期单不许执行")
	}
}

func TestPlanConflictReceipt(t *testing.T) {
	target := filepath.Join(t.TempDir(), "app.ini")
	fp := &fakePlatform{serverTime: time.Now().UnixMilli()}
	fp.orderRaw = signPkg(t, basePkg("ao-t4", "sha256:plan-a", fullSteps(target)))
	fe := &fakeEnv{}
	ex, _ := newTestExecutor(t, fp, fe.env())
	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fe.serviceCount() != 1 {
		t.Fatal("首轮应执行一次")
	}
	// 同 order_id 异 plan_hash 的新包（合法签名）→ plan_conflict，不执行新计划。
	fp.orderRaw = signPkg(t, basePkg("ao-t4", "sha256:plan-b", fullSteps(target)))
	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fp.lastReceipt().State != StatePlanConflict {
		t.Fatalf("异 plan 应回 plan_conflict, 得 %v", fp.states())
	}
	if fe.serviceCount() != 1 {
		t.Fatal("plan_conflict 不许执行新计划")
	}
}

func TestInterruptedLeftoverNotReexecuted(t *testing.T) {
	dir := t.TempDir()
	// 模拟上个进程已 Begin 落账后崩溃（执行中残留）。
	j0, err := OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := j0.Begin("ao-t5", "sha256:p5", "tok-h7-e1"); err != nil {
		t.Fatal(err)
	}

	target := filepath.Join(t.TempDir(), "app.ini")
	fp := &fakePlatform{serverTime: time.Now().UnixMilli()}
	fp.orderRaw = signPkg(t, basePkg("ao-t5", "sha256:p5", fullSteps(target)))
	fe := &fakeEnv{}
	srv := httptest.NewServer(fp.handler())
	defer srv.Close()
	j, err := OpenJournal(dir)
	if err != nil {
		t.Fatal(err)
	}
	var seq atomic.Int64
	ex := &Executor{
		Client: &Client{Poster: uplink.New(srv.URL, 9, "tok-test", "boot", "mid", "test"),
			NextSeq: func() int64 { return seq.Add(1) }, AgentVersion: "test"},
		Pub: testPub(), Journal: j, HostID: 7, Env: fe.env(), Logf: func(string, ...any) {},
	}
	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := fp.states(); len(got) != 1 || got[0] != StateInterrupted {
		t.Fatalf("残留单应只回 interrupted, 得 %v", got)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("interrupted 单不许自动重执行")
	}
	rec, _ := j.Get("ao-t5")
	if rec.Phase != PhaseInterrupted {
		t.Fatalf("journal 应落 interrupted: %+v", rec)
	}
}

func TestProbeOnlyReadOnly(t *testing.T) {
	// probe_only + capture_hash（只读）→ DONE 且证据含文件哈希。
	src := filepath.Join(t.TempDir(), "managed.ini")
	content := []byte("k=v\n")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	pkg := basePkg("ao-t6", "sha256:p6", []any{
		map[string]any{"step_id": "c1", "action": "capture_hash", "path": src},
	})
	pkg["order_type"] = "probe_only"
	fp := &fakePlatform{serverTime: time.Now().UnixMilli(), orderRaw: signPkg(t, pkg)}
	fe := &fakeEnv{}
	ex, _ := newTestExecutor(t, fp, fe.env())
	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	last := fp.lastReceipt()
	if last.State != StateDone || last.Evidence == nil ||
		!strings.Contains(last.Evidence.LocalProbe, hex.EncodeToString(sum[:])) {
		t.Fatalf("probe_only 回执/证据: %+v", last)
	}

	// probe_only + write_file（写动作）→ STUCK step_failed，文件绝不落盘。
	target := filepath.Join(t.TempDir(), "nope.ini")
	pkg2 := basePkg("ao-t7", "sha256:p7", []any{
		map[string]any{"step_id": "w1", "action": "write_file", "path": target,
			"content_b64": base64.StdEncoding.EncodeToString([]byte("x"))},
	})
	pkg2["order_type"] = "probe_only"
	fp.orderRaw = signPkg(t, pkg2)
	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if fp.lastReceipt().State != StateStuck {
		t.Fatalf("probe_only 写动作应 STUCK, 得 %v", fp.states())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("probe_only 绝不许落盘")
	}
}

func TestStepFailureStuckHonest(t *testing.T) {
	target := filepath.Join(t.TempDir(), "app.ini")
	steps := []any{
		map[string]any{"step_id": "s1", "action": "write_file", "path": target,
			"content_b64": base64.StdEncoding.EncodeToString([]byte("a=1\n"))},
		map[string]any{"step_id": "s2", "action": "http_probe", "url": "http://127.0.0.1/health", "expect_status": 200},
	}
	fp := &fakePlatform{serverTime: time.Now().UnixMilli(), orderRaw: signPkg(t, basePkg("ao-t8", "sha256:p8", steps))}
	fe := &fakeEnv{probeCode: 500} // 探活回 500 ≠ 期望 200 → 步失败
	ex, _ := newTestExecutor(t, fp, fe.env())
	if err := ex.RunOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	last := fp.lastReceipt()
	if last.State != StateStuck || last.StepID != "s2" || !strings.Contains(last.ErrorDetail, target) {
		t.Fatalf("中途失败应 STUCK 且 detail 含失败步与已落地清单: %+v", last)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatal("已落地文件应如实保留（无回滚机，不假回滚）")
	}
}

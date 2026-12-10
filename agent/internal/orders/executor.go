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
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"mibui-agent/internal/ordersig"
)

// StepEnv 步骤执行环境（系统面注入位：生产用 DefaultStepEnv，单测以假环境钉行为）。
type StepEnv struct {
	WriteFile     func(path string, content []byte, mode os.FileMode) error
	ServiceAction func(op, unit string) (string, error)
	RunValidate   func(ctx context.Context, argv []string) (string, int, error)
	HTTPProbe     func(ctx context.Context, url string) (int, error)
	Sleep         func(ctx context.Context, d time.Duration) error
	CaptureHash   func(path string) (string, error)
}

// DefaultStepEnv 生产执行环境（全部走 argv 直执，禁 shell 拼接）。
func DefaultStepEnv() StepEnv {
	return StepEnv{
		WriteFile:     writeFileAtomic,
		ServiceAction: serviceAction,
		RunValidate:   runValidate,
		HTTPProbe:     httpProbe,
		Sleep:         sleepCtx,
		CaptureHash:   captureHash,
	}
}

// Executor 拉单执行器（单 goroutine 顺序消费——单写者纪律，一次至多一单）。
type Executor struct {
	Client  *Client
	Pub     ed25519.PublicKey // 平台订单签名公钥（配置注入；验签根）
	Journal *Journal
	HostID  int64 // 本机平台 host_id（0=未知：跳过自查，平台跨主机 403 兜底）
	Env     StepEnv
	Logf    func(format string, args ...any) // 缺省 log.Printf
}

func (e *Executor) logf(format string, args ...any) {
	if e.Logf != nil {
		e.Logf(format, args...)
		return
	}
	log.Printf(format, args...)
}

// Run 拉单轮询循环：启动先跑一轮，其后按 interval 轮询；ctx 取消即退。
// 与监控上报主循环并行（main 侧 goroutine），本循环单 goroutine 顺序执行订单。
func (e *Executor) Run(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	if err := e.RunOnce(ctx); err != nil {
		e.logf("[orders] 拉单轮失败: %v", err)
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := e.RunOnce(ctx); err != nil {
				e.logf("[orders] 拉单轮失败: %v", err)
			}
		}
	}
}

// RunOnce 一轮拉单：拉一单 → 按账本分账（幂等/冲突/中断收口）→ 新单落账后验签执行。
// 返回 error 仅为拉单通道级失败；单内失败一律走回执如实上报，不在此冒泡。
func (e *Executor) RunOnce(ctx context.Context) error {
	var running *string
	if rec := e.Journal.Running(); rec != nil {
		running = &rec.OrderID
	}
	res, err := e.Client.Pull(running)
	if err != nil {
		return err
	}
	if res.OrderRaw == nil {
		return nil
	}
	var hdr pkgHeader
	if err := json.Unmarshal(res.OrderRaw, &hdr); err != nil || hdr.OrderID == "" {
		// 畸形包无 order_id 可回执：只记日志（平台侧交付账自有留痕），不猜不执行。
		e.logf("[orders] 订单包路由头不可解析，整单不执行: %v", err)
		return nil
	}

	// ---- 账本分账：同单重复拉到绝不重复执行 ----
	if rec, ok := e.Journal.Get(hdr.OrderID); ok {
		switch {
		case rec.PlanHash != hdr.PlanHash:
			// 同 order_id 异 plan_hash = 平台侧事故口径（SPEC 11.7）：回 plan_conflict，不执行新计划。
			if rec.FinalState != StatePlanConflict {
				detail := "同 order_id 出现不同 plan_hash，拒收新计划（既有账本计划为准）"
				_ = e.Journal.Finish(hdr.OrderID, StatePlanConflict, "plan_conflict", detail, nil)
				e.send(Receipt{OrderID: hdr.OrderID, State: StatePlanConflict,
					ErrorClass: "plan_conflict", ErrorDetail: detail})
			}
			return nil
		case rec.Phase == PhaseFinished:
			// 终态重送收敛（终态回执曾丢报/进程在落账后崩溃时靠此对齐平台投影）。
			e.send(rec.finalReceipt())
			return nil
		case rec.Phase == PhaseInterrupted:
			e.send(Receipt{OrderID: hdr.OrderID, State: StateInterrupted})
			return nil
		default: // PhaseBegun：上个进程中断在执行中——回 interrupted 不定态，不自动重执行（对账裁决归人）。
			e.send(Receipt{OrderID: hdr.OrderID, State: StateInterrupted,
				ErrorClass: "interrupted", ErrorDetail: "agent 进程中断于执行中，未定态，不自动重执行"})
			_ = e.Journal.MarkInterrupted(hdr.OrderID)
			return nil
		}
	}

	// ---- 新单：先落账再动手（落账失败不动手——无账执行崩溃后无从收口）----
	if _, _, err := e.Journal.Begin(hdr.OrderID, hdr.PlanHash, hdr.ExecutionToken.TokenID); err != nil {
		e.logf("[orders] 订单 %s 落账失败，本轮不执行: %v", hdr.OrderID, err)
		return nil
	}
	e.execute(ctx, res, hdr)
	return nil
}

// send 回执尽力送达（失败只记日志：终态靠账本重送收敛，进度回执丢一帧不改终局）。
func (e *Executor) send(r Receipt) {
	if err := e.Client.SendReceipts([]Receipt{r}); err != nil {
		e.logf("[orders] 回执上报失败 order=%s state=%s: %v", r.OrderID, r.State, err)
	}
}

// conclude 落终态并回终态回执（先落账后回执——崩溃窗口靠账本重送收敛）。
func (e *Executor) conclude(orderID, state, errClass, detail string, ev *Evidence, stepID string) {
	if err := e.Journal.Finish(orderID, state, errClass, detail, ev); err != nil {
		e.logf("[orders] 订单 %s 落终态失败: %v", orderID, err)
	}
	e.send(Receipt{OrderID: orderID, State: state, StepID: stepID,
		ErrorClass: errClass, ErrorDetail: detail, Evidence: ev})
}

// reject 预检拒收（未动主机）：REJECTED → 平台投影 failed_precheck。
func (e *Executor) reject(orderID, errClass, detail string) {
	e.conclude(orderID, StateRejected, errClass, detail, nil, "")
}

// execute 验签 → 四验 → 逐步执行 → 落地/终判回执（调用前已 Begin 落账）。
func (e *Executor) execute(ctx context.Context, res *PullResult, hdr pkgHeader) {
	oid := hdr.OrderID
	lg := &orderLogger{e: e, orderID: oid}
	defer func() { _ = lg.Flush(true) }()

	e.send(Receipt{OrderID: oid, State: StateFetched})
	lg.Line("订单已拉取 order_id=%s plan_hash=%s", oid, hdr.PlanHash)

	// 令牌吊销名单（pull 捎带）：本单令牌在列 → 拒执。
	if hdr.ExecutionToken.TokenID != "" {
		for _, id := range res.RevokedTokenIDs {
			if id == hdr.ExecutionToken.TokenID {
				lg.Line("execution_token %s 在吊销名单内，拒执行", id)
				e.reject(oid, "token_revoked", "execution_token 在平台吊销名单内，拒执行")
				return
			}
		}
	}
	// 主机围栏自查（平台 receipts 侧另有 403 兜底；自查让错单在动手前就拒）。
	if e.HostID > 0 && hdr.HostID != e.HostID {
		e.reject(oid, "cross_host", fmt.Sprintf("订单 host_id=%d 与本机 host_id=%d 不符，拒执行", hdr.HostID, e.HostID))
		return
	}

	// 验签（原文推导载荷；验不过整单拒绝，SPEC 11.7）。
	pkg, err := ordersig.Verify(e.Pub, res.OrderRaw)
	if err != nil {
		class := "verify_failed"
		if ve, ok := err.(*ordersig.VerifyError); ok {
			class = ve.Class
		}
		lg.Line("验签失败: %v", err)
		e.reject(oid, class, err.Error())
		return
	}
	lg.Line("验签通过 order_type=%s target_version=%s epoch=%d", pkg.OrderType, pkg.TargetVersion, pkg.ExecutionToken.Epoch)

	// schema / 类型 / 过期三验（内容哈希自洽由签名覆盖——改 content_hash 签名即失效，验签段已钉）。
	if pkg.OrderSchema != OrderSchemaV1 {
		e.reject(oid, "unsupported_order_schema", fmt.Sprintf("order_schema=%d，本执行器只消费 %d（未知版本不许猜）", pkg.OrderSchema, OrderSchemaV1))
		return
	}
	switch pkg.OrderType {
	case "deploy", "config_update", "probe_only":
		// 可执行集
	case "agent_upgrade":
		e.reject(oid, "unsupported_order_type", "agent_upgrade 只许 upgrader 消费，本执行器不执行")
		return
	default:
		e.reject(oid, "unsupported_order_type", fmt.Sprintf("未知 order_type %q（SPEC 11.6 未知枚举不许猜）", pkg.OrderType))
		return
	}
	exp, err := time.Parse(time.RFC3339, pkg.ExpiresAt)
	if err != nil {
		e.reject(oid, "bad_expires_at", fmt.Sprintf("expires_at 不可解析: %q", pkg.ExpiresAt))
		return
	}
	anchor := res.ServerTime // 过期判定以平台时间为锚（本地墙钟不可信，SPEC 11.7 server_time 行）
	if anchor <= 0 {
		anchor = time.Now().UnixMilli()
	}
	if exp.UnixMilli() <= anchor {
		detail := fmt.Sprintf("订单已过期 expires_at=%s（平台时间锚 %d），拒执行", pkg.ExpiresAt, anchor)
		lg.Line("%s", detail)
		e.conclude(oid, StateExpiredNotExec, "expired", detail, nil, "")
		return
	}

	e.send(Receipt{OrderID: oid, State: StateVerified})

	// ---- 逐步执行 ----
	probeOnly := pkg.OrderType == "probe_only"
	landed := map[string]string{} // path → 内容 sha256（落盘证据）
	var captures []string         // capture_hash 证据（path=sha256:…）
	for _, st := range pkg.Steps {
		if err := ctx.Err(); err != nil {
			detail := fmt.Sprintf("执行被取消（%v），停在 step %s 前", err, st.StepID)
			lg.Line("%s", detail)
			e.conclude(oid, StateStuck, "cancelled", detail, nil, st.StepID)
			return
		}
		lg.Line("step %s action=%s 开始", st.StepID, st.Action)
		if serr := e.runStep(ctx, st, probeOnly, lg, landed, &captures); serr != nil {
			lg.Line("step %s 失败: %v", st.StepID, serr)
			_ = lg.Flush(true)
			// 中途失败：已落地步无事务回滚机（filetx 未落码）——不假回滚、不涂绿，
			// 如实 STUCK 挂起叫人，detail 写明失败步与已落地清单。
			detail := fmt.Sprintf("step %s (%s) 失败: %v", st.StepID, st.Action, serr)
			if len(landed) > 0 {
				detail += "；已落地文件（未回滚）: " + strings.Join(sortedKeys(landed), ",")
			}
			e.conclude(oid, StateStuck, "step_failed", detail, nil, st.StepID)
			return
		}
		lg.Line("step %s 完成", st.StepID)
		_ = lg.Flush(false)
	}

	// ---- 终局回执：LANDED（有落盘时）→ VERIFYING → DONE ----
	ev := &Evidence{}
	if len(landed) > 0 {
		ev.LandedHash = landedDigest(landed)
		e.send(Receipt{OrderID: oid, State: StateLanded, Evidence: ev})
	}
	if len(captures) > 0 {
		ev.LocalProbe = strings.Join(captures, "; ")
	}
	_ = lg.Flush(true)
	e.send(Receipt{OrderID: oid, State: StateVerifying, Evidence: ev})
	e.conclude(oid, StateDone, "", "", ev, "")
	lg.Line("订单执行完成 order_id=%s", oid)
}

// runStep 单步执行（参数口径与平台 ValidateSteps 同源；执行侧再兜底校验，畸形步如实失败）。
func (e *Executor) runStep(ctx context.Context, st ordersig.OrderStep, probeOnly bool, lg *orderLogger, landed map[string]string, captures *[]string) error {
	switch st.Action {
	case "write_file":
		if probeOnly {
			return fmt.Errorf("probe_only 只读单不许 write_file（只许拉现存哈希与实况）")
		}
		if st.Path == "" {
			return fmt.Errorf("write_file 缺 path")
		}
		content, err := base64.StdEncoding.DecodeString(st.ContentB64)
		if err != nil {
			return fmt.Errorf("content_b64 解码失败: %w", err)
		}
		mode := os.FileMode(0o640)
		if st.Mode != "" {
			v, err := strconv.ParseUint(st.Mode, 8, 32)
			if err != nil {
				return fmt.Errorf("mode 非法（八进制）: %q", st.Mode)
			}
			mode = os.FileMode(v)
		}
		if err := e.Env.WriteFile(st.Path, content, mode); err != nil {
			return err
		}
		sum := sha256.Sum256(content)
		landed[st.Path] = hex.EncodeToString(sum[:])
		lg.Line("write_file %s %dB sha256=%s mode=%04o", st.Path, len(content), landed[st.Path], mode)
		return nil

	case "service_action":
		if probeOnly {
			return fmt.Errorf("probe_only 只读单不许 service_action")
		}
		if st.Unit == "" || !legalServiceOp(st.Op) {
			return fmt.Errorf("service_action 需 unit + op(start|stop|restart|reload)，得 unit=%q op=%q", st.Unit, st.Op)
		}
		out, err := e.Env.ServiceAction(st.Op, st.Unit)
		if out != "" {
			lg.Line("systemctl %s %s 输出: %s", st.Op, st.Unit, out)
		}
		return err

	case "run_validate":
		if probeOnly {
			return fmt.Errorf("probe_only 只读单不许 run_validate（argv 执行不属只读核查）")
		}
		if len(st.Argv) == 0 || st.ExpectExit == nil {
			return fmt.Errorf("run_validate 需 argv + expect_exit")
		}
		out, code, err := e.Env.RunValidate(ctx, st.Argv)
		if out != "" {
			lg.Line("run_validate %v 输出: %s", st.Argv, out)
		}
		if err != nil {
			return fmt.Errorf("run_validate 启动失败: %w", err)
		}
		if code != *st.ExpectExit {
			return fmt.Errorf("run_validate exit=%d，期望 %d", code, *st.ExpectExit)
		}
		return nil

	case "http_probe":
		if st.URL == "" || st.ExpectStatus == nil {
			return fmt.Errorf("http_probe 需 url + expect_status")
		}
		code, err := e.Env.HTTPProbe(ctx, st.URL)
		if err != nil {
			return fmt.Errorf("http_probe %s: %w", st.URL, err)
		}
		lg.Line("http_probe %s → %d", st.URL, code)
		if code != *st.ExpectStatus {
			return fmt.Errorf("http_probe 状态码 %d，期望 %d", code, *st.ExpectStatus)
		}
		return nil

	case "sleep":
		if st.Seconds == nil || *st.Seconds <= 0 || *st.Seconds > SleepMaxSec {
			return fmt.Errorf("sleep 秒数须 1..%d（防无界等待）", SleepMaxSec)
		}
		return e.Env.Sleep(ctx, time.Duration(*st.Seconds)*time.Second)

	case "capture_hash":
		if st.Path == "" {
			return fmt.Errorf("capture_hash 缺 path")
		}
		sum, err := e.Env.CaptureHash(st.Path)
		if err != nil {
			return err
		}
		*captures = append(*captures, st.Path+"=sha256:"+sum)
		lg.Line("capture_hash %s sha256=%s", st.Path, sum)
		return nil

	default:
		return fmt.Errorf("未知 action %q（六值白名单外，SPEC 11.6 不许猜）", st.Action)
	}
}

func legalServiceOp(op string) bool {
	switch op {
	case "start", "stop", "restart", "reload":
		return true
	}
	return false
}

func sortedKeys(m map[string]string) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// landedDigest 落盘证据聚合哈希：sorted(path=sha256) 行集的 sha256（顺序无关、可复算）。
func landedDigest(landed map[string]string) string {
	var sb strings.Builder
	for _, p := range sortedKeys(landed) {
		sb.WriteString(p + "=" + landed[p] + "\n")
	}
	sum := sha256.Sum256([]byte(sb.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ---- orderLogger：单订单日志缓冲（按行截断/总量上限在本地做，分片经 journal 序号分配）----

type orderLogger struct {
	e         *Executor
	orderID   string
	buf       strings.Builder
	total     int64
	truncated bool
}

// Line 记一行（单行 ≤4KB 截断；总量超 5MB 后尾部丢弃并置 truncated 显形位）。
func (l *orderLogger) Line(format string, args ...any) {
	s := fmt.Sprintf(format, args...)
	if len(s) > LogLineMaxBytes {
		s = s[:LogLineMaxBytes] + "…[行截断]"
	}
	line := time.Now().Format("2006-01-02T15:04:05.000Z07:00") + " " + s + "\n"
	if l.total+int64(len(line)) > LogTotalMaxBytes {
		l.truncated = true
		return
	}
	l.buf.WriteString(line)
	l.total += int64(len(line))
}

// Flush 把缓冲按 ≤64KB（在行界切分）分片上报；final=true 且发生过总量截断时末片带 truncated。
func (l *orderLogger) Flush(final bool) error {
	for l.buf.Len() > 0 {
		data := l.buf.String()
		chunk := data
		if len(chunk) > LogShardMaxBytes {
			cut := strings.LastIndex(data[:LogShardMaxBytes], "\n")
			if cut <= 0 {
				cut = LogShardMaxBytes // 单行超片限的兜底硬切（Line 已截 4KB，理论不到此）
			} else {
				cut++ // 含换行
			}
			chunk = data[:cut]
		}
		seq, err := l.e.Journal.AllocShardSeq(l.orderID)
		if err != nil {
			return err
		}
		last := len(chunk) == len(data)
		if err := l.e.Client.SendLogShard(LogShard{
			OrderID: l.orderID, ShardSeq: seq, Content: chunk,
			Truncated: final && last && l.truncated,
		}); err != nil {
			return err
		}
		l.buf.Reset()
		l.buf.WriteString(data[len(chunk):])
	}
	if final && l.truncated && l.total == 0 {
		// 极端：全部行都被总量截断丢弃——仍发一片显形，不许静默无日志。
		seq, err := l.e.Journal.AllocShardSeq(l.orderID)
		if err != nil {
			return err
		}
		return l.e.Client.SendLogShard(LogShard{
			OrderID: l.orderID, ShardSeq: seq,
			Content: "[日志总量超 5MB 上限，尾部截断]\n", Truncated: true,
		})
	}
	return nil
}

// ---- 生产 StepEnv 实现 ----

// writeFileAtomic 临时文件 + 原子改名落盘（禁半截文件；父目录缺失则建 0755）。
func writeFileAtomic(path string, content []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".mibui-order-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// serviceAction systemctl argv 直执（禁 shell）；60s 超时防挂死。
func serviceAction(op, unit string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", op, unit).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// runValidate argv 直执（禁 shell）；120s 超时；返回合并输出与 exit code（启动失败 err 非空）。
func runValidate(ctx context.Context, argv []string) (string, int, error) {
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, argv[0], argv[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return strings.TrimSpace(string(out)), ee.ExitCode(), nil
		}
		return strings.TrimSpace(string(out)), -1, err
	}
	return strings.TrimSpace(string(out)), 0, nil
}

// httpProbe 本地端点探活（只读 GET，10s 超时，不跟随到外站凭据——无凭据头，裸探）。
func httpProbe(ctx context.Context, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	cl := &http.Client{Timeout: 10 * time.Second}
	resp, err := cl.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// captureHash 受管文件 sha256 hex（与 collect 漂移比对同口径）。
func captureHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

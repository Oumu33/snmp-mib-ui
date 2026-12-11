// engine.go —— 部署执行引擎（WP-04；SPEC 10.2.3/10.2.4/10.4）：
//
//	订单—步骤两级状态机 + 检查点续装 + 失败策略（单台停、余机续、整单 partial_failed、
//	不自动回滚已成功主机）+ 主机级并发上限 3（硬顶 5）+ 主机间错峰 + 重试退避 5s→15s→45s。
//	单写者：同主机同时刻只允许一个执行者（per-host 锁；跨订单排队）。
package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	dssvc "mibui-fusion/backend/internal/service/datasources"
	"mibui-fusion/backend/internal/service/reconcile"
	"mibui-fusion/backend/internal/sshx"
)

// 数字写死（SPEC 10.2.4，不许漂移）。
const (
	HostConcurrencyInit = 3 // 主机级并发初始上限
	HostConcurrencyHard = 5 // 硬顶
)

// retryBackoffs 可重试失败三档退避（5s→15s→45s，用尽判失败）。
var retryBackoffs = []time.Duration{5 * time.Second, 15 * time.Second, 45 * time.Second}

// EngineConfig 引擎装配参数（cmd/server 注入）。
type EngineConfig struct {
	ArtifactsRoot      string // 平台侧产物根目录（护栏：产物只许从这里引用）
	DeployRoot         string // 目标机部署根目录（本机靶机 /opt/mibui-testbed）
	MaxHostConcurrency int    // 缺省 3，硬顶 5
	// VerifyVMBaseURL 三步终判证据源（平台侧 VM 查询）基址——R-19b/FT-4 修复。
	// 缺省 http://127.0.0.1:8428（本机共置口径）；多机部署必须按实际 VM 取值覆盖
	// （server.yaml deploy.verify_vm_base_url / 环境变量 MIBUI_VERIFY_VM_BASE_URL）。
	VerifyVMBaseURL string
}

// Engine 部署执行引擎（进程内单例）。
type Engine struct {
	db   *repo.DB
	mk   *masterkey.Manager
	pool *sshx.Pool
	wl   *sshx.SudoWhitelist
	cfg  EngineConfig

	// hostSem 引擎级共享主机信号量（G1 修复，老鲁 P1-1）：SPEC 10.2.4「同时执行的部署目标主机数
	// 初始上限 3，硬顶 5」是对平台全局的约束——信号量原建在 runOrder 内，跨订单无全局闸，
	// 两单各 3 台可同时跑 6 台超硬顶；提为 Engine 级共享后跨订单共享同一上限。
	hostSem chan struct{}
	// stepsMu 整单 steps JSON 读改写互斥（G2 修复，老鲁 P1-2）：同单多台 goroutine 各自
	// 读库-替换本台-整单写回，无锁时读-改-写交错可丢一台进度、续装可能重跑已成功步骤。
	stepsMu sync.Mutex

	// chanOpen 通道开启注入点（单测 fake 通道用；nil=缺省 SSH 通道）。
	chanOpen func(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error)
	// evidence 三步终判证据源（单测注入 fake；nil=平台侧 VM 查询默认实现）。
	evidence EvidenceSource

	mu        sync.Mutex
	active    map[int64]bool // 订单在跑守卫（防同订单双执行）
	rvActive  map[int64]bool // 版本复验在跑守卫（F4 复验入口：同版本同时只许一个复验——reverify.go）
	hostLocks map[int64]*sync.Mutex
	wg        sync.WaitGroup
	stopping  bool

	// taskIDs 订单→任务行 ID 缓存（B4 任务中心；saveSteps 热路径禁逐次查库）。
	taskIDs map[int64]int64
	// cancelFns 订单可取消上下文注册表（B4 取消任务=执行器真停；runOrder/续装共用）。
	cancelFns map[int64]context.CancelFunc

	// configRestorer 件2：配置下发单整单回滚通道（api 层注入 configedit.RollbackLinked；nil=未装配）。
	configRestorer ConfigRestorer
}

func NewEngine(db *repo.DB, mk *masterkey.Manager, pool *sshx.Pool, wl *sshx.SudoWhitelist, cfg EngineConfig) *Engine {
	if cfg.MaxHostConcurrency <= 0 || cfg.MaxHostConcurrency > HostConcurrencyHard {
		cfg.MaxHostConcurrency = HostConcurrencyInit
	}
	if cfg.ArtifactsRoot == "" {
		cfg.ArtifactsRoot = "data/deploy-artifacts"
	}
	if cfg.DeployRoot == "" {
		cfg.DeployRoot = "/opt/mibui-testbed"
	}
	if cfg.VerifyVMBaseURL == "" {
		cfg.VerifyVMBaseURL = defaultVMBaseURL
	}
	// 终判证据源随装配缺省创建（R-19b/FT-4：基址来自配置而非写死）；单测经 SetEvidence
	// 覆盖注入 fake。绕过 NewEngine 直构 Engine（部分测试）时 evidence 仍 nil，
	// verifySlice 兜底按 cfg 现值创建。
	e := &Engine{
		db: db, mk: mk, pool: pool, wl: dockerChownWhitelist(readerGIDWhitelist(unitStageWhitelist(lifecycleWhitelist(wl, cfg.DeployRoot), cfg.DeployRoot), cfg.DeployRoot), cfg.DeployRoot), cfg: cfg,
		evidence: newVMEvidence(cfg.VerifyVMBaseURL),
		hostSem:  make(chan struct{}, cfg.MaxHostConcurrency),
		active:   map[int64]bool{}, rvActive: map[int64]bool{}, hostLocks: map[int64]*sync.Mutex{},
		taskIDs: map[int64]int64{}, cancelFns: map[int64]context.CancelFunc{},
	}
	return e
}

// lifecycleWhitelist 生命周期线白名单装配：在通道缺省白名单上追加部署根前缀限定的清场
// rm 项（uninstall 托管/数据目录——bin|etc 恒删，data|var 按 purge_data）。平台侧参数
// 逐项前缀匹配 + 参数个数上限双闸（越出部署根前缀/多路径在此拒发）；目标机 sudoers
// 授权行同批留痕 内部台账 §21。wl 为 nil（单测）时原样返回。
func lifecycleWhitelist(wl *sshx.SudoWhitelist, deployRoot string) *sshx.SudoWhitelist {
	if wl == nil || deployRoot == "" {
		return wl
	}
	return wl.With(
		sshx.SudoEntry{Cmd: "/usr/bin/rm", Args: []string{"-rf", deployRoot + "/bin/*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/rm", Args: []string{"-rf", deployRoot + "/etc/*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/rm", Args: []string{"-rf", deployRoot + "/data/*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/rm", Args: []string{"-rf", deployRoot + "/var/*"}},
	)
}

// unitStageWhitelist F2 unit 落位 cp 项（PACK2 件五唯一新增白名单项）：源限定
// 部署根 var/unit-stage/mibui-* 前缀、目标限定 /etc/systemd/system/mibui-* 前缀
// （argMatch 尾 * 前缀匹配口径）；与目标机 sudoers 授权行同源，扩项须两处同批改。
func unitStageWhitelist(wl *sshx.SudoWhitelist, deployRoot string) *sshx.SudoWhitelist {
	if wl == nil || deployRoot == "" {
		return wl
	}
	return wl.With(
		sshx.SudoEntry{Cmd: "/usr/bin/cp", Args: []string{deployRoot + "/var/unit-stage/mibui-*", "/etc/systemd/system/mibui-*"}},
	)
}

// DefaultWhitelist 部署动作 sudo 白名单（一份定义；与目标机 /etc/sudoers.d 授权行同源——
// PROGRESS WP-04 T6 登记。禁 ALL=(ALL) ALL；扩项须两处同批改）。
// kill --signal=HUP 系 真机包按 内部台账 §1.6 预登记扩项启用（vmalert reload
// 生效路径；vmalert v1.155.0 已在 真机 在场，启用前 sudoers 同批扩项留痕 内部台账）。
// 生命周期线扩项（2026-11-01 返工书 4；目标机 sudoers 授权行同批留痕 内部台账 §21）：
// disable/daemon-reload 服务卸载、rm -f 限定 /etc/systemd/system/mibui-* 前缀（mibui 单元族）
// ——平台侧参数逐项前缀匹配 + 参数个数上限双闸（rm 多路径/越界路径在此拒发）；
// 目标机 sudoers 通配的宽松性由平台侧第一道闸收紧（残留风险已在台账显形）。
func DefaultWhitelist() *sshx.SudoWhitelist {
	return sshx.NewSudoWhitelist(
		sshx.SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"start", "mibui-*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"stop", "mibui-*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"restart", "mibui-*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"kill", "--signal=HUP", "mibui-*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"enable", "mibui-*"}}, // 部署自启（2026-12-05 立项：此前从不 enable、重启不自启）
		sshx.SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"disable", "mibui-*"}},
		sshx.SudoEntry{Cmd: "/usr/bin/systemctl", Args: []string{"daemon-reload"}}, // daemon-reload（裸形态同样落此表项，无害）
		sshx.SudoEntry{Cmd: "/usr/bin/rm", Args: []string{"-f", "/etc/systemd/system/mibui-*"}},
	)
}

// ArtifactsRoot 产物根目录（api 层产物校验护栏用）。
func (e *Engine) ArtifactsRoot() string { return e.cfg.ArtifactsRoot }

// hostLock 取主机锁（单写者：同主机串行）。
func (e *Engine) hostLock(id int64) *sync.Mutex {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.hostLocks[id] == nil {
		e.hostLocks[id] = &sync.Mutex{}
	}
	return e.hostLocks[id]
}

// Enqueue 异步执行订单（建单后由 api 层调用；同订单防重入）。
// 任务行装配（B4）同步完成——API 响应返回前 deploy_orders.task_id 已回填、事件流 seq=1 已在库。
func (e *Engine) Enqueue(orderID int64) {
	e.mu.Lock()
	if e.stopping || e.active[orderID] {
		e.mu.Unlock()
		return
	}
	e.active[orderID] = true
	e.mu.Unlock()
	var ord *model.DeployOrder
	if o, err := e.db.GetOrder(orderID); err != nil || o == nil {
		log.Printf("[deploy] 订单 %d 任务行装配跳过（订单不可读）: %v", orderID, err)
	} else {
		ord = o
		e.ensureTask(o)
	}
	ctx, done := e.takeCancelCtx(orderID)
	// 下单预热（加速第二层）：与执行线并行预拉镜像，不阻塞、不拦单。
	e.startWarmup(ctx, ord)
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer done()
		defer func() {
			e.mu.Lock()
			delete(e.active, orderID)
			e.mu.Unlock()
		}()
		if err := e.runOrder(ctx, orderID); err != nil {
			log.Printf("[deploy] 订单 %d 执行异常: %v", orderID, err)
		}
	}()
}

// Resume 检查点续装（同订单；SPEC 10.2.3 续装入口与首次执行共用同一状态机）。
// 任务行装配与取消注册同 Enqueue（续装前无任务行的存量订单自此入任务中心）。
func (e *Engine) Resume(orderID int64, actor repo.AuditActor) error {
	o, err := e.db.GetOrder(orderID)
	if err != nil {
		return err
	}
	if o == nil {
		return &UserError{Code: "not_found", Msg: "订单不存在"}
	}
	switch o.Status {
	case model.OrderPartialFail, model.OrderFailed:
		// 可续装终态
	case model.OrderRunning, model.OrderQueued:
		return &UserError{Code: "conflict", Msg: fmt.Sprintf("订单 %d 正在执行（%s），无须续装", orderID, o.Status)}
	case model.OrderSucceeded:
		return &UserError{Code: "conflict", Msg: "订单已全部成功，无失败台可续装"}
	default:
		return &UserError{Code: "conflict", Msg: fmt.Sprintf("订单状态 %s 不可续装", o.Status)}
	}
	e.mu.Lock()
	if e.stopping || e.active[orderID] {
		e.mu.Unlock()
		return &UserError{Code: "conflict", Msg: "订单执行器占用中，稍后再试"}
	}
	e.active[orderID] = true
	e.mu.Unlock()
	e.ensureTask(o)
	ctx, done := e.takeCancelCtx(orderID)
	// B2 恢复后续装重播种：upgrade 单携恢复回执的主机×组件，恢复触点后检查点（停旧/换制/起新）
	// 复位重跑——续装真重投钉定版再终判，禁对已恢复的旧版进程空转判成功（expected_version 污染）。
	// 须在 ResumeReset 之前做：复位会把失败步 Detail（恢复回执载体）清空，后做就读不到回执了。
	reseeded, err := e.reseedRestoredUpgradeSteps(orderID)
	if err != nil {
		done()
		e.mu.Lock()
		delete(e.active, orderID)
		e.mu.Unlock()
		return err
	}
	reset, err := e.db.ResumeReset(orderID, actor)
	if err != nil {
		done()
		e.mu.Lock()
		delete(e.active, orderID)
		e.mu.Unlock()
		return err
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		defer done()
		defer func() {
			e.mu.Lock()
			delete(e.active, orderID)
			e.mu.Unlock()
		}()
		log.Printf("[deploy] 订单 %d 检查点续装：复位 %d 个失败步骤（已成功检查点保留；恢复重播种 %d 步）", orderID, reset, reseeded)
		if err := e.runOrder(ctx, orderID); err != nil {
			log.Printf("[deploy] 订单 %d 续装异常: %v", orderID, err)
		}
	}()
	return nil
}

// ReconcileInterrupted 启动对账（10.4.4 会话中断语义的落地）：执行器进程重启后，
// 上个进程遗留 queued/running 的订单如实判失败（running 步骤=中断），检查点保留可续装。
func (e *Engine) ReconcileInterrupted() {
	orders, _, err := e.db.ListOrders("", 1, 200)
	if err != nil {
		log.Printf("[deploy] 启动对账查询失败: %v", err)
		return
	}
	for _, o := range orders {
		if o.Status != model.OrderQueued && o.Status != model.OrderRunning {
			continue
		}
		var steps model.OrderSteps
		if err := json.Unmarshal(o.Steps, &steps); err != nil {
			log.Printf("[deploy] 启动对账：订单 %d steps 解析失败 %v", o.ID, err)
			continue
		}
		changed := false
		for hi := range steps.Hosts {
			h := &steps.Hosts[hi]
			for si := range h.Steps {
				s := &h.Steps[si]
				if s.Status == model.StepRunning {
					s.Status = model.StepFailed
					s.ErrorClass = stepFailureClass(s.Stage)
					s.Error = "执行器进程重启中断（启动对账如实判失败；检查点续装可复跑）"
					s.FinishedAt = nowPtr()
					changed = true
				}
			}
			if h.Status == model.HostRunRunning || h.Status == model.HostRunPending {
				h.Status = model.HostRunFailed
				h.FailureClass = model.FailEnvPreflight
				h.FailureMsg = "执行器重启中断（非预检失败；分类占位为环境类，精确原因见步骤回执）"
				changed = true
			}
		}
		if !changed {
			// queued 无步骤进度：直接落 failed
			_ = e.db.TransitionOrder(o.ID, o.Status, model.OrderFailed)
			e.syncReconciledTask(o.ID)
			log.Printf("[deploy] 启动对账：订单 %d（%s）判失败（执行器重启，未产生步骤进度）", o.ID, o.Status)
			continue
		}
		b, _ := json.Marshal(steps)
		_ = e.db.SaveOrderSteps(o.ID, b)
		final := aggregateStatus(steps.Hosts)
		_ = e.db.TransitionOrder(o.ID, o.Status, final)
		e.syncReconciledTask(o.ID)
		log.Printf("[deploy] 启动对账：订单 %d（%s）中断判终态 %s，检查点已保留可续装", o.ID, o.Status, final)
	}
}

// syncReconciledTask 启动对账后的任务行同步（只同步既有任务行——B4 前存量订单不回填任务行；
// 上进程崩溃遗留的 running 任务由此落终态，禁永久「执行中」——SPEC 3.6 巡检兜底语义）。
func (e *Engine) syncReconciledTask(orderID int64) {
	taskID, err := e.db.OrderTaskID(orderID)
	if err != nil || taskID == 0 {
		return
	}
	e.rememberTaskID(orderID, taskID)
	o, err := e.db.GetOrder(orderID)
	if err != nil || o == nil {
		return
	}
	taskStatus, ok := model.OrderTaskStatus(o.Status)
	if !ok {
		return
	}
	result := mustJSON(map[string]any{
		"order_id": orderID, "order_final": o.Status,
		"note": "执行器进程重启中断（启动对账如实判终态；检查点续装可复跑）",
	})
	if _, _, err := e.db.SyncOrderTask(taskID, taskStatus, 100, true, result, nil); err != nil {
		log.Printf("[deploy] 订单 %d 对账任务同步失败: %v", orderID, err)
	}
}

// Shutdown 优雅退出（等在跑订单收尾由调用方超时控制；进程退出后遗留单由启动对账接管）。
func (e *Engine) Shutdown() {
	e.mu.Lock()
	e.stopping = true
	e.mu.Unlock()
	e.pool.ShutdownAll()
}

// ---- 执行主流程 ----

func (e *Engine) runOrder(ctx context.Context, orderID int64) (err error) {
	// panic 隔离（下发链与本函数的同步段）：内部错误转错误返回并尽力把订单
	// 落 failed 终态，禁击穿进程、禁留永挂 running 的订单（2026-11-26 活验实锤）。
	defer func() {
		if r := recover(); r != nil {
			_ = e.db.TransitionOrder(orderID, model.OrderRunning, model.OrderFailed)
			e.syncTaskTerminal(orderID)
			log.Printf("[deploy] 订单 %d panic 已隔离: %v", orderID, r)
			err = fmt.Errorf("订单 %d 执行内部错误（panic 已隔离）: %v", orderID, r)
		}
	}()
	o, err := e.db.GetOrder(orderID)
	if err != nil {
		return err
	}
	if o == nil {
		return fmt.Errorf("订单 %d 不存在", orderID)
	}
	// 下发单（config_update/rollback）走下发执行链——同一订单/状态机/回执体系（SPEC 10.3）。
	// 件2：部署单整单回滚单（order_type=rollback 且 rollback_kind=deploy_order）走部署执行链
	// （以上一版为目标的反向升级），不进下发链。
	if o.OrderType == model.OrderTypeConfigUpdate || (o.OrderType == model.OrderTypeRollback && !IsDeployRollbackOrder(o)) {
		err := e.runDispatchOrder(ctx, o)
		e.syncTaskTerminal(orderID)
		return err
	}
	var plan model.OrderTargetPlan
	if err := json.Unmarshal(o.Targets, &plan); err != nil {
		return fmt.Errorf("订单 %d targets 解析失败: %w", orderID, err)
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		return fmt.Errorf("订单 %d steps 解析失败: %w", orderID, err)
	}
	from := o.Status
	if from == model.OrderQueued || from == model.OrderPartialFail || from == model.OrderFailed {
		if err := e.db.TransitionOrder(orderID, from, model.OrderRunning); err != nil {
			return fmt.Errorf("订单 %d 状态迁移失败: %w", orderID, err)
		}
	}
	e.syncTaskRunning(orderID)
	// 取消在起跑前生效：不再迁移任何主机，余量如实收尾（不冒充执行）
	if ctx.Err() != nil {
		e.markCancelledHosts(orderID, &steps, 0)
		_ = e.db.TransitionOrder(orderID, model.OrderRunning, model.OrderFailed)
		e.syncTaskTerminal(orderID)
		log.Printf("[deploy] 订单 %d 起跑前已取消（执行器真停：步骤未动）", orderID)
		return nil
	}
	sem := e.hostSem // 引擎级共享（G1：跨订单共享同一并发上限，SPEC 10.2.4 全局约束）
	var wg sync.WaitGroup
	for i := range steps.Hosts {
		hr := &steps.Hosts[i]
		wg.Add(1)
		go func(i int, hr *model.HostRun) {
			defer wg.Done()
			// 主机间启动梯度错峰（10.2.4：各台错峰启动，禁同相位齐发）
			time.Sleep(time.Duration(i) * hostStartGap * time.Second)
			if ctx.Err() != nil {
				return // 已取消：该台不占用并发额度，终局统一收尾
			}
			sem <- struct{}{}
			defer func() { <-sem }()
			lock := e.hostLock(hr.HostID)
			lock.Lock()
			defer lock.Unlock()
			e.runHost(ctx, o, &plan, hr)
		}(i, hr)
	}
	wg.Wait()
	// 取消后的余量收尾：ctx 已撤而未执行到的台如实落「未起跑」（不冒充成功/失败）
	if ctx.Err() != nil {
		var fresh model.OrderSteps
		if o2, err := e.db.GetOrder(orderID); err == nil && json.Unmarshal(o2.Steps, &fresh) == nil {
			e.markCancelledHosts(orderID, &fresh, len(fresh.Hosts)) // 仅补漏标记（已在场的台由 runHost 自行收口）
		}
	}
	// 整单终态（全成 succeeded / 部分成 partial_failed / 全败 failed）
	final := aggregateStatus(steps.Hosts)
	if plan.RollbackKind == model.RollbackKindDeployOrder && final == model.OrderSucceeded {
		final = model.OrderRolledBack // 件2：整单回滚单全成终态 rolled_back（SPEC 10.3 回滚订单口径，同下发链回滚单）
	}
	// 执行结果回写实例面（execute 模式且整单成功的主机；失败主机不动实例状态——unknown 不涂绿）。
	// 回写必须先于终态落库：终态一旦可见，实例置态/图节点移除/纳管退出/销账审计
	// 必须已全量落盘——否则消费者（页面/接口/对账）读到 succeeded 却见不到回写结果，
	// 全包并行下 TestRetireDefaultKeepsDataAndWritesOff 偶发「销账审计为空」即此竞态
	// （PACK3 件三定位：终态先行发布、回写在后，测试与真实消费者同踩）。
	if plan.ExecMode == model.ExecModeExec {
		for i := range steps.Hosts {
			if steps.Hosts[i].Status == model.HostRunSucceeded {
				if plan.RollbackKind == model.RollbackKindDeployOrder {
					e.writeBackRollbackInstances(&plan, &steps.Hosts[i]) // 件2：逐主机×组件回写上一版版本
					continue
				}
				switch plan.OrderType {
				case model.OrderTypeUpgrade:
					e.writeBackUpgradeInstances(&plan, &steps.Hosts[i])
				case model.OrderTypeUninstall:
					e.writeBackUninstallInstances(o, &plan, &steps.Hosts[i])
				default:
					e.writeBackInstances(o, &plan, &steps.Hosts[i])
				}
			}
		}
	}
	if err := e.db.TransitionOrder(orderID, model.OrderRunning, final); err != nil {
		return err
	}
	e.syncTaskTerminal(orderID)
	e.finishAudit(orderID, final, steps.Hosts)
	// F-2 产生方接线（deploy 路；SPEC B17）：整单真实失败终态落站内事件一行（内容三要素=
	// 订单号/组件/失败原因，不记凭据）。起跑前取消不发（取消非判败——该分支自行收尾）；
	// 启动对账中断判败属对账口径，不发事件；下发单（config_update/rollback）事件面随
	// B17/B7 批次接线（dispatch_rollback.go 双败挂起注记既有登记），不在本批。
	if final == model.OrderFailed || final == model.OrderPartialFail {
		e.emitDeployFailureEvent(orderID, final, &plan)
	}
	// 件2/件5 收口：升级带配置的版本状态机收尾、整单回滚收口、升级判败恢复未达成时自动建回滚单。
	// （逐主机回写已在终态落库之前完成，见上；此处只留依赖终态的收尾动作。）
	if plan.ExecMode == model.ExecModeExec {
		e.finishLifecycleExtras(o, &plan, steps.Hosts, final)
	}
	log.Printf("[deploy] 订单 %d 终态 %s（模式 %s，主机 %d 台）", orderID, final, plan.ExecMode, len(steps.Hosts))
	return nil
}

// aggregateStatus 整单终态聚合。
func aggregateStatus(hosts []model.HostRun) string {
	succ, failed := 0, 0
	for _, h := range hosts {
		switch h.Status {
		case model.HostRunSucceeded:
			succ++
		case model.HostRunFailed, model.HostRunSkipped:
			failed++
		}
	}
	switch {
	case failed == 0 && succ == len(hosts) && len(hosts) > 0:
		return model.OrderSucceeded
	case succ == 0 && failed == len(hosts) && len(hosts) > 0:
		return model.OrderFailed
	default:
		return model.OrderPartialFail
	}
}

// runHost 单台执行：预检 → 逐步骤（检查点=已成功步骤；失败停该台余步骤 skipped）。
func (e *Engine) runHost(ctx context.Context, o *model.DeployOrder, plan *model.OrderTargetPlan, hr *model.HostRun) {
	// panic 隔离：单台执行的内部错误只判败该台并如实落账，禁拖垮进程与整单
	// （2026-11-26 第八轮复审活验实锤：PutFile 裸文件名 panic 曾击穿进程、订单永挂 running）。
	defer func() {
		if r := recover(); r != nil {
			hr.Status = model.HostRunFailed
			hr.FailureClass = model.FailInternal
			hr.FailureMsg = fmt.Sprintf("执行内部错误（panic 已隔离）: %v", r)
			e.markHostSteps(hr, model.StepFailed, hr.FailureMsg)
			_ = e.saveSteps(o.ID, hr)
			log.Printf("[deploy] 订单 %d 主机 %d panic 已隔离判败: %v", o.ID, hr.HostID, r)
		}
	}()
	hr.Status = model.HostRunRunning
	_ = e.saveSteps(o.ID, hr)
	// 执行令牌仲裁闸（WP-10 缺口 A-4 SSH 同查，SPEC 11.8 防双写②——平台 SSH 写通路开工前同查
	// 令牌行，他通道持牌未过期直接拒单；DB 读失败 fail-closed 拒单不冒进；dry-run 无主机写动作
	// 豁免+注记显形不冒充执行。ssh_fallback 在牌=已授权改道态放行——held_by_self）。
	if plan.ExecMode != model.ExecModeDryRun {
		allow, verdict, terr := e.db.ArbitrateExecWrite(hr.HostID, repo.ExecTokenHolderSSH, 0, time.Now().UTC().UnixMilli())
		if terr != nil || !allow {
			detail := "verdict=" + verdict
			if terr != nil {
				detail = "仲裁闸读取失败（fail-closed）: " + terr.Error()
			} else if t, _ := e.db.ActiveExecToken(hr.HostID); t != nil {
				detail = fmt.Sprintf("持牌者=%s epoch=%d expires_at=%d（%s）", t.Holder, t.Epoch, t.ExpiresAt, verdict)
			}
			hr.Preflight = []model.PreflightItem{{Check: "exec_token_arbitration", Result: "fail",
				Detail: "执行令牌仲裁拦截: " + detail}}
			hr.Status = model.HostRunFailed
			hr.FailureClass = model.FailEnvPreflight
			hr.FailureMsg = "执行令牌仲裁拦截（" + detail + "）：单写者纪律（SPEC 11.8）——他通道持牌未过期，" +
				"先经任务中心人工接管（POST /api/exec-tokens/:hostId/takeover）或等租约到期"
			e.markHostSteps(hr, model.StepSkipped, "执行令牌仲裁拦截（落地前拒单：主机未动，不涉回滚）")
			_ = e.saveSteps(o.ID, hr)
			log.Printf("[deploy] 订单 %d 主机 %d 执行令牌仲裁拦截: %s", o.ID, hr.HostID, detail)
			return
		}
	}
	// 通道材料（每台一次）：SSH 凭据解密只驻内存（DecryptWithAudit 强制审计）；
	// chanOpen 为单测注入点（fake 通道；生产恒 nil→SSH 通道）
	open := e.chanOpen
	if open == nil {
		open = e.channelForHost
	}
	ch, closeCh, err := open(ctx, hr)
	if err != nil {
		if ctx.Err() != nil {
			// 取消而非通道故障：取消语境收尾（「通道材料不可用」的误导性措辞不冒充真因）
			hr.Status = model.HostRunFailed
			hr.FailureMsg = "任务取消（用户取消：执行器真停）"
			e.markHostSteps(hr, model.StepSkipped, "任务已取消")
			_ = e.saveSteps(o.ID, hr)
			return
		}
		hr.Preflight = []model.PreflightItem{{Check: "channel_ready", Result: "fail",
			Detail: "通道材料不可用（凭据/指纹/网络）: " + err.Error()}}
		hr.Status = model.HostRunFailed
		hr.FailureClass = model.FailEnvPreflight
		hr.FailureMsg = err.Error()
		e.markHostSteps(hr, model.StepSkipped, "预检未过（通道材料不可用）")
		_ = e.saveSteps(o.ID, hr)
		return
	}
	defer closeCh()
	// docker 能力探测回写（混合部署线任务 1：部署预检时经 SSH 检测回写 hosts.docker_version；
	// 每台一次、结果三态如实落库——探测失败不拦单，systemd 通道不依赖 docker）
	e.ProbeDockerAndWriteback(ctx, ch, hr.HostID)
	// 预检（SPEC 10.2.2 六项；真实通道执行，dry-run 同样真预检）
	// RequireRuntime：计划含 docker 通道组件时 ⑥ 缺席即 fail（docker 通道跑不起来）
	deps := e.preflightDeps(plan)
	deps.RequireRuntime = PlanHasDocker(plan)
	// R-19a（rocky-verify §6① 方向二：豁免扩展）：检查点续装端口豁免——本台 start_stop
	// 检查点已成功 ⇒ 本单启动的服务仍在场（检查点不重跑、续装链无停服步），计划端口在
	// 预检时点被本单自己持有=预期态。否则续装预检 port_conflict 判败 vs 健康步终判要进程活
	// 构成死结（真机校验台账 §22.3 单 9 形态：health_check_failed 判败单永不可 resume 过）。
	// 若实为第三方进程占用，复位重跑的健康检查会如实判败——预检不冒充无占用。
	// 首跑全 pending 豁免集为空 → 既有 install 口径逐位零回归。
	for port, reason := range resumeExpectedOccupied(plan, hr) {
		if deps.ExpectedOccupied == nil {
			deps.ExpectedOccupied = map[int]string{}
		}
		if _, exists := deps.ExpectedOccupied[port]; !exists {
			deps.ExpectedOccupied[port] = reason
		}
	}
	items, ok := RunPreflight(ctx, ch, deps)
	hr.Preflight = items
	if !ok {
		if ctx.Err() != nil {
			// 预检中途取消：非预检失败——取消语境收尾（预检回执仍如实留库）
			hr.Status = model.HostRunFailed
			hr.FailureMsg = "任务取消（用户取消：执行器真停，预检中断）"
			e.markHostSteps(hr, model.StepSkipped, "任务已取消")
			_ = e.saveSteps(o.ID, hr)
			return
		}
		hr.Status = model.HostRunFailed
		hr.FailureClass = model.FailEnvPreflight
		hr.FailureMsg = "部署预检未过（逐项回执见 preflight；该台单独停，不拖垮整单）"
		e.markHostSteps(hr, model.StepSkipped, "预检未过")
		_ = e.saveSteps(o.ID, hr)
		return
	}
	// 逐步骤
	for si := range hr.Steps {
		s := &hr.Steps[si]
		if s.Status == model.StepSucceeded || s.Status == model.StepSkipped {
			continue // 检查点与显式跳过不重跑
		}
		// 取消（B4）：本步未起跑即撤——余步如实 skipped（不冒充成功/失败）
		if ctx.Err() != nil {
			for j := si; j < len(hr.Steps); j++ {
				if hr.Steps[j].Status == model.StepPending || hr.Steps[j].Status == model.StepRunning {
					hr.Steps[j].Status = model.StepSkipped
					hr.Steps[j].Detail = mustJSON(map[string]string{"note": "任务已取消（用户取消：执行器真停，本步未起跑）"})
				}
			}
			hr.Status = model.HostRunFailed
			hr.FailureMsg = "任务取消（用户取消：执行器真停）"
			_ = e.saveSteps(o.ID, hr)
			return
		}
		s.Status = model.StepRunning
		s.StartedAt = nowPtr()
		_ = e.saveSteps(o.ID, hr)
		detail, designSkip, runErr := e.execStep(ctx, ch, o, plan, hr, s)
		s.FinishedAt = nowPtr()
		s.Detail = detail
		if runErr != nil {
			if ctx.Err() != nil {
				// 在途步骤被取消中止：取消语境收尾（非五分类失败——ErrorClass 留空 + 明文注记）
				s.Status = model.StepFailed
				s.Error = "任务取消中断（执行器真停；非五分类失败——用户取消）"
				hr.Status = model.HostRunFailed
				hr.FailureMsg = "任务取消（用户取消：执行器真停）"
				for j := si + 1; j < len(hr.Steps); j++ {
					if hr.Steps[j].Status == model.StepPending || hr.Steps[j].Status == model.StepRunning {
						hr.Steps[j].Status = model.StepSkipped
						hr.Steps[j].Detail = mustJSON(map[string]string{"note": "任务已取消（用户取消：执行器真停）"})
					}
				}
				_ = e.saveSteps(o.ID, hr)
				e.recordStartedInstancesOnFail(o, plan, hr)
				return
			}
			s.Status = model.StepFailed
			s.ErrorClass = stepFailureClass(s.Stage)
			s.Error = runErr.Error()
			// 生命周期线 upgrade：换制后（含换制步）判败 → 引擎内恢复旧版二进制并留痕
			//（不经回滚端点——用户红线；恢复回执并入失败步骤 Detail，事件流/审计同落）。
			// dry-run 无副作用不恢复。
			// 件5：带过去的配置先写回升级前内容（旧版二进制重起前），再恢复旧版二进制；
			// 件2 整单回滚单同链（回滚判败=恢复到回滚前状态）。
			if isUpgradeExec(o, plan) && lifecycleRestoreStages()[s.Stage] &&
				plan.ExecMode != model.ExecModeDryRun {
				cfgReceipt := e.restoreUpgradeConfigOnFail(ctx, ch, plan, hr, s)
				s.Detail = e.upgradeRestore(ctx, ch, o, plan, hr, s)
				if cfgReceipt != nil {
					s.Detail = withConfigRestoreReceipt(s.Detail, cfgReceipt)
				}
			}
			//  夜莺成组：安装判败整组回滚（不留半成品）——与 lifecycle 判败恢复同位：
			// 回执并入失败步骤 Detail，不经回滚端点，订单状态仍为失败。
			if nightingaleGroupRollbackNeeded(o, plan) {
				s.Detail = e.nightingaleGroupRollback(ctx, ch, plan, hr, s, s.Detail)
			}
			hr.Status = model.HostRunFailed
			hr.FailureClass = s.ErrorClass
			hr.FailureMsg = fmt.Sprintf("步骤 %d（%s/%s）失败：%s", s.Seq, s.Stage, s.Action, runErr.Error())
			// 单台停：余步骤 skipped；已成功步骤保留为检查点
			for j := si + 1; j < len(hr.Steps); j++ {
				if hr.Steps[j].Status == model.StepPending || hr.Steps[j].Status == model.StepRunning {
					hr.Steps[j].Status = model.StepSkipped
					hr.Steps[j].Detail = mustJSON(map[string]string{"note": "该台前序步骤失败停执行（单台停、余机续——SPEC 10.2.3）"})
				}
			}
			_ = e.saveSteps(o.ID, hr)
			// F-D4 关联缺陷：服务已起后判败（健康检查等），容器在场却无实例行——
			// 先留痕 unknown，组回滚/退役才能凭行清容器（不留痕即组 26 的 0 退役单）。
			e.recordStartedInstancesOnFail(o, plan, hr)
			return
		}
		if designSkip {
			s.Status = model.StepSkipped // 设计性跳过如实显形（不冒充成功；续装复位后重跑再推导）
		} else {
			s.Status = model.StepSucceeded
			s.Checkpoint = true // 检查点标记（续装从失败步重跑，检查点不重跑）
		}
		_ = e.saveSteps(o.ID, hr)
	}
	hr.Status = model.HostRunSucceeded
	_ = e.saveSteps(o.ID, hr)
}

// execStep 单步执行（按 stage 与执行模式分派；dry-run 真预检+只读动作，副作用步显式 skipped）。
// 返回（回执, 设计性跳过?, 错误）：设计性跳过落 skipped 状态（不冒充成功），其余成功落检查点。
func (e *Engine) execStep(ctx context.Context, ch sshx.Channel, o *model.DeployOrder,
	plan *model.OrderTargetPlan, hr *model.HostRun, s *model.OrderStep) (json.RawMessage, bool, error) {

	dry := plan.ExecMode == model.ExecModeDryRun
	switch s.Stage {
	case model.StagePreflight:
		return nil, false, nil // 预检已在 runHost 统一执行（步骤位记录整体结果）
	case model.StageBinaryBackup:
		// 生命周期线 upgrade：旧版二进制备份（恢复锚点；无锚点拒绝盲升级）
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不落备份（副作用步骤显式跳过；旧版在场探测归预检）"}), true, nil
		}
		if ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			detail, err := e.stepBinaryBackupDocker(ctx, ch, plan, hr, s)
			return detail, false, err
		}
		detail, err := e.stepBinaryBackup(ctx, ch, hr, s)
		return detail, false, err
	case model.StageServiceStop:
		// 生命周期线 upgrade/uninstall：停旧版（未在跑如实注记）
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不停服（副作用步骤显式跳过）"}), true, nil
		}
		// ：docker 通道升级停服=compose stop（容器保留待重建）。
		if o != nil && o.OrderType == model.OrderTypeUpgrade && ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			detail, err := e.stepServiceStopDockerUpgrade(ctx, ch, plan, s)
			return detail, false, err
		}
		// 件4：docker 通道卸载停服=docker compose down
		if o != nil && o.OrderType == model.OrderTypeUninstall && ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			detail, err := e.stepServiceStopDocker(ctx, ch, plan, s)
			return detail, false, err
		}
		detail, err := e.stepServiceStop(ctx, ch, plan, s)
		return detail, false, err
	case model.StageBinarySwap:
		// 生命周期线 upgrade：投递新版二进制+远端哈希对账（与产物投递同实现同重试口径）
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不投递（副作用步骤显式跳过；锁定摘要对账建单闸已过）"}), true, nil
		}
		// ：docker 通道换版=拉新镜像＋compose 按目标钉版重渲（无二进制产物）。
		if ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			detail, err := e.stepBinarySwapDocker(ctx, ch, o, plan, hr, s)
			return detail, false, err
		}
		art, ok := artifactFor(plan, hr.HostID, s.ComponentKey) // 件2：整单回滚单按逐主机项取上一版产物
		if !ok {
			return nil, false, fmt.Errorf("组件 %s 无产物引用（升级单 execute 模式建单闸要求登记）", s.ComponentKey)
		}
		detail, err := e.stepArtifact(ctx, ch, o, plan, hr, s, art, dry)
		return detail, false, err
	case model.StageUnitRemove:
		// 生命周期线 uninstall：disable+删 mibui-*.service+daemon-reload（sudo 白名单内）
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不动单元（副作用步骤显式跳过）"}), true, nil
		}
		// 件4：docker 通道无 systemd 单元——本阶段位删 compose 文件目录
		if ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			detail, err := e.stepComposeRemove(ctx, ch, plan, s)
			return detail, false, err
		}
		detail, err := e.stepUnitRemove(ctx, ch, plan, s)
		return detail, false, err
	case model.StageFileClean:
		// 生命周期线 uninstall：清托管目录；数据目录按 purge_data 口径
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不清场（副作用步骤显式跳过；数据目录口径随单明示）"}), true, nil
		}
		detail, err := e.stepFileClean(ctx, ch, o, plan, s)
		return detail, false, err
	case model.StageOrphanReclaim:
		// ZV392 缺口3：失败单孤儿容器回收（整单回滚单专用段；dry-run 只读不回收）。
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不回收容器（副作用步骤显式跳过）"}), true, nil
		}
		detail, err := e.stepReclaimOrphans(ctx, ch, plan, hr, s)
		return detail, false, err
	case model.StageImageFetch:
		// docker 通道（混合部署线）：镜像按版本库锁定摘要拉取+RepoDigests 核验（无 local_file 产物）
		//  夜莺成组：n9e＋mysql＋redis 三件逐件按锁定摘要拉取核验（组伴生摘要=组伴生台账）。
		if s.ComponentKey == "nightingale" && plan.NightingaleGroup != nil && (ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker || plan.NightingaleGroup.Companion) {
			if dry {
				return mustJSONRaw(map[string]string{"note": "dry-run：不拉取镜像（副作用步骤显式跳过；锁定摘要核验建单闸已过）"}), true, nil
			}
			detail, err := e.stepImageFetchNightingaleGroup(ctx, ch, o, plan, hr, s)
			if err != nil || !plan.NightingaleGroup.Companion {
				return detail, false, err
			}
			// systemd 伴生模式同一步再投递 n9e 二进制产物（伴生镜像＋本体二进制缺一不可）。
			art, ok := plan.Artifacts[s.ComponentKey]
			if !ok {
				return detail, false, fmt.Errorf("夜莺 systemd 伴生模式无二进制产物引用")
			}
			artDetail, aerr := e.stepArtifact(ctx, ch, o, plan, hr, s, art, dry)
			if aerr != nil {
				return detail, false, aerr
			}
			return mustJSONRaw(map[string]any{"companion_images": json.RawMessage(detail), "artifact": json.RawMessage(artDetail)}), false, nil
		}
		if ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			if dry {
				return mustJSONRaw(map[string]string{"note": "dry-run：不拉取镜像（副作用步骤显式跳过；锁定摘要核验建单闸已过）"}), true, nil
			}
			detail, err := e.stepImageFetchDocker(ctx, ch, o, plan, hr, s)
			return detail, false, err
		}
		art, ok := plan.Artifacts[s.ComponentKey]
		if !ok {
			if dry {
				return mustJSONRaw(map[string]string{"note": "dry-run 无产物引用（计划核验单），本步如实跳过；execute 模式必须登记产物"}), true, nil
			}
			return nil, false, fmt.Errorf("组件 %s 无产物引用（建单时必须登记 local_file 产物或显式无产物说明）", s.ComponentKey)
		}
		detail, err := e.stepArtifact(ctx, ch, o, plan, hr, s, art, dry)
		return detail, false, err
	case model.StageRenderConfig:
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不落盘（副作用步骤显式跳过，预检与产物核验为真）"}), true, nil
		}
		// 件5 升级带配置 / 件2 整单回滚写回旧配置：先备份现文件（判败恢复锚点）再按版本落盘
		// docker 通道（混合部署线）：配置与 systemd 同源落盘 + 引擎生成 docker-compose.yml 落盘
		detail, rerr := func() (json.RawMessage, error) {
			if ref := configStepFor(plan, hr.HostID, s.ComponentKey); ref != nil && isUpgradeExec(o, plan) {
				return e.stepUpgradeConfig(ctx, ch, o, plan, s, *ref)
			}
			//  夜莺成组：配置（cred:// 回填 0600）＋组 mysql 环境文件（0600）＋一单三服务 compose 落盘
			if s.ComponentKey == "nightingale" && plan.NightingaleGroup != nil && (ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker || plan.NightingaleGroup.Companion) {
				return e.stepRenderConfigNightingaleGroup(ctx, ch, o, plan, s, hr)
			}
			if ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
				return e.stepRenderConfigDocker(ctx, ch, o, plan, s, hr.HostID, hr)
			}
			return e.stepDeployConfig(ctx, ch, o, plan, s, hr.HostID)
		}()
		if rerr != nil {
			return detail, false, rerr
		}
		// 件⑩ grafana 数据源 provisioning：有关联才附带落盘（双通道同位），
		// 失败即整步失败——不许主配置成功了就假装 provisioning 也下发了。
		if s.ComponentKey == "grafana" {
			pDetail, perr := e.stepGrafanaProvisioning(ctx, ch, plan, hr.HostID, ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker)
			if perr != nil {
				return detail, false, perr
			}
			if pDetail != nil {
				var m map[string]any
				if json.Unmarshal(detail, &m) == nil {
					m["grafana_provisioning"] = json.RawMessage(pDetail)
					if merged, merr := json.Marshal(m); merr == nil {
						detail = merged
					}
				}
			}
		}
		return detail, false, nil
	case model.StageStartStop:
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：不启动服务（副作用步骤显式跳过）"}), true, nil
		}
		// docker 通道（混合部署线）：docker compose up -d + inspect 运行态复核
		//  夜莺成组：一单三服务整组起＋三容器逐件复核（任一未运行=整组启动失败）。
		if s.ComponentKey == "nightingale" && plan.NightingaleGroup != nil && (ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker || plan.NightingaleGroup.Companion) {
			detail, serr := e.stepServiceStartNightingaleGroup(ctx, ch, plan, s)
			if serr != nil || !plan.NightingaleGroup.Companion {
				return detail, false, serr
			}
			// systemd 伴生模式：等伴生 MySQL/Redis 回环端口就绪（首启初始化数十秒），再起 n9e unit。
			// MySQL 真就绪判据=容器内 mysqladmin ping（端口开≠可登录，首启初始化期 EOF）。
			{
				deadline := time.Now().Add(240 * time.Second)
				for {
					r, rerr := ch.Run(ctx, "/usr/bin/docker exec mibui-nightingale-mysql mysqladmin ping -h127.0.0.1 --silent", sshx.RunOpts{Timeout: 15 * time.Second})
					if rerr == nil && r != nil && r.ExitCode == 0 {
						break
					}
					if time.Now().After(deadline) {
						return detail, false, fmt.Errorf("伴生 MySQL 240s 未就绪（mysqladmin ping）")
					}
					time.Sleep(3 * time.Second)
				}
			}
			for _, addr := range []string{"127.0.0.1/6379"} {
				deadline := time.Now().Add(180 * time.Second)
				for {
					r, rerr := ch.Run(ctx, "/bin/bash -c 'timeout 3 /bin/bash -c \"exec 3<>/dev/tcp/"+addr+"\"' 2>/dev/null; echo exit=$?", sshx.RunOpts{Timeout: 10 * time.Second})
					if rerr == nil && r != nil && r.ExitCode == 0 {
						break
					}
					if time.Now().After(deadline) {
						return detail, false, fmt.Errorf("伴生服务 %s 180s 未就绪", addr)
					}
					time.Sleep(3 * time.Second)
				}
			}
			unitDetail, uerr := e.stepServiceStart(ctx, ch, plan, hr.HostID, s)
			if uerr != nil {
				return detail, false, uerr
			}
			merged := map[string]any{"companion": json.RawMessage(detail), "unit": json.RawMessage(unitDetail),
				"note": "夜莺 systemd 伴生模式：MySQL/Redis 隐藏伴生随单关联部署（回环端口），n9e 本体 systemd unit"}
			return mustJSONRaw(merged), false, nil
		}
		if ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			detail, serr := e.stepServiceStartDocker(ctx, ch, plan, s)
			return detail, false, serr
		}
		detail, err := e.stepServiceStart(ctx, ch, plan, hr.HostID, s)
		return detail, false, err
	case model.StageHealthCheck:
		if dry {
			return mustJSONRaw(map[string]string{"note": "dry-run：无运行实例，健康检查跳过（不冒充验证）"}), true, nil
		}
		// docker 通道进程级判活（health_probe.type=process 的注册语义同位：inspect State.Running）
		if ChannelFor(plan, s.ComponentKey) == model.DeployModeDocker {
			if comp, ok := plan.Components[s.ComponentKey]; ok && comp.HealthProbe.Type == "process" {
				detail, herr := e.healthCheckProcessDocker(ctx, ch, plan, s)
				return detail, false, herr
			}
		}
		//  夜莺成组：组健康三面（mysql/redis TCP＋n9e HTTP）——任一面未过整组不涂绿。
		if s.ComponentKey == "nightingale" && plan.NightingaleGroup != nil {
			detail, herr := e.stepHealthCheckNightingaleGroup(ctx, ch, plan, s)
			return detail, false, herr
		}
		detail, err := e.stepHealthCheck(ctx, ch, plan, s)
		return detail, false, err
	case model.StageDataVerify:
		//  夜莺成组：部署完成闸（execute install）——④默认口令强制改＋⑤VM 数据源自动登记。
		// 任一环失败部署判败（未改不算部署完成；登记失败不涂绿）；dry-run 无运行实例维持设计性跳过。
		if o.OrderType == model.OrderTypeInstall && nightingaleGroupNeeded(plan) && plan.ExecMode == model.ExecModeExec {
			detail, verr := e.stepVerifyNightingaleGroup(ctx, ch, o, plan, hr, s)
			return detail, false, verr
		}
		// 生命周期线 upgrade：三步终判第三步——数据面按组件性质抽验（http 组件拉样本 /
		// process 组件查注册端口在听）；install 维持既有设计性跳过（数据面验证随下发/采集链）。
		if isUpgradeExec(o, plan) {
			if dry {
				return mustJSONRaw(map[string]string{"note": "dry-run：无新版运行实例，数据面抽验跳过（不冒充验证）"}), true, nil
			}
			return e.stepDataPlaneSample(ctx, ch, plan, s)
		}
		return mustJSONRaw(map[string]string{"note": "数据面验证随下发/采集链点亮（8.2 三步终判归下发批次）；本步如实跳过，禁自动判成功"}), true, nil
	}
	return nil, false, fmt.Errorf("未知阶段 %s", s.Stage)
}

// stepArtifact 产物核验与投递（execute: 本地 sha256 复算 → 通道投递 → 远端哈希对账；
// dry-run: 仅本地核验）。可重试失败按 5s→15s→45s 三档退避（10.2.4）。
func (e *Engine) stepArtifact(ctx context.Context, ch sshx.Channel, o *model.DeployOrder, plan *model.OrderTargetPlan,
	hr *model.HostRun, s *model.OrderStep, art model.ArtifactRef, dry bool) (json.RawMessage, error) {

	b, err := os.ReadFile(art.Path)
	if err != nil {
		return nil, fmt.Errorf("平台侧产物读取失败: %w", err)
	}
	sum := sha256.Sum256(b)
	localHash := hex.EncodeToString(sum[:])
	if localHash != art.SHA256 {
		return nil, fmt.Errorf("产物 sha256 与建单登记不符（%s ≠ %s）——产物在建单后被改动，拒绝投递", localHash, art.SHA256)
	}
	if dry {
		return mustJSONRaw(map[string]any{
			"note":   "dry-run：仅本地核验（sha256 对账通过），不投递",
			"sha256": localHash, "size_bytes": len(b),
		}), nil
	}
	remote := fmt.Sprintf("%s/bin/%s/component-binary", e.cfg.DeployRoot, s.ComponentKey)
	var lastErr error
	for attempt, backoff := range append([]time.Duration{0}, retryBackoffs...) {
		if backoff > 0 {
			time.Sleep(backoff)
		}
		if attempt > 0 {
			log.Printf("[deploy] 订单 %d 主机 %d 步骤 %d 第 %d 次重试（退避 %s）", o.ID, hr.HostID, s.Seq, attempt, backoff)
		}
		if err := ch.PutFile(ctx, remote, b, 0o755); err != nil {
			lastErr = err
			if !retryableChannel(sshx.KindOf(err)) {
				return nil, fmt.Errorf("投递失败: %w", err)
			}
			continue
		}
		remoteHash, err := ch.RemoteHash(ctx, remote)
		if err != nil {
			lastErr = err
			if !retryableChannel(sshx.KindOf(err)) {
				return nil, fmt.Errorf("远端哈希对账失败: %w", err)
			}
			continue
		}
		if remoteHash != localHash {
			return nil, fmt.Errorf("远端哈希与本地不符（落地不完整，现场保留）")
		}
		return mustJSONRaw(map[string]any{
			"remote_path": remote, "sha256": localHash, "size_bytes": len(b),
			"retries": attempt, "note": "投递+远端哈希对账通过（临时文件+原子改名语义）",
		}), nil
	}
	return nil, fmt.Errorf("投递三档退避用尽判失败（10.2.4）: %v", lastErr)
}

// retryableChannel 通道错误是否可重试（连接/超时类；指纹/鉴权/白名单类不可重试直接停）。
func retryableChannel(kind sshx.ErrorKind) bool {
	return kind == sshx.ErrKindConnect || kind == sshx.ErrKindTimeout
}

// deployHostIP 兜底渲染用目标主机管理 IP（F-V2）：显式 hostID 优先，否则取计划
// 首台主机；查无主机或管理 IP 为空时返回 ""（主机相关模板不渲染）。
func (e *Engine) deployHostIP(hostID int64, plan *model.OrderTargetPlan) string {
	ids := []int64{hostID}
	if len(plan.HostIDs) > 0 {
		ids = append(ids, plan.HostIDs...)
	}
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		h, err := e.db.GetHost(id)
		if err != nil || h == nil || h.MgmtIP == "" {
			continue
		}
		return h.MgmtIP
	}
	return ""
}

// stepDeployConfig 部署期配置落盘（cred:// 通道层回填 → 0600/0644 → 原子改名）。
// hostID=目标主机（F-V2：vmauth 兜底需主机管理 IP 渲染默认后端；0=未知主机，
// 此时主机相关模板无兜底——升级链内调用恒携版本引用，走不到兜底分支）。
func (e *Engine) stepDeployConfig(ctx context.Context, ch sshx.Channel, o *model.DeployOrder, plan *model.OrderTargetPlan, s *model.OrderStep, hostID int64) (json.RawMessage, error) {
	ref, ok := plan.Configs[s.ComponentKey]
	if !ok || ref.ConfigVersionID == 0 {
		// F-C1 模板兜底：无配置版本可携时，有向导模板的组件不再静默跳过——
		// 按模板渲染默认配置落盘交付（docker 模板声明 configContainerPath
		// 的组件无配置文件即崩溃循环；607 首装靠 11 月 systemd 遗留文件才
		// 成，安装链本身未交付）。文件已在时的口径（F-V3 复判后修订）：与现行
		// 模板逐字一致→认在场；是平台旧版模板渲染（带平台模板标记）且未被
		// 配置版本体系在管→刷新为现行模板（旧兜底不得挡住模板修复——单 688
		// 实锤：new123 的 gnmi 兜底缺 inputs 段、文件已在不覆盖致修复永不
		// 落地）；操作者自备配置（无平台标记）与在管文件一律不覆盖。
		hostIP := e.deployHostIP(hostID, plan)
		if fileName, content, hasTpl := installDefaultConfigForHost(s.ComponentKey, hostIP); hasTpl {
			content = e.rewriteDockerDataPaths(plan, s.ComponentKey, content)
			fbRef := model.ConfigPayloadRef{FilePath: fileName}
			remote := e.resolveConfigHostPath(fbRef, s.ComponentKey)
			sum := sha256.Sum256([]byte(content))
			sumHex := hex.EncodeToString(sum[:])
			rh, herr := ch.RemoteHash(ctx, remote)
			if herr != nil {
				if err := ch.PutFile(ctx, remote, []byte(content), 0o644); err != nil {
					return nil, fmt.Errorf("默认配置落盘失败: %w", err)
				}
				rh2, err := ch.RemoteHash(ctx, remote)
				if err != nil {
					return nil, fmt.Errorf("默认配置远端哈希对账失败: %w", err)
				}
				if rh2 != sumHex {
					return nil, fmt.Errorf("默认配置远端哈希与本地不符（落地不完整）")
				}
				return mustJSONRaw(map[string]any{
					"remote_path": remote, "mode": "0644", "content_sha256": sumHex,
					"remote_sha256": rh2, "template_fallback": true,
					"note": "无配置版本可携（F-C1 模板兜底）：按部署向导默认模板渲染 " + fileName + " 落盘交付；" +
						"退役删 etc 配置后重装不再静默跳过致容器崩溃循环",
				}), nil
			}
			if rh == sumHex {
				return mustJSONRaw(map[string]any{
					"remote_path": remote, "mode": "0644", "template_fallback": true,
					"note": "无配置版本可携（F-C1 模板兜底）：主机已有同路径配置文件且与现行模板逐字一致，认在场（挂载与 unit 旗标指该路径）",
				}), nil
			}
			// 文件已在但与现行模板不一致：仅平台旧版模板渲染（头部带平台
			// 模板标记）且未被配置版本体系在管时才刷新；其余一律不覆盖。
			if !e.fallbackFileManagedByConfig(hostID, s.ComponentKey, fileName, remote) {
				if existing, ferr := ch.FetchFile(ctx, remote, 1<<20); ferr == nil && isPlatformTemplateRender(existing) {
					if err := ch.PutFile(ctx, remote, []byte(content), 0o644); err != nil {
						return nil, fmt.Errorf("默认配置刷新落盘失败: %w", err)
					}
					rh3, err := ch.RemoteHash(ctx, remote)
					if err != nil {
						return nil, fmt.Errorf("默认配置刷新后哈希对账失败: %w", err)
					}
					if rh3 != sumHex {
						return nil, fmt.Errorf("默认配置刷新后远端哈希与本地不符（落地不完整）")
					}
					return mustJSONRaw(map[string]any{
						"remote_path": remote, "mode": "0644", "content_sha256": sumHex,
						"remote_sha256": rh3, "template_fallback": true, "template_refreshed": true,
						"old_remote_sha256": rh,
						"note": "无配置版本可携（F-C1 模板兜底）：主机已有同路径文件系平台旧版模板渲染" +
							"（与现行模板不一致），已刷新为现行模板——旧兜底不许挡住模板修复（F-V3 复判，单 688）；" +
							"操作者自备配置与配置版本体系在管文件不在此列、永不覆盖",
					}), nil
				}
			}
			return mustJSONRaw(map[string]any{
				"remote_path": remote, "mode": "0644", "template_fallback": true,
				"note": "无配置版本可携（F-C1 模板兜底）：主机已有同路径配置文件（非平台模板渲染或已被配置版本体系在管），不覆盖、只认配置在场（挂载与 unit 旗标指该路径）",
			}), nil
		}
		return mustJSONRaw(map[string]string{"note": "无部署期配置登记（组件无 config payload），如实跳过"}), nil
	}
	cv, err := e.db.GetConfigVersion(ref.ConfigVersionID)
	if err != nil || cv == nil {
		return nil, fmt.Errorf("配置版本 %d 不可读", ref.ConfigVersionID)
	}
	content, replaced, err := ResolveCredRefs(e.db, e.mk, o.CreatedBy, "deploy-engine", cv.Content)
	if err != nil {
		return nil, fmt.Errorf("cred:// 回填失败: %w", err)
	}
	content = e.rewriteDockerDataPaths(plan, s.ComponentKey, content)
	mode := FileModeForContent(ref.CredentialBearing, cv.Content)
	// 落盘位与 unit 渲染同一解析（resolveConfigHostPath）：只携版本引用时按
	// 版本目标登记名落盘，不再按旧缺省写 …/config 与 unit 指向脱节。
	remote := e.resolveConfigHostPath(ref, s.ComponentKey)
	if err := ch.PutFile(ctx, remote, []byte(content), mode); err != nil {
		return nil, fmt.Errorf("配置落盘失败: %w", err)
	}
	// 夜莺 systemd 二进制模式：-configs 目录须含官方 metrics.yaml，同目录交付。
	if s.ComponentKey == "nightingale" && ChannelFor(plan, s.ComponentKey) == model.DeployModeSystemd {
		metricsPath := path.Dir(remote) + "/metrics.yaml"
		if err := ch.PutFile(ctx, metricsPath, nightingaleMetricsYAML, 0o644); err != nil {
			return nil, fmt.Errorf("夜莺 metrics.yaml 落盘失败: %w", err)
		}
		// 凭据配置 0600 属主为部署账号，unit 以 mibdeploy 运行读不到——组读放行。
		if mode == 0o600 {
			if r, rerr := ch.Run(ctx, "/usr/bin/chgrp mibdeploy "+remote+" && /usr/bin/chmod 0640 "+remote, sshx.RunOpts{Timeout: 15 * time.Second}); rerr != nil || r == nil || r.ExitCode != 0 {
				return nil, fmt.Errorf("夜莺配置读者组适配失败（chgrp mibdeploy+chmod 0640）: %v", rerr)
			}
		}
	}
	rh, err := ch.RemoteHash(ctx, remote)
	if err != nil {
		return nil, fmt.Errorf("配置远端哈希对账失败: %w", err)
	}
	gidDetail, err := e.applyConfigReaderGID(ctx, ch, s.ComponentKey, remote, mode)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(content))
	detail := map[string]any{
		"remote_path": remote, "mode": fmt.Sprintf("%04o", mode),
		"content_sha256": hex.EncodeToString(sum[:]), "remote_sha256": rh,
		"cred_refs_replaced": replaced,
		"config_version_id":  ref.ConfigVersionID,
		"note": "cred:// 引用通道层回填（解密已审计）；回执不含凭据材料。" +
			"边界如实登记（WP-06）：安装单携配置只落盘，config_versions 状态与 config_targets.active_version_id 指针不推进" +
			"——active 推进只许验活通过或收编采纳特例（SPEC 3.10），安装单无配置验活语义；平台账面与主机现况的差异由" +
			"漂移对账（POST /api/config-targets/:id/drift-check）显形、经收编（adopt+adopt-confirm）对账收敛",
	}
	if gidDetail != nil {
		detail["reader_gid_fix"] = gidDetail
	}
	return mustJSONRaw(detail), nil
}

// fallbackFileManagedByConfig 判定兜底路径文件是否已被配置版本体系在管：
// 实例名下有未退役的 config target 指向同一文件（全路径相等、路径后缀
// 一致或仅登记文件名）且该目标已有激活版本（active_version_id 非空）
// 即在管——在管文件由下发链管理，兜底刷新永不碰。仅含草稿/生成版、无激
// 活版本的目标行不治理主机现况（F-V3 二次打回实锤：gnmi 目标行 80 仅
// draft/generated 版、active_version_id 为空，旧口径把它当在管、把旧
// 模板刷新拦住）。查不到实例视为不在管，最终是否刷新仍由平台模板标
// 记把关；查询出错按在管处理（保数据优先，不刷新）。
func (e *Engine) fallbackFileManagedByConfig(hostID int64, componentKey, fileName, remote string) bool {
	if hostID == 0 || e.db == nil {
		return false
	}
	inst, err := e.db.InstanceByHostKey(hostID, componentKey)
	if err != nil {
		return true
	}
	if inst == nil {
		return false
	}
	targets, err := e.db.ActiveConfigTargetsForInstance(inst.ID)
	if err != nil {
		return true
	}
	for _, t := range targets {
		if t.ActiveVersionID == nil {
			continue
		}
		if t.FilePath == remote || t.FilePath == fileName ||
			strings.HasSuffix(remote, "/"+strings.TrimPrefix(t.FilePath, "/")) {
			return true
		}
	}
	return false
}

// stepDeployPluginConfigs 插件配置随单落盘：计划携 PluginConfigs 的组件
// （categraf input.snmp/snmp.toml——external 载体生成版本）逐条投递主机侧路径
// （<deploy_root>/etc/categraf/<插件相对路径>；compose 目录挂载进容器 conf 目录）。
// 与主配置同源同闸：cred:// 通道层回填、credential_bearing→0600、哈希对账；
// 无登记=零动作（既有单行为不变）。主配置缺席也独立执行（snmp.toml 可单独随单）。
func (e *Engine) stepDeployPluginConfigs(ctx context.Context, ch sshx.Channel, o *model.DeployOrder, plan *model.OrderTargetPlan, s *model.OrderStep, hostID int64) (json.RawMessage, error) {
	refs := pluginCarriesFor(plan, hostID, s.ComponentKey)
	if len(refs) == 0 {
		return nil, nil
	}
	landed := []map[string]any{}
	for _, ref := range refs {
		cv, err := e.db.GetConfigVersion(ref.ConfigVersionID)
		if err != nil || cv == nil {
			return nil, fmt.Errorf("插件配置版本 %d 不可读", ref.ConfigVersionID)
		}
		content, replaced, err := ResolveCredRefs(e.db, e.mk, o.CreatedBy, "deploy-engine", cv.Content)
		if err != nil {
			return nil, fmt.Errorf("插件配置 cred:// 回填失败: %w", err)
		}
		mode := FileModeForContent(ref.CredentialBearing, cv.Content)
		dir := path.Dir(ref.HostPath)
		if rr, err := ch.Run(ctx, "/bin/mkdir -p "+dir, sshx.RunOpts{Timeout: 15 * time.Second}); err != nil {
			return nil, fmt.Errorf("插件配置目录预建失败（mkdir -p %s）: %w", dir, err)
		} else if rr.ExitCode != 0 {
			return nil, fmt.Errorf("插件配置目录预建非零退出 %d: %s", rr.ExitCode, strings.TrimSpace(rr.Stderr))
		}
		if err := ch.PutFile(ctx, ref.HostPath, []byte(content), mode); err != nil {
			return nil, fmt.Errorf("插件配置落盘失败: %w", err)
		}
		rh, err := ch.RemoteHash(ctx, ref.HostPath)
		if err != nil {
			return nil, fmt.Errorf("插件配置远端哈希对账失败: %w", err)
		}
		sum := sha256.Sum256([]byte(content))
		if rh != hex.EncodeToString(sum[:]) {
			return nil, fmt.Errorf("插件配置远端哈希与回填后内容不符（落地不完整）")
		}
		gidDetail, err := e.applyConfigReaderGID(ctx, ch, s.ComponentKey, ref.HostPath, mode)
		if err != nil {
			return nil, err
		}
		one := map[string]any{
			"remote_path": ref.HostPath, "mode": fmt.Sprintf("%04o", mode),
			"content_sha256": hex.EncodeToString(sum[:]), "remote_sha256": rh,
			"container_dir": ref.ContainerDir, "cred_refs_replaced": replaced,
			"config_version_id": ref.ConfigVersionID,
		}
		if gidDetail != nil {
			one["reader_gid_fix"] = gidDetail
		}
		landed = append(landed, one)
	}
	return mustJSONRaw(map[string]any{
		"plugin_configs": landed,
		"note": "插件配置随单送达：external 载体生成版本与主配置同单落盘；" +
			"容器侧目录挂载（compose 渲染定版）映射 conf/<input.*>/——categraf local 提供方加载口径；cred:// 通道层回填（解密已审计），回执不含凭据材料",
	}), nil
}

// pluginCarriesFor 当前（主机×组件）的插件配置随单引用（订单计划登记面过滤）。
func pluginCarriesFor(plan *model.OrderTargetPlan, hostID int64, key string) []model.PluginConfigCarry {
	if plan == nil {
		return nil
	}
	out := []model.PluginConfigCarry{}
	for _, c := range plan.PluginConfigs {
		if c.HostID == hostID && c.ComponentKey == key {
			out = append(out, c)
		}
	}
	return out
}

// pluginCarryMountVolumes 插件随单引用 → compose 挂载串（目录挂载 ro：主机插件目录:
// 容器插件目录）。目录挂载纪律见 stepRenderConfigDocker（单文件挂载在原子改名下脱钩 inode）。
func pluginCarryMountVolumes(carries []model.PluginConfigCarry) []string {
	out := []string{}
	for _, ref := range carries {
		if ref.HostPath == "" || ref.ContainerDir == "" {
			continue
		}
		out = append(out, fmt.Sprintf("%s:%s:ro", path.Dir(ref.HostPath), ref.ContainerDir))
	}
	return out
}

// oneshotComponent 一次性任务型组件判定（全平台唯一口径在 reconcile.IsOneshot，
// 本处同引，禁第二套）：vmbackup/vmrestore/vmctl 等工具无常驻服务语义，部署=
// 制品投递＋实例登记，start_stop 不许按常驻服务拉起（systemd 无 unit、docker
// 不起容器）；实例状态以 oneshot_never_run 起步，真实运行退出码由复探按
// oneshot_runs 对账推进。此前三件在 systemd 通道恒败于 systemctl start 退出 5
// （无 unit 可启），即此缺口（2026-11-26 第 2 件恢复实测）。
func oneshotComponent(plan *model.OrderTargetPlan, key string) bool {
	comp, ok := plan.Components[key]
	if !ok {
		return false
	}
	return reconcile.IsOneshot(key, comp.HealthProbe, comp.Ports)
}

// oneshotStartDetail start_stop 对一次性组件的如实回执（两通道同文）。
func oneshotStartDetail(key string) json.RawMessage {
	return mustJSONRaw(map[string]any{
		"form": "oneshot",
		"note": "一次性任务型组件（" + key + "）：无常驻服务语义，部署止于制品投递＋实例登记，" +
			"不生成 unit、不拉起进程；运行由作业参数单次执行，退出码经复探对账（oneshot_runs）推进状态",
	})
}

// stepServiceStart 服务启动（sudo 白名单 systemctl start mibui-<key>.service + is-active 复核）。
func (e *Engine) stepServiceStart(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, hostID int64, s *model.OrderStep) (json.RawMessage, error) {
	if oneshotComponent(plan, s.ComponentKey) {
		return oneshotStartDetail(s.ComponentKey), nil
	}
	unit := "mibui-" + PlanSlug(plan, s.ComponentKey) + ".service"
	// F2：start 前先落平台生成的 unit（覆盖面内组件；变更才重写＋daemon-reload）。
	// 落 unit 失败即整步失败——不许拿旧 unit 假装新旗标已生效。
	unitDetail, uerr := e.stepSystemdUnit(ctx, ch, plan, hostID, s.ComponentKey)
	if uerr != nil {
		return nil, uerr
	}
	// enable 自启（2026-12-05 立项）：平台此前从不 enable——部署的 systemd
	// 服务重启后全不自启（host-a 上 vmagent/node-exporter 两次靠人工拉实锤）。
	// unit 落位后、起服前补 enable（幂等）；失败即整步失败，不许装作已设自启。
	{
		er, eerr := ch.Run(ctx, "/usr/bin/systemctl enable "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
		if eerr != nil {
			return nil, fmt.Errorf("enable 自启失败: %w", eerr)
		}
		if er == nil || er.ExitCode != 0 {
			code := -1
			if er != nil {
				code = er.ExitCode
			}
			return mustJSONRaw(map[string]string{"unit": unit, "enable_exit": fmt.Sprint(code)}),
				fmt.Errorf("systemctl enable 非零退出 %d（自启未设成，不冒充）", code)
		}
	}
	// 缺陷 12 修复（2026-11-28 战役实证）＋2026-11-29 判败语义对齐：服务已在跑时
	// systemctl start 是空转——本单新落的配置/旗标/unit 永不生效却报成功
	// （telegraf 322 孤儿进程同因）。但不许改走 restart：升级带过去与恢复续装的
	// 判败/恢复语义挂在 start 的失败信号上（新版起不来＝start 非零退出），
	// restart 成功只证明旧进程能重启、会把新版起服失败冒充成成功（假绿——
	// 6f1b813 的 restart 改法曾使 TestUpgradeCarryFailureRestoresConfigFirst 等
	// 3 条判败用例假绿回归）。正解＝无条件先 stop 再 start：stop 对未运行的
	// unit 是无害空转、对在跑的先落停，与 restart 等效让新制品生效，且 start
	// 的失败信号原样保留给判败/恢复链（步内 is-active 只保留步尾复核一处，
	// 不新增探测调用——恢复链的进程态判定按既有调用序编排）。stop 本身失败
	// 即整步判败（不许退回空转 start 冒充生效）。
	{
		sr, serr := ch.Run(ctx, "/usr/bin/systemctl stop "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
		if serr != nil {
			return nil, fmt.Errorf("起服前 stop 失败（不冒充 start 生效）: %w", serr)
		}
		if sr == nil || sr.ExitCode != 0 {
			code := -1
			if sr != nil {
				code = sr.ExitCode
			}
			return mustJSONRaw(map[string]string{"unit": unit, "stop_exit": fmt.Sprint(code)}),
				fmt.Errorf("起服前 stop 非零退出 %d（不冒充 start 生效）", code)
		}
	}
	action := "stop_start"
	r, err := ch.Run(ctx, "/usr/bin/systemctl start "+unit, sshx.RunOpts{Sudo: true, WhiteList: e.wl, Timeout: 30 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("启动失败: %w", err)
	}
	if r.ExitCode != 0 {
		// 收集日志回执后停该台（10.2.3：容器启动失败处置）——journalctl 只读片段
		jr, _ := ch.Run(ctx, "/usr/bin/journalctl -u "+unit+" -n 20 --no-pager -o cat", sshx.RunOpts{})
		logs := ""
		if jr != nil && jr.ExitCode == 0 {
			logs = jr.Stdout
		}
		return mustJSONRaw(map[string]string{"unit": unit, "journal_tail": logs}),
			fmt.Errorf("systemctl start 非零退出 %d", r.ExitCode)
	}
	// is-active 落定复核（settle 口径，见 settle.go）：起服后单读在慢虚机上同有
	// 假败竞态（与下发链 effectRestart 同族），改走落定窗两读连续 active。
	ok, reads, last, serr := settleUnitActive(ctx, ch, unit, settleWindow, settlePollInterval)
	if serr != nil {
		return nil, serr
	}
	if !ok {
		return mustJSONRaw(map[string]string{"unit": unit, "is_active": last, "settle_reads": fmt.Sprint(reads)}),
			fmt.Errorf("is-active 落定复核未过（%ds 窗内未见两读连续 active，末读 %s）", int(settleWindow/time.Second), last)
	}
	// is-enabled 回读（终判一环，2026-12-05 立项）：enable 动作做过还要回读
	// 实证——回读非 enabled 即整步判败（重启后不自启的服务不许报部署成功）。
	enabledState := ""
	{
		ir, ierr := ch.Run(ctx, "/usr/bin/systemctl is-enabled "+unit, sshx.RunOpts{Timeout: 15 * time.Second})
		if ierr == nil && ir != nil {
			enabledState = strings.TrimSpace(ir.Stdout)
		}
		if enabledState != "enabled" {
			return mustJSONRaw(map[string]string{"unit": unit, "is_active": "active", "is_enabled": enabledState}),
				fmt.Errorf("is-enabled 回读未过（实得 %q）——服务重启后不会自启，不报部署成功", enabledState)
		}
	}
	note := "起服前先 stop 再 start（新制品生效、start 判败信号保留）；is-active 落定复核通过；enable 自启已设且 is-enabled 回读=enabled"
	done := map[string]any{"unit": unit, "is_active": "active", "is_enabled": "enabled", "start_action": action, "settle_reads": reads, "note": note}
	if unitDetail != nil {
		done["systemd_unit"] = json.RawMessage(unitDetail)
	}
	return mustJSONRaw(done), nil
}

// stepHealthCheck 健康检查（判定口径=内部台账 核实表：
// verified 件打注册端点；pending_verify 件打已登记 fallback；探活结果如实分类禁涂绿）。
// health_probe.type=process 的组件（syslog-ng 514/6514 类，无 HTTP 端点）按注册语义走进程级判活
// ——组件异常修复线 R-1 修复：此前引擎对全部组件一律落 HTTP 探测（fallback 取首个 TCP 口），
// seed 登记的探活类型与实际执行的探针命令不一致，514 上 curl HTTP 超时（exit 28）判败。
func (e *Engine) stepHealthCheck(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	comp, ok := plan.Components[s.ComponentKey]
	if !ok {
		return nil, fmt.Errorf("组件 %s 未在计划解析结果中", s.ComponentKey)
	}
	probe := comp.HealthProbe
	if probe.Type == "process" {
		return e.healthCheckProcess(ctx, ch, plan, s)
	}
	port := selectHealthProbePort(comp.Ports)
	if port == 0 {
		return mustJSONRaw(map[string]string{"note": "组件无 TCP 端口登记，健康检查无判定依据，如实跳过"}), nil
	}
	verified := probe.Verified != nil && *probe.Verified
	// 探活命令构造：verified 的 http_endpoint 打注册端点；pending_verify 打 fallback
	// （snmp-exporter 登记 fallback=TCP + GET /metrics 200，probe-verification.md #9）。
	var cmd, basis string
	if verified && probe.Type == "http_endpoint" && probe.Endpoint != "" {
		cmd = fmt.Sprintf("/usr/bin/curl -fsS -m 5 -o /dev/null -w '%%{http_code}' http://127.0.0.1:%d%s", port, probe.Endpoint)
		basis = "health_probe verified=true（注册端点 " + probe.Endpoint + "）"
	} else {
		cmd = fmt.Sprintf("/usr/bin/curl -fsS -m 5 -o /dev/null -w '%%{http_code}' http://127.0.0.1:%d/metrics", port)
		basis = "health_probe verified=false → 已登记 fallback（TCP + GET /metrics 200，probe-verification 口径）"
	}
	return e.runCurlHealthProbe(ctx, ch, cmd, basis, s.ComponentKey)
}

// F1 探针重试窗参数（真机 §4 全量部署校验 2026-11-21 实测回归，内部台账 §24.4：
// systemd is-active 通过 ≠ 监听就绪，alertmanager/victoria-metrics 冷启动监听绑定晚于探针，
// 4 次名义判败全经 resume 恢复；§7 期「探活预算 30s」口径在现行代码缺位）。总预算 30s：
// 退避 1s 起倍增至 5s 封顶，任一次探针成功即过，预算耗尽仍失败才判败。
// 包级变量为单测缩窗注入用（先例：dispatch_backup_slot_test 的 backupSlotClock 注入手法）。
var (
	healthProbeRetryBudget     = 30 * time.Second
	healthProbeRetryDelayStart = 1 * time.Second
	healthProbeRetryDelayMax   = 5 * time.Second
)

// healthProbeBudgetByComponent 冷启分档探针预算（F-G1）：Grafana 冷启约 100s、
// 默认 30s 窗必假败（首单判败但容器实际健康→孤儿态）。分档只抬预算、不改判据
// （预算耗尽仍失败才判败；瞬时失败准入集不变）。
var healthProbeBudgetByComponent = map[string]time.Duration{
	"grafana": 120 * time.Second,
}

// healthProbeBudget 组件探针总预算：分档表有则取分档值，否则取默认 30s。
func healthProbeBudget(key string) time.Duration {
	if b, ok := healthProbeBudgetByComponent[key]; ok && b > 0 {
		return b
	}
	return healthProbeRetryBudget
}

// healthProbeAttempt 单次探针尝试留痕（F1 判败证据：每次尝试的时间与结果逐次记录进步骤
// Detail → saveSteps → emitStepsDiff 订单事件流/日志，禁静默吞）。Exit=-1 表示通道层无回执。
type healthProbeAttempt struct {
	Seq         int    `json:"seq"`
	At          string `json:"at"`         // 尝试发起壁钟时刻（RFC3339Nano）
	ElapsedMS   int64  `json:"elapsed_ms"` // 本次尝试耗时
	Exit        int    `json:"exit"`       // curl 退出码（-1=通道层无回执）
	HTTPCode    string `json:"http_code"`  // curl -w %{http_code}（无 HTTP 应答=000）
	Err         string `json:"err,omitempty"`
	Disposition string `json:"disposition"` // success|retry_transient|fail_business|fail_transport
}

// healthProbeTransient F1 重试窗准入判定：单次探针失败是否属「连接未就绪/拒绝」类瞬时失败。
// curl -w %{http_code} 对无 HTTP 应答的失败打印 000——exit 7（连接拒绝/无法连接，实测冷启动
// 监听未绑定形态）、exit 28（-m 超时，含端口已绑定未 accept 形态）为准入集；已拿到真实 HTTP
// 应答（code 非 000：4xx/5xx 业务错误、3xx 等非 200 应答）不属未就绪类，维持现口径立即判败，
// 重试窗不稀释判败口径。
// exit 56（收数据失败/连接被重置）2026-11-26 补入准入集（订单 99 categraf docker 单实测）：
// docker 通道下端口由 docker-proxy 先行接受连接，后端未就绪时直接 RST——未就绪形态经代理
// 呈现为 56 而非 7（http_code 同为 000、无任何 HTTP 应答，与「服务已应答后崩断」以 code
// 非 000 区分）；预算窗有界，真坏服务耗尽预算照常判败。
// exit 52（空应答）2026-11-28 补入准入集（订单 337 夜莺组实测）：同一未就绪形态经
// docker-proxy 呈现的另一面——代理接受后后端未就绪即关连接、无任何字节（code 同为 000）；
// 该单探针 56 连发后转 52 被误判非瞬时、12 秒即判败（420s 预算未用上）。52 携带真实
// HTTP 应答时 code 非 000、仍被上方守卫挡住，不稀释业务判败。其余 curl 错误码（1/6 等）
// 仍不在准入集，同判现口径。
func healthProbeTransient(exit int, code string) bool {
	if code != "" && code != "000" {
		return false
	}
	return exit == 7 || exit == 28 || exit == 56 || exit == 52
}

// runCurlHealthProbe curl 探针执行（F1 有界重试窗）：总预算按组件冷启分档
// （healthProbeBudget：grafana 120s、其余 30s），窗内按
// healthProbeRetryDelayStart 起倍增至 healthProbeRetryDelayMax 封顶退避重试，任一次成功即过；
// 首发不前置等待（首发成功零额外延迟）。重试只准「连接未就绪/拒绝」类瞬时失败
// （healthProbeTransient 准入集）；通道层执行失败与明确业务判定维持现口径立即判败。
// 预算耗尽仍失败才判败，判败证据=attempt 逐次列表（时间+退出码+http_code+处置）入步骤 Detail。
func (e *Engine) runCurlHealthProbe(ctx context.Context, ch sshx.Channel, cmd, basis, key string) (json.RawMessage, error) {
	return e.runCurlHealthProbeBudget(ctx, ch, cmd, basis, healthProbeBudget(key))
}

// runCurlHealthProbeBudget 同 runCurlHealthProbe、重试窗预算由调用方给：
// 夜莺组健康面专用——n9e 首启先等 MySQL、再建全量表，HTTP 监听在建表完成
// 后才开（2026-11-28 vn2 实测 >120s 仍连接拒绝），默认 30s 窗必假败。
func (e *Engine) runCurlHealthProbeBudget(ctx context.Context, ch sshx.Channel, cmd, basis string, budget time.Duration) (json.RawMessage, error) {
	deadline := time.Now().Add(budget)
	delay := healthProbeRetryDelayStart
	var attempts []healthProbeAttempt
	for seq := 1; ; seq++ {
		a := healthProbeAttempt{Seq: seq, At: time.Now().Format(time.RFC3339Nano), Exit: -1}
		t0 := time.Now()
		r, err := ch.Run(ctx, cmd, sshx.RunOpts{Timeout: 10 * time.Second})
		a.ElapsedMS = time.Since(t0).Milliseconds()
		if r != nil {
			a.Exit = r.ExitCode
			a.HTTPCode = stringsTrim(r.Stdout)
		}
		// sshx.Channel.Run 对远端非零退出返回 (结果体, ErrKindExit 错误)——curl exit 7/28
		//（连接拒绝/超时，http_code=000）的结果体仍在。 活体订单 2 实测暴露：修正前
		// 此形态全落 fail_transport 分支立即判败，F1 重试窗对其准入集不可达（重试语义与
		// 包注释「退避 1s 起倍增至 5s 封顶，任一次探针成功即过」的文档契约不符）。
		// 修正：结果体在场 + 错误类别=ErrKindExit + 准入集命中 ⇒ 进重试窗；真链路故障
		//（结果体 nil / Connect/Timeout/Protocol 类）维持不重试如实判败。
		transientExit := false
		if err != nil && r != nil && sshx.KindOf(err) == sshx.ErrKindExit && healthProbeTransient(r.ExitCode, a.HTTPCode) {
			transientExit = true
		}
		switch {
		case err != nil && !transientExit:
			// 通道层执行失败（SSH/链路故障；结果体不在场）：非目标服务状态，不重试——
			// 重试无法分辨链路故障与服务未就绪，判败证据照常留痕。
			a.Err = err.Error()
			a.Disposition = "fail_transport"
			attempts = append(attempts, a)
			return mustJSONRaw(map[string]any{"basis": basis, "probe_error": err.Error(), "attempts": attempts}),
				fmt.Errorf("健康检查执行失败: %w", err)
		case r.ExitCode == 0 && a.HTTPCode == "200":
			a.Disposition = "success"
			attempts = append(attempts, a)
			if seq == 1 {
				// 首发成功：回执形状与既有口径逐位同（零额外延迟、零附加字段）。
				return mustJSONRaw(map[string]string{"basis": basis, "http_code": "200", "note": "探活出真值；组件实例状态照实推进"}), nil
			}
			return mustJSONRaw(map[string]any{"basis": basis, "http_code": "200",
				"note":     fmt.Sprintf("探活出真值（重试窗内第 %d 次尝试通过）；组件实例状态照实推进", seq),
				"attempts": attempts}), nil
		case healthProbeTransient(r.ExitCode, a.HTTPCode):
			a.Disposition = "retry_transient"
			if err != nil {
				a.Err = err.Error() // curl 非零退出（ErrKindExit 包装）如实留痕，不冒充通道健康
			}
			attempts = append(attempts, a)
			// 预算窗装得下「本次退避+下次尝试发起」才续；装不下即预算耗尽判败（末次尝试若在
			// 窗内发起，其 curl -m 5 执行时长自然计入，总墙钟最坏 ≈ 预算+5s）。
			if time.Now().Add(delay).After(deadline) {
				return mustJSONRaw(map[string]any{"basis": basis, "http_code": a.HTTPCode, "attempts": attempts}),
					fmt.Errorf("健康检查未过（探针重试窗预算 %v 耗尽，%d 次尝试均未就绪，末次 exit=%d http_code=%s）——停该台并保留现场",
						budget, seq, r.ExitCode, a.HTTPCode)
			}
			select {
			case <-ctx.Done():
				return mustJSONRaw(map[string]any{"basis": basis, "http_code": a.HTTPCode, "attempts": attempts}),
					ctx.Err()
			case <-time.After(delay):
			}
			delay *= 2
			if delay > healthProbeRetryDelayMax {
				delay = healthProbeRetryDelayMax
			}
		default:
			// 明确业务判定（HTTP 4xx/5xx 应答、非 200 应答、其余 curl 错误码）：维持现口径立即判败。
			a.Disposition = "fail_business"
			attempts = append(attempts, a)
			return mustJSONRaw(map[string]any{"basis": basis, "http_code": a.HTTPCode, "attempts": attempts}),
				fmt.Errorf("健康检查未过（HTTP %s，exit=%d）——停该台并保留现场", a.HTTPCode, r.ExitCode)
		}
	}
}

// healthCheckProcess 进程级判活（health_probe.type=process 的注册语义；probe-verification.md
// #10 口径：进程检查/官方 HEALTHCHECK，不落 HTTP 探测）。systemctl is-active 只读、免 sudo。
func (e *Engine) healthCheckProcess(ctx context.Context, ch sshx.Channel, plan *model.OrderTargetPlan, s *model.OrderStep) (json.RawMessage, error) {
	unit := "mibui-" + PlanSlug(plan, s.ComponentKey) + ".service"
	basis := "health_probe type=process（注册口径=进程级判活；无 HTTP 端点件不落 HTTP 探测——R-1 修复）"
	r, err := ch.Run(ctx, "/usr/bin/systemctl is-active "+unit, sshx.RunOpts{Timeout: 10 * time.Second})
	if err != nil {
		return mustJSONRaw(map[string]string{"basis": basis, "probe_error": err.Error()}),
			fmt.Errorf("健康检查执行失败: %w", err)
	}
	state := stringsTrim(r.Stdout)
	if r.ExitCode != 0 || state != "active" {
		return mustJSONRaw(map[string]string{"basis": basis, "is_active": state}),
			fmt.Errorf("健康检查未过（is-active=%s，exit=%d）——停该台并保留现场", state, r.ExitCode)
	}
	return mustJSONRaw(map[string]string{"basis": basis, "is_active": "active", "note": "进程级判活出真值；组件实例状态照实推进"}), nil
}

// ---- 支撑 ----

// selectHealthProbePort 健康探活取口（测试锚点）。
// 真机校验实测发现即修（TASK 2026-10-30 主线）：健康步是 HTTP 探测（curl 注册端点/或 /metrics
// fallback），多端口组件原取「首个非 UDP 端口」会错落在 syslog 类 TCP 口上（alloy 注册端口
// 514tcp+12345http，514 上没有 HTTP 应答）——改为优先取注册表 protocol=http 的端口；无 http 标签
// 端口的组件（syslog-ng 514/6514 类）回落首个 TCP 端口，原判败口径维持、如实显形不掩盖。
func selectHealthProbePort(ports []model.PortEntry) int {
	firstTCP, httpPort := 0, 0
	for _, pe := range ports {
		if pe.Protocol == "udp" || pe.Port <= 0 {
			continue
		}
		if firstTCP == 0 {
			firstTCP = pe.Port
		}
		if pe.Protocol == "http" && httpPort == 0 {
			httpPort = pe.Port
		}
	}
	if httpPort > 0 {
		return httpPort
	}
	return firstTCP
}

// channelForHost 组装通道（指纹来自主机登记；SSH 凭据解密只驻内存）。
func (e *Engine) channelForHost(ctx context.Context, hr *model.HostRun) (sshx.Channel, func(), error) {
	h, err := e.db.GetHost(hr.HostID)
	if err != nil || h == nil {
		return nil, nil, fmt.Errorf("主机 %d 不可读", hr.HostID)
	}
	cfg := sshx.DialConfig{Host: h.MgmtIP, Port: h.SSHPort, User: h.SSHUser, HostKeyFingerprint: ""}
	if h.HostKeyFingerprint != nil {
		cfg.HostKeyFingerprint = *h.HostKeyFingerprint
	}
	if h.CredentialID != nil {
		row, err := e.db.GetCredentialFullByID(*h.CredentialID)
		if err != nil {
			return nil, nil, fmt.Errorf("SSH 凭据档案 %d 读取失败", *h.CredentialID)
		}
		if row == nil {
			return nil, nil, fmt.Errorf("SSH 凭据档案 %d 不存在", *h.CredentialID)
		}
		plain, err := e.mk.DecryptWithAudit(e.db, nil, "deploy-engine",
			model.AuditTargetCredential, fmt.Sprintf("%d", *h.CredentialID), row.SecretEnc)
		if err != nil {
			return nil, nil, fmt.Errorf("SSH 凭据解密失败（已审计）")
		}
		sshx.ApplyCredentialSecret(&cfg, row.Kind == model.CredentialKindSSHPassword, plain)
	}
	client, err := e.pool.Get(cfg)
	if err != nil {
		return nil, nil, err
	}
	if err := client.Probe(ctx); err != nil {
		return nil, nil, err
	}
	return client, func() { _ = client.Close() }, nil
}

// preflightDeps 预检输入（计划内组件端口/产物大小聚合）。生命周期单（upgrade/uninstall）：
// 计划端口登记为预期占用（目标组件旧版在场=升级/卸载对象本身，承接 §8 #4 观察项的端口豁免）。
// PlannedUnits（F2 修复线 2026-11-21）：计划内全部端口承载组件（含 depends_on 自动补入的
// 依赖——真机 §24.4 F2 实测的必败形态）登记通道承载单元，预检④据此做进程/容器归属豁免。
func (e *Engine) preflightDeps(plan *model.OrderTargetPlan) PreflightDeps {
	deps := PreflightDeps{}
	var totalArt int64
	for _, art := range plan.Artifacts {
		totalArt += art.SizeBytes
	}
	deps.ArtifactBytes = totalArt
	seen := map[int]bool{}
	for _, key := range plan.ResolvedKeys {
		if comp, ok := plan.Components[key]; ok {
			for _, pe := range comp.Ports {
				if !seen[pe.Port] {
					seen[pe.Port] = true
					deps.PlannedPorts = append(deps.PlannedPorts, pe)
				}
			}
			if len(comp.Ports) > 0 {
				channel := ChannelFor(plan, key)
				unit := "mibui-" + PlanSlug(plan, key) + ".service" // systemd 单元名（与 start_stop/实例回写同源）
				if channel == model.DeployModeDocker {
					unit = "mibui-" + PlanSlug(plan, key) // docker 通道承载=容器名（docker.go 同源）
				}
				deps.PlannedUnits = append(deps.PlannedUnits, PlannedUnit{
					Key: key, Unit: unit, Channel: channel,
				})
			}
		}
	}
	if plan.OrderType == model.OrderTypeUpgrade || plan.OrderType == model.OrderTypeUninstall {
		deps.ExpectedOccupied = map[int]string{}
		for _, pe := range deps.PlannedPorts {
			deps.ExpectedOccupied[pe.Port] = "目标组件旧版预期持有（" + plan.OrderType + " 单）"
		}
	}
	return deps
}

// resumeExpectedOccupied 检查点续装的端口预期占用集（R-19a 豁免扩展，测试锚点）。
// 判据：本台步骤视图里 start_stop 为 succeeded 的组件，其服务由本单启动且续装链无停服步
// （检查点不重跑），注册端口在续装预检时点被持有=预期态；健康步终判本就要求进程活——
// 两闸对齐。仅读本台步骤视图（hr 内），不跨台传染；start_stop 非成功（未跑/失败/复位
// pending）不豁免——第三方占用的诚实判败口径维持。首跑全 pending ⇒ 空集。
func resumeExpectedOccupied(plan *model.OrderTargetPlan, hr *model.HostRun) map[int]string {
	exempt := map[int]string{}
	if plan == nil || hr == nil {
		return exempt
	}
	for i := range hr.Steps {
		s := &hr.Steps[i]
		if s.Stage != model.StageStartStop || s.Status != model.StepSucceeded {
			continue
		}
		comp, ok := plan.Components[s.ComponentKey]
		if !ok {
			continue
		}
		for _, pe := range comp.Ports {
			if pe.Port > 0 {
				exempt[pe.Port] = "检查点续装：组件 " + s.ComponentKey +
					" 的 start_stop 检查点已成功，本单启动的服务仍在场；" +
					"若实为第三方进程占用，复位重跑的健康检查会如实判败"
			}
		}
	}
	return exempt
}

// writeBackInstances 部署成功回写实例面（图上长节点的实例数据底座；状态如实推进）。
// 件1：实例回写成功即自动纳管 config-target（三通道共用 autoManageAfterDeploy——configmanage.go）。
func (e *Engine) writeBackInstances(o *model.DeployOrder, plan *model.OrderTargetPlan, hr *model.HostRun) {
	// 真机校验发现即修（TASK 验收 7）：回写除 instances 外同步落图投影——graph_nodes/
	// graph_edges 原只由 demo 种子写入，demo:false 实例上真数据图谱恒空。投影与演示图同构
	// （host 节点 + 组件实例节点 + 依赖边），label 用真实键名、状态 unknown 起步由查询侧四源合成。
	deployed := make([]repo.GraphProjectionInstance, 0, len(plan.ResolvedKeys))
	keyByID := map[int64]string{}
	for _, key := range plan.ResolvedKeys {
		comp, ok := plan.Components[key]
		if !ok {
			continue
		}
		dataMode := "na"
		if comp.DataModeApplies == 1 {
			dataMode = model.DataModePull
		}
		// 通道感知回写（混合部署线）：systemd=unit mibui-<key>.service（既有口径逐位不变）；
		// docker=compose 项目 mibui-<key> + 容器名 mibui-<key>（container_name 落实例行）
		unitName, containerName := "mibui-"+PlanSlug(plan, key)+".service", ""
		if ChannelFor(plan, key) == model.DeployModeDocker {
			unitName, containerName = "mibui-"+PlanSlug(plan, key), "mibui-"+PlanSlug(plan, key)
		}
		// 一次性任务型组件回写 oneshot_never_run（永不写 running，复探口径同源）。
		instStatus := model.InstanceRunning
		if oneshotComponent(plan, key) {
			instStatus = reconcile.StatusOneshotNeverRun
		}
		var instID int64
		var err error
		if plan.ClusterBase > 0 && IsClusterComponentKey(key) {
			instID, err = e.db.UpsertInstanceForDeployScoped(comp.ID, hr.HostID, dataMode,
				unitName, containerName, instStatus, e.cfg.DeployRoot)
		} else {
			instID, err = e.db.UpsertInstanceForDeploy(comp.ID, hr.HostID, dataMode,
				unitName, containerName, instStatus, e.cfg.DeployRoot)
		}
		if err != nil {
			log.Printf("[deploy] 实例回写失败（组件 %s 主机 %d）: %v", key, hr.HostID, err)
			continue
		}
		// ：安装回写落版本——计划钉版随回写落实例行（version_id+expected_version，
		// 与升级面 UpdateInstanceVersionForUpgrade 同口径）；计划未钉版不落、不编造。
		if pin, ok := plan.Versions[key]; ok && pin.VersionID > 0 {
			if verr := e.db.SetInstanceVersionByID(instID, pin.VersionID, pin.Version); verr != nil {
				log.Printf("[deploy] 实例版本回写失败（组件 %s 主机 %d）: %v", key, hr.HostID, verr)
			}
		}
		deployed = append(deployed, repo.GraphProjectionInstance{InstanceID: instID, ComponentKey: key})
		keyByID[comp.ID] = key
		e.autoManageAfterDeploy(o, plan, key, comp, instID)
	}
	edges := make([]repo.GraphProjectionEdge, 0)
	for _, in := range deployed {
		comp, ok := plan.Components[in.ComponentKey]
		if !ok {
			continue
		}
		for _, dep := range comp.DependsOn {
			if _, okDep := keyByIDOf(plan, dep); !okDep {
				continue
			}
			edges = append(edges, repo.GraphProjectionEdge{
				FromKey: dep, ToKey: in.ComponentKey, Relation: deployEdgeRelation(dep, in.ComponentKey),
			})
		}
	}
	if err := e.db.UpsertGraphProjectionForDeploy(hr.HostID, hr.HostName, deployed, edges); err != nil {
		log.Printf("[deploy] 图投影回写失败（主机 %d）: %v", hr.HostID, err)
	}
	// 一键关联边补齐：向导里先关联、源/目标实例此刻才落库的，部署回写后把边补上。
	if err := e.db.MaterializeAssociationEdges(hr.HostID); err != nil {
		log.Printf("[deploy] 关联边补齐失败（主机 %d）: %v", hr.HostID, err)
	}
	// F-D3 尾巴：实例回写即运行态，数据源登记不等 30s 周期 tick——
	// 组终判 18s 后即跑、回滚 56s 后即到，周期同步常赶不上窗口。
	// 此处同步调一次 SyncPlatform（幂等；失败只记日志、不失败订单）。
	if _, err := dssvc.SyncPlatform(e.db, time.Now().UnixMilli()); err != nil {
		log.Printf("[deploy] 数据源同步登记失败（主机 %d，不影响订单）: %v", hr.HostID, err)
	}
}

// writeBackFailedInstances 失败单已起容器的实例留痕（F-D4 关联缺陷）：
// install 单在服务启动成功后、健康检查等后续步骤判败时，容器/单元已在场，
// 但 writeBackInstances 只认成功台——失败台无实例行，退役预览即 Blocked
// 「无物可退役」，组回滚 0 张退役单、整组 rolled_back 却容器仍在跑（组 26 实锤）。
// 此处只落实例行（状态 unknown——已起但未验活，绝不涂 running；落位名 container_name/
// unit_name 在位，退役预览才能对上 compose down / 停单元）；不落图投影、不自动纳管、
// 不登记数据源——未验活的实例不进任何“已部署”消费面。
func (e *Engine) writeBackFailedInstances(o *model.DeployOrder, plan *model.OrderTargetPlan, hr *model.HostRun) {
	for _, key := range plan.ResolvedKeys {
		comp, ok := plan.Components[key]
		if !ok || oneshotComponent(plan, key) {
			continue // oneshot 无常驻服务、无残留容器可清
		}
		dataMode := "na"
		if comp.DataModeApplies == 1 {
			dataMode = model.DataModePull
		}
		unitName, containerName := "mibui-"+PlanSlug(plan, key)+".service", ""
		if ChannelFor(plan, key) == model.DeployModeDocker {
			unitName, containerName = "mibui-"+PlanSlug(plan, key), "mibui-"+PlanSlug(plan, key)
		}
		var instID int64
		var err error
		if plan.ClusterBase > 0 && IsClusterComponentKey(key) {
			instID, err = e.db.UpsertInstanceForDeployScoped(comp.ID, hr.HostID, dataMode,
				unitName, containerName, model.InstanceUnknown, e.cfg.DeployRoot)
		} else {
			instID, err = e.db.UpsertInstanceForDeploy(comp.ID, hr.HostID, dataMode,
				unitName, containerName, model.InstanceUnknown, e.cfg.DeployRoot)
		}
		if err != nil {
			log.Printf("[deploy] 失败单实例留痕失败（组件 %s 主机 %d）: %v", key, hr.HostID, err)
			continue
		}
		if pin, ok := plan.Versions[key]; ok && pin.VersionID > 0 {
			if verr := e.db.SetInstanceVersionByID(instID, pin.VersionID, pin.Version); verr != nil {
				log.Printf("[deploy] 失败单实例版本留痕失败（组件 %s 主机 %d）: %v", key, hr.HostID, verr)
			}
		}
	}
}

// recordStartedInstancesOnFail 失败收口：install 执行单在某台上服务已启动
// （StageStartStop 步 succeeded——容器 up 或单元已 start）后判败时，把已起
// 实例以 unknown 留痕，使组回滚/退役能凭实例行清掉容器。启动步本身失败、
// 预检失败、取消在启动前、dry-run、非 install 单均不留痕（无物在场）。
func (e *Engine) recordStartedInstancesOnFail(o *model.DeployOrder, plan *model.OrderTargetPlan, hr *model.HostRun) {
	if plan == nil || plan.OrderType != model.OrderTypeInstall || plan.ExecMode != model.ExecModeExec {
		return
	}
	started := false
	for i := range hr.Steps {
		if hr.Steps[i].Stage == model.StageStartStop && hr.Steps[i].Status == model.StepSucceeded {
			started = true
			break
		}
	}
	if !started {
		return
	}
	e.writeBackFailedInstances(o, plan, hr)
}

// keyByIDOf 计划内组件 ID→键（回写批内依赖边匹配用）。
func keyByIDOf(plan *model.OrderTargetPlan, key string) (int64, bool) {
	comp, ok := plan.Components[key]
	if !ok {
		return 0, false
	}
	return comp.ID, true
}

// deployEdgeRelation 依赖边语义词表（与 seed 演示图同源；未枚举对回落 depends_on——
// 014 注记 relation 扩值口径， drill 面板原样显形）。
func deployEdgeRelation(dep, comp string) string {
	switch {
	case dep == "victoria-metrics" && comp == "vmagent":
		return "remote_write"
	case dep == "victoria-metrics" && comp == "vmalert":
		return "query"
	case comp == "vmagent":
		return "scrape"
	default:
		return "depends_on"
	}
}

func (e *Engine) saveSteps(orderID int64, hr *model.HostRun) error {
	// G2（老鲁 P1-2）：整单 steps JSON 的读-改-写必须互斥——同单多台 goroutine 并发保存时，
	// 无锁交错可丢一台进度（后写基于旧读覆盖前写）、续装可能重跑已成功步骤。引擎级单锁：
	// 锁内「读库→替换本台→写回」为原子序列。
	e.stepsMu.Lock()
	defer e.stepsMu.Unlock()
	o, err := e.db.GetOrder(orderID)
	if err != nil || o == nil {
		return err
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		return err
	}
	var fresh model.OrderSteps // 落库视图（保存前状态保留给 B4 事件差分）
	if err := json.Unmarshal(o.Steps, &fresh); err != nil {
		return err
	}
	// 同主机多分片（分组下发）须按 (HostID, SliceIndex) 定位本条——只按 HostID
	// 匹配会把同主机的另一分片进度一并覆盖（订单 576 实锤：两条 HostRun 被写成
	// 同一份 snmp 步骤，vmagent 片进度在账面“消失”）。旧 JSON 无 slice_index
	// 时全为 0，匹配不到再回退到首个同 HostID 条（单分片订单行为不变）。
	matched := false
	for i := range fresh.Hosts {
		if fresh.Hosts[i].HostID == hr.HostID && fresh.Hosts[i].SliceIndex == hr.SliceIndex {
			fresh.Hosts[i] = *hr
			matched = true
		}
	}
	if !matched {
		for i := range fresh.Hosts {
			if fresh.Hosts[i].HostID == hr.HostID {
				fresh.Hosts[i] = *hr
				break
			}
		}
	}
	b, err := json.Marshal(fresh)
	if err != nil {
		return err
	}
	if err := e.db.SaveOrderSteps(orderID, b); err != nil {
		return err
	}
	// 账面已落再发事件（差分基线=保存前状态；观察面滞后于账面，禁事件先于账面）
	e.emitStepsDiff(orderID, steps, hr)
	return nil
}

func (e *Engine) markHostSteps(hr *model.HostRun, status, note string) {
	for i := range hr.Steps {
		if hr.Steps[i].Status == model.StepPending || hr.Steps[i].Status == model.StepRunning {
			hr.Steps[i].Status = status
			hr.Steps[i].Detail = mustJSON(map[string]string{"note": note})
		}
	}
}

func (e *Engine) finishAudit(orderID int64, final string, hosts []model.HostRun) {
	hostSummary := make([]map[string]any, 0, len(hosts))
	for _, h := range hosts {
		hostSummary = append(hostSummary, map[string]any{
			"host_id": h.HostID, "status": h.Status, "failure_class": h.FailureClass,
		})
	}
	_ = e.db.AppendAudit(repo.AuditEntry{
		ActorName:  "deploy-engine",
		Action:     "deploy_order_finish",
		TargetType: model.AuditTargetDeployOrder,
		TargetID:   strconv.FormatInt(orderID, 10),
		Detail: mustJSON(map[string]any{
			"final_status": final, "hosts": hostSummary,
			"note": "终态由引擎落（succeeded/partial_failed/failed；单台停余机续）",
		}),
	})
}

// emitDeployFailureEvent 部署订单真实失败终态落站内事件一行（F-2 产生方接线；SPEC B17
// platform_events，口径同 repo/events.go：kind=deploy_failed、severity=error、source=deploy、
// ref_type=deploy_order+ref_id=订单号）。事件内容只取三要素——订单号（title/ref_id）、
// 组件（title，解析后组件集）、失败原因（detail=逐台引擎回执：FailureClass+FailureMsg，
// 缺台级回执时回退首个失败步骤 Error；不携步骤回执 Detail/产物/配置等其余材料，凭据零入文）。
// 事件落库失败只记日志——事件面故障不回滚/不改写订单终态（执行面事实为准）。
func (e *Engine) emitDeployFailureEvent(orderID int64, final string, plan *model.OrderTargetPlan) {
	o, err := e.db.GetOrder(orderID)
	if err != nil || o == nil {
		log.Printf("[deploy] 订单 %d 失败事件未落（订单读回失败）: %v", orderID, err)
		return
	}
	var steps model.OrderSteps
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		log.Printf("[deploy] 订单 %d 失败事件未落（steps 解析失败）: %v", orderID, err)
		return
	}
	keys := plan.ResolvedKeys
	if len(keys) == 0 {
		keys = plan.ComponentKeys
	}
	comp := "（无组件记录）"
	if len(keys) > 0 {
		comp = strings.Join(keys, "、")
	}
	title := fmt.Sprintf("部署订单 %d 失败（终态 %s；组件: %s）", orderID, final, comp)
	reasons := make([]string, 0, len(steps.Hosts))
	for _, h := range steps.Hosts {
		if h.Status == model.HostRunSucceeded {
			continue // 成功台不进原因行（事件内容只取失败原因要素）
		}
		msg := h.FailureMsg
		if msg == "" {
			for _, s := range h.Steps {
				if s.Status == model.StepFailed && s.Error != "" {
					msg = fmt.Sprintf("%s 步骤失败: %s", s.Stage, s.Error)
					break
				}
			}
		}
		if msg == "" {
			continue // 无失败回执的台不进原因行
		}
		line := fmt.Sprintf("主机 %d（%s）", h.HostID, h.Status)
		if h.FailureClass != "" {
			line += fmt.Sprintf(" [%s]", h.FailureClass)
		}
		reasons = append(reasons, line+": "+msg)
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "失败原因不可得（无主机级失败回执）")
	}
	if _, err := e.db.InsertPlatformEvent(repo.PlatformEvent{
		Kind:     "deploy_failed",
		Severity: "error",
		Title:    title,
		Detail:   strings.Join(reasons, "\n"),
		Source:   "deploy",
		RefType:  "deploy_order",
		RefID:    &orderID,
	}); err != nil {
		log.Printf("[deploy] 订单 %d 失败事件落库失败: %v", orderID, err)
	}
}

// ---- 小工具 ----

func mustJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func mustJSONRaw(v any) json.RawMessage { return mustJSON(v) }

func nowPtr() *int64 {
	t := time.Now().UTC().UnixMilli()
	return &t
}

func stringsTrim(s string) string { return strings.TrimSpace(s) }

// ---- 下发链装配访问器（api 层 dispatch.Service 与引擎同源通道材料）----

// Pool SSH 连接池（下发链与部署链共用——SPEC 10.3 同通道）。
func (e *Engine) Pool() *sshx.Pool { return e.pool }

// Whitelist sudo 白名单（两通道共用一份定义——10.4.2）。
func (e *Engine) Whitelist() *sshx.SudoWhitelist { return e.wl }

// DeployRoot 目标机部署根（落盘路径归一化基准）。
func (e *Engine) DeployRoot() string { return e.cfg.DeployRoot }

// SetEvidence 三步终判证据源注入（单测 fake；生产缺省=平台侧 VM 查询）。
func (e *Engine) SetEvidence(src EvidenceSource) { e.evidence = src }

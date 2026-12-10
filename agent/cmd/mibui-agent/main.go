// mibui-agent —— 平台监控 Agent 本体（WP-05 监控面；DESIGN §13.1/13.3）。
// 监控上报：采集主机与实例原始事实 → 注册/心跳/全量快照/增量事件四接口主动出站上报；
// 平台响应只读指令位，监控面不接受任何改变主机状态的指令。
// 执行面（WP-10 拉单/验签/执行/回执/日志，internal/orders）默认关：配置 orders_enabled=true
// 且注入平台签名公钥（order_pubkey_b64）后才启动并行拉单循环；未开启时本程序不做任何
// 改变主机状态的动作。单进程单二进制、零第三方依赖、只出站连接（对外零监听）。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"sync"
	"time"

	"mibui-agent/internal/collect"
	"mibui-agent/internal/config"
	"mibui-agent/internal/identity"
	"mibui-agent/internal/orders"
	"mibui-agent/internal/ordersig"
	"mibui-agent/internal/state"
	"mibui-agent/internal/uplink"
)

// version 由构建注入（-ldflags "-X main.version=..."）。
var version = "0.1.0-dev"

const (
	ringMaxEvents   = 1000 // 事件环形缓冲上限（远低于 40MB 硬顶账）
	registerRetries = 6    // 首装注册重试（退避 3s*2^n，systemd Restart 兜底）
	uidSalt         = "mibui-agent"
)

func main() {
	cfgPath := flag.String("config", "/etc/mibui-agent/agent.json", "配置文件路径")
	stateDir := flag.String("state-dir", "/var/lib/mibui-agent", "状态目录（token/基线/事件 journal）")
	flag.Parse()

	log.Printf("[agent] 启动 version=%s config=%s state=%s", version, *cfgPath, *stateDir)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		log.Fatalf("[agent] %v", err)
	}
	id := identity.Collect(version)
	if id.MachineID == "" {
		log.Fatalf("[agent] 本机 /etc/machine-id 不可得：拒绝以伪造身份注册（如实失败，修好环境再装）")
	}

	persisted, err := state.LoadPersisted(*stateDir)
	if err != nil {
		log.Printf("[agent] 基线读取警告: %v", err)
	}
	ring, err := state.NewRing(*stateDir, ringMaxEvents)
	if err != nil {
		log.Fatalf("[agent] 事件缓冲初始化失败: %v", err)
	}

	tok, hasTok, err := state.LoadToken(*stateDir)
	if err != nil {
		log.Printf("[agent] token 读取警告: %v", err)
	}
	if !hasTok {
		// 首装注册顺带主机盘点（task-hostdocker DK-3：注册即刷新 docker/系统事实）
		tok = register(cfg, id, *stateDir, *cfgPath)
	}

	client := uplink.New(cfg.PlatformURL, tok.AgentID, tok.Token, id.BootID, id.MachineID, version)
	collector := collect.New(cfg.UnitPrefixes, cfg.WatchConfigs)
	collector.RestoreState(persisted.PrevPID, persisted.RestartCount)
	alloc := &seqAllocator{p: persisted, dir: *stateDir}

	// 执行面装配（默认关）：开关开 + 公钥可解析 + journal 可打开，三者齐才启动拉单循环；
	// 任一不齐只记日志不启动——监控面不受影响，执行面绝不无验签根裸奔。
	var ordExec *orders.Executor
	if cfg.OrdersEnabled {
		ordExec = buildExecutor(cfg, client, alloc, tok, *stateDir)
	}

	log.Printf("[agent] 在册 agent_id=%d（registered_at=%d，平台 %s）", tok.AgentID, tok.RegisteredAt, cfg.PlatformURL)
	run(client, collector, ring, alloc, cfg, *stateDir, ordExec)
}

// buildExecutor 执行面装配（失败返回 nil 并记明原因；验签公钥指纹只露指纹不露材料）。
func buildExecutor(cfg *config.Config, client *uplink.Client, alloc *seqAllocator, tok *state.Token, dir string) *orders.Executor {
	pub, err := ordersig.ParsePubKey(cfg.OrderPubKeyB64)
	if err != nil {
		log.Printf("[agent] 执行面已开启但平台签名公钥不可用，不启动拉单循环（监控面不受影响）: %v", err)
		return nil
	}
	j, err := orders.OpenJournal(dir)
	if err != nil {
		log.Printf("[agent] 执行面 journal 打开失败，不启动拉单循环（监控面不受影响）: %v", err)
		return nil
	}
	ex := &orders.Executor{
		Client:  &orders.Client{Poster: client, NextSeq: alloc.Next, AgentVersion: version},
		Pub:     pub,
		Journal: j,
		HostID:  tok.HostID,
		Env:     orders.DefaultStepEnv(),
		Logf:    log.Printf,
	}
	log.Printf("[agent] 执行面已启用：拉单轮询 %ds，验签公钥指纹 %s，host_id=%d",
		cfg.OrderPollSec, ordersig.Fingerprint(pub), tok.HostID)
	return ex
}

// seqAllocator 全通道 seq 分配器：监控面与执行面共用一条单调链（平台按 agent 维度去重，
// 两面各自递增必撞号吞报——故统一经此互斥分配，先落盘后发送，宁空跑不重放）。
type seqAllocator struct {
	mu  sync.Mutex
	p   *state.Persisted
	dir string
}

// Next 分配下一 seq（递增 + 落盘后返回）。
func (a *seqAllocator) Next() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.p.Seq++
	_ = state.SavePersisted(a.dir, a.p)
	return a.p.Seq
}

// DroppedBase 持久化丢弃数基线（心跳 dropped_count 载荷 = 环形溢出 + 本基线）。
func (a *seqAllocator) DroppedBase() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.p.Dropped
}

// SaveBaseline 基线（pid/重启计数）互斥落盘（与 seq 分配同锁，防两面并发写 state.json 互覆盖）。
func (a *seqAllocator) SaveBaseline(prevPID, restartCount map[string]int64) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.p.PrevPID = prevPID
	a.p.RestartCount = restartCount
	return state.SavePersisted(a.dir, a.p)
}

// register 首装注册：重试退避；成功即落 token（0600）并焚除配置中的注册码。
// 注册报文顺带 host_facts 盘点（每次注册刷新 docker/系统事实——DK-3 触发面之一）。
func register(cfg *config.Config, id identity.Identity, dir, cfgPath string) *state.Token {
	facts := collect.CollectHostFacts()
	var lastErr error
	backoff := 3 * time.Second
	for i := 0; i < registerRetries; i++ {
		resp, err := uplink.Register(cfg.PlatformURL, cfg.RegistrationCode, uplink.Identity{
			Hostname: id.Hostname, MachineID: id.MachineID, BootID: id.BootID,
			OS: id.OS, Arch: id.Arch, AgentVersion: id.AgentVersion,
		}, facts, 10*time.Second)
		if err == nil {
			tok := &state.Token{AgentID: resp.AgentID, Token: resp.Token, RegisteredAt: resp.ServerTime, HostID: resp.HostID}
			if err := state.SaveToken(dir, tok); err != nil {
				log.Fatalf("[agent] token 落盘失败（须重发注册码轮换）: %v", err)
			}
			if err := config.SaveWithoutCode(cfgPath, cfg); err != nil {
				log.Printf("[agent] 注册码焚除失败（不影响在册身份，重装前须手工清）: %v", err)
			}
			log.Printf("[agent] 注册成功 agent_id=%d（token 已 0600 落盘，注册码已焚除）", resp.AgentID)
			return tok
		}
		lastErr = err
		log.Printf("[agent] 注册失败（%d/%d）: %v", i+1, registerRetries, lastErr)
		time.Sleep(backoff)
		backoff *= 2
	}
	log.Fatalf("[agent] 注册重试耗尽: %v（一次性注册码未被消费即未上网，修网络后重启服务重试）", lastErr)
	return nil
}

// run 主循环（监控面单 goroutine 顺序执行；seq 经 seqAllocator 与执行面共用一条单调链）：
// 变化检测轮（pollSec，事件即发）；心跳轮（heartbeatSec）；快照轮（reportSec，启动即报）；
// 漂移比对轮（driftScanSec）。发送失败不退出：事件留环形缓冲按时序补报，快照下轮收敛。
// 执行面开启时拉单循环以独立 goroutine 并行（ordExec 非 nil），与监控面互不阻塞。
func run(client *uplink.Client, collector *collect.Collector, ring *state.Ring,
	alloc *seqAllocator, cfg *config.Config, dir string, ordExec *orders.Executor) {

	persisted := alloc.p
	if ordExec != nil {
		go ordExec.Run(context.Background(), time.Duration(cfg.OrderPollSec)*time.Second)
	}

	hbTick := time.NewTicker(time.Duration(cfg.HeartbeatSec) * time.Second)
	defer hbTick.Stop()
	repTick := time.NewTicker(time.Duration(cfg.ReportSec) * time.Second)
	defer repTick.Stop()
	pollTick := time.NewTicker(time.Duration(cfg.PollSec) * time.Second)
	defer pollTick.Stop()
	driftTick := time.NewTicker(time.Duration(cfg.DriftScanSec) * time.Second)
	defer driftTick.Stop()

	wantFull := true // 启动即报全量（DESIGN §13.3 reports：60s + 启动即报）

	// 首轮立即采集并发首报（不等第一个 tick）。
	// 启动对账用「恢复的持久化基线」：跨 agent 自身重启/主机重启的 pid 更替也如实落
	// restart/start 事件（若用启动后的内存基线，事件会在快照重置基线时被吞掉）。
	insts := collector.Snapshot(nowMs())
	if insts != nil {
		detectChanges(collector, ring, nowMs(), persisted.PrevPID, insts)
		saveBaseline(alloc, collector)
		if ring.Pending() > 0 {
			sendEvents(client, ring, alloc)
		}
		wantFull = sendReport(client, collector, ring, alloc, cfg, insts, wantFull)
	}

	for {
		select {
		case <-pollTick.C:
			ts := nowMs()
			before := collector.PrevPIDSnapshot()
			insts := collector.Snapshot(ts)
			if insts == nil {
				continue
			}
			detectChanges(collector, ring, ts, before, insts)
			saveBaseline(alloc, collector)
			if ring.Pending() > 0 {
				sendEvents(client, ring, alloc)
			}
			if wantFull {
				wantFull = sendReport(client, collector, ring, alloc, cfg, insts, wantFull)
			}
		case <-hbTick.C:
			ts := nowMs()
			if req := sendHeartbeat(client, ring, alloc, ts); req {
				wantFull = true
			}
		case <-repTick.C:
			insts := collector.Snapshot(nowMs())
			if insts == nil {
				continue
			}
			wantFull = sendReport(client, collector, ring, alloc, cfg, insts, wantFull)
		case <-driftTick.C:
			ts := nowMs()
			_, changed := collector.HashWatchConfigs() // 漂移比对唯一定期入口（300s 一轮）
			for path, sum := range changed {
				_ = ring.Append(state.Event{
					UID:  uid(fmt.Sprintf("drift-%s-%d", path, ts)),
					Kind: "config_drift", TsMs: ts,
					Detail: map[string]any{"path": path, "sha256": sum},
				})
				log.Printf("[agent] 配置漂移: %s", path)
			}
			if ring.Pending() > 0 {
				sendEvents(client, ring, alloc)
			}
		}
	}
}

// detectChanges 进程启停/重启事件检测（与上轮 pid 基线对账；只报原始事实，不自合成健康结论）。
// 本轮消失的 unit（cgroup 目录被 systemd 清理）也按 stop 报——消失即事实。
func detectChanges(collector *collect.Collector, ring *state.Ring, ts int64,
	before map[string]int64, insts []collect.Instance) {

	current := map[string]bool{}
	for _, inst := range insts {
		current[inst.InstanceKey] = true
		curPID := int64(0)
		if inst.PID != nil {
			curPID = *inst.PID
		}
		prevPID, had := before[inst.InstanceKey]
		switch inst.ProcessState {
		case collect.ProcRunning:
			switch {
			case !had || prevPID == 0:
				_ = ring.Append(state.Event{UID: uid(fmt.Sprintf("start-%s-%d", inst.InstanceKey, ts)),
					Kind: "process_start", InstanceKey: inst.InstanceKey, TsMs: ts,
					Detail: map[string]any{"pid": curPID}})
			case prevPID != curPID:
				_ = ring.Append(state.Event{UID: uid(fmt.Sprintf("restart-%s-%d", inst.InstanceKey, ts)),
					Kind: "process_restart", InstanceKey: inst.InstanceKey, TsMs: ts,
					Detail: map[string]any{"pid": curPID, "prev_pid": prevPID}})
			}
		case collect.ProcExited, collect.ProcAbsent:
			if had && prevPID != 0 {
				_ = ring.Append(state.Event{UID: uid(fmt.Sprintf("stop-%s-%d", inst.InstanceKey, ts)),
					Kind: "process_stop", InstanceKey: inst.InstanceKey, TsMs: ts,
					Detail: map[string]any{"state": inst.ProcessState}})
			}
		}
	}
	for key, prevPID := range before {
		if !current[key] && prevPID != 0 {
			_ = ring.Append(state.Event{UID: uid(fmt.Sprintf("stop-%s-%d", key, ts)),
				Kind: "process_stop", InstanceKey: key, TsMs: ts,
				Detail: map[string]any{"state": collect.ProcAbsent}})
		}
	}
}

// sendHeartbeat 心跳：自统计 + 丢弃账；返回平台是否要求全量收敛。
func sendHeartbeat(client *uplink.Client, ring *state.Ring, alloc *seqAllocator, ts int64) bool {
	self := collect.ReadSelfStats(ts, collect.ClockTicks)
	dropped := ring.Dropped() + alloc.DroppedBase()
	payload := map[string]any{
		"proto_minor":    1,
		"agent_version":  version,
		"uptime_sec":     collect.UptimeSec(),
		"self_cpu_pct":   self.CPUPct,
		"self_mem_bytes": self.MemBytes,
		"dropped_count":  &dropped,
		"ts_agent":       ts,
	}
	seq := alloc.Next() // 先持久化后发送：宁空跑不重放
	resp, err := client.Send("/api/agent/v1/heartbeat", seq, payload)
	if err != nil {
		log.Printf("[agent] 心跳失败: %v", err)
		return false
	}
	return resp.WantFullReport
}

// sendReport 全量快照（快照语义：只报最新；超限裁配置清单重报）。返回平台 want_full_report 位。
func sendReport(client *uplink.Client, collector *collect.Collector, ring *state.Ring,
	alloc *seqAllocator, cfg *config.Config,
	insts []collect.Instance, wantFull bool) bool {

	hashes := collector.CurrentHashes()
	payloadInsts := make([]map[string]any, 0, len(insts))
	for _, in := range insts {
		cfs := make([]collect.ConfigFile, 0)
		for _, p := range cfg.WatchConfigs {
			if sum, ok := hashes[p]; ok {
				cfs = append(cfs, collect.ConfigFile{Path: p, SHA256: sum})
			}
		}
		payloadInsts = append(payloadInsts, map[string]any{
			"instance_key":     in.InstanceKey,
			"component_key":    in.ComponentKey,
			"process_state":    in.ProcessState,
			"port_state":       in.PortState,
			"version_observed": in.VersionObserved,
			"pid":              in.PID,
			"started_at":       in.StartedAt,
			"restart_count":    in.RestartCount,
			"cpu_pct":          in.CPUPct,
			"mem_bytes":        in.MemBytes,
			"config_files":     cfs,
		})
	}
	// host_facts 盘点顺带随全量快照刷新（DK-3/HM-4；快照周期 60s 设计值 ≫ 每日下限——
	// 每轮刷新即「每日顺带刷新」的超集，docker 两条版本命令为秒级轻探）
	payload := map[string]any{"proto_minor": 1, "instances": payloadInsts, "ts_agent": nowMs()}
	payload["host_facts"] = collect.CollectHostFacts()
	if b, err := json.Marshal(payload); err == nil && len(b) > 256<<10 {
		log.Printf("[agent] 快照超 256KB（%d 字节）：裁剪受管清单重报", len(b))
		for i := range payloadInsts {
			payloadInsts[i]["config_files"] = []collect.ConfigFile{}
		}
	}
	seq := alloc.Next()
	resp, err := client.Send("/api/agent/v1/reports", seq, payload)
	if err != nil {
		log.Printf("[agent] 快照上报失败: %v", err)
		return wantFull // 保持原要求位，下轮重试
	}
	log.Printf("[agent] 快照已收妥 acked=%d instances=%d", resp.AckedSeq, len(payloadInsts))
	return resp.WantFullReport
}

// sendEvents 事件补报（审计语义：环形缓冲按时序补报；发送成功才清账）。
func sendEvents(client *uplink.Client, ring *state.Ring, alloc *seqAllocator) {
	events := ring.TakeAll()
	if len(events) == 0 {
		return
	}
	items := make([]map[string]any, 0, len(events))
	for _, e := range events {
		items = append(items, map[string]any{
			"event_uid": e.UID, "kind": e.Kind, "instance_key": e.InstanceKey,
			"detail": e.Detail, "ts_agent": e.TsMs,
		})
	}
	payload := map[string]any{"proto_minor": 1, "events": items, "ts_agent": nowMs()}
	seq := alloc.Next()
	resp, err := client.Send("/api/agent/v1/events", seq, payload)
	if err != nil {
		log.Printf("[agent] 事件补报失败（%d 条留缓冲）: %v", len(events), err)
		return
	}
	log.Printf("[agent] 事件已收妥 acked=%d n=%d", resp.AckedSeq, len(events))
}

func saveBaseline(alloc *seqAllocator, collector *collect.Collector) {
	if err := alloc.SaveBaseline(collector.PrevPIDSnapshot(), collector.RestartCounts()); err != nil {
		log.Printf("[agent] 基线落盘失败: %v", err)
	}
}

func nowMs() int64 { return time.Now().UnixMilli() }

func uid(base string) string { return fmt.Sprintf("%s-%s", uidSalt, base) }

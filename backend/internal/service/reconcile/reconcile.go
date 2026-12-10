// reconcile.go —— 复探对账服务本体。
//
// 一轮（Run）：对每个已部署实例（undeployed/deploying/演示实例除外）取真机事实 → 与平台登记比对 →
// 写回 component_instances.status（CAS）+ 对账行；状态翻转同事务落审计与站内事件（每次翻转一条）。
//
// 取证优先级（常驻服务）：
//  1. systemd 实例 + 主机 Agent 在线 + 该实例 Agent 快照新鲜且为 running/exited → 用快照，不开 SSH；
//  2. 否则 SSH：systemd=systemctl is-active + show（LoadState/ActiveState/SubState/ExecMainStatus/
//     NRestarts/时刻）；docker=docker inspect -f（State.Status/ExitCode/RestartCount/FinishedAt）；
//  3. 通道不可用（无凭据/指纹未登记/不可达/鉴权失败）→ unknown（灰）并写原因，绝不保留原登记绿。
//
// 一次性任务型组件（IsOneshot）：只看最近一次运行退出码记录（平台 oneshot_runs + 主机侧
// ExecMainStatus/State.ExitCode），状态只许 oneshot_succeeded/oneshot_failed/oneshot_never_run
// （通道不可用且平台无记录=unknown）；被当常驻服务拉起/重启循环判 oneshot_failed 并写原因。
// 复探从不发 start/stop/restart。
package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// 真机观测态（对账行 observed）。
const (
	ObsRunning      = "running"
	ObsExited       = "exited"
	ObsFailed       = "failed"
	ObsAbsent       = "absent" // 无实体：平台登记有、主机上没有
	ObsRestartLoop  = "restart_loop"
	ObsTransitional = "transitional"
	ObsUnknown      = "unknown"
	ObsSucceeded    = "succeeded" // 一次性：最近运行成功
	ObsNeverRun     = "never_run" // 一次性：无运行记录
)

// 取证来源（对账行 source）。
const (
	SrcSSHSystemd         = "ssh_systemd"
	SrcSSHDocker          = "ssh_docker"
	SrcAgent              = "agent_snapshot"
	SrcOneshotRecord      = "oneshot_record"
	SrcChannelUnavailable = "channel_unavailable"
)

// 实例通道。
const (
	ChannelSystemd = "systemd"
	ChannelDocker  = "docker"
)

// 触发方式。
const (
	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
)

// SystemActor 定期复探的审计操作者名。
const SystemActor = "system:reconcile"

const (
	DefaultInterval         = 5 * time.Minute
	defaultRestartLoopDelta = 3
	defaultAgentFreshness   = 10 * time.Minute
	hostBudget              = 90 * time.Second
)

// Service 复探对账服务。ChanOpen 为通道注入点（单测 fake；生产 nil→按主机登记材料建 SSH）。
type Service struct {
	DB   *repo.DB
	Pool *sshx.Pool
	MK   *masterkey.Manager

	ChanOpen func(ctx context.Context, hostID int64) (sshx.Channel, func(), error)
	Now      func() time.Time

	Interval         time.Duration // 调度周期（判重启循环窗口用；缺省 5 分钟）
	RestartLoopDelta int           // 重启循环阈值：同源计数两轮差 ≥N（缺省 3）
	AgentFreshness   time.Duration // Agent 快照新鲜度（缺省 10 分钟）

	runMu sync.Mutex // 周期轮与手动轮串行
}

// RunOptions 一轮参数。HostID>0 只复探该主机。
type RunOptions struct {
	Trigger string
	Actor   repo.AuditActor
	HostID  int64
}

// InstanceResult 单实例本轮结论（报告用）。
type InstanceResult struct {
	repo.ReconcileState
	HostName     string `json:"host_name"`
	InstanceName string `json:"instance_name"`
	Flipped      bool   `json:"flipped"`
	Skipped      bool   `json:"skipped"`
	SkipNote     string `json:"skip_note,omitempty"`
}

// RunReport 一轮运行报告。
type RunReport struct {
	RunID      int64            `json:"run_id"`
	Trigger    string           `json:"trigger"`
	HostID     *int64           `json:"host_id"`
	StartedAt  int64            `json:"started_at"`
	FinishedAt int64            `json:"finished_at"`
	Total      int              `json:"total"`
	Mismatched int              `json:"mismatched"`
	Flipped    int              `json:"flipped"`
	Unknown    int              `json:"unknown"`
	Skipped    int              `json:"skipped"`
	Results    []InstanceResult `json:"results"`
	Note       string           `json:"note,omitempty"`
}

// LastView 最近一轮视图（查询端点出参）。
type LastView struct {
	Run         *repo.ReconcileRun    `json:"run"`
	States      []repo.ReconcileState `json:"states"`
	IntervalSec int                   `json:"interval_sec"`
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func (s *Service) interval() time.Duration {
	if s.Interval > 0 {
		return s.Interval
	}
	return DefaultInterval
}

func (s *Service) loopDelta() int64 {
	if s.RestartLoopDelta > 0 {
		return int64(s.RestartLoopDelta)
	}
	return defaultRestartLoopDelta
}

func (s *Service) agentFreshness() time.Duration {
	if s.AgentFreshness > 0 {
		return s.AgentFreshness
	}
	return defaultAgentFreshness
}

// loopWindow 无同源基线时判重启循环的最近启动窗口（2 个周期，至少 10 分钟）。
func (s *Service) loopWindow() time.Duration {
	w := 2 * s.interval()
	if w < 10*time.Minute {
		w = 10 * time.Minute
	}
	return w
}

// Last 最近一轮运行账 + 对账行（hostID>0 只取该主机）。
func (s *Service) Last(hostID int64) (*LastView, error) {
	run, err := s.DB.LatestReconcileRun()
	if err != nil {
		return nil, err
	}
	states, err := s.DB.ListReconcileStates(hostID)
	if err != nil {
		return nil, err
	}
	return &LastView{Run: run, States: states, IntervalSec: int(s.interval() / time.Second)}, nil
}

// Run 执行一轮复探对账。
func (s *Service) Run(ctx context.Context, opt RunOptions) (*RunReport, error) {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if opt.Trigger == "" {
		opt.Trigger = TriggerSchedule
	}
	if opt.Actor.Name == "" {
		opt.Actor = repo.AuditActor{Name: SystemActor}
	}
	rep := &RunReport{Trigger: opt.Trigger, StartedAt: s.now().UnixMilli(), Results: []InstanceResult{}}
	if opt.HostID > 0 {
		h := opt.HostID
		rep.HostID = &h
	}
	targets, err := s.DB.ListReconcileTargets(opt.HostID)
	if err != nil {
		return nil, err
	}
	order := []int64{}
	byHost := map[int64][]repo.ReconcileTarget{}
	demo := 0
	for _, t := range targets {
		if strings.HasPrefix(t.InstanceName, model.DemoLabelPrefix) || strings.HasPrefix(t.HostName, model.DemoLabelPrefix) {
			demo++ // 演示实例不对真机复探（不改其状态）
			continue
		}
		if _, ok := byHost[t.HostID]; !ok {
			order = append(order, t.HostID)
		}
		byHost[t.HostID] = append(byHost[t.HostID], t)
	}
	for _, hostID := range order {
		if ctx.Err() != nil {
			break
		}
		rep.Results = append(rep.Results, s.reconcileHost(ctx, hostID, byHost[hostID], opt.Actor)...)
	}
	for _, r := range rep.Results {
		rep.Total++
		if r.Skipped {
			rep.Skipped++
			continue
		}
		if r.Mismatch {
			rep.Mismatched++
		}
		if r.Flipped {
			rep.Flipped++
		}
		if r.FinalStatus == model.InstanceUnknown {
			rep.Unknown++
		}
	}
	notes := []string{}
	if demo > 0 {
		notes = append(notes, fmt.Sprintf("演示实例 %d 个不参与真机复探", demo))
	}
	if ctx.Err() != nil {
		notes = append(notes, "本轮被取消/超时，未完成的实例留待下一轮")
	}
	rep.Note = strings.Join(notes, "；")
	rep.FinishedAt = s.now().UnixMilli()
	runID, err := s.DB.InsertReconcileRun(repo.ReconcileRun{
		Trigger: rep.Trigger, Actor: opt.Actor.Name, HostID: rep.HostID, StartedAt: rep.StartedAt,
		FinishedAt: rep.FinishedAt, Total: rep.Total, Mismatched: rep.Mismatched, Flipped: rep.Flipped,
		Unknown: rep.Unknown, Skipped: rep.Skipped, Note: rep.Note,
	})
	if err != nil {
		return rep, fmt.Errorf("运行账落库失败: %w", err)
	}
	rep.RunID = runID
	return rep, nil
}

// hostCtx 单主机复探上下文：SSH 通道惰性建立（全部实例都走 Agent 快照时不开 SSH）。
type hostCtx struct {
	s       *Service
	ctx     context.Context
	hostID  int64
	opened  bool
	ch      sshx.Channel
	closeFn func()
	chanErr string
}

func (h *hostCtx) channel() (sshx.Channel, string) {
	if !h.opened {
		h.opened = true
		ch, closeFn, err := h.s.dial(h.ctx, h.hostID)
		switch {
		case err != nil:
			h.chanErr = describeChanErr(err)
		case ch == nil:
			h.chanErr = "通道建立未返回连接"
		default:
			h.ch, h.closeFn = ch, closeFn
		}
	}
	return h.ch, h.chanErr
}

func (h *hostCtx) close() {
	if h.closeFn != nil {
		h.closeFn()
	}
}

// verdict 单实例判定。
type verdict struct {
	Observed     string
	Status       string
	Source       string
	Reason       string
	RestartCount *int64
	ExitCode     *int64
	SinceAt      *int64
	Evidence     any
}

func (s *Service) reconcileHost(ctx context.Context, hostID int64, targets []repo.ReconcileTarget, actor repo.AuditActor) []InstanceResult {
	hctx, cancel := context.WithTimeout(ctx, hostBudget)
	defer cancel()
	hc := &hostCtx{s: s, ctx: hctx, hostID: hostID}
	defer hc.close()

	agentOnline := false
	if ag, err := s.DB.AgentForHost(hostID); err == nil && ag != nil && ag.Status == model.AgentOnline {
		agentOnline = true
	}
	out := make([]InstanceResult, 0, len(targets))
	for _, t := range targets {
		prev, _ := s.DB.GetReconcileState(t.InstanceID)
		kind := KindService
		if IsOneshot(t.ComponentKey, t.Probe, t.Ports) {
			kind = KindOneshot
		}
		channel := ChannelSystemd
		if t.ContainerName != "" {
			channel = ChannelDocker
		}
		var v verdict
		if kind == KindOneshot {
			v = s.evalOneshot(hc, t, channel)
		} else {
			v = s.evalService(hc, t, channel, prev, agentOnline)
		}
		checked := s.now().UnixMilli()
		st := repo.ReconcileState{
			InstanceID: t.InstanceID, HostID: t.HostID, ComponentKey: t.ComponentKey, Kind: kind,
			Channel: channel, Source: v.Source, Observed: v.Observed, RegisteredStatus: t.Status,
			FinalStatus: v.Status, Mismatch: v.Status != t.Status, Reason: v.Reason,
			RestartCount: v.RestartCount, ExitCode: v.ExitCode, SinceAt: v.SinceAt, CheckedAt: checked,
		}
		if st.Mismatch {
			st.Reason = strings.TrimRight(st.Reason, "。") + "，平台原登记 " + t.Status
		}
		if v.Evidence != nil {
			if b, err := json.Marshal(v.Evidence); err == nil {
				st.Evidence = b
			}
		}
		res := InstanceResult{ReconcileState: st, HostName: t.HostName, InstanceName: t.InstanceName}
		oc, err := s.DB.ApplyReconcileResult(st, t.HostName, actor)
		switch {
		case err != nil:
			res.Skipped, res.SkipNote = true, "写回失败："+err.Error()
		case oc.Skipped:
			res.Skipped, res.SkipNote = true, "本轮读后实例状态已被部署/卸载链改为 "+oc.CurStatus+"，不抢写，下一轮再对"
		default:
			res.Flipped = oc.Flipped
			if oc.Flipped {
				ft := checked
				res.FlippedAt = &ft
			} else if prev != nil {
				res.FlippedAt = prev.FlippedAt
			}
		}
		out = append(out, res)
	}
	return out
}

// unitOf 实例 unit 名（回写缺失时按部署口径 mibui-<key>.service 推导）。
func unitOf(t repo.ReconcileTarget) string {
	if t.UnitName != "" {
		return t.UnitName
	}
	return "mibui-" + t.ComponentKey + ".service"
}

func unavailable(cause string) verdict {
	return verdict{Observed: ObsUnknown, Status: model.InstanceUnknown, Source: SrcChannelUnavailable,
		Reason: "通道不可用：" + cause + "——无法复探，状态置未知（不保留原登记）"}
}

// ---- 常驻服务 ----

func (s *Service) evalService(hc *hostCtx, t repo.ReconcileTarget, channel string, prev *repo.ReconcileState, agentOnline bool) verdict {
	if channel == ChannelSystemd && agentOnline {
		if obs, err := s.DB.LatestAgentObservation(t.InstanceID); err == nil && obs != nil &&
			s.now().UnixMilli()-obs.TsRecv <= s.agentFreshness().Milliseconds() {
			if v, ok := s.decideAgent(obs, prev); ok {
				return v
			}
		}
	}
	ch, cerr := hc.channel()
	if ch == nil {
		return unavailable(cerr)
	}
	if channel == ChannelDocker {
		r, err := runRead(hc.ctx, ch, dockerCommand(t.ContainerName))
		if err != nil {
			return verdict{Observed: ObsUnknown, Status: model.InstanceUnknown, Source: SrcSSHDocker,
				Reason: "复探命令执行失败（" + describeChanErr(err) + "）——状态置未知"}
		}
		return s.decideDocker(t.ContainerName, r, prev)
	}
	unit := unitOf(t)
	r, err := runRead(hc.ctx, ch, systemdCommand(unit))
	if err != nil {
		return verdict{Observed: ObsUnknown, Status: model.InstanceUnknown, Source: SrcSSHSystemd,
			Reason: "复探命令执行失败（" + describeChanErr(err) + "）——状态置未知"}
	}
	return s.decideSystemd(unit, parseSystemd(r.Stdout), prev)
}

// restartLoop 重启循环识别：同源计数两轮差 ≥ 阈值；无同源基线时，累计 ≥ 阈值且最近一次启动在窗口内。
func (s *Service) restartLoop(cur *int64, prev *repo.ReconcileState, src string, startAgeSec float64, ageKnown bool) (bool, string) {
	if cur == nil {
		return false, ""
	}
	th := s.loopDelta()
	if prev != nil && prev.Source == src && prev.RestartCount != nil && *cur >= *prev.RestartCount {
		d := *cur - *prev.RestartCount
		if d >= th {
			return true, fmt.Sprintf("重启次数 %d 次（距上轮复探 +%d）", *cur, d)
		}
		return false, ""
	}
	w := s.loopWindow()
	if *cur >= th && ageKnown && startAgeSec <= w.Seconds() {
		return true, fmt.Sprintf("重启次数 %d 次且最近一次启动在 %s 内", *cur, durStr(w))
	}
	return false, ""
}

func tsPhrase(raw string, age float64, ok bool) string {
	p := raw
	if p == "" {
		p = "（时刻取不到）"
	}
	if ok {
		p += "（已 " + durStr(time.Duration(age*float64(time.Second))) + "）"
	}
	return p
}

func strOr(p *int64, dflt string) string {
	if p == nil {
		return dflt
	}
	return fmt.Sprintf("%d", *p)
}

func (s *Service) decideSystemd(unit string, f systemdFacts, prev *repo.ReconcileState) verdict {
	nowMs := s.now().UnixMilli()
	v := verdict{Source: SrcSSHSystemd, Evidence: map[string]any{"unit": unit, "systemd": f}}
	load := f.get("LoadState")
	switch {
	case load == "":
		v.Observed, v.Status = ObsUnknown, model.InstanceUnknown
		v.Reason = "systemctl show 无回执（未取到 LoadState），无法判定"
		return v
	case load == "not-found":
		v.Observed, v.Status = ObsAbsent, model.InstanceDown
		v.Reason = fmt.Sprintf("无实体：主机上不存在 unit %s（LoadState=not-found）——平台登记有、主机上没有", unit)
		return v
	case load != "loaded":
		v.Observed, v.Status = ObsFailed, model.InstanceDown
		v.Reason = fmt.Sprintf("unit %s 不可运行（LoadState=%s）", unit, load)
		return v
	}
	nr := f.intProp("NRestarts")
	v.RestartCount, v.ExitCode = nr, f.intProp("ExecMainStatus")
	active, sub := f.get("ActiveState"), f.get("SubState")
	activeAge, activeAgeOK := f.monoAgeSec("ActiveEnterTimestampMonotonic")
	inactAge, inactAgeOK := f.monoAgeSec("InactiveEnterTimestampMonotonic")
	loop, loopNote := s.restartLoop(nr, prev, SrcSSHSystemd, activeAge, activeAgeOK)
	switch active {
	case "active":
		v.SinceAt = f.sinceMs(nowMs, "ActiveEnterTimestampMonotonic")
		if loop {
			v.Observed, v.Status = ObsRestartLoop, model.InstanceDegraded
			v.Reason = fmt.Sprintf("systemd 报告 active (%s)，但%s，疑似重启循环", sub, loopNote)
		} else {
			v.Observed, v.Status = ObsRunning, model.InstanceRunning
			v.Reason = fmt.Sprintf("systemd 报告 active (%s) 自 %s", sub, tsPhrase(f.rawTS("ActiveEnterTimestamp"), activeAge, activeAgeOK))
		}
	case "activating":
		if sub == "auto-restart" {
			v.Observed, v.Status = ObsRestartLoop, model.InstanceDown
			v.Reason = fmt.Sprintf("systemd 处于 activating (auto-restart)：进程反复退出被自动拉起，重启次数 %s 次，疑似重启循环（最近退出码 %s）",
				strOr(nr, "未知"), strOr(v.ExitCode, "未知"))
		} else {
			v.Observed, v.Status = ObsTransitional, model.InstanceDegraded
			v.Reason = fmt.Sprintf("systemd 报告 activating (%s)：启动未完成", sub)
		}
	case "failed":
		v.Observed, v.Status = ObsFailed, model.InstanceDown
		v.SinceAt = f.sinceMs(nowMs, "InactiveEnterTimestampMonotonic")
		v.Reason = fmt.Sprintf("systemd 报告 failed (%s)，Result=%s，退出码 %s，自 %s", sub, f.get("Result"),
			strOr(v.ExitCode, "未知"), tsPhrase(f.rawTS("InactiveEnterTimestamp"), inactAge, inactAgeOK))
	case "inactive":
		v.Observed, v.Status = ObsExited, model.InstanceDown
		v.SinceAt = f.sinceMs(nowMs, "InactiveEnterTimestampMonotonic")
		v.Reason = fmt.Sprintf("systemd 报告 inactive (%s) 自 %s（退出码 %s）", sub,
			tsPhrase(f.rawTS("InactiveEnterTimestamp"), inactAge, inactAgeOK), strOr(v.ExitCode, "未知"))
	case "deactivating", "reloading":
		v.Observed, v.Status = ObsTransitional, model.InstanceDegraded
		v.Reason = fmt.Sprintf("systemd 报告 %s (%s)：处于过渡态", active, sub)
	default:
		v.Observed, v.Status = ObsUnknown, model.InstanceUnknown
		v.Reason = fmt.Sprintf("systemd ActiveState=%q 无法判定", active)
	}
	return v
}

func (s *Service) decideAgent(obs *repo.AgentInstanceObs, prev *repo.ReconcileState) (verdict, bool) {
	at := time.UnixMilli(obs.TsRecv).UTC().Format("2006-01-02 15:04:05Z")
	v := verdict{Source: SrcAgent, RestartCount: obs.RestartCount, Evidence: map[string]any{"agent": obs}}
	switch obs.ProcessState {
	case model.ProcStateRunning:
		var age float64
		ageOK := false
		if obs.StartedAt != nil {
			age, ageOK = float64(s.now().UnixMilli()-*obs.StartedAt)/1000, true
			v.SinceAt = obs.StartedAt
		}
		if loop, note := s.restartLoop(obs.RestartCount, prev, SrcAgent, age, ageOK); loop {
			v.Observed, v.Status = ObsRestartLoop, model.InstanceDegraded
			v.Reason = fmt.Sprintf("Agent 快照（%s）：进程在跑，但%s，疑似重启循环", at, note)
		} else {
			v.Observed, v.Status = ObsRunning, model.InstanceRunning
			v.Reason = fmt.Sprintf("Agent 快照（%s）：进程在跑（pid=%s）", at, strOr(obs.PID, "未知"))
		}
		return v, true
	case model.ProcStateExited:
		v.Observed, v.Status = ObsExited, model.InstanceDown
		v.Reason = fmt.Sprintf("Agent 快照（%s）：unit 在、进程已退出", at)
		return v, true
	}
	return verdict{}, false // absent/unknown：快照不足以区分「无实体」与「未加载」，退 SSH 核实
}

func (s *Service) decideDocker(container string, r *sshx.RunResult, prev *repo.ReconcileState) verdict {
	v := verdict{Source: SrcSSHDocker}
	if r.ExitCode != 0 {
		v.Evidence = map[string]any{"container": container, "exit": r.ExitCode, "stderr": firstLine(r.Stderr)}
		switch {
		case dockerAbsent(r):
			v.Observed, v.Status = ObsAbsent, model.InstanceDown
			v.Reason = fmt.Sprintf("无实体：主机上不存在容器 %s（docker inspect: No such object）——平台登记有、主机上没有", container)
		case r.ExitCode == 127 || strings.Contains(r.Stderr, "command not found"):
			v.Observed, v.Status = ObsUnknown, model.InstanceUnknown
			v.Reason = "主机上无 docker 命令（exit 127），无法复探容器"
		default:
			v.Observed, v.Status = ObsUnknown, model.InstanceUnknown
			v.Reason = fmt.Sprintf("docker inspect 失败（exit=%d：%s），无法判定", r.ExitCode, firstLine(r.Stderr+" "+r.Stdout))
		}
		return v
	}
	f, ok := parseDocker(r.Stdout)
	v.Evidence = map[string]any{"container": container, "docker": f}
	if !ok {
		v.Observed, v.Status = ObsUnknown, model.InstanceUnknown
		v.Reason = "docker inspect 回执无法解析，无法判定"
		return v
	}
	v.RestartCount, v.ExitCode = f.RestartCount, f.ExitCode
	nowMs := s.now().UnixMilli()
	switch f.Status {
	case "running":
		started := dockerTimeMs(f.StartedAt)
		v.SinceAt = started
		var age float64
		if started != nil {
			age = float64(nowMs-*started) / 1000
		}
		loop, note := s.restartLoop(f.RestartCount, prev, SrcSSHDocker, age, started != nil)
		if f.Restarting || loop {
			if note == "" {
				note = "容器处于重启中"
			}
			v.Observed, v.Status = ObsRestartLoop, model.InstanceDegraded
			v.Reason = fmt.Sprintf("docker 报告 running，但%s，疑似重启循环", note)
		} else {
			v.Observed, v.Status = ObsRunning, model.InstanceRunning
			v.Reason = "docker 报告 running 自 " + f.StartedAt
		}
	case "restarting":
		v.Observed, v.Status = ObsRestartLoop, model.InstanceDown
		v.Reason = fmt.Sprintf("docker 报告 restarting：容器反复退出被拉起，重启次数 %s 次，疑似重启循环（最近退出码 %s）",
			strOr(f.RestartCount, "未知"), strOr(f.ExitCode, "未知"))
	case "exited", "dead":
		v.Observed, v.Status = ObsExited, model.InstanceDown
		v.SinceAt = dockerTimeMs(f.FinishedAt)
		v.Reason = fmt.Sprintf("docker 报告 %s（退出码 %s）自 %s", f.Status, strOr(f.ExitCode, "未知"), f.FinishedAt)
	case "created":
		v.Observed, v.Status = ObsExited, model.InstanceDown
		v.Reason = "docker 报告 created：容器已建但从未启动"
	case "paused":
		v.Observed, v.Status = ObsTransitional, model.InstanceDegraded
		v.Reason = "docker 报告 paused：容器被暂停"
	default:
		v.Observed, v.Status = ObsUnknown, model.InstanceUnknown
		v.Reason = fmt.Sprintf("docker State.Status=%q 无法判定", f.Status)
	}
	return v
}

// ---- 一次性任务型 ----

type oneshotRec struct {
	ExitCode   int64  `json:"exit_code"`
	FinishedAt *int64 `json:"finished_at"`
	Raw        string `json:"raw,omitempty"`
	Source     string `json:"source"`
}

// oneshotFromSystemd 主机侧 systemd 事实 → 最近退出记录 + 常驻建模异常（unit 不存在=正常：只投递二进制）。
func oneshotFromSystemd(f systemdFacts, nowMs int64) (*oneshotRec, string, string) {
	if f.get("LoadState") != "loaded" {
		return nil, "", ""
	}
	active, sub, typ, restart := f.get("ActiveState"), f.get("SubState"), f.get("Type"), f.get("Restart")
	nr := f.intProp("NRestarts")
	anomaly := ""
	if sub == "auto-restart" || (nr != nil && *nr > 0) || (restart != "" && restart != "no") ||
		(active == "active" && sub == "running" && typ != "oneshot") {
		anomaly = fmt.Sprintf("systemd 报告 %s (%s)，Type=%s，Restart=%s，重启次数 %s 次", active, sub,
			typ, restart, strOr(nr, "未知"))
	}
	note := ""
	if active == "activating" && sub == "start" {
		note = "当前有一次运行在执行中（未计入最近运行）"
	}
	var rec *oneshotRec
	if raw := f.rawTS("ExecMainExitTimestamp"); raw != "" {
		if code := f.intProp("ExecMainStatus"); code != nil {
			rec = &oneshotRec{ExitCode: *code, FinishedAt: f.sinceMs(nowMs, "ExecMainExitTimestampMonotonic"), Raw: raw, Source: "host_systemd"}
		}
	}
	return rec, anomaly, note
}

// oneshotFromDocker 主机侧 docker 事实 → 最近退出记录 + 常驻建模异常（容器不存在=正常）。
func oneshotFromDocker(r *sshx.RunResult) (*oneshotRec, string, string, string) {
	if r.ExitCode != 0 {
		if dockerAbsent(r) {
			return nil, "", "", ""
		}
		return nil, "", "", fmt.Sprintf("docker inspect 失败（exit=%d：%s）", r.ExitCode, firstLine(r.Stderr+" "+r.Stdout))
	}
	f, ok := parseDocker(r.Stdout)
	if !ok {
		return nil, "", "", "docker inspect 回执无法解析"
	}
	anomaly := ""
	rc := int64(0)
	if f.RestartCount != nil {
		rc = *f.RestartCount
	}
	if f.Restarting || f.Status == "restarting" || f.Status == "running" || rc > 0 ||
		f.RestartPolicy == "always" || f.RestartPolicy == "unless-stopped" || f.RestartPolicy == "on-failure" {
		anomaly = fmt.Sprintf("docker 报告 %s，重启策略=%s，重启次数 %d 次", f.Status, f.RestartPolicy, rc)
	}
	var rec *oneshotRec
	if (f.Status == "exited" || f.Status == "dead" || f.Status == "restarting") && f.ExitCode != nil {
		if fin := dockerTimeMs(f.FinishedAt); fin != nil {
			rec = &oneshotRec{ExitCode: *f.ExitCode, FinishedAt: fin, Raw: f.FinishedAt, Source: "host_docker"}
		}
	}
	return rec, anomaly, "", ""
}

func lastRunPhrase(rec *oneshotRec) string {
	if rec == nil {
		return ""
	}
	res := "成功"
	if rec.ExitCode != 0 {
		res = "失败"
	}
	at := rec.Raw
	if at == "" && rec.FinishedAt != nil {
		at = time.UnixMilli(*rec.FinishedAt).UTC().Format("2006-01-02 15:04:05Z")
	}
	src := map[string]string{"platform": "平台运行记录", "host_systemd": "主机 systemd 退出记录", "host_docker": "主机容器退出记录"}[rec.Source]
	return fmt.Sprintf("最近运行：%s（退出码 %d，%s，来源 %s）", res, rec.ExitCode, at, src)
}

func (s *Service) evalOneshot(hc *hostCtx, t repo.ReconcileTarget, channel string) verdict {
	nowMs := s.now().UnixMilli()
	var platformRec *oneshotRec
	if pr, err := s.DB.LatestOneshotRun(t.InstanceID); err == nil && pr != nil {
		fin := pr.FinishedAt
		platformRec = &oneshotRec{ExitCode: pr.ExitCode, FinishedAt: &fin, Source: "platform",
			Raw: time.UnixMilli(pr.FinishedAt).UTC().Format("2006-01-02 15:04:05Z")}
	}
	var hostRec *oneshotRec
	anomaly, note, hostErr := "", "", ""
	src := SrcSSHSystemd
	if channel == ChannelDocker {
		src = SrcSSHDocker
	}
	ev := map[string]any{"oneshot_basis": OneshotReason(t.ComponentKey, t.Probe, t.Ports), "platform_record": platformRec}
	ch, cerr := hc.channel()
	if ch == nil {
		hostErr = "通道不可用：" + cerr
	} else if channel == ChannelDocker {
		r, err := runRead(hc.ctx, ch, dockerCommand(t.ContainerName))
		if err != nil {
			hostErr = "复探命令执行失败（" + describeChanErr(err) + "）"
		} else {
			hostRec, anomaly, note, hostErr = oneshotFromDocker(r)
			ev["docker_exit"], ev["docker_out"] = r.ExitCode, firstLine(r.Stdout)
		}
	} else {
		unit := unitOf(t)
		r, err := runRead(hc.ctx, ch, systemdCommand(unit))
		if err != nil {
			hostErr = "复探命令执行失败（" + describeChanErr(err) + "）"
		} else {
			f := parseSystemd(r.Stdout)
			hostRec, anomaly, note = oneshotFromSystemd(f, nowMs)
			ev["unit"], ev["systemd"] = unit, f
		}
	}
	ev["host_record"] = hostRec
	chosen := platformRec
	if hostRec != nil && (chosen == nil || (hostRec.FinishedAt != nil && *hostRec.FinishedAt > *chosen.FinishedAt)) {
		chosen = hostRec
	}
	v := verdict{Evidence: ev}
	if chosen != nil {
		ec := chosen.ExitCode
		v.ExitCode, v.SinceAt = &ec, chosen.FinishedAt
	}
	switch {
	case anomaly != "":
		v.Observed, v.Status, v.Source = ObsRestartLoop, StatusOneshotFailed, src
		v.Reason = "一次性工具被当常驻服务运行/重启循环：" + anomaly +
			"；一次性任务不应建常驻 unit、不应自动重启（复探不重启、不干预，需按一次性任务重新部署）"
		if p := lastRunPhrase(chosen); p != "" {
			v.Reason += "；" + p
		}
	case chosen != nil:
		v.Source = SrcOneshotRecord
		if chosen.ExitCode == 0 {
			v.Observed, v.Status = ObsSucceeded, StatusOneshotSucceeded
		} else {
			v.Observed, v.Status = ObsFailed, StatusOneshotFailed
		}
		v.Reason = lastRunPhrase(chosen)
		if hostErr != "" {
			v.Reason += "（主机侧未复核：" + hostErr + "）"
		}
	case hostErr != "":
		v.Observed, v.Status, v.Source = ObsUnknown, model.InstanceUnknown, SrcChannelUnavailable
		v.Reason = hostErr + "；平台亦无一次性运行记录——无法判定最近运行，状态置未知"
	default:
		v.Observed, v.Status, v.Source = ObsNeverRun, StatusOneshotNeverRun, SrcOneshotRecord
		v.Reason = "未运行：平台无一次性运行记录，主机上也无该工具的退出记录"
	}
	if note != "" {
		v.Reason += "；" + note
	}
	return v
}

// ---- 通道 ----

// dial 按主机登记材料建 SSH（与 hostinfo/deploy 同口径：指纹强制比对、凭据解密只驻内存且必审计）。
// 前置缺项（无管理 IP/无凭据/指纹未登记）直接报因，不去连。
func (s *Service) dial(ctx context.Context, hostID int64) (sshx.Channel, func(), error) {
	if s.ChanOpen != nil {
		return s.ChanOpen(ctx, hostID)
	}
	h, err := s.DB.GetHost(hostID)
	if err != nil {
		return nil, nil, fmt.Errorf("主机 %d 不可读: %w", hostID, err)
	}
	if h == nil {
		return nil, nil, fmt.Errorf("主机 %d 不存在或已退役", hostID)
	}
	if strings.TrimSpace(h.MgmtIP) == "" {
		return nil, nil, errors.New("主机未登记管理 IP")
	}
	if h.CredentialID == nil {
		return nil, nil, errors.New("主机未绑定 SSH 凭据")
	}
	if h.HostKeyFingerprint == nil || strings.TrimSpace(*h.HostKeyFingerprint) == "" {
		return nil, nil, errors.New("SSH host key 指纹未登记（禁本次信任，需先在主机详情登记指纹）")
	}
	if s.MK == nil || s.Pool == nil {
		return nil, nil, errors.New("复探服务未装配 SSH 通道（主密钥/连接池缺）")
	}
	cfg := sshx.DialConfig{Host: h.MgmtIP, Port: h.SSHPort, User: h.SSHUser, HostKeyFingerprint: *h.HostKeyFingerprint}
	row, err := s.DB.GetCredentialFullByID(*h.CredentialID)
	if err != nil {
		return nil, nil, fmt.Errorf("SSH 凭据档案 %d 读取失败: %w", *h.CredentialID, err)
	}
	if row == nil {
		return nil, nil, fmt.Errorf("SSH 凭据档案 %d 不存在", *h.CredentialID)
	}
	plain, err := s.MK.DecryptWithAudit(s.DB, nil, "reconcile",
		model.AuditTargetCredential, fmt.Sprintf("%d", *h.CredentialID), row.SecretEnc)
	if err != nil {
		return nil, nil, errors.New("SSH 凭据解密失败（已审计）")
	}
	sshx.ApplyCredentialSecret(&cfg, row.Kind == model.CredentialKindSSHPassword, plain)
	client, err := s.Pool.Get(cfg)
	if err != nil {
		return nil, nil, err
	}
	if err := client.Probe(ctx); err != nil {
		return nil, nil, err
	}
	return client, func() { _ = client.Close() }, nil
}

// describeChanErr 通道错误 → 人话原因（按 sshx 分类）。
func describeChanErr(err error) string {
	if err == nil {
		return ""
	}
	detail := err.Error()
	var se *sshx.Error
	if errors.As(err, &se) {
		detail = firstLine(se.Detail)
	}
	switch sshx.KindOf(err) {
	case sshx.ErrKindConnect:
		return "主机不可达（SSH 连接失败：" + detail + "）"
	case sshx.ErrKindAuth:
		return "SSH 鉴权失败（" + detail + "）"
	case sshx.ErrKindFingerprint:
		return "SSH host key 指纹不符（已断开，禁放行）"
	case sshx.ErrKindTimeout:
		return "SSH 超时（" + detail + "）"
	case sshx.ErrKindProtocol:
		return "SSH 会话建立失败（" + detail + "）"
	}
	return firstLine(detail)
}

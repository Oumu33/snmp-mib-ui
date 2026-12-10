// Package agentup —— Agent 上报面服务（WP-05；DESIGN §13.3 监控面协议）。
// 职责：报文体校验（未知枚举整单回执 rejected_proto）、时钟偏差口径、
// want_full_report 判定、失联清扫周期作业（90s 三周期翻转 + agent_lost 事件）。
// 落库编排全部经 repo 单写通道；本包不直接写 SQL。
package agentup

import (
	"fmt"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// WantFullReportStaleMs 全量快照判定：agent_local 观测缺失或比该值陈旧 → 要求 Agent 先报全量收敛
// （快照语义：断连恢复先报全量；10min ≫ 报告周期 60s 设计值）。
const WantFullReportStaleMs = 600_000

// ServiceError 可预期失败（api 层按 Status/Code 透出，禁裸 500）。
type ServiceError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *ServiceError) Error() string { return e.Message }

func rejectedProto(why string) *ServiceError {
	return &ServiceError{Status: 400, Code: "rejected_proto",
		Message: "报文被整单回执：协议校验不过（未知枚举值不许猜——DESIGN §13.3）", Details: why}
}

// ProtoMinorOK 报文次版本兼容判定：同时接受当前与前一次（DESIGN §13.3）。
func ProtoMinorOk(minor int) bool {
	return minor >= model.AgentProtoMinorMin && minor <= model.AgentProtoMinorCur
}

// ValidSnapshotIn 全量快照体校验 → 入库载体（未知枚举整单回执 rejected_proto）。
func ValidSnapshotIn(in []model.AgentSnapshotInstance) ([]repo.AgentObsIn, error) {
	out := make([]repo.AgentObsIn, 0, len(in))
	for i, si := range in {
		if si.InstanceKey == "" || len(si.InstanceKey) > 256 {
			return nil, rejectedProto(fmt.Sprintf("instances[%d].instance_key 非法（空或超 256 字符）", i))
		}
		if !oneOf(si.ProcessState, model.ProcStateRunning, model.ProcStateExited, model.ProcStateAbsent, model.ProcStateUnknown) {
			return nil, rejectedProto(fmt.Sprintf("instances[%d].process_state 未知枚举值 %q", i, si.ProcessState))
		}
		if !oneOf(si.PortState, model.PortStateListening, model.PortStateNotListening, model.PortStateUnknown) {
			return nil, rejectedProto(fmt.Sprintf("instances[%d].port_state 未知枚举值 %q", i, si.PortState))
		}
		if si.RestartCount != nil && *si.RestartCount < 0 {
			return nil, rejectedProto(fmt.Sprintf("instances[%d].restart_count 负数", i))
		}
		out = append(out, repo.AgentObsIn{
			InstanceKey: si.InstanceKey, ComponentKey: si.ComponentKey,
			ProcessState: si.ProcessState, PortState: si.PortState,
			VersionObserved: si.VersionObserved, PID: si.PID, StartedAt: si.StartedAt,
			RestartCount: si.RestartCount, CPUPct: si.CPUPct, MemBytes: si.MemBytes,
			ConfigFiles: si.ConfigFiles,
		})
	}
	return out, nil
}

// ValidEventsIn 增量事件体校验 → 入库载体（event_uid 必填——幂等去重键）。
func ValidEventsIn(in []model.AgentEventItem) ([]repo.AgentEventIn, error) {
	out := make([]repo.AgentEventIn, 0, len(in))
	for i, ev := range in {
		if ev.EventUID == "" || len(ev.EventUID) > 128 {
			return nil, rejectedProto(fmt.Sprintf("events[%d].event_uid 非法（空或超 128 字符）", i))
		}
		if !oneOf(ev.Kind,
			model.AgentEventProcStart, model.AgentEventProcStop, model.AgentEventProcRestart, model.AgentEventConfigDrift) {
			return nil, rejectedProto(fmt.Sprintf("events[%d].kind 未知枚举值 %q", i, ev.Kind))
		}
		out = append(out, repo.AgentEventIn{
			EventUID: ev.EventUID, Kind: ev.Kind, InstanceKey: ev.InstanceKey,
			Detail: ev.Detail, TSAgent: ev.TSAgent,
		})
	}
	return out, nil
}

// ClockSkewMs 时钟偏差口径：sent_at（Agent 本地时钟）相对 ts_recv（平台权威接收时刻）的偏移。
// 正值=Agent 时钟超前；链路时延计入误差（内网毫秒级，对 5s 阈值不构成实质干扰）。
func ClockSkewMs(sentAt, tsRecv int64) int64 { return sentAt - tsRecv }

// WantFullReport want_full_report 指令位：agent_local 快照缺失或陈旧 → true（只读指令位，
// 阶段一响应体只许 {server_time, acked_seq, want_full_report}）。
func WantFullReport(lastObsAt, nowMs int64) bool {
	return lastObsAt <= 0 || nowMs-lastObsAt > WantFullReportStaleMs
}

// OfflineSweeper 失联清扫周期作业：online 且 last_seen_at 超 3 个心跳周期（90s 设计值）→ offline
// + agent_lost 事件。周期 15s（≤ 失联判定窗的 1/5，翻转时延可控且不刷库）。
type OfflineSweeper struct {
	DB       *repo.DB
	Interval time.Duration // nil 安全：零值取默认
	stop     chan struct{}
	done     chan struct{}
}

// StartOfflineSweeper 启动清扫作业（main 装配；Stop 于优雅退出调用）。
func StartOfflineSweeper(db *repo.DB, interval time.Duration) *OfflineSweeper {
	if interval <= 0 {
		interval = 15 * time.Second
	}
	sw := &OfflineSweeper{DB: db, Interval: interval, stop: make(chan struct{}), done: make(chan struct{})}
	go sw.run()
	return sw
}

func (sw *OfflineSweeper) run() {
	defer close(sw.done)
	t := time.NewTicker(sw.Interval)
	defer t.Stop()
	for {
		select {
		case <-sw.stop:
			return
		case <-t.C:
			ts := time.Now().UTC().UnixMilli()
			if n, err := sw.DB.AgentSweepOffline(ts-model.AgentOfflineAfterMs, ts); err != nil {
				fmt.Printf("[agentup] 失联清扫失败: %v\n", err)
			} else if n > 0 {
				fmt.Printf("[agentup] 失联翻转 %d 个 agent（超 3 个心跳周期 90s 设计值）\n", n)
			}
		}
	}
}

// Stop 停止清扫作业（等待退出）。
func (sw *OfflineSweeper) Stop() {
	close(sw.stop)
	<-sw.done
}

func oneOf(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

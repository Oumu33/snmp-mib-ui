// Package model —— Agent 上报面枚举与报文载体（DESIGN §13.3 监控面协议；WP-05 点亮）。
// 枚举一律集中落字于此（禁散落字符串）；未知枚举值平台不许猜——整单回执 rejected_proto。
package model

// Agent 事件 kind（枚举落字）。sys- 前缀非约定、仅供阅读区分：平台侧生成（失联清扫/时钟偏差）
// 与 Agent 侧上报（启停/漂移）共用同一张表、同一套枚举。
const (
	AgentEventRegistered  = "agent_registered" // 平台侧：注册成功
	AgentEventLost        = "agent_lost"       // 平台侧：失联翻转（90s 三周期）
	AgentEventRecovered   = "agent_recovered"  // 平台侧：失联后心跳恢复
	AgentEventRebound     = "agent_rebound"    // 平台侧：同 token 换 machine-id（拒绝并告警）
	AgentEventSeqReset    = "seq_reset"        // 平台侧：seq 计数回退（长时间断连后从低序号恢复，防永久去重死锁）
	AgentEventClockSkew   = "clock_skew"       // 平台侧：时钟偏差超 5s 经验值（按小时桶去重）
	AgentEventProcStart   = "process_start"    // Agent 侧：实例进程由无到有
	AgentEventProcStop    = "process_stop"     // Agent 侧：实例进程由有到无
	AgentEventProcRestart = "process_restart"  // Agent 侧：同实例 PID 更替
	AgentEventConfigDrift = "config_drift"     // Agent 侧：受管配置哈希漂移（300s 一轮比对）
)

// Agent 本地探活原始事实枚举（三路分开报原始事实；health_state 不许 Agent 自合成，恒 NULL）。
const (
	ProcStateRunning = "running"
	ProcStateExited  = "exited"
	ProcStateAbsent  = "absent"
	ProcStateUnknown = "unknown"

	PortStateListening    = "listening"
	PortStateNotListening = "not_listening"
	PortStateUnknown      = "unknown"
)

// Agent 注册码状态（一次性 + 限时）。
const (
	RegCodeActive  = "active"
	RegCodeUsed    = "used"
	RegCodeExpired = "expired"
	RegCodeRevoked = "revoked"
)

// 上报协议次版本（proto.minor；平台同时接受当前与前一次——DESIGN §13.3。
// 主版本承载于路径 /api/agent/v1；主版本 N-1 兼容为一期预留，不实现也不删条款）。
const (
	AgentProtoMinorCur = 1
	AgentProtoMinorMin = 0
)

// Agent 上报限额（DESIGN §13.2/13.3）。
const (
	AgentPayloadMaxBytes  = 256 << 10           // 单报载荷 ≤256KB（超限 413）
	AgentRegisterMaxBytes = 8 << 10             // 注册报文小报文上限
	AgentClockSkewWarnMs  = 5000                // 时钟偏差 >5s 经验值触发时钟告警
	AgentOfflineAfterMs   = 90_000              // 失联判定：3 个心跳周期（30s 设计值 ×3）
	AgentLateAfterMs      = 30_000              // 迟到：1 个心跳周期（徽标变黄、仅注记）
	AgentRegCodeTTL       = 24 * 60 * 60 * 1000 // 注册码有效期设计值 24h
)

// AgentSnapshotInstance 全量快照单实例报文（DESIGN §13.3 reports 行）。
type AgentSnapshotInstance struct {
	InstanceKey     string            `json:"instance_key"`
	ComponentKey    string            `json:"component_key,omitempty"`
	ProcessState    string            `json:"process_state"`
	PortState       string            `json:"port_state"`
	VersionObserved *string           `json:"version_observed"`
	PID             *int64            `json:"pid"`
	StartedAt       *int64            `json:"started_at"`
	RestartCount    *int64            `json:"restart_count"`
	CPUPct          *float64          `json:"cpu_pct"`
	MemBytes        *int64            `json:"mem_bytes"`
	ConfigFiles     []AgentConfigFile `json:"config_files"`
}

// AgentConfigFile 受管配置哈希清单行。
type AgentConfigFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// AgentEventItem 增量事件报文（审计语义；event_uid 幂等去重键）。
type AgentEventItem struct {
	EventUID    string `json:"event_uid"`
	Kind        string `json:"kind"`
	InstanceKey string `json:"instance_key,omitempty"`
	Detail      any    `json:"detail,omitempty"`
	TSAgent     *int64 `json:"ts_agent,omitempty"`
}

// ---- 主机事实盘点对象（task-hostdocker DK-3/HM-4：注册与全量快照载荷可选 host_facts；
// 缺席=不刷新主机事实，向后兼容 WP-05 老报文）----

// AgentHostDocker docker 盘点对象（state 三态与平台词表同源：installed|absent|unknown）。
type AgentHostDocker struct {
	State          string  `json:"state"`
	Version        *string `json:"version,omitempty"`
	ComposeVersion *string `json:"compose_version,omitempty"`
}

// AgentHostSys 系统信息盘点对象（HM-4：os/kernel/arch/cpu/mem/disk；缺席字段=该项不可得）。
type AgentHostSys struct {
	OSName    *string `json:"os_name,omitempty"`
	OSVersion *string `json:"os_version,omitempty"`
	Kernel    *string `json:"kernel,omitempty"`
	Arch      *string `json:"arch,omitempty"`
	CPUCores  *int    `json:"cpu_cores,omitempty"`
	MemMB     *int    `json:"mem_mb,omitempty"`
	DiskGB    *int    `json:"disk_gb,omitempty"`
}

// AgentHostFacts host_facts 载荷载体（docker 与 sys 独立可空）。
type AgentHostFacts struct {
	Docker *AgentHostDocker `json:"docker,omitempty"`
	Sys    *AgentHostSys    `json:"sys,omitempty"`
}

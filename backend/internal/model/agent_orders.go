// Package model —— WP-10 执行面订单域枚举与报文结构（缺口清单 A-1；SPEC 11.7、DESIGN §13.4）。
// 枚举集中定义禁散落字符串（SPEC 3.2/3.5 纪律，与 deploy 域同口径）。
package model

import "encoding/json"

// ---- 订单类型（SPEC 11.7 order_type 定版四值；与 WP-04 deploy_orders.order_type 词表分账）----

const (
	AgentOrderDeploy       = "deploy"        // 组件部署/卸载/启停
	AgentOrderConfigUpdate = "config_update" // 配置落地
	AgentOrderAgentUpgrade = "agent_upgrade" // 只许 upgrader 消费（B-10 未落码，先收单型）
	AgentOrderProbeOnly    = "probe_only"    // 只读核查单：拉现存文件哈希与实况、不许写（对账与漂移定性用）
)

// LegalAgentOrderType 订单类型四值白名单。
func LegalAgentOrderType(t string) bool {
	switch t {
	case AgentOrderDeploy, AgentOrderConfigUpdate, AgentOrderAgentUpgrade, AgentOrderProbeOnly:
		return true
	}
	return false
}

// ---- 平台侧投影状态（agent_orders.status；词表按 11.7 映射纪律自成一列，不冒充 Agent 执行状态）----
// 映射出处（SPEC 11.7「名称纪律」段）：FETCHED/VERIFIED/STAGED↔running；REJECTED↔failed_precheck；
// ROLLED_BACK↔rolled_back（WP-04 桥接时再映射 dispatch_failed+留痕）；STUCK↔stuck（挂起叫人）；
// LANDED↔landed（已落地未验活黄态语义）；VERIFYING↔verifying；VERIFY_FAILED↔verify_failed；
// DONE↔done（↔active 语义）；plan_conflict/expired_not_executed 回执为平台侧事故/过期标记。

const (
	AOStatusPending        = "pending"         // 已签发未交付
	AOStatusDelivered      = "delivered"       // 已交付（pull ACK 分界）
	AOStatusRunning        = "running"         // 执行中（FETCHED/VERIFIED/STAGED 投影）
	AOStatusLanded         = "landed"          // 已落地未验活
	AOStatusVerifying      = "verifying"       // 等平台三步终判
	AOStatusDone           = "done"            // 终态：平台确认完成
	AOStatusFailedPrecheck = "failed_precheck" // 终态：预检拒绝（未动主机，可改单重发）
	AOStatusRolledBack     = "rolled_back"     // 终态：事务内失败自动恢复上一版成功
	AOStatusStuck          = "stuck"           // 挂起：自动恢复失败，停自动动作等人工
	AOStatusVerifyFailed   = "verify_failed"   // 终态：平台判败（回滚单另发）
	AOStatusPlanConflict   = "plan_conflict"   // 终态：同单不同计划=平台侧事故
	AOStatusExpired        = "expired"         // 终态：过期未执行（平台需重签新单）
)

// AOAbsorbing 终态/吸收态集合：后续回执仍如实落行，但投影状态不再回退。
var AOAbsorbing = map[string]bool{
	AOStatusDone: true, AOStatusFailedPrecheck: true, AOStatusRolledBack: true,
	AOStatusStuck: true, AOStatusVerifyFailed: true, AOStatusPlanConflict: true, AOStatusExpired: true,
}

// ---- Agent 侧回执状态词表（receipts.state；SPEC 11.7 状态机 + 两枚专项回执）----

const (
	ARStateFetched        = "FETCHED"
	ARStateVerified       = "VERIFIED"
	ARStateStaged         = "STAGED"
	ARStateRejected       = "REJECTED"
	ARStateRolledBack     = "ROLLED_BACK"
	ARStateStuck          = "STUCK"
	ARStateLanded         = "LANDED"
	ARStateVerifying      = "VERIFYING"
	ARStateVerifyFailed   = "VERIFY_FAILED"
	ARStateDone           = "DONE"
	ARStateExpiredNotExec = "expired_not_executed" // 过期单拒执回执（SPEC 11.7 expires_at 行）
	ARStatePlanConflict   = "plan_conflict"        // 同单不同 plan_hash 拒收回执（SPEC 11.7 plan_hash 行）
	ARStateInterrupted    = "interrupted"          // 断点续行未定态（SPEC 11.7 幂等段；对账裁决归人/A-5）
)

// LegalReceiptState 回执状态白名单（未知状态 400 拒收——禁自创状态绕投影）。
func LegalReceiptState(s string) bool {
	switch s {
	case ARStateFetched, ARStateVerified, ARStateStaged, ARStateRejected, ARStateRolledBack,
		ARStateStuck, ARStateLanded, ARStateVerifying, ARStateVerifyFailed, ARStateDone,
		ARStateExpiredNotExec, ARStatePlanConflict, ARStateInterrupted:
		return true
	}
	return false
}

// ReceiptProject 投影表：Agent 回执状态 → 平台侧订单状态（空串=只记回执不改投影）。
// interrupted 不定态不改投影（对账裁决归人，SPEC 11.7/11.9）；FETCHED 重复上送不改已前移的状态。
var ReceiptProject = map[string]string{
	ARStateFetched:        AOStatusRunning,
	ARStateVerified:       AOStatusRunning,
	ARStateStaged:         AOStatusRunning,
	ARStateRejected:       AOStatusFailedPrecheck,
	ARStateRolledBack:     AOStatusRolledBack,
	ARStateStuck:          AOStatusStuck,
	ARStateLanded:         AOStatusLanded,
	ARStateVerifying:      AOStatusVerifying,
	ARStateVerifyFailed:   AOStatusVerifyFailed,
	ARStateDone:           AOStatusDone,
	ARStateExpiredNotExec: AOStatusExpired,
	ARStatePlanConflict:   AOStatusPlanConflict,
	ARStateInterrupted:    "",
}

// ---- steps action 六值（SPEC 11.7 steps[]；参数只许结构化字段，禁自由 shell 文本）----

const (
	StepActionWriteFile     = "write_file"     // 经 filetx（B-2 未落码；content_b64 全量）
	StepActionServiceAction = "service_action" // unit + start/stop/restart/reload
	StepActionRunValidate   = "run_validate"   // argv 结构化数组 + 期望 exit code（禁自由 shell 文本）
	StepActionHTTPProbe     = "http_probe"     // 本地端点 + 期望状态码
	StepActionSleep         = "sleep"          // 生效等待 ≤300s（防无界等待）
	StepActionCaptureHash   = "capture_hash"   // 对指定受管文件回哈希作证据
)

// LegalStepAction action 六值白名单。
func LegalStepAction(a string) bool {
	switch a {
	case StepActionWriteFile, StepActionServiceAction, StepActionRunValidate,
		StepActionHTTPProbe, StepActionSleep, StepActionCaptureHash:
		return true
	}
	return false
}

// LegalServiceOp service_action 白名单四操作（SPEC 11.7 service_action 行）。
func LegalServiceOp(op string) bool {
	switch op {
	case "start", "stop", "restart", "reload":
		return true
	}
	return false
}

// ---- 上限（SPEC 11.7 执行面端点表 / DESIGN §13.4）----

const (
	AgentOrderLogShardMaxBytes = 64 << 10       // 分片 ≤64KB（超限 413 shard_too_large）
	AgentOrderLogTotalMaxBytes = 5 << 20        // 每单日志总量上限 5MB（超限 413 order_log_cap）
	AgentOrderSleepMaxSec      = 300            // sleep 生效等待上限 300s
	AgentOrderReceiptDetailMax = 1024           // error_detail 平台侧兜底截断 1024B
	AgentOrderAckSignalMax     = 512            // evidence.ack_signal 截断 512B
	AgentOrderLeaseMs          = 30 * 60 * 1000 // 令牌租约设计值 30 分钟（回执即续租，SPEC 11.8）
	AgentOrderSchemaV1         = 1              // 订单结构版本（与协议版本独立，SPEC 11.6/11.7）
)

// ---- 报文结构（pull 响应订单包；字段序即封包 canonical 序列化序——
// 签名覆盖除 signature 外全包，载荷含 order_id/host_id/epoch/target_version/content_hash/expires_at
// 六字段全量在包内，改任何一字段签名即失效，SPEC 11.7 签名行）----

// AgentExecToken execution_token 位（SPEC 11.7 订单包表；11.8 单写者令牌）。
type AgentExecToken struct {
	TokenID string `json:"token_id"` // tok-h<host>-e<epoch>（exec_tokens 无 token_id 列，派生值：host+epoch 唯一定）
	Epoch   int64  `json:"epoch"`
}

// AgentOrderStep steps[] 单步（参数只许结构化字段；各 action 必填位由 service 层校验）。
type AgentOrderStep struct {
	StepID       string   `json:"step_id"`
	Action       string   `json:"action"`
	Path         string   `json:"path,omitempty"`          // write_file/capture_hash：受管文件绝对路径
	ContentB64   string   `json:"content_b64,omitempty"`   // write_file：全量内容（一期不做 content_ref）
	Mode         string   `json:"mode,omitempty"`          // write_file：落盘权限（缺省 0640）
	Unit         string   `json:"unit,omitempty"`          // service_action：systemd unit
	Op           string   `json:"op,omitempty"`            // service_action：start|stop|restart|reload
	Argv         []string `json:"argv,omitempty"`          // run_validate：结构化命令数组（禁 shell 字符串）
	ExpectExit   *int     `json:"expect_exit,omitempty"`   // run_validate：期望 exit code
	URL          string   `json:"url,omitempty"`           // http_probe：本地端点
	ExpectStatus *int     `json:"expect_status,omitempty"` // http_probe：期望状态码
	Seconds      *int     `json:"seconds,omitempty"`       // sleep：≤300
}

// AgentOrderPackage pull 响应订单包（自包含工单：做什么/目标版本/期望哈希/生效方式/回滚指向）。
type AgentOrderPackage struct {
	OrderSchema     int              `json:"order_schema"`
	OrderID         string           `json:"order_id"`
	OrderType       string           `json:"order_type"`
	HostID          int64            `json:"host_id"`
	PlanHash        string           `json:"plan_hash"`
	ManifestVersion int64            `json:"manifest_version"`
	TargetVersion   string           `json:"target_version"`
	ContentHash     string           `json:"content_hash"`
	IssuedAt        string           `json:"issued_at"`  // RFC3339（平台时间）
	ExpiresAt       string           `json:"expires_at"` // RFC3339
	ExecutionToken  AgentExecToken   `json:"execution_token"`
	Steps           []AgentOrderStep `json:"steps"`
	Signature       string           `json:"signature"` // Ed25519（canonical JSON，除 signature 外全包）
}

// AgentOrderReceiptIn 回执报文（一条 = 一次状态迁移；SPEC 11.7 回执报文段）。
type AgentOrderReceiptIn struct {
	OrderID     string          `json:"order_id"`
	State       string          `json:"state"`
	StepID      string          `json:"step_id,omitempty"`
	TSAgent     *int64          `json:"ts_agent,omitempty"`
	Evidence    json.RawMessage `json:"evidence,omitempty"`
	ErrorClass  string          `json:"error_class,omitempty"`
	ErrorDetail string          `json:"error_detail,omitempty"`
}

// AgentOrderLogShardIn 日志分片报文（SPEC 11.7 orders/logs 行）。
type AgentOrderLogShardIn struct {
	OrderID   string `json:"order_id"`
	ShardSeq  int64  `json:"shard_seq"`
	Content   string `json:"content"`
	TSAgent   *int64 `json:"ts_agent,omitempty"`
	Truncated bool   `json:"truncated,omitempty"` // Agent 侧尾部保留显形位（透传落库）
}

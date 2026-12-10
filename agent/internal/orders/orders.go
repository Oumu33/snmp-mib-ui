// Package orders —— WP-10 执行面 Agent 侧拉单执行器（B-1 executor；SPEC 11.7/11.8、DESIGN §13.4）。
//
// 职责面（本包边界）：
//   - 拉单：经 uplink 通用头纪律（agent token 鉴权）调 POST /api/agent/v1/orders/pull（一次至多 1 单）；
//   - 验签：订单包原文先经 ordersig.Verify（平台公钥自配置注入）——验不过整单拒执行并回执 REJECTED；
//   - 四验：order_schema 白名单（只消费 1）、order_type 可执行集（deploy/config_update/probe_only；
//     agent_upgrade 只许 upgrader 消费、本执行器如实拒）、未过期（以 pull 响应 server_time 为锚）、
//     plan_hash 一致性（同 order_id 异 plan_hash → plan_conflict 回执）；
//   - 执行：steps 六动作按结构化参数执行（禁自由 shell：run_validate 只走 argv 数组、
//     service_action 只走 systemctl argv）；probe_only 单只读（capture_hash/http_probe，写动作拒）；
//   - 幂等：本地 journal（state-dir/orders.journal.json）先落账再执行——同单重复拉到不重复执行，
//     终态只重送终态回执收敛；进程中断在执行中的单回 interrupted 不定态回执，不自动重执行
//     （SPEC 11.7 幂等段：对账裁决归人）；
//   - 回执/日志：状态迁移经 orders/receipts 上报（词表与平台 model.ARState* 逐字对齐，禁自创），
//     执行日志按 ≤64KB 分片经 orders/logs 上报（单行 ≤4KB 本地截断、每单 5MB 上限尾部截断显形）。
//
// 失败口径：预检拒（未动主机）→ REJECTED；中途步失败且已部分落地——本包无事务回滚机
// （filetx 未落码），不假回滚、不涂绿，如实回 STUCK 挂起叫人并在 detail 写明失败步。
// 仍只出站、零监听（全部经 uplink 出站 POST）。
package orders

import (
	"encoding/json"
	"fmt"
	"time"
)

// ---- 回执状态词表（与平台 backend/internal/model.ARState* 逐字对齐；跨模块复刻，禁自创）----

const (
	StateFetched        = "FETCHED"
	StateVerified       = "VERIFIED"
	StateStaged         = "STAGED"
	StateRejected       = "REJECTED"
	StateRolledBack     = "ROLLED_BACK"
	StateStuck          = "STUCK"
	StateLanded         = "LANDED"
	StateVerifying      = "VERIFYING"
	StateVerifyFailed   = "VERIFY_FAILED"
	StateDone           = "DONE"
	StateExpiredNotExec = "expired_not_executed"
	StatePlanConflict   = "plan_conflict"
	StateInterrupted    = "interrupted"
)

// ---- 平台上限（与平台 model 同值；Agent 侧行为位：分片/单行/总量截断在本地做）----

const (
	LogShardMaxBytes = 64 << 10  // 单分片 ≤64KB（超限平台 413）
	LogTotalMaxBytes = 5 << 20   // 每单日志总量 ≤5MB（超限平台 413；本地尾部保留+truncated 显形）
	LogLineMaxBytes  = 4 << 10   // 单行 ≤4KB（本地按行截断）
	SleepMaxSec      = 300       // sleep 上限（平台发单校验同值，执行侧再兜底）
	OrderSchemaV1    = 1         // 本执行器只消费的订单结构版本
	pullRespMaxBytes = 32 << 20  // pull 响应读取上限（订单包内嵌 write_file 全量内容）
	smallRespMaxByte = 256 << 10 // receipts/logs 响应读取上限
)

// Evidence 回执证据位（与平台 receiptEvidence 同字段：landed_hash/ack_signal/local_probe）。
type Evidence struct {
	LandedHash string `json:"landed_hash,omitempty"`
	AckSignal  string `json:"ack_signal,omitempty"`
	LocalProbe string `json:"local_probe,omitempty"`
}

// Receipt 回执报文（一条 = 一次状态迁移；与平台 model.AgentOrderReceiptIn 同形）。
type Receipt struct {
	OrderID     string    `json:"order_id"`
	State       string    `json:"state"`
	StepID      string    `json:"step_id,omitempty"`
	TSAgent     *int64    `json:"ts_agent,omitempty"`
	Evidence    *Evidence `json:"evidence,omitempty"`
	ErrorClass  string    `json:"error_class,omitempty"`
	ErrorDetail string    `json:"error_detail,omitempty"`
}

// LogShard 日志分片报文（与平台 model.AgentOrderLogShardIn 同形）。
type LogShard struct {
	OrderID   string `json:"order_id"`
	ShardSeq  int64  `json:"shard_seq"`
	Content   string `json:"content"`
	TSAgent   *int64 `json:"ts_agent,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// pkgHeader 订单包路由头（未验签原文的最小解析：只供 journal 分账与围栏定位，
// 执行语义一律以 ordersig.Verify 通过后的类型化包为准——未验签字段不作执行依据）。
type pkgHeader struct {
	OrderID        string `json:"order_id"`
	PlanHash       string `json:"plan_hash"`
	HostID         int64  `json:"host_id"`
	ExecutionToken struct {
		TokenID string `json:"token_id"`
		Epoch   int64  `json:"epoch"`
	} `json:"execution_token"`
}

// Poster 出站面（uplink.Client 满足）：通用头与鉴权由 uplink 统一组装。
type Poster interface {
	PostRaw(path string, seq int64, payload any, maxResp int64) ([]byte, error)
}

// Client 订单三口客户端（seq 经 NextSeq 分配：先递增落盘后发送，与监控面共用一条单调链）。
type Client struct {
	Poster       Poster
	NextSeq      func() int64
	AgentVersion string
}

// PullResult pull 解析结果（OrderRaw 为订单包原文——验签载荷自原文推导，禁结构体回组）。
type PullResult struct {
	ServerTime      int64
	PendingOrders   int64
	OrderRaw        json.RawMessage // nil = 无单可拉
	RevokedTokenIDs []string
}

// Pull 拉单（runningOrderID 为本地执行中订单，可空）。
func (c *Client) Pull(runningOrderID *string) (*PullResult, error) {
	body := map[string]any{
		"running_order_id": runningOrderID,
		"proto":            map[string]int{"min": 0, "max": 1},
		"agent_version":    c.AgentVersion,
		"ledger_digest":    "", // 对账消费归 A-5，本线只按契约留位
	}
	rb, err := c.Poster.PostRaw("/api/agent/v1/orders/pull", c.NextSeq(), body, pullRespMaxBytes)
	if err != nil {
		return nil, err
	}
	var out struct {
		ServerTime      int64           `json:"server_time"`
		PendingOrders   int64           `json:"pending_orders"`
		Order           json.RawMessage `json:"order"`
		RevokedTokenIDs []string        `json:"revoked_token_ids"`
	}
	if err := json.Unmarshal(rb, &out); err != nil {
		return nil, fmt.Errorf("pull 响应解析失败: %w", err)
	}
	res := &PullResult{ServerTime: out.ServerTime, PendingOrders: out.PendingOrders, RevokedTokenIDs: out.RevokedTokenIDs}
	if len(out.Order) > 0 && string(out.Order) != "null" {
		res.OrderRaw = out.Order
	}
	return res, nil
}

// SendReceipts 回执批量上报（一条 = 一次状态迁移；空批不发）。
func (c *Client) SendReceipts(rs []Receipt) error {
	if len(rs) == 0 {
		return nil
	}
	for i := range rs {
		if rs[i].TSAgent == nil {
			ts := time.Now().UnixMilli()
			rs[i].TSAgent = &ts
		}
	}
	body := map[string]any{"proto_minor": 1, "receipts": rs}
	_, err := c.Poster.PostRaw("/api/agent/v1/orders/receipts", c.NextSeq(), body, smallRespMaxByte)
	return err
}

// SendLogShard 日志单分片上报。
func (c *Client) SendLogShard(s LogShard) error {
	if s.TSAgent == nil {
		ts := time.Now().UnixMilli()
		s.TSAgent = &ts
	}
	_, err := c.Poster.PostRaw("/api/agent/v1/orders/logs", c.NextSeq(), s, smallRespMaxByte)
	return err
}

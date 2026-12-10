// Package repo —— WP-10 执行面订单数据访问（缺口清单 A-1；SPEC 11.7、DESIGN §13.4）。
// 与 WP-04 deploy_orders 账面分表共存：本文件只动 agent_orders/agent_order_receipts/order_log_shards
// 与 exec_tokens 的发放/续租/收还三笔最小通路（发单即发令牌+回执即续租+终态收还——A-1 端点契约的
// 必要依赖）；吊销/仲裁/人工接管完备面归 A-4 残余缺口，本文件不实现。所有 SQL 只许出现在 repo 层（SPEC 3.2）。
package repo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"mibui-fusion/backend/internal/model"
)

// ErrOrderLogCap 每单日志总量超 5MB（SPEC 11.7 orders/logs 行；413 由 api 层映射）。
var ErrOrderLogCap = errors.New("order log total cap exceeded")

// ErrOrderLogShardTooLarge 单分片超 64KB。
var ErrOrderLogShardTooLarge = errors.New("order log shard too large")

// ErrCrossHostOrder 回执/日志订单不属本 agent 主机（跨主机横向动作拒绝，DESIGN §13.4 红线⑬）。
var ErrCrossHostOrder = errors.New("order does not belong to agent host")

// ErrOrderNotFound 订单不存在。
var ErrOrderNotFound = errors.New("agent order not found")

// AgentOrderRow agent_orders 行形态（含 JSON 字段原文；steps 解析由消费方按需做）。
type AgentOrderRow struct {
	ID              int64
	OrderUID        string
	HostID          int64
	AgentID         sql.NullInt64
	OrderType       string
	OrderSchema     int64
	PlanHash        string
	ManifestVersion int64
	TargetVersion   string
	ContentHash     string
	Steps           json.RawMessage
	Signature       string
	IssuedAt        int64
	ExpiresAt       int64
	Status          string
	PulledAt        sql.NullInt64
	FinishedAt      sql.NullInt64
	CreatedBy       string
	IdempotencyKey  string
	Remark          string
	CreatedAt       int64
	UpdatedAt       int64
}

// NewAgentOrderIn 发单入参（签名由 service 层在拿到 order_uid 后补写——签名覆盖 order_id）。
type NewAgentOrderIn struct {
	HostID          int64
	OrderType       string
	OrderSchema     int64
	PlanHash        string
	ManifestVersion int64
	TargetVersion   string
	ContentHash     string
	Steps           json.RawMessage
	IssuedAt        int64
	ExpiresAt       int64
	CreatedBy       string
	IdempotencyKey  string
	Remark          string
}

const agentOrderCols = `id,order_uid,host_id,agent_id,order_type,order_schema,plan_hash,manifest_version,
  target_version,content_hash,steps,signature,issued_at,expires_at,status,pulled_at,finished_at,
  created_by,idempotency_key,remark,created_at,updated_at`

func scanAgentOrder(row interface{ Scan(...any) error }) (*AgentOrderRow, error) {
	var o AgentOrderRow
	var steps []byte
	err := row.Scan(&o.ID, &o.OrderUID, &o.HostID, &o.AgentID, &o.OrderType, &o.OrderSchema, &o.PlanHash,
		&o.ManifestVersion, &o.TargetVersion, &o.ContentHash, &steps, &o.Signature, &o.IssuedAt, &o.ExpiresAt,
		&o.Status, &o.PulledAt, &o.FinishedAt, &o.CreatedBy, &o.IdempotencyKey, &o.Remark, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		return nil, err
	}
	o.Steps = steps
	return &o, nil
}

// CreateAgentOrderRow 落一张执行面订单（幂等：idempotency_key 撞唯一键时返回既有单 created=false；
// 签名随交付落包——service.DeliverSigned 在交付时组包（execution_token 在载荷内）签名后回写本表）。
func (d *DB) CreateAgentOrderRow(in NewAgentOrderIn) (o *AgentOrderRow, created bool, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var existID int64
		scanErr := tx.QueryRow(`SELECT id FROM agent_orders WHERE idempotency_key=?`, in.IdempotencyKey).Scan(&existID)
		if scanErr == nil {
			o, err = scanAgentOrder(tx.QueryRow(`SELECT `+agentOrderCols+` FROM agent_orders WHERE id=?`, existID))
			return err
		} else if scanErr != sql.ErrNoRows {
			return scanErr
		}
		ts := now()
		res, err := tx.Exec(`INSERT INTO agent_orders(order_uid,host_id,order_type,order_schema,plan_hash,
		    manifest_version,target_version,content_hash,steps,signature,issued_at,expires_at,status,created_by,
		    idempotency_key,remark,created_at,updated_at)
		    VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			fmt.Sprintf("ao-tmp-%d-%d", ts, in.HostID), in.HostID, in.OrderType, in.OrderSchema, in.PlanHash,
			in.ManifestVersion, in.TargetVersion, in.ContentHash, []byte(in.Steps), "", in.IssuedAt, in.ExpiresAt,
			model.AOStatusPending, in.CreatedBy, in.IdempotencyKey, in.Remark, ts, ts)
		if err != nil {
			return err
		}
		id, err := res.LastInsertId()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE agent_orders SET order_uid=? WHERE id=?`, fmt.Sprintf("ao-%d", id), id); err != nil {
			return err
		}
		o, err = scanAgentOrder(tx.QueryRow(`SELECT `+agentOrderCols+` FROM agent_orders WHERE id=?`, id))
		created = err == nil
		return err
	})
	return o, created, err
}

// SetAgentOrderSignature 回写交付签名（service.DeliverSigned 专用；崩溃窗口由重交付路径幂等收敛）。
func (d *DB) SetAgentOrderSignature(id int64, sig string) error {
	_, err := d.Exec(`UPDATE agent_orders SET signature=?,updated_at=? WHERE id=?`, sig, now(), id)
	return err
}

// PendingAgentOrderForHost 该主机下一张待交付单（一次至多 1 单：单写者既定，SPEC 11.7）。
// 只取未过期最旧一张（签名于交付时落包，见 service.DeliverSigned）；过期单不交付、不作废
// （作废 sweep 归 A-5 对账线）。
func (d *DB) PendingAgentOrderForHost(hostID, nowMs int64) (*AgentOrderRow, error) {
	o, err := scanAgentOrder(d.QueryRow(`SELECT `+agentOrderCols+` FROM agent_orders
	    WHERE host_id=? AND status=? AND expires_at>? ORDER BY id LIMIT 1`, hostID, model.AOStatusPending, nowMs))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return o, nil
}

// InFlightAgentOrderForHost 该主机最近一张在途单（delivered/running/landed/verifying；
// pull 幂等重交付：同 order_id 同 plan_hash 重复 pull 返回同包，SPEC 11.7 plan_hash 行）。
func (d *DB) InFlightAgentOrderForHost(hostID int64) (*AgentOrderRow, error) {
	o, err := scanAgentOrder(d.QueryRow(`SELECT `+agentOrderCols+` FROM agent_orders
	    WHERE host_id=? AND status IN ('`+model.AOStatusDelivered+`','`+model.AOStatusRunning+`','`+model.AOStatusLanded+`','`+model.AOStatusVerifying+`')
	    ORDER BY id DESC LIMIT 1`, hostID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return o, nil
}

// MarkAgentOrderDelivered 交付回填（pending→delivered；pulled_at=ACK 分界）。
func (d *DB) MarkAgentOrderDelivered(id, agentID, nowMs int64) error {
	return d.Write(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE agent_orders SET status=?,agent_id=?,pulled_at=?,updated_at=?
		    WHERE id=? AND status=?`, model.AOStatusDelivered, agentID, nowMs, nowMs, id, model.AOStatusPending)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return fmt.Errorf("订单 %d 非 pending 态，交付被拒", id)
		}
		return nil
	})
}

// AgentOrderPendingCount 主机待交付计数（pull 响应 pending_orders 位；只数未过期）。
func (d *DB) AgentOrderPendingCount(hostID, nowMs int64) (int64, error) {
	var n int64
	err := d.QueryRow(`SELECT COUNT(*) FROM agent_orders
	    WHERE host_id=? AND status=? AND expires_at>?`, hostID, model.AOStatusPending, nowMs).Scan(&n)
	return n, err
}

// AgentOrderByUID 按 order_uid 载入整单。
func (d *DB) AgentOrderByUID(uid string) (*AgentOrderRow, error) {
	o, err := scanAgentOrder(d.QueryRow(`SELECT `+agentOrderCols+` FROM agent_orders WHERE order_uid=?`, uid))
	if err == sql.ErrNoRows {
		return nil, ErrOrderNotFound
	}
	if err != nil {
		return nil, err
	}
	return o, nil
}

// AgentOrderListStatus 平台侧查看面过滤态（空=全部）。
func (d *DB) AgentOrderListStatus(status string, limit int64) ([]AgentOrderRow, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT ` + agentOrderCols + ` FROM agent_orders`
	var args []any
	if status != "" {
		q += ` WHERE status=?`
		args = append(args, status)
	}
	q += ` ORDER BY id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := d.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentOrderRow
	for rows.Next() {
		o, err := scanAgentOrder(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *o)
	}
	return out, rows.Err()
}

// ---- 回执落库与订单状态投影 ----

// AgentReceiptIn 单条回执（api 层已做词表/截断清洗；repo 层只管账与投影）。
type AgentReceiptIn struct {
	OrderUID    string
	State       string
	StepID      string
	TSAgent     *int64
	Evidence    json.RawMessage
	ErrorClass  string
	ErrorDetail string
}

// ReceiptProjection 单条回执的投影结果（api 响应逐条回显；unchanged_reason 如实透出）。
type ReceiptProjection struct {
	OrderUID     string `json:"order_id"`
	State        string `json:"state"`
	Inserted     bool   `json:"inserted"`
	StatusBefore string `json:"status_before"`
	StatusAfter  string `json:"status_after"`
	Unchanged    string `json:"unchanged_reason,omitempty"` // absorbed（终态不回退）/no_map（不定态不改投影）
}

// aoRank 平台侧投影状态推进秩（pending→delivered→running→landed→verifying→done；
// 终态侧出口不参与秩——从非吸收态一步到达，禁回退）。
func aoRank(s string) int {
	switch s {
	case model.AOStatusPending:
		return 0
	case model.AOStatusDelivered:
		return 1
	case model.AOStatusRunning:
		return 2
	case model.AOStatusLanded:
		return 3
	case model.AOStatusVerifying:
		return 4
	case model.AOStatusDone:
		return 5
	}
	return -1
}

// aoProjectTarget 单步投影裁决：返回 (新状态, unchangedReason)。
// 规则：终态吸收（absorbed）；无映射不改（no_map，interrupted 等）；目标秩不高于当前且非终态侧出口则不改；
// 其余按映射推进/落终态。
func aoProjectTarget(cur, target string) (string, string) {
	if target == "" {
		return cur, "no_map"
	}
	if model.AOAbsorbing[cur] {
		return cur, "absorbed"
	}
	if target == cur {
		return cur, ""
	}
	if aoRank(target) >= 0 { // 主链目标：只许前移
		if aoRank(target) <= aoRank(cur) {
			return cur, "regressed"
		}
		return target, ""
	}
	// 终态侧出口（failed_precheck/rolled_back/stuck/verify_failed/plan_conflict/expired）：
	// 从任何非吸收态一步到达
	return target, ""
}

// RecordAgentOrderReceipts 回执批量落库+状态投影+令牌续租/收还（单事务；一条=一次状态迁移）。
// 跨主机围栏：订单不属本 agent 主机 → ErrCrossHostOrder（整批拒——DESIGN §13.4 红线⑬）。
func (d *DB) RecordAgentOrderReceipts(agentID, hostID int64, m AgentUplinkMeta, ins []AgentReceiptIn) ([]ReceiptProjection, int64, error) {
	var acked int64
	projs := make([]ReceiptProjection, 0, len(ins))
	err := d.Write(func(tx *sql.Tx) error {
		var lastSeq int64
		if err := tx.QueryRow(`SELECT COALESCE(last_seq,0) FROM agents WHERE id=?`, agentID).Scan(&lastSeq); err != nil {
			return err
		}
		acked = lastSeq
		if m.Seq > lastSeq {
			if _, err := tx.Exec(`UPDATE agents SET last_seq=?,last_seen_at=?,updated_at=? WHERE id=?`,
				m.Seq, m.TsRecv, m.TsRecv, agentID); err != nil {
				return err
			}
			acked = m.Seq
		} else {
			// 回执通道去重从简：旧 seq 只影响 acked 回显，回执本身按内容幂等落账
			acked = lastSeq
		}
		for _, r := range ins {
			p := ReceiptProjection{OrderUID: r.OrderUID, State: r.State, Inserted: true}
			o, err := scanAgentOrder(tx.QueryRow(`SELECT `+agentOrderCols+` FROM agent_orders WHERE order_uid=?`, r.OrderUID))
			if err == sql.ErrNoRows {
				return ErrOrderNotFound
			}
			if err != nil {
				return err
			}
			if o.HostID != hostID {
				return ErrCrossHostOrder
			}
			ts := now()
			if _, err := tx.Exec(`INSERT INTO agent_order_receipts(order_uid,agent_id,state,step_id,ts_agent,
			    evidence,error_class,error_detail,received_at,seq,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
				r.OrderUID, agentID, r.State, r.StepID, r.TSAgent, rawOrNull(r.Evidence), r.ErrorClass,
				r.ErrorDetail, ts, m.Seq, ts); err != nil {
				return err
			}
			p.StatusBefore = o.Status
			newSt, why := aoProjectTarget(o.Status, model.ReceiptProject[r.State])
			p.StatusAfter = newSt
			p.Unchanged = why
			if newSt != o.Status {
				sets := `status=?,updated_at=?`
				args := []any{newSt, ts}
				if model.AOAbsorbing[newSt] && newSt != model.AOStatusStuck {
					sets += `,finished_at=?`
					args = append(args, ts)
				}
				args = append(args, o.ID)
				if _, err := tx.Exec(`UPDATE agent_orders SET `+sets+` WHERE id=?`, args...); err != nil {
					return err
				}
			}
			// 令牌通路：进展态回执即续租（SPEC 11.8「回执即续租」）；终态收还（簿记语义，非吊销机制）。
			// STUCK 保留令牌自然过期（人工接管面归 A-4 残余）。续租/收还对象=该主机当前 active 令牌
			// （单写者语义下同主机同时至多一枚 active 令牌；跨纪元围栏完备面归 A-4 残余缺口）。
			switch r.State {
			case model.ARStateFetched, model.ARStateVerified, model.ARStateStaged, model.ARStateLanded, model.ARStateVerifying:
				if _, err := tx.Exec(`UPDATE exec_tokens SET expires_at=? WHERE host_id=? AND status='active'
				    AND epoch=(SELECT COALESCE(MAX(epoch),0) FROM exec_tokens WHERE host_id=? AND status='active')`,
					ts+model.AgentOrderLeaseMs, hostID, hostID); err != nil {
					return err
				}
			case model.ARStateDone, model.ARStateRolledBack, model.ARStateVerifyFailed, model.ARStateRejected, model.ARStatePlanConflict, model.ARStateExpiredNotExec:
				if _, err := tx.Exec(`UPDATE exec_tokens SET status='released',revoked_at=?,revoke_reason=? WHERE host_id=? AND status='active'
				    AND epoch=(SELECT COALESCE(MAX(epoch),0) FROM exec_tokens WHERE host_id=? AND status='active')`,
					ts, "order_terminal:"+r.State, hostID, hostID); err != nil {
					return err
				}
			}
			projs = append(projs, p)
		}
		return nil
	})
	return projs, acked, err
}

// ---- 日志分片 ----

// AppendAgentOrderLogShard 落一个日志分片（幂等：同单同序号重复上送=去重不重复计费；
// 围栏：订单不属本 agent 主机 → ErrCrossHostOrder；超限 → ErrOrderLogCap / ErrOrderLogShardTooLarge）。
func (d *DB) AppendAgentOrderLogShard(agentID, hostID int64, uid string, shardSeq int64, content string, tsAgent *int64, truncated bool) (inserted bool, total int64, err error) {
	if int64(len(content)) > model.AgentOrderLogShardMaxBytes {
		return false, 0, ErrOrderLogShardTooLarge
	}
	err = d.Write(func(tx *sql.Tx) error {
		var oHost int64
		err := tx.QueryRow(`SELECT host_id FROM agent_orders WHERE order_uid=?`, uid).Scan(&oHost)
		if err == sql.ErrNoRows {
			return ErrOrderNotFound
		}
		if err != nil {
			return err
		}
		if oHost != hostID {
			return ErrCrossHostOrder
		}
		if err := tx.QueryRow(`SELECT COALESCE(SUM(byte_size),0) FROM order_log_shards WHERE order_uid=?`, uid).Scan(&total); err != nil {
			return err
		}
		add := int64(len(content))
		if total+add > model.AgentOrderLogTotalMaxBytes {
			return ErrOrderLogCap
		}
		ts := now()
		tr := 0
		if truncated {
			tr = 1
		}
		res, err := tx.Exec(`INSERT OR IGNORE INTO order_log_shards(order_uid,agent_id,shard_seq,content,
		    byte_size,truncated,ts_agent,received_at,created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			uid, agentID, shardSeq, content, add, tr, tsAgent, ts, ts)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		inserted = n > 0
		if inserted {
			total += add
		}
		return nil
	})
	return inserted, total, err
}

// AgentOrderReceiptsList 订单回执列表（平台侧查看面；时序升序）。
type AgentOrderReceiptRow struct {
	ID          int64           `json:"id"`
	OrderUID    string          `json:"order_id"`
	AgentID     int64           `json:"agent_id"`
	State       string          `json:"state"`
	StepID      string          `json:"step_id"`
	TSAgent     sql.NullInt64   `json:"ts_agent"`
	Evidence    json.RawMessage `json:"evidence"`
	ErrorClass  string          `json:"error_class"`
	ErrorDetail string          `json:"error_detail"`
	ReceivedAt  int64           `json:"received_at"`
	Seq         sql.NullInt64   `json:"seq"`
}

func (d *DB) AgentOrderReceiptsList(uid string) ([]AgentOrderReceiptRow, error) {
	rows, err := d.Query(`SELECT id,order_uid,agent_id,state,step_id,ts_agent,COALESCE(evidence,'null'),
	    error_class,error_detail,received_at,seq FROM agent_order_receipts WHERE order_uid=? ORDER BY id`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentOrderReceiptRow
	for rows.Next() {
		var r AgentOrderReceiptRow
		var ev sql.NullString
		if err := rows.Scan(&r.ID, &r.OrderUID, &r.AgentID, &r.State, &r.StepID, &r.TSAgent, &ev,
			&r.ErrorClass, &r.ErrorDetail, &r.ReceivedAt, &r.Seq); err != nil {
			return nil, err
		}
		if ev.Valid && ev.String != "" {
			r.Evidence = json.RawMessage(ev.String)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AgentOrderLogShardRow 日志分片行（平台侧查看面）。
type AgentOrderLogShardRow struct {
	ID         int64         `json:"id"`
	OrderUID   string        `json:"order_id"`
	ShardSeq   int64         `json:"shard_seq"`
	Content    string        `json:"content"`
	ByteSize   int64         `json:"byte_size"`
	Truncated  bool          `json:"truncated"`
	TSAgent    sql.NullInt64 `json:"ts_agent"`
	ReceivedAt int64         `json:"received_at"`
}

func (d *DB) AgentOrderLogShardsList(uid string) ([]AgentOrderLogShardRow, error) {
	rows, err := d.Query(`SELECT id,order_uid,shard_seq,content,byte_size,truncated,ts_agent,received_at
	    FROM order_log_shards WHERE order_uid=? ORDER BY shard_seq`, uid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentOrderLogShardRow
	for rows.Next() {
		var r AgentOrderLogShardRow
		var tr int
		if err := rows.Scan(&r.ID, &r.OrderUID, &r.ShardSeq, &r.Content, &r.ByteSize, &tr, &r.TSAgent, &r.ReceivedAt); err != nil {
			return nil, err
		}
		r.Truncated = tr == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- exec_tokens 发放/续租/收还（A-1 批次最小通路；A-4 残余的吊销/仲裁/接管面见 exectoken.go，
// 发放核已收编为通用核——幂等复用补 status/未过期条件，堵接管后同单重拉复活已吊销令牌的仲裁破洞）----

// IssueExecTokenForOrder 交付时发放执行令牌（epoch 单调 +1 永不复用；整机一枚，SPEC 11.8）。
// 0001 预留 DDL 的 exec_tokens 以 host_id 为主键（每主机单行）：重发放=行内 epoch+1 原位覆写
// （旧纪元凭单调围栏自停；历史留痕走 audit/事件，令牌历史表归 A-4 残余缺口）。
// 幂等：同订单已有令牌（交付后崩溃重试）且仍 active 未过期，复用同纪元不重复发放；
// 已吊销/已过期牌不复活（同单重拉走 epoch+1 新牌——A-4 破洞修复，SPEC 11.8 重发放口径）。
// token_id 派生值 tok-h<host>-e<epoch>（exec_tokens 无 token_id 列——不回改 0001；order_id 存
// agent_orders 数值 id，granted_by='wp10-orders-pull' 与 WP-04 账面区分）。
func (d *DB) IssueExecTokenForOrder(hostID int64, orderNumericID, nowMs, leaseMs int64) (epoch int64, tokenID string, err error) {
	return d.IssueExecTokenForChannel(hostID, &orderNumericID, ExecTokenHolderAgent, "wp10-orders-pull", nowMs, leaseMs)
}

// ActiveExecTokenEpoch 主机当前 active 令牌纪元（0=无）。
func (d *DB) ActiveExecTokenEpoch(hostID int64) (int64, error) {
	var epoch int64
	err := d.QueryRow(`SELECT epoch FROM exec_tokens WHERE host_id=? AND status='active' ORDER BY epoch DESC LIMIT 1`, hostID).Scan(&epoch)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return epoch, err
}

// RevokedTokenIDsForHost 吊销名单（pull 响应捎带；派生 token_id 与发放口径一致）。
func (d *DB) RevokedTokenIDsForHost(hostID int64) ([]string, error) {
	rows, err := d.Query(`SELECT epoch FROM exec_tokens WHERE host_id=? AND status='revoked' ORDER BY epoch`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var e int64
		if err := rows.Scan(&e); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("tok-h%d-e%d", hostID, e))
	}
	return out, rows.Err()
}

// rawOrNull RawMessage 落库助手（空值落 NULL 而非空串/重复编码——evidence 原样透传）。
func rawOrNull(v json.RawMessage) any {
	if len(v) == 0 || string(v) == "null" {
		return nil
	}
	return []byte(v)
}

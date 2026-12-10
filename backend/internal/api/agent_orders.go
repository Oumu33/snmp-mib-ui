// Package api —— WP-10 执行面订单三端点（缺口清单 A-1；SPEC 11.7 端点表、DESIGN §13.4）。
//
// pull 拉单 / receipts 回执落库与订单状态投影 / logs 日志分片接收——鉴权与监控面同闸
// （agentAuth：令牌哈希常数时间比对 + machine-id 围栏；meta 头沿用 §13.3 口径）。
// 契约要点落位：一次至多 1 单（单写者既定）；同 order_id 同 plan_hash 重复 pull 返回同包；
// execution_token{token_id,epoch} 随包（交付即发放，回执即续租）；吊销名单 revoked_token_ids
// 随 pull 捎带；server_time 锚点随响应（Agent 侧过期判定依据）；日志分片 ≤64KB/每单 5MB 超限 413；
// 回执词表白名单（禁自创状态绕投影）、跨主机围栏 403（红线⑬）。
//
// 平台侧最小发单/查看口（POST/GET /api/agent-orders，admin/operator+审计）：A-1 端点的验证
// 与运维观察面——完整发单链（部署计划→订单展开、config-versions 桥接、manifest 随单捎带）
// 仍归 WP-10 后续批次，缺口账面不变。
//
// 边界登记：heartbeat/reports 响应体扩展位 pending_orders/min_proto_required（A-2）不在本文件；
// ledger_digest 仅按契约收下不消费（对账分叉发现归 A-5）。
package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentorders"
	"mibui-fusion/backend/internal/service/agentup"
)

// ordersPullIn pull 请求体（SPEC 11.7 pull 段；agent_id/seq/sent_at 随 §13.3 通用头——
// 与监控面四口同源，machine-id 围栏复用 agentAuth）。
type ordersPullIn struct {
	RunningOrderID *string `json:"running_order_id"` // 可空：本地无执行中订单
	Proto          struct {
		Min int `json:"min"`
		Max int `json:"max"`
	} `json:"proto"`
	AgentVersion string `json:"agent_version"`
	LedgerDigest string `json:"ledger_digest"` // 本线仅收下（对账消费归 A-5）
}

// handleAgentOrdersPull POST /api/agent/v1/orders/pull —— 拉取待执行订单（一次至多 1 单）。
func (s *Server) handleAgentOrdersPull(c *gin.Context) {
	if s.AgentOrders == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "订单服务未装配（nil=如实降级）", nil)
		return
	}
	a, ok := s.agentAuth(c)
	if !ok {
		return
	}
	if _, ok := agentMetaFromHeaders(c); !ok {
		return
	}
	b, ok := agentUplinkBody(c, 16<<10)
	if !ok {
		return
	}
	var in ordersPullIn
	if err := json.Unmarshal(b, &in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if in.Proto.Min < 0 || in.Proto.Max < in.Proto.Min {
		errBody(c, http.StatusBadRequest, "rejected_proto", "proto.min/max 非法（0≤min≤max）", nil)
		return
	}
	if len(in.LedgerDigest) > 128 {
		errBody(c, http.StatusBadRequest, "bad_request", "ledger_digest 超长（≤128 字符）", nil)
		return
	}
	now := nowMs()
	// 幂等重交付优先：在途单（delivered/running/landed/verifying）→ 同 order_id 同 plan_hash 返回同包
	ord, err := s.DB.InFlightAgentOrderForHost(a.HostID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if ord == nil {
		ord, err = s.DB.PendingAgentOrderForHost(a.HostID, now)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
	}
	var pkg any
	if ord != nil {
		p, err := s.AgentOrders.DeliverSigned(ord, a.ID)
		if err != nil {
			// ServiceError（如 A-4 交付闸 409 holder_conflict）按类型透传；其余仍 500 internal
			var se *agentup.ServiceError
			if errors.As(err, &se) {
				errBody(c, se.Status, se.Code, se.Message, se.Details)
			} else {
				errBody(c, http.StatusInternalServerError, "internal", "订单交付失败: "+err.Error(), nil)
			}
			return
		}
		pkg = p
	}
	revoked, err := s.DB.RevokedTokenIDsForHost(a.HostID)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if revoked == nil {
		revoked = []string{} // 空名单显式空数组（禁 null 混语义）
	}
	pending, err := s.DB.AgentOrderPendingCount(a.HostID, now)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"server_time":       now, // Agent 侧过期判定锚点（本地单调时钟推算，SPEC 11.7）
		"acked_seq":         a.LastSeq,
		"pending_orders":    pending,
		"order":             pkg, // null=无单可拉
		"revoked_token_ids": revoked,
	})
}

// receiptEvidence 回执证据位（SPEC 11.7 回执报文段；ack_signal 截断 512B——凭据模式擦除归 C-2 未落码）。
type receiptEvidence struct {
	LandedHash string `json:"landed_hash,omitempty"`
	AckSignal  string `json:"ack_signal,omitempty"`
	LocalProbe string `json:"local_probe,omitempty"`
}

// truncateStr 字节截断（回执 detail/ack_signal 平台侧兜底；禁越限入账）。
func truncateStr(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// handleAgentOrdersReceipts POST /api/agent/v1/orders/receipts —— 回执批量上报与状态投影。
func (s *Server) handleAgentOrdersReceipts(c *gin.Context) {
	a, ok := s.agentAuth(c)
	if !ok {
		return
	}
	meta, ok := agentMetaFromHeaders(c)
	if !ok {
		return
	}
	meta.AgentID = a.ID
	if meta.MachineID == "" {
		meta.MachineID = a.MachineID
	}
	b, ok := agentUplinkBody(c, model.AgentPayloadMaxBytes)
	if !ok {
		return
	}
	var in struct {
		ProtoMinor int                         `json:"proto_minor"`
		Receipts   []model.AgentOrderReceiptIn `json:"receipts"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if !agentup.ProtoMinorOk(in.ProtoMinor) {
		errBody(c, http.StatusBadRequest, "rejected_proto", "proto_minor 超出兼容窗", gin.H{"proto_minor": in.ProtoMinor})
		return
	}
	if len(in.Receipts) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "receipts 空（一条=一次状态迁移）", nil)
		return
	}
	ins := make([]repo.AgentReceiptIn, 0, len(in.Receipts))
	for i, r := range in.Receipts {
		if r.OrderID == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "receipts[i] 缺 order_id", gin.H{"index": i})
			return
		}
		if !model.LegalReceiptState(r.State) {
			errBody(c, http.StatusBadRequest, "rejected_state", "回执状态词表外（禁自创状态绕投影）", gin.H{"index": i, "state": r.State})
			return
		}
		ri := repo.AgentReceiptIn{
			OrderUID: r.OrderID, State: r.State, StepID: truncateStr(r.StepID, 256),
			TSAgent: r.TSAgent, ErrorClass: truncateStr(r.ErrorClass, 128),
			ErrorDetail: truncateStr(r.ErrorDetail, model.AgentOrderReceiptDetailMax),
		}
		if len(r.Evidence) > 0 {
			var ev receiptEvidence
			if err := json.Unmarshal(r.Evidence, &ev); err != nil {
				errBody(c, http.StatusBadRequest, "bad_request", "evidence 解析失败", gin.H{"index": i})
				return
			}
			ev.AckSignal = truncateStr(ev.AckSignal, model.AgentOrderAckSignalMax)
			ev.LandedHash = truncateStr(ev.LandedHash, 256)
			ev.LocalProbe = truncateStr(ev.LocalProbe, 512)
			eb, _ := json.Marshal(ev)
			ri.Evidence = eb
		}
		ins = append(ins, ri)
	}
	projs, acked, err := s.DB.RecordAgentOrderReceipts(a.ID, a.HostID, meta, ins)
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrCrossHostOrder):
			errBody(c, http.StatusForbidden, "cross_host_order", "回执订单不属本 agent 主机（红线⑬：禁跨主机横向动作）", nil)
		case errors.Is(err, repo.ErrOrderNotFound):
			errBody(c, http.StatusBadRequest, "order_not_found", "回执订单不存在", nil)
		default:
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"server_time": nowMs(),
		"acked_seq":   acked,
		"accepted":    len(ins),
		"projections": projs,
	})
}

// handleAgentOrdersLogs POST /api/agent/v1/orders/logs —— 执行日志分片接收。
func (s *Server) handleAgentOrdersLogs(c *gin.Context) {
	a, ok := s.agentAuth(c)
	if !ok {
		return
	}
	if _, ok := agentMetaFromHeaders(c); !ok {
		return
	}
	// 体护栏=单片上限+JSON 开销；超限 413（单片 64KB 闸在 repo 再实算内容长度）
	b, ok := agentUplinkBody(c, model.AgentOrderLogShardMaxBytes+(8<<10))
	if !ok {
		return
	}
	var in model.AgentOrderLogShardIn
	if err := json.Unmarshal(b, &in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	if in.OrderID == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "缺 order_id", nil)
		return
	}
	if in.ShardSeq < 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "shard_seq 非法（0 起）", nil)
		return
	}
	if int64(len(in.Content)) > model.AgentOrderLogShardMaxBytes {
		errBody(c, http.StatusRequestEntityTooLarge, "shard_too_large",
			"单分片超限（SPEC 11.7：分片 ≤64KB；单行 ≤4KB 本地按行截断属 Agent 侧行为）",
			gin.H{"max_bytes": model.AgentOrderLogShardMaxBytes, "got_bytes": len(in.Content)})
		return
	}
	inserted, total, err := s.DB.AppendAgentOrderLogShard(a.ID, a.HostID, in.OrderID, in.ShardSeq, in.Content, in.TSAgent, in.Truncated)
	if err != nil {
		switch {
		case errors.Is(err, repo.ErrOrderLogCap):
			errBody(c, http.StatusRequestEntityTooLarge, "order_log_cap",
				"每单日志总量超上限（SPEC 11.7：每单 5MB；超限尾部保留+truncated 显形属 Agent 侧行为）",
				gin.H{"max_bytes": model.AgentOrderLogTotalMaxBytes, "order_id": in.OrderID})
		case errors.Is(err, repo.ErrOrderLogShardTooLarge):
			errBody(c, http.StatusRequestEntityTooLarge, "shard_too_large", "单分片超限（64KB）", nil)
		case errors.Is(err, repo.ErrCrossHostOrder):
			errBody(c, http.StatusForbidden, "cross_host_order", "日志订单不属本 agent 主机（红线⑬）", nil)
		case errors.Is(err, repo.ErrOrderNotFound):
			errBody(c, http.StatusBadRequest, "order_not_found", "日志订单不存在", nil)
		default:
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"server_time": nowMs(),
		"inserted":    inserted,
		"total_bytes": total,
	})
}

// ---- 平台侧最小发单/查看口（admin/operator；A-1 验证与运维观察面）----

// handleCreateAgentOrder POST /api/agent-orders —— 发单（签发即入 pending 队列；审计）。
func (s *Server) handleCreateAgentOrder(c *gin.Context) {
	if s.AgentOrders == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "订单服务未装配（nil=如实降级）", nil)
		return
	}
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	b, ok := agentUplinkBody(c, model.AgentPayloadMaxBytes)
	if !ok {
		return
	}
	var in struct {
		HostID          int64                  `json:"host_id"`
		OrderType       string                 `json:"order_type"`
		ManifestVersion int64                  `json:"manifest_version"`
		TargetVersion   string                 `json:"target_version"`
		ContentHash     string                 `json:"content_hash"`
		ExpiresInSec    int64                  `json:"expires_in_sec"`
		Remark          string                 `json:"remark"`
		Steps           []model.AgentOrderStep `json:"steps"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	row, created, err := s.AgentOrders.Issue(agentorders.IssueIn{
		HostID: in.HostID, OrderType: in.OrderType, ManifestVersion: in.ManifestVersion,
		TargetVersion: in.TargetVersion, ContentHash: in.ContentHash,
		ExpiresInMs: in.ExpiresInSec * 1000, CreatedBy: u.Username, Remark: in.Remark, Steps: in.Steps,
	})
	if err != nil {
		if se, ok := err.(*agentup.ServiceError); ok {
			errBody(c, se.Status, se.Code, se.Message, se.Details)
			return
		}
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	detail, _ := json.Marshal(map[string]any{
		"order_id": row.OrderUID, "created": created, "order_type": row.OrderType,
	})
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: "agent_order_issue",
		TargetType: "agent_order", TargetID: row.OrderUID,
		Detail: json.RawMessage(detail),
	})
	fp, err := s.AgentOrders.PubkeyFingerprint()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "internal", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"order_id":           row.OrderUID,
			"created":            created, // false=同计划幂等重发返回既有单
			"status":             row.Status,
			"plan_hash":          row.PlanHash,
			"order_type":         row.OrderType,
			"host_id":            row.HostID,
			"expires_at":         row.ExpiresAt,
			"pubkey_fingerprint": fp, // Agent 侧验签公钥分发归 C-1；此处只露指纹
		},
		"generated_at": nowMs(),
	})
}

// handleListAgentOrders GET /api/agent-orders?status=&limit= —— 订单列表（查看面）。
func (s *Server) handleListAgentOrders(c *gin.Context) {
	if s.AgentOrders == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "订单服务未装配（nil=如实降级）", nil)
		return
	}
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	rows, err := s.DB.AgentOrderListStatus(c.Query("status"), parseLimit(c.Query("limit"), 50))
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	out := make([]gin.H, 0, len(rows))
	for _, o := range rows {
		out = append(out, gin.H{
			"order_id": o.OrderUID, "host_id": o.HostID, "order_type": o.OrderType,
			"plan_hash": o.PlanHash, "status": o.Status, "issued_at": o.IssuedAt,
			"expires_at": o.ExpiresAt, "pulled_at": o.PulledAt, "finished_at": o.FinishedAt,
			"created_by": o.CreatedBy, "created_at": o.CreatedAt,
		})
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "total": len(out), "generated_at": nowMs()})
}

// handleGetAgentOrder GET /api/agent-orders/:uid —— 订单详情（含回执与日志分片账）。
func (s *Server) handleGetAgentOrder(c *gin.Context) {
	if s.AgentOrders == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "订单服务未装配（nil=如实降级）", nil)
		return
	}
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	uid := c.Param("uid")
	o, err := s.DB.AgentOrderByUID(uid)
	if err != nil {
		if errors.Is(err, repo.ErrOrderNotFound) {
			errBody(c, http.StatusNotFound, "not_found", "订单不存在", nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	receipts, err := s.DB.AgentOrderReceiptsList(uid)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	shards, err := s.DB.AgentOrderLogShardsList(uid)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	var steps []model.AgentOrderStep
	_ = json.Unmarshal(o.Steps, &steps)
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"order_id": o.OrderUID, "host_id": o.HostID, "agent_id": o.AgentID,
			"order_type": o.OrderType, "order_schema": o.OrderSchema, "plan_hash": o.PlanHash,
			"manifest_version": o.ManifestVersion, "target_version": o.TargetVersion,
			"content_hash": o.ContentHash, "steps": steps,
			"signed": o.Signature != "", "issued_at": o.IssuedAt, "expires_at": o.ExpiresAt,
			"status": o.Status, "pulled_at": o.PulledAt, "finished_at": o.FinishedAt,
			"created_by": o.CreatedBy, "remark": o.Remark, "created_at": o.CreatedAt,
		},
		"receipts":     receipts,
		"log_shards":   gin.H{"items": shards, "total_bytes": orderLogTotal(shards)},
		"generated_at": nowMs(),
	})
}

func orderLogTotal(shards []repo.AgentOrderLogShardRow) int64 {
	var n int64
	for _, s := range shards {
		n += s.ByteSize
	}
	return n
}

// parseLimit 游标上限解析（查看面；越界回缺省）。
func parseLimit(s string, def int64) int64 {
	if s == "" {
		return def
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil || v <= 0 {
		return def
	}
	if v > 200 {
		return 200
	}
	return v
}

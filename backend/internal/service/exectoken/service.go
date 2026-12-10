// Package exectoken —— 执行令牌服务面（WP-10 缺口 A-4 残余；SPEC 11.8）：
//
//   - View：任务中心二次确认视图（当前持有者 + 未决订单清单——接管「二次确认显示当前持有者
//     与未决订单清单」契约位；未决订单域=agent_orders 非吸收态，exec_tokens.order_id 所引即
//     agent_orders 数值 id；deploy_orders 无按主机查询索引，登记边界不冒充全量）；
//   - Takeover：人工强制接管（入口只在平台任务中心=本服务三路由；必填接管原因自由文本不许空；
//     执行=旧令牌行不删置 revoked 记 revoked_by/revoked_at/reason + 独立审计事件
//     target_type=exec_token 与订单审计互链；epoch+1 于下一次发放兑现——repo 层解释性定版）；
//   - GrantToSSH：人工授权改道发牌（Agent 离线订单不自动改道；人工授权后令牌发放 SSH 兜底
//     通道、改道原因进审计；agent 持牌未过期→409 指向接管入口，不静默夺牌）。
//
// 接管不许抹掉旧持有者执行痕迹：本服务零触碰 agent_orders/receipts/journal 面（SPEC 11.8）。
package exectoken

import (
	"errors"
	"strings"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentup"
)

// Service 执行令牌服务（DB 由装配方注入；api 层 nil 时按 DB 缺省装配）。
type Service struct {
	DB *repo.DB
}

// New 构造（api 层缺省装配入口）。
func New(db *repo.DB) *Service { return &Service{DB: db} }

// ViewOut 接管二次确认视图（token=null=该主机从未发放/已收还净）。
type ViewOut struct {
	Token         *repo.ExecTokenRow `json:"token"`
	PendingOrders []orderBrief       `json:"pending_orders"`
	GeneratedAt   int64              `json:"generated_at"`
}

// orderBrief 未决订单确认面投影（最小集：identity+状态+版本口径；不含 steps/signature）。
type orderBrief struct {
	OrderID        string `json:"order_id"`
	HostID         int64  `json:"host_id"`
	OrderType      string `json:"order_type"`
	TargetVersion  string `json:"target_version"`
	PlanHash       string `json:"plan_hash"`
	Status         string `json:"status"`
	IssuedAt       int64  `json:"issued_at"`
	ExpiresAt      int64  `json:"expires_at"`
	CreatedBy      string `json:"created_by"`
	SignatureState string `json:"signature_state"` // signed|unsigned（接管面知情权：该单是否已交付签名包）
}

// View 接管二次确认视图（SPEC 11.8「二次确认显示当前持有者与未决订单清单」）。
func (s *Service) View(hostID int64) (*ViewOut, error) {
	if s.DB == nil {
		return nil, &agentup.ServiceError{Status: 503, Code: "service_unavailable", Message: "DB 未装配"}
	}
	tok, err := s.DB.GetExecToken(hostID)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.PendingExecOrdersForHost(hostID)
	if err != nil {
		return nil, err
	}
	out := &ViewOut{Token: tok, PendingOrders: []orderBrief{}, GeneratedAt: time.Now().UTC().UnixMilli()}
	for _, o := range rows {
		sigState := "unsigned"
		if o.Signature != "" {
			sigState = "signed"
		}
		out.PendingOrders = append(out.PendingOrders, orderBrief{
			OrderID: o.OrderUID, HostID: o.HostID, OrderType: o.OrderType,
			TargetVersion: o.TargetVersion, PlanHash: o.PlanHash, Status: o.Status,
			IssuedAt: o.IssuedAt, ExpiresAt: o.ExpiresAt, CreatedBy: o.CreatedBy, SignatureState: sigState,
		})
	}
	return out, nil
}

// Takeover 人工强制接管（SPEC 11.8 接管审计形态）：原因必填自由文本不许空；执行=吊销
// （行不删+revoked 三元组+独立审计事件）。返回被吊销令牌行（revoked 态回读）。
func (s *Service) Takeover(hostID int64, actor repo.AuditActor, reason string) (*repo.ExecTokenRow, error) {
	if s.DB == nil {
		return nil, &agentup.ServiceError{Status: 503, Code: "service_unavailable", Message: "DB 未装配"}
	}
	if strings.TrimSpace(reason) == "" {
		return nil, &agentup.ServiceError{Status: 400, Code: "reason_required",
			Message: "接管原因必填（自由文本不许空——SPEC 11.8 接管审计形态）"}
	}
	_, _, err := s.DB.RevokeActiveExecToken(hostID, actor, reason, time.Now().UTC().UnixMilli())
	if err != nil {
		if errors.Is(err, repo.ErrNoActiveExecToken) {
			return nil, &agentup.ServiceError{Status: 404, Code: "no_active_token",
				Message: "该主机无 active 执行令牌（接管对象不存在）"}
		}
		return nil, err
	}
	tok, err := s.DB.GetExecToken(hostID)
	if err != nil {
		return nil, err
	}
	return tok, nil
}

// GrantIn 改道发牌入参（order_uid 可空=不绑单的通道预授权；lease_minutes<=0 取设计值 30min）。
type GrantIn struct {
	Reason       string
	OrderUID     string
	LeaseMinutes int64
}

// GrantToSSH 人工授权改道发牌（SPEC 11.8「令牌重新发放给 SSH 通道、留痕改道原因进审计」）：
// 前置仲裁=agent 持牌未过期→409 holder_conflict 指向接管入口（不静默夺牌——单写者纪律；
// 本通道 ssh_fallback 已持牌→幂等复用同纪元）；发牌+改道审计同事务。
func (s *Service) GrantToSSH(hostID int64, actor repo.AuditActor, in GrantIn) (*repo.ExecTokenRow, error) {
	if s.DB == nil {
		return nil, &agentup.ServiceError{Status: 503, Code: "service_unavailable", Message: "DB 未装配"}
	}
	if strings.TrimSpace(in.Reason) == "" {
		return nil, &agentup.ServiceError{Status: 400, Code: "reason_required",
			Message: "改道/发牌原因必填（自由文本不许空——改道原因进审计，SPEC 11.8）"}
	}
	nowMs := time.Now().UTC().UnixMilli()
	// 前置仲裁（以 ssh_fallback 通道视角申报：uniform 闸语义「他通道持牌未过期即拒」——
	// agent 在牌=holder_conflict 拒止，改道须先接管；ssh_fallback 自在牌=幂等复用续发）
	allow, verdict, err := s.DB.ArbitrateExecWrite(hostID, repo.ExecTokenHolderSSH, 0, nowMs)
	if err != nil {
		return nil, err
	}
	if !allow {
		return nil, &agentup.ServiceError{Status: 409, Code: "holder_conflict",
			Message: "执行令牌仲裁拦截（" + verdict + "）：agent 持牌未过期——改道先经人工接管（SPEC 11.8 单写者纪律）",
			Details: map[string]any{"verdict": verdict, "host_id": hostID}}
	}
	var orderID *int64
	if in.OrderUID != "" {
		o, err := s.DB.AgentOrderByUID(in.OrderUID)
		if err != nil {
			if errors.Is(err, repo.ErrOrderNotFound) {
				return nil, &agentup.ServiceError{Status: 404, Code: "order_not_found",
					Message: "绑定订单不存在: " + in.OrderUID}
			}
			return nil, err
		}
		orderID = &o.ID
	}
	leaseMs := in.LeaseMinutes * 60 * 1000
	if leaseMs <= 0 {
		leaseMs = model.AgentOrderLeaseMs // 租约设计值 30 分钟（SPEC 11.8）
	}
	if _, _, err := s.DB.GrantSSHExecToken(hostID, orderID, actor, in.Reason, nowMs, leaseMs); err != nil {
		return nil, err
	}
	return s.DB.GetExecToken(hostID)
}

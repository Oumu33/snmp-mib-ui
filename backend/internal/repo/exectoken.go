// exectoken.go —— 执行令牌读写完备化（WP-10 缺口 A-4 残余；SPEC 11.8 单写者令牌仲裁全设计、
// DESIGN §3.2 预留 DDL 原样零回改）。V21 最小通路（IssueExecTokenForOrder/回执续租/终态收还）
// 之外的签发/吊销/仲裁三面：
//
//   - ActiveExecToken：主机 active 令牌整行读（确认视图与仲裁核共用）；
//   - ArbitrateExecWrite：执行前仲裁判定核（SPEC 11.8 防双写骨架②③——平台 SSH 通路开工闸与
//     agent 拉单交付闸共用同一判定，双通道对称同查）；
//   - IssueExecTokenForChannel：通用发放核（epoch 行内单调 +1 永不复用；幂等复用仅当
//     active+未过期+同单+同通道——已吊销/已过期牌不复活，同单重发走新纪元）；
//   - RevokeActiveExecToken：人工强制接管吊销半步（旧令牌行不删、置 revoked 记
//     revoked_by/revoked_at/revoke_reason；独立审计事件 target_type=exec_token 与订单审计
//     经 detail.order_id 互链——SPEC 11.8 接管审计形态；同事务原子）；
//   - GrantSSHExecToken：人工授权改道发牌（holder=ssh_fallback；改道原因进审计同事务留痕——
//     SPEC 11.8「令牌重新发放给 SSH 通道、留痕改道原因进审计」）。
//
// 解释性定版（承接判定件 §三登记）：接管「执行：epoch +1」于下一次发放兑现（行内不原地跳号，
// 发放计数与 epoch 增量一一对应；接管至再发放窗口无 active 令牌，仲裁对全通道拒止，僵尸围栏
// 等效成立）。租约过期=自动失效（11.8 expires_at 行）：仲裁对过期牌不拦，发放核不复活过期牌；
// 重发前「最新快照确认无未决订单」的 11.9 联动前置归 A-5 对账线（不涂绿如实登记）。
package repo

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// 执行令牌通道词表（SPEC 11.8 holder 两值；粒度整机、scope 默认 host 不上细粒度）。
const (
	ExecTokenHolderAgent = "agent"
	ExecTokenHolderSSH   = "ssh_fallback"
)

// ErrNoActiveExecToken 主机无 active 执行令牌（吊销面对象不存在；接管 404 语义源）。
var ErrNoActiveExecToken = errors.New("主机无 active 执行令牌")

// ExecTokenRow exec_tokens 整行投影（0001 预留 DDL 原样；host_id 主键=每主机单行）。
type ExecTokenRow struct {
	HostID       int64
	Holder       string // agent|ssh_fallback
	Epoch        int64  // 单调递增、永不复用（纪元围栏）
	OrderID      sql.NullInt64
	IssuedAt     int64
	ExpiresAt    int64
	GrantedBy    string
	Status       string // active|revoked|released
	RevokedBy    sql.NullString
	RevokedAt    sql.NullInt64
	RevokeReason sql.NullString
}

// TokenID 派生令牌标识 tok-h<host>-e<epoch>（exec_tokens 无 token_id 列——不回改 0001；
// 派生口径与 V21 IssueExecTokenForOrder/RevokedTokenIDsForHost 一致）。
func (r *ExecTokenRow) TokenID() string { return fmt.Sprintf("tok-h%d-e%d", r.HostID, r.Epoch) }

const execTokenCols = `host_id,holder,epoch,order_id,issued_at,expires_at,granted_by,status,
	revoked_by,revoked_at,revoke_reason`

func scanExecToken(row interface{ Scan(...any) error }) (*ExecTokenRow, error) {
	var t ExecTokenRow
	if err := row.Scan(&t.HostID, &t.Holder, &t.Epoch, &t.OrderID, &t.IssuedAt, &t.ExpiresAt,
		&t.GrantedBy, &t.Status, &t.RevokedBy, &t.RevokedAt, &t.RevokeReason); err != nil {
		return nil, err
	}
	return &t, nil
}

// ActiveExecToken 主机当前 active 令牌整行（nil=无；每主机单行故至多一枚）。
func (d *DB) ActiveExecToken(hostID int64) (*ExecTokenRow, error) {
	t, err := scanExecToken(d.QueryRow(
		`SELECT `+execTokenCols+` FROM exec_tokens WHERE host_id=? AND status='active'`, hostID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// GetExecToken 主机令牌行原样读（不限状态——接管后回读 revoked 行用；nil=从未发放）。
func (d *DB) GetExecToken(hostID int64) (*ExecTokenRow, error) {
	t, err := scanExecToken(d.QueryRow(
		`SELECT `+execTokenCols+` FROM exec_tokens WHERE host_id=?`, hostID))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return t, err
}

// ArbitrateExecWrite 执行前仲裁判定核（SPEC 11.8 防双写骨架②③）。channel=申报执行通道，
// claimedEpoch=该通道自报纪元（>0 时与行值不符即僵尸围栏拒止；平台侧两闸自报 0=以行值为准）。
// 判定词：no_token（无 active 牌，放行）/ lease_expired（租约过期自动失效，放行）/
// held_by_self（本通道持牌，放行）/ epoch_mismatch（拒止——僵尸持有者纪元不符）/
// holder_conflict（拒止——他通道持牌未过期，单写者铁律）。DB 读取失败随 err 返回由调用方
// fail-closed 处置（写纪律闸不冒进）。
func (d *DB) ArbitrateExecWrite(hostID int64, channel string, claimedEpoch, nowMs int64) (allow bool, verdict string, err error) {
	t, err := d.ActiveExecToken(hostID)
	if err != nil {
		return false, "arbitration_read_failed", err
	}
	if t == nil {
		return true, "no_token", nil
	}
	if t.ExpiresAt <= nowMs {
		return true, "lease_expired", nil
	}
	if t.Holder != channel {
		return false, "holder_conflict", nil
	}
	if claimedEpoch > 0 && claimedEpoch != t.Epoch {
		return false, "epoch_mismatch", nil
	}
	return true, "held_by_self", nil
}

// issueExecTokenTx 发放核（须在调用方写事务内）。epoch 行内单调 +1 永不复用；幂等复用仅当
// active+未过期+同单（或双方皆无单）+同通道——已吊销/已过期牌不复活（接管后同单重拉走新纪元，
// 堵 V21 幂等分支无 status 条件的复活破洞；11.8「重发放（epoch +1）」口径）。
func issueExecTokenTx(tx *sql.Tx, hostID int64, orderID *int64, holder, grantedBy string, nowMs, leaseMs int64) (epoch int64, tokenID string, err error) {
	var curEpoch int64
	var curOrder sql.NullInt64
	var curStatus, curHolder string
	var curExpires int64
	e := tx.QueryRow(`SELECT epoch,order_id,status,holder,expires_at FROM exec_tokens WHERE host_id=?`, hostID).
		Scan(&curEpoch, &curOrder, &curStatus, &curHolder, &curExpires)
	switch {
	case e == nil:
		epoch = curEpoch + 1 // 行内单调 +1 原位重发
	case e == sql.ErrNoRows:
		epoch = 1 // 首枚
	default:
		return 0, "", e
	}
	if e == nil && curStatus == "active" && curExpires > nowMs && curHolder == holder &&
		curOrder.Valid == (orderID != nil) && (!curOrder.Valid || curOrder.Int64 == *orderID) {
		epoch = curEpoch // 幂等复用：崩溃窗口不重复递增
	}
	tokenID = fmt.Sprintf("tok-h%d-e%d", hostID, epoch)
	var oid any
	if orderID != nil {
		oid = *orderID
	}
	_, err = tx.Exec(`INSERT INTO exec_tokens(host_id,holder,epoch,order_id,issued_at,expires_at,granted_by,status,
	    revoked_by,revoked_at,revoke_reason) VALUES(?,?,?,?,?,?,?,'active',NULL,NULL,NULL)
	    ON CONFLICT(host_id) DO UPDATE SET holder=excluded.holder,epoch=excluded.epoch,order_id=excluded.order_id,
	    issued_at=excluded.issued_at,expires_at=excluded.expires_at,granted_by=excluded.granted_by,
	    status='active',revoked_by=NULL,revoked_at=NULL,revoke_reason=NULL`,
		hostID, holder, epoch, oid, nowMs, nowMs+leaseMs, grantedBy)
	if err != nil {
		return 0, "", err
	}
	return epoch, tokenID, nil
}

// IssueExecTokenForChannel 通用发放（无审计伴写——纯发放；改道授权的审计留痕走 GrantSSHExecToken）。
func (d *DB) IssueExecTokenForChannel(hostID int64, orderID *int64, holder, grantedBy string, nowMs, leaseMs int64) (epoch int64, tokenID string, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		epoch, tokenID, err = issueExecTokenTx(tx, hostID, orderID, holder, grantedBy, nowMs, leaseMs)
		return err
	})
	return epoch, tokenID, err
}

// RevokeActiveExecToken 人工强制接管的吊销半步（SPEC 11.8 接管审计形态）：旧令牌行不删、
// 置 revoked 记 revoked_by/revoked_at/revoke_reason；独立审计事件 target_type=exec_token
// （detail 携 order_id 与订单审计互链；接管不许抹掉旧持有者执行痕迹——回执/journal 面零触碰）。
// 无 active 令牌→ErrNoActiveExecToken。
func (d *DB) RevokeActiveExecToken(hostID int64, actor AuditActor, reason string, nowMs int64) (revokedEpoch int64, tokenID string, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		var t ExecTokenRow
		e := tx.QueryRow(`SELECT `+execTokenCols+` FROM exec_tokens WHERE host_id=? AND status='active'`, hostID).
			Scan(&t.HostID, &t.Holder, &t.Epoch, &t.OrderID, &t.IssuedAt, &t.ExpiresAt,
				&t.GrantedBy, &t.Status, &t.RevokedBy, &t.RevokedAt, &t.RevokeReason)
		if e == sql.ErrNoRows {
			return ErrNoActiveExecToken
		}
		if e != nil {
			return e
		}
		if _, err := tx.Exec(`UPDATE exec_tokens SET status='revoked',revoked_by=?,revoked_at=?,revoke_reason=?
		    WHERE host_id=? AND status='active'`, actor.Name, nowMs, reason, hostID); err != nil {
			return err
		}
		revokedEpoch = t.Epoch
		tokenID = t.TokenID()
		var orderDetail any // 裸值序列化（NullInt64 直 marshal 会落 {"Int64":..,"Valid":..} 噪声）
		if t.OrderID.Valid {
			orderDetail = t.OrderID.Int64
		}
		detail, _ := json.Marshal(map[string]any{
			"host_id": hostID, "holder": t.Holder, "epoch": t.Epoch, "order_id": orderDetail,
			"granted_by": t.GrantedBy, "issued_at": t.IssuedAt, "expires_at": t.ExpiresAt,
			"revoked_by": actor.Name, "revoke_reason": reason,
			"note": "人工强制接管：epoch+1 于下一次发放兑现；旧持有者执行痕迹不抹除（SPEC 11.8）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "exec_token_force_takeover",
			TargetType: model.AuditTargetExecToken, TargetID: tokenID, Detail: detail,
		})
	})
	return revokedEpoch, tokenID, err
}

// GrantSSHExecToken 人工授权改道发牌（SPEC 11.8 Agent 离线订单处置：令牌重新发放给 SSH 通道、
// 留痕改道原因进审计）：holder=ssh_fallback，发放+审计同事务。发放前置仲裁由服务层承担
// （agent 持牌未过期→409 指向接管入口；本通道已持牌→幂等复用同纪元防双击跳号）。
func (d *DB) GrantSSHExecToken(hostID int64, orderID *int64, actor AuditActor, reason string, nowMs, leaseMs int64) (epoch int64, tokenID string, err error) {
	err = d.Write(func(tx *sql.Tx) error {
		epoch, tokenID, err = issueExecTokenTx(tx, hostID, orderID, ExecTokenHolderSSH, actor.Name, nowMs, leaseMs)
		if err != nil {
			return err
		}
		detail, _ := json.Marshal(map[string]any{
			"host_id": hostID, "holder": ExecTokenHolderSSH, "epoch": epoch,
			"order_id": orderID, "lease_ms": leaseMs, "grant_reason": reason,
			"note": "人工授权改道：令牌发放 SSH 兜底通道（同一订单同一版本口径；救场结束按租约自然失效，不许长期占牌）",
		})
		return appendAuditTx(tx, AuditEntry{
			ActorID: actor.ID, ActorName: actor.Name, Action: "exec_token_grant_ssh",
			TargetType: model.AuditTargetExecToken, TargetID: tokenID, Detail: detail,
		})
	})
	return epoch, tokenID, err
}

// PendingExecOrdersForHost 主机未决 agent 订单清单（接管二次确认面「未决订单清单」——SPEC 11.8；
// 终态/吸收态集合=model.AOAbsorbing，后续回执仍落行但状态不回退，故未决=非吸收态）。
func (d *DB) PendingExecOrdersForHost(hostID int64) ([]AgentOrderRow, error) {
	abs := make([]string, 0, len(model.AOAbsorbing))
	for st := range model.AOAbsorbing {
		abs = append(abs, st)
	}
	args := make([]any, 0, len(abs)+1)
	args = append(args, hostID)
	for _, st := range abs {
		args = append(args, st)
	}
	rows, err := d.Query(`SELECT `+agentOrderCols+` FROM agent_orders
	    WHERE host_id=? AND status NOT IN (`+strings.Repeat("?,", len(abs)-1)+"?) ORDER BY issued_at DESC", args...)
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

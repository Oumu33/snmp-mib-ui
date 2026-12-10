// exectoken_test.go —— 执行令牌读写完备化单测（WP-10 缺口 A-4 残余数据层；SPEC 11.8）。
// 钉死：仲裁判定矩阵（无牌/自持/他持/过期自动失效/僵尸 epoch 围栏/读失败拒止）、
// 吊销语义（无牌拒、行不删+revoked 三元组、独立审计 target_type=exec_token 携 order_id 互链）、
// 发放核幂等四要素（active+未过期+同单+同通道）与 epoch 单调跨吊销永不复用
// （接管后同单重拉复活已吊销令牌的仲裁破洞=红→绿锚）、改道发牌 holder=ssh_fallback+审计。
package repo

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
)

func mustAgentOrderBrief(t *testing.T, db *DB, hostID int64, key string) *AgentOrderRow {
	return mustAgentOrderIn(t, db, hostID, key)
}

// TestExecTokenArbitrationMatrix 仲裁判定核全矩阵（SPEC 11.8 防双写②③——两通道对称同查）。
func TestExecTokenArbitrationMatrix(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "arb-host")
	nowMs := now()

	// 无牌 → 放行 no_token（两通道同判）
	for _, ch := range []string{ExecTokenHolderAgent, ExecTokenHolderSSH} {
		allow, verdict, err := db.ArbitrateExecWrite(hostID, ch, 0, nowMs)
		if err != nil || !allow || verdict != "no_token" {
			t.Fatalf("无牌应放行 no_token: ch=%s allow=%v verdict=%s err=%v", ch, allow, verdict, err)
		}
	}

	// agent 发牌 → agent 自持放行；ssh 通道他持拒止 holder_conflict
	o := mustAgentOrderBrief(t, db, hostID, "arb-k1")
	e1, _, err := db.IssueExecTokenForOrder(hostID, o.ID, nowMs, model.AgentOrderLeaseMs)
	if err != nil || e1 != 1 {
		t.Fatalf("发牌: e=%d err=%v", e1, err)
	}
	if allow, verdict, _ := db.ArbitrateExecWrite(hostID, ExecTokenHolderAgent, 0, nowMs); !allow || verdict != "held_by_self" {
		t.Fatalf("自持应放行: allow=%v verdict=%s", allow, verdict)
	}
	if allow, verdict, _ := db.ArbitrateExecWrite(hostID, ExecTokenHolderSSH, 0, nowMs); allow || verdict != "holder_conflict" {
		t.Fatalf("他持应拒止 holder_conflict: allow=%v verdict=%s", allow, verdict)
	}
	// 自报纪元不符=僵尸围栏拒止；相符放行
	if allow, verdict, _ := db.ArbitrateExecWrite(hostID, ExecTokenHolderAgent, e1+7, nowMs); allow || verdict != "epoch_mismatch" {
		t.Fatalf("僵尸 epoch 应拒止 epoch_mismatch: allow=%v verdict=%s", allow, verdict)
	}
	if allow, verdict, _ := db.ArbitrateExecWrite(hostID, ExecTokenHolderAgent, e1, nowMs); !allow || verdict != "held_by_self" {
		t.Fatalf("纪元相符应放行: allow=%v verdict=%s", allow, verdict)
	}

	// 租约过期=自动失效放行（11.8 expires_at 行）；expired 牌不拦任何通道
	if allow, verdict, _ := db.ArbitrateExecWrite(hostID, ExecTokenHolderSSH, 0, nowMs+model.AgentOrderLeaseMs+1); !allow || verdict != "lease_expired" {
		t.Fatalf("过期应自动失效放行: allow=%v verdict=%s", allow, verdict)
	}
}

// TestExecTokenRevokeTakeover 吊销语义 + 独立审计互链（SPEC 11.8 接管审计形态）。
func TestExecTokenRevokeTakeover(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "rv-host")
	nowMs := now()

	// 无牌吊销 → ErrNoActiveExecToken
	if _, _, err := db.RevokeActiveExecToken(hostID, AuditActor{Name: "op-a"}, "演练", nowMs); err == nil || !errors.Is(err, ErrNoActiveExecToken) {
		t.Fatalf("无牌吊销应 ErrNoActiveExecToken: %v", err)
	}

	// 发牌 → 吊销：行不删、revoked 三元组在案、旧持有者痕迹（order_id/granted_by/issued_at）保留
	o := mustAgentOrderBrief(t, db, hostID, "rv-k1")
	e1, tok1, err := db.IssueExecTokenForOrder(hostID, o.ID, nowMs, model.AgentOrderLeaseMs)
	if err != nil {
		t.Fatalf("发牌: %v", err)
	}
	rvEpoch, rvTok, err := db.RevokeActiveExecToken(hostID, AuditActor{Name: "op-a"}, "僵尸通道接管演练", nowMs+1000)
	if err != nil || rvEpoch != e1 || rvTok != tok1 {
		t.Fatalf("吊销: epoch=%d tok=%s err=%v", rvEpoch, rvTok, err)
	}
	row, err := db.GetExecToken(hostID)
	if err != nil || row == nil {
		t.Fatalf("旧令牌行应不删: %v", err)
	}
	if row.Status != "revoked" || row.RevokedBy.String != "op-a" || !row.RevokedAt.Valid || row.RevokeReason.String != "僵尸通道接管演练" {
		t.Fatalf("revoked 三元组应留痕: %+v", row)
	}
	if !row.OrderID.Valid || row.OrderID.Int64 != o.ID || row.GrantedBy != "wp10-orders-pull" {
		t.Fatalf("旧持有者执行痕迹应保留（order_id/granted_by 不抹）: %+v", row)
	}

	// 独立审计事件 target_type=exec_token，detail 携 order_id（与订单审计互链）
	var action, tt, detail string
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE target_type='exec_token' AND action='exec_token_force_takeover'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("接管审计应 1 行: n=%d err=%v", n, err)
	}
	if err := db.QueryRow(`SELECT action,target_type,detail FROM audit_log WHERE target_type='exec_token' AND action='exec_token_force_takeover'`).Scan(&action, &tt, &detail); err != nil {
		t.Fatalf("读审计: %v", err)
	}
	if want := fmt.Sprintf(`"order_id":%d`, o.ID); !contains(detail, want) {
		t.Fatalf("审计 detail 应携 order_id 互链: %s", detail)
	}

	// 吊销后仲裁对全通道拒止（无 active 牌=无人可执）——revoked 行不构成放行依据
	for _, ch := range []string{ExecTokenHolderAgent, ExecTokenHolderSSH} {
		allow, verdict, err := db.ArbitrateExecWrite(hostID, ch, 0, nowMs+2000)
		if err != nil || !allow || verdict != "no_token" {
			t.Fatalf("吊销后无 active 牌应 no_token: ch=%s allow=%v verdict=%s err=%v", ch, allow, verdict, err)
		}
	}
}

// contains 子串判断（避开 strings 导入名冲突的直白写法）。
func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TestExecTokenEpochNeverReusedAfterRevoke 纪元围栏永不复用：吊销后同单重拉必须走 epoch+1 新牌，
// 不得复用已吊销纪元（接管后 pull 幂等重交付复活 revoked 牌的仲裁破洞=本测红→绿锚；
// 旧发放核幂等分支无 status 条件 → 破洞形态：复用同纪元且 revoked 字段被清除）。
func TestExecTokenEpochNeverReusedAfterRevoke(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "fence-host")
	nowMs := now()
	o := mustAgentOrderBrief(t, db, hostID, "fence-k1")

	e1, _, err := db.IssueExecTokenForOrder(hostID, o.ID, nowMs, model.AgentOrderLeaseMs)
	if err != nil {
		t.Fatalf("首枚: %v", err)
	}
	if _, _, err := db.RevokeActiveExecToken(hostID, AuditActor{Name: "op-b"}, "接管", nowMs+10); err != nil {
		t.Fatalf("吊销: %v", err)
	}
	// 同订单重拉（幂等重交付路径）→ 新纪元，不复用 revoked 纪元
	e2, tok2, err := db.IssueExecTokenForOrder(hostID, o.ID, nowMs+20, model.AgentOrderLeaseMs)
	if err != nil {
		t.Fatalf("重拉发放: %v", err)
	}
	if e2 != e1+1 {
		t.Fatalf("吊销后同单重发应 epoch+1 新牌（破洞形态=复用 %d）: got %d", e1, e2)
	}
	if tok2 != fmt.Sprintf("tok-h%d-e%d", hostID, e2) {
		t.Fatalf("token_id 派生口径: %s", tok2)
	}
	row, _ := db.GetExecToken(hostID)
	if row.Status != "active" || row.RevokedBy.Valid {
		t.Fatalf("新牌应为 active 净行: %+v", row)
	}
	if row.Epoch != e2 {
		t.Fatalf("行内 epoch 应为新纪元: %+v", row)
	}
}

// TestExecTokenChannelGrant 改道发牌（holder=ssh_fallback）+ 审计 + 幂等复用 + agent 牌不互夺。
func TestExecTokenChannelGrant(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "grant-host")
	nowMs := now()
	actor := AuditActor{Name: "op-c"}

	// 改道发牌（不绑单）→ holder=ssh_fallback、epoch=1、审计 exec_token_grant_ssh 携改道原因
	e1, _, err := db.GrantSSHExecToken(hostID, nil, actor, "agent 离线人工授权改道", nowMs, model.AgentOrderLeaseMs)
	if err != nil || e1 != 1 {
		t.Fatalf("改道发牌: e=%d err=%v", e1, err)
	}
	row, _ := db.ActiveExecToken(hostID)
	if row == nil || row.Holder != ExecTokenHolderSSH || row.GrantedBy != "op-c" {
		t.Fatalf("ssh 牌应 holder=ssh_fallback granted_by=op-c: %+v", row)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='exec_token_grant_ssh' AND target_type='exec_token'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("改道审计应 1 行: n=%d err=%v", n, err)
	}
	var detail string
	if err := db.QueryRow(`SELECT detail FROM audit_log WHERE action='exec_token_grant_ssh'`).Scan(&detail); err != nil || !contains(detail, "agent 离线人工授权改道") {
		t.Fatalf("改道原因应进审计: %s err=%v", detail, err)
	}

	// 同通道重发（active+未过期+双方无单）→ 幂等复用同纪元（防双击跳号）
	e1b, _, err := db.GrantSSHExecToken(hostID, nil, actor, "重复授权", nowMs+100, model.AgentOrderLeaseMs)
	if err != nil || e1b != e1 {
		t.Fatalf("同通道幂等复用: e=%d err=%v", e1b, err)
	}

	// agent 侧拉单不得夺 ssh 牌：ssh 牌 active 未过期期间 agent 发牌走新纪元且互不复活——
	// 交付闸在服务层拒止（见 service 测试）；此处钉发放核口径：不同通道不满足幂等四要素 → epoch+1
	o := mustAgentOrderBrief(t, db, hostID, "grant-k1")
	e2, _, err := db.IssueExecTokenForOrder(hostID, o.ID, nowMs+200, model.AgentOrderLeaseMs)
	if err != nil || e2 != e1+1 {
		t.Fatalf("异通道发放应新纪元: e=%d err=%v", e2, err)
	}

	// 绑单改道发牌：订单不存在路径由服务层 404（repo 层只认数值 id）；此处钉绑定发放语义
	e3, _, err := db.GrantSSHExecToken(hostID, &o.ID, actor, "接管后同单救场", nowMs+300, model.AgentOrderLeaseMs)
	if err != nil || e3 != e2+1 {
		t.Fatalf("接管后同单救场发牌应 epoch 续进: e=%d err=%v", e3, err)
	}
	row, _ = db.ActiveExecToken(hostID)
	if row.Holder != ExecTokenHolderSSH || !row.OrderID.Valid || row.OrderID.Int64 != o.ID {
		t.Fatalf("救场牌应绑单且 holder=ssh_fallback: %+v", row)
	}
}

// TestExecTokenLeaseExpiryNoResurrect 过期牌不复活：同单重发走新纪元（11.8 重发放口径），
// 过期牌在仲裁面自动失效放行（不再拦通道）。窗内复用与过期不复用拆两台主机——
// 幂等复用分支会按回执即续租精神刷新 expires_at（V21 原实现同行为），同主机混测会互扰。
func TestExecTokenLeaseExpiryNoResurrect(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "exp-host")
	winHost := mustCreateHost(t, db, "exp-host-win")
	nowMs := now()
	o := mustAgentOrderBrief(t, db, hostID, "exp-k1")
	oWin := mustAgentOrderBrief(t, db, winHost, "exp-k1-win")

	// 主机A：租约窗内同单重拉 → 幂等复用
	e1, _, err := db.IssueExecTokenForOrder(winHost, oWin.ID, nowMs, 60_000)
	if err != nil {
		t.Fatalf("发牌: %v", err)
	}
	e1b, _, _ := db.IssueExecTokenForOrder(winHost, oWin.ID, nowMs+500, 60_000)
	if e1b != e1 {
		t.Fatalf("窗内幂等复用: %d", e1b)
	}
	// 主机B：过期后同单重拉 → 新纪元（不复活过期牌；发放核显式拒绝复活过期牌）
	eB1, _, err := db.IssueExecTokenForOrder(hostID, o.ID, nowMs, 1000) // 1s 租约
	if err != nil {
		t.Fatalf("发牌B: %v", err)
	}
	time.Sleep(1100 * time.Millisecond)
	e2, _, err := db.IssueExecTokenForOrder(hostID, o.ID, now(), 1000)
	if err != nil || e2 != eB1+1 {
		t.Fatalf("过期同单重发应新纪元: e=%d err=%v", e2, err)
	}
	allow, verdict, _ := db.ArbitrateExecWrite(hostID, ExecTokenHolderAgent, 0, now()+500) // 新牌 1s 租约窗内（holder=agent）
	if !allow || verdict != "held_by_self" {
		t.Fatalf("agent 通道对新牌应自持放行: %v %s", allow, verdict)
	}
}

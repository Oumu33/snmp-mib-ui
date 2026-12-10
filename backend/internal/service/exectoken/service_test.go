// service_test.go —— 执行令牌服务面单测（WP-10 缺口 A-4 残余服务层；SPEC 11.8）。
// 钉死：接管原因必填（自由文本不许空）、无 active 牌 404、接管成功回读 revoked 行、
// 改道发牌 agent 持牌未过期 409 holder_conflict 指向接管入口、绑定订单 404、
// 确认视图（当前持有者+未决订单清单）。
package exectoken

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentup"
)

func testDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "exectoken.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func repoNow() int64 { return time.Now().UTC().UnixMilli() }

func mustHost(t *testing.T, db *repo.DB, name string) int64 {
	t.Helper()
	id, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: name, MgmtIP: "192.0.2.120", SSHPort: 22, AgentExpected: 1},
		repo.AuditActor{Name: "exectoken-test"})
	if err != nil {
		t.Fatalf("建主机: %v", err)
	}
	return id
}

// mustOrder 落一张执行面订单（与 repo 层 mustAgentOrderIn 同构的最小夹具）。
func mustOrder(t *testing.T, db *repo.DB, hostID int64, key string) *repo.AgentOrderRow {
	t.Helper()
	o, created, err := db.CreateAgentOrderRow(repo.NewAgentOrderIn{
		HostID: hostID, OrderType: model.AgentOrderProbeOnly, OrderSchema: model.AgentOrderSchemaV1,
		PlanHash: "sha256:plan-" + key, ManifestVersion: 0, TargetVersion: "", ContentHash: "",
		Steps: []byte(`[{"step_id":"s1","action":"capture_hash","path":"/tmp/x"}]`),
		IssuedAt: repoNow(), ExpiresAt: repoNow() + 3600_000, CreatedBy: "exectoken-test",
		IdempotencyKey: key, Remark: "",
	})
	if err != nil || !created {
		t.Fatalf("落单: %v created=%v", err, created)
	}
	return o
}

func TestTakeoverReasonRequired(t *testing.T) {
	db := testDB(t)
	s := New(db)
	hostID := mustHost(t, db, "tk-host")
	actor := repo.AuditActor{Name: "op-tk"}

	// 无牌 + 空原因：原因闸先于对象闸（原因必填契约无条件生效）
	if _, err := s.Takeover(hostID, actor, ""); !isSvcErr(t, err, 400, "reason_required") {
		t.Fatalf("空原因应 400 reason_required: %v", err)
	}
	if _, err := s.Takeover(hostID, actor, "   \t "); !isSvcErr(t, err, 400, "reason_required") {
		t.Fatalf("纯空白原因应 400 reason_required: %v", err)
	}
	// 无牌 + 有原因 → 404 no_active_token
	if _, err := s.Takeover(hostID, actor, "接管演练"); !isSvcErr(t, err, 404, "no_active_token") {
		t.Fatalf("无牌应 404 no_active_token: %v", err)
	}
}

func TestTakeoverRevokesAndReturnsRow(t *testing.T) {
	db := testDB(t)
	s := New(db)
	hostID := mustHost(t, db, "tk2-host")
	actor := repo.AuditActor{Name: "op-tk2"}
	o := mustOrder(t, db, hostID, "tk2-k1")
	if _, _, err := db.IssueExecTokenForOrder(hostID, o.ID, repoNow(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发牌: %v", err)
	}
	tok, err := s.Takeover(hostID, actor, "僵尸 agent 接管演练")
	if err != nil {
		t.Fatalf("接管: %v", err)
	}
	if tok.Status != "revoked" || tok.RevokedBy.String != "op-tk2" || tok.RevokeReason.String != "僵尸 agent 接管演练" {
		t.Fatalf("接管后应 revoked 留痕: %+v", tok)
	}
	// 审计互链：detail 含 order_id
	var detail string
	if err := db.QueryRow(`SELECT detail FROM audit_log WHERE target_type='exec_token' AND action='exec_token_force_takeover'`).Scan(&detail); err != nil {
		t.Fatalf("读接管审计: %v", err)
	}
	if !strings.Contains(detail, `"order_id":`+itoa(o.ID)) {
		t.Fatalf("接管审计应携 order_id=%d 互链: %s", o.ID, detail)
	}
}

func TestGrantToSSHGates(t *testing.T) {
	db := testDB(t)
	s := New(db)
	hostID := mustHost(t, db, "gr-host")
	actor := repo.AuditActor{Name: "op-gr"}

	// 空原因 400
	if _, err := s.GrantToSSH(hostID, actor, GrantIn{Reason: ""}); !isSvcErr(t, err, 400, "reason_required") {
		t.Fatalf("空原因应 400: %v", err)
	}
	// agent 持牌未过期 → 409 holder_conflict（改道先接管，不静默夺牌）
	o := mustOrder(t, db, hostID, "gr-k1")
	if _, _, err := db.IssueExecTokenForOrder(hostID, o.ID, repoNow(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发 agent 牌: %v", err)
	}
	if _, err := s.GrantToSSH(hostID, actor, GrantIn{Reason: "改道"}); !isSvcErr(t, err, 409, "holder_conflict") {
		t.Fatalf("agent 持牌应 409 holder_conflict: %v", err)
	}
	// 接管后改道发牌 → 成功，绑单，holder=ssh_fallback
	if _, err := s.Takeover(hostID, actor, "接管后改道救场"); err != nil {
		t.Fatalf("接管: %v", err)
	}
	tok, err := s.GrantToSSH(hostID, actor, GrantIn{Reason: "接管后同单救场", OrderUID: o.OrderUID})
	if err != nil {
		t.Fatalf("改道发牌: %v", err)
	}
	if tok.Holder != repo.ExecTokenHolderSSH || !tok.OrderID.Valid || tok.OrderID.Int64 != o.ID {
		t.Fatalf("救场牌应 ssh_fallback 绑单: %+v", tok)
	}
	// 绑定不存在订单 → 404
	if _, err := s.GrantToSSH(hostID, actor, GrantIn{Reason: "错单", OrderUID: "ao-99999"}); !isSvcErr(t, err, 404, "order_not_found") {
		t.Fatalf("绑定不存在订单应 404: %v", err)
	}
}

func TestViewConfirmationShape(t *testing.T) {
	db := testDB(t)
	s := New(db)
	hostID := mustHost(t, db, "vw-host")

	// 无牌无单：token=null、清单空数组（禁 null 混语义）
	v, err := s.View(hostID)
	if err != nil {
		t.Fatalf("视图: %v", err)
	}
	if v.Token != nil || v.PendingOrders == nil || len(v.PendingOrders) != 0 {
		t.Fatalf("无牌视图应 token=null+空数组: %+v", v)
	}
	// 两单在册（一 pending 一终态）→ 清单只含非吸收态
	o1 := mustOrder(t, db, hostID, "vw-k1")
	_ = mustOrder(t, db, hostID, "vw-k2-done")
	if _, err := db.Exec(`UPDATE agent_orders SET status='done' WHERE idempotency_key='vw-k2-done'`); err != nil {
		t.Fatalf("置终态: %v", err)
	}
	if _, _, err := db.IssueExecTokenForOrder(hostID, o1.ID, repoNow(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发牌: %v", err)
	}
	v, err = s.View(hostID)
	if err != nil {
		t.Fatalf("视图2: %v", err)
	}
	if v.Token == nil || v.Token.Holder != repo.ExecTokenHolderAgent {
		t.Fatalf("视图应携当前持有者: %+v", v.Token)
	}
	if len(v.PendingOrders) != 1 || v.PendingOrders[0].OrderID != o1.OrderUID {
		t.Fatalf("未决清单应只含非吸收态 1 单: %+v", v.PendingOrders)
	}
	if v.PendingOrders[0].SignatureState != "unsigned" {
		t.Fatalf("未交付单应 unsigned: %+v", v.PendingOrders[0])
	}
}

func isSvcErr(t *testing.T, err error, status int, code string) bool {
	t.Helper()
	var se *agentup.ServiceError
	if !errors.As(err, &se) {
		return false
	}
	return se.Status == status && se.Code == code
}

func itoa(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

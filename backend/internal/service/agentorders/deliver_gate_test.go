// deliver_gate_test.go —— 交付面仲裁闸单测（WP-10 缺口 A-4 R5；SPEC 11.8 单写者铁律对称面）。
// 钉死：ssh_fallback 持牌未过期期间 agent 拉单交付=409 holder_conflict（不静默夺牌）；
// 无牌/本通道自持=照常组包签名交付（零回归锚：闸只拦异通道，不放行路径零变化）。
package agentorders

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

func gateTestDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "deliver-gate.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func gateNow() int64 { return time.Now().UTC().UnixMilli() }

func gateOrder(t *testing.T, db *repo.DB, hostID int64, key string) *repo.AgentOrderRow {
	t.Helper()
	o, created, err := db.CreateAgentOrderRow(repo.NewAgentOrderIn{
		HostID: hostID, OrderType: model.AgentOrderProbeOnly, OrderSchema: model.AgentOrderSchemaV1,
		PlanHash: "sha256:plan-" + key, Steps: []byte(`[{"step_id":"s1","action":"capture_hash","path":"/tmp/x"}]`),
		IssuedAt: gateNow(), ExpiresAt: gateNow() + 3600_000, CreatedBy: "gate-test",
		IdempotencyKey: key,
	})
	if err != nil || !created {
		t.Fatalf("落单: %v created=%v", err, created)
	}
	return o
}

func gateHost(t *testing.T, db *repo.DB, name string) int64 {
	t.Helper()
	id, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: name, MgmtIP: "192.0.2.122", SSHPort: 22, AgentExpected: 1},
		repo.AuditActor{Name: "gate-test"})
	if err != nil {
		t.Fatalf("建主机: %v", err)
	}
	return id
}

func gateSvc(t *testing.T, db *repo.DB) *Service {
	t.Helper()
	return New(db, filepath.Join(t.TempDir(), "keys"))
}

// TestDeliverSignedBlockedWhileSSH Holds ssh_fallback 持牌未过期 → agent 拉单交付 409 拒止。
func TestDeliverSignedBlockedWhileSSHHolds(t *testing.T) {
	db := gateTestDB(t)
	s := gateSvc(t, db)
	hostID := gateHost(t, db, "dg-host")
	// ssh_fallback 牌（无单通道预授权形态）
	if _, _, err := db.IssueExecTokenForChannel(hostID, nil, repo.ExecTokenHolderSSH, "gate-test", gateNow(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发 ssh 牌: %v", err)
	}
	o := gateOrder(t, db, hostID, "dg-k1")
	_, err := s.DeliverSigned(o, 1)
	var se *agentup.ServiceError
	if !errors.As(err, &se) || se.Status != 409 || se.Code != "holder_conflict" {
		t.Fatalf("ssh 持牌期间交付应 409 holder_conflict: %v", err)
	}
	if !strings.Contains(se.Message, "单写者") {
		t.Fatalf("拦截词面应显形单写者纪律: %s", se.Message)
	}
	// 拒止路径零库写：订单仍 pending、无签名落库
	row, _ := db.AgentOrderByUID(o.OrderUID)
	if row.Status != model.AOStatusPending || row.Signature != "" {
		t.Fatalf("拒止不应落库写: status=%s sig=%q", row.Status, row.Signature)
	}
}

// TestDeliverSignedUnblockedNoToken 无牌 → 照常组包签名交付（闸零误伤回归锚）。
func TestDeliverSignedUnblockedNoToken(t *testing.T) {
	db := gateTestDB(t)
	s := gateSvc(t, db)
	hostID := gateHost(t, db, "dg-host2")
	o := gateOrder(t, db, hostID, "dg2-k1")
	pkg, err := s.DeliverSigned(o, 1)
	if err != nil {
		t.Fatalf("无牌交付应放行: %v", err)
	}
	if pkg.ExecutionToken.Epoch != 1 || pkg.Signature == "" {
		t.Fatalf("交付包应带牌带签: epoch=%d sig=%d", pkg.ExecutionToken.Epoch, len(pkg.Signature))
	}
}

// TestDeliverSignedRenewOnSelfHeld 本通道自持牌 → 幂等续用同纪元照常交付（同单重拉零回归；
// 重交付按真实 pull 流程重读订单行——首交付已置 delivered，内存旧行复投会撞交付守卫非本闸语义）。
func TestDeliverSignedRenewOnSelfHeld(t *testing.T) {
	db := gateTestDB(t)
	s := gateSvc(t, db)
	hostID := gateHost(t, db, "dg-host3")
	o := gateOrder(t, db, hostID, "dg3-k1")
	p1, err := s.DeliverSigned(o, 1)
	if err != nil {
		t.Fatalf("首交付: %v", err)
	}
	fresh, err := db.AgentOrderByUID(o.OrderUID)
	if err != nil {
		t.Fatalf("重读订单行: %v", err)
	}
	p2, err := s.DeliverSigned(fresh, 1)
	if err != nil {
		t.Fatalf("重交付: %v", err)
	}
	if p1.ExecutionToken.Epoch != p2.ExecutionToken.Epoch || p1.Signature != p2.Signature {
		t.Fatalf("同单重拉应同包（同纪元同签）: %d/%d", p1.ExecutionToken.Epoch, p2.ExecutionToken.Epoch)
	}
}

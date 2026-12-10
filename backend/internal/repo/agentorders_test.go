// agentorders_test.go —— WP-10 执行面订单数据访问单测（缺口清单 A-1 数据层）。
// 钉死：发单幂等（同计划返回既有单）、一次至多 1 单选择与过期不交付、交付守卫（非 pending 拒）、
// 回执投影状态机（映射推进/终态吸收/不定态不改/跨主机围栏）、日志分片幂等去重与双上限、
// 令牌发放幂等（同订单同纪元）与终态收还、吊销名单派生 id。
package repo

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func agentOrdersTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "agent-orders.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func mustAgentOrderIn(t *testing.T, db *DB, hostID int64, key string) *AgentOrderRow {
	t.Helper()
	steps := []byte(`[{"step_id":"s1","action":"capture_hash","path":"/tmp/x"}]`)
	o, created, err := db.CreateAgentOrderRow(NewAgentOrderIn{
		HostID: hostID, OrderType: model.AgentOrderProbeOnly, OrderSchema: model.AgentOrderSchemaV1,
		PlanHash: "sha256:plan-" + key, ManifestVersion: 0, TargetVersion: "", ContentHash: "",
		Steps: steps, IssuedAt: now(), ExpiresAt: now() + 3600_000, CreatedBy: "tester",
		IdempotencyKey: key, Remark: "",
	})
	if err != nil || !created {
		t.Fatalf("落单: %v created=%v", err, created)
	}
	return o
}

func TestAgentOrderIdempotencyAndUID(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "a1-host")
	a := mustAgentOrderIn(t, db, hostID, "k1")
	if a.OrderUID != fmt.Sprintf("ao-%d", a.ID) {
		t.Fatalf("order_uid 应为 ao-<id>: %s", a.OrderUID)
	}
	// 同幂等键重发 → 既有单（created=false），不另立新单
	b, created, err := db.CreateAgentOrderRow(NewAgentOrderIn{
		HostID: hostID, OrderType: model.AgentOrderProbeOnly, OrderSchema: model.AgentOrderSchemaV1,
		PlanHash: "sha256:plan-other", Steps: []byte(`[]`), IssuedAt: now(), ExpiresAt: now() + 1,
		CreatedBy: "tester", IdempotencyKey: "k1",
	})
	if err != nil {
		t.Fatalf("幂等重发: %v", err)
	}
	if created || b.ID != a.ID || b.PlanHash != a.PlanHash {
		t.Fatalf("幂等重发应返回既有单: created=%v id=%d/%d", created, a.ID, b.ID)
	}
}

func TestAgentOrderSelectionSingleOrder(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "a1-host")
	// 空队列
	if o, err := db.PendingAgentOrderForHost(hostID, now()); err != nil || o != nil {
		t.Fatalf("空队列应无单: %v %v", o, err)
	}
	o1 := mustAgentOrderIn(t, db, hostID, "k1")
	o2 := mustAgentOrderIn(t, db, hostID, "k2")
	got, err := db.PendingAgentOrderForHost(hostID, now())
	if err != nil || got.ID != o1.ID {
		t.Fatalf("应取最旧一张: got=%v err=%v", got, err)
	}
	// o1 交付后 → 下一张是 o2（一次至多 1 单）
	if err := db.MarkAgentOrderDelivered(o1.ID, 9, now()); err != nil {
		t.Fatalf("交付: %v", err)
	}
	if got, _ := db.PendingAgentOrderForHost(hostID, now()); got.ID != o2.ID {
		t.Fatalf("交付后应取下一张 o2: got=%v", got)
	}
	// 非 pending 再交付 → 拒
	if err := db.MarkAgentOrderDelivered(o1.ID, 9, now()); err == nil {
		t.Fatalf("已交付单重复交付应被拒")
	}
	// 在途单 = o1（最近交付）
	inflight, err := db.InFlightAgentOrderForHost(hostID)
	if err != nil || inflight.ID != o1.ID {
		t.Fatalf("在途单应为 o1: %v %v", inflight, err)
	}
	// 过期单不交付：造一张已过期 pending
	o3 := mustAgentOrderIn(t, db, hostID, "k3")
	if _, err := db.Exec(`UPDATE agent_orders SET expires_at=? WHERE id=?`, now()-1, o3.ID); err != nil {
		t.Fatal(err)
	}
	// 先把 o2 交付掉，队列只剩过期 o3
	if err := db.MarkAgentOrderDelivered(o2.ID, 9, now()); err != nil {
		t.Fatal(err)
	}
	if o, err := db.PendingAgentOrderForHost(hostID, now()); err != nil || o != nil {
		t.Fatalf("过期单不应交付: %v %v", o, err)
	}
	if n, _ := db.AgentOrderPendingCount(hostID, now()); n != 0 {
		t.Fatalf("过期单不计入 pending_orders: %d", n)
	}
}

func mustAgentForHost(t *testing.T, db *DB, hostID int64) int64 {
	t.Helper()
	ts := now()
	if _, err := db.Exec(`INSERT INTO agents(id,host_id,status,token_hash,machine_id,created_at,updated_at)
	  VALUES(?,?,?,?,?,?,?)`, hostID, hostID, "online", "h-"+fmt.Sprint(hostID), "mid-x", ts, ts); err != nil {
		t.Fatalf("夹具 agent: %v", err)
	}
	return hostID
}

func TestReceiptProjectionStateMachine(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "a1-host")
	agentID := mustAgentForHost(t, db, hostID)
	o := mustAgentOrderIn(t, db, hostID, "k1")
	if _, _, err := db.IssueExecTokenForOrder(hostID, o.ID, now(), model.AgentOrderLeaseMs); err != nil {
		t.Fatalf("发令牌: %v", err)
	}
	if err := db.MarkAgentOrderDelivered(o.ID, agentID, now()); err != nil {
		t.Fatal(err)
	}
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 5, SentAt: now(), TsRecv: now()}
	// FETCHED → running
	projs, _, err := db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o.OrderUID, State: model.ARStateFetched}})
	if err != nil || len(projs) != 1 || projs[0].StatusAfter != model.AOStatusRunning {
		t.Fatalf("FETCHED→running: %v %+v", err, projs)
	}
	// STAGED → running（原地，无回退）
	projs, _, err = db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o.OrderUID, State: model.ARStateStaged}})
	if err != nil || projs[0].StatusAfter != model.AOStatusRunning {
		t.Fatalf("STAGED→running: %v %+v", err, projs)
	}
	// LANDED → landed
	projs, _, _ = db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o.OrderUID, State: model.ARStateLanded}})
	if projs[0].StatusAfter != model.AOStatusLanded {
		t.Fatalf("LANDED→landed: %+v", projs[0])
	}
	// VERIFYING → verifying
	projs, _, _ = db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o.OrderUID, State: model.ARStateVerifying}})
	if projs[0].StatusAfter != model.AOStatusVerifying {
		t.Fatalf("VERIFYING→verifying: %+v", projs[0])
	}
	// DONE → done（终态，finished_at 落）
	projs, _, _ = db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o.OrderUID, State: model.ARStateDone}})
	if projs[0].StatusAfter != model.AOStatusDone {
		t.Fatalf("DONE→done: %+v", projs[0])
	}
	// 终态吸收：后续回执不改投影，回执仍落行
	projs, _, _ = db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o.OrderUID, State: model.ARStateFetched}})
	if projs[0].StatusAfter != model.AOStatusDone || projs[0].Unchanged != "absorbed" {
		t.Fatalf("终态应吸收: %+v", projs[0])
	}
	got, _ := db.AgentOrderByUID(o.OrderUID)
	if got.FinishedAt.Valid == false {
		t.Fatalf("终态应落 finished_at")
	}
}

func TestReceiptProjectionBranches(t *testing.T) {
	db := agentOrdersTestDB(t)
	cases := []struct {
		name    string
		states  []string
		want    string
		unchIdx int // 期望某条 unchanged 标记（-1=不验）
		why     string
	}{
		{"REJECTED→failed_precheck", []string{model.ARStateRejected}, model.AOStatusFailedPrecheck, -1, ""},
		{"ROLLED_BACK→rolled_back", []string{model.ARStateStaged, model.ARStateRolledBack}, model.AOStatusRolledBack, -1, ""},
		{"STUCK→stuck 不落 finished_at", []string{model.ARStateStuck}, model.AOStatusStuck, -1, ""},
		{"VERIFY_FAILED→verify_failed", []string{model.ARStateLanded, model.ARStateVerifying, model.ARStateVerifyFailed}, model.AOStatusVerifyFailed, -1, ""},
		{"plan_conflict 终态", []string{model.ARStatePlanConflict}, model.AOStatusPlanConflict, -1, ""},
		{"expired_not_executed→expired", []string{model.ARStateExpiredNotExec}, model.AOStatusExpired, -1, ""},
		{"interrupted 不改投影", []string{model.ARStateStaged, model.ARStateInterrupted}, model.AOStatusRunning, 1, "no_map"},
		{"倒退投影拒绝（landed 后 STAGED 不回 running）", []string{model.ARStateLanded, model.ARStateStaged}, model.AOStatusLanded, 1, "regressed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hostID := mustCreateHost(t, db, "a1-host-"+tc.name)
			agentID := mustAgentForHost(t, db, hostID)
			o := mustAgentOrderIn(t, db, hostID, "k-"+tc.name)
			meta := AgentUplinkMeta{AgentID: agentID, Seq: 1, SentAt: now(), TsRecv: now()}
			ins := make([]AgentReceiptIn, 0, len(tc.states))
			for _, s := range tc.states {
				ins = append(ins, AgentReceiptIn{OrderUID: o.OrderUID, State: s})
			}
			projs, _, err := db.RecordAgentOrderReceipts(agentID, hostID, meta, ins)
			if err != nil {
				t.Fatalf("回执: %v", err)
			}
			last := projs[len(projs)-1]
			if last.StatusAfter != tc.want {
				t.Fatalf("投影终态: want=%s got=%s (%+v)", tc.want, last.StatusAfter, projs)
			}
			if tc.unchIdx >= 0 && projs[tc.unchIdx].Unchanged != tc.why {
				t.Fatalf("unchanged 标记: want=%s got=%s (%+v)", tc.why, projs[tc.unchIdx].Unchanged, projs)
			}
			if tc.want == model.AOStatusStuck {
				got, _ := db.AgentOrderByUID(o.OrderUID)
				if got.FinishedAt.Valid {
					t.Fatalf("STUCK 挂起不应落 finished_at")
				}
			}
		})
	}
}

func TestReceiptFenceAndUnknownOrder(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "a1-host")
	otherHost := mustCreateHost(t, db, "other-host")
	agentID := mustAgentForHost(t, db, hostID)
	o := mustAgentOrderIn(t, db, otherHost, "ko")
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 1, SentAt: now(), TsRecv: now()}
	_, _, err := db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o.OrderUID, State: model.ARStateFetched}})
	if !errors.Is(err, ErrCrossHostOrder) {
		t.Fatalf("跨主机回执应拒绝: %v", err)
	}
	_, _, err = db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: "ao-99999", State: model.ARStateFetched}})
	if !errors.Is(err, ErrOrderNotFound) {
		t.Fatalf("未知订单应拒绝: %v", err)
	}
	_, _, err = db.AppendAgentOrderLogShard(agentID, hostID, o.OrderUID, 0, "x", nil, false)
	if !errors.Is(err, ErrCrossHostOrder) {
		t.Fatalf("跨主机日志应拒绝: %v", err)
	}
}

func TestAgentOrderLogShards(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "a1-host")
	agentID := mustAgentForHost(t, db, hostID)
	o := mustAgentOrderIn(t, db, hostID, "k1")
	ins, total, err := db.AppendAgentOrderLogShard(agentID, hostID, o.OrderUID, 0, "shard-0", nil, false)
	if err != nil || !ins || total != int64(len("shard-0")) {
		t.Fatalf("分片 0: %v ins=%v total=%d", err, ins, total)
	}
	// 同序号重送 → 幂等去重（不重复计费）
	ins, total, err = db.AppendAgentOrderLogShard(agentID, hostID, o.OrderUID, 0, "shard-0", nil, false)
	if err != nil || ins {
		t.Fatalf("重复分片应去重: %v ins=%v", err, ins)
	}
	if total != int64(len("shard-0")) {
		t.Fatalf("去重后总量不应翻倍: %d", total)
	}
	// 单分片超 64KB
	big := strings.Repeat("x", model.AgentOrderLogShardMaxBytes+1)
	if _, _, err := db.AppendAgentOrderLogShard(agentID, hostID, o.OrderUID, 1, big, nil, false); !errors.Is(err, ErrOrderLogShardTooLarge) {
		t.Fatalf("超 64KB 分片应拒: %v", err)
	}
	// 每单总量 5MB 上限：独立订单整数片核算——80 片×64KB=5MB 恰满可落，第 81 片拒（两闸逐条钉）
	oCap := mustAgentOrderIn(t, db, hostID, "k-cap")
	shard := strings.Repeat("y", model.AgentOrderLogShardMaxBytes)
	for i := int64(0); i < 80; i++ {
		if _, _, err := db.AppendAgentOrderLogShard(agentID, hostID, oCap.OrderUID, i, shard, nil, false); err != nil {
			t.Fatalf("分片 %d 应可落: %v", i, err)
		}
	}
	if _, _, err := db.AppendAgentOrderLogShard(agentID, hostID, oCap.OrderUID, 80, shard, nil, false); !errors.Is(err, ErrOrderLogCap) {
		t.Fatalf("超 5MB 应拒: %v", err)
	}
	shards, err := db.AgentOrderLogShardsList(oCap.OrderUID)
	if err != nil || len(shards) != 80 {
		t.Fatalf("分片清单: %v n=%d", err, len(shards))
	}
}

func TestExecTokenLeaseCycle(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "a1-host")
	agentID := mustAgentForHost(t, db, hostID)
	o1 := mustAgentOrderIn(t, db, hostID, "k1")
	o2 := mustAgentOrderIn(t, db, hostID, "k2")
	e1, tok1, err := db.IssueExecTokenForOrder(hostID, o1.ID, now(), model.AgentOrderLeaseMs)
	if err != nil || e1 != 1 || tok1 != fmt.Sprintf("tok-h%d-e1", hostID) {
		t.Fatalf("首枚令牌: e=%d tok=%s err=%v", e1, tok1, err)
	}
	// 同订单重发 → 复用同纪元（幂等，防崩溃窗口重复递增）
	e1b, tok1b, _ := db.IssueExecTokenForOrder(hostID, o1.ID, now(), model.AgentOrderLeaseMs)
	if e1b != e1 || tok1b != tok1 {
		t.Fatalf("同订单令牌应复用: %d/%s", e1b, tok1b)
	}
	// 回执即续租：expires_at 前移
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 1, SentAt: now(), TsRecv: now()}
	if _, _, err := db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o1.OrderUID, State: model.ARStateFetched}}); err != nil {
		t.Fatal(err)
	}
	var exp int64
	if err := db.QueryRow(`SELECT expires_at FROM exec_tokens WHERE host_id=? AND epoch=?`, hostID, e1).Scan(&exp); err != nil {
		t.Fatal(err)
	}
	if exp <= now() {
		t.Fatalf("进展回执应续租: exp=%d now=%d", exp, now())
	}
	// 终态回执 → 收还（status=released；簿记语义非吊销）
	if _, _, err := db.RecordAgentOrderReceipts(agentID, hostID, meta, []AgentReceiptIn{{OrderUID: o1.OrderUID, State: model.ARStateDone}}); err != nil {
		t.Fatal(err)
	}
	var st string
	if err := db.QueryRow(`SELECT status FROM exec_tokens WHERE host_id=? AND epoch=?`, hostID, e1).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != "released" {
		t.Fatalf("终态应收还令牌: %s", st)
	}
	// 收还不进吊销名单（吊销名单只收 status=revoked）
	ids, err := db.RevokedTokenIDsForHost(hostID)
	if err != nil || len(ids) != 0 {
		t.Fatalf("released 不应进吊销名单: %v %v", ids, err)
	}
	// 第二单交付 → 行内 epoch 单调 +1 永不复用（0001 预留 DDL：host_id 主键=每主机单行，
	// 重发放为原位覆写；旧纪元凭单调围栏自停）
	e2, _, err := db.IssueExecTokenForOrder(hostID, o2.ID, now(), model.AgentOrderLeaseMs)
	if err != nil || e2 != e1+1 {
		t.Fatalf("epoch 应单调递增: e1=%d e2=%d err=%v", e1, e2, err)
	}
	// 造 revoked 态 → 派生 id 进名单（吊销机制本体归 A-4 残余，此处只测名单投影）
	if _, err := db.Exec(`UPDATE exec_tokens SET status='revoked',revoked_at=? WHERE host_id=?`, now(), hostID); err != nil {
		t.Fatal(err)
	}
	ids, err = db.RevokedTokenIDsForHost(hostID)
	if err != nil || len(ids) != 1 || ids[0] != fmt.Sprintf("tok-h%d-e%d", hostID, e2) {
		t.Fatalf("吊销名单: %v %v", ids, err)
	}
}

func TestAgentOrderReceiptsList(t *testing.T) {
	db := agentOrdersTestDB(t)
	hostID := mustCreateHost(t, db, "a1-host")
	agentID := mustAgentForHost(t, db, hostID)
	o := mustAgentOrderIn(t, db, hostID, "k1")
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 7, SentAt: now(), TsRecv: now()}
	ins := []AgentReceiptIn{
		{OrderUID: o.OrderUID, State: model.ARStateFetched, StepID: "s1", Evidence: []byte(`{"landed_hash":"abc"}`)},
		{OrderUID: o.OrderUID, State: model.ARStateDone, ErrorClass: "none"},
	}
	if _, _, err := db.RecordAgentOrderReceipts(agentID, hostID, meta, ins); err != nil {
		t.Fatal(err)
	}
	rows, err := db.AgentOrderReceiptsList(o.OrderUID)
	if err != nil || len(rows) != 2 {
		t.Fatalf("回执清单: %v n=%d", err, len(rows))
	}
	if rows[0].State != model.ARStateFetched || rows[0].Seq.Int64 != 7 || len(rows[0].Evidence) == 0 {
		t.Fatalf("回执行字段: %+v", rows[0])
	}
}

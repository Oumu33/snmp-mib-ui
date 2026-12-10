// agent_test.go —— Agent 上报面数据访问单测（WP-05）。
// 钉死四件事：注册码一次性即焚与过期/未知三态、(agent_id,seq) 去重与单调推进、
// 快照落行 instance 匹配/不匹配皆如实（health_state 恒 NULL 禁自合成）、失联清扫翻转+事件。
package repo

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"mibui-fusion/backend/internal/model"
)

func regCodeHash(t *testing.T, code string) string {
	t.Helper()
	sum := sha256.Sum256([]byte(code)) // sha256 hex——与 api 层同口径（auth.go hashToken）
	return hex.EncodeToString(sum[:])
}

func mustCreateHost(t *testing.T, db *DB, name string) int64 {
	t.Helper()
	id, err := db.CreateHostWithAudit(HostWriteParams{Name: name, MgmtIP: "192.0.2.120", SSHPort: 22, AgentExpected: 1}, AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("create host: %v", err)
	}
	return id
}

func TestAgentRegistrationCodeLifecycle(t *testing.T) {
	db := openTestDB(t)
	hostID := mustCreateHost(t, db, "agent-lifecycle-host")
	ts := now()

	// 未知码
	if _, _, err := db.AgentRegister("no-such-hash", "tokhash", "mid-1", "v0.1", "boot-1", 0, 1, ts); !errors.Is(err, ErrRegCodeInvalid) {
		t.Fatalf("未知码应 ErrRegCodeInvalid, got %v", err)
	}

	// 发放 → 注册成功
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, "code-1"), "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue: %v", err)
	}
	agentID, gotHost, err := db.AgentRegister(regCodeHash(t, "code-1"), "tokhash", "mid-1", "v0.1", "boot-1", 0, 1, ts)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if gotHost != hostID || agentID <= 0 {
		t.Fatalf("register 返回 host=%d agent=%d", gotHost, agentID)
	}

	// 同码二用 → 即焚拒绝
	if _, _, err := db.AgentRegister(regCodeHash(t, "code-1"), "tokhash2", "mid-2", "v0.1", "boot-1", 0, 1, ts); !errors.Is(err, ErrRegCodeUsed) {
		t.Fatalf("二用应 ErrRegCodeUsed, got %v", err)
	}

	// 过期码 → 拒绝
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, "code-old"), "tester", -1000); err != nil {
		t.Fatalf("issue expired: %v", err)
	}
	if _, _, err := db.AgentRegister(regCodeHash(t, "code-old"), "tokhash3", "mid-3", "v0.1", "boot-1", 0, 1, ts+1); !errors.Is(err, ErrRegCodeExpired) {
		t.Fatalf("过期应 ErrRegCodeExpired, got %v", err)
	}

	// registered 事件在账
	var kind string
	if err := db.QueryRow(`SELECT kind FROM agent_events WHERE agent_id=? AND kind='agent_registered'`, agentID).Scan(&kind); err != nil {
		t.Fatalf("registered 事件缺失: %v", err)
	}
}

func TestAgentSeqDedupAndRecover(t *testing.T) {
	db := openTestDB(t)
	hostID := mustCreateHost(t, db, "agent-seq-host")
	ts := now()
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, "code-seq"), "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue: %v", err)
	}
	agentID, _, err := db.AgentRegister(regCodeHash(t, "code-seq"), "tokhash", "mid-seq", "v0.1", "boot-seq", 0, 1, ts)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 5, SentAt: ts, BootID: "boot-seq", MachineID: "mid-seq", TsRecv: ts + 100}

	// 首报 seq=5 收下；同 seq 与回退序号去重
	if dedup, acked, err := db.AgentHeartbeat(meta, AgentSelfStats{}); err != nil || dedup || acked != 5 {
		t.Fatalf("首报应收下 acked=5, got dedup=%v acked=%d err=%v", dedup, acked, err)
	}
	if dedup, acked, err := db.AgentHeartbeat(meta, AgentSelfStats{}); err != nil || !dedup || acked != 5 {
		t.Fatalf("重放同 seq 应去重, got dedup=%v acked=%d err=%v", dedup, acked, err)
	}
	old := meta
	old.Seq = 4
	if dedup, _, err := db.AgentHeartbeat(old, AgentSelfStats{}); err != nil || !dedup {
		t.Fatalf("回退 seq 应去重, got dedup=%v err=%v", dedup, err)
	}

	// 失联翻转 → 心跳恢复 → agent_recovered 事件（清扫 cutoff=now-90s，须晚于该行 last_seen 才翻转）
	if n, err := db.AgentSweepOffline(ts+200_000-model.AgentOfflineAfterMs, ts+200_000); err != nil || n != 1 {
		t.Fatalf("清扫应翻转 1 行, got n=%d err=%v", n, err)
	}
	rec := meta
	rec.Seq = 6
	rec.TsRecv = ts + 200_100
	if dedup, acked, err := db.AgentHeartbeat(rec, AgentSelfStats{}); err != nil || dedup || acked != 6 {
		t.Fatalf("恢复心跳应收下, got dedup=%v acked=%d err=%v", dedup, acked, err)
	}
	var kind string
	if err := db.QueryRow(`SELECT kind FROM agent_events WHERE agent_id=? AND kind='agent_recovered'`, agentID).Scan(&kind); err != nil {
		t.Fatalf("agent_recovered 事件缺失: %v", err)
	}

	// seq 计数回退接受窗：长时间断连后低序号恢复（>10min）按重置收下并落 seq_reset
	stale := meta
	stale.Seq = 2
	stale.SentAt = ts + 200_100 + seqResetAfterMs + 1_000
	stale.TsRecv = stale.SentAt + 50
	dedup, acked, err := db.AgentHeartbeat(stale, AgentSelfStats{})
	if err != nil || dedup || acked != 2 {
		t.Fatalf("计数重置应收下, got dedup=%v acked=%d err=%v", dedup, acked, err)
	}
	if err := db.QueryRow(`SELECT kind FROM agent_events WHERE agent_id=? AND kind='seq_reset'`, agentID).Scan(&kind); err != nil {
		t.Fatalf("seq_reset 事件缺失: %v", err)
	}
}

func TestAgentReportsBooking(t *testing.T) {
	db := openTestDB(t)
	hostID := mustCreateHost(t, db, "agent-report-host")
	ts := now()
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, "code-rep"), "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue: %v", err)
	}
	agentID, _, err := db.AgentRegister(regCodeHash(t, "code-rep"), "tokhash", "mid-rep", "v0.1", "boot-rep", 0, 1, ts)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	// 受管实例一行（unit_name 与 Agent 侧键一致）——组件注册表行与 endpoints_test 同口径补种
	var compID int64
	err = db.QueryRow(`SELECT id FROM components WHERE key='victoria-metrics'`).Scan(&compID)
	if err != nil {
		res3, ierr := db.Exec(`INSERT INTO components(key,name,display_name,role,origin,optional,tier,category,health_probe,ports,effect_mode,created_at)
		    VALUES('victoria-metrics','victoria-metrics','VictoriaMetrics','tsdb','seed',0,'core','storage',
		    '{"type":"http_endpoint","port":"8428"}','[{"port":8428,"protocol":"http","exposure":"host"}]','restart',?)`, now())
		if ierr != nil {
			t.Fatalf("seed component: %v", ierr)
		}
		compID, _ = res3.LastInsertId()
	}
	res, err := db.Exec(`INSERT INTO component_instances(component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
	    VALUES(?,?,?,?,?,?,?,?)`, compID, hostID, "mibui-victoria-metrics", model.DataModePull, "mibui-victoria-metrics.service", model.InstanceRunning, ts, ts)
	if err != nil {
		t.Fatalf("seed instance: %v", err)
	}
	instID, _ := res.LastInsertId()

	pid := int64(4242)
	cpu := 1.25
	mem := int64(3 << 20)
	rc := int64(0)
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 7, SentAt: ts, BootID: "boot-rep", MachineID: "mid-rep", TsRecv: ts + 100}
	insts := []AgentObsIn{
		{InstanceKey: "mibui-victoria-metrics.service", ProcessState: model.ProcStateRunning,
			PortState: model.PortStateListening, PID: &pid, CPUPct: &cpu, MemBytes: &mem, RestartCount: &rc},
		{InstanceKey: "mibui-not-on-platform.service", ProcessState: model.ProcStateRunning, PortState: model.PortStateUnknown},
	}
	if dedup, acked, err := db.AgentRecordReports(meta, insts); err != nil || dedup || acked != 7 {
		t.Fatalf("快照应收下, got dedup=%v acked=%d err=%v", dedup, acked, err)
	}
	// 匹配行：instance_id 命中、health_state 恒 NULL（禁自合成）
	var (
		matchInst *int64
		health    *string
		key       string
	)
	if err := db.QueryRow(`SELECT instance_id,health_state,instance_key FROM component_status_observations WHERE host_id=? AND source='agent_local' ORDER BY id LIMIT 1`, hostID).Scan(&matchInst, &health, &key); err != nil {
		t.Fatalf("query obs: %v", err)
	}
	if matchInst == nil || *matchInst != instID {
		t.Fatalf("unit_name 匹配失败: got %v want %d", matchInst, instID)
	}
	if health != nil {
		t.Fatalf("agent_local health_state 必须为 NULL（禁自合成）, got %v", *health)
	}
	// 未匹配行：instance_id NULL 但 instance_key 如实在账（不许丢弃真实观测）
	var nullInstCount int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM component_status_observations WHERE host_id=? AND source='agent_local' AND instance_id IS NULL AND instance_key='mibui-not-on-platform.service'`, hostID).Scan(&nullInstCount); err != nil || nullInstCount != 1 {
		t.Fatalf("未匹配观测应如实落行, got n=%d err=%v", nullInstCount, err)
	}
	// 重放同 seq 去重：不重复落行
	if dedup, _, err := db.AgentRecordReports(meta, insts); err != nil || !dedup {
		t.Fatalf("重放快照应去重, got dedup=%v err=%v", dedup, err)
	}
	var n int64
	if err := db.QueryRow(`SELECT COUNT(*) FROM component_status_observations WHERE host_id=? AND source='agent_local'`, hostID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("去重后应仍 2 行, got %d err=%v", n, err)
	}
}

func TestAgentEventsIdempotentAndSweep(t *testing.T) {
	db := openTestDB(t)
	hostID := mustCreateHost(t, db, "agent-event-host")
	ts := now()
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, "code-ev"), "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue: %v", err)
	}
	agentID, _, err := db.AgentRegister(regCodeHash(t, "code-ev"), "tokhash", "mid-ev", "v0.1", "boot-ev", 0, 1, ts)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 8, SentAt: ts, BootID: "boot-ev", MachineID: "mid-ev", TsRecv: ts + 100}
	evs := []AgentEventIn{{EventUID: "uid-1", Kind: model.AgentEventProcStop, InstanceKey: "mibui-vmagent.service",
		Detail: map[string]any{"pid": 1}, TSAgent: &ts}}
	if dedup, inserted, acked, err := db.AgentRecordEvents(meta, evs); err != nil || dedup || inserted != 1 || acked != 8 {
		t.Fatalf("事件应收 1, got dedup=%v inserted=%d acked=%d err=%v", dedup, inserted, acked, err)
	}
	// 同 uid 重传（新 seq——断线补报口径）：不重计
	meta2 := meta
	meta2.Seq = 9
	meta2.TsRecv = ts + 200
	if _, inserted, _, err := db.AgentRecordEvents(meta2, evs); err != nil || inserted != 0 {
		t.Fatalf("同 uid 重传不重计, got inserted=%d err=%v", inserted, err)
	}
	// 清扫只翻 online 且陈旧行；新建（刚见过）不动
	if n, err := db.AgentSweepOffline(ts+100-model.AgentOfflineAfterMs-1, ts+200); err != nil || n != 0 {
		t.Fatalf("新鲜 agent 不应翻转, got n=%d err=%v", n, err)
	}
	if _, err := db.Exec(`UPDATE agents SET last_seen_at=? WHERE id=?`, ts-100_000, agentID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	if n, err := db.AgentSweepOffline(ts-model.AgentOfflineAfterMs, ts); err != nil || n != 1 {
		t.Fatalf("陈旧 agent 应翻转, got n=%d err=%v", n, err)
	}
	var st string
	if err := db.QueryRow(`SELECT status FROM agents WHERE id=?`, agentID).Scan(&st); err != nil || st != model.AgentOffline {
		t.Fatalf("清扫后应 offline, got %s err=%v", st, err)
	}
	var kind string
	if err := db.QueryRow(`SELECT kind FROM agent_events WHERE agent_id=? AND kind='agent_lost'`, agentID).Scan(&kind); err != nil {
		t.Fatalf("agent_lost 事件缺失: %v", err)
	}
	// want_full_report 依据位
	if last, err := db.LastAgentLocalObservationAt(hostID); err != nil || last != 0 {
		t.Fatalf("从未上报应 0, got %d err=%v", last, err)
	}
}

func TestAgentForHostLatePresentation(t *testing.T) {
	db := openTestDB(t)
	hostID := mustCreateHost(t, db, "agent-late-host")
	ts := now()
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, "code-late"), "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue: %v", err)
	}
	agentID, _, err := db.AgentRegister(regCodeHash(t, "code-late"), "tokhash", "mid-late", "v0.1", "boot-late", 0, 1, ts)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	// 迟到窗（30s–90s）：呈现 late（徽标变黄、仅注记）
	if _, err := db.Exec(`UPDATE agents SET last_seen_at=? WHERE id=?`, time.Now().UTC().UnixMilli()-45_000, agentID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	st, err := db.AgentForHost(hostID)
	if err != nil {
		t.Fatalf("AgentForHost: %v", err)
	}
	if st.Status != "late" {
		t.Fatalf("迟到窗应呈现 late, got %s", st.Status)
	}
	// 超三周期：呈现 offline（清扫未及的呈现兜底）
	if _, err := db.Exec(`UPDATE agents SET last_seen_at=? WHERE id=?`, time.Now().UTC().UnixMilli()-120_000, agentID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
	st, err = db.AgentForHost(hostID)
	if err != nil {
		t.Fatalf("AgentForHost: %v", err)
	}
	if st.Status != model.AgentOffline {
		t.Fatalf("超三周期应呈现 offline, got %s", st.Status)
	}
}

func TestAgentRecoveryViaAnyUplink(t *testing.T) {
	db := openTestDB(t)
	hostID := mustCreateHost(t, db, "agent-recover-host")
	ts := now()
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, "code-rc"), "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue: %v", err)
	}
	agentID, _, err := db.AgentRegister(regCodeHash(t, "code-rc"), "tokhash", "mid-rc", "v0.1", "boot-rc", 0, 1, ts)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	// 失联翻转
	if _, err := db.Exec(`UPDATE agents SET last_seen_at=?,status='offline' WHERE id=?`, ts-100_000, agentID); err != nil {
		t.Fatalf("force offline: %v", err)
	}
	// 快照通道恢复：status online + recovered 事件（via=reports）
	meta := AgentUplinkMeta{AgentID: agentID, Seq: 3, SentAt: ts, BootID: "boot-rc", MachineID: "mid-rc", TsRecv: ts + 1000}
	if dedup, _, err := db.AgentRecordReports(meta, []AgentObsIn{{InstanceKey: "x.service", ProcessState: model.ProcStateRunning, PortState: model.PortStateUnknown}}); err != nil || dedup {
		t.Fatalf("快照恢复: dedup=%v err=%v", dedup, err)
	}
	var st, kind, via string
	if err := db.QueryRow(`SELECT status FROM agents WHERE id=?`, agentID).Scan(&st); err != nil || st != model.AgentOnline {
		t.Fatalf("快照后应 online, got %s err=%v", st, err)
	}
	if err := db.QueryRow(`SELECT kind,JSON_EXTRACT(detail,'$.via') FROM agent_events WHERE agent_id=? AND kind='agent_recovered'`, agentID).Scan(&kind, &via); err != nil || via != "reports" {
		t.Fatalf("recovered(via=reports) 事件缺失: %v via=%s", err, via)
	}
	// 事件通道恢复（再翻转一次）
	if _, err := db.Exec(`UPDATE agents SET status='offline' WHERE id=?`, agentID); err != nil {
		t.Fatalf("force offline: %v", err)
	}
	meta2 := meta
	meta2.Seq = 4
	meta2.TsRecv = ts + 2000
	if _, _, _, err := db.AgentRecordEvents(meta2, []AgentEventIn{{EventUID: "uid-rc", Kind: model.AgentEventProcStart, InstanceKey: "x.service"}}); err != nil {
		t.Fatalf("事件恢复: %v", err)
	}
	if err := db.QueryRow(`SELECT status FROM agents WHERE id=?`, agentID).Scan(&st); err != nil || st != model.AgentOnline {
		t.Fatalf("事件后应 online, got %s", st)
	}
	if err := db.QueryRow(`SELECT JSON_EXTRACT(detail,'$.via') FROM agent_events WHERE agent_id=? AND kind='agent_recovered' AND JSON_EXTRACT(detail,'$.via')='events'`, agentID).Scan(&via); err != nil {
		t.Fatalf("recovered(via=events) 事件缺失: %v", err)
	}
}

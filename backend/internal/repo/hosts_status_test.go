// hosts_status_test.go —— hosts.status/last_probe_at 心跳派生单测。
// 钉住定版口径三条硬条件：
//
//	硬条件一：主机 status 与 agent 在线态永不矛盾（repo 层钉 SQL 筛选与 Go 派生同一判定；
//	          API 层直驱 handler 钉列表/详情同刻一致，见 internal/api/hosts_status_test.go）。
//	硬条件二：心跳超阈值自动转离线态（读时派生按年龄现算，不依赖清扫作业落库）。
//	硬条件三：无 agent / 在册从未心跳 → unknown（状态未知不许涂绿）。
package repo

import (
	"fmt"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// mustRegisterAgent 签发注册码 + agent 注册（注册即心跳：last_seen_at=注册时刻，agents.status='online'）。
func mustRegisterAgent(t *testing.T, db *DB, hostID int64, tag string) int64 {
	t.Helper()
	code := "code-" + tag
	if _, err := db.IssueAgentRegistrationCode(hostID, regCodeHash(t, code), "tester", model.AgentRegCodeTTL); err != nil {
		t.Fatalf("issue reg code: %v", err)
	}
	agentID, _, err := db.AgentRegister(regCodeHash(t, code), "tokhash-"+tag, "mid-"+tag, "v0.1", "boot-"+tag, 0, 1, now())
	if err != nil {
		t.Fatalf("agent register: %v", err)
	}
	return agentID
}

// backdateAgent 把 agent 心跳回拨 ageMs（构造阈值内/超阈值/失联翻转各形态）。
func backdateAgent(t *testing.T, db *DB, agentID, ageMs int64) {
	t.Helper()
	if _, err := db.Exec(`UPDATE agents SET last_seen_at=? WHERE id=?`, now()-ageMs, agentID); err != nil {
		t.Fatalf("backdate: %v", err)
	}
}

// TestHostStatusFromAgentMapping 派生映射钉死：online/late→reachable；offline→unreachable；
// not_installed/nil agent/在册未心跳（LastSeenAt 空）→ unknown。
func TestHostStatusFromAgentMapping(t *testing.T) {
	seen := int64(1700000000000)
	cases := []struct {
		name  string
		agent *model.AgentState
		want  string
	}{
		{"nil agent→unknown", nil, model.HostUnknown},
		{"not_installed→unknown", &model.AgentState{Status: model.AgentNotInstalled}, model.HostUnknown},
		{"在册未心跳（LastSeenAt 空）→unknown", &model.AgentState{Status: model.AgentOnline}, model.HostUnknown},
		{"online→reachable", &model.AgentState{Status: model.AgentOnline, LastSeenAt: &seen}, model.HostReachable},
		{"late（30–90s 窗口仍在阈值内）→reachable", &model.AgentState{Status: model.AgentLate, LastSeenAt: &seen}, model.HostReachable},
		{"offline→unreachable", &model.AgentState{Status: model.AgentOffline, LastSeenAt: &seen}, model.HostUnreachable},
		{"未登记状态→unknown", &model.AgentState{Status: "else", LastSeenAt: &seen}, model.HostUnknown},
	}
	for _, c := range cases {
		if got := HostStatusFromAgent(c.agent); got != c.want {
			t.Errorf("%s: got %s want %s", c.name, got, c.want)
		}
	}
}

// seedHostStatusFixture 六种主机形态（每种一行，id 递增）：
//
//	1 无 agent；2 online+心跳新鲜；3 online+心跳超阈（呈现兜底）；4 在册从未心跳（last_seen NULL）；
//	5 offline（清扫落字）+心跳新鲜（权威翻转位优先）；6 offline+心跳超阈。
func seedHostStatusFixture(t *testing.T, db *DB) {
	t.Helper()
	for i := 1; i <= 6; i++ {
		if _, err := db.Exec(`INSERT INTO hosts(id,name,status,agent_expected,created_at,updated_at)
			  VALUES(?, ?, 'unknown', 1, ?, ?)`, i, fmt.Sprintf("hs-%d", i), now(), now()); err != nil {
			t.Fatalf("seed host %d: %v", i, err)
		}
	}
	ins := `INSERT INTO agents(host_id,agent_version,token_hash,status,last_seen_at,registered_at,created_at,updated_at)
	    VALUES(?, 'v0.1', 'th', ?, ?, ?, ?, ?)`
	ts := now()
	fresh, stale := ts-30_000, ts-120_000
	rows := []struct {
		host int64
		st   string
		ls   any
	}{{2, model.AgentOnline, fresh}, {3, model.AgentOnline, stale},
		{4, model.AgentOnline, nil}, {5, model.AgentOffline, fresh},
		{6, model.AgentOffline, stale}}
	for _, r := range rows {
		if _, err := db.Exec(ins, r.host, r.st, r.ls, ts, ts, ts); err != nil {
			t.Fatalf("seed agent host=%d: %v", r.host, err)
		}
	}
}

// TestHostStatusFilterDerived 硬条件一（repo 面）：ListHostsFiltered 的 status 筛选与 Go 派生
// 同一判定——reachable/unreachable/unknown 三段互斥完备，且逐台与 HostStatusFromAgent(AgentForHost) 一致。
func TestHostStatusFilterDerived(t *testing.T) {
	db := openTestDB(t)
	seedHostStatusFixture(t, db)
	want := map[string][]int64{
		model.HostReachable:   {2},
		model.HostUnreachable: {3, 5, 6},
		model.HostUnknown:     {1, 4},
	}
	for st, ids := range want {
		got, _, err := db.ListHostsFiltered(repoHostFilterOf(st), 1, 50)
		if err != nil {
			t.Fatalf("filter %s: %v", st, err)
		}
		var gotIDs []int64
		for _, h := range got {
			gotIDs = append(gotIDs, h.ID)
		}
		if !equalIDs(gotIDs, ids) {
			t.Errorf("status=%s: got %v want %v", st, gotIDs, ids)
		}
	}
	// 越界词表拒绝（与 agent_status 筛选同款报错风格）
	if _, _, err := db.ListHostsFiltered(repoHostFilterOf("bogus"), 1, 50); err == nil {
		t.Fatal("status 越界值应报错，不应静默全量")
	}
}

// TestHostStatusFilterMatchesGoDerivation 硬条件一补钉：每台主机的 SQL 筛选归属必须等于
// HostStatusFromAgent(AgentForHost(...)) 的 Go 派生值——两处判定同源不许漂移。
func TestHostStatusFilterMatchesGoDerivation(t *testing.T) {
	db := openTestDB(t)
	seedHostStatusFixture(t, db)
	hosts, _, err := db.ListHostsFiltered(HostFilter{}, 1, 50)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(hosts) != 6 {
		t.Fatalf("夹具应 6 台, got %d", len(hosts))
	}
	for i := range hosts {
		agent, err := db.AgentForHost(hosts[i].ID)
		if err != nil {
			t.Fatalf("AgentForHost %d: %v", hosts[i].ID, err)
		}
		want := HostStatusFromAgent(agent)
		for _, st := range []string{model.HostReachable, model.HostUnreachable, model.HostUnknown} {
			got, _, ferr := db.ListHostsFiltered(HostFilter{Status: st}, 1, 50)
			if ferr != nil {
				t.Fatalf("filter %s: %v", st, ferr)
			}
			in := false
			for j := range got {
				if got[j].ID == hosts[i].ID {
					in = true
				}
			}
			if in != (st == want) {
				t.Errorf("host %d: SQL 筛选归属(status=%s=%v)与 Go 派生(%s)矛盾", hosts[i].ID, st, in, want)
			}
		}
	}
}

func repoHostFilterOf(st string) HostFilter { return HostFilter{Status: st} }

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

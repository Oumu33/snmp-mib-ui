package repo

import (
	"encoding/json"
	"errors"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// F-race 同实例在途互斥：install 在途（含自动补齐依赖格）时，同格
// uninstall/install 建单必须被拒（校验线实证：promtail install 客户端
// 超时后服务端续跑、loki 退役单先行落账 succeeded，loki 随后被在途单
// 拉起成孤儿）。终态后放行；不同格不拦；dry_run 不参与；同计划重提
// 走幂等回放不算冲突。
func TestCreateOrderInflightMutex(t *testing.T) {
	db := clusterTestDB(t)
	plan := func(execMode string, hosts []int64, keys []string) json.RawMessage {
		b, _ := json.Marshal(model.OrderTargetPlan{
			OrderType: model.OrderTypeInstall, ExecMode: execMode,
			HostIDs: hosts, ComponentKeys: keys, ResolvedKeys: keys,
		})
		return b
	}
	mk := func(typ, hash string, targets json.RawMessage) (int64, bool, error) {
		return db.CreateOrder(CreateOrderParams{
			OrderType: typ, PlanHash: hash, Targets: targets,
			Steps: []byte(`{}`), Actor: AuditActor{Name: "tester"},
		})
	}

	// ① promtail install 在途（ResolvedKeys 含自动补齐的 loki）
	id1, _, err := mk(model.OrderTypeInstall, "race-h1",
		plan(model.ExecModeExec, []int64{3}, []string{"promtail", "loki"}))
	if err != nil {
		t.Fatalf("首单建单: %v", err)
	}

	// ② 同格 uninstall（loki@3）→ 互斥拒绝、且指认在途单
	_, _, err = mk(model.OrderTypeUninstall, "race-h2",
		plan(model.ExecModeExec, []int64{3}, []string{"loki"}))
	var conflict *OrderInflightConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("同格 uninstall 应被在途互斥拒绝，实得 err=%v", err)
	}
	if conflict.OrderID != id1 || conflict.ComponentKey != "loki" || conflict.HostID != 3 {
		t.Fatalf("互斥错误应指认在途单 #%d 的 loki@3，实得 %+v", id1, conflict)
	}

	// ③ 不同格 install（telegraf@3）→ 放行
	if _, _, err := mk(model.OrderTypeInstall, "race-h3",
		plan(model.ExecModeExec, []int64{3}, []string{"telegraf"})); err != nil {
		t.Fatalf("不同格建单不应被拦: %v", err)
	}

	// ④ 同计划重提 → 幂等回放（不算冲突）
	rid, replay, err := mk(model.OrderTypeInstall, "race-h1",
		plan(model.ExecModeExec, []int64{3}, []string{"promtail", "loki"}))
	if err != nil || !replay || rid != id1 {
		t.Fatalf("同计划重提应回放 #%d，实得 id=%d replay=%v err=%v", id1, rid, replay, err)
	}

	// ⑤ dry_run 单不参与互斥（既不被拦、也不拦人）
	if _, _, err := mk(model.OrderTypeUninstall, "race-h4",
		plan(model.ExecModeDryRun, []int64{3}, []string{"loki"})); err != nil {
		t.Fatalf("dry_run 建单不应被在途 execute 单拦: %v", err)
	}

	// ⑤b 整群回滚成员退役单豁免（组流程协调拆除）：与在途 install 同格也放行
	gp := model.OrderTargetPlan{OrderType: model.OrderTypeUninstall, ExecMode: model.ExecModeExec,
		ComponentKeys: []string{"loki"}, ResolvedKeys: []string{"loki"}, HostIDs: []int64{3}, ClusterGroupID: 42}
	gb, _ := json.Marshal(gp)
	gid, _, err := db.CreateOrder(CreateOrderParams{OrderType: model.OrderTypeUninstall,
		PlanHash: "race-h4b", Targets: gb, Actor: AuditActor{Name: "t"}})
	if err != nil {
		t.Fatalf("整群回滚成员退役应豁免互斥: %v", err)
	}
	// 组退役单自身在途时仍占格（独立单照样被它拦）——置终态放行后续断言
	if _, err := db.Exec(`UPDATE deploy_orders SET status='succeeded' WHERE id=?`, gid); err != nil {
		t.Fatalf("组退役单置终态: %v", err)
	}

	// ⑥ 首单终结后，同格 uninstall 放行
	if _, err := db.Exec(`UPDATE deploy_orders SET status='succeeded' WHERE id=?`, id1); err != nil {
		t.Fatalf("首单置终态: %v", err)
	}
	if _, _, err := mk(model.OrderTypeUninstall, "race-h5",
		plan(model.ExecModeExec, []int64{3}, []string{"loki"})); err != nil {
		t.Fatalf("在途单终结后同格建单应放行: %v", err)
	}
}

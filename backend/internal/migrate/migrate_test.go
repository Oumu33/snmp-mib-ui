package migrate

import (
	"database/sql"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

// 回归：V-A 集成期 0018 顺号改名后，先行库可能已把旧 0018 记为已应用、而
// deploy_plan_templates 实际未建——此形态下升级跑到 0019 的 ALTER 曾直接失败。
// 解法在 0019 内的幂等补建护栏；本测试钉死该形态必须能完整升到最新版本，
// 且终态表结构含 cluster_spec 列与 cluster_deploy_groups 表。
func TestRunHealsMissingDeployPlanTemplates(t *testing.T) {
	dir := filepath.Join("..", "..", "migrations")
	dsn := filepath.Join(t.TempDir(), "stuck.db")
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// 第一遍：全量迁移到最新（健康路径）。
	if _, err := Run(db, dir); err != nil {
		t.Fatalf("首遍全量迁移失败: %v", err)
	}
	// 伪造先行库形态：回到 v18 已应用、基表缺失（删表＋回退 19/20 应用记录）。
	if _, err := db.Exec(`DROP TABLE deploy_plan_templates`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM schema_migrations WHERE version >= 19`); err != nil {
		t.Fatal(err)
	}
	// v18 形态还原：0023 给 credentials 加的 ssh_user 列在 v18 库上不存在，一并摘除
	// （0019 的 cluster_spec 随基表 DROP 已还原；其余 ≥19 迁移均为 IF NOT EXISTS 建表，幂等）。
	if _, err := db.Exec(`ALTER TABLE credentials DROP COLUMN ssh_user`); err != nil {
		t.Fatal(err)
	}
	// 同理还原 0026 给 config_targets 加的三列（v18 库上不存在；0026 为 ALTER ADD COLUMN，非幂等建表）。
	for _, col := range []string{"retired_at", "retired_reason", "retired_order_id"} {
		if _, err := db.Exec(`ALTER TABLE config_targets DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	// 同理还原 0027 给 component_links 加的两列（0024 的表在 v18 库上整表不存在，
	// 此处只为与首遍全量后的形态对齐——先行库真形态下 0024 建表时自带不了这两列，
	// 0027 的 ALTER 才是唯一来源）。
	for _, col := range []string{"target_kind", "target_datasource_id"} {
		if _, err := db.Exec(`ALTER TABLE component_links DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	// 同理还原 0029 给 cluster_deploy_groups 加的 auth_credential_id 列
	// （0019 建表时不带此列，0029 的 ALTER 才是唯一来源，非幂等须先摘除）。
	if _, err := db.Exec(`ALTER TABLE cluster_deploy_groups DROP COLUMN auth_credential_id`); err != nil {
		t.Fatal(err)
	}
	// 同理还原 0030 给 devices 加的三列（ZV392 包件三 gNMI 订阅档案；ALTER ADD COLUMN 非幂等，
	// 先行库形态对齐须先摘除再自愈——与 0026/0027/0029 同例）。
	for _, col := range []string{"gnmi_address", "gnmi_encoding", "gnmi_subscriptions"} {
		if _, err := db.Exec(`ALTER TABLE devices DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	// 同理还原 0033–0036 给 cluster_deploy_groups/component_links 加的列
	// （/// 期陆续新增的 ALTER，均非幂等；本测试的还原
	// 清单曾漏收这批列，第二遍跑到 0033 即撞 duplicate column—— 补齐）。
	if _, err := db.Exec(`ALTER TABLE component_links DROP COLUMN credential_id`); err != nil {
		t.Fatal(err)
	}
	for _, col := range []string{"auth_read_credential_id", "auto_verdict_key", "auto_verdict_at",
		"auto_verdict_error", "rollback_order_ids", "isolation_base", "upgrade_state"} {
		if _, err := db.Exec(`ALTER TABLE cluster_deploy_groups DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	// 同理还原 0037 给 devices 加的两列（ 设计下线登记；ALTER 非幂等，同例摘除）。
	for _, col := range []string{"offline_by_design", "offline_cycle_sec"} {
		if _, err := db.Exec(`ALTER TABLE devices DROP COLUMN ` + col); err != nil {
			t.Fatal(err)
		}
	}
	// 第二遍：必须自愈跑完。
	applied, err := Run(db, dir)
	if err != nil {
		t.Fatalf("先行库形态升级失败（0019 护栏失效）: %v", err)
	}
	if len(applied) == 0 {
		t.Fatal("第二遍未应用任何迁移")
	}
	var colCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('deploy_plan_templates') WHERE name='cluster_spec'`).Scan(&colCount); err != nil {
		t.Fatal(err)
	}
	if colCount != 1 {
		t.Fatal("deploy_plan_templates 缺 cluster_spec 列")
	}
	var grpCount int
	if err := db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='cluster_deploy_groups'`).Scan(&grpCount); err != nil {
		t.Fatal(err)
	}
	if grpCount != 1 {
		t.Fatal("cluster_deploy_groups 未建")
	}
	// 第三遍：幂等无新应用。
	again, err := Run(db, dir)
	if err != nil {
		t.Fatalf("第三遍迁移失败: %v", err)
	}
	if len(again) != 0 {
		t.Fatalf("第三遍应无新迁移，实得 %v", again)
	}
}

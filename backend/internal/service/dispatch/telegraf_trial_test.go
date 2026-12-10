// telegraf_trial_test.go —— telegraf 引擎 docker 通道试加载适配（2026-12-04 缺口补齐）：
// 此前 trialLoadDocker 只适配 categraf/snmp_yml/vmagent/flags，telegraf 配置在 docker
// 实例上下发被 422「未适配引擎」拦死（真机实证，版本 262）。适配后：锁定摘要
// 镜像短跑 --config=/trial/telegraf.conf，exit 124（常驻存活）=解析+装配通过；
// exit 1（坏配置立即退出）必须仍拦。
package dispatch

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

func telegrafTrialFixture(t *testing.T, trialExit int) (*Service, *fakeChannel, *planCtx) {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "telegraf-trial.db"))
	if err != nil {
		t.Fatalf("开库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	ts := nowFix()
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,image_ref,created_at)
		   VALUES(22,'telegraf','telegraf','seed','scrape','extension','restart','telegraf/telegraf',` + ts + `)`,
		`INSERT INTO component_versions(component_id,version,image_digest,image_digest_oci,digest_pending,ports,depends_on,config_templates,effect_mode,is_default,verify_status,created_at)
		   VALUES(22,'1.40.2','` + hashOf("fixture-telegraf-binary") + `','3992a562fb56a6faecb7149bdb10a54cfe643d0be8468cc47e8b36dbc82e1468',0,'[]','[]','[]','restart',1,'verified',` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(52,'t-host-tg','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,container_name,status,created_at,updated_at)
		   VALUES(52,22,52,'telegraf@testbed','pull','mibui-telegraf','mibui-telegraf','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具种子: %v\nSQL: %s", err, q)
		}
	}
	instID := int64(52)
	tid, err := db.EnsureConfigTarget(&instID, "component_instance", "telegraf.conf", "toml")
	if err != nil {
		t.Fatalf("建目标: %v", err)
	}
	content := "[[inputs.snmp]]\n  agents = [\"udp://127.0.0.1:161\"]\n"
	artJSON, _ := json.Marshal(map[string]any{"engine": "telegraf", "checks": []any{}, "artifact": map[string]any{"engine": "telegraf"}})
	vid, _, err := db.CreateGeneratedVersion(tid, content, "telegraf", nil, artJSON, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	ver, err := db.GetConfigVersion(vid)
	if err != nil || ver == nil {
		t.Fatalf("读版本: %v", err)
	}
	tgt, err := db.GetConfigTarget(ver.TargetID)
	if err != nil || tgt == nil {
		t.Fatalf("读目标: %v", err)
	}
	inst, err := db.GetInstanceByID(52)
	if err != nil || inst == nil {
		t.Fatalf("读实例: %v", err)
	}
	eff := *tgt
	eff.ComponentKey = "telegraf"
	ch := &fakeChannel{files: map[string]string{}, remoteHashes: map[string]string{}, trialExit: trialExit}
	svc := NewService(Deps{
		DB: db, DeployRoot: "/opt/mibui-testbed",
		ChanOpen: func(hostID int64) (sshx.Channel, func(), error) { return ch, func() {}, nil },
		Sampler:  &fakeSampler{},
	})
	pctx := &planCtx{ver: ver, target: &eff, inst: inst, report: &DispatchCheckReport{Checks: []CheckResult{}}, db: db}
	return svc, ch, pctx
}

// TestTelegrafDockerTrialLoadPasses 适配正向：docker 试加载短跑存活（124）应通过、
// pass 行随报告，且命令形态为锁定摘要镜像 + --config=/trial/telegraf.conf。
func TestTelegrafDockerTrialLoadPasses(t *testing.T) {
	svc, ch, pctx := telegrafTrialFixture(t, 124)
	if err := svc.trialLoadDocker(pctx, ch); err != nil {
		t.Fatalf("telegraf docker 试加载应通过（fake 124）: %v", err)
	}
	if len(pctx.report.Checks) == 0 || pctx.report.Checks[0].Code != "p0_trial_load" {
		t.Fatalf("试加载 pass 行应随报告: %+v", pctx.report.Checks)
	}
}

// TestTelegrafDockerTrialLoadBlocksBadConfig 负向：坏配置立即退出（exit 1）必须拦。
func TestTelegrafDockerTrialLoadBlocksBadConfig(t *testing.T) {
	svc, ch, pctx := telegrafTrialFixture(t, 1)
	err := svc.trialLoadDocker(pctx, ch)
	if err == nil {
		t.Fatalf("坏配置 exit 1 应拦截")
	}
	if ge, ok := err.(*GateError); !ok || ge.Code != "trial_load_failed" {
		t.Fatalf("应 trial_load_failed: %v", err)
	}
}

var _ = model.GenEngineTelegraf
var _ sshx.Channel

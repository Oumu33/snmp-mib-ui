// categraf_delivery_test.go —— external 载体送达路径单测（，2026-11-29）：
// 有归属（artifact.anchor_instance_id=锚实例）可下发：Plan 建单成功、主分片=锚实例、
// 落盘路径=插件主机路径（<root>/etc/categraf/input.snmp/snmp.toml）、生效快照=重启、
// docker 实例试加载走锁定摘要镜像短跑；无归属仍拦（TASK 验收 4 闸不拆——三条负向：
// 无锚、锚实例缺、锚非 categraf 组件）。
package dispatch

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// categrafDeliveryFixture external 载体送达夹具：categraf 组件（docker/systemd 形态实例）
// + 效果矩阵（插件配置/重启/verified=1）+ external 载体目标与带锚版本。
func categrafDeliveryFixture(t *testing.T, docker bool) (*repo.DB, *Service, *fakeChannel, int64, int64) {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "categraf-delivery.db"))
	if err != nil {
		t.Fatalf("开库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	ts := nowFix()
	categrafBinDigest := hashOf("fixture-categraf-binary")
	unit, container := "mibui-categraf.service", ""
	if docker {
		unit, container = "mibui-categraf", "mibui-categraf"
	}
	for _, q := range []string{
		// 组件 21=categraf（docker 模板已覆盖组件；镜像与 OCI 摘要锁定同部署闸口径）
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,image_ref,created_at)
		   VALUES(21,'categraf','categraf','seed','scrape','extension','restart','flashcatcloud/categraf',` + ts + `)`,
		`INSERT INTO component_versions(component_id,version,image_digest,image_digest_oci,digest_pending,ports,depends_on,config_templates,effect_mode,is_default,verify_status,created_at)
		   VALUES(21,'v0.5.24','` + categrafBinDigest + `','c43165f2a7570dac1f38032fa6b988b8993d612c6a15a54bf1d051967d6b45a4',0,'[]','[]','[]','restart',1,'verified',` + ts + `)`,
		`INSERT INTO effect_matrix(component_id,config_kind,effect_action,effect_mode,effect_signal,verified,note,updated_at)
		   VALUES(21,'插件配置','restart','restart','插件配置启动期加载——重启生效',1,' 定版',` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(51,'t-host-cg','127.0.0.1',22,'mibdeploy','reachable',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,container_name,status,created_at,updated_at)
		   VALUES(51,21,51,'categraf@testbed','pull','` + unit + `','` + container + `','running',` + ts + `,` + ts + `)`,
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(2,'t-v2c','snmp_v2c',x'00414243','fp●●●●(len=7)','active',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'testbed-target','127.0.0.1','v2c',2,51,51,'pull','access','switch',161,'unknown','incomplete',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具种子: %v\nSQL: %s", err, q)
		}
	}
	tid, err := db.EnsureConfigTarget(nil, model.ConfigTargetCarrierExternal, "conf/input.snmp/snmp.toml", "toml")
	if err != nil {
		t.Fatalf("建 external 目标: %v", err)
	}
	content := "[[instances]]\nagents = [\"127.0.0.1:161\"]\n"
	art := map[string]any{
		"engine":             "categraf",
		"credential_bearing": true,
		"anchor_instance_id": 51,
		"auths":              []map[string]any{{"name": "cred_2", "credential_id": 2, "version": "v2c", "community_ref": "cred://2"}},
		"modules":            []map[string]any{{"name": "system_poll", "interval_sec": 300, "oids": []string{"1.3.6.1.2.1.1.3"}, "get_oids": []string{"1.3.6.1.2.1.1.3"}, "walk_roots": []string{}}},
		"devices":            []map[string]any{{"device_id": 2, "name": "testbed-target", "offset_sec": 7, "poll_sec": 200, "modules": []string{"system_poll"}}},
	}
	artJSON, _ := json.Marshal(map[string]any{"engine": "categraf", "checks": []any{}, "artifact": art})
	vid, _, err := db.CreateGeneratedVersion(tid, content, "categraf", nil, artJSON, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("落版本: %v", err)
	}
	ch := &fakeChannel{files: map[string]string{}, remoteHashes: map[string]string{
		"/opt/mibui-testbed/bin/categraf/component-binary": categrafBinDigest, // systemd 试加载 digest 复核
	}, trialExit: 124}
	svc := NewService(Deps{
		DB: db, MK: nil, Pool: nil, Whitelist: nil, DeployRoot: "/opt/mibui-testbed",
		ChanOpen: func(hostID int64) (sshx.Channel, func(), error) { return ch, func() {}, nil },
		Sampler:  &fakeSampler{},
	})
	return db, svc, ch, tid, vid
}

// TestExternalCarrierAttributedDispatches 有归属可下发（docker 形态）：归属解析→建单成功，
// 主分片=锚实例、落盘=插件主机路径、生效=容器重启（container_name 随分片）、试加载=锁定摘要镜像短跑。
func TestExternalCarrierAttributedDispatches(t *testing.T) {
	db, svc, _, _, vid := categrafDeliveryFixture(t, true)
	req := &DispatchRequest{ContentHash: hashOf("[[instances]]\nagents = [\"127.0.0.1:161\"]\n"), ExecMode: model.ExecModeDryRun}
	orderID, replay, report, err := svc.Plan(vid, req, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("有归属 external 载体应建单成功: %v\nreport=%+v", err, report.Checks)
	}
	if orderID == 0 || replay {
		t.Fatalf("应建新单: order=%d replay=%v", orderID, replay)
	}
	// 主分片=锚实例 51：落盘路径=插件主机路径（加载口径 conf/input.snmp/snmp.toml 的主机侧映射）
	var plan model.DispatchTargetPlan
	o, _ := db.GetOrder(orderID)
	if err := json.Unmarshal(o.Targets, &plan); err != nil {
		t.Fatalf("解析计划: %v", err)
	}
	if len(plan.Slices) != 1 {
		t.Fatalf("应一个主分片: %+v", plan.Slices)
	}
	sl := plan.Slices[0]
	if sl.InstanceID == nil || *sl.InstanceID != 51 {
		t.Fatalf("主分片应为锚实例 51: %+v", sl)
	}
	if sl.ContainerName != "mibui-categraf" {
		t.Fatalf("docker 实例分片应携容器名（生效=容器重启）: %+v", sl)
	}
	if sl.FilePath != "/opt/mibui-testbed/etc/categraf/input.snmp/snmp.toml" {
		t.Fatalf("落盘路径应为插件主机路径: %s", sl.FilePath)
	}
	if plan.Carrier != model.ConfigTargetCarrierExternal || plan.ComponentKey != "categraf" || plan.ComponentID != 21 {
		t.Fatalf("计划应携 external 载体与 categraf 组件归属: carrier=%s key=%s comp=%d", plan.Carrier, plan.ComponentKey, plan.ComponentID)
	}
	if plan.Effect.EffectMode != "restart" || plan.Effect.Verified != 1 {
		t.Fatalf("生效快照应为已核实重启（插件配置矩阵行）: %+v", plan.Effect)
	}
	// docker 试加载走锁定摘要镜像短跑（fake 通道 trialExit=124=通过）
	if !hasCheck(report, "p0_trial_load") {
		t.Fatalf("报告应含试加载行: %+v", report.Checks)
	}
	for _, c := range report.Checks {
		if c.Code == "p0_trial_load" && !strings.Contains(c.Detail, "docker 通道") {
			t.Fatalf("docker 形态试加载回执应显 docker 通道形态: %s", c.Detail)
		}
	}
}

// TestExternalCarrierAttributedSystemdTrialLoad systemd 形态实例：试加载走主机侧二进制
// （digest 复核一致）+ 重启走 systemctl（container_name 空）——通道与实例部署形态一致。
func TestExternalCarrierAttributedSystemdTrialLoad(t *testing.T) {
	_, svc, _, _, vid := categrafDeliveryFixture(t, false)
	req := &DispatchRequest{ContentHash: hashOf("[[instances]]\nagents = [\"127.0.0.1:161\"]\n"), ExecMode: model.ExecModeDryRun}
	_, _, report, err := svc.Plan(vid, req, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("systemd 形态有归属应建单成功: %v", err)
	}
	for _, c := range report.Checks {
		if c.Code == "p0_trial_load" && !strings.Contains(c.Detail, "component-binary") {
			t.Fatalf("systemd 形态试加载应走主机侧二进制: %s", c.Detail)
		}
	}
}

// TestExternalCarrierUnattributedStillBlocked 无归属仍拦（TASK 验收 4 闸不拆）：
// 版本产物元数据无 anchor_instance_id（生成时无 collector 实例入参）→ no_instance_target。
func TestExternalCarrierUnattributedStillBlocked(t *testing.T) {
	db, svc, _, tid, _ := categrafDeliveryFixture(t, true)
	content := "[[instances]]\nagents = [\"127.0.0.1:161\"]\ninterval = \"60s\"\n"
	art := `{"engine":"categraf","checks":[],"artifact":{"engine":"categraf","auths":[],"modules":[{"name":"m","oids":["1.3.6.1.2.1.1.3"],"get_oids":["1.3.6.1.2.1.1.3"],"walk_roots":[]}],"devices":[]}}`
	vid, _, err := db.CreateGeneratedVersion(tid, content, "categraf", nil, json.RawMessage(art), nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("落无锚版本: %v", err)
	}
	_, _, _, err = svc.Plan(vid, &DispatchRequest{ContentHash: hashOf(content)}, repo.AuditActor{Name: "t"})
	ge := gateCode(t, err)
	if ge.Code != "no_instance_target" {
		t.Fatalf("无锚版本应仍被 no_instance_target 拦截（闸不拆）: %+v", ge)
	}
	if !strings.Contains(ge.Message, "anchor_instance_id") {
		t.Fatalf("拦截文案应显归属缺失因（生成锚）: %s", ge.Message)
	}
}

// TestExternalCarrierAnchorInstanceMissing 锚实例缺（悬空引用）→ instance_missing（禁改派）。
func TestExternalCarrierAnchorInstanceMissing(t *testing.T) {
	db, svc, _, tid, _ := categrafDeliveryFixture(t, true)
	content := "[[instances]]\nagents = [\"127.0.0.1:161\"]\ninterval = \"120s\"\n"
	art := `{"engine":"categraf","checks":[],"artifact":{"engine":"categraf","anchor_instance_id":999,"auths":[],"modules":[{"name":"m","oids":["1.3.6.1.2.1.1.3"],"get_oids":["1.3.6.1.2.1.1.3"],"walk_roots":[]}],"devices":[]}}`
	vid, _, err := db.CreateGeneratedVersion(tid, content, "categraf", nil, json.RawMessage(art), nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("落悬空锚版本: %v", err)
	}
	_, _, _, err = svc.Plan(vid, &DispatchRequest{ContentHash: hashOf(content)}, repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "instance_missing" {
		t.Fatalf("锚实例悬空应 instance_missing（禁运行时改派）: %+v", ge)
	}
}

// TestExternalCarrierAnchorNotCategraf 锚实例非 categraf 组件 → carrier_component_mismatch
// （external 登记面只产 categraf 插件配置；锚数据异常拦截不静默改派）。
func TestExternalCarrierAnchorNotCategraf(t *testing.T) {
	db, svc, _, tid, _ := categrafDeliveryFixture(t, true)
	// 实例 7=snmp-exporter（复用 dispatch_test 夹具组件 id 9 的形态——此处独立建行）
	ts := nowFix()
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at)
		   VALUES(9,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(7,9,51,'snmp-exporter@t','pull','mibui-snmp-exporter.service','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具种子: %v", err)
		}
	}
	content := "[[instances]]\nagents = [\"127.0.0.1:161\"]\ninterval = \"300s\"\n"
	art := `{"engine":"categraf","checks":[],"artifact":{"engine":"categraf","anchor_instance_id":7,"auths":[],"modules":[{"name":"m","oids":["1.3.6.1.2.1.1.3"],"get_oids":["1.3.6.1.2.1.1.3"],"walk_roots":[]}],"devices":[]}}`
	vid, _, err := db.CreateGeneratedVersion(tid, content, "categraf", nil, json.RawMessage(art), nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("落错锚版本: %v", err)
	}
	_, _, _, err = svc.Plan(vid, &DispatchRequest{ContentHash: hashOf(content)}, repo.AuditActor{Name: "t"})
	if ge := gateCode(t, err); ge.Code != "carrier_component_mismatch" {
		t.Fatalf("锚非 categraf 组件应 carrier_component_mismatch: %+v", ge)
	}
}

// TestExternalCarrierDockerTrialCommand docker 形态试加载直验：锁定摘要镜像短跑通过、
// pass 行随报告（镜像引用与沙盘挂载形态）。
func TestExternalCarrierDockerTrialCommand(t *testing.T) {
	db, svc, ch, _, vid := categrafDeliveryFixture(t, true)
	ver, err := db.GetConfigVersion(vid)
	if err != nil || ver == nil {
		t.Fatalf("读版本: %v", err)
	}
	tgt, err := db.GetConfigTarget(ver.TargetID)
	if err != nil || tgt == nil {
		t.Fatalf("读目标: %v", err)
	}
	inst, err := db.GetInstanceByID(51)
	if err != nil || inst == nil {
		t.Fatalf("读实例: %v", err)
	}
	eff := *tgt
	eff.ComponentKey = "categraf"
	pctx := &planCtx{ver: ver, target: &eff, inst: inst, report: &DispatchCheckReport{Checks: []CheckResult{}}, db: db}
	if err := svc.trialLoadDocker(pctx, ch); err != nil {
		t.Fatalf("docker 试加载应通过（fake 124）: %v", err)
	}
	if len(pctx.report.Checks) == 0 || pctx.report.Checks[0].Code != "p0_trial_load" {
		t.Fatalf("试加载 pass 行应随报告: %+v", pctx.report.Checks)
	}
}

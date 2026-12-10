// golden_test.go —— 四引擎金样测试（指令项 2）+ 产物回读解析闸门测试（指令项 1）：
//  1. 金样：固定设备计划（内置登记表默认集∪真实模块档期）→ 四引擎装配产物与 testdata/golden 逐字节比对
//     （时间戳行归一化），金样同时过 ValidateArtifactParse——金样即「可解析」的持续回归样本；
//  2. 闸门：解析失败必须拦在 storeDraft（版本禁落库）——负向用例直证 + 零版本行落库验证；
//  3. 全链：Generate 对临时库真实落版本（draft）+ 回读解析检查行在 artifact。
//
// v3 金样用途说明：telegraf v3 记法按 telegraf inputs.snmp 文档记法产出；categraf v3 参数面
// （sec_name/sec_level/auth_*/priv_* + cred:// 槽位引用）已按 categraf v0.5.19 模块源复核
// （inputs/snmp/snmp.go ClientConfig toml 键 + inputs/snmp/wrapper.go 枚举消费语义）并于 2026-11-09
// 隔离实例 live 生成复核（内部台账）——金样固化该形态，防无凭证漂移。
// 下发面维持锁闸：v3 无逐型号实测登记禁默认下发（gates.go v3_pending_blocked，6.1.2.2），不随生成面修复解锁。
package configgen

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// ---- 固定设备计划（与 planForDevice 的默认集聚合同口径：默认=登记表全量对象，档期按 access 层） ----

func goldenDevice(id int64, name, ip string, dataMode string, instanceID int64) *model.Device {
	return &model.Device{ID: id, Name: name, MgmtIP: ip, DeviceType: "switch",
		SnmpVersion: strPtr("v2c"), DataMode: dataMode, CollectTier: model.CollectTierAccess,
		Port: 161, CollectorInstanceID: &instanceID, Status: model.InstanceUnknown}
}

func goldenPlan(dev *model.Device, auth *AuthPlan) *DevicePlan {
	dp := &DevicePlan{Device: dev, Auth: auth, PollSec: moduleInterval("traffic", dev.CollectTier)}
	dp.Offset = DeviceOffsetSeed(dev.ID, dp.PollSec)
	for _, m := range DefaultSetModules(dev.DeviceType) {
		def := registry[m]
		mp := &ModulePlan{Name: m, IntervalSec: moduleInterval(def.Tier, dev.CollectTier), Def: def, SelectedOID: map[string]bool{}}
		for _, sc := range def.Scalars {
			mp.SelectedOID[sc.OID] = true
		}
		for _, tb := range def.Tables {
			for _, c := range tb.Columns {
				mp.SelectedOID[c.OID] = true
			}
		}
		dp.Modules = append(dp.Modules, mp)
	}
	sort.Slice(dp.Modules, func(i, j int) bool { return dp.Modules[i].Name < dp.Modules[j].Name })
	return dp
}

func strPtr(s string) *string { return &s }

func goldenAuthV2c() *AuthPlan {
	return &AuthPlan{Name: "cred_1", CredentialID: 1, Version: "v2c", CommunityRef: "cred://1"}
}

func goldenAuthV3() *AuthPlan {
	return &AuthPlan{Name: "cred_2", CredentialID: 2, Version: "v3", Username: "monitoring",
		SecurityLevel: "authPriv", AuthProtocol: "SHA-256", AuthPassRef: "cred://2#auth",
		PrivProtocol: "AES-128", PrivPassRef: "cred://2#priv", V3Status: model.V3StatusPending}
}

// ---- 金样比对（时间戳行归一化） ----

var goldenTSRe = regexp.MustCompile(`生成时刻: [0-9TZ:+.\-]+`)

func normalizeGolden(s string) string { return goldenTSRe.ReplaceAllString(s, "生成时刻: <TS>") }

const goldenDir = "testdata/golden"

// updateGolden -update 时回写金样（首次生成/有意变更时使用；评审见 diff）。
var updateGolden = os.Getenv("GOLDEN_UPDATE") == "1"

func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(goldenDir, name+".golden")
	if updateGolden {
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatalf("建金样目录: %v", err)
		}
		if err := os.WriteFile(path, []byte(normalizeGolden(got)), 0o644); err != nil {
			t.Fatalf("回写金样: %v", err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读金样 %s（首次请 GOLDEN_UPDATE=1 生成并评审）: %v", path, err)
	}
	if normalizeGolden(got) != string(want) {
		t.Fatalf("金样不符 %s：产物与已评审金样逐字节比对失败（如为有意变更，GOLDEN_UPDATE=1 回写并评审 diff）", name)
	}
}

// ---- 临时库（vmagent 端点解析 / Generate 全链 / 存储闸门共用） ----

func goldenDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "golden.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移临时库: %v", err)
	}
	ts := int64(1735488000)
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(1,'snmp-exporter','snmp-exporter','seed','snmp','standard','restart',
		   '[{"port":9116,"protocol":"tcp","exposure":"tcp"}]',` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,agent_expected,status,created_at,updated_at)
		   VALUES(1,'golden-host','127.0.0.1',0,'unknown',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(1,1,1,'snmp-exporter@golden','pull',0,'unknown',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子临时库: %v\nSQL: %s", err, q)
		}
	}
	return db
}

// seedLockedVersion 临时库锁版种子（VS-5 version_id 校验链用）：插一行已锁版并回其 id。
func seedLockedVersion(t *testing.T, db *repo.DB, componentID int64, version string) int64 {
	t.Helper()
	ts := int64(1735488000)
	res, err := db.Exec(`INSERT INTO component_versions(component_id,version,image_digest,digest_pending,
	    ports,depends_on,config_templates,effect_mode,created_at)
	    VALUES(?,?,?,?, '[]','[]','[]','pending_verify',?)`,
		componentID, version, "a1b2c3d4e5f601718293a4b5c6d7e8f90123456789abcdef0123456789abcdef", 0, ts)
	if err != nil {
		t.Fatalf("种子锁版 %s: %v", version, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("锁版 id: %v", err)
	}
	return id
}

// ---- 金样用例表：四引擎 × (v2c/pull、v3/push) 覆盖 ----

func goldenCases(t *testing.T, db *repo.DB) []struct {
	name    string
	engine  string
	content string
} {
	t.Helper()
	svc := New(db, model.BaselineExporterVersion, nil)
	dev1 := goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1)
	dev2 := goldenDevice(2, "agg-switch-02", "192.168.10.9", model.DataModePush, 1)
	plan1 := goldenPlan(dev1, goldenAuthV2c())
	plan2 := goldenPlan(dev2, goldenAuthV3())
	target := &model.ConfigTarget{}

	snmpV2c, _, err := svc.assembleSnmpYml([]*DevicePlan{plan1})
	mustOK(t, "assembleSnmpYml v2c", err)
	snmpV3, _, err := svc.assembleSnmpYml([]*DevicePlan{plan2})
	mustOK(t, "assembleSnmpYml v3", err)
	vm, _, err := svc.assembleVMAgent([]*DevicePlan{plan1, plan2}, target)
	mustOK(t, "assembleVMAgent", err)
	tgPull, _, err := svc.assembleTelegraf([]*DevicePlan{plan1}, &model.ConfigTarget{})
	mustOK(t, "assembleTelegraf pull", err)
	tgPush, _, err := svc.assembleTelegraf([]*DevicePlan{plan2}, &model.ConfigTarget{})
	mustOK(t, "assembleTelegraf push", err)
	cgPull, _, err := svc.assembleCategraf([]*DevicePlan{plan1})
	mustOK(t, "assembleCategraf pull", err)
	cgPush, _, err := svc.assembleCategraf([]*DevicePlan{plan2})
	mustOK(t, "assembleCategraf push", err)

	return []struct {
		name    string
		engine  string
		content string
	}{
		{"snmp_yml_v2c", model.GenEngineSnmpYml, snmpV2c},
		{"snmp_yml_v3", model.GenEngineSnmpYml, snmpV3},
		{"vmagent_two_devices", model.GenEngineVMAgent, vm},
		{"telegraf_pull_v2c", model.GenEngineTelegraf, tgPull},
		{"telegraf_push_v3", model.GenEngineTelegraf, tgPush},
		{"categraf_pull_v2c", model.GenEngineCategraf, cgPull},
		{"categraf_push_v3", model.GenEngineCategraf, cgPush},
	}
}

// TestGoldenArtifacts 四引擎金样：装配→回读解析→逐字节比对→凭据引用纪律断言。
func TestGoldenArtifacts(t *testing.T) {
	db := goldenDB(t)
	for _, tc := range goldenCases(t, db) {
		t.Run(tc.name, func(t *testing.T) {
			// 金样本身必须可回读解析（金样=可解析产物的持续回归样本）
			if err := ValidateArtifactParse(tc.engine, tc.content); err != nil {
				t.Fatalf("金样回读解析失败: %v", err)
			}
			compareGolden(t, tc.name, tc.content)
			// 凭据纪律：引用记法在、明文无（13.2；金样级断言）
			if tc.engine != model.GenEngineVMAgent {
				if want := "cred://"; !contains(tc.content, want) {
					t.Fatalf("产物应含凭据引用记法 %s", want)
				}
				for _, plain := range []string{"public", "AuthPass", "PrivPass", "monitoring123"} {
					if contains(tc.content, plain) {
						t.Fatalf("产物含疑似凭据明文 %q（13.2 红线）", plain)
					}
				}
			}
		})
	}
}

// v3 形态钉死（2.1）：无登记型号的 v3 产物必须带「待验证」标红注释；三引擎 v3 口令均为引用记法。
// categraf v3 记法已按 v0.5.19 模块源核实（2026-11-09 ZV2 线，键名=inputs/snmp/snmp.go ClientConfig、
// 枚举=wrapper.go 消费语义）——由旧拦截态改为参数面全产出断言；下发锁闸（v3_pending_blocked）不随此解锁。
func TestGoldenV3PendingMarks(t *testing.T) {
	db := goldenDB(t)
	for _, tc := range goldenCases(t, db) {
		switch tc.name {
		case "snmp_yml_v3", "telegraf_push_v3", "categraf_push_v3":
			if !contains(tc.content, "[待验证标红]") {
				t.Fatalf("%s 应含 [待验证标红] 注释（6.1.2.2 无登记型号口径）", tc.name)
			}
			if !contains(tc.content, "cred://2#auth") {
				t.Fatalf("%s 应含 v3 口令引用记法 cred://2#auth", tc.name)
			}
		}
	}
	// categraf v3 参数面钉死：七类官方键名逐项在位（v0.5.19 snmp.go ClientConfig toml 标签），
	// 平台枚举落 wrapper 接受值（SHA-256→SHA256、AES-128→AES）。
	for _, tc := range goldenCases(t, db) {
		if tc.name != "categraf_push_v3" {
			continue
		}
		for _, want := range []string{
			"version = 3",
			"sec_name = \"monitoring\"",
			"sec_level = \"authPriv\"",
			"auth_protocol = \"SHA256\"",
			"auth_password = \"cred://2#auth\"",
			"priv_protocol = \"AES\"",
			"priv_password = \"cred://2#priv\"",
		} {
			if !contains(tc.content, want) {
				t.Fatalf("categraf v3 产物缺参数行 %q\n%s", want, tc.content)
			}
		}
		for _, plain := range []string{"SHA-256\"", "AES-128\""} {
			if contains(tc.content, plain) {
				t.Fatalf("categraf v3 产物出现未映射平台枚举 %q", plain)
			}
		}
	}
}

// TestGoldenTelegrafGosmiTranslator 生产门 P0 钉死：telegraf 产物 [agent] 段固定输出
// snmp_translator = "gosmi"（位置=[agent] 段头与首个 [[inputs.snmp]] 之间，段内不得留空）；
// 其余引擎（snmp.yml/vmagent/categraf）产物不得出现该行——解冻只限 telegraf 一行，
// 其他目标产物保持原口径。
func TestGoldenTelegrafGosmiTranslator(t *testing.T) {
	db := goldenDB(t)
	for _, tc := range goldenCases(t, db) {
		switch tc.engine {
		case model.GenEngineTelegraf:
			if err := assertGosmiInAgentSection(tc.content); err != nil {
				t.Fatalf("%s: %v\n%s", tc.name, err, tc.content)
			}
		default:
			if contains(tc.content, "snmp_translator") {
				t.Fatalf("%s 不应含 snmp_translator（解冻只限 telegraf 产物一行）", tc.name)
			}
		}
	}
}

// assertGosmiInAgentSection 断言 snmp_translator 行存在且落在 [agent] 段内（段头之后、任一下一段头之前）。
func assertGosmiInAgentSection(content string) error {
	const want = `  snmp_translator = "gosmi"`
	lines := splitLines(content)
	inAgent := false
	for _, l := range lines {
		switch {
		case l == "[agent]":
			inAgent = true
		case strings.HasPrefix(l, "["):
			if inAgent {
				return fmt.Errorf("[agent] 段内缺 %s 行即遇下一段头 %s", want, l)
			}
		case inAgent && l == want:
			return nil
		}
	}
	if inAgent {
		return fmt.Errorf("[agent] 段内缺 %s 行（段到文件尾）", want)
	}
	return fmt.Errorf("产物缺 [agent] 段")
}

// TestParseValidationRejectsCorrupted 回读解析负向：语法破坏与「语法合法但结构缺失」都必须拦截。
func TestParseValidationRejectsCorrupted(t *testing.T) {
	cases := []struct {
		name, engine, content string
	}{
		{"snmp_yml 语法破坏", model.GenEngineSnmpYml, "auths:\n  cred_1:\n   version: 2\n  community: [unclosed\nmodules:\n"},
		{"snmp_yml 缺 modules", model.GenEngineSnmpYml, "auths:\n  cred_1:\n    version: 2\n"},
		{"snmp_yml 空 modules", model.GenEngineSnmpYml, "auths:\n  cred_1:\n    version: 2\nmodules: {}\n"},
		{"vmagent 语法破坏", model.GenEngineVMAgent, "global:\n  scrape_interval: 60s\nscrape_configs:\n  - job_name: [unclosed\n"},
		{"vmagent 缺 scrape_configs", model.GenEngineVMAgent, "global:\n  scrape_interval: 60s\n"},
		{"telegraf 重复键", model.GenEngineTelegraf, "[[inputs.snmp]]\nagents = [\"a\"]\nagents = [\"b\"]\n[[outputs.http]]\nurl = \"u\"\n"},
		{"telegraf 缺 inputs.snmp", model.GenEngineTelegraf, "[[outputs.http]]\nurl = \"u\"\n"},
		{"categraf 语法破坏", model.GenEngineCategraf, "[[instances]]\nagents = [\n"},
		{"categraf 缺 instances", model.GenEngineCategraf, "[[other]]\nkey = \"v\"\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateArtifactParse(tc.engine, tc.content)
			if err == nil {
				t.Fatalf("必须拦截")
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Code != "artifact_parse_failed" {
				t.Fatalf("错误类型不符（应 artifact_parse_failed）: %v", err)
			}
		})
	}
}

// TestParseGateBlocksStorage 存储硬闸直证：storeDraft 对不可解析内容必须拒绝且**零版本行**落库，
// 对可解析内容正常落版本（指令项 1 的行为级证明）。
func TestParseGateBlocksStorage(t *testing.T) {
	db := goldenDB(t)
	svc := New(db, model.BaselineExporterVersion, nil)
	tid, err := db.EnsureConfigTarget(nil, "external_generation_target", "conf/input.snmp/golden.toml", "toml")
	mustOK(t, "EnsureConfigTarget", err)
	target, err := db.GetConfigTarget(tid)
	mustOK(t, "GetConfigTarget", err)
	actor := repo.AuditActor{Name: "golden-test"}
	artifact := []byte(`{"checks":[],"artifact":{}}`)

	// 负向：TOML 语法破坏 → 拒绝 + 零版本行
	bad := "# broken\n[[instances]]\nagents = [\n"
	_, created, err := svc.storeDraft(&Request{Engine: model.GenEngineCategraf}, target, nil, bad, artifact, actor)
	if err == nil {
		t.Fatalf("不可解析产物必须被存储闸拒绝")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "artifact_parse_failed" {
		t.Fatalf("错误类型不符: %v", err)
	}
	if created {
		t.Fatalf("拒绝路径不得返回 created=true")
	}
	vers, err := db.ListConfigVersionsOfTarget(tid)
	mustOK(t, "ListConfigVersionsOfTarget", err)
	if len(vers) != 0 {
		t.Fatalf("解析失败后版本表必须为空（版本禁落库），实得 %d 行", len(vers))
	}

	// 正向：可解析产物正常落版本
	ok := "[[instances]]\ninterval = \"300s\"\nagents = [\"127.0.0.1:161\"]\n"
	vid, created, err := svc.storeDraft(&Request{Engine: model.GenEngineCategraf}, target, nil, ok, artifact, actor)
	mustOK(t, "storeDraft 正向", err)
	if !created {
		t.Fatalf("首次落版本应 created=true")
	}
	if vid == 0 {
		t.Fatalf("版本 ID 非法")
	}
}

// TestGenerateStoresParseableDraft 全链：Generate 对临时库真实落 draft 版本（snmp_yml×v2c），
// 回读解析检查行在 validation_result.checks；同内容重复生成幂等返回既有版本。
func TestGenerateStoresParseableDraft(t *testing.T) {
	db := goldenDB(t)
	ts := int64(1735488000)
	tss := strconv.FormatInt(ts, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'golden-v2c','snmp_v2c',x'00414243','gr●●●●n(len=7)','active',` + tss + `,` + tss + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'testbed-switch-01','127.0.0.1','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + tss + `,` + tss + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子设备/凭据: %v", err)
		}
	}
	svc := New(db, model.BaselineExporterVersion, nil)
	instID := int64(1)
	verID := seedLockedVersion(t, db, 1, model.BaselineExporterVersion)
	req := &Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1}, TargetInstanceID: &instID, VersionID: &verID}
	res, err := svc.Generate(req, repo.AuditActor{Name: "golden-test"})
	mustOK(t, "Generate", err)
	if res.Version == nil || !res.Created {
		t.Fatalf("首次生成应落新版本（created=true），实得 version=%v created=%v", res.Version, res.Created)
	}
	if res.Version.Status != model.CVStatusGenerated {
		t.Fatalf("生成永远只产新 draft（status=generated），实得 %s", res.Version.Status)
	}
	if !contains(string(res.Artifact), "artifact_readback_parse") {
		t.Fatalf("validation_result.checks 应含 artifact_readback_parse 行")
	}
	// 幂等：同入参重复生成 → 同版本 created=false
	res2, err := svc.Generate(req, repo.AuditActor{Name: "golden-test"})
	mustOK(t, "Generate 幂等", err)
	if res2.Created || res2.Version.ID != res.Version.ID {
		t.Fatalf("同内容应幂等返回既有版本: created=%v id=%d vs %d", res2.Created, res2.Version.ID, res.Version.ID)
	}
}

// ---- 小工具 ----

func mustOK(t *testing.T, what string, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func splitLines(s string) []string { return strings.Split(s, "\n") }

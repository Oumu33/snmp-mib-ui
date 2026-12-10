// categraf_guard_test.go ——  生成链修复钉子单测（2026-11-28 留痕口径：config target 75/
// 版本 174 —— 给 rhelhost 主机上的 categraf 实例生成配置时错投了 host-a 实例的 authored 配置）。
//
// 钉子 1（双实例双主机互不串扰）：双主机（rocky/host-a）各挂一台 categraf 实例与各自设备，
// 各生成一份——产物设备集/collector_instance 标签/文本身份字样互不串扰；跨实例混装、跨主机
// 设备集一律 422 拒绝。
// 钉子 2（坏 authored TOML 拦截）：语法错/缺 [global]/缺 [[writers]]/空 hostname/缺 url
// 一律 authored_config_invalid 明确报因拒绝（禁静默生成坏配置）。
// 钉子 3（身份自检抓他机主机名）：产物文本混入他机主机名/实例名 → identity_selfcheck_failed
// 且明细点名；身份字段错挂（collector_instance/hostname/上报地址）同样点名。
// 附：存储硬闸（污染内容零版本行落库）、基底锚过滤（同锚版本才作 diff/base_version_id）。
package configgen

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// guardDB 双实例双主机夹具库：rocky(1)/host-a(2) 两主机，categraf 组件，两实例
// categraf@rhelhost(11)/categraf@host-a(12)，设备 sw-rhel-01(1)（主机 1，归属实例 11）、
// sw-host-01(2)（主机 2，归属实例 12）、sw-02(3)（主机 1，归属实例 11）、
// sw-cross-01(4)（档案错挂：主机 2 设备归属实例 11——跨主机借用面夹具）。
func guardDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "guard.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移临时库: %v", err)
	}
	ts := int64(1735488000)
	tss := strconv.FormatInt(ts, 10)
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(9,'categraf','categraf','platform_extension','scrape','extension','pending_verify',
		   '[{"port":20090,"protocol":"http","exposure":"t"}]',` + tss + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,agent_expected,status,created_at,updated_at)
		   VALUES(1,'rhelhost','10.0.1.10',0,'unknown',` + tss + `,` + tss + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,agent_expected,status,created_at,updated_at)
		   VALUES(2,'host-a','10.0.2.20',0,'unknown',` + tss + `,` + tss + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(11,9,1,'categraf@rhelhost','pull',0,'unknown',` + tss + `,` + tss + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(12,9,2,'categraf@host-a','pull',0,'unknown',` + tss + `,` + tss + `)`,
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'guard-v2c','snmp_v2c',x'00414243','gu●●●●d(len=7)','active',` + tss + `,` + tss + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'sw-rhel-01','192.168.10.1','v2c',1,1,11,'pull','access','switch',161,'unknown','incomplete',
		   ` + tss + `,` + tss + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'sw-host-01','192.168.20.1','v2c',1,2,12,'pull','access','switch',161,'unknown','incomplete',
		   ` + tss + `,` + tss + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(3,'sw-02','192.168.10.2','v2c',1,1,11,'pull','access','switch',161,'unknown','incomplete',
		   ` + tss + `,` + tss + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(4,'sw-cross-01','192.168.20.2','v2c',1,2,11,'pull','access','switch',161,'unknown','incomplete',
		   ` + tss + `,` + tss + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子双实例夹具: %v\nSQL: %s", err, q)
		}
	}
	return db
}

func guardSvc(t *testing.T) *Service {
	t.Helper()
	return New(guardDB(t), model.BaselineExporterVersion, nil)
}

// categrafGenReqFor 按设备集构造 categraf 生成请求（external_generation_target 载体口径）。
func categrafGenReqFor(ids ...int64) *Request {
	return &Request{Engine: model.GenEngineCategraf, DeviceIDs: ids,
		ExternalTarget: &struct {
			FilePath string `json:"file_path"`
			Format   string `json:"format"`
		}{FilePath: "conf/input.snmp/snmp.toml", Format: "toml"}}
}

// guardAnchorLite 存储硬闸同款锚重推（plans 按 planForDevice 全计划构建，模块面完整）。
func guardAnchorLite(t *testing.T, svc *Service, ids ...int64) (*CategrafAnchor, []*DevicePlan) {
	t.Helper()
	plans := make([]*DevicePlan, 0, len(ids))
	for _, id := range ids {
		dev, err := svc.DB.GetDeviceFull(id)
		if err != nil || dev == nil {
			t.Fatalf("取设备 %d: %v", id, err)
		}
		var credFull *repo.CredentialFull
		if dev.CredentialID != nil {
			credFull, err = svc.DB.GetCredentialFullByID(*dev.CredentialID)
			if err != nil {
				t.Fatalf("取凭据 %d: %v", id, err)
			}
		}
		dp, err := svc.planForDevice(dev, credFull, model.GenEngineCategraf)
		if err != nil {
			t.Fatalf("构建设备 %d 计划: %v", id, err)
		}
		plans = append(plans, dp)
	}
	anchor, err := svc.deriveCategrafAnchor(plans)
	if err != nil {
		t.Fatalf("推导锚: %v", err)
	}
	return anchor, plans
}

func guardWantCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("必须拒绝（期待 %s）", code)
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != code {
		t.Fatalf("错误码不符（应 %s）: %v", code, err)
	}
}

// TestGuardTwoInstancesNoCross 钉子 1：双实例双主机各生成一份——设备集与身份互不串扰。
func TestGuardTwoInstancesNoCross(t *testing.T) {
	svc := guardSvc(t)
	actor := repo.AuditActor{Name: "guard-test"}

	// 真机 实例（设备集=主机 1 已纳管设备）生成
	resA, err := svc.Generate(categrafGenReqFor(1), actor)
	if err != nil {
		t.Fatalf("rocky 实例生成应放行: %v", err)
	}
	if resA.Version == nil {
		t.Fatal("应落 draft 版本")
	}
	if !strings.Contains(resA.Content, `agents = ["192.168.10.1:161"]`) {
		t.Fatalf("rocky 产物应只含本主机设备地址\n%s", resA.Content)
	}
	if !strings.Contains(resA.Content, `collector_instance="11"`) {
		t.Fatalf("rocky 产物 collector_instance 标签应指向锚实例 11\n%s", resA.Content)
	}
	for _, banned := range []string{"192.168.20.1", "host-a", `"12"`} {
		if strings.Contains(resA.Content, banned) {
			t.Fatalf("rocky 产物不得出现他机痕迹 %q\n%s", banned, resA.Content)
		}
	}

	// host-a 实例（设备集=主机 2 已纳管设备）生成
	resB, err := svc.Generate(categrafGenReqFor(2), actor)
	if err != nil {
		t.Fatalf("host-a 实例生成应放行: %v", err)
	}
	if !strings.Contains(resB.Content, `agents = ["192.168.20.1:161"]`) {
		t.Fatalf("host-a 产物应只含本主机设备地址\n%s", resB.Content)
	}
	if !strings.Contains(resB.Content, `collector_instance="12"`) {
		t.Fatalf("host-a 产物 collector_instance 标签应指向锚实例 12\n%s", resB.Content)
	}
	for _, banned := range []string{"192.168.10.1", "rocky", `"11"`} {
		if strings.Contains(resB.Content, banned) {
			t.Fatalf("host-a 产物不得出现他机痕迹 %q\n%s", banned, resB.Content)
		}
	}

	// 跨实例混装设备集（D1 归属实例 11 + D2 归属实例 12）→ collector_instance_mixed
	_, err = svc.Generate(categrafGenReqFor(1, 2), actor)
	guardWantCode(t, err, "collector_instance_mixed")

	// 跨主机设备集（D4 档案错挂：主机 2 设备归属实例 11——按锚实例主机判）→ device_host_mismatch
	_, err = svc.Generate(categrafGenReqFor(4), actor)
	guardWantCode(t, err, "device_host_mismatch")
}

// TestGuardBaseAnchorFiltered 基底锚过滤：共享外载体上他实例的版本不作本实例生成链基底
//（ 修 1「禁借用其他实例的 authored 基底」——修复前 latestVersion 取 version_no 最高
// 版本，他实例版本会作 diff/base_version_id）。
func TestGuardBaseAnchorFiltered(t *testing.T) {
	svc := guardSvc(t)
	actor := repo.AuditActor{Name: "guard-test"}
	vA, err := svc.Generate(categrafGenReqFor(1), actor) // 锚 11 版本
	if err != nil {
		t.Fatalf("rocky 首次生成: %v", err)
	}
	vB, err := svc.Generate(categrafGenReqFor(2), actor) // 锚 12 版本（version_no 更高）
	if err != nil {
		t.Fatalf("host-a 首次生成: %v", err)
	}
	if vB.Version.ID <= vA.Version.ID {
		t.Fatalf("夹具应保证 host-a 版本号更高: %d vs %d", vB.Version.ID, vA.Version.ID)
	}
	// 真机 扩设备集再生成（D1+D3 同主机同锚）→ 新版本基底必须是同锚的 vA，而非他实例的 vB
	resA2, err := svc.Generate(categrafGenReqFor(1, 3), actor)
	if err != nil {
		t.Fatalf("rocky 扩集再生成: %v", err)
	}
	if resA2.Diff == nil || resA2.Diff.BaseVersionID == nil || *resA2.Diff.BaseVersionID != vA.Version.ID {
		t.Fatalf("基底应锚定同实例版本 %d（禁借用他实例版本 %d 作 authored 基底）: %+v",
			vA.Version.ID, vB.Version.ID, resA2.Diff)
	}
	fullA2, err := svc.DB.GetConfigVersion(resA2.Version.ID)
	if err != nil || fullA2 == nil {
		t.Fatalf("取落版全量: %v", err)
	}
	if fullA2.BaseVersionID == nil || *fullA2.BaseVersionID != vA.Version.ID {
		t.Fatalf("落版 base_version_id 应为同锚版本 %d: %+v", vA.Version.ID, fullA2)
	}
}

// TestGuardAuthoredTOMLBlocked 钉子 2：坏 authored TOML（语法错/缺段）被装配校验拦下并报错。
func TestGuardAuthoredTOMLBlocked(t *testing.T) {
	cases := []struct {
		name, content string
	}{
		{"语法破坏", "[global]\nhostname = [unclosed\n[[writers]]\n"},
		{"缺 global 段", "[[writers]]\nurl = \"http://10.0.1.10:8428/api/v1/write\"\n"},
		{"global 缺 hostname", "[global]\ninterval = 60\n[[writers]]\nurl = \"http://10.0.1.10:8428/api/v1/write\"\n"},
		{"hostname 空值", "[global]\nhostname = \"\"\n[[writers]]\nurl = \"http://10.0.1.10:8428/api/v1/write\"\n"},
		{"缺 writers 段", "[global]\nhostname = \"rhelhost\"\n"},
		{"writers 缺 url", "[global]\nhostname = \"rhelhost\"\n[[writers]]\ntimeout = 5000\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateAuthoredCategrafMainConfig(tc.content)
			if err == nil {
				t.Fatalf("坏 authored TOML（%s）必须被装配校验拦截", tc.name)
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Code != "authored_config_invalid" {
				t.Fatalf("错误类型不符（应 authored_config_invalid）: %v", err)
			}
		})
	}
	// 正向：结构齐全的 authored config.toml 放行
	ok := "[global]\nhostname = \"rhelhost\"\n[[writers]]\nurl = \"http://10.0.1.10:8428/api/v1/write\"\n"
	if err := ValidateAuthoredCategrafMainConfig(ok); err != nil {
		t.Fatalf("结构齐全 authored 配置应放行: %v", err)
	}
}

// TestGuardForeignIdentityCaught 钉子 3：身份自检能抓出产物中混入的他机主机名。
func TestGuardForeignIdentityCaught(t *testing.T) {
	svc := guardSvc(t)
	anchor, plans := guardAnchorLite(t, svc, 1)
	clean, _, err := svc.assembleCategraf(plans)
	if err != nil {
		t.Fatalf("装配 rocky 产物: %v", err)
	}
	if err := svc.ValidateCategrafProductIdentity(clean, anchor, plans); err != nil {
		t.Fatalf("干净产物身份自检应放行: %v", err)
	}
	// 混入他机主机名（模拟错投装配：authored 片段携带 host-a 身份字样）→ 必须判败且点名
	contaminated := clean + "# hostname = \"host-a\"（错投残留）\n"
	err = svc.ValidateCategrafProductIdentity(contaminated, anchor, plans)
	if err == nil {
		t.Fatal("混入他机主机名的产物必须被身份自检判败")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "identity_selfcheck_failed" {
		t.Fatalf("错误类型不符（应 identity_selfcheck_failed）: %v", err)
	}
	hit := false
	for _, d := range ve.Details {
		if strings.Contains(d, "host-a") {
			hit = true
		}
	}
	if !hit {
		t.Fatalf("明细应点名他机主机名 host-a: %v", ve.Details)
	}
	// 实例标识错挂（collector_instance 指向他实例）同样判败点名
	cross := strings.ReplaceAll(clean, `collector_instance="11"`, `collector_instance="12"`)
	err = svc.ValidateCategrafProductIdentity(cross, anchor, plans)
	if err == nil {
		t.Fatal("collector_instance 错挂他实例必须判败")
	}
	if !errors.As(err, &ve) || ve.Code != "identity_selfcheck_failed" || !strings.Contains(strings.Join(ve.Details, ";"), "12") {
		t.Fatalf("明细应点名错挂实例 12: %v", err)
	}
}

// TestGuardStoreGateBlocksContaminated 存储硬闸直证：身份污染内容（TOML 合法但混入他机
// 主机名）必须拒绝且零版本行落库；干净内容正常落版（ 修 3 双保险的第二道）。
func TestGuardStoreGateBlocksContaminated(t *testing.T) {
	svc := guardSvc(t)
	db := svc.DB
	tid, err := db.EnsureConfigTarget(nil, "external_generation_target", "conf/input.snmp/guard.toml", "toml")
	if err != nil {
		t.Fatalf("EnsureConfigTarget: %v", err)
	}
	target, err := db.GetConfigTarget(tid)
	if err != nil || target == nil {
		t.Fatalf("GetConfigTarget: %v", err)
	}
	actor := repo.AuditActor{Name: "guard-test"}
	artifact := []byte(`{"checks":[],"artifact":{}}`)
	clean, _, err := svc.assembleCategraf(guardDevicePlans(t, svc, 1))
	if err != nil {
		t.Fatalf("装配: %v", err)
	}

	// 负向：身份污染（TOML 合法、混入他机主机名）→ identity_selfcheck_failed + 零版本行
	bad := clean + "# hostname = \"host-a\"\n"
	_, created, err := svc.storeDraft(categrafGenReqFor(1), target, nil, bad, artifact, actor)
	if err == nil {
		t.Fatal("身份污染内容必须被存储硬闸拒绝")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "identity_selfcheck_failed" {
		t.Fatalf("错误类型不符（应 identity_selfcheck_failed）: %v", err)
	}
	if created {
		t.Fatal("拒绝路径不得返回 created=true")
	}
	vers, err := db.ListConfigVersionsOfTarget(tid)
	if err != nil {
		t.Fatalf("列版本: %v", err)
	}
	if len(vers) != 0 {
		t.Fatalf("身份污染拒绝后版本表必须为空（禁带污染落版），实得 %d 行", len(vers))
	}

	// 正向：干净内容正常落版本
	vid, created, err := svc.storeDraft(categrafGenReqFor(1), target, nil, clean, artifact, actor)
	if err != nil {
		t.Fatalf("干净内容应正常落版: %v", err)
	}
	if !created || vid == 0 {
		t.Fatalf("首次落版本应 created=true 且 id 合法: created=%v id=%d", created, vid)
	}
}

// guardDevicePlans 精简设备计划（身份自检直装面）。
func guardDevicePlans(t *testing.T, svc *Service, ids ...int64) []*DevicePlan {
	t.Helper()
	_, plans := guardAnchorLite(t, svc, ids...)
	return plans
}

// TestGuardMainConfigIdentity config.toml 主配置身份自洽（向导钉定链同一把尺）：
// hostname/上报地址错挂他机、文本混入他机主机名一律判败；自身主机（名或 IP）放行；
// 设备地址面（合法出现在注释/agents 的 IP）不进他机身份字样集——不误伤。
func TestGuardMainConfigIdentity(t *testing.T) {
	svc := guardSvc(t)
	anchor, _ := guardAnchorLite(t, svc, 1)
	own, err := svc.DB.GetHost(anchor.HostID)
	if err != nil || own == nil {
		t.Fatalf("取自身主机: %v", err)
	}
	foreign := svc.foreignIdentityStrings(anchor)

	ok := "[global]\nhostname = \"rhelhost\"\n[[writers]]\nurl = \"http://10.0.1.10:8428/api/v1/write\"\n"
	if err := CheckCategrafMainConfigIdentity(ok, own, foreign); err != nil {
		t.Fatalf("自身主机配置应放行（hostname 名面）: %v", err)
	}
	okIP := strings.ReplaceAll(ok, `hostname = "rhelhost"`, `hostname = "10.0.1.10"`)
	if err := CheckCategrafMainConfigIdentity(okIP, own, foreign); err != nil {
		t.Fatalf("自身主机配置应放行（hostname IP 面）: %v", err)
	}
	wrongHost := strings.ReplaceAll(ok, `hostname = "rhelhost"`, `hostname = "host-a"`)
	if err := CheckCategrafMainConfigIdentity(wrongHost, own, foreign); err == nil {
		t.Fatal("hostname 错挂他机必须判败")
	}
	wrongWriter := strings.ReplaceAll(ok, "http://10.0.1.10:8428", "http://10.0.2.20:8428")
	if err := CheckCategrafMainConfigIdentity(wrongWriter, own, foreign); err == nil {
		t.Fatal("上报地址错挂他机必须判败")
	}
	// 地址面不误伤：他机管理 IP 出现在注释（合法拓扑陈述）不算身份污染
	withIP := ok + "# 另见对端 10.0.2.20（合法拓扑陈述）\n"
	if err := CheckCategrafMainConfigIdentity(withIP, own, foreign); err != nil {
		t.Fatalf("注释中的他机 IP 不应误伤（地址面不进身份字样集）: %v", err)
	}
	// 名字面不误伤：词元精确匹配——他机名子串（rocky2 内含 rocky? 自身名即 rocky，反向无碰撞）
	// 用他机名做自身主机名的后缀形式验证词元化不拆词：ownAddrs 精确等值判定，词元扫描
	// 只对「他机名整词」命中，自身主机名的扩展形式不触发他机名命中。
	withSub := strings.ReplaceAll(ok, `hostname = "rhelhost"`, `hostname = "rocky2"`)
	if err := CheckCategrafMainConfigIdentity(withSub, own, foreign); err == nil {
		t.Fatal("hostname 非自身（rocky2）必须判败（ownAddrs 精确等值）")
	}
}

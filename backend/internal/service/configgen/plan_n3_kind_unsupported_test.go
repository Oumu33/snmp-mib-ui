// plan_n3_kind_unsupported_test.go —— N3 凭据 kind 不支持生成状态码口径归一回归钉
// （，2026-11-17）：凭据 kind 值在档（SPEC 3.7 枚举含 SSH 族 ssh_key|ssh_password|
// device_config_ssh——合法档值非写侧非法枚举）但 buildAuthPlan 不支持生成（default 臂，
// A9/SSH 模板归 T15 批次）业务校验原以裸 error 上抛 → API 层 writeGenError 兜底
// 500 generate_failed，与同族 ValidationError（422）口径不一致—— 未验项④登记
// 备查（「buildAuthPlan 凭据 kind 不支持生成（plan.go:364 裸 error）非本票范围零改动
// ——不同业务条件：kind 在档但不支持，非缺失」），本线即该处归一。修复＝plan.go
// default 臂一处改 ValidationError 包装归一 422 族（业务判定零改：触发条件/报文文案/
// 校验顺序逐字维持）。
//
// 立码 credential_kind_unsupported——同条件精确码先例经全库检索不存在（一手：全
// backend ValidationError 码全集无 kind 不支持生成族；最近邻均不同条件——
// auth_unsupported=v3 认证/加密协议不在 exporter 矩阵（snmpyml.go）、no_credential=
// 凭据缺失/未引用（onboard.go/oidtest.go/hosts_docker.go）、写侧 kind 枚举闸=400
// bad_request「kind 只许 snmp_v2c|snmp_v3|device_config_ssh」（非法枚举值≠合法档值
// 不支持生成）、credentials.go「kind %s 不支持 SNMP 会话」=会话面裸 error 非码先例），
// 故循 _unsupported 422 族命名族先例（auth_unsupported/edge_series_unsupported/
// sse_unsupported）与  立码模式（精确报因+422：device_profile_incomplete 先例）
// 立码；票面禁硬套 no_credential（凭据缺失是不同业务条件）遵守，零第二套命名体系。
//
// 本文件钉（修复前①真红 FAIL=裸 error 非 ValidationError；修复后全绿）：
//  1. kind 在档不支持生成（device_config_ssh 凭据被设备引用）→
//     ValidationError{credential_kind_unsupported}（planForDevice 面 + Generate
//     端到端面——API writeGenError 对 ValidationError 恒 422，非兜底 500）；
//  2. 负控： 既有两码 device_profile_incomplete／collector_missing 维持（同函数
//     相邻闸零外溢——本笔只改 default 臂一处；kind 不匹配两臂（v2c 档案遇 v3 设备/
//     v3 档案遇非 v3 设备）非本票范围零改动，不在此钉死其裸 error 现状留同族后续票）；
//  3. 正控：除点名 kind 外逐列同构的全齐 v2c 设备照常通过——业务判定与放行面零变化。
//
// 夹具承载注记：设备写侧建档闸（repo/devices_write.go「设备采集凭据只许引用 SNMP
// 档案」）拦 SSH 族凭据直挂设备——生成面该条件经「建档不引凭据→改档 PUT credential_id
// 不带 snmp_version」（改档闸无 SNMP-only kind 校验，登记备查）经 API 可达，集成面由
// 隔离实例红绿对照坐实；单测夹具以直插临时库承载（凭据行在档、外键满足），业务判定
// 面等价。全部临时库，零真实网络/零真实设备。
package configgen

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// n3KindDB 夹具：goldenDB + 两凭据（id=1 device_config_ssh＝本线点名 kind 在档不支持
// 生成；id=2 snmp_v2c 正控引用）+ 四台设备（id=1 引 SSH 族凭据其余采集组全齐＝触发；
// id=2 全齐 v2c 正控；id=3 缺 snmp_version 负控；id=4 缺采集归属负控）。除点名 kind
// 外逐列同值——证明触发面恰为被钉条件（业务判定零改）。列清单与
// plan_n3_credential_test.go 同形。
func n3KindDB(t *testing.T) (*repo.DB, *Service) {
	t.Helper()
	db := goldenDB(t)
	ts := strconv.FormatInt(1735488000, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'n3-kind-ssh','device_config_ssh',x'00414243','s●●●●y(len=9)','active',` + ts + `,` + ts + `)`,
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(2,'n3-kind-v2c','snmp_v2c',x'00414243','c●●●●n(len=7)','active',` + ts + `,` + ts + `)`,
		// 设备 1：引用 kind=device_config_ssh 档案（本线点名：kind 值在档、buildAuthPlan
		// 不支持生成——default 臂）；其余采集组列全齐，触发面恰为 kind
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'n3-kind-sshcred','127.0.0.41','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 2：采集组一次落全的合法形态（正控——业务判定零变化）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'n3-kind-complete','127.0.0.42','v2c',2,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 3：snmp_version NULL（负控—— 既有口径 device_profile_incomplete 维持）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(3,'n3-kind-no-snmpver','127.0.0.43',NULL,2,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 4：collector_instance_id NULL（负控—— 既有口径 collector_missing 维持）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(4,'n3-kind-no-collector','127.0.0.44','v2c',2,1,NULL,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子 N3 kind 夹具: %v\nSQL: %s", err, q)
		}
	}
	return db, New(db, model.BaselineExporterVersion, nil)
}

// n3KindDevice 读设备档案（缺行即 Fatal）。
func n3KindDevice(t *testing.T, db *repo.DB, id int64) *model.Device {
	t.Helper()
	dev, err := db.GetDeviceFull(id)
	if err != nil || dev == nil {
		t.Fatalf("读设备 %d: %v", id, err)
	}
	return dev
}

// n3KindCredByID 读凭据全表（planForDevice 第二参）。
func n3KindCredByID(t *testing.T, db *repo.DB, id int64) *repo.CredentialFull {
	t.Helper()
	cred, err := db.GetCredentialFullByID(id)
	if err != nil {
		t.Fatalf("读凭据 %d: %v", id, err)
	}
	return cred
}

// TestPlanCredentialKindUnsupportedIsValidationError422 钉①：kind=device_config_ssh
// 在档（凭据缺失两闸全过——非 no_credential 条件）→ buildAuthPlan default 臂 →
// ValidationError{credential_kind_unsupported}（422 族）。修复前=裸 error 经 API 层
// writeGenError 兜底 500 generate_failed（ 未验项④登记）——真红对照。报文文案
// 逐字维持（业务判定零改，只改口径）；Generate 端到端面同一错误对象（API 面恒 422）。
func TestPlanCredentialKindUnsupportedIsValidationError422(t *testing.T) {
	db, svc := n3KindDB(t)
	dev := n3KindDevice(t, db, 1)
	cred := n3KindCredByID(t, db, 1)
	if dev.CredentialID == nil || cred == nil || cred.Kind != "device_config_ssh" {
		t.Fatalf("夹具失真：设备 1 应引用 kind=device_config_ssh 且凭据 1 应在档")
	}
	_, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err == nil {
		t.Fatalf("kind 不支持生成必须拒绝生成（A9/SSH 模板归 T15 批次）")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("应为 ValidationError（422 族）而非裸 error（裸 error 经 API 兜底=修复前 500 generate_failed 口径， 未验项④）: %v", err)
	}
	if ve.Code != "credential_kind_unsupported" {
		t.Fatalf("错误码应为 credential_kind_unsupported（本条件无同条件先例，循 _unsupported 422 族立码；禁硬套 no_credential=凭据缺失是不同条件）: got=%q", ve.Code)
	}
	if !strings.Contains(ve.Message, "不支持生成") || !strings.Contains(ve.Message, "A9/SSH 模板归 T15 批次") || !strings.Contains(ve.Message, "device_config_ssh") {
		t.Fatalf("报文文案应逐字维持（业务判定零改）: %q", ve.Message)
	}
	// Generate 端到端面：设备循环先于 resolveTarget/装配——同一 ValidationError 直达 API 面。
	_, err = svc.Generate(&Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1}}, repo.AuditActor{Name: "n3-kind-test"})
	if !errors.As(err, &ve) || ve.Code != "credential_kind_unsupported" {
		t.Fatalf("Generate 端到端应为同一 ValidationError 口径（非兜底 500）: %v", err)
	}
}

// TestPlanKindUnsupportedNegativeControlsStayExistingCodes 负控： 既有两码维持
// （同函数相邻闸——本笔只改 buildAuthPlan default 臂一处，零外溢零放宽；
// invalid_collect_tier 另由 plan_n3_status_test.go 负控继续在包内跑）。
func TestPlanKindUnsupportedNegativeControlsStayExistingCodes(t *testing.T) {
	db, svc := n3KindDB(t)
	cred := n3KindCredByID(t, db, 2)
	dev3 := n3KindDevice(t, db, 3)
	if dev3.SnmpVersion != nil {
		t.Fatalf("夹具失真：设备 3 snmp_version 应为 NULL")
	}
	_, err := svc.planForDevice(dev3, cred, model.GenEngineSnmpYml)
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "device_profile_incomplete" {
		t.Fatalf("snmp_version 缺失既有口径应维持 device_profile_incomplete: %v", err)
	}
	dev4 := n3KindDevice(t, db, 4)
	if dev4.CollectorInstanceID != nil {
		t.Fatalf("夹具失真：设备 4 collector_instance_id 应为 NULL")
	}
	_, err = svc.planForDevice(dev4, cred, model.GenEngineSnmpYml)
	if !errors.As(err, &ve) || ve.Code != "collector_missing" {
		t.Fatalf("采集归属缺失既有口径应维持 collector_missing（/vmagent 同条件同码）: %v", err)
	}
}

// TestPlanKindUnsupportedCompleteV2CDeviceStillPasses 正控：除点名 kind 外逐列同构的
// 全齐 v2c 设备照常通过 planForDevice（默认集模块数>0）——本笔只改错误包装口径，
// 业务判定与放行面零变化。
func TestPlanKindUnsupportedCompleteV2CDeviceStillPasses(t *testing.T) {
	db, svc := n3KindDB(t)
	dev := n3KindDevice(t, db, 2)
	cred := n3KindCredByID(t, db, 2)
	dp, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err != nil {
		t.Fatalf("全齐 v2c 设备应照常通过（业务判定零改）: %v", err)
	}
	if len(dp.Modules) == 0 {
		t.Fatalf("全齐设备默认集不应为零模块")
	}
}

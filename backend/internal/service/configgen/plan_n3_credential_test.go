// plan_n3_credential_test.go —— N3 凭据缺失状态码口径归一回归钉（，2026-11-16）：
// 设备未引用凭据档案（6.1.2.1 凭据禁逐台散存）业务校验原以裸 error 上抛 → API 层
// writeGenError 兜底 500 generate_failed，与同族 ValidationError（422）口径不一致
// —— N3 活体登记的第三处同病、（plan_n3_status_test.go）修复两处时
// 按「同族观察登记」明示零外溢留待后续票，本线即该处归一。修复＝plan.go 一处改
// ValidationError 包装归一 422 族（业务判定零改：触发条件/报文文案/校验顺序逐字维持）：
//   - 立码 no_credential——同条件同码先例零自造第二套：onboard.go:88（dev.CredentialID
//     == nil → errBody 422 no_credential「设备未引用凭据档案——巡检凭据只取自设备档案，
//     禁手填」）+ oidtest.go:129（同条件同码同文族）+ hosts_docker.go:48（主机域同码）；
//      §2 亦引 onboard.go no_credential 为「设备行数据态业务校验一律 422 精确码」
//     对照。触发条件两臂（CredentialID nil／引用行不可读 credFull nil）逐字零改整闸包装。
//
// 本文件钉（修复前①②真红 FAIL=裸 error 非 ValidationError；修复后全绿）：
//  1. 未引用凭据档案（credential_id NULL）→ ValidationError{no_credential}
//     （planForDevice 面 + Generate 端到端面——API writeGenError 对 ValidationError 恒 422，
//     非兜底 500）；
//  2. 悬空引用（credential_id 指向不存在行 → credFull nil，同闸同码 no_credential）——
//     写侧闸（repo/devices_write.go「凭据档案 %d 不存在或已吊销（422 invalid_reference）」）
//     的库层投影=devices.credential_id 外键约束，悬空行直插结构性不可达——夹具以全齐
//     档案内存构造（CredentialID=99+credFull=nil）走同闸同函数面钉住，业务判定面等价；
//  3. 负控： 既有两码 device_profile_incomplete／collector_missing 维持（同函数
//     相邻闸零外溢——本笔只改凭据缺失一处）；
//  4. 正控：除点名缺失外逐列同构的全齐设备照常通过——业务判定与放行面零变化。
//
// 全部临时库，零真实网络/零真实设备。
package configgen

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// n3CredDB 夹具：goldenDB + v2c 凭据 + 五台设备（id=1 未引用凭据；id=2 全齐副本底座
// ——悬空引用臂以其内存构造承载，FK 不可直插；id=3 全齐正控；id=4 缺 snmp_version 负控；
// id=5 缺采集归属负控）。除点名缺失列外逐列同值——证明触发面恰为被钉条件（业务判定零改）。
// 列清单与 plan_n3_status_test.go 同形。
func n3CredDB(t *testing.T) (*repo.DB, *Service) {
	t.Helper()
	db := goldenDB(t)
	ts := strconv.FormatInt(1735488000, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'n3-cred-v2c','snmp_v2c',x'00414243','gr●●●●n(len=7)','active',` + ts + `,` + ts + `)`,
		// 设备 1：credential_id NULL（本线点名：未引用凭据档案 6.1.2.1）；其余采集组列全齐
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'n3-cred-no-cred','127.0.0.21','v2c',NULL,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 2：采集组一次落全的合法形态副本底座——悬空引用臂以内存构造承载（FK 见下）；
		// 库行本身全齐，只作全齐同构参照，不参与触发
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'n3-cred-complete2','127.0.0.22','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 3：采集组一次落全的合法形态（正控——业务判定零变化）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(3,'n3-cred-complete','127.0.0.23','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 4：snmp_version NULL（负控—— 既有口径 device_profile_incomplete 维持）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(4,'n3-cred-no-snmpver','127.0.0.24',NULL,1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 5：collector_instance_id NULL（负控—— 既有口径 collector_missing 维持）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(5,'n3-cred-no-collector','127.0.0.25','v2c',1,1,NULL,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子 N3 凭据夹具: %v\nSQL: %s", err, q)
		}
	}
	return db, New(db, model.BaselineExporterVersion, nil)
}

// n3CredDevice 读设备档案（缺行即 Fatal）。
func n3CredDevice(t *testing.T, db *repo.DB, id int64) *model.Device {
	t.Helper()
	dev, err := db.GetDeviceFull(id)
	if err != nil || dev == nil {
		t.Fatalf("读设备 %d: %v", id, err)
	}
	return dev
}

// n3CredByID 按读凭据全表（planForDevice 第二参；不存在行返回 nil——臂 B 直库态形态）。
func n3CredByID(t *testing.T, db *repo.DB, id int64) *repo.CredentialFull {
	t.Helper()
	cred, err := db.GetCredentialFullByID(id)
	if err != nil {
		t.Fatalf("读凭据 %d: %v", id, err)
	}
	return cred
}

// TestPlanCredentialMissingIsNoCredentialValidationError422 钉①：credential_id NULL
// （6.1.2.1 凭据禁逐台散存）→ ValidationError{no_credential}（422 族）。修复前=裸 error
// 经 API 层 writeGenError 兜底 500 generate_failed（ N3 同族观察、 登记备查
// 未改口径）——真红对照。报文文案逐字维持（业务判定零改，只改口径）；Generate 端到端面
// 同一错误对象（API 面恒 422）。
func TestPlanCredentialMissingIsNoCredentialValidationError422(t *testing.T) {
	db, svc := n3CredDB(t)
	dev := n3CredDevice(t, db, 1)
	cred := n3CredByID(t, db, 1)
	if dev.CredentialID != nil || cred == nil {
		t.Fatalf("夹具失真：设备 1 credential_id 应为 NULL 且凭据 1 应在档")
	}
	_, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err == nil {
		t.Fatalf("未引用凭据档案（6.1.2.1）必须拒绝生成——凭据禁逐台散存")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("应为 ValidationError（422 族）而非裸 error（裸 error 经 API 兜底=修复前 500 generate_failed 口径， N3/ 备查）: %v", err)
	}
	if ve.Code != "no_credential" {
		t.Fatalf("错误码应为 no_credential（onboard.go/oidtest.go 同条件同码先例）: got=%q", ve.Code)
	}
	if !strings.Contains(ve.Message, "未引用凭据档案") || !strings.Contains(ve.Message, "凭据禁逐台散存") || !strings.Contains(ve.Message, "6.1.2.1") {
		t.Fatalf("报文文案应逐字维持（业务判定零改）: %q", ve.Message)
	}
	// Generate 端到端面：设备循环先于 resolveTarget/装配——同一 ValidationError 直达 API 面。
	_, err = svc.Generate(&Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1}}, repo.AuditActor{Name: "n3-cred-test"})
	if !errors.As(err, &ve) || ve.Code != "no_credential" {
		t.Fatalf("Generate 端到端应为同一 ValidationError 口径（非兜底 500）: %v", err)
	}
}

// TestPlanCredentialDanglingRefIsNoCredentialValidationError422 钉②：credential_id=99
// 悬空引用 → GetCredentialFullByID (nil,nil) → 同闸第二臂 credFull nil → 同码
// no_credential（触发条件逐字零改整闸包装，零第二套码）。悬空行直插被
// devices.credential_id 外键约束拦截（写侧闸的库层投影，repo/devices_write.go 422
// invalid_reference 同源）——以全齐档案内存构造（CredentialID=99+credFull=nil）走
// 同一 planForDevice 闸面钉住，业务判定面等价；并一手验证真实读档链对不存在 id
// 返回 (nil,nil)。
func TestPlanCredentialDanglingRefIsNoCredentialValidationError422(t *testing.T) {
	db, svc := n3CredDB(t)
	if n3CredByID(t, db, 99) != nil {
		t.Fatalf("夹具失真：凭据 99 应不存在（GetCredentialFullByID 返回 nil）")
	}
	// 全齐档案（设备 2）内存副本：仅置 CredentialID=99 悬空 + credFull=nil——
	// 除点名臂条件外逐字段同构（业务判定面等价）
	dev := *n3CredDevice(t, db, 2)
	credID := int64(99)
	dev.CredentialID = &credID
	if dev.CredentialID == nil || *dev.CredentialID != 99 {
		t.Fatalf("夹具失真：内存档案 credential_id 应为 99（悬空）")
	}
	_, err := svc.planForDevice(&dev, nil, model.GenEngineSnmpYml)
	if err == nil {
		t.Fatalf("悬空凭据引用必须拒绝生成（credFull nil 臂）")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "no_credential" {
		t.Fatalf("悬空引用臂应为同闸同码 no_credential（422 族，触发条件零拆分）: %v", err)
	}
	if !strings.Contains(ve.Message, "未引用凭据档案") || !strings.Contains(ve.Message, "6.1.2.1") {
		t.Fatalf("报文文案应逐字维持（业务判定零改）: %q", ve.Message)
	}
}

// TestPlanCredentialNegativeControlsStayExistingCodes 负控： 既有两码维持（同函数
// 相邻闸——本笔只改凭据缺失一处，零外溢零放宽；invalid_collect_tier 另由
// plan_n3_status_test.go 负控继续在包内跑）。
func TestPlanCredentialNegativeControlsStayExistingCodes(t *testing.T) {
	db, svc := n3CredDB(t)
	cred := n3CredByID(t, db, 1)
	dev4 := n3CredDevice(t, db, 4)
	if dev4.SnmpVersion != nil {
		t.Fatalf("夹具失真：设备 4 snmp_version 应为 NULL")
	}
	_, err := svc.planForDevice(dev4, cred, model.GenEngineSnmpYml)
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "device_profile_incomplete" {
		t.Fatalf("snmp_version 缺失既有口径应维持 device_profile_incomplete: %v", err)
	}
	dev5 := n3CredDevice(t, db, 5)
	if dev5.CollectorInstanceID != nil {
		t.Fatalf("夹具失真：设备 5 collector_instance_id 应为 NULL")
	}
	_, err = svc.planForDevice(dev5, cred, model.GenEngineSnmpYml)
	if !errors.As(err, &ve) || ve.Code != "collector_missing" {
		t.Fatalf("采集归属缺失既有口径应维持 collector_missing（/vmagent 同条件同码）: %v", err)
	}
}

// TestPlanCredentialCompleteDeviceStillPasses 正控：除点名缺失外逐列同构的全齐设备照常
// 通过 planForDevice（默认集模块数>0）——本笔只改错误包装口径，业务判定与放行面零变化。
func TestPlanCredentialCompleteDeviceStillPasses(t *testing.T) {
	db, svc := n3CredDB(t)
	dev := n3CredDevice(t, db, 3)
	cred := n3CredByID(t, db, 1)
	dp, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err != nil {
		t.Fatalf("全齐设备应照常通过（业务判定零改）: %v", err)
	}
	if len(dp.Modules) == 0 {
		t.Fatalf("全齐设备默认集不应为零模块")
	}
}

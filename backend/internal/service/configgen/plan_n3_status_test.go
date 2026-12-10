// plan_n3_status_test.go —— N3 状态码口径归一回归钉（，2026-11-16）：设备档案不完整
// （snmp_version 必填，6.1.1 采集组一次落全）与采集归属缺失（collector_instance_id，6.3.3）
// 两处业务校验原以裸 error 上抛 → API 层 writeGenError 兜底 500 generate_failed，与同族
// ValidationError（422）口径不一致（ 活体登记 N3，登记备查未改）。修复＝plan.go 两处
// 改 ValidationError 包装归一 422 族（业务判定零改：触发条件/报文文案/校验顺序逐字维持）：
//   - 档案不完整立码 device_profile_incomplete——同函数修复记录 #4（invalid_collect_tier）
//     「值非法≠必填缺失，精确报因 + ValidationError（422）」先例 + configedit ops.go
//     cred_map_incomplete 族命名先例（errUnprocessable→422）；
//   - 采集归属缺失复用同条件同码先例 vmagent.go collector_missing（6.3.3 同文「设备未设
//     采集归属——禁生成悬空抓取配置」，plan 层同条件提早在设备循环内拦）。
//
// 本文件钉（修复前①②真红 FAIL=裸 error 非 ValidationError；修复后全绿）：
//  1. 档案不完整 → ValidationError{device_profile_incomplete}（planForDevice 面 + Generate
//     端到端面——API writeGenError 对 ValidationError 恒 422，非兜底 500）；
//  2. 采集归属缺失 → ValidationError{collector_missing}（同双面）；
//  3. 负控：collect_tier 值非法既有口径 invalid_collect_tier 维持（同函数先例零放宽）；
//  4. 正控：除点名缺失外逐列同构的全齐设备照常通过——业务判定零变化。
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

// n3StatusDB 夹具：goldenDB + v2c 凭据 + 四台设备（id=1 档案缺 snmp_version；id=2 缺采集归属；
// id=3 全齐正控；id=4 collect_tier 值非法负控）。除点名缺失列外逐列同值——证明触发面恰为
// 被钉条件（业务判定零改）。列清单与 narrowDB 同形。
func n3StatusDB(t *testing.T) (*repo.DB, *Service) {
	t.Helper()
	db := goldenDB(t)
	ts := strconv.FormatInt(1735488000, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'n3-v2c','snmp_v2c',x'00414243','gr●●●●n(len=7)','active',` + ts + `,` + ts + `)`,
		// 设备 1：snmp_version NULL（N3 点名①：档案不完整）；其余采集组列全齐
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'n3-no-snmpver','127.0.0.11',NULL,1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 2：collector_instance_id NULL（N3 点名②：采集归属缺失）；其余全齐
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(2,'n3-no-collector','127.0.0.12','v2c',1,1,NULL,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 3：采集组一次落全的合法形态（正控——业务判定零变化）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(3,'n3-complete','127.0.0.13','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
		// 设备 4：collect_tier 值非法（负控——修复记录 #4 既有口径 invalid_collect_tier 维持）
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(4,'n3-bad-tier','127.0.0.14','v2c',1,1,1,'pull','junk','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子 N3 夹具: %v\nSQL: %s", err, q)
		}
	}
	return db, New(db, model.BaselineExporterVersion, nil)
}

// n3Device 读设备档案（缺行即 Fatal）。
func n3Device(t *testing.T, db *repo.DB, id int64) *model.Device {
	t.Helper()
	dev, err := db.GetDeviceFull(id)
	if err != nil || dev == nil {
		t.Fatalf("读设备 %d: %v", id, err)
	}
	return dev
}

// n3Cred 读凭据全表（planForDevice 第二参）。
func n3Cred(t *testing.T, db *repo.DB) *repo.CredentialFull {
	t.Helper()
	cred, err := db.GetCredentialFullByID(1)
	if err != nil || cred == nil {
		t.Fatalf("读凭据: %v", err)
	}
	return cred
}

// TestPlanDeviceProfileIncompleteIsValidationError422 钉①：snmp_version 必填缺失（6.1.1
// 采集组一次落全）→ ValidationError{device_profile_incomplete}（422 族）。修复前=裸 error
// 经 API 层 writeGenError 兜底 500 generate_failed（ N3 活体坐实口径）——真红对照。
// 报文文案逐字维持（业务判定零改，只改口径）；Generate 端到端面同一错误对象（API 面恒 422）。
func TestPlanDeviceProfileIncompleteIsValidationError422(t *testing.T) {
	db, svc := n3StatusDB(t)
	dev := n3Device(t, db, 1)
	cred := n3Cred(t, db)
	if dev.SnmpVersion != nil {
		t.Fatalf("夹具失真：设备 1 snmp_version 应为 NULL")
	}
	_, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err == nil {
		t.Fatalf("档案不完整（snmp_version 必填，6.1.1）必须拒绝生成——禁悬空计划")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("应为 ValidationError（422 族）而非裸 error（裸 error 经 API 兜底=修复前 500 generate_failed 口径， N3）: %v", err)
	}
	if ve.Code != "device_profile_incomplete" {
		t.Fatalf("错误码应为 device_profile_incomplete（422 族对应码）: got=%q", ve.Code)
	}
	if !strings.Contains(ve.Message, "档案不完整") || !strings.Contains(ve.Message, "snmp_version 必填") || !strings.Contains(ve.Message, "6.1.1") {
		t.Fatalf("报文文案应逐字维持（业务判定零改）: %q", ve.Message)
	}
	// Generate 端到端面：设备循环先于 resolveTarget/装配——同一 ValidationError 直达 API 面。
	_, err = svc.Generate(&Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1}}, repo.AuditActor{Name: "n3-test"})
	if !errors.As(err, &ve) || ve.Code != "device_profile_incomplete" {
		t.Fatalf("Generate 端到端应为同一 ValidationError 口径（非兜底 500）: %v", err)
	}
}

// TestPlanCollectorAttributionMissingIsCollectorMissing422 钉②：collector_instance_id 缺失
// （6.3.3）→ ValidationError{collector_missing}（422 族；复用 vmagent.go 同条件同码先例——
// 同一业务条件在引擎层已是 422，plan 层原裸 error 口径不一致= N3）。报文文案逐字维持；
// Generate 端到端面同一错误对象。
func TestPlanCollectorAttributionMissingIsCollectorMissing422(t *testing.T) {
	db, svc := n3StatusDB(t)
	dev := n3Device(t, db, 2)
	cred := n3Cred(t, db)
	if dev.CollectorInstanceID != nil {
		t.Fatalf("夹具失真：设备 2 collector_instance_id 应为 NULL")
	}
	_, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err == nil {
		t.Fatalf("采集归属缺失（6.3.3）必须拒绝生成——不生成悬空配置")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("应为 ValidationError（422 族）而非裸 error（裸 error 经 API 兜底=修复前 500 generate_failed 口径， N3）: %v", err)
	}
	if ve.Code != "collector_missing" {
		t.Fatalf("错误码应为 collector_missing（与 vmagent.go 同条件同码）: got=%q", ve.Code)
	}
	if !strings.Contains(ve.Message, "未设置采集归属") || !strings.Contains(ve.Message, "6.3.3") {
		t.Fatalf("报文文案应逐字维持（业务判定零改）: %q", ve.Message)
	}
	_, err = svc.Generate(&Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{2}}, repo.AuditActor{Name: "n3-test"})
	if !errors.As(err, &ve) || ve.Code != "collector_missing" {
		t.Fatalf("Generate 端到端应为同一 ValidationError 口径（非兜底 500）: %v", err)
	}
}

// TestPlanCollectTierInvalidStaysInvalidCollectTier 负控：collect_tier 值非法既有口径
// invalid_collect_tier 维持（修复记录 #4 同函数先例；本笔只改 N3 点名两处，零外溢）。
func TestPlanCollectTierInvalidStaysInvalidCollectTier(t *testing.T) {
	db, svc := n3StatusDB(t)
	dev := n3Device(t, db, 4)
	cred := n3Cred(t, db)
	if dev.CollectTier == model.CollectTierCore || dev.CollectTier == model.CollectTierAgg || dev.CollectTier == model.CollectTierAccess {
		t.Fatalf("夹具失真：设备 4 collect_tier 应为非法值")
	}
	_, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "invalid_collect_tier" {
		t.Fatalf("collect_tier 值非法既有口径应维持 invalid_collect_tier（422）: %v", err)
	}
}

// TestPlanCompleteDeviceStillPasses 正控：除点名缺失外逐列同构的全齐设备照常通过
// planForDevice（默认集模块数>0）——本笔只改错误包装口径，业务判定与放行面零变化。
func TestPlanCompleteDeviceStillPasses(t *testing.T) {
	db, svc := n3StatusDB(t)
	dev := n3Device(t, db, 3)
	cred := n3Cred(t, db)
	dp, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err != nil {
		t.Fatalf("全齐设备应照常通过（业务判定零改）: %v", err)
	}
	if len(dp.Modules) == 0 {
		t.Fatalf("全齐设备默认集不应为零模块")
	}
}

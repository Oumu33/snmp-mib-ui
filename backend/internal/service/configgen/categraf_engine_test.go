// categraf_engine_test.go —— engine=categraf 生成链选版放行回归（修复记录：恒 422「组件不存在:
// categraf」，fulltest-web #2 / fulltest-mib #5 同项）：categraf 定版不入组件注册表（禁造组件
// 记录，external_generation_target 载体），旧实现对组件行缺失一律 invalid_reference → 生成链
// 死路。定版口径：无 version_id 按零锁版放行（调用注记显形）；带 version_id 如实拒绝（定版
// 无可钉之版，禁静默忽略——选版即生效给了即校验）；注册表引擎组件行缺失仍保持 invalid_
// reference（登记面损坏不静默）。
package configgen

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// categrafGenDB 生成链回归夹具库（goldenDB 已含 host1 + snmp-exporter 组件/实例 id=1，
// 刻意不含 categraf 组件行——注册表现状即定版口径）。
func categrafGenDB(t *testing.T) *repo.DB {
	t.Helper()
	db := goldenDB(t)
	ts := strconv.FormatInt(1735488000, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		   VALUES(1,'golden-v2c','snmp_v2c',x'00414243','gr●●●●n(len=7)','active',` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'testbed-switch-01','127.0.0.1','v2c',1,1,1,'pull','access','switch',161,'unknown','incomplete',
		   ` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子设备/凭据: %v\nSQL: %s", err, q)
		}
	}
	return db
}

func categrafGenReq() *Request {
	return &Request{Engine: model.GenEngineCategraf, DeviceIDs: []int64{1},
		ExternalTarget: &struct {
			FilePath string `json:"file_path"`
			Format   string `json:"format"`
		}{FilePath: "conf/input.snmp/snmp.toml", Format: "toml"}}
}

// TestCategrafGenerateWithoutVersionID 组件行不存在 + 无 version_id → 零锁版放行：
// 生成真落 draft 版本、注记显形「不在组件注册表」、产物含凭据引用记法；重复生成幂等。
func TestCategrafGenerateWithoutVersionID(t *testing.T) {
	svc, _ := categrafGenSvc(t)
	res, err := svc.Generate(categrafGenReq(), repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("categraf 无 version_id 生成应放行（定版不入注册表，零锁版）: %v", err)
	}
	if res.Version == nil || !res.Created {
		t.Fatalf("应真落新 draft 版本，实得 version=%v created=%v", res.Version, res.Created)
	}
	if res.Version.Status != model.CVStatusGenerated {
		t.Fatalf("生成只产 draft（status=generated），实得 %s", res.Version.Status)
	}
	noteHit := false
	for _, n := range res.Notes {
		if strings.Contains(n, "categraf 不在组件注册表") && strings.Contains(n, "零锁版") {
			noteHit = true
		}
	}
	if !noteHit {
		t.Fatalf("零锁版注记应显形（不在组件注册表口径），notes=%v", res.Notes)
	}
	if !strings.Contains(string(res.Artifact), "cred://") {
		t.Fatalf("产物应含凭据引用记法 cred://\n%s", res.Artifact)
	}
	res2, err := svc.Generate(categrafGenReq(), repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("重复生成应幂等: %v", err)
	}
	if res2.Created || res2.Version.ID != res.Version.ID {
		t.Fatalf("同内容应幂等返回既有版本: created=%v id=%d vs %d", res2.Created, res2.Version.ID, res.Version.ID)
	}
}

// TestCategrafGenerateWithVersionIDRejected 组件行不存在 + 传 version_id → invalid_reference
// 精确报因（定版无可钉之版；禁静默忽略入参——选版即生效给了即校验）。
func TestCategrafGenerateWithVersionIDRejected(t *testing.T) {
	svc, db := categrafGenSvc(t)
	verID := seedLockedVersion(t, db, 1, model.BaselineExporterVersion) // 版本行真实存在（归属 snmp-exporter）——拒绝只因 categraf 无组件行可挂
	req := categrafGenReq()
	req.VersionID = &verID
	_, err := svc.Generate(req, repo.AuditActor{Name: "t"})
	if err == nil {
		t.Fatalf("categraf 传 version_id 必须拒绝（定版无可钉之版）")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "invalid_reference" {
		t.Fatalf("错误类型不符（应 invalid_reference）: %v", err)
	}
	if !strings.Contains(ve.Message, "不在注册表") || !strings.Contains(ve.Message, "不得传 version_id") {
		t.Fatalf("报因应精确（不在注册表/不得传 version_id）: %s", ve.Message)
	}
}

// TestRegistryEngineMissingComponentRowStaysInvalid 注册表引擎（snmp_yml）组件行缺失（登记面
// 损坏）必须保持 invalid_reference——放行只限定版不入注册表的 categraf，不静默吞登记面损坏。
func TestRegistryEngineMissingComponentRowStaysInvalid(t *testing.T) {
	svc, db := categrafGenSvc(t)
	for _, q := range []string{ // 外键序：device→instance→component；resolveComponentVersion 在设备计划前执行，无设备不影响判定
		`DELETE FROM devices WHERE id=1`,
		`DELETE FROM component_instances WHERE id=1`,
		`DELETE FROM components WHERE id=1`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("删组件行夹具: %v\nSQL: %s", err, q)
		}
	}
	_, err := svc.Generate(&Request{Engine: model.GenEngineSnmpYml, DeviceIDs: []int64{1}},
		repo.AuditActor{Name: "t"})
	if err == nil {
		t.Fatalf("注册表引擎组件行缺失必须拒绝（登记面损坏不静默）")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "invalid_reference" || !strings.Contains(ve.Message, "组件不存在") {
		t.Fatalf("错误类型/报因不符（应 invalid_reference 组件不存在）: %v", err)
	}
}

func categrafGenSvc(t *testing.T) (*Service, *repo.DB) {
	t.Helper()
	db := categrafGenDB(t)
	return New(db, model.BaselineExporterVersion, nil), db
}

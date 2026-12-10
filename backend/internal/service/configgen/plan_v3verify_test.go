// plan_v3verify_test.go —— v3_verifications.exporter_version 归一修复回归钉（N1 跟进 ，2026-11-17）：
// 登记行以登记人传入形态入库（存量 v 形「v0.31.0」），钉版面 s.ExporterVersion 取库面 canonical
// 字面「0.31.0」（VS-5），基线缺省面又是官方 tag 形「v0.31.0」——裸串比对两方向恒失配 → verified
// 推导与逐型号参数修正永不命中，落待验证标红（ §7 未验项第一条）。修复＝比对双方
// repo.CanonicalVersion 归一（plan.go buildAuthPlan）＋登记入库归一（repo/v3verify.go）。
// 本文件钉：
//  1. 存量 v 形登记行 × canonical 钉版字面 → 修正命中（修复前恒失配＝缺陷面本体）；
//  2. canonical 登记行 × 基线缺省 v 形 → 修正命中（归一双向）；
//  3. 登记入口传官方 tag 形 → 入库归一后比对命中（两处归一闭环）；
//  4. 矩阵外版本登记行（0.29.0）→ 修正不命中（待验证路径不变，拦截语义零放宽）；
//  5. 矩阵外版本装配仍被 CheckVersionCompat 拦截（version_pending_matrix 负控）。
//
// 全部临时库，零真实网络/零真实设备。
package configgen

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// v3VerifyDB 归一修复夹具：goldenDB + snmp_v3 凭据（v3 参数组七列）+ v3 设备（型号/固件与
// 登记行对齐）。列清单与 narrowDB 同形。
func v3VerifyDB(t *testing.T) (*repo.DB, *model.Device, *repo.CredentialFull) {
	t.Helper()
	db := goldenDB(t)
	ts := strconv.FormatInt(1735488000, 10)
	for _, q := range []string{
		`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,
		   v3_security_level,v3_auth_protocol,v3_auth_passphrase_ref,v3_priv_protocol,v3_priv_passphrase_ref,
		   v3_username,v3_context,created_at,updated_at)
		   VALUES(1,'v3-cred','snmp_v3',x'00414243','gr●●●●n(len=7)','active',
		   'authPriv','SHA-256','cred://1#auth','AES-128','cred://1#priv','monitoring','',
		   ` + ts + `,` + ts + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,snmp_version,credential_id,host_id,collector_instance_id,data_mode,
		   collect_tier,device_type,model,firmware,port,status,onboarding_status,created_at,updated_at)
		   VALUES(1,'v3-switch-01','127.0.0.1','v3',1,1,1,'pull','access','switch','FT-SW01','fw-1.0',
		   161,'unknown','incomplete',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子 v3 凭据/设备: %v\nSQL: %s", err, q)
		}
	}
	dev, err := db.GetDeviceFull(1)
	if err != nil || dev == nil {
		t.Fatalf("读设备: %v", err)
	}
	cred, err := db.GetCredentialFullByID(1)
	if err != nil || cred == nil {
		t.Fatalf("读凭据: %v", err)
	}
	return db, dev, cred
}

// registerV3Row 走登记入口（CreateV3VerificationWithAudit）插 verified 行——修复后入口即归一。
// tested_params 带 auth_protocol=SHA（异于凭据基准 SHA-256），修正命中可观测。
func registerV3Row(t *testing.T, db *repo.DB, exporterVersion string) int64 {
	t.Helper()
	raw := `{"security_level":"authPriv","auth_protocol":"SHA","priv_protocol":"AES-128"}`
	id, err := db.CreateV3VerificationWithAudit(model.V3Verification{
		Model: "FT-SW01", Firmware: "fw-1.0", ExporterVersion: exporterVersion,
		TestedParams: json.RawMessage(raw), Result: model.V3ResultVerified,
		EvidenceRef: "/unit-pin",
	}, repo.AuditActor{Name: "-test"})
	if err != nil {
		t.Fatalf("登记 v3 实测行(%s): %v", exporterVersion, err)
	}
	return id
}

// seedLegacyVFormRow 存量 v 形登记行直插（绕过登记入口，模拟修复前以传入形态入库的存量数据）。
func seedLegacyVFormRow(t *testing.T, db *repo.DB) {
	t.Helper()
	ts := int64(1735488000)
	_, err := db.Exec(`INSERT INTO v3_verifications(model,firmware,exporter_version,tested_params,result,tested_at,created_at)
	    VALUES('FT-SW01','fw-1.0','v0.31.0','{"security_level":"authPriv","auth_protocol":"SHA","priv_protocol":"AES-128"}','verified',?,?)`, ts, ts)
	if err != nil {
		t.Fatalf("直插存量 v 形登记行: %v", err)
	}
}

// assertV3Corrected 共断言：v3 状态推导 verified（型号级，与版本字面无关）＋修正来源落位＋
// tested_params 修正真落（auth_protocol SHA-256→SHA）。
func assertV3Corrected(t *testing.T, ap *AuthPlan) {
	t.Helper()
	if ap.V3Status != model.V3StatusVerified {
		t.Fatalf("v3 状态推导应 verified（同型号 verified 登记在场）: %q", ap.V3Status)
	}
	if ap.CorrectedBy == "" || !strings.Contains(ap.CorrectedBy, "v3_verifications#") {
		t.Fatalf("登记行归一后应命中修正来源（修复前恒失配落待验证）: CorrectedBy=%q", ap.CorrectedBy)
	}
	if ap.AuthProtocol != "SHA" {
		t.Fatalf("tested_params 修正应落位（auth_protocol SHA-256→SHA）: %q", ap.AuthProtocol)
	}
}

// TestPlanV3LegacyVFormRowMatchesCanonicalVersion 缺陷面本体钉：存量 v 形「v0.31.0」登记行 ×
// VS-5 钉版库面 canonical 字面「0.31.0」——修复前裸串比对恒失配 → 修正永不命中。
func TestPlanV3LegacyVFormRowMatchesCanonicalVersion(t *testing.T) {
	db, dev, cred := v3VerifyDB(t)
	seedLegacyVFormRow(t, db)
	svc := New(db, "0.31.0", nil) // 钉版形态：s.ExporterVersion=库面 canonical 字面
	ap, err := svc.buildAuthPlan(dev, cred)
	if err != nil {
		t.Fatalf("buildAuthPlan: %v", err)
	}
	assertV3Corrected(t, ap)
}

// TestPlanV3CanonicalRowMatchesBaselineTagForm 归一双向钉：canonical 登记行「0.31.0」× 基线
// 缺省面官方 tag 形「v0.31.0」（New(db,"",nil) → model.BaselineExporterVersion）——反方向
// 裸串失配同样消除。
func TestPlanV3CanonicalRowMatchesBaselineTagForm(t *testing.T) {
	db, dev, cred := v3VerifyDB(t)
	registerV3Row(t, db, "0.31.0")
	svc := New(db, "", nil) // 基线缺省：model.BaselineExporterVersion（v0.31.0）
	ap, err := svc.buildAuthPlan(dev, cred)
	if err != nil {
		t.Fatalf("buildAuthPlan: %v", err)
	}
	assertV3Corrected(t, ap)
}

// TestPlanV3RegisteredTagFormRowMatches 两处归一闭环钉：登记入口传官方 tag 形「v0.31.0」→
// 入库归一 canonical 形 → 比对面（canonical 钉版字面）命中。
func TestPlanV3RegisteredTagFormRowMatches(t *testing.T) {
	db, dev, cred := v3VerifyDB(t)
	registerV3Row(t, db, "v0.31.0")
	svc := New(db, "0.31.0", nil)
	ap, err := svc.buildAuthPlan(dev, cred)
	if err != nil {
		t.Fatalf("buildAuthPlan: %v", err)
	}
	assertV3Corrected(t, ap)
}

// TestPlanV3OutOfMatrixRowStaysUncorrected 矩阵外仍待验证：0.29.0 登记行对 0.31.0 面归一后
// 依旧失配 → 修正不命中（CorrectedBy 空、凭据基准参数不被覆盖）——待验证路径零放宽。
func TestPlanV3OutOfMatrixRowStaysUncorrected(t *testing.T) {
	db, dev, cred := v3VerifyDB(t)
	registerV3Row(t, db, "0.29.0")
	svc := New(db, "0.31.0", nil)
	ap, err := svc.buildAuthPlan(dev, cred)
	if err != nil {
		t.Fatalf("buildAuthPlan: %v", err)
	}
	if ap.CorrectedBy != "" {
		t.Fatalf("矩阵外版本登记行不得命中修正（待验证路径零放宽）: %q", ap.CorrectedBy)
	}
	if ap.AuthProtocol != "SHA-256" || ap.PrivProtocol != "AES-128" {
		t.Fatalf("凭据基准参数不得被矩阵外登记行覆盖: auth=%q priv=%q", ap.AuthProtocol, ap.PrivProtocol)
	}
}

// TestPlanV3OutOfMatrixAssemblyStillIntercepted 负控：矩阵外版本（即使登记行在场）装配仍被
// CheckVersionCompat 拦截（version_pending_matrix； 修复语义零放宽）。
func TestPlanV3OutOfMatrixAssemblyStillIntercepted(t *testing.T) {
	db, dev, cred := v3VerifyDB(t)
	registerV3Row(t, db, "v0.29.0")
	svc := New(db, "v0.29.0", nil)
	dp, err := svc.planForDevice(dev, cred, model.GenEngineSnmpYml)
	if err != nil {
		t.Fatalf("planForDevice: %v", err)
	}
	_, _, err = svc.assembleSnmpYml([]*DevicePlan{dp})
	if err == nil {
		t.Fatal("矩阵外版本装配必须被拦截（version_pending_matrix）")
	}
	var ve *ValidationError
	if !errors.As(err, &ve) || ve.Code != "version_pending_matrix" {
		t.Fatalf("拦截码不符（应 version_pending_matrix）: %v", err)
	}
}

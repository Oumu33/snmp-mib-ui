// v3verify_test.go —— 修复记录 #1 回归：tested_params 为 TEXT 列，驱动回 string；
// 直扫 *json.RawMessage 首行即 Scan 失败（列表 500）。钉死「登记一条后列表仍 200 且 JSON 原样回读」。
package repo

import (
	"encoding/json"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func TestListV3VerificationsScanTestedParams(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}
	raw := `{"security_level":"authPriv","auth_protocol":"SHA","priv_protocol":"AES-128"}`
	id, err := db.CreateV3VerificationWithAudit(model.V3Verification{
		Model: "FT-SW01", Firmware: "v1.0", ExporterVersion: "v0.31.0",
		TestedParams: json.RawMessage(raw), Result: model.V3ResultVerified, EvidenceRef: "fix-web1/regression-01",
	}, actor)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if id == 0 {
		t.Fatal("expected row id > 0")
	}
	rows, err := db.ListV3Verifications("")
	if err != nil {
		t.Fatalf("list after first registration must not fail: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("want 1 row, got %d", len(rows))
	}
	if string(rows[0].TestedParams) != raw {
		t.Fatalf("tested_params roundtrip mismatch:\n got: %s\nwant: %s", rows[0].TestedParams, raw)
	}
	if rows[0].Model != "FT-SW01" || rows[0].Firmware != "v1.0" || rows[0].Result != model.V3ResultVerified {
		t.Fatalf("row fields mismatch: %+v", rows[0])
	}
	if rows[0].TestedAt == 0 || rows[0].CreatedAt == 0 {
		t.Fatalf("timestamps not filled: %+v", rows[0])
	}
	byModel, err := db.ListV3Verifications("FT-SW01")
	if err != nil || len(byModel) != 1 {
		t.Fatalf("model filter: %v, %d rows", err, len(byModel))
	}
	if none, err := db.ListV3Verifications("NO-SUCH-MODEL"); err != nil || len(none) != 0 {
		t.Fatalf("no-hit filter: %v, %d rows", err, len(none))
	}
}

// TestCreateV3VerificationNormalizesExporterVersion（N1 跟进修复 ，2026-11-17）登记面归一钉：
// 官方 release tag 形「v0.31.0」入库即归一为 canonical「0.31.0」（与种子归一「修复一」同口径，
// 版本库台账单一前缀规则）；canonical 形原样入库零变化；空白串归一后为空 → 三要素必填拦截
// （校验零放宽）。修复前登记行以传入形态入库（v 形），与库面 canonical 钉版字面裸串比对恒失配
// → verified 推导落待验证标红（ §7 未验项第一条缺陷面）。
func TestCreateV3VerificationNormalizesExporterVersion(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "-normalize-test"}
	raw := `{"security_level":"authPriv","auth_protocol":"SHA","priv_protocol":"AES-128"}`
	reg := func(ver string) {
		t.Helper()
		id, err := db.CreateV3VerificationWithAudit(model.V3Verification{
			Model: "FT-SW01", Firmware: "v1.0", ExporterVersion: ver,
			TestedParams: json.RawMessage(raw), Result: model.V3ResultVerified, EvidenceRef: "/unit-pin",
		}, actor)
		if err != nil {
			t.Fatalf("登记 %q: %v", ver, err)
		}
		if id == 0 {
			t.Fatalf("登记 %q: expected row id > 0", ver)
		}
	}
	reg("v0.31.0") // 官方 tag 形 → 入库归一
	reg("0.31.0")  // canonical 形 → 原样
	rows, err := db.ListV3Verifications("")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("want 2 rows, got %d", len(rows))
	}
	for _, r := range rows {
		if r.ExporterVersion != "0.31.0" {
			t.Fatalf("登记行 exporter_version 应为 canonical 形 0.31.0（v 形入库即归一）: got %q", r.ExporterVersion)
		}
	}
	if _, err := db.CreateV3VerificationWithAudit(model.V3Verification{
		Model: "FT-SW01", Firmware: "v1.0", ExporterVersion: "   ",
		TestedParams: json.RawMessage(raw), Result: model.V3ResultVerified, EvidenceRef: "/blank",
	}, actor); err == nil {
		t.Fatal("空白串归一后为空，应落三要素必填拦截（校验零放宽）")
	}
}

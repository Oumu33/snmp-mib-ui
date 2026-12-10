// credential_rotation_test.go —— 凭据状态化轮换状态机单测（SPEC 6.1.2 第 4 条）。
// 钉死硬门：未实测拒切换、实测未过拒切换、实测过可切换且档案值真换、回退恢复旧值、
// 确认删旧后旧值密文销毁且不可再回退、同档案并行轮换单拒绝、取消后可重开。
package repo

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
)

func rotationTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(filepath.Join(t.TempDir(), "rotation.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func identityEncrypt(b []byte) ([]byte, error) { return append([]byte(nil), b...), nil }

var rotationActor = AuditActor{Name: "tester"}

func mustRotationCred(t *testing.T, db *DB, secret string) int64 {
	t.Helper()
	id, err := db.CreateCredential(identityEncrypt, model.CredentialWriteParams{
		Name: "rot-cred", Kind: model.CredentialKindSNMPv2c, Secret: secret,
	}, rotationActor)
	if err != nil {
		t.Fatalf("建档: %v", err)
	}
	return id
}

func mustStartRotation(t *testing.T, db *DB, credID int64, newSecret string) *RotationRow {
	t.Helper()
	r, err := db.CreateRotation(identityEncrypt, credID, newSecret, model.RotationV3Params{}, rotationActor)
	if err != nil {
		t.Fatalf("发起轮换: %v", err)
	}
	if r.Status != model.RotationStatusPendingTest {
		t.Fatalf("发起后状态应为 pending_test，实得 %s", r.Status)
	}
	return r
}

func credSecret(t *testing.T, db *DB, credID int64) string {
	t.Helper()
	full, err := db.GetCredentialFullByID(credID)
	if err != nil || full == nil {
		t.Fatalf("取档案: %v nil=%v", err, full == nil)
	}
	return string(full.SecretEnc)
}

func TestRotationSwitchGateRequiresTested(t *testing.T) {
	db := rotationTestDB(t)
	credID := mustRotationCred(t, db, "old-community")
	r := mustStartRotation(t, db, credID, "new-community")

	// 未实测：切换被拒，且档案值不动
	if _, err := db.SwitchRotation(r.ID, rotationActor); !errors.Is(err, ErrRotationState) {
		t.Fatalf("未实测切换应被状态门拒，实得 err=%v", err)
	}
	if got := credSecret(t, db, credID); got != "old-community" {
		t.Fatalf("被拒后档案值应仍为旧值，实得 %q", got)
	}

	// 实测未过：仍拒切换
	r2, err := db.RecordRotationTest(r.ID, model.CheckAuthFailed, json.RawMessage(`{"worst":"auth_failed"}`), rotationActor)
	if err != nil {
		t.Fatalf("记账实测: %v", err)
	}
	if r2.Status != model.RotationStatusTestFailed {
		t.Fatalf("实测未过状态应为 test_failed，实得 %s", r2.Status)
	}
	if _, err := db.SwitchRotation(r.ID, rotationActor); !errors.Is(err, ErrRotationState) {
		t.Fatalf("实测未过切换应被拒，实得 err=%v", err)
	}
	if got := credSecret(t, db, credID); got != "old-community" {
		t.Fatalf("档案值应仍为旧值，实得 %q", got)
	}
}

func TestRotationSwitchAndRollback(t *testing.T) {
	db := rotationTestDB(t)
	credID := mustRotationCred(t, db, "old-community")
	r := mustStartRotation(t, db, credID, "new-community")

	r, err := db.RecordRotationTest(r.ID, model.CheckOK, json.RawMessage(`{"worst":"ok"}`), rotationActor)
	if err != nil || r.Status != model.RotationStatusTested {
		t.Fatalf("实测通过应进 tested: status=%v err=%v", r.Status, err)
	}
	r, err = db.SwitchRotation(r.ID, rotationActor)
	if err != nil {
		t.Fatalf("切换: %v", err)
	}
	if r.Status != model.RotationStatusSwitched {
		t.Fatalf("切换后状态应为 switched，实得 %s", r.Status)
	}
	if r.RollbackDeadline == nil || r.SwitchedAt == nil || *r.RollbackDeadline-*r.SwitchedAt != model.RotationRollbackWindowMS {
		t.Fatalf("回退窗口应为切换时刻+24h: switched=%v deadline=%v", r.SwitchedAt, r.RollbackDeadline)
	}
	if got := credSecret(t, db, credID); got != "new-community" {
		t.Fatalf("切换后档案应为新值，实得 %q", got)
	}
	if string(r.OldSecretEnc) != "old-community" {
		t.Fatalf("旧值快照应保留旧值密文，实得 %q", string(r.OldSecretEnc))
	}

	// 回退：档案恢复旧值，单终结，新值密文清除
	r, err = db.RollbackRotation(r.ID, rotationActor)
	if err != nil {
		t.Fatalf("回退: %v", err)
	}
	if r.Status != model.RotationStatusRolledBack {
		t.Fatalf("回退后状态应为 rolled_back，实得 %s", r.Status)
	}
	if got := credSecret(t, db, credID); got != "old-community" {
		t.Fatalf("回退后档案应恢复旧值，实得 %q", got)
	}
	if r.NewSecretEnc != nil {
		t.Fatalf("回退后新值密文应清除，实得 %q", string(r.NewSecretEnc))
	}
}

func TestRotationCompleteDeletesOld(t *testing.T) {
	db := rotationTestDB(t)
	credID := mustRotationCred(t, db, "old-community")
	r := mustStartRotation(t, db, credID, "new-community")
	if _, err := db.RecordRotationTest(r.ID, model.CheckOK, json.RawMessage(`{}`), rotationActor); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SwitchRotation(r.ID, rotationActor); err != nil {
		t.Fatal(err)
	}
	r, err := db.CompleteRotation(r.ID, rotationActor)
	if err != nil {
		t.Fatalf("确认删旧: %v", err)
	}
	if r.Status != model.RotationStatusCompleted || r.CompletedAt == nil {
		t.Fatalf("完成后应为 completed 且有 completed_at: %+v", r.CredentialRotation)
	}
	if r.OldSecretEnc != nil {
		t.Fatalf("确认删旧后旧值密文应销毁，实得 %q", string(r.OldSecretEnc))
	}
	if got := credSecret(t, db, credID); got != "new-community" {
		t.Fatalf("完成后档案应保持新值，实得 %q", got)
	}
	// 终态后回退被拒
	if _, err := db.RollbackRotation(r.ID, rotationActor); !errors.Is(err, ErrRotationState) {
		t.Fatalf("completed 后回退应被拒，实得 err=%v", err)
	}
}

func TestRotationParallelAndCancel(t *testing.T) {
	db := rotationTestDB(t)
	credID := mustRotationCred(t, db, "old-community")
	r := mustStartRotation(t, db, credID, "new-community")

	// 同档案已有进行中轮换单：再发起被拒
	if _, err := db.CreateRotation(identityEncrypt, credID, "third", model.RotationV3Params{}, rotationActor); !errors.Is(err, ErrRotationState) {
		t.Fatalf("并行轮换单应被拒，实得 err=%v", err)
	}
	// 取消后草稿密文清除、档案不动、可重新发起
	r, err := db.CancelRotation(r.ID, rotationActor)
	if err != nil {
		t.Fatalf("取消: %v", err)
	}
	if r.Status != model.RotationStatusCancelled || r.NewSecretEnc != nil {
		t.Fatalf("取消后应为 cancelled 且草稿密文清除: status=%s enc=%q", r.Status, string(r.NewSecretEnc))
	}
	if got := credSecret(t, db, credID); got != "old-community" {
		t.Fatalf("取消后档案应仍为旧值，实得 %q", got)
	}
	_ = mustStartRotation(t, db, credID, "new-community-2")
}

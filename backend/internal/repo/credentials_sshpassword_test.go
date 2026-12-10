// credentials_sshpassword_test.go —— round3：ssh_password 建档 / 改档（口令必填、只存掩码、审计不含口令值）。
package repo

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func fakeEncrypt(b []byte) ([]byte, error) { return append([]byte("enc:"), b...), nil }

func TestCreateCredentialSSHPassword(t *testing.T) {
	db := openTestDB(t)
	actor := AuditActor{Name: "tester"}

	if _, err := db.CreateCredential(fakeEncrypt, model.CredentialWriteParams{Name: "pw-empty", Kind: model.CredentialKindSSHPassword}, actor); err == nil {
		t.Fatal("ssh_password 口令为空应拒绝建档")
	}
	const pw = "unit-test-only-pw"
	id, err := db.CreateCredential(fakeEncrypt, model.CredentialWriteParams{Name: "ubuntu-root", Kind: model.CredentialKindSSHPassword, Secret: pw}, actor)
	if err != nil {
		t.Fatalf("ssh_password 建档失败: %v", err)
	}
	full, err := db.GetCredentialFullByID(id)
	if err != nil || full == nil {
		t.Fatalf("读回失败: %v", err)
	}
	if full.Kind != model.CredentialKindSSHPassword || string(full.SecretEnc) != "enc:"+pw {
		t.Fatalf("kind/密文不符: kind=%s", full.Kind)
	}
	if strings.Contains(full.SecretMasked, pw) || full.SecretMasked == "" {
		t.Fatalf("掩码不应含口令原文: %q", full.SecretMasked)
	}
	var detail string
	if err := db.QueryRow(`SELECT COALESCE(detail,'') FROM audit_log WHERE target_type=? AND target_id=? ORDER BY id DESC LIMIT 1`,
		model.AuditTargetCredential, itoa(id)).Scan(&detail); err != nil {
		t.Fatalf("建档审计缺失: %v", err)
	}
	if strings.Contains(detail, pw) {
		t.Fatal("审计 detail 不许含口令原文")
	}

	ok, err := db.UpdateCredential(fakeEncrypt, id, model.CredentialWriteParams{Name: "ubuntu-root", Kind: model.CredentialKindSSHPassword, Secret: "__unchanged__"}, actor)
	if err != nil || !ok {
		t.Fatalf("改档（口令不变）失败: %v", err)
	}
	full2, _ := db.GetCredentialFullByID(id)
	if string(full2.SecretEnc) != "enc:"+pw {
		t.Fatal("口令留空改档不应改变密文")
	}
}

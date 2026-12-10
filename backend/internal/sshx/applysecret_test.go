// applysecret_test.go —— round3：凭据材料填充（私钥 / 口令互斥）。纯内存单测，无网络。
package sshx

import "testing"

func TestApplyCredentialSecret(t *testing.T) {
	cfg := DialConfig{Password: "stale"}
	ApplyCredentialSecret(&cfg, false, []byte("PEM-BYTES"))
	if string(cfg.PrivateKeyPEM) != "PEM-BYTES" || cfg.Password != "" {
		t.Fatalf("私钥档案应填 PrivateKeyPEM 并清口令, 得 pem=%q pw=%q", cfg.PrivateKeyPEM, cfg.Password)
	}
	ApplyCredentialSecret(&cfg, true, []byte("pw-value"))
	if cfg.Password != "pw-value" || cfg.PrivateKeyPEM != nil {
		t.Fatalf("口令档案应填 Password 并清私钥, 得 pem=%q pw=%q", cfg.PrivateKeyPEM, cfg.Password)
	}
}

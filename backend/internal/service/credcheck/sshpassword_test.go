// sshpassword_test.go —— round3 ssh_password 凭据：支持面、进程内真 SSH 口令认证检活、自动目标解析。
// 测试口令为本文件内的假值，与任何真实主机无关。
package credcheck

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/sshx"
)

const testGoodPassword = "unit-test-only-pw"

// startPasswordSSHServer 进程内 SSH 服务端：只接受 root / testGoodPassword 口令认证。
func startPasswordSSHServer(t *testing.T) (addr, hostFP string) {
	t.Helper()
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := gossh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &gossh.ServerConfig{
		PasswordCallback: func(c gossh.ConnMetadata, pw []byte) (*gossh.Permissions, error) {
			if c.User() == "root" && string(pw) == testGoodPassword {
				return nil, nil
			}
			return nil, errAuth
		},
	}
	cfg.AddHostKey(hostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				_, chans, reqs, err := gossh.NewServerConn(conn, cfg)
				if err != nil {
					return
				}
				go gossh.DiscardRequests(reqs)
				for ch := range chans {
					_ = ch.Reject(gossh.Prohibited, "check-only")
				}
			}(conn)
		}
	}()
	return ln.Addr().String(), sshx.FingerprintOf(hostSigner.PublicKey())
}

func TestSSHPasswordKindConstants(t *testing.T) {
	if model.CredentialKindSSHPassword != "ssh_password" {
		t.Fatalf("kind 词值被改动: %q（前端与库内既有值依赖此串）", model.CredentialKindSSHPassword)
	}
	if !model.IsSSHCredentialKind(model.CredentialKindSSHPassword) || !model.IsSSHCredentialKind(model.CredentialKindDeviceSSH) {
		t.Fatal("ssh_password / device_config_ssh 都应判为 SSH 类凭据")
	}
	if model.IsSSHCredentialKind(model.CredentialKindSNMPv2c) || model.IsSSHCredentialKind(model.CredentialKindAPIToken) {
		t.Fatal("SNMP / api_token 不应判为 SSH 类凭据")
	}
	if ok, _ := Supported(model.CredentialKindSSHPassword); !ok {
		t.Fatal("ssh_password 应支持巡检")
	}
}

func TestCheckSSHPasswordTarget(t *testing.T) {
	addr, fp := startPasswordSSHServer(t)
	host, port := splitAddr(t, addr)

	cls, note := checkSSHPasswordTarget(Target{Type: "adhoc", IP: host, Port: port, SSHUser: "root"}, []byte(testGoodPassword))
	if cls != model.CheckOK || !strings.Contains(note, "未与平台登记比对") {
		t.Errorf("正确口令应 ok+未比对注记, 得 %s %q", cls, note)
	}
	cls, note = checkSSHPasswordTarget(Target{Type: "host", IP: host, Port: port, SSHUser: "root", Fingerprint: fp}, []byte(testGoodPassword))
	if cls != model.CheckOK || note != "" {
		t.Errorf("正确口令+指纹一致应 ok 无注记, 得 %s %q", cls, note)
	}
	cls, note = checkSSHPasswordTarget(Target{Type: "adhoc", IP: host, Port: port, SSHUser: "root"}, []byte("wrong"))
	if cls != model.CheckAuthFailed || !strings.Contains(note, "口令") {
		t.Errorf("错误口令应 auth_failed 且注记写明口令, 得 %s %q", cls, note)
	}
	if strings.Contains(note, "wrong") || strings.Contains(note, testGoodPassword) {
		t.Errorf("注记不许携带口令值: %q", note)
	}
	cls, _ = checkSSHPasswordTarget(Target{Type: "adhoc", IP: host, Port: port, SSHUser: "admin"}, []byte(testGoodPassword))
	if cls != model.CheckAuthFailed {
		t.Errorf("错误用户应 auth_failed, 得 %s", cls)
	}
	cls, _ = checkSSHPasswordTarget(Target{Type: "adhoc", IP: host, Port: port, SSHUser: "root"}, nil)
	if cls != model.CheckAuthFailed {
		t.Errorf("空口令应 auth_failed, 得 %s", cls)
	}
	cls, _ = checkSSHPasswordTarget(Target{Type: "adhoc", IP: "127.0.0.1", Port: 1, SSHUser: "root"}, []byte(testGoodPassword))
	if cls != model.CheckTimeoutUnreach {
		t.Errorf("不可达应 timeout_unreachable, 得 %s", cls)
	}
}

func TestCheckTargetsDispatchesSSHPassword(t *testing.T) {
	addr, _ := startPasswordSSHServer(t)
	host, port := splitAddr(t, addr)
	results, worst, err := CheckTargets(model.Credential{ID: 8, Kind: model.CredentialKindSSHPassword}, []byte(testGoodPassword),
		[]Target{{Type: "adhoc", Name: host, IP: host, Port: port, SSHUser: "root"}})
	if err != nil || worst != model.CheckOK || len(results) != 1 {
		t.Fatalf("ssh_password 档案应走口令检活且 ok, 得 worst=%s results=%+v err=%v", worst, results, err)
	}
}

func TestResolveAutoTargetsSSHPasswordFromHosts(t *testing.T) {
	db := testDB(t)
	ts := "1700000000000"
	if _, err := db.Exec(`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
	      VALUES(8,'pw-cred','ssh_password',x'00','fp','active',` + ts + `,` + ts + `)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,created_at,updated_at)
	      VALUES(19,'ubuntu-1','10.0.0.19',22,'root',8,'unknown',` + ts + `,` + ts + `)`); err != nil {
		t.Fatal(err)
	}
	tg, err := ResolveAutoTargets(db, model.Credential{ID: 8, Kind: model.CredentialKindSSHPassword})
	if err != nil || len(tg) != 1 || tg[0].Type != "host" || tg[0].SSHUser != "root" || tg[0].Port != 22 {
		t.Fatalf("ssh_password 档案应从引用主机解析目标, 得 %+v err=%v", tg, err)
	}
}

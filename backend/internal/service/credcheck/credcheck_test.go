package credcheck

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	gossh "golang.org/x/crypto/ssh"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// ---- 支持面与会话构建 ----

func TestSupportedKinds(t *testing.T) {
	for _, k := range []string{model.CredentialKindSNMPv2c, model.CredentialKindSNMPv3, model.CredentialKindDeviceSSH} {
		if ok, _ := Supported(k); !ok {
			t.Errorf("kind %s 应支持巡检", k)
		}
	}
	ok, reason := Supported(model.CredentialKindAPIToken)
	if ok || !strings.Contains(reason, "无目标端点语义") {
		t.Errorf("api_token 应明确不支持并给出原因, ok=%v reason=%q", ok, reason)
	}
}

func TestBuildSNMPAuth(t *testing.T) {
	if _, err := BuildSNMPAuth(model.Credential{Kind: model.CredentialKindSNMPv2c}, []byte("public")); err != nil {
		t.Errorf("v2c 构建失败: %v", err)
	}
	sec, user := "authPriv", "ops"
	cred := model.Credential{Kind: model.CredentialKindSNMPv3, V3SecurityLevel: &sec, V3Username: &user}
	if _, err := BuildSNMPAuth(cred, []byte(`{"auth":"a","priv":"p"}`)); err != nil {
		t.Errorf("v3 构建失败: %v", err)
	}
	if _, err := BuildSNMPAuth(model.Credential{Kind: model.CredentialKindDeviceSSH}, []byte("k")); err == nil {
		t.Error("SSH kind 应拒绝构建 SNMP 会话")
	}
}

// ---- SSH 检活：进程内真 SSH 服务端 ----

type sshTestServer struct {
	addr     string
	hostFP   string
	userKey  ed25519.PrivateKey
	otherKey ed25519.PrivateKey
}

func startSSHTestServer(t *testing.T) *sshTestServer {
	t.Helper()
	_, hostKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := gossh.NewSignerFromKey(hostKey)
	if err != nil {
		t.Fatal(err)
	}
	_, userKey, _ := ed25519.GenerateKey(rand.Reader)
	_, otherKey, _ := ed25519.GenerateKey(rand.Reader)
	userPub, err := gossh.NewPublicKey(userKey.Public())
	if err != nil {
		t.Fatal(err)
	}
	cfg := &gossh.ServerConfig{
		PublicKeyCallback: func(_ gossh.ConnMetadata, key gossh.PublicKey) (*gossh.Permissions, error) {
			if string(key.Marshal()) == string(userPub.Marshal()) {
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
	return &sshTestServer{addr: ln.Addr().String(), hostFP: sshx.FingerprintOf(hostSigner.PublicKey()),
		userKey: userKey, otherKey: otherKey}
}

var errAuth = &sshAuthError{}

type sshAuthError struct{}

func (*sshAuthError) Error() string { return "auth rejected" }

func pemOf(t *testing.T, key ed25519.PrivateKey) []byte {
	t.Helper()
	b, err := gossh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(b)
}

func splitAddr(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(portStr)
	return host, port
}

func TestCheckSSHTarget(t *testing.T) {
	srv := startSSHTestServer(t)
	host, port := splitAddr(t, srv.addr)

	// 正确密钥、无登记指纹 → ok 且注记未比对
	cls, note := checkSSHTarget(Target{Type: "adhoc", IP: host, Port: port, SSHUser: "root"}, pemOf(t, srv.userKey))
	if cls != model.CheckOK || !strings.Contains(note, "未与平台登记比对") {
		t.Errorf("正确密钥应 ok+未比对注记, 得 %s %q", cls, note)
	}
	// 正确密钥 + 指纹一致 → ok 且无注记
	cls, note = checkSSHTarget(Target{Type: "host", IP: host, Port: port, SSHUser: "root", Fingerprint: srv.hostFP}, pemOf(t, srv.userKey))
	if cls != model.CheckOK || note != "" {
		t.Errorf("指纹一致应 ok 无注记, 得 %s %q", cls, note)
	}
	// 指纹不一致 → auth_failed 并注明
	cls, note = checkSSHTarget(Target{Type: "host", IP: host, Port: port, SSHUser: "root", Fingerprint: "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}, pemOf(t, srv.userKey))
	if cls != model.CheckAuthFailed || !strings.Contains(note, "指纹") {
		t.Errorf("指纹不一致应 auth_failed+指纹注记, 得 %s %q", cls, note)
	}
	// 错误密钥 → auth_failed
	cls, _ = checkSSHTarget(Target{Type: "adhoc", IP: host, Port: port, SSHUser: "root"}, pemOf(t, srv.otherKey))
	if cls != model.CheckAuthFailed {
		t.Errorf("错误密钥应 auth_failed, 得 %s", cls)
	}
	// 私钥材料非法 → auth_failed
	cls, _ = checkSSHTarget(Target{Type: "adhoc", IP: host, Port: port, SSHUser: "root"}, []byte("not-a-key"))
	if cls != model.CheckAuthFailed {
		t.Errorf("非法私钥应 auth_failed, 得 %s", cls)
	}
	// 不可达 → timeout_unreachable
	cls, _ = checkSSHTarget(Target{Type: "adhoc", IP: "127.0.0.1", Port: 1, SSHUser: "root"}, pemOf(t, srv.userKey))
	if cls != model.CheckTimeoutUnreach {
		t.Errorf("不可达应 timeout_unreachable, 得 %s", cls)
	}
}

// ---- 自动目标解析 + 调度一轮 ----

func testDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "credcheck.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return db
}

func TestResolveAutoTargetsSSHFromHosts(t *testing.T) {
	db := testDB(t)
	ts := "1700000000000"
	exec := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("seed %s: %v", q[:40], err)
		}
	}
	exec(`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
	      VALUES(5,'ssh-cred','device_config_ssh',x'00','fp','active',` + ts + `,` + ts + `)`)
	exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,created_at,updated_at)
	      VALUES(9,'h1','10.0.0.9',2222,'root',5,'unknown',` + ts + `,` + ts + `)`)
	exec(`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
	      VALUES(6,'v2c-cred','snmp_v2c',x'00','fp','active',` + ts + `,` + ts + `)`)
	exec(`INSERT INTO devices(id,name,mgmt_ip,port,credential_id,created_at,updated_at)
	      VALUES(11,'sw1','10.0.0.11',161,6,` + ts + `,` + ts + `)`)

	tg, err := ResolveAutoTargets(db, model.Credential{ID: 5, Kind: model.CredentialKindDeviceSSH})
	if err != nil || len(tg) != 1 || tg[0].Type != "host" || tg[0].Port != 2222 || tg[0].SSHUser != "root" {
		t.Errorf("SSH 档案应从引用主机解析目标, 得 %+v err=%v", tg, err)
	}
	tg, err = ResolveAutoTargets(db, model.Credential{ID: 6, Kind: model.CredentialKindSNMPv2c})
	if err != nil || len(tg) != 1 || tg[0].Type != "device" || tg[0].IP != "10.0.0.11" {
		t.Errorf("SNMP 档案应从引用设备解析目标, 得 %+v err=%v", tg, err)
	}
}

func TestSchedulerRunOnceSSHLive(t *testing.T) {
	srv := startSSHTestServer(t)
	host, port := splitAddr(t, srv.addr)
	db := testDB(t)
	mk := masterkey.New(filepath.Join(t.TempDir(), "master.key"))
	if _, _, err := mk.Generate(); err != nil {
		t.Fatal(err)
	}
	enc, err := mk.Encrypt(pemOf(t, srv.userKey))
	if err != nil {
		t.Fatal(err)
	}
	ts := "1700000000000"
	if _, err := db.Exec(`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		VALUES(5,'ssh-cred','device_config_ssh',?,'fp','active',`+ts+`,`+ts+`)`, enc); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,created_at,updated_at)
		VALUES(9,'h1',?,?,'root',5,'unknown',`+ts+`,`+ts+`)`, host, port); err != nil {
		t.Fatal(err)
	}
	// api_token 档案应被跳过
	if _, err := db.Exec(`INSERT INTO credentials(id,name,kind,secret_enc,secret_fingerprint,status,created_at,updated_at)
		VALUES(7,'tok','api_token',?,'fp','active',` + ts + `,` + ts + `)`, enc); err != nil {
		t.Fatal(err)
	}
	sched := &Scheduler{DB: db, MK: mk, Logf: func(string, ...any) {}}
	checked, _ := sched.RunOnce(context.Background())
	if checked != 1 {
		t.Fatalf("应检活 1 档（SSH 档案）, checked=%d", checked)
	}
	cred, err := db.GetCredentialFullByID(5)
	if err != nil || cred == nil || cred.LastCheckResult == nil || *cred.LastCheckResult != model.CheckOK {
		t.Fatalf("SSH 档案 last_check 应落 ok, 得 %+v err=%v", cred, err)
	}
}

// probe_test.go —— 指纹探测实测（LU7-02）：进程内真 SSH 服务端（NoClientAuth），
// 验 ProbeHostKey 只靠密钥交换即截获 host key 并算出与 FingerprintOf 一致的指纹；
// 不可达目标须归类为连接错误而非空指纹。
package sshx

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"testing"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// startProbeTestServer 起一个只做握手的 SSH 服务端，返回端口与期望指纹。
func startProbeTestServer(t *testing.T) (int, string) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成 host key: %v", err)
	}
	signer, err := gossh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatalf("构造 signer: %v", err)
	}
	cfg := &gossh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听: %v", err)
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
					_ = ch.Reject(gossh.UnknownChannelType, "probe only")
				}
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, FingerprintOf(signer.PublicKey())
}

func TestProbeHostKeyLiveHandshake(t *testing.T) {
	port, want := startProbeTestServer(t)
	fp, keyType, err := ProbeHostKey("127.0.0.1", port, 5*time.Second)
	if err != nil {
		t.Fatalf("探测应成功: %v", err)
	}
	if fp != want {
		t.Fatalf("指纹不符: got %s want %s", fp, want)
	}
	if keyType != "ssh-ed25519" {
		t.Fatalf("密钥类型应为 ssh-ed25519: %s", keyType)
	}
}

func TestProbeHostKeyUnreachable(t *testing.T) {
	// 先占一个端口再释放，得到几乎必然无监听的端口
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("监听: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	_, _, err = ProbeHostKey("127.0.0.1", port, 2*time.Second)
	if err == nil {
		t.Fatal("不可达目标应报错")
	}
	if e, ok := err.(*Error); !ok || e.Kind != ErrKindConnect {
		t.Fatalf("错误应归类 connect: %v", err)
	}
}

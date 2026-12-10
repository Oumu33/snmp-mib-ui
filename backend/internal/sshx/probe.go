// probe.go —— SSH host key 指纹探测（LU7-02 指纹辅助登记路径的探测面）。
//
// 只做密钥交换、不做鉴权：以空鉴权触发握手，在 HostKeyCallback 里截获对端呈现的
// host key 并算指纹回显，供纳管人员确认后登记（探测→回显→人工确认→落库）。
// 本函数不写任何状态、不建立可用会话；握手在截获 key 后即终止（鉴权必失败，属预期）。
// 算法限定与部署通道同一缺省（ssh-ed25519，见 DialConfig.hostKeyAlgorithms），
// 保证「探测到的指纹」就是「部署连接将比对的那把钥匙」，防多 host key 主机协商漂移错位。
package sshx

import (
	"fmt"
	"net"
	"strconv"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// ProbeHostKey 探测目标 SSH 服务端呈现的 host key 指纹（OpenSSH `SHA256:<base64>` 形态）
// 与密钥类型（如 ssh-ed25519）。timeout 覆盖 TCP 连接与整个握手。
// 目标不可达/非 SSH 服务/握手失败且未截获 key 时返回 ErrKindConnect 类错误。
func ProbeHostKey(host string, port int, timeout time.Duration) (fingerprint string, keyType string, err error) {
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	conn, err := net.DialTimeout("tcp", addr, timeout)
	if err != nil {
		return "", "", connectErr(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	var gotKey gossh.PublicKey
	cb := func(_ string, _ net.Addr, key gossh.PublicKey) error {
		gotKey = key
		return nil // 只截获不放行：后续无鉴权材料，握手必然在此后终止
	}
	cc := &gossh.ClientConfig{
		User:              "mibui-fingerprint-probe",
		HostKeyCallback:   cb,
		HostKeyAlgorithms: (&DialConfig{}).hostKeyAlgorithms(),
		Timeout:           timeout,
	}
	sshConn, _, _, err := gossh.NewClientConn(conn, addr, cc)
	if sshConn != nil {
		_ = sshConn.Close()
	}
	if gotKey != nil {
		return FingerprintOf(gotKey), gotKey.Type(), nil
	}
	if err != nil {
		return "", "", connectErr(fmt.Errorf("SSH 握手未取得 host key: %w", err))
	}
	return "", "", connectErr(fmt.Errorf("SSH 握手未取得 host key"))
}

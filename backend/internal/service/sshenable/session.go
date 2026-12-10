package sshenable

import (
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"mibui-fusion/backend/internal/sshx"
)

// ErrAuthFailed / ErrUnreachable / ErrFingerprintMismatch 连接层错误分类
// （失败如实呈现：认证失败与不可达与指纹不符分开报）。
var (
	ErrAuthFailed          = errors.New("SSH 认证失败（目标拒绝该凭据/用户）")
	ErrUnreachable         = errors.New("SSH 连接失败或超时（目标不可达或未开 SSH）")
	ErrFingerprintMismatch = errors.New("主机指纹与平台登记不一致，拒绝执行")
	ErrCommandTimeout      = errors.New("命令执行超时")
)

// DialTarget SSH 连接目标（凭据明文只驻内存）。
type DialTarget struct {
	Host                string
	Port                int
	User                string
	PrivateKey          []byte // device_config_ssh：私钥 PEM
	Password            string // ssh_password：口令
	ExpectedFingerprint string // 非空=强制比对（TOFU 登记后）
	Timeout             time.Duration
}

// Session 交互式 SSH shell 会话（网络设备 CLI 无 exec 通道语义，须走 shell+提示符推进）。
type Session struct {
	client      *gossh.Client
	sess        *gossh.Session
	stdin       io.WriteCloser
	mu          sync.Mutex
	buf         strings.Builder
	fingerprint string
	closed      bool
}

// Fingerprint 实测主机指纹（TOFU 登记用）。
func (s *Session) Fingerprint() string { return s.fingerprint }

// Dial 建立 SSH 连接并打开 shell（pty 80x24，兼容网络设备 CLI）。
func Dial(t DialTarget) (*Session, error) {
	var auth gossh.AuthMethod
	switch {
	case len(t.PrivateKey) > 0:
		signer, err := gossh.ParsePrivateKey(t.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("%w：私钥解析失败", ErrAuthFailed)
		}
		auth = gossh.PublicKeys(signer)
	case t.Password != "":
		auth = gossh.Password(t.Password)
	default:
		return nil, fmt.Errorf("%w：无可用凭据材料", ErrAuthFailed)
	}
	if t.Port <= 0 {
		t.Port = 22
	}
	if t.Timeout <= 0 {
		t.Timeout = 10 * time.Second
	}
	probedFP := ""
	cfg := &gossh.ClientConfig{
		User:    t.User,
		Auth:    []gossh.AuthMethod{auth},
		Timeout: t.Timeout,
		HostKeyCallback: func(_ string, _ net.Addr, key gossh.PublicKey) error {
			probedFP = sshx.FingerprintOf(key)
			if t.ExpectedFingerprint != "" && probedFP != t.ExpectedFingerprint {
				return fmt.Errorf("%w（登记 %s，实测 %s）", ErrFingerprintMismatch, t.ExpectedFingerprint, probedFP)
			}
			return nil
		},
	}
	client, err := gossh.Dial("tcp", net.JoinHostPort(t.Host, strconv.Itoa(t.Port)), cfg)
	if err != nil {
		if errors.Is(err, ErrFingerprintMismatch) || strings.Contains(err.Error(), "主机指纹") {
			return nil, err
		}
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, ErrAuthFailed
		}
		return nil, fmt.Errorf("%w：%v", ErrUnreachable, err)
	}
	sess, err := client.NewSession()
	if err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("%w：打开会话失败 %v", ErrUnreachable, err)
	}
	modes := gossh.TerminalModes{gossh.ECHO: 1, gossh.TTY_OP_ISPEED: 14400, gossh.TTY_OP_OSPEED: 14400}
	if err := sess.RequestPty("vt100", 24, 160, modes); err != nil {
		// 部分设备拒绝 pty：无 pty 继续 shell（回显形态差异由读取层容忍）
		_ = err
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = client.Close()
		return nil, err
	}
	s := &Session{client: client, sess: sess, stdin: stdin, fingerprint: probedFP}
	go s.readLoop(stdout)
	if err := sess.Shell(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("%w：启动 shell 失败 %v", ErrUnreachable, err)
	}
	// 等登录 banner/首提示符落定
	s.waitIdle(3*time.Second, 600*time.Millisecond)
	s.drain()
	return s, nil
}

func (s *Session) readLoop(r io.Reader) {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			s.mu.Lock()
			s.buf.Write(buf[:n])
			s.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) drain() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.buf.String()
	s.buf.Reset()
	return out
}

func (s *Session) buffered() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Len()
}

// waitIdle 等输出静默（idle 内无新数据）或总超时；返回是否静默落定。
func (s *Session) waitIdle(total, idle time.Duration) bool {
	deadline := time.Now().Add(total)
	lastLen := s.buffered()
	lastChange := time.Now()
	for time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
		cur := s.buffered()
		if cur != lastLen {
			lastLen = cur
			lastChange = time.Now()
			continue
		}
		if time.Since(lastChange) >= idle {
			return true
		}
	}
	return false
}

const maxOutputBytes = 64 * 1024

// Run 发送一条命令并收集回显（去命令回显行与尾提示符行，截断 64KB 标注）。
// 写命令不自动重试：超时/断开如实报错，由调用方停步呈现。
func (s *Session) Run(cmd string, timeout time.Duration) (string, error) {
	if s.closed {
		return "", ErrUnreachable
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	s.drain()
	if _, err := io.WriteString(s.stdin, cmd+"\n"); err != nil {
		return "", fmt.Errorf("%w：发送命令失败 %v", ErrUnreachable, err)
	}
	if !s.waitIdle(timeout, 700*time.Millisecond) {
		out := cleanOutput(s.drain(), cmd)
		return out, ErrCommandTimeout
	}
	return cleanOutput(s.drain(), cmd), nil
}

var rcMarkerRe = regexp.MustCompile(`__MIBUI_RC__(\d+)`)

// RunMarked Linux shell 专用：命令后追加退出码标记并等标记出现才返回
// （apt 装包等长命令静默期长，idle 判定会误判完成、后续命令与在跑命令串话）。
// 返回清洗后回显与退出码。
func (s *Session) RunMarked(cmd string, timeout time.Duration) (string, int, error) {
	if s.closed {
		return "", -1, ErrUnreachable
	}
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	s.drain()
	if _, err := io.WriteString(s.stdin, cmd+"; echo __MIBUI_RC__$?\n"); err != nil {
		return "", -1, fmt.Errorf("%w：发送命令失败 %v", ErrUnreachable, err)
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		raw := s.buf.String()
		s.mu.Unlock()
		if m := rcMarkerRe.FindStringSubmatch(raw); m != nil {
			rc := 0
			fmt.Sscanf(m[1], "%d", &rc)
			out := cleanOutput(s.drain(), cmd)
			out = rcMarkerRe.ReplaceAllString(out, "")
			return strings.TrimSpace(out), rc, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	out := cleanOutput(s.drain(), cmd)
	return out, -1, ErrCommandTimeout
}

// cleanOutput 清洗回显：去 ANSI、去命令回显首行、去尾提示符行、截断标注。
func cleanOutput(raw, cmd string) string {
	s := stripANSI(raw)
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	// 去首行命令回显（设备把输入原样回显）
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) > 0 && strings.Contains(lines[0], strings.TrimSpace(cmd)) {
		lines = lines[1:]
	}
	// 去尾部提示符行（形如 <HUAWEI>、[HUAWEI]、Router#、user@host:~$）
	for len(lines) > 0 {
		last := strings.TrimSpace(lines[len(lines)-1])
		if last == "" || isPromptLine(last) {
			lines = lines[:len(lines)-1]
			continue
		}
		break
	}
	out := strings.Join(lines, "\n")
	if len(out) > maxOutputBytes {
		out = out[:maxOutputBytes] + "\n…（回显超 64KB 已截断）"
	}
	return out
}

func isPromptLine(s string) bool {
	if len(s) > 80 {
		return false
	}
	return strings.HasSuffix(s, ">") || strings.HasSuffix(s, "]") ||
		strings.HasSuffix(s, "#") || strings.HasSuffix(s, "$")
}

func stripANSI(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == ']' {
			// OSC 序列（systemd 3008 等）：到 BEL 或 ESC\\ 结束
			j := i + 2
			for j < len(s) && s[j] != 0x07 && !(s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\') {
				j++
			}
			if j < len(s) && s[j] == 0x1b {
				j++
			}
			i = j
			continue
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !((s[j] >= 'A' && s[j] <= 'Z') || (s[j] >= 'a' && s[j] <= 'z')) {
				j++
			}
			i = j
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Close 关闭会话。
func (s *Session) Close() {
	s.closed = true
	if s.sess != nil {
		_ = s.sess.Close()
	}
	if s.client != nil {
		_ = s.client.Close()
	}
}

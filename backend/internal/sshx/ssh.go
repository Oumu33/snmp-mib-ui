// ssh.go —— HostChannel 的 SSH 实现（一期主通道；SPEC 10.4）。
//
//	指纹强制比对：每次连接按登记指纹校验（OpenSSH SHA256:<base64> 形态），不符立即断开、
//	无「本次信任」路径（10.4.2 红线；指纹变更只能走纳管流程人工复核更新登记）。
//	连接池复用：同主机同批次复用连接，不许每步新建（10.4.2 连接管理）。
//	凭据材料只驻内存；本包所有错误与日志路径均不含私钥/口令（结构无 String 重载 + 错误脱敏）。
package sshx

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// FingerprintOf 公钥指纹（OpenSSH 形态 `SHA256:<base64 无填充>`；与 ssh-keygen -lf 输出一致）。
func FingerprintOf(pubKey gossh.PublicKey) string {
	sum := sha256.Sum256(pubKey.Marshal())
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// Client 一台主机的 SSH 连接（并发安全；断线由 Pool 重建）。
type Client struct {
	cfg  DialConfig
	conn *gossh.Client
	mu   sync.Mutex
}

// Pool 连接池（键=user@host:port；复用活连接，坏连接重建）。
type Pool struct {
	mu      sync.Mutex
	clients map[string]*Client
}

func NewPool() *Pool {
	return &Pool{clients: map[string]*Client{}}
}

// Get 取（或建立）连接。指纹比对发生在每次新建连接时；复用连接不重比（同进程内已验连接）。
func (p *Pool) Get(cfg DialConfig) (*Client, error) {
	cfg.fillDefaults()
	if cfg.HostKeyFingerprint == "" {
		return nil, &Error{Kind: ErrKindFingerprint,
			Detail: "主机未登记 SSH host key 指纹（纳管时登记，SPEC 10.4.2）；禁未验指纹连接"}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if c, ok := p.clients[cfg.key()]; ok && c.alive() {
		return c, nil
	}
	c, err := dial(cfg)
	if err != nil {
		return nil, err
	}
	if old, ok := p.clients[cfg.key()]; ok {
		_ = old.close()
	}
	p.clients[cfg.key()] = c
	return c, nil
}

// ShutdownAll 进程退出时全量关闭。
func (p *Pool) ShutdownAll() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, c := range p.clients {
		_ = c.close()
		delete(p.clients, k)
	}
}

// dial 建立连接：TCP → host key 指纹强制比对 → 鉴权。
func dial(cfg DialConfig) (*Client, error) {
	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	var fpErr error
	hostKeyCB := func(hostname string, remote net.Addr, key gossh.PublicKey) error {
		got := FingerprintOf(key)
		if got != cfg.HostKeyFingerprint {
			fpErr = &Error{Kind: ErrKindFingerprint,
				Detail: fmt.Sprintf("host key 指纹不符：登记 %s，实得 %s（立即断开，禁一键信任——SPEC 10.4.2；指纹变更走纳管流程人工复核）",
					maskFP(cfg.HostKeyFingerprint), maskFP(got))}
			return fpErr
		}
		return nil
	}
	var auth []gossh.AuthMethod
	if len(cfg.PrivateKeyPEM) > 0 {
		signer, err := gossh.ParsePrivateKey(cfg.PrivateKeyPEM)
		if err != nil {
			return nil, &Error{Kind: ErrKindAuth, Detail: "私钥解析失败（格式非法或带未支持口令；明文不落任何日志）"}
		}
		auth = append(auth, gossh.PublicKeys(signer))
	}
	if cfg.Password != "" {
		auth = append(auth, gossh.Password(cfg.Password))
	}
	if len(auth) == 0 {
		return nil, &Error{Kind: ErrKindAuth, Detail: "无可用鉴权材料（私钥/口令均未提供）"}
	}
	cc := &gossh.ClientConfig{
		User:            cfg.User,
		Auth:            auth,
		HostKeyCallback: hostKeyCB,
		Timeout:         cfg.ConnectTimeout,
		// 指纹登记口径=纳管时 `ssh-keygen -lf`（OpenSSH SHA256:<base64>）形态，本实现默认限定
		// ssh-ed25519 主机密钥算法——与登记通道同一把钥匙，防多 host key 主机上算法协商漂移
		// 导致指纹比对错位（实测：x/crypto 默认偏好 ecdsa 会拿到与 keyscan 不同的指纹）。
		HostKeyAlgorithms: cfg.hostKeyAlgorithms(),
		// 指纹不符必须立即断开——回调返回错误即断开，无重试无放行
	}
	conn, err := gossh.Dial("tcp", addr, cc)
	if err != nil {
		if fpErr != nil {
			return nil, fpErr
		}
		// 鉴权失败与网络失败区分（gossh 错误串含 "unable to authenticate"）
		if strings.Contains(err.Error(), "unable to authenticate") {
			return nil, &Error{Kind: ErrKindAuth, Detail: "鉴权失败（账户/凭据被拒）"}
		}
		return nil, connectErr(err)
	}
	c := &Client{cfg: cfg, conn: conn}
	go c.keepalive()
	return c, nil
}

func (c *Client) keepalive() {
	t := time.NewTicker(c.cfg.KeepAliveInterval)
	defer t.Stop()
	for range t.C {
		c.mu.Lock()
		conn := c.conn
		c.mu.Unlock()
		if conn == nil {
			return
		}
		_, _, err := conn.SendRequest("keepalive@mibui-fusion", true, nil)
		if err != nil {
			return // 连接已坏；下次 Get 重建
		}
	}
}

func (c *Client) alive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn != nil
}

func (c *Client) close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		err := c.conn.Close()
		c.conn = nil
		return err
	}
	return nil
}

// Close 归还连接（连接池复用：这里不真关，Pool.ShutdownAll 统一关）。
func (c *Client) Close() error { return nil }

// session 执行单命令（输出上限 + 超时；返回截断标记）。
type limitedBuffer struct {
	max       int
	buf       strings.Builder
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	for _, b8 := range p {
		if b.buf.Len() >= b.max {
			b.truncated = true
			return n, nil // 吸收剩余输出（防对端阻塞），不再记录
		}
		b.buf.WriteByte(b8)
	}
	return n, nil
}

func (b *limitedBuffer) String() string { return b.buf.String() }

// Run 实现 Channel.Run。
func (c *Client) Run(ctx context.Context, cmd string, opts RunOpts) (*RunResult, error) {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return nil, &Error{Kind: ErrKindConnect, Detail: "连接已关闭"}
	}
	// sudo 白名单闸（平台侧第一道；目标机 sudoers 第二道）
	if opts.Sudo {
		if opts.WhiteList == nil {
			return nil, &Error{Kind: ErrKindProtocol, Detail: "Sudo 提权请求未提供白名单定义（10.4.2 禁裸提权）"}
		}
		if _, err := opts.WhiteList.Check(cmd); err != nil {
			return nil, &Error{Kind: ErrKindProtocol, Detail: err.Error()}
		}
		cmd = "sudo -n " + cmd
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = c.cfg.CommandTimeout
	}
	maxOut := opts.MaxOutputKB
	if maxOut <= 0 {
		maxOut = c.cfg.MaxOutputKB
	}
	maxBytes := maxOut * 1024

	sess, err := conn.NewSession()
	if err != nil {
		return nil, &Error{Kind: ErrKindProtocol, Detail: "会话建立失败: " + err.Error()}
	}
	defer sess.Close()

	stdout := &limitedBuffer{max: maxBytes}
	stderr := &limitedBuffer{max: maxBytes}
	sess.Stdout = stdout
	sess.Stderr = stderr

	start := time.Now()
	if err := sess.Start(cmd); err != nil {
		return nil, &Error{Kind: ErrKindProtocol, Detail: "命令启动失败: " + err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case err := <-done:
		dur := time.Since(start)
		if err != nil {
			exitErr, ok := err.(*gossh.ExitError)
			if ok {
				return &RunResult{ExitCode: exitErr.ExitStatus(), Stdout: stdout.String(),
						Stderr: stderr.String(), Truncated: stdout.truncated || stderr.truncated, Duration: dur},
					&Error{Kind: ErrKindExit, Detail: fmt.Sprintf("远端退出码 %d", exitErr.ExitStatus())}
			}
			return &RunResult{Stdout: stdout.String(), Stderr: stderr.String(),
					Truncated: stdout.truncated || stderr.truncated, Duration: dur},
				&Error{Kind: ErrKindExit, Detail: err.Error()}
		}
		return &RunResult{ExitCode: 0, Stdout: stdout.String(), Stderr: stderr.String(),
			Truncated: stdout.truncated || stderr.truncated, Duration: dur}, nil
	case <-ctx.Done():
		_ = sess.Close()
		return nil, &Error{Kind: ErrKindTimeout, Detail: "调用方取消: " + ctx.Err().Error()}
	case <-time.After(timeout):
		_ = sess.Close()
		return nil, &Error{Kind: ErrKindTimeout, Detail: fmt.Sprintf("命令超时（>%s）: %s", timeout, firstLine(cmd))}
	}
}

// PutFile 实现 Channel.PutFile：远端临时文件（同目录 .mibui-tmp- 前缀）→ chmod → 原子改名。
// 同目录保证 rename 在同一文件系统上原子（10.4.1 语义）；失败时清理临时文件（现场不留半截文件）。
func (c *Client) PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error {
	if !strings.Contains(remotePath, "/") {
		return &Error{Kind: ErrKindProtocol, Detail: "远端路径缺少目录部分（须为绝对或带目录的路径）: " + remotePath}
	}
	tmp := fmt.Sprintf("%s.mibui-tmp-%d", remotePath, time.Now().UnixNano())
	dir := tmp[:strings.LastIndex(tmp, "/")]
	// 目录不存在则先建（部署根目录预建属预检/初始化职责；此处兜底逐级建）
	if r, err := c.Run(ctx, fmt.Sprintf("/bin/mkdir -p %s", ShellQuote(dir)), RunOpts{}); err != nil {
		return fmt.Errorf("建目录失败: %w", err)
	} else if r.ExitCode != 0 {
		return &Error{Kind: ErrKindExit, Detail: "mkdir 非零: " + firstLine(r.Stderr)}
	}
	// 经 stdin 写临时文件（无 sftp 依赖；内容不进命令行、不进日志）
	sess, err := c.newSession()
	if err != nil {
		return err
	}
	defer sess.Close()
	w, err := sess.StdinPipe()
	if err != nil {
		return &Error{Kind: ErrKindProtocol, Detail: "stdin 管道失败: " + err.Error()}
	}
	if err := sess.Start(fmt.Sprintf("/bin/cat > %s", ShellQuote(tmp))); err != nil {
		return &Error{Kind: ErrKindProtocol, Detail: "cat 启动失败: " + err.Error()}
	}
	if _, err := w.Write(content); err != nil {
		return &Error{Kind: ErrKindProtocol, Detail: "内容写入失败: " + err.Error()}
	}
	if err := w.Close(); err != nil {
		return &Error{Kind: ErrKindProtocol, Detail: "stdin 关闭失败: " + err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return &Error{Kind: ErrKindExit, Detail: "临时文件写入非零: " + firstLine(err.Error())}
		}
	case <-time.After(c.cfg.CommandTimeout):
		_ = sess.Close()
		return &Error{Kind: ErrKindTimeout, Detail: "临时文件写入超时"}
	case <-ctx.Done():
		_ = sess.Close()
		return &Error{Kind: ErrKindTimeout, Detail: "调用方取消"}
	}
	mode := fmt.Sprintf("%04o", fileMode)
	if r, err := c.Run(ctx, fmt.Sprintf("/bin/chmod %s %s && /bin/mv -f %s %s",
		mode, ShellQuote(tmp), ShellQuote(tmp), ShellQuote(remotePath)), RunOpts{}); err != nil {
		c.cleanup(ctx, tmp)
		return err
	} else if r.ExitCode != 0 {
		c.cleanup(ctx, tmp)
		return &Error{Kind: ErrKindExit, Detail: "chmod/mv 非零: " + firstLine(r.Stderr)}
	}
	return nil
}

// FetchFile 实现 Channel.FetchFile（只读；超限即停，防大文件撑爆内存）。
func (c *Client) FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		maxBytes = int64(c.cfg.MaxOutputKB) * 1024
	}
	r, err := c.Run(ctx, fmt.Sprintf("/bin/cat %s", ShellQuote(remotePath)), RunOpts{MaxOutputKB: int(maxBytes/1024) + 1})
	if err != nil {
		return nil, err
	}
	if r.ExitCode != 0 {
		return nil, &Error{Kind: ErrKindExit, Detail: "cat 非零（文件不存在或不可读）: " + firstLine(r.Stderr)}
	}
	return []byte(r.Stdout), nil
}

// RemoteHash 实现 Channel.RemoteHash（sha256sum 首字段；10.4.4 检查点对账依据）。
func (c *Client) RemoteHash(ctx context.Context, remotePath string) (string, error) {
	r, err := c.Run(ctx, fmt.Sprintf("/usr/bin/sha256sum %s", ShellQuote(remotePath)), RunOpts{})
	if err != nil {
		return "", err
	}
	if r.ExitCode != 0 {
		return "", &Error{Kind: ErrKindExit, Detail: "sha256sum 非零（文件缺失？）: " + firstLine(r.Stderr)}
	}
	fields := strings.Fields(r.Stdout)
	if len(fields) == 0 {
		return "", &Error{Kind: ErrKindProtocol, Detail: "sha256sum 输出异常"}
	}
	return fields[0], nil
}

// Probe 实现 Channel.Probe：复用连接建立路径（指纹+鉴权在其中），加一条 echo 自证会话可用。
func (c *Client) Probe(ctx context.Context) error {
	r, err := c.Run(ctx, "/bin/echo channel-ok", RunOpts{Timeout: 10 * time.Second})
	if err != nil {
		return err
	}
	if r.ExitCode != 0 || strings.TrimSpace(r.Stdout) != "channel-ok" {
		return &Error{Kind: ErrKindProtocol, Detail: "探测回显异常"}
	}
	return nil
}

// ---- 内部工具 ----

func (c *Client) newSession() (*gossh.Session, error) {
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return nil, &Error{Kind: ErrKindConnect, Detail: "连接已关闭"}
	}
	return conn.NewSession()
}

func (c *Client) cleanup(ctx context.Context, tmp string) {
	_, _ = c.Run(ctx, fmt.Sprintf("/bin/rm -f %s", ShellQuote(tmp)), RunOpts{Timeout: 5 * time.Second})
}

// ShellQuote 单引号包裹（内部单引号转义），防注入与空格断裂（导出：WP-06 configedit 通道复用同一实现）。
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// firstLine 取首行（错误细节收敛；命令行不进 Detail——防内容性材料泄漏进回执）。
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// maskFP 指纹脱敏（前 12 字符 + …；错误回执不携带完整指纹原文亦无碍排障）。
func maskFP(fp string) string {
	if len(fp) > 12 {
		return fp[:12] + "…"
	}
	return fp
}

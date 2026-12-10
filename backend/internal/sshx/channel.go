// Package sshx —— HostChannel 抽象与 SSH 实现（SPEC 10.4.1/10.4.2/10.4.4；WP-04）。
//
// 接口能力面（10.4.1 定版，实现可换、上层零改）：连通性探测、文件投递（临时文件+原子改名）、
// 命令执行（带超时与输出上限）、文件拉取（只读）、远端哈希计算。任何新通道实现必须全量实现
// 能力面才许接入（阶段二 Agent 实现预留接入位，本包不写 Agent 一行）。
//
// 失败口径（10.4.4）：SSH 侧失败一律带 ErrorKind 分类，上层（订单状态机）按步骤类型映射
// 失败五分类回执，通道层不自创错误文案绕过分类。
package sshx

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrorKind SSH 侧失败分类（10.4.4：连接失败/鉴权失败/指纹不符/命令超时/远端非零退出）。
type ErrorKind string

const (
	ErrKindConnect     ErrorKind = "connect_failed"       // 连接失败（网络不可达/拒绝）
	ErrKindAuth        ErrorKind = "auth_failed"          // 鉴权失败
	ErrKindFingerprint ErrorKind = "fingerprint_mismatch" // host key 指纹不符（立即断开，禁放行）
	ErrKindTimeout     ErrorKind = "command_timeout"      // 命令/会话超时
	ErrKindExit        ErrorKind = "non_zero_exit"        // 远端命令非零退出
	ErrKindProtocol    ErrorKind = "protocol_error"       // 通道协议层错误（会话建立失败等）
	ErrKindOutputCap   ErrorKind = "output_limit"         // 输出超出上限（防日志撑爆）
)

// Error 带分类的通道错误（errors.As 可取回 Kind；文案不含任何凭据材料）。
type Error struct {
	Kind   ErrorKind
	Detail string // 脱敏后的错误细节（禁含私钥/口令）
}

func (e *Error) Error() string { return fmt.Sprintf("sshx[%s]: %s", e.Kind, e.Detail) }

// KindOf 取错误分类（非本包错误返回空串）。
func KindOf(err error) ErrorKind {
	var se *Error
	if errors.As(err, &se) {
		return se.Kind
	}
	return ""
}

// RunResult 命令执行回执（输出已截断至上限；ExitCode 为远端退出码）。
type RunResult struct {
	ExitCode  int
	Stdout    string
	Stderr    string
	Truncated bool
	Duration  time.Duration
}

// RunOpts 单次命令执行参数（Timeout 缺省取通道级 CommandTimeout）。
type RunOpts struct {
	Timeout     time.Duration
	MaxOutputKB int // 输出上限 KB（stdout/stderr 各计）；0=通道缺省
	// Sudo 提权走白名单（10.4.2：专用部署账户非 root 直登，提权逐命令白名单）。
	// WhiteList 为 nil 时不许 Sudo=true。
	Sudo      bool
	WhiteList *SudoWhitelist
}

// Channel HostChannel 能力面（10.4.1 接口定版；上层只依赖本接口）。
type Channel interface {
	// Probe 连通性探测：TCP 连接 + host key 指纹强制比对 + 鉴权（10.2.2 预检第 1/2 项的通道侧实现）。
	Probe(ctx context.Context) error
	// Run 命令执行（带超时与输出上限；Sudo 走白名单）。
	Run(ctx context.Context, cmd string, opts RunOpts) (*RunResult, error)
	// PutFile 文件投递：先落远端临时文件（同目录，保 chmod 原子改名语义），成功后原子改名。
	// content 中的凭据材料由调用方在内存组装，通道层禁落任何明文日志。
	PutFile(ctx context.Context, remotePath string, content []byte, fileMode uint32) error
	// FetchFile 文件拉取（只读，用于对账/收编/漂移全文；超限报 ErrKindOutputCap）。
	FetchFile(ctx context.Context, remotePath string, maxBytes int64) ([]byte, error)
	// RemoteHash 远端哈希计算（sha256sum；对账与检查点判定的依据——10.4.4 禁靠猜续跑）。
	RemoteHash(ctx context.Context, remotePath string) (string, error)
	// Close 归还/关闭连接（连接池复用由实现内部管理）。
	Close() error
}

// DialConfig 连接参数（凭据材料只驻内存；结构禁 fmt 打印——无 String 方法保护）。
type DialConfig struct {
	Host string
	Port int
	User string
	// PrivateKeyPEM OpenSSH/PEM 私钥（明文只驻内存，禁落盘禁日志）；与 Password 二选一。
	PrivateKeyPEM []byte
	Password      string
	// HostKeyFingerprint 平台登记指纹（OpenSSH 形态 `SHA256:<base64>`）。
	// 每次连接强制比对；为空即拒绝连接（禁「本次信任」——10.4.2 红线）。
	HostKeyFingerprint string
	ConnectTimeout     time.Duration // 缺省 5s
	CommandTimeout     time.Duration // 缺省 30s
	MaxOutputKB        int           // 单命令输出上限 KB，缺省 256
	KeepAliveInterval  time.Duration // 缺省 30s
	// HostKeyAlgorithms 主机密钥算法限定（缺省 []string{"ssh-ed25519"}，与指纹登记通道一致）。
	HostKeyAlgorithms []string
}

// hostKeyAlgorithms 缺省 ssh-ed25519（与纳管指纹登记通道一致，防算法协商漂移错位）。
func (c *DialConfig) hostKeyAlgorithms() []string {
	if len(c.HostKeyAlgorithms) > 0 {
		return c.HostKeyAlgorithms
	}
	return []string{"ssh-ed25519"}
}

func (c *DialConfig) key() string {
	return fmt.Sprintf("%s@%s:%d", c.User, c.Host, c.Port)
}

// fillDefaults 补缺省值。
func (c *DialConfig) fillDefaults() {
	if c.ConnectTimeout <= 0 {
		c.ConnectTimeout = 5 * time.Second
	}
	if c.CommandTimeout <= 0 {
		c.CommandTimeout = 30 * time.Second
	}
	if c.MaxOutputKB <= 0 {
		c.MaxOutputKB = 256
	}
	if c.KeepAliveInterval <= 0 {
		c.KeepAliveInterval = 30 * time.Second
	}
}

// ApplyCredentialSecret 把解密后的凭据材料填进连接参数：password=true 填口令（ssh_password 档案），
// 否则按 OpenSSH 私钥 PEM 填（device_config_ssh 档案）。两者互斥，另一槽位清空。
// 材料只驻内存，调用方禁打印 cfg（DialConfig 无 String 方法）。
func ApplyCredentialSecret(cfg *DialConfig, password bool, plain []byte) {
	if password {
		cfg.Password = string(plain)
		cfg.PrivateKeyPEM = nil
		return
	}
	cfg.PrivateKeyPEM = plain
	cfg.Password = ""
}

// connectErr 归类网络层错误。
func connectErr(err error) *Error {
	return &Error{Kind: ErrKindConnect, Detail: err.Error()}
}

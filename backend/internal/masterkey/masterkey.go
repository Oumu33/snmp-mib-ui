// Package masterkey —— 平台主密钥托管（B18 / SPEC 13.2 红线；DESIGN §16 待定项按默认值实现）：
//
//	托管方式＝待定（默认值：主密钥单独导出为密钥文件、与备份分开保管），WP-07 备份段前关闭；
//	密钥文件 0600、明文只展示一次供导出、禁入库/禁日志/禁第二步后回显；
//	主密钥只驻内存；凭据解密必进审计（DecryptWithAudit 钩子，WP-03 凭据链直接消费）。
package masterkey

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"mibui-fusion/backend/internal/repo"
)

const keyLen = 32 // AES-256

// FileDoc 密钥文件内容（明文密钥落此文件即「密钥文件托管」默认值口径；权限 0600）。
type FileDoc struct {
	Version     int    `json:"version"`
	KeyB64      string `json:"key_b64"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   int64  `json:"created_at"`
}

// Manager 主密钥管理器（进程内单例；key 只驻内存）。
type Manager struct {
	path string
	mu   sync.Mutex
	key  []byte // 已加载密钥缓存
}

func New(path string) *Manager {
	return &Manager{path: path}
}

// FingerprintOf 密钥指纹（sha256 前 16 hex；对外只回指纹掩码，禁回密文/明文）。
func FingerprintOf(key []byte) string {
	sum := sha256.Sum256(key)
	return hex.EncodeToString(sum[:])[:16]
}

// Initialized 密钥文件是否已初始化且可解析（不触发加载）。
func (m *Manager) Initialized() bool {
	b, err := os.ReadFile(m.path)
	if err != nil {
		return false
	}
	var doc FileDoc
	return json.Unmarshal(b, &doc) == nil && doc.KeyB64 != ""
}

// ReadFingerprint 从文件读指纹（不加载密钥本体进缓存）。
func (m *Manager) ReadFingerprint() (string, error) {
	b, err := os.ReadFile(m.path)
	if err != nil {
		return "", err
	}
	var doc FileDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return "", fmt.Errorf("密钥文件解析失败: %w", err)
	}
	return doc.Fingerprint, nil
}

func (m *Manager) writeDoc(doc *FileDoc) error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o755); err != nil {
		return fmt.Errorf("创建密钥目录: %w", err)
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	// 0600：仅平台属主可读（WP-02 验收：ls -l 留证 -rw-------）
	if err := os.WriteFile(m.path, b, 0o600); err != nil {
		return fmt.Errorf("写密钥文件: %w", err)
	}
	return nil
}

// Generate 平台生成新密钥：返回（明文 base64——只此一次供导出、指纹）。
func (m *Manager) Generate() (plaintextB64, fingerprint string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw := make([]byte, keyLen)
	if _, err = rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("主密钥生成失败: %w", err)
	}
	plaintextB64 = base64.StdEncoding.EncodeToString(raw)
	fingerprint = FingerprintOf(raw)
	doc := &FileDoc{Version: 1, KeyB64: plaintextB64, Fingerprint: fingerprint, CreatedAt: nowMs()}
	if err = m.writeDoc(doc); err != nil {
		return "", "", err
	}
	m.key = raw
	return plaintextB64, fingerprint, nil
}

// Import 用户提供的密钥（base64，须恰好 32 字节）。
func (m *Manager) Import(plaintextB64 string) (fingerprint string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	raw, err := base64.StdEncoding.DecodeString(plaintextB64)
	if err != nil {
		return "", fmt.Errorf("主密钥须为 base64 编码的 32 字节（44 字符无填充可接受）: %w", err)
	}
	if len(raw) != keyLen {
		return "", fmt.Errorf("主密钥须为 32 字节，实得 %d 字节", len(raw))
	}
	fingerprint = FingerprintOf(raw)
	doc := &FileDoc{Version: 1, KeyB64: plaintextB64, Fingerprint: fingerprint, CreatedAt: nowMs()}
	if err = m.writeDoc(doc); err != nil {
		return "", err
	}
	m.key = raw
	return fingerprint, nil
}

// load 加载密钥进内存（缓存后复用；文件缺失/损坏即错误显形）。
func (m *Manager) load() ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.key != nil {
		return m.key, nil
	}
	b, err := os.ReadFile(m.path)
	if err != nil {
		return nil, fmt.Errorf("主密钥文件不可读（%s）: %w", m.path, err)
	}
	var doc FileDoc
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("主密钥文件损坏: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(doc.KeyB64)
	if err != nil || len(raw) != keyLen {
		return nil, errors.New("主密钥文件内容非法（须 32 字节 base64）")
	}
	m.key = raw
	return raw, nil
}

// Encrypt AES-256-GCM 加密（随机 nonce 前置；供 WP-03 credentials.secret_enc 使用）。
func (m *Manager) Encrypt(plaintext []byte) ([]byte, error) {
	key, err := m.load()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plaintext, nil), nil
}

// Decrypt 解密（无审计版本；业务路径请用 DecryptWithAudit——SPEC 13.2 解密必进审计）。
func (m *Manager) Decrypt(blob []byte) ([]byte, error) {
	key, err := m.load()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(blob) < gcm.NonceSize() {
		return nil, errors.New("密文长度非法")
	}
	return gcm.Open(nil, blob[:gcm.NonceSize()], blob[gcm.NonceSize():], nil)
}

// DecryptWithAudit 解密 + 强制审计（成功/失败均记；SPEC 13.2「解密必进审计」钩子，
// WP-03 凭据链对本方法的唯一消费入口）。审计只记事件与指纹掩码，禁记任何密文/明文材料。
func (m *Manager) DecryptWithAudit(db *repo.DB, actorID *int64, actorName, targetType, targetID string, blob []byte) ([]byte, error) {
	plain, err := m.Decrypt(blob)
	entry := repo.AuditEntry{
		ActorID: actorID, ActorName: actorName,
		Action:     "credential_decrypt",
		TargetType: targetType, TargetID: targetID,
	}
	if err != nil {
		entry.Result = "failed"
		entry.ErrorClass = "decrypt_failed"
		_ = db.AppendAudit(entry)
		return nil, err
	}
	_ = db.AppendAudit(entry)
	return plain, nil
}

func nowMs() int64 {
	return time.Now().UTC().UnixMilli()
}

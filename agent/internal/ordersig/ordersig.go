// Package ordersig —— WP-10 订单包 Agent 侧验签（缺口清单 A-3 剩余面；SPEC 11.7 订单包表、
// 11.6 兼容铁律、11.10 指令签名段、DESIGN §13.4）。
//
// 职责面（本包边界）：
//   - canonical JSON 复验口径：与平台侧同一套定版规则（UTF-8、无空白、对象键字典序、整数原样，
//     SPEC 11.7 签名行「字段排序与编码规则在 DESIGN 定死，执行者不许自由发挥序列化」）——
//     本实现为跨模块复刻（agent 与 backend 分模块、backend/internal 不可跨仓引用），字节级
//     兼容由钉版向量单测钉死（后端真实签名算法产出的向量随仓校验）；
//   - 签名载荷推导：收到的订单包原文（raw JSON）解码 → 去 signature 键 → canonical 序列化。
//     从原文推导而非结构体回组：SPEC 11.6「未知字段一律忽略」是对消费语义的豁免，不是对签名
//     覆盖面的豁免——平台未来新增字段随其签名覆盖，本包按原文复验照样通过（前向兼容）；若按
//     结构体回组会丢未知字段致验签假败，故禁；
//   - 六字段绑定校验：签名载荷须含 order_id/host_id/epoch/target_version/content_hash/expires_at
//     全量键（SPEC 11.7 签名行「不许只签哈希留其余字段裸奔」——签名合法但缺键的包照样拒收）。
//     键在位即校验，值语义（非零/过期/schema 枚举）不在本包；
//   - Ed25519 验签：base64 std 签名，载荷见上；验不过整单拒绝（SPEC 11.7「Agent 验签不过整单拒绝」）。
//
// 边界登记（不越账，缺口清单 A-3 之外的项不动）：
//   - 拉单循环与四验（版本单调/纪元围栏/未过期/内容哈希自洽）与令牌核验的调用点归 B-1 executor
//     （本包不拉单、不执行、不回执）；
//   - 防重放四件套、验签失败连续 ≥3 次自动冻结执行面归 C-1；
//   - 平台公钥注入通道（内置/首装注入、SSH bootstrap 带外校验、换钥走 Agent 升级通道、不许配置
//     文件热换——SPEC 11.6/11.10）归发布面/C-1：本包只提供 ParsePubKey 解析位（base64 std 32B），
//     不做密钥文件管理与钉定；
//   - 订单 journal/epoch 文件归 B-4/B-5；未知 order_type/action 的 rejected_proto 判定归执行循环
//     （SPEC 11.6「未知枚举值不许猜」——验签受理与协议判定分账）。
package ordersig

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
)

// VerifyError 验签失败分类（分类供上层如实登记/计数；冻结计数逻辑归 C-1 不在本包）。
type VerifyError struct {
	Class  string // parse | signature_format | binding | verify_failed
	Detail string
}

func (e *VerifyError) Error() string {
	return fmt.Sprintf("ordersig %s: %s", e.Class, e.Detail)
}

func errf(class, format string, a ...any) *VerifyError {
	return &VerifyError{Class: class, Detail: fmt.Sprintf(format, a...)}
}

// Package 订单包（pull 响应 order 位；字段与 JSON 标签同平台侧定版契约——SPEC 11.7 订单包表。
// 跨模块声明复刻：仅用于验签后的类型化取值，canonical 推导不走本结构体（见包头注释））。
type Package struct {
	OrderSchema     int         `json:"order_schema"`
	OrderID         string      `json:"order_id"`
	OrderType       string      `json:"order_type"`
	HostID          int64       `json:"host_id"`
	PlanHash        string      `json:"plan_hash"`
	ManifestVersion int64       `json:"manifest_version"`
	TargetVersion   string      `json:"target_version"`
	ContentHash     string      `json:"content_hash"`
	IssuedAt        string      `json:"issued_at"`
	ExpiresAt       string      `json:"expires_at"`
	ExecutionToken  ExecToken   `json:"execution_token"`
	Steps           []OrderStep `json:"steps"`
	Signature       string      `json:"signature"`
}

// ExecToken execution_token 位（SPEC 11.7；epoch 为签名载荷六字段之一）。
type ExecToken struct {
	TokenID string `json:"token_id"`
	Epoch   int64  `json:"epoch"`
}

// OrderStep steps[] 单步（只类型化取值；动作语义执行归 B-1/filetx，本包不解释）。
type OrderStep struct {
	StepID       string   `json:"step_id"`
	Action       string   `json:"action"`
	Path         string   `json:"path,omitempty"`
	ContentB64   string   `json:"content_b64,omitempty"`
	Mode         string   `json:"mode,omitempty"`
	Unit         string   `json:"unit,omitempty"`
	Op           string   `json:"op,omitempty"`
	Argv         []string `json:"argv,omitempty"`
	ExpectExit   *int     `json:"expect_exit,omitempty"`
	URL          string   `json:"url,omitempty"`
	ExpectStatus *int     `json:"expect_status,omitempty"`
	Seconds      *int     `json:"seconds,omitempty"`
}

// ---- canonical JSON（与平台侧同一套定版规则；跨实现字节级兼容由向量单测钉死）----

// CanonicalJSON 确定性序列化：map 键字典序、无空白、整数原样。
func CanonicalJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var tree any
	if err := dec.Decode(&tree); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, tree); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch t := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, err := json.Marshal(k)
			if err != nil {
				return err
			}
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeCanonical(buf, t[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, e := range t {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, e); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case json.Number:
		buf.WriteString(t.String())
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}

// PayloadOf 签名载荷：订单包原文解码 → 去 signature 键 → canonical 序列化。
// 从原文推导（保留未知字段，前向兼容见包头注释），禁结构体回组。
func PayloadOf(pkgRaw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(pkgRaw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, errf("parse", "订单包 JSON 解析失败: %v", err)
	}
	if m == nil {
		return nil, errf("parse", "订单包不是 JSON 对象")
	}
	delete(m, "signature")
	c, err := CanonicalJSON(m)
	if err != nil {
		return nil, errf("parse", "canonical 序列化失败: %v", err)
	}
	return c, nil
}

// bindingKeys 六字段绑定键（SPEC 11.7 签名行：载荷须含全量字段；epoch 位于 execution_token 内）。
var bindingKeys = []string{"order_id", "host_id", "target_version", "content_hash", "expires_at"}

// checkBinding 六字段键在位校验：order_id/host_id/target_version/content_hash/expires_at
// 顶层键 + execution_token.epoch 内层键。键在位即过，值语义归执行循环四验（B-1）。
func checkBinding(payloadMap map[string]any) error {
	for _, k := range bindingKeys {
		if _, ok := payloadMap[k]; !ok {
			return errf("binding", "签名载荷缺绑定字段: %s（SPEC 11.7 六字段全量）", k)
		}
	}
	tok, ok := payloadMap["execution_token"]
	if !ok {
		return errf("binding", "签名载荷缺绑定字段: execution_token（SPEC 11.7 六字段全量）")
	}
	tokMap, ok := tok.(map[string]any)
	if !ok {
		return errf("binding", "execution_token 非对象，epoch 键不可定位")
	}
	if _, ok := tokMap["epoch"]; !ok {
		return errf("binding", "签名载荷缺绑定字段: execution_token.epoch（SPEC 11.7 六字段全量）")
	}
	return nil
}

// Verify 订单包验签全流程：解析 → 签名格式 → 六字段绑定 → canonical 载荷 → Ed25519 验签。
// 通过返回类型化包（未知字段已按 11.6 忽略，类型化取值仅供上层；原文以 pkgRaw 为准）。
func Verify(pub ed25519.PublicKey, pkgRaw []byte) (*Package, error) {
	if len(pub) != ed25519.PublicKeySize {
		return nil, errf("verify_failed", "公钥长度非法（须 32B ed25519）")
	}
	// 原文解码两份用途：map 供载荷推导与绑定校验，结构体供类型化返回。
	dec := json.NewDecoder(bytes.NewReader(pkgRaw))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, errf("parse", "订单包 JSON 解析失败: %v", err)
	}
	if m == nil {
		return nil, errf("parse", "订单包不是 JSON 对象")
	}
	sigB64Raw, ok := m["signature"]
	if !ok {
		return nil, errf("signature_format", "订单包缺 signature 键")
	}
	sigB64, ok := sigB64Raw.(string)
	if !ok || sigB64 == "" {
		return nil, errf("signature_format", "signature 非字符串或为空")
	}
	sig, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		return nil, errf("signature_format", "signature base64 解码失败: %v", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, errf("signature_format", "signature 长度非法（得 %dB，须 %dB）", len(sig), ed25519.SignatureSize)
	}
	// 绑定校验在载荷推导后的同一张 map 上做（去 signature 键即载荷域）。
	delete(m, "signature")
	if err := checkBinding(m); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, m); err != nil {
		return nil, errf("parse", "canonical 序列化失败: %v", err)
	}
	if !ed25519.Verify(pub, buf.Bytes(), sig) {
		return nil, errf("verify_failed", "Ed25519 验签不过（载荷或签名被改/公钥不符）")
	}
	pkg := &Package{}
	if err := json.Unmarshal(pkgRaw, pkg); err != nil {
		return nil, errf("parse", "订单包类型化解析失败: %v", err)
	}
	return pkg, nil
}

// ParsePubKey 平台公钥解析位（base64 std 32B；注入通道本身归发布面/C-1，见包头注释）。
func ParsePubKey(b64 string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("ordersig 公钥 base64 解码失败: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("ordersig 公钥长度非法（得 %dB，须 %dB）", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// Fingerprint 公钥指纹（sha256 前 16 hex，与平台侧同式；对外只露指纹不露密钥材料）。
func Fingerprint(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return fmt.Sprintf("%x", sum[:])[:16]
}

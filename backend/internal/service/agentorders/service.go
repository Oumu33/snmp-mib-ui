// Package agentorders —— WP-10 执行面订单封包与签发服务（缺口清单 A-1；SPEC 11.7、DESIGN §13.4）。
//
// 职责面（本线边界）：
//   - canonical JSON 定版：UTF-8、无空白、对象键字典序排序、整数原样（跨实现可复验的确定性序列化）；
//   - Ed25519 订单签名：签名载荷 = 全包 canonical JSON 去除 signature 键（载荷含 order_id/host_id/epoch/
//     target_version/content_hash/expires_at 六字段全量——改任何一字段签名即失效，SPEC 11.7 签名行）；
//   - 发单（Issue）：入参校验（order_type 四值/steps action 六值/结构化参数/sleep≤300s）→ plan_hash
//     幂等 → 落单 → 组包签名后补；
//   - 组包（BuildPackage）：pull 交付面用，附带 execution_token 与 server_time 锚点由 api 层回填。
//
// 边界登记（不越账）：密钥对管理/轮换/Agent 侧公钥分发与验签冻结（C-1）、订单 journal（B-4）、
// ledger 对账（A-5）不在本包——签名密钥文件仅按主密钥同款纪律（0600/目录 0700/指纹对外）托管。
package agentorders

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentup"
)

// Service 执行面订单服务（DB + 签名密钥）。
type Service struct {
	DB     *repo.DB
	keyDir string // 密钥文件目录（order_signing.key；缺省 <data>/keys）
}

// New 装配（keyDir 为空则不启用签名——Issue/BuildPackage 显式报错，禁静默无签交付）。
func New(db *repo.DB, keyDir string) *Service {
	return &Service{DB: db, keyDir: keyDir}
}

// ---- canonical JSON（定版规则见包头注释；跨实现复验口径）----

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

// ---- 签名密钥（托管纪律同主密钥：文件 0600、目录 0700、对外只露指纹）----

const keyFile = "order_signing.key"

type keyDoc struct {
	Version     int    `json:"version"`
	SeedB64     string `json:"seed_b64"`    // ed25519 私钥 seed（32B）
	PubkeyB64   string `json:"pubkey_b64"`  // 公钥（32B）
	Fingerprint string `json:"fingerprint"` // sha256(pubkey) 前 16 hex
	CreatedAt   int64  `json:"created_at"`
}

// FingerprintOf 公钥指纹（sha256 前 16 hex；对外只回指纹，禁回密钥材料）。
func FingerprintOf(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])[:16]
}

// loadOrGenerateKey 载入或首用生成签名密钥（生成即落盘 0600；主密钥不在本线触碰范围）。
func (s *Service) loadOrGenerateKey() (ed25519.PrivateKey, ed25519.PublicKey, error) {
	if s.keyDir == "" {
		return nil, nil, fmt.Errorf("签名密钥目录未装配（禁无签交付）")
	}
	path := filepath.Join(s.keyDir, keyFile)
	if b, err := os.ReadFile(path); err == nil {
		var doc keyDoc
		if err := json.Unmarshal(b, &doc); err != nil {
			return nil, nil, fmt.Errorf("签名密钥文件解析失败: %w", err)
		}
		seed, err := base64.StdEncoding.DecodeString(doc.SeedB64)
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, nil, fmt.Errorf("签名密钥 seed 非法")
		}
		priv := ed25519.NewKeyFromSeed(seed)
		return priv, priv.Public().(ed25519.PublicKey), nil
	}
	if _, err := os.Stat(path); err == nil {
		return nil, nil, fmt.Errorf("签名密钥文件存在但不可读: %s", path)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("生成签名密钥失败: %w", err)
	}
	doc := keyDoc{Version: 1, SeedB64: base64.StdEncoding.EncodeToString(priv.Seed()),
		PubkeyB64: base64.StdEncoding.EncodeToString(pub), Fingerprint: FingerprintOf(pub),
		CreatedAt: time.Now().UTC().UnixMilli()}
	b, _ := json.MarshalIndent(doc, "", "  ")
	if err := os.MkdirAll(s.keyDir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("创建密钥目录失败: %w", err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return nil, nil, fmt.Errorf("写签名密钥文件失败: %w", err)
	}
	return priv, pub, nil
}

// PubkeyFingerprint 当前签名公钥指纹（未装配/未生成时经首用生成路径；对外只露指纹）。
func (s *Service) PubkeyFingerprint() (string, error) {
	_, pub, err := s.loadOrGenerateKey()
	if err != nil {
		return "", err
	}
	return FingerprintOf(pub), nil
}

// ---- 发单 ----

// IssueIn 发单入参（api 层传入；校验在本包——禁自由 shell 文本、六值白名单）。
type IssueIn struct {
	HostID          int64
	OrderType       string
	ManifestVersion int64
	TargetVersion   string
	ContentHash     string
	Steps           []model.AgentOrderStep
	ExpiresInMs     int64 // 缺省 24h（设计值；发单方按计划标注延长，SPEC 11.8 租约段同源）
	CreatedBy       string
	Remark          string
}

// ErrIssue 无效发单入参（api 层映射 400 bad_request）。
type stepError struct{ msg string }

func (e *stepError) Error() string { return e.msg }

func badStep(format string, a ...any) error {
	return &stepError{msg: fmt.Sprintf(format, a...)}
}

// ValidateSteps steps 校验：step_id 必填唯一、action 六值白名单、各 action 结构化必填位、sleep≤300s。
func ValidateSteps(steps []model.AgentOrderStep) error {
	seen := map[string]bool{}
	for i, st := range steps {
		if st.StepID == "" {
			return badStep("steps[%d] 缺 step_id", i)
		}
		if seen[st.StepID] {
			return badStep("steps[%d] step_id 重复: %s", i, st.StepID)
		}
		seen[st.StepID] = true
		if !model.LegalStepAction(st.Action) {
			return badStep("steps[%d] action 非法（六值白名单）: %s", i, st.Action)
		}
		switch st.Action {
		case model.StepActionWriteFile:
			if st.Path == "" || st.ContentB64 == "" {
				return badStep("steps[%d] write_file 需 path+content_b64（全量，一期不做 content_ref）", i)
			}
		case model.StepActionServiceAction:
			if st.Unit == "" || !model.LegalServiceOp(st.Op) {
				return badStep("steps[%d] service_action 需 unit + op(start|stop|restart|reload)", i)
			}
		case model.StepActionRunValidate:
			if len(st.Argv) == 0 || st.ExpectExit == nil {
				return badStep("steps[%d] run_validate 需 argv（结构化数组，禁 shell 字符串）+ expect_exit", i)
			}
		case model.StepActionHTTPProbe:
			if st.URL == "" || st.ExpectStatus == nil {
				return badStep("steps[%d] http_probe 需 url + expect_status", i)
			}
		case model.StepActionSleep:
			if st.Seconds == nil || *st.Seconds <= 0 || *st.Seconds > model.AgentOrderSleepMaxSec {
				return badStep("steps[%d] sleep 需 1..300 秒（防无界等待）", i)
			}
		case model.StepActionCaptureHash:
			if st.Path == "" {
				return badStep("steps[%d] capture_hash 需 path（受管文件）", i)
			}
		}
	}
	return nil
}

// Issue 发单：校验 → plan_hash（幂等键缺省同源）→ 落单。
// 返回既有单时 created=false（幂等重发返回同单，不另立新单）。
// 签名不在发单时落：execution_token 在签名载荷内而令牌与交付绑定发放（SPEC 11.8「租约与订单绑定」
// ——交付即发放），故签名的落包时点=首次交付（见 DeliverSigned），Agent 只会见到已签名的交付包。
func (s *Service) Issue(in IssueIn) (row *repo.AgentOrderRow, created bool, err error) {
	if !model.LegalAgentOrderType(in.OrderType) {
		return nil, false, &agentup.ServiceError{Status: 400, Code: "bad_request",
			Message: "order_type 非法（四值定版：deploy|config_update|agent_upgrade|probe_only）"}
	}
	if in.HostID <= 0 {
		return nil, false, &agentup.ServiceError{Status: 400, Code: "bad_request", Message: "host_id 非法"}
	}
	if err := ValidateSteps(in.Steps); err != nil {
		return nil, false, &agentup.ServiceError{Status: 400, Code: "bad_request", Message: err.Error()}
	}
	stepsJSON, err := json.Marshal(in.Steps)
	if err != nil {
		return nil, false, err
	}
	planHash, err := PlanHash(in.OrderType, in.HostID, in.ManifestVersion, in.TargetVersion, in.ContentHash, stepsJSON)
	if err != nil {
		return nil, false, err
	}
	expires := in.ExpiresInMs
	if expires <= 0 {
		expires = 24 * 3600 * 1000 // 缺省 24h 设计值
	}
	ts := time.Now().UTC().UnixMilli()
	row, created, err = s.DB.CreateAgentOrderRow(repo.NewAgentOrderIn{
		HostID: in.HostID, OrderType: in.OrderType, OrderSchema: model.AgentOrderSchemaV1,
		PlanHash: planHash, ManifestVersion: in.ManifestVersion, TargetVersion: in.TargetVersion,
		ContentHash: in.ContentHash, Steps: stepsJSON, IssuedAt: ts, ExpiresAt: ts + expires,
		CreatedBy: in.CreatedBy, IdempotencyKey: planHash, Remark: in.Remark,
	})
	if err != nil {
		return nil, false, err
	}
	return row, created, nil
}

// DeliverSigned 交付面组包并签名（pull 首交付与幂等重交付共用）：
// 交付闸（A-4 仲裁对称面：ssh_fallback 持牌未过期期间 agent 拉单不得夺牌——SPEC 11.8 单写者
// 铁律，双通道对称同查；本通道自持牌或无牌照常续行）→ 令牌幂等发放（同订单重试复用同纪元——
// 崩溃窗口不重复递增）→ 组包（execution_token 在载荷内）→ Ed25519 签名 → 落库。
// 重交付按 exec_tokens 反查同一 epoch，返回同一签名包（SPEC 11.7「同 order_id 同 plan_hash
// 重复 pull 返回同包」）。
func (s *Service) DeliverSigned(o *repo.AgentOrderRow, agentID int64) (*model.AgentOrderPackage, error) {
	if o == nil {
		return nil, fmt.Errorf("订单行为空")
	}
	nowMs := time.Now().UTC().UnixMilli()
	allow, verdict, err := s.DB.ArbitrateExecWrite(o.HostID, repo.ExecTokenHolderAgent, 0, nowMs)
	if err != nil {
		return nil, err
	}
	if !allow {
		return nil, &agentup.ServiceError{Status: 409, Code: "holder_conflict",
			Message: "执行令牌仲裁拦截（" + verdict + "）：ssh_fallback 持牌未过期——单写者纪律（SPEC 11.8），" +
				"先经任务中心人工接管或等租约到期",
			Details: map[string]any{"verdict": verdict, "host_id": o.HostID, "order_id": o.OrderUID}}
	}
	epoch, tokenID, err := s.DB.IssueExecTokenForOrder(o.HostID, o.ID, nowMs, model.AgentOrderLeaseMs)
	if err != nil {
		return nil, err
	}
	pkg, err := s.BuildPackage(o, epoch, tokenID)
	if err != nil {
		return nil, err
	}
	priv, _, err := s.loadOrGenerateKey()
	if err != nil {
		return nil, err
	}
	sig, err := SignPackage(priv, pkg)
	if err != nil {
		return nil, err
	}
	pkg.Signature = sig
	// 交付标记与签名落库的次序无崩溃不不变式要求：两步均可由下一次 pull 的重交付路径幂等收敛
	// （同订单令牌复用同纪元 → 同包 → 同签名；pending 态补交付标记、签名空补签名）。
	if o.Status == model.AOStatusPending {
		if err := s.DB.MarkAgentOrderDelivered(o.ID, agentID, time.Now().UTC().UnixMilli()); err != nil {
			return nil, err
		}
	}
	if o.Signature != sig {
		if err := s.DB.SetAgentOrderSignature(o.ID, sig); err != nil {
			return nil, err
		}
	}
	return pkg, nil
}

// PlanHash 平台计划哈希：canonical JSON(order_type,host_id,manifest_version,target_version,
// content_hash,steps) 的 sha256 hex——同计划幂等键同源（SPEC 11.7 plan_hash 行）。
func PlanHash(orderType string, hostID, manifestVersion int64, targetVersion, contentHash string, stepsJSON []byte) (string, error) {
	var steps any
	if err := json.Unmarshal(stepsJSON, &steps); err != nil {
		return "", fmt.Errorf("steps JSON 解析失败: %w", err)
	}
	payload := map[string]any{
		"content_hash":     contentHash,
		"host_id":          hostID,
		"manifest_version": manifestVersion,
		"order_type":       orderType,
		"steps":            steps,
		"target_version":   targetVersion,
	}
	c, err := CanonicalJSON(payload)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(c)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// ---- 组包与签名 ----

// BuildPackage 由订单行组 pull 交付包（epoch<=0 时 execution_token 为占位零值——仅发单后补签名
// 场景使用；交付面必传交付时发放的真实 epoch）。
func (s *Service) BuildPackage(o *repo.AgentOrderRow, epoch int64, tokenID string) (*model.AgentOrderPackage, error) {
	if o == nil {
		return nil, fmt.Errorf("订单行为空")
	}
	var steps []model.AgentOrderStep
	if err := json.Unmarshal(o.Steps, &steps); err != nil {
		return nil, fmt.Errorf("steps 解析失败: %w", err)
	}
	pkg := &model.AgentOrderPackage{
		OrderSchema:     int(o.OrderSchema),
		OrderID:         o.OrderUID,
		OrderType:       o.OrderType,
		HostID:          o.HostID,
		PlanHash:        o.PlanHash,
		ManifestVersion: o.ManifestVersion,
		TargetVersion:   o.TargetVersion,
		ContentHash:     o.ContentHash,
		IssuedAt:        time.UnixMilli(o.IssuedAt).UTC().Format(time.RFC3339),
		ExpiresAt:       time.UnixMilli(o.ExpiresAt).UTC().Format(time.RFC3339),
		ExecutionToken:  model.AgentExecToken{TokenID: tokenID, Epoch: epoch},
		Steps:           steps,
	}
	return pkg, nil
}

// SignPayload 签名载荷：全包 canonical JSON 去除 signature 键（SPEC 11.7「覆盖除 signature 外全包」）。
func SignPayload(pkg *model.AgentOrderPackage) ([]byte, error) {
	raw, err := json.Marshal(pkg)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	delete(m, "signature")
	return CanonicalJSON(m)
}

// SignPackage Ed25519 签名（base64 std；载荷见 SignPayload）。
func SignPackage(priv ed25519.PrivateKey, pkg *model.AgentOrderPackage) (string, error) {
	payload, err := SignPayload(pkg)
	if err != nil {
		return "", err
	}
	sig := ed25519.Sign(priv, payload)
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyPackageSignature 参考验签实现（单测与真机核验用；Agent 侧验签归 B-1/C-1 未落码）。
func VerifyPackageSignature(pub ed25519.PublicKey, pkg *model.AgentOrderPackage) (bool, error) {
	sig, err := base64.StdEncoding.DecodeString(pkg.Signature)
	if err != nil {
		return false, err
	}
	payload, err := SignPayload(pkg)
	if err != nil {
		return false, err
	}
	return ed25519.Verify(pub, payload, sig), nil
}

// Pubkey 当前签名公钥（核验面用）。
func (s *Service) Pubkey() (ed25519.PublicKey, error) {
	_, pub, err := s.loadOrGenerateKey()
	return pub, err
}

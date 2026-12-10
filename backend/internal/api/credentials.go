// credentials.go —— 凭据档案 API 最小集（B10 部分）+ 巡检触发（6.1.2.5）。
// 红线（13.2）：secret 明文只进内存、加密落库；出参一律掩码；解密必走 DecryptWithAudit。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/credcheck"
	"mibui-fusion/backend/internal/snmpx"
)

type credentialWriteRequest struct {
	Name             string  `json:"name"`
	Kind             string  `json:"kind"`
	Secret           string  `json:"secret"` // v2c=community；v3 忽略（由 v3 口令槽组装）
	OwnerScope       *string `json:"owner_scope"`
	ValidUntil       *int64  `json:"valid_until"`
	V3Username       *string `json:"v3_username"`
	V3SecurityLevel  *string `json:"v3_security_level"`
	V3AuthProtocol   *string `json:"v3_auth_protocol"`
	V3AuthPassphrase *string `json:"v3_auth_passphrase"` // 明文入参→加密槽位
	V3PrivProtocol   *string `json:"v3_priv_protocol"`
	V3PrivPassphrase *string `json:"v3_priv_passphrase"`
	V3Context        *string `json:"v3_context"`
	SSHUser          *string `json:"ssh_user"` // 仅 ssh_password：登录用户
}

// composeV3Secret v3 口令槽位组装（secret_enc=加密 JSON；槽位引用列指向键位，禁存明文）。
func composeV3Secret(req *credentialWriteRequest) (string, string, string, error) {
	if req.V3AuthPassphrase == nil || *req.V3AuthPassphrase == "" || req.V3PrivPassphrase == nil {
		return "", "", "", fmt.Errorf("v3 档案必须提供 auth/priv 口令（加密为槽位载荷；禁明文落库）")
	}
	b, _ := json.Marshal(map[string]string{"auth": *req.V3AuthPassphrase, "priv": *req.V3PrivPassphrase})
	return string(b), "secret_enc#auth", "secret_enc#priv", nil
}

func (s *Server) credentialOut(c *model.Credential) gin.H {
	// 只读语义只属 SNMP 凭据（6.1.2.1 写社区禁建档）；SSH 部署凭据（WP-04）是通道执行材料，不标 read_only
	readOnly := c.Kind == model.CredentialKindSNMPv2c || c.Kind == model.CredentialKindSNMPv3
	roNote := "SNMP 凭据全平台只读（6.1.2.1）：写社区/写权限一律禁建档；本档案即只读凭据"
	if !readOnly {
		roNote = "SSH 部署通道凭据（WP-04）：专用部署账户使用，密钥材料加密落库、只驻内存，禁明文出参/入日志"
	}
	if c.Kind == model.CredentialKindSSHPassword {
		roNote = "SSH 口令凭据（临时方案）：口令加密落库、只驻内存，禁明文出参/入日志；登录名取主机档案 ssh_user"
	}
	return gin.H{
		"id": c.ID, "name": c.Name, "kind": c.Kind, "secret_masked": c.SecretMasked,
		"owner_scope": c.OwnerScope, "valid_until": c.ValidUntil, "status": c.Status, "revoked_at": c.RevokedAt,
		"last_check_at": c.LastCheckAt, "last_check_result": c.LastCheckResult,
		"v3_security_level": c.V3SecurityLevel, "v3_auth_protocol": c.V3AuthProtocol,
		"v3_auth_passphrase_ref": c.V3AuthPassphraseRef, "v3_priv_protocol": c.V3PrivProtocol,
		"v3_priv_passphrase_ref": c.V3PrivPassphraseRef, "v3_username": c.V3Username, "v3_context": c.V3Context, "ssh_user": c.SSHUser,
		"created_at": c.CreatedAt, "updated_at": c.UpdatedAt,
		"read_only":      readOnly,
		"read_only_note": roNote,
	}
}

// handleListCredentials GET /api/credentials。
func (s *Server) handleListCredentials(c *gin.Context) {
	creds, err := s.DB.ListCredentials()
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	dataTime, _ := s.DB.CredentialsDataTime()
	data := make([]gin.H, 0, len(creds))
	for i := range creds {
		data = append(data, s.credentialOut(&creds[i]))
	}
	c.JSON(http.StatusOK, gin.H{"data": data, "total": len(data), "generated_at": nowMs(), "data_time": dataTimeOut(dataTime)})
}

// handleCreateCredential POST /api/credentials（只读建档；明文入参即加密，禁回显）。
func (s *Server) handleCreateCredential(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req credentialWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	p := model.CredentialWriteParams{
		Name: req.Name, Kind: req.Kind, OwnerScope: req.OwnerScope, ValidUntil: req.ValidUntil,
		V3SecurityLevel: req.V3SecurityLevel, V3AuthProtocol: req.V3AuthProtocol,
		V3PrivProtocol: req.V3PrivProtocol, V3Username: req.V3Username, V3Context: req.V3Context, SSHUser: req.SSHUser,
	}
	switch req.Kind {
	case model.CredentialKindSNMPv2c:
		p.Secret = req.Secret
		if p.Secret == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "v2c 档案必须提供 secret（community 串）", nil)
			return
		}
	case model.CredentialKindSNMPv3:
		secret, authRef, privRef, err := composeV3Secret(&req)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", err.Error(), nil)
			return
		}
		p.Secret = secret
		p.V3AuthPassphraseRef, p.V3PrivPassphraseRef = &authRef, &privRef
		req.V3AuthPassphrase, req.V3PrivPassphrase = nil, nil // 明文只在本次请求内存中，即刻丢弃
	case model.CredentialKindDeviceSSH:
		// WP-04 放开：SSH 私钥 PEM（OpenSSH 格式），明文只经本次请求内存 → AES-GCM 密文。
		p.Secret = req.Secret
		if p.Secret == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "SSH 档案必须提供 secret（OpenSSH PEM 私钥）", nil)
			return
		}
	case model.CredentialKindSSHPassword:
		// 契约 §1：SSH 密码登录（临时方案）；密码明文只经本次请求内存 → AES-GCM 密文，ssh_user 由档案自带。
		p.Secret = req.Secret
		if p.Secret == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "ssh_password 档案必须提供 secret（登录密码）", nil)
			return
		}
	case model.CredentialKindAPIToken:
		// H4：通用 API 令牌（Grafana API key 或 user:pass），明文只经本次请求内存 → AES-GCM 密文。
		p.Secret = req.Secret
		if p.Secret == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "api_token 档案必须提供 secret", nil)
			return
		}
	default:
		errBody(c, http.StatusBadRequest, "bad_request", "kind 只许 snmp_v2c|snmp_v3|device_config_ssh|api_token|ssh_password", nil)
		return
	}
	id, err := s.DB.CreateCredential(s.MK.Encrypt, p, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_credential", err.Error(), nil)
		return
	}
	full, _ := s.DB.GetCredentialFullByID(id)
	c.JSON(http.StatusCreated, gin.H{"data": s.credentialOut(&full.Credential), "generated_at": nowMs(),
		"note": "明文只在本次请求内存中出现，出参即掩码；解密必经 DecryptWithAudit 审计"})
}

// handleUpdateCredential PUT /api/credentials/:id（改档；轮换四步的档案侧终点——设备侧加新/实测过/删旧由流程约束）。
func (s *Server) handleUpdateCredential(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "凭据 ID 非法", nil)
		return
	}
	var req credentialWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	p := model.CredentialWriteParams{
		Name: req.Name, Kind: req.Kind, OwnerScope: req.OwnerScope, ValidUntil: req.ValidUntil,
		V3SecurityLevel: req.V3SecurityLevel, V3AuthProtocol: req.V3AuthProtocol,
		V3PrivProtocol: req.V3PrivProtocol, V3Username: req.V3Username, V3Context: req.V3Context, SSHUser: req.SSHUser,
		Secret: "__unchanged__",
	}
	switch req.Kind {
	case model.CredentialKindSNMPv2c:
		if req.Secret != "" && req.Secret != "__unchanged__" {
			p.Secret = req.Secret
		}
	case model.CredentialKindSNMPv3:
		if (req.V3AuthPassphrase != nil && *req.V3AuthPassphrase != "") || req.V3PrivPassphrase != nil {
			secret, authRef, privRef, err := composeV3Secret(&req)
			if err != nil {
				errBody(c, http.StatusBadRequest, "bad_request", err.Error(), nil)
				return
			}
			p.Secret = secret
			p.V3AuthPassphraseRef, p.V3PrivPassphraseRef = &authRef, &privRef
		}
	case model.CredentialKindDeviceSSH:
		if req.Secret != "" && req.Secret != "__unchanged__" {
			p.Secret = req.Secret
		}
	case model.CredentialKindSSHPassword:
		if req.Secret != "" && req.Secret != "__unchanged__" {
			p.Secret = req.Secret
		}
	case model.CredentialKindAPIToken:
		if req.Secret != "" && req.Secret != "__unchanged__" {
			p.Secret = req.Secret
		}
	default:
		errBody(c, http.StatusBadRequest, "bad_request", "kind 只许 snmp_v2c|snmp_v3|device_config_ssh|api_token|ssh_password", nil)
		return
	}
	ok2, err := s.DB.UpdateCredential(s.MK.Encrypt, id, p, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_credential", err.Error(), nil)
		return
	}
	if !ok2 {
		errBody(c, http.StatusNotFound, "not_found", "凭据档案不存在", nil)
		return
	}
	full, _ := s.DB.GetCredentialFullByID(id)
	c.JSON(http.StatusOK, gin.H{"data": s.credentialOut(&full.Credential), "generated_at": nowMs(),
		"note": "改档案一处全网生效：引用该档案的设备下次采集/巡检即用新凭据（6.1.2 轮换口径的档案侧终点）"})
}

// handleCheckCredential POST /api/credentials/:id/check —— 巡检（6.1.2.5；H14 补齐）：
// 目标三源——①自动：SNMP 类对引用设备、SSH 类对引用主机（可 device_id 缩小到单台）；
// ②指定目标 body.target{host,port?,ssh_user?}：未绑档案/建档时即可对指定目标检活。
// SNMP=单 GET sysUpTime.0；SSH=真实密钥认证尝试（引用主机强制比对登记指纹）。
// 四类分类入库，分类突变落审计。api_token 无目标端点语义，如实回不支持原因。
// body: {device_id?: number, target?: {host: string, port?: number, ssh_user?: string}}。
func (s *Server) handleCheckCredential(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "凭据 ID 非法", nil)
		return
	}
	var body struct {
		DeviceID *int64 `json:"device_id"`
		Target   *struct {
			Host    string `json:"host"`
			Port    int    `json:"port"`
			SSHUser string `json:"ssh_user"`
		} `json:"target"`
	}
	_ = c.ShouldBindJSON(&body)
	full, err := s.DB.GetCredentialFullByID(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if full == nil {
		errBody(c, http.StatusNotFound, "not_found", "凭据档案不存在", nil)
		return
	}
	cred := full.Credential
	if ok, reason := credcheck.Supported(cred.Kind); !ok {
		errBody(c, http.StatusUnprocessableEntity, "check_unsupported", reason, gin.H{"credential_id": id})
		return
	}
	// 目标解析
	var targets []credcheck.Target
	if body.Target != nil && body.Target.Host != "" {
		t := credcheck.Target{Type: "adhoc", Name: body.Target.Host, IP: body.Target.Host,
			Port: body.Target.Port, SSHUser: body.Target.SSHUser}
		if model.IsSSHCredentialKind(cred.Kind) {
			if t.Port <= 0 {
				t.Port = 22
			}
			if t.SSHUser == "" && cred.SSHUser != nil {
				t.SSHUser = *cred.SSHUser // ssh_password 档案自带用户兜底
			}
			if t.SSHUser == "" {
				errBody(c, http.StatusBadRequest, "bad_request",
					"SSH 凭据指定目标巡检必须提供 ssh_user（用哪个账号尝试登录）", nil)
				return
			}
		} else if t.Port <= 0 {
			t.Port = 161
		}
		targets = []credcheck.Target{t}
	} else {
		targets, err = credcheck.ResolveAutoTargets(s.DB, cred)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		if body.DeviceID != nil {
			filtered := targets[:0]
			for _, t := range targets {
				if t.DeviceID == *body.DeviceID {
					filtered = append(filtered, t)
				}
			}
			targets = filtered
		}
		if len(targets) == 0 {
			errBody(c, http.StatusUnprocessableEntity, "no_check_target",
				"无巡检目标：该档案尚无引用它的设备/主机；可传 target{host,port,ssh_user} 对指定目标检活（6.1.2.5）",
				gin.H{"credential_id": id})
			return
		}
	}
	// 解密（必进审计——SPEC 13.2；解密值只驻内存）
	plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
		fmt.Sprintf("%d", id), full.SecretEnc)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "decrypt_failed", "凭据解密失败（审计已留痕）", nil)
		return
	}
	results, worst, err := credcheck.CheckTargets(cred, plain, targets)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_credential", err.Error(), nil)
		return
	}
	// 巡检结果落库 + 突变审计（错峰口径：巡检不与整点轮询高峰撞车——本端点为人工触发，错峰由触发方保证，注记随行）
	detail, _ := json.Marshal(map[string]any{"results": results, "worst": worst,
		"note": "巡检目标=引用设备/引用主机/指定目标（H14）；SNMP=单 GET sysUpTime.0、SSH=真实密钥认证尝试；" +
			"分类突变经 last_check_result 对比落 credential_check_flap 审计；巡检须错峰（人工触发请避开整点轮询高峰）",
		"values_present": worst == model.CheckOK,
		"redline":        "巡检记录只记档案名与结果分类，永不记值（6.1.2.3）——本 detail 不含任何取值"})
	_ = s.DB.RecordCheckResult(id, worst, detail, repo.AuditActor{ID: &u.ID, Name: u.Username})
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"credential_id": id, "worst": worst, "results": results},
		"generated_at": nowMs()})
}

// buildAuth 档案→SNMP 会话凭据（实现已下沉 service/credcheck.BuildSNMPAuth，本处保留薄封装供既有消费方）。
func (s *Server) buildAuth(c model.Credential, plain []byte) (*snmpx.Auth, error) {
	return credcheck.BuildSNMPAuth(c, plain)
}

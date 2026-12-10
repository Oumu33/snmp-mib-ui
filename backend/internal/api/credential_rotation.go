// credential_rotation.go —— 凭据状态化轮换 API（SPEC 6.1.2 第 4 条）。
// 流程：POST /api/credentials/:id/rotations 发起（新值草稿）→ POST
// /api/credential-rotations/:rid/test 实测（复用 credcheck 巡检执行面，以新值对
// 引用设备/主机或指定目标真检活）→ /switch 切换生效 → /complete 确认删旧；
// switched 窗口内可 /rollback 回退；切换前可 /cancel。
// 硬门在 repo 层（非 tested 不许切换等），本层只做入参/解密/目标解析与错误映射。
// 红线（13.2）：secret 明文只进内存、加密落草稿；出参一律掩码；解密必走 DecryptWithAudit。
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/credcheck"
)

func rotationOut(r *repo.RotationRow) gin.H {
	out := gin.H{
		"id": r.ID, "credential_id": r.CredentialID, "status": r.Status,
		"new_secret_masked": r.NewSecretMasked, "old_secret_masked": r.OldSecretMasked,
		"test_result": r.TestResult, "tested_at": r.TestedAt,
		"switched_at": r.SwitchedAt, "rollback_deadline": r.RollbackDeadline,
		"completed_at": r.CompletedAt, "created_by": r.CreatedBy,
		"created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
	}
	if r.TestDetail != "" {
		out["test_detail"] = json.RawMessage(r.TestDetail)
	}
	return out
}

func rotationErr(c *gin.Context, err error) {
	if errors.Is(err, repo.ErrRotationState) {
		errBody(c, http.StatusConflict, "rotation_state", err.Error(), nil)
		return
	}
	errBody(c, http.StatusUnprocessableEntity, "invalid_rotation", err.Error(), nil)
}

func parseRotationID(c *gin.Context) (int64, bool) {
	rid, err := strconv.ParseInt(c.Param("rid"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "轮换单 ID 非法", nil)
		return 0, false
	}
	return rid, true
}

// handleStartRotation POST /api/credentials/:id/rotations —— 发起轮换（新值落草稿，档案现值不动）。
// body 与建档同形（credentialWriteRequest）：v2c/ssh 给 secret；v3 给 auth/priv 口令（+可选参数覆盖）。
// api_token 无目标端点语义、实测步无从执行，状态化轮换不支持（走改档），如实拒绝。
func (s *Server) handleStartRotation(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "凭据 ID 非法", nil)
		return
	}
	full, err := s.DB.GetCredentialFullByID(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if full == nil {
		errBody(c, http.StatusNotFound, "not_found", "凭据档案不存在", nil)
		return
	}
	if full.Kind == model.CredentialKindAPIToken {
		errBody(c, http.StatusUnprocessableEntity, "rotation_unsupported",
			"api_token 无目标端点语义、无法实测，状态化轮换不支持（其实测由使用系统在调用时验证）；如需换值走改档", nil)
		return
	}
	var req credentialWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	var secret string
	v3 := model.RotationV3Params{}
	switch full.Kind {
	case model.CredentialKindSNMPv2c, model.CredentialKindDeviceSSH, model.CredentialKindSSHPassword:
		secret = req.Secret
		if secret == "" {
			errBody(c, http.StatusBadRequest, "bad_request", "轮换必须提供新 secret（v2c=新 community；ssh=新私钥 PEM）", nil)
			return
		}
	case model.CredentialKindSNMPv3:
		composed, authRef, privRef, err := composeV3Secret(&req)
		if err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", err.Error(), nil)
			return
		}
		secret = composed
		v3.SecurityLevel, v3.AuthProtocol, v3.PrivProtocol = req.V3SecurityLevel, req.V3AuthProtocol, req.V3PrivProtocol
		v3.Username, v3.Context = req.V3Username, req.V3Context
		v3.AuthPassphraseRef, v3.PrivPassphraseRef = &authRef, &privRef
		req.V3AuthPassphrase, req.V3PrivPassphrase = nil, nil // 明文即刻丢弃
	default:
		errBody(c, http.StatusUnprocessableEntity, "rotation_unsupported", "未知凭据类型 "+full.Kind, nil)
		return
	}
	r, err := s.DB.CreateRotation(s.MK.Encrypt, id, secret, v3, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		rotationErr(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"data": rotationOut(r), "generated_at": nowMs(),
		"note": "轮换第 1 步完成：新值只落草稿、档案现值未动；请先在设备/主机侧加新凭据，再对本单执行实测（第 2 步），实测通过才许切换"})
}

// handleListRotations GET /api/credentials/:id/rotations —— 某档案轮换单清单（新→旧）。
func (s *Server) handleListRotations(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "凭据 ID 非法", nil)
		return
	}
	rows, err := s.DB.ListRotations(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	data := make([]gin.H, 0, len(rows))
	for i := range rows {
		data = append(data, rotationOut(&repo.RotationRow{CredentialRotation: rows[i]}))
	}
	c.JSON(http.StatusOK, gin.H{"data": data, "total": len(data), "generated_at": nowMs()})
}

// handleGetRotation GET /api/credential-rotations/:rid。
func (s *Server) handleGetRotation(c *gin.Context) {
	rid, ok := parseRotationID(c)
	if !ok {
		return
	}
	r, err := s.DB.GetRotationByID(rid)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if r == nil {
		errBody(c, http.StatusNotFound, "not_found", "轮换单不存在", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rotationOut(r), "generated_at": nowMs()})
}

// applyRotationV3 把轮换单的新 v3 参数覆盖施加到临时档案副本（实测用，不落库）。
func applyRotationV3(cred *model.Credential, v3json string) {
	if v3json == "" {
		return
	}
	var v3 model.RotationV3Params
	if err := json.Unmarshal([]byte(v3json), &v3); err != nil {
		return
	}
	if v3.SecurityLevel != nil {
		cred.V3SecurityLevel = v3.SecurityLevel
	}
	if v3.AuthProtocol != nil {
		cred.V3AuthProtocol = v3.AuthProtocol
	}
	if v3.AuthPassphraseRef != nil {
		cred.V3AuthPassphraseRef = v3.AuthPassphraseRef
	}
	if v3.PrivProtocol != nil {
		cred.V3PrivProtocol = v3.PrivProtocol
	}
	if v3.PrivPassphraseRef != nil {
		cred.V3PrivPassphraseRef = v3.PrivPassphraseRef
	}
	if v3.Username != nil {
		cred.V3Username = v3.Username
	}
	if v3.Context != nil {
		cred.V3Context = v3.Context
	}
}

// handleTestRotation POST /api/credential-rotations/:rid/test —— 实测（轮换第 2 步）。
// 以草稿新值复用 credcheck 对目标真检活：目标解析与凭据巡检同口径（自动=引用
// 设备/主机，可 device_id 缩小；或 body.target 指定目标）。结果只落轮换单，
// 不写档案 last_check（那是现值巡检的账，禁混）。
// body: {device_id?: number, target?: {host: string, port?: number, ssh_user?: string}}。
func (s *Server) handleTestRotation(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	rid, ok := parseRotationID(c)
	if !ok {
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
	r, err := s.DB.GetRotationByID(rid)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if r == nil {
		errBody(c, http.StatusNotFound, "not_found", "轮换单不存在", nil)
		return
	}
	switch r.Status {
	case model.RotationStatusPendingTest, model.RotationStatusTestFailed, model.RotationStatusTested:
	default:
		errBody(c, http.StatusConflict, "rotation_state",
			fmt.Sprintf("轮换单状态 %s，不许实测", r.Status), gin.H{"rotation_id": rid})
		return
	}
	full, err := s.DB.GetCredentialFullByID(r.CredentialID)
	if err != nil || full == nil {
		errBody(c, http.StatusInternalServerError, "db_error", "取凭据档案失败", nil)
		return
	}
	cred := full.Credential
	if ok, reason := credcheck.Supported(cred.Kind); !ok {
		errBody(c, http.StatusUnprocessableEntity, "check_unsupported", reason, gin.H{"rotation_id": rid})
		return
	}
	// 目标解析（与 handleCheckCredential 同口径）
	var targets []credcheck.Target
	if body.Target != nil && body.Target.Host != "" {
		t := credcheck.Target{Type: "adhoc", Name: body.Target.Host, IP: body.Target.Host,
			Port: body.Target.Port, SSHUser: body.Target.SSHUser}
		if cred.Kind == model.CredentialKindDeviceSSH || cred.Kind == model.CredentialKindSSHPassword {
			if t.Port <= 0 {
				t.Port = 22
			}
			if t.SSHUser == "" && cred.SSHUser != nil {
				t.SSHUser = *cred.SSHUser
			}
			if t.SSHUser == "" {
				errBody(c, http.StatusBadRequest, "bad_request", "SSH 凭据指定目标实测必须提供 ssh_user", nil)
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
				"无实测目标：该档案尚无引用它的设备/主机；可传 target{host,port,ssh_user} 对指定目标实测",
				gin.H{"rotation_id": rid})
			return
		}
	}
	// 解密草稿新值（必进审计——SPEC 13.2；值只驻内存）
	plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
		fmt.Sprintf("%d", r.CredentialID), r.NewSecretEnc)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "decrypt_failed", "新值草稿解密失败（审计已留痕）", nil)
		return
	}
	testCred := cred
	applyRotationV3(&testCred, r.NewV3JSON)
	results, worst, err := credcheck.CheckTargets(testCred, plain, targets)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "invalid_credential", err.Error(), nil)
		return
	}
	detail, _ := json.Marshal(map[string]any{"results": results, "worst": worst,
		"note": "轮换实测：以草稿新值检活（SNMP 单 GET sysUpTime.0 / SSH 真实密钥认证），复用 credcheck 巡检执行面；" +
			"结果只落轮换单不写档案 last_check；只记目标与分类，永不记值（6.1.2.3）"})
	updated, err := s.DB.RecordRotationTest(rid, worst, detail, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		rotationErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rotationOut(updated), "generated_at": nowMs(),
		"note": "实测最差分类=" + worst + "；ok 才进 tested 并许切换，未过保持 test_failed 可重测"})
}

// handleSwitchRotation POST /api/credential-rotations/:rid/switch —— 切换生效（第 3 步；硬门 tested）。
func (s *Server) handleSwitchRotation(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	rid, ok := parseRotationID(c)
	if !ok {
		return
	}
	r, err := s.DB.SwitchRotation(rid, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		rotationErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rotationOut(r), "generated_at": nowMs(),
		"note": "新值已生效：引用该档案的设备下次采集即用新值；旧值转 retiring，24h 回退窗口内可回退；确认无误后执行确认删旧"})
}

// handleRollbackRotation POST /api/credential-rotations/:rid/rollback —— 窗口内回退旧值。
func (s *Server) handleRollbackRotation(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	rid, ok := parseRotationID(c)
	if !ok {
		return
	}
	r, err := s.DB.RollbackRotation(rid, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		rotationErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rotationOut(r), "generated_at": nowMs(),
		"note": "已回退：档案恢复旧值，引用设备下次采集即用旧值；本轮换单终结"})
}

// handleCompleteRotation POST /api/credential-rotations/:rid/complete —— 确认删旧（第 4 步，终态）。
func (s *Server) handleCompleteRotation(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	rid, ok := parseRotationID(c)
	if !ok {
		return
	}
	r, err := s.DB.CompleteRotation(rid, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		rotationErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rotationOut(r), "generated_at": nowMs(),
		"note": "平台侧旧值快照已销毁、不可再回退；请运维同步删除设备侧旧凭据（6.1.2 第 4 条顺序的收尾动作）"})
}

// handleCancelRotation POST /api/credential-rotations/:rid/cancel —— 切换前取消（终态）。
func (s *Server) handleCancelRotation(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	rid, ok := parseRotationID(c)
	if !ok {
		return
	}
	r, err := s.DB.CancelRotation(rid, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		rotationErr(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": rotationOut(r), "generated_at": nowMs(),
		"note": "已取消：新值草稿密文已清除，档案现值未动"})
}

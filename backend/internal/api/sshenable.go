package api

// sshenable.go —— SSH 一键启用设备 SNMP API（2026-12-10 原项目功能补齐）。
// detect（只读）→ plan（命令全文预览）→ execute（高危：确认码闸在
// isDangerPath 统一拦截 + plan 哈希绑定参数，预览后改参失效）。
// 凭据走凭据库解密（审计留痕），明文只驻内存；审计只记凭据 ID 与命令哈希。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/sshenable"
)

type sshTargetRequest struct {
	CredentialID *int64 `json:"credential_id"` // 缺省用设备绑定 ssh_credential_id
	SSHUser      string `json:"ssh_user"`      // 缺省用凭据档案 ssh_user
	SSHPort      int    `json:"ssh_port"`      // 缺省用设备 ssh_port
}

// resolveSSHTarget 组装 SSH 连接目标（凭据解密进审计，SPEC 13.2）。
func (s *Server) resolveSSHTarget(c *gin.Context, u *model.UserAuth, dev *model.Device, req sshTargetRequest) (sshenable.DialTarget, int64, bool) {
	credID := req.CredentialID
	if credID == nil {
		credID = dev.SSHCredentialID
	}
	if credID == nil {
		errBody(c, http.StatusUnprocessableEntity, "ssh_credential_unbound",
			"设备未绑定 SSH 凭据：请先在抽屉里选择凭据库中的 SSH 凭据并绑定", nil)
		return sshenable.DialTarget{}, 0, false
	}
	full, err := s.DB.GetCredentialFullByID(*credID)
	if err != nil || full == nil {
		errBody(c, http.StatusUnprocessableEntity, "ssh_credential_not_found", "SSH 凭据档案不存在", nil)
		return sshenable.DialTarget{}, 0, false
	}
	if !model.IsSSHCredentialKind(full.Kind) {
		errBody(c, http.StatusUnprocessableEntity, "ssh_credential_kind",
			"所选凭据不是 SSH 类（device_config_ssh/ssh_password）", nil)
		return sshenable.DialTarget{}, 0, false
	}
	if full.Status != model.CredentialStatusActive {
		errBody(c, http.StatusUnprocessableEntity, "ssh_credential_revoked", "SSH 凭据档案已吊销", nil)
		return sshenable.DialTarget{}, 0, false
	}
	plain, err := s.MK.DecryptWithAudit(s.DB, &u.ID, u.Username, model.AuditTargetCredential,
		fmt.Sprintf("%d", *credID), full.SecretEnc)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "decrypt_failed", "凭据解密失败（审计已留痕）", nil)
		return sshenable.DialTarget{}, 0, false
	}
	user := req.SSHUser
	if user == "" && full.SSHUser != nil {
		user = *full.SSHUser
	}
	if user == "" {
		errBody(c, http.StatusUnprocessableEntity, "ssh_user_required",
			"SSH 登录用户未定：凭据档案未带 ssh_user，请在抽屉里填写", nil)
		return sshenable.DialTarget{}, 0, false
	}
	port := req.SSHPort
	if port <= 0 {
		port = dev.SSHPort
	}
	t := sshenable.DialTarget{Host: dev.MgmtIP, Port: port, User: user}
	if dev.SSHHostFingerprint != nil {
		t.ExpectedFingerprint = *dev.SSHHostFingerprint
	}
	if full.Kind == model.CredentialKindDeviceSSH {
		t.PrivateKey = plain
	} else {
		t.Password = string(plain)
	}
	return t, *credID, true
}

func (s *Server) deviceFromParam(c *gin.Context) (*model.Device, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "设备 ID 非法", nil)
		return nil, false
	}
	dev, err := s.DB.GetDeviceFull(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return nil, false
	}
	if dev == nil {
		errBody(c, http.StatusNotFound, "not_found", "设备不存在", nil)
		return nil, false
	}
	return dev, true
}

// handleSSHSNMPDetect POST /api/devices/:id/ssh-snmp/detect（只读检测）。
func (s *Server) handleSSHSNMPDetect(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	dev, ok := s.deviceFromParam(c)
	if !ok {
		return
	}
	var req sshTargetRequest
	_ = c.ShouldBindJSON(&req)
	target, credID, ok := s.resolveSSHTarget(c, u, dev, req)
	if !ok {
		return
	}
	res, err := sshenable.Detect(target)
	detail, _ := json.Marshal(map[string]any{
		"credential_id": credID, "brand": resBrand(res), "fingerprint": resFingerprint(res),
		"snmp_enabled": resEnabled(res), "error": errString(err),
	})
	result := model.AuditResultSuccess
	if err != nil {
		result = model.AuditResultFailed
	}
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: model.AuditActionSSHSNMPDetect,
		TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", dev.ID),
		Result: result, Detail: detail,
	})
	if err != nil {
		sshErrBody(c, err)
		return
	}
	// 首次连接登记指纹（TOFU；已登记不覆盖）
	if dev.SSHHostFingerprint == nil && res.Fingerprint != "" {
		_ = s.DB.PinDeviceSSHFingerprint(dev.ID, res.Fingerprint)
	}
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs()})
}

type sshPlanRequest struct {
	Brand  string           `json:"brand"`
	Params sshenable.Params `json:"params"`
}

// handleSSHSNMPPlan POST /api/devices/:id/ssh-snmp/plan（命令全文预览，不连接设备）。
func (s *Server) handleSSHSNMPPlan(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	if _, ok := s.deviceFromParam(c); !ok {
		return
	}
	var req sshPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	plan, err := sshenable.BuildPlan(req.Brand, req.Params)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "plan_invalid", err.Error(), nil)
		return
	}
	prof, _ := sshenable.ProfileOf(req.Brand)
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"plan": plan, "source": prof.Source,
		"note": "执行前请逐条核对命令全文；execute 须带本 plan 的 hash，改参即失效须重新预览",
	}, "generated_at": nowMs()})
}

type sshExecuteRequest struct {
	sshTargetRequest
	Brand    string           `json:"brand"`
	Params   sshenable.Params `json:"params"`
	PlanHash string           `json:"plan_hash"`
	BindSNMP bool             `json:"bind_snmp_credential"` // 验证通后把参数落为设备 SNMP 凭据并绑定
}

// handleSSHSNMPExecute POST /api/devices/:id/ssh-snmp/execute（高危：
// 确认码闸由 isDangerPath 在 accessControl 统一拦截；此处再核 plan 哈希）。
func (s *Server) handleSSHSNMPExecute(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	dev, ok := s.deviceFromParam(c)
	if !ok {
		return
	}
	var req sshExecuteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.PlanHash == "" {
		errBody(c, http.StatusUnprocessableEntity, "plan_required",
			"execute 必须先预览命令全文（plan）并带 plan_hash", nil)
		return
	}
	target, credID, ok := s.resolveSSHTarget(c, u, dev, req.sshTargetRequest)
	if !ok {
		return
	}
	res, err := sshenable.Execute(target, req.Brand, req.Params, req.PlanHash, dev.Port)
	stepsOK := 0
	if res != nil {
		for _, st := range res.Steps {
			if st.OK {
				stepsOK++
			}
		}
	}
	detail, _ := json.Marshal(map[string]any{
		"credential_id": credID, "brand": req.Brand, "plan_hash": req.PlanHash,
		"steps_total": stepsLen(res), "steps_ok": stepsOK,
		"verify_ok": res != nil && res.VerifyOK, "error": errString(err),
		"note": "审计只记命令哈希与成败，不记命令文本与任何密码",
	})
	result := model.AuditResultSuccess
	if err != nil || res == nil || !res.VerifyOK {
		result = model.AuditResultFailed
	}
	_ = s.DB.AppendAudit(repo.AuditEntry{
		ActorID: &u.ID, ActorName: u.Username, Action: model.AuditActionSSHSNMPExecute,
		TargetType: model.AuditTargetDevice, TargetID: fmt.Sprintf("%d", dev.ID),
		Result: result, Detail: detail,
	})
	if err != nil {
		sshErrBody(c, err)
		return
	}
	if dev.SSHHostFingerprint == nil && res.Fingerprint != "" {
		_ = s.DB.PinDeviceSSHFingerprint(dev.ID, res.Fingerprint)
	}
	c.JSON(http.StatusOK, gin.H{"data": res, "generated_at": nowMs()})
}

// handleDeviceSSHBinding PUT /api/devices/:id/ssh-binding（绑定/解绑 SSH 凭据）。
func (s *Server) handleDeviceSSHBinding(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	dev, ok := s.deviceFromParam(c)
	if !ok {
		return
	}
	var req struct {
		CredentialID *int64 `json:"credential_id"`
		SSHPort      int    `json:"ssh_port"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "入参非法: "+err.Error(), nil)
		return
	}
	if req.CredentialID != nil {
		full, err := s.DB.GetCredentialFullByID(*req.CredentialID)
		if err != nil || full == nil {
			errBody(c, http.StatusUnprocessableEntity, "ssh_credential_not_found", "SSH 凭据档案不存在", nil)
			return
		}
		if !model.IsSSHCredentialKind(full.Kind) {
			errBody(c, http.StatusUnprocessableEntity, "ssh_credential_kind",
				"所选凭据不是 SSH 类（device_config_ssh/ssh_password）", nil)
			return
		}
	}
	if err := s.DB.UpdateDeviceSSHBinding(dev.ID, req.CredentialID, req.SSHPort,
		repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	fresh, _ := s.DB.GetDeviceFull(dev.ID)
	c.JSON(http.StatusOK, gin.H{"data": fresh, "generated_at": nowMs()})
}

// handleSSHSNMPBrands GET /api/ssh-snmp/brands（品牌档案清单+核源标注）。
func (s *Server) handleSSHSNMPBrands(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator, model.RoleViewer); !ok {
		return
	}
	type brandOut struct {
		Key      string `json:"key"`
		NameCN   string `json:"name_cn"`
		NameEN   string `json:"name_en"`
		Verified bool   `json:"verified"`
		Source   string `json:"source"`
	}
	out := []brandOut{}
	for _, p := range sshenable.Profiles() {
		out = append(out, brandOut{p.Key, p.NameCN, p.NameEN, p.Verified, p.Source})
	}
	c.JSON(http.StatusOK, gin.H{"data": out, "generated_at": nowMs()})
}

func sshErrBody(c *gin.Context, err error) {
	switch {
	case errors.Is(err, sshenable.ErrAuthFailed):
		errBody(c, http.StatusUnprocessableEntity, "ssh_auth_failed", err.Error(), nil)
	case errors.Is(err, sshenable.ErrFingerprintMismatch):
		errBody(c, http.StatusUnprocessableEntity, "ssh_fingerprint_mismatch", err.Error(), nil)
	case errors.Is(err, sshenable.ErrUnreachable):
		errBody(c, http.StatusUnprocessableEntity, "ssh_unreachable", err.Error(), nil)
	default:
		errBody(c, http.StatusUnprocessableEntity, "ssh_snmp_failed", err.Error(), nil)
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func resBrand(r *sshenable.DetectResult) string {
	if r == nil {
		return ""
	}
	return r.Brand
}

func resFingerprint(r *sshenable.DetectResult) string {
	if r == nil {
		return ""
	}
	return r.Fingerprint
}

func resEnabled(r *sshenable.DetectResult) any {
	if r == nil || r.SNMPEnabled == nil {
		return nil
	}
	return *r.SNMPEnabled
}

func stepsLen(r *sshenable.ExecuteResult) int {
	if r == nil {
		return 0
	}
	return len(r.Steps)
}

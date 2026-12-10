// hosts_fingerprint.go —— SSH host key 指纹辅助登记路径（LU7-02 闭合）。
//
// 缺口（第七轮老鲁 LU7-02）：指纹预检要求登记指纹与实测一致才放行，但产品内此前只有
// 「建档/改档请求体人工粘贴」一条登记路——无探测、无回显、无确认，纳管完整性也不显形，
// 缺指纹主机直到部署试加载才 422 晚失败。本文件补两端点：
//
//	POST /api/hosts/:id/fingerprint/probe    只探测不落库：回显目标机实测指纹+与已登记值的比对态
//	POST /api/hosts/:id/fingerprint          确认登记：提交值必须与平台当场实测探测值逐字一致才落库
//	                                         （防把任意字符串/别台指纹登记进来），落库走审计 diff
//
// 红线不变：引擎侧永不自动改判指纹（sshx 空指纹拒绝、不符断开）；登记是人工复核动作，
// 角色闸与建档/改档同级（admin/operator），全程审计。
package api

import (
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// hostKeyProber 探测接缝（单测注入 fake；nil=缺省 sshx.ProbeHostKey 实测）。
func (s *Server) hostKeyProber() func(host string, port int) (string, string, error) {
	if s.HostKeyProber != nil {
		return s.HostKeyProber
	}
	return func(host string, port int) (string, string, error) {
		return sshx.ProbeHostKey(host, port, 8*time.Second)
	}
}

// validFingerprintFormat 指纹形态校验：`SHA256:` + base64（无填充）解码恰 32 字节。
func validFingerprintFormat(fp string) bool {
	if !strings.HasPrefix(fp, "SHA256:") {
		return false
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(fp, "SHA256:"))
	return err == nil && len(raw) == 32
}

// loadHostForFingerprint 主机读取共用段：ID 非法 400、主机不存在 404。
func (s *Server) loadHostForFingerprint(c *gin.Context) (*model.Host, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "主机 ID 非法", nil)
		return nil, false
	}
	h, err := s.DB.GetHost(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return nil, false
	}
	if h == nil {
		errBody(c, http.StatusNotFound, "not_found", "主机不存在", nil)
		return nil, false
	}
	return h, true
}

// handleProbeHostFingerprint POST /api/hosts/:id/fingerprint/probe —— 探测回显（不落库）。
func (s *Server) handleProbeHostFingerprint(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	h, ok := s.loadHostForFingerprint(c)
	if !ok {
		return
	}
	fp, keyType, err := s.hostKeyProber()(h.MgmtIP, h.SSHPort)
	if err != nil {
		errBody(c, http.StatusBadGateway, "host_key_probe_failed",
			"指纹探测失败（目标不可达或 SSH 握手失败）: "+err.Error(), nil)
		return
	}
	var registered any
	match := false
	if h.HostKeyFingerprint != nil && *h.HostKeyFingerprint != "" {
		registered = *h.HostKeyFingerprint
		match = *h.HostKeyFingerprint == fp
	}
	c.JSON(http.StatusOK, gin.H{
		"data": gin.H{
			"host_id": h.ID, "mgmt_ip": h.MgmtIP, "ssh_port": h.SSHPort,
			"probed_fingerprint":    fp,
			"key_type":              keyType,
			"registered_fingerprint": registered,
			"match":                 match,
		},
		"generated_at": nowMs(),
		"note":         "探测只回显不落库；确认无误后以 probed_fingerprint 原值调 POST /api/hosts/:id/fingerprint 登记",
	})
}

type fingerprintRegisterRequest struct {
	Fingerprint string `json:"fingerprint"`
}

// handleRegisterHostFingerprint POST /api/hosts/:id/fingerprint —— 人工确认登记。
// 提交值须与平台当场实测探测值逐字一致（422 拒登并回显实测值），一致才落库+审计。
func (s *Server) handleRegisterHostFingerprint(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	h, ok := s.loadHostForFingerprint(c)
	if !ok {
		return
	}
	var req fingerprintRegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	req.Fingerprint = strings.TrimSpace(req.Fingerprint)
	if !validFingerprintFormat(req.Fingerprint) {
		errBody(c, http.StatusBadRequest, "bad_request",
			"fingerprint 须为 `SHA256:<base64>` 形态（ssh-keygen -lf 输出形态）", nil)
		return
	}
	probed, keyType, err := s.hostKeyProber()(h.MgmtIP, h.SSHPort)
	if err != nil {
		errBody(c, http.StatusBadGateway, "host_key_probe_failed",
			"登记前实测探测失败，拒绝登记: "+err.Error(), nil)
		return
	}
	if probed != req.Fingerprint {
		errBody(c, http.StatusUnprocessableEntity, "fingerprint_mismatch",
			"提交指纹与平台实测探测值不一致，拒绝登记（防登记错台/过期指纹）",
			gin.H{"submitted_fingerprint": req.Fingerprint, "probed_fingerprint": probed, "key_type": keyType})
		return
	}
	if _, err := s.DB.RegisterHostFingerprintWithAudit(h.ID, req.Fingerprint, keyType,
		repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
		if strings.Contains(err.Error(), "不存在") {
			errBody(c, http.StatusNotFound, "not_found", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	updated, err := s.DB.GetHost(h.ID)
	if err != nil || updated == nil {
		errBody(c, http.StatusInternalServerError, "db_error", "登记后回查失败", nil)
		return
	}
	agent, _ := s.DB.AgentForHost(h.ID)
	c.JSON(http.StatusOK, gin.H{
		"data":         hostOut(*updated, agent, s),
		"generated_at": nowMs(),
		"note":         "指纹已登记（实测探测==确认值，审计 host_fingerprint_register 留痕）；部署预检将按此指纹强制比对",
	})
}

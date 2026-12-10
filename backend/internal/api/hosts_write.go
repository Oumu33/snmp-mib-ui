// Package api —— 主机资产纳管写路径（B5，WP-02 T6）：POST/PUT/DELETE /api/hosts。
// 边界：credential_id 只存引用（凭据档案管理归 WP-03，页面注明）；退役=软删 deleted_at+审计
// （「先卸后销账」的卸载侧归 WP-04，销账时仍有在库实例须显警告）；status 一律默认 unknown 不涂绿
// （状态由探活/Agent 链路回写，本包不提供手改状态入口）。
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

type hostWriteRequest struct {
	Name          string          `json:"name"`
	MgmtIP        string          `json:"mgmt_ip"`
	SSHPort       *int            `json:"ssh_port"`
	SSHUser       string          `json:"ssh_user"`
	CredentialID  *int64          `json:"credential_id"`
	OS            string          `json:"os"`
	Arch          string          `json:"arch"`
	Site          string          `json:"site"`
	AgentExpected *int            `json:"agent_expected"`
	Remark        string          `json:"remark"`
	DockerVersion *string         `json:"docker_version"`
	DiskSummary   *string         `json:"disk_summary"`
	Labels        json.RawMessage `json:"labels"`
	GroupName     string          `json:"group_name"`
	// SSH host key 指纹登记/复核（0007；SPEC 10.4.2）。格式 `SHA256:<base64>`（ssh-keygen -lf 输出形态）；
	// 指纹变更=人工复核动作，与普通改档同走审计 diff，禁引擎侧自动改判。
	HostKeyFingerprint *string `json:"host_key_fingerprint"`
}

// parseHostWrite 入参校验（POST/PUT 共用）：name 必填、ssh_port 1-65535 缺省 22、
// agent_expected 0/1 缺省 0、labels 须为 JSON 对象。
func parseHostWrite(c *gin.Context) (*hostWriteRequest, bool) {
	var req hostWriteRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return nil, false
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "name 必填", nil)
		return nil, false
	}
	if req.SSHPort == nil {
		p := 22
		req.SSHPort = &p
	}
	if *req.SSHPort < 1 || *req.SSHPort > 65535 {
		errBody(c, http.StatusBadRequest, "bad_request", "ssh_port 须在 1-65535", nil)
		return nil, false
	}
	if req.AgentExpected == nil {
		a := 0
		req.AgentExpected = &a
	}
	if *req.AgentExpected != 0 && *req.AgentExpected != 1 {
		errBody(c, http.StatusBadRequest, "bad_request", "agent_expected 只许 0|1", nil)
		return nil, false
	}
	if len(req.Labels) > 0 {
		var obj map[string]string
		if err := json.Unmarshal(req.Labels, &obj); err != nil {
			errBody(c, http.StatusBadRequest, "bad_request", "labels 须为 JSON 键值对对象（{\"k\":\"v\"}）", nil)
			return nil, false
		}
		if len(obj) == 0 {
			req.Labels = nil // 空对象按未登记处理（出参 null）
		}
	}
	return &req, true
}

func hostParams(req *hostWriteRequest) repo.HostWriteParams {
	p := repo.HostWriteParams{
		Name: req.Name, MgmtIP: req.MgmtIP, SSHPort: *req.SSHPort, SSHUser: req.SSHUser,
		CredentialID: req.CredentialID, OS: req.OS, Arch: req.Arch, Site: req.Site,
		AgentExpected: *req.AgentExpected, Remark: req.Remark,
		DockerVersion: req.DockerVersion, DiskSummary: req.DiskSummary,
		Labels: req.Labels, GroupName: req.GroupName,
	}
	if req.HostKeyFingerprint != nil {
		fp := strings.TrimSpace(*req.HostKeyFingerprint)
		if fp == "" {
			p.HostKeyFingerprint = nil
		} else {
			p.HostKeyFingerprint = &fp
		}
	}
	return p
}

func (s *Server) handleCreateHost(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	req, ok := parseHostWrite(c)
	if !ok {
		return
	}
	id, err := s.DB.CreateHostWithAudit(hostParams(req), repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if strings.Contains(err.Error(), "credential_id") {
			errBody(c, http.StatusUnprocessableEntity, "invalid_reference", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	h, err := s.DB.GetHost(id)
	if err != nil || h == nil {
		errBody(c, http.StatusInternalServerError, "db_error", "建档后回查失败", nil)
		return
	}
	autoDetectNote := "未触发首检（未绑定 SSH 凭据）"
	if h.CredentialID != nil && s.HostInfo != nil {
		autoDetectNote = "已触发首次检测（异步：docker 三态+系统信息，结果落主机档案与审计）"
		go func(hostID int64) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			if _, derr := s.HostInfo.DetectViaSSH(ctx, hostID, repo.AuditActor{Name: "host-onboard-auto"}); derr != nil {
				log.Printf("[hostinfo] 主机 %d 纳管首检失败（已审计）: %v", hostID, derr)
			}
		}(id)
	}
	c.JSON(http.StatusCreated, gin.H{
		"data":         hostOut(*h, nil, s),
		"generated_at": nowMs(),
		"note":         "status 默认 unknown（探活链路未运行，禁默认绿）；credential_id 只存引用（凭据档案管理归 WP-03）；" + autoDetectNote,
	})
}

func (s *Server) handleUpdateHost(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "主机 ID 非法", nil)
		return
	}
	req, ok := parseHostWrite(c)
	if !ok {
		return
	}
	if err := s.DB.UpdateHostWithAudit(id, hostParams(req), repo.AuditActor{ID: &u.ID, Name: u.Username}); err != nil {
		if strings.Contains(err.Error(), "不存在") {
			errBody(c, http.StatusNotFound, "not_found", err.Error(), nil)
			return
		}
		if strings.Contains(err.Error(), "credential_id") {
			errBody(c, http.StatusUnprocessableEntity, "invalid_reference", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	h, err := s.DB.GetHost(id)
	if err != nil || h == nil {
		errBody(c, http.StatusInternalServerError, "db_error", "改档后回查失败", nil)
		return
	}
	agent, _ := s.DB.AgentForHost(id)
	c.JSON(http.StatusOK, gin.H{"data": hostOut(*h, agent, s), "generated_at": nowMs()})
}

// handleRetireHost DELETE = 退役（软删 deleted_at + 审计；历史可查；仍有在库实例显警告）。
func (s *Server) handleRetireHost(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "主机 ID 非法", nil)
		return
	}
	rr, err := s.DB.RetireHostWithAudit(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		if strings.Contains(err.Error(), "不存在或已退役") {
			errBody(c, http.StatusNotFound, "not_found", err.Error(), nil)
			return
		}
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         rr,
		"generated_at": nowMs(),
		"note":         "退役=软删+审计（历史可查）；「先卸后销账」的卸载侧归 WP-04",
	})
}

// batchRetireItem 批量退役逐项结果。
type batchRetireItem struct {
	ID        int64  `json:"id"`
	OK        bool   `json:"ok"`
	Error     string `json:"error,omitempty"`
	Instances int    `json:"instances,omitempty"`
	Warning   string `json:"warning,omitempty"`
}

// handleBatchRetireHosts POST /api/hosts/batch-retire —— 批量退役：
// 逐台复用 RetireHostWithAudit 同一软删＋审计路径（不另写删除逻辑）；逐项回
// 结果，部分成功不回滚其余；ids 去重、空集 422、上限 100 超限 422
// batch_too_large（与批量 Docker 安装同错误口径）。角色与单台一致。
func (s *Server) handleBatchRetireHosts(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req struct {
		IDs []int64 `json:"ids"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体非法（须 {ids:[...]}）", nil)
		return
	}
	ids := dedupInt64(req.IDs)
	if len(ids) == 0 {
		errBody(c, http.StatusUnprocessableEntity, "empty_ids", "ids 必填（非空数组）", nil)
		return
	}
	if len(ids) > 100 {
		errBody(c, http.StatusUnprocessableEntity, "batch_too_large",
			fmt.Sprintf("批量退役上限 100 台（got=%d）；更大范围请分批", len(ids)), gin.H{"got": len(ids)})
		return
	}
	results := make([]batchRetireItem, 0, len(ids))
	okCount := 0
	for _, id := range ids {
		rr, err := s.DB.RetireHostWithAudit(id, repo.AuditActor{ID: &u.ID, Name: u.Username})
		if err != nil {
			results = append(results, batchRetireItem{ID: id, OK: false, Error: err.Error()})
			continue
		}
		okCount++
		results = append(results, batchRetireItem{ID: id, OK: true, Instances: rr.Instances, Warning: rr.Warning})
	}
	c.JSON(http.StatusOK, gin.H{
		"data":         gin.H{"results": results, "ok_count": okCount, "total": len(ids)},
		"generated_at": nowMs(),
		"note":         "逐台软删+审计（与单台退役同路径）；部分失败逐项带原因、不回滚其余",
	})
}

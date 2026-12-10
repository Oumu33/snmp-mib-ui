// hosts_docker.go —— 主机 Docker 检测与可选安装 API（task-hostdocker DK-3/DK-5）：
// POST /api/hosts/:id/detect —— 统一检测（docker 三态 + 系统信息一次实测，hostinfo.Service
// 唯一实现；同源供纳管自动检/手动重检）。角色闸 operator/admin。
// POST /api/hosts/docker-install —— 可选安装（仅 admin；多选批量逐台独立、单台失败不连坐；
// 任务化 host-docker-install，202 返回任务号由任务中心跟进）。二次确认在前端弹窗承担，
// 服务端以下列硬前置兜底：凭据未绑拒、docker_state=installed 拒。
package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/hostinfo"
)

// hostInfoSvc Server.HostInfo 缺省装配口（main 装配；nil 属装配错误，检测端点显式 500）。
func (s *Server) hostInfoSvc() *hostinfo.Service {
	return s.HostInfo
}

// handleDetectHost 手动「重新检测」（HM-2 行操作 / 详情区3 按钮；一次实测 docker+系统信息）。
func (s *Server) handleDetectHost(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "主机 ID 非法", nil)
		return
	}
	h, err := s.DB.GetHost(id)
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	if h == nil {
		errBody(c, http.StatusNotFound, "not_found", "主机不存在", nil)
		return
	}
	if h.CredentialID == nil {
		errBody(c, http.StatusUnprocessableEntity, "no_credential", "未绑定凭据（主机须绑定 SSH 凭据才能执行检测）", nil)
		return
	}
	svc := s.hostInfoSvc()
	out, derr := svc.DetectViaSSH(c.Request.Context(), id, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if derr != nil {
		// 检测失败：docker_state 保持原值（服务侧已审计 failed），页面按失败呈现
		errBody(c, http.StatusUnprocessableEntity, "detect_failed", derr.Error(), nil)
		return
	}
	fresh, _ := s.DB.GetHost(id)
	if fresh == nil {
		fresh = h
	}
	agent, _ := s.DB.AgentForHost(id)
	c.JSON(http.StatusOK, gin.H{
		"data":         hostOut(*fresh, agent, s),
		"docker":       gin.H{"state": out.DockerState, "version": out.DockerVersion, "compose_version": out.ComposeVersion},
		"sys":          gin.H{"os_name": out.OSName, "os_version": out.OSVersion, "kernel": out.Kernel, "arch": out.Arch, "cpu_cores": out.CPUCores, "mem_mb": out.MemMB, "disk_gb": out.DiskGB},
		"parse_note":   out.ParseNote,
		"generated_at": nowMs(),
		"note":         "检测经 SSH 实测（hostinfo 唯一实现）；docker_state 权威回写+老字段兼容映射；失败路径 docker_state 保持原值并审计",
	})
}

// handleDockerInstallBatch 批量/单台安装 Docker（DK-5；仅 admin——非 admin 不显示入口且 API 拦 403）。
// 入参 {host_ids: []}；落 host-docker-install 任务行后异步执行（202），逐台独立不连坐。
func (s *Server) handleDockerInstallBatch(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin)
	if !ok {
		return
	}
	var req struct {
		HostIDs []int64 `json:"host_ids"`
		// Via 安装通道（round3）：ssh=平台经 SSH 分步安装（缺省，行为与原先一致）；
		// agent=下发 Agent 执行面订单由主机上的 Agent 本地执行（要求 Agent 在线）。
		Via string `json:"via"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "JSON 解析失败", nil)
		return
	}
	via := req.Via
	if via == "" {
		via = dockerInstallViaSSH
	}
	if via != dockerInstallViaSSH && via != dockerInstallViaAgent {
		errBody(c, http.StatusBadRequest, "bad_request", "via 只许 ssh|agent", gin.H{"via": req.Via})
		return
	}
	if via == dockerInstallViaAgent && s.AgentOrders == nil {
		errBody(c, http.StatusServiceUnavailable, "service_unavailable", "Agent 执行面订单服务未装配，暂不能经 Agent 安装（可改用 SSH 通道）", nil)
		return
	}
	ids := dedupInt64(req.HostIDs)
	if len(ids) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "host_ids 必填（非空数组）", nil)
		return
	}
	if len(ids) > 50 {
		errBody(c, http.StatusUnprocessableEntity, "batch_too_large",
			fmt.Sprintf("安装批量硬顶 50 台（单台为分钟级长任务）；更大范围请分批（got=%d）", len(ids)), gin.H{"got": len(ids)})
		return
	}

	// 发起前结构化前置核对（逐台结论随任务回执落账；已装/未绑凭据的台位入任务被 skip，不拦整单——
	// 与列表多选「部分台已装」的真实使用面对齐）
	type precheck struct {
		HostID   int64  `json:"host_id"`
		Name     string `json:"name"`
		Eligible bool   `json:"eligible"`
		Reason   string `json:"reason,omitempty"`
	}
	pre := make([]precheck, 0, len(ids))
	names := map[int64]string{}
	families := map[int64]string{} // via=agent：逐台安装族（apt|dnf），空=不满足前置
	for _, id := range ids {
		h, err := s.DB.GetHost(id)
		if err != nil {
			errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
			return
		}
		if h == nil {
			errBody(c, http.StatusUnprocessableEntity, "invalid_reference", fmt.Sprintf("主机 %d 不存在或已退役", id), gin.H{"host_id": id})
			return
		}
		names[id] = h.Name
		p := precheck{HostID: id, Name: h.Name, Eligible: true}
		if h.DockerState == model.DockerStateInstalled {
			p.Eligible = false
			p.Reason = "已安装 Docker（docker_state=installed）"
		} else if via == dockerInstallViaSSH && h.CredentialID == nil {
			p.Eligible = false
			p.Reason = "未绑定凭据"
		} else if via == dockerInstallViaAgent {
			ag, aerr := s.DB.AgentForHost(id)
			fam, freason := hostinfo.AgentDockerFamily(h)
			switch {
			case aerr != nil || ag == nil:
				p.Eligible, p.Reason = false, "Agent 状态不可读"
			case ag.Status != model.AgentOnline:
				p.Eligible, p.Reason = false, fmt.Sprintf("Agent 不在线（当前 %s），不能经 Agent 安装", ag.Status)
			case fam == "":
				p.Eligible, p.Reason = false, freason
			default:
				families[id] = fam
			}
		}
		pre = append(pre, p)
	}

	payload, _ := json.Marshal(map[string]any{
		"host_ids": ids, "names": names, "action": "install-docker", "via": via,
		"method":   dockerInstallMethodText(via),
		"precheck": pre,
	})
	taskID, err := s.DB.CreateBatchTask(model.TaskKindHostDockerInstall,
		fmt.Sprintf("主机安装 Docker（%d 台）", len(ids)), payload, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		errBody(c, http.StatusInternalServerError, "db_error", err.Error(), nil)
		return
	}
	// 异步执行体（任务中心承担进度/日志尾/终态；HTTP 请求即返）
	if via == dockerInstallViaAgent {
		go s.runAgentDockerInstall(taskID, ids, families, repo.AuditActor{ID: &u.ID, Name: u.Username})
	} else {
		go s.hostInfoSvc().RunInstallTask(taskID, ids, repo.AuditActor{ID: &u.ID, Name: u.Username})
	}

	c.JSON(http.StatusAccepted, gin.H{
		"data":         gin.H{"task_id": taskID, "host_ids": ids, "precheck": pre, "via": via},
		"generated_at": nowMs(),
		"note":         "已落 host-docker-install 任务并异步执行（逐台独立、单台失败不连坐、汇总 partial 同部署单口径）；进度/日志尾/终态见任务中心",
	})
}

// dockerStateGate DK-4 建单闸本体（可直测）：hasDockerComp=false 直放行（systemd 单不依赖
// docker）；逐主机读 docker_state，absent/unknown 给出明确原因（unknown 禁冒充 absent）。
// 返回空切片=放行。
func (s *Server) dockerStateGate(hostIDs []int64, hasDockerComp bool) []string {
	if !hasDockerComp {
		return nil
	}
	blocked := []string{}
	for _, hid := range hostIDs {
		h, herr := s.DB.GetHost(hid)
		if herr != nil || h == nil {
			blocked = append(blocked, fmt.Sprintf("主机 %d（不可读）", hid))
			continue
		}
		switch h.DockerState {
		case model.DockerStateAbsent:
			blocked = append(blocked, fmt.Sprintf("%s（docker_state=absent：未安装 Docker，可先在主机页安装或改走 systemd）", h.Name))
		case model.DockerStateUnknown, "":
			blocked = append(blocked, fmt.Sprintf("%s（docker_state=unknown：未检测，建议先在主机页「检测 Docker」）", h.Name))
		}
	}
	return blocked
}

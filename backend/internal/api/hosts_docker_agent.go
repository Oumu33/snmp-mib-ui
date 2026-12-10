// hosts_docker_agent.go —— 经 Agent 安装 Docker 的任务执行体（round3：docker-install via=agent）。
//
// 流程：逐台签发 Agent 执行面订单（agent_orders，order_type=deploy，steps 全为结构化 argv，
// 见 hostinfo.AgentDockerInstallSteps）→ 轮询订单投影状态直到终态或超时 → 汇总任务终态。
// 与 SSH 通道同口径：逐台独立、单台失败不连坐；整单 succeeded|partial|failed；任务取消即停。
// docker_state 回写：订单 DONE 只代表 Agent 回执完成；若主机绑了 SSH 凭据，平台再做一次 SSH
// 实测回写；否则保持原值，等 Agent 盘点或手动检测回写（未经平台实测不写 installed——未知不涂绿）。
package api

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/agentorders"
	"mibui-fusion/backend/internal/service/hostinfo"
)

const (
	dockerInstallViaSSH   = "ssh"
	dockerInstallViaAgent = "agent"
)

// 轮询节奏与等待上限（包级变量，单测可缩短）。
var (
	agentInstallPoll = 5 * time.Second
	agentInstallWait = 45 * time.Minute
)

func dockerInstallMethodText(via string) string {
	if via == dockerInstallViaAgent {
		return "Agent 本地执行（执行面订单；结构化 argv，禁自由 shell 文本）"
	}
	return "SSH 分步安装（发行版适配：apt/dnf 官方源；禁 curl|sh）"
}

type agentInstallHostResult struct {
	HostID  int64  `json:"host_id"`
	Name    string `json:"name"`
	Status  string `json:"status"` // ok|failed|skipped
	Reason  string `json:"reason,omitempty"`
	OrderID string `json:"order_id,omitempty"`
	Family  string `json:"family,omitempty"`
}

func (s *Server) emitInstallLog(taskID int64, line string) {
	raw, _ := json.Marshal(map[string]any{"kind": "install_log", "line": line})
	_ = s.DB.AppendTaskEvents(taskID, []repo.TaskEventIn{{Type: model.TaskEventLog, Payload: raw}})
}

// runAgentDockerInstall host-docker-install 任务（via=agent）执行体（api 层 goroutine 拉起）。
func (s *Server) runAgentDockerInstall(taskID int64, hostIDs []int64, families map[int64]string, actor repo.AuditActor) {
	if st, _ := s.DB.TaskStatusOf(taskID); st == model.TaskStatusCancelled {
		s.emitInstallLog(taskID, "任务已取消（执行前）：所有主机跳过，不签发任何订单")
		return
	}
	_ = s.DB.UpdateBatchTask(taskID, model.TaskStatusRunning, nil, "", "")
	s.emitInstallLog(taskID, fmt.Sprintf("经 Agent 安装 Docker：%d 台（逐台独立，单台失败不连坐）", len(hostIDs)))

	results := map[int64]*agentInstallHostResult{}
	pending := map[int64]string{} // host → order_uid
	for _, hid := range hostIDs {
		name := ""
		if h, _ := s.DB.GetHost(hid); h != nil {
			name = h.Name
		}
		r := &agentInstallHostResult{HostID: hid, Name: name, Family: families[hid]}
		results[hid] = r
		if r.Family == "" {
			r.Status, r.Reason = "skipped", "前置不满足（见发起时 precheck：已安装 / Agent 不在线 / 系统未知）"
			s.emitInstallLog(taskID, fmt.Sprintf("[%s] 跳过：%s", name, r.Reason))
			continue
		}
		steps, err := hostinfo.AgentDockerInstallSteps(r.Family)
		if err != nil {
			r.Status, r.Reason = "failed", err.Error()
			continue
		}
		row, _, err := s.AgentOrders.Issue(agentorders.IssueIn{
			HostID: hid, OrderType: model.AgentOrderDeploy,
			ManifestVersion: taskID, // 每个任务一张新单（同主机重装不被旧单幂等吞掉）
			TargetVersion:   "docker/" + r.Family, Steps: steps,
			ExpiresInMs: agentInstallWait.Milliseconds(), CreatedBy: actor.Name,
			Remark: fmt.Sprintf("host-docker-install 任务 #%d（via=agent）", taskID),
		})
		if err != nil {
			r.Status, r.Reason = "failed", "签发 Agent 订单失败: "+err.Error()
			s.emitInstallLog(taskID, fmt.Sprintf("[%s] 失败：%s", name, r.Reason))
			continue
		}
		r.OrderID = row.OrderUID
		pending[hid] = row.OrderUID
		detail, _ := json.Marshal(map[string]any{"order_id": row.OrderUID, "order_type": row.OrderType, "task_id": taskID, "purpose": "install-docker"})
		_ = s.DB.AppendAudit(repo.AuditEntry{ActorID: actor.ID, ActorName: actor.Name, Action: "agent_order_issue",
			TargetType: "agent_order", TargetID: row.OrderUID, Detail: json.RawMessage(detail)})
		s.emitInstallLog(taskID, fmt.Sprintf("[%s] 已签发 Agent 订单 %s（%s 系，%d 步），等待 Agent 拉单执行", name, row.OrderUID, r.Family, len(steps)))
	}

	deadline := time.Now().Add(agentInstallWait)
	cancelled := false
	for len(pending) > 0 && time.Now().Before(deadline) {
		if st, _ := s.DB.TaskStatusOf(taskID); st == model.TaskStatusCancelled {
			cancelled = true
			break
		}
		time.Sleep(agentInstallPoll)
		for hid, uid := range pending {
			o, err := s.DB.AgentOrderByUID(uid)
			if err != nil || o == nil || !model.AOAbsorbing[o.Status] {
				continue
			}
			delete(pending, hid)
			r := results[hid]
			if o.Status == model.AOStatusDone {
				r.Status = "ok"
				r.Reason = "Agent 回执完成（回验三步随订单执行）"
				s.refreshDockerAfterAgent(hid, r, actor)
			} else {
				r.Status = "failed"
				r.Reason = fmt.Sprintf("Agent 订单终态 %s（详情见订单 %s 的回执与日志）", o.Status, uid)
			}
			s.emitInstallLog(taskID, fmt.Sprintf("[%s] %s：%s", r.Name, r.Status, r.Reason))
		}
	}
	for hid, uid := range pending {
		r := results[hid]
		cur := "未知"
		if o, _ := s.DB.AgentOrderByUID(uid); o != nil {
			cur = o.Status
		}
		r.Status = "failed"
		if cancelled {
			r.Status, r.Reason = "skipped", fmt.Sprintf("任务已取消，停止等待（订单 %s 当前 %s，可能仍由 Agent 执行）", uid, cur)
		} else {
			r.Reason = fmt.Sprintf("等待超时：%s 内订单 %s 未到终态（当前 %s；Agent 未拉单或未回执）", agentInstallWait, uid, cur)
		}
		s.emitInstallLog(taskID, fmt.Sprintf("[%s] %s：%s", r.Name, r.Status, r.Reason))
	}

	list := make([]agentInstallHostResult, 0, len(hostIDs))
	okN, failN, skipN := 0, 0, 0
	for _, hid := range hostIDs {
		r := results[hid]
		list = append(list, *r)
		switch r.Status {
		case "ok":
			okN++
		case "skipped":
			skipN++
		default:
			failN++
		}
		res := "success"
		if r.Status != "ok" {
			res = "failed"
		}
		det, _ := json.Marshal(r)
		_ = s.DB.AppendAudit(repo.AuditEntry{ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionHostDockerInstall,
			TargetType: model.AuditTargetHost, TargetID: fmt.Sprintf("%d", hid), Result: res, ErrorClass: r.Reason, Detail: json.RawMessage(det)})
	}
	if cancelled {
		s.emitInstallLog(taskID, fmt.Sprintf("任务保持 cancelled（成功 %d / 失败 %d / 跳过 %d）", okN, failN, skipN))
		return
	}
	overall := model.TaskStatusSucceeded
	if failN > 0 && okN > 0 {
		overall = model.TaskStatusPartial
	} else if failN > 0 && okN == 0 {
		overall = model.TaskStatusFailed
	}
	raw, _ := json.Marshal(map[string]any{"via": dockerInstallViaAgent, "hosts": list, "ok_count": okN, "failed_count": failN, "skipped_count": skipN})
	_ = s.DB.UpdateBatchTask(taskID, overall, raw, "", "")
	s.emitInstallLog(taskID, fmt.Sprintf("任务收口：%s（成功 %d / 失败 %d / 跳过 %d）", overall, okN, failN, skipN))
}

// refreshDockerAfterAgent Agent 回执完成后的 docker_state 回写：有 SSH 凭据则平台实测一次；
// 否则保持原值并注明（不凭回执直接写 installed）。
func (s *Server) refreshDockerAfterAgent(hostID int64, r *agentInstallHostResult, actor repo.AuditActor) {
	h, _ := s.DB.GetHost(hostID)
	if h == nil || h.CredentialID == nil || s.HostInfo == nil {
		r.Reason += "；docker_state 保持原值，待 Agent 盘点或手动检测回写"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	out, err := s.HostInfo.DetectViaSSH(ctx, hostID, actor)
	if err != nil {
		r.Reason += "；平台 SSH 复测失败（docker_state 保持原值）: " + err.Error()
		return
	}
	r.Reason += "；平台 SSH 复测 docker_state=" + out.DockerState
}

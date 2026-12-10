// hostinfo.go —— 主机事实检测服务（task-hostdocker DK-3/HM-4）：
// SSH 通道：平台经主机绑定凭据实测（本包=全平台唯一实现；hybrid 部署预检与本包手动/自动检测
// 共用同一解析，禁第二套）；agent 通道：注册/快照载荷落库（ApplyAgentFacts，WP-05 对接面）。
// DK-3 触发面：纳管保存后自动一次 / 列表详情手动 / agent 注册与快照顺带刷新——三条都汇入本包。
// 检测失败（SSH 不通/凭据错）：docker_state 保持原值不乱改，失败原因进审计（RecordHostDetectFailure）。
package hostinfo

import (
	"context"
	"fmt"
	"log"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

type Service struct {
	DB   *repo.DB
	Pool *sshx.Pool
	MK   *masterkey.Manager
	// ChanOpen 通道建连注入点（单测 fake；生产恒 nil→SSH 通道，与 deploy.Engine.chanOpen 同款）。
	ChanOpen func(ctx context.Context, hostID int64) (sshx.Channel, func(), error)
}

// detectTimeout 单次检测整体预算（脚本全只读、秒级；保守 60s 兜底）。
const detectTimeout = 60 * time.Second

// dial 主机登记通道材料建连（与 deploy.Engine.channelForHost 同口径：指纹登记强制比对、
// SSH 凭据解密只驻内存且必审计； HM-5 未绑定凭据=显式错误，页面按钮置灰注因「未绑定凭据」）。
func (s *Service) dial(ctx context.Context, hostID int64) (sshx.Channel, func(), error) {
	if s.ChanOpen != nil {
		return s.ChanOpen(ctx, hostID)
	}
	h, err := s.DB.GetHost(hostID)
	if err != nil {
		return nil, nil, fmt.Errorf("主机 %d 不可读: %w", hostID, err)
	}
	if h == nil {
		return nil, nil, fmt.Errorf("主机 %d 不存在或已退役", hostID)
	}
	cfg := sshx.DialConfig{Host: h.MgmtIP, Port: h.SSHPort, User: h.SSHUser, HostKeyFingerprint: ""}
	if h.HostKeyFingerprint != nil {
		cfg.HostKeyFingerprint = *h.HostKeyFingerprint
	}
	if h.CredentialID == nil {
		return nil, nil, fmt.Errorf("未绑定凭据（主机须绑定 SSH 凭据才能执行检测/安装/部署）")
	}
	row, err := s.DB.GetCredentialFullByID(*h.CredentialID)
	if err != nil {
		return nil, nil, fmt.Errorf("SSH 凭据档案 %d 读取失败: %w", *h.CredentialID, err)
	}
	if row == nil {
		return nil, nil, fmt.Errorf("SSH 凭据档案 %d 不存在", *h.CredentialID)
	}
	plain, err := s.MK.DecryptWithAudit(s.DB, nil, "hostinfo",
		model.AuditTargetCredential, fmt.Sprintf("%d", *h.CredentialID), row.SecretEnc)
	if err != nil {
		return nil, nil, fmt.Errorf("SSH 凭据解密失败（已审计）")
	}
	sshx.ApplyCredentialSecret(&cfg, row.Kind == model.CredentialKindSSHPassword, plain)
	client, err := s.Pool.Get(cfg)
	if err != nil {
		return nil, nil, err
	}
	if err := client.Probe(ctx); err != nil {
		return nil, nil, err
	}
	return client, func() { _ = client.Close() }, nil
}

// DetectViaSSH 单主机实测与回写（DK-3 SSH 通道唯一入口；一次脚本出 docker 三态 + 系统信息）。
// 返回解析视图与检测错误（通道层失败=error，state 保持原值；解析异常按 unknown+注记如实落库）。
func (s *Service) DetectViaSSH(ctx context.Context, hostID int64, actor repo.AuditActor) (DetectOutput, error) {
	ch, closeCh, err := s.dial(ctx, hostID)
	if err != nil {
		_ = s.DB.RecordHostDetectFailure(hostID, model.DetectSourceSSH, "通道不可用: "+err.Error(), actor)
		return DetectOutput{}, fmt.Errorf("主机 %d 检测通道不可用: %w", hostID, err)
	}
	defer closeCh()
	return s.DetectViaChannel(ctx, ch, hostID, model.DetectSourceSSH, actor)
}

// DetectViaChannel 既有通道上的检测与回写（DK-3 一实现的对内口：deploy 预检复用已开通道
// 不重复建连；api 手动/自动检测经 DetectViaSSH 建连后同入此口）。通道层失败=error 且
// docker_state 保持原值（审计 failed）；解析成功则 docker_state 权威回写+老字段兼容+系统信息。
func (s *Service) DetectViaChannel(ctx context.Context, ch sshx.Channel, hostID int64, source string, actor repo.AuditActor) (DetectOutput, error) {
	var out DetectOutput
	dctx, cancel := context.WithTimeout(ctx, detectTimeout)
	defer cancel()
	r, err := ch.Run(dctx, DetectScript, sshx.RunOpts{Timeout: detectTimeout})
	if err != nil {
		kindNote := "通道层失败"
		if r != nil {
			kindNote = fmt.Sprintf("执行异常 rc=%d", r.ExitCode)
		}
		_ = s.DB.RecordHostDetectFailure(hostID, source, kindNote+": "+err.Error(), actor)
		return out, fmt.Errorf("主机 %d 检测脚本执行失败: %w", hostID, err)
	}
	out = ParseDetectOutput(r.Stdout)
	if out.DockerState == "" {
		out.DockerState = model.DockerStateUnknown
	}

	// docker_state 权威回写（老字段按 DK-1 映射兼容回写；注记与解析注记随审计落账）
	det := repo.HostDockerDetection{
		State: out.DockerState, Source: source, Note: detectNote(out),
	}
	if out.DockerState == model.DockerStateInstalled {
		v := out.DockerVersion
		det.Version = &v
	}
	if out.ComposeVersion != "" {
		c := out.ComposeVersion
		det.ComposeVersion = &c
	}
	if uerr := s.DB.UpdateHostDockerDetection(hostID, det, actor, true, ""); uerr != nil {
		return out, fmt.Errorf("docker_state 回写失败: %w", uerr)
	}

	// 系统信息回写（HM-4；arch 复用既有列；任一段不可得=该字段空，不编造）
	si := repo.HostSysInfo{Source: source, Note: out.ParseNote}
	if out.OSName != "" {
		v := out.OSName
		si.OSName = &v
	}
	if out.OSVersion != "" {
		v := out.OSVersion
		si.OSVersion = &v
	}
	if out.Kernel != "" {
		v := out.Kernel
		si.Kernel = &v
	}
	if out.Arch != "" {
		v := out.Arch
		si.Arch = &v
	}
	si.CPUCores, si.MemMB, si.DiskGB = out.CPUCores, out.MemMB, out.DiskGB
	if uerr := s.DB.UpdateHostSysInfo(hostID, si, actor, true, ""); uerr != nil {
		return out, fmt.Errorf("系统信息回写失败: %w", uerr)
	}
	return out, nil
}

func detectNote(o DetectOutput) string {
	note := ""
	switch o.DockerState {
	case model.DockerStateInstalled:
		note = "docker " + o.DockerVersion
		if o.ComposeVersion != "" {
			note += " / compose " + o.ComposeVersion
		}
	case model.DockerStateAbsent:
		note = "docker 命令缺席（exit 127）"
	default:
		note = "docker 态不可判（unknown）"
	}
	if o.ParseNote != "" {
		note += "；" + o.ParseNote
	}
	return note
}

// AgentDockerFacts agent 上报的 docker 盘点事实（WP-05 载荷 docker 对象映射；DK-3 agent 通道）。
type AgentDockerFacts struct {
	State          string  // installed|absent|unknown
	Version        *string // installed 时非空
	ComposeVersion *string
}

// AgentSysFacts agent 上报的系统盘点事实（HM-4 载荷字段映射）。
type AgentSysFacts struct {
	OSName    *string
	OSVersion *string
	Kernel    *string
	Arch      *string
	CPUCores  *int
	MemMB     *int
	DiskGB    *int
}

// ApplyAgentFacts agent 通道落库（注册/快照顺带刷新；每次落库写 detected_at/source 并审计，
// 同 DK-3 口径）。docker 与 sys 两个载荷独立可空（可只带其一）。
func (s *Service) ApplyAgentFacts(hostID int64, d *AgentDockerFacts, sys *AgentSysFacts) error {
	actor := repo.AuditActor{Name: "agent"}
	if d != nil {
		state := d.State
		switch state {
		case model.DockerStateInstalled, model.DockerStateAbsent, model.DockerStateUnknown:
		default:
			// 未知枚举按 unknown 收口（诚实原则：不猜，注记留痕）
			state = model.DockerStateUnknown
		}
		det := repo.HostDockerDetection{State: state, Source: model.DetectSourceAgent}
		if state == model.DockerStateInstalled && d.Version != nil && *d.Version != "" {
			det.Version = d.Version
		}
		if d.ComposeVersion != nil && *d.ComposeVersion != "" {
			det.ComposeVersion = d.ComposeVersion
		}
		det.Note = "agent 盘点（注册/快照顺带刷新）"
		if err := s.DB.UpdateHostDockerDetection(hostID, det, actor, true, ""); err != nil {
			return fmt.Errorf("agent docker 盘点落库失败（主机 %d）: %w", hostID, err)
		}
	}
	if sys != nil {
		si := repo.HostSysInfo{Source: model.DetectSourceAgent, Note: "agent 盘点（注册/快照顺带刷新）"}
		si.OSName, si.OSVersion, si.Kernel, si.Arch = sys.OSName, sys.OSVersion, sys.Kernel, sys.Arch
		si.CPUCores, si.MemMB, si.DiskGB = sys.CPUCores, sys.MemMB, sys.DiskGB
		if err := s.DB.UpdateHostSysInfo(hostID, si, actor, true, ""); err != nil {
			return fmt.Errorf("agent 系统盘点落库失败（主机 %d）: %w", hostID, err)
		}
	}
	return nil
}

// logf 服务日志（服务侧运行迹；错误仍以返回值/审计为准，日志只作排查辅助）。
func (s *Service) logf(format string, args ...any) {
	log.Printf("[hostinfo] "+format, args...)
}

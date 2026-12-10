// Package configedit —— 配置管理写侧服务（WP-06；SPEC 9.3 编辑/收编/漂移/回滚 + DESIGN §8 事实源定版）：
//
//	平台为唯一事实源：编辑对象永远是平台侧 config_versions 的 draft；主机现存配置只读拉取、
//	只作对账与收编素材，永不直接成为事实源（收编=拉全文建 imported draft，人确认后才生效——特例）。
//	漂移对账只比哈希、看差异才拉全文（算完即弃只留 diff 摘要）、只标不自动覆盖（SPEC 1331 红线）。
//	凭据红线：收编内容反向映射为 cred:// 引用记法，明文禁入平台库（SPEC 13.2）；解密必走审计。
package configedit

import (
	"context"
	"fmt"
	"time"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/sshx"
)

// Deps 装配参数（cmd/server 注入；通道材料与部署/下发链同源纪律）。
type Deps struct {
	DB         *repo.DB
	MK         *masterkey.Manager
	Pool       *sshx.Pool
	DeployRoot string // 目标机部署根（路径归一化基准，与 dispatch 同一口径）
	// ChanOpen 通道开启注入点（单测 fake 通道；nil=SSH 通道）。
	ChanOpen func(hostID int64) (sshx.Channel, func(), error)
	// FetchCap 拉全文上限字节（漂移差异/收编；缺省 2MB——超限拒绝不冒充）。
	FetchCap int64
}

// Service 配置写侧服务（无状态；通道每次现开）。
type Service struct {
	db  *repo.DB
	mk  *masterkey.Manager
	cfg Deps
}

func New(deps Deps) *Service {
	if deps.DeployRoot == "" {
		deps.DeployRoot = "/opt/mibui-testbed"
	}
	if deps.FetchCap <= 0 {
		deps.FetchCap = 2 << 20
	}
	return &Service{db: deps.DB, mk: deps.MK, cfg: deps}
}

// EditError 可预期拦截（API 层映射 HTTP；语义与 dispatch.GateError 同族）。
type EditError struct {
	Code    string
	HTTP    int
	Message string
	Details []string
}

func (e *EditError) Error() string { return e.Message }

func errNotFound(msg string) *EditError {
	return &EditError{Code: "not_found", HTTP: 404, Message: msg}
}

func errUnprocessable(code, msg string, details ...string) *EditError {
	return &EditError{Code: code, HTTP: 422, Message: msg, Details: details}
}

// openChannel 通道开启（与 dispatch/deploy 同款纪律：指纹来自登记、解密必经审计）。
func (s *Service) openChannel(hostID int64) (sshx.Channel, func(), error) {
	if s.cfg.ChanOpen != nil {
		return s.cfg.ChanOpen(hostID)
	}
	h, err := s.db.GetHost(hostID)
	if err != nil || h == nil {
		return nil, nil, fmt.Errorf("主机 %d 不可读", hostID)
	}
	cfg := sshx.DialConfig{Host: h.MgmtIP, Port: h.SSHPort, User: h.SSHUser}
	if h.HostKeyFingerprint != nil {
		cfg.HostKeyFingerprint = *h.HostKeyFingerprint
	}
	if h.CredentialID != nil {
		row, err := s.db.GetCredentialFullByID(*h.CredentialID)
		if err != nil || row == nil {
			return nil, nil, fmt.Errorf("SSH 凭据档案 %d 不可读", *h.CredentialID)
		}
		plain, err := s.mk.DecryptWithAudit(s.db, nil, "configedit-channel",
			model.AuditTargetCredential, fmt.Sprintf("%d", *h.CredentialID), row.SecretEnc)
		if err != nil {
			return nil, nil, fmt.Errorf("SSH 凭据解密失败（已审计）")
		}
		sshx.ApplyCredentialSecret(&cfg, row.Kind == model.CredentialKindSSHPassword, plain)
	}
	client, err := s.cfg.Pool.Get(cfg)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := client.Probe(ctx); err != nil {
		_ = client.Close()
		return nil, nil, err
	}
	return client, func() { _ = client.Close() }, nil
}

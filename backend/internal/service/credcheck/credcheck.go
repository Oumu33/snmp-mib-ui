// Package credcheck —— 凭据巡检执行面（H14，2026-11-24 用户亲令补齐）。
//
// 原巡检三缺口：①SSH/API 类凭据测不了（只有 SNMP 会话构建）；②无设备引用的
// 凭据直接 422（SSH 档案的引用方是主机不是设备、未绑档案无对象）；③只有手动。
// 本包统一巡检目标与分类口径，手动端点与定时调度共用同一实现：
//   - SNMP 类（snmp_v2c/snmp_v3）：对引用设备 / 指定目标发单 GET sysUpTime.0；
//   - SSH 类（device_config_ssh）：对引用主机 / 指定目标做真实密钥认证尝试
//     （引用主机带登记指纹强制比对；指定目标无登记指纹时如实注记未比对）；
//   - api_token：无目标端点语义，不支持巡检（调用方如实标注，禁假测）。
//
// 红线：secret 明文只驻内存；巡检记录只记目标名与结果分类，永不记值（6.1.2.3）。
package credcheck

import (
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/snmpx"
	"mibui-fusion/backend/internal/sshx"
)

// Target 巡检目标（设备/主机/指定目标三源统一形态）。
type Target struct {
	Type        string `json:"-"` // device|host|adhoc
	DeviceID    int64  `json:"-"`
	HostID      int64  `json:"-"`
	Name        string `json:"-"`
	IP          string `json:"-"`
	Port        int    `json:"-"`
	SSHUser     string `json:"-"` // SSH 类目标的登录名（主机档案/指定目标入参）
	Fingerprint string `json:"-"` // 主机登记指纹（仅 host 目标；非空=强制比对）
}

// TargetResult 单目标巡检结果（出参形状与原设备巡检结果兼容并扩展目标面）。
type TargetResult struct {
	TargetType   string `json:"target_type"`
	DeviceID     int64  `json:"device_id,omitempty"`
	HostID       int64  `json:"host_id,omitempty"`
	Name         string `json:"name"`
	MgmtIP       string `json:"mgmt_ip"`
	Class        string `json:"classification"`
	Note         string `json:"note"`
	SysUpTimeRaw int64  `json:"sys_uptime_ticks,omitempty"`
	DurationMS   int64  `json:"duration_ms"`
}

// Supported 巡检支持面：api_token 无目标端点语义，明确不支持并给出原因。
func Supported(kind string) (bool, string) {
	switch kind {
	case model.CredentialKindSNMPv2c, model.CredentialKindSNMPv3, model.CredentialKindDeviceSSH, model.CredentialKindSSHPassword:
		return true, ""
	case model.CredentialKindAPIToken:
		return false, "api_token 凭据无目标端点语义，不支持巡检（令牌有效性由使用它的系统在调用时验证）"
	default:
		return false, "未知凭据类型 " + kind + "，不支持巡检"
	}
}

// BuildSNMPAuth 档案→SNMP 会话凭据（解密值只驻内存；v3 口令从槽位 JSON 取）。
// 原 api.buildAuth 的服务层落点，手动巡检与其余 SNMP 消费方共用同一构建。
func BuildSNMPAuth(c model.Credential, plain []byte) (*snmpx.Auth, error) {
	switch c.Kind {
	case model.CredentialKindSNMPv2c:
		return snmpx.NewV2C(string(plain)), nil
	case model.CredentialKindSNMPv3:
		var slots map[string]string
		if err := json.Unmarshal(plain, &slots); err != nil {
			return nil, fmt.Errorf("v3 口令槽位载荷解析失败（档案 kind=%s）", c.Kind)
		}
		sec, user, ap, pp, ctx := "", "", "", "", ""
		if c.V3SecurityLevel != nil {
			sec = *c.V3SecurityLevel
		}
		if c.V3Username != nil {
			user = *c.V3Username
		}
		if c.V3AuthProtocol != nil {
			ap = *c.V3AuthProtocol
		}
		if c.V3PrivProtocol != nil {
			pp = *c.V3PrivProtocol
		}
		if c.V3Context != nil {
			ctx = *c.V3Context
		}
		return snmpx.NewV3(user, sec, ap, slots["auth"], pp, slots["priv"], ctx), nil
	default:
		return nil, fmt.Errorf("kind %s 不支持 SNMP 会话", c.Kind)
	}
}

// ResolveAutoTargets 自动巡检目标解析：SNMP 类→引用设备；SSH 类→引用主机。
func ResolveAutoTargets(db *repo.DB, cred model.Credential) ([]Target, error) {
	switch cred.Kind {
	case model.CredentialKindSNMPv2c, model.CredentialKindSNMPv3:
		devs, err := db.DevicesReferencingCredential(cred.ID)
		if err != nil {
			return nil, err
		}
		out := make([]Target, 0, len(devs))
		for _, dv := range devs {
			out = append(out, Target{Type: "device", DeviceID: dv.ID, Name: dv.Name, IP: dv.MgmtIP, Port: dv.Port})
		}
		return out, nil
	case model.CredentialKindDeviceSSH, model.CredentialKindSSHPassword:
		hosts, err := db.HostsReferencingCredential(cred.ID)
		if err != nil {
			return nil, err
		}
		out := make([]Target, 0, len(hosts))
		for _, h := range hosts {
			port := h.SSHPort
			if port <= 0 {
				port = 22
			}
			fp := ""
			if h.HostKeyFingerprint != nil {
				fp = *h.HostKeyFingerprint
			}
			out = append(out, Target{Type: "host", HostID: h.ID, Name: h.Name, IP: h.MgmtIP,
				Port: port, SSHUser: h.SSHUser, Fingerprint: fp})
		}
		return out, nil
	default:
		return nil, nil
	}
}

var classRank = map[string]int{
	model.CheckOK: 0, model.CheckViewNoData: 1, model.CheckTimeoutUnreach: 2, model.CheckAuthFailed: 3,
}

// CheckTargets 对给定目标集执行巡检，返回逐目标结果与最差分类。
// SNMP 会话构建失败（档案材料非法）以 error 返回，调用方映射 422。
func CheckTargets(cred model.Credential, plain []byte, targets []Target) ([]TargetResult, string, error) {
	var auth *snmpx.Auth
	if cred.Kind == model.CredentialKindSNMPv2c || cred.Kind == model.CredentialKindSNMPv3 {
		a, err := BuildSNMPAuth(cred, plain)
		if err != nil {
			return nil, "", err
		}
		auth = a
	}
	results := make([]TargetResult, 0, len(targets))
	worst := model.CheckOK
	for _, t := range targets {
		r := TargetResult{TargetType: t.Type, DeviceID: t.DeviceID, HostID: t.HostID, Name: t.Name, MgmtIP: t.IP}
		start := time.Now()
		switch cred.Kind {
		case model.CredentialKindDeviceSSH:
			r.Class, r.Note = checkSSHTarget(t, plain)
		case model.CredentialKindSSHPassword:
			if t.SSHUser == "" && cred.SSHUser != nil {
				t.SSHUser = *cred.SSHUser // 档案自带登录用户兜底（契约 §1；round3 合并保留）
			}
			r.Class, r.Note = checkSSHPasswordTarget(t, plain)
		default: // SNMP 两类
			pdus, err := snmpx.Get(snmpx.Target{Address: t.IP, Port: t.Port},
				snmpx.Params{Timeout: 2 * time.Second, Retries: 1}, auth, []string{"1.3.6.1.2.1.1.3.0"})
			cls := snmpx.ClassifyCheck(err, pdus)
			r.Class = string(cls)
			r.Note = snmpx.CheckNote(cls)
			if cls == model.CheckOK && len(pdus) == 1 {
				r.SysUpTimeRaw = pdus[0].Int
			}
			if t.Type == "adhoc" {
				r.Note = joinNote(r.Note, "指定目标巡检（未绑设备）")
			}
		}
		r.DurationMS = time.Since(start).Milliseconds()
		if classRank[r.Class] > classRank[worst] {
			worst = r.Class
		}
		results = append(results, r)
	}
	return results, worst, nil
}

func joinNote(a, b string) string {
	if a == "" {
		return b
	}
	return a + "；" + b
}

// checkSSHTarget SSH 凭据检活：用档案私钥对目标做一次真实认证尝试。
// 目标带登记指纹时强制比对（不一致=auth_failed 并注明两值）；指定目标无登记
// 指纹时只验认证、注记未比对——本通道只做检活，不做部署连接（部署仍走 sshx
// 的强制指纹通道）。
func checkSSHTarget(t Target, plain []byte) (string, string) {
	signer, err := gossh.ParsePrivateKey(plain)
	if err != nil {
		return model.CheckAuthFailed, "私钥解析失败（档案 secret 不是可用的 SSH 私钥）"
	}
	return checkSSHTargetWith(t, gossh.PublicKeys(signer), "密钥")
}

// checkSSHPasswordTarget ssh_password 凭据检活：用档案口令做一次真实认证尝试（指纹口径同私钥检活）。
func checkSSHPasswordTarget(t Target, password []byte) (string, string) {
	if len(password) == 0 {
		return model.CheckAuthFailed, "口令为空（档案 secret 不可用）"
	}
	return checkSSHTargetWith(t, gossh.Password(string(password)), "口令")
}

// checkSSHTargetWith 按给定鉴权方式对目标做一次真实认证（label 只进注记，不含任何凭据材料）。
// 目标带登记指纹时强制比对（不一致=auth_failed 并注明两值）；指定目标无登记
// 指纹时只验认证、注记未比对——本通道只做检活，不做部署连接（部署仍走 sshx
// 的强制指纹通道）。
func checkSSHTargetWith(t Target, auth gossh.AuthMethod, label string) (string, string) {
	probedFP := ""
	cb := gossh.HostKeyCallback(func(_ string, _ net.Addr, key gossh.PublicKey) error {
		probedFP = sshx.FingerprintOf(key)
		return nil
	})
	cfg := &gossh.ClientConfig{
		User:            t.SSHUser,
		Auth:            []gossh.AuthMethod{auth},
		HostKeyCallback: cb,
		Timeout:         5 * time.Second,
		// 主机密钥算法与平台指纹登记通道（sshx 缺省）对齐 ssh-ed25519：
		// 登记指纹即该算法下取得，不对齐时服务器会出示 RSA/ECDSA 钥、指纹必假 mismatch。
		HostKeyAlgorithms: []string{"ssh-ed25519"},
	}
	client, err := gossh.Dial("tcp", net.JoinHostPort(t.IP, strconv.Itoa(t.Port)), cfg)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "unable to authenticate") {
			return model.CheckAuthFailed, "SSH 认证失败（目标拒绝该" + label + "/用户）"
		}
		return model.CheckTimeoutUnreach, "SSH 连接失败或超时（目标不可达或未开 SSH）"
	}
	_ = client.Close()
	if t.Fingerprint != "" && probedFP != t.Fingerprint {
		return model.CheckAuthFailed, fmt.Sprintf("主机指纹与平台登记不一致（登记 %s，实测 %s）", t.Fingerprint, probedFP)
	}
	if t.Fingerprint == "" {
		if t.Type == "host" {
			return model.CheckOK, "该主机未登记指纹，本次未比对（只验认证）"
		}
		return model.CheckOK, "指定目标巡检：主机指纹未与平台登记比对"
	}
	return model.CheckOK, ""
}

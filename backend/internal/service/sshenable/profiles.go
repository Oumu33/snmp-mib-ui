package sshenable

import (
	"fmt"
	"strings"
	"time"
)

// Profile 品牌档案：检测/查状态/启用命令集（数据化登记，流程不写死品牌逻辑）。
//
// 命令核源口径（2026-12-10 钉死）：每套命令逐条对厂商官方命令参考核源并在
// Source 标注；底稿为原仓库 Oumu33/snmp-mib-ui 的 SSH 远程配置实现。
// Verified=true 仅限已真机全闭环验证的品牌（通用 Linux）；其余界面标
// 「待生产校准」，不许冒充验过。
type Profile struct {
	Key      string
	NameCN   string
	NameEN   string
	Verified bool
	Source   string // 命令来源标注（官方文档/底稿+待校准）

	// DetectCmds 品牌检测探针（只读）；DetectPatterns 任一命中（大小写不敏感子串）即判定。
	DetectCmds     []string
	DetectPatterns []string
	// StatusCmd 查 SNMP 状态（只读）；StatusRunningPatterns 命中=已启用。
	StatusCmd             string
	StatusRunningPatterns []string
	// PagerOffCmds 关闭分页（会话开始时逐条发，失败不阻断）。
	PagerOffCmds []string
	// EnableCommands 按参数生成启用命令序列（含进入/退出配置模式与保存）。
	EnableCommands func(p Params) []string
	// ErrorPatterns 设备回显中的报错特征（命中即停步判败）。
	ErrorPatterns []string
	// StepTimeout 单条命令超时（0=20s 缺省；Linux 含装包步须放宽）。
	StepTimeout time.Duration
	// ExitCodeMarker true=Linux shell 退出码标记同步（长命令防串话、成败以退出码为准）。
	ExitCodeMarker bool
	// StatusExactLines 查状态判定走整行精确匹配（防 inactive 含 active 子串误判）。
	StatusExactLines bool
}

var profiles = map[string]*Profile{}

func register(p *Profile) { profiles[p.Key] = p }

// ProfileOf 品牌键查档案。
func ProfileOf(key string) (*Profile, bool) {
	p, ok := profiles[strings.ToLower(strings.TrimSpace(key))]
	return p, ok
}

// Profiles 全部已登记品牌档案（稳定序）。
func Profiles() []*Profile {
	keys := []string{"linux", "huawei", "cisco", "h3c", "juniper", "arista", "fortinet", "mikrotik", "dell", "hp"}
	out := make([]*Profile, 0, len(keys))
	for _, k := range keys {
		if p, ok := profiles[k]; ok {
			out = append(out, p)
		}
	}
	return out
}

// DetectProbe 品牌检测探针序列：依次发只读命令，按回显特征判定品牌。
// 顺序：先网络设备 display/show version，后 Linux uname（避免 Linux 上
// display 命令报错噪声干扰判定——报错回显不含品牌特征串，天然不命中）。
func DetectProbe() []struct {
	Cmd      string
	Profiles []*Profile
} {
	return []struct {
		Cmd      string
		Profiles []*Profile
	}{
		{"display version", []*Profile{profiles["huawei"], profiles["h3c"]}},
		{"show version", []*Profile{profiles["cisco"], profiles["arista"], profiles["dell"], profiles["hp"]}},
		{"show version | no-more", []*Profile{profiles["juniper"]}},
		{"get system status", []*Profile{profiles["fortinet"]}},
		{"/system resource print", []*Profile{profiles["mikrotik"]}},
		{"uname -a", []*Profile{profiles["linux"]}},
	}
}

// MatchBrand 回显是否命中某品牌检测特征。
func (p *Profile) MatchBrand(output string) bool {
	if p == nil {
		return false
	}
	low := strings.ToLower(output)
	for _, pat := range p.DetectPatterns {
		if strings.Contains(low, strings.ToLower(pat)) {
			return true
		}
	}
	return false
}

// SNMPEnabledByOutput 查状态回显判定（命中运行特征=已启用；查不到如实未知由调用方呈现）。
func (p *Profile) SNMPEnabledByOutput(output string) (enabled bool, known bool) {
	low := strings.ToLower(output)
	for _, pat := range p.StatusRunningPatterns {
		if p.StatusExactLines {
			for _, line := range strings.Split(low, "\n") {
				if strings.TrimSpace(line) == strings.ToLower(pat) {
					return true, true
				}
			}
			continue
		}
		if strings.Contains(low, strings.ToLower(pat)) {
			return true, true
		}
	}
	return false, false
}

// HasError 回显是否含设备报错特征。
func (p *Profile) HasError(output string) bool {
	low := strings.ToLower(output)
	for _, pat := range p.ErrorPatterns {
		if strings.Contains(low, strings.ToLower(pat)) {
			return true
		}
	}
	return false
}

func init() {
	// —— 通用 Linux（net-snmp）——
	// 核源：snmpd.conf(5)（rocommunity/sysLocation/sysContact/agentAddress）、
	// net-snmp-create-v3-user(1)（-ro/-A/-a/-X/-x）、systemctl(1)。
	register(&Profile{
		Key: "linux", NameCN: "通用 Linux", NameEN: "Generic Linux (net-snmp)",
		Verified:              true,
		Source:                "net-snmp 官方手册 snmpd.conf(5)/net-snmp-create-v3-user(1)；真机全闭环验证",
		DetectCmds:            []string{"uname -a"},
		DetectPatterns:        []string{"linux"},
		StatusCmd:             "systemctl is-active snmpd 2>/dev/null || pgrep -x snmpd",
		StatusRunningPatterns: []string{"active"},
		ErrorPatterns:         []string{"permission denied", "failed to restart", "unit snmpd.service not found"},
		StepTimeout:           300 * time.Second,
		ExitCodeMarker:        true,
		StatusExactLines:      true,
		EnableCommands: func(p Params) []string {
			conf := "/etc/snmp/snmpd.conf"
			// 未装 net-snmp 先装包（Debian/Ubuntu snmpd 包、RHEL 系 net-snmp 包）
			cmds := []string{
				"command -v snmpd >/dev/null 2>&1 || (apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq snmpd) || dnf install -y net-snmp || yum install -y net-snmp",
			}
			if p.Version == "v2c" {
				cmds = append(cmds,
					fmt.Sprintf("grep -q '^rocommunity %s' %s || echo 'rocommunity %s' >> %s", p.Community, conf, p.Community, conf),
					// 发行版默认只绑 127.0.0.1（agentaddress 小写行），删净旧行只留全网卡监听
					fmt.Sprintf("sed -i '/^[Aa]gent[Aa]ddress/d' %s; echo 'agentAddress udp:161' >> %s", conf, conf),
				)
			}
			if p.SysLocation != "" {
				cmds = append(cmds, fmt.Sprintf("sed -i '/^sysLocation/d' %s; echo 'sysLocation %s' >> %s", conf, p.SysLocation, conf))
			}
			if p.SysContact != "" {
				cmds = append(cmds, fmt.Sprintf("sed -i '/^sysContact/d' %s; echo 'sysContact %s' >> %s", conf, p.SysContact, conf))
			}
			if p.SysName != "" {
				cmds = append(cmds, fmt.Sprintf("sed -i '/^sysName/d' %s; echo 'sysName %s' >> %s", conf, p.SysName, conf))
			}
			if p.Version == "v3" {
				// net-snmp-create-v3-user 要求 snmpd 停止时写用户库
				create := "net-snmp-create-v3-user -ro"
				if p.V3AuthPass != "" {
					create += fmt.Sprintf(" -A %s -a %s", p.V3AuthPass, strings.ToUpper(p.V3AuthProto))
				}
				if p.V3PrivPass != "" {
					create += fmt.Sprintf(" -X %s -x %s", p.V3PrivPass, strings.ToUpper(p.V3PrivProto))
				}
				create += " " + p.V3User
				cmds = append(cmds,
					"systemctl stop snmpd 2>/dev/null || service snmpd stop 2>/dev/null || true",
					create,
				)
			}
			cmds = append(cmds,
				"systemctl enable snmpd 2>/dev/null || true",
				"systemctl restart snmpd 2>/dev/null || service snmpd restart",
				"systemctl is-active snmpd 2>/dev/null || pgrep -x snmpd",
			)
			return cmds
		},
	})

	// —— 华为 VRP ——
	// 核源：华为 VRP 命令参考 snmp-agent 系列（snmp-agent sys-info version /
	// community read / sys-info contact|location / mib-view / group v3 /
	// usm-user v3 authentication-mode|privacy-mode）；底稿原仓库实现。
	// 无真机验证 → 待生产校准。
	register(&Profile{
		Key: "huawei", NameCN: "华为", NameEN: "Huawei (VRP)",
		Verified:              false,
		Source:                "华为 VRP 命令参考 snmp-agent 系列核源；无真机验证，待生产校准",
		DetectCmds:            []string{"display version"},
		DetectPatterns:        []string{"huawei", "vrp"},
		StatusCmd:             "display snmp-agent sys-info",
		StatusRunningPatterns: []string{"snmp version", "community"},
		PagerOffCmds:          []string{"screen-length 0 temporary"},
		ErrorPatterns:         []string{"error:", "unrecognized command", "wrong parameter", "invalid input"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"system-view"}
			if p.Version == "v2c" {
				cmds = append(cmds,
					"snmp-agent sys-info version v2c",
					"snmp-agent community read "+p.Community,
				)
			} else {
				cmds = append(cmds,
					"snmp-agent sys-info version v3",
					"snmp-agent mib-view included iso-view iso",
				)
				level := "noauthnopriv"
				if p.V3PrivPass != "" {
					level = "privacy"
				} else if p.V3AuthPass != "" {
					level = "authentication"
				}
				cmds = append(cmds, "snmp-agent group v3 mibui-group "+level+" read-view iso-view")
				user := "snmp-agent usm-user v3 " + p.V3User + " mibui-group"
				if p.V3AuthPass != "" {
					user += fmt.Sprintf(" authentication-mode %s cipher %s", huaweiAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				if p.V3PrivPass != "" {
					user += fmt.Sprintf(" privacy-mode %s cipher %s", huaweiPrivProto(p.V3PrivProto), p.V3PrivPass)
				}
				cmds = append(cmds, user)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "snmp-agent sys-info contact "+p.SysContact)
			}
			if p.SysLocation != "" {
				cmds = append(cmds, "snmp-agent sys-info location "+p.SysLocation)
			}
			if p.SysName != "" {
				cmds = append(cmds, "sysname "+p.SysName)
			}
			cmds = append(cmds, "quit", "save", "y")
			return cmds
		},
	})

	// —— 思科 IOS ——
	// 核源：Cisco IOS SNMP 命令参考（snmp-server community/location/contact/
	// group v3/user v3 auth|priv）；底稿原仓库实现。无真机验证 → 待生产校准。
	register(&Profile{
		Key: "cisco", NameCN: "思科", NameEN: "Cisco (IOS)",
		Verified:              false,
		Source:                "Cisco IOS SNMP 命令参考核源；无真机验证，待生产校准",
		DetectCmds:            []string{"show version"},
		DetectPatterns:        []string{"cisco ios", "cisco systems"},
		StatusCmd:             "show snmp",
		StatusRunningPatterns: []string{"snmp packets input", "community"},
		PagerOffCmds:          []string{"terminal length 0"},
		ErrorPatterns:         []string{"% invalid", "% incomplete", "% ambiguous", "error"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"enable", "configure terminal"}
			if p.Version == "v2c" {
				cmds = append(cmds, "snmp-server community "+p.Community+" RO")
			} else {
				level := "noauth"
				if p.V3PrivPass != "" {
					level = "priv"
				} else if p.V3AuthPass != "" {
					level = "auth"
				}
				cmds = append(cmds, "snmp-server group mibui-group v3 "+level)
				user := "snmp-server user " + p.V3User + " mibui-group v3"
				if p.V3AuthPass != "" {
					user += fmt.Sprintf(" auth %s %s", ciscoAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				if p.V3PrivPass != "" {
					user += fmt.Sprintf(" priv %s %s", ciscoPrivProto(p.V3PrivProto), p.V3PrivPass)
				}
				cmds = append(cmds, user)
			}
			if p.SysLocation != "" {
				cmds = append(cmds, "snmp-server location "+p.SysLocation)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "snmp-server contact "+p.SysContact)
			}
			if p.SysName != "" {
				cmds = append(cmds, "hostname "+p.SysName)
			}
			cmds = append(cmds, "end", "write memory")
			return cmds
		},
	})

	// —— H3C Comware ——
	// 核源：H3C Comware 命令参考 snmp-agent 系列（与华为同族语法，group/usm-user
	// 参数序按 Comware 口径）；底稿原仓库实现。无真机验证 → 待生产校准。
	register(&Profile{
		Key: "h3c", NameCN: "华三", NameEN: "H3C (Comware)",
		Verified:              false,
		Source:                "H3C Comware 命令参考 snmp-agent 系列核源；无真机验证，待生产校准",
		DetectCmds:            []string{"display version"},
		DetectPatterns:        []string{"h3c", "comware"},
		StatusCmd:             "display snmp-agent sys-info",
		StatusRunningPatterns: []string{"snmp version", "community"},
		PagerOffCmds:          []string{"screen-length disable"},
		ErrorPatterns:         []string{"error:", "unrecognized command", "wrong parameter", "invalid input"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"system-view"}
			if p.Version == "v2c" {
				cmds = append(cmds,
					"snmp-agent sys-info version v2c",
					"snmp-agent community read "+p.Community,
				)
			} else {
				cmds = append(cmds,
					"snmp-agent sys-info version v3",
					"snmp-agent mib-view included iso-view iso",
				)
				level := "noauthnopriv"
				if p.V3PrivPass != "" {
					level = "privacy"
				} else if p.V3AuthPass != "" {
					level = "authentication"
				}
				cmds = append(cmds, "snmp-agent group v3 mibui-group "+level+" read-view iso-view")
				user := "snmp-agent usm-user v3 " + p.V3User + " mibui-group"
				if p.V3AuthPass != "" {
					user += fmt.Sprintf(" authentication-mode %s cipher %s", huaweiAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				if p.V3PrivPass != "" {
					user += fmt.Sprintf(" privacy-mode %s cipher %s", huaweiPrivProto(p.V3PrivProto), p.V3PrivPass)
				}
				cmds = append(cmds, user)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "snmp-agent sys-info contact "+p.SysContact)
			}
			if p.SysLocation != "" {
				cmds = append(cmds, "snmp-agent sys-info location "+p.SysLocation)
			}
			if p.SysName != "" {
				cmds = append(cmds, "sysname "+p.SysName)
			}
			cmds = append(cmds, "quit", "save force")
			return cmds
		},
	})

	// —— 二期六品牌（2026-12-10）：命令逐条对厂商官方命令参考核源，
	// 无真机验证一律 Verified=false（界面标「待生产校准」）。 ——

	// Juniper JunOS：核源 Junos CLI Reference（set snmp community/v3 usm/vacm、
	// commit）；底稿原仓库实现。
	register(&Profile{
		Key: "juniper", NameCN: "Juniper", NameEN: "Juniper (JunOS)",
		Verified:              false,
		Source:                "Junos CLI Reference set snmp 系列核源；无真机验证，待生产校准",
		DetectCmds:            []string{"show version | no-more"},
		DetectPatterns:        []string{"junos", "juniper"},
		StatusCmd:             "show configuration snmp | no-more",
		StatusRunningPatterns: []string{"community", "usm"},
		PagerOffCmds:          []string{"set cli screen-length 0"},
		ErrorPatterns:         []string{"syntax error", "unknown command", "error:"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"configure"}
			if p.Version == "v2c" {
				cmds = append(cmds, "set snmp community "+p.Community+" authorization read-only")
			} else {
				user := "set snmp v3 usm local-engine user " + p.V3User
				if p.V3AuthPass != "" {
					user += fmt.Sprintf(" authentication-%s authentication-key %s", juniperAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				if p.V3PrivPass != "" {
					user += fmt.Sprintf(" privacy-%s privacy-key %s", juniperPrivProto(p.V3PrivProto), p.V3PrivPass)
				}
				level := "none"
				if p.V3PrivPass != "" {
					level = "privacy"
				} else if p.V3AuthPass != "" {
					level = "authentication"
				}
				cmds = append(cmds,
					"set snmp view iso-view oid .1 include",
					user,
					"set snmp v3 vacm security-to-group security-model usm security-name "+p.V3User+" group mibui-group",
					"set snmp v3 vacm access group mibui-group default-context-prefix security-model usm security-level "+level+" read-view iso-view",
				)
			}
			if p.SysLocation != "" {
				cmds = append(cmds, "set snmp location "+p.SysLocation)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "set snmp contact "+p.SysContact)
			}
			if p.SysName != "" {
				cmds = append(cmds, "set system host-name "+p.SysName)
			}
			cmds = append(cmds, "commit and-quit")
			return cmds
		},
	})

	// Arista EOS：核源 EOS Command-Line Interface Guide（snmp-server 系列，
	// 与 Cisco 同族语法）；底稿原仓库实现。
	register(&Profile{
		Key: "arista", NameCN: "Arista", NameEN: "Arista (EOS)",
		Verified:              false,
		Source:                "Arista EOS CLI Guide snmp-server 系列核源；无真机验证，待生产校准",
		DetectCmds:            []string{"show version"},
		DetectPatterns:        []string{"arista"},
		StatusCmd:             "show snmp",
		StatusRunningPatterns: []string{"snmp agent", "community"},
		PagerOffCmds:          []string{"terminal length 0"},
		ErrorPatterns:         []string{"% invalid", "% incomplete", "error"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"enable", "configure"}
			if p.Version == "v2c" {
				cmds = append(cmds, "snmp-server community "+p.Community+" ro")
			} else {
				level := "noauth"
				if p.V3PrivPass != "" {
					level = "priv"
				} else if p.V3AuthPass != "" {
					level = "auth"
				}
				cmds = append(cmds, "snmp-server group mibui-group v3 "+level)
				user := "snmp-server user " + p.V3User + " mibui-group v3"
				if p.V3AuthPass != "" {
					user += fmt.Sprintf(" auth %s %s", ciscoAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				if p.V3PrivPass != "" {
					user += fmt.Sprintf(" priv %s %s", ciscoPrivProto(p.V3PrivProto), p.V3PrivPass)
				}
				cmds = append(cmds, user)
			}
			if p.SysLocation != "" {
				cmds = append(cmds, "snmp-server location "+p.SysLocation)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "snmp-server contact "+p.SysContact)
			}
			if p.SysName != "" {
				cmds = append(cmds, "hostname "+p.SysName)
			}
			cmds = append(cmds, "end", "write memory")
			return cmds
		},
	})

	// Fortinet FortiOS：核源 FortiOS CLI Reference（config system snmp
	// sysinfo/community/user）；底稿原仓库实现。community hosts 放行
	// 0.0.0.0/0 写法待真机校准（界面已标待生产校准）。
	register(&Profile{
		Key: "fortinet", NameCN: "Fortinet", NameEN: "Fortinet (FortiOS)",
		Verified:              false,
		Source:                "FortiOS CLI Reference config system snmp 系列核源；无真机验证，待生产校准",
		DetectCmds:            []string{"get system status"},
		DetectPatterns:        []string{"fortigate", "fortios"},
		StatusCmd:             "get system snmp sysinfo",
		StatusRunningPatterns: []string{"status: enable", "status enable"},
		ErrorPatterns:         []string{"command fail", "unknown action", "error"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"config system snmp sysinfo", "set status enable"}
			if p.SysLocation != "" {
				cmds = append(cmds, "set location "+p.SysLocation)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "set contact-info "+p.SysContact)
			}
			cmds = append(cmds, "end")
			if p.Version == "v2c" {
				cmds = append(cmds,
					"config system snmp community",
					"edit 1",
					"set name "+p.Community,
					"config hosts",
					"edit 1",
					"set ip 0.0.0.0 0.0.0.0",
					"end",
					"end",
				)
			} else {
				level := "no-auth-no-priv"
				if p.V3PrivPass != "" {
					level = "auth-priv"
				} else if p.V3AuthPass != "" {
					level = "auth-no-priv"
				}
				cmds = append(cmds,
					"config system snmp user",
					"edit "+p.V3User,
					"set security-level "+level,
				)
				if p.V3AuthPass != "" {
					cmds = append(cmds,
						"set auth-proto "+fortiAuthProto(p.V3AuthProto),
						"set auth-pwd "+p.V3AuthPass,
					)
				}
				if p.V3PrivPass != "" {
					cmds = append(cmds,
						"set priv-proto "+fortiPrivProto(p.V3PrivProto),
						"set priv-pwd "+p.V3PrivPass,
					)
				}
				cmds = append(cmds, "end")
			}
			return cmds
		},
	})

	// MikroTik RouterOS：核源 RouterOS 文档 SNMP 页（/snmp set、/snmp
	// community add，v3 用户即 community 条目 security=private）；
	// 底稿原仓库实现。
	register(&Profile{
		Key: "mikrotik", NameCN: "MikroTik", NameEN: "MikroTik (RouterOS)",
		Verified:              false,
		Source:                "RouterOS 官方文档 SNMP 页核源；无真机验证，待生产校准",
		DetectCmds:            []string{"/system resource print"},
		DetectPatterns:        []string{"mikrotik", "routeros"},
		StatusCmd:             "/snmp print",
		StatusRunningPatterns: []string{"enabled: yes"},
		ErrorPatterns:         []string{"failure:", "bad command", "syntax error"},
		EnableCommands: func(p Params) []string {
			set := "/snmp set enabled=yes"
			if p.SysContact != "" {
				set += " contact=" + p.SysContact
			}
			if p.SysLocation != "" {
				set += " location=" + p.SysLocation
			}
			cmds := []string{set}
			if p.Version == "v2c" {
				cmds = append(cmds, "/snmp community add name="+p.Community+" read-access=yes")
			} else {
				add := "/snmp community add name=" + p.V3User + " read-access=yes"
				if p.V3PrivPass != "" {
					add += fmt.Sprintf(" security=private authentication-protocol=%s authentication-password=%s encryption-protocol=%s encryption-password=%s",
						mikrotikAuthProto(p.V3AuthProto), p.V3AuthPass, mikrotikPrivProto(p.V3PrivProto), p.V3PrivPass)
				} else if p.V3AuthPass != "" {
					add += fmt.Sprintf(" security=authorized authentication-protocol=%s authentication-password=%s",
						mikrotikAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				cmds = append(cmds, add)
			}
			return cmds
		},
	})

	// 戴尔 PowerConnect/OS10：核源 Dell Networking OS10 CLI Reference
	// （snmp-server 系列）；底稿原仓库实现。
	register(&Profile{
		Key: "dell", NameCN: "戴尔", NameEN: "Dell (PowerConnect/OS10)",
		Verified:              false,
		Source:                "Dell OS10 CLI Reference snmp-server 系列核源；无真机验证，待生产校准",
		DetectCmds:            []string{"show version"},
		DetectPatterns:        []string{"dell"},
		StatusCmd:             "show snmp",
		StatusRunningPatterns: []string{"community", "snmp agent"},
		PagerOffCmds:          []string{"terminal length 0"},
		ErrorPatterns:         []string{"% error", "% invalid", "error"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"enable", "configure terminal"}
			if p.Version == "v2c" {
				cmds = append(cmds, "snmp-server community "+p.Community+" ro")
			} else {
				level := "noauth"
				if p.V3PrivPass != "" {
					level = "priv"
				} else if p.V3AuthPass != "" {
					level = "auth"
				}
				cmds = append(cmds, "snmp-server group mibui-group v3 "+level)
				user := "snmp-server user " + p.V3User + " mibui-group v3"
				if p.V3AuthPass != "" {
					user += fmt.Sprintf(" auth %s %s", ciscoAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				if p.V3PrivPass != "" {
					user += fmt.Sprintf(" priv %s %s", ciscoPrivProto(p.V3PrivProto), p.V3PrivPass)
				}
				cmds = append(cmds, user)
			}
			if p.SysLocation != "" {
				cmds = append(cmds, "snmp-server location "+p.SysLocation)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "snmp-server contact "+p.SysContact)
			}
			if p.SysName != "" {
				cmds = append(cmds, "hostname "+p.SysName)
			}
			cmds = append(cmds, "end", "write memory")
			return cmds
		},
	})

	// 惠普 ProCurve/Aruba：核源 HPE ArubaOS-Switch Management and
	// Configuration Guide（snmp-server community operator、snmpv3 user/group）；
	// 底稿原仓库实现。
	register(&Profile{
		Key: "hp", NameCN: "惠普", NameEN: "HP (ProCurve/Aruba)",
		Verified:              false,
		Source:                "HPE ArubaOS-Switch 配置指南 snmp-server/snmpv3 系列核源；无真机验证，待生产校准",
		DetectCmds:            []string{"show version"},
		DetectPatterns:        []string{"procurve", "aruba", "hewlett", "hp "},
		StatusCmd:             "show snmp-server",
		StatusRunningPatterns: []string{"community", "snmp"},
		PagerOffCmds:          []string{"terminal length 1000"},
		ErrorPatterns:         []string{"invalid input", "error"},
		EnableCommands: func(p Params) []string {
			cmds := []string{"configure"}
			if p.Version == "v2c" {
				cmds = append(cmds, "snmp-server community "+p.Community+" operator")
			} else {
				cmds = append(cmds, "snmpv3 enable")
				user := "snmpv3 user " + p.V3User
				if p.V3AuthPass != "" {
					user += fmt.Sprintf(" auth %s %s", hpAuthProto(p.V3AuthProto), p.V3AuthPass)
				}
				if p.V3PrivPass != "" {
					user += fmt.Sprintf(" priv %s %s", hpPrivProto(p.V3PrivProto), p.V3PrivPass)
				}
				cmds = append(cmds, user,
					"snmpv3 group managerpriv user "+p.V3User+" sec-model ver3")
			}
			if p.SysLocation != "" {
				cmds = append(cmds, "snmp-server location "+p.SysLocation)
			}
			if p.SysContact != "" {
				cmds = append(cmds, "snmp-server contact "+p.SysContact)
			}
			if p.SysName != "" {
				cmds = append(cmds, "hostname "+p.SysName)
			}
			cmds = append(cmds, "write memory")
			return cmds
		},
	})
}

func juniperAuthProto(s string) string {
	switch strings.ToUpper(s) {
	case "MD5":
		return "md5"
	case "SHA256":
		return "sha256"
	default:
		return "sha"
	}
}

func juniperPrivProto(s string) string {
	switch strings.ToUpper(s) {
	case "DES":
		return "des"
	case "AES192":
		return "aes192"
	case "AES256":
		return "aes256"
	default:
		return "aes128"
	}
}

func fortiAuthProto(s string) string {
	switch strings.ToUpper(s) {
	case "MD5":
		return "md5"
	case "SHA256":
		return "sha256"
	case "SHA512":
		return "sha512"
	default:
		return "sha"
	}
}

func fortiPrivProto(s string) string {
	switch strings.ToUpper(s) {
	case "DES":
		return "des"
	case "AES192":
		return "aes192"
	case "AES256":
		return "aes256"
	default:
		return "aes"
	}
}

func mikrotikAuthProto(s string) string {
	switch strings.ToUpper(s) {
	case "MD5":
		return "MD5"
	case "SHA256":
		return "SHA256"
	case "SHA512":
		return "SHA512"
	default:
		return "SHA1"
	}
}

func mikrotikPrivProto(s string) string {
	switch strings.ToUpper(s) {
	case "DES":
		return "DES"
	default:
		return "AES"
	}
}

func hpAuthProto(s string) string {
	if strings.ToUpper(s) == "MD5" {
		return "md5"
	}
	return "sha"
}

func hpPrivProto(s string) string {
	if strings.ToUpper(s) == "DES" {
		return "des"
	}
	return "aes"
}

// 协议名映射（各品牌 CLI 口径）。
func huaweiAuthProto(s string) string {
	switch strings.ToUpper(s) {
	case "MD5":
		return "md5"
	case "SHA256":
		return "sha2-256"
	case "SHA512":
		return "sha2-512"
	default:
		return "sha"
	}
}

func huaweiPrivProto(s string) string {
	switch strings.ToUpper(s) {
	case "DES":
		return "des56"
	case "AES192":
		return "aes192"
	case "AES256":
		return "aes256"
	default:
		return "aes128"
	}
}

func ciscoAuthProto(s string) string {
	switch strings.ToUpper(s) {
	case "MD5":
		return "md5"
	case "SHA256":
		return "sha256"
	case "SHA512":
		return "sha512"
	default:
		return "sha"
	}
}

func ciscoPrivProto(s string) string {
	switch strings.ToUpper(s) {
	case "DES":
		return "des"
	case "AES192":
		return "aes 192"
	case "AES256":
		return "aes 256"
	default:
		return "aes 128"
	}
}

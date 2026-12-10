// Package sshenable —— SSH 一键启用设备 SNMP（2026-12-10 原项目 snmp-mib-ui
// 功能补齐；原 README 第 5 节口径：SSH 连接 → 品牌自动检测 → 查 SNMP 状态 →
// 一键启用 → 回读验证）。
//
// 安全口径（钉死）：
//   - 写命令执行前必须全文预览（plan）+ 高危确认码闸（api 层）；plan 哈希绑定
//     参数，预览后改参即失效。
//   - 写命令不自动重试；逐条执行、报错即停，原始回显如实呈现、不涂绿。
//   - 启用后以新参数实测 SNMP GET sysDescr，通了才算成功。
//   - 凭据走平台凭据库（device_config_ssh/ssh_password），明文只驻内存；
//     审计只记凭据 ID 与命令哈希，密码永不落审计/日志。
//   - 品牌命令集逐条核源标注（见 profiles.go）；无真机验证的品牌
//     Verified=false，界面如实标「待生产校准」。
package sshenable

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Params 启用参数（v2c/v3 二选一；sys 信息可选）。
type Params struct {
	Version   string `json:"version"` // v2c | v3
	Community string `json:"community,omitempty"`
	// v3
	V3User      string `json:"v3_user,omitempty"`
	V3AuthProto string `json:"v3_auth_proto,omitempty"` // MD5|SHA|SHA256|SHA512
	V3AuthPass  string `json:"v3_auth_pass,omitempty"`
	V3PrivProto string `json:"v3_priv_proto,omitempty"` // DES|AES|AES192|AES256（空=noAuthNoPriv/authNoPriv 按 AuthPass 有无）
	V3PrivPass  string `json:"v3_priv_pass,omitempty"`
	// 系统信息
	SysName     string `json:"sys_name,omitempty"`
	SysLocation string `json:"sys_location,omitempty"`
	SysContact  string `json:"sys_contact,omitempty"`
}

// 参数字符集闸：命令拼接防注入——只许安全字符，含空格/引号/分号一律拒绝。
var (
	reCommunity = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,64}$`)
	reUser      = regexp.MustCompile(`^[A-Za-z0-9_.\-]{1,32}$`)
	rePass      = regexp.MustCompile(`^[A-Za-z0-9_.\-!@#%+=]{8,64}$`)
	reSysInfo   = regexp.MustCompile(`^[A-Za-z0-9_.\-@ ]{0,64}$`)
)

// Validate 参数校验（plan/execute 共用；错误信息不含参数值）。
func (p Params) Validate() error {
	switch p.Version {
	case "v2c":
		if !reCommunity.MatchString(p.Community) {
			return errors.New("community 须为 1-64 位字母/数字/._-")
		}
	case "v3":
		if !reUser.MatchString(p.V3User) {
			return errors.New("v3 用户名须为 1-32 位字母/数字/._-")
		}
		if p.V3AuthPass != "" {
			if !rePass.MatchString(p.V3AuthPass) {
				return errors.New("v3 认证密码须为 8-64 位安全字符（字母/数字/._-!@#%+=）")
			}
			switch strings.ToUpper(p.V3AuthProto) {
			case "MD5", "SHA", "SHA256", "SHA512":
			default:
				return errors.New("v3 认证协议须为 MD5/SHA/SHA256/SHA512")
			}
		}
		if p.V3PrivPass != "" {
			if p.V3AuthPass == "" {
				return errors.New("v3 加密须同时设置认证（authPriv）")
			}
			if !rePass.MatchString(p.V3PrivPass) {
				return errors.New("v3 加密密码须为 8-64 位安全字符（字母/数字/._-!@#%+=）")
			}
			switch strings.ToUpper(p.V3PrivProto) {
			case "DES", "AES", "AES192", "AES256":
			default:
				return errors.New("v3 加密协议须为 DES/AES/AES192/AES256")
			}
		}
	default:
		return errors.New("version 须为 v2c 或 v3")
	}
	for _, s := range []string{p.SysName, p.SysLocation, p.SysContact} {
		if !reSysInfo.MatchString(s) {
			return errors.New("系统名称/位置/联系人只许字母/数字/空格/._-@，最长 64")
		}
	}
	return nil
}

// Plan 一次启用的命令计划（预览全文 + 哈希绑定）。
type Plan struct {
	Brand     string   `json:"brand"`
	BrandName string   `json:"brand_name"`
	Verified  bool     `json:"verified"` // false=待生产校准（无真机验证）
	Commands  []string `json:"commands"`
	Hash      string   `json:"hash"`
}

// BuildPlan 按品牌档案+参数生成命令计划（纯函数，不连接设备）。
func BuildPlan(brand string, p Params) (*Plan, error) {
	prof, ok := ProfileOf(brand)
	if !ok {
		return nil, fmt.Errorf("未知品牌 %q", brand)
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	cmds := prof.EnableCommands(p)
	h := sha256.Sum256([]byte(brand + "\n" + strings.Join(cmds, "\n")))
	return &Plan{
		Brand: prof.Key, BrandName: prof.NameCN, Verified: prof.Verified,
		Commands: cmds, Hash: hex.EncodeToString(h[:]),
	}, nil
}

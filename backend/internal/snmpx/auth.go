// auth.go —— 凭据→SNMP 会话参数注入（6.1.2）：v2c community + v3 USM 参数组。
// 凭据明文只驻内存（本结构体与 gosnmp 安全参数），禁日志、禁错误串、禁出参（13.2 红线）。
package snmpx

import (
	"fmt"

	"github.com/gosnmp/gosnmp"
)

// Auth 会话凭据（构造自凭据档案解密值；String()/GoString 未重载——禁 fmt %+v 打印本结构）。
type Auth struct {
	Version   string // v2c|v3
	Community string // v2c
	// v3 USM
	Username       string
	SecurityLevel  string // noAuthNoPriv|authNoPriv|authPriv
	AuthProtocol   string // MD5|SHA|SHA-224|SHA-256|SHA-384|SHA-512
	AuthPassphrase string
	PrivProtocol   string // DES|AES-128|AES-192|AES-256
	PrivPassphrase string
	Context        string
}

// NewV2C v2c 认证（community 只进内存）。
func NewV2C(community string) *Auth {
	return &Auth{Version: "v2c", Community: community}
}

// NewV3 v3 认证（参数组来自档案 + 逐型号登记修正两级取值，6.1.2.2）。
func NewV3(username, securityLevel, authProtocol, authPass, privProtocol, privPass, context string) *Auth {
	return &Auth{Version: "v3", Username: username, SecurityLevel: securityLevel,
		AuthProtocol: authProtocol, AuthPassphrase: authPass,
		PrivProtocol: privProtocol, PrivPassphrase: privPass, Context: context}
}

// WithModelCorrection 逐型号登记修正（6.1.2.2：同一套 v3 参数跨厂商跨型号不通用是常态）。
// 登记行（v3_verifications.tested_params）中的协议/级别键位覆盖档案基准值——只覆盖非空键。
func (a *Auth) WithModelCorrection(corrections map[string]string) *Auth {
	if a == nil || a.Version != "v3" || len(corrections) == 0 {
		return a
	}
	ca := *a
	if v, ok := corrections["security_level"]; ok && v != "" {
		ca.SecurityLevel = v
	}
	if v, ok := corrections["auth_protocol"]; ok && v != "" {
		ca.AuthProtocol = v
	}
	if v, ok := corrections["priv_protocol"]; ok && v != "" {
		ca.PrivProtocol = v
	}
	if v, ok := corrections["username"]; ok && v != "" {
		ca.Username = v
	}
	if v, ok := corrections["context"]; ok {
		ca.Context = v
	}
	return &ca
}

// apply 注入 gosnmp 会话（安全参数只进内存结构）。
func (a *Auth) apply(g *gosnmp.GoSNMP) error {
	if a == nil {
		return nil
	}
	switch a.Version {
	case "v2c":
		g.Version = gosnmp.Version2c
		g.Community = a.Community
		return nil
	case "v3":
		g.Version = gosnmp.Version3
		g.SecurityModel = gosnmp.UserSecurityModel
		g.ContextName = a.Context
		sp := &gosnmp.UsmSecurityParameters{
			UserName: a.Username,
		}
		switch a.SecurityLevel {
		case "noAuthNoPriv":
			g.MsgFlags = gosnmp.NoAuthNoPriv
		case "authNoPriv":
			g.MsgFlags = gosnmp.AuthNoPriv
		case "authPriv":
			g.MsgFlags = gosnmp.AuthPriv
		default:
			return fmt.Errorf("v3 安全级别非法（noAuthNoPriv|authNoPriv|authPriv）")
		}
		if g.MsgFlags&gosnmp.AuthPriv != 0 || g.MsgFlags == gosnmp.AuthNoPriv {
			ap, err := authProto(a.AuthProtocol)
			if err != nil {
				return err
			}
			sp.AuthenticationProtocol = ap
			sp.AuthenticationPassphrase = a.AuthPassphrase
		}
		if g.MsgFlags == gosnmp.AuthPriv {
			pp, err := privProto(a.PrivProtocol)
			if err != nil {
				return err
			}
			sp.PrivacyProtocol = pp
			sp.PrivacyPassphrase = a.PrivPassphrase
		}
		g.SecurityParameters = sp
		return nil
	default:
		return fmt.Errorf("SNMP 版本只许 v2c|v3（v1 一期不生成，禁静默降级）")
	}
}

func authProto(s string) (gosnmp.SnmpV3AuthProtocol, error) {
	switch s {
	case "MD5":
		return gosnmp.MD5, nil
	case "SHA":
		return gosnmp.SHA, nil
	case "SHA-224":
		return gosnmp.SHA224, nil
	case "SHA-256":
		return gosnmp.SHA256, nil
	case "SHA-384":
		return gosnmp.SHA384, nil
	case "SHA-512":
		return gosnmp.SHA512, nil
	case "":
		return 0, fmt.Errorf("v3 authNoPriv/authPriv 级别必须登记认证协议（6.1.2.2）")
	default:
		return 0, fmt.Errorf("v3 认证协议不支持: %s（登记口径见 v3_verifications）", s)
	}
}

func privProto(s string) (gosnmp.SnmpV3PrivProtocol, error) {
	switch s {
	case "DES":
		return gosnmp.DES, nil
	case "AES-128":
		return gosnmp.AES, nil
	case "AES-192":
		// gosnmp AES192=Blumenthal 密钥扩展；AES192C=Reeder 标准扩展——各家实现不一致正是逐型号
		// 实测登记（v3_verifications.tested_params）存在的理由；登记行记实测可用变体，生成层照登记出参。
		return gosnmp.AES192, nil
	case "AES-256":
		return gosnmp.AES256, nil
	case "":
		return 0, fmt.Errorf("authPriv 级别必须登记加密协议（6.1.2.2）")
	default:
		return 0, fmt.Errorf("v3 加密协议不支持: %s（登记口径见 v3_verifications）", s)
	}
}

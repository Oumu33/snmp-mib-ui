// categraf.go —— Categraf 采集配置生成（6.4.1 原生采集类；conf/input.snmp/snmp.toml）：
// 结构照老平台 F24 口径参照（[[instances]] agents/interval/timeout/version/community/labels +
// [[instances.field]] / [[instances.table]]，实现重写）；labels 按 6.3.2 契约落 device_id/module/collector_instance。
// categraf 本体不在组件注册表（config_generation_targets 定版）：载体=external_generation_target（0006 差异上报口径）。
// push 模式 remote write 在 categraf 本体 [[writers]] 段——本插件产物只含插件配置；
// 本体写入指向由同批第二产物承载（categraf_write_dest.go：按 writer_url 关联渲染
// 本体 config.toml 新版本，向导改造包 2026-12-05；无关联时维持部署模板现状）。
package configgen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
)

func (s *Service) assembleCategraf(plans []*DevicePlan) (string, json.RawMessage, error) {
	dataMode := "pull"
	if len(plans) > 0 && plans[0].Device.DataMode == model.DataModePush {
		dataMode = "push"
	}
	var b strings.Builder
	b.WriteString("# mibui-fusion 平台生成 categraf SNMP 插件配置（原生采集类，6.4.1；结构参照老平台 F24 口径、实现重写）\n")
	b.WriteString(fmt.Sprintf("# 引擎基准版本: %s（生成目标，不在注册表）| data_mode: %s\n",
		model.BaselineCategrafVersion, dataMode))
	b.WriteString("# 凭据引用记法 cred://<id>（定版点 7）：真实值仅 WP-04 通道层注入；credential_bearing=true → 落盘 0600\n")
	if dataMode == "push" {
		b.WriteString("# push 模式注记：categraf remote write 在本体 config.toml 的 [[writers]] 段——由同批第二产物按\n")
		b.WriteString("# 写入指向关联（categraf/writer_url）渲染（见生成结果 writer_dest）；本产物只含 input.snmp 插件配置。\n")
	}
	for _, dp := range plans {
		dev := dp.Device
		groups := map[int][]*ModulePlan{}
		for _, mp := range dp.Modules {
			if mp.IntervalSec <= 0 {
				continue
			}
			groups[mp.IntervalSec] = append(groups[mp.IntervalSec], mp)
		}
		ints := make([]int, 0, len(groups))
		for iv := range groups {
			ints = append(ints, iv)
		}
		sort.Ints(ints)
		for _, iv := range ints {
			mods := groups[iv]
			sort.Slice(mods, func(i, j int) bool { return mods[i].Name < mods[j].Name })
			b.WriteString(fmt.Sprintf("# 设备 %s（%s）周期 %ds 模块 %s\n", dev.Name, dev.MgmtIP, iv, moduleNames(mods)))
			b.WriteString("[[instances]]\n")
			b.WriteString(fmt.Sprintf("interval = \"%ds\"\n", iv)) // F24 口径：字符串形式（老平台生成物同款）
			b.WriteString(fmt.Sprintf("agents = [%q]\n", fmt.Sprintf("%s:%d", dev.MgmtIP, dev.Port)))
			b.WriteString("timeout = \"5s\"\n")
			auth := dp.Auth
			if auth == nil {
				return "", nil, &ValidationError{Code: "auth_missing", Message: fmt.Sprintf("设备 %d 无凭据计划", dev.ID)}
			}
			switch auth.Version {
			case "v2c":
				b.WriteString("version = 2\n")
				b.WriteString(fmt.Sprintf("community = %q\n", auth.CommunityRef))
			case "v3":
				// v3 参数面按 categraf v0.5.19 模块源复核后产出（禁编造解除）：键名=inputs/snmp/snmp.go
				// ClientConfig toml 标签（sec_level/sec_name/auth_protocol/auth_password/priv_protocol/
				// priv_password/context_name；EngineID toml:"-" 不可配）；枚举消费语义=inputs/snmp/wrapper.go
				// （值大小写不敏感、非法值 init 判败），平台枚举映射同 telegraf 分支先例。
				// 口令只落 cred:// 槽位引用（定版点 7），明文禁入产物。
				b.WriteString("version = 3\n")
				b.WriteString(fmt.Sprintf("sec_name = %q\n", auth.Username))
				// sec_level 直接透传（平台枚举与 wrapper.go:101-105 接受值同字面；""=noAuthNoPriv 缺省）。
				b.WriteString(fmt.Sprintf("sec_level = %q\n", auth.SecurityLevel))
				if auth.Context != "" {
					b.WriteString(fmt.Sprintf("context_name = %q\n", auth.Context))
				}
				if auth.SecurityLevel == "authNoPriv" || auth.SecurityLevel == "authPriv" {
					b.WriteString(fmt.Sprintf("auth_protocol = %q\n", categrafAuthProto(auth.AuthProtocol)))
					b.WriteString(fmt.Sprintf("auth_password = %q\n", auth.AuthPassRef))
				}
				if auth.SecurityLevel == "authPriv" {
					b.WriteString(fmt.Sprintf("priv_protocol = %q\n", categrafPrivProto(auth.PrivProtocol)))
					b.WriteString(fmt.Sprintf("priv_password = %q\n", auth.PrivPassRef))
				}
				if auth.V3Status == model.V3StatusPending {
					b.WriteString("  # [待验证标红] 无 v3 实测登记：本认证组合禁默认下发（6.1.2.2）\n")
				}
			}
			b.WriteString("labels = { ")
			b.WriteString(fmt.Sprintf("device_id=%q, module=%q, collector_instance=%q", fmt.Sprintf("%d", dev.ID), moduleNames(mods), fmt.Sprintf("%d", *dev.CollectorInstanceID)))
			b.WriteString(" }\n")
			for _, mp := range mods {
				for _, sc := range mp.Def.Scalars {
					if scalarSelected(mp, sc) {
						b.WriteString("[[instances.field]]\n")
						b.WriteString("name = " + tomlStr(sc.Name) + "\n")
						b.WriteString("oid = " + tomlStr(sc.OID+".0") + "\n")
					}
				}
				for _, t := range mp.Def.Tables {
					cols := tableSelectedCols(mp, t)
					if len(cols) == 0 {
						continue
					}
					b.WriteString("[[instances.table]]\n")
					b.WriteString("name = " + tomlStr(t.Name) + "\n")
					b.WriteString("oid = " + tomlStr(t.OID) + "\n")
					for _, c := range cols {
						if c.IsLookup {
							continue
						}
						b.WriteString("[[instances.table.field]]\n")
						b.WriteString("name = " + tomlStr(c.Name) + "\n")
						b.WriteString("oid = " + tomlStr(c.OID) + "\n")
					}
				}
			}
			b.WriteString("\n")
		}
	}
	return b.String(), nil, nil
}

func tomlStr(s string) string {
	return "\"" + strings.ReplaceAll(s, "\"", "'") + "\""
}

// categraf 记法映射（平台枚举→categraf v0.5.19 wrapper.go 消费值；消费大小写不敏感，
// 映射只为平台带连字符枚举落到 wrapper 接受值；未知值原样透传不代编）。
func categrafAuthProto(s string) string {
	switch s {
	case "SHA-224":
		return "SHA224"
	case "SHA-256":
		return "SHA256"
	case "SHA-384":
		return "SHA384"
	case "SHA-512":
		return "SHA512"
	}
	return s
}

func categrafPrivProto(s string) string {
	switch s {
	case "AES-128":
		return "AES" // gosnmp.AES=AES-128（wrapper.go:136-137）
	case "AES-192":
		return "AES192"
	case "AES-256":
		return "AES256"
	}
	return s
}

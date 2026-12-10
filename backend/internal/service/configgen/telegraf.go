// telegraf.go —— Telegraf 采集配置生成（6.4.1 原生采集类）：按实例 data_mode 出两型——
// push（remote write 直写 VM）/ pull（自身 prometheus_client 端点被 vmagent 抓取）。
// 结构照老平台 F23 口径参照（[[inputs.snmp]] agents/version/community + field/table 子块，实现重写）；
// v3 走 sec_name/sec_level/auth_protocol/auth_password/priv_protocol/priv_password（telegraf 文档记法）；
// push 来源标签未定型（DESIGN §9）：[inputs.snmp.tags] 子表按 telegraf 通用 per-plugin tags 机制推定并显式标待核，
// 对应 remote write 边显未知（A3-2）。
package configgen

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
)

// assembleTelegraf 整文件组装（每设备每周期一个 [[inputs.snmp]] 块——凭据按设备档案引用）。
// pull 模式 prometheus_client 监听口按载体组件分派：telegraf→:9273（注册表注记+真机实测一致）、
// telegraf-gnmi→:9274（真机实测钉值，内部台账 R-5——注册表端口位
// 标待核实不作为生成依据；同机双件分口避免 bind 冲突）；空载体（单测直调）缺省 :9273。
// 产物 [agent] 段固定 snmp_translator="gosmi"（生产门 P0 一行闭合，netsnmp 通道在 net-snmp 5.9.4
// 表列解析全判败）；只影响本引擎产物，vmagent/snmp_exporter/categraf 等目标不涉。
func (s *Service) assembleTelegraf(plans []*DevicePlan, target *model.ConfigTarget) (string, json.RawMessage, error) {
	dataMode := "pull"
	if len(plans) > 0 && plans[0].Device.DataMode == model.DataModePush {
		dataMode = "push"
	}
	listenPort := 9273
	if target != nil && target.InstanceID != nil {
		if inst, err := s.DB.GetInstanceByID(*target.InstanceID); err == nil && inst != nil && inst.ComponentKey == "telegraf-gnmi" {
			listenPort = 9274
		}
	}
	var b strings.Builder
	b.WriteString("# mibui-fusion 平台生成 telegraf 采集配置（原生采集类，6.4.1；结构参照老平台 F23 口径、实现重写）\n")
	b.WriteString(fmt.Sprintf("# 引擎基准版本: %s | data_mode: %s（变更走配置版本管理，禁运行时无痕切换——6.3.1）\n",
		model.BaselineTelegrafVersion, dataMode))
	b.WriteString("# 凭据引用记法 cred://<id>（定版点 7）：真实值仅 WP-04 通道层注入；credential_bearing=true → 落盘 0600\n")
	if dataMode == "push" {
		b.WriteString("# [待核注记] push 来源标签未定型（DESIGN §9）：[inputs.snmp.tags] 子表按 telegraf 通用 per-plugin tags 机制推定，\n")
		b.WriteString("# 部署前须按部署版本官方样例复核；契约定版前对应 remote write 边显未知（A3-2）。\n")
	}
	// [agent] 段固定 snmp_translator="gosmi"（生产门 P0，只许此行不许扩展 agent 选项）：
	// telegraf 1.40.2 agent 层缺省注入 netsnmp 翻译通道，其表列解析第二跳以 `::<列OID>` 空模块
	// 前缀调 snmptranslate，net-snmp 5.9.4 一律 Unknown Object Identifier → 全部 [[inputs.snmp.table]]
	// 初始化判败（真机实证 内部台账 F1-F3；插件侧 DefaultClientConfig 的 gosmi
	// 被 agent 层覆盖且 translator 字段 toml:"-" 不可经插件段设置）；gosmi 一行闭合（if_mib 零补文本出数）。
	b.WriteString("# snmp_translator 固定 gosmi（生产门 P0）：netsnmp 翻译通道表列解析在 net-snmp 5.9.4 全判败（真机实证 F1-F3），本行禁删\n")
	b.WriteString("[agent]\n")
	b.WriteString("  snmp_translator = \"gosmi\"\n")
	for _, dp := range plans {
		dev := dp.Device
		groups := map[int][]*ModulePlan{}
		for _, mp := range dp.Modules {
			if mp.IntervalSec <= 0 {
				continue // asset 不进轮询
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
			b.WriteString("[[inputs.snmp]]\n")
			b.WriteString(fmt.Sprintf("  agents = [\"udp://%s:%d\"]\n", dev.MgmtIP, dev.Port))
			b.WriteString(fmt.Sprintf("  interval = \"%ds\"\n", iv))
			b.WriteString("  timeout = \"5s\"\n")
			b.WriteString("  retries = 1\n")
			auth := dp.Auth
			if auth == nil {
				return "", nil, &ValidationError{Code: "auth_missing", Message: fmt.Sprintf("设备 %d 无凭据计划", dev.ID)}
			}
			switch auth.Version {
			case "v2c":
				b.WriteString("  version = 2\n")
				b.WriteString(fmt.Sprintf("  community = %q\n", auth.CommunityRef))
			case "v3":
				b.WriteString("  version = 3\n")
				b.WriteString("  sec_name = " + goStr(auth.Username) + "\n")
				b.WriteString("  sec_level = " + goStr(mapSecLevel(auth.SecurityLevel)) + "\n")
				if auth.SecurityLevel == "authNoPriv" || auth.SecurityLevel == "authPriv" {
					b.WriteString("  auth_protocol = " + goStr(telegrafAuthProto(auth.AuthProtocol)) + "\n")
					b.WriteString(fmt.Sprintf("  auth_password = %q\n", auth.AuthPassRef))
				}
				if auth.SecurityLevel == "authPriv" {
					b.WriteString("  priv_protocol = " + goStr(telegrafPrivProto(auth.PrivProtocol)) + "\n")
					b.WriteString(fmt.Sprintf("  priv_password = %q\n", auth.PrivPassRef))
				}
				if auth.V3Status == model.V3StatusPending {
					b.WriteString("  # [待验证标红] 无 v3 实测登记：本认证组合禁默认下发（6.1.2.2）\n")
				}
			}
			// 6.3.2 标签契约与 push/pull 无关（2026-12-04 全矩阵实测修复）：pull 形态
			// 由 vmagent 通用抓取 telegraf 端点，job 级 relabel 无法按设备分标签——
			// device_id/module/collector_instance 必须由 telegraf 本体在输入侧打，
			// 否则入库验证与终判步三永远归因不到（实测 device 14 数据在流、标签缺失）。
			b.WriteString("  [inputs.snmp.tags]\n")
			b.WriteString(fmt.Sprintf("    device_id = %q\n", fmt.Sprintf("%d", dev.ID)))
			b.WriteString(fmt.Sprintf("    module = %q\n", moduleNames(mods)))
			b.WriteString(fmt.Sprintf("    collector_instance = %q\n", fmt.Sprintf("%d", *dev.CollectorInstanceID)))
			for _, mp := range mods {
				for _, sc := range mp.Def.Scalars {
					if scalarSelected(mp, sc) {
						b.WriteString("  [[inputs.snmp.field]]\n")
						b.WriteString("    name = " + goStr(sc.Name) + "\n")
						b.WriteString("    oid = " + goStr(sc.OID+".0") + "\n")
						b.WriteString("    # " + sc.Help + "\n")
					}
				}
				for _, t := range mp.Def.Tables {
					cols := tableSelectedCols(mp, t)
					if len(cols) == 0 {
						continue
					}
					b.WriteString("  [[inputs.snmp.table]]\n")
					b.WriteString("    name = " + goStr(t.Name) + "\n")
					b.WriteString("    oid = " + goStr(t.OID) + "\n")
					for _, c := range cols {
						if c.IsLookup {
							continue
						}
						b.WriteString("    [[inputs.snmp.table.field]]\n")
						b.WriteString("      name = " + goStr(c.Name) + "\n")
						b.WriteString("      oid = " + goStr(c.OID) + "\n")
						if c.IsLookup || c.Type == "OctetString" {
							b.WriteString("      is_tag = true\n")
						}
					}
				}
			}
			b.WriteString("\n")
		}
	}
	// ZV392 包件三：inputs.gnmi 段（设备 gNMI 订阅档案 devices.gnmi_* 三列；telegraf-gnmi
	// 载体分派，配订阅设备撞错载体在装配层拦截——禁静默丢弃，正式生成链无草稿路）。
	// 段序=SNMP 轮询段之后、输出段之前；无订阅设备=零新增文本（既有产物字节不变）。
	if gerr := s.hookGnmiIntoTelegraf(plans, target, &b); gerr != nil {
		return "", nil, gerr
	}

	// 写入指向（向导改造包 2026-12-05 定版口径）：outputs 段的写入目的地由
	// 「确认关联」步的 telegraf/output_url 关联渲染——显式关联优先于端点覆盖
	// 与占位字面；改选关联后重新生成、产物随之变（预览可见）。
	writeDestURL := s.telegrafWriteDestURL(target)
	if dataMode == "pull" {
		b.WriteString(fmt.Sprintf("# pull 模式输出端点（被 vmagent 抓取；监听端口按载体组件分派——telegraf :9273 / telegraf-gnmi :9274（真机实测口径），部署前按实际部署回填）\n"))
		b.WriteString("[[outputs.prometheus_client]]\n")
		b.WriteString(fmt.Sprintf("  listen = \":%d\"\n", listenPort))
		if writeDestURL != "" {
			b.WriteString(fmt.Sprintf("# 写入指向（确认关联步 output_url 关联）：数据经 vmagent 抓取后写入 %s\n", writeDestURL))
		} else {
			b.WriteString("# 写入指向：未选写入目的地关联（output_url）——数据由 vmagent 抓取后的写入面未定，请在确认关联步选定\n")
		}
	} else {
		b.WriteString("# push 模式输出（remote write 直写 VM；url 由确认关联步的写入指向关联渲染）\n")
		b.WriteString("# [待核注记] data_format=prometheusremotewrite 与 outputs.http 组合按部署版本实测复核（A3-4 写入失败计数以实测原文为准）\n")
		b.WriteString("[[outputs.http]]\n")
		if writeDestURL != "" {
			// 写入指向关联（显式接线优先，与 telegrafPushCredID 同口径）。
			b.WriteString(fmt.Sprintf("  url = \"%s\"\n", writeDestURL))
			b.WriteString("# url=写入指向关联（telegraf/output_url，确认关联步所选）——改选后重新生成即落新地址\n")
		} else if vmOverride := s.telegrafPushVMOverride(target); vmOverride != "" {
			// 端点指向覆盖（endpoints 线）：VM 指向覆盖值落 url——改指后重新生成即落新地址。
			b.WriteString(fmt.Sprintf("  url = \"http://%s/api/v1/write\"\n", vmOverride))
			b.WriteString("# 端点指向覆盖生效：url=VM 指向覆盖值（repo.OverrideForInstance 唯一入口，无覆盖时保持占位字面）\n")
		} else {
			b.WriteString("  url = \"http://victoria-metrics:8428/api/v1/write\"\n")
			b.WriteString("# 未选写入指向关联（output_url）且无端点覆盖——url 为占位字面，下发前须在确认关联步选定写入目的地\n")
		}
		// ：目标端带凭据时补 Basic 凭据引用（cred:// 记法，明文由部署
		// 通道层落盘瞬间回填；无凭据可解析时不加行、产物逐字节不变）。
		if credID, ok := s.telegrafPushCredID(target); ok {
			b.WriteString(fmt.Sprintf("  username = \"cred://%d#user\"\n", credID))
			b.WriteString(fmt.Sprintf("  password = \"cred://%d#pass\"\n", credID))
		}
		b.WriteString("  data_format = \"prometheusremotewrite\"\n")
	}
	return b.String(), nil, nil
}

// telegrafWriteDestURL 写入指向关联解析（向导改造包）：载体实例主机上的
// telegraf/output_url 关联 rendered_url（确认关联步所选的 VM 写入入口）。
// 无关联/无渲染值返回空串（调用方回退端点覆盖/占位并如实注记）。
func (s *Service) telegrafWriteDestURL(target *model.ConfigTarget) string {
	if target == nil || target.InstanceID == nil {
		return ""
	}
	inst, err := s.DB.GetInstanceByID(*target.InstanceID)
	if err != nil || inst == nil {
		return ""
	}
	links, err := s.DB.ListLinksForField(inst.HostID, "telegraf", "output_url")
	if err != nil {
		return ""
	}
	for _, l := range links {
		if l.RenderedURL != "" {
			return l.RenderedURL
		}
	}
	return ""
}

// telegrafPushVMOverride push 模式 VM 指向覆盖解析（endpoints 线）：
// 载体实例同主机的 victoria-metrics 实例的指向覆盖（repo.OverrideForInstance 唯一入口）；
// 无 VM 实例在位或无覆盖返回空串（url 维持现口径占位字面——默认字节不变的保证）。
// 键解析走组件注册表映射（ListInstancesOfHost 只回 component_id 不回 key）。
func (s *Service) telegrafPushVMOverride(target *model.ConfigTarget) string {
	if target == nil || target.InstanceID == nil {
		return ""
	}
	inst, err := s.DB.GetInstanceByID(*target.InstanceID)
	if err != nil || inst == nil {
		return ""
	}
	insts, err := s.DB.ListInstancesOfHost(inst.HostID)
	if err != nil {
		return ""
	}
	keyByID := map[int64]string{}
	if comps, _, cerr := s.DB.ListComponents("", nil, 1, 500); cerr == nil {
		for _, c := range comps {
			keyByID[c.ID] = c.Key
		}
	}
	for i := range insts {
		if keyByID[insts[i].ComponentID] != "victoria-metrics" {
			continue
		}
		p, oerr := s.DB.OverrideForInstance(inst.HostID, insts[i].ID, "victoria-metrics")
		if oerr != nil {
			return ""
		}
		if p != nil {
			return p.Endpoint
		}
	}
	return ""
}

func moduleNames(mods []*ModulePlan) string {
	ns := make([]string, 0, len(mods))
	for _, m := range mods {
		ns = append(ns, m.Name)
	}
	sort.Strings(ns)
	return strings.Join(ns, ",")
}

func goStr(s string) string {
	if s == "" {
		return "\"\""
	}
	return "\"" + strings.ReplaceAll(s, "\"", "'") + "\""
}

func mapSecLevel(s string) string {
	switch s {
	case "noAuthNoPriv":
		return "noAuthNoPriv"
	case "authNoPriv":
		return "authNoPriv"
	case "authPriv":
		return "authPriv"
	}
	return s
}

// telegraf 记法（平台枚举→telegraf inputs.snmp 记法；部署版本实测复核注记已在产物头）。
func telegrafAuthProto(s string) string {
	switch s {
	case "SHA-256":
		return "SHA256"
	case "SHA-224":
		return "SHA224"
	case "SHA-384":
		return "SHA384"
	case "SHA-512":
		return "SHA512"
	}
	return s
}
func telegrafPrivProto(s string) string {
	switch s {
	case "AES-128":
		return "AES"
	case "AES-192":
		return "AES192"
	case "AES-256":
		return "AES256"
	}
	return s
}

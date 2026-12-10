// telegraf_gnmi.go —— telegraf 引擎 inputs.gnmi 装配（ZV392 包件三，正式生成器结构）：
// 设备 gNMI 订阅档案（devices.gnmi_* 三列，0030 迁移）→ DevicePlan.Gnmi（repo.ParseDeviceGnmi，
// 写闸同函数复跑）→ assembleTelegraf 按载体分派产出 [[inputs.gnmi]] 段（正式生成链：装配→
// 回读校验→diff→落版本，与 SNMP 段同一链路，无草稿路）。stage58 草稿路已实证走不通，不重走。
//
// 载体口径：gNMI 订阅须落 telegraf-gnmi 载体（注册表角色=gNMI 流式遥测采集，独立部署单元）；
// 配了订阅的设备撞上非 gnmi 载体=ValidationError 拦截（禁静默丢弃——静默丢正是缺陷登记 13
// 缺口 1 的形态）。telegraf-gnmi 载体允许纯 SNMP 计划（既有行为，telegraf_carrier_test 钉住）。
//
// 记法（telegraf 官方 inputs.gnmi 文档记法；订阅元素定版见 repo/gnmi.go）：
//
//	[[inputs.gnmi]]
//	  addresses = ["<host>:<port>"]      # 无端口补官方缺省 9339（repo.NormalizeGnmiAddress）
//	  encoding  = "proto"                # 设备档案 gnmi_encoding；空=缺省 proto
//	  redial    = "10s"                  # 断线重拨（与向导模板同值，平台定版）
//	  [inputs.gnmi.tags]                 # push 模式才出（与 [inputs.snmp.tags] 同机制同口径）
//	    device_id = "1"
//	  [[inputs.gnmi.subscription]]
//	    name = "<订阅名>"
//	    path = "<gNMI path>"
//	    subscription_mode = "sample|on_change|target_defined"
//	    sample_interval = "<Ns>"          # 仅 sample 模式
//
// 认证位：设备档案无 gNMI 凭据列（一期不做 gNMI 凭据档案），产物不写 username/password，
// 注释显形「无认证需求靶机留空即可；有认证需求先登记档案」。禁编造空凭据冒充已配。
package configgen

import (
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// gnmiCarrierKey 载体 target→载体 key（优先 target.ComponentKey——telegrafCarrierTarget 落库
// 时随行；缺省回实例表查，与 listenPort 分派同源判定；空载体缺省 telegraf——单测直调/金样
// 路径字节稳定口径不变）。
func (s *Service) gnmiCarrierKey(target *model.ConfigTarget) string {
	if target == nil {
		return "telegraf"
	}
	if target.ComponentKey == "telegraf-gnmi" {
		return "telegraf-gnmi"
	}
	if target.InstanceID == nil {
		return "telegraf"
	}
	inst, err := s.DB.GetInstanceByID(*target.InstanceID)
	if err != nil || inst == nil {
		return "telegraf"
	}
	if inst.ComponentKey == "telegraf-gnmi" {
		return "telegraf-gnmi"
	}
	return "telegraf"
}

// assembleGnmiBlocks inputs.gnmi 段装配（每设备一块；订阅按档案序、设备按 ID 序——确定性输出）。
// 返回（段文本, 配订阅设备数）。carrier != telegraf-gnmi 且存在配订阅设备 → ValidationError
// （gNMI 订阅禁静默丢弃；载体错误须在生成闸显形）。
func (s *Service) assembleGnmiBlocks(plans []*DevicePlan, carrier string) (string, int, error) {
	withGnmi := []*DevicePlan{}
	for _, dp := range plans {
		if dp.Gnmi != nil {
			withGnmi = append(withGnmi, dp)
		}
	}
	if len(withGnmi) == 0 {
		return "", 0, nil
	}
	if carrier != "telegraf-gnmi" {
		devs := make([]string, 0, len(withGnmi))
		for _, dp := range withGnmi {
			devs = append(devs, fmt.Sprintf("%s(#%d)", dp.Device.Name, dp.Device.ID))
		}
		sort.Strings(devs)
		return "", 0, &ValidationError{Code: "gnmi_carrier_mismatch", Message: fmt.Sprintf(
			"设备 %s 配置了 gNMI 订阅但目标载体非 telegraf-gnmi——gNMI 订阅须落 telegraf-gnmi 载体（注册表角色=gNMI 流式遥测采集；禁静默丢弃，选错载体请改目标实例或清设备 gNMI 档案）",
			strings.Join(devs, "、"))}
	}
	sort.Slice(withGnmi, func(i, j int) bool { return withGnmi[i].Device.ID < withGnmi[j].Device.ID })
	var b strings.Builder
	for _, dp := range withGnmi {
		dev := dp.Device
		prof := dp.Gnmi
		b.WriteString(fmt.Sprintf("# 设备 %s（%s）gNMI 流式遥测订阅 %d 条（telegraf-gnmi 载体；地址凭据外全按设备档案 gnmi_* 档案生成）\n",
			dev.Name, dev.MgmtIP, len(prof.Subscriptions)))
		b.WriteString("[[inputs.gnmi]]\n")
		b.WriteString(fmt.Sprintf("  addresses = [%s]\n", goStr(repo.NormalizeGnmiAddress(prof.Address))))
		if prof.Encoding != "" {
			b.WriteString(fmt.Sprintf("  encoding = %s\n", goStr(prof.Encoding)))
		} else {
			b.WriteString("  # encoding 未登记：telegraf 缺省 proto（要改先在设备档案登记 gnmi_encoding）\n")
		}
		b.WriteString("  redial = \"10s\"\n")
		b.WriteString("  # gNMI 认证未配置（设备档案无 gNMI 凭据列）：无认证靶机留空即可；有认证需求先登记档案再重新生成——平台不代填\n")
		if len(plans) > 0 && plans[0].Device.DataMode == model.DataModePush {
			b.WriteString("  [inputs.gnmi.tags]\n")
			b.WriteString(fmt.Sprintf("    device_id = %q\n", fmt.Sprintf("%d", dev.ID)))
		}
		for _, sub := range prof.Subscriptions {
			b.WriteString("  [[inputs.gnmi.subscription]]\n")
			b.WriteString(fmt.Sprintf("    name = %s\n", goStr(sub.Name)))
			b.WriteString(fmt.Sprintf("    path = %s\n", goStr(sub.Path)))
			b.WriteString(fmt.Sprintf("    subscription_mode = %s\n", goStr(sub.SubscriptionMode)))
			if sub.SubscriptionMode == "sample" {
				b.WriteString(fmt.Sprintf("    sample_interval = \"%ds\"\n", sub.SampleIntervalSec))
			}
		}
		b.WriteString("\n")
	}
	return b.String(), len(withGnmi), nil
}

// hookGnmiIntoTelegraf inputs.gnmi 段挂进 assembleTelegraf 产物（SNMP 段后、输出段前；
// 挂载失败=生成失败同层）。无订阅设备=零写入（既有产物字节不变）。
func (s *Service) hookGnmiIntoTelegraf(plans []*DevicePlan, target *model.ConfigTarget, b *strings.Builder) error {
	carrier := s.gnmiCarrierKey(target)
	block, n, err := s.assembleGnmiBlocks(plans, carrier)
	if err != nil {
		return err
	}
	if n > 0 {
		b.WriteString(block)
	}
	return nil
}

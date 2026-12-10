// categraf_guard.go —— categraf 生成链三闸（ 生成链修复；2026-11-28 config target 75 /
// 版本 174 留痕口径：给 rhelhost 主机上的 categraf 实例生成配置时错投了 host-a 实例的 authored
// 配置，rhelhost 采集身份被写成 host-a，单机 VM 数据污染 4h23m）：
//
//	修 1 设备分配闸（deriveCategrafAnchor）：engine=categraf 生成时设备集必须锚定目标实例
//	     所属主机——全体设备共享唯一采集归属实例（锚实例），且每台设备 host_id == 锚实例所属
//	     主机。跨实例混装、跨主机设备集一律 ValidationError 拒绝（422 族），禁借用其他实例的
//	     设备集；基底（diff/base_version_id）同样按锚过滤（latestVersionForAnchor）——其他
//	     实例的 authored 基底不许进本实例生成链。
//	修 2 装配校验闸（ValidateAuthoredCategrafMainConfig）：authored 配置装配进产物前须过语法
//	     与结构校验（TOML 可解析 + [global].hostname + [[writers]].url 必填段齐全）；不过=
//	     明确报错并拒绝落版，禁静默生成坏配置。
//	修 3 身份自洽闸（ValidateCategrafProductIdentity / CheckCategrafMainConfigIdentity）：
//	     生成产物身份字段必须指向目标实例自身；装配后对产物文本自检——出现其他实例的主机名/
//	     身份字样即判失败拒绝落版（装配时点 + 存储硬闸双保险，与 ValidateArtifactParse 同款
//	     双保险口径）。
package configgen

import (
	"fmt"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"mibui-fusion/backend/internal/model"
)

// CategrafAnchor categraf 生成锚：设备集所属的采集归属实例（目标实例）及其所属主机。
// external_generation_target 载体按 file_path 全局共享（0006 定版口径不动），锚随生成请求
// 走、落 artifact.anchor_instance_id 留痕——基底过滤与身份自检据此判定「本实例自己的」。
type CategrafAnchor struct {
	InstanceID   int64  // 锚实例（目标实例）ID——产物 collector_instance 标签的唯一合法值
	InstanceName string // 平台实例名（如 categraf@rhelhost）
	HostID       int64  // 锚实例所属主机 ID——设备集 host_id 的唯一合法值
	HostName     string
	HostIP       string
}

// deriveCategrafAnchor 修 1 设备分配闸：从设备计划推导生成锚并硬拦跨实例/跨主机混装。
// 规则：全体设备必须共享唯一采集归属实例（锚实例=目标实例），且每台设备 host_id 必须
// 等于锚实例所属主机——即设备集只能取「目标实例所属主机已纳管的设备」。锚实例不存在
// （悬空引用）同样拒绝，不静默。
func (s *Service) deriveCategrafAnchor(plans []*DevicePlan) (*CategrafAnchor, error) {
	var anchorInstID int64
	seen := map[int64]bool{}
	for _, dp := range plans {
		if dp.Device == nil {
			return nil, &ValidationError{Code: "device_host_mismatch", Message: "设备计划缺设备档案（内部不一致，禁生成）"}
		}
		if dp.Device.CollectorInstanceID == nil {
			// planForDevice 已拦 collector_missing，此处防御性兜底（直装 plans 的路径同样过闸）
			return nil, &ValidationError{Code: "collector_missing", Message: fmt.Sprintf(
				"设备 %d 未设置采集归属（collector_instance_id）——不生成悬空配置（6.3.3）", dp.Device.ID)}
		}
		id := *dp.Device.CollectorInstanceID
		seen[id] = true
		if len(seen) > 1 {
			return nil, &ValidationError{Code: "collector_instance_mixed", Message: "设备集跨采集归属实例混装：categraf 生成必须锚定单一目标实例——设备集只许取该实例所属主机已纳管的设备，禁借用其他实例的设备集（ 修 1）", Details: detailIDs(seen)}
		}
		anchorInstID = id
	}
	inst, err := s.DB.GetInstanceByID(anchorInstID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, &ValidationError{Code: "invalid_reference", Message: fmt.Sprintf(
			"锚实例 %d 不存在（采集归属悬空引用）——禁生成（ 修 1：设备集必须锚定真实目标实例）", anchorInstID)}
	}
	//  已部署闸：categraf 配置的下放目的地=锚实例所属主机（dispatch 归属解析同锚）——
	// 锚实例 undeployed 即该主机没有采集栈，配置无处可落，禁生成。
	if inst.Status == model.InstanceUndeployed {
		return nil, &ValidationError{Code: "instance_not_deployed", Message: fmt.Sprintf(
			"锚实例 %d（%s @ 主机 %d）尚未部署（status=undeployed）——categraf 配置只能下放到已部署采集栈的主机，请先完成部署后再生成", anchorInstID, inst.ComponentKey, inst.HostID)}
	}
	for _, dp := range plans {
		if dp.Device.HostID == nil || *dp.Device.HostID != inst.HostID {
			have := "未绑定主机"
			if dp.Device.HostID != nil {
				have = fmt.Sprintf("主机 %d", *dp.Device.HostID)
			}
			return nil, &ValidationError{Code: "device_host_mismatch", Message: fmt.Sprintf(
				"设备 %d 不在目标实例所属主机上（实得 %s，目标实例主机=%d）——categraf 设备集只许取该实例所属主机已纳管的设备，禁跨主机借用（ 修 1）",
				dp.Device.ID, have, inst.HostID), Details: []string{dp.Device.Name}}
		}
	}
	host, err := s.DB.GetHost(inst.HostID)
	if err != nil {
		return nil, err
	}
	if host == nil {
		return nil, &ValidationError{Code: "invalid_reference", Message: fmt.Sprintf(
			"锚实例 %d 所属主机 %d 不存在——禁生成（ 修 1：身份锚必须真实）", anchorInstID, inst.HostID)}
	}
	return &CategrafAnchor{InstanceID: inst.ID, InstanceName: inst.Name, HostID: host.ID, HostName: host.Name, HostIP: host.MgmtIP}, nil
}

// detailIDs 锚混装报错明细（实例 id 升序，读侧可直接回显）。
func detailIDs(seen map[int64]bool) []string {
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, fmt.Sprintf("%d", id))
	}
	// map 遍历序不定：单实例混装报错只有两个 id，插入序即首次序可读；保持稳定升序便于对账
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[i] > out[j] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

// ValidateCategrafProductIdentity 修 3 身份自洽闸（snmp.toml 插件产物，engine=categraf）：
// ① collector_instance 标签全部等于锚实例（实例标识指向目标实例自身）；
// ② agents 地址全部落在计划设备集内（设备分配自洽——产物里不出现计划外设备）；
// ③ 产物文本无他机主机名/他实例名（词元精确匹配，避免子串误伤）。
// 任一不过 → ValidationError{code=identity_selfcheck_failed}，装配后与存储硬闸两道执行。
func (s *Service) ValidateCategrafProductIdentity(content string, anchor *CategrafAnchor, plans []*DevicePlan) error {
	if anchor == nil {
		return nil // 无锚（非生成链直装）不判定——生成链恒有锚（deriveCategrafAnchor 先行）
	}
	var doc map[string]any
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return &ValidationError{Code: "identity_selfcheck_failed", Message: "产物身份自检失败：TOML 不可回读", Details: []string{err.Error()}}
	}
	insts, _ := doc["instances"].([]any)
	foreign := s.foreignIdentityStrings(anchor)
	var hits []string
	devIPs := map[string]bool{}
	for _, dp := range plans {
		if dp.Device != nil {
			devIPs[dp.Device.MgmtIP] = true
		}
	}
	for i, it := range insts {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		// ① 实例标识自洽：labels.collector_instance 必须等于锚实例
		if labels, ok := m["labels"].(map[string]any); ok {
			if ci, ok := labels["collector_instance"].(string); ok && ci != fmt.Sprintf("%d", anchor.InstanceID) {
				hits = append(hits, fmt.Sprintf("第 %d 个 [[instances]] 的 collector_instance=%s ≠ 锚实例 %d（实例标识不指向目标实例自身）",
					i+1, ci, anchor.InstanceID))
			}
		}
		// ② 设备分配自洽：agents 必须落在计划设备集内
		if agents, ok := m["agents"].([]any); ok {
			for _, a := range agents {
				as, ok := a.(string)
				if !ok {
					continue
				}
				ip := as
				if k := strings.LastIndex(as, ":"); k > 0 {
					ip = as[:k]
				}
				if !devIPs[ip] {
					hits = append(hits, fmt.Sprintf("第 %d 个 [[instances]] agents=%s 不在本次设备计划内（产物出现计划外设备——设备分配自洽失败）",
						i+1, as))
				}
			}
		}
	}
	// ③ 产物文本自检：他机主机名/他实例名禁入（含注释行——任务口径：产物文本不许出现）
	hits = append(hits, scanForeignIdentity(content, foreign)...)
	if len(hits) > 0 {
		return &ValidationError{Code: "identity_selfcheck_failed", Message: fmt.Sprintf(
			"产物身份自检失败：%d 处身份不自洽——生成产物身份字段必须全部指向目标实例自身，出现即判失败拒绝落版（ 修 3）", len(hits)), Details: hits}
	}
	return nil
}

// foreignIdentityStrings 他机身份字样集（词元扫描用）：除锚实例及其主机外的全部平台主机名
// 与实例名。产物里合法出现的设备地址（agents）不在其列——设备 IP 允许与他机管理 IP 重合
// （跨主机 SNMP 采集为合法形态），故本集只收名字面，不做地址面误伤。
func (s *Service) foreignIdentityStrings(anchor *CategrafAnchor) []string {
	out := []string{}
	if hosts, _, err := s.DB.ListHosts("", 1, 10000); err == nil {
		for _, h := range hosts {
			if h.ID == anchor.HostID || h.Name == "" {
				continue
			}
			out = append(out, h.Name)
		}
	}
	if insts, err := s.DB.ListInstances(); err == nil {
		for _, in := range insts {
			if in.ID == anchor.InstanceID || in.Name == "" {
				continue
			}
			out = append(out, in.Name)
		}
	}
	return out
}

// scanForeignIdentity 词元级身份扫描：按身份字符集切词后精确匹配（\b 正则会被 IP 点分与
// 连字符名误伤——「0.1.5」内嵌「1.5」即假阳性，故不走正则）。注释行同样在扫描范围
// （任务口径：产物文本里不许出现其他实例的主机名/身份字样）。
func scanForeignIdentity(content string, foreign []string) []string {
	if len(foreign) == 0 {
		return nil
	}
	fset := map[string]bool{}
	for _, f := range foreign {
		fset[f] = true
	}
	const identChars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_.-@"
	var hits []string
	seen := map[string]bool{}
	start := -1
	for i := 0; i <= len(content); i++ {
		isIdent := i < len(content) && strings.IndexByte(identChars, content[i]) >= 0
		if isIdent && start < 0 {
			start = i
		} else if !isIdent && start >= 0 {
			tok := content[start:i]
			if fset[tok] && !seen[tok] {
				seen[tok] = true
				hits = append(hits, fmt.Sprintf("产物文本出现他机身份字样 %q", tok))
			}
			start = -1
		}
	}
	return hits
}

// ValidateAuthoredCategrafMainConfig 修 2 装配校验闸（config.toml 主配置形态，authored 配置
// 装配进产物前执行）：语法与结构双校验——TOML 必须可解析；必填段必须齐全：[global] 段且
// hostname 非空、[[writers]] 列表非空且 url 非空。不过=ValidationError{code=authored_config_invalid}
// 明确报因，调用方必须拒绝落版（禁静默生成坏配置）。
func ValidateAuthoredCategrafMainConfig(content string) *ValidationError {
	var doc map[string]any
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return &ValidationError{Code: "authored_config_invalid", Message: "authored 配置装配校验失败：TOML 不可解析——拒绝落版（禁静默生成坏配置， 修 2）", Details: []string{err.Error()}}
	}
	g, ok := doc["global"].(map[string]any)
	if !ok {
		return &ValidationError{Code: "authored_config_invalid", Message: "authored 配置装配校验失败：缺 [global] 必填段——拒绝落版（ 修 2）"}
	}
	host, _ := g["hostname"].(string)
	if strings.TrimSpace(host) == "" {
		return &ValidationError{Code: "authored_config_invalid", Message: "authored 配置装配校验失败：[global] hostname 缺失或为空——拒绝落版（ 修 2）"}
	}
	writers, ok := doc["writers"].([]any)
	if !ok || len(writers) == 0 {
		return &ValidationError{Code: "authored_config_invalid", Message: "authored 配置装配校验失败：缺 [[writers]] 必填段——拒绝落版（ 修 2）"}
	}
	for i, w := range writers {
		m, ok := w.(map[string]any)
		if !ok {
			return &ValidationError{Code: "authored_config_invalid", Message: fmt.Sprintf(
				"authored 配置装配校验失败：[[writers]] 第 %d 项不是映射——拒绝落版（ 修 2）", i+1)}
		}
		if u, _ := m["url"].(string); strings.TrimSpace(u) == "" {
			return writerURLErr(i + 1)
		}
	}
	return nil
}

func writerURLErr(n int) *ValidationError {
	return &ValidationError{Code: "authored_config_invalid", Message: fmt.Sprintf(
		"authored 配置装配校验失败：[[writers]] 第 %d 项缺 url——拒绝落版（ 修 2）", n)}
}

// CheckCategrafMainConfigIdentity config.toml 身份自洽（修 3 在向导钉定链的落点）：agent
// hostname 与上报地址（[[writers]] url）必须全部指向目标实例自身主机（名字或管理 IP）；
// 且产物文本不得出现其他平台主机名/实例名。不过 → ValidationError{code=identity_selfcheck_failed}。
// 上报地址口径=单机 VM 拓扑（平台模板同款 http://<自身主机>:8428）；跨主机远端 VM 场景
// 归端点指向（endpoints）登记面扩展，本闸一期按自身主机判定。
func CheckCategrafMainConfigIdentity(content string, own *model.Host, foreign []string) *ValidationError {
	var doc map[string]any
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return &ValidationError{Code: "identity_selfcheck_failed", Message: "config.toml 身份自检失败：TOML 不可解析", Details: []string{err.Error()}}
	}
	ownAddrs := map[string]bool{own.Name: true}
	if own.MgmtIP != "" {
		ownAddrs[own.MgmtIP] = true
	}
	var hits []string
	g, _ := doc["global"].(map[string]any)
	hostname, _ := g["hostname"].(string)
	if !ownAddrs[hostname] {
		hits = append(hits, fmt.Sprintf("agent hostname=%q 不指向目标实例自身主机（自身=%s/%s）", hostname, own.Name, own.MgmtIP))
	}
	if writers, ok := doc["writers"].([]any); ok {
		for i, w := range writers {
			m, ok := w.(map[string]any)
			if !ok {
				continue
			}
			u, _ := m["url"].(string)
			addr := writerURLHost(u)
			if !ownAddrs[addr] {
				hits = append(hits, fmt.Sprintf("[[writers]] 第 %d 项上报地址 %q 不指向目标实例自身主机（自身=%s/%s）",
					i+1, u, own.Name, own.MgmtIP))
			}
		}
	}
	hits = append(hits, scanForeignIdentity(content, foreign)...)
	if len(hits) > 0 {
		return &ValidationError{Code: "identity_selfcheck_failed", Message: fmt.Sprintf(
			"config.toml 身份自检失败：%d 处身份不自洽——agent hostname/上报地址必须全部指向目标实例自身，出现即判失败（ 修 3）", len(hits)), Details: hits}
	}
	return nil
}

// writerURLHost 提取 URL 主机位（http://<addr>:<port>/… → <addr>；解析不了返回原文）。
func writerURLHost(u string) string {
	u = strings.TrimSpace(u)
	k := strings.Index(u, "://")
	if k >= 0 {
		u = u[k+3:]
	}
	if k := strings.IndexByte(u, '/'); k >= 0 {
		u = u[:k]
	}
	if k := strings.LastIndexByte(u, ':'); k > 0 {
		u = u[:k]
	}
	return u
}

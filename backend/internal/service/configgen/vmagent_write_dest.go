// vmagent_write_dest.go —— REWORK-ASSOC.md 口径二：写入指向真进配置版本（硬规矩②）。
//
// 事实源＝已在 linkSpecs 登记的 vmagent/remote_write 字段（component_links 表，
// Compose=flag）——本文件只读消费该字段已落的关联行，不新增字段、不新增写入口径；
// 「确认关联」步选写入目的地走既有 applyComponentLinks（component_links.go，未改）。
// 产物：独立的第二个 config_target（同一 vmagent 实例，file_path="remote-write.flags"，
// 与抓取配置 prometheus.yml 是两个目标、互不覆盖）；下发时与抓取配置分别下发（两次独立
// 下发动作，非数据库同一行订单——见 REWORK 回执"同一订单"范围说明）。
//
// 未选写入目的地（没有任何 remote_write 关联）：content 仍落版本（只含说明注释，不含
// 任何 -remoteWrite.url= 行），Missing=true 显式带出，调用方（API 出参/前端）必须呈现
// 该态，不许静默当缺省处理掉。
package configgen

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// vmagentWriteDestLineRe 自检：产物每个非注释非空行必须是 -remoteWrite.url=<非空值>，
// 防止本文件自己的拼装逻辑出 bug 而裸入库一份认不出的内容（与本项目"产物回读解析失败
// 即拒绝入库"纪律一致，即便内容是本文件自产自销）。
var vmagentWriteDestLineRe = regexp.MustCompile(`^-remoteWrite\.url=\S+$`)

func validateVMAgentWriteDestContent(content string) error {
	for _, ln := range strings.Split(content, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if !vmagentWriteDestLineRe.MatchString(t) {
			return &ValidationError{Code: "write_dest_malformed", Message: fmt.Sprintf("写入指向旗标产物自检未过（非预期行，拒绝入库）: %q", t)}
		}
	}
	return nil
}

// MintWriteDest 写入指向独立 mint（派单④，2026-12-05）：与抓取配置生成解耦——
// 无设备、无组件 job 的 vmagent（如新装待改指的 agent）在 Generate 里被零 job
// 闸拦下、旗标版本永远 mint 不出（改指实证缺口）。本入口只按实例现行
// remote_write 关联 mint 旗标版本：实例存在/组件匹配/已部署三闸由
// generateVMAgentWriteDest 内的 instanceTarget 同口径把守；内容幂等（同内容
// 回既有版本、Created=false）。改指流程＝apply 关联 → mint → dispatch 旗标版。
func (s *Service) MintWriteDest(vmagentInstanceID int64, actor repo.AuditActor) (*WriteDestResult, error) {
	return s.generateVMAgentWriteDest(vmagentInstanceID, actor, false)
}

// generateVMAgentWriteDest 生成/落版（dryRun=true 时只预览、不落库，与 Generate() 的
// req.DryRun 口径一致）。vmagentInstanceID 为本次抓取配置生成所用的同一台 vmagent 实例
// （target.InstanceID）——两个产物钉同一实例，承接主机不会错配。
func (s *Service) generateVMAgentWriteDest(vmagentInstanceID int64, actor repo.AuditActor, dryRun bool) (*WriteDestResult, error) {
	target, err := s.instanceTarget(vmagentInstanceID, "vmagent", "remote-write.flags", "flags",
		"vmagent 实例不匹配（写入指向旗标产物挂载异常，不应发生——与抓取配置同实例）")
	if err != nil {
		return nil, err
	}
	inst, err := s.DB.GetInstanceByID(vmagentInstanceID)
	if err != nil {
		return nil, err
	}
	if inst == nil {
		return nil, &ValidationError{Code: "instance_missing", Message: fmt.Sprintf("vmagent 实例 %d 不存在（写入指向生成期二次校验）", vmagentInstanceID)}
	}
	links, err := s.DB.ListLinksForField(inst.HostID, "vmagent", "remote_write")
	if err != nil {
		return nil, err
	}
	urls := make([]string, 0, len(links))
	for _, l := range links {
		if l.RenderedURL != "" {
			urls = append(urls, l.RenderedURL)
		}
	}
	sort.Strings(urls)

	var b strings.Builder
	b.WriteString("# mibui-fusion 平台生成：vmagent 写入指向（REWORK-ASSOC.md 口径二）\n")
	if len(urls) == 0 {
		b.WriteString("# 未选写入目的地——这台 vmagent 当前不会把数据推送到任何 VM（显式留空，不是遗漏）\n")
	} else {
		b.WriteString("# 写入目的地选自「确认关联」步（vmagent/remote_write 关联，可多选）\n")
		for _, u := range urls {
			b.WriteString("-remoteWrite.url=" + u + "\n")
		}
	}
	content := strings.TrimRight(b.String(), "\n") + "\n"
	if err := validateVMAgentWriteDestContent(content); err != nil {
		return nil, err
	}

	res := &WriteDestResult{Target: target, Content: content, URLs: urls, Missing: len(urls) == 0}
	if dryRun {
		return res, nil
	}
	base := s.latestVersionForAnchor(target, model.GenEngineTemplateFlags, nil)
	// 落版引擎必须用平台既有旗标引擎 template_flags（专线收回修复，2026-12-04）：
	// 版本引擎经 validation_result 解析（dispatch.VersionEngine：顶层 engine →
	// artifact.engine），自创引擎名会让下发链的回读解析/试加载/终判全部落到缺省
	// snmp_yml 分支、旗标版本根本下发不出去。validation_result 按 buildArtifact
	// 同款形状组装（顶层 engine + artifact.engine 双写），产物身份另以
	// artifact.kind=vmagent_remote_write 标记区分。
	artifact, _ := json.Marshal(map[string]any{
		"engine": model.GenEngineTemplateFlags,
		"checks": []map[string]string{
			{"code": "write_dest_selfcheck", "result": "pass", "note": "每行须为 -remoteWrite.url=<值> 或注释，自检通过才入库"},
		},
		"artifact": map[string]any{
			"engine":            model.GenEngineTemplateFlags,
			"kind":              "vmagent_remote_write",
			"remote_write_urls": urls,
			"missing":           len(urls) == 0,
		},
	})
	vid, created, err := s.DB.CreateGeneratedVersion(target.ID, content, model.GenEngineTemplateFlags, versionIDOf(base), artifact, nil, actor)
	if err != nil {
		return nil, err
	}
	vers, err := s.DB.ListConfigVersionsOfTarget(target.ID)
	if err != nil {
		return nil, err
	}
	for i := range vers {
		if vers[i].ID == vid {
			res.Version = &vers[i]
			break
		}
	}
	res.Created = created
	return res, nil
}

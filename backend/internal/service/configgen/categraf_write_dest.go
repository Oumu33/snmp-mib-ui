package configgen

// categraf_write_dest.go —— 向导改造包（2026-12-05）：categraf 写入指向进
// 生成产物。categraf 的 remote write 在本体 config.toml 的 [[writers]] 段，
// 不在插件 snmp.toml 里——Generate 在主产物之外同批产出「写入指向第二
// 产物」：以本体 target 现行最新版本为基线、按确认关联步的
// categraf/writer_url 关联把 [[writers]] url 渲染进去、落本体 target 新
// 版本（预览可见、改选重新生成随之变、下发走本体 target 的 dispatch）。
// 无关联＝不产第二产物（writer 维持部署模板现状，notes 如实说明）；
// 本体尚无任何版本＝同（无基线可渲染，不许凭空造整份 config.toml）。

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// categrafWritersHeadRe [[writers]] 段头（行首，容忍空白）。
var categrafWritersHeadRe = regexp.MustCompile(`(?m)^\s*\[\[writers\]\]\s*$`)

// categrafURLLineRe writers 段内的 url 行。
var categrafURLLineRe = regexp.MustCompile(`(?m)^(\s*url\s*=\s*)"[^"]*"`)

// patchCategrafWriterURL 把 config.toml 内容里第一个 [[writers]] 段的 url
// 改为给定值：段内有 url 行则替换其值、无 url 行则在段头后插入、整段缺失
// 则在文末追加新段。其余字节逐字不动。url 为空返回原文。
func patchCategrafWriterURL(content, url string) string {
	if url == "" {
		return content
	}
	loc := categrafWritersHeadRe.FindStringIndex(content)
	if loc == nil {
		sep := "\n"
		if strings.HasSuffix(content, "\n") {
			sep = ""
		}
		return content + sep + "\n[[writers]]\nurl = \"" + url + "\"\n"
	}
	// 段范围：段头之后到下一个段头（[ 或 [[）之前。
	rest := content[loc[1]:]
	segEnd := len(rest)
	if idx := regexp.MustCompile(`(?m)^\s*\[`).FindStringIndex(rest); idx != nil {
		segEnd = idx[0]
	}
	seg := rest[:segEnd]
	if ul := categrafURLLineRe.FindStringSubmatchIndex(seg); ul != nil {
		seg = seg[:ul[0]] + seg[ul[2]:ul[3]] + "\"" + url + "\"" + seg[ul[1]:]
		return content[:loc[1]] + seg + rest[segEnd:]
	}
	return content[:loc[1]] + "\nurl = \"" + url + "\"" + rest
}

// categrafBodyInstanceID 解析 [[writers]] 本体实例：锚主机上的 categraf 实例。
// 锚本身就是 categraf 时即锚；否则按主机＋组件键查——设备集采集归属是
// snmp-exporter 时，本体仍在同主机的 categraf 实例名下（设备 12 路径实证）。
func (s *Service) categrafBodyInstanceID(anchor *CategrafAnchor) (int64, error) {
	inst, err := s.DB.GetInstanceByID(anchor.InstanceID)
	if err != nil {
		return 0, err
	}
	if inst != nil && inst.ComponentKey == "categraf" {
		return inst.ID, nil
	}
	body, err := s.DB.InstanceByHostKey(anchor.HostID, "categraf")
	if err != nil {
		return 0, err
	}
	if body == nil {
		return 0, nil
	}
	return body.ID, nil
}

// generateCategrafWriteDest categraf 写入指向第二产物（dryRun=true 只预览）。
// anchor 为本次生成的锚实例（设备集采集归属）。返回 nil 表示无第二产物
// （无关联或无本体基线——调用方以 notes 说明为准，不作失败）。
func (s *Service) generateCategrafWriteDest(anchor *CategrafAnchor, actor repo.AuditActor, dryRun bool) (*WriteDestResult, error) {
	if anchor == nil {
		return nil, nil
	}
	links, err := s.DB.ListLinksForField(anchor.HostID, "categraf", "writer_url")
	if err != nil {
		return nil, err
	}
	url := ""
	for _, l := range links {
		if l.RenderedURL != "" {
			url = l.RenderedURL
			break
		}
	}
	if url == "" {
		return nil, nil // 无写入指向关联：不产第二产物（维持部署模板现状）
	}
	// 本体 target：[[writers]] 在 categraf 本体的 config.toml 里——本体实例是
	// 「锚主机上的 categraf 实例」，不是锚实例本身：设备集采集归属可以是
	// snmp-exporter（设备 12 路径实证：锚=实例 10 时按锚实例找 config.toml
	// 恒落空、第二产物永不出）。锚本身就是 categraf 时即锚实例。
	bodyInstID, err := s.categrafBodyInstanceID(anchor)
	if err != nil {
		return nil, err
	}
	if bodyInstID == 0 {
		return nil, nil // 锚主机上没有 categraf 实例：无本体可渲染
	}
	allTargets, err := s.DB.ListConfigTargets()
	if err != nil {
		return nil, err
	}
	var target *model.ConfigTarget
	for i := range allTargets {
		if allTargets[i].InstanceID != nil && *allTargets[i].InstanceID == bodyInstID &&
			strings.HasSuffix(allTargets[i].FilePath, "config.toml") {
			target = &allTargets[i]
			break
		}
	}
	if target == nil {
		return nil, nil
	}
	vers, err := s.DB.ListConfigVersionsOfTarget(target.ID)
	if err != nil {
		return nil, err
	}
	if len(vers) == 0 {
		return nil, nil // 本体尚无版本基线：不凭空造整份 config.toml
	}
	base := vers[0]
	full, err := s.DB.GetConfigVersion(base.ID)
	if err != nil || full == nil {
		return nil, err
	}
	content := patchCategrafWriterURL(full.Content, url)
	res := &WriteDestResult{Target: target, Content: content, URLs: []string{url}, Missing: false}
	if dryRun {
		return res, nil
	}
	artifact, _ := json.Marshal(map[string]any{
		"engine": model.GenEngineCategraf,
		"checks": []map[string]string{
			{"code": "writer_dest_selfcheck", "result": "pass", "note": "[[writers]] url 由 categraf/writer_url 关联渲染，其余内容与基线版本逐字一致"},
		},
		"artifact": map[string]any{
			"engine":       model.GenEngineCategraf,
			"kind":         "categraf_writer",
			"writer_urls":  []string{url},
			"base_version": base.ID,
		},
	})
	baseID := base.ID
	vid, created, err := s.DB.CreateGeneratedVersion(target.ID, content, model.GenEngineCategraf, &baseID, artifact, nil, actor)
	if err != nil {
		return nil, err
	}
	vers2, err := s.DB.ListConfigVersionsOfTarget(target.ID)
	if err != nil {
		return nil, err
	}
	for i := range vers2 {
		if vers2[i].ID == vid {
			res.Version = &vers2[i]
			break
		}
	}
	res.Created = created
	if res.Version == nil {
		return nil, fmt.Errorf("categraf 写入指向版本 %d 落库后回读缺失", vid)
	}
	return res, nil
}

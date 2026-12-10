// wizard_config_identity.go —— 向导钉定链装配/身份校验（ 修 2/修 3；2026-11-28 留痕：
// config target 75/版本 174 —— rhelhost 主机上的 categraf 实例被错投 host-a 实例的 authored
// 配置，采集身份错挂污染单机 VM 数据 4h23m）。
//
// 向导配置步钉定链是「authored 配置装配进产物（部署单载荷）」的落点：候选既有版本
//（authored/模板渲染）钉进部署单前必须过两道校验——
//  1. 装配校验：按版本自身引擎回读解析（禁第二套解析实现，复用 configgen.Validate
//     ArtifactParse 同一把尺）；categraf 主配置（config.toml）另加必填段结构校验
//     （[global].hostname、[[writers]].url）。
//  2. 身份自洽：categraf 主配置的 agent hostname 与上报地址（[[writers]] url）必须
//     全部指向目标实例自身主机（名字或管理 IP），产物文本不得出现其他平台主机名/实例名——
//     出现即 422 明确报因拒绝钉定（禁静默把错身份配置装进部署单）。
//
// 多主机单硬闸：categraf 主配置含主机身份字段，多主机单同内容落盘必然身份错挂（N-1 台
// 写错）——一律 422 拒绝并指明逐台部署口径（与 README「关联按单台主机进行」同源）。
//
// 拒绝口径分两级：
//   - 实例目标候选（第①段，authored for 本实例）：校验不过=422 拒绝（用户数据，用户修）；
//   - deploy_plan 共享载体候选（第②段，他机渲染残留）：不作钉定、按当前主机重新渲染落版，
//     Note 显形拒绝原因（平台生成物可安全重生成——不静默、不落坏配置）。
package api

import (
	"encoding/json"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/configgen"
)

// pinnedEngineOf 版本自身引擎（validation_result.engine；configgen 产物/模板版均落此键，
// 缺省回空由调用方回落模板引擎）。
func pinnedEngineOf(v *model.ConfigVersion) string {
	if v == nil || len(v.ValidationResult) == 0 {
		return ""
	}
	var doc struct {
		Engine string `json:"engine"`
	}
	if json.Unmarshal(v.ValidationResult, &doc) == nil {
		return doc.Engine
	}
	return ""
}

// validateWizardPinnedConfig 钉定前装配/身份校验入口（按组件分派）。
// hosts=本单全部所选主机（categraf 据此做多主机硬闸与自身主机锚）；
// ownInstanceID=候选目标实例 ID（他实例名进他机身份字样集；共享载体候选传 0）。
func (s *Server) validateWizardPinnedConfig(key string, desc wizardConfigDescriptor, ver *model.ConfigVersion, hosts []model.Host, ownInstanceID int64) *configgen.ValidationError {
	if len(hosts) == 0 {
		// 无主机锚（模板模式等）：本链不达（模板模式走 H13 专用分支），防御性放行
		return nil
	}
	if key == "categraf" {
		return s.validateWizardPinnedCategraf(ver, &hosts[0], ownInstanceID, len(hosts))
	}
	// 其余组件：版本自身引擎回读解析（引擎缺省回落模板引擎）——坏 TOML/YAML/INI 钉定时
	// 即明确报错，禁静默把不可解析配置装进部署单（ 修 2）。
	engine := pinnedEngineOf(ver)
	if engine == "" {
		engine = desc.Engine
	}
	if err := configgen.ValidateArtifactParse(engine, ver.Content); err != nil {
		// ValidateArtifactParse 恒产 *ValidationError（artifact_parse_failed），类型断言安全
		return err.(*configgen.ValidationError)
	}
	return nil
}

// validateWizardPinnedCategraf categraf 主配置（config.toml）钉定校验：
// ① 多主机单硬闸（身份字段单主机语义，同内容多主机落盘必然错挂）；② 装配结构校验
//（TOML 可解析 + 必填段齐）；③ 身份自洽（hostname/上报地址指向自身主机 + 他机身份字样扫描）。
func (s *Server) validateWizardPinnedCategraf(ver *model.ConfigVersion, own *model.Host, ownInstanceID int64, hostCount int) *configgen.ValidationError {
	if hostCount > 1 {
		return &configgen.ValidationError{Code: "identity_selfcheck_failed",
			Message: "categraf 主配置含主机身份字段（hostname/上报地址）——多主机单同内容落盘必然身份错挂（N-1 台写错），请逐台部署后再单主机生成（README「关联按单台主机进行」同源口径）"}
	}
	if err := configgen.ValidateAuthoredCategrafMainConfig(ver.Content); err != nil {
		return err
	}
	return configgen.CheckCategrafMainConfigIdentity(ver.Content, own, s.wizardForeignIdentities(own.ID, ownInstanceID))
}

// wizardForeignIdentities 他机身份字样集：除自身主机与自身实例外的全部平台主机名/实例名
//（词元级扫描用；与 configgen 生成链 foreignIdentityStrings 同口径，事实源同一 DB）。
func (s *Server) wizardForeignIdentities(ownHostID, ownInstanceID int64) []string {
	out := []string{}
	if hosts, _, err := s.DB.ListHosts("", 1, 10000); err == nil {
		for _, h := range hosts {
			if h.ID == ownHostID || h.Name == "" {
				continue
			}
			out = append(out, h.Name)
		}
	}
	if insts, err := s.DB.ListInstances(); err == nil {
		for _, in := range insts {
			if in.ID == ownInstanceID || in.Name == "" {
				continue
			}
			out = append(out, in.Name)
		}
	}
	return out
}

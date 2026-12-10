// editface.go —— 编辑/收编版本的内容面一致性闸（WP-06）：
//
//	 edited 版本的 module/auth 元数据承自 base（编辑链不重推 module 清单）——元数据与真内容的
//	 一致性由此闸保证：内容里删 module/增删 auth/换凭据引用必须显形（8.4 高危门禁的编辑链落点），
//	 禁「元数据说没变、内容偷偷变了」无声穿过高危门禁。收编（imported）版本无元数据，不适用本闸
//	（其生效走 adopt-confirm 特例，不走 dispatch 建单）。
package dispatch

import (
	"encoding/json"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/service/configgen"
)

// editedInheritMarker 编辑草稿承继元数据的落库标记（CreateEditedVersion 写入 validation_result.edited_inherit）。
const editedInheritMarker = "edited_inherit"

// editedInherited 版本是否为承继元数据的编辑草稿。
func editedInherited(v *model.ConfigVersion) bool {
	var vr struct {
		EditedInherit map[string]any `json:"edited_inherit"`
	}
	if len(v.ValidationResult) > 0 {
		_ = json.Unmarshal(v.ValidationResult, &vr)
	}
	return len(vr.EditedInherit) > 0
}

// EditedInherited 承继元数据判定（包级导出：WP-06 configedit validate 用同一判定——
// 禁第二套 edited_inherit 标记解析造成闸语义分叉）。
func EditedInherited(v *model.ConfigVersion) bool { return editedInherited(v) }

// editFaceGate 内容面 vs 承继元数据一致性（edited 版本专用；mismatch=422 拦截——禁无声结构变更）。
func editFaceGate(ctx *planCtx) error {
	if ctx.ver.Origin != model.CVOriginEdited || !editedInherited(ctx.ver) {
		return nil
	}
	// H9：向导模板版（template_* 引擎）无 module/auth 面语义，本闸不适用（同 configedit 口径）。
	if strings.HasPrefix(engineOf(ctx.ver), "template_") {
		return nil
	}
	// 采集/规则引擎（telegraf/categraf/vmalert）内容面按设计为空（ExtractContentFace
	// 口径：无 module/auth 面）——对空面照比承继元数据是类别错误、edited 草稿必然
	// 全灭（2026-12-05 v283 实锤），本闸不适用；其结构校验归回读解析与 cred 引用闸。
	if !configgen.EngineContentBearsFace(engineOf(ctx.ver)) {
		ctx.report.append(CheckResult{Code: "edit_face_consistent", Result: "pass",
			Detail: "引擎内容无 module/auth 面语义（ExtractContentFace 空面口径），面一致性闸不适用——结构校验归回读解析与 cred 引用校验"})
		return nil
	}
	face, err := configgen.ExtractContentFace(engineOf(ctx.ver), ctx.ver.Content)
	if err != nil {
		return &GateError{Code: "edit_face_unparsable", HTTP: 422,
			Message: "编辑草稿内容无法按目标语法解析——面一致性闸不可执行（结构变更必须显形；先修复语法）",
			Details: []string{err.Error()}}
	}
	metaAuths := make([]configgen.AuthFace, 0, len(ctx.artifact.Auths))
	for _, a := range ctx.artifact.Auths {
		metaAuths = append(metaAuths, configgen.AuthFace{
			Name: a.Name, Version: a.Version, SecurityLevel: a.SecurityLevel,
			CommunityRef: a.CommunityRef,
		})
	}
	metaModules := make([]string, 0, len(ctx.artifact.Modules))
	for _, m := range ctx.artifact.Modules {
		metaModules = append(metaModules, m.Name)
	}
	// wizardcfg 线增补：内容不承载凭据引用的引擎（vmagent/vmalert）auth 面比较不适用——
	// 元数据 Auths 仅为设备计划溯源，零引用内容 vs 非空元数据是结构性差异而非编辑破坏
	// （configgen.EngineContentBearsAuths 注记）；module 面照常对账。
	if !configgen.EngineContentBearsAuths(engineOf(ctx.ver)) {
		metaAuths = nil
	}
	mis := configgen.FaceMismatches(face, metaModules, metaAuths)
	if len(mis) > 0 {
		return &GateError{Code: "edit_face_mismatch", HTTP: 422,
			Message: "编辑草稿内容结构面与承继元数据不一致——module/auth 级变更必须显形（8.4 高危门禁；编辑通道禁无声删 module/改凭据引用，此类变更回生成链重生成走闸四差异清单）",
			Details: mis}
	}
	ctx.report.append(CheckResult{Code: "edit_face_consistent", Result: "pass",
		Detail: "编辑草稿内容结构面与承继元数据一致（module 集/auth 引用键逐项对上）"})
	return nil
}

// validate.go —— 版本校验端点（§4.5：POST /api/config-versions/:id/validate；DESIGN §4.5
// 「结构化 errors 行号/字段/原因」；§8 校验内容=回读解析+字段断言+高危门禁的编辑链显形位）：
//
//	① 回读解析（生成链 ValidateArtifactParse 同一把尺——禁第二套解析实现）；
//	② 编辑面一致性（承继元数据的 edited draft：真内容 module/auth 面与元数据逐项对账——
//	   dispatch editFaceGate 同一实现语义，内容删 module/换凭据引用在校验时就显形，不等到下发）；
//	③ cred:// 引用存在性（引用的凭据档案必须在库——下发闸一/通道回填失败前移显形）。
//	只读动作：不迁状态、不下发、不改内容；结果（结构化 errors + ok）以 validate 子键并入
//	validation_result（与 artifact/edited_inherit 并键——禁覆盖生成链元数据）并盖 validated_at。
package configedit

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
	"mibui-fusion/backend/internal/service/dispatch"
)

// ValidateItem 结构化校验项（§4.5 契约：行号/字段/原因）。
type ValidateItem struct {
	Code   string `json:"code"`
	Line   int    `json:"line,omitempty"`  // 可定位时的 1-based 行号（解析错误/引用扫描）
	Field  string `json:"field,omitempty"` // 字段位（module/auth/cred 引用记法）
	Reason string `json:"reason"`
}

// ValidateReport 校验报告（API 出参；validate 子键随 validation_result 落库）。
type ValidateReport struct {
	VersionID int64          `json:"version_id"`
	TargetID  int64          `json:"target_id"`
	VersionNo int64          `json:"version_no"`
	Origin    string         `json:"origin"`
	Status    string         `json:"status"`
	Engine    string         `json:"engine"`
	OK        bool           `json:"ok"`
	Errors    []ValidateItem `json:"errors"`
	CheckedAt int64          `json:"checked_at"`
	// ContentHash 校验时点内容哈希（wizardcfg 线增补：建单闸据此判「校验对象=当前内容」——
	// 校验后又改动的草稿 stale 一律重验，防绕闸；随 validate 子键落库，merge 语义不变）。
	ContentHash string `json:"content_hash"`
}

// Validate 版本校验（只读）。任何状态可校验（校验是事实陈述不是状态迁移）；
// 404=版本不存在；结果落库见 SaveValidationResult。
func (s *Service) Validate(versionID int64, actor repo.AuditActor) (*ValidateReport, error) {
	ver, err := s.db.GetConfigVersion(versionID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, errNotFound("配置版本不存在")
		}
		return nil, err
	}
	if ver == nil {
		return nil, errNotFound("配置版本不存在")
	}
	rep := &ValidateReport{VersionID: ver.ID, TargetID: ver.TargetID, VersionNo: ver.VersionNo,
		Origin: ver.Origin, Status: ver.Status, ContentHash: ver.ContentHash, Errors: []ValidateItem{}, CheckedAt: nowMs()}
	rep.Engine = dispatch.VersionEngine(ver)
	// Prometheus 本体文件的物理身份压过存储引擎（PACK3 件一活验补强）：向导模板版
	// 存的是 template_yaml，只做 YAML 语法校验会放过本体外顶层字段；凡目标文件名为
	// prometheus-server.yml，一律按 prometheus_server 结构校验。
	if ver.TargetID > 0 {
		if t, terr := s.db.GetConfigTarget(ver.TargetID); terr == nil && t != nil {
			base := t.FilePath
			if i := strings.LastIndex(base, "/"); i >= 0 {
				base = base[i+1:]
			}
			if base == "prometheus-server.yml" {
				rep.Engine = model.GenEnginePrometheusServer
			}
			// ：旗标型目标（format=flags）同理——目标格式是物理事实，
			// 一律按 template_flags 校验；缺省 snmp_yml 回退会把合法旗标行
			// 误判 artifact_parse_failed（Rocky 单机 vmstorage 收编草稿实证）。
			if t.Format == "flags" {
				rep.Engine = model.GenEngineTemplateFlags
			}
		}
	}
	// wizardcfg 线增补：无产物元数据的草稿（base 缺省建草稿/收编缺省）VersionEngine 回退 snmp_yml
	// 是已登记口径（WP-06 §6.4）；此处按目标文件名防错尺修正——文件名是配置目标的物理事实，
	// 错尺解析会把合法产物误判 artifact_parse_failed（E2E 实测踩中：prometheus.yml 草稿被按 snmp.yml 解析）。
	if rep.Engine == model.GenEngineSnmpYml && ver.TargetID > 0 {
		if t, terr := s.db.GetConfigTarget(ver.TargetID); terr == nil && t != nil {
			base := t.FilePath
			if i := strings.LastIndex(base, "/"); i >= 0 {
				base = base[i+1:]
			}
			switch base {
			case "prometheus.yml":
				rep.Engine = model.GenEngineVMAgent
			case "prometheus-server.yml":
				// Prometheus 本体配置（与 vmagent 的 prometheus.yml 严格分开）：
				// 本体顶层字段按 prometheus_server 结构校验，禁按 snmp/promscrape 错尺误判。
				rep.Engine = model.GenEnginePrometheusServer
			case "telegraf.conf", "telegraf-gnmi.conf":
				rep.Engine = model.GenEngineTelegraf
			case "rules.yml":
				rep.Engine = model.GenEngineVMAlert
			case "snmp.toml":
				rep.Engine = model.GenEngineCategraf
			case "vmauth.yml":
				// vmauth 配置是模板面 YAML（向导注册表 engine=template_yaml）：
				// 集群生成的 deploy_plan 载体目标无组件键、编辑草稿又不继承生成版
				// 元数据时，缺省回退 snmp_yml 会把合法 vmauth.yml 误判 parse 失败
				// （2026-11-25 组 5 修正版草稿实证）。
				rep.Engine = model.GenEngineTemplateYAML
			}
			// 文件名判不出时按目标所属组件定引擎（2026-11-25 target 55 实证修复：
			// backfill 把 vmagent 的配置目录 …/etc/vmagent/config 登记为 file_path，
			// 旧 exact-match 开关命不中、prometheus.yml 内容被按 snmp_yml 误判 parse
			// 失败。引擎是组件配置语言的属性，不靠路径字符串猜）。
			if rep.Engine == model.GenEngineSnmpYml {
				switch t.ComponentKey {
				case "prometheus":
					rep.Engine = model.GenEnginePrometheusServer
				case "vmagent":
					rep.Engine = model.GenEngineVMAgent
				case "telegraf":
					rep.Engine = model.GenEngineTelegraf
				case "categraf":
					rep.Engine = model.GenEngineCategraf
				case "vmalert":
					rep.Engine = model.GenEngineVMAlert
				case "vmauth":
					rep.Engine = model.GenEngineTemplateYAML
				}
			}
		}
	}

	// ① 回读解析（与下发链五项校验①同一实现）
	if err := configgen.ValidateArtifactParse(rep.Engine, ver.Content); err != nil {
		item := ValidateItem{Code: "artifact_parse_failed", Field: "content", Reason: err.Error()}
		if ve, ok := err.(*configgen.ValidationError); ok {
			for _, d := range ve.Details {
				if ln, ok := lineNoOf(d); ok {
					item.Line = ln
				}
			}
		}
		rep.Errors = append(rep.Errors, item)
	}

	// ② 编辑面一致性（仅承继元数据的 edited draft；imported/generated 不适用——
	// generated 的元数据与内容同源出生，一致性归生成链；imported 无元数据，生效走 adopt-confirm 特例）
	// H9：向导模板版（template_* 引擎）无 module/auth 面语义，面一致性不适用——
	// 其编辑链只受 ① 格式回读与 ③ cred 引用两闸约束（与 vmagent/vmalert auth 面豁免同理）。
	if ver.Origin == model.CVOriginEdited && dispatch.EditedInherited(ver) && !strings.HasPrefix(rep.Engine, "template_") && rep.Engine != model.GenEnginePrometheusServer && configgen.EngineContentBearsFace(rep.Engine) {
		face, ferr := configgen.ExtractContentFace(rep.Engine, ver.Content)
		if ferr != nil {
			rep.Errors = append(rep.Errors, ValidateItem{Code: "edit_face_unparsable", Field: "content",
				Reason: "内容无法按目标语法解析——面一致性闸不可执行（结构变更必须显形；先修复语法）: " + ferr.Error()})
		} else {
			metaModules, metaAuths := artifactFaceOf(ver)
			// wizardcfg 线增补：内容不承载凭据引用的引擎（vmagent/vmalert）auth 面比较不适用
			// （configgen.EngineContentBearsAuths 注记）；module 面照常对账。
			if !configgen.EngineContentBearsAuths(rep.Engine) {
				metaAuths = nil
			}
			for _, m := range configgen.FaceMismatches(face, metaModules, metaAuths) {
				rep.Errors = append(rep.Errors, ValidateItem{Code: "edit_face_mismatch", Field: "content",
					Reason: m})
			}
		}
	}

	// ③ cred:// 引用存在性（档案在库且 active——通道回填与收编反向映射同用此账本）
	for _, ref := range scanCredRefs(ver.Content) {
		id := configgen.CredRefCredentialID(ref.ref)
		if id == 0 {
			continue
		}
		_, err := s.db.GetCredentialFullByID(id)
		if errors.Is(err, sql.ErrNoRows) {
			rep.Errors = append(rep.Errors, ValidateItem{Code: "cred_ref_missing", Line: ref.line, Field: ref.ref,
				Reason: fmt.Sprintf("cred:// 引用的凭据档案 %d 不存在——下发通道回填与漂移对账基线都将不可得（先建凭据档案或修正引用）", id)})
		} else if err != nil {
			return nil, err
		}
	}

	rep.OK = len(rep.Errors) == 0
	raw, err := json.Marshal(rep)
	if err != nil {
		return nil, err
	}
	if err := s.db.SaveValidationResult(ver.ID, raw, rep.OK, actor); err != nil {
		return nil, err
	}
	return rep, nil
}

// artifactFaceOf 版本承继元数据的 module/auth 面（artifact 子键；与 dispatch editFaceGate 同源读取）。
func artifactFaceOf(ver *model.ConfigVersion) ([]string, []configgen.AuthFace) {
	var vr struct {
		Artifact struct {
			Modules []struct {
				Name string `json:"name"`
			} `json:"modules"`
			Auths []configgen.AuthFace `json:"auths"`
		} `json:"artifact"`
	}
	if len(ver.ValidationResult) > 0 {
		_ = json.Unmarshal(ver.ValidationResult, &vr)
	}
	mods := make([]string, 0, len(vr.Artifact.Modules))
	for _, m := range vr.Artifact.Modules {
		mods = append(mods, m.Name)
	}
	return mods, vr.Artifact.Auths
}

var credRefRe = regexp.MustCompile(`cred://\d+(#auth|#priv)?`)

type credRefHit struct {
	ref  string
	line int
}

// scanCredRefs 逐行扫描 cred:// 引用（带 1-based 行号——结构化出参定位用）。
func scanCredRefs(content string) []credRefHit {
	out := []credRefHit{}
	for i, ln := range strings.Split(content, "\n") {
		for _, m := range credRefRe.FindAllString(ln, -1) {
			out = append(out, credRefHit{ref: m, line: i + 1})
		}
	}
	return out
}

// lineNoOf 从解析错误文本提取行号（yaml/toml 错误惯用 "line N:" 形态；取不到=不可定位，如实缺省）。
func lineNoOf(msg string) (int, bool) {
	for _, seg := range strings.FieldsFunc(msg, func(r rune) bool { return r == ' ' || r == ',' || r == ':' }) {
		if strings.EqualFold(seg, "line") {
			continue
		}
		if n, err := strconv.Atoi(strings.TrimSuffix(seg, ",")); err == nil && n > 0 {
			return n, true
		}
	}
	return 0, false
}

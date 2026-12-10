// contentface.go —— 版本内容的 module/auth 面提取（WP-06 编辑/收编链）：
//
//	生成链的 module 元数据来自设备计划（engineModules），编辑草稿与收编草稿没有计划——
//	其内容里的 module/auth 结构面从这里提取，供两处消费：
//	① dispatch 闸（edited 版本承继元数据 vs 真内容一致性——内容删 module/换 auth 引用必须显形，禁无声穿过高危门禁）；
//	② configedit validate（结构化 errors 出参）。
//	只做「面」级提取（module 名集 / auth 名集+引用键），不做 OID 级重建——OID 级事实源仍是生成链
//	登记表口径（禁第二套解析实现）；OID 级删减的显形边界在编辑通道如实登记（见 内部台账）。
package configgen

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
)

// AuthFace 内容 auth 段面（名 + 引用键——凭据类变更判定依据；与 dispatch.AuthMeta 对账字段对齐）。
type AuthFace struct {
	Name          string `json:"name"`
	Version       string `json:"version,omitempty"`
	SecurityLevel string `json:"security_level,omitempty"`
	CommunityRef  string `json:"community_ref,omitempty"` // cred://N（引用态；明文永不入此结构）
}

// ContentFace 内容结构面（无该语义的引擎返回零值面——调用方按 engine 判定适用性）。
type ContentFace struct {
	Modules []string   `json:"modules,omitempty"`
	Auths   []AuthFace `json:"auths,omitempty"`
}

// ExtractContentFace 按引擎提取内容结构面（解析失败返 error——调用方决定拦截还是如实报告）。
func ExtractContentFace(engine, content string) (*ContentFace, error) {
	switch engine {
	case model.GenEngineSnmpYml:
		return extractSnmpYmlFace(content)
	case model.GenEngineVMAgent:
		return extractVMAgentFace(content)
	case model.GenEngineTelegraf, model.GenEngineCategraf:
		var doc map[string]any
		if err := toml.Unmarshal([]byte(content), &doc); err != nil {
			return nil, fmt.Errorf("TOML 解析失败: %w", err)
		}
		return &ContentFace{}, nil // 采集配置无 module/auth 面（凭据引用走 cred:// 直填段——引用态校验归回读解析）
	case model.GenEngineVMAlert:
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
			return nil, fmt.Errorf("YAML 解析失败: %w", err)
		}
		return &ContentFace{}, nil // 规则文件无 module/auth 面（绑定校验归 alertbinding 链）
	}
	return nil, fmt.Errorf("未知引擎 %s", engine)
}

// normalizeSnmpVersion snmp.yml auth version 归一化：生成器写整数 2/3，元数据记
// 枚举串 v2c/v3；手写/旧文件两种拼法都可能出现，统一成枚举串再比。
func normalizeSnmpVersion(v any) string {
	switch t := v.(type) {
	case string:
		switch t {
		case "2":
			return "v2c"
		case "3":
			return "v3"
		default:
			return t
		}
	case int:
		if t == 2 {
			return "v2c"
		}
		if t == 3 {
			return "v3"
		}
	case int64:
		if t == 2 {
			return "v2c"
		}
		if t == 3 {
			return "v3"
		}
	case float64:
		if t == 2 {
			return "v2c"
		}
		if t == 3 {
			return "v3"
		}
	}
	return ""
}

// extractSnmpYmlFace snmp.yml：modules 键集 + auths 名/版本/安全级别/community 引用。
func extractSnmpYmlFace(content string) (*ContentFace, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("YAML 解析失败: %w", err)
	}
	face := &ContentFace{}
	if mods, ok := doc["modules"].(map[string]any); ok {
		for name := range mods {
			face.Modules = append(face.Modules, name)
		}
	}
	if auths, ok := doc["auths"].(map[string]any); ok {
		for name, raw := range auths {
			af := AuthFace{Name: name}
			if am, ok := raw.(map[string]any); ok {
				// 生成器写 version: 2/3（YAML 整数），元数据记 v2c/v3（枚举串）——
				// 须归一化后再比，否则一切 snmp edited 草稿都被误拦（订单 580 跟进修
				// 实锤：v274 内容 cred_23 与元数据逐项一致仍报 edit_face_mismatch）。
				af.Version = normalizeSnmpVersion(am["version"])
				if v, ok := am["security_level"].(string); ok {
					af.SecurityLevel = v
				}
				if v, ok := am["community"].(string); ok {
					af.CommunityRef = v
				}
			}
			face.Auths = append(face.Auths, af)
		}
	}
	sort.Strings(face.Modules)
	sort.Slice(face.Auths, func(i, j int) bool { return face.Auths[i].Name < face.Auths[j].Name })
	return face, nil
}

// extractVMAgentFace vmagent 抓取配置：module 面=params.module 引用集（标签契约 6.3.2 落位）。
func extractVMAgentFace(content string) (*ContentFace, error) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return nil, fmt.Errorf("YAML 解析失败: %w", err)
	}
	face := &ContentFace{}
	sc, ok := doc["scrape_configs"].([]any)
	if !ok {
		return face, nil
	}
	seen := map[string]bool{}
	for _, item := range sc {
		job, ok := item.(map[string]any)
		if !ok {
			continue
		}
		params, ok := job["params"].(map[string]any)
		if !ok {
			continue
		}
		mod, ok := params["module"].([]any)
		if !ok {
			continue
		}
		for _, v := range mod {
			s := strings.TrimSpace(strings.Trim(fmt.Sprint(v), `[]"'"`))
			if s != "" && !seen[s] {
				seen[s] = true
				face.Modules = append(face.Modules, s)
			}
		}
	}
	sort.Strings(face.Modules)
	return face, nil
}

// CredRefCredentialID cred://N 记法 → 凭据档案 ID（引用态一致性对账用；非 cred:// 返 0）。
func CredRefCredentialID(ref string) int64 {
	if !strings.HasPrefix(ref, "cred://") {
		return 0
	}
	id, _ := strconv.ParseInt(strings.TrimPrefix(ref, "cred://"), 10, 64)
	return id
}

// EngineContentBearsAuths 该引擎的产物内容是否会承载 cred:// 凭据引用（面一致性 auth 项的适用前提）。
// vmagent 抓取配置（prometheus.yml）结构上不含凭据——SNMP 凭据在 exporter 侧 snmp.yml，
// 其产物元数据 Auths 仅为设备计划溯源（buildArtifact），不构成内容面；vmalert 规则原文同理。
// 面闸对这两类引擎跳过 auth 项（内容承载不了的凭据，逐项比较即类别错误）——module 面照常对账。
// wizardcfg 线 2026-10-31 增补：向导编辑流首踩——vmagent edited 草稿承继元数据 auth 与零引用内容
// 必然 mismatch，编辑通道被结构性堵死；validate 与 dispatch editFaceGate 两闸同用本判定。
func EngineContentBearsAuths(engine string) bool {
	switch engine {
	case model.GenEngineVMAgent, model.GenEngineVMAlert:
		return false
	}
	return true
}

// EngineContentBearsFace 该引擎的内容面是否可由 ExtractContentFace 提取并对账。
// snmp.yml（auths/modules 键集）与 vmagent（job 名编码 module 集）有真提取器；
// telegraf/categraf/vmalert 按设计返回空面（见 ExtractContentFace：采集配置无
// module/auth 面、规则文件无面，凭据引用归 validate 回读解析校验）——对空面与
// 承继元数据逐项对账是类别错误：edited 草稿必然全灭（2026-12-05 实锤：telegraf
// 草稿 v283 派发报「元数据 module if_mib 在内容中不存在」被 edit_face_mismatch
// 拦截，而其内容与 base 仅差一行注释）。validate 与 dispatch editFaceGate 两闸
// 同用本判定：不承载面的引擎整闸不适用（与 template_* 豁免同层）。
func EngineContentBearsFace(engine string) bool {
	switch engine {
	case model.GenEngineTelegraf, model.GenEngineCategraf, model.GenEngineVMAlert:
		return false
	}
	return true
}

// FaceMismatches 内容面 vs 元数据面对账（edited 版本承继元数据一致性闸；空 slice=无差异）。
// 返回差异行（可直接作 422 details 或 validate errors）。
func FaceMismatches(face *ContentFace, metaModules []string, metaAuths []AuthFace) []string {
	out := []string{}
	metaModSet := map[string]bool{}
	for _, m := range metaModules {
		metaModSet[m] = true
	}
	contentModSet := map[string]bool{}
	for _, m := range face.Modules {
		contentModSet[m] = true
	}
	for _, m := range face.Modules {
		if !metaModSet[m] {
			out = append(out, fmt.Sprintf("内容 module「%s」不在版本元数据 module 集——编辑通道不支持新增 module 结构（须回生成链重生成，闸四差异清单显形）", m))
		}
	}
	for _, m := range metaModules {
		if !contentModSet[m] {
			out = append(out, fmt.Sprintf("元数据 module「%s」在内容中不存在——module 删除必须显形（将停采清单语义；编辑通道禁无声删 module，须回生成链重生成）", m))
		}
	}
	metaAuthSet := map[string]AuthFace{}
	for _, a := range metaAuths {
		metaAuthSet[a.Name] = a
	}
	contentAuthSet := map[string]AuthFace{}
	for _, a := range face.Auths {
		contentAuthSet[a.Name] = a
	}
	for _, a := range face.Auths {
		m, ok := metaAuthSet[a.Name]
		if !ok {
			out = append(out, fmt.Sprintf("内容 auth「%s」不在版本元数据 auth 集——auth 新增必须显形（8.4① 凭据类门禁；编辑通道禁无声增 auth）", a.Name))
			continue
		}
		if m.Version != a.Version || m.SecurityLevel != a.SecurityLevel || m.CommunityRef != a.CommunityRef {
			out = append(out, fmt.Sprintf("auth「%s」引用键变化（内容 version/security_level/凭据引用与元数据不符）——凭据类变更必须显形（8.4①：全量预验+强制灰度；编辑通道禁无声改凭据引用）", a.Name))
		}
	}
	for _, a := range metaAuths {
		if _, ok := contentAuthSet[a.Name]; !ok {
			out = append(out, fmt.Sprintf("元数据 auth「%s」在内容中不存在——auth 删除必须显形（8.4 删 auth：影响面清单+二次确认；编辑通道禁无声删 auth）", a.Name))
		}
	}
	return out
}

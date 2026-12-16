// snmpyml.go —— snmp_exporter snmp.yml 生成（6.4.2，module 粒度）：
// module 结构按 exporter generator 语义——表走 walk 段、标量走 get 段、lookups 以 ifName 补标签为典型；
// auth 段按凭据档案+逐型号登记生成（禁全局 v3 模板；矩阵外组合拦截见 CheckVersionCompat）。
// 产物为「组装预览」：module 独立生成/校验/留版本，下发与回滚整文件粒度归 WP-04（6.4.2.1）。
package configgen

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// 协议记法映射：平台枚举（6.1.2.2）→ snmp_exporter v0.31.0 记法（config/config.go UnmarshalYAML 源码实测核对）。
var exporterAuthProto = map[string]string{
	"MD5": "MD5", "SHA": "SHA", "SHA-224": "SHA224", "SHA-256": "SHA256", "SHA-384": "SHA384", "SHA-512": "SHA512",
}
var exporterPrivProto = map[string]string{
	"DES": "DES", "AES-128": "AES", "AES-192": "AES192", "AES-256": "AES256",
}

// AuthMatrix v0.31.0 auth 组合支持矩阵（定版点 1；依据=该版本源码 config.go 校验枚举实测核对，文档核对级；
// 部署期 digest 锁定与换版联动复核不豁免——6.4.2.4）。
var AuthMatrix = map[string]any{
	"exporter_version":  model.BaselineExporterVersion,
	"source":            "github.com/prometheus/snmp_exporter v0.31.0 config/config.go（源码核对级）",
	"v2c":               "支持（version: 2 + community）",
	"v3_auth_protocols": []string{"MD5", "SHA", "SHA224", "SHA256", "SHA384", "SHA512"},
	"v3_priv_protocols": []string{"DES", "AES", "AES192", "AES192C", "AES256", "AES256C"},
	"notes": []string{
		"平台枚举 AES-128 对应导出器记法 AES（128 位缺省）",
		"AES192/AES256=Blumenthal 密钥扩展、AES192C/AES256C=Reeder 标准扩展——各家实现不一致，实测可用变体记 v3_verifications.tested_params",
		"安全级别三值全支持：noAuthNoPriv（须 username）/authNoPriv（+password+auth_protocol）/authPriv（+priv_password+priv_protocol）",
	},
}

// CheckVersionCompat 换版联动复核规则层（6.4.2.4：exporter 选版/换版时复核现存 module/auth 组合）。
// 本批矩阵仅登记 v0.31.0：其他版本一律「待核」拦截（不猜测新版本枚举），并提示按 6.4.2.3 重定版。
// N1 修复（，2026-11-16）：比对前双方按 repo.CanonicalVersion 归一（版本库台账入库口径，
// v 前缀剥离）——VS-5 钉版字面=component_versions 库面 canonical 形「0.31.0」（种子归一既有设计），
// 矩阵基准=官方 release tag 形「v0.31.0」，裸串比对恒失配 → snmp_yml 经 API 结构性不可生成
// （ §6.1 实锤）。归一取版本库既有 CanonicalVersion 单一口径，不另造第二套前缀规则。
func CheckVersionCompat(version string, auths []*AuthPlan) error {
	if repo.CanonicalVersion(version) == repo.CanonicalVersion(model.BaselineExporterVersion) {
		// 矩阵内：再逐档案核协议组合
		for _, a := range auths {
			if a.Version != "v3" {
				continue
			}
			if _, ok := exporterAuthProto[a.AuthProtocol]; !ok {
				return &ValidationError{Code: "auth_unsupported", Message: fmt.Sprintf("认证协议 %s 不在 %s 矩阵（6.4.2.4 换版联动复核）", a.AuthProtocol, version)}
			}
			if a.SecurityLevel == "authPriv" {
				if _, ok := exporterPrivProto[a.PrivProtocol]; !ok {
					return &ValidationError{Code: "auth_unsupported", Message: fmt.Sprintf("加密协议 %s 不在 %s 矩阵（6.4.2.4）", a.PrivProtocol, version)}
				}
			}
		}
		return nil
	}
	details := []string{fmt.Sprintf("基准版本现为 %s；版本 %s 未登记支持矩阵——按 6.4.2.3 重定版后生成", model.BaselineExporterVersion, version)}
	return &ValidationError{Code: "version_pending_matrix", Message: "exporter 版本变更触发组合复核：新版本矩阵未登记，拦截生成（6.4.2.4 不让用户背兼容性）", Details: details}
}

// assembleSnmpYml 整文件组装（module 粒度独立生成后合并；凭据引用记法；lookups 内嵌 metric 条目）。
func (s *Service) assembleSnmpYml(plans []*DevicePlan) (string, json.RawMessage, error) {
	// 换版联动复核（6.4.2.4）
	auths := []*AuthPlan{}
	for _, dp := range plans {
		if dp.Auth != nil {
			auths = append(auths, dp.Auth)
		}
	}
	if err := CheckVersionCompat(s.ExporterVersion, auths); err != nil {
		return "", nil, err
	}
	// module 合并（多设备同模块：OID 并集）
	merged := map[string]*ModulePlan{}
	for _, dp := range plans {
		for _, mp := range dp.Modules {
			if ex, ok := merged[mp.Name]; ok {
				for oid := range mp.SelectedOID {
					ex.SelectedOID[oid] = true
				}
				continue
			}
			merged[mp.Name] = &ModulePlan{Name: mp.Name, IntervalSec: mp.IntervalSec, Def: mp.Def,
				SelectedOID: copySet(mp.SelectedOID), HasSelection: mp.HasSelection}
		}
	}
	names := make([]string, 0, len(merged))
	for n := range merged {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("# mibui-fusion 平台生成 snmp.yml（组装预览，增量合并）\n")
	b.WriteString(fmt.Sprintf("# 生成引擎基准版本: %s（定版点 1）\n", s.ExporterVersion))
	b.WriteString("# 版本与哈希由 config_versions 承载（origin=generated，status=generated，content_hash=整文件 sha256）\n")
	b.WriteString("# 6.4.2.1：module 粒度生成/校验/留版本；下发与回滚整文件粒度归 WP-04\n")
	b.WriteString("# 凭据引用记法 cred://<id>（定版点 7）：真实值仅 WP-04 通道层注入；credential_bearing=true → 落盘 0600\n")
	b.WriteString("auths:\n")
	seenAuth := map[string]bool{}
	for _, dp := range plans {
		a := dp.Auth
		if a == nil || seenAuth[a.Name] {
			continue
		}
		seenAuth[a.Name] = true
		b.WriteString(fmt.Sprintf("  %s:\n", a.Name))
		switch a.Version {
		case "v2c":
			b.WriteString("    version: 2\n")
			b.WriteString(fmt.Sprintf("    community: %s\n", a.CommunityRef))
		case "v3":
			b.WriteString("    version: 3\n")
			if a.Context != "" {
				b.WriteString(fmt.Sprintf("    context_name: %q\n", a.Context))
			}
			b.WriteString("    security_level: " + a.SecurityLevel + "\n")
			b.WriteString("    username: " + a.Username + "\n")
			if a.SecurityLevel == "authNoPriv" || a.SecurityLevel == "authPriv" {
				ep, ok := exporterAuthProto[a.AuthProtocol]
				if !ok {
					return "", nil, &ValidationError{Code: "auth_unsupported", Message: fmt.Sprintf("认证协议 %s 不在 %s 矩阵", a.AuthProtocol, s.ExporterVersion)}
				}
				b.WriteString("    auth_protocol: " + ep + "\n")
				b.WriteString("    password: " + a.AuthPassRef + "\n")
			}
			if a.SecurityLevel == "authPriv" {
				pp, ok := exporterPrivProto[a.PrivProtocol]
				if !ok {
					return "", nil, &ValidationError{Code: "auth_unsupported", Message: fmt.Sprintf("加密协议 %s 不在 %s 矩阵", a.PrivProtocol, s.ExporterVersion)}
				}
				b.WriteString("    priv_protocol: " + pp + "\n")
				b.WriteString("    priv_password: " + a.PrivPassRef + "\n")
			}
			if a.V3Status == model.V3StatusPending {
				b.WriteString("    # [待验证标红] 该型号无 v3 实测登记（v3_verifications 空集/未匹配）：本 auth 组合禁默认下发（6.1.2.2）\n")
			}
			if a.CorrectedBy != "" {
				b.WriteString("    # v3 参数按逐型号登记修正: " + a.CorrectedBy + "\n")
			}
		}
	}
	b.WriteString("modules:\n")
	for _, name := range names {
		mp := merged[name]
		b.WriteString(fmt.Sprintf("  %s:\n", name))
		if mp.Def.Note != "" {
			for _, line := range wrapComment(mp.Def.Note, 96) {
				b.WriteString("    # " + line + "\n")
			}
		}
		getOids := []string{}
		for _, sc := range mp.Def.Scalars {
			if scalarSelected(mp, sc) {
				getOids = append(getOids, sc.OID)
			}
		}
		sort.Strings(getOids)
		walkRoots := []string{}
		for _, t := range mp.Def.Tables {
			if len(tableSelectedCols(mp, t)) > 0 {
				walkRoots = append(walkRoots, t.OID)
			}
		}
		sort.Strings(walkRoots)
		if len(walkRoots) > 0 {
			b.WriteString("    walk:\n")
			for _, w := range walkRoots {
				b.WriteString("      - " + w + "\n")
			}
		}
		if len(getOids) > 0 {
			b.WriteString("    get:\n")
			for _, g := range getOids {
				b.WriteString("      - " + scalarInstanceOID(g) + "\n")
			}
		}
		b.WriteString("    metrics:\n")
		// 模块级关联键收集（2026-11-26 活验修复）：关联键列（如 ifName 在 ifXTable）
		// 与同模块其他表（ifTable 的状态/错包列）同 INDEX（ifIndex）时必须跨表附着，
		// 否则 ifInErrors/ifOperStatus 等序列缺 ifName 标签——图例只能回退原始标签集、
		// 状态表无接口列（VVP 活验实证）。按 INDEX 签名分组，附到同签名各表 metric。
		indexSig := func(ixs []IndexCol) string {
			names := make([]string, 0, len(ixs))
			for _, ix := range ixs {
				names = append(names, ix.Name)
			}
			return strings.Join(names, ",")
		}
		modLookups := map[string][]lookupRef{}
		for _, t := range mp.Def.Tables {
			for _, c := range tableSelectedCols(mp, t) {
				if !c.IsLookup {
					continue
				}
				ltype := ""
				if c.Type == "OctetString" || c.Type == "DisplayString" {
					ltype = "DisplayString"
				}
				sig := indexSig(t.Indexes)
				modLookups[sig] = append(modLookups[sig], lookupRef{Label: c.Name, OID: c.OID, Type: ltype})
			}
		}
		// 表列 metric（walk 语义；indexes 按 MIB INDEX 定义逐段；lookups 内嵌——ifName 补标签为典型 6.4.2.2）
		for _, t := range mp.Def.Tables {
			cols := tableSelectedCols(mp, t)
			if len(cols) == 0 {
				continue
			}
			lookups := modLookups[indexSig(t.Indexes)]
			for _, c := range cols {
				if c.IsLookup {
					continue // 关联键列不输出数值 metric（作 lookup 用）
				}
				writeMetric(&b, c.Name, c.OID, c.Type, c.Help, t.Indexes, c.EnumValues, lookups)
			}
		}
		// 标量 metric（get 语义，无索引无 lookup）
		for _, sc := range mp.Def.Scalars {
			if scalarSelected(mp, sc) {
				writeMetric(&b, sc.Name, sc.OID, sc.Type, sc.Help, nil, sc.EnumValues, nil)
			}
		}
	}
	content := b.String()
	return content, nil, nil
}

// scalarInstanceOID 标量对象 OID → 实例 OID（补 .0 实例后缀；已带 .0 不重复补——6.2.3.1）。
// R1 修复（WP-04 T7 上报，2026-10-29）：snmp_exporter v0.31.0 按 get 段 OID 原文逐字发送
// （collector.go:149 snmp.Get(getOids)，无实例后缀拼补），对象级 GET 返回 noSuchInstance、
// snmp_scrape_pdus_returned=0——实例后缀必须由本生成层补齐，旧口径「由导出器/实测层补」作废。
// 只作用于 get 段发射；walk/metrics 段与 artifact 元数据（module hash/diff 对账键）保持对象 OID 不动。
func scalarInstanceOID(oid string) string {
	if strings.HasSuffix(oid, ".0") {
		return oid
	}
	return oid + ".0"
}

// exporterMetricType 平台字典 type（6.2.5 四值）→ snmp_exporter 记法：
// counter/gauge 直映；enum → EnumAsStateSet（状态带语义：逐状态 0/1，与「画状态带不画折线」判定口径对齐；
// v0.31.0 无 enum 类型——collector switch 实测核对）。
func exporterMetricType(t string) string {
	if t == "enum" {
		return "EnumAsStateSet"
	}
	return t
}

type lookupRef struct {
	Label string
	OID   string
	Type  string // 源列平台类型；OctetString 关联键导出侧须标 DisplayString（否则渲染 0x 十六进制——T14 实测发现即修）
}

// tableLookups 表内全部关联键列 → lookup 清单（ 泛化，2026-11-28）：if_mib 单关联键
// （ifName）行为不变；hr_storage 双标签列（hrStorageDescr + hrStorageType）同表多 lookup
// ——snmp_exporter v0.31.0 config.Lookup 切片语义合法，逐列各补一标签。
// Type=OctetString 的关联键导出侧标 DisplayString（T14 实测先例）；其余类型（如 hrStorageType
// 的 AutonomousType OID 值）不带类型限定——导出器按原值转字符串（OID 点分串标签，
// panelgen RatioFilter 消费形态）。
func tableLookups(cols []ColDef) []lookupRef {
	out := []lookupRef{}
	for _, c := range cols {
		if !c.IsLookup {
			continue
		}
		ltype := ""
		if c.Type == "OctetString" {
			ltype = "DisplayString"
		}
		out = append(out, lookupRef{Label: c.Name, OID: c.OID, Type: ltype})
	}
	return out
}

// writeMetric 单条 metric（indexes/lookups 按 MIB INDEX 定义逐段——6.3.6.5）。
func writeMetric(b *strings.Builder, name, oid, typ, help string, indexes []IndexCol, enumValues map[int]string, lookups []lookupRef) {
	b.WriteString("      - name: " + name + "\n")
	b.WriteString("        oid: " + oid + "\n")
	b.WriteString("        type: " + exporterMetricType(typ) + "\n")
	b.WriteString("        help: " + yamlStr(help+" ("+oid+")") + "\n")
	if len(enumValues) > 0 {
		keys := make([]int, 0, len(enumValues))
		for k := range enumValues {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		b.WriteString("        enum_values:\n")
		for _, k := range keys {
			b.WriteString(fmt.Sprintf("          %d: %s\n", k, enumValues[k]))
		}
	}
	if len(indexes) > 0 {
		b.WriteString("        indexes:\n")
		for _, ix := range indexes {
			b.WriteString("          - labelname: " + ix.Name + "\n")
			b.WriteString("            type: " + ix.ASN1Type + "\n")
			if ix.FixedSize > 0 {
				b.WriteString(fmt.Sprintf("            fixed_size: %d\n", ix.FixedSize))
			}
			if ix.Implied {
				b.WriteString("            implied: true\n")
			}
		}
	}
	if len(lookups) > 0 {
		// 导出器最终格式（config.Lookup 语义实测自 collector.go：labels=源索引标签名列表、labelname=结果标签名、
		// oid=关联列；source_indexes/lookup 为 generator 输入语法会被静默丢弃——T14 结构校验发现即修）。
		b.WriteString("        lookups:\n")
		for _, l := range lookups {
			b.WriteString("          - labels:\n")
			for _, ix := range indexes {
				b.WriteString("              - " + ix.Name + "\n")
			}
			b.WriteString("            labelname: " + l.Label + "\n")
			b.WriteString("            oid: " + l.OID + "\n")
			if l.Type != "" {
				b.WriteString("            type: " + l.Type + "\n")
			}
		}
	}
}

func yamlStr(s string) string {
	s = strings.ReplaceAll(s, "\"", "'")
	if s == "" {
		s = "''"
	}
	return "\"" + s + "\""
}

func wrapComment(s string, width int) []string {
	words := strings.Fields(s)
	var lines []string
	cur := ""
	for _, w := range words {
		if len(cur)+len(w)+1 > width {
			lines = append(lines, cur)
			cur = w
			continue
		}
		if cur != "" {
			cur += " "
		}
		cur += w
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func copySet(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// engineModules 模块清单（artifact/diff/闭合共用）。
func (s *Service) engineModules(plans []*DevicePlan, engine string) []ModuleMeta {
	merged := map[string]*ModulePlan{}
	for _, dp := range plans {
		for _, mp := range dp.Modules {
			if engine != model.GenEngineSnmpYml && mp.IntervalSec == 0 {
				continue // 轮询类产物不含 asset 模块
			}
			if ex, ok := merged[mp.Name]; ok {
				for oid := range mp.SelectedOID {
					ex.SelectedOID[oid] = true
				}
				continue
			}
			merged[mp.Name] = &ModulePlan{Name: mp.Name, IntervalSec: mp.IntervalSec, Def: mp.Def, SelectedOID: copySet(mp.SelectedOID)}
		}
	}
	names := make([]string, 0, len(merged))
	for n := range merged {
		names = append(names, n)
	}
	sort.Strings(names)
	out := []ModuleMeta{}
	for _, n := range names {
		mp := merged[n]
		mm := ModuleMeta{Name: n, IntervalSec: mp.IntervalSec, Tier: mp.Def.Tier, Note: mp.Def.Note}
		for _, sc := range mp.Def.Scalars {
			if mp.SelectedOID[sc.OID] {
				mm.OIDs = append(mm.OIDs, sc.OID)
				mm.GetOids = append(mm.GetOids, sc.OID)
			}
		}
		for _, t := range mp.Def.Tables {
			for _, c := range t.Columns {
				if mp.SelectedOID[c.OID] {
					mm.OIDs = append(mm.OIDs, c.OID)
				}
			}
			if len(tableSelectedCols(mp, t)) > 0 {
				mm.WalkRoots = append(mm.WalkRoots, t.OID)
			}
		}
		sort.Strings(mm.OIDs)
		sort.Strings(mm.GetOids)
		sort.Strings(mm.WalkRoots)
		h := sha256.Sum256([]byte(fmt.Sprintf("%v|%v|%v", mm.GetOids, mm.WalkRoots, mm.OIDs)))
		mm.Hash = hex.EncodeToString(h[:])[:16]
		out = append(out, mm)
	}
	return out
}

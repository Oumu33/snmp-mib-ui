// Package miblib —— MIB 库域服务（change-017 落地）：
//   - branddict：受控品牌字典（四层分类 L1；归属以企业号段 enterprises OID 核验为准，禁自由文本厂商名）
//   - store：磁盘三区（library 受管库 / quarantine 校验未过暂存 / staging 扫描接入）+ manifest.json 整包 SHA-256
//   - scanner：扫描根只读遍历（白名单登记制）+ 文件夹映射 + 候选/SHA-256 diff 预览
//   - ingest：两段式入库（staging 三项编译核验→受控拷贝 library）与 zip 品牌包导入（quarantine 核验→library）
//
// 规格依据：/tmp/prod-gate/change-017-mib-module.md 定版 2/3/4/5/6。
package miblib

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"mibui-fusion/backend/internal/model"
)

// 兜底两键（change-017 定版 2：品牌树必含「标准 MIB」「未归类」两兜底类）。
const (
	BrandStandard     = model.MibBrandStandard
	BrandUnclassified = model.MibBrandUnclassified
)

// BrandDef 受控品牌字典条目（不建品牌实体表——change-017 定版 2：数据模型以归一字典加 brand_key 落地）。
type BrandDef struct {
	Key         string   `json:"key"`         // brand_key（slug 形态，受管库目录名）
	Name        string   `json:"name"`        // 展示名（中文优先）
	Enterprises []uint32 `json:"enterprises"` // 企业号段（SNMP enterprise OID arc，1.3.6.1.4.1.<N>）
	Aliases     []string `json:"aliases"`     // 归一别名（线索/上传声明的归一白名单；命中才算）
}

// brandDict 受控字典首批（与 SPEC 6.2.4 两梯队及 6.1.1 号段表对齐；企业号段=归属唯一权威）。
// 扩展只许改本表（受控，禁页面自由新建品牌——自由文本新建品牌被拒）。
var brandDict = map[string]BrandDef{
	// standard 兜底键同入字典表：ietf/iana/rfc 目录线索归一到标准 MIB（号段检出仍最高优先；
	// change-017 定版 2「标准 MIB」兜底类的字典化落地——IETF 框架模块（snmpv2 根 1.3.6.1.6 等）弧不在 mib-2 也归标准）
	"standard": {Key: "standard", Name: "标准 MIB", Aliases: []string{"ietf", "iana", "rfc"}},
	"huawei":   {Key: "huawei", Name: "华为", Enterprises: []uint32{2011}, Aliases: []string{"huawei", "华为"}},
	"h3c":      {Key: "h3c", Name: "华三", Enterprises: []uint32{25506}, Aliases: []string{"h3c", "华三", "新华三"}},
	"cisco":    {Key: "cisco", Name: "思科", Enterprises: []uint32{9}, Aliases: []string{"cisco", "思科"}},
	"juniper":  {Key: "juniper", Name: "Juniper", Enterprises: []uint32{2636}, Aliases: []string{"juniper", "瞻博"}},
	"arista":   {Key: "arista", Name: "Arista", Enterprises: []uint32{30065}, Aliases: []string{"arista"}},
	"dell":     {Key: "dell", Name: "戴尔", Enterprises: []uint32{674}, Aliases: []string{"dell", "戴尔"}},
	"hp":       {Key: "hp", Name: "惠普", Enterprises: []uint32{11}, Aliases: []string{"hp", "hpe", "惠普"}},
	"vmware":   {Key: "vmware", Name: "VMware", Enterprises: []uint32{6876}, Aliases: []string{"vmware"}},
	"lenovo":   {Key: "lenovo", Name: "联想", Enterprises: []uint32{19046}, Aliases: []string{"lenovo", "联想"}},
	"net-snmp": {Key: "net-snmp", Name: "Net-SNMP", Enterprises: []uint32{8072, 2021},
		Aliases: []string{"net-snmp", "netsnmp", "ucd-snmp", "ucd"}},
}

var (
	brandMu    sync.RWMutex // 字典进程内静态；锁为未来扩展留位
	entIndex   map[uint32]string
	aliasIndex map[string]string
)

func init() {
	// 静态字典一次性建索引（brandDict 编译期常量表，运行期不变；扩展=改表重启）
	entIndex = map[uint32]string{}
	aliasIndex = map[string]string{}
	keys := make([]string, 0, len(brandDict))
	for k := range brandDict {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		def := brandDict[k]
		for _, n := range def.Enterprises {
			entIndex[n] = k
		}
		for _, a := range def.Aliases {
			aliasIndex[strings.ToLower(strings.TrimSpace(a))] = k
		}
	}
}

// LookupBrand 查字典（key 不存在返回 false——禁自由文本品牌）。
func LookupBrand(key string) (BrandDef, bool) {
	brandMu.RLock()
	defer brandMu.RUnlock()
	def, ok := brandDict[key]
	return def, ok
}

// NormalizeBrand 线索/上传声明归一：别名白名单命中才给 brand_key，命中不了返回 ""（进未归类）。
// change-017 定版 2：归一用 brand_key、归一不了进未归类桶显形；文件夹名只作线索。
func NormalizeBrand(clue string) string {
	brandMu.RLock()
	defer brandMu.RUnlock()
	return aliasIndex[strings.ToLower(strings.TrimSpace(clue))]
}

// BrandByEnterprise 企业号段反查（归属唯一权威；多号段同属一家在字典内并列）。
func BrandByEnterprise(n uint32) (string, bool) {
	brandMu.RLock()
	defer brandMu.RUnlock()
	k, ok := entIndex[n]
	return k, ok
}

// BrandName 展示名（兜底两键中文名；未知键原样返回）。
func BrandName(key string) string {
	brandMu.RLock()
	defer brandMu.RUnlock()
	if def, ok := brandDict[key]; ok {
		return def.Name
	}
	switch key {
	case BrandStandard:
		return "标准 MIB"
	case BrandUnclassified:
		return "未归类"
	}
	return key
}

// BrandKeys 全部受控键（稳定序；standard 已在字典表内、unclassified 为纯代码兜底补齐）。
func BrandKeys() []string {
	brandMu.RLock()
	defer brandMu.RUnlock()
	out := make([]string, 0, len(brandDict)+1)
	for k := range brandDict {
		out = append(out, k)
	}
	if _, ok := brandDict[BrandUnclassified]; !ok {
		out = append(out, BrandUnclassified)
	}
	sort.Strings(out)
	return out
}

// VersionDirName 版本目录名（library/<品牌slug>/<包名>@<版本>；无版本落 @novers——冻结目录必含版本段，
// change-017 定版 4「包名@<版本>」口径）。
func VersionDirName(name, version string) string {
	if strings.TrimSpace(version) == "" {
		return name + "@novers"
	}
	return name + "@" + version
}

// DirNameToNameVersion 包目录名 → (name, version)（'@' 前后段；'@' 缺省=整名为包名、版本空）。
func DirNameToNameVersion(dir string) (string, string) {
	if i := strings.LastIndex(dir, "@"); i > 0 {
		return dir[:i], dir[i+1:]
	}
	return dir, ""
}

// SafeDirName 目录名净化（库/隔离区目录名用）：禁路径分隔与 ..，非 [A-Za-z0-9._@ -] 字符替换 '_'。
func SafeDirName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || s == "." || s == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_', r == ' ', r == '@':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := strings.TrimRight(b.String(), " ")
	if out == "." || out == ".." || strings.ContainsAny(out, "/\\") {
		return ""
	}
	return out
}

// ErrBrandConflict 品牌归属冲突（声明归一 ≠ 号段检出——人裁决，不自动合并：change-017 定版 3）。
type ErrBrandConflict struct {
	Declared   string // 声明归一键（可空）
	Detected   string // 号段检出键
	Enterprise uint32 // 检出号段
}

func (e *ErrBrandConflict) Error() string {
	return fmt.Sprintf("品牌归属冲突：声明 %q 与企业号段检出 %q（enterprises %d）不一致——归属以企业号段核验为准，禁自动合并", e.Declared, e.Detected, e.Enterprise)
}

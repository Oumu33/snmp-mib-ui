// Package corpus —— walk 语料文件模型：元数据头 + snmpwalk 文本体，与三条红线强绑定。
//
// 红线（round12 第二章 2.3/2.4，非协商项）：
//  1. 语料入库必须过脱敏自检——本包 SelfCheck 在 Load 时 fail-closed（有命中即拒载）；
//  2. 每份语料必须带固件版本与采集日期——ValidateMeta 强制，缺失即错误；
//  3. 模拟器证据 ≠ 真机证据——本包不承载判定，红线由 runner/report 层落实（全部结果标 simulated）。
//
// 文件形态：元数据头（"# key: value" 行块）+ 空行 + snmpwalk 文本体（-On 数字 OID 形态）。
package corpus

import (
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	"mibui-fusion/testbed/simulator/internal/walkfmt"
)

// Format 语料格式标识（版本化：解析行为或头字段变更必须升版）。
const Format = "mibui-walk-v1"

// Meta 元数据头（红线字段：Firmware / CapturedAt / Sanitized / Provenance）。
type Meta struct {
	Format          string `yaml:"format"`
	CorpusID        string `yaml:"corpus_id"`
	VendorSemantic  string `yaml:"vendor_semantic"`
	DeviceModel     string `yaml:"device_model"`
	Firmware        string `yaml:"firmware"`         // 红线：固件/软件版本
	CapturedAt      string `yaml:"captured_at"`      // 红线：采集日期（YYYY-MM-DD）
	CaptureTool     string `yaml:"capture_tool"`     // 工具与参数（community 一律 <redacted>）
	Provenance      string `yaml:"provenance"`       // 来源类别：local-snmpd-baseline | synthetic-edge-case | site-walk-sanitized
	Sanitized       bool   `yaml:"sanitized"`        // 红线：脱敏标记
	SanitizationAt  string `yaml:"sanitization_at"`  // 脱敏执行日期
	SanitizationSet string `yaml:"sanitization_set"` // 脱敏规则集标识
	ScrubSetSHA256  string `yaml:"scrub_set_sha256"` // 脱敏字串集合指纹（审计用，不含内容）
	Notes           string `yaml:"notes"`
}

var provKnown = map[string]bool{
	"local-snmpd-baseline":   true,
	"synthetic-edge-case":    true,
	"site-walk-sanitized":    true,
	"public-example-audited": true,
}

// ValidateMeta 红线校验：缺固件、缺采集日期、未标脱敏、未知来源一律拒绝。
func ValidateMeta(m Meta) error {
	if m.Format != Format {
		return fmt.Errorf("corpus format %q 不受支持（期望 %s）", m.Format, Format)
	}
	if strings.TrimSpace(m.CorpusID) == "" {
		return fmt.Errorf("corpus_id 缺失")
	}
	if strings.TrimSpace(m.Firmware) == "" {
		return fmt.Errorf("红线拦截：firmware（固件版本）缺失——%s", m.CorpusID)
	}
	if strings.TrimSpace(m.CapturedAt) == "" {
		return fmt.Errorf("红线拦截：captured_at（采集日期）缺失——%s", m.CorpusID)
	}
	if _, err := time.Parse("2006-01-02", m.CapturedAt); err != nil {
		return fmt.Errorf("captured_at 非 YYYY-MM-DD 形态（%q）——%s", m.CapturedAt, m.CorpusID)
	}
	if strings.TrimSpace(m.Provenance) == "" || !provKnown[m.Provenance] {
		return fmt.Errorf("provenance 未知（%q，已知：%v）——%s", m.Provenance, keys(provKnown), m.CorpusID)
	}
	if strings.TrimSpace(m.VendorSemantic) == "" {
		return fmt.Errorf("vendor_semantic 缺失——%s", m.CorpusID)
	}
	if !m.Sanitized {
		return fmt.Errorf("红线拦截：sanitized 未标 true——%s", m.CorpusID)
	}
	return nil
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// File 一份已加载语料。
type File struct {
	Meta     Meta
	Varbinds []walkfmt.Varbind
	Path     string
}

// Parse 按行解析（元数据头 + 文本体）。
func Parse(path string, lines []string) (*File, error) {
	meta := Meta{}
	bodyStart := 0
	headerDone := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			if !headerDone && meta.Format != "" {
				headerDone = true
				bodyStart = i + 1
			}
			continue
		}
		if strings.HasPrefix(trimmed, "#") {
			if headerDone {
				continue // 文体内注释
			}
			kv := strings.TrimPrefix(trimmed, "#")
			kv = strings.TrimSpace(kv)
			ci := strings.Index(kv, ":")
			if ci < 0 {
				return nil, fmt.Errorf("%s: 元数据行无 'key: value' 形态: %q", path, trimmed)
			}
			k := strings.TrimSpace(kv[:ci])
			v := strings.TrimSpace(kv[ci+1:])
			switch k {
			case "mibui-corpus-format":
				meta.Format = v
			case "corpus_id":
				meta.CorpusID = v
			case "vendor_semantic":
				meta.VendorSemantic = v
			case "device_model":
				meta.DeviceModel = v
			case "firmware":
				meta.Firmware = v
			case "captured_at":
				meta.CapturedAt = v
			case "capture_tool":
				meta.CaptureTool = v
			case "provenance":
				meta.Provenance = v
			case "sanitized":
				meta.Sanitized = v == "true"
			case "sanitization_at":
				meta.SanitizationAt = v
			case "sanitization_set":
				meta.SanitizationSet = v
			case "scrub_set_sha256":
				meta.ScrubSetSHA256 = v
			case "notes":
				meta.Notes = v
			default:
				// 未知键：容忍并忽略（向前兼容），不打断加载
			}
			continue
		}
		// 第一条非注释行 = 文本体开始
		if !headerDone {
			headerDone = true
			bodyStart = i
		}
		break
	}
	if err := ValidateMeta(meta); err != nil {
		return nil, err
	}
	vbs, err := walkfmt.ParseLines(lines[bodyStart:])
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if len(vbs) == 0 {
		return nil, fmt.Errorf("%s: 文本体为空", path)
	}
	if !walkfmt.SortedInOIDOrder(vbs) {
		return nil, fmt.Errorf("%s: 文本体未按 OID 数字序严格递增（真 walk 形态；GETNEXT 游标要求）", path)
	}
	return &File{Meta: meta, Varbinds: vbs, Path: path}, nil
}

// Load 从磁盘加载语料并强制脱敏自检（fail-closed）。
func Load(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := Parse(path, strings.Split(string(data), "\n"))
	if err != nil {
		return nil, err
	}
	if findings := SelfCheck(f); len(findings) > 0 {
		var sb strings.Builder
		for _, fd := range findings {
			sb.WriteString("\n  - " + fd.String())
		}
		return nil, fmt.Errorf("红线拦截：语料自检未过（%d 处命中）——%s%s", len(findings), path, sb.String())
	}
	return f, nil
}

// LoadDir 加载目录下全部 *.walk（文件名序，确定性）。
func LoadDir(dir string) ([]*File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []*File
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".walk") {
			continue
		}
		f, err := Load(dir + "/" + e.Name())
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: 无 .walk 语料", dir)
	}
	return out, nil
}

// ---------- 脱敏自检（红线一） ----------

// Finding 一处自检命中。
type Finding struct {
	Kind   string // ip|mac|default-community|scrub-string|private-key
	Detail string // 命中描述（不含敏感值原文）
	OID    string // 命中所在 OID（可空）
	IsMeta bool   // 元数据头命中
}

func (f Finding) String() string {
	where := f.OID
	if f.IsMeta {
		where = "<meta>"
	}
	return fmt.Sprintf("[%s] %s (at %s)", f.Kind, f.Detail, where)
}

var (
	// reIPv4 带边界锚定：前后不得再粘数字或点——否则数字 OID 文本（1.3.6.1.2.1…）会被误判成 IPv4
	reIPv4    = regexp.MustCompile(`(?:^|[^0-9.])((?:\d{1,3}\.){3}\d{1,3})(?:$|[^.0-9])`)
	reMAC     = regexp.MustCompile(`\b(?:[0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}\b|\b(?:[0-9A-Fa-f]{2}-){5}[0-9A-Fa-f]{2}\b`)
	rePrivKey = regexp.MustCompile(`BEGIN [A-Z ]*PRIVATE KEY`)
)

// 默认 community 串（全小写比对）；语料中出现即拦截。
var defaultCommunities = map[string]bool{
	"public": true, "private": true,
}

// ipAllowedIP4 允许保留的 IPv4：回环、未指定、受限广播、RFC 5737 文档段。
func ipAllowedIP4(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsUnspecified() ||
		ip.Equal(net.IPv4bcast) ||
		ipIn(ip, "192.0.2.0/24") || ipIn(ip, "198.51.100.0/24") || ipIn(ip, "203.0.113.0/24")
}

func ipIn(ip net.IP, cidr string) bool {
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		return false
	}
	return n.Contains(ip)
}

// SelfCheck 对语料做脱敏自检。规则集 r1：
//   - IPv4：非白名单（回环/未指定/广播/文档段）即命中；
//   - MAC 地址形态字串：一律命中；
//   - 默认 community（public/private）：一律命中；
//   - PEM 私钥标记：一律命中；
//   - scrub set 成员：由 sanitize 工具在写入前校验（集合不随文件走），自检无法复现集合本身，
//     故此处不覆盖——口径在 内部台账 明示（双层校验分工）。
func SelfCheck(f *File) []Finding {
	var out []Finding
	// 元数据头（capture_tool 曾带 community 参数的误留、notes 误贴敏感值等）
	metaKeys := []string{f.Meta.CaptureTool, f.Meta.DeviceModel, f.Meta.Notes, f.Meta.Firmware}
	for _, s := range metaKeys {
		out = append(out, scanText(s, "", true)...)
	}
	for _, vb := range f.Varbinds {
		// OID 类型值与 OID 名本身是纯数字点分文本，不做 IP 形态扫描（语义上不是地址数据）
		if vb.Type == walkfmt.TypeOID {
			continue
		}
		texts := []string{string(vb.Bytes), vb.Raw}
		for _, t := range texts {
			if t == "" {
				continue
			}
			out = append(out, scanText(t, vb.OID, false)...)
		}
	}
	return out
}

func scanText(s, oid string, isMeta bool) []Finding {
	var out []Finding
	if rePrivKey.MatchString(s) {
		out = append(out, Finding{Kind: "private-key", Detail: "PEM 私钥标记", OID: oid, IsMeta: isMeta})
	}
	lower := strings.ToLower(s)
	for c := range defaultCommunities {
		if containsWord(lower, c) {
			out = append(out, Finding{Kind: "default-community", Detail: fmt.Sprintf("默认 community 字串 %q 命中", c), OID: oid, IsMeta: isMeta})
		}
	}
	for _, mm := range reIPv4.FindAllStringSubmatch(s, -1) {
		m := mm[1]
		ip := net.ParseIP(m)
		if ip == nil || ip.To4() == nil {
			continue
		}
		if !ipAllowedIP4(ip.To4()) {
			out = append(out, Finding{Kind: "ip", Detail: fmt.Sprintf("非白名单 IPv4（%d.%d.%d.x 段已隐去末段）",
				ip.To4()[0], ip.To4()[1], ip.To4()[2]), OID: oid, IsMeta: isMeta})
		}
	}
	for range reMAC.FindAllString(s, -1) {
		out = append(out, Finding{Kind: "mac", Detail: "MAC 地址形态命中", OID: oid, IsMeta: isMeta})
	}
	return out
}

func containsWord(hay, needle string) bool {
	// 完整词/独立值命中，避免把 "republic" 之类误伤
	idx := 0
	for {
		i := strings.Index(hay[idx:], needle)
		if i < 0 {
			return false
		}
		i += idx
		before := byte(' ')
		after := byte(' ')
		if i > 0 {
			before = hay[i-1]
		}
		if i+len(needle) < len(hay) {
			after = hay[i+len(needle)]
		}
		if !isWordByte(before) && !isWordByte(after) {
			return true
		}
		idx = i + len(needle)
	}
}

func isWordByte(b byte) bool {
	return b == '_' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// Summarize 语料摘要（报告回显用——红线二/三的可视化：固件与采集日期随结果走）。
func (f *File) Summarize() string {
	return fmt.Sprintf("%s (firmware=%s captured_at=%s provenance=%s varbinds=%d)",
		f.Meta.CorpusID, f.Meta.Firmware, f.Meta.CapturedAt, f.Meta.Provenance, len(f.Varbinds))
}

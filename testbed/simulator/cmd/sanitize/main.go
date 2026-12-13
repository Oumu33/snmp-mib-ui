// sanitize —— walk 语料脱敏与自检工具（round12 第二章红线一/二的执行件）。
//
// 两个模式：
//
//	sanitize -mode sanitize -in raw.txt -out clean.walk -scrub scrub.txt -corpus-id X ...（详见 -h）
//	sanitize -mode check   corpus/walks/            （入库闸：对语料跑自检，有命中退出码 1）
//
// 脱敏规则集 r1（确定性：同一输入 + 同一 scrub 集 → 逐字节一致输出）：
//   - 定点 OID 值替换：sysDescr/sysContact/sysName/sysLocation、entPhysicalSerialNum/AssetID、
//     ifPhysAddress、lldpRemChassisId/lldpRemPortId（Hex 形态）；
//   - 值内非白名单 IPv4 → RFC 5737 文档段占位（192.0.2.N，按首现序确定性编号）；
//   - 值内 MAC 形态字串 → 02:00:00:00:00:NN 占位（本地管理段，确定性编号）；
//   - scrub 集成员（主机名/FQDN/用户名/community 等）出现（等值或子串）→ 整值占位；
//   - IpAddress 类型值非白名单 → 192.0.2.N。
//
// 写出前强制复核：全文（含元数据头）对 scrub 集零残留 + corpus.SelfCheck 零命中，任一不过即拒绝写出。
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"mibui-fusion/testbed/simulator/internal/corpus"
	"mibui-fusion/testbed/simulator/internal/walkfmt"
)

var reMAC = regexp.MustCompile(`\b(?:[0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}\b|\b(?:[0-9A-Fa-f]{2}-){5}[0-9A-Fa-f]{2}\b`)

// 与 corpus.reIPv4 同款边界锚定（防数字 OID 文本误判成 IPv4）
var reIPv4 = regexp.MustCompile(`(?:^|[^0-9.])((?:\d{1,3}\.){3}\d{1,3})(?:$|[^.0-9])`)

// 定点脱敏 OID 前缀（值整体替换，按类型保形）。
var scrubOIDPrefixes = []struct {
	prefix string // 无前导点
	reason string
}{
	{"1.3.6.1.2.1.1.1", "sysDescr 含主机名/内核串"},
	{"1.3.6.1.2.1.1.4", "sysContact 联系人"},
	{"1.3.6.1.2.1.1.5", "sysName 主机名"},
	{"1.3.6.1.2.1.1.6", "sysLocation 站点"},
	{"1.3.6.1.2.1.47.1.1.1.1.11", "entPhysicalSerialNum 序列号"},
	{"1.3.6.1.2.1.47.1.1.1.1.12", "entPhysicalAssetID 资产号"},
}

var (
	oidIfPhysAddress = "1.3.6.1.2.1.2.2.1.6"
	oidLldpChassisID = "1.0.8802.1.1.2.1.4.1.1.5"
	oidLldpPortID    = "1.0.8802.1.1.2.1.4.1.1.7"
)

func main() {
	var (
		mode = flag.String("mode", "sanitize", "sanitize | check")
		in   = flag.String("in", "", "sanitize: 原始 walk 文本输入")
		out  = flag.String("out", "", "sanitize: 语料输出路径")
	)
	var (
		corpusID       = flag.String("corpus-id", "", "corpus_id")
		vendorSemantic = flag.String("vendor-semantic", "", "vendor_semantic（厂商实现语义类别，如实填）")
		deviceModel    = flag.String("device-model", "", "device_model（不得含敏感字面值）")
		firmware       = flag.String("firmware", "", "firmware 固件/软件版本（红线二）")
		capturedAt     = flag.String("captured-at", "", "captured_at 采集日期 YYYY-MM-DD（红线二）")
		captureTool    = flag.String("capture-tool", "", "capture_tool 工具与参数（community 一律写 <redacted>）")
		provenance     = flag.String("provenance", "", "provenance 来源类别")
		notes          = flag.String("notes", "", "notes（可空）")
		scrubFile      = flag.String("scrub", "", "scrub 集：敏感字面值清单（每行一个：主机名/用户名/IP/MAC/community…）")
	)
	flag.Parse()

	switch *mode {
	case "check":
		if flag.NArg() < 1 {
			fatal("check 模式需要语料目录参数")
		}
		runCheck(flag.Arg(0))
	case "sanitize":
		runSanitize(sanitizeArgs{
			in: *in, out: *out, corpusID: *corpusID, vendorSemantic: *vendorSemantic,
			deviceModel: *deviceModel, firmware: *firmware, capturedAt: *capturedAt,
			captureTool: *captureTool, provenance: *provenance, notes: *notes, scrubFile: *scrubFile,
		})
	default:
		fatal("未知 mode " + *mode)
	}
}

type sanitizeArgs struct {
	in, out, corpusID, vendorSemantic, deviceModel, firmware string
	capturedAt, captureTool, provenance, notes, scrubFile    string
}

func runSanitize(a sanitizeArgs) {
	if a.in == "" || a.out == "" || a.corpusID == "" || a.firmware == "" || a.capturedAt == "" {
		fatal("sanitize 需要 -in -out -corpus-id -firmware -captured-at（红线二：固件与采集日期强制）")
	}
	scrub := readScrubSet(a.scrubFile)

	raw, err := os.ReadFile(a.in)
	fatalIf(err)
	lines := strings.Split(string(raw), "\n")
	records, err := walkfmt.ParseIndexed(lines)
	fatalIf(err)

	s := newScrubber(scrub)
	var body strings.Builder
	replaced := 0
	for _, rec := range records {
		text, changed := s.rewrite(rec)
		if changed {
			replaced++
		}
		body.WriteString(text)
		body.WriteString("\n")
	}

	// 元数据头（capture_tool 的 community 由调用方负责写 <redacted>，写出前仍复核）
	meta := corpus.Meta{
		Format: corpus.Format, CorpusID: a.corpusID, VendorSemantic: a.vendorSemantic,
		DeviceModel: a.deviceModel, Firmware: a.firmware, CapturedAt: a.capturedAt,
		CaptureTool: a.captureTool, Provenance: a.provenance, Sanitized: true,
		SanitizationAt: today(), SanitizationSet: "r1", ScrubSetSHA256: scrubSetSHA256(scrub), Notes: a.notes,
	}
	if err := corpus.ValidateMeta(meta); err != nil {
		fatal(err.Error())
	}

	header := renderHeader(meta)
	fullText := header + body.String()

	// 写出前复核一：scrub 集零残留（含元数据头）
	for _, m := range scrub {
		if m == "" {
			continue
		}
		if strings.Contains(fullText, m) {
			fatal(fmt.Sprintf("写出拒绝：scrub 集成员在输出中残留（%d 字符字面值，内容隐去）——先扩 scrub 集或修输入", len(m)))
		}
	}
	// 写出前复核二：corpus.SelfCheck 零命中
	f, err := corpus.Parse(a.out, strings.Split(fullText, "\n"))
	fatalIf(err)
	if findings := corpus.SelfCheck(f); len(findings) > 0 {
		var sb strings.Builder
		for _, fd := range findings {
			sb.WriteString("\n  - " + fd.String())
		}
		fatal(fmt.Sprintf("写出拒绝：自检 %d 处命中%s", len(findings), sb.String()))
	}

	fatalIf(os.WriteFile(a.out, []byte(fullText), 0644))
	sum := sha256.Sum256([]byte(fullText))
	fmt.Printf("脱敏完成：%s\n", a.out)
	fmt.Printf("  varbinds=%d 改写行=%d scrub集成员=%d sha256=%s\n",
		len(records), replaced, len(scrub), hex.EncodeToString(sum[:]))
	fmt.Printf("  红线二：firmware=%q captured_at=%q\n", meta.Firmware, meta.CapturedAt)
}

func renderHeader(m corpus.Meta) string {
	var b strings.Builder
	line := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "# %s: %s\n", k, v)
		}
	}
	line("mibui-corpus-format", m.Format)
	line("corpus_id", m.CorpusID)
	line("vendor_semantic", m.VendorSemantic)
	line("device_model", m.DeviceModel)
	line("firmware", m.Firmware)
	line("captured_at", m.CapturedAt)
	line("capture_tool", m.CaptureTool)
	line("provenance", m.Provenance)
	fmt.Fprintf(&b, "# sanitized: %v\n", m.Sanitized)
	line("sanitization_at", m.SanitizationAt)
	line("sanitization_set", m.SanitizationSet)
	line("scrub_set_sha256", m.ScrubSetSHA256)
	line("notes", m.Notes)
	b.WriteString("\n")
	return b.String()
}

func runCheck(dir string) {
	files, err := corpus.LoadDir(dir)
	if err != nil {
		fatal("入库闸拦截：" + err.Error())
	}
	for _, f := range files {
		fmt.Printf("PASS %s\n", f.Summarize())
	}
	fmt.Printf("自检通过：%d 份语料全部过闸（脱敏规则 r1 + 红线二元数据校验）\n", len(files))
}

// ---------- 脱敏执行器（确定性） ----------

type scrubber struct {
	scrub    []string // 按长度降序（先长后短替换，避免短串先吃掉长串片段）
	ipNext   int
	macNext  int
	ipMap    map[string]string
	macCount int
}

func newScrubber(scrub []string) *scrubber {
	s := &scrubber{ipMap: map[string]string{}}
	for _, m := range scrub {
		if m != "" {
			s.scrub = append(s.scrub, m)
		}
	}
	sort.Slice(s.scrub, func(i, j int) bool { return len(s.scrub[i]) > len(s.scrub[j]) })
	return s
}

func (s *scrubber) scrubIP() string { s.ipNext++; return fmt.Sprintf("192.0.2.%d", s.ipNext) }
func (s *scrubber) scrubMAC() string {
	s.macCount++
	return fmt.Sprintf("02:00:00:00:00:%02X", s.macCount)
}

// rewrite 改写一条记录；changed=true 表示值被改过（行文本重排为 canonical 形态）。
func (s *scrubber) rewrite(rec walkfmt.Record) (string, bool) {
	vb := rec.Varbind
	changed := false

	// 1) 定点 OID
	for _, sc := range scrubOIDPrefixes {
		if oidHasPrefix(vb.OID, sc.prefix) {
			vb.Bytes = []byte("sanitized-" + lastArcLabel(sc.prefix))
			vb.Type = walkfmt.TypeString
			vb.Raw = ""
			changed = true
		}
	}
	if oidHasPrefix(vb.OID, oidIfPhysAddress) && vb.Type == walkfmt.TypeHexString {
		vb.Bytes = macBytes(s.macCount + 1)
		s.macCount++
		changed = true
	}
	if (oidHasPrefix(vb.OID, oidLldpChassisID) || oidHasPrefix(vb.OID, oidLldpPortID)) && vb.Type == walkfmt.TypeHexString {
		vb.Bytes = macBytes(s.macCount + 1)
		s.macCount++
		changed = true
	}

	// 2) IpAddress 类型值
	if vb.Type == walkfmt.TypeIpAddress && len(vb.Bytes) == 4 {
		ip := net.IPv4(vb.Bytes[0], vb.Bytes[1], vb.Bytes[2], vb.Bytes[3])
		if !ipAllowed(ip) {
			vb.Bytes = net.ParseIP(s.scrubIP()).To4()
			changed = true
		}
	}

	// 3) 字串类值的内容扫描（STRING / Hex-STRING / OID 值的文本）
	if vb.Type == walkfmt.TypeString || vb.Type == walkfmt.TypeHexString {
		val := string(vb.Bytes)
		// 3a. scrub 集成员命中 → 整值占位
		hit := ""
		for _, m := range s.scrub {
			if strings.Contains(val, m) {
				hit = m
				break
			}
		}
		if hit != "" {
			vb.Bytes = []byte(s.placeholderFor(vb))
			vb.Raw = ""
			changed = true
		} else {
			// 3b. 值内 IP/MAC 子串 → 占位替换
			nv := reIPv4.ReplaceAllStringFunc(val, func(hit string) string {
				m := reIPv4.FindStringSubmatch(hit)[1]
				ip := net.ParseIP(m)
				if ip == nil || ip.To4() == nil || ipAllowed(net.IP(ip.To4())) {
					return hit
				}
				return strings.Replace(hit, m, s.ipMapFor(m), 1)
			})
			nv = reMAC.ReplaceAllStringFunc(nv, func(string) string { return s.scrubMAC() })
			if nv != val {
				vb.Bytes = []byte(nv)
				changed = true
			}
		}
	}

	if !changed {
		return strings.Join(rec.RawLines, "\n"), false
	}
	return vb.Line(), true
}

func (s *scrubber) ipMapFor(raw string) string {
	if p, ok := s.ipMap[raw]; ok {
		return p
	}
	p := s.scrubIP()
	s.ipMap[raw] = p
	return p
}

func (s *scrubber) placeholderFor(vb walkfmt.Varbind) string {
	if vb.Type == walkfmt.TypeHexString {
		return "<hex-sanitized>"
	}
	return "<string-sanitized>"
}

func macBytes(n int) []byte {
	return []byte{0x02, 0x00, 0x00, 0x00, 0x00, byte(n)}
}

func oidHasPrefix(oid, prefix string) bool {
	if !strings.HasPrefix(oid, prefix) {
		return false
	}
	rest := oid[len(prefix):]
	return rest == "" || strings.HasPrefix(rest, ".")
}

func lastArcLabel(prefix string) string {
	parts := strings.Split(prefix, ".")
	return parts[len(parts)-1]
}

func ipAllowed(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsUnspecified() || ip.Equal(net.IPv4bcast) ||
		inDocRange(ip, "192.0.2.0/24") || inDocRange(ip, "198.51.100.0/24") || inDocRange(ip, "203.0.113.0/24")
}

func inDocRange(ip net.IP, cidr string) bool {
	_, n, err := net.ParseCIDR(cidr)
	return err == nil && n.Contains(ip)
}

// readScrubSet 读 scrub 集（每行一个字面值；空行与 # 注释跳过）。
func readScrubSet(path string) []string {
	if path == "" {
		fatal("sanitize 必须提供 -scrub 集（主机名/用户名/IP/MAC/community 等敏感字面值清单）")
	}
	data, err := os.ReadFile(path)
	fatalIf(err)
	var out []string
	for _, ln := range strings.Split(string(data), "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		out = append(out, ln)
	}
	if len(out) == 0 {
		fatal("scrub 集为空——拒绝脱敏（空集等于没脱）")
	}
	return out
}

func scrubSetSHA256(set []string) string {
	cp := append([]string(nil), set...)
	sort.Strings(cp)
	sum := sha256.Sum256([]byte(strings.Join(cp, "\n")))
	return hex.EncodeToString(sum[:])
}

func today() string {
	return time.Now().Format("2006-01-02")
}

func fatalIf(err error) {
	if err != nil {
		fatal(err.Error())
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "sanitize: "+msg)
	os.Exit(1)
}

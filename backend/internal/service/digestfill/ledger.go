// ledger.go —— version-locks.yaml 行级读写：只改目标条目的 image_digest / digest_pending /
// verify_status / note 四行，其余字节（头注、条目顺序、缩进、行尾）原样保留，不整表重排。
// 行级解析结果与 yaml.v3 全量解析逐条对账，不一致即拒绝改写（防格式意外时写坏台账）。
package digestfill

import (
	"fmt"
	"regexp"
	"strings"

	yaml "gopkg.in/yaml.v3"
)

// LedgerEntry 台账单条版本（字段与 seedgen versionInfo 同名同义）。
type LedgerEntry struct {
	Component     string
	Version       string
	ImageDigest   string
	DigestPending bool
	VerifyStatus  string
	Note          string

	lnDigest, lnPending, lnVerify, lnNote int
}

// Ledger 台账行级视图。
type Ledger struct {
	lines   []string
	Entries []*LedgerEntry
}

var (
	reLedgerKey     = regexp.MustCompile(`^  - key: (.*)$`)
	reLedgerVersion = regexp.MustCompile(`^      - version: (.*)$`)
	reLedgerField   = regexp.MustCompile(`^        ([a-z_]+):(?: (.*))?$`)
)

// lockVersionYAML / lockGroupYAML / locksFileYAML 全量解析对账用（与 seedgen locksDoc 同形）。
type lockVersionYAML struct {
	Version       string `yaml:"version"`
	ImageDigest   string `yaml:"image_digest"`
	DigestPending bool   `yaml:"digest_pending"`
	VerifyStatus  string `yaml:"verify_status"`
	Note          string `yaml:"note"`
}

type lockGroupYAML struct {
	Key      string            `yaml:"key"`
	Versions []lockVersionYAML `yaml:"versions"`
}

type locksFileYAML struct {
	Locks []lockGroupYAML `yaml:"locks"`
}

// ParseLedger 行级解析台账（结构须为 seedgen 台账固定缩进形态）。
func ParseLedger(data []byte) (*Ledger, error) {
	lines := strings.Split(string(data), "\n")
	lg := &Ledger{lines: lines}
	inLocks := false
	comp := ""
	var cur *LedgerEntry
	for i, raw := range lines {
		line := strings.TrimSuffix(raw, "\r")
		if !inLocks {
			if line == "locks:" {
				inLocks = true
			}
			continue
		}
		if m := reLedgerKey.FindStringSubmatch(line); m != nil {
			k, err := decodeScalarString(m[1])
			if err != nil {
				return nil, fmt.Errorf("台账第 %d 行组件键解析失败：%w", i+1, err)
			}
			comp, cur = k, nil
			continue
		}
		if m := reLedgerVersion.FindStringSubmatch(line); m != nil {
			if comp == "" {
				return nil, fmt.Errorf("台账第 %d 行版本条目不在任何组件下", i+1)
			}
			ver, err := decodeScalarString(m[1])
			if err != nil {
				return nil, fmt.Errorf("台账第 %d 行版本号解析失败：%w", i+1, err)
			}
			cur = &LedgerEntry{Component: comp, Version: ver, lnDigest: -1, lnPending: -1, lnVerify: -1, lnNote: -1}
			lg.Entries = append(lg.Entries, cur)
			continue
		}
		m := reLedgerField.FindStringSubmatch(line)
		if m == nil || cur == nil {
			continue
		}
		var err error
		switch m[1] {
		case "image_digest":
			cur.ImageDigest, err = decodeScalarString(m[2])
			cur.lnDigest = i
		case "digest_pending":
			cur.DigestPending, err = decodeScalarBool(m[2])
			cur.lnPending = i
		case "verify_status":
			cur.VerifyStatus, err = decodeScalarString(m[2])
			cur.lnVerify = i
		case "note":
			cur.Note, err = decodeScalarString(m[2])
			cur.lnNote = i
		}
		if err != nil {
			return nil, fmt.Errorf("台账第 %d 行 %s 解析失败：%w", i+1, m[1], err)
		}
	}
	for _, e := range lg.Entries {
		if e.lnDigest < 0 || e.lnPending < 0 || e.lnVerify < 0 || e.lnNote < 0 {
			return nil, fmt.Errorf("台账条目 %s %s 缺 image_digest/digest_pending/verify_status/note 行，结构非预期，拒绝行级改写", e.Component, e.Version)
		}
	}
	// 与 yaml.v3 全量解析逐条对账。
	var doc locksFileYAML
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("台账 YAML 解析失败：%w", err)
	}
	n := 0
	for _, g := range doc.Locks {
		for _, v := range g.Versions {
			if n >= len(lg.Entries) {
				return nil, fmt.Errorf("台账行级解析条目数少于 YAML 解析条目数，结构非预期，拒绝行级改写")
			}
			e := lg.Entries[n]
			if e.Component != g.Key || e.Version != v.Version || e.ImageDigest != v.ImageDigest ||
				e.DigestPending != v.DigestPending || e.VerifyStatus != v.VerifyStatus || e.Note != v.Note {
				return nil, fmt.Errorf("台账第 %d 条（%s %s）行级解析与 YAML 解析不一致，拒绝行级改写", n+1, g.Key, v.Version)
			}
			n++
		}
	}
	if n != len(lg.Entries) {
		return nil, fmt.Errorf("台账行级解析 %d 条 ≠ YAML 解析 %d 条，结构非预期，拒绝行级改写", len(lg.Entries), n)
	}
	return lg, nil
}

// Set 改写单条四个字段（只动这四行；保留原行尾 \r）。
// 值未变的行不重写（保持原字节，含原引号形态）。
func (lg *Ledger) Set(e *LedgerEntry, verifyStatus string, digestPending bool, imageDigest, note string) {
	if imageDigest != e.ImageDigest {
		lg.setLine(e.lnDigest, "        image_digest: "+encodeScalar(imageDigest))
	}
	if digestPending != e.DigestPending {
		lg.setLine(e.lnPending, fmt.Sprintf("        digest_pending: %t", digestPending))
	}
	if verifyStatus != e.VerifyStatus {
		lg.setLine(e.lnVerify, "        verify_status: "+encodeScalar(verifyStatus))
	}
	if note != e.Note {
		lg.setLine(e.lnNote, "        note: "+encodeScalar(note))
	}
	e.VerifyStatus, e.DigestPending, e.ImageDigest, e.Note = verifyStatus, digestPending, imageDigest, note
}

func (lg *Ledger) setLine(i int, content string) {
	if strings.HasSuffix(lg.lines[i], "\r") {
		content += "\r"
	}
	lg.lines[i] = content
}

// Bytes 序列化（逐行拼回，未改动行逐字节同原文件）。
func (lg *Ledger) Bytes() []byte {
	return []byte(strings.Join(lg.lines, "\n"))
}

func decodeScalarString(s string) (string, error) {
	if strings.TrimSpace(s) == "" {
		return "", nil
	}
	var out string
	if err := yaml.Unmarshal([]byte(s), &out); err != nil {
		return "", err
	}
	return out, nil
}

func decodeScalarBool(s string) (bool, error) {
	var out bool
	if err := yaml.Unmarshal([]byte(s), &out); err != nil {
		return false, err
	}
	return out, nil
}

// encodeScalar YAML 标量编码：能安全写成 plain 的原样写，否则写双引号形（转义 \ " 与控制字符）。
func encodeScalar(s string) string {
	if !needsQuote(s) {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(&b, `\x%02x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

func needsQuote(s string) bool {
	if s == "" || s != strings.TrimSpace(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 {
			return true
		}
	}
	if strings.Contains(s, ": ") || strings.Contains(s, " #") || strings.HasSuffix(s, ":") {
		return true
	}
	if strings.ContainsRune("-?:,[]{}#&*!|>'\"%@`", rune(s[0])) {
		return true
	}
	// 兜底：plain 形回读必须是同一字符串（防 true/123/null 之类被解析成别的类型）。
	var probe any
	if err := yaml.Unmarshal([]byte(s), &probe); err != nil {
		return true
	}
	str, ok := probe.(string)
	return !ok || str != s
}

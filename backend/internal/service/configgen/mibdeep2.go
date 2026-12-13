package configgen

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"mibui-fusion/backend/internal/service/miblib"
)

// ⑧ 私有 OID 厂商识别：1.3.6.1.4.1.<enterprise>... 企业号反查品牌字典；
// 标准 MIB（1.3.6.1.2.1）明示 standard；未登记企业号显形 unknown 不猜。
type VendorID struct {
	OID        string `json:"oid"`
	Enterprise uint32 `json:"enterprise,omitempty"`
	Brand      string `json:"brand"`
	BrandName  string `json:"brand_name"`
	Kind       string `json:"kind"` // private|standard|unknown
}

func IdentifyVendor(oid string) VendorID {
	oid = strings.TrimSpace(strings.TrimPrefix(oid, "."))
	v := VendorID{OID: oid, Brand: "unknown", BrandName: "未识别", Kind: "unknown"}
	if strings.HasPrefix(oid, "1.3.6.1.2.1") {
		v.Brand, v.BrandName, v.Kind = "standard", "标准 MIB", "standard"
		return v
	}
	const pfx = "1.3.6.1.4.1."
	if !strings.HasPrefix(oid, pfx) {
		return v
	}
	rest := oid[len(pfx):]
	seg := strings.SplitN(rest, ".", 2)[0]
	n, err := strconv.ParseUint(seg, 10, 32)
	if err != nil {
		return v
	}
	v.Enterprise = uint32(n)
	v.Kind = "private"
	if key, ok := miblib.BrandByEnterprise(uint32(n)); ok {
		v.Brand = key
		v.BrandName = miblib.BrandName(key)
	} else {
		v.BrandName = fmt.Sprintf("未登记企业号 %d", n)
	}
	return v
}

// ⑦ MIB 编译错误定位到行：结构级检查（模块头/BEGIN/END/IMPORTS 闭合、
// OBJECT-TYPE 块 ::= 与 SYNTAX、括号配平、行尾缺失），逐条给行号+原文摘录。
type MibCompileError struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
	Text    string `json:"text"`
}

var reModuleHead = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]*\s+DEFINITIONS\s*::=\s*BEGIN`)

func CompileCheck(content string) []MibCompileError {
	var errs []MibCompileError
	lines := strings.Split(content, "\n")
	add := func(line int, msg string) {
		text := ""
		if line >= 1 && line <= len(lines) {
			text = strings.TrimSpace(lines[line-1])
			if len(text) > 120 {
				text = text[:120]
			}
		}
		errs = append(errs, MibCompileError{Line: line, Message: msg, Text: text})
	}
	// 去注释后的有效行
	eff := make([]string, len(lines))
	for i, l := range lines {
		if idx := strings.Index(l, "--"); idx >= 0 {
			l = l[:idx]
		}
		eff[i] = l
	}
	joined := strings.Join(eff, "\n")
	if !reModuleHead.MatchString(strings.TrimSpace(joined)) {
		// 找第一非空行定位
		for i, l := range eff {
			if strings.TrimSpace(l) != "" {
				add(i+1, "模块头应为「<模块名> DEFINITIONS ::= BEGIN」")
				break
			}
		}
	}
	if !regexp.MustCompile(`(?m)^END\s*$`).MatchString(joined) {
		add(len(lines), "缺模块结尾 END")
	}
	// IMPORTS 闭合
	for i, l := range eff {
		if strings.HasPrefix(strings.TrimSpace(l), "IMPORTS") {
			closed := false
			for j := i; j < len(eff) && j < i+60; j++ {
				if strings.Contains(eff[j], ";") {
					closed = true
					break
				}
			}
			if !closed {
				add(i+1, "IMPORTS 未以分号闭合")
			}
		}
	}
	// OBJECT-TYPE 块：须含 SYNTAX 与 ::=
	for i, l := range eff {
		if strings.Contains(l, "OBJECT-TYPE") && !strings.Contains(l, "IMPORTS") {
			block := ""
			for j := i; j < len(eff) && j < i+30; j++ {
				block += eff[j] + "\n"
				if strings.Contains(eff[j], "::=") {
					break
				}
			}
			if !strings.Contains(block, "SYNTAX") {
				add(i+1, "OBJECT-TYPE 块缺 SYNTAX")
			}
			if !strings.Contains(block, "::=") {
				add(i+1, "OBJECT-TYPE 块缺 ::= 赋值")
			}
		}
	}
	// 括号配平（逐行累计，报首次负数行与结尾未闭合）
	depth := 0
	for i, l := range eff {
		depth += strings.Count(l, "{") - strings.Count(l, "}")
		if depth < 0 {
			add(i+1, "右花括号多于左花括号")
			depth = 0
		}
	}
	if depth > 0 {
		add(len(lines), fmt.Sprintf("花括号未闭合（缺 %d 个右花括号）", depth))
	}
	sort.Slice(errs, func(a, b int) bool { return errs[a].Line < errs[b].Line })
	if errs == nil {
		errs = []MibCompileError{}
	}
	return errs
}

// ⑥ OID 实测历史基线对比：当前实测值 vs 基线快照，逐 OID 标
// unchanged/changed/new/missing，数值给差值。
type BaselineSample struct {
	OID   string  `json:"oid"`
	Name  string  `json:"name,omitempty"`
	Value float64 `json:"value"`
}

type BaselineDiff struct {
	OID      string  `json:"oid"`
	Name     string  `json:"name,omitempty"`
	Status   string  `json:"status"` // unchanged|changed|new|missing
	Baseline float64 `json:"baseline,omitempty"`
	Current  float64 `json:"current,omitempty"`
	Delta    float64 `json:"delta,omitempty"`
}

func BaselineCompare(baseline, current []BaselineSample) []BaselineDiff {
	bm := map[string]BaselineSample{}
	for _, s := range baseline {
		bm[s.OID] = s
	}
	cm := map[string]BaselineSample{}
	for _, s := range current {
		cm[s.OID] = s
	}
	var out []BaselineDiff
	for oid, c := range cm {
		if b, ok := bm[oid]; ok {
			st := "unchanged"
			if b.Value != c.Value {
				st = "changed"
			}
			out = append(out, BaselineDiff{OID: oid, Name: c.Name, Status: st, Baseline: b.Value, Current: c.Value, Delta: c.Value - b.Value})
		} else {
			out = append(out, BaselineDiff{OID: oid, Name: c.Name, Status: "new", Current: c.Value})
		}
	}
	for oid, b := range bm {
		if _, ok := cm[oid]; !ok {
			out = append(out, BaselineDiff{OID: oid, Name: b.Name, Status: "missing", Baseline: b.Value})
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].OID < out[b].OID })
	if out == nil {
		out = []BaselineDiff{}
	}
	return out
}

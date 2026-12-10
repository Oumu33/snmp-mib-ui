// arcs.go —— MIB 文本企业号段提取（品牌归属唯一权威：enterprises OID，change-017 定版 2/3）。
// 从 gosmi parser AST 提取：本地符号表 + 已知 SMI 根名（iso/org/dod/internet/mgmt/mib-2/private/enterprises…）
// 逐节点解析 OID 子标识符序列；落在 1.3.6.1.4.1.<N> 下 → 企业号段 N；落在 1.3.6.1.2 下 → 标准 MIB 判据。
package miblib

import (
	"github.com/sleepinggenius2/gosmi/parser"
)

// smiRootNames 已知 SMI 根名→子标识符序列（RFC 2578 §Appendix A 注册树根部；gosmi AST 的命名弧需查此表或本地符号表）。
var smiRootNames = map[string][]uint32{
	"iso":          {1},
	"org":          {1, 3},
	"dod":          {1, 3, 6},
	"internet":     {1, 3, 6, 1},
	"directory":    {1, 3, 6, 1, 1},
	"mgmt":         {1, 3, 6, 1, 2},
	"mib-2":        {1, 3, 6, 1, 2, 1},
	"experimental": {1, 3, 6, 1, 3},
	"private":      {1, 3, 6, 1, 4},
	"enterprises":  {1, 3, 6, 1, 4, 1},
	"security":     {1, 3, 6, 1, 5},
	"snmpv2":       {1, 3, 6, 1, 6},
	"snmpmodules":  {1, 3, 6, 1, 6, 3},
	"transmission": {1, 3, 6, 1, 2, 1, 10},
	"zeroDotZero":  {0, 0},
}

type oidResolver struct {
	local map[string][]parser.SubIdentifier // 本模块内已解析符号 → OID 子标识符定义
	memo  map[string][]uint32
	depth map[string]bool // 环守卫
}

// resolveSeq 子标识符序列 → 数字序列（可部分解析；nil=有名字解析不了）。
func (r *oidResolver) resolveSeq(parts []parser.SubIdentifier) []uint32 {
	out := make([]uint32, 0, len(parts))
	for _, p := range parts {
		if p.Number != nil {
			out = append(out, uint32(*p.Number))
			continue
		}
		if p.Name == nil {
			return nil
		}
		name := string(*p.Name)
		if root, ok := smiRootNames[name]; ok {
			out = append(out, root...)
			continue
		}
		loc, ok := r.resolveLocal(name)
		if !ok {
			return nil // 命名弧解析不了（跨模块名——企业号段判定放弃该节点，不猜）
		}
		out = append(out, loc...)
	}
	return out
}

// resolveLocal 本地符号解析（递归展开名→OID 定义；深度与环受守卫约束）。
func (r *oidResolver) resolveLocal(name string) ([]uint32, bool) {
	if v, ok := r.memo[name]; ok {
		return v, v != nil
	}
	if r.depth[name] {
		return nil, false
	}
	def, ok := r.local[name]
	if !ok {
		return nil, false
	}
	r.depth[name] = true
	defer delete(r.depth, name)
	out := make([]uint32, 0, len(def)+4)
	for _, p := range def {
		if p.Number != nil {
			out = append(out, uint32(*p.Number))
			continue
		}
		if p.Name == nil {
			r.memo[name] = nil
			return nil, false
		}
		sub := string(*p.Name)
		if root, ok := smiRootNames[sub]; ok {
			out = append(out, root...)
			continue
		}
		nested, ok := r.resolveLocal(sub)
		if !ok {
			r.memo[name] = nil
			return nil, false
		}
		out = append(out, nested...)
	}
	r.memo[name] = out
	return out, true
}

// ArcResult 模块级号段提取结果。
type ArcResult struct {
	Enterprises []uint32 // 检出的全部企业号段（去重升序）
	UnderMib2   bool     // 任一节点落在 1.3.6.1.2 下（标准 MIB 判据之一）
	ResolvedAny bool     // 至少一个节点 OID 全序列解析成功（无号段≠无 OID，判定留痕用）
}

func (a ArcResult) hasEnterprise() bool { return len(a.Enterprises) > 0 }

// ExtractArcs 模块 AST → 号段提取（语法解析失败的模块不给结果——调用方须先 ParseFile 成功）。
// globalNames：同轮扫描全部模块的 OID 定义符号表（跨模块命名弧解析——netSnmp 等根名定义在兄弟模块；
// 两遍扫描：第一遍收集，第二遍带表重提。nil=仅本地+SMI 根名）。
func ExtractArcs(mod *parser.Module, globalNames map[string][]parser.SubIdentifier) ArcResult {
	r := &oidResolver{local: map[string][]parser.SubIdentifier{}, memo: map[string][]uint32{}, depth: map[string]bool{}}
	for n, def := range globalNames {
		if _, isLocal := r.local[n]; !isLocal {
			r.local[n] = def
		}
	}
	// 本地符号表先行（body.Identity / body.Nodes 的 Oid 定义）
	collect := func(name string, parts []parser.SubIdentifier) {
		if name != "" {
			r.local[name] = parts
		}
	}
	if mod.Body.Identity != nil {
		collect(string(mod.Body.Identity.Name), mod.Body.Identity.Oid.SubIdentifiers)
	}
	for i := range mod.Body.Nodes {
		n := &mod.Body.Nodes[i]
		if n.Oid != nil {
			collect(string(n.Name), n.Oid.SubIdentifiers)
		} else if n.SubIdentifier != nil {
			collect(string(n.Name), []parser.SubIdentifier{{Number: n.SubIdentifier}})
		}
	}
	res := ArcResult{}
	seen := map[uint32]bool{}
	check := func(parts []parser.SubIdentifier) {
		seq := r.resolveSeq(parts)
		if seq == nil {
			return
		}
		res.ResolvedAny = true
		if len(seq) >= 7 && seq[0] == 1 && seq[1] == 3 && seq[2] == 6 && seq[3] == 1 && seq[4] == 4 && seq[5] == 1 {
			ent := seq[6]
			if !seen[ent] {
				seen[ent] = true
				res.Enterprises = append(res.Enterprises, ent)
			}
		}
		if len(seq) >= 5 && seq[0] == 1 && seq[1] == 3 && seq[2] == 6 && seq[3] == 1 && seq[4] == 2 {
			res.UnderMib2 = true
		}
	}
	if mod.Body.Identity != nil {
		check(mod.Body.Identity.Oid.SubIdentifiers)
	}
	for i := range mod.Body.Nodes {
		if mod.Body.Nodes[i].Oid != nil {
			check(mod.Body.Nodes[i].Oid.SubIdentifiers)
		}
	}
	sortU32(res.Enterprises)
	return res
}

func sortU32(s []uint32) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}

// CollectOIDDefs 模块 AST 的 OID 定义符号表（name → 子标识符序列；两遍扫描第一遍收集）。
func CollectOIDDefs(mod *parser.Module) map[string][]parser.SubIdentifier {
	out := map[string][]parser.SubIdentifier{}
	if mod.Body.Identity != nil {
		out[string(mod.Body.Identity.Name)] = mod.Body.Identity.Oid.SubIdentifiers
	}
	for i := range mod.Body.Nodes {
		n := &mod.Body.Nodes[i]
		if n.Oid != nil {
			out[string(n.Name)] = n.Oid.SubIdentifiers
		} else if n.SubIdentifier != nil {
			out[string(n.Name)] = []parser.SubIdentifier{{Number: n.SubIdentifier}}
		}
	}
	return out
}

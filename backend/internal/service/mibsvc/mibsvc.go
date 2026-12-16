// Package mibsvc —— MIB 包编译校验与 OID 树构建（A1/A2，WP-03）。
// 解析器选型（wp03-plan 定版点 2）：纯 Go SMI 解析库 gosmi v0.4.4（goproxy.cn 拉取实测成功，老平台同源语义），
// 三项编译校验（6.2.2）：①语法可解析（parser 逐文件，错误到文件/行）②IMPORTS 完整性（符号在工作集内可解析，
// 缺哪个 IMPORTS/哪个 TC 逐条点名）③对象定义可解析（登记加载后全节点遍历，未解析类型点名）。
// 残缺 MIB 禁静默放行：三项全过才 verified，带病包对 OID 树不可见（树只投影 DB verified 包 + 预设种子）。
// gosmi 注册表为进程全局态：编译加包级互斥；失败包不注册（①②先于加载）——③失败已注册的模块不进树
// （树只投影 DB verified 行对应的模块，污染模块无 DB 行不可达，注记留档）。
package mibsvc

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/sleepinggenius2/gosmi"
	"github.com/sleepinggenius2/gosmi/parser"
	"github.com/sleepinggenius2/gosmi/smi"
	"github.com/sleepinggenius2/gosmi/types"
)

// CompileError 单条失败明细（6.2.2：到文件/行/缺哪个 IMPORTS/哪个 TC）。
type CompileError struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Symbol  string `json:"symbol,omitempty"` // 缺失符号（IMPORTS 断链/未知 TC）
	Module  string `json:"module,omitempty"` // 应自哪个模块导入
	Check   string `json:"check"`            // syntax|imports|objects
	Message string `json:"message"`
}

// Report 三项校验结果（全部通过 verified=true）。
type Report struct {
	Verified bool           `json:"verified"`
	Modules  []string       `json:"modules"`          // 包内模块名（成功时=已登记加载；失败时=已解析出的名字）
	OIDCount int64          `json:"oid_count"`        // 可解析对象定义总数（节点级，含表/列/标量/identity）
	Errors   []CompileError `json:"errors,omitempty"` // 失败明细（逐条）
}

// Service MIB 工作集（路径集=预设种子目录 + 各包目录；全局注册表互斥）。
type Service struct {
	mu       sync.Mutex
	SeedDir  string // 平台预置标准 RFC MIB（backend/seed/mibs；定版点 3）
	packages []string
}

func New(seedDir string) *Service {
	s := &Service{SeedDir: seedDir}
	s.rebuildPaths()
	return s
}

// addDir 内部路径注册（幂等；Compile 目标目录与 AddPackageDir 共用）。
func (s *Service) addDir(dir string) {
	for _, p := range s.packages {
		if p == dir {
			return
		}
	}
	s.packages = append(s.packages, dir)
}

// AddPackageDir 包目录纳入工作集（POST 上传落盘后调用；重复注册幂等）。
func (s *Service) AddPackageDir(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addDir(dir)
	s.rebuildPaths()
}

// rebuildPaths smi 路径集重建（路径内的 <MODULE>.<ext> 可被按名加载——文件名 discipline 见 Compile）。
func (s *Service) rebuildPaths() {
	dirs := []string{s.SeedDir}
	dirs = append(dirs, s.packages...)
	good := dirs[:0]
	for _, d := range dirs {
		if st, err := os.Stat(d); err == nil && st.IsDir() {
			good = append(good, d)
		}
	}
	smi.Init() // 显式初始化（smi.SetPath 无内建 init——先于任何 SetPath 调用；gosmi v0.4.4）
	smi.SetPath(strings.Join(good, string(filepath.ListSeparator)))
}

// parsedModule 单文件语法解析产物（②的符号表基础 + INDEX 定义来源 + ③ CHOICE 放行依据）。
type parsedModule struct {
	name        string
	file        string
	nodeName    map[string]bool           // 模块内定义的对象/节点名
	typeName    map[string]bool           // 模块内定义的类型/TC 名
	rowIndex    map[string][]TreeIndexCol // 行对象名 → INDEX 逐段（6.3.6.5 含 IMPLIED）
	nodeSyntax  map[string]string         // 对象名 → 声明 SYNTAX 类型名（gosmi 节点 Type 为空时的 AST 回查依据）
	choiceNames map[string]bool           // 模块内定义的 CHOICE 类型名（gosmi 加载器不注册 CHOICE——③放行白名单依据）
	imports     []struct {
		symbols []string
		from    string
		line    int
	}
}

// TreeIndexCol INDEX 段（列名 + IMPLIED 标记）。
type TreeIndexCol struct {
	Name    string `json:"name"`
	Implied bool   `json:"implied,omitempty"`
}

// Compile 三项编译校验（目录内全部 .txt/.mib 文件为一个包）。
// 通过时文件已被改名为 <MODULE>.<ext>（按名加载 discipline；改名失败如实报错不静默）。
func (s *Service) Compile(dir string) *Report {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.addDir(dir) // 编译目标目录入路径集（按名加载要求；幂等）
	s.rebuildPaths()
	rep := &Report{Verified: true}

	files, err := mibFiles(dir)
	if err != nil {
		return fail(rep, CompileError{File: dir, Check: "syntax", Message: err.Error()})
	}
	if len(files) == 0 {
		return fail(rep, CompileError{File: dir, Check: "syntax", Message: "包内无 .txt/.mib 文件"})
	}

	// ① 语法校验（逐文件解析，错误到文件/行）
	parsed := make([]*parsedModule, 0, len(files))
	for _, f := range files {
		mod, err := parser.ParseFile(f)
		if err != nil || mod == nil {
			msg := fmt.Sprint(err)
			line := 0
			// participle 语法错误位置内嵌于消息（"file:23:5: unexpected …"）——提取行号出参
			for i, seg := range strings.Split(msg, ":") {
				if i >= 2 {
					if n, e := strconv.Atoi(strings.TrimSpace(seg)); e == nil {
						line = n
						break
					}
				}
			}
			rep.Verified = false
			rep.Errors = append(rep.Errors, CompileError{File: filepath.Base(f), Line: line, Check: "syntax", Message: msg})
			continue
		}
		pm := &parsedModule{name: string(mod.Name), file: filepath.Base(f),
			nodeName: map[string]bool{}, typeName: map[string]bool{}, rowIndex: map[string][]TreeIndexCol{},
			nodeSyntax: map[string]string{}, choiceNames: map[string]bool{}}
		collectDefs(mod, pm)
		parsed = append(parsed, pm)
	}
	if !rep.Verified {
		return rep
	}

	// ② IMPORTS 完整性（符号在工作集内可解析：本包其他模块已定义 ∨ 注册表已加载）
	localNames := map[string]string{} // 符号 → 定义所在模块名
	choiceNames := map[string]bool{}  // 包内 CHOICE 类型名全集（③放行依据：gosmi 加载器不注册 CHOICE 类型）
	for _, pm := range parsed {
		for n := range pm.nodeName {
			localNames[n] = pm.name
		}
		for n := range pm.typeName {
			localNames[n] = pm.name
		}
		for n := range pm.choiceNames {
			choiceNames[n] = true
		}
	}
	for _, pm := range parsed {
		for _, imp := range pm.imports {
			for _, sym := range imp.symbols {
				if owner, ok := localNames[sym]; ok && owner != pm.name {
					continue // 本包内定义
				}
				if importResolvable(sym, imp.from) {
					continue // 注册表已加载模块内可解析
				}
				rep.Verified = false
				rep.Errors = append(rep.Errors, CompileError{File: pm.file, Line: imp.line, Symbol: sym,
					Module: imp.from, Check: "imports",
					Message: fmt.Sprintf("符号 %s 自模块 %s 导入但工作集内不可解析（缺该模块或该模块缺此定义）", sym, imp.from)})
			}
		}
	}
	if !rep.Verified {
		return rep
	}

	// 文件名 discipline：改名 <MODULE>.<ext>（按名加载要求；解析已全过，改名安全）
	for _, pm := range parsed {
		old := filepath.Join(dir, pm.file)
		ext := filepath.Ext(pm.file)
		if ext == "" {
			ext = ".txt"
		}
		neu := filepath.Join(dir, pm.name+ext)
		if neu != old {
			if err := os.Rename(old, neu); err != nil {
				return fail(rep, CompileError{File: pm.file, Check: "syntax", Message: "模块名改名失败: " + err.Error()})
			}
		}
	}

	// ③ 对象定义可解析（登记加载 + 逐对象 AST↔登记对账；未解析 TC/类型点名）
	// 逐对象以 AST 定义名回查登记表：gosmi 对坏模块会静默降级（GetNodes 空集/类型 nil），
	// 以 AST 为底账逐名核对才能点名到具体对象（实测发现即修：全节点遍历对坏 TC 模块返回 0 节点）。
	for _, pm := range parsed {
		loaded, err := gosmi.LoadModule(pm.name)
		if err != nil || loaded == "" {
			rep.Verified = false
			rep.Errors = append(rep.Errors, CompileError{File: pm.file, Check: "objects",
				Message: fmt.Sprintf("模块 %s 登记加载失败: %v", pm.name, err)})
			continue
		}
		mod, err := gosmi.GetModule(pm.name)
		if err != nil {
			rep.Verified = false
			rep.Errors = append(rep.Errors, CompileError{File: pm.file, Check: "objects",
				Message: fmt.Sprintf("模块 %s 回读失败: %v", pm.name, err)})
			continue
		}
		resolved := 0
		oidOwner := map[string]string{} // 本模块内 OID → 首个占用符号（重复登记检测，P1-6 实证补）
		for name := range pm.nodeName {
			n, err := mod.GetNode(name)
			if err != nil {
				rep.Verified = false
				rep.Errors = append(rep.Errors, CompileError{File: pm.file, Symbol: name, Check: "objects",
					Message: fmt.Sprintf("对象 %s 不可解析加载（定义残缺或依赖断链）", name)})
				continue
			}
			resolved++
			rep.OIDCount++
			// 重复 OID 登记：同模块内两个符号共用同一 OID——SMI 禁止，原先静默放行
			// （oid_count 照计、OID 树后写覆盖），在此点名判败（P1-6 脏样本实证）。
			if len(n.Oid) > 0 {
				oidStr := n.Oid.String()
				if prev, dup := oidOwner[oidStr]; dup && prev != name {
					rep.Verified = false
					rep.Errors = append(rep.Errors, CompileError{File: pm.file, Symbol: name, Check: "objects",
						Message: fmt.Sprintf("对象 %s 与 %s 在模块 %s 内共用同一 OID %s（重复登记，SMI 禁止）", name, prev, pm.name, oidStr)})
				} else {
					oidOwner[oidStr] = name
				}
			}
			// 未解析类型点名：只查标量/列（组/合规/通知/identity 节点无 SYNTAX 属正常形态；
			// 表/行 not-accessible 同样无类型）。gosmi 加载器对 CHOICE 语法不挂节点 Type（实测
			// RFC1155-SMI NetworkAddress / SNMPv2-SMI ObjectSyntax，GetNode/GetType 均查无——README
			// 「gosmi 解析器局限」在案）——声明 SYNTAX 名为包内可解析 CHOICE 类型时如实放行（AST 层
			// 已定义、OID 语义在位，非 TC 缺失非 IMPORTS 断链）；其余仍逐一点名不涂绿。
			if n.Type == nil && (n.Kind == types.NodeScalar || n.Kind == types.NodeColumn) {
				if syn := pm.nodeSyntax[name]; syn == "" || !choiceNames[syn] {
					rep.Verified = false
					rep.Errors = append(rep.Errors, CompileError{File: pm.file, Symbol: name, Check: "objects",
						Message: fmt.Sprintf("对象 %s 类型不可解析（TC 缺失或 IMPORTS 断链）", name)})
				}
			}
		}
		if resolved == 0 && len(pm.nodeName) > 0 {
			rep.Verified = false
			rep.Errors = append(rep.Errors, CompileError{File: pm.file, Check: "objects",
				Message: fmt.Sprintf("模块 %s 对象定义 %d 项全部不可解析加载", pm.name, len(pm.nodeName))})
		}
		rep.Modules = append(rep.Modules, pm.name)
	}
	if !rep.Verified {
		return rep
	}
	sort.Strings(rep.Modules)
	return rep
}

// fail 单错误短路失败。
func fail(rep *Report, e CompileError) *Report {
	rep.Verified = false
	rep.Errors = append(rep.Errors, e)
	return rep
}

func mibFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".txt" || ext == ".mib" || ext == ".my" || ext == ".mi2" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out, nil
}

// collectDefs 提取模块内定义符号、IMPORTS 与行对象 INDEX 定义（②符号表 + 树 INDEX 来源）。
func collectDefs(mod *parser.Module, pm *parsedModule) {
	body := mod.Body
	for _, imp := range body.Imports {
		pm.imports = append(pm.imports, struct {
			symbols []string
			from    string
			line    int
		}{symbols: identNames(imp.Names), from: string(imp.Module), line: imp.Pos.Line})
	}
	if body.Identity != nil {
		pm.nodeName[string(body.Identity.Name)] = true
	}
	for i := range body.Nodes {
		n := &body.Nodes[i]
		if n.ObjectType != nil {
			pm.nodeName[string(n.Name)] = true
			// 声明 SYNTAX 类型名（③ gosmi 节点 Type 为空时回查 AST——CHOICE 语法 gosmi 不挂节点 Type）
			if n.ObjectType.Syntax.Type != nil {
				pm.nodeSyntax[string(n.Name)] = string(n.ObjectType.Syntax.Type.Name)
			}
			// 行对象的 INDEX 定义（INDEX 出现在 ROW 上——6.3.6.5 逐段展示含 IMPLIED 的数据源）
			if len(n.ObjectType.Index) > 0 {
				cols := make([]TreeIndexCol, 0, len(n.ObjectType.Index))
				for _, ix := range n.ObjectType.Index {
					cols = append(cols, TreeIndexCol{Name: string(ix.Name), Implied: ix.Implied})
				}
				pm.rowIndex[string(n.Name)] = cols
			}
		} else if n.ObjectIdentity != nil || n.NotificationType != nil || n.ObjectGroup != nil ||
			n.NotificationGroup != nil || n.ModuleCompliance != nil || n.AgentCapabilities != nil {
			pm.nodeName[string(n.Name)] = true
		} else {
			pm.typeName[string(n.Name)] = true
		}
	}
	for _, t := range body.Types {
		pm.typeName[string(t.Name)] = true
		// CHOICE 类型名（gosmi 加载器不注册 CHOICE——③放行依据；NetworkAddress/ObjectSyntax 即此形态）
		if t.Sequence != nil && t.Sequence.Type == parser.SequenceTypeChoice {
			pm.choiceNames[string(t.Name)] = true
		}
	}
}

func identNames(ids []types.SmiIdentifier) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(id))
	}
	return out
}

// smiMacros SMI 语言宏（RFC 2578 SMIv2 / RFC 1212·1215 SMIv1——语言级关键字，非注册表数据；
// gosmi 的节点/类型查询不含宏，IMPORTS 断链判定对宏名放行）。
var smiMacros = map[string]bool{
	"MODULE-IDENTITY": true, "OBJECT-IDENTITY": true, "OBJECT-TYPE": true, "NOTIFICATION-TYPE": true,
	"TEXTUAL-CONVENTION": true, "OBJECT-GROUP": true, "NOTIFICATION-GROUP": true,
	"MODULE-COMPLIANCE": true, "BITS": true, "AGENT-CAPABILITIES": true, "TRAP-TYPE": true,
}

// importResolvable 工作集内可解析性：被导入模块按名加载（文件在路径集内即可加载——预设种子/包目录），
// 且（符号是该模块节点 ∨ 该模块类型 ∨ SMI 语言宏）。加载失败=工作集缺该模块 → 不可解析（②点名）。
func importResolvable(symbol, fromModule string) bool {
	if smiMacros[symbol] {
		return true
	}
	if !gosmi.IsLoaded(fromModule) {
		if _, err := gosmi.LoadModule(fromModule); err != nil {
			return false
		}
	}
	mod, err := gosmi.GetModule(fromModule)
	if err != nil {
		return false
	}
	if _, err := mod.GetNode(symbol); err == nil {
		return true
	}
	if _, err := mod.GetType(symbol); err == nil {
		return true
	}
	return false
}

// ---- OID 树投影（A2）----

// TreeNode 树节点出参（黑名单标记由 api 层以 configgen 预言机补齐——本层不复制黑名单数据）。
type TreeNode struct {
	OID         string           `json:"oid"`
	Name        string           `json:"name"`
	Kind        string           `json:"kind"` // scalar|table|row|column|identity|notification|group|agent
	Access      string           `json:"access"`
	Syntax      string           `json:"syntax"` // 类型名<基型>（如 RowStatus<Integer32>）
	Unit        string           `json:"unit,omitempty"`
	Index       []string         `json:"index,omitempty"`       // 表 INDEX 列名（逐段）
	Implied     bool             `json:"implied,omitempty"`     // IMPLIED 变长末段
	Enum        map[int64]string `json:"enum,omitempty"`        // 枚举值域
	Description string           `json:"description,omitempty"` // 首段（截 200 字）
	Ranges      string           `json:"ranges,omitempty"`
	// 展示层叠加标记（由 api 层注入：黑名单=configgen 预言机；勾选=设备 oid_selections）
	Blacklist       string  `json:"blacklist,omitempty"`        // 黑名单拦截理由（空=不在黑名单）
	Selected        bool    `json:"selected,omitempty"`         // 设备勾选状态
	SelectionSource *string `json:"selection_source,omitempty"` // 出处（vendor_mib|rfc|measured）
	SelectionVerify *string `json:"selection_verify,omitempty"` // verified|pending
}

// ModuleInfo 模块行（树源；package 元数据由 api 层从 DB 注入）。
type ModuleInfo struct {
	Name     string
	OIDCount int
}

// PresetModules 预设种子目录内模块名（文件名 discipline：seed 内文件已按 <MODULE>.txt 命名）。
func (s *Service) PresetModules() ([]string, error) {
	files, err := mibFiles(s.SeedDir)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, f := range files {
		mod, err := parser.ParseFile(f)
		if err != nil || mod == nil {
			continue // 预设种子残缺不静默放行——留待登记修复（种子由迁移纪律管理，README 逐包登记）
		}
		out = append(out, string(mod.Name))
	}
	sort.Strings(out)
	return out, nil
}

// PackageModules 包目录内模块名（只解析不登记——树构建前先要知道名字）。
func (s *Service) PackageModules(dir string) ([]string, error) {
	files, err := mibFiles(dir)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, f := range files {
		mod, err := parser.ParseFile(f)
		if err != nil || mod == nil {
			continue
		}
		out = append(out, string(mod.Name))
	}
	return out, nil
}

// LoadModule 按名登记加载（幂等：已加载直接回读）；返回模块对象树。
func (s *Service) LoadModule(name string) (gosmi.SmiModule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rebuildPaths()
	if gosmi.IsLoaded(name) {
		return gosmi.GetModule(name)
	}
	if _, err := gosmi.LoadModule(name); err != nil {
		return gosmi.SmiModule{}, err
	}
	return gosmi.GetModule(name)
}

// ParseIndexInfo 目录内全部文件的行对象 INDEX 定义（表节点逐段展示的数据源；gosmi 表级 INDEX
// 列清单未在公开 API 暴露，从已过语法校验的 AST 提取——INDEX 声明在 ROW 对象上，6.3.6.5）。
func (s *Service) ParseIndexInfo(dir string) map[string][]TreeIndexCol {
	out := map[string][]TreeIndexCol{}
	files, err := mibFiles(dir)
	if err != nil {
		return out
	}
	for _, f := range files {
		mod, err := parser.ParseFile(f)
		if err != nil || mod == nil {
			continue
		}
		pm := &parsedModule{nodeName: map[string]bool{}, typeName: map[string]bool{}, rowIndex: map[string][]TreeIndexCol{},
			nodeSyntax: map[string]string{}, choiceNames: map[string]bool{}}
		collectDefs(mod, pm)
		for row, cols := range pm.rowIndex {
			out[row] = cols
		}
	}
	return out
}

// BuildTree 模块全节点树（identity 起点展开；含 INDEX/枚举/量纲；indexInfo=ParseIndexInfo 产物）。
func BuildTree(mod gosmi.SmiModule, indexInfo map[string][]TreeIndexCol) []TreeNode {
	nodes := mod.GetNodes()
	out := make([]TreeNode, 0, len(nodes))
	for _, n := range nodes {
		tn := TreeNode{
			OID:    n.RenderNumeric(),
			Name:   n.Name,
			Kind:   nodeKind(n.Kind),
			Access: n.Access.String(),
		}
		if n.Type != nil {
			tn.Syntax = n.Type.Name
			if base := n.Type.BaseType.String(); base != "" && base != n.Type.Name {
				tn.Syntax = fmt.Sprintf("%s<%s>", n.Type.Name, base)
			}
			tn.Unit = n.Type.Units
			if n.Type.Enum != nil && len(n.Type.Enum.Values) > 0 {
				tn.Enum = map[int64]string{}
				for _, e := range n.Type.Enum.Values {
					tn.Enum[e.Value] = e.Name
				}
			}
			if len(n.Type.Ranges) > 0 {
				parts := make([]string, 0, len(n.Type.Ranges))
				for _, r := range n.Type.Ranges {
					parts = append(parts, fmt.Sprintf("%d..%d", r.MinValue, r.MaxValue))
				}
				tn.Ranges = strings.Join(parts, ",")
			}
		}
		if d := n.Description; d != "" {
			d = strings.Join(strings.Fields(d), " ")
			if len(d) > 200 {
				d = d[:200] + "…"
			}
			tn.Description = d
		}
		// 表/行节点：INDEX 列逐段（6.3.6.5：INDEX 定义逐段展示含 IMPLIED——INDEX 声明在 ROW 上）
		if n.Kind == types.NodeRow {
			if cols, ok := indexInfo[n.Name]; ok {
				for _, c := range cols {
					tn.Index = append(tn.Index, c.Name)
				}
				if len(cols) > 0 && cols[len(cols)-1].Implied {
					tn.Implied = true
				}
			}
		}
		out = append(out, tn)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].OID < out[j].OID })
	return out
}

func nodeKind(k types.NodeKind) string {
	switch k {
	case types.NodeNode:
		return "node"
	case types.NodeScalar:
		return "scalar"
	case types.NodeTable:
		return "table"
	case types.NodeRow:
		return "row"
	case types.NodeColumn:
		return "column"
	case types.NodeNotification:
		return "notification"
	case types.NodeGroup:
		return "group"
	case types.NodeCompliance:
		return "compliance"
	case types.NodeCapabilities:
		return "capabilities"
	default:
		return strings.ToLower(k.String())
	}
}

// BuildModuleTree 按名加载模块并构建节点树（加载幂等；模块名须来自 verified 包或预设种子——调用方把关）。
// 返回 (树, 是否找到, 错误)。
func (s *Service) BuildModuleTree(name string, indexInfo map[string][]TreeIndexCol) ([]TreeNode, bool, error) {
	mod, err := s.LoadModule(name)
	if err != nil {
		return nil, false, err
	}
	return BuildTree(mod, indexInfo), true, nil
}

// Children 单层子节点懒加载（change-017 P1；SPEC 6.2.8）：返回 module 内 parentOID 的直接子节点
// （父=OID 去尾段恰为 parentOID）；parentOID 空=模块根节点列表（模块内无父节点者）。
// 节点结构与 BuildTree 同构（同 TreeNode）；模块须已加载（verified 包/预设种子——调用方闸门）。
func (s *Service) Children(name string, parentOID string) ([]TreeNode, error) {
	mod, err := s.LoadModule(name)
	if err != nil {
		return nil, err
	}
	all := BuildTree(mod, nil)
	set := make(map[string]bool, len(all))
	for _, n := range all {
		set[n.OID] = true
	}
	out := []TreeNode{}
	for _, n := range all {
		if parentOID == "" {
			// 模块根：父 OID 不在模块节点集内
			if i := strings.LastIndexByte(n.OID, '.'); i < 0 || !set[n.OID[:i]] {
				out = append(out, n)
			}
			continue
		}
		if i := strings.LastIndexByte(n.OID, '.'); i > 0 && n.OID[:i] == parentOID {
			out = append(out, n)
		}
	}
	return out, nil
}

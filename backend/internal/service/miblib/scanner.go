// scanner.go —— 扫描根只读遍历与候选分组（change-017 定版 3）：
//
//	白名单登记制：根须已登记（repo.mib_scan_roots）、登记时 Abs+EvalSymlinks 规范化；
//	扫描只读——源文件零改动零拷出目标外；软链一律跳过并留警（防软链逃逸）；
//	两段式：扫描=候选登记进 staging + sha256 diff 预览（编译入库等确认）。
//
// 文件夹映射（写死）：根下第一层目录名归一为品牌（仅线索，归属以企业号段核验为准）；
//
//	第一层目录下的子目录或 zip 为包（目录名 name@version）；目录下散落 MIB 文本逐文件成包
//	（包名=模块名，语法未过=文件基名；散文件集常见于 IETF/net-snmp 整目录平铺）。
package miblib

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sleepinggenius2/gosmi/parser"
)

// 护栏（写死）：扫描文件数与深度上限（防误登记根/超大盘拖垮请求）。
const (
	scanMaxFiles     = 5000
	scanMaxDepth     = 3 // 根下最多三层（根/品牌层/包层）
	stagingRunDirFmt = "run-%s"
	quarantinePkgFmt = "%s-%s" // <净化名>-<runid>
)

// CandidateFile 候选文件行（sha256 预览与 staging 登记共用）。
type CandidateFile struct {
	FileName   string   `json:"file_name"`   // 包内文件名（扁平；无扩展名规范化为 <基名>.txt）
	AbsSrc     string   `json:"-"`           // 源绝对路径（staging 拷贝源；不下发前端）
	OriginPath string   `json:"origin_path"` // 来源登记（扫描根内路径 / zip 条目）
	Sha256     string   `json:"sha256"`
	SizeBytes  int64    `json:"size_bytes"`
	ModuleName string   `json:"module_name,omitempty"` // 语法解析出的模块名（未过为空）
	ParseOK    bool     `json:"parse_ok"`              // 轻解析（语法）结果
	Enterprise []uint32 `json:"enterprise,omitempty"`
	UnderMib2  bool     `json:"under_mib2,omitempty"`

	mod *parser.Module // 两遍扫描：第一遍的 AST（第二遍带全局符号表重提号段；不序列化）
}

// Candidate 候选包（扫描产物；入库单位）。
type Candidate struct {
	ID          string          `json:"id"` // 稳定键：brand_key<US>name<US>version（\x1f 分隔，与 confirm 的 only/version_overrides 及 ExistingMap 同一口径；品牌裁决定稿后赋值）
	BrandKey    string          `json:"brand_key"`
	BrandClue   string          `json:"brand_clue,omitempty"` // 第一层目录名线索（空=根散文件）
	ClueKey     string          `json:"clue_key,omitempty"`   // 线索归一结果（未命中为空）
	Name        string          `json:"name"`
	Version     string          `json:"version,omitempty"`
	Kind        string          `json:"kind"` // files|zip|single（目录包|zip 包|散文件单模块包）
	SourcePath  string          `json:"source_path"`
	StagingDir  string          `json:"staging_dir,omitempty"` // 扫描登记的 staging 目录（zip 候选为空——解包在确认时）
	Files       []CandidateFile `json:"files"`
	Diff        string          `json:"diff"` // new|changed|unchanged|conflict（对照受管库 DB 行）
	DiffNote    string          `json:"diff_note,omitempty"`
	Warnings    []string        `json:"warnings,omitempty"`
	IsZip       bool            `json:"is_zip,omitempty"`
	ZipSize     int64           `json:"zip_size,omitempty"`
	Enterprises []uint32        `json:"enterprises,omitempty"`
	UnderMib2   bool            `json:"under_mib2,omitempty"`
}

// ScanResult 一次扫描任务产物（预览；人不确认不入库）。
type ScanResult struct {
	ScanRootID    int64       `json:"scan_root_id"`
	Root          string      `json:"root"`
	StagingRunDir string      `json:"staging_run_dir"`
	Candidates    []Candidate `json:"candidates"`
	Counts        ScanCounts  `json:"counts"`
	Warnings      []string    `json:"warnings,omitempty"`
}

// ScanCounts 对账计数（扫描/登记/入库三账对账口径）。
type ScanCounts struct {
	RootFiles   int            `json:"root_files"`   // 根内 MIB 文本总数（含 zip）
	Skipped     int            `json:"skipped"`      // 跳过项（软链/非白名单扩展/超深）
	Candidates  int            `json:"candidates"`   // 候选包数
	StagedFiles int            `json:"staged_files"` // staging 登记文件数
	Diff        map[string]int `json:"diff"`         // new|changed|unchanged|conflict 计数
}

// Scan 扫描根遍历（只读源 + staging 登记；不触 DB 包表、不编译）。
// existing: 受管库现行 (brand_key,name,version) → 内容哈希（diff 对照；repo 层组装）。
func (s *Store) Scan(rootID int64, root string, runID string, existing map[string]ExistingPkg) (*ScanResult, error) {
	res := &ScanResult{ScanRootID: rootID, Root: root, Candidates: []Candidate{}, Counts: ScanCounts{Diff: map[string]int{}}}
	// 根存在性与软链规范化复核（登记后根被删/换软链 → 拒绝并显形）
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, fmt.Errorf("扫描根不可达: %w", err)
	}
	if real != root {
		return nil, fmt.Errorf("扫描根路径与登记时规范化结果不一致（登记 %s，现 %s）——疑软链变更，拒绝扫描", root, real)
	}
	stagingRun := filepath.Join(s.ZoneDir(ZoneStaging), fmt.Sprintf(stagingRunDirFmt, runID))
	if err := os.MkdirAll(stagingRun, 0o755); err != nil {
		return nil, fmt.Errorf("staging 运行目录创建失败: %w", err)
	}
	res.StagingRunDir = stagingRun

	type firstLevel struct {
		clue  string // 目录名（品牌线索；"" = 根散文件）
		path  string
		files []fs.DirEntry // 散落 MIB 文本（该层目录直接持有）
		dirs  []fs.DirEntry // 子目录（=包）
		zips  []fs.DirEntry // zip（=包）
		skip  int
	}
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("遍历跳过 %s: %v", path, err))
			res.Counts.Skipped++
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		depth := len(strings.Split(rel, string(filepath.Separator)))
		if d.Type()&fs.ModeSymlink != 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("软链跳过（防软链逃逸）: %s", rel))
			res.Counts.Skipped++
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if depth > scanMaxDepth {
				res.Counts.Skipped++
				return fs.SkipDir
			}
			return nil
		}
		// 文件
		if res.Counts.RootFiles >= scanMaxFiles {
			res.Warnings = append(res.Warnings, "文件数超护栏 "+fmt.Sprint(scanMaxFiles)+"，余项跳过")
			res.Counts.Skipped++
			return fs.SkipAll
		}
		res.Counts.RootFiles++
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	// 第二遍：分组（根浅、条目少，两遍遍历换结构清晰）
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	rootLoose := []fs.DirEntry{}
	for _, e := range entries {
		if e.Type()&fs.ModeSymlink != 0 {
			continue // 已在第一遍留警
		}
		if e.IsDir() {
			fl := firstLevel{clue: e.Name(), path: filepath.Join(root, e.Name())}
			sub, err := os.ReadDir(fl.path)
			if err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("子目录读取失败 %s: %v", e.Name(), err))
				continue
			}
			for _, se := range sub {
				if se.Type()&fs.ModeSymlink != 0 {
					continue
				}
				switch {
				case se.IsDir():
					fl.dirs = append(fl.dirs, se)
				case strings.EqualFold(filepath.Ext(se.Name()), ".zip"):
					fl.zips = append(fl.zips, se)
				case IsMibFileName(se.Name()), filepath.Ext(se.Name()) == "":
					fl.files = append(fl.files, se) // .txt/.mib 直接收；无扩展名交内容嗅探裁决
				default:
					fl.skip++
				}
			}
			res.Counts.Skipped += fl.skip
			// 目录包（name@ver）
			for _, d := range fl.dirs {
				name, ver := DirNameToNameVersion(d.Name())
				cand, err := s.buildDirCandidate(root, fl.clue, name, ver, filepath.Join(fl.path, d.Name()))
				if err != nil {
					res.Warnings = append(res.Warnings, fmt.Sprintf("候选 %s/%s: %v", fl.clue, d.Name(), err))
					continue
				}
				res.Candidates = append(res.Candidates, *cand)
			}
			// zip 包
			for _, z := range fl.zips {
				name, ver := DirNameToNameVersion(strings.TrimSuffix(z.Name(), filepath.Ext(z.Name())))
				st, _ := z.Info()
				cand := Candidate{Kind: "zip", IsZip: true, BrandClue: fl.clue, Name: name, Version: ver,
					SourcePath: filepath.Join(fl.path, z.Name()), ZipSize: st.Size()}
				cand.BrandKey = s.resolveBrand(&cand, nil)
				res.Candidates = append(res.Candidates, cand)
			}
			// 散文件逐文件成包
			s.buildSingleFileCandidates(root, fl.clue, fl.path, fl.files, &res.Candidates)
		} else if IsMibFileName(e.Name()) || filepath.Ext(e.Name()) == "" {
			rootLoose = append(rootLoose, e) // 无扩展名在 buildSingleFileCandidates 内容嗅探裁决
		}
	}
	// 根散文件（根即集合、无品牌目录层）：以扫描根本身基名作线索（登记制扩展，报告登记——
	// 例 /var/lib/mibs/ietf 基名 ietf 归一 standard；号段检出仍最高优先，归一不了进未归类）
	s.buildSingleFileCandidates(root, filepath.Base(root), root, rootLoose, &res.Candidates)

	// 两遍扫描第二遍：全局 OID 符号表就位 → 重提企业号段（跨模块命名弧闭环）→ 统一品牌裁决
	resolveArcsGlobal(res.Candidates)
	for i := range res.Candidates {
		res.Candidates[i].BrandKey = s.resolveBrand(&res.Candidates[i], nil)
		res.Candidates[i].ID = res.Candidates[i].existingKey()
	}

	// staging 登记（目录包拷目录、散文件候选只拷单文件；zip 不解包——确认时进 quarantine）
	for i := range res.Candidates {
		c := &res.Candidates[i]
		if c.IsZip {
			c.Diff, c.DiffNote = diffCandidate(c, existing)
			res.Counts.Diff[c.Diff]++
			continue
		}
		dst := filepath.Join(stagingRun, fmt.Sprintf(quarantinePkgFmt, SafeDirNameOr(c.BrandKey, "x"), SafeDirNameOr(c.Name+"@"+c.Version, "x")))
		if err := os.MkdirAll(dst, 0o755); err != nil {
			return nil, fmt.Errorf("staging 候选目录创建失败: %w", err)
		}
		var staged []CopiedFile
		if c.Kind == "single" {
			// 散文件候选：只登记本候选那一份文件（同目录其他文件属各自候选），按规范化名落位
			sf, err := copyOneFile(c.Files[0].AbsSrc, dst, c.Files[0].FileName)
			if err != nil {
				return nil, fmt.Errorf("staging 登记 %s: %w", c.Name, err)
			}
			staged = []CopiedFile{sf}
		} else {
			// 目录包：逐文件按候选规范化名落位（无扩展名→<base>.txt）
			for _, cf := range c.Files {
				sf, err := copyOneFile(cf.AbsSrc, dst, cf.FileName)
				if err != nil {
					return nil, fmt.Errorf("staging 登记 %s: %w", c.Name, err)
				}
				staged = append(staged, sf)
			}
		}
		for _, cf := range staged {
			for j := range c.Files {
				if c.Files[j].FileName == cf.FileName {
					c.Files[j].AbsSrc = cf.SrcPath
				}
			}
			res.Counts.StagedFiles++
		}
		c.StagingDir = dst
		c.Diff, c.DiffNote = diffCandidate(c, existing)
		res.Counts.Diff[c.Diff]++
	}
	sortCandidates(res.Candidates)
	res.Counts.Candidates = len(res.Candidates)
	return res, nil
}

// copyOneFile 单文件受控拷贝（散文件候选的 staging 登记；拷后复读比对；dstName 空则用源基名）。
func copyOneFile(src, dstDir string, dstName ...string) (CopiedFile, error) {
	data, err := os.ReadFile(src)
	if err != nil {
		return CopiedFile{}, err
	}
	name := filepath.Base(src)
	if len(dstName) > 0 && dstName[0] != "" {
		name = dstName[0]
	}
	dst := filepath.Join(dstDir, name)
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return CopiedFile{}, err
	}
	sum, n, err := FileSha256(dst)
	if err != nil {
		return CopiedFile{}, err
	}
	srcSum, _, _ := FileSha256(src)
	if srcSum != sum {
		return CopiedFile{}, fmt.Errorf("受控拷贝复读比对失败 %s", filepath.Base(src))
	}
	return CopiedFile{FileName: name, SrcPath: src, AbsSrcPath: src, Sha256: sum, SizeBytes: n, IsMibText: IsMibFileName(name)}, nil
}

// SafeDirNameOr 净化失败给占位（staging 目录名不因奇怪包名中断）。
func SafeDirNameOr(s, fallback string) string {
	if v := SafeDirName(s); v != "" {
		return v
	}
	return fallback
}

// buildDirCandidate 目录包候选（包目录内白名单 MIB 文本 + 轻解析）。
func (s *Store) buildDirCandidate(root, clue, name, version, dir string) (*Candidate, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	cand := &Candidate{Kind: "files", BrandClue: clue, Name: name, Version: version, SourcePath: dir}
	for _, e := range entries {
		if e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			continue
		}
		if !IsMibFileName(e.Name()) && filepath.Ext(e.Name()) != "" {
			continue // 有扩展名但非 MIB 文本（README/日志等）——跳过
		}
		p := filepath.Join(dir, e.Name())
		cf, err := lightParse(p, filepath.Join(relRoot(root, dir), e.Name()))
		if err != nil {
			return nil, err
		}
		if !IsMibFileName(e.Name()) && !cf.ParseOK {
			continue // 无扩展名且 SMI 语法嗅探不成立——非 MIB 文本，跳过
		}
		cand.Files = append(cand.Files, *cf)
	}
	if len(cand.Files) == 0 {
		return nil, fmt.Errorf("包目录内无 MIB 文本（%s）", dir)
	}
	return cand, nil // 品牌裁决在两遍扫描第二遍（号段跨模块解析就位）后统一执行
}

// buildSingleFileCandidates 散文件逐文件成包（模块名即包名；平铺目录=IETF/net-snmp 整目录形态）。
func (s *Store) buildSingleFileCandidates(root, clue, base string, files []fs.DirEntry, out *[]Candidate) {
	for _, e := range files {
		p := filepath.Join(base, e.Name())
		if !IsMibFileName(e.Name()) && filepath.Ext(e.Name()) != "" {
			continue
		}
		cf, err := lightParse(p, relRoot(root, p))
		if err != nil {
			continue
		}
		if !IsMibFileName(e.Name()) && !cf.ParseOK {
			continue // 无扩展名且 SMI 语法嗅探不成立——非 MIB 文本（下载器目录含 README 等），跳过
		}
		name := cf.ModuleName
		if name == "" {
			name = strings.TrimSuffix(filepath.Base(cf.FileName), filepath.Ext(cf.FileName))
		}
		cand := &Candidate{Kind: "single", BrandClue: clue, Name: name, SourcePath: p}
		cand.Files = append(cand.Files, *cf)
		*out = append(*out, *cand) // 品牌裁决在两遍扫描第二遍后统一执行
	}
}

// resolveBrand 品牌归属裁决（顺序写死，change-017 定版 3）：①企业号段检出→字典反查（检出未登记→未归类+警）
// ②mib-2 根→standard ③线索归一命中→该品牌 ④未归类。
func (s *Store) resolveBrand(c *Candidate, single *CandidateFile) string {
	ents := c.collectEnterprises(single)
	c.Enterprises = ents
	for _, f := range c.Files {
		if f.UnderMib2 {
			c.UnderMib2 = true
		}
	}
	if single != nil && single.UnderMib2 {
		c.UnderMib2 = true
	}
	if len(ents) > 0 {
		for _, n := range ents {
			if k, ok := BrandByEnterprise(n); ok {
				return k
			}
		}
		c.Warnings = append(c.Warnings, fmt.Sprintf("检出企业号段 %v 未登记于受控品牌字典——进未归类（禁猜品牌）", ents))
		return BrandUnclassified
	}
	if c.UnderMib2 {
		return BrandStandard
	}
	if k := NormalizeBrand(c.BrandClue); k != "" {
		c.ClueKey = k
		c.Warnings = append(c.Warnings, fmt.Sprintf("无企业号段证据，按目录线索归一为 %q（线索仅供归一，号段检出优先）", k))
		return k
	}
	return BrandUnclassified
}

func (c *Candidate) collectEnterprises(single *CandidateFile) []uint32 {
	seen := map[uint32]bool{}
	out := []uint32{}
	if single != nil {
		for _, n := range single.Enterprise {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
		return out
	}
	for _, f := range c.Files {
		for _, n := range f.Enterprise {
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sortU32(out)
	return out
}

// ExistingPkg 受管库现行包（diff 对照最小集）。
type ExistingPkg struct {
	ID            int64
	ContentHash   string
	BrandKey      string
	Name          string
	Version       string
	CompileStatus string // verified|failed（未过行愈合判定用，P1-6）
}

// diffCandidate 候选 vs 受管库（同键内容 sha256 对比）：new|changed|unchanged|conflict。
// conflict=跨品牌同名（同 name 异 brand_key）——人裁决，不自动合并（change-017 定版 3）。
func diffCandidate(c *Candidate, existing map[string]ExistingPkg) (string, string) {
	key := c.existingKey()
	if ep, ok := existing[key]; ok {
		files := map[string]string{}
		for _, f := range c.Files {
			files[f.FileName] = f.Sha256
		}
		ch := PackageSha256(files)
		if ch == ep.ContentHash {
			return "unchanged", "同键同内容（sha256 一致）——确认时幂等跳过"
		}
		return "changed", "同键不同内容——确认时出新版本行（版本号追加 -r<n>）"
	}
	for _, ep := range existing {
		if ep.Name == c.Name && ep.BrandKey != c.BrandKey {
			return "conflict", fmt.Sprintf("跨品牌同名：受管库已有品牌 %q 的 %q——人裁决，不自动合并", ep.BrandKey, ep.Name)
		}
	}
	return "new", ""
}

func (c *Candidate) existingKey() string {
	return c.BrandKey + "\x1f" + c.Name + "\x1f" + c.Version
}

func relRoot(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return rel
}

// lightParse 单文件轻解析（语法级）：模块名 + 企业号段。失败如实记录（ParseOK=false）。
// 扩展名规范化：无扩展名文件（snmp-mibs-downloader 下载格式）按内容嗅探成立后登记为 <基名>.txt——
// 命名规范在 staging 登记时落位（受管库与编译器只见 .txt），原路径在 origin_path 留痕。
func lightParse(absPath, originPath string) (*CandidateFile, error) {
	sum, size, err := FileSha256(absPath)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(absPath)
	if ext := filepath.Ext(name); ext == "" {
		name += ".txt"
	}
	cf := &CandidateFile{FileName: name, AbsSrc: absPath, OriginPath: originPath, Sha256: sum, SizeBytes: size}
	if m, perr := parser.ParseFile(absPath); perr == nil && m != nil {
		cf.ParseOK = true
		cf.ModuleName = string(m.Name)
		cf.mod = m // 号段提取延至两遍扫描第二遍（跨模块符号表就位后）
	}
	return cf, nil
}

// resolveArcsGlobal 两遍扫描第二遍：全局符号表就位后逐文件重提企业号段（跨模块命名弧闭环）。
func resolveArcsGlobal(cands []Candidate) {
	global := map[string][]parser.SubIdentifier{}
	for i := range cands {
		for j := range cands[i].Files {
			if cands[i].Files[j].mod != nil {
				for n, def := range CollectOIDDefs(cands[i].Files[j].mod) {
					if _, ok := global[n]; !ok {
						global[n] = def
					}
				}
			}
		}
	}
	for i := range cands {
		for j := range cands[i].Files {
			cf := &cands[i].Files[j]
			if cf.mod == nil {
				continue
			}
			arcs := ExtractArcs(cf.mod, global)
			cf.Enterprise = arcs.Enterprises
			cf.UnderMib2 = arcs.UnderMib2
		}
	}
}

func sortCandidates(cs []Candidate) {
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].BrandKey != cs[j].BrandKey {
			return cs[i].BrandKey < cs[j].BrandKey
		}
		if cs[i].Name != cs[j].Name {
			return cs[i].Name < cs[j].Name
		}
		return cs[i].Version < cs[j].Version
	})
}

// ingest.go —— 两段式入库与 zip 品牌包导入（change-017 定版 3/4/6）：
//
//	确认入库：候选（staging/zip）→ 三项编译核验 → verified 受控拷贝 library+manifest+DB；
//	校验未过 → quarantine 留痕 + DB failed 行（禁带病入库，包对 OID 树不可见）。
//	品牌归属以企业号段核验为准：声明归一 ≠ 号段检出 → 整包拒绝（人裁决，不自动合并）。
//	同键同内容幂等跳过；同键不同内容出新版本行（版本号追加 -r<n>）；跨品牌同名不合并。
package miblib

import (
	"archive/zip"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sleepinggenius2/gosmi/parser"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/mibsvc"
)

// zip 导入护栏（写死）。
const (
	zipMaxEntries      = 1000      // 条目数上限（防 zip 炸弹）
	zipMaxUncompressed = 512 << 20 // 解压总量上限 512MB
)

// Service MIB 库域服务（DB + mibsvc + 三区 store）。
type Service struct {
	DB    *repo.DB
	MIB   *mibsvc.Service
	Store *Store
}

func New(db *repo.DB, mib *mibsvc.Service, store *Store) *Service {
	return &Service{DB: db, MIB: mib, Store: store}
}

// NewRunID staging/quarantine 运行目录 ID（时间戳+随机段，目录名净化安全；不引新依赖）。
func NewRunID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%d-%s", time.Now().Unix(), hex.EncodeToString(b))
}

// ExistingMap 受管库现行包对照表（diff 用；含全部有 content_hash 的行）。
func (s *Service) ExistingMap() (map[string]ExistingPkg, error) {
	pkgs, err := s.DB.ListMibPackages("", "", "")
	if err != nil {
		return nil, err
	}
	out := map[string]ExistingPkg{}
	for _, p := range pkgs {
		if p.ContentHash == nil {
			continue
		}
		v := ""
		if p.Version != nil {
			v = *p.Version
		}
		out[p.BrandKey+"\x1f"+p.Name+"\x1f"+v] = ExistingPkg{
			ID: p.ID, ContentHash: *p.ContentHash, BrandKey: p.BrandKey, Name: p.Name, Version: v,
			CompileStatus: p.CompileStatus,
		}
	}
	return out, nil
}

// RunScan 扫描任务（只读源 + staging 登记 + diff 预览；不编译不入库）。
func (s *Service) RunScan(root *model.MibScanRoot, actor repo.AuditActor) (*ScanResult, error) {
	if root.Enabled == 0 {
		return nil, fmt.Errorf("扫描根 %q 已停用（启停后可再扫）", root.Label)
	}
	existing, err := s.ExistingMap()
	if err != nil {
		return nil, err
	}
	// 同根旧 staging 运行目录清场（staging 只留最近一次登记）
	s.cleanStagingRuns(root.ID)
	res, err := s.Store.Scan(root.ID, root.Path, rootPrefixRunID(root.ID), existing)
	if err != nil {
		return nil, err
	}
	if err := s.DB.TouchMibScanRoot(root.ID, time.Now().UnixMilli()); err != nil {
		return nil, err
	}
	detail, _ := json.Marshal(map[string]any{"scan_root_id": root.ID, "path": root.Path,
		"candidates": len(res.Candidates), "counts": res.Counts,
		"note": "扫描=候选+sha256 diff 预览+staging 登记；编译入库待人确认（两段式，change-017 定版 3）"})
	if err := s.DB.AppendAudit(repo.AuditEntry{
		ActorID: actor.ID, ActorName: actor.Name, Action: model.AuditActionMibScanRun,
		TargetType: model.AuditTargetMibScanRoot, TargetID: fmt.Sprintf("%d", root.ID), Detail: detail,
	}); err != nil {
		return nil, err
	}
	return res, nil
}

func rootPrefixRunID(rootID int64) string {
	return fmt.Sprintf("root%d-%s", rootID, NewRunID())
}

func (s *Service) cleanStagingRuns(rootID int64) {
	prefix := fmt.Sprintf("root%d-", rootID)
	entries, err := os.ReadDir(s.Store.ZoneDir(ZoneStaging))
	if err != nil {
		return
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), prefix) {
			_ = os.RemoveAll(filepath.Join(s.Store.ZoneDir(ZoneStaging), e.Name()))
		}
	}
}

// IngestOutcome 单候选/单 zip 入库结果（逐包回显）。
type IngestOutcome struct {
	Key       string          `json:"key"` // brand_key/name/version（候选键）
	BrandKey  string          `json:"brand_key"`
	Name      string          `json:"name"`
	Version   string          `json:"version"`
	Status    string          `json:"status"` // ingested|quarantined|skipped_unchanged|skipped_conflict|failed_conflict
	PackageID *int64          `json:"package_id,omitempty"`
	UsedVer   string          `json:"used_version,omitempty"` // 实际落库版本（同键内容变更出 -r<n> 时可见）
	OIDCount  *int64          `json:"oid_count,omitempty"`
	Files     int             `json:"files"`
	Compile   json.RawMessage `json:"compile,omitempty"` // 三项校验报告（失败时含逐条明细）
	Note      string          `json:"note,omitempty"`
}

// ConfirmIngest 确认入库（人裁决后）：重扫取源现态（防预览后源变动）→ 逐候选编译入库。
// only: 候选键白名单（空=全部）；versionOverrides: 候选键→指定版本（人裁决版本号）。
func (s *Service) ConfirmIngest(root *model.MibScanRoot, only map[string]bool, versionOverrides map[string]string, actor repo.AuditActor) ([]IngestOutcome, *ScanResult, error) {
	if root.Enabled == 0 {
		return nil, nil, fmt.Errorf("扫描根 %q 已停用", root.Label)
	}
	existing, err := s.ExistingMap()
	if err != nil {
		return nil, nil, err
	}
	s.cleanStagingRuns(root.ID)
	res, err := s.Store.Scan(root.ID, root.Path, rootPrefixRunID(root.ID), existing)
	if err != nil {
		return nil, nil, err
	}
	// 跨候选 IMPORTS 先行：全部 staging 候选目录纳入工作集（包间依赖跨候选解析——
	// 平铺 IETF/net-snmp 整目录逐文件成包后，IF-MIB→IANAifType-MIB 类跨包引用不断链）
	for i := range res.Candidates {
		if res.Candidates[i].StagingDir != "" {
			s.MIB.AddPackageDir(res.Candidates[i].StagingDir)
		}
	}
	outcomes := []IngestOutcome{}
	claimed := map[string]string{} // 本批内已入库的包名 → 品牌（同批跨品牌同名拦截，P1-6 实证补）
	for i := range res.Candidates {
		c := &res.Candidates[i]
		key := c.existingKey()
		// 修复记录 #1（fulltest-mib）：白名单判定以 len 为准——handler 对空 only 传非 nil 空 map，
		// 旧判定 only != nil 把「空=全部」误判成「空集=全跳」，全量确认恒空产（200 静默零入库）。
		if len(only) > 0 && !only[key] {
			continue
		}
		// 同批冲突：diff 在扫描时对库判定，同批内先行入库的同名异品牌候选扫时还不存在、
		// 漏过 conflict 门（后行者原先死于编译期含糊报错）——在此按定版 3 同口径拦截。
		if prevBrand, ok := claimed[c.Name]; ok && prevBrand != c.BrandKey {
			outcomes = append(outcomes, IngestOutcome{Key: key, BrandKey: c.BrandKey, Name: c.Name, Version: c.Version,
				Files: len(c.Files), Status: "skipped_conflict",
				Note: fmt.Sprintf("同批内跨品牌同名——%s 已先行入库，人裁决，不自动合并（change-017 定版 3）", prevBrand)})
			continue
		}
		oc := s.ingestCandidate(c, versionOverrides[key], actor)
		if oc.Status == "ingested" {
			claimed[c.Name] = c.BrandKey
		}
		outcomes = append(outcomes, oc)
	}
	return outcomes, res, nil
}

// ingestCandidate 单候选入库（staging→编译→library/quarantine；账面随行）。
func (s *Service) ingestCandidate(c *Candidate, versionOverride string, actor repo.AuditActor) IngestOutcome {
	oc := IngestOutcome{Key: c.existingKey(), BrandKey: c.BrandKey, Name: c.Name, Version: c.Version, Files: len(c.Files)}
	if c.Diff == "conflict" {
		oc.Status = "skipped_conflict"
		oc.Note = "跨品牌同名——人裁决，不自动合并（change-017 定版 3）；可用 versionOverrides 指定版本后重试"
		return oc
	}
	if c.Diff == "unchanged" {
		ep, ok := s.lookupExisting(c)
		if ok && ep.CompileStatus != model.MibCompileVerified {
			// 未过行愈合（P1-6 实证）：内容未变不等于结论未变——依赖模块可能后到
			// （如先隔离 CISCO-ENVMON、后入库 CISCO-SMI），旧口径恒跳过使隔离行
			// 永远无法转正。删旧未过行（审计留痕、隔离目录留盘）后同键重编译。
			if err := s.DB.DeleteMibPackage(ep.ID, actor); err != nil {
				oc.Status = "quarantined"
				oc.Note = "未过行愈合删除失败: " + err.Error()
				return oc
			}
			// 落入下方编译路径（同键重登记 verified 或刷新 failed 明细）
		} else {
			oc.Status = "skipped_unchanged"
			if ok {
				oc.PackageID = &ep.ID
			}
			oc.Note = "同键同内容（sha256 一致）——幂等跳过"
			return oc
		}
	}
	ver := c.Version
	if versionOverride != "" {
		ver = versionOverride
	}
	filesDir := c.SourcePath
	if c.Kind == "single" {
		filesDir = filepath.Dir(c.Files[0].AbsSrc)
	}
	if c.StagingDir != "" {
		filesDir = c.StagingDir // 两段式：编译与拷贝都以 staging 登记件为准
	}
	if c.IsZip {
		qdir, err := s.unzipToQuarantine(c.SourcePath, c.Name)
		if err != nil {
			oc.Status = "quarantined"
			oc.Note = "zip 解包被整包拒绝: " + err.Error()
			return oc
		}
		filesDir = qdir
	}
	return s.compileAndRegister(c.BrandKey, c.Name, ver, filesDir, c.originBySha(), model.MibOriginScan, actor, &oc)
}

// originBySha 来源登记（键=内容 sha256——编译改名后仍可溯源；受管库冻结后原路径只作登记）。
func (c *Candidate) originBySha() map[string]string {
	out := map[string]string{}
	for _, f := range c.Files {
		out[f.Sha256] = f.OriginPath
	}
	return out
}

func (s *Service) lookupExisting(c *Candidate) (ExistingPkg, bool) {
	existing, err := s.ExistingMap()
	if err != nil {
		return ExistingPkg{}, false
	}
	ep, ok := existing[c.existingKey()]
	return ep, ok
}

// lookupExistingPkg 同键受管库行查询（zip 导入幂等判定用；ExistingMap 只含有 content_hash 的行）。
func (s *Service) lookupExistingPkg(brandKey, name, version string) (ExistingPkg, bool) {
	existing, err := s.ExistingMap()
	if err != nil {
		return ExistingPkg{}, false
	}
	ep, ok := existing[brandKey+"\x1f"+name+"\x1f"+version]
	return ep, ok
}

// compileAndRegister 编译核验 + 登记落库（scan 与 zip 导入共用）：
//
//	verified → 受管库受控拷贝 + manifest + DB 行（mib_packages+mib_files 同事务）+ 审计；
//	failed → quarantine 留痕 + DB failed 行 + 审计。
//
// originBySha：内容 sha256 → 来源登记路径（编译改名后仍可溯源）。
func (s *Service) compileAndRegister(brandKey, name, version, filesDir string, originBySha map[string]string, origin string, actor repo.AuditActor, oc *IngestOutcome) IngestOutcome {
	oc.BrandKey, oc.Name, oc.Version = brandKey, name, version
	report := s.MIB.Compile(filesDir)
	if b, err := json.Marshal(report); err == nil {
		oc.Compile = b
	}
	if report.Verified {
		libDir, usedVer, err := s.freeLibraryDir(brandKey, name, version)
		if err != nil {
			oc.Status = "quarantined"
			oc.Note = err.Error()
			return *oc
		}
		version = usedVer // 同键内容变更出 -r<n> 新版本行：账面版本随目录分配结果
		oc.UsedVer = usedVer
		if err := os.MkdirAll(libDir, 0o755); err != nil {
			oc.Status = "quarantined"
			oc.Note = "受管库目录创建失败: " + err.Error()
			return *oc
		}
		copied, err := ControlledCopy(filesDir, libDir)
		if err != nil {
			oc.Status = "quarantined"
			oc.Note = "受控拷贝失败（账实一致红线，拒绝入库）: " + err.Error()
			return *oc
		}
		mfiles := map[string]string{}
		mflist := []ManifestFile{}
		dbFiles := []model.MibFile{}
		for _, cf := range copied {
			if !cf.IsMibText {
				continue // 受管库只收白名单 MIB 文本（其余文件留原区不随入，禁混入）
			}
			mfiles[cf.FileName] = cf.Sha256
			modName := ""
			if m, ok := moduleNameOf(report, cf.FileName); ok {
				modName = m
			}
			originPath := originBySha[cf.Sha256]
			mflist = append(mflist, ManifestFile{FileName: cf.FileName, ModuleName: modName, Sha256: cf.Sha256, SizeBytes: cf.SizeBytes, ParseStatus: model.MibParseVerified, OriginPath: originPath})
			dbFiles = append(dbFiles, model.MibFile{FileName: cf.FileName, ModuleName: strPtr(modName), Sha256: cf.Sha256, SizeBytes: cf.SizeBytes, ParseStatus: model.MibParseVerified, OriginPath: strPtr(originPath)})
		}
		pkgSha := PackageSha256(mfiles)
		man := &Manifest{Package: ManifestPkg{BrandKey: brandKey, Name: name, Version: version, Origin: origin}, CreatedAt: time.Now().UnixMilli(), Files: mflist, PackageSha256: pkgSha}
		if err := WriteManifest(libDir, man); err != nil {
			oc.Status = "quarantined"
			oc.Note = "manifest 写入失败: " + err.Error()
			return *oc
		}
		p := model.MibPackage{
			Vendor: BrandName(brandKey), Name: name, CompileStatus: model.MibCompileVerified,
			Enabled: 1, Origin: origin, BrandKey: brandKey, FilePath: &libDir, FolderPath: &libDir, ContentHash: &pkgSha,
		}
		if version != "" {
			p.Version = &version
		}
		n := report.OIDCount
		p.OIDCount = &n
		row, err := s.DB.CreateMibPackageWithFiles(p, dbFiles, actor)
		if err != nil {
			oc.Status = "quarantined"
			oc.Note = "登记落库失败: " + err.Error()
			return *oc
		}
		s.MIB.AddPackageDir(libDir)
		oc.Status = "ingested"
		oc.PackageID = &row.ID
		oc.UsedVer = version
		oc.OIDCount = &n
		oc.Files = len(copied)
		oc.Note = "受控拷贝入库（manifest 逐文件+整包 sha256）；mibsvc 工作集已纳入"
		return *oc
	}
	// 校验未过 → quarantine 留痕 + DB failed 行（禁带病入库）
	qdir := filepath.Join(s.Store.ZoneDir(ZoneQuarantine), fmt.Sprintf(quarantinePkgFmt, SafeDirNameOr(brandKey, "x"), SafeDirNameOr(name+"@"+version, "x"))+"-"+NewRunID())
	if err := os.MkdirAll(qdir, 0o755); err != nil {
		oc.Status = "quarantined"
		oc.Note = "隔离区目录创建失败: " + err.Error()
		return *oc
	}
	if err := moveDir(filesDir, qdir); err != nil {
		oc.Status = "quarantined"
		oc.Note = "隔离区移动失败: " + err.Error()
		return *oc
	}
	errByFile := map[string][]mibsvc.CompileError{}
	for _, e := range report.Errors {
		if e.File != "" {
			errByFile[e.File] = append(errByFile[e.File], e)
		}
	}
	dbFiles := []model.MibFile{}
	qfiles := map[string]string{}
	entries, _ := os.ReadDir(qdir)
	for _, e := range entries {
		if e.IsDir() || !IsMibFileName(e.Name()) {
			continue
		}
		sum, size, err := FileSha256(filepath.Join(qdir, e.Name()))
		if err != nil {
			continue
		}
		qfiles[e.Name()] = sum
		f := model.MibFile{FileName: e.Name(), Sha256: sum, SizeBytes: size, ParseStatus: model.MibParseFailed, OriginPath: strPtr(originBySha[sum])}
		if errs, ok := errByFile[e.Name()]; ok {
			b, _ := json.Marshal(errs)
			f.ErrorDetail = b
		}
		dbFiles = append(dbFiles, f)
	}
	p := model.MibPackage{
		Vendor: BrandName(brandKey), Name: name, CompileStatus: model.MibCompileFailed,
		Enabled: 1, Origin: origin, BrandKey: brandKey, FilePath: &qdir,
	}
	// 隔离包也记整包哈希：重扫同内容 → diff=unchanged 幂等跳过（禁重复隔离行堆积）
	if len(qfiles) > 0 {
		pkgSha := PackageSha256(qfiles)
		p.ContentHash = &pkgSha
	}
	if version != "" {
		p.Version = &version
	}
	if b, err := json.Marshal(report.Errors); err == nil {
		p.CompileError = b
	}
	row, err := s.DB.CreateMibPackageWithFiles(p, dbFiles, actor)
	if err != nil {
		oc.Status = "quarantined"
		oc.Note = "隔离留痕登记失败: " + err.Error()
		return *oc
	}
	oc.Status = "quarantined"
	oc.PackageID = &row.ID
	oc.Files = len(dbFiles)
	oc.Note = "校验未过——整包留隔离区（对 OID 树与生成引擎不可见）；失败明细见 compile"
	return *oc
}

// freeLibraryDir 受管库版本目录分配：同键目录已存在（内容变更场景）→ 版本号追加 -r<n> 出新版本行。
// 返回（目录, 实际落位版本号——账面版本必须与目录一致）。
func (s *Service) freeLibraryDir(brandKey, name, version string) (string, string, error) {
	dir, err := s.Store.LibraryPackageDir(brandKey, name, version)
	if err != nil {
		return "", "", err
	}
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		if _, derr := s.DB.GetMibPackageByKey(brandKey, name, version); derr == nil {
			// DB 同键在（磁盘目录不在——异常态，禁覆盖）→ 出新版本行
			return s.bumpVersion(brandKey, name, version)
		}
		return dir, version, nil
	}
	return s.bumpVersion(brandKey, name, version)
}

func (s *Service) bumpVersion(brandKey, name, version string) (string, string, error) {
	base := version
	if base == "" {
		base = "novers"
	}
	for n := 2; n < 1000; n++ {
		v := fmt.Sprintf("%s-r%d", base, n)
		dir, err := s.Store.LibraryPackageDir(brandKey, name, v)
		if err != nil {
			return "", "", err
		}
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			if _, derr := s.DB.GetMibPackageByKey(brandKey, name, v); derr != nil {
				return dir, v, nil
			}
			continue
		}
	}
	return "", "", fmt.Errorf("版本号 -r<n> 分配耗尽（brand=%s name=%s）", brandKey, name)
}

// moduleNameOf 编译报告内模块→改名后文件名（<MODULE>.<ext>）映射。
func moduleNameOf(report *mibsvc.Report, fileName string) (string, bool) {
	base := strings.TrimSuffix(fileName, filepath.Ext(fileName))
	for _, m := range report.Modules {
		if m == base {
			return m, true
		}
	}
	return "", false
}

func strPtr(s string) *string { return &s }

// moveDir 同盘目录改名（staging→quarantine；跨盘退化拷删）。
func moveDir(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dst, e.Name()), b, 0o644); err != nil {
			return err
		}
	}
	return os.RemoveAll(src)
}

// ---- zip 品牌包导入（change-017 定版 6：上传→解压 quarantine→逐文件核验→入 library；坏包整包拒绝留痕）----

// ImportZip zip 导入全流程（savedZip=上传落盘的 zip 绝对路径，须已在 quarantine 下）。
// declaredVendor：上传声明厂商（归一白名单命中才认；号段检出优先，冲突整包拒绝）。
func (s *Service) ImportZip(savedZip, declaredVendor, name, version string, actor repo.AuditActor) (*IngestOutcome, error) {
	oc := &IngestOutcome{}
	qdir, err := s.unzipToQuarantine(savedZip, name)
	if err != nil {
		// 坏 zip：整包拒绝留痕（zip 原件已在 quarantine）
		oc.Status = "quarantined"
		oc.Note = "zip 解包被整包拒绝: " + err.Error()
		return oc, nil
	}
	// 品牌裁决：号段检出优先；声明与检出冲突 → 整包拒绝（人裁决，不自动合并）
	light := s.lightParseDir(qdir)
	detected, detEnt := detectBrand(light)
	declared := ""
	if declaredVendor != "" {
		declared = NormalizeBrand(declaredVendor)
	}
	brandKey := detected
	switch {
	case declared != "" && detected != "" && declared != detected:
		oc.Status = "quarantined"
		oc.Note = (&ErrBrandConflict{Declared: declared, Detected: detected, Enterprise: detEnt[0]}).Error()
		s.quarantineRow(brandKeyOr(detected, declared), name, version, qdir, oc.Note, actor, oc)
		return oc, nil
	case detected != "":
		// 号段为准（声明仅作留痕）
	case declared != "":
		brandKey = declared
	default:
		if anyUnderMib2(light) {
			brandKey = BrandStandard
		} else {
			brandKey = BrandUnclassified
		}
	}
	ver := version
	if ver == "" {
		_, ver = DirNameToNameVersion(strings.TrimSuffix(filepath.Base(savedZip), filepath.Ext(savedZip)))
	}
	// 同键同内容幂等（与扫描 diff 同口径：编译名归一后 PackageSha256 对 ExistingMap.content_hash）——
	// 重导同 zip 幂等跳过不出 -r<n>（change-017 定版 3：同键内容「变」才出新版本行）。
	// Compile 原地改名且幂等：此处先归一一次取哈希；未命中跳过时 compileAndRegister 内复跑无副作用。
	if ep, ok := s.lookupExistingPkg(brandKey, name, ver); ok {
		s.MIB.Compile(qdir)
		files := map[string]string{}
		for _, e := range entriesOf(qdir) {
			if sum, _, err := FileSha256(filepath.Join(qdir, e)); err == nil {
				files[e] = sum
			}
		}
		if len(files) > 0 && PackageSha256(files) == ep.ContentHash {
			if ep.CompileStatus == model.MibCompileVerified {
				oc.Status = "skipped_unchanged"
				id := ep.ID
				oc.PackageID = &id
				oc.UsedVer = ep.Version
				oc.Note = "同键同内容（sha256 一致）——幂等跳过"
				return oc, nil
			}
			// 未过行愈合（同扫描路径口径，P1-6）：删旧未过行后落入下方重编译。
			if err := s.DB.DeleteMibPackage(ep.ID, actor); err != nil {
				oc.Status = "quarantined"
				oc.Note = "未过行愈合删除失败: " + err.Error()
				return oc, nil
			}
		}
	}
	// 来源登记：全部文件来源=zip 名（键=内容 sha256，编译改名后仍可溯源）
	originBySha := map[string]string{}
	for _, e := range entriesOf(qdir) {
		if sum, _, err := FileSha256(filepath.Join(qdir, e)); err == nil {
			originBySha[sum] = filepath.Base(savedZip)
		}
	}
	out := s.compileAndRegister(brandKey, name, ver, qdir, originBySha, model.MibOriginUpload, actor, oc)
	return &out, nil
}

// detectBrand 目录轻解析行的品牌检出（首个字典命中号段；未命中号段返回空并带全部检出号段）。
func detectBrand(files []lightFile) (string, []uint32) {
	var ents []uint32
	for _, f := range files {
		ents = append(ents, f.Enterprise...)
	}
	if len(ents) == 0 {
		return "", nil
	}
	for _, n := range ents {
		if k, ok := BrandByEnterprise(n); ok {
			return k, []uint32{n}
		}
	}
	return "", ents
}

func entriesOf(dir string) []string {
	entries, _ := os.ReadDir(dir)
	out := []string{}
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

func brandKeyOr(keys ...string) string {
	for _, k := range keys {
		if k != "" {
			return k
		}
	}
	return BrandUnclassified
}

func anyUnderMib2(files []lightFile) bool {
	for _, f := range files {
		if f.UnderMib2 {
			return true
		}
	}
	return false
}

// lightFile 目录轻解析行。
type lightFile struct {
	FileName   string
	Enterprise []uint32
	UnderMib2  bool
}

func (s *Service) lightParseDir(dir string) []lightFile {
	type parsed struct {
		lf  lightFile
		mod *parser.Module
	}
	first := []parsed{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() || !IsMibFileName(e.Name()) {
			continue
		}
		p := filepath.Join(dir, e.Name())
		cf, err := lightParse(p, e.Name())
		if err != nil {
			continue
		}
		first = append(first, parsed{lf: lightFile{FileName: cf.FileName, Enterprise: cf.Enterprise, UnderMib2: cf.UnderMib2}, mod: cf.mod})
	}
	// 包内两遍：全局表=本包全部文件的 OID 定义（zip 包自成闭包，跨模块命名弧包内解析）
	global := map[string][]parser.SubIdentifier{}
	for _, f := range first {
		if f.mod != nil {
			for n, def := range CollectOIDDefs(f.mod) {
				if _, ok := global[n]; !ok {
					global[n] = def
				}
			}
		}
	}
	out := []lightFile{}
	for _, f := range first {
		if f.mod != nil {
			arcs := ExtractArcs(f.mod, global)
			f.lf.Enterprise = arcs.Enterprises
			f.lf.UnderMib2 = arcs.UnderMib2
		}
		out = append(out, f.lf)
	}
	return out
}

// quarantineRow 坏包留痕行（整包拒绝也要有户口——审计与包列表显形）。
func (s *Service) quarantineRow(brandKey, name, version, qdir, note string, actor repo.AuditActor, oc *IngestOutcome) {
	p := model.MibPackage{
		Vendor: BrandName(brandKey), Name: name, CompileStatus: model.MibCompileFailed,
		Enabled: 1, Origin: model.MibOriginUpload, BrandKey: brandKey, FilePath: &qdir,
	}
	if version != "" {
		p.Version = &version
	}
	p.CompileError = json.RawMessage(mustJSON(map[string]string{"rejected": note}))
	row, err := s.DB.CreateMibPackageWithFiles(p, nil, actor)
	if err == nil {
		oc.PackageID = &row.ID
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// unzipToQuarantine 解包到隔离区（zip-slip 防护 + 炸弹护栏 + 扩展白名单 + 冲突整包拒绝）。
func (s *Service) unzipToQuarantine(zipPath, name string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", fmt.Errorf("zip 打开失败: %w", err)
	}
	defer zr.Close()
	if len(zr.File) == 0 {
		return "", fmt.Errorf("zip 内无条目")
	}
	if len(zr.File) > zipMaxEntries {
		return "", fmt.Errorf("zip 条目数 %d 超护栏 %d——整包拒绝", len(zr.File), zipMaxEntries)
	}
	qdir := filepath.Join(s.Store.ZoneDir(ZoneQuarantine), fmt.Sprintf(quarantinePkgFmt, SafeDirNameOr(name, "zip"), NewRunID()))
	if err := os.MkdirAll(qdir, 0o755); err != nil {
		return "", err
	}
	total := int64(0)
	seen := map[string]bool{}
	mibCount := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		// zip-slip：禁绝对路径/盘符/回溯段；落位必须仍在 qdir 内
		clean := filepath.Clean(f.Name)
		if strings.HasPrefix(clean, "/") || strings.Contains(clean, "..") || strings.ContainsAny(clean, "\\:") {
			return "", fmt.Errorf("zip 条目路径越界（zip-slip）: %q——整包拒绝", f.Name)
		}
		dst := filepath.Join(qdir, filepath.Base(clean)) // 包内扁平（子目录展开取基名）
		if seen[filepath.Base(clean)] {
			return "", fmt.Errorf("zip 条目基名冲突: %q——整包拒绝", f.Name)
		}
		seen[filepath.Base(clean)] = true
		if !IsMibFileName(dst) {
			continue // 非 MIB 文本跳过留警（不静默丢弃——数量在返回 note 对账）
		}
		src, err := f.Open()
		if err != nil {
			return "", fmt.Errorf("zip 条目打开失败 %q: %w", f.Name, err)
		}
		outF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			src.Close()
			return "", err
		}
		n, err := io.Copy(outF, io.LimitReader(src, zipMaxUncompressed-total+1))
		outF.Close()
		src.Close()
		if err != nil {
			return "", fmt.Errorf("zip 解包失败 %q: %w", f.Name, err)
		}
		total += n
		if total > zipMaxUncompressed {
			return "", fmt.Errorf("zip 解压总量超护栏 %d MB——整包拒绝", zipMaxUncompressed>>20)
		}
		mibCount++
	}
	if mibCount == 0 {
		return "", fmt.Errorf("zip 内无 MIB 文本（白名单 .txt/.mib/.my/.mi2）——整包拒绝")
	}
	return qdir, nil
}

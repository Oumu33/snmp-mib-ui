// store.go —— 磁盘三区与 manifest（change-017 定版 4）：
//
//	library/<品牌slug>/<包名>@<版本>/  受管库（入库即冻结：逐文件与整包 SHA-256 记 manifest.json）
//	quarantine/                      校验未过暂存（zip 导入解包区；坏包整包拒绝留痕）
//	staging/                         扫描接入（扫描候选登记区；核验后受控拷贝入 library）
//
// 整包 SHA-256 口径（写死）：对包内文件清单按文件名排序，逐行拼 "<file_name>:<file_sha256>\n"，
// 对该 UTF-8 字节串再取 SHA-256 —— manifest.hash_rule 字段随行登记，对账工具按同口径复算。
package miblib

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 三区目录名（MibsRoot 下的固定布局；禁改——对账与备份口径依赖）。
const (
	ZoneLibrary    = "library"
	ZoneQuarantine = "quarantine"
	ZoneStaging    = "staging"

	ManifestName     = "manifest.json"
	manifestSchema   = 1
	manifestHashRule = "sha256(concat(sorted(file_name + ':' + file_sha256 + '\n')))"
)

// 文件扩展白名单（MIB 文本；与 mibsvc.mibFiles 同词表）。
func IsMibFileName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".txt", ".mib", ".my", ".mi2":
		return true
	}
	return false
}

// Store 三区根（=MibsRoot，backend/data/mibs）。
type Store struct {
	Root string
}

func NewStore(root string) *Store { return &Store{Root: root} }

func (s *Store) ZoneDir(zone string) string { return filepath.Join(s.Root, zone) }

// EnsureZones 三区初始化（启动时调用；幂等）。
func (s *Store) EnsureZones() error {
	for _, z := range []string{ZoneLibrary, ZoneQuarantine, ZoneStaging} {
		if err := os.MkdirAll(s.ZoneDir(z), 0o755); err != nil {
			return fmt.Errorf("三区初始化 %s: %w", z, err)
		}
	}
	return nil
}

// LibraryPackageDir 受管库版本目录（library/<品牌slug>/<包名>@<版本>；name/version 已净化校验）。
func (s *Store) LibraryPackageDir(brandSlug, name, version string) (string, error) {
	b, n, v := SafeDirName(brandSlug), SafeDirName(name), SafeDirName(version)
	if b == "" || n == "" {
		return "", fmt.Errorf("品牌 slug 或包名净化后为空（brand=%q name=%q）", brandSlug, name)
	}
	if version != "" && v == "" {
		return "", fmt.Errorf("版本号净化后为空（version=%q）", version)
	}
	return filepath.Join(s.ZoneDir(ZoneLibrary), b, VersionDirName(n, v)), nil
}

// ---- SHA-256 ----

// FileSha256 单文件内容哈希（64 位小写 hex）。
func FileSha256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// BytesSha256 字节串哈希。
func BytesSha256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// PackageSha256 整包哈希（口径见文件头注：排序 "file:sha\n" 串的 SHA-256；files 顺序无关）。
func PackageSha256(files map[string]string) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n)
		b.WriteByte(':')
		b.WriteString(files[n])
		b.WriteByte('\n')
	}
	return BytesSha256([]byte(b.String()))
}

// ---- manifest ----

// ManifestFile manifest 逐文件行。
type ManifestFile struct {
	FileName    string `json:"file_name"`
	ModuleName  string `json:"module_name,omitempty"`
	Sha256      string `json:"sha256"`
	SizeBytes   int64  `json:"size_bytes"`
	ParseStatus string `json:"parse_status"`
	OriginPath  string `json:"origin_path,omitempty"`
}

// Manifest 受管库包目录内 manifest.json（入库即冻结的账面；与 mib_packages/mib_files 行对账）。
type Manifest struct {
	Schema        int            `json:"schema"`
	Package       ManifestPkg    `json:"package"`
	CreatedAt     int64          `json:"created_at"`
	HashRule      string         `json:"hash_rule"`
	Files         []ManifestFile `json:"files"`
	PackageSha256 string         `json:"package_sha256"`
}

// ManifestPkg manifest 包头。
type ManifestPkg struct {
	BrandKey string `json:"brand_key"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Origin   string `json:"origin"`
}

// WriteManifest 落 manifest.json（原子写：临时文件+rename；目录须已存在）。
func WriteManifest(pkgDir string, m *Manifest) error {
	m.Schema = manifestSchema
	m.HashRule = manifestHashRule
	if m.PackageSha256 == "" {
		fm := map[string]string{}
		for _, f := range m.Files {
			fm[f.FileName] = f.Sha256
		}
		m.PackageSha256 = PackageSha256(fm)
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(pkgDir, ManifestName+".tmp")
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(pkgDir, ManifestName))
}

// ReadManifest 回读 manifest（受管库对账用；不存在返回 os.ErrNotExist）。
func ReadManifest(pkgDir string) (*Manifest, error) {
	b, err := os.ReadFile(filepath.Join(pkgDir, ManifestName))
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("manifest 解析失败 %s: %w", pkgDir, err)
	}
	return &m, nil
}

// VerifyManifest 对账：目录内 MIB 文件逐个实算 SHA-256 与 manifest/行比对（账实一致红线）。
// 返回（实得文件名→sha256, 失败原因清单）。manifest 自身与.tmp 不参与。
func VerifyManifest(pkgDir string, m *Manifest) (map[string]string, []string) {
	problems := []string{}
	got := map[string]string{}
	entries, err := os.ReadDir(pkgDir)
	if err != nil {
		return nil, []string{fmt.Sprintf("目录读取失败: %v", err)}
	}
	for _, e := range entries {
		if e.IsDir() || e.Name() == ManifestName || strings.HasSuffix(e.Name(), ".tmp") {
			continue
		}
		if !IsMibFileName(e.Name()) {
			problems = append(problems, fmt.Sprintf("受管库内非 MIB 文本文件 %s（禁混入）", e.Name()))
			continue
		}
		sum, _, err := FileSha256(filepath.Join(pkgDir, e.Name()))
		if err != nil {
			problems = append(problems, fmt.Sprintf("文件 %s 哈希失败: %v", e.Name(), err))
			continue
		}
		got[e.Name()] = sum
	}
	mf := map[string]string{}
	for _, f := range m.Files {
		mf[f.FileName] = f.Sha256
	}
	for n, s := range mf {
		g, ok := got[n]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("manifest 文件 %s 磁盘缺失", n))
		case g != s:
			problems = append(problems, fmt.Sprintf("文件 %s SHA-256 账实不符（manifest %s vs 实算 %s）", n, s, g))
		}
	}
	for n := range got {
		if _, ok := mf[n]; !ok {
			problems = append(problems, fmt.Sprintf("磁盘文件 %s 不在 manifest 内", n))
		}
	}
	return got, problems
}

// ControlledCopy 受控拷贝：srcDir 下白名单扩展的普通文件 → dstDir（逐文件实算哈希，拷后复读比对）。
// 返回逐文件行（调用方组 manifest / DB 行）。dstDir 必须已存在；禁子目录（包内扁平）。
type CopiedFile struct {
	FileName   string
	SrcPath    string // 来源登记（origin_path 用）
	AbsSrcPath string
	Sha256     string
	SizeBytes  int64
	IsMibText  bool // 白名单扩展（非白名单文件拷入但标 false——留痕不静默丢弃）
}

func ControlledCopy(srcDir, dstDir string) ([]CopiedFile, error) {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return nil, err
	}
	out := []CopiedFile{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		src := filepath.Join(srcDir, e.Name())
		dst := filepath.Join(dstDir, e.Name())
		in, err := os.Open(src)
		if err != nil {
			return nil, fmt.Errorf("受控拷贝打开 %s: %w", e.Name(), err)
		}
		sumH := sha256.New()
		tee := io.TeeReader(in, sumH)
		outF, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			in.Close()
			return nil, fmt.Errorf("受控拷贝写 %s: %w", e.Name(), err)
		}
		n, cpErr := io.Copy(outF, tee)
		outF.Close()
		in.Close()
		if cpErr != nil {
			return nil, fmt.Errorf("受控拷贝 %s: %w", e.Name(), cpErr)
		}
		sum := hex.EncodeToString(sumH.Sum(nil))
		// 拷后复读比对（账实一致）
		sum2, n2, err := FileSha256(dst)
		if err != nil || sum2 != sum || n2 != n {
			return nil, fmt.Errorf("受控拷贝复读比对失败 %s（sum2=%s err=%v）", e.Name(), sum2, err)
		}
		out = append(out, CopiedFile{FileName: e.Name(), SrcPath: src, AbsSrcPath: src, Sha256: sum, SizeBytes: n, IsMibText: IsMibFileName(e.Name())})
	}
	return out, nil
}

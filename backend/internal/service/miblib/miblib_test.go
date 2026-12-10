// miblib_test.go —— change-017 库域服务单测：
//
//	品牌受控字典（归一白名单/号段反查/自由文本拒绝）、企业号段 AST 提取（enterprises 命名弧/数字弧/本地链）、
//	manifest（整包 sha256 口径确定性+对账）、扫描器（文件夹映射/散文件逐文件成包/staging 登记/diff）、
//	两段式入库（verified→library+manifest+DB；failed→quarantine 留痕）、zip 导入（好包入库/坏包整包拒绝/
//	zip-slip 拒绝/品牌冲突整包拒绝）、幂等（同键同内容跳过/同键不同内容出 -r2 新版本行）。
package miblib

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sleepinggenius2/gosmi/parser"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/mibsvc"
)

// testDB 文件库+全迁移（与 repo 包测试同口径：Open+迁移执行器）。
func testDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, "../../../migrations"); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	return db
}

const goodTiny = `TEST-GOOD DEFINITIONS ::= BEGIN
IMPORTS Integer32, OBJECT-TYPE, mib-2 FROM SNMPv2-SMI;

testGood OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "tiny good mib"
::= { mib-2 999 }

END`

// vendorTiny 华为号段样例（enterprises 2011 命名弧：internet→private→enterprises 链）。
const huaweiTiny = `TEST-HUAWEI DEFINITIONS ::= BEGIN
IMPORTS Integer32, OBJECT-TYPE, MODULE-IDENTITY, enterprises FROM SNMPv2-SMI;

testHuawei MODULE-IDENTITY
    LAST-UPDATED "202611010000Z"
    ORGANIZATION "test"
    CONTACT-INFO "test"
    DESCRIPTION "vendor sample"
    REVISION "202611010000Z"
    DESCRIPTION "init"
::= { enterprises 2011 1 }

testVendor OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "vendor object"
::= { testHuawei 1 }

END`

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newSvc(t *testing.T, mibsRoot string) (*Service, *mibsvc.Service) {
	t.Helper()
	db := testDB(t)
	mib := mibsvc.New("../../../seed/mibs")
	store := NewStore(mibsRoot)
	if err := store.EnsureZones(); err != nil {
		t.Fatal(err)
	}
	return New(db, mib, store), mib
}

func TestBrandDict(t *testing.T) {
	if k := NormalizeBrand("HUAWEI"); k != "huawei" {
		t.Fatalf("HUAWEI 应归一 huawei，got %q", k)
	}
	if k := NormalizeBrand("华为"); k != "huawei" {
		t.Fatalf("华为 应归一 huawei，got %q", k)
	}
	if k := NormalizeBrand("Acme Corp"); k != "" {
		t.Fatalf("自由文本品牌应拒绝（空），got %q", k)
	}
	if k, ok := BrandByEnterprise(2011); !ok || k != "huawei" {
		t.Fatalf("2011 应反查 huawei，got %q %v", k, ok)
	}
	if k, ok := BrandByEnterprise(9); !ok || k != "cisco" {
		t.Fatalf("9 应反查 cisco，got %q %v", k, ok)
	}
	if _, ok := BrandByEnterprise(424242); ok {
		t.Fatal("未登记号段应查无")
	}
}

func TestExtractArcs(t *testing.T) {
	t.Run("enterprises 命名弧", func(t *testing.T) {
		dir := t.TempDir()
		f := filepath.Join(dir, "TEST-HUAWEI.txt")
		if err := os.WriteFile(f, []byte(huaweiTiny), 0o644); err != nil {
			t.Fatal(err)
		}
		mod, err := parseModule(f)
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		res := ExtractArcs(mod, nil)
		if len(res.Enterprises) != 1 || res.Enterprises[0] != 2011 {
			t.Fatalf("应检出 enterprises 2011，got %v", res.Enterprises)
		}
	})
	t.Run("标准 mib-2 弧", func(t *testing.T) {
		dir := t.TempDir()
		f := filepath.Join(dir, "TEST-GOOD.txt")
		if err := os.WriteFile(f, []byte(goodTiny), 0o644); err != nil {
			t.Fatal(err)
		}
		mod, err := parseModule(f)
		if err != nil {
			t.Fatalf("解析失败: %v", err)
		}
		res := ExtractArcs(mod, nil)
		if !res.UnderMib2 {
			t.Fatal("mib-2 弧应判 UnderMib2")
		}
		if len(res.Enterprises) != 0 {
			t.Fatalf("标准模块不应有企业号段，got %v", res.Enterprises)
		}
	})
}

func TestManifestShaDeterminism(t *testing.T) {
	a := map[string]string{"B.txt": "aa", "A.txt": "bb"}
	b := map[string]string{"A.txt": "bb", "B.txt": "aa"}
	if PackageSha256(a) != PackageSha256(b) {
		t.Fatal("整包哈希应与文件顺序无关")
	}
	c := map[string]string{"A.txt": "cc", "B.txt": "aa"}
	if PackageSha256(a) == PackageSha256(c) {
		t.Fatal("内容变应哈希变")
	}
}

func TestScanAndIngest(t *testing.T) {
	root := t.TempDir()
	mibsRoot := t.TempDir()
	// 文件夹映射样例：第一层品牌线索目录 + 子目录包（name@ver）+ 品牌层散文件
	hw := filepath.Join(root, "HUAWEI")
	if err := os.MkdirAll(filepath.Join(hw, "S5720@V200R019"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(hw, "S5720@V200R019"), "TEST-HUAWEI.txt", huaweiTiny)
	std := filepath.Join(root, "ietf")
	if err := os.MkdirAll(std, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, std, "TEST-GOOD.txt", goodTiny)

	svc, _ := newSvc(t, mibsRoot)
	reg, err := svc.DB.CreateMibScanRoot(root, "测试扫描根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.RunScan(reg, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 2 {
		t.Fatalf("应出 2 候选（目录包+散文件包），got %d: %+v", len(res.Candidates), res.Candidates)
	}
	var dirCand, singleCand *Candidate
	for i := range res.Candidates {
		c := &res.Candidates[i]
		switch c.Kind {
		case "files":
			dirCand = c
		case "single":
			singleCand = c
		}
	}
	if dirCand == nil || singleCand == nil {
		t.Fatalf("缺目录包或散文件包: %+v", res.Candidates)
	}
	if dirCand.BrandKey != "huawei" || dirCand.Name != "S5720" || dirCand.Version != "V200R019" {
		t.Fatalf("目录包品牌/名/版不符: %+v", dirCand)
	}
	// 品牌归属=企业号段核验（目录线索 HUAWEI→huawei 且号段 2011 检出一致）
	if got := dirCand.Enterprises; len(got) != 1 || got[0] != 2011 {
		t.Fatalf("目录包应检出号段 2011，got %v", got)
	}
	if singleCand.BrandKey != BrandStandard || singleCand.Name != "TEST-GOOD" {
		t.Fatalf("散文件包应标准 MIB（mib-2 弧），got %+v", singleCand)
	}
	if dirCand.Diff != "new" || singleCand.Diff != "new" {
		t.Fatalf("首扫应全 new，got %s/%s", dirCand.Diff, singleCand.Diff)
	}
	if dirCand.StagingDir == "" || singleCand.StagingDir == "" {
		t.Fatal("扫描应已完成 staging 登记")
	}

	// 确认入库
	outcomes, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("应 2 结果，got %d", len(outcomes))
	}
	for _, oc := range outcomes {
		if oc.Status != "ingested" {
			t.Fatalf("应入库成功: %+v", oc)
		}
	}
	// 受管库对账：DB 行与 manifest 一致
	pkgs, err := svc.DB.ListMibPackages("verified", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("verified 包应 2，got %d", len(pkgs))
	}
	for _, p := range pkgs {
		if p.FolderPath == nil || p.ContentHash == nil {
			t.Fatalf("入库行缺 folder_path/content_hash: %+v", p)
		}
		m, err := ReadManifest(*p.FolderPath)
		if err != nil {
			t.Fatalf("manifest 回读失败: %v", err)
		}
		if _, problems := VerifyManifest(*p.FolderPath, m); len(problems) != 0 {
			t.Fatalf("manifest 对账失败: %v", problems)
		}
		if m.PackageSha256 != *p.ContentHash {
			t.Fatalf("整包哈希账实不符: manifest=%s db=%s", m.PackageSha256, *p.ContentHash)
		}
		files, _ := svc.DB.ListMibFiles(p.ID)
		if len(files) != len(m.Files) {
			t.Fatalf("文件行数与 manifest 不符: %d vs %d", len(files), len(m.Files))
		}
	}
	// 品牌树计数
	counts, _ := svc.DB.MibBrandCounts()
	if len(counts) != 2 {
		t.Fatalf("品牌树应 2 类（huawei/standard），got %+v", counts)
	}

	// 幂等：重扫重确认 → 全部 skipped_unchanged
	res2, err := svc.RunScan(reg, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res2.Candidates {
		if c.Diff != "unchanged" {
			t.Fatalf("重扫应 unchanged，got %s (%s)", c.Diff, c.Name)
		}
	}
	outcomes2, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	for _, oc := range outcomes2 {
		if oc.Status != "skipped_unchanged" {
			t.Fatalf("重确认应幂等跳过: %+v", oc)
		}
	}

	// 同键不同内容 → 出新版本行 -r2
	writeFile(t, filepath.Join(hw, "S5720@V200R019"), "TEST-HUAWEI.txt", strings.Replace(huaweiTiny, "vendor object", "vendor object v2", 1))
	outcomes3, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	for _, oc := range outcomes3 {
		if oc.Key == "huawei\x1fS5720\x1fV200R019" {
			if oc.Status != "ingested" || oc.UsedVer != "V200R019-r2" {
				t.Fatalf("同键内容变更应出 -r2 新版本行: %+v", oc)
			}
		}
	}
}

// TestConfirmIngestEmptyOnlyMapMeansFull 全量确认回归（修复记录 #1，fulltest-mib）：
// handler 对空 only 传非 nil 空 map（api/miblib.go 构造 map[string]bool{} 后循环填键），
// 白名单判定须以 len 为准——空 map 即「全部」，全量确认不得静默零入库。
func TestConfirmIngestEmptyOnlyMapMeansFull(t *testing.T) {
	root := t.TempDir()
	mibsRoot := t.TempDir()
	hw := filepath.Join(root, "HUAWEI")
	if err := os.MkdirAll(filepath.Join(hw, "S5720@V200R019"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(hw, "S5720@V200R019"), "TEST-HUAWEI.txt", huaweiTiny)
	writeFile(t, root, "TEST-GOOD.txt", goodTiny)

	svc, _ := newSvc(t, mibsRoot)
	reg, err := svc.DB.CreateMibScanRoot(root, "全量确认回归根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunScan(reg, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatal(err)
	}
	// 缺陷形态：非 nil 空 map（「确认入库」按钮的全量路径）→ 必须全量入库
	outcomes, _, err := svc.ConfirmIngest(reg, map[string]bool{}, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("非 nil 空 map 应全量确认（2 候选全出结果，禁空产）: %+v", outcomes)
	}
	for _, oc := range outcomes {
		if oc.Status != "ingested" {
			t.Fatalf("全量确认应逐候选入库: %+v", oc)
		}
	}
	pkgs, err := svc.DB.ListMibPackages("verified", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 2 {
		t.Fatalf("verified 包应 2（mib_packages 零新增即缺陷复现）, got %d", len(pkgs))
	}
}

// TestConfirmIngestWhitelistStillFilters 白名单确认口径保持：only 指单键时另一键不得入库。
func TestConfirmIngestWhitelistStillFilters(t *testing.T) {
	root := t.TempDir()
	mibsRoot := t.TempDir()
	hw := filepath.Join(root, "HUAWEI")
	if err := os.MkdirAll(filepath.Join(hw, "S5720@V200R019"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(hw, "S5720@V200R019"), "TEST-HUAWEI.txt", huaweiTiny)
	writeFile(t, root, "TEST-GOOD.txt", goodTiny)

	svc, _ := newSvc(t, mibsRoot)
	reg, err := svc.DB.CreateMibScanRoot(root, "白名单回归根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunScan(reg, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatal(err)
	}
	outcomes, _, err := svc.ConfirmIngest(reg, map[string]bool{"huawei\x1fS5720\x1fV200R019": true}, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Key != "huawei\x1fS5720\x1fV200R019" || outcomes[0].Status != "ingested" {
		t.Fatalf("白名单应只入库指定键: %+v", outcomes)
	}
}

func TestFailedPackageQuarantine(t *testing.T) {
	root := t.TempDir()
	mibsRoot := t.TempDir()
	bad := filepath.Join(root, "broken")
	if err := os.MkdirAll(bad, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, bad, "TEST-IMPORTS-BROKEN.txt", `TEST-IMPORTS-BROKEN DEFINITIONS ::= BEGIN
IMPORTS nonexistentSymbol FROM SNMPv2-SMI;

testObject OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "imports broken"
::= { test 1 }

END`)
	svc, _ := newSvc(t, mibsRoot)
	reg, _ := svc.DB.CreateMibScanRoot(root, "坏包根", 1, repo.AuditActor{Name: "t"})
	outcomes, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Status != "quarantined" {
		t.Fatalf("坏包应隔离留痕: %+v", outcomes)
	}
	pkgs, _ := svc.DB.ListMibPackages("failed", "", "")
	if len(pkgs) != 1 {
		t.Fatalf("failed 行应 1，got %d", len(pkgs))
	}
	if !strings.Contains(*pkgs[0].FilePath, "quarantine") {
		t.Fatalf("failed 包应落隔离区: %s", *pkgs[0].FilePath)
	}
	files, _ := svc.DB.ListMibFiles(pkgs[0].ID)
	if len(files) != 1 || files[0].ParseStatus != "failed" || files[0].ErrorDetail == nil {
		t.Fatalf("文件行应 failed 带明细: %+v", files)
	}
	if !strings.Contains(string(files[0].ErrorDetail), "nonexistentSymbol") {
		t.Fatalf("失败明细应点名缺失符号: %s", files[0].ErrorDetail)
	}
	// 带病包对 OID 树不可见：verified 集为空
	v, _ := svc.DB.ListMibPackages("verified", "", "")
	if len(v) != 0 {
		t.Fatal("带病包禁入 verified")
	}
}

func TestZipImport(t *testing.T) {
	mibsRoot := t.TempDir()
	svc, _ := newSvc(t, mibsRoot)

	// 好包：华为号段 zip（声明一致）→ library
	zdir := t.TempDir()
	writeFile(t, zdir, "TEST-HUAWEI.txt", huaweiTiny)
	zpath := filepath.Join(mibsRoot, ZoneQuarantine, "good-S5720@V200R019.zip")
	mustZip(t, zpath, zdir)

	oc, err := svc.ImportZip(zpath, "HUAWEI", "S5720", "V200R019", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc.Status != "ingested" || oc.BrandKey != "huawei" {
		t.Fatalf("好包应入库 huawei: %+v", oc)
	}

	// 坏包：语法断 → 整包拒绝（quarantine 留痕 + DB failed 行）
	badDir := t.TempDir()
	writeFile(t, badDir, "BROKEN.txt", "THIS IS NOT A MIB {{{{")
	badZip := filepath.Join(mibsRoot, ZoneQuarantine, "bad.zip")
	mustZip(t, badZip, badDir)
	oc2, err := svc.ImportZip(badZip, "", "badpkg", "", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc2.Status != "quarantined" {
		t.Fatalf("坏包应整包拒绝: %+v", oc2)
	}
	if oc2.PackageID == nil {
		t.Fatal("坏包应留痕 DB 行")
	}
	// 非 zip 内容（无 MIB 文本）整包拒绝
	emptyDir := t.TempDir()
	writeFile(t, emptyDir, "readme.md", "no mib here")
	emptyZip := filepath.Join(mibsRoot, ZoneQuarantine, "empty.zip")
	mustZip(t, emptyZip, emptyDir)
	oc3, err := svc.ImportZip(emptyZip, "", "emptypkg", "", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc3.Status != "quarantined" || !strings.Contains(oc3.Note, "整包拒绝") {
		t.Fatalf("无 MIB 文本 zip 应整包拒绝: %+v", oc3)
	}
}

func TestZipSlipRejected(t *testing.T) {
	mibsRoot := t.TempDir()
	svc, _ := newSvc(t, mibsRoot)
	zpath := filepath.Join(t.TempDir(), "slip.zip")
	zf, err := os.Create(zpath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	// zip-slip 条目（../ 逃逸路径）
	w, err := zw.Create("../../evil.txt")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte("evil"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zf.Close()
	oc, err := svc.ImportZip(zpath, "", "slip", "", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc.Status != "quarantined" || !strings.Contains(oc.Note, "zip-slip") {
		t.Fatalf("zip-slip 应整包拒绝: %+v", oc)
	}
}

func TestBrandConflictRejected(t *testing.T) {
	mibsRoot := t.TempDir()
	svc, _ := newSvc(t, mibsRoot)
	zdir := t.TempDir()
	writeFile(t, zdir, "TEST-HUAWEI.txt", huaweiTiny)
	zpath := filepath.Join(mibsRoot, ZoneQuarantine, "conflict.zip")
	mustZip(t, zpath, zdir)
	// 声明 cisco（归一命中）≠ 号段检出 huawei → 整包拒绝（人裁决）
	oc, err := svc.ImportZip(zpath, "cisco", "conflictpkg", "", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc.Status != "quarantined" || !strings.Contains(oc.Note, "品牌归属冲突") {
		t.Fatalf("声明与号段冲突应整包拒绝: %+v", oc)
	}
}

func TestScanRootPathGuards(t *testing.T) {
	mibsRoot := t.TempDir()
	svc, _ := newSvc(t, mibsRoot)
	// 相对路径拒绝
	_, err := svc.DB.CreateMibScanRoot("relative/path", "x", 1, repo.AuditActor{Name: "t"})
	if err == nil || !strings.Contains(err.Error(), "绝对路径") {
		t.Fatalf("相对路径应拒绝: %v", err)
	}
}

func parseModule(path string) (*parser.Module, error) {
	return parser.ParseFile(path)
}

// mustZip 目录打 zip（测试用：逐文件压入顶层）。
func mustZip(t *testing.T, zipPath, srcDir string) {
	t.Helper()
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zf.Close()
	zw := zip.NewWriter(zf)
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		w, err := zw.Create(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(srcDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestCandidateIDMatchesConfirmKey 候选 ID 稳定键与 confirm 白名单同口径（并回后 live 实测补漏）：
// ID 在品牌裁决定稿后赋值=brand\x1fname\x1fversion（与 ExistingMap/only/version_overrides 同键），
// confirm 按该键单选入库须只落所选候选——禁 ID 空串静默吞白名单。
func TestCandidateIDMatchesConfirmKey(t *testing.T) {
	root := t.TempDir()
	mibsRoot := t.TempDir()
	std := filepath.Join(root, "ietf")
	if err := os.MkdirAll(std, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, std, "TEST-GOOD.txt", goodTiny)
	writeFile(t, std, "TEST-HUAWEI.txt", huaweiTiny)

	svc, _ := newSvc(t, mibsRoot)
	reg, err := svc.DB.CreateMibScanRoot(root, "ID 口径测试根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := svc.RunScan(reg, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Candidates) != 2 {
		t.Fatalf("应 2 候选，got %d", len(res.Candidates))
	}
	var goodID string
	for i := range res.Candidates {
		c := &res.Candidates[i]
		want := c.BrandKey + "\x1f" + c.Name + "\x1f" + c.Version
		if c.ID == "" {
			t.Fatalf("候选 %s 的 ID 应已赋值（品牌裁决定稿后），got 空串", c.Name)
		}
		if c.ID != want {
			t.Fatalf("ID 应与 existingKey 同口径：got %q want %q", c.ID, want)
		}
		if c.Name == "TEST-GOOD" {
			goodID = c.ID
		}
	}
	// 白名单单选：只入 TEST-GOOD 一包（ID 即 confirm 键）
	outcomes, _, err := svc.ConfirmIngest(reg, map[string]bool{goodID: true}, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Status != "ingested" || outcomes[0].Name != "TEST-GOOD" {
		t.Fatalf("白名单单选应只入 TEST-GOOD 一包，got %+v", outcomes)
	}
}

// TestZipImportIdempotent zip 重导幂等（并回后 live 实测补漏）：同键同内容重导跳过不出 -r<n>；
// 同键内容变更才出 -r2 新版本行（change-017 定版 3 口径与扫描路径对齐）。
func TestZipImportIdempotent(t *testing.T) {
	mibsRoot := t.TempDir()
	svc, _ := newSvc(t, mibsRoot)

	zdir := t.TempDir()
	writeFile(t, zdir, "TEST-HUAWEI.txt", huaweiTiny)
	zpath := filepath.Join(mibsRoot, ZoneQuarantine, "hw@1.0.zip")
	mustZip(t, zpath, zdir)

	oc1, err := svc.ImportZip(zpath, "", "S5720", "1.0", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc1.Status != "ingested" || oc1.PackageID == nil {
		t.Fatalf("首导应入库: %+v", oc1)
	}

	// 同 zip 重导：同键同内容 → 幂等跳过（指回原包，不出新行）
	oc2, err := svc.ImportZip(zpath, "", "S5720", "1.0", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc2.Status != "skipped_unchanged" {
		t.Fatalf("重导同 zip 应幂等跳过: %+v", oc2)
	}
	if oc2.PackageID == nil || *oc2.PackageID != *oc1.PackageID {
		t.Fatalf("幂等跳过应指回原包: %+v vs %+v", oc2, oc1)
	}

	// 同键内容变更 → -r2 新版本行
	writeFile(t, zdir, "TEST-HUAWEI.txt", huaweiTiny+"\n\n-- rev2 追加行\n")
	zpath2 := filepath.Join(mibsRoot, ZoneQuarantine, "hw-r2.zip")
	mustZip(t, zpath2, zdir)
	oc3, err := svc.ImportZip(zpath2, "", "S5720", "1.0", repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if oc3.Status != "ingested" || oc3.UsedVer != "1.0-r2" {
		t.Fatalf("同键内容变更应出 -r2 新版本行: %+v", oc3)
	}

	// 终态对账：同键两行（1.0 与 1.0-r2），无第三行
	pkgs, err := svc.DB.ListMibPackages("", "", "")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, p := range pkgs {
		if p.BrandKey == "huawei" && p.Name == "S5720" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("同键应恰两行（1.0/1.0-r2），got %d", n)
	}
}

// TestConfirmIngestEmptyOnlyMeansAll N-1 回归（n1-confirm-fix 线）：空 only=全部入库（SPEC 4.4
// 「only 白名单空=全部」；服务层自注释同口径）。HEAD 态病灶=handler 对 only:[] 构造非 nil 空 map
// × ConfirmIngest only!=nil&&!only[key] 全跳过 → 200+空 outcomes 假成功；修复后 nil 与空 map 同判。
func TestConfirmIngestEmptyOnlyMeansAll(t *testing.T) {
	root := t.TempDir()
	mibsRoot := t.TempDir()
	hw := filepath.Join(root, "HUAWEI", "S5730@V200R019")
	if err := os.MkdirAll(hw, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, hw, "TEST-HUAWEI.txt", huaweiTiny)
	std := filepath.Join(root, "ietf")
	if err := os.MkdirAll(std, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, std, "TEST-GOOD.txt", goodTiny)

	svc, _ := newSvc(t, mibsRoot)
	reg, err := svc.DB.CreateMibScanRoot(root, "空 only 回归根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RunScan(reg, repo.AuditActor{Name: "t"}); err != nil {
		t.Fatal(err)
	}

	// 空 map（=API handler 对 only:[] 的构造形）→ 全量入库（修复断言）
	outcomes, _, err := svc.ConfirmIngest(reg, map[string]bool{}, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("空 map 应同判=全部（2 包入库），got %d: %+v", len(outcomes), outcomes)
	}
	for _, oc := range outcomes {
		if oc.Status != "ingested" {
			t.Fatalf("空 map 应全量入库成功: %+v", oc)
		}
	}

	// nil 同判=全部：重扫后逐包回显（diff=unchanged → 幂等跳过），不再出现静默空 outcomes
	outcomes2, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes2) != 2 {
		t.Fatalf("nil 应同判=全部（2 结果回显），got %d", len(outcomes2))
	}
	for _, oc := range outcomes2 {
		if oc.Status != "skipped_unchanged" {
			t.Fatalf("重扫同内容应幂等跳过: %+v", oc)
		}
	}
}

// P1-6 愈合：依赖后到时，未过行须在重确认时同键重编译转正（旧口径恒 skipped_unchanged 永不转正）。
const depBaseMib = `DEP-BASE-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, enterprises FROM SNMPv2-SMI;

depBase MODULE-IDENTITY
    LAST-UPDATED "202611270000Z"
    ORGANIZATION "test fixture"
    CONTACT-INFO "test"
    DESCRIPTION "dependency base"
    ::= { enterprises 99998 }

END`

const depUserMib = `DEP-USER-MIB DEFINITIONS ::= BEGIN
IMPORTS OBJECT-TYPE, Integer32 FROM SNMPv2-SMI
        depBase FROM DEP-BASE-MIB;

depUserValue OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "hangs under imported base"
    ::= { depBase 7 }

END`

func TestFailedPackageHealsWhenDependencyArrives(t *testing.T) {
	root := t.TempDir()
	misc := filepath.Join(root, "misc")
	if err := os.MkdirAll(misc, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, misc, "DEP-USER-MIB.txt", depUserMib)
	svc, _ := newSvc(t, t.TempDir())
	reg, err := svc.DB.CreateMibScanRoot(root, "愈合测试根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	outcomes, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 1 || outcomes[0].Status != "quarantined" {
		t.Fatalf("缺依赖应先隔离: %+v", outcomes)
	}
	// 依赖到场后重确认：DEP-BASE 入库 + DEP-USER 同键愈合转正
	writeFile(t, misc, "DEP-BASE-MIB.txt", depBaseMib)
	outcomes2, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]string{}
	for _, oc := range outcomes2 {
		byName[oc.Name] = oc.Status
	}
	if byName["DEP-BASE-MIB"] != "ingested" || byName["DEP-USER-MIB"] != "ingested" {
		t.Fatalf("依赖到场后应双双入库（愈合）: %+v", outcomes2)
	}
	pkgs, err := svc.DB.ListMibPackages("", "", "DEP-USER")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || pkgs[0].CompileStatus != "verified" {
		t.Fatalf("愈合后应只剩一行 verified DEP-USER: %+v", pkgs)
	}
}

// P1-6 同批冲突：同批内跨品牌同名——先行者入库，后行者 skipped_conflict（不再死于编译含糊报错）。
const acmeSharedHw = `ACME-SHARED-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;

acmeShared MODULE-IDENTITY
    LAST-UPDATED "202611270000Z"
    ORGANIZATION "test fixture"
    CONTACT-INFO "test"
    DESCRIPTION "huawei side"
    ::= { enterprises 2011 }

acmeNode OBJECT IDENTIFIER ::= { acmeShared 999 }

acmeHwValue OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "hw value"
    ::= { acmeNode 1 }

END`

const acmeSharedCs = `ACME-SHARED-MIB DEFINITIONS ::= BEGIN
IMPORTS MODULE-IDENTITY, OBJECT-TYPE, Integer32, enterprises FROM SNMPv2-SMI;

acmeShared MODULE-IDENTITY
    LAST-UPDATED "202611270000Z"
    ORGANIZATION "test fixture"
    CONTACT-INFO "test"
    DESCRIPTION "cisco side"
    ::= { enterprises 9 }

acmeNode OBJECT IDENTIFIER ::= { acmeShared 999 }

acmeCsValue OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "cs value"
    ::= { acmeNode 1 }

END`

func TestSameBatchCrossBrandConflict(t *testing.T) {
	root := t.TempDir()
	hw := filepath.Join(root, "HUAWEI")
	cs := filepath.Join(root, "CISCO")
	if err := os.MkdirAll(hw, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cs, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, hw, "ACME-SHARED-MIB.txt", acmeSharedHw)
	writeFile(t, cs, "ACME-SHARED-MIB.txt", acmeSharedCs)
	svc, _ := newSvc(t, t.TempDir())
	reg, err := svc.DB.CreateMibScanRoot(root, "同批冲突测试根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	outcomes, _, err := svc.ConfirmIngest(reg, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}
	if len(outcomes) != 2 {
		t.Fatalf("应 2 结果: %+v", outcomes)
	}
	var ingested, conflict int
	for _, oc := range outcomes {
		switch oc.Status {
		case "ingested":
			ingested++
		case "skipped_conflict":
			conflict++
		}
	}
	if ingested != 1 || conflict != 1 {
		t.Fatalf("同批跨品牌同名应一入库一冲突跳过: %+v", outcomes)
	}
}

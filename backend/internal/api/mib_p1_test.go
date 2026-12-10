// mib_p1_test.go —— MIB 库域 P1 端点单测（change-017 P1；change017-leftover-20261104）：
// children 懒加载（单层子节点+模块闸门同口径）；包删除带引用检查（409/200 双路）。
// HOST-R3-2 缺口24 补测：删后注册表-磁盘一致、删档失败留痕、护栏与鉴权负例。
package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/mibsvc"
)

const mibP1TestMIB = `TEST-HUAWEI DEFINITIONS ::= BEGIN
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

func mibP1TestServer(t *testing.T) (*Server, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "p1.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	pkgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pkgDir, "TEST-HUAWEI.txt"), []byte(mibP1TestMIB), 0o644); err != nil {
		t.Fatal(err)
	}
	mib := mibsvc.New(filepath.Join("..", "..", "seed", "mibs"))
	mib.AddPackageDir(pkgDir)
	if _, err := db.Exec(`INSERT INTO mib_packages(vendor,name,version,file_path,compile_status,oid_count,enabled,origin,brand_key,folder_path,created_at)
	    VALUES('test','TEST-HUAWEI-PKG','V1',?,'`+model.MibCompileVerified+`',2,1,'scan','huawei','library/huawei/TEST-PKG@V1',?)`, pkgDir, nowMs()); err != nil {
		t.Fatalf("包夹具: %v", err)
	}
	return &Server{DB: db, MIB: mib}, pkgDir
}

func driveChildren(s *Server, query string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/oid-tree/children"+query, nil)
	s.handleOIDTreeChildren(c)
	return w
}

func TestOIDTreeChildrenLazyLoad(t *testing.T) {
	s, _ := mibP1TestServer(t)

	// 模块根列表（oid 省略）
	w := driveChildren(s, "?module=TEST-HUAWEI")
	if w.Code != http.StatusOK {
		t.Fatalf("模块根列表应 200，got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "testHuawei") {
		t.Fatalf("模块根应含 testHuawei: %s", w.Body.String())
	}
	// 根节点 OID（json 正解析，禁字符串切分）
	var rootList struct {
		Data struct {
			Nodes []struct {
				OID  string `json:"oid"`
				Name string `json:"name"`
			} `json:"nodes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &rootList); err != nil {
		t.Fatalf("根列表回包解析: %v", err)
	}
	var rootOID string
	for _, n := range rootList.Data.Nodes {
		if n.Name == "testHuawei" {
			rootOID = n.OID
		}
	}
	if rootOID == "" {
		t.Fatalf("根列表应含 testHuawei 节点: %s", w.Body.String())
	}
	// 单层子节点：testHuawei 下应恰含 testVendor
	w = driveChildren(s, "?module=TEST-HUAWEI&oid="+rootOID)
	if w.Code != http.StatusOK {
		t.Fatalf("子节点查询应 200，got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "testVendor") {
		t.Fatalf("testHuawei 子节点应含 testVendor: %s", w.Body.String())
	}
	// 叶子节点无子节点 → 空数组（禁 404）
	leaf := rootOID + ".1"
	w = driveChildren(s, "?module=TEST-HUAWEI&oid="+leaf)
	if w.Code != http.StatusOK {
		t.Fatalf("叶子节点应 200 空数组，got %d: %s", w.Code, w.Body.String())
	}
	// 停用包同口径 404（与 /api/oid-tree 闸门一致）
	if _, err := s.DB.Exec(`UPDATE mib_packages SET enabled=0 WHERE name='TEST-HUAWEI-PKG'`); err != nil {
		t.Fatal(err)
	}
	w = driveChildren(s, "?module=TEST-HUAWEI")
	if w.Code != http.StatusNotFound {
		t.Fatalf("停用包 children 应 404，got %d: %s", w.Code, w.Body.String())
	}
	// 未知模块 404
	w = driveChildren(s, "?module=NO-SUCH-MODULE")
	if w.Code != http.StatusNotFound {
		t.Fatalf("未知模块应 404，got %d", w.Code)
	}
}

func TestDeleteMibPackageReferenceCheck(t *testing.T) {
	s, _ := mibP1TestServer(t)
	admin := &model.UserAuth{User: model.User{Username: "tester", Role: model.RoleAdmin, ID: 1}}

	var pkgID int64
	if err := s.DB.QueryRow(`SELECT id FROM mib_packages WHERE name='TEST-HUAWEI-PKG'`).Scan(&pkgID); err != nil {
		t.Fatal(err)
	}

	// ① 引用：mib_firmware_baselines 直引 → 409
	if _, err := s.DB.Exec(`INSERT INTO mib_firmware_baselines(vendor,model,mib_package_id,source_level,created_at)
	    VALUES('test','T1',?,'doc',?)`, pkgID, nowMs()); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: fmtInt(pkgID)}}
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/mib-packages/1", nil)
	c.Set("user", admin)
	s.handleDeleteMibPackage(c)
	if w.Code != http.StatusConflict {
		t.Fatalf("被基线引用删除应 409，got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "referenced") {
		t.Fatalf("409 应带 referenced 码: %s", w.Body.String())
	}
	// 解除引用
	if _, err := s.DB.Exec(`DELETE FROM mib_firmware_baselines WHERE mib_package_id=?`, pkgID); err != nil {
		t.Fatal(err)
	}

	// ② 引用：oid_selections 分组行（group_id 维度，0016）source_ref 指向版本目录基名 → 409
	if _, err := s.DB.Exec(`INSERT INTO device_groups(id,name,created_at) VALUES(7,'grp-a',?)`, nowMs()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO oid_selections(device_id,group_id,module,oid,enabled,created_at,source_ref)
	    VALUES(NULL,7,'if_mib','1.3.6.1.2.1.2.2.1.1',1,?,'来源: TEST-PKG@V1/TEST-HUAWEI.txt')`, nowMs()); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	c2, _ := gin.CreateTestContext(w)
	c2.Params = gin.Params{{Key: "id", Value: fmtInt(pkgID)}}
	c2.Request = httptest.NewRequest(http.MethodDelete, "/api/mib-packages/1", nil)
	c2.Set("user", admin)
	s.handleDeleteMibPackage(c2)
	if w.Code != http.StatusConflict {
		t.Fatalf("被勾选来源留痕引用删除应 409，got %d: %s", w.Code, w.Body.String())
	}
	if _, err := s.DB.Exec(`DELETE FROM oid_selections`); err != nil {
		t.Fatal(err)
	}

	// ③ 无引用 → 200 删除（行+mib_files 级联+审计）
	w = httptest.NewRecorder()
	c3, _ := gin.CreateTestContext(w)
	c3.Params = gin.Params{{Key: "id", Value: fmtInt(pkgID)}}
	c3.Request = httptest.NewRequest(http.MethodDelete, "/api/mib-packages/1", nil)
	c3.Set("user", admin)
	s.handleDeleteMibPackage(c3)
	if w.Code != http.StatusOK {
		t.Fatalf("无引用删除应 200，got %d: %s", w.Code, w.Body.String())
	}
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM mib_packages WHERE id=?`, pkgID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("包行应已删除: n=%d err=%v", n, err)
	}
	// 审计落账
	var an int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='mib_package_delete'`).Scan(&an); err != nil || an != 1 {
		t.Fatalf("mib_package_delete 审计应 1 行: n=%d err=%v", an, err)
	}
}

func fmtInt(v int64) string {
	return strconv.FormatInt(v, 10)
}

// driveDeletePackage DELETE /api/mib-packages/:id 直驱助手（user=nil=未登录负例位）。
func driveDeletePackage(s *Server, idParam string, user *model.UserAuth) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Params = gin.Params{{Key: "id", Value: idParam}}
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/mib-packages/"+idParam, nil)
	if user != nil {
		c.Set("user", user)
	}
	s.handleDeleteMibPackage(c)
	return w
}

// setupManagedPkg 把夹具包改造成受管库形态：folder_path/file_path=真落盘绝对路径
// （ingest.go 实况同款）+ mib_files 行夹具（级联对账面）；返回包 id 与版本目录。
func setupManagedPkg(t *testing.T, s *Server) (int64, string) {
	t.Helper()
	mibsRoot := t.TempDir()
	pkgDir := filepath.Join(mibsRoot, "library", "huawei", "TEST-PKG@V1")
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "TEST-HUAWEI.txt"), []byte(mibP1TestMIB), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE mib_packages SET folder_path=?, file_path=? WHERE name='TEST-HUAWEI-PKG'`, pkgDir, pkgDir); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO mib_files(package_id,file_name,module_name,sha256,size_bytes,parse_status,created_at)
	    VALUES((SELECT id FROM mib_packages WHERE name='TEST-HUAWEI-PKG'),'TEST-HUAWEI.txt','TEST-HUAWEI',
	    'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',100,'verified',?)`, nowMs()); err != nil {
		t.Fatal(err)
	}
	s.MibsRoot = mibsRoot
	var pkgID int64
	if err := s.DB.QueryRow(`SELECT id FROM mib_packages WHERE name='TEST-HUAWEI-PKG'`).Scan(&pkgID); err != nil {
		t.Fatal(err)
	}
	return pkgID, pkgDir
}

// TestDeleteMibPackageDirDiskConsistency 三性质①删后注册表与磁盘一致：受管库形态删除 →
// 行+mib_files 级联+版本目录磁盘删档+成功审计恰一行，账面与磁盘零残留。
func TestDeleteMibPackageDirDiskConsistency(t *testing.T) {
	s, _ := mibP1TestServer(t)
	admin := &model.UserAuth{User: model.User{Username: "tester", Role: model.RoleAdmin, ID: 1}}
	pkgID, pkgDir := setupManagedPkg(t, s)

	w := driveDeletePackage(s, fmtInt(pkgID), admin)
	if w.Code != http.StatusOK {
		t.Fatalf("无引用删除应 200，got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"dir_removed":true`) {
		t.Fatalf("回包应 dir_removed=true: %s", w.Body.String())
	}
	// 注册表一致：包行+mib_files 级联全删
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM mib_packages WHERE id=?`, pkgID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("包行应已删除: n=%d err=%v", n, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM mib_files WHERE package_id=?`, pkgID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("mib_files 应随包级联删除: n=%d err=%v", n, err)
	}
	// 磁盘一致：版本目录已删档
	if _, err := os.Stat(pkgDir); !os.IsNotExist(err) {
		t.Fatalf("版本目录应已删档: err=%v", err)
	}
	// 成功审计恰 1 行；失败留痕 0 行（删档成功不误报）
	var an int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='mib_package_delete'`).Scan(&an); err != nil || an != 1 {
		t.Fatalf("mib_package_delete 审计应 1 行: n=%d err=%v", an, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='mib_package_delete_dir_fail'`).Scan(&an); err != nil || an != 0 {
		t.Fatalf("删档成功不应落 dir_fail 留痕: n=%d err=%v", an, err)
	}
}

// TestDeleteMibPackageDirFailTrace 三性质③失败留痕：删档失败 → 账面先删（既有语义，不回滚）、
// 目录残留孤儿显形、mib_package_delete_dir_fail 审计行（result=failed，明细带 folder_path+reason）。
func TestDeleteMibPackageDirFailTrace(t *testing.T) {
	s, _ := mibP1TestServer(t)
	admin := &model.UserAuth{User: model.User{Username: "tester", Role: model.RoleAdmin, ID: 1}}
	pkgID, pkgDir := setupManagedPkg(t, s)

	// 注入删档失败（包级 hook 仅单测注入位，用后复原）
	orig := mibPkgDirRemove
	mibPkgDirRemove = func(string) error { return errors.New("injected remove failure") }
	t.Cleanup(func() { mibPkgDirRemove = orig })

	w := driveDeletePackage(s, fmtInt(pkgID), admin)
	if w.Code != http.StatusOK {
		t.Fatalf("删档失败不掩盖主删除结果，仍应 200，got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"dir_removed":false`) {
		t.Fatalf("回包应 dir_removed=false: %s", w.Body.String())
	}
	// 账面先删语义维持：行已删（不回滚），目录残留显形（孤儿目录，运维侧清）
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM mib_packages WHERE id=?`, pkgID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("包行应已删除（账面先删语义维持）: n=%d err=%v", n, err)
	}
	if _, err := os.Stat(pkgDir); err != nil {
		t.Fatalf("删档失败时目录应残留显形: %v", err)
	}
	// 失败留痕：dir_fail 审计恰 1 行（result=failed），明细带版本目录名与失败原因
	var cnt int
	var detail string
	if err := s.DB.QueryRow(`SELECT COUNT(*), COALESCE(MAX(detail),'') FROM audit_log WHERE action='mib_package_delete_dir_fail' AND result='failed'`).Scan(&cnt, &detail); err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("dir_fail 留痕应恰 1 行: n=%d", cnt)
	}
	if !strings.Contains(detail, "TEST-PKG@V1") || !strings.Contains(detail, "目录删档失败") {
		t.Fatalf("dir_fail 留痕明细应带 folder_path+reason: %s", detail)
	}
	// 账面操作本身也留痕（成功审计 1 行）
	var an int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='mib_package_delete'`).Scan(&an); err != nil || an != 1 {
		t.Fatalf("mib_package_delete 审计应 1 行: n=%d err=%v", an, err)
	}
}

// TestDeleteMibPackageGuards 三性质②误删防护补测：401 未登录/403 非 admin/400 id 非法/
// 404 不存在；护栏拦截（folder_path 越出 MibsRoot）→ 目录保留+失败留痕（不静默）。
func TestDeleteMibPackageGuards(t *testing.T) {
	s, _ := mibP1TestServer(t)
	admin := &model.UserAuth{User: model.User{Username: "tester", Role: model.RoleAdmin, ID: 1}}
	viewer := &model.UserAuth{User: model.User{Username: "v", Role: model.RoleViewer, ID: 2}}

	// ① 未登录 401
	if w := driveDeletePackage(s, "1", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，got %d: %s", w.Code, w.Body.String())
	}
	// ② 非 admin 403
	if w := driveDeletePackage(s, "1", viewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 删包应 403，got %d: %s", w.Code, w.Body.String())
	}
	// ③ id 非法 400（非数字 / <=0）
	if w := driveDeletePackage(s, "abc", admin); w.Code != http.StatusBadRequest {
		t.Fatalf("id 非数字应 400，got %d", w.Code)
	}
	if w := driveDeletePackage(s, "0", admin); w.Code != http.StatusBadRequest {
		t.Fatalf("id<=0 应 400，got %d", w.Code)
	}
	// ④ 未知包 404
	if w := driveDeletePackage(s, "999999", admin); w.Code != http.StatusNotFound {
		t.Fatalf("未知包应 404，got %d: %s", w.Code, w.Body.String())
	}
	// ⑤ 护栏拦截：folder_path 越出 MibsRoot → 200 删除账面、目录保留、dir_fail 留痕显形
	pkgID, _ := setupManagedPkg(t, s)
	outDir := t.TempDir() // MibsRoot 外（setupManagedPkg 已将 s.MibsRoot 指向其私有根，outDir 在其外）
	if err := os.WriteFile(filepath.Join(outDir, "TEST-HUAWEI.txt"), []byte(mibP1TestMIB), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE mib_packages SET folder_path=?, file_path=? WHERE id=?`, outDir, outDir, pkgID); err != nil {
		t.Fatal(err)
	}
	w := driveDeletePackage(s, fmtInt(pkgID), admin)
	if w.Code != http.StatusOK {
		t.Fatalf("护栏拦截不掩盖账面删除，仍应 200，got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"dir_removed":false`) {
		t.Fatalf("护栏拦截回包应 dir_removed=false: %s", w.Body.String())
	}
	// 目录保留（护栏禁越界删除）
	if _, err := os.Stat(filepath.Join(outDir, "TEST-HUAWEI.txt")); err != nil {
		t.Fatalf("护栏拦截应保留越界目录: %v", err)
	}
	// 失败留痕显形（reason=护栏拦截）
	var cnt int
	var detail string
	if err := s.DB.QueryRow(`SELECT COUNT(*), COALESCE(MAX(detail),'') FROM audit_log WHERE action='mib_package_delete_dir_fail' AND result='failed'`).Scan(&cnt, &detail); err != nil {
		t.Fatal(err)
	}
	if cnt != 1 {
		t.Fatalf("护栏拦截应落 dir_fail 留痕 1 行: n=%d", cnt)
	}
	if !strings.Contains(detail, "护栏拦截") {
		t.Fatalf("护栏拦截留痕明细应带 reason: %s", detail)
	}
}

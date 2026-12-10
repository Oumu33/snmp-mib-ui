// mib_oidtree_test.go —— OID 树直查启停闸单测（修复记录 #2，fulltest-mib）：
// ?module= 直查与模块清单同一权威（verified+enabled 包 + 预设种子）——停用包禁绕过清单直展树
// （change-017 定版 5：停用包对 OID 树与生成引擎不可见）。mibsvc 工作集入库即加载、启停不回收，
// 闸只能落在 handler 按 DB enabled 状态判。
package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/mibsvc"
)

const oidTreeTestMIB = `TEST-HUAWEI DEFINITIONS ::= BEGIN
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

func oidTreeTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "oidtree.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	pkgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(pkgDir, "TEST-HUAWEI.txt"), []byte(oidTreeTestMIB), 0o644); err != nil {
		t.Fatal(err)
	}
	mib := mibsvc.New(filepath.Join("..", "..", "seed", "mibs"))
	mib.AddPackageDir(pkgDir)
	if _, err := db.Exec(`INSERT INTO mib_packages(vendor,name,version,file_path,compile_status,oid_count,enabled,origin,brand_key,created_at)
	    VALUES('test','TEST-HUAWEI-PKG','V1',?,'`+model.MibCompileVerified+`',2,1,'scan','huawei',?)`, pkgDir, nowMs()); err != nil {
		t.Fatalf("包夹具: %v", err)
	}
	return &Server{DB: db, MIB: mib}
}

func driveOIDTree(s *Server, query string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/oid-tree"+query, nil)
	s.handleOIDTree(c)
	return w
}

func TestOIDTreeDisabledPackageDirectQueryGated(t *testing.T) {
	s := oidTreeTestServer(t)

	// 基线：启用包直查出树（工作集经 AddPackageDir 可解析）
	w := driveOIDTree(s, "?module=TEST-HUAWEI")
	if w.Code != http.StatusOK {
		t.Fatalf("启用包直查应 200，got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "testVendor") {
		t.Fatalf("树应含 testVendor 节点: %s", w.Body.String())
	}

	// 停用：直查须 404（修复前 200 出树=缺陷形态）
	if _, err := s.DB.Exec(`UPDATE mib_packages SET enabled=0 WHERE name='TEST-HUAWEI-PKG'`); err != nil {
		t.Fatal(err)
	}
	w = driveOIDTree(s, "?module=TEST-HUAWEI")
	if w.Code != http.StatusNotFound {
		t.Fatalf("停用包直查应 404（修复记录 #2），got %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "停用") {
		t.Fatalf("404 报因应点明停用: %s", w.Body.String())
	}
	// 模块清单同口径隐藏（对照口径，fulltest 已证；此处锁回归）
	w = driveOIDTree(s, "")
	if w.Code != http.StatusOK {
		t.Fatalf("模块清单应 200，got %d", w.Code)
	}
	if strings.Contains(w.Body.String(), "TEST-HUAWEI") {
		t.Fatalf("模块清单应隐藏停用包模块: %s", w.Body.String())
	}

	// 重新启用 → 直查恢复 200（启停双向语义完整）
	if _, err := s.DB.Exec(`UPDATE mib_packages SET enabled=1 WHERE name='TEST-HUAWEI-PKG'`); err != nil {
		t.Fatal(err)
	}
	w = driveOIDTree(s, "?module=TEST-HUAWEI")
	if w.Code != http.StatusOK {
		t.Fatalf("重新启用后直查应恢复 200，got %d: %s", w.Code, w.Body.String())
	}
}

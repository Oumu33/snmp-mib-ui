// miblib_test.go —— MIB 库域 confirm 空白名单 API 回归（n1-confirm-fix 线，N-1）：
// API 面 POST /api/mib-scans/confirm body only:[]（HEAD 态死路载荷）应=全部入库（SPEC 4.4
// 「only 白名单空=全部」）；only 字段整个省略同语义；显式键白名单语义不变。
package api

import (
	"encoding/json"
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
	"mibui-fusion/backend/internal/service/miblib"
	"mibui-fusion/backend/internal/service/mibsvc"
)

// n1StdMIB 标准 MIB 样例（mib-2 弧散文件包；与 mibP1TestMIB 厂商样例配对出两候选）。
const n1StdMIB = `TEST-GOOD-N1 DEFINITIONS ::= BEGIN
IMPORTS Integer32, OBJECT-TYPE, mib-2 FROM SNMPv2-SMI;

testGoodN1 OBJECT-TYPE
    SYNTAX Integer32
    MAX-ACCESS read-only
    STATUS current
    DESCRIPTION "tiny good mib n1"
::= { mib-2 994 }

END`

func n1TestServer(t *testing.T) (*Server, string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "n1.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	pkgDir := t.TempDir()
	mib := mibsvc.New(filepath.Join("..", "..", "seed", "mibs"))
	store := miblib.NewStore(pkgDir)
	if err := store.EnsureZones(); err != nil {
		t.Fatalf("三区初始化: %v", err)
	}
	return &Server{DB: db, MIB: mib, MibsRoot: pkgDir, MibLib: miblib.New(db, mib, store)}, pkgDir
}

func n1Confirm(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/mib-scans/confirm", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "t", Role: model.RoleAdmin, Status: model.UserStatusActive}})
	s.handleConfirmMibScan(c)
	return w
}

func TestConfirmMibScanEmptyOnlyMeansAll(t *testing.T) {
	s, _ := n1TestServer(t)

	// 扫描根素材：首层品牌目录+name@ver 子目录（目录包）＋首层散文件目录（单文件包）＝两候选
	src := t.TempDir()
	hw := filepath.Join(src, "HUAWEI", "S5730@V200R019")
	if err := os.MkdirAll(hw, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hw, "TEST-HUAWEI.txt"), []byte(mibP1TestMIB), 0o644); err != nil {
		t.Fatal(err)
	}
	std := filepath.Join(src, "ietf")
	if err := os.MkdirAll(std, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(std, "TEST-GOOD-N1.txt"), []byte(n1StdMIB), 0o644); err != nil {
		t.Fatal(err)
	}
	reg, err := s.DB.CreateMibScanRoot(src, "N1 API 回归根", 1, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatal(err)
	}

	// ★主断言：body only:[]（HEAD 态死路载荷）→ 200＋全量 outcomes 全 ingested
	w := n1Confirm(t, s, `{"scan_root_id":`+strconv.FormatInt(reg.ID, 10)+`,"only":[]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("only:[] 应 200，got %d: %s", w.Code, w.Body.String())
	}
	var out struct {
		Data struct {
			Outcomes []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"outcomes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("回包解析失败: %v", err)
	}
	if len(out.Data.Outcomes) != 2 {
		t.Fatalf("only:[] 应=全部（2 outcomes），got %d: %s", len(out.Data.Outcomes), w.Body.String())
	}
	for _, oc := range out.Data.Outcomes {
		if oc.Status != "ingested" {
			t.Fatalf("only:[] 应全量入库成功: %+v", oc)
		}
	}

	// 对照组①：only 字段整个省略 → 同语义（重扫 unchanged → 逐包回显非空）
	w2 := n1Confirm(t, s, `{"scan_root_id":`+strconv.FormatInt(reg.ID, 10)+`}`)
	if w2.Code != http.StatusOK {
		t.Fatalf("only 省略应 200，got %d: %s", w2.Code, w2.Body.String())
	}
	var out2 struct {
		Data struct {
			Outcomes []struct {
				Status string `json:"status"`
			} `json:"outcomes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &out2); err != nil {
		t.Fatalf("回包解析失败: %v", err)
	}
	if len(out2.Data.Outcomes) != 2 {
		t.Fatalf("only 省略应同判=全部（2 outcomes 非空），got %d", len(out2.Data.Outcomes))
	}

	// 对照组②：显式键白名单语义不变——新增第三包后重扫，单选新包 → 只入该包
	extra := filepath.Join(src, "extra")
	if err := os.MkdirAll(extra, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(extra, "TEST-GOOD-EXTRA.txt"), []byte(strings.Replace(n1StdMIB, "TEST-GOOD-N1", "TEST-GOOD-EXTRA", -1)), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := httptest.NewRecorder()
	cs, _ := gin.CreateTestContext(ws)
	cs.Request = httptest.NewRequest(http.MethodPost, "/api/mib-scans", strings.NewReader(`{"scan_root_id":`+strconv.FormatInt(reg.ID, 10)+`}`))
	cs.Request.Header.Set("Content-Type", "application/json")
	cs.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "t", Role: model.RoleAdmin, Status: model.UserStatusActive}})
	s.handleRunMibScan(cs)
	if ws.Code != http.StatusOK {
		t.Fatalf("扫描应 200，got %d: %s", ws.Code, ws.Body.String())
	}
	var scan struct {
		Data struct {
			Candidates []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"candidates"`
		} `json:"data"`
	}
	if err := json.Unmarshal(ws.Body.Bytes(), &scan); err != nil {
		t.Fatalf("扫描回包解析失败: %v", err)
	}
	var extraKey string
	for _, cand := range scan.Data.Candidates {
		if cand.Name == "TEST-GOOD-EXTRA" {
			extraKey = cand.ID
		}
	}
	if extraKey == "" {
		t.Fatalf("未取到新包候选键: %s", ws.Body.String())
	}
	// 候选键含 \x1f 分隔符（existingKey 口径）——body 走 json.Marshal 保证合法转义（与前端 re-marshal 同形）
	bodyBytes, err := json.Marshal(map[string]any{"scan_root_id": reg.ID, "only": []string{extraKey}})
	if err != nil {
		t.Fatal(err)
	}
	w3 := n1Confirm(t, s, string(bodyBytes))
	if w3.Code != http.StatusOK {
		t.Fatalf("显式键 confirm 应 200，got %d: %s", w3.Code, w3.Body.String())
	}
	var out3 struct {
		Data struct {
			Outcomes []struct {
				Name   string `json:"name"`
				Status string `json:"status"`
			} `json:"outcomes"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w3.Body.Bytes(), &out3); err != nil {
		t.Fatalf("回包解析失败: %v", err)
	}
	if len(out3.Data.Outcomes) != 1 || out3.Data.Outcomes[0].Name != "TEST-GOOD-EXTRA" || out3.Data.Outcomes[0].Status != "ingested" {
		t.Fatalf("显式键应只入新包一包: %+v（body=%s）", out3.Data.Outcomes, w3.Body.String())
	}
}

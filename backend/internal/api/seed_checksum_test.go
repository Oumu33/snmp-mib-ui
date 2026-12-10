// seed_checksum_test.go —— 种子校验和显式接受口（修复残留 (a)）API 层回归。
// 直调 handler（gin 测试上下文，零实网）：角色闸 + 造假摘要拒 + 正确对账接受 + 无 body 缺省。
package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
)

const seedChecksumTestYAML = "../../seed/components.yaml"

func seedChecksumTestServer(t *testing.T) (*Server, *repo.DB) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "seedacc.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db, SeedYAML: seedChecksumTestYAML}, db
}

func seedChecksumCall(s *Server, admin bool, body string) (int, map[string]any) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/system/seed-checksum/accept",
		strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	if admin {
		c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}})
	} else {
		c.Set("user", &model.UserAuth{User: model.User{ID: 2, Username: "tester", Role: model.RoleViewer}})
	}
	s.handleAcceptSeedChecksum(c)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestSeedChecksumAcceptFabricatedRejected(t *testing.T) {
	s, db := seedChecksumTestServer(t)

	// 未登录 → 401（角色闸前置）
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/system/seed-checksum/accept", nil)
	s.handleAcceptSeedChecksum(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401，实得 %d", w.Code)
	}
	// viewer → 403
	if code, _ := seedChecksumCall(s, false, ""); code != http.StatusForbidden {
		t.Fatalf("viewer 应 403，实得 %d", code)
	}

	// 造假摘要（全零）→ 400 checksum_mismatch，零落库
	code, out := seedChecksumCall(s, true, `{"expected_sha256":"`+strings.Repeat("0", 64)+`"}`)
	if code != http.StatusBadRequest {
		t.Fatalf("造假摘要应 400，实得 %d body=%v", code, out)
	}
	if !strings.Contains(string(jsonValue(out, "code")), "checksum_mismatch") {
		t.Fatalf("应 checksum_mismatch：%v", out)
	}
	_, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil || has {
		t.Fatalf("拒绝路径不得落库 meta：has=%v err=%v", has, err)
	}
}

func TestSeedChecksumAcceptCorrectAndNoBody(t *testing.T) {
	s, db := seedChecksumTestServer(t)
	raw, err := os.ReadFile(seedChecksumTestYAML)
	if err != nil {
		t.Fatalf("读种子文件: %v", err)
	}
	sum := sha256.Sum256(raw)
	actual := hex.EncodeToString(sum[:])

	// 正确对账值 → 200；meta 落位；审计行在
	code, out := seedChecksumCall(s, true, `{"expected_sha256":"`+actual+`"}`)
	if code != http.StatusOK {
		t.Fatalf("正确对账应 200，实得 %d body=%v", code, out)
	}
	stored, has, err := db.GetMeta("components_yaml_sha256")
	if err != nil || !has || stored != actual {
		t.Fatalf("接受后 meta 落位不符: stored=%s has=%v err=%v", stored, has, err)
	}
	var action, actorName string
	if err := db.QueryRow(`SELECT action, actor_name FROM audit_log WHERE action='seed_checksum_accept' ORDER BY id DESC LIMIT 1`).
		Scan(&action, &actorName); err != nil || action != "seed_checksum_accept" || actorName != "tester" {
		t.Fatalf("审计行：%v %s", err, actorName)
	}

	// 无 body（缺省接受文件实算值）→ 200
	code, out = seedChecksumCall(s, true, "")
	if code != http.StatusOK {
		t.Fatalf("无 body 应 200，实得 %d body=%v", code, out)
	}
	stored2, _, _ := db.GetMeta("components_yaml_sha256")
	if stored2 != actual {
		t.Fatalf("无 body 接受后 meta 应仍为文件实算值，实得 %s", stored2)
	}
}

func jsonValue(m map[string]any, key string) []byte {
	if v, ok := m[key].(string); ok {
		return []byte(v)
	}
	return nil
}

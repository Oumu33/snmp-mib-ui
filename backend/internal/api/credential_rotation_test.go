// credential_rotation_test.go —— 凭据状态化轮换 API 单测（SPEC 6.1.2 第 4 条）。
// 钉死：发起落草稿不改现值、未实测切换 409、实测走 credcheck 真检活（UDP 黑洞=
// timeout_unreachable → test_failed 且仍拒切换）、切换/回退经 handler 真生效、
// api_token 发起被如实拒。正向实测（ok）分类由 credcheck 既有测试与 repo 状态机
// 测试覆盖，本处以 repo 记账 ok 后验 handler 推进链。
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/masterkey"
	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func rotationAPITestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "rotation-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	mk := masterkey.New(filepath.Join(t.TempDir(), "master.key"))
	if _, _, err := mk.Generate(); err != nil {
		t.Fatalf("主密钥: %v", err)
	}
	return &Server{DB: db, MK: mk}
}

func driveRotation(t *testing.T, s *Server, handler func(*gin.Context), params gin.Params, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest("POST", "/x", strings.NewReader(body))
	c.Request = req
	c.Params = params
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}})
	handler(c)
	return w
}

func rotationRespData(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var resp struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("解析响应: %v body=%s", err, w.Body.String())
	}
	return resp.Data
}

func TestRotationAPIFlow(t *testing.T) {
	s := rotationAPITestServer(t)
	actor := repo.AuditActor{Name: "tester"}
	credID, err := s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
		Name: "api-rot", Kind: model.CredentialKindSNMPv2c, Secret: "old-community",
	}, actor)
	if err != nil {
		t.Fatalf("建档: %v", err)
	}
	idParam := gin.Params{{Key: "id", Value: strconv.FormatInt(credID, 10)}}

	// 发起轮换 → 201 pending_test；档案现值不动
	w := driveRotation(t, s, s.handleStartRotation, idParam, `{"name":"api-rot","kind":"snmp_v2c","secret":"new-community"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("发起轮换应 201: %d %s", w.Code, w.Body.String())
	}
	data := rotationRespData(t, w)
	if data["status"] != model.RotationStatusPendingTest {
		t.Fatalf("发起后状态应 pending_test: %v", data["status"])
	}
	rid := int64(data["id"].(float64))
	ridParam := gin.Params{{Key: "rid", Value: strconv.FormatInt(rid, 10)}}
	full, _ := s.DB.GetCredentialFullByID(credID)
	if plain, err := s.MK.Decrypt(full.SecretEnc); err != nil || string(plain) != "old-community" {
		t.Fatalf("发起后档案应仍为旧值: plain=%q err=%v", plain, err)
	}

	// 未实测切换 → 409
	w = driveRotation(t, s, s.handleSwitchRotation, ridParam, `{}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("未实测切换应 409: %d %s", w.Code, w.Body.String())
	}

	// 实测：adhoc UDP 黑洞（不应答）→ timeout_unreachable → test_failed
	port, stop := startUDPSink(t)
	defer stop()
	body := `{"target":{"host":"127.0.0.1","port":` + strconv.Itoa(port) + `}}`
	w = driveRotation(t, s, s.handleTestRotation, ridParam, body)
	if w.Code != http.StatusOK {
		t.Fatalf("实测应 200: %d %s", w.Code, w.Body.String())
	}
	data = rotationRespData(t, w)
	if data["status"] != model.RotationStatusTestFailed || data["test_result"] != model.CheckTimeoutUnreach {
		t.Fatalf("黑洞实测应 test_failed/timeout_unreachable: status=%v result=%v", data["status"], data["test_result"])
	}
	// 实测未过切换仍 409
	w = driveRotation(t, s, s.handleSwitchRotation, ridParam, `{}`)
	if w.Code != http.StatusConflict {
		t.Fatalf("实测未过切换应 409: %d %s", w.Code, w.Body.String())
	}

	// 正向记账 ok（状态机口径已由 repo 测试钉死）→ handler 切换生效
	if _, err := s.DB.RecordRotationTest(rid, model.CheckOK, json.RawMessage(`{"worst":"ok"}`), actor); err != nil {
		t.Fatalf("记账 ok: %v", err)
	}
	w = driveRotation(t, s, s.handleSwitchRotation, ridParam, `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("tested 后切换应 200: %d %s", w.Code, w.Body.String())
	}
	full, _ = s.DB.GetCredentialFullByID(credID)
	if plain, _ := s.MK.Decrypt(full.SecretEnc); string(plain) != "new-community" {
		t.Fatalf("切换后档案应为新值: %q", plain)
	}

	// handler 回退 → 档案恢复旧值
	w = driveRotation(t, s, s.handleRollbackRotation, ridParam, `{}`)
	if w.Code != http.StatusOK {
		t.Fatalf("回退应 200: %d %s", w.Code, w.Body.String())
	}
	full, _ = s.DB.GetCredentialFullByID(credID)
	if plain, _ := s.MK.Decrypt(full.SecretEnc); string(plain) != "old-community" {
		t.Fatalf("回退后档案应恢复旧值: %q", plain)
	}
}

func TestRotationAPIStartRejectsAPIToken(t *testing.T) {
	s := rotationAPITestServer(t)
	credID, err := s.DB.CreateCredential(s.MK.Encrypt, model.CredentialWriteParams{
		Name: "tok", Kind: model.CredentialKindAPIToken, Secret: "glsa-xxxx",
	}, repo.AuditActor{Name: "tester"})
	if err != nil {
		t.Fatalf("建档: %v", err)
	}
	w := driveRotation(t, s, s.handleStartRotation,
		gin.Params{{Key: "id", Value: strconv.FormatInt(credID, 10)}}, `{"name":"tok","kind":"api_token","secret":"glsa-yyyy"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("api_token 发起轮换应 422 如实拒: %d %s", w.Code, w.Body.String())
	}
}

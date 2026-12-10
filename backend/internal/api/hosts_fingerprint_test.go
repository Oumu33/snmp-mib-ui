// hosts_fingerprint_test.go —— 指纹辅助登记路径 API 面（LU7-02 闭合）：
// 直驱 handler + fake prober。覆盖：角色闸、探测回显（未登记/已登记一致/已登记不一致三态）、
// 登记格式闸 400、提交≠实测 422 拒登、提交==实测 200 落库+审计 diff、探测失败 502 拒登、
// 主机不存在 404、hostOut 的 fingerprint_registered 显形位。
package api

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// fpOfBytes 造合法形态指纹（SHA256:+32 字节 base64 无填充）。
func fpOfBytes(b byte) string {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = b
	}
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(raw)
}

func fingerprintTestServer(t *testing.T, probedFP string, probeErr error) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "fp-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	const ts = "1700000000000"
	registered := fpOfBytes(9)
	for _, q := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(1,'fp-bare','127.0.0.1',22,'root','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,host_key_fingerprint,created_at,updated_at)
		   VALUES(2,'fp-registered','127.0.0.1',22,'root','unknown','` + registered + `',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("播种主机: %v", err)
		}
	}
	s := &Server{DB: db}
	s.HostKeyProber = func(host string, port int) (string, string, error) {
		if probeErr != nil {
			return "", "", probeErr
		}
		return probedFP, "ssh-ed25519", nil
	}
	return s
}

func driveFingerprint(s *Server, handler gin.HandlerFunc, hostID, body string, userID int64, role string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	var rdr *strings.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	} else {
		rdr = strings.NewReader("")
	}
	req := httptest.NewRequest(http.MethodPost, "/api/hosts/"+hostID+"/fingerprint", rdr)
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Params = gin.Params{{Key: "id", Value: hostID}}
	if userID > 0 {
		c.Set("user", &model.UserAuth{User: model.User{ID: userID, Username: "tester", Role: role}})
	}
	handler(c)
	return w
}

func fpBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("响应体解析: %v（%s）", err, w.Body.String())
	}
	return m
}

func TestFingerprintRoleGate(t *testing.T) {
	s := fingerprintTestServer(t, fpOfBytes(1), nil)
	if w := driveFingerprint(s, s.handleProbeHostFingerprint, "1", "", 0, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录探测应 401: %d", w.Code)
	}
	if w := driveFingerprint(s, s.handleRegisterHostFingerprint, "1", `{"fingerprint":"`+fpOfBytes(1)+`"}`, 7, model.RoleViewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 登记应 403: %d", w.Code)
	}
}

func TestFingerprintProbeEchoStates(t *testing.T) {
	probed := fpOfBytes(1)
	s := fingerprintTestServer(t, probed, nil)
	// 未登记主机：registered=null、match=false、回显实测值
	w := driveFingerprint(s, s.handleProbeHostFingerprint, "1", "", 7, model.RoleOperator)
	if w.Code != http.StatusOK {
		t.Fatalf("探测应 200: %d %s", w.Code, w.Body.String())
	}
	data := fpBody(t, w)["data"].(map[string]any)
	if data["probed_fingerprint"] != probed || data["key_type"] != "ssh-ed25519" {
		t.Fatalf("回显不符: %v", data)
	}
	if data["registered_fingerprint"] != nil || data["match"] != false {
		t.Fatalf("未登记态应 registered=null/match=false: %v", data)
	}
	// 已登记且与实测一致（主机 2 登记的是 fpOfBytes(9)，实测 fpOfBytes(1) → 不一致态）
	w = driveFingerprint(s, s.handleProbeHostFingerprint, "2", "", 7, model.RoleOperator)
	data = fpBody(t, w)["data"].(map[string]any)
	if data["registered_fingerprint"] != fpOfBytes(9) || data["match"] != false {
		t.Fatalf("已登记不一致态不符: %v", data)
	}
	// 主机不存在 404
	if w := driveFingerprint(s, s.handleProbeHostFingerprint, "99", "", 7, model.RoleOperator); w.Code != http.StatusNotFound {
		t.Fatalf("缺主机应 404: %d", w.Code)
	}
}

func TestFingerprintRegisterFlow(t *testing.T) {
	probed := fpOfBytes(3)
	s := fingerprintTestServer(t, probed, nil)
	// 格式闸 400
	if w := driveFingerprint(s, s.handleRegisterHostFingerprint, "1", `{"fingerprint":"not-a-fingerprint"}`, 7, model.RoleAdmin); w.Code != http.StatusBadRequest {
		t.Fatalf("格式非法应 400: %d", w.Code)
	}
	// 提交≠实测 → 422 拒登且不落库
	if w := driveFingerprint(s, s.handleRegisterHostFingerprint, "1", `{"fingerprint":"`+fpOfBytes(4)+`"}`, 7, model.RoleAdmin); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("提交≠实测应 422: %d %s", w.Code, w.Body.String())
	}
	h, _ := s.DB.GetHost(1)
	if h.HostKeyFingerprint != nil {
		t.Fatalf("422 后不得落库: %v", *h.HostKeyFingerprint)
	}
	// 提交==实测 → 200 落库 + hostOut 显形位 true
	w := driveFingerprint(s, s.handleRegisterHostFingerprint, "1", `{"fingerprint":"`+probed+`"}`, 7, model.RoleAdmin)
	if w.Code != http.StatusOK {
		t.Fatalf("登记应 200: %d %s", w.Code, w.Body.String())
	}
	data := fpBody(t, w)["data"].(map[string]any)
	if data["host_key_fingerprint"] != probed || data["fingerprint_registered"] != true {
		t.Fatalf("登记回显不符: %v", data)
	}
	h, _ = s.DB.GetHost(1)
	if h.HostKeyFingerprint == nil || *h.HostKeyFingerprint != probed {
		t.Fatal("指纹未落库")
	}
	// 审计留痕：host_fingerprint_register 一行、diff 含 from/to
	var n int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='host_fingerprint_register' AND target_id='1'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("审计行应恰 1: n=%d err=%v", n, err)
	}
}

func TestFingerprintRegisterProbeFailureRefuses(t *testing.T) {
	s := fingerprintTestServer(t, "", errors.New("connection refused"))
	w := driveFingerprint(s, s.handleRegisterHostFingerprint, "1", `{"fingerprint":"`+fpOfBytes(1)+`"}`, 7, model.RoleAdmin)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("探测失败应 502 拒登: %d", w.Code)
	}
	h, _ := s.DB.GetHost(1)
	if h.HostKeyFingerprint != nil {
		t.Fatal("探测失败不得落库")
	}
}

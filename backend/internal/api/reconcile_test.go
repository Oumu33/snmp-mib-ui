// reconcile_test.go —— 件13 复探对账 API 单测（直驱 handler；SSH 为脚本化 fake 通道，零真实网络）：
// 手动触发（主机范围、无实体改标、审计留痕）、未知主机 404、viewer 写 403、从未复探的空态如实。
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/reconcile"
	"mibui-fusion/backend/internal/sshx"
)

type reconcileFakeChannel struct{ out string }

func (c *reconcileFakeChannel) Probe(context.Context) error { return nil }
func (c *reconcileFakeChannel) Close() error                { return nil }
func (c *reconcileFakeChannel) PutFile(context.Context, string, []byte, uint32) error {
	return nil
}
func (c *reconcileFakeChannel) FetchFile(context.Context, string, int64) ([]byte, error) {
	return nil, nil
}
func (c *reconcileFakeChannel) RemoteHash(context.Context, string) (string, error) { return "", nil }
func (c *reconcileFakeChannel) Run(context.Context, string, sshx.RunOpts) (*sshx.RunResult, error) {
	return &sshx.RunResult{ExitCode: 0, Stdout: c.out}, nil
}

func reconcileTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "reconcile-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	const ts = "1700000000000"
	for _, q := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,agent_expected,created_at,updated_at)
		   VALUES(7,'testbed-host','192.0.2.20',22,'root','reachable',0,` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,category,health_probe,ports,created_at)
		   VALUES(3,'redfish-exporter','redfish-exporter','exporter','{"type":"metrics_up"}','[{"port":9610,"protocol":"http"}]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,unit_name,container_name,status,created_at,updated_at)
		   VALUES(31,3,7,'mibui-redfish-exporter','na',0,'mibui-redfish-exporter.service','','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具: %v\n%s", err, q)
		}
	}
	ch := &reconcileFakeChannel{out: "inactive\n###SHOW\nLoadState=not-found\nActiveState=inactive\nSubState=dead\n###UPTIME\n1000.00 1.00\n"}
	SetReconcileService(&reconcile.Service{DB: db, ChanOpen: func(context.Context, int64) (sshx.Channel, func(), error) {
		return ch, func() {}, nil
	}})
	t.Cleanup(func() { SetReconcileService(nil) })
	return &Server{DB: db}
}

func driveReconcile(t *testing.T, s *Server, method, path, body, role string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: role}})
	if method == http.MethodPost {
		s.handleReconcileRun(c)
	} else {
		s.handleReconcileLast(c)
	}
	return w
}

func TestReconcileLastEmptyBeforeAnyRun(t *testing.T) {
	s := reconcileTestServer(t)
	w := driveReconcile(t, s, http.MethodGet, "/api/reconcile/last?host_id=7", "", model.RoleViewer)
	if w.Code != http.StatusOK {
		t.Fatalf("应 200: %d %s", w.Code, w.Body.String())
	}
	var out struct {
		Data struct {
			Run    *repo.ReconcileRun     `json:"run"`
			States []repo.ReconcileState `json:"states"`
		} `json:"data"`
		DataTime *int64 `json:"data_time"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Data.Run != nil || len(out.Data.States) != 0 || out.DataTime != nil {
		t.Fatalf("从未复探应如实空态: %s", w.Body.String())
	}
}

func TestReconcileRunFlipsNoEntityAndAudits(t *testing.T) {
	s := reconcileTestServer(t)
	w := driveReconcile(t, s, http.MethodPost, "/api/reconcile/run", `{"host_id":7}`, model.RoleOperator)
	if w.Code != http.StatusOK {
		t.Fatalf("应 200: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"flipped":1`) || !strings.Contains(w.Body.String(), "无实体") {
		t.Fatalf("报告应含改标 1 与无实体原因: %s", w.Body.String())
	}
	inst, _ := s.DB.GetInstanceByID(31)
	if inst == nil || inst.Status != model.InstanceDown {
		t.Fatalf("redfish-exporter 无实体应改标 down: %+v", inst)
	}
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action=? AND target_id='7'`, repo.ReconcileAuditActionRun).Scan(&n)
	if n != 1 {
		t.Fatalf("手动触发应留 1 条审计，实得 %d", n)
	}
	w = driveReconcile(t, s, http.MethodGet, "/api/reconcile/last?host_id=7", "", model.RoleViewer)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"final_status":"down"`) ||
		!strings.Contains(w.Body.String(), `"registered_status":"running"`) {
		t.Fatalf("查询应带真实状态与平台原登记: %s", w.Body.String())
	}
}

func TestReconcileRunGuards(t *testing.T) {
	s := reconcileTestServer(t)
	if w := driveReconcile(t, s, http.MethodPost, "/api/reconcile/run", `{"host_id":999}`, model.RoleAdmin); w.Code != http.StatusNotFound {
		t.Fatalf("未知主机应 404: %d %s", w.Code, w.Body.String())
	}
	if w := driveReconcile(t, s, http.MethodPost, "/api/reconcile/run", `{}`, model.RoleViewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 触发应 403: %d", w.Code)
	}
	if w := driveReconcile(t, s, http.MethodGet, "/api/reconcile/last?host_id=abc", "", model.RoleViewer); w.Code != http.StatusBadRequest {
		t.Fatalf("非法 host_id 应 400: %d", w.Code)
	}
}

// config_version_reverify_test.go —— verifying 复验入口 API 面（真机 §24.4 F4 修复）：
//
//	直驱 handler（不经路由中间件——会话闸语义归中间件层，requireRole 在 handler 内实测）。
//	覆盖：角色闸 401/403、引擎未装配 503、非 verifying 态 409 conflict、假 id 404、
//	同版本并发重复触发 409 reverify_in_flight（details 携版本当前状态——「重复触发回当前状态」）。
//	复验核心语义（证据重跑/合法迁移出口/留痕三面）由 service 层单测承载（reverify_test.go 六场景）。
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/deploy"
)

// reverifyBlockingEvidence 阻塞式证据源（api 侧实现 deploy.EvidenceSource——
// Step2 阻塞至 release 关闭，供在飞守卫观测）。
type reverifyBlockingEvidence struct {
	entered chan struct{}
	release chan struct{}
}

func (f *reverifyBlockingEvidence) Step2(ctx context.Context, q deploy.ScrapeQuery) (bool, bool, string) {
	select {
	case <-f.entered:
	default:
		close(f.entered)
	}
	<-f.release
	return false, true, "步二阻塞后挂起（api 测试注入）"
}

func (f *reverifyBlockingEvidence) Step3(ctx context.Context, q deploy.ScrapeQuery) (bool, bool, string) {
	return false, true, "步三挂起（api 测试注入）"
}

func reverifyAPITestServer(t *testing.T) (*Server, *deploy.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "reverify-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	const ts = "1700000000000"
	// 载体链（FK 全开）+ 版本行 + 挂起下发单：v1=verifying（deploy_order_id=9 指向 config_update
	// 挂起单——分片 write_file=succeeded 落地、final_verdict=skipped 挂起形态）、v2=generated
	// （非 verifying 拒绝形态）。在飞守卫与复验证据面均可达。
	for _, q := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,created_at,updated_at)
		   VALUES(7,'reverify-test','127.0.0.1',22,'unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at)
		   VALUES(40,'vmalert','vmalert','seed','alerting','standard','reload',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(50,40,7,'mibui-vmalert','pull','mibui-vmalert.service','running',` + ts + `,` + ts + `)`,
		`INSERT INTO config_targets(id,instance_id,carrier,file_path,format,drift_status,created_at,updated_at)
		   VALUES(1,50,'component_instance','/opt/mibui-testbed/etc/vmalert/rules.yml','yaml','never_dispatched',` + ts + `,` + ts + `)`,
		`INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,status,validation_result,created_at)
		   VALUES(1,1,1,'generated','k: v','hash-v1','verifying','{"engine":"test","artifact":{"devices":[{"device_id":2,"poll_sec":30}],"modules":[{"name":"m"}]}}',` + ts + `)`,
		`INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,status,validation_result,created_at)
		   VALUES(2,1,2,'generated','k: v2','hash-v2','generated','{"engine":"test"}',` + ts + `)`,
		`INSERT INTO deploy_orders(id,order_type,plan_hash,status,targets,steps,created_at)
		   VALUES(9,'config_update','reverify-api-test','partial_failed',
		   '{"order_type":"config_update","exec_mode":"execute","config_version_id":1,"target_id":1,"component_key":"vmalert","component_id":40,"carrier":"component_instance","content_hash":"hash-v1","effect":{"config_kind":"rules.yml","effect_action":"restart","effect_mode":"restart","verified":1},"slices":[{"host_id":7,"host_name":"reverify-test","mgmt_ip":"127.0.0.1","file_path":"/opt/mibui-testbed/etc/vmalert/rules.yml","unit_name":"mibui-vmalert.service"}]}',
		   '{"hosts":[{"host_id":7,"host_name":"reverify-test","mgmt_ip":"127.0.0.1","status":"succeeded","steps":[{"seq":1,"stage":"write_file","status":"succeeded"},{"seq":2,"stage":"final_verdict","status":"skipped","detail":"{\"step\":\"two\",\"suspended\":true}"}]}]}',
		   ` + ts + `)`,
		`UPDATE config_versions SET deploy_order_id=9 WHERE id=1`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具: %v\n%s", err, q)
		}
	}
	eng := deploy.NewEngine(db, nil, nil, nil, deploy.EngineConfig{})
	return &Server{DB: db, Deploy: eng}, eng
}

// driveReverify 直驱 handler（方法/路径/体 → 回录；路径参数手工注入）。
func driveReverify(s *Server, versionID string, userID int64, role string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/config-versions/"+versionID+"/reverify", nil)
	c.Request = req
	c.Params = gin.Params{{Key: "id", Value: versionID}}
	if userID > 0 {
		c.Set("user", &model.UserAuth{User: model.User{ID: userID, Username: "tester", Role: role}})
	}
	s.handleConfigVersionReverify(c)
	return w
}

func reverifyBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatalf("响应体解析: %v（%s）", err, w.Body.String())
	}
	return m
}

func TestReverifyAPIRoleGate(t *testing.T) {
	s, _ := reverifyAPITestServer(t)
	// 未登录 401
	if w := driveReverify(s, "1", 0, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("未登录应 401: %d", w.Code)
	}
	// 角色不足 403（viewer 无运维权）
	if w := driveReverify(s, "1", 7, model.RoleViewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403: %d", w.Code)
	}
}

func TestReverifyAPIEngineUnavailable(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "reverify-api-nil.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db} // Deploy 未装配
	if w := driveReverify(s, "1", 7, model.RoleOperator); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("引擎未装配应 503: %d", w.Code)
	}
}

func TestReverifyAPIConflictAndNotFound(t *testing.T) {
	s, _ := reverifyAPITestServer(t)
	// 非 verifying 态（generated）→ 409 conflict
	w := driveReverify(s, "2", 7, model.RoleOperator)
	if w.Code != http.StatusConflict {
		t.Fatalf("generated 态应 409: %d", w.Code)
	}
	m := reverifyBody(t, w)
	if m["code"] != "conflict" {
		t.Fatalf("冲突码应 conflict: %v", m["code"])
	}
	// 假 id → 404
	if w := driveReverify(s, "999", 7, model.RoleOperator); w.Code != http.StatusNotFound {
		t.Fatalf("假 id 应 404: %d", w.Code)
	}
}

func TestReverifyAPIInFlightReturnsCurrentState(t *testing.T) {
	s, eng := reverifyAPITestServer(t)
	blk := &reverifyBlockingEvidence{entered: make(chan struct{}), release: make(chan struct{})}
	eng.SetEvidence(blk)
	done := make(chan error, 1)
	go func() {
		_, err := eng.ReverifyVersion(context.Background(), 1, repo.AuditActor{Name: "api-test"})
		done <- err
	}()
	select {
	case <-blk.entered:
	case <-time.After(10 * time.Second):
		t.Fatalf("首笔复验未进入证据查询")
	}
	// 重复触发 → 409 reverify_in_flight，details 携版本当前状态
	w := driveReverify(s, "1", 7, model.RoleOperator)
	if w.Code != http.StatusConflict {
		t.Fatalf("重复触发应 409: %d（%s）", w.Code, w.Body.String())
	}
	m := reverifyBody(t, w)
	if m["code"] != "reverify_in_flight" {
		t.Fatalf("冲突码应 reverify_in_flight: %v", m["code"])
	}
	det, _ := m["details"].(map[string]any)
	if det == nil || det["version_status"] != model.CVStatusVerifying {
		t.Fatalf("details 应携版本当前状态 verifying: %+v", det)
	}
	close(blk.release)
	if err := <-done; err != nil {
		t.Fatalf("首笔复验不应报错: %v", err)
	}
}

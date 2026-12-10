// events_creation_gate_test.go —— F-2 未验项闭合：建单期 422 类拒绝（execute 模式缺产物
// artifact_required 等）发生在订单行存在之前，无订单号可引用、非执行失败终态——不落 platform_events
// （ §1 口径的测试钉）。API 面全链：真实 handler 走完建单闸到 422，再读 /api/events 与订单表，
// 断言零事件、零订单行。库为临时库（migrations 真跑），零真实网络、零引擎执行（拒绝在 Enqueue 前）。
package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// driveOrderCreate 以给定角色驱动 POST /api/deploy-orders（建单期拒绝路径不触引擎）。
func driveOrderCreate(t *testing.T, s *Server, role, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/deploy-orders", strings.NewReader(body))
	c.Request.Header.Set("Content-Type", "application/json")
	c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	s.handleCreateOrder(c)
	return w
}

// TestCreationPhaseRejectionsLandNoPlatformEvent 建单期 422（install/upgrade 两味的 execute 缺产物、
// 以及先撞在制品闸之前的未纳管主机闸）→ 订单行不存在 → platform_events 恒零行。
func TestCreationPhaseRejectionsLandNoPlatformEvent(t *testing.T) {
	s := eventsTestServer(t)
	ts := time.Now().UTC().UnixMilli()
	if _, err := s.DB.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
	   VALUES(40,'-comp','-comp','seed','test','standard','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',?)`, ts); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	hostID, err := s.DB.CreateHostWithAudit(repo.HostWriteParams{Name: "-gate-host", MgmtIP: "127.0.0.1",
		SSHPort: 22, SSHUser: "root"}, repo.AuditActor{Name: "-gate-test"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	// 升级味前置：锁定版本（digest_pending=0、摘要非空）+ 既有实例（非 docker、版本与目标不同）。
	if _, err := s.DB.Exec(`INSERT INTO component_versions(id,component_id,version,image_digest,digest_pending,effect_mode,created_at)
	   VALUES(4001,40,'2.0.0','aa11bb22cc33dd44ee55ff6600112233445566778899aabbccddeeff00112233',0,'pending_verify',?)`, ts); err != nil {
		t.Fatalf("种版本: %v", err)
	}
	if _, err := s.DB.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,expected_version,
	   agent_managed,unit_name,container_name,status,created_at,updated_at)
	   VALUES(5001,40,?,'-comp','na','1.0.0',0,'mibui--comp.service','','deployed',?,?)`, hostID, ts, ts); err != nil {
		t.Fatalf("种实例: %v", err)
	}
	hostRef := strconv.FormatInt(hostID, 10)

	// ① install + execute 缺产物 → 建单期 422 artifact_required（订单行存在之前）。
	w1 := driveOrderCreate(t, s, model.RoleAdmin, `{"component_keys":["-comp"],"host_ids":[`+hostRef+`],"order_type":"install","exec_mode":"execute"}`)
	if w1.Code != http.StatusUnprocessableEntity {
		t.Fatalf("install 缺产物应 422，实得 %d body=%s", w1.Code, w1.Body.String())
	}
	if !strings.Contains(w1.Body.String(), "artifact_required") {
		t.Fatalf("应报 artifact_required: %s", w1.Body.String())
	}

	// ② upgrade + execute 缺产物（实例在场闸已过，制品闸拒）→ 422 artifact_required。
	w2 := driveOrderCreate(t, s, model.RoleAdmin, `{"component_keys":["-comp"],"host_ids":[`+hostRef+`],"order_type":"upgrade","exec_mode":"execute","versions":{"-comp":4001}}`)
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("upgrade 缺产物应 422，实得 %d body=%s", w2.Code, w2.Body.String())
	}
	if !strings.Contains(w2.Body.String(), "artifact_required") {
		t.Fatalf("应报 artifact_required: %s", w2.Body.String())
	}

	// ③ upgrade 引用未纳管主机 → 422 host_not_managed（先于制品闸；同为建单期拒绝族）。
	w3 := driveOrderCreate(t, s, model.RoleAdmin, `{"component_keys":["-comp"],"host_ids":[9999],"order_type":"upgrade","exec_mode":"execute","versions":{"-comp":4001}}`)
	if w3.Code != http.StatusUnprocessableEntity || !strings.Contains(w3.Body.String(), "host_not_managed") {
		t.Fatalf("未纳管主机应 422 host_not_managed，实得 %d body=%s", w3.Code, w3.Body.String())
	}

	// 建单期拒绝三类全过 → platform_events 恒零行（不冒充为部署订单失败事件）。
	w := driveEvents(t, s, model.RoleViewer, "/api/events")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/events 应 200，实得 %d", w.Code)
	}
	var r deployWiringEventsResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解码事件响应: %v（body=%s）", err, w.Body.String())
	}
	if r.Total != 0 || len(r.Data) != 0 || r.UnreadTotal != 0 {
		t.Fatalf("建单期 422 不落事件：实得 total=%d len=%d unread=%d", r.Total, len(r.Data), r.UnreadTotal)
	}
	// 订单表同样零行（拒绝发生在订单行存在之前）。
	_, orderTotal, err := s.DB.ListOrders("", 1, 50)
	if err != nil {
		t.Fatalf("读订单表: %v", err)
	}
	if orderTotal != 0 {
		t.Fatalf("建单期拒绝不应产生订单行，实得 %d", orderTotal)
	}
}

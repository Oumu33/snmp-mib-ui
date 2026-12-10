package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

// 部署封锁口径回归（2026-12-09 四席复判·老陆阻断项）：封锁名单只含
// topology/redfish-exporter 两件；install 建单含封锁组件直接 422 拒单，
// 不含封锁组件的建单不被本闸拦截（走后续校验、因缺主机等其他原因失败与本闸无关）。
func TestDeployBlockedReason(t *testing.T) {
	for _, k := range []string{"topology", "redfish-exporter"} {
		if DeployBlockedReason(k) == "" {
			t.Fatalf("%s 应在封锁名单内", k)
		}
	}
	for _, k := range []string{"snmp-exporter", "victoria-metrics", "nightingale", ""} {
		if DeployBlockedReason(k) != "" {
			t.Fatalf("%s 不应在封锁名单内", k)
		}
	}
}

func TestCreateOrderRejectsBlockedComponent(t *testing.T) {
	s, _ := seedChecksumTestServer(t)
	gin.SetMode(gin.TestMode)
	call := func(body string) int {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/deploy-orders", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleAdmin}})
		s.handleCreateOrder(c)
		return w.Code
	}
	if code := call(`{"order_type":"install","component_keys":["topology"],"host_ids":[1]}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("封锁组件 install 建单应 422，实得 %d", code)
	}
	if code := call(`{"order_type":"install","component_keys":["snmp-exporter","redfish-exporter"],"host_ids":[1]}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("混含封锁组件 install 建单应 422，实得 %d", code)
	}
}

// 封锁派生口径（2026-12-10 用户亲令改版）：登记（带摘要版本行）后建单闸
// 自动放行、呈现封锁仍在；再有 execute 部署单真成功记录后呈现封锁自动
// 摘除——全程无人工改名单动作。
func TestDeployBlockedDerivedUnblock(t *testing.T) {
	s, _ := seedChecksumTestServer(t)
	if _, err := s.DB.Exec(`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		VALUES(14,'topology','topology','seed','topology','standard','pending_verify','[]',?)`, int64(1735488000)); err != nil {
		t.Fatalf("种 topology 组件行: %v", err)
	}
	comp, err := s.DB.GetComponentByKey("topology")
	if err != nil || comp == nil {
		t.Fatalf("取 topology 组件: %v", err)
	}
	if got := s.deployGateReason("topology"); got == "" {
		t.Fatal("未登记时建单闸应封锁")
	}
	if got := s.deployBlockedReason("topology"); got == "" {
		t.Fatal("未登记时呈现应封锁")
	}
	if _, err := s.DB.Exec(`INSERT INTO component_versions(id,component_id,version,image_digest,digest_pending,effect_mode,verify_status,created_at)
		VALUES(777001,?,?,?,?,?,?,?)`, comp.ID, "source-20261031",
		"2c8dbbb9ea7bb5f769bbb509da62a060589dfd063a86f77911f2317a67501653", 0, "pending_verify", "pending_verify", int64(1735488000)); err != nil {
		t.Fatalf("种版本行: %v", err)
	}
	if got := s.deployGateReason("topology"); got != "" {
		t.Fatalf("登记后建单闸应自动放行，实得 %q", got)
	}
	if got := s.deployBlockedReason("topology"); got == "" {
		t.Fatal("登记后未真部署验证时呈现封锁应仍在")
	}
	// 钉定旧版本行 id 的成功单不算现行验证（版本行已删/旧登记部署不冒充）。
	if _, err := s.DB.Exec(`INSERT INTO deploy_orders(id,order_type,plan_hash,status,targets,steps,created_at)
		VALUES(9900,'install','derived-stale','succeeded','{"order_type":"install","exec_mode":"execute","resolved_keys":["topology"],"versions":{"topology":{"version_id":321,"version":"source-20261031","image_digest":"2c8dbbb9ea7bb5f769bbb509da62a060589dfd063a86f77911f2317a67501653"}}}','{}',?)`,
		int64(1735488000)); err != nil {
		t.Fatalf("种旧钉版成功单: %v", err)
	}
	if got := s.deployBlockedReason("topology"); got == "" {
		t.Fatal("钉定已删旧版本行的成功单不应摘除封锁")
	}
	if _, err := s.DB.Exec(`INSERT INTO deploy_orders(id,order_type,plan_hash,status,targets,steps,created_at)
		VALUES(9901,'install','derived-unblock','succeeded','{"order_type":"install","exec_mode":"execute","resolved_keys":["topology"],"versions":{"topology":{"version_id":777001,"version":"source-20261031","image_digest":"2c8dbbb9ea7bb5f769bbb509da62a060589dfd063a86f77911f2317a67501653"}}}','{}',?)`,
		int64(1735488000)); err != nil {
		t.Fatalf("种成功单: %v", err)
	}
	if got := s.deployBlockedReason("topology"); got != "" {
		t.Fatalf("登记＋真部署成功后封锁应自动摘除，实得 %q", got)
	}
}

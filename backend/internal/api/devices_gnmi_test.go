// devices_gnmi_test.go —— ZV392 缺口1a API 面：PUT /api/devices/:id/gnmi 直驱单测
// （写入读回/半清拦截/整档案清除/非法值 422；夹具与直驱口径同 devices_attribution_api_test.go）。
package api

import (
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
)

func gnmiApiServer(t *testing.T) (*Server, int64) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "dev-gnmi-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	s := &Server{DB: db}
	const ts = "1700000000000"
	for _, c := range []string{
		`INSERT INTO devices(id,name,mgmt_ip,collect_tier,data_mode,onboarding_status,status,created_at,updated_at)
		   VALUES(1,'gnmi-dev','192.0.2.77','access','pull','incomplete','unknown',` + ts + `,` + ts + `)`,
	} {
		if _, err := s.DB.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return s, 1
}

// driveGnmi PUT /api/devices/:id/gnmi 直驱（id=1；operator 注入）。
func driveGnmi(t *testing.T, s *Server, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest("PUT", "/api/devices/1/gnmi", strings.NewReader(body))
	c.Request = req
	c.Params = gin.Params{{Key: "id", Value: "1"}}
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleOperator}})
	s.handleDeviceGnmiSet(c)
	return w
}

func TestDeviceGnmiSetAndClear(t *testing.T) {
	s, devID := gnmiApiServer(t)
	w := driveGnmi(t, s, `{"address":"192.0.2.9:9339","encoding":"json_ietf",
		"subscriptions":[{"name":"interfaces","path":"/interfaces/interface/state/counters","subscription_mode":"sample","sample_interval_sec":60}]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("写入应 200: %d %s", w.Code, w.Body.String())
	}
	dev, _ := s.DB.GetDeviceFull(devID)
	if dev.GnmiAddress == nil || *dev.GnmiAddress != "192.0.2.9:9339" || dev.GnmiEncoding == nil || *dev.GnmiEncoding != "json_ietf" {
		t.Fatalf("档案未落: %+v %+v", dev.GnmiAddress, dev.GnmiEncoding)
	}
	var subs []repo.DeviceGnmiSubscription
	if err := json.Unmarshal(dev.GnmiSubscriptions, &subs); err != nil || len(subs) != 1 {
		t.Fatalf("订阅集未落或不可解析: %s (%v)", dev.GnmiSubscriptions, err)
	}
	// 半清拦（address 空＋订阅集非空）
	w2 := driveGnmi(t, s, `{"address":"","subscriptions":[{"name":"a","path":"/a","subscription_mode":"on_change"}]}`)
	if w2.Code != http.StatusUnprocessableEntity {
		t.Fatalf("半清应 422: %d", w2.Code)
	}
	// 整档案清除
	w3 := driveGnmi(t, s, `{"address":""}`)
	if w3.Code != http.StatusOK {
		t.Fatalf("整档案清除应 200: %d %s", w3.Code, w3.Body.String())
	}
	d3, _ := s.DB.GetDeviceFull(devID)
	if d3.GnmiAddress != nil || string(d3.GnmiSubscriptions) != "null" {
		t.Fatalf("清除后应全空: %+v", d3.GnmiAddress)
	}
}

func TestDeviceGnmiInvalidValue422(t *testing.T) {
	s, _ := gnmiApiServer(t)
	for _, body := range []string{
		`{"address":"192.0.2.9:9339","subscriptions":[]}`, // 订阅集空
		`{"address":"192.0.2.9:9339","encoding":"xml","subscriptions":[{"name":"a","path":"/a","subscription_mode":"sample","sample_interval_sec":10}]}`, // 编码出域
		`{"address":"192.0.2.9:9339","subscriptions":[{"name":"a","path":"nopath","subscription_mode":"sample","sample_interval_sec":10}]}`,              // path 无斜杠
	} {
		w := driveGnmi(t, s, body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("非法值应 422: %d %s", w.Code, w.Body.String())
		}
	}
}

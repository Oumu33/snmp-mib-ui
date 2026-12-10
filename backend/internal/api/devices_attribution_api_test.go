// devices_attribution_api_test.go —— 设备建档归属字段 API 级单测（修复记录 #3，fulltest-mib）。
// 缺口 9 移交项 API 面：直驱 handler（不经路由中间件，同 agent_test.go 口径）——
// 建档 201 响应三归属字段非空、GET 读回非空（建档后读回复现验证）、
// 非法引用（不存在主机/不存在实例/非采集类实例）→ 422 invalid_device 且不落库。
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

// deviceAttrTestServer 带夹具测试服：host 7＋采集类组件 40/实例 50＋非采集类组件 41/实例 51。
func deviceAttrTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "dev-attr-api.db"))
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
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,status,agent_expected,created_at,updated_at)
		   VALUES(7,'attr-host','192.0.2.10',22,'unknown',0,` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at)
		   VALUES(40,'attr-snmp','attr-snmp','seed','snmp','core','restart',` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,created_at)
		   VALUES(41,'attr-storage','attr-storage','seed','storage','core','restart',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at)
		   VALUES(50,40,7,'attr-snmp-inst','running',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at)
		   VALUES(51,41,7,'attr-storage-inst','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := s.DB.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return s
}

// driveDeviceAttr 直驱 handler（方法/路径/体 → 回录；operator 身份经 c.Set 注入，同 driveAgent 口径）。
func driveDeviceAttr(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	c.Request = req
	c.Params = gin.Params{{Key: "id", Value: "1"}} // GET /api/devices/:id 直驱：路径参数手工注入
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: model.RoleOperator}})
	switch {
	case method == "POST" && path == "/api/devices":
		s.handleCreateDevice(c)
	case method == "GET" && path == "/api/devices/1":
		s.handleGetDevice(c)
	default:
		t.Fatalf("未接线路径 %s %s", method, path)
	}
	return w
}

// devAttrResp / devAttrErr 响应出参窄化结构（deviceOut 三归属字段 + errBody 扁平四键）。
type devAttrResp struct {
	Data struct {
		HostID              *int64 `json:"host_id"`
		CollectorInstanceID *int64 `json:"collector_instance_id"`
		CollectIntervalSec  *int   `json:"collect_interval_sec"`
	} `json:"data"`
}
type devAttrErr struct {
	Code    string `json:"code"` // errBody 扁平形：code/message/details 三键
	Message string `json:"message"`
}

// TestDeviceCreateAttributionAPI 建档归属 API 面（缺口 9 回归锁）：
// ①有效归属建档 201 且响应三字段非空 ②GET 读回非空（建档后读回复现验证）
// ③非法引用三形态 422 invalid_device ④全拒后设备计数不变（禁 201 静默落库复发）。
func TestDeviceCreateAttributionAPI(t *testing.T) {
	s := deviceAttrTestServer(t)

	// ① 有效归属建档 → 201 + 响应三归属字段非空
	w := driveDeviceAttr(t, s, "POST", "/api/devices",
		`{"name":"d-api-attr","mgmt_ip":"192.0.2.80","host_id":7,"collector_instance_id":50,"collect_interval_sec":300}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("有效归属建档应 201, got %d body=%s", w.Code, w.Body.String())
	}
	var ok devAttrResp
	if err := json.Unmarshal(w.Body.Bytes(), &ok); err != nil {
		t.Fatalf("201 响应解析: %v", err)
	}
	if ok.Data.HostID == nil || *ok.Data.HostID != 7 ||
		ok.Data.CollectorInstanceID == nil || *ok.Data.CollectorInstanceID != 50 ||
		ok.Data.CollectIntervalSec == nil || *ok.Data.CollectIntervalSec != 300 {
		t.Fatalf("201 响应三归属字段应非空且等于入参: %+v", ok.Data)
	}

	// ② GET 读回 → 200 + 三字段非空（建档后读回复现验证）
	wg := driveDeviceAttr(t, s, "GET", "/api/devices/1", "")
	if wg.Code != http.StatusOK {
		t.Fatalf("GET 读回应 200, got %d body=%s", wg.Code, wg.Body.String())
	}
	var got devAttrResp
	if err := json.Unmarshal(wg.Body.Bytes(), &got); err != nil {
		t.Fatalf("GET 响应解析: %v", err)
	}
	if got.Data.HostID == nil || *got.Data.HostID != 7 ||
		got.Data.CollectorInstanceID == nil || *got.Data.CollectorInstanceID != 50 ||
		got.Data.CollectIntervalSec == nil || *got.Data.CollectIntervalSec != 300 {
		t.Fatalf("GET 读回三归属字段应非空且等于建档入参: %+v", got.Data)
	}

	// ③ 非法引用三形态 → 422 invalid_device
	for _, tc := range []struct {
		name string
		body string
	}{
		{"不存在主机", `{"name":"d-badhost","mgmt_ip":"192.0.2.81","host_id":99999}`},
		{"不存在实例", `{"name":"d-badinst","mgmt_ip":"192.0.2.82","collector_instance_id":99999}`},
		{"非采集类实例", `{"name":"d-noncollect","mgmt_ip":"192.0.2.83","collector_instance_id":51}`},
	} {
		w422 := driveDeviceAttr(t, s, "POST", "/api/devices", tc.body)
		if w422.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s 建档应 422, got %d body=%s", tc.name, w422.Code, w422.Body.String())
		}
		var e devAttrErr
		if err := json.Unmarshal(w422.Body.Bytes(), &e); err != nil {
			t.Fatalf("%s 422 响应解析: %v", tc.name, err)
		}
		if e.Code != "invalid_device" {
			t.Fatalf("%s 422 报因应 invalid_device, got %q", tc.name, e.Code)
		}
	}

	// ④ 全拒后设备计数不变（禁「非法引用 201 静默落库」复发）
	var n int64
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM devices`).Scan(&n); err != nil {
		t.Fatalf("设备计数: %v", err)
	}
	if n != 1 {
		t.Fatalf("全拒后设备数应保持 1（仅首个有效建档）, got %d", n)
	}
}

// F-D2 口径收尾：设备列表/详情出参须含 last_seen_at（最近一次探活 ok 时刻，
// 与 status 回填同源）；从未探活 ok 时为 null，与探活失败严格区分。
func TestDeviceLastSeenAtAPI(t *testing.T) {
	s := deviceAttrTestServer(t)
	w := driveDeviceAttr(t, s, "POST", "/api/devices",
		`{"name":"d-lastseen","mgmt_ip":"192.0.2.84","host_id":7,"collector_instance_id":50,"collect_interval_sec":300}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("建档应 201, got %d body=%s", w.Code, w.Body.String())
	}
	// 建档初态：last_seen_at 应为 null（从未探活 ok）。
	var init struct {
		Data struct {
			LastSeenAt *int64 `json:"last_seen_at"`
		} `json:"data"`
	}
	wg := driveDeviceAttr(t, s, "GET", "/api/devices/1", "")
	if wg.Code != http.StatusOK {
		t.Fatalf("GET 读回应 200, got %d body=%s", wg.Code, wg.Body.String())
	}
	if err := json.Unmarshal(wg.Body.Bytes(), &init); err != nil {
		t.Fatalf("GET 响应解析: %v", err)
	}
	if init.Data.LastSeenAt != nil {
		t.Fatalf("建档初态 last_seen_at 应为 null，实得 %d", *init.Data.LastSeenAt)
	}
	// 模拟一次探活 ok 回填（与 devprobe 同源写面）：写库后读回应等于该值。
	const seen = 1796661000000
	if _, err := s.DB.Exec(`UPDATE devices SET last_seen_at=? WHERE id=1`, seen); err != nil {
		t.Fatalf("写 last_seen_at: %v", err)
	}
	wg2 := driveDeviceAttr(t, s, "GET", "/api/devices/1", "")
	if wg2.Code != http.StatusOK {
		t.Fatalf("GET 读回应 200, got %d body=%s", wg2.Code, wg2.Body.String())
	}
	var got struct {
		Data struct {
			LastSeenAt *int64 `json:"last_seen_at"`
		} `json:"data"`
	}
	if err := json.Unmarshal(wg2.Body.Bytes(), &got); err != nil {
		t.Fatalf("GET 响应解析: %v", err)
	}
	if got.Data.LastSeenAt == nil || *got.Data.LastSeenAt != seen {
		t.Fatalf("GET 读回 last_seen_at 应为 %d，实得 %+v", seen, got.Data.LastSeenAt)
	}
}

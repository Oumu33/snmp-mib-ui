// quality_test.go —— 采集质量查询 L1 单测（返工书 6，task-fix-placeholders）。
// 覆盖：消费最近一轮四源合成投影——静默设备（源四 down）/静默实例（有部署+源三 down）/
// 数据新鲜度列表逐行/缺失 series（Detail.selector 零样本）/设备名册补齐/
// 无合成记录 available=false 禁编清单。直接驱动 handler，零真实网络。
package api

import (
	"encoding/json"
	"fmt"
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

func qualityTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "platform.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	return &Server{DB: db}
}

func callQualityAPI(t *testing.T, s *Server, role string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/quality/silent-devices", nil)
	if role != "" {
		c.Set("user", &model.UserAuth{User: model.User{Username: "tester", Role: role, ID: 1}})
	}
	s.handleQualitySilentDevices(c)
	return w
}

// obsRow 造一条最近合成观测（sources/basis JSON 按引擎落库形态）。
func obsRow(nodeID, state string, sources, basis string) repo.HealthObsWrite {
	return repo.HealthObsWrite{NodeKind: "graph_node", NodeID: nodeID, State: state,
		Sources: sources, Basis: basis, ComputedAt: 1793490000000}
}

func TestQualitySilentDevicesProjection(t *testing.T) {
	s := qualityTestServer(t)
	const computed = 1793490000000
	basis := fmt.Sprintf(`{"worst_source":"freshness","summary":"x","vm_reachable":true,"grey_all":false,"thresholds":{"down_cycles":3,"warn_cycles":2},"computed_at":%d}`, computed)
	// 设备 7：新鲜度 down（数据断，零样本取证）→ 静默；数据面无样本 → 缺失 series。
	freshDown := `{"deploy_record":{"state":"unknown","applicable":false,"note":"n/a"},
	  "probe_ext":{"state":"unknown","applicable":false,"note":"n/a"},
	  "data_plane":{"state":"unknown","applicable":true,"at":null,"note":"数据面：窗口 30m0s 内无 up 样本（抓取面在库但无证据——缺失源，禁判红禁涂绿）","detail":{"selector":"up{device_id=\"7\"}","samples":0}},
	  "freshness":{"state":"down","applicable":true,"at":null,"note":"设备新鲜度：数据断——窗口 30m0s 内无 ifHCInOctets 样本（周期=60s）","detail":{"selector":"timestamp(ifHCInOctets{device_id=\"7\"})","samples":0}}}`
	// 设备 8：新鲜度 ok（1 周期内）→ 只进新鲜度列表，不进静默。
	freshOK := `{"freshness":{"state":"ok","applicable":true,"at":1793489990000,"note":"设备新鲜度：样本龄 10s ≤ 1 周期（60s）","detail":null}}`
	// 实例 12：有部署（running）+ 数据面 down（up=0 连续 3 周期）→ 静默实例。
	instDown := `{"deploy_record":{"state":"ok","applicable":true,"at":1793489980000,"note":"部署记录：running"},
	  "probe_ext":{"state":"ok","applicable":true,"at":1793489990000,"note":"探活通"},
	  "data_plane":{"state":"down","applicable":true,"at":1793489990000,"note":"数据面：up=0 连续 3 周期（≥3 判红；周期=300s）","detail":{"selector":"up{job=\"snmp-exporter-h1\"}","samples":12,"trailing_zero_cycles":3}}}`
	// 实例 13：有部署但无抓取面（数据面不适用）→ 不进静默（有部署无数据证据≠静默，禁编）。
	instNoDP := `{"deploy_record":{"state":"ok","applicable":true,"at":1793489980000,"note":"部署记录：running"},
	  "data_plane":{"state":"unknown","applicable":false,"note":"数据面：平台无该组件的抓取 job 登记——不适用"}}`
	rows := []repo.HealthObsWrite{
		obsRow("device:7", "down", freshDown, basis),
		obsRow("device:8", "ok", freshOK, basis),
		obsRow("component_instance:12", "down", instDown, basis),
		obsRow("component_instance:13", "ok", instNoDP, basis),
	}
	if err := s.DB.WriteHealthObservations(rows); err != nil {
		t.Fatalf("观测造数: %v", err)
	}
	// 设备名册（补齐路径）：设备 7 有档案（周期 60s）、设备 8 缺档案（悬空如实）。
	if _, err := s.DB.Exec(`INSERT INTO devices(id,name,mgmt_ip,collect_interval_sec,created_at,updated_at)
	    VALUES(7,'core-sw-01','192.0.2.10',60,1793480000000,1793480000000)`); err != nil {
		t.Fatalf("设备造数: %v", err)
	}

	w := callQualityAPI(t, s, model.RoleViewer)
	if w.Code != http.StatusOK {
		t.Fatalf("查询: HTTP %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		Data struct {
			Available     bool   `json:"available"`
			ComputedAt    *int64 `json:"computed_at"`
			VMReachable   *bool  `json:"vm_reachable"`
			SilentDevices []struct {
				DeviceID     int64  `json:"device_id"`
				DeviceName   string `json:"device_name"`
				CollectCycle *int64 `json:"collect_cycle_sec"`
				State        string `json:"state"`
			} `json:"silent_devices"`
			SilentInstances []struct {
				InstanceID int64  `json:"instance_id"`
				State      string `json:"state"`
				Evidence   string `json:"evidence"`
			} `json:"silent_instances"`
			Freshness []struct {
				DeviceID int64  `json:"device_id"`
				State    string `json:"state"`
			} `json:"freshness"`
			MissingSeries []struct {
				NodeRef  string `json:"node_ref"`
				Selector string `json:"selector"`
			} `json:"missing_series"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("出参解析: %v: %s", err, w.Body.String())
	}
	d := resp.Data
	if !d.Available || d.VMReachable == nil || !*d.VMReachable {
		t.Fatalf("available/vm_reachable 漂移: %+v", d)
	}
	if len(d.SilentDevices) != 1 || d.SilentDevices[0].DeviceID != 7 {
		t.Fatalf("静默设备应恰为设备 7: %+v", d.SilentDevices)
	}
	if d.SilentDevices[0].DeviceName != "core-sw-01" || d.SilentDevices[0].CollectCycle == nil || *d.SilentDevices[0].CollectCycle != 60 {
		t.Fatalf("设备名册补齐漂移: %+v", d.SilentDevices[0])
	}
	if len(d.SilentInstances) != 1 || d.SilentInstances[0].InstanceID != 12 {
		t.Fatalf("静默实例应恰为实例 12: %+v", d.SilentInstances)
	}
	if !strings.Contains(d.SilentInstances[0].Evidence, "up=0 连续 3 周期") {
		t.Fatalf("静默实例证据缺失: %+v", d.SilentInstances[0])
	}
	if len(d.Freshness) != 2 { // 设备 7 down + 设备 8 ok（档案缺失设备 8 也如实入列）
		t.Fatalf("新鲜度列表应 2 行: %+v", d.Freshness)
	}
	if len(d.MissingSeries) != 2 { // 设备 7 数据面 + 新鲜度两条零样本取证
		t.Fatalf("缺失 series 应 2 条: %+v", d.MissingSeries)
	}
	for _, m := range d.MissingSeries {
		if m.NodeRef != "device:7" || !strings.Contains(m.Selector, "device_id=\\\"7\\\"") && !strings.Contains(m.Selector, "device_id=\"7\"") {
			t.Fatalf("缺失 series 归属/选择器漂移: %+v", m)
		}
	}
}

func TestQualityNoObservationsHonestEmpty(t *testing.T) {
	s := qualityTestServer(t)
	w := callQualityAPI(t, s, model.RoleViewer)
	if w.Code != http.StatusOK {
		t.Fatalf("查询: HTTP %d", w.Code)
	}
	var resp struct {
		Data struct {
			Available         bool   `json:"available"`
			UnavailableReason string `json:"unavailable_reason"`
			SilentDevices     []any  `json:"silent_devices"`
			Freshness         []any  `json:"freshness"`
			MissingSeries     []any  `json:"missing_series"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("出参解析: %v", err)
	}
	if resp.Data.Available {
		t.Fatal("无合成记录时 available 必须为 false（禁拿空清单冒充无静默）")
	}
	if !strings.Contains(resp.Data.UnavailableReason, "请先运行一次健康检查") {
		t.Fatalf("引导语缺失: %q", resp.Data.UnavailableReason)
	}
	if len(resp.Data.SilentDevices) != 0 || len(resp.Data.Freshness) != 0 || len(resp.Data.MissingSeries) != 0 {
		t.Fatalf("无记录时应全空集: %+v", resp.Data)
	}
}

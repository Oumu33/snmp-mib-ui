package api

// hosts_batch_retire_test.go ——  批量退役端点：全成功/部分失败逐项报/
// 超限 422/空集 422/重复 id 去重/角色闸（viewer 403）/在库实例警告透传。
// 直驱 handler（沿 hosts_docker_test 惯例）。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func batchRetireTestServer(t *testing.T) *Server {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := repo.Open(filepath.Join(t.TempDir(), "batch-retire-api.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	const ts = "1700000000000"
	for _, q := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,agent_expected,docker_state,created_at,updated_at)
		   VALUES(7,'h7','192.0.2.7',22,'root',NULL,'unknown',0,'unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,agent_expected,docker_state,created_at,updated_at)
		   VALUES(8,'h8','192.0.2.8',22,'root',NULL,'unknown',0,'unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,credential_id,status,agent_expected,docker_state,created_at,updated_at)
		   VALUES(9,'h9','192.0.2.9',22,'root',NULL,'unknown',0,'unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(1,'vmagent','vmagent','platform','metrics',1,'push','[]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(1,1,9,'mibui-1','pull','', 'running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("夹具: %v\n%s", err, q)
		}
	}
	return &Server{DB: db}
}

func driveBatchRetire(t *testing.T, s *Server, body string, role string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/hosts/batch-retire", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	c.Set("user", &model.UserAuth{User: model.User{ID: 1, Username: "tester", Role: role}})
	s.handleBatchRetireHosts(c)
	return w
}

type batchRetireResp struct {
	Data struct {
		Results []batchRetireItem `json:"results"`
		OKCount int               `json:"ok_count"`
		Total   int               `json:"total"`
	} `json:"data"`
	Error *struct {
		Code string `json:"code"`
	} `json:"error"`
}

func TestBatchRetireAllOKWithWarning(t *testing.T) {
	s := batchRetireTestServer(t)
	w := driveBatchRetire(t, s, `{"ids":[7,9]}`, model.RoleAdmin)
	if w.Code != http.StatusOK {
		t.Fatalf("状态码=%d body=%s", w.Code, w.Body.String())
	}
	var r batchRetireResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if r.Data.OKCount != 2 || r.Data.Total != 2 || len(r.Data.Results) != 2 {
		t.Fatalf("汇总不符: %+v", r.Data)
	}
	for _, it := range r.Data.Results {
		if !it.OK {
			t.Fatalf("id=%d 应成功: %+v", it.ID, it)
		}
		if it.ID == 9 && (it.Instances != 1 || it.Warning == "") {
			t.Fatalf("h9 应带在库实例警告: %+v", it)
		}
	}
	// 软删落库：两台 deleted_at 非空
	for _, id := range []int64{7, 9} {
		h, err := s.DB.GetHost(id)
		if err != nil || h != nil {
			t.Fatalf("退役后 GetHost(%d) 应查不到（软删）: h=%v err=%v", id, h, err)
		}
	}
}

func TestBatchRetirePartialFailure(t *testing.T) {
	s := batchRetireTestServer(t)
	w := driveBatchRetire(t, s, `{"ids":[7,99999,8]}`, model.RoleOperator)
	if w.Code != http.StatusOK {
		t.Fatalf("状态码=%d body=%s", w.Code, w.Body.String())
	}
	var r batchRetireResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if r.Data.OKCount != 2 || len(r.Data.Results) != 3 {
		t.Fatalf("部分成功汇总不符: %+v", r.Data)
	}
	byID := map[int64]batchRetireItem{}
	for _, it := range r.Data.Results {
		byID[it.ID] = it
	}
	if byID[99999].OK || byID[99999].Error == "" {
		t.Fatalf("不存在主机应逐项失败带原因: %+v", byID[99999])
	}
	if !byID[7].OK || !byID[8].OK {
		t.Fatalf("其余两台不应被一台失败连坐: %+v", byID)
	}
}

func TestBatchRetireGuards(t *testing.T) {
	s := batchRetireTestServer(t)
	// 空集 422
	if w := driveBatchRetire(t, s, `{"ids":[]}`, model.RoleAdmin); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("空集应 422，实得 %d", w.Code)
	}
	// 超限 422 batch_too_large（101 个不同 id）
	ids := make([]string, 0, 101)
	for i := 0; i < 101; i++ {
		ids = append(ids, strconv.Itoa(1000+i))
	}
	w := driveBatchRetire(t, s, `{"ids":[`+strings.Join(ids, ",")+`]}`, model.RoleAdmin)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "batch_too_large") {
		t.Fatalf("超限应 422 batch_too_large，实得 %d %s", w.Code, w.Body.String())
	}
	// viewer 403
	if w := driveBatchRetire(t, s, `{"ids":[7]}`, model.RoleViewer); w.Code != http.StatusForbidden {
		t.Fatalf("viewer 应 403，实得 %d", w.Code)
	}
}

func TestBatchRetireDedup(t *testing.T) {
	s := batchRetireTestServer(t)
	w := driveBatchRetire(t, s, `{"ids":[7,7,7]}`, model.RoleAdmin)
	if w.Code != http.StatusOK {
		t.Fatalf("状态码=%d body=%s", w.Code, w.Body.String())
	}
	var r batchRetireResp
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil {
		t.Fatalf("解析: %v", err)
	}
	if r.Data.Total != 1 || len(r.Data.Results) != 1 || !r.Data.Results[0].OK {
		t.Fatalf("重复 id 应去重为一项且成功: %+v", r.Data)
	}
}

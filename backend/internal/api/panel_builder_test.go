package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/service/panelgen"
)

// 组装口径：计数器 → rate；普通指标 → 原样带 job 选择器；SNMP 走 panelgen。
func TestAssemblePanelDef(t *testing.T) {
	pd, err := assemblePanelDef(assembleItem{Source: "component", Job: "vmagent", Metric: "vmagent_remotewrite_requests_total"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pd.PromQL, "rate(vmagent_remotewrite_requests_total{job=\"vmagent\"}[") {
		t.Fatalf("计数器应拼 rate：%s", pd.PromQL)
	}
	pd, err = assemblePanelDef(assembleItem{Source: "component", Job: "vmagent", Metric: "up"})
	if err != nil {
		t.Fatal(err)
	}
	if pd.PromQL != `up{job="vmagent"}` {
		t.Fatalf("普通指标 PromQL 不符：%s", pd.PromQL)
	}
	var sym string
	for _, m := range panelgen.Mappings {
		if m.Verified && !m.Hidden {
			sym = m.Symbol
			break
		}
	}
	if sym == "" {
		t.Skip("映射表无已验真项")
	}
	pd, err = assemblePanelDef(assembleItem{Source: "snmp", DeviceID: 7, Symbol: sym})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pd.PromQL, `device_id="7"`) || pd.OID == "" {
		t.Fatalf("SNMP 面板不符：%+v", pd)
	}
	if _, err = assemblePanelDef(assembleItem{Source: "component", Job: "", Metric: "up"}); err == nil {
		t.Fatal("缺 job 应报错")
	}
}

// 构建 CRUD + 预览对不可达数据源逐面板如实报错（不假装有数据）。
func TestPanelBuildCRUDAndPreviewUnreachable(t *testing.T) {
	s := dsTestServer(t)
	rec := callDS(t, s.handleDatasourceCreate, http.MethodPost, "/api/datasources",
		`{"name":"ext-vm","kind":"victoriametrics","base_url":"http://127.0.0.1:1","note":""}`, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("建数据源应 201，得 %d：%s", rec.Code, rec.Body.String())
	}
	var dsResp struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &dsResp)
	dsID := strconv.FormatInt(dsResp.Data.ID, 10)

	create := `{"name":"构建一","datasource_id":` + dsID + `,"panels":[{"title":"up","source":"component","promql":"up{job=\"vmagent\"}","metric":"up","job":"vmagent"}]}`
	rec = callDS(t, s.handleCreatePanelBuild, http.MethodPost, "/api/panel-builds", create, nil)
	if rec.Code != http.StatusCreated {
		t.Fatalf("建构建应 201，得 %d：%s", rec.Code, rec.Body.String())
	}
	var bResp struct {
		Data struct {
			ID  int64  `json:"id"`
			UID string `json:"uid"`
		} `json:"data"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &bResp)
	if bResp.Data.UID != "mibui-build-"+strconv.FormatInt(bResp.Data.ID, 10) {
		t.Fatalf("uid 应为稳定 mibui-build-<id>，得 %s", bResp.Data.UID)
	}
	rec = callDS(t, s.handleCreatePanelBuild, http.MethodPost, "/api/panel-builds", create, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("重名应 409，得 %d", rec.Code)
	}
	preview := `{"datasource_id":` + dsID + `,"panels":[{"title":"up","promql":"up"}],"range_minutes":30}`
	rec = callDS(t, s.handlePanelBuilderPreview, http.MethodPost, "/api/panel-builder/preview", preview, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("预览应 200（逐面板报错），得 %d：%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"status":"error"`) {
		t.Fatalf("不可达数据源预览应逐面板 status=error，得：%s", rec.Body.String())
	}
	// 更新与删除走通。
	upd := `{"name":"构建一改","datasource_id":` + dsID + `,"panels":[{"title":"up2","source":"component","promql":"up","metric":"up","job":"vmagent"}]}`
	rec = callDS(t, s.handleUpdatePanelBuild, http.MethodPut, "/api/panel-builds/1", upd,
		gin.Params{{Key: "id", Value: strconv.FormatInt(bResp.Data.ID, 10)}})
	if rec.Code != http.StatusOK {
		t.Fatalf("更新应 200，得 %d：%s", rec.Code, rec.Body.String())
	}
	rec = callDS(t, s.handleDeletePanelBuild, http.MethodDelete, "/api/panel-builds/1", "",
		gin.Params{{Key: "id", Value: strconv.FormatInt(bResp.Data.ID, 10)}})
	if rec.Code != http.StatusOK {
		t.Fatalf("删除应 200，得 %d", rec.Code)
	}
}

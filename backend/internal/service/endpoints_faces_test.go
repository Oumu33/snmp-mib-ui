// endpoints_test.go —— 端点指向在边 series 取数面与图关系面的覆盖生效单测（endpoints 线）。
// 钉死三件事：vmBase 覆盖生效（Series 出参 VMEndpoint 与真实查询落点一致）、
// NodeDetail/EdgeDetail 端点呈现三态（derived/覆盖）、覆盖查询与派生查询同 VM 实查位。
// VM 为 httptest 假件（记录收到的查询地址）；零真实网络。
package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/repo"
)

const epFacesTS = "1700000000000"

func epFacesDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "ep-faces.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	for _, c := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',` + epFacesTS + `,` + epFacesTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(40,'vmagent','vmagent','seed','collect','standard','restart','[{"port":8429,"protocol":"http","exposure":"t"}]',` + epFacesTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(41,'snmp-exporter','snmp-exporter','seed','collect','standard','restart','[{"port":9116,"protocol":"http","exposure":"t"}]',` + epFacesTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(42,'victoria-metrics','victoria-metrics','seed','storage','core','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',` + epFacesTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(50,40,7,'mibui-vmagent','na','mibui-vmagent.service','running',` + epFacesTS + `,` + epFacesTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(51,41,7,'mibui-snmp-exporter','pull','mibui-snmp-exporter.service','running',` + epFacesTS + `,` + epFacesTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(52,42,7,'mibui-victoria-metrics','na','mibui-victoria-metrics.service','running',` + epFacesTS + `,` + epFacesTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(60,'component_instance','component_instance:50','vmagent','collect',7,` + epFacesTS + `,` + epFacesTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(61,'component_instance','component_instance:51','snmp-exporter','collect',7,` + epFacesTS + `,` + epFacesTS + `)`,
		`INSERT INTO graph_nodes(id,kind,ref_id,label,layer,host_id,created_at,updated_at)
		   VALUES(62,'component_instance','component_instance:52','victoria-metrics','storage',7,` + epFacesTS + `,` + epFacesTS + `)`,
		`INSERT INTO graph_edges(id,src_node_id,dst_node_id,origin,relation,state,created_at,updated_at)
		   VALUES(70,60,61,'discovery','scrape','confirmed',` + epFacesTS + `,` + epFacesTS + `)`,
	} {
		if _, err := db.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return db
}

// fakeVM 假件：空应答 VM（query_range success+空 result），记录被查询的 Host。
func fakeVM(t *testing.T, hitHost *atomic.Value) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hitHost != nil {
			hitHost.Store(r.Host)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEdgeSeriesVMBaseOverride(t *testing.T) {
	db := epFacesDB(t)
	var hit atomic.Value
	_ = fakeVM(t, &hit) // 占位保证 httptest 清理；真实断言经注入 VMBase=false 路径

	// 派生口径：vmBase=mgmt_ip:8428——但派生地址不可达会 502，这里用覆盖值指向假件验证取数落点。
	// 先把覆盖值指向假件（端点格式合法且可达性由 Set 直查 repo 免预检——预检归 api 层）。
	srv := fakeVM(t, &hit)
	host, port, err := splitHostPort(srv.URL)
	if err != nil {
		t.Fatalf("解析假件地址: %v", err)
	}
	overrideAddr := host + ":" + port
	if _, _, err := db.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: 7, ComponentKey: "victoria-metrics", Endpoint: overrideAddr, Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	svc := &EdgeSeriesService{DB: db, Now: func() time.Time { return time.Unix(1700000600, 0) }}
	out, err := svc.Series(context.Background(), 70, SeriesWindow{From: 1700000000, To: 1700000600, Step: 60})
	if err != nil {
		t.Fatalf("Series: %v", err)
	}
	if out.VMEndpoint != "http://"+overrideAddr {
		t.Fatalf("VMEndpoint 应落覆盖值: %q", out.VMEndpoint)
	}
	if got := hit.Load(); got == nil || !strings.Contains(got.(string), port) {
		t.Fatalf("真实查询应打到覆盖地址: %v", got)
	}
}

func TestGraphEndpointPresentation(t *testing.T) {
	db := epFacesDB(t)
	g := &GraphService{DB: db}

	// NodeDetail（component_instance 51）：派生三态
	d, err := g.NodeDetail(61)
	if err != nil {
		t.Fatal(err)
	}
	ep, ok := d["endpoint"].(map[string]any)
	if !ok || ep["endpoint"] != "192.0.2.120:9116" || ep["source"] != "derived" {
		t.Fatalf("节点下钻应含派生端点: %+v", d["endpoint"])
	}

	// 部署级覆盖 → 节点下钻转覆盖
	if _, _, err := db.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: 7, InstanceID: int64p(51), ComponentKey: "snmp-exporter", Endpoint: "192.0.2.143:19116",
		Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	d, err = g.NodeDetail(61)
	if err != nil {
		t.Fatal(err)
	}
	ep, ok = d["endpoint"].(map[string]any)
	if !ok || ep["endpoint"] != "192.0.2.143:19116" || ep["source"] != "overridden_deploy" {
		t.Fatalf("节点下钻应显覆盖: %+v", d["endpoint"])
	}

	// EdgeDetail 两端端点：src=vmagent（派生 192.0.2.120:8429）、dst=snmp-exporter（覆盖）
	ed, err := g.EdgeDetail(70)
	if err != nil {
		t.Fatal(err)
	}
	srcEp, ok := ed["src_endpoint"].(map[string]any)
	dstEp, ok2 := ed["dst_endpoint"].(map[string]any)
	if !ok || srcEp["endpoint"] != "192.0.2.120:8429" || !ok2 || dstEp["endpoint"] != "192.0.2.143:19116" {
		t.Fatalf("边详情两端端点应同源解析: src=%+v dst=%+v", ed["src_endpoint"], ed["dst_endpoint"])
	}
}

// ---- 小工具 ----

// splitHostPort 从 httptest URL（http://127.0.0.1:port）拆 host:port。
func splitHostPort(rawURL string) (string, string, error) {
	u := strings.TrimPrefix(rawURL, "http://")
	i := strings.LastIndexByte(u, ':')
	if i < 0 {
		return "", "", fmt.Errorf("URL 无端口: %q", rawURL)
	}
	return u[:i], u[i+1:], nil
}

func int64p(v int64) *int64 { return &v }

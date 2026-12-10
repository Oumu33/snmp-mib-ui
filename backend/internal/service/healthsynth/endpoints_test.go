// endpoints_test.go —— 端点指向在健康合成面的覆盖生效单测（endpoints 线）。
// 钉死两件事：VM 指向覆盖 → resolveVMEndpoint 落覆盖值（Route 垫片在覆盖值上仍生效）；
// 实例指向覆盖 → 探活目标落覆盖值（Detail.endpoint_source=overridden 显形）。
// 无覆盖路径的行为归既有 engine_test 覆盖（默认字节不变的红线由其兜底）。
package healthsynth

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func endpointSynthDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "ep-synth.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	const ts = "1700000000000"
	for _, c := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',` + ts + `,` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,health_probe,ports,created_at)
		   VALUES(40,'victoria-metrics','victoria-metrics','seed','storage','core','restart',
		   '{"type":"http_endpoint","endpoint":"/health"}','[{"port":8428,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,health_probe,ports,created_at)
		   VALUES(41,'snmp-exporter','snmp-exporter','seed','collect','standard','restart',
		   '{"type":"http_endpoint","endpoint":"/"}','[{"port":9116,"protocol":"http","exposure":"t"}]',` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(50,40,7,'mibui-victoria-metrics','na','mibui-victoria-metrics.service','running',` + ts + `,` + ts + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(51,41,7,'mibui-snmp-exporter','pull','mibui-snmp-exporter.service','running',` + ts + `,` + ts + `)`,
	} {
		if _, err := db.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return db
}

func TestResolveVMEndpointOverride(t *testing.T) {
	db := endpointSynthDB(t)
	e := &Engine{DB: db}
	insts, err := db.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	hosts, _, err := db.ListHosts("", 1, 10)
	if err != nil {
		t.Fatal(err)
	}
	hostByID := map[int64]*model.Host{}
	for i := range hosts {
		hostByID[hosts[i].ID] = &hosts[i]
	}
	compOf := func(key string) *model.Component {
		c, _ := db.GetComponentByKey(key)
		return c
	}

	// 无覆盖 = 现口径派生
	ep, note := e.resolveVMEndpoint(insts, hostByID, compOf)
	if ep != "http://192.0.2.120:8428" || note != "" {
		t.Fatalf("无覆盖应派生 mgmt_ip:8428: %q %q", ep, note)
	}

	// 主机级覆盖 → 覆盖值
	if _, _, err := db.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: 7, ComponentKey: "victoria-metrics", Endpoint: "192.0.2.143:18428", Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	ep, note = e.resolveVMEndpoint(insts, hostByID, compOf)
	if ep != "http://192.0.2.143:18428" || note != "" {
		t.Fatalf("覆盖应生效: %q %q", ep, note)
	}

	// Route 垫片在覆盖值上仍生效（并存语义：指向解析→垫片改写）
	e2 := &Engine{DB: db, Route: RouteMap{"192.0.2.143:18428": "127.0.0.1:1"}}
	ep, _ = e2.resolveVMEndpoint(insts, hostByID, compOf)
	if ep != "http://127.0.0.1:1" {
		t.Fatalf("Route 垫片应作用于覆盖值: %q", ep)
	}
}

func TestProbeSourceOverride(t *testing.T) {
	db := endpointSynthDB(t)
	inst, err := db.GetInstanceByID(51)
	if err != nil || inst == nil {
		t.Fatalf("取 snmp-exporter 实例: %v", err)
	}
	comp, _ := db.GetComponentByKey("snmp-exporter")
	host, _ := db.GetHost(7)
	var probed []string
	e := &Engine{DB: db, Prober: fakeProberRecording(&probed)}

	// 无覆盖 = 现口径（mgmt_ip+注册表探活口）
	src, raw := e.probeSource(context.Background(), inst, comp, host)
	if raw == nil || len(probed) != 1 || probed[0] != "http://192.0.2.120:9116/" {
		t.Fatalf("无覆盖探活目标应现口径: probed=%v", probed)
	}
	if src.Detail.(map[string]any)["endpoint_source"] != "derived" {
		t.Fatalf("endpoint_source 应 derived: %+v", src.Detail)
	}

	// 部署级覆盖 → 探活目标落覆盖值 + source 显形
	ii := inst.ID
	if _, _, err := db.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: 7, InstanceID: &ii, ComponentKey: "snmp-exporter", Endpoint: "192.0.2.143:19116",
		Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	probed = nil
	src, _ = e.probeSource(context.Background(), inst, comp, host)
	if len(probed) != 1 || probed[0] != "http://192.0.2.143:19116/" {
		t.Fatalf("覆盖后探活目标应落覆盖值: probed=%v", probed)
	}
	if src.Detail.(map[string]any)["endpoint_source"] != "overridden" {
		t.Fatalf("endpoint_source 应 overridden: %+v", src.Detail)
	}
}

// fakeProberRecording 记录探活目标并回通（源二落 ok 态即可，不判内容）。
func fakeProberRecording(rec *[]string) Prober {
	return &recordingProber{rec: rec}
}

type recordingProber struct {
	rec *[]string
}

func (p *recordingProber) Probe(ctx context.Context, rawURL string) ProbeResult {
	*p.rec = append(*p.rec, rawURL)
	return ProbeResult{OK: true, HTTPCode: 200, At: time.Now().UTC()}
}

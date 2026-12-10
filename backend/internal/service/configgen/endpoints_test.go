// endpoints_test.go —— 端点指向在生成面的覆盖生效单测（endpoints 线）。
// 钉死四件事：exporter 指向覆盖 → vmagent relabel replacement 落覆盖值；VM 指向覆盖 →
// blackbox 探测目标落覆盖值；VM 指向覆盖 → telegraf push outputs.http url 落覆盖值；
// 无覆盖路径维持现口径（金样测试兜底默认字节不变）。
package configgen

import (
	"path/filepath"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/migrate"
	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

const epGenTS = "1700000000000"

func epGenDB(t *testing.T) *repo.DB {
	t.Helper()
	db, err := repo.Open(filepath.Join(t.TempDir(), "ep-gen.db"))
	if err != nil {
		t.Fatalf("开临时库: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := migrate.Run(db.DB, filepath.Join("..", "..", "..", "migrations")); err != nil {
		t.Fatalf("迁移: %v", err)
	}
	for _, c := range []string{
		`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at)
		   VALUES(7,'testbed-host','192.0.2.120',22,'root','unknown',` + epGenTS + `,` + epGenTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(40,'vmagent','vmagent','seed','collect','standard','restart','[{"port":8429,"protocol":"http","exposure":"t"}]',` + epGenTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(41,'snmp-exporter','snmp-exporter','seed','collect','standard','restart','[{"port":9116,"protocol":"http","exposure":"t"}]',` + epGenTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(42,'victoria-metrics','victoria-metrics','seed','storage','core','restart','[{"port":8428,"protocol":"http","exposure":"t"}]',` + epGenTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(43,'blackbox-exporter','blackbox-exporter','seed','probe','optional','restart','[{"port":9115,"protocol":"http","exposure":"t"}]',` + epGenTS + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(44,'telegraf','telegraf','seed','collect','standard','restart','[]',` + epGenTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(50,40,7,'mibui-vmagent','na','mibui-vmagent.service','running',` + epGenTS + `,` + epGenTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(51,41,7,'mibui-snmp-exporter','pull','mibui-snmp-exporter.service','running',` + epGenTS + `,` + epGenTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(52,42,7,'mibui-victoria-metrics','na','mibui-victoria-metrics.service','running',` + epGenTS + `,` + epGenTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(53,43,7,'mibui-blackbox-exporter','na','mibui-blackbox-exporter.service','running',` + epGenTS + `,` + epGenTS + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,unit_name,status,created_at,updated_at)
		   VALUES(54,44,7,'mibui-telegraf','pull','mibui-telegraf.service','running',` + epGenTS + `,` + epGenTS + `)`,
		`INSERT INTO devices(id,name,mgmt_ip,device_type,onboarding_status,status,collector_instance_id,data_mode,collect_tier,created_at,updated_at)
		   VALUES(2,'snmpd-target','192.0.2.120','server','incomplete','unknown',51,'pull','access',` + epGenTS + `,` + epGenTS + `)`,
	} {
		if _, err := db.Exec(c); err != nil {
			t.Fatalf("夹具: %v\n%s", err, c)
		}
	}
	return db
}

func TestCollectorEndpointOverride(t *testing.T) {
	db := epGenDB(t)
	s := New(db, "", nil)
	coll := int64(51)
	plans := []*DevicePlan{{Device: &model.Device{ID: 2, CollectorInstanceID: &coll}}}

	// 无覆盖 = 现口径派生（mgmt_ip+注册表首口）
	addr, key, err := s.collectorEndpoint(plans)
	if err != nil || addr != "192.0.2.120:9116" || key != "snmp-exporter" {
		t.Fatalf("无覆盖应派生现口径: %q %q %v", addr, key, err)
	}
	// 覆盖 → 覆盖值
	if _, _, err := db.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: 7, ComponentKey: "snmp-exporter", Endpoint: "192.0.2.143:19116", Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	addr, _, err = s.collectorEndpoint(plans)
	if err != nil || addr != "192.0.2.143:19116" {
		t.Fatalf("覆盖应生效: %q %v", addr, err)
	}
}

func TestVMComponentJobsProbeTargetOverride(t *testing.T) {
	db := epGenDB(t)
	s := New(db, "", nil)
	target := &model.ConfigTarget{ID: 1, InstanceID: int64p(50), Carrier: "component_instance", FilePath: "prometheus.yml", Format: "yaml"}

	// 无覆盖 = 现口径（127.0.0.1:8428 同主机共置派生）
	jobs, err := s.vmagentComponentJobs(target)
	if err != nil {
		t.Fatal(err)
	}
	var probe string
	for _, j := range jobs {
		if j.ComponentKey == "blackbox-exporter" {
			probe = j.ProbeTargetAddr
		}
	}
	if probe != "127.0.0.1:8428" {
		t.Fatalf("无覆盖探测目标应现口径: %q", probe)
	}
	// VM 指向覆盖 → 探测目标落覆盖值
	if _, _, err := db.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: 7, ComponentKey: "victoria-metrics", Endpoint: "192.0.2.143:18428", Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	jobs, err = s.vmagentComponentJobs(target)
	if err != nil {
		t.Fatal(err)
	}
	probe = ""
	for _, j := range jobs {
		if j.ComponentKey == "blackbox-exporter" {
			probe = j.ProbeTargetAddr
		}
	}
	if probe != "192.0.2.143:18428" {
		t.Fatalf("覆盖后探测目标应落覆盖值: %q", probe)
	}
}

func TestTelegrafPushURLOverride(t *testing.T) {
	db := epGenDB(t)
	s := New(db, "", nil)
	tgt := &model.ConfigTarget{ID: 2, InstanceID: int64p(54), Carrier: "component_instance", FilePath: "telegraf.conf", Format: "conf"}
	dev := &model.Device{ID: 2, MgmtIP: "192.0.2.120", Port: 161, DataMode: model.DataModePush,
		CollectorInstanceID: int64p(54)}
	auth := &AuthPlan{Version: "v2c", Name: "cred_1", CommunityRef: "cred://1", CredentialID: 1}
	plans := []*DevicePlan{{Device: dev, Auth: auth}}

	// 无覆盖 = 现口径占位字面（默认字节不变）
	content, _, err := s.assembleTelegraf(plans, tgt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, `url = "http://victoria-metrics:8428/api/v1/write"`) {
		t.Fatalf("无覆盖 push url 应维持现口径占位字面:\n%s", tailFor(content, "outputs.http"))
	}
	// VM 指向覆盖 → url 落覆盖值
	if _, _, err := db.SetEndpointPointing(repo.SetEndpointPointingParams{
		HostID: 7, ComponentKey: "victoria-metrics", Endpoint: "192.0.2.143:18428", Actor: repo.AuditActor{Name: "t"}}); err != nil {
		t.Fatalf("set: %v", err)
	}
	content, _, err = s.assembleTelegraf(plans, tgt)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(content, `url = "http://192.0.2.143:18428/api/v1/write"`) {
		t.Fatalf("覆盖后 push url 应落覆盖值:\n%s", tailFor(content, "outputs.http"))
	}
}

func tailFor(s, marker string) string {
	i := strings.Index(s, marker)
	if i < 0 {
		return s
	}
	return s[i:]
}

func int64p(v int64) *int64 { return &v }

// vmagent_component_test.go —— vmagent 组件输出抓取面（R-5 补齐）单测：
// job 发射门控（仅载体实例同主机的在库实例发射）/ job 名与端口 真机实测钉值 /
// blackbox 探测目标闭合（同主机 VM http 端口）与 VM 缺席不发射 / 零设备纯组件面可生成、
// 零设备且零组件 job 拦截 / 混装（设备 job + 组件 job）。
package configgen

import (
	"strconv"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

func int64Ptr(v int64) *int64 { return &v }

// compJobsDB 组件抓取面夹具库（goldenDB 已含 host1 + snmp-exporter 组件/实例 id=1）：
// host1=Rocky 单机形态（VM+vmagent+四件全在），host2=异主机（telegraf 一件，负向对照）。
func compJobsDB(t *testing.T) *repo.DB {
	t.Helper()
	db := goldenDB(t)
	ts := int64(1735488000)
	for _, q := range []string{
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(2,'victoria-metrics','victoria-metrics','seed','storage','core','restart',
		   '[{"port":8428,"protocol":"http","exposure":"http"}]',` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(3,'vmagent','vmagent','seed','scrape','core','pending_verify','[]',` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(4,'telegraf','telegraf','seed','scrape','standard','pending_verify','[]',` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(5,'telegraf-gnmi','telegraf-gnmi','seed','scrape','standard','pending_verify','[]',` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(6,'topology','topology','seed','topology','standard','pending_verify','[]',` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO components(id,key,name,origin,category,tier,effect_mode,ports,created_at)
		   VALUES(7,'blackbox-exporter','blackbox-exporter','seed','probe','standard','pending_verify','[]',` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO hosts(id,name,mgmt_ip,agent_expected,status,created_at,updated_at)
		   VALUES(2,'other-host','192.168.99.9',0,'unknown',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		// host1 实例：VM/vmagent/telegraf/telegraf-gnmi/topology/blackbox（id 2..7）
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(2,2,1,'vm@g1','na',0,'running',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(3,3,1,'vmagent@g1','na',0,'running',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(4,4,1,'telegraf@g1','pull',0,'running',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(5,5,1,'telegraf-gnmi@g1','pull',0,'running',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(6,6,1,'topology@g1','na',0,'running',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(7,7,1,'blackbox@g1','na',0,'running',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
		// host2 实例：telegraf（异主机负向：不得进 host1 载体产物）
		`INSERT INTO component_instances(id,component_id,host_id,name,data_mode,agent_managed,status,created_at,updated_at)
		   VALUES(8,4,2,'telegraf@other','pull',0,'running',` + strconv.FormatInt(ts, 10) + `,` + strconv.FormatInt(ts, 10) + `)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("种子组件抓取面夹具: %v\nSQL: %s", err, q)
		}
	}
	return db
}

func compJobsSvc(t *testing.T) (*Service, *repo.DB) {
	t.Helper()
	db := compJobsDB(t)
	return New(db, model.BaselineExporterVersion, nil), db
}

// compJobsTarget vmagent 载体 target（实例 3=host1 上的 vmagent）。
func compJobsTarget() *model.ConfigTarget {
	return &model.ConfigTarget{ID: 1, InstanceID: int64Ptr(3), ComponentKey: "vmagent",
		FilePath: "prometheus.yml", Format: "yaml"}
}

// TestVMAgentComponentJobsZeroDevice 纯组件抓取面（零设备）：四件 job 全发射、真机实测钉值
// 端口与路径、blackbox 探测目标闭合到同主机 VM http 端口、无任何 snmp 设备 job、产物可回读解析。
func TestVMAgentComponentJobsZeroDevice(t *testing.T) {
	svc, _ := compJobsSvc(t)
	content, _, err := svc.assembleVMAgent(nil, compJobsTarget())
	if err != nil {
		t.Fatalf("零设备纯组件面装配失败: %v", err)
	}
	for _, want := range []string{
		"job_name: telegraf\n", `- targets: ["127.0.0.1:9273"]`,
		"job_name: telegraf-gnmi\n", `- targets: ["127.0.0.1:9274"]`,
		"job_name: topology\n", `- targets: ["127.0.0.1:9700"]`,
		"job_name: blackbox-exporter\n", "metrics_path: /probe",
		`- targets: ["127.0.0.1:8428"]`, `replacement: "127.0.0.1:9115"`,
		"component: blackbox-exporter", "probe_target: victoria-metrics",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("产物缺组件抓取面要素 %q\n%s", want, content)
		}
	}
	if strings.Contains(content, "job_name: snmp-dev-") {
		t.Fatalf("零设备产物不得含设备 job\n%s", content)
	}
	if err := ValidateArtifactParse(model.GenEngineVMAgent, content); err != nil {
		t.Fatalf("组件抓取面产物应可回读解析: %v", err)
	}
}

// TestVMAgentComponentJobsSkipsUndeployed 已退役（undeployed）实例不算同主机共置：
// 其组件输出 job 不得发射（Rocky 实证：telegraf 退役后产物仍带 127.0.0.1:9273 job，
// 指向不存在端点、终判判败）。活态组件（telegraf-gnmi）不受影响。
func TestVMAgentComponentJobsSkipsUndeployed(t *testing.T) {
	svc, db := compJobsSvc(t)
	if _, err := db.Exec(`UPDATE component_instances SET status='undeployed' WHERE id=4`); err != nil {
		t.Fatalf("置 telegraf 实例退役态失败: %v", err)
	}
	content, _, err := svc.assembleVMAgent(nil, compJobsTarget())
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	if strings.Contains(content, "job_name: telegraf\n") {
		t.Fatalf("已退役 telegraf 的 job 不得发射\n%s", content)
	}
	if !strings.Contains(content, "job_name: telegraf-gnmi\n") {
		t.Fatalf("活态 telegraf-gnmi 的 job 应保留\n%s", content)
	}
}

// TestVMAgentComponentJobsGenerateMeta Generate 全链（零设备）：版本落库、artifact.component_jobs
// 随行、随行注记显形。
func TestVMAgentComponentJobsGenerateMeta(t *testing.T) {
	svc, db := compJobsSvc(t)
	verID := seedLockedVersion(t, db, 3, model.BaselineExporterVersion) // vmagent=组件 3（VS-5 钉版）
	res, err := svc.Generate(&Request{Engine: model.GenEngineVMAgent, TargetInstanceID: int64Ptr(3), VersionID: &verID},
		repo.AuditActor{Name: "test"})
	if err != nil {
		t.Fatalf("零设备 vmagent 生成失败: %v", err)
	}
	if res.Version == nil || res.Version.ID == 0 {
		t.Fatalf("零设备生成应落版本: %+v", res.Version)
	}
	art := string(res.Artifact)
	for _, want := range []string{
		`"component_jobs":["telegraf:9273","telegraf-gnmi:9274","topology:9700","blackbox-exporter:9115"]`,
		"组件输出抓取面（R-5 补齐）4 个 job",
	} {
		if !strings.Contains(art, want) {
			t.Fatalf("artifact 元数据缺 %q\n%s", want, art)
		}
	}
	if !strings.Contains(res.Content, "job_name: blackbox-exporter\n") {
		t.Fatalf("Generate content 应含组件 job\n%s", res.Content)
	}
}

// TestVMAgentComponentJobsHostScoped 异主机实例不发射：host1 载体产物不含 host2 的 telegraf
// （精确到 job 行，避免 telegraf-gnmi 子串误判）。
func TestVMAgentComponentJobsHostScoped(t *testing.T) {
	svc, db := compJobsSvc(t)
	if _, err := db.Exec(`DELETE FROM component_instances WHERE id=4`); err != nil {
		t.Fatalf("删 host1 telegraf 实例: %v", err)
	}
	content, _, err := svc.assembleVMAgent(nil, compJobsTarget())
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	if strings.Contains(content, "job_name: telegraf\n") {
		t.Fatalf("异主机 telegraf 不得进 host1 载体产物\n%s", content)
	}
	if !strings.Contains(content, "job_name: telegraf-gnmi\n") {
		t.Fatalf("同主机 telegraf-gnmi 应保留\n%s", content)
	}
}

// TestVMAgentBlackboxSkippedWithoutVM 同主机无 VM 实例：blackbox job 不发射（禁编造探测目标），
// 其余组件 job 不受影响。
func TestVMAgentBlackboxSkippedWithoutVM(t *testing.T) {
	svc, db := compJobsSvc(t)
	if _, err := db.Exec(`DELETE FROM component_instances WHERE id=2`); err != nil {
		t.Fatalf("删 host1 VM 实例: %v", err)
	}
	content, _, err := svc.assembleVMAgent(nil, compJobsTarget())
	if err != nil {
		t.Fatalf("装配失败: %v", err)
	}
	if strings.Contains(content, "job_name: blackbox-exporter\n") {
		t.Fatalf("同主机无 VM 时 blackbox job 不得发射\n%s", content)
	}
	if !strings.Contains(content, "job_name: telegraf\n") {
		t.Fatalf("其余组件 job 不受影响\n%s", content)
	}
}

// TestVMAgentZeroJobRefused 零设备且载体主机无任何映射组件实例：装配层拦截，禁零 job 空配置。
func TestVMAgentZeroJobRefused(t *testing.T) {
	svc, db := compJobsSvc(t)
	for _, id := range []int64{2, 4, 5, 6, 7} {
		if _, err := db.Exec(`DELETE FROM component_instances WHERE id=?`, id); err != nil {
			t.Fatalf("清组件实例: %v", err)
		}
	}
	_, _, err := svc.assembleVMAgent(nil, compJobsTarget())
	if err == nil {
		t.Fatalf("零设备且零组件 job 应被拦截")
	}
	ve, ok := err.(*ValidationError)
	if !ok || ve.Code != "bad_request" {
		t.Fatalf("拦截码应为 bad_request（零 job 空配置），实得 %v", err)
	}
}

// TestVMAgentMixedDeviceAndComponentJobs 混装：设备 job（snmp-dev-*）与组件 job 共存。
func TestVMAgentMixedDeviceAndComponentJobs(t *testing.T) {
	svc, _ := compJobsSvc(t)
	plan := goldenPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())
	content, _, err := svc.assembleVMAgent([]*DevicePlan{plan}, compJobsTarget())
	if err != nil {
		t.Fatalf("混装装配失败: %v", err)
	}
	if !strings.Contains(content, "job_name: snmp-dev-1-") {
		t.Fatalf("混装产物应含设备 job\n%s", content)
	}
	for _, want := range []string{"job_name: telegraf\n", "job_name: topology\n", "job_name: blackbox-exporter\n"} {
		if !strings.Contains(content, want) {
			t.Fatalf("混装产物缺组件 job %q\n%s", want, content)
		}
	}
}

// TestVMAgentEmptyTargetNoComponentJobs 空 target（无实例载体）：不派生组件 job——金样路径
// 字节稳定性依此（装配单测以空 target 调用）。
func TestVMAgentEmptyTargetNoComponentJobs(t *testing.T) {
	svc, _ := compJobsSvc(t)
	plan := goldenPlan(goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())
	content, _, err := svc.assembleVMAgent([]*DevicePlan{plan}, &model.ConfigTarget{})
	if err != nil {
		t.Fatalf("空 target 装配失败: %v", err)
	}
	if strings.Contains(content, "component: telegraf") {
		t.Fatalf("空 target 不得派生组件 job\n%s", content)
	}
}

// TestVMAgentTargetCarriesNonDefaultPort 设备档案 Port 非 161 时，vmagent 抓取
// target 必须显式带端口（exporter 对无端口 target 按 161 轮询，非标端口设备
// 永远采不到数）；缺省 161 保持裸 IP，生成物与既有金样逐字一致。
func TestVMAgentTargetCarriesNonDefaultPort(t *testing.T) {
	svc, _ := compJobsSvc(t)
	dev := goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1)
	dev.Port = 1161
	content, _, err := svc.assembleVMAgent([]*DevicePlan{goldenPlan(dev, goldenAuthV2c())}, &model.ConfigTarget{})
	if err != nil {
		t.Fatalf("非标端口装配失败: %v", err)
	}
	if !strings.Contains(content, `targets: ["127.0.0.1:1161"]`) {
		t.Fatalf("Port=1161 的 target 必须带端口\n%s", content)
	}

	dev161 := goldenDevice(1, "testbed-switch-01", "127.0.0.1", model.DataModePull, 1)
	content161, _, err := svc.assembleVMAgent([]*DevicePlan{goldenPlan(dev161, goldenAuthV2c())}, &model.ConfigTarget{})
	if err != nil {
		t.Fatalf("缺省端口装配失败: %v", err)
	}
	if !strings.Contains(content161, `targets: ["127.0.0.1"]`) || strings.Contains(content161, "127.0.0.1:161") {
		t.Fatalf("Port=161 的 target 必须保持裸 IP（与既有生成物逐字一致）\n%s", content161)
	}
}

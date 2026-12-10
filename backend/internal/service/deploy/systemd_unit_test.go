package deploy

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// TestSystemdUnitVmagentDirect vmagent 配置类直写形态：关联覆盖替换
// -remoteWrite.url 缺省回环值、配置旗标与数据路径改写为主机路径。
func TestSystemdUnitVmagentDirect(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h1", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	links := []model.ComponentLink{
		{SourceHostID: hostID, SourceComponentKey: "vmagent", FieldID: "remote_write",
			TargetInstanceID: 8, TargetHostID: hostID, TargetComponentKey: "victoria-metrics",
			TargetEndpoint: "192.0.2.120:8428", RenderedURL: "http://192.0.2.120:8428/api/v1/write"},
	}
	if err := db.ReplaceLinksForField(hostID, "vmagent", "remote_write", links); err != nil {
		t.Fatalf("写关联: %v", err)
	}
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{
		"vmagent": {ConfigVersionID: 5, FilePath: "/opt/mibui-test/etc/vmagent/prometheus.yml"},
	}}
	r, ok := e.systemdUnitContent(plan, hostID, "vmagent")
	if !ok || r.Form != "direct" {
		t.Fatalf("vmagent 应出 direct unit: ok=%v form=%q", ok, r.Form)
	}
	if !strings.Contains(r.Content, "-remoteWrite.url=http://192.0.2.120:8428/api/v1/write") {
		t.Fatalf("关联渲染值应进 unit:\n%s", r.Content)
	}
	if strings.Contains(r.Content, "127.0.0.1:8428") {
		t.Fatalf("缺省回环值应被覆盖替换:\n%s", r.Content)
	}
	if !strings.Contains(r.Content, "-promscrape.config=/opt/mibui-test/etc/vmagent/prometheus.yml") {
		t.Fatalf("配置旗标应改写为主机落盘位:\n%s", r.Content)
	}
	if !strings.Contains(r.Content, "-remoteWrite.tmpDataPath=/opt/mibui-test/data/vmagent") {
		t.Fatalf("数据路径应改写为部署根:\n%s", r.Content)
	}
	if !strings.Contains(r.Content, "User=mibdeploy") || !strings.Contains(r.Content, "WorkingDirectory=/opt/mibui-test/data/vmagent") {
		t.Fatalf("unit 基座不对:\n%s", r.Content)
	}
}

// TestSystemdUnitVmagentVersionOnlyRef 回归（ 实锤）：install 只携版本
// 引用（FilePath 空，向导现行形态）时，配置旗标须按版本目标登记名归一化
// （prometheus.yml → <root>/etc/vmagent/prometheus.yml），不许拼出空路径。
func TestSystemdUnitVmagentVersionOnlyRef(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	now := 1796000000
	if _, err := db.Exec(`INSERT INTO config_targets(id,instance_id,file_path,format,drift_status,created_at,updated_at)
		VALUES(900,NULL,'prometheus.yml','yaml','in_sync',?,?)`, now, now); err != nil {
		t.Fatalf("种配置目标: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,status,validation_result,created_at)
		VALUES(900,900,1,'generated','global: {}','h','active','{}',?)`, now); err != nil {
		t.Fatalf("种配置版本: %v", err)
	}
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{
		"vmagent": {ConfigVersionID: 900},
	}}
	r, ok := e.systemdUnitContent(plan, 1, "vmagent")
	if !ok {
		t.Fatalf("vmagent 应出 unit")
	}
	if !strings.Contains(r.Content, "-promscrape.config=/opt/mibui-test/etc/vmagent/prometheus.yml") {
		t.Fatalf("只携版本引用时配置旗标应按目标登记名归一化:\n%s", r.Content)
	}
	if strings.Contains(r.Content, "-promscrape.config= ") || strings.Contains(r.Content, "-promscrape.config=\n") {
		t.Fatalf("配置旗标不许为空路径:\n%s", r.Content)
	}
}

// TestSystemdUnitFlagsEffective vmselect 旗标形态＋storage_nodes 关联：
// 生成 effective.flags（覆盖替换缺省回环节点），unit 引用 effective 文件、
// 不引用原 flags；无覆盖时直接引用原 flags。
func TestSystemdUnitFlagsEffective(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h2", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(301,'vmselect','vmselect','metrics',1)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	// ：storageNode 派生只认同机真实 vmstorage 实例——种一台在册
	// vmstorage，纠正值 127.0.0.1:8401 由它派生（旧口径无条件本机回落已废）。
	if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(302,'vmstorage','vmstorage','metrics',1)`); err != nil {
		t.Fatalf("种组件: %v", err)
	}
	if _, err := db.UpsertInstanceForDeploy(302, hostID, "na", "mibui-vmstorage.service", "", model.InstanceRunning, "/opt/mibui-test"); err != nil {
		t.Fatalf("种 vmstorage 实例: %v", err)
	}
	instID, err := db.UpsertInstanceForDeploy(301, hostID, "na", "mibui-vmselect.service", "", model.InstanceRunning, "/opt/mibui-test")
	if err != nil {
		t.Fatalf("种实例: %v", err)
	}
	created, err := db.AutoManageConfigTargets(instID, []repo.AutoManageFile{
		{FilePath: "/opt/mibui-test/etc/vmselect/vmselect.flags", Format: "flags", Source: model.ConfigManagedSourceDeployLanded},
	}, nil, repo.AutoManageContext{Trigger: "test", Via: "test"})
	if err != nil || len(created) != 1 {
		t.Fatalf("种配置目标: %v %+v", err, created)
	}
	flagsContent := "-httpListenAddr=:8481\n-storageNode=127.0.0.1:8481\n"
	verID, _, err := db.CreateGeneratedVersion(created[0].TargetID, flagsContent, model.GenEngineTemplateFlags, nil, nil, nil, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种 flags 版本: %v", err)
	}
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{
		"vmselect": {ConfigVersionID: verID, FilePath: "/opt/mibui-test/etc/vmselect/vmselect.flags"},
	}}

	// 无关联：vmselect 的 storageNode 由同机在册 vmstorage 实例派生纠正
	// （dockerArgOverrides  口径——把指向自己的 127.0.0.1:8481 纠正
	// 为该 storage 的发布口 :8401），故仍生成 effective（与 docker 同源）。
	r, ok := e.systemdUnitContent(plan, hostID, "vmselect")
	if !ok || r.Form != "flags" || r.EffectivePath == "" {
		t.Fatalf("缺省纠正应生成 effective: ok=%v form=%q eff=%q", ok, r.Form, r.EffectivePath)
	}
	if !strings.Contains(r.EffectiveBody, "-storageNode=127.0.0.1:8401") || strings.Contains(r.EffectiveBody, "-storageNode=127.0.0.1:8481") {
		t.Fatalf("effective 应含纠正后的 storageNode:\n%s", r.EffectiveBody)
	}
	if !strings.Contains(r.Content, "vmselect.effective.flags") {
		t.Fatalf("unit 应引用 effective flags:\n%s", r.Content)
	}

	// 有 storage_nodes 关联：effective 生成且缺省回环被替换。
	links := []model.ComponentLink{
		{SourceHostID: hostID, SourceComponentKey: "vmselect", FieldID: "storage_nodes",
			TargetInstanceID: 9, TargetHostID: hostID, TargetComponentKey: "vmstorage",
			TargetEndpoint: "192.0.2.150:8401", RenderedURL: "192.0.2.150:8401"},
	}
	if err := db.ReplaceLinksForField(hostID, "vmselect", "storage_nodes", links); err != nil {
		t.Fatalf("写关联: %v", err)
	}
	r, ok = e.systemdUnitContent(plan, hostID, "vmselect")
	if !ok || r.EffectivePath == "" {
		t.Fatalf("有覆盖应生成 effective: ok=%v eff=%q", ok, r.EffectivePath)
	}
	if !strings.Contains(r.EffectiveBody, "-storageNode=192.0.2.150:8401") || strings.Contains(r.EffectiveBody, "127.0.0.1:8481") {
		t.Fatalf("effective 内容不对:\n%s", r.EffectiveBody)
	}
	if !strings.Contains(r.Content, "vmselect.effective.flags") {
		t.Fatalf("unit 应引用 effective flags:\n%s", r.Content)
	}
}

// TestSystemdUnitNotCovered grafana（模板无 args 无 configFlag）不生成、
// 未知组件不生成——老路径（预置 unit）行为不变。
func TestSystemdUnitNotCovered(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{
		"grafana": {ConfigVersionID: 1, FilePath: "/opt/mibui-test/etc/grafana/grafana.ini"},
	}}
	if _, ok := e.systemdUnitContent(plan, 1, "grafana"); ok {
		t.Fatal("grafana 不应在 F2 生成覆盖面内")
	}
	if _, ok := e.systemdUnitContent(plan, 1, "no-such-component"); ok {
		t.Fatal("未知组件不应生成 unit")
	}
}

// TestSystemdUnitConfigPathNotClobbered 数据容器路径是配置容器路径子串的组件
// （prometheus/alertmanager/loki）：配置旗标必须改写为计划落盘位、不得被数据
// 路径改写搅碎；数据参数仍改写到部署根（2026-11-28 真机 prometheus 实测回归）。
func TestSystemdUnitConfigPathNotClobbered(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h9", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	cases := []struct{ key, filePath, wantCfg, wantData string }{
		{"prometheus", "/opt/mibui-test/etc/prometheus/prometheus-server.yml",
			"--config.file=/opt/mibui-test/etc/prometheus/prometheus-server.yml",
			"--storage.tsdb.path=/opt/mibui-test/data/prometheus"},
		{"alertmanager", "/opt/mibui-test/etc/alertmanager/alertmanager.yml",
			"--config.file=/opt/mibui-test/etc/alertmanager/alertmanager.yml",
			"--storage.path=/opt/mibui-test/data/alertmanager"},
		{"loki", "/opt/mibui-test/etc/loki/local-config.yaml",
			"-config.file=/opt/mibui-test/etc/loki/local-config.yaml", ""},
	}
	for _, tc := range cases {
		plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{
			tc.key: {ConfigVersionID: 9, FilePath: tc.filePath},
		}}
		r, ok := e.systemdUnitContent(plan, hostID, tc.key)
		if !ok || r.Form != "direct" {
			t.Fatalf("%s 应出 direct unit: ok=%v form=%q", tc.key, ok, r.Form)
		}
		if !strings.Contains(r.Content, tc.wantCfg) {
			t.Fatalf("%s 配置旗标应改写为落盘位 %q:\n%s", tc.key, tc.wantCfg, r.Content)
		}
		if tc.wantData != "" && !strings.Contains(r.Content, tc.wantData) {
			t.Fatalf("%s 数据路径应改写为部署根 %q:\n%s", tc.key, tc.wantData, r.Content)
		}
		if strings.Contains(r.Content, "/etc/opt/mibui-test") || strings.Contains(r.Content, "data/"+tc.key+"/opt") {
			t.Fatalf("%s 配置路径被数据改写搅碎:\n%s", tc.key, r.Content)
		}
	}
}

// TestSystemdUnitRedfishExporter redfish-exporter 模板补登回归：无条目时
// systemdUnitContent 判覆盖面外、冷装不落 unit（2026-11-28 战役 order 275 实测）。
func TestSystemdUnitRedfishExporter(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h10", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{
		"redfish-exporter": {ConfigVersionID: 11, FilePath: "/opt/mibui-test/etc/redfish-exporter/redfish.yml"},
	}}
	r, ok := e.systemdUnitContent(plan, hostID, "redfish-exporter")
	if !ok || r.Form != "direct" {
		t.Fatalf("redfish-exporter 应出 direct unit: ok=%v form=%q", ok, r.Form)
	}
	if !strings.Contains(r.Content, "--config.file=/opt/mibui-test/etc/redfish-exporter/redfish.yml") {
		t.Fatalf("配置旗标应改写为主机落盘位:\n%s", r.Content)
	}
}

// F-V2：vmauth 独立部署 systemd unit——无配置版本引用时按模板兜底带
// -auth.config 旗标（落盘步同一解析），不许裸跑缺配置崩溃（单 641 实锤）。
func TestSystemdUnitVMAuthFallbackFlag(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h1", MgmtIP: "192.0.2.120", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	plan := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, HostIDs: []int64{hostID}, Configs: map[string]model.ConfigPayloadRef{}}
	r, ok := e.systemdUnitContent(plan, hostID, "vmauth")
	if !ok || r.Form != "direct" {
		t.Fatalf("vmauth 独立部署应出 direct unit: ok=%v form=%q", ok, r.Form)
	}
	if !strings.Contains(r.Content, "-auth.config=/opt/mibui-test/etc/vmauth/vmauth.yml") {
		t.Fatalf("unit 须带 -auth.config 兜底路径:\n%s", r.Content)
	}
}

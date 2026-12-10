package deploy

import (
	"encoding/json"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
)

// TestGrafanaPanelPackComposition 面板包构成：后端形态＋同机组件决定带谁，
// 缺谁不带谁；面板 JSON 合法、uid 带 mibui-plat- 前缀、不写死地址/uid。
func TestGrafanaPanelPackComposition(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h42", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}

	// 无关联：整包跳过且原因如实。
	if files, _, reason := e.grafanaPanelPack(nil, hostID); len(files) != 0 || !strings.Contains(reason, "无指标数据源关联") {
		t.Fatalf("无关联应整包跳过: files=%d reason=%q", len(files), reason)
	}

	// 指标关联 → 单机 VictoriaMetrics。
	links := []model.ComponentLink{
		{SourceHostID: hostID, SourceComponentKey: "grafana", FieldID: "ds_metrics_url",
			TargetInstanceID: 8, TargetHostID: hostID, TargetComponentKey: "victoria-metrics",
			TargetEndpoint: "192.0.2.120:8428", RenderedURL: "http://192.0.2.120:8428"},
	}
	if err := db.ReplaceLinksForField(hostID, "grafana", "ds_metrics_url", links); err != nil {
		t.Fatalf("写指标关联: %v", err)
	}
	// 同机种 vmagent（running）与 vmalert（非 running，不应带）。
	for i, k := range []string{"vmagent", "vmalert"} {
		if _, err := db.Exec(`INSERT INTO components(id,key,name,category,created_at) VALUES(?,?,?,?,?)`,
			100+i, k, k, "probe", 1); err != nil {
			t.Fatalf("种组件 %s: %v", k, err)
		}
	}
	if _, err := db.UpsertInstanceForDeploy(100, hostID, "na", "mibui-vmagent.service", "", model.InstanceRunning, "/opt/mibui-testbed"); err != nil {
		t.Fatalf("种 vmagent 实例: %v", err)
	}
	if _, err := db.UpsertInstanceForDeploy(101, hostID, "na", "mibui-vmalert.service", "", model.InstanceDown, "/opt/mibui-testbed"); err != nil {
		t.Fatalf("种 vmalert 实例: %v", err)
	}

	files, uids, reason := e.grafanaPanelPack(nil, hostID)
	if reason != "" {
		t.Fatalf("应出包: %q", reason)
	}
	byName := map[string]string{}
	for _, f := range files {
		byName[f.RelPath] = f.Content
		var doc map[string]any
		if err := json.Unmarshal([]byte(f.Content), &doc); err != nil {
			t.Fatalf("面板 JSON 不合法 %s: %v", f.RelPath, err)
		}
		if !strings.HasPrefix(doc["uid"].(string), "mibui-plat-") {
			t.Fatalf("uid 须带 mibui-plat- 前缀: %v", doc["uid"])
		}
		if strings.Contains(f.Content, "192.0.2.120") || strings.Contains(f.Content, "http://") {
			t.Fatalf("面板不许写死地址: %s", f.RelPath)
		}
		if !strings.Contains(f.Content, "$DS_METRICS") {
			t.Fatalf("面板数据源须经 DS_METRICS 变量引用: %s", f.RelPath)
		}
	}
	if _, ok := byName["dashboards/platform/vmagent.json"]; !ok {
		t.Fatalf("running 的 vmagent 应带面板: %v", keysOf(byName))
	}
	if _, ok := byName["dashboards/platform/victoriametrics.json"]; !ok {
		t.Fatalf("单机 VM 后端应带面板: %v", keysOf(byName))
	}
	if _, ok := byName["dashboards/platform/vmalert.json"]; ok {
		t.Fatal("未 running 的 vmalert 不应带面板（缺谁不带谁）")
	}
	foundVM := false
	for _, u := range uids {
		if u == "mibui-plat-vm" {
			foundVM = true
		}
	}
	if !foundVM {
		t.Fatalf("uids 应含 mibui-plat-vm: %v", uids)
	}
}

// TestGrafanaPanelPackClusterShape 集群后端（vmauth 目标）出集群面板。
func TestGrafanaPanelPackClusterShape(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	links := []model.ComponentLink{
		{SourceHostID: 7, SourceComponentKey: "grafana", FieldID: "ds_metrics_url",
			TargetInstanceID: 3, TargetHostID: 7, TargetComponentKey: "vmauth",
			TargetEndpoint: "192.0.2.150:8427", RenderedURL: "http://192.0.2.150:8427"},
	}
	if err := db.ReplaceLinksForField(7, "grafana", "ds_metrics_url", links); err != nil {
		t.Fatalf("写指标关联: %v", err)
	}
	_, uids, reason := e.grafanaPanelPack(nil, 7)
	if reason != "" {
		t.Fatalf("应出包: %q", reason)
	}
	found := false
	for _, u := range uids {
		if u == "mibui-plat-vmcluster" {
			found = true
		}
	}
	if !found {
		t.Fatalf("集群形态应出 mibui-plat-vmcluster: %v", uids)
	}
}

// TestGrafanaDashboardsProviderContent 双通道 provider 路径与文件夹。
func TestGrafanaDashboardsProviderContent(t *testing.T) {
	e := &Engine{cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	sys := e.grafanaDashboardsProviderContent(false)
	if !strings.Contains(sys, "folder: 平台组件") || !strings.Contains(sys, "path: /opt/mibui-test/etc/grafana/provisioning/dashboards/platform") {
		t.Fatalf("systemd provider 不对:\n%s", sys)
	}
	dock := e.grafanaDashboardsProviderContent(true)
	if !strings.Contains(dock, "path: /etc/grafana/provisioning/dashboards/platform") {
		t.Fatalf("docker provider 不对:\n%s", dock)
	}
}

func keysOf(m map[string]string) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

// 同批在场：vmagent 与 grafana 同一张订单（实例行还没回写）时面板也要带上。
func TestGrafanaPanelPackSameOrderBatch(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	hostID, err := db.CreateHostWithAudit(repo.HostWriteParams{Name: "h43", MgmtIP: "127.0.0.1", SSHPort: 22, SSHUser: "mibdeploy"}, repo.AuditActor{Name: "t"})
	if err != nil {
		t.Fatalf("种主机: %v", err)
	}
	links := []model.ComponentLink{
		{SourceHostID: hostID, SourceComponentKey: "grafana", FieldID: "ds_metrics_url",
			TargetInstanceID: 8, TargetHostID: hostID, TargetComponentKey: "victoria-metrics",
			TargetEndpoint: "192.0.2.120:8428", RenderedURL: "http://192.0.2.120:8428"},
	}
	if err := db.ReplaceLinksForField(hostID, "grafana", "ds_metrics_url", links); err != nil {
		t.Fatalf("写指标关联: %v", err)
	}
	// 无任何 running 实例：只传同批 plan（含 vmagent）→ vmagent 面板应在场。
	plan := &model.OrderTargetPlan{ResolvedKeys: []string{"grafana", "vmagent"}}
	files, _, reason := e.grafanaPanelPack(plan, hostID)
	if reason != "" {
		t.Fatalf("应出包: %q", reason)
	}
	found := false
	for _, f := range files {
		if f.RelPath == "dashboards/platform/vmagent.json" {
			found = true
		}
	}
	if !found {
		t.Fatalf("同批 vmagent 应带面板: %v", files)
	}
	// 对照：不给 plan 时同机无 vmagent 实例 → 不带。
	files2, _, _ := e.grafanaPanelPack(nil, hostID)
	for _, f := range files2 {
		if f.RelPath == "dashboards/platform/vmagent.json" {
			t.Fatal("无 plan 且无实例时不应带 vmagent 面板")
		}
	}
}

package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func linkGrafanaMetrics(t *testing.T, e *Engine, hostID int64, targetKey, url string) {
	t.Helper()
	links := []model.ComponentLink{{SourceHostID: hostID, SourceComponentKey: "grafana", FieldID: "ds_metrics_url",
		TargetInstanceID: 8, TargetHostID: hostID, TargetComponentKey: targetKey,
		TargetEndpoint: strings.TrimPrefix(url, "http://"), RenderedURL: url}}
	if err := e.db.ReplaceLinksForField(hostID, "grafana", "ds_metrics_url", links); err != nil {
		t.Fatalf("写指标关联: %v", err)
	}
}

func packKeys(dp *grafanaDashboardPlan) string {
	keys := []string{}
	for _, d := range dp.Dashboards {
		keys = append(keys, d.Key)
	}
	return strings.Join(keys, ",")
}

// 第二包第 4 件：面板包按数据源后端 + 同批组件选择，缺谁不带谁；单机/集群二选一。
func TestPlanGrafanaDashboards(t *testing.T) {
	e := &Engine{db: engineTestDB(t), cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	if dp := e.planGrafanaDashboards(&model.OrderTargetPlan{ResolvedKeys: []string{"grafana", "vmagent"}}, 42); dp != nil {
		t.Fatal("无指标数据源关联时不应生成面板包")
	}
	linkGrafanaMetrics(t, e, 42, "victoria-metrics", "http://192.0.2.5:8428")
	dp := e.planGrafanaDashboards(&model.OrderTargetPlan{ResolvedKeys: []string{"grafana", "vmagent"}}, 42)
	if dp == nil || packKeys(dp) != "vmagent,victoria-metrics" {
		t.Fatalf("单机后端 + 同批 vmagent 应出 vmagent、VM 单机两包，实得 %+v", dp)
	}
	if dp.Omitted["vmalert"] == "" || dp.Omitted["prometheus"] == "" {
		t.Fatalf("未部署的 vmalert / prometheus 应写明未带原因: %+v", dp.Omitted)
	}
	linkGrafanaMetrics(t, e, 43, "vmselect", "http://192.0.2.6:8481/select/0/prometheus")
	dp = e.planGrafanaDashboards(&model.OrderTargetPlan{ResolvedKeys: []string{"grafana", "vmalert", "prometheus"}}, 43)
	if dp == nil || packKeys(dp) != "vm-cluster,vmalert,prometheus" {
		t.Fatalf("集群后端应出集群形态，部署了 prometheus 才带它，实得 %+v", dp)
	}
	if dp.Omitted["vmagent"] == "" {
		t.Fatal("未部署 vmagent 应写明原因")
	}
}

// 面板 JSON：uid 前缀区分设备面板、数据源经 ${ds} 变量绑定，不写死 uid 与地址。
func TestBuildComponentDashboardJSON(t *testing.T) {
	for _, d := range []compDashboard{vmagentDashboard(), vmSingleDashboard(), vmClusterDashboard(), vmalertDashboard(), prometheusDashboard()} {
		body, err := buildComponentDashboardJSON(d)
		if err != nil {
			t.Fatalf("%s: %v", d.Key, err)
		}
		var dash map[string]any
		if err := json.Unmarshal(body, &dash); err != nil {
			t.Fatalf("%s 非合法 JSON: %v", d.Key, err)
		}
		if dash["uid"] != "mibui-comp-"+d.Key {
			t.Fatalf("%s uid=%v，应为 mibui-comp-%s", d.Key, dash["uid"], d.Key)
		}
		panels := dash["panels"].([]any)
		if len(panels) != len(d.Panels) || len(panels) == 0 {
			t.Fatalf("%s 面板数不对", d.Key)
		}
		for _, p := range panels {
			ds := p.(map[string]any)["datasource"].(map[string]any)
			if ds["uid"] != "${ds}" {
				t.Fatalf("%s 面板数据源应经 ${ds} 变量绑定，实得 %v", d.Key, ds)
			}
		}
		s := string(body)
		if strings.Contains(s, "http://") || strings.Contains(s, ":8428") {
			t.Fatalf("%s 面板不许写死地址", d.Key)
		}
		if !strings.Contains(s, `"type": "datasource"`) {
			t.Fatalf("%s 缺 datasource 模板变量", d.Key)
		}
	}
	y := platformDashboardProviderYAML("/etc/grafana/provisioning/dashboards/platform")
	if !strings.Contains(y, "folder: 平台组件") || !strings.Contains(y, "path: /etc/grafana/provisioning/dashboards/platform") {
		t.Fatalf("provider 应落文件夹「平台组件」并指向面板目录:\n%s", y)
	}
}

// 落盘：先清旧 mibui-comp-*.json 再写 provider 与面板包；docker 通道 provider 指容器内路径；
// 无数据源关联时 provisioning 步回执写明跳过、不报错。
func TestStepGrafanaProvisioningWithDashboards(t *testing.T) {
	e := &Engine{db: engineTestDB(t), cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}
	ch := &scriptedChannel{}
	ch.hashFn = func(p string) string {
		sum := sha256.Sum256(ch.puts[p])
		return hex.EncodeToString(sum[:])
	}
	plan := &model.OrderTargetPlan{ResolvedKeys: []string{"grafana", "vmagent"}}
	raw, err := e.stepGrafanaProvisioning(context.Background(), ch, plan, 42, true)
	if err != nil || !strings.Contains(string(raw), "skipped") {
		t.Fatalf("无关联应跳过并写明原因: %s err=%v", raw, err)
	}
	if len(ch.puts) != 0 {
		t.Fatal("无关联不许落任何文件")
	}
	linkGrafanaMetrics(t, e, 42, "victoria-metrics", "http://192.0.2.5:8428")
	raw, err = e.stepGrafanaProvisioning(context.Background(), ch, plan, 42, true)
	if err != nil {
		t.Fatalf("落盘失败: %v", err)
	}
	// ZV392 基线修复（同步缺陷第 4 处）：本测试原钉旧面板线文件名（mibui-platform.yaml /
	// mibui-comp-*.json），2026-11-27 同步把 PACK2 件二新面板线（grafana_provisioning.go 的
	// stepGrafanaProvisioning → grafanaPanelPack）带进树，生产步改走新线——provider=dashboards/
	// mibui.yaml、面板=dashboards/platform/<组件>.json、清理=rm -f dashboards/platform/*.json。
	// 本测试对齐在产行为（旧线 planGrafanaDashboards/stepGrafanaDashboards 仍编译在案，
	// TestPlanGrafanaDashboards / TestBuildComponentDashboardJSON 继续钉其函数级行为）。
	root := "/opt/mibui-test/etc/grafana/provisioning"
	for _, p := range []string{root + "/datasources/mibui.yaml", root + "/dashboards/mibui.yaml",
		root + "/dashboards/platform/vmagent.json", root + "/dashboards/platform/victoriametrics.json"} {
		if _, ok := ch.puts[p]; !ok {
			t.Fatalf("缺落盘文件 %s（已落 %v）", p, len(ch.puts))
		}
	}
	if !strings.Contains(string(ch.puts[root+"/dashboards/mibui.yaml"]), "path: /etc/grafana/provisioning/dashboards/platform") {
		t.Fatal("docker 通道 provider 应指向容器内面板目录")
	}
	cleaned := false
	for _, c := range ch.commands {
		if strings.Contains(c, "rm -f") && strings.Contains(c, "dashboards/platform/*.json") {
			cleaned = true
		}
	}
	if !cleaned {
		t.Fatal("落盘前应清面板目录旧 JSON（幂等、不留不再适用的包）")
	}
	if !strings.Contains(string(raw), "panel_pack") || !strings.Contains(string(raw), "dashboards") {
		t.Fatalf("回执应列出面板包构成: %s", raw)
	}
}

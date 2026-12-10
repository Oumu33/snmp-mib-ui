package deploy

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// 件⑩ grafana provisioning：无关联不生成；双关联生成两条数据源、指标为默认源。
func TestGrafanaProvisioningContent(t *testing.T) {
	db := engineTestDB(t)
	e := &Engine{db: db, cfg: EngineConfig{DeployRoot: "/opt/mibui-test"}}

	if _, _, ok := e.grafanaProvisioningContent(42); ok {
		t.Fatal("无关联时不应生成 provisioning")
	}
	links := []model.ComponentLink{
		{SourceHostID: 42, SourceComponentKey: "grafana", FieldID: "ds_metrics_url",
			TargetInstanceID: 8, TargetHostID: 42, TargetComponentKey: "victoria-metrics",
			TargetEndpoint: "192.0.2.120:8428", RenderedURL: "http://192.0.2.120:8428"},
	}
	if err := db.ReplaceLinksForField(42, "grafana", "ds_metrics_url", links); err != nil {
		t.Fatalf("写指标关联: %v", err)
	}
	content, _, ok := e.grafanaProvisioningContent(42)
	if !ok || !strings.Contains(content, "type: prometheus") || !strings.Contains(content, "url: http://192.0.2.120:8428") {
		t.Fatalf("指标 provisioning 不对: %q", content)
	}
	if strings.Contains(content, "type: loki") {
		t.Fatal("未关联日志源时不应出现 loki 数据源")
	}
	links[0].FieldID = "ds_logs_url"
	links[0].TargetComponentKey = "victoria-logs"
	links[0].RenderedURL = "http://192.0.2.120:9428"
	if err := db.ReplaceLinksForField(42, "grafana", "ds_logs_url", links); err != nil {
		t.Fatalf("写日志关联: %v", err)
	}
	content, _, ok = e.grafanaProvisioningContent(42)
	if !ok || !strings.Contains(content, "type: loki") || !strings.Contains(content, "isDefault: true") {
		t.Fatalf("双数据源 provisioning 不对: %q", content)
	}
	if got := e.grafanaProvisioningPath(); got != "/opt/mibui-test/etc/grafana/provisioning/datasources/mibui.yaml" {
		t.Fatalf("落盘路径不对: %s", got)
	}
}

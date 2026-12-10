package configgen

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

// TestParsePrometheusServerConfigFullValid 含 rule_files/alerting/storage 的
// 完整本体配置须通过（PACK3 件一回归：此前按 snmp_yml/promscrape 错尺误判不过）。
func TestParsePrometheusServerConfigFullValid(t *testing.T) {
	content := `global:
  scrape_interval: 15s
  evaluation_interval: 15s
rule_files:
  - "rules/*.yml"
alerting:
  alertmanagers:
    - static_configs:
        - targets: ["127.0.0.1:9093"]
scrape_configs:
  - job_name: prometheus
    static_configs:
      - targets: ["127.0.0.1:9090"]
storage:
  tsdb:
    retention.time: 15d
remote_write:
  - url: http://127.0.0.1:8480/insert/0/prometheus/api/v1/write
`
	if err := ValidateArtifactParse(model.GenEnginePrometheusServer, content); err != nil {
		t.Fatalf("完整本体配置应通过校验: %v", err)
	}
}

// TestParsePrometheusServerConfigBadYAML 坏 YAML 仍判败。
func TestParsePrometheusServerConfigBadYAML(t *testing.T) {
	if err := ValidateArtifactParse(model.GenEnginePrometheusServer, "global:\n  scrape_interval: [15s\n"); err == nil {
		t.Fatal("坏 YAML 应判败")
	}
}

// TestParsePrometheusServerConfigUnknownTopKey 本体外顶层字段（如 snmp 的
// modules）如实判败并带行号。
func TestParsePrometheusServerConfigUnknownTopKey(t *testing.T) {
	content := "global:\n  scrape_interval: 15s\nmodules:\n  if_mib: {}\n"
	err := ValidateArtifactParse(model.GenEnginePrometheusServer, content)
	if err == nil {
		t.Fatal("含本体外顶层字段应判败")
	}
	ve, ok := err.(*ValidationError)
	if !ok {
		t.Fatalf("应为 ValidationError: %T %v", err, err)
	}
	found := false
	for _, d := range ve.Details {
		if strings.Contains(d, "modules") && strings.Contains(d, "line 3") {
			found = true
		}
	}
	if !found {
		t.Fatalf("明细应点名字段 modules 并带行号 line 3: %v", ve.Details)
	}
}

// TestParsePrometheusServerConfigBadShape 段形态错误（scrape_configs 条目缺
// job_name）如实判败。
func TestParsePrometheusServerConfigBadShape(t *testing.T) {
	content := "scrape_configs:\n  - static_configs:\n      - targets: [\"127.0.0.1:9090\"]\n"
	if err := ValidateArtifactParse(model.GenEnginePrometheusServer, content); err == nil {
		t.Fatal("scrape_configs 缺 job_name 应判败")
	}
}

package api

import (
	"strings"
	"testing"
)

const vmagentCfg = `global:
  scrape_interval: 15s
remote_write:
  - url: http://127.0.0.1:8428/api/v1/write
scrape_configs:
  - job_name: vmagent
    static_configs:
      - targets: ["localhost:8429"]
`

func TestRewriteRemoteWriteSectionMulti(t *testing.T) {
	out, ok := rewriteRemoteWriteSection(vmagentCfg, []string{
		"http://192.0.2.120:8427/insert/0/prometheus",
		"http://192.0.2.150:8428/api/v1/write",
	})
	if !ok {
		t.Fatal("rewrite failed")
	}
	if strings.Count(out, "- url:") != 2 {
		t.Fatalf("want 2 remote_write entries, got:\n%s", out)
	}
	if !strings.Contains(out, "http://192.0.2.120:8427/insert/0/prometheus") ||
		!strings.Contains(out, "http://192.0.2.150:8428/api/v1/write") {
		t.Fatalf("urls missing:\n%s", out)
	}
	if strings.Contains(out, "127.0.0.1:8428") {
		t.Fatalf("old url remains:\n%s", out)
	}
	if !strings.Contains(out, "job_name: vmagent") {
		t.Fatalf("scrape_configs damaged:\n%s", out)
	}
}

func TestRewriteRemoteWriteSectionRestorePrior(t *testing.T) {
	linked, _ := rewriteRemoteWriteSection(vmagentCfg, []string{"http://192.0.2.120:8427/insert/0/prometheus"})
	back, ok := rewriteRemoteWriteSection(linked, []string{"http://127.0.0.1:8428/api/v1/write"})
	if !ok || back != vmagentCfg {
		t.Fatalf("restore mismatch:\n%s", back)
	}
}

func TestComposeLinkedContentCSV(t *testing.T) {
	cfg := "-storageNode=127.0.0.1:8400\n-httpListenAddr=:8480\n"
	out, ok := composeLinkedContent("vminsert", "storage_nodes", "csv", cfg,
		[]string{"192.0.2.120:8400", "192.0.2.150:8400"})
	if !ok || !strings.Contains(out, "-storageNode=192.0.2.120:8400,192.0.2.150:8400") {
		t.Fatalf("csv compose failed: %q ok=%v", out, ok)
	}
}

func TestRenderLinkURL(t *testing.T) {
	if got := renderLinkURL("http://{endpoint}/insert/0/prometheus", "192.0.2.120:8427", "192.0.2.120"); got != "http://192.0.2.120:8427/insert/0/prometheus" {
		t.Fatalf("got %s", got)
	}
	if got := renderLinkURL("{host}:8400", "192.0.2.120:8482", "192.0.2.120"); got != "192.0.2.120:8400" {
		t.Fatalf("got %s", got)
	}
}

// TestLinkSpecCategrafWriter 向导改造包：categraf/writer_url 必须已登记
// （flag 型、消费方=configgen 第二产物）且归 write 角色（集群入口守卫同面）。
func TestLinkSpecCategrafWriter(t *testing.T) {
	spec, ok := linkSpecFor("categraf", "writer_url")
	if !ok {
		t.Fatal("categraf/writer_url 未登记 linkSpec")
	}
	if spec.Multi || spec.Compose != "flag" {
		t.Fatalf("categraf writer_url 应为单选 flag 型: %+v", spec)
	}
	if _, ok := spec.Targets["victoria-metrics"]; !ok {
		t.Fatalf("categraf writer_url 应含 victoria-metrics 目标模板: %+v", spec.Targets)
	}
	if role, ok := dsRoleFor("categraf", "writer_url"); !ok || role != "write" {
		t.Fatalf("categraf/writer_url 应为 write 角色，实得 %q/%v", role, ok)
	}
	if !clusterEntryGuardField("categraf", "writer_url") {
		t.Fatal("categraf/writer_url 应进集群入口守卫面")
	}
}

func TestLinkSpecVmagentTargets(t *testing.T) {
	spec, ok := linkSpecFor("vmagent", "remote_write")
	if !ok || !spec.Multi || spec.Compose != "flag" {
		t.Fatalf("vmagent spec wrong: %+v", spec)
	}
	if _, ok := spec.Targets["vmauth"]; !ok {
		t.Fatal("vmauth must be a vmagent remote_write target")
	}
	// vmagent 字段面须标 linkable
	fields := extractWizardFields("vmagent", vmagentCfg, nil, nil)
	found := false
	for _, f := range fields {
		if f.ID == "remote_write" {
			found = f.Linkable && f.LinkMulti && f.LinkFlag
		}
	}
	if !found {
		t.Fatal("remote_write field not flagged linkable/multi/flag")
	}
}

func TestRewriteRemoteWriteSectionAppendAndRemove(t *testing.T) {
	bare := "global:\n  scrape_interval: 60s\nscrape_configs:\n  - job_name: vmagent\n"
	out, ok := rewriteRemoteWriteSection(bare, []string{"http://192.0.2.120:8427/insert/0/prometheus"})
	if !ok || !strings.Contains(out, "remote_write:\n  - url: http://192.0.2.120:8427/insert/0/prometheus") {
		t.Fatalf("append failed: %q ok=%v", out, ok)
	}
	back, ok := rewriteRemoteWriteSection(out, nil)
	if !ok || strings.Contains(back, "remote_write") || !strings.Contains(back, "job_name: vmagent") {
		t.Fatalf("remove failed: %q ok=%v", back, ok)
	}
	// 模板形态（无 remote_write 段）下字段须出面且标 linkable
	fields := extractWizardFields("vmagent", bare, nil, nil)
	found := false
	for _, f := range fields {
		if f.ID == "remote_write" {
			found = f.Linkable && f.Value == ""
		}
	}
	if !found {
		t.Fatal("absent remote_write field must surface as linkable with empty value")
	}
}

func TestLinkSpecGrafanaDatasource(t *testing.T) {
	m, ok := linkSpecFor("grafana", "ds_metrics_url")
	if !ok || m.Multi || m.Compose != "flag" || m.Preferred != "vmauth" {
		t.Fatalf("grafana ds_metrics_url spec wrong: %+v", m)
	}
	for _, k := range []string{"vmauth", "vmselect", "victoria-metrics"} {
		if _, ok := m.Targets[k]; !ok {
			t.Fatalf("ds_metrics_url missing target %s", k)
		}
	}
	l, ok := linkSpecFor("grafana", "ds_logs_url")
	if !ok || l.Compose != "flag" {
		t.Fatalf("grafana ds_logs_url spec wrong: %+v", l)
	}
	for _, k := range []string{"victoria-logs", "loki"} {
		if _, ok := l.Targets[k]; !ok {
			t.Fatalf("ds_logs_url missing target %s", k)
		}
	}
	// grafana.ini 内容里没有 url 行时，两字段仍须缺席出面且标 linkable/flag
	ini := "[server]\nhttp_port = 3000\n[paths]\ndata = /var/lib/grafana\nlogs = /var/log/grafana\n"
	fields := extractWizardFields("grafana", ini, nil, nil)
	seen := map[string]bool{}
	for _, f := range fields {
		if f.ID == "ds_metrics_url" || f.ID == "ds_logs_url" {
			if !f.Linkable || !f.LinkFlag {
				t.Fatalf("field %s not linkable/flag: %+v", f.ID, f)
			}
			seen[f.ID] = true
		}
	}
	if !seen["ds_metrics_url"] || !seen["ds_logs_url"] {
		t.Fatalf("grafana ds fields missing from panel fields: %v", seen)
	}
}

// TestComposeLinkedContentAbsentFieldPasses 向导改造包（2026-12-05）：Compose=single
// 字段在当前内容里真缺席时（telegraf pull 形态无 url 行）关联保存不被内容改写
// 拦下——内容原样返回、关联行即状态；在场时正常改写。
func TestComposeLinkedContentAbsentFieldPasses(t *testing.T) {
	pull := "[agent]\n  interval = \"120s\"\n[[outputs.prometheus_client]]\n  listen = \":9273\"\n"
	out, ok := composeLinkedContent("telegraf", "output_url", "single", pull, []string{"http://192.0.2.120:8428/api/v1/write"})
	if !ok || out != pull {
		t.Fatalf("absent field should pass through unchanged: ok=%v out=%q", ok, out)
	}
	push := "[[outputs.http]]\n  url = \"http://old:8428/api/v1/write\"\n"
	out, ok = composeLinkedContent("telegraf", "output_url", "single", push, []string{"http://192.0.2.120:8428/api/v1/write"})
	if !ok || !strings.Contains(out, "url = \"http://192.0.2.120:8428/api/v1/write\"") {
		t.Fatalf("present field should be rewritten: ok=%v out=%q", ok, out)
	}
}

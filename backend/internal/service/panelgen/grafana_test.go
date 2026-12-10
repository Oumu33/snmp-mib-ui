package panelgen

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSchemaForVersion(t *testing.T) {
	cases := map[string]int{"8.5.0": 30, "9.4.7": 36, "10.2.3": 38, "11.1.0": 39, "12.0.1": 41, "13.0.0": 41, "": 30}
	for v, want := range cases {
		if got := SchemaForVersion(v); got != want {
			t.Fatalf("version %q schema=%d want %d", v, got, want)
		}
	}
}

func TestBuildDashboardShape(t *testing.T) {
	specs := []*PanelSpec{}
	for _, s := range []string{"ifHCInOctets", "ifOperStatus", "sysUpTime"} {
		p, err := BuildPanel(s, 7, 120)
		if err != nil {
			t.Fatal(err)
		}
		specs = append(specs, p)
	}
	d := BuildDashboard("设备 7 面板", "mibui-dev-7-if", "ds-uid-1", 38, specs)
	panels := d["panels"].([]any)
	if len(panels) != 3 {
		t.Fatalf("面板数 %d want 3", len(panels))
	}
	for i, raw := range panels {
		p := raw.(map[string]any)
		ds := p["datasource"].(map[string]any)
		if ds["uid"] != "ds-uid-1" {
			t.Fatalf("第 %d 张面板数据源未按 UID 绑定：%v", i+1, ds)
		}
	}
	// 状态面板＝状态表＋状态列色块（P0-3 定版）：按名映射着色＋色块单元格
	status := panels[1].(map[string]any)
	if status["type"] != "table" {
		t.Fatalf("状态面板类型应为 table（色块列），got %v", status["type"])
	}
	fc := status["fieldConfig"].(map[string]any)
	def := fc["defaults"].(map[string]any)
	maps, ok := def["mappings"].([]any)
	if !ok || len(maps) != 1 {
		t.Fatalf("状态色块缺按名 value mappings: %v", def["mappings"])
	}
	mopts := maps[0].(map[string]any)["options"].(map[string]any)
	if got := mopts["down"].(map[string]any)["color"]; got != "red" {
		t.Fatalf("down 应映射红色，got %v", got)
	}
	if got := mopts["up"].(map[string]any)["color"]; got != "green" {
		t.Fatalf("up 应映射绿色，got %v", got)
	}
	// 色块机制在 defaults：custom.cellOptions=color-background＋单步透明阈值兜底
	cust := def["custom"].(map[string]any)["cellOptions"].(map[string]any)
	if cust["type"] != "color-background" {
		t.Fatalf("状态表应带 color-background 单元格：%v", cust)
	}
	steps := def["thresholds"].(map[string]any)["steps"].([]any)
	if len(steps) != 1 || steps[0].(map[string]any)["color"] != "transparent" {
		t.Fatalf("状态表阈值应为单步透明兜底（防其他列误着色）：%v", steps)
	}
	// 流量面板图例只许索引短名（图例长串缺陷回归哨）
	traffic := panels[0].(map[string]any)
	tg := traffic["targets"].([]any)[0].(map[string]any)
	if tg["legendFormat"] != "{{ifName}}" {
		t.Fatalf("流量图例应为短名 {{ifName}}，got %v", tg["legendFormat"])
	}
}

// fakeGrafana 内存版 Grafana API：health/datasources/dashboards 三件。
type fakeGrafana struct {
	dash      map[string]any
	dropPanel bool // 回读时少给一张面板，制造面板数不一致
}

func (f *fakeGrafana) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"version": "11.1.0"})
	})
	mux.HandleFunc("/api/datasources/uid/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "good-ds") {
			_ = json.NewEncoder(w).Encode(map[string]any{"uid": "good-ds"})
			return
		}
		http.NotFound(w, r)
	})
	mux.HandleFunc("/api/dashboards/db", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Dashboard map[string]any `json:"dashboard"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.dash = req.Dashboard
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success"})
	})
	mux.HandleFunc("/api/dashboards/uid/", func(w http.ResponseWriter, r *http.Request) {
		if f.dash == nil {
			http.NotFound(w, r)
			return
		}
		d := f.dash
		if f.dropPanel {
			cp := map[string]any{}
			for k, v := range f.dash {
				cp[k] = v
			}
			cp["panels"] = f.dash["panels"].([]any)[:1]
			d = cp
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"dashboard": d})
	})
	return mux
}

func TestUpsertAndVerifyRoundtrip(t *testing.T) {
	f := &fakeGrafana{}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	g := &GrafanaClient{Base: srv.URL, Auth: "Bearer test"}
	ctx := context.Background()

	ver, err := g.Version(ctx)
	if err != nil || ver != "11.1.0" {
		t.Fatalf("版本探测失败：%v %q", err, ver)
	}
	if err := g.DatasourceExists(ctx, "good-ds"); err != nil {
		t.Fatalf("存在的数据源应通过：%v", err)
	}
	if err := g.DatasourceExists(ctx, "missing"); err == nil {
		t.Fatalf("不存在的数据源应报错")
	}
	specs := []*PanelSpec{}
	for _, s := range []string{"ifHCInOctets", "ifHCOutOctets"} {
		p, _ := BuildPanel(s, 7, 120)
		specs = append(specs, p)
	}
	dash := BuildDashboard("t", "mibui-dev-7-if", "good-ds", SchemaForVersion(ver), specs)
	uid, err := g.UpsertAndVerify(ctx, dash, len(specs), "good-ds")
	if err != nil || uid != "mibui-dev-7-if" {
		t.Fatalf("下发回读应成功：uid=%q err=%v", uid, err)
	}
	// 回读面板数不一致（fake 回读时少给一张）必须判失败。
	f.dropPanel = true
	if _, err := g.UpsertAndVerify(ctx, dash, len(specs), "good-ds"); err == nil || !strings.Contains(err.Error(), "面板数") {
		t.Fatalf("面板数不一致应判失败，got %v", err)
	}
	f.dropPanel = false
}

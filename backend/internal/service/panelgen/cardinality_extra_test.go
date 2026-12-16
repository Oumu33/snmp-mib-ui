package panelgen

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

//  #5：GaugeSeries 序列超阈（>20）必须分流为聚合卡＋TopN 趋势＋清单表，
// 不许全实例同图；未超阈/非 GaugeSeries/计数未知一律原样。
func TestSplitByCardinality(t *testing.T) {
	mk := func() *PanelSpec {
		return &PanelSpec{
			Symbol: "hwEntityOpticalTxPower", Title: "光模块发送功率",
			Kind: KindGaugeSeries, Unit: "dBm", IndexLabel: "entPhysicalName",
			PromQL: `hwEntityOpticalTxPower{device_id="15"} / 100`,
		}
	}
	// 未超阈：原样
	if got := SplitByCardinality(mk(), 20); len(got) != 1 || got[0].Kind != KindGaugeSeries {
		t.Fatalf("n=20 应原样单图，得 %d 张", len(got))
	}
	// 计数未知：原样
	if got := SplitByCardinality(mk(), 0); len(got) != 1 {
		t.Fatalf("n=0 应原样，得 %d 张", len(got))
	}
	// 非 GaugeSeries：原样
	sc := mk()
	sc.Kind = KindGaugeScalar
	if got := SplitByCardinality(sc, 99); len(got) != 1 || got[0].Kind != KindGaugeScalar {
		t.Fatal("标量不应分流")
	}
	// 超阈（22）：三件齐
	got := SplitByCardinality(mk(), 22)
	if len(got) != 3 {
		t.Fatalf("n=22 应分流 3 张，得 %d", len(got))
	}
	agg, topn, list := got[0], got[1], got[2]
	if agg.Kind != KindGaugeScalar || !strings.HasPrefix(agg.PromQL, "avg(") {
		t.Errorf("聚合卡形态错：kind=%s promql=%s", agg.Kind, agg.PromQL)
	}
	if topn.Kind != KindGaugeSeries || !strings.HasPrefix(topn.PromQL, "topk(20, ") {
		t.Errorf("TopN 趋势形态错：kind=%s promql=%s", topn.Kind, topn.PromQL)
	}
	if list.Kind != KindTable || !strings.HasPrefix(list.PromQL, "sort_desc(") {
		t.Errorf("清单表形态错：kind=%s promql=%s", list.Kind, list.PromQL)
	}
	if list.LinkField != "entPhysicalName" {
		t.Errorf("清单下钻列应为索引列 entPhysicalName，得 %q", list.LinkField)
	}
	// 原 spec 不被改动（值拷贝语义）
	orig := mk()
	_ = SplitByCardinality(orig, 30)
	if orig.Kind != KindGaugeSeries || strings.Contains(orig.PromQL, "topk") {
		t.Error("SplitByCardinality 不应改动入参 spec")
	}
}

// 分流件带尺寸 → BuildDashboard 启用分组行布局 → 回读条目数（行+面板）
// 大于面板数。UpsertAndVerify 必须只数真面板（ #5 活验实证：
// 设备 32 光功率下发曾被「回读 6 与生成 3 不一致」误判失败）。
func TestSplitDispatchVerifiesAgainstGroupedDashboard(t *testing.T) {
	base, err := BuildPanel("hwEntityOpticalTxPower", 32, 300)
	if err != nil {
		t.Fatalf("BuildPanel: %v", err)
	}
	parts := SplitByCardinality(base, 54)
	if len(parts) != 3 {
		t.Fatalf("应分流 3 件，got %d", len(parts))
	}
	f := &fakeGrafana{}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	g := &GrafanaClient{Base: srv.URL, Auth: "Bearer <redacted>"}
	dash := BuildDashboard("t", "mibui-dev-32-panels", "good-ds", SchemaForVersion("11.1.0"), parts)
	uid, err := g.UpsertAndVerify(context.Background(), dash, len(parts), "good-ds")
	if err != nil || uid != "mibui-dev-32-panels" {
		t.Fatalf("分组布局下发回读应成功：uid=%q err=%v", uid, err)
	}
}

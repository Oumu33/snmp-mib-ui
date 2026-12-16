package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

//  状态集传播（compose 层）：panelgen 映射登记 StateSet 的指标（hh3cDevMFanStatus）
// 勾选后 PanelDef 带 state_set 与状态集三片语义；非状态集枚举（connUnitStatus）对照零变化。
func TestPanelBuilderComposeStateSet(t *testing.T) {
	vm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/v1/label/"):
			_, _ = w.Write([]byte(`{"status":"success","data":[]}`))
		case r.URL.Path == "/api/v1/query":
			q := r.URL.Query().Get("query")
			res := []map[string]any{}
			add := func(labels map[string]string, v string) {
				lb := map[string]any{}
				for k, v2 := range labels {
					lb[k] = v2
				}
				res = append(res, map[string]any{"metric": lb, "value": []any{1700000000, v}})
			}
			if strings.Contains(q, "hh3cDevMFanStatus") {
				// 4 风扇×4 状态=16 条指示序列（ 实测形态）；16>8 落聚合三片
				for fan := 1; fan <= 4; fan++ {
					for _, st := range []string{"active", "deactive", "not-install", "unsupport"} {
						add(map[string]string{
							"__name__":          "hh3cDevMFanStatus",
							"device_id":         "1",
							"hh3cDevMFanNum":    fmt.Sprintf("%d", fan),
							"hh3cDevMFanStatus": st,
						}, "1")
					}
				}
			}
			if strings.Contains(q, "connUnitStatus") {
				for i := 0; i < 12; i++ {
					add(map[string]string{
						"__name__":     "connUnitStatus",
						"device_id":    "1",
						"conn_unit_id": fmt.Sprintf("%d", i),
					}, "3")
				}
			}
			b, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": res}})
			_, _ = w.Write(b)
		case r.URL.Path == "/api/v1/query_range":
			res := []map[string]any{}
			for i := 0; i < 16; i++ {
				res = append(res, map[string]any{
					"metric": map[string]any{"__name__": "x", "device_id": "1"},
					"values": [][]any{{1700000000, "1"}, {1700000060, "1"}},
				})
			}
			b, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": res}})
			_, _ = w.Write(b)
		default:
			http.NotFound(w, r)
		}
	}))
	defer vm.Close()
	s, dsID := pbTestServer(t, vm.URL)
	body := `{"datasource_id":` + pbItoa(dsID) + `,
		"objects":[{"kind":"device","id":1},{"kind":"device","id":2}],
		"picks":[{"source":"snmp","metric":"hh3cDevMFanStatus"},{"source":"snmp","metric":"connUnitStatus"}]}`
	out := pbCall(t, s.handlePanelBuilderCompose, body)
	panels := out["data"].(map[string]any)["panels"].([]any)
	if len(panels) != 6 {
		t.Fatalf("应 6 张（状态集聚合三片＋对照三片），得 %d", len(panels))
	}
	byPart := map[string]map[string]any{}
	for _, raw := range panels[:3] {
		pm := raw.(map[string]any)
		byPart[pm["part"].(string)] = pm
	}
	// ① 传播：三片全部 state_set=true（PanelDef 序列化 state_set 键随定义与下发走）
	for part, pm := range byPart {
		if pm["state_set"] != true {
			t.Errorf("状态集 %s 面板应带 state_set=true: %v", part, pm["state_set"])
		}
		if pm["symbol"] != "hh3cDevMFanStatus" {
			t.Errorf("状态集 %s 面板应带 symbol（状态列名）: %v", part, pm["symbol"])
		}
	}
	// ② 异常数卡：按「当前状态≠正常态对象数」口径现拼（按名负则过滤＋==1＋or vector(0) 兜底）
	agg := byPart["agg"]
	wantAgg := `count(hh3cDevMFanStatus{device_id=~"1|2",hh3cDevMFanStatus!~"active"} == 1) or vector(0)`
	if agg["promql"] != wantAgg {
		t.Errorf("状态集异常数形态不符:\n got  %v\n want %s", agg["promql"], wantAgg)
	}
	// ③ 清单：逐字沿用 ==1 过滤后的当前状态行全量表达式（活验口径不许动，对象标签补名）；
	// 状态墙：折算枚举值表达式——逐登记状态一项精确匹配项乘枚举值、or 并集，
	// 未登记状态无项（墙上不生成序列），对象标签补名同包装；两片表达式就此分流。
	list := byPart["list"]
	listQ := list["promql"].(string)
	if !strings.Contains(listQ, `hh3cDevMFanStatus{device_id=~"1|2"}`) || !strings.Contains(listQ, " == 1") {
		t.Errorf("状态集清单应逐字沿用 ==1 全量行表达式: %s", listQ)
	}
	if !strings.Contains(listQ, "label_replace(") {
		t.Errorf("状态集清单应带对象补名: %s", listQ)
	}
	wall := byPart["wall"]
	wallQ := wall["promql"].(string)
	wantWall := `label_replace(label_replace(` +
		`(hh3cDevMFanStatus{device_id=~"1|2",hh3cDevMFanStatus="active"} == 1) * 1` +
		` or (hh3cDevMFanStatus{device_id=~"1|2",hh3cDevMFanStatus="deactive"} == 1) * 2` +
		` or (hh3cDevMFanStatus{device_id=~"1|2",hh3cDevMFanStatus="not-install"} == 1) * 3` +
		` or (hh3cDevMFanStatus{device_id=~"1|2",hh3cDevMFanStatus="unsupport"} == 1) * 4` +
		`, "obj", "dev-a", "device_id", "1"), "obj", "dev-b", "device_id", "2")`
	if wallQ != wantWall {
		t.Errorf("状态墙折算形态不符:\n got  %s\n want %s", wallQ, wantWall)
	}
	if wallQ == listQ {
		t.Error("状态墙与清单表达式应分流（墙折算枚举值、清单全量行）")
	}
	// ④ 图例钉状态名标签（图例显示「对象＋状态名」的锚；着色已改 defaults 层按枚举值承载，
	// 不再依赖行名尾词匹配）
	if !strings.Contains(wall["legend"].(string), "{{hh3cDevMFanStatus}}") {
		t.Errorf("状态墙图例应含状态名标签: %v", wall["legend"])
	}
	// ⑤ 清单索引列（organize indexByName 依据）
	if list["index_label"] != "hh3cDevMFanNum" {
		t.Errorf("状态集清单应带 index_label=hh3cDevMFanNum: %v", list["index_label"])
	}
	// 非 StateSet 对照（connUnitStatus 数值枚举，12 条 → 聚合三片）：零变化
	ctrl := map[string]map[string]any{}
	for _, raw := range panels[3:] {
		pm := raw.(map[string]any)
		ctrl[pm["part"].(string)] = pm
	}
	if len(ctrl) != 3 {
		t.Fatalf("对照应聚合三片，得 %d", len(ctrl))
	}
	for part, pm := range ctrl {
		if _, has := pm["state_set"]; has {
			t.Errorf("对照 %s 不许带 state_set 键（旧形态零回归）", part)
		}
	}
	ctrlAgg := ctrl["agg"]["promql"].(string)
	if !strings.Contains(ctrlAgg, `!= 3`) || !strings.Contains(ctrlAgg, "or vector(0)") {
		t.Errorf("对照异常数应保持普通枚举口径 count((expr) != 3) or vector(0): %s", ctrlAgg)
	}
	ctrlWall := ctrl["wall"]["promql"].(string)
	if strings.Contains(ctrlWall, " == 1") {
		t.Errorf("对照状态墙不许带 ==1 过滤（普通枚举数值序列逐字旧形态）: %s", ctrlWall)
	}
	if !strings.Contains(ctrl["wall"]["legend"].(string), "{{conn_unit_id}}") {
		t.Errorf("对照图例应保持索引标签: %v", ctrl["wall"]["legend"])
	}
}

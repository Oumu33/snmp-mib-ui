package panelgen

// hostface_test.go —— 主机面符号集共用面测试：注册表自检、表外拒绝、阈值带「禁默认涂绿」、
// 状态枚举「未知灰态兜底」、单位映射。三套符号集各自的条数与关键指标在位见
// hostface_windows_test.go / hostface_mysql_test.go / hostface_redis_test.go。

import (
	"testing"
)

func TestValidateHostFaces(t *testing.T) {
	if err := ValidateHostFaces(); err != nil {
		t.Fatalf("主机面符号集自检失败：%v", err)
	}
}

func TestHostFacesRegistered(t *testing.T) {
	want := map[HostFace]bool{FaceWindows: true, FaceMySQL: true, FaceRedis: true}
	got := map[HostFace]bool{}
	for _, f := range HostFaces() {
		got[f] = true
	}
	for f := range want {
		if !got[f] {
			t.Fatalf("采集面 %s 未注册（init 自注册失效）", f)
		}
	}
	for f := range got {
		if !want[f] {
			t.Fatalf("面 %s 未在预期清单内", f)
		}
	}
}

func TestLookupHostMiss(t *testing.T) {
	// 表外登记名一律拒绝（不生成半成品，同 SNMP 面规矩）
	if _, ok := LookupHost(FaceWindows, "not_a_symbol"); ok {
		t.Fatalf("表外登记名应拒绝")
	}
	if _, ok := LookupHost("nosuchface", "cpu_used_pct"); ok {
		t.Fatalf("未知面应拒绝")
	}
	if _, err := BuildHostPanel(FaceWindows, "not_a_symbol", 7, 120); err == nil {
		t.Fatalf("表外登记名应拒绝生成")
	}
}

// TestHostStatusNoDefaultGreen 红线测试：全部状态类条目——
// 枚举显式登记、未登记值显「未知」灰态、着色只来自登记名映射（running/yes/up→绿，
// not_running/no/down/stopped→红），不存在「默认涂绿」路径。
func TestHostStatusNoDefaultGreen(t *testing.T) {
	for _, face := range HostFaces() {
		for _, s := range HostSymbols(face) {
			if s.Form != HostFormStatus {
				continue
			}
			if len(s.Enum) == 0 {
				t.Fatalf("%s 面 %s 状态条目缺枚举表", face, s.Name)
			}
			// 未登记值 → 「未知」＋灰（禁涂绿）
			if got := s.EnumName(42); got != "未知" {
				t.Fatalf("%s 面 %s 未登记值应显「未知」，got %s", face, s.Name, got)
			}
			if got := s.EnumColor(42); got != "gray" {
				t.Fatalf("%s 面 %s 未登记值应为灰态，got %s", face, s.Name, got)
			}
			// 登记值着色逐值断言：绿只允许出现在 running/yes/up 语义上
			for v, name := range s.Enum {
				want := hostEnumColor(name)
				if got := s.EnumColor(float64(v)); got != want {
					t.Fatalf("%s 面 %s 枚举值 %d（%s）着色 %s 与映射 %s 不符", face, s.Name, v, name, got, want)
				}
				if want == "green" && name != "running" && name != "yes" && name != "up" {
					t.Fatalf("%s 面 %s 枚举名 %s 不得映射为绿（禁默认涂绿）", face, s.Name, name)
				}
			}
			// 0/1 布尔形态：1 为运行态（绿）、0 必须显式为红（不许灰绿兜底）
			if _, ok := s.Enum[1]; ok {
				if s.EnumColor(1) != "green" {
					t.Fatalf("%s 面 %s 值 1 应显式为运行态绿", face, s.Name)
				}
			}
			if _, ok := s.Enum[0]; ok {
				if s.EnumColor(0) != "red" {
					t.Fatalf("%s 面 %s 值 0 应显式为红（状态类不许默认涂绿/涂灰）", face, s.Name)
				}
			}
		}
	}
}

// TestHostThresholdStepsNoGreen 红线测试：数值阈值带基线不预涂绿——
// above：灰→琥珀→红；below：红→琥珀→灰（无 crit 时黄→灰）。任何阈值带不得出现绿。
func TestHostThresholdStepsNoGreen(t *testing.T) {
	above := &HostThreshold{Warn: 80, Crit: ptrF64(90), Dir: ThresholdAbove}
	steps := hostThresholdSteps(above)
	if len(steps) != 3 {
		t.Fatalf("above 三档应得 3 段，got %d", len(steps))
	}
	wantColors := []string{"gray", "yellow", "red"}
	for i, st := range steps {
		m := st.(map[string]any)
		if m["color"] != wantColors[i] {
			t.Fatalf("above 第 %d 段应为 %s，got %v", i, wantColors[i], m["color"])
		}
	}
	if v := steps[1].(map[string]any)["value"]; v != float64(80) {
		t.Fatalf("above warn 分界应为 80，got %v", v)
	}
	if v := steps[2].(map[string]any)["value"]; v != float64(90) {
		t.Fatalf("above crit 分界应为 90，got %v", v)
	}

	below := &HostThreshold{Warn: 95, Crit: ptrF64(90), Dir: ThresholdBelow}
	steps = hostThresholdSteps(below)
	wantColors = []string{"red", "yellow", "gray"}
	for i, st := range steps {
		m := st.(map[string]any)
		if m["color"] != wantColors[i] {
			t.Fatalf("below 第 %d 段应为 %s，got %v", i, wantColors[i], m["color"])
		}
	}
	if v := steps[2].(map[string]any)["value"]; v != float64(95) {
		t.Fatalf("below warn 分界应为 95，got %v", v)
	}

	belowNoCrit := &HostThreshold{Warn: 90, Dir: ThresholdBelow}
	steps = hostThresholdSteps(belowNoCrit)
	if len(steps) != 2 {
		t.Fatalf("below 无 crit 应得 2 段，got %d", len(steps))
	}
	aboveNoCrit := &HostThreshold{Warn: 90, Dir: ThresholdAbove}
	steps = hostThresholdSteps(aboveNoCrit)
	if len(steps) != 2 {
		t.Fatalf("above 无 crit 应得 2 段，got %d", len(steps))
	}

	// 全部颜色白名单：无绿（红线）
	for _, st := range hostThresholdSteps(above) {
		if st.(map[string]any)["color"] == "green" {
			t.Fatalf("阈值带出现绿色（禁默认涂绿）")
		}
	}
}

// TestHostSymbolsSourced 每条符号的指标名出处与注记必须齐全（无据不编造的机器判据）。
func TestHostSymbolsSourced(t *testing.T) {
	for _, face := range HostFaces() {
		for _, s := range HostSymbols(face) {
			if s.Source == "" {
				t.Fatalf("%s 面 %s 缺指标名出处", face, s.Name)
			}
			if s.Note == "" {
				t.Fatalf("%s 面 %s 缺口径注记", face, s.Name)
			}
			if s.Semantic == "" || s.SemanticEN == "" {
				t.Fatalf("%s 面 %s 语义名中英双轨不全", face, s.Name)
			}
			if !s.Verified {
				t.Fatalf("%s 面 %s 未核对官方指标集（未核对条目不得入册）", face, s.Name)
			}
		}
	}
}

// TestBuildHostPanelPromQLWindow rate() 窗口随采集间隔推导（复用既有 RateWindow 口径）。
func TestBuildHostPanelPromQLWindow(t *testing.T) {
	cases := []struct {
		interval int
		want     string
	}{
		{120, `rate(windows_net_bytes_received_total{device_id="7"}[8m]) * 8`},
		{60, `rate(windows_net_bytes_received_total{device_id="7"}[4m]) * 8`},
		{300, `rate(windows_net_bytes_received_total{device_id="7"}[15m]) * 8`},
		{0, `rate(windows_net_bytes_received_total{device_id="7"}[8m]) * 8`}, // 缺省按平台 120s 档
	}
	for _, c := range cases {
		p, err := BuildHostPanel(FaceWindows, "net_in_bps", 7, c.interval)
		if err != nil {
			t.Fatalf("net_in_bps 生成失败：%v", err)
		}
		if p.PromQL != c.want {
			t.Fatalf("窗口推导不符（间隔 %d）：\n got %s\nwant %s", c.interval, p.PromQL, c.want)
		}
	}
}

func TestHostfaceUnitMapping(t *testing.T) {
	cases := map[string]string{
		"percent": "percent", "bps": "bps", "Bps": "Bps", "bytes": "bytes",
		"s": "s", "ops": "ops", "short": "short",
		"unknown_unit": "short",
	}
	for in, want := range cases {
		if got := hostfaceUnit(in); got != want {
			t.Fatalf("单位映射 %s → %s，want %s", in, got, want)
		}
	}
}

func TestHostFormGrafanaType(t *testing.T) {
	cases := map[HostForm]string{
		HostFormTrend: "timeseries", HostFormScalar: "stat", HostFormStatus: "table",
	}
	for f, want := range cases {
		if got := f.GrafanaPanelType(); got != want {
			t.Fatalf("图型 %s → %s，want %s", f, got, want)
		}
	}
}

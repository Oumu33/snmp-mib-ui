package panelgen

import (
	"strings"
	"testing"
)

func TestValidateTable(t *testing.T) {
	if err := ValidateTable(); err != nil {
		t.Fatalf("映射表自检失败：%v", err)
	}
}

func TestBuildPanelRefusals(t *testing.T) {
	// 表外 OID
	if _, err := BuildPanel("ifInOctets", 7, 120); err == nil || !strings.Contains(err.Error(), "不在面板映射表") {
		t.Fatalf("表外 OID 应拒绝，got %v", err)
	}
	// hrProcessorLoad 已于 2026-11-27 验真翻 true（P0-4），应可建面板
	if _, err := BuildPanel("hrProcessorLoad", 7, 120); err != nil {
		t.Fatalf("hrProcessorLoad 已验真应可建面板，got %v", err)
	}
	// 隐藏依赖项
	if _, err := BuildPanel("hrStorageSize", 7, 120); err == nil || !strings.Contains(err.Error(), "不单独生成面板") {
		t.Fatalf("隐藏项应拒绝，got %v", err)
	}
	// P1-7 复合操作数同为隐藏依赖项，不单独出图
	for _, sym := range []string{"cempMemPoolUsed", "cempMemPoolFree", "ruijieFiberRXpowerDecimalpart"} {
		if _, err := BuildPanel(sym, 7, 120); err == nil || !strings.Contains(err.Error(), "不单独生成面板") {
			t.Fatalf("复合操作数 %s 应拒绝单独生成，got %v", sym, err)
		}
	}
}

func TestBuildPanelPromQL(t *testing.T) {
	cases := []struct {
		symbol   string
		interval int
		want     string
	}{
		{"ifHCInOctets", 120, `rate(ifHCInOctets{device_id="7"}[8m]) * 8`},
		{"ifHCOutOctets", 60, `rate(ifHCOutOctets{device_id="7"}[4m]) * 8`},
		{"ifInErrors", 300, `rate(ifInErrors{device_id="7"}[15m])`},
		{"ifOperStatus", 120, `ifOperStatus{device_id="7"} == 1`}, // 状态集形态：只取当前状态行，呈现走状态表色块（P0-3）
		{"ifHighSpeed", 120, `ifHighSpeed{device_id="7"}`},
		{"sysUpTime", 120, `max(sysUpTime{device_id="7"} / 100)`}, // 一卡一值：max 收敛单值（P0-3）
		{"hrStorageUsed", 120, `(hrStorageUsed{device_id="7",hrStorageType="1.3.6.1.2.1.25.2.1.2"} / hrStorageSize{device_id="7",hrStorageType="1.3.6.1.2.1.25.2.1.2"} * 100) and (hrStorageSize{device_id="7",hrStorageType="1.3.6.1.2.1.25.2.1.2"} > 0)`},
		// P1-7 复合机制：ratio_sum_pct（Used/(Used+Free)）与 decimal_pair（整数+符号×小数/100）
		{"cempMemPoolUtilization", 120, `(cempMemPoolUsed{device_id="7"} / (cempMemPoolUsed{device_id="7"} + cempMemPoolFree{device_id="7"}) * 100) and ((cempMemPoolUsed{device_id="7"} + cempMemPoolFree{device_id="7"}) > 0)`},
		{"ruijieFiberRxPower", 120, `ruijieFiberRXpowerIntegerpart{device_id="7"} + ((ruijieFiberRXpowerIntegerpart{device_id="7"} >= bool 0) * 2 - 1) * (ruijieFiberRXpowerDecimalpart{device_id="7"} / 100)`},
		{"ruijieFiberTxPower", 120, `ruijieFiberTXpowerIntegerpart{device_id="7"} + ((ruijieFiberTXpowerIntegerpart{device_id="7"} >= bool 0) * 2 - 1) * (ruijieFiberTXpowerDecimalpart{device_id="7"} / 100)`},
	}
	for _, c := range cases {
		p, err := BuildPanel(c.symbol, 7, c.interval)
		if err != nil {
			t.Fatalf("%s 生成失败：%v", c.symbol, err)
		}
		if p.PromQL != c.want {
			t.Fatalf("%s PromQL 不符：\n got %s\nwant %s", c.symbol, p.PromQL, c.want)
		}
	}
}

func TestRateWindowClamp(t *testing.T) {
	if got := RateWindow(0); got != 480 {
		t.Fatalf("缺省间隔应推导 480，got %d", got)
	}
	if got := RateWindow(5); got != 60 {
		t.Fatalf("下限钳制 60，got %d", got)
	}
	if got := RateWindow(600); got != 900 {
		t.Fatalf("上限钳制 900，got %d", got)
	}
}

func TestEnumNameFallback(t *testing.T) {
	m, _ := Lookup("ifOperStatus")
	if m.EnumName(2) != "down" {
		t.Fatalf("登记值应回 down，got %s", m.EnumName(2))
	}
	if m.EnumName(99) != "未知" {
		t.Fatalf("未登记值应回 未知，got %s", m.EnumName(99))
	}
}

func TestRatioRegistration(t *testing.T) {
	m, ok := Lookup("hrStorageUsed")
	if !ok || m.RatioPeer != "hrStorageSize" || !strings.Contains(m.RatioFilter, "hrStorageType") {
		t.Fatalf("ratio 条目登记不全：%+v", m)
	}
	if !m.Verified {
		t.Fatalf("hrStorageUsed 应已 walk 验真（2026-11-21 net-snmp 真机）")
	}
}

func TestProbeSymbolsComposite(t *testing.T) {
	cases := map[string][]string{
		"cempMemPoolUtilization": {"cempMemPoolUsed", "cempMemPoolFree"},
		"ruijieFiberRxPower":     {"ruijieFiberRXpowerIntegerpart", "ruijieFiberRXpowerDecimalpart"},
		"hrStorageUsed":          {"hrStorageUsed", "hrStorageSize"},
		"ifHCInOctets":           {"ifHCInOctets"},
	}
	for sym, want := range cases {
		m, ok := Lookup(sym)
		if !ok {
			t.Fatalf("%s 不在册", sym)
		}
		got := m.ProbeSymbols()
		if len(got) != len(want) {
			t.Fatalf("%s 探活符号集不符: got %v want %v", sym, got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s 探活符号集不符: got %v want %v", sym, got, want)
			}
		}
	}
}

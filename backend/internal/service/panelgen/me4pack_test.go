// me4pack_test.go —— ME4 单机页默认面板集配方测试（→ 原文验真转正）：
// 配方↔映射表一致性（符号在册/Kind/IndexLabel 一致/状态条目枚举齐）、
// 验真状态（全组官方原文逐弧已核 Verified=true——生成闸放行口径与其它已验真品牌包一致；
// 闸的拒绝行为经临时翻位负例保留覆盖）、
// 生成放行（验真后逐张走 BuildPanel 同一闸全量生成）、
// PromQL 形态（单对象/行对象拼名与状态判型落点）、
// 枚举兜底（未登记值「未知」灰态——禁涂绿）。
package panelgen

import (
	"strings"
	"testing"
)

// TestME4RecipeRegistered 配方条目与映射表逐条一致（同结构落码）。
func TestME4RecipeRegistered(t *testing.T) {
	if err := ValidateTable(); err != nil {
		t.Fatalf("映射表自检失败（含 ME4 行）：%v", err)
	}
	// ME4 connUnit 系在册条数（合入主线后映射表已扩至全品牌，不再钉全局总数——
	// 收回合并适配 2026-11-29：座位基线表仅 18 条，主线口径以 FCMGMT-MIB 计数为准）
	me4Rows := 0
	for _, m := range Mappings {
		if m.MIB == "FCMGMT-MIB" {
			me4Rows++
		}
	}
	if me4Rows != 7 {
		t.Fatalf("ME4 映射行数=%d，应 7（connUnit 系）", me4Rows)
	}
	for _, it := range ME4Recipe() {
		m, ok := Lookup(it.Symbol)
		if !ok {
			t.Fatalf("配方符号 %s 不在映射表", it.Symbol)
		}
		if m.MIB != "FCMGMT-MIB" {
			t.Fatalf("%s MIB=%s，应 FCGMT-MIB", it.Symbol, m.MIB)
		}
		if m.Kind != it.Kind {
			t.Fatalf("%s Kind=%s 与配方 %s 不一致", it.Symbol, m.Kind, it.Kind)
		}
		if m.IndexLabel != it.IndexLabel {
			t.Fatalf("%s IndexLabel=%q 与配方 %q 不一致", it.Symbol, m.IndexLabel, it.IndexLabel)
		}
		//  转正：官方原文逐弧已核翻 Verified=true（生成闸放行口径与其它已验真品牌包一致）
		if !m.Verified {
			t.Fatalf("%s Verified=false—— 官方原文逐弧已核后应转正（禁把已核写成待核）", it.Symbol)
		}
		if !strings.Contains(m.Note, "官方原文已核") {
			t.Fatalf("%s Note 缺官方原文已核标注（ 验真依据）", it.Symbol)
		}
		if !strings.Contains(m.Note, "实机 walk 终验保留") {
			t.Fatalf("%s Note 缺实机 walk 终验保留标注（转正≠终验完成）", it.Symbol)
		}
		if m.Kind == KindStatus && len(m.Enum) == 0 {
			t.Fatalf("%s 状态条目缺枚举表（禁默认涂绿）", it.Symbol)
		}
	}
	// 拼名标签口径：单元行/端口行/传感器行各用登记标签
	wantLabel := map[string]string{
		"connUnitStatus": "conn_unit_id", "connUnitState": "conn_unit_id", "connUnitUpTime": "conn_unit_id",
		"connUnitPortStatus": "me4_port", "connUnitPortState": "me4_port", "connUnitPortSpeed": "me4_port",
		"connUnitSensorStatus": "me4_sensor",
	}
	for sym, label := range wantLabel {
		m, _ := Lookup(sym)
		if m.IndexLabel != label {
			t.Fatalf("%s 拼名标签=%q，应 %q", sym, m.IndexLabel, label)
		}
	}
}

// TestME4PendingSlotNoSymbol 温度数值面板占位：不登记符号（标准表无数值列，禁臆造）。
func TestME4PendingSlotNoSymbol(t *testing.T) {
	slots := Me4PendingSlots
	if len(slots) != 1 {
		t.Fatalf("占位条目数=%d，应 1（传感器温度）", len(slots))
	}
	for _, s := range slots {
		if s.Symbol != "" {
			t.Fatalf("占位条目禁带符号（不臆造数值列）：%q", s.Symbol)
		}
		if _, ok := Lookup("connUnitSensorMessage"); ok {
			t.Fatalf("文本列 connUnitSensorMessage 禁登记为出图符号")
		}
		if _, ok := Lookup("connUnitSensorValue"); ok {
			t.Fatalf("禁臆造 connUnitSensorValue 数值符号（标准表无此列）")
		}
		if !strings.Contains(s.Note, "无数值读数列") {
			t.Fatalf("占位注记缺诚实边界说明：%s", s.Note)
		}
	}
}

// TestME4BuildAfterVerify 生成闸放行（ 转正后）：全组 Verified=true——
// 按配方序逐张生成、零错误、零跳单（口径与其它已验真品牌包一致）。
func TestME4BuildAfterVerify(t *testing.T) {
	specs, errs := ME4BuildDefaultPanels(7, 120)
	recipe := ME4Recipe()
	if len(errs) != 0 {
		t.Fatalf("转正后配方生成应零错误，得 %d 个：%v", len(errs), errs)
	}
	if len(specs) != len(recipe) {
		t.Fatalf("生成面板数=%d，应与配方条目数 %d 一一对应", len(specs), len(recipe))
	}
	for i, p := range specs {
		if p == nil {
			t.Fatalf("配方第 %d 张（%s）生成 nil", i, recipe[i].Symbol)
		}
		if p.Symbol != recipe[i].Symbol {
			t.Fatalf("生成序漂移：第 %d 张 %s，应 %s（配方序定版）", i, p.Symbol, recipe[i].Symbol)
		}
	}
}

// TestME4BuildRefusesUnverified 生成闸负例（翻位还原不改共享表状态）：临时翻回
// Verified=false 后逐张拒绝、零半成品——闸语义与其它未验真条目同一把尺。
func TestME4BuildRefusesUnverified(t *testing.T) {
	restore := flipME4Unverified(t)
	defer restore()

	specs, errs := ME4BuildDefaultPanels(7, 120)
	if len(specs) != 0 {
		t.Fatalf("未验真组应零面板，得 %d 张", len(specs))
	}
	recipe := ME4Recipe()
	if len(errs) != len(recipe) {
		t.Fatalf("拒绝错误数=%d，应与配方条目数 %d 一一对应", len(errs), len(recipe))
	}
	for i, err := range errs {
		if err == nil {
			t.Fatalf("配方第 %d 条未拒绝（%s）", i, recipe[i].Symbol)
		}
		if !strings.Contains(err.Error(), "尚未过真机 walk 验真") {
			t.Fatalf("配方第 %d 条拒绝理由不符（未验真拒绝语义）：%v", i, err)
		}
		if !strings.Contains(err.Error(), recipe[i].Symbol) {
			t.Fatalf("拒绝错误缺符号名 %s：%v", recipe[i].Symbol, err)
		}
	}
}

// TestME4PromQLAfterVerify 状态判型与拼名落点（ 转正后映射表常验真态，直查不翻位）。
func TestME4PromQLAfterVerify(t *testing.T) {
	cases := []struct {
		symbol string
		want   string
	}{
		{"connUnitStatus", `connUnitStatus{device_id="7"}`},
		{"connUnitState", `connUnitState{device_id="7"}`},
		{"connUnitUpTime", `max(connUnitUpTime{device_id="7"} / 100)`}, // 主线标量口径：max 收敛单值（P0-3，panelgen_test sysUpTime 同例）——收回合并适配
		{"connUnitPortStatus", `connUnitPortStatus{device_id="7"}`},
		{"connUnitPortState", `connUnitPortState{device_id="7"}`},
		{"connUnitPortSpeed", `connUnitPortSpeed{device_id="7"}`},
		{"connUnitSensorStatus", `connUnitSensorStatus{device_id="7"}`},
	}
	for _, c := range cases {
		p, err := BuildPanel(c.symbol, 7, 120)
		if err != nil {
			t.Fatalf("%s 转正后仍拒绝：%v", c.symbol, err)
		}
		if p.PromQL != c.want {
			t.Fatalf("%s PromQL 不符：\n got %s\nwant %s", c.symbol, p.PromQL, c.want)
		}
		// 状态判型：状态条目必须 status 形态（table/instant 口径由 grafanaType/targetFormat 落）
		m, _ := Lookup(c.symbol)
		if m.Kind == KindStatus && p.Kind != KindStatus {
			t.Fatalf("%s 配方状态判型丢失：%s", c.symbol, p.Kind)
		}
	}
	// 行对象拼名展开：IndexLabel 进入 PanelSpec（legend 由 grafana.go legendFor 用同一标签拼）
	p, _ := BuildPanel("connUnitPortStatus", 7, 120)
	if p.IndexLabel != "me4_port" {
		t.Fatalf("端口行拼名标签应随面板下发，得 %q", p.IndexLabel)
	}
}

// TestME4EnumNameFallback 状态枚举兜底：未登记值「未知」灰态（禁涂绿）；
// 3 号  原文定版 ok（旧 ready 系他版变体，已改正）。
func TestME4EnumNameFallback(t *testing.T) {
	m, ok := Lookup("connUnitPortStatus")
	if !ok {
		t.Fatal("connUnitPortStatus 未登记")
	}
	if m.EnumName(3) != "ok" {
		t.Fatalf("登记值应回 ok（ 原文定版），got %s", m.EnumName(3))
	}
	if m.EnumName(7) != "未知" {
		t.Fatalf("未登记值（initializing(7) 枚举登记待实机核验后补）应回 未知，got %s", m.EnumName(7))
	}
}

// flipME4Unverified 临时翻位 ME4 全组 Verified=false（生成闸负例测试用）；
// 返回还原函数——defer 调用，保证共享表状态复原（测试间零污染）。
func flipME4Unverified(t *testing.T) func() {
	t.Helper()
	var flipped []*Mapping
	for i := range Mappings {
		if Mappings[i].MIB == "FCMGMT-MIB" && Mappings[i].Verified {
			Mappings[i].Verified = false
			flipped = append(flipped, &Mappings[i])
		}
	}
	if len(flipped) != 7 {
		t.Fatalf("ME4 翻位数=%d，应 7（映射表 ME4 组漂移）", len(flipped))
	}
	return func() {
		for _, m := range flipped {
			m.Verified = true
		}
	}
}

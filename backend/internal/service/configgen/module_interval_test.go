package configgen

import "testing"

// （B.1）锚点：ModuleIntervalFor 与生成器 moduleInterval 同源——终判窗折算
// 依赖的模块周期口径（health 恒 300s、neighbor 600s、asset/未知=0 不折算）。
func TestModuleIntervalFor(t *testing.T) {
	cases := []struct {
		module, tier string
		want         int
	}{
		{"hr_storage", "access", 300},    // health 档恒 300s（与设备档位无关）
		{"hr_storage", "core", 300},      // health 档恒 300s
		{"lldp_neighbor", "access", 600}, // neighbor 档
		{"if_mib", "core", 60},           // traffic 档 × core
		{"if_mib", "access", 300},        // traffic 档 × access
		{"system_assets", "access", 0},   // asset 档不进轮询集
		{"no_such_module", "access", 0},  // 登记表外不折算（判定面不缩口）
	}
	for _, c := range cases {
		if got := ModuleIntervalFor(c.module, c.tier); got != c.want {
			t.Errorf("ModuleIntervalFor(%q,%q)=%d，期望 %d", c.module, c.tier, got, c.want)
		}
	}
}

package configgen

import "testing"

// dispatch F3b 修复锚点（真机 §24.4）：IsAssetTierModule 步三判定面查询口——asset 档两
// 模块命中（平台自生成轮询配置不采集 asset 档）、轮询档模块与登记表外名称不命中
// （判定面不缩口，未知名不豁免——禁借道开假绿口子）。
func TestIsAssetTierModule(t *testing.T) {
	for _, m := range []string{"system_assets", "entity_assets"} {
		if !IsAssetTierModule(m) {
			t.Fatalf("asset 档模块 %s 应命中（登记表 Tier=asset）", m)
		}
	}
	for _, m := range []string{"system_poll", "if_mib", "entity_health", "lldp_neighbor", "ups"} {
		if IsAssetTierModule(m) {
			t.Fatalf("轮询档模块 %s 不应命中（asset 档之外）", m)
		}
	}
	if IsAssetTierModule("no_such_module") {
		t.Fatalf("登记表外名称不应命中（未知名不豁免——判定面不缩口）")
	}
}

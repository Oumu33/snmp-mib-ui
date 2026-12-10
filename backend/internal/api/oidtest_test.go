// oidtest_test.go —— 实测黑名单护栏单测：副本表与 configgen 权威登记表逐条对账（预言机）。
package api

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/service/configgen"
)

// TestBlacklistReplicaMatchesConfiggen 副本⊆登记表对账：每条副本 OID 过 configgen.ValidateBlacklist
// 预言机必须被拦（configgen 登记表新增表时本测试不失败——新增项由预言机闸兜底；副本改判须同步跑本测试）。
func TestBlacklistReplicaMatchesConfiggen(t *testing.T) {
	for _, oid := range blacklistTableOIDs {
		mp := &configgen.ModulePlan{
			Name: "probe", IntervalSec: 60,
			Def:         &configgen.ModuleDef{Name: "probe", Scalars: []configgen.ScalarDef{{OID: oid, Name: "probe"}}},
			SelectedOID: map[string]bool{oid: true},
		}
		if err := configgen.ValidateBlacklist(&configgen.DevicePlan{Modules: []*configgen.ModulePlan{mp}}); err == nil {
			t.Fatalf("副本 OID %s 未被 configgen 权威登记表拦截——登记表已改判，须同步 blacklistTableOIDs", oid)
		}
	}
}

// TestOidTestBlacklistGuard 前缀闸行为：表根/子列/整树前缀拦，普通标量放行。
func TestOidTestBlacklistGuard(t *testing.T) {
	blocked := []string{
		"1.3.6.1.2.1.17.4.3",     // FDB 表根
		"1.3.6.1.2.1.17.4.3.1.1", // FDB 子列（前缀闸）
		"1.3.6.1.2.1.4.21.1.1",   // 路由表子列
		"1.3.6.1.2.1",            // mib-2（树级闸：6 段——实测发现即修回归样例）
		"1.3.6.1.2",              // mgmt（树级闸）
		"1.3.6.1",                // 树级闸
		"1",                      // 树级闸
	}
	for _, oid := range blocked {
		if err := oidTestBlacklistGuard(oid); err == nil {
			t.Fatalf("oid %s 应被黑名单护栏拦截", oid)
		}
	}
	allowed := []string{
		"1.3.6.1.2.1.1.3.0",      // sysUpTime.0（标量实例）
		"1.3.6.1.2.1.31.1.1.1.6", // ifHCInOctets 列（walk 列级子树合法）
		"1.3.6.1.2.1.2.2.1",      // ifTable entry（7 段表级 walk 合法）
	}
	for _, oid := range allowed {
		if err := oidTestBlacklistGuard(oid); err != nil {
			t.Fatalf("oid %s 不应被拦，got %v", oid, err)
		}
	}
	// 预言机闸兜底路径直证：合成计划 root 精确命中登记表任一表 OID 必拦（configgen 实现自证）
	if err := configgen.ValidateBlacklist(&configgen.DevicePlan{Modules: []*configgen.ModulePlan{{
		Name: "probe", IntervalSec: 60,
		Def:         &configgen.ModuleDef{Name: "probe", Scalars: []configgen.ScalarDef{{OID: "1.3.6.1.2.1.4.21", Name: "probe"}}},
		SelectedOID: map[string]bool{"1.3.6.1.2.1.4.21": true},
	}}}); err == nil || !strings.Contains(err.Error(), "blacklist_blocked") {
		t.Fatalf("预言机闸应拦路由表并带 blacklist_blocked 码，got %v", err)
	}
}

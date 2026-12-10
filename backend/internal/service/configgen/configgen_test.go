// configgen_test.go —— 引擎单测（无靶机依赖）：索引拼接自检样例（6.3.6.5：多段复合索引逐段编码，
// FDB/地址表类；单测级——禁对靶机整树 walk）、黑名单护栏、开销账、auth 记法映射。
package configgen

import (
	"strings"
	"testing"

	"mibui-fusion/backend/internal/model"
)

func mustFindTable(t *testing.T, name string) *TableDef {
	t.Helper()
	for i := range blacklistTables {
		if blacklistTables[i].Name == name {
			return &blacklistTables[i]
		}
	}
	t.Fatalf("表 %s 不在黑名单登记表", name)
	return nil
}

// TestIndexSingleSegment ifTable 单段索引（INDEX=ifIndex）。
func TestIndexSingleSegment(t *testing.T) {
	tbl := &TableDef{Name: "ifTable", Indexes: []IndexCol{{Name: "ifIndex", ASN1Type: "Integer32"}}}
	got, err := EncodeIndex(tbl, 2)
	if err != nil {
		t.Fatalf("单段索引编码失败: %v", err)
	}
	if got != "2" {
		t.Fatalf("ifIndex=2 应编码为 \"2\"，实得 %q", got)
	}
}

// TestIndexMultiSegmentFDB dot1dTpFdbTable 多段复合索引：Integer + 定长 6 字节 MAC（无长度前缀）。
// 样例（RFC 1493 INDEX { dot1dTpFdbPort, dot1dTpFdbAddress }）：port=3, MAC=00.1a.2b.3c.4d.5e
// → "3.0.26.43.60.77.94"（MAC 六字节逐段原值，定长段无长度前缀——索引拼错不报错是最阴险的坑）。
func TestIndexMultiSegmentFDB(t *testing.T) {
	tbl := mustFindTable(t, "dot1dTpFdbTable")
	got, err := EncodeIndex(tbl, 3, []byte{0x00, 0x1a, 0x2b, 0x3c, 0x4d, 0x5e})
	if err != nil {
		t.Fatalf("多段索引编码失败: %v", err)
	}
	want := "3.0.26.43.60.77.94"
	if got != want {
		t.Fatalf("FDB 索引应 %q，实得 %q", want, got)
	}
	// 变长错误（5 字节）必须硬失败——禁静默错位
	if _, err := EncodeIndex(tbl, 3, []byte{0x00, 0x1a, 0x2b, 0x3c, 0x4d}); err == nil {
		t.Fatalf("定长段长度不符必须报错（禁静默错位）")
	}
}

// TestIndexMultiSegmentARP ipNetToMediaTable 多段：Integer + IpAddress（4 原始字节逐段）。
// 样例（RFC 1213）：ifIndex=2, IP=192.168.1.10 → "2.192.168.1.10"。
func TestIndexMultiSegmentARP(t *testing.T) {
	tbl := mustFindTable(t, "ipNetToMediaTable")
	got, err := EncodeIndex(tbl, 2, "192.168.1.10")
	if err != nil {
		t.Fatalf("ARP 索引编码失败: %v", err)
	}
	if got != "2.192.168.1.10" {
		t.Fatalf("ARP 索引应 \"2.192.168.1.10\"，实得 %q", got)
	}
}

// TestIndexVariableOctetString 变长 OctetString 段带长度前缀；IMPLIED/定长无前缀。
func TestIndexVariableOctetString(t *testing.T) {
	tbl := &TableDef{Name: "t", Indexes: []IndexCol{{Name: "v", ASN1Type: "OctetString"}}}
	got, err := EncodeIndex(tbl, "ab")
	if err != nil {
		t.Fatalf("变长段编码失败: %v", err)
	}
	if got != "2.97.98" {
		t.Fatalf("变长 OctetString 应为 [len][bytes]，实得 %q", got)
	}
}

// TestBlacklistBlocksWholeTreeAndBigTables ⑤ 护栏：整树 walk/大表/文本轮询化拦截。
func TestBlacklistBlocksWholeTreeAndBigTables(t *testing.T) {
	dp := &DevicePlan{Modules: []*ModulePlan{
		{Name: "route_bomb", IntervalSec: 60, Def: &ModuleDef{Name: "route_bomb", Tier: "traffic",
			Tables: []TableDef{{Name: "ipRouteTable", OID: "1.3.6.1.2.1.4.21",
				Columns: []ColDef{{OID: "1.3.6.1.2.1.4.21.1.1", Name: "ipRouteDest", Type: "IpAddress"}}}}},
			SelectedOID: map[string]bool{"1.3.6.1.2.1.4.21.1.1": true}},
	}}
	err := ValidateBlacklist(dp)
	if err == nil {
		t.Fatalf("路由表（黑名单）必须被拦截")
	}
	if ve, ok := err.(*ValidationError); !ok || ve.Code != "blacklist_blocked" {
		t.Fatalf("错误类型不符: %v", err)
	}
}

// TestAuthMatrixNotation 平台枚举→v0.31.0 记法映射（SHA-256→SHA256、AES-128→AES）。
func TestAuthMatrixNotation(t *testing.T) {
	if exporterAuthProto["SHA-256"] != "SHA256" || exporterAuthProto["SHA"] != "SHA" {
		t.Fatalf("认证协议映射错误")
	}
	if exporterPrivProto["AES-128"] != "AES" || exporterPrivProto["DES"] != "DES" {
		t.Fatalf("加密协议映射错误")
	}
	// 矩阵外组合拦截（6.4.2.4 规则层在位）
	err := CheckVersionCompat("v9.9.9", []*AuthPlan{{Version: "v2c"}})
	if err == nil {
		t.Fatalf("未登记版本必须拦截（组合复核规则层）")
	}
	if err := CheckVersionCompat("v0.31.0", []*AuthPlan{{Version: "v3", SecurityLevel: "authPriv", AuthProtocol: "SHA", PrivProtocol: "AES-128"}}); err != nil {
		t.Fatalf("矩阵内组合不应拦截: %v", err)
	}
	if err := CheckVersionCompat("v0.31.0", []*AuthPlan{{Version: "v3", SecurityLevel: "authPriv", AuthProtocol: "SHA", PrivProtocol: "BLOWFISH"}}); err == nil {
		t.Fatalf("矩阵外协议必须拦截")
	}
}

// TestCheckVersionCompatLockedLiteral N1 回归补强（ §6.1 →  修复线）：API 正路下
// VS-5 钉版字面=component_versions 库面 canonical 形「0.31.0」（种子归一 v 前缀剥离既有设计），
// 矩阵基准=官方 release tag 形「v0.31.0」——锁版字面入参面必须放行，否则 snmp_yml 经 API
// 结构性不可生成（ 活体实锤：默认锁版亦 422 version_pending_matrix）。两种字面形态
// （canonical/官方 tag）都须走真矩阵内路径（v3 协议组合逐档案复核在位），非仅版本闸短路。
func TestCheckVersionCompatLockedLiteral(t *testing.T) {
	auths := []*AuthPlan{{Version: "v3", SecurityLevel: "authPriv", AuthProtocol: "SHA-256", PrivProtocol: "AES-128"}}
	// 库面 canonical 形（API 正路实际入参形态；N1 缺陷面——修复前恒 422 version_pending_matrix）
	if err := CheckVersionCompat("0.31.0", auths); err != nil {
		t.Fatalf("锁版字面 0.31.0（库面 canonical 形）不应拦截: %v", err)
	}
	// 官方 release tag 形（matrix 基准原形；归一后同判）
	if err := CheckVersionCompat("v0.31.0", auths); err != nil {
		t.Fatalf("官方 tag 形 v0.31.0 不应拦截: %v", err)
	}
	// 错误字面（矩阵外版本）维持拦截——归一不得放宽矩阵外闸
	if err := CheckVersionCompat("0.30.1", auths); err == nil {
		t.Fatalf("未登记版本 0.30.1 必须拦截")
	}
	if err := CheckVersionCompat("v0.29.0", []*AuthPlan{{Version: "v2c"}}); err == nil {
		t.Fatalf("未登记版本 v0.29.0 必须拦截")
	}
}

// TestRegistryObjectCount 登记表对象定义数 ≥ 41（必采集照录核验；41=A7+B13+C9+D6+E6）。
func TestRegistryObjectCount(t *testing.T) {
	n := RegistryObjectCount()
	if n < DefaultObjectCount {
		t.Fatalf("登记表对象定义数 %d < 必采集 41（SPEC 6.3.5 照录缺失）", n)
	}
}

// TestOverheadAccount 开销账数字与 6.3.4 算法一致（报文数≈实例总数÷max-rep；预算提示）。
func TestOverheadAccount(t *testing.T) {
	ac := ComputeOverhead(1, 35, "switch", "access", 25)
	if ac.PacketsPerRound != (ac.EstInstances+24)/25 {
		t.Fatalf("报文数算法不符 6.3.4: %+v", ac)
	}
	if ac.AssumptionNote == "" {
		t.Fatalf("设计假设注记必须显形（6.3.4 标注口径）")
	}
	over := ComputeOverhead(201, 61, "switch", "access", 25)
	if !over.OverBudget {
		t.Fatalf("超预算（>60 定义或 >200 台）必须提示")
	}
}

// TestOffsetDeterminism 错峰偏移确定性（同设备同周期同偏移；偏移 < 周期）。
func TestOffsetDeterminism(t *testing.T) {
	a := DeviceOffsetSeed(7, 300)
	b := DeviceOffsetSeed(7, 300)
	if a != b || a < 0 || a >= 300 {
		t.Fatalf("偏移必须确定且在周期内: %d vs %d", a, b)
	}
	if DeviceOffsetSeed(8, 300) == DeviceOffsetSeed(9, 300) && DeviceOffsetSeed(10, 300) == DeviceOffsetSeed(11, 300) {
		t.Fatalf("不同设备偏移应基本错开（哈希分布抽检）")
	}
}

// TestScalarGetCarriesInstanceSuffix R1 回归（WP-04 T7 上报修复，2026-10-29）：snmp.yml get 段
// 标量必须带实例后缀 .0（v0.31.0 按 OID 原文逐字 GET，无后缀拼补——对象级 GET=noSuchInstance、
// snmp_scrape_pdus_returned=0）；walk/metrics 段保持对象 OID；已带 .0 的不重复补。
func TestScalarGetCarriesInstanceSuffix(t *testing.T) {
	if scalarInstanceOID("1.3.6.1.2.1.1.3") != "1.3.6.1.2.1.1.3.0" {
		t.Fatalf("对象 OID 必须补 .0")
	}
	if scalarInstanceOID("1.3.6.1.2.1.1.3.0") != "1.3.6.1.2.1.1.3.0" {
		t.Fatalf("已带 .0 不得重复补")
	}
	svc := New(nil, model.BaselineExporterVersion, nil)
	plan := goldenPlan(goldenDevice(1, "r1-switch", "127.0.0.1", model.DataModePull, 1), goldenAuthV2c())
	content, _, err := svc.assembleSnmpYml([]*DevicePlan{plan})
	if err != nil {
		t.Fatalf("装配: %v", err)
	}
	for _, line := range strings.Split(content, "\n") {
		trim := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trim, "- 1.3.6.1.2.1.1.3"):
			if trim != "- 1.3.6.1.2.1.1.3.0" {
				t.Fatalf("get 段 sysUpTime 必须为实例 OID .0 结尾，实得 %q", trim)
			}
		case strings.HasPrefix(trim, "oid: 1.3.6.1.2.1.1.3"):
			if trim != "oid: 1.3.6.1.2.1.1.3" {
				t.Fatalf("metrics 段保持对象 OID（不补后缀），实得 %q", trim)
			}
		}
	}
	if !strings.Contains(content, "get:\n      - 1.3.6.1.2.1.1.3.0\n") {
		t.Fatalf("get 段必须含 1.3.6.1.2.1.1.3.0（system_poll 标量）")
	}
}

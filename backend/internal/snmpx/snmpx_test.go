// snmpx_test.go —— 本机 snmpd 测试靶机集成用例（内部台账 为唯一靶机事实）。
// 门禁：MIBUI_TESTBED=1 才执行（靶机=udp 127.0.0.1:161、只读 community mibui-ro、MIB-II 全量）。
// 凭据值只从环境变量读入内存（测试进程内），禁写死进代码、禁进测试日志。
package snmpx

import (
	"os"
	"testing"
	"time"
)

func testbedEnv(t *testing.T) (Target, *Auth) {
	t.Helper()
	if os.Getenv("MIBUI_TESTBED") != "1" {
		t.Skip("MIBUI_TESTBED=1 未设置：跳过靶机集成用例（内部台账 为唯一靶机事实）")
	}
	community := os.Getenv("MIBUI_TESTBED_COMMUNITY")
	if community == "" {
		t.Skip("MIBUI_TESTBED_COMMUNITY 未设置：不虚构凭据")
	}
	return Target{Address: "127.0.0.1", Port: 161}, NewV2C(community)
}

// TestTestbedGetSysUpTime 靶机 GET sysUpTime.0 出值且类型为 TimeTicks（原始回包留底见测试输出）。
func TestTestbedGetSysUpTime(t *testing.T) {
	tgt, auth := testbedEnv(t)
	pdus, err := Get(tgt, Params{Timeout: 2 * time.Second, Retries: 1}, auth, []string{"1.3.6.1.2.1.1.3.0"})
	if err != nil {
		t.Fatalf("GET sysUpTime.0: %v（分类=%s）", err, ClassifyCheck(err, nil))
	}
	if len(pdus) != 1 {
		t.Fatalf("varbind 数=%d", len(pdus))
	}
	p := pdus[0]
	t.Logf("原始回包留底: oid=%s type=%s int=%d", p.OID, p.Type, p.Int)
	if p.OID != "1.3.6.1.2.1.1.3.0" {
		t.Fatalf("回包 OID 不符: %s", p.OID)
	}
	if p.Type != "TimeTicks" {
		t.Fatalf("类型非 TimeTicks: %s", p.Type)
	}
	if p.Int <= 0 {
		t.Fatalf("sysUpTime 出值异常: %d", p.Int)
	}
}

// TestTestbedHCCounter64 ifHCInOctets（64 位 Counter64）任一接口有值（testbed §3.5：6 接口全有值）。
func TestTestbedHCCounter64(t *testing.T) {
	tgt, auth := testbedEnv(t)
	pdus, err := Get(tgt, Params{}, auth, []string{"1.3.6.1.2.1.31.1.1.1.6.2"})
	if err != nil {
		t.Fatalf("GET ifHCInOctets.2: %v", err)
	}
	p := pdus[0]
	t.Logf("原始回包留底: oid=%s type=%s uint=%d", p.OID, p.Type, p.Uint)
	if p.Type != "Counter64" {
		t.Fatalf("ifHCInOctets 类型非 Counter64: %s", p.Type)
	}
}

// TestTestbedWrongCommunityIsTimeout 错 community → 超时类（agent 静默丢弃，testbed §3.6；禁冒充认证失败）。
func TestTestbedWrongCommunityIsTimeout(t *testing.T) {
	tgt, _ := testbedEnv(t)
	bad := NewV2C("definitely-wrong-community")
	start := time.Now()
	_, err := Get(tgt, Params{Timeout: 1 * time.Second, Retries: 0}, bad, []string{"1.3.6.1.2.1.1.3.0"})
	if err == nil {
		t.Fatalf("错 community 竟然成功（违背 testbed §3.6 事实）")
	}
	cls := ClassifyCheck(err, nil)
	dur := time.Since(start)
	t.Logf("错误分类=%s 耗时=%s 注记=%s（错误串不含凭据：%q）", cls, dur, CheckNote(cls), SafeError(err))
	if cls != CheckTimeoutUnreach {
		t.Fatalf("错 community 应分类为超时不可达（v2c 静默丢弃），实得 %s", cls)
	}
}

// TestTestbedUnreachableAddress 非回环监听地址 → 超时类（testbed §3.6：外部地址无监听超时）。
func TestTestbedUnreachableAddress(t *testing.T) {
	if os.Getenv("MIBUI_TESTBED") != "1" {
		t.Skip("MIBUI_TESTBED=1 未设置")
	}
	community := os.Getenv("MIBUI_TESTBED_COMMUNITY")
	if community == "" {
		t.Skip("MIBUI_TESTBED_COMMUNITY 未设置")
	}
	_, err := Get(Target{Address: "127.0.0.1", Port: 1161}, Params{Timeout: 500 * time.Millisecond, Retries: 0},
		NewV2C(community), []string{"1.3.6.1.2.1.1.3.0"})
	if err == nil {
		t.Fatalf("空端口不应有响应")
	}
	if cls := ClassifyCheck(err, nil); cls != CheckTimeoutUnreach {
		t.Fatalf("无监听应分类为超时不可达，实得 %s", cls)
	}
}

// TestTestbedWalkIfName 子树 walk（ifName 单列）出 6 接口（testbed §3.4；非整树 walk）。
func TestTestbedWalkIfName(t *testing.T) {
	tgt, auth := testbedEnv(t)
	pdus, err := Walk(tgt, Params{}, auth, "1.3.6.1.2.1.31.1.1.1.1")
	if err != nil {
		t.Fatalf("walk ifName: %v", err)
	}
	if len(pdus) != 6 {
		t.Fatalf("ifName 应 6 行（testbed 6 接口），实得 %d", len(pdus))
	}
	for _, p := range pdus {
		s, ok := p.PrintableString()
		if !ok {
			t.Fatalf("ifName 取值非可打印文本: oid=%s", p.OID)
		}
		t.Logf("ifName %s = %s", p.OID, s)
	}
}

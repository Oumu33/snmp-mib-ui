// 第 5 步回归用例集（round12 2.2-3「把历轮已发现的缺陷固化成回归断言」的测试床侧落点）。
//
// 每条断言对应一处历史教训；testbed 位于 backend 模块之外，只能断言采集面镜像与模拟器语义，
// 生成器侧断言（v3 字段矩阵/未声明指标引用/golden 多语料）归属见 内部台账 交接段。
//
// 用例索引（对应 round12 2.2-3 缺陷清单中 testbed 可断言面）：
//   - 标量 .0 后缀（WP-04 T7 实测发现的历史缺陷一）→ TestCollectScalarDotZero
//   - walk/get 分段（GETBULK 越列即停、≤MaxOids 分批）→ TestCollectColumnWalkSegmentation
//   - 64 位计数器处理 → TestCollectColumnWalkSegmentation（ifHC* 列走通）+ edge 语料缺失列用例
//   - 数据形态如实显形（缺失对象/空模块不为报告好看过滤）→ TestCollectMissingColumnHonesty /
//     TestCollectEmptyModulesHonesty
//   - SPEC 6.3.5 镜像防漂移（41 对象数与 OID 清单）→ TestDefaultModulesMirror
//   - 客户端装配零值（R1 连带修：零值 Timeout 全超时）→ TestParamsWithDefaults
package collection

import (
	"net"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"mibui-fusion/testbed/simulator/internal/agent"
	"mibui-fusion/testbed/simulator/internal/corpus"
)

// ---------- 装置（同 agent_test 习惯：仓库语料 + 真 UDP + 真 gosnmp） ----------

func mustCorpus(t *testing.T, id string) *corpus.File {
	t.Helper()
	files, err := corpus.LoadDir("../../corpus/walks")
	if err != nil {
		t.Fatalf("load corpus: %v", err)
	}
	for _, f := range files {
		if f.Meta.CorpusID == id {
			return f
		}
	}
	t.Fatalf("corpus %s missing", id)
	return nil
}

// mustLiveDevice 拉起一台模拟设备（真 UDP，回环，随机空闲端口），返回可采的 gosnmp 客户端。
func mustLiveDevice(t *testing.T, f *corpus.File, community string, ifClone int) (*gosnmp.GoSNMP, func()) {
	t.Helper()
	port := freePort(t)
	dev, err := agent.BuildDevice(agent.Personality{
		Name: "t-" + f.Meta.CorpusID, Corpus: f.Meta.CorpusID,
		Community: community, Port: port, IfClone: ifClone,
	}, f)
	if err != nil {
		t.Fatalf("build device: %v", err)
	}
	srv := &agent.Server{}
	srv.Register(dev)
	if err := srv.Start(); err != nil {
		t.Fatalf("listen: %v", err)
	}
	g := &gosnmp.GoSNMP{
		Target: "127.0.0.1", Port: uint16(port), Transport: "udp",
		Community: community, Version: gosnmp.Version2c,
		Timeout: 2 * time.Second, Retries: 1, MaxOids: 16, MaxRepetitions: 25,
	}
	if err := g.Connect(); err != nil {
		srv.Close()
		t.Fatalf("connect: %v", err)
	}
	return g, func() { g.Conn.Close(); srv.Close() }
}

func freePort(t *testing.T) int {
	t.Helper()
	// 与 agent_test 同型：借系统分配一个 UDP 端口后立即释放。
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).Port
}

// ---------- SPEC 6.3.5 镜像防漂移 ----------

// TestDefaultModulesMirror 钉住必采 OID 集 v1 镜像：41 个对象定义与逐条 OID 清单。
// SPEC 改版时此清单同步升版——清单改动而 SPEC 未改版（或反之）在此处响。
func TestDefaultModulesMirror(t *testing.T) {
	mods := DefaultModules()
	if got := CountObjects(mods); got != 41 {
		t.Fatalf("objects total=%d want 41（SPEC 6.3.5 v1：A 系统 7 + B 接口 13 + C 健康/实体 9 + D 拓扑 6 + E UPS 6）", got)
	}
	// 逐条 OID 清单（与 DefaultModules 顺序一致；增删改对象必须显式改这里）
	want := []struct {
		module, name, oid string
		kind              ObjectKind
	}{
		{"system_uptime", "sysUpTime", "1.3.6.1.2.1.1.3", KindScalar},
		{"system_assets", "sysDescr", "1.3.6.1.2.1.1.1", KindScalar},
		{"system_assets", "sysObjectID", "1.3.6.1.2.1.1.2", KindScalar},
		{"system_assets", "sysContact", "1.3.6.1.2.1.1.4", KindScalar},
		{"system_assets", "sysName", "1.3.6.1.2.1.1.5", KindScalar},
		{"system_assets", "sysLocation", "1.3.6.1.2.1.1.6", KindScalar},
		{"system_assets", "sysServices", "1.3.6.1.2.1.1.7", KindScalar},
		{"if_traffic", "ifName", "1.3.6.1.2.1.31.1.1.1.1", KindColumn},
		{"if_traffic", "ifHCInOctets", "1.3.6.1.2.1.31.1.1.1.6", KindColumn},
		{"if_traffic", "ifHCInUcastPkts", "1.3.6.1.2.1.31.1.1.1.7", KindColumn},
		{"if_traffic", "ifHCOutOctets", "1.3.6.1.2.1.31.1.1.1.10", KindColumn},
		{"if_traffic", "ifHCOutUcastPkts", "1.3.6.1.2.1.31.1.1.1.11", KindColumn},
		{"if_traffic", "ifInDiscards", "1.3.6.1.2.1.2.2.1.13", KindColumn},
		{"if_traffic", "ifInErrors", "1.3.6.1.2.1.2.2.1.14", KindColumn},
		{"if_traffic", "ifOutDiscards", "1.3.6.1.2.1.2.2.1.19", KindColumn},
		{"if_traffic", "ifOutErrors", "1.3.6.1.2.1.2.2.1.20", KindColumn},
		{"if_status", "ifAdminStatus", "1.3.6.1.2.1.2.2.1.7", KindColumn},
		{"if_status", "ifOperStatus", "1.3.6.1.2.1.2.2.1.8", KindColumn},
		{"if_status", "ifLastChange", "1.3.6.1.2.1.2.2.1.9", KindColumn},
		{"if_status", "ifHighSpeed", "1.3.6.1.2.1.31.1.1.1.15", KindColumn},
		{"health_entity", "entPhysicalDescr", "1.3.6.1.2.1.47.1.1.1.1.2", KindColumn},
		{"health_entity", "entPhysicalContainedIn", "1.3.6.1.2.1.47.1.1.1.1.4", KindColumn},
		{"health_entity", "entPhysicalClass", "1.3.6.1.2.1.47.1.1.1.1.5", KindColumn},
		{"health_entity", "entPhysicalName", "1.3.6.1.2.1.47.1.1.1.1.7", KindColumn},
		{"health_entity", "entPhysicalSerialNum", "1.3.6.1.2.1.47.1.1.1.1.11", KindColumn},
		{"health_entity", "entPhySensorType", "1.3.6.1.2.1.99.1.1.1.1", KindColumn},
		{"health_entity", "entPhySensorValue", "1.3.6.1.2.1.99.1.1.1.4", KindColumn},
		{"health_entity", "entPhySensorOperStatus", "1.3.6.1.2.1.99.1.1.1.5", KindColumn},
		{"health_entity", "hrProcessorLoad", "1.3.6.1.2.1.25.3.3.1.2", KindColumn},
		{"neighbor_lldp", "lldpRemChassisIdSubtype", "1.0.8802.1.1.2.1.4.1.1.4", KindColumn},
		{"neighbor_lldp", "lldpRemChassisId", "1.0.8802.1.1.2.1.4.1.1.5", KindColumn},
		{"neighbor_lldp", "lldpRemPortIdSubtype", "1.0.8802.1.1.2.1.4.1.1.6", KindColumn},
		{"neighbor_lldp", "lldpRemPortId", "1.0.8802.1.1.2.1.4.1.1.7", KindColumn},
		{"neighbor_lldp", "lldpRemSysName", "1.0.8802.1.1.2.1.4.1.1.9", KindColumn},
		{"neighbor_lldp", "lldpRemSysDesc", "1.0.8802.1.1.2.1.4.1.1.10", KindColumn},
		{"ups_conditions", "upsBatteryStatus", "1.3.6.1.2.1.33.1.2.1", KindScalar},
		{"ups_conditions", "upsSecondsOnBattery", "1.3.6.1.2.1.33.1.2.2", KindScalar},
		{"ups_conditions", "upsEstimatedMinutesRemaining", "1.3.6.1.2.1.33.1.2.3", KindScalar},
		{"ups_conditions", "upsEstimatedChargeRemaining", "1.3.6.1.2.1.33.1.2.4", KindScalar},
		{"ups_conditions", "upsOutputSource", "1.3.6.1.2.1.33.1.4.1", KindScalar},
		{"ups_conditions", "upsAlarmsPresent", "1.3.6.1.2.1.33.1.6.1", KindScalar},
	}
	if len(want) != 41 {
		t.Fatalf("清单本身 %d 条，与 41 锚点不符（测试数据错，不是被测代码错）", len(want))
	}
	var got []Object
	for _, m := range mods {
		for _, o := range m.Objects {
			got = append(got, o)
		}
	}
	for i, w := range want {
		if i >= len(got) {
			t.Fatalf("对象 %d (%s/%s) 缺失", i, w.module, w.name)
		}
		g := got[i]
		if g.Name != w.name || g.OID != w.oid || g.Kind != w.kind {
			t.Fatalf("对象 %d: got {%s %s %s} want {%s %s %s}", i, g.Name, g.OID, g.Kind, w.module, w.name, w.oid)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("镜像多出 %d 个未登记对象", len(got)-len(want))
	}
	// 分档锚点（6.3.4：核心约 50 / 接入约 25）
	if MaxRepetitionsForTier("core") != 50 || MaxRepetitionsForTier("access") != 25 || MaxRepetitionsForTier("") != 25 {
		t.Fatal("MaxRepetitionsForTier 分档口径漂移")
	}
}

// ---------- 客户端装配零值（R1 连带修的防回归位） ----------

// TestParamsWithDefaults 钉住零值补齐：零值 Timeout 会让 gosnmp 客户端所有请求立即超时
// （R1 修复前的 runner 实测 6/6 全败即此因）。Retries 不做默认改写（runner 显式传 1 对齐 snmpx）。
func TestParamsWithDefaults(t *testing.T) {
	d := Params{}.WithDefaults()
	if d.Timeout != 2*time.Second || d.MaxOids != 16 || d.MaxRepetitions != 25 {
		t.Fatalf("zero-value defaults: %+v want timeout=2s max_oids=16 max_rep=25", d)
	}
	if d.Retries != 0 {
		t.Fatalf("zero Retries must stay 0（改写属 runner 装配职责）, got %d", d.Retries)
	}
	if (Params{Retries: -1}).WithDefaults().Retries != 0 {
		t.Fatal("negative Retries must clamp to 0")
	}
	if got := (Params{Timeout: 5 * time.Second, Retries: 1, MaxOids: 8, MaxRepetitions: 50}).WithDefaults(); got.Timeout != 5*time.Second || got.Retries != 1 || got.MaxOids != 8 || got.MaxRepetitions != 50 {
		t.Fatalf("explicit values must be kept: %+v", got)
	}
}

// ---------- 回归用例一：标量 GET 一律补 .0 实例后缀 ----------

// TestCollectScalarDotZero 历史缺陷一（round12 2.1-1，WP-04 T7 真部署后发现）：
// 生成器标量 GET 缺 .0 实例后缀——本机 snmpd 的宽松行为曾掩盖它。模拟器按真机语义对
// 无实例后缀的标量回 noSuchInstance（agent_test 已钉），因此若采集面丢掉 .0 纪律，
// 下面的命中断言会从 7/7 塌到 0/7——回退版本在此失败，断言有效。
func TestCollectScalarDotZero(t *testing.T) {
	f := mustCorpus(t, "linux-host-net-snmp")
	g, done := mustLiveDevice(t, f, "regress-ro", 0)
	defer done()

	uptime := moduleByName(t, "system_uptime")
	if mr := CollectModule(g, uptime, Params{MaxRepetitions: 25}); mr.Errors != nil ||
		mr.ObjectsHit != 1 || mr.Instances != 1 || mr.PDUsSent != 1 {
		t.Fatalf("system_uptime: %+v（若 .0 纪律被丢，此处 ObjectsHit=0）", mr)
	}
	assets := moduleByName(t, "system_assets")
	mr := CollectModule(g, assets, Params{MaxRepetitions: 25})
	if mr.Errors != nil {
		t.Fatalf("system_assets errors: %v", mr.Errors)
	}
	// 6 个标量 ≤16 一批：1 个 GET PDU；全部带 .0 命中
	if mr.PDUsSent != 1 || mr.PDUsReceived != 1 || mr.ObjectsHit != 6 || mr.Instances != 6 {
		t.Fatalf("system_assets: %+v want 1 PDU、6/6 命中（≤MaxOids 分批锚点）", mr)
	}
	if len(mr.MissingObjects) != 0 {
		t.Fatalf("system_assets missing: %v", mr.MissingObjects)
	}
}

// ---------- 回归用例二：表列 GETBULK 分段与越列即停 ----------

// TestCollectColumnWalkSegmentation walk/get 分段（round12 2.2-3）：
// 48 行列 × max-rep 25 → 每列 2 个 GETBULK（25+23）→ 9 列共 18 PDU；
// 实例恰 9×48=432——若列前缀裁剪失效，跨列续走的 varbind 会算进本列使实例数越界。
// ifHC* 四列（Counter64）同步走通，兼作 64 位计数器处理断言。
func TestCollectColumnWalkSegmentation(t *testing.T) {
	f := mustCorpus(t, "linux-host-net-snmp")
	g, done := mustLiveDevice(t, f, "regress-ro", 48)
	defer done()

	mr := CollectModule(g, moduleByName(t, "if_traffic"), Params{MaxRepetitions: 25})
	if mr.Errors != nil {
		t.Fatalf("if_traffic errors: %v", mr.Errors)
	}
	if mr.ObjectsHit != 9 || mr.Instances != 9*48 {
		t.Fatalf("if_traffic: hit=%d instances=%d want 9 与 432（列前缀裁剪失效或行数漂移）", mr.ObjectsHit, mr.Instances)
	}
	if mr.PDUsSent != 18 || mr.PDUsReceived != 18 {
		t.Fatalf("if_traffic PDUs: sent=%d recv=%d want 18/18（48 行 @ max-rep 25 → 每列 2 PDU）", mr.PDUsSent, mr.PDUsReceived)
	}
	if len(mr.MissingObjects) != 0 {
		t.Fatalf("if_traffic missing: %v", mr.MissingObjects)
	}
}

// ---------- 回归用例三：缺失对象如实显形（不为报告好看过滤） ----------

// TestCollectMissingColumnHonesty 边界语料上 9 列只有 7 列存在（edge-counter64 无
// ifOutDiscards/ifOutErrors 行）：缺失列必须进 MissingObjects、不产生错误、不算采集失败；
// GETBULK 落到外语列（越过列尾）即停的路径在此覆盖。
func TestCollectMissingColumnHonesty(t *testing.T) {
	f := mustCorpus(t, "edge-counter64")
	g, done := mustLiveDevice(t, f, "regress-ro", 0)
	defer done()

	mr := CollectModule(g, moduleByName(t, "if_traffic"), Params{MaxRepetitions: 25})
	if mr.Errors != nil {
		t.Fatalf("缺失列不得产生错误: %v", mr.Errors)
	}
	if mr.ObjectsHit != 7 || mr.Instances != 7 {
		t.Fatalf("hit=%d instances=%d want 7/7（edge 语料只有 7 列有行）", mr.ObjectsHit, mr.Instances)
	}
	if len(mr.MissingObjects) != 2 || mr.MissingObjects[0] != "ifOutDiscards" || mr.MissingObjects[1] != "ifOutErrors" {
		t.Fatalf("missing=%v want [ifOutDiscards ifOutErrors]", mr.MissingObjects)
	}
	if mr.IsEmptyModule() {
		t.Fatal("7/9 命中不是空模块，IsEmptyModule 不得误报")
	}
}

// TestCollectEmptyModulesHonesty Linux 基线语料无 ENTITY-MIB/LLDP/UPS 域（语料如实不含，
// WP-04 T6 已证空子树）：三模块必须整体显空（对象 0 实例、零错误、IsEmptyModule），
// 这是「数据形态」而非「采集失败」——口径漂移在此响。
func TestCollectEmptyModulesHonesty(t *testing.T) {
	f := mustCorpus(t, "linux-host-net-snmp")
	g, done := mustLiveDevice(t, f, "regress-ro", 0)
	defer done()

	for _, name := range []string{"health_entity", "neighbor_lldp", "ups_conditions"} {
		mr := CollectModule(g, moduleByName(t, name), Params{MaxRepetitions: 25})
		if mr.Errors != nil {
			t.Fatalf("%s: 空域不得产生错误: %v", name, mr.Errors)
		}
		if mr.ObjectsHit != 0 || mr.Instances != 0 {
			t.Fatalf("%s: hit=%d instances=%d want 0/0", name, mr.ObjectsHit, mr.Instances)
		}
		if !mr.IsEmptyModule() {
			t.Fatalf("%s: IsEmptyModule()=false，空域显形口径漂移", name)
		}
		want := map[string]int{"health_entity": 9, "neighbor_lldp": 6, "ups_conditions": 6}[name]
		if len(mr.MissingObjects) != want {
			t.Fatalf("%s: missing=%d want %d（缺失对象逐条显形）", name, len(mr.MissingObjects), want)
		}
	}
}

// ---------- 工具 ----------

func moduleByName(t *testing.T, name string) Module {
	t.Helper()
	for _, m := range DefaultModules() {
		if m.Name == name {
			return m
		}
	}
	t.Fatalf("module %s missing", name)
	return Module{}
}

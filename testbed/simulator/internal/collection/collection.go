// Package collection —— 平台采集轮的镜像定义与执行器（runner 侧）。
//
// 模块集镜像 SPEC 6.3.5「必采 OID 集 v1」41 个对象定义（A 系统 7 + B 接口 13 + C 健康/实体 9 +
// D 拓扑源表 6 + E UPS 6），分档口径镜像 6.3.4（traffic/status/health/neighbor 四档；
// GETBULK max-repetitions 核心约 50 / 接入约 25）。这是**测试床自己的镜像**，不 import 平台
// backend 代码（testbed 位于 backend 模块之外，internal 包不可跨模块引）——镜像以 SPEC 文本为准，
// 有单测钉住 41 个对象数与 OID 清单，SPEC 改版时此镜像同步升版。
//
// 执行语义与平台 snmpx 对齐：timeout 2s / retries 1 / max-oids 16（snmpx.Params 默认值）；
// 标量 GET 一律补实例后缀 .0（snmpx.Get 契约「调用方保证 .0 后缀」，R1 历史缺陷的纪律位）；
// 表列走显式 GETBULK 循环（snmp_exporter 同型：越过列前缀即停），PDU 计数精确。
package collection

import (
	"fmt"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
)

// ObjectKind 对象形态。
type ObjectKind string

const (
	KindScalar ObjectKind = "scalar" // GET（.0 实例）
	KindColumn ObjectKind = "column" // GETBULK walk
)

// Object 采集对象（v1 必采集一员）。
type Object struct {
	Name string
	OID  string // 无实例后缀的列/标量对象 OID
	Kind ObjectKind
}

// Module 采集模块（对应平台 module 粒度）。
type Module struct {
	Name    string
	Tier    string // traffic|status|health|neighbor|asset|uptime
	Note    string
	Objects []Object
}

// DefaultModules SPEC 6.3.5 必采 OID 集 v1 的模块化组织（合计 41 个对象定义）。
func DefaultModules() []Module {
	return []Module{
		{
			Name: "system_uptime", Tier: "uptime",
			Note: "sysUpTime 每轮必采（重启判定与清零兜底依据，6.3.5-A）",
			Objects: []Object{
				{Name: "sysUpTime", OID: "1.3.6.1.2.1.1.3", Kind: KindScalar},
			},
		},
		{
			Name: "system_assets", Tier: "asset",
			Note: "A 系统标量（资产类，低频）",
			Objects: []Object{
				{Name: "sysDescr", OID: "1.3.6.1.2.1.1.1", Kind: KindScalar},
				{Name: "sysObjectID", OID: "1.3.6.1.2.1.1.2", Kind: KindScalar},
				{Name: "sysContact", OID: "1.3.6.1.2.1.1.4", Kind: KindScalar},
				{Name: "sysName", OID: "1.3.6.1.2.1.1.5", Kind: KindScalar},
				{Name: "sysLocation", OID: "1.3.6.1.2.1.1.6", Kind: KindScalar},
				{Name: "sysServices", OID: "1.3.6.1.2.1.1.7", Kind: KindScalar},
			},
		},
		{
			Name: "if_traffic", Tier: "traffic",
			Note: "B 接口流量：64 位计数器强制（6.3.6-1）+ 关联键 ifName + 错误/丢弃计数",
			Objects: []Object{
				{Name: "ifName", OID: "1.3.6.1.2.1.31.1.1.1.1", Kind: KindColumn},
				{Name: "ifHCInOctets", OID: "1.3.6.1.2.1.31.1.1.1.6", Kind: KindColumn},
				{Name: "ifHCInUcastPkts", OID: "1.3.6.1.2.1.31.1.1.1.7", Kind: KindColumn},
				{Name: "ifHCOutOctets", OID: "1.3.6.1.2.1.31.1.1.1.10", Kind: KindColumn},
				{Name: "ifHCOutUcastPkts", OID: "1.3.6.1.2.1.31.1.1.1.11", Kind: KindColumn},
				{Name: "ifInDiscards", OID: "1.3.6.1.2.1.2.2.1.13", Kind: KindColumn},
				{Name: "ifInErrors", OID: "1.3.6.1.2.1.2.2.1.14", Kind: KindColumn},
				{Name: "ifOutDiscards", OID: "1.3.6.1.2.1.2.2.1.19", Kind: KindColumn},
				{Name: "ifOutErrors", OID: "1.3.6.1.2.1.2.2.1.20", Kind: KindColumn},
			},
		},
		{
			Name: "if_status", Tier: "status",
			Note: "B 接口状态（ifLastChange 须结合 sysUpTime 换算，不许直显 TimeTicks）",
			Objects: []Object{
				{Name: "ifAdminStatus", OID: "1.3.6.1.2.1.2.2.1.7", Kind: KindColumn},
				{Name: "ifOperStatus", OID: "1.3.6.1.2.1.2.2.1.8", Kind: KindColumn},
				{Name: "ifLastChange", OID: "1.3.6.1.2.1.2.2.1.9", Kind: KindColumn},
				{Name: "ifHighSpeed", OID: "1.3.6.1.2.1.31.1.1.1.15", Kind: KindColumn},
			},
		},
		{
			Name: "health_entity", Tier: "health",
			Note: "C 健康/实体（实体类低频；设备无 ENTITY-SENSOR 时如实显空，不许硬套）",
			Objects: []Object{
				{Name: "entPhysicalDescr", OID: "1.3.6.1.2.1.47.1.1.1.1.2", Kind: KindColumn},
				{Name: "entPhysicalContainedIn", OID: "1.3.6.1.2.1.47.1.1.1.1.4", Kind: KindColumn},
				{Name: "entPhysicalClass", OID: "1.3.6.1.2.1.47.1.1.1.1.5", Kind: KindColumn},
				{Name: "entPhysicalName", OID: "1.3.6.1.2.1.47.1.1.1.1.7", Kind: KindColumn},
				{Name: "entPhysicalSerialNum", OID: "1.3.6.1.2.1.47.1.1.1.1.11", Kind: KindColumn},
				{Name: "entPhySensorType", OID: "1.3.6.1.2.1.99.1.1.1.1", Kind: KindColumn},
				{Name: "entPhySensorValue", OID: "1.3.6.1.2.1.99.1.1.1.4", Kind: KindColumn},
				{Name: "entPhySensorOperStatus", OID: "1.3.6.1.2.1.99.1.1.1.5", Kind: KindColumn},
				{Name: "hrProcessorLoad", OID: "1.3.6.1.2.1.25.3.3.1.2", Kind: KindColumn},
			},
		},
		{
			Name: "neighbor_lldp", Tier: "neighbor",
			Note: "D 拓扑源表（600s 拓扑专项，不进常规轮询集）",
			Objects: []Object{
				{Name: "lldpRemChassisIdSubtype", OID: "1.0.8802.1.1.2.1.4.1.1.4", Kind: KindColumn},
				{Name: "lldpRemChassisId", OID: "1.0.8802.1.1.2.1.4.1.1.5", Kind: KindColumn},
				{Name: "lldpRemPortIdSubtype", OID: "1.0.8802.1.1.2.1.4.1.1.6", Kind: KindColumn},
				{Name: "lldpRemPortId", OID: "1.0.8802.1.1.2.1.4.1.1.7", Kind: KindColumn},
				{Name: "lldpRemSysName", OID: "1.0.8802.1.1.2.1.4.1.1.9", Kind: KindColumn},
				{Name: "lldpRemSysDesc", OID: "1.0.8802.1.1.2.1.4.1.1.10", Kind: KindColumn},
			},
		},
		{
			Name: "ups_conditions", Tier: "health",
			Note: "E UPS 条件必采（仅 UPS 类设备）",
			Objects: []Object{
				{Name: "upsBatteryStatus", OID: "1.3.6.1.2.1.33.1.2.1", Kind: KindScalar},
				{Name: "upsSecondsOnBattery", OID: "1.3.6.1.2.1.33.1.2.2", Kind: KindScalar},
				{Name: "upsEstimatedMinutesRemaining", OID: "1.3.6.1.2.1.33.1.2.3", Kind: KindScalar},
				{Name: "upsEstimatedChargeRemaining", OID: "1.3.6.1.2.1.33.1.2.4", Kind: KindScalar},
				{Name: "upsOutputSource", OID: "1.3.6.1.2.1.33.1.4.1", Kind: KindScalar},
				{Name: "upsAlarmsPresent", OID: "1.3.6.1.2.1.33.1.6.1", Kind: KindScalar},
			},
		},
	}
}

// CountObjects 全集对象数（单测锚点：41）。
func CountObjects(mods []Module) int {
	n := 0
	for _, m := range mods {
		n += len(m.Objects)
	}
	return n
}

// MaxRepetitionsForTier 6.3.4 分档：核心约 50、接入约 25（文档级默认值）。
func MaxRepetitionsForTier(tier string) int {
	if tier == "core" {
		return 50
	}
	return 25
}

// Params 会话参数（镜像 snmpx.Params 默认值：timeout 显著小于最低 60s 轮询档）。
type Params struct {
	Timeout        time.Duration
	Retries        int
	MaxOids        int
	MaxRepetitions int
}

func (p Params) withDefaults() Params {
	if p.Timeout <= 0 {
		p.Timeout = 2 * time.Second
	}
	if p.Retries < 0 {
		p.Retries = 0
	}
	if p.MaxOids <= 0 {
		p.MaxOids = 16
	}
	if p.MaxRepetitions <= 0 {
		p.MaxRepetitions = 25
	}
	return p
}

// WithDefaults 导出形式：调用方自建 gosnmp 客户端时同样要补零值
// （零值 Timeout 会让所有请求立即超时，CollectModule 内部已兜底，客户端装配侧在此补齐）。
func (p Params) WithDefaults() Params { return p.withDefaults() }

// ---------- 执行器 ----------

// ModuleResult 一个模块在一台设备上的采集结果。
type ModuleResult struct {
	Module         string   `json:"module"`
	Tier           string   `json:"tier"`
	ObjectsSpec    int      `json:"objects_specified"`
	ObjectsHit     int      `json:"objects_with_instances"`
	Instances      int      `json:"instances_total"`
	PDUsSent       int      `json:"pdus_sent"`
	PDUsReceived   int      `json:"pdus_received"`
	MissingObjects []string `json:"missing_objects,omitempty"` // 声明对象 0 实例（如实显形，不为报告好看过滤）
	Errors         []string `json:"errors,omitempty"`
	DurationMS     int64    `json:"duration_ms"`
}

// IsEmptyModule 模块整体空（如 Linux 上的 ENTITY-MIB）——数据形态，非采集失败。
func (m *ModuleResult) IsEmptyModule() bool { return m.ObjectsHit == 0 && len(m.Errors) == 0 }

// CollectModule 对单设备执行一个模块的采集轮。
func CollectModule(g *gosnmp.GoSNMP, m Module, p Params) *ModuleResult {
	p = p.withDefaults()
	res := &ModuleResult{Module: m.Name, Tier: m.Tier, ObjectsSpec: len(m.Objects)}
	start := time.Now()
	defer func() { res.DurationMS = time.Since(start).Milliseconds() }()

	var scalars, columns []Object
	for _, o := range m.Objects {
		if o.Kind == KindScalar {
			scalars = append(scalars, o)
		} else {
			columns = append(columns, o)
		}
	}

	// 标量：GET 补 .0（分批 ≤ MaxOids）
	hitScalars := map[string]bool{}
	for lo := 0; lo < len(scalars); lo += 16 {
		hi := lo + 16
		if hi > len(scalars) {
			hi = len(scalars)
		}
		oids := make([]string, 0, hi-lo)
		for _, o := range scalars[lo:hi] {
			oids = append(oids, o.OID+".0") // 标量实例后缀恒为 .0（snmpx 契约 / R1 纪律）
		}
		res.PDUsSent++
		resp, err := g.Get(oids)
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("GET batch: %v", err))
			continue
		}
		res.PDUsReceived++
		for _, vb := range resp.Variables {
			if isErrorVarbind(vb.Type) {
				continue
			}
			res.Instances++
			hitScalars[strings.TrimPrefix(vb.Name, ".")] = true
		}
	}
	// 标量命中统计
	for _, o := range scalars {
		if hitScalars[o.OID+".0"] {
			res.ObjectsHit++
		} else {
			res.MissingObjects = append(res.MissingObjects, o.Name)
		}
	}

	// 表列：显式 GETBULK 循环（snmp_exporter 同型：越过列前缀即停）
	for _, o := range columns {
		instances, sent, recv, err := walkColumn(g, o.OID, p)
		res.PDUsSent += sent
		res.PDUsReceived += recv
		if err != nil {
			res.Errors = append(res.Errors, fmt.Sprintf("walk %s: %v", o.Name, err))
			continue
		}
		res.Instances += instances
		if instances > 0 {
			res.ObjectsHit++
		} else {
			res.MissingObjects = append(res.MissingObjects, o.Name)
		}
	}
	return res
}

// walkColumn 单列 GETBULK 循环。返回 (实例数, 发包数, 收包数, 错误)。
func walkColumn(g *gosnmp.GoSNMP, col string, p Params) (int, int, int, error) {
	prefix := col + "."
	cur := col
	instances, sent, recv := 0, 0, 0
	for {
		sent++
		resp, err := g.GetBulk([]string{cur}, 0, uint32(p.MaxRepetitions))
		if err != nil {
			return instances, sent, recv, err
		}
		recv++
		if resp.Error != gosnmp.NoError {
			return instances, sent, recv, fmt.Errorf("error-status %d (%s)", uint8(resp.Error), resp.Error.String())
		}
		advanced := false
		for _, vb := range resp.Variables {
			name := strings.TrimPrefix(vb.Name, ".")
			switch vb.Type {
			case gosnmp.EndOfMibView, gosnmp.NoSuchObject, gosnmp.NoSuchInstance:
				return instances, sent, recv, nil
			}
			if !strings.HasPrefix(name, prefix) {
				// 越过列尾：本列结束（GETBULK 沿全 MIB 续走，客户端侧按列前缀裁剪）
				return instances, sent, recv, nil
			}
			instances++
			if name != cur {
				cur = name
				advanced = true
			}
		}
		if !advanced {
			// 防御：游标未前进（异常 agent）——避免死循环
			return instances, sent, recv, fmt.Errorf("bulk cursor did not advance at %s", cur)
		}
	}
}

func isErrorVarbind(t gosnmp.Asn1BER) bool {
	switch t {
	case gosnmp.NoSuchObject, gosnmp.NoSuchInstance, gosnmp.EndOfMibView:
		return true
	}
	return false
}

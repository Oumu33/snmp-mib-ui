// configModules.ts —— 配置生成「MIB 模块 × OID」目录（六步向导第 3/4 步数据面）。
// 口径权威在 backend/internal/service/configgen/mibsem.go（MIB 语义登记表）与 collectdefaults.go
// （DefaultSetModules：模块×设备分类适用关系）。本文件是登记表的前端投影：生成引擎是最终预言机，
// 登记表外的模块/OID 会被生成层以 unknown_module / oid_not_in_registry 硬拦（fail-closed），两处漂移不可静默。
// 出处纪律照录登记表：A 组=SNMPv2-MIB(RFC 3418)；B 组=IF-MIB(RFC 2863)；C 组=ENTITY-MIB(RFC 4133)/
// ENTITY-SENSOR-MIB(RFC 3433)/HOST-RESOURCES-MIB(RFC 2790)；D 组=LLDP-MIB(IEEE 802.1AB)；E 组=UPS-MIB(RFC 1628)。
// 双语（ 件一·7； 面3 入字典）：tier 名与模块 label/note/mibRef 走字典键（cg.tier.* / cg.module.*），
// libT 渲染期取词；lldp_neighbor 模块按红线保留登记数据字段（LLDP 子类型数据标签不动），
// 其取词仍走该条目的 *En 对照；OID help/helpEn 为登记表数据字段照留。
import type { MsgKey } from '../i18n/zh';
import { libT } from '../i18n/libt.ts';
import { tr } from '../i18n/tr.ts';

export interface CatalogScalar {
  oid: string;
  name: string;
  unit?: string;
  help?: string;
  helpEn?: string; // 英文对照说明（双语取词走 oidHelp）
}

export interface CatalogColumn {
  oid: string;
  name: string;
  unit?: string;
  help?: string;
  helpEn?: string;
  lookup?: boolean; // 关联键列（生成引擎对有勾选列的表强制纳入 lookup——6.3.6.3）
}

export interface CatalogTable {
  name: string;
  oid: string;
  columns: CatalogColumn[];
}

export type CatalogTier = 'traffic' | 'health' | 'asset' | 'neighbor';

export interface CatalogModule {
  key: string;
  label?: string; // 红线数据字段：仅 lldp_neighbor 保留登记双语原文；其余模块 label/note/mibRef 走字典 cg.module.*
  labelEn?: string; // 功能面行业通用英文名（Interfaces / System / …）
  tier: CatalogTier;
  note?: string;
  noteEn?: string;
  mibRef?: string;
  mibRefEn?: string;
  scalars: CatalogScalar[];
  tables: CatalogTable[];
  upsOnly?: boolean; // 仅 device_type=ups 适用（DefaultSetModules 口径）
  optIn?: boolean; // 不在默认集、按需勾入（lldp_neighbor 拓扑专项）
}

// 采集档 → 字典键（文案一律走字典； 面3）
export const TIER_LABEL: Record<CatalogTier, MsgKey> = {
  traffic: 'cg.tier.traffic',
  health: 'cg.tier.health',
  asset: 'cg.tier.asset',
  neighbor: 'cg.tier.neighbor',
};

export const CONFIG_MODULES: CatalogModule[] = [
  {
    key: 'system_poll',
    tier: 'traffic',
    scalars: [
      { oid: '1.3.6.1.2.1.1.3', name: 'sysUpTime', unit: '10ms ticks', help: '设备运行时长（TimeTicks）：重启判定/清零兜底共用', helpEn: 'Device uptime (TimeTicks): shared by reboot detection and counter-reset fallback' },
    ],
    tables: [],
  },
  {
    key: 'system_assets',
    tier: 'asset',
    scalars: [
      { oid: '1.3.6.1.2.1.1.1', name: 'sysDescr', help: '系统描述原文（实测回填身份组）', helpEn: 'Raw system description (fills the identity group after live test)' },
      { oid: '1.3.6.1.2.1.1.2', name: 'sysObjectID', help: '厂商识别（企业号段定厂商）', helpEn: 'Vendor identification (enterprise number resolves the vendor)' },
      { oid: '1.3.6.1.2.1.1.4', name: 'sysContact', help: '系统联系人', helpEn: 'System contact' },
      { oid: '1.3.6.1.2.1.1.5', name: 'sysName', help: '系统名', helpEn: 'System name' },
      { oid: '1.3.6.1.2.1.1.6', name: 'sysLocation', help: '位置', helpEn: 'Location' },
      { oid: '1.3.6.1.2.1.1.7', name: 'sysServices', help: '服务层级', helpEn: 'Service level' },
    ],
    tables: [],
  },
  {
    key: 'if_mib',
    tier: 'traffic',
    scalars: [],
    tables: [
      {
        name: 'ifXTable',
        oid: '1.3.6.1.2.1.31.1.1',
        columns: [
          { oid: '1.3.6.1.2.1.31.1.1.1.1', name: 'ifName', help: '接口名（关联键：接口一律以 ifName 为关联键，ifIndex 只作属性）', helpEn: 'Interface name (index key: interfaces are always joined by ifName; ifIndex is attribute-only)', lookup: true },
          { oid: '1.3.6.1.2.1.31.1.1.1.6', name: 'ifHCInOctets', unit: 'octets', help: '入流量（64 位，流量唯一合法口径——只许差分出速率上图）', helpEn: 'Ingress octets (64-bit; the only valid traffic counter — chart only as a rate from deltas)' },
          { oid: '1.3.6.1.2.1.31.1.1.1.7', name: 'ifHCInUcastPkts', unit: 'packets', help: '入单播包（64 位）', helpEn: 'Ingress unicast packets (64-bit)' },
          { oid: '1.3.6.1.2.1.31.1.1.1.10', name: 'ifHCOutOctets', unit: 'octets', help: '出流量（64 位）', helpEn: 'Egress octets (64-bit)' },
          { oid: '1.3.6.1.2.1.31.1.1.1.11', name: 'ifHCOutUcastPkts', unit: 'packets', help: '出单播包（64 位）', helpEn: 'Egress unicast packets (64-bit)' },
          { oid: '1.3.6.1.2.1.31.1.1.1.15', name: 'ifHighSpeed', unit: 'Mbps', help: '接口速率（利用率唯一合法分母，禁用 ifSpeed 做分母）', helpEn: 'Interface speed (the only valid utilization denominator; using ifSpeed as denominator is forbidden)' },
        ],
      },
      {
        name: 'ifTable',
        oid: '1.3.6.1.2.1.2.2.1',
        columns: [
          { oid: '1.3.6.1.2.1.2.2.1.7', name: 'ifAdminStatus', help: '管理状态（状态带不画折线）', helpEn: 'Admin status (state band, no line chart)' },
          { oid: '1.3.6.1.2.1.2.2.1.8', name: 'ifOperStatus', help: '运行状态（画状态带；admin 与 oper 必须可对照）', helpEn: 'Oper status (state band; must be comparable with admin status)' },
          { oid: '1.3.6.1.2.1.2.2.1.9', name: 'ifLastChange', unit: '10ms ticks', help: '状态变化时刻（须结合 sysUpTime 换算真实时刻，禁显 TimeTicks 原值）', helpEn: 'Last status-change time (convert with sysUpTime to wall-clock; never show raw TimeTicks)' },
          { oid: '1.3.6.1.2.1.2.2.1.12', name: 'ifInUcastPkts', unit: 'packets', help: '入单播包', helpEn: 'Ingress unicast packets' },
          { oid: '1.3.6.1.2.1.2.2.1.13', name: 'ifInDiscards', unit: 'packets', help: '入丢弃（清零兜底同规）', helpEn: 'Ingress discards (counter-reset fallback applies)' },
          { oid: '1.3.6.1.2.1.2.2.1.14', name: 'ifInErrors', unit: 'packets', help: '入错包', helpEn: 'Ingress errors' },
          { oid: '1.3.6.1.2.1.2.2.1.19', name: 'ifOutDiscards', unit: 'packets', help: '出丢弃', helpEn: 'Egress discards' },
          { oid: '1.3.6.1.2.1.2.2.1.20', name: 'ifOutErrors', unit: 'packets', help: '出错包', helpEn: 'Egress errors' },
        ],
      },
    ],
  },
  {
    key: 'entity_health',
    tier: 'health',
    scalars: [],
    tables: [
      {
        name: 'entPhySensorTable',
        oid: '1.3.6.1.2.1.99.1.1.1',
        columns: [
          { oid: '1.3.6.1.2.1.99.1.1.1.1.1', name: 'entPhySensorType', help: '传感器类型（温度/风扇/电源等读数类型）', helpEn: 'Sensor type (temperature/fan/psu etc. reading kinds)' },
          { oid: '1.3.6.1.2.1.99.1.1.1.1.4', name: 'entPhySensorValue', help: '传感器读数（健康档核心值）', helpEn: 'Sensor reading (core health-tier value)' },
          { oid: '1.3.6.1.2.1.99.1.1.1.1.5', name: 'entPhySensorOperStatus', help: '传感器运行状态', helpEn: 'Sensor operational status' },
        ],
      },
      {
        name: 'hrProcessorTable',
        oid: '1.3.6.1.2.1.25.3.3.1.2',
        columns: [
          { oid: '1.3.6.1.2.1.25.3.3.1.2', name: 'hrProcessorLoad', unit: 'percent', help: '主机/BMC 类 CPU 负载（网络设备 CPU 多为厂商私有，按基线登记逐家补）', helpEn: 'Host/BMC CPU load (network-device CPU is mostly vendor-private; add per vendor via the baseline registry)' },
        ],
      },
    ],
  },
  {
    key: 'entity_assets',
    tier: 'asset',
    scalars: [],
    tables: [
      {
        name: 'entPhysicalTable',
        oid: '1.3.6.1.2.1.47.1.1.1',
        columns: [
          { oid: '1.3.6.1.2.1.47.1.1.1.1.2', name: 'entPhysicalDescr', help: '部件描述', helpEn: 'Component description' },
          { oid: '1.3.6.1.2.1.47.1.1.1.1.4', name: 'entPhysicalContainedIn', help: '部件层级（父部件索引）', helpEn: 'Component hierarchy (parent component index)' },
          { oid: '1.3.6.1.2.1.47.1.1.1.1.5', name: 'entPhysicalClass', help: '部件类别', helpEn: 'Component class' },
          { oid: '1.3.6.1.2.1.47.1.1.1.1.7', name: 'entPhysicalName', help: '部件名', helpEn: 'Component name' },
          { oid: '1.3.6.1.2.1.47.1.1.1.1.11', name: 'entPhysicalSerialNum', help: '部件序列号（资产台账）', helpEn: 'Component serial number (asset ledger)' },
        ],
      },
    ],
  },
  {
    key: 'lldp_neighbor',
    label: 'lldp_neighbor · LLDP 邻居',
    labelEn: 'lldp_neighbor · LLDP neighbors',
    tier: 'neighbor',
    note: 'lldpRemTable 六列（600s 拓扑专项，不进常规轮询集）；按需勾入，不在设备默认集',
    noteEn: 'Six lldpRemTable columns (600s topology-specific, outside the regular poll set); opt-in, not in the device default set',
    mibRef: 'LLDP-MIB（IEEE 802.1AB）',
    mibRefEn: 'LLDP-MIB (IEEE 802.1AB)',
    optIn: true,
    scalars: [],
    tables: [
      {
        name: 'lldpRemTable',
        oid: '1.0.8802.1.1.2.1.4.1.1',
        columns: [
          { oid: '1.0.8802.1.1.2.1.4.1.1.4', name: 'lldpRemChassisIdSubtype', help: '邻居机箱 ID 类型', helpEn: 'Neighbor chassis ID subtype' },
          { oid: '1.0.8802.1.1.2.1.4.1.1.5', name: 'lldpRemChassisId', help: '邻居机箱 ID', helpEn: 'Neighbor chassis ID' },
          { oid: '1.0.8802.1.1.2.1.4.1.1.6', name: 'lldpRemPortIdSubtype', help: '邻居端口 ID 类型', helpEn: 'Neighbor port ID subtype' },
          { oid: '1.0.8802.1.1.2.1.4.1.1.7', name: 'lldpRemPortId', help: '邻居端口 ID', helpEn: 'Neighbor port ID' },
          { oid: '1.0.8802.1.1.2.1.4.1.1.9', name: 'lldpRemSysName', help: '邻居系统名', helpEn: 'Neighbor system name' },
          { oid: '1.0.8802.1.1.2.1.4.1.1.10', name: 'lldpRemSysDesc', help: '邻居系统描述', helpEn: 'Neighbor system description' },
        ],
      },
    ],
  },
  {
    key: 'ups',
    tier: 'health',
    upsOnly: true,
    scalars: [
      { oid: '1.3.6.1.2.1.33.1.2.1', name: 'upsBatteryStatus', help: '电池状态', helpEn: 'Battery status' },
      { oid: '1.3.6.1.2.1.33.1.2.2', name: 'upsSecondsOnBattery', unit: 'seconds', help: '电池供电时长', helpEn: 'Time on battery' },
      { oid: '1.3.6.1.2.1.33.1.2.3', name: 'upsEstimatedMinutesRemaining', unit: 'minutes', help: '预计剩余供电分钟', helpEn: 'Estimated runtime remaining (minutes)' },
      { oid: '1.3.6.1.2.1.33.1.2.4', name: 'upsEstimatedChargeRemaining', unit: 'percent', help: '预计剩余电量', helpEn: 'Estimated charge remaining' },
      { oid: '1.3.6.1.2.1.33.1.4.1', name: 'upsOutputSource', help: '输出来源', helpEn: 'Output source' },
      { oid: '1.3.6.1.2.1.33.1.6.1', name: 'upsAlarmsPresent', help: '当前告警数', helpEn: 'Active alarm count' },
    ],
    tables: [],
  },
];


// ---- OID 分类智能推荐（2026-12-10 原项目功能补齐）----
// 分类键与后端 mibsem 语义族同键同口径（if_traffic/if_errors/cpu_util…），
// 目录内标准 OID 按族归类；传感器表为温度/风扇/电源统一表，归 health_sensor 一类。
export type OIDCategoryKey =
  | 'if_traffic' | 'if_errors' | 'if_status' | 'cpu_util' | 'health_sensor'
  | 'system' | 'asset' | 'lldp' | 'ups';

export const OID_CATEGORIES: Array<{ key: OIDCategoryKey; labelKey: MsgKey }> = [
  { key: 'if_traffic', labelKey: 'cg.cat.if_traffic' },
  { key: 'if_errors', labelKey: 'cg.cat.if_errors' },
  { key: 'if_status', labelKey: 'cg.cat.if_status' },
  { key: 'cpu_util', labelKey: 'cg.cat.cpu_util' },
  { key: 'health_sensor', labelKey: 'cg.cat.health_sensor' },
  { key: 'system', labelKey: 'cg.cat.system' },
  { key: 'asset', labelKey: 'cg.cat.asset' },
  { key: 'lldp', labelKey: 'cg.cat.lldp' },
  { key: 'ups', labelKey: 'cg.cat.ups' },
];

const OID_CATEGORY_OF: Record<string, OIDCategoryKey> = {
  // 接口流量（mibsem if_traffic 族同源 IF-MIB HC 列）
  '1.3.6.1.2.1.31.1.1.1.6': 'if_traffic',   // ifHCInOctets
  '1.3.6.1.2.1.31.1.1.1.7': 'if_traffic',   // ifHCInUcastPkts
  '1.3.6.1.2.1.31.1.1.1.10': 'if_traffic',  // ifHCOutOctets
  '1.3.6.1.2.1.31.1.1.1.11': 'if_traffic',  // ifHCOutUcastPkts
  '1.3.6.1.2.1.31.1.1.1.15': 'if_traffic',  // ifHighSpeed（利用率分母）
  // 接口错包/丢包（mibsem if_errors 族）
  '1.3.6.1.2.1.2.2.1.13': 'if_errors',      // ifInDiscards
  '1.3.6.1.2.1.2.2.1.14': 'if_errors',      // ifInErrors
  '1.3.6.1.2.1.2.2.1.19': 'if_errors',      // ifOutDiscards
  '1.3.6.1.2.1.2.2.1.20': 'if_errors',      // ifOutErrors
  // 接口状态
  '1.3.6.1.2.1.2.2.1.7': 'if_status',       // ifAdminStatus
  '1.3.6.1.2.1.2.2.1.8': 'if_status',       // ifOperStatus
  '1.3.6.1.2.1.2.2.1.9': 'if_status',       // ifLastChange
  // CPU（mibsem cpu_util 族标准路）
  '1.3.6.1.2.1.25.3.3.1.2': 'cpu_util',     // hrProcessorLoad
  // 健康传感器（温度/风扇/电源统一表，mibsem temperature/fan_status/power_status 标准路）
  '1.3.6.1.2.1.99.1.1.1.1.1': 'health_sensor', // entPhySensorType
  '1.3.6.1.2.1.99.1.1.1.1.4': 'health_sensor', // entPhySensorValue
  '1.3.6.1.2.1.99.1.1.1.1.5': 'health_sensor', // entPhySensorOperStatus
  // 系统
  '1.3.6.1.2.1.1.3': 'system',              // sysUpTime
  '1.3.6.1.2.1.1.1': 'system',              // sysDescr
  '1.3.6.1.2.1.1.2': 'system',              // sysObjectID
  '1.3.6.1.2.1.1.4': 'system',              // sysContact
  '1.3.6.1.2.1.1.5': 'system',              // sysName
  '1.3.6.1.2.1.1.6': 'system',              // sysLocation
  '1.3.6.1.2.1.1.7': 'system',              // sysServices
  // 资产
  '1.3.6.1.2.1.47.1.1.1.1.2': 'asset',
  '1.3.6.1.2.1.47.1.1.1.1.4': 'asset',
  '1.3.6.1.2.1.47.1.1.1.1.5': 'asset',
  '1.3.6.1.2.1.47.1.1.1.1.7': 'asset',
  '1.3.6.1.2.1.47.1.1.1.1.11': 'asset',
  // LLDP 邻居
  '1.0.8802.1.1.2.1.4.1.1.4': 'lldp',
  '1.0.8802.1.1.2.1.4.1.1.5': 'lldp',
  '1.0.8802.1.1.2.1.4.1.1.6': 'lldp',
  '1.0.8802.1.1.2.1.4.1.1.7': 'lldp',
  '1.0.8802.1.1.2.1.4.1.1.9': 'lldp',
  '1.0.8802.1.1.2.1.4.1.1.10': 'lldp',
  // UPS 电源
  '1.3.6.1.2.1.33.1.2.1': 'ups',
  '1.3.6.1.2.1.33.1.2.2': 'ups',
  '1.3.6.1.2.1.33.1.2.3': 'ups',
  '1.3.6.1.2.1.33.1.2.4': 'ups',
  '1.3.6.1.2.1.33.1.4.1': 'ups',
  '1.3.6.1.2.1.33.1.6.1': 'ups',
};

export function oidCategoryOf(oid: string): OIDCategoryKey | undefined {
  return OID_CATEGORY_OF[oid];
}

export function oidCategoryLabel(key: OIDCategoryKey): string {
  const c = OID_CATEGORIES.find((x) => x.key === key);
  return c ? libT(c.labelKey) : key;
}

// ---- 双语取词函数（渲染时调用 tr；顶层不放 tr，切语言即时生效）----

/** 采集档双语名（主周期轮询档 / Main polling tier 等） */
export function tierLabel(tier: CatalogTier): string {
  return TIER_LABEL[tier] ? libT(TIER_LABEL[tier]) : tier;
}

/** 功能面/模块双语名：有登记数据字段的条目（lldp 红线块）走 *En 对照，其余按 key 走字典。 */
export function moduleLabel(m: CatalogModule): string {
  if (m.label != null) return tr(m.label, m.labelEn ?? m.label);
  return libT(`cg.module.${m.key}.label` as MsgKey);
}

/** 模块注记双语（口径同上） */
export function moduleNote(m: CatalogModule): string {
  if (m.note != null) return tr(m.note, m.noteEn ?? m.note);
  return libT(`cg.module.${m.key}.note` as MsgKey);
}

/** 模块出处（MIB + RFC）双语（口径同上） */
export function moduleMibRef(m: CatalogModule): string {
  if (m.mibRef != null) return tr(m.mibRef, m.mibRefEn ?? m.mibRef);
  return libT(`cg.module.${m.key}.mibRef` as MsgKey);
}

/** OID/表列帮助文案双语；无 help 时返回 undefined */
export function oidHelp(o: { help?: string; helpEn?: string }): string | undefined {
  return o.help ? tr(o.help, o.helpEn ?? o.help) : undefined;
}

// DefaultSetModules(deviceType) 前端同款（权威 backend collectdefaults.go；生成层预言机兜底）。
export function applicableModuleKeys(deviceType: string | null | undefined): string[] {
  const mods = ['system_poll', 'if_mib', 'entity_health', 'entity_assets', 'system_assets'];
  if (deviceType === 'ups') mods.push('ups');
  return mods;
}

// 所选设备并集口径的模块清单（含 per-device 适用标记；适用关系=平台既有 DefaultSetModules 口径）。
export function moduleApplicability(deviceTypes: string[]): Record<string, number> {
  const out: Record<string, number> = {};
  for (const m of CONFIG_MODULES) {
    let n = 0;
    for (const t of deviceTypes) {
      if (m.upsOnly ? t === 'ups' : applicableModuleKeys(t).includes(m.key)) n++;
    }
    if (m.optIn) n = deviceTypes.length; // opt-in 模块对所有设备开放勾选（生成层按勾选集装配）
    out[m.key] = n;
  }
  return out;
}

export function moduleByKey(key: string): CatalogModule | undefined {
  return CONFIG_MODULES.find((m) => m.key === key);
}

// 模块内可勾选对象（标量 + 表列；表根 OID 不单测——选择集粒度=列）。
export function checkableOIDs(m: CatalogModule): Array<{ oid: string; name: string; kind: 'scalar' | 'column'; unit?: string; help?: string; helpEn?: string; table?: string; lookup?: boolean }> {
  const out: Array<{ oid: string; name: string; kind: 'scalar' | 'column'; unit?: string; help?: string; helpEn?: string; table?: string; lookup?: boolean }> = [];
  for (const s of m.scalars) out.push({ oid: s.oid, name: s.name, kind: 'scalar', unit: s.unit, help: s.help, helpEn: s.helpEn });
  for (const t of m.tables) for (const c of t.columns) out.push({ oid: c.oid, name: c.name, kind: 'column', unit: c.unit, help: c.help, helpEn: c.helpEn, table: t.name, lookup: c.lookup });
  return out;
}

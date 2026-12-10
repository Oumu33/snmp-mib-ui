// 件3 平台总览纯逻辑：四态分段（未知灰、绝不涂绿）、跳转路由、状态文案映射、演示计数汇总。
// 双语（ 件一·7； 面3/面6 入字典）：用户可见文案一律走字典键（ov.*），
// libT 在调用（渲染）期按当前语言取词；未设语言恒为中文，既有 node:test 断言不变。
import type { MsgKey } from '../i18n/zh';
import { libT } from '../i18n/libt.ts';
import { zh as DICT_ZH } from '../i18n/zh';
import type { OverviewAnomaly, OverviewBlock, OverviewData, OverviewHealth, OverviewOrderItem } from './overviewApi';

export type OvTone = 'ok' | 'warn' | 'down' | 'unknown';

export interface OvSegment {
  key: string;
  tone: OvTone;
  label: string;
  count: number;
}

/** 健康四态分段：health=null（健康数据不可读）返回 null，由界面显示「未知」。 */
export function healthSegments(h: OverviewHealth | null | undefined): OvSegment[] | null {
  if (!h) return null;
  return [
    { key: 'ok', tone: 'ok', label: libT('ov.health.ok'), count: h.ok },
    { key: 'warn', tone: 'warn', label: libT('ov.health.warn'), count: h.warn },
    { key: 'down', tone: 'down', label: libT('ov.health.down'), count: h.down },
    { key: 'unknown', tone: 'unknown', label: libT('ov.health.unknown'), count: h.unknown },
  ];
}

export function toneVar(tone: OvTone): string {
  switch (tone) {
    case 'ok':
      return 'var(--state-ok)';
    case 'warn':
      return 'var(--state-warn)';
    case 'down':
      return 'var(--state-down)';
    default:
      return 'var(--state-unknown)';
  }
}

export function toneBadgeClass(tone: OvTone): string {
  switch (tone) {
    case 'ok':
      return 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]';
    case 'warn':
      return 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]';
    case 'down':
      return 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]';
    default:
      return 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]';
  }
}

/** 块内取值：块不可用（available=false 或 data=null）→ null（界面显示「未知」）。 */
export function blockValue<T, R>(b: OverviewBlock<T> | null | undefined, pick: (d: T) => R): R | null {
  if (!b || !b.available || b.data == null) return null;
  return pick(b.data);
}

export function fmtCount(n: number | null | undefined): string {
  return n == null ? libT('ov.fmt.unknown') : String(n);
}

/** Agent 分布分段（在线绿、迟到黄、失联红、未装/其它灰）+ 主机页筛选值。 */
export function agentSegments(a: { online: number; late: number; offline: number; not_installed: number; other: number } | null): Array<OvSegment & { filter: string | null }> | null {
  if (!a) return null;
  return [
    { key: 'online', tone: 'ok', label: libT('ov.agent.seg.online'), count: a.online, filter: 'online' },
    { key: 'late', tone: 'warn', label: libT('ov.agent.seg.late'), count: a.late, filter: 'late' },
    { key: 'offline', tone: 'down', label: libT('ov.agent.seg.offline'), count: a.offline, filter: 'offline' },
    { key: 'not_installed', tone: 'unknown', label: libT('ov.agent.seg.not_installed'), count: a.not_installed, filter: 'not_installed' },
    { key: 'other', tone: 'unknown', label: libT('ov.agent.seg.other'), count: a.other, filter: null },
  ];
}

// 订单状态 → 语义 + 字典键（文案一律走字典； 面3）
const ORDER_STATUS: Record<string, { tone: OvTone; key: MsgKey }> = {
  succeeded: { tone: 'ok', key: 'ov.order.status.succeeded' },
  partial_failed: { tone: 'warn', key: 'ov.order.status.partial_failed' },
  failed: { tone: 'down', key: 'ov.order.status.failed' },
  rolled_back: { tone: 'warn', key: 'ov.order.status.rolled_back' },
  running: { tone: 'unknown', key: 'ov.order.status.running' },
  queued: { tone: 'unknown', key: 'ov.order.status.queued' },
  draft: { tone: 'unknown', key: 'ov.order.status.draft' },
};

export function orderStatusMeta(s: string): { tone: OvTone; label: string } {
  const m = ORDER_STATUS[s];
  if (!m) return { tone: 'unknown', label: s || libT('ov.fmt.unknown') };
  return { tone: m.tone, label: libT(m.key) };
}

// 订单类型 → 字典键
const ORDER_TYPE_KEY: Record<string, MsgKey> = {
  install: 'ov.order.type.install',
  upgrade: 'ov.order.type.upgrade',
  uninstall: 'ov.order.type.uninstall',
  config_update: 'ov.order.type.config_update',
  rollback: 'ov.order.type.rollback',
};

/** 部署订单类型文案（渲染期随语言取值；未识别键原样返回）。 */
export function orderTypeLabel(k: string): string {
  const key = ORDER_TYPE_KEY[k];
  return key ? libT(key) : k;
}

// 探活结论 → 字典键
const PROBE_KEY: Record<string, MsgKey> = {
  ok: 'ov.probe.ok',
  auth_failed: 'ov.probe.auth_failed',
  timeout_unreachable: 'ov.probe.timeout_unreachable',
  view_no_data: 'ov.probe.view_no_data',
  unsupported: 'ov.probe.unsupported',
  never_probed: 'ov.probe.never_probed',
};

/** 探活结论中文标签表（恒中文，取字典 zh 轨；node:test 断言引用此导出）。 */
export const PROBE_LABEL: Record<string, string> = Object.fromEntries(
  Object.entries(PROBE_KEY).map(([k, key]) => [k, DICT_ZH[key]]),
);

/** 探活结论本地化标签表：渲染期调用（libT 随当前语言即时生效）。 */
export function probeLabels(): Record<string, string> {
  return Object.fromEntries(Object.entries(PROBE_KEY).map(([k, key]) => [k, libT(key)]));
}

export function probeTone(k: string): OvTone {
  if (k === 'ok') return 'ok';
  if (k === 'auth_failed' || k === 'timeout_unreachable') return 'down';
  if (k === 'view_no_data') return 'warn';
  return 'unknown';
}

// 漂移对账结论 → 字典键
const DRIFT_KEY: Record<string, MsgKey> = {
  in_sync: 'ov.drift.in_sync',
  drifted: 'ov.drift.drifted',
  host_unreachable: 'ov.drift.host_unreachable',
  never_dispatched: 'ov.drift.never_dispatched',
};

/** 漂移对账中文标签表（恒中文，取字典 zh 轨）。 */
export const DRIFT_LABEL: Record<string, string> = Object.fromEntries(
  Object.entries(DRIFT_KEY).map(([k, key]) => [k, DICT_ZH[key]]),
);

/** 漂移对账本地化标签表：渲染期调用（libT 随当前语言即时生效）。 */
export function driftLabels(): Record<string, string> {
  return Object.fromEntries(Object.entries(DRIFT_KEY).map(([k, key]) => [k, libT(key)]));
}

export function driftTone(k: string): OvTone {
  if (k === 'in_sync') return 'ok';
  if (k === 'drifted') return 'down';
  if (k === 'host_unreachable') return 'warn';
  return 'unknown';
}

/** 分布字典 → 分段（按数量降序，未识别键原样显示且灰）。 */
export function mapSegments(m: Record<string, number> | null | undefined, labels: Record<string, string>, tone: (k: string) => OvTone): OvSegment[] | null {
  if (!m) return null;
  return Object.entries(m)
    .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
    .map(([k, v]) => ({ key: k, tone: labels[k] ? tone(k) : 'unknown', label: labels[k] ?? k, count: v }));
}

/** 部署单跳转：有任务行跳任务详情，否则部署中心。 */
export function orderLink(o: Pick<OverviewOrderItem, 'task_id'>): string {
  return o.task_id != null ? `/tasks/${o.task_id}` : '/deploy-center';
}

// 异常次跳转链接名 → 字典键
const LINK_KEY: Record<string, MsgKey> = {
  task: 'ov.link.task',
  host: 'ov.link.host',
  deployCenter: 'ov.link.deployCenter',
};

/** 异常跳转：任务源→任务详情；事件源→事件中心（带级别筛选）。另给关联对象次跳转。 */
export function anomalyLinks(a: OverviewAnomaly): { primary: string; secondary: { to: string; label: string } | null } {
  if (a.source === 'task') {
    return { primary: `/tasks/${a.id}`, secondary: null };
  }
  const primary = `/events?severity=${encodeURIComponent(a.severity)}`;
  if (a.task_id != null) return { primary, secondary: { to: `/tasks/${a.task_id}`, label: libT(LINK_KEY.task) } };
  if (a.ref_type === 'host' && a.ref_id != null) return { primary, secondary: { to: `/hosts/${a.ref_id}`, label: libT(LINK_KEY.host) } };
  if (a.ref_type === 'deploy_order') return { primary, secondary: { to: '/deploy-center', label: libT(LINK_KEY.deployCenter) } };
  return { primary, secondary: null };
}

export function severityTone(s: string): OvTone {
  if (s === 'error') return 'down';
  if (s === 'warn') return 'warn';
  return 'unknown';
}

// 演示计数块名 / 不可用块名 → 字典键
const DEMO_KEY: Record<string, MsgKey> = {
  hosts: 'ov.demo.hosts',
  components: 'ov.demo.components',
  devices: 'ov.demo.devices',
  configTargets: 'ov.demo.configTargets',
};

/** 演示数据计数汇总（各块单列的 demo 数，块不可用不计）。 */
export function demoSummary(d: OverviewData | null): Array<{ label: string; count: number }> {
  if (!d) return [];
  const out: Array<{ label: string; count: number }> = [];
  const push = (key: MsgKey, n: number | null) => {
    if (n != null && n > 0) out.push({ label: libT(key), count: n });
  };
  push(DEMO_KEY.hosts, blockValue(d.hosts, (x) => x.demo));
  push(DEMO_KEY.components, blockValue(d.components, (x) => x.demo_instances));
  push(DEMO_KEY.devices, blockValue(d.devices, (x) => x.demo));
  push(DEMO_KEY.configTargets, blockValue(d.config_drift, (x) => x.demo));
  return out;
}

// 不可用块名（块名 + 对应健康块名）→ 字典键
const BLOCK_KEY: Array<{ block: MsgKey; health: MsgKey; pick: (d: OverviewData) => OverviewBlock<unknown> | undefined }> = [
  { block: 'ov.block.hosts', health: 'ov.blockHealth.hosts', pick: (d) => d.hosts },
  { block: 'ov.block.agents', health: 'ov.blockHealth.agents', pick: (d) => d.agents },
  { block: 'ov.block.components', health: 'ov.blockHealth.components', pick: (d) => d.components },
  { block: 'ov.block.devices', health: 'ov.blockHealth.devices', pick: (d) => d.devices },
  { block: 'ov.block.configDrift', health: 'ov.blockHealth.configDrift', pick: (d) => d.config_drift },
  { block: 'ov.block.recentDeploys', health: 'ov.blockHealth.recentDeploys', pick: (d) => d.recent_orders },
  { block: 'ov.block.recentAnomalies', health: 'ov.blockHealth.recentAnomalies', pick: (d) => d.recent_anomalies },
];

/** 不可用块原因清单（报错平铺，不藏进 ⓘ）。 */
export function unavailableReasons(d: OverviewData | null): Array<{ block: string; reason: string }> {
  if (!d) return [];
  const out: Array<{ block: string; reason: string }> = [];
  for (const { block, health, pick } of BLOCK_KEY) {
    const b = pick(d);
    if (!b) continue;
    const blockName = libT(block);
    if (!b.available) out.push({ block: blockName, reason: b.reason || libT('ov.reason.dataUnreadable') });
    else if (b.reason) out.push({ block: blockName, reason: b.reason });
    if (b.health_available === false) out.push({ block: libT(health), reason: b.health_reason || libT('ov.reason.healthUnreadable') });
  }
  return out;
}

// 件13 实例状态复探：纯逻辑（状态 → 徽标语义/文案、对账行索引）。无 DOM/网络依赖，node:test 直测。
// 色语义：正常=ok 绿、警告=warn 黄、异常=down 红、未知=unknown 灰；未登记值一律按未知（不涂绿）。
// 文案（ 面3 入字典）：一律走字典键（rs.*），libT 渲染/调用期取词；未设语言恒为中文。
import type { MsgKey } from '../i18n/zh';
import { libT } from '../i18n/libt.ts';

export type StateKey = 'ok' | 'warn' | 'down' | 'unknown';

export interface StatusMeta {
  state: StateKey;
  label: string;
}

/** GET /api/reconcile/last 的对账行（与后端 repo.ReconcileState 同形）。 */
export interface ReconcileStateRow {
  instance_id: number;
  host_id: number;
  component_key: string;
  kind: 'service' | 'oneshot' | string;
  channel: 'systemd' | 'docker' | string;
  source: string;
  observed: string;
  registered_status: string;
  final_status: string;
  mismatch: boolean;
  reason: string;
  evidence?: unknown;
  restart_count: number | null;
  exit_code: number | null;
  since_at: number | null;
  checked_at: number;
  flipped_at: number | null;
}

// 实例状态值 → 徽标语义（语义与语言无关）；label 在 instanceStatusMeta 内按字典键现取。
const INSTANCE_STATUS: Record<string, { state: StateKey; key: MsgKey }> = {
  running: { state: 'ok', key: 'rs.inst.running' },
  degraded: { state: 'warn', key: 'rs.inst.degraded' },
  down: { state: 'down', key: 'rs.inst.down' },
  unknown: { state: 'unknown', key: 'rs.inst.unknown' },
  deploying: { state: 'unknown', key: 'rs.inst.deploying' },
  undeployed: { state: 'unknown', key: 'rs.inst.undeployed' },
  oneshot_succeeded: { state: 'ok', key: 'rs.inst.oneshot_succeeded' },
  oneshot_failed: { state: 'down', key: 'rs.inst.oneshot_failed' },
  oneshot_never_run: { state: 'unknown', key: 'rs.inst.oneshot_never_run' },
};

/** 实例状态值 → 徽标语义（未登记值按未知灰，文案保留原值）。 */
export function instanceStatusMeta(status: string | null | undefined): StatusMeta {
  if (!status) return { state: 'unknown', label: libT('rs.fmt.unknown') };
  const m = INSTANCE_STATUS[status];
  return m ? { state: m.state, label: libT(m.key) } : { state: 'unknown', label: status };
}

/**
 * 平台登记态的展示：一次性工具（对账行 kind=oneshot）永不显示「运行中」——
 * 部署链遗留的 running 登记按「最近运行：未知」灰显，等复探给出最近运行结论。
 */
export function registeredStatusMeta(status: string | null | undefined, row?: ReconcileStateRow): StatusMeta {
  if (row?.kind === 'oneshot' && status === 'running') {
    return { state: 'unknown', label: libT('rs.recent.unknown') };
  }
  return instanceStatusMeta(status);
}

/** 真实状态（复探结论）；从未复探=未知灰「未复探」。 */
export function reconciledStatusMeta(row?: ReconcileStateRow): StatusMeta {
  if (!row) return { state: 'unknown', label: libT('rs.notProbed') };
  const m = instanceStatusMeta(row.final_status);
  if (row.kind === 'oneshot' && row.final_status === 'running') {
    return { state: 'unknown', label: libT('rs.recent.unknown') }; // 防御：一次性工具不许出现 running
  }
  return m;
}

// 进程观察值 → 字典键（文案一律走字典； 面3）
const OBSERVED_KEY: Record<string, MsgKey> = {
  running: 'rs.observed.running',
  exited: 'rs.observed.exited',
  failed: 'rs.observed.failed',
  absent: 'rs.observed.absent',
  restart_loop: 'rs.observed.restart_loop',
  transitional: 'rs.observed.transitional',
  unknown: 'rs.observed.unknown',
  succeeded: 'rs.observed.succeeded',
  never_run: 'rs.observed.never_run',
};

export function observedLabel(observed: string | null | undefined): string {
  if (!observed) return '—';
  const key = OBSERVED_KEY[observed];
  return key ? libT(key) : observed;
}

// 对账来源 → 字典键（文案一律走字典； 面3）
const SOURCE_KEY: Record<string, MsgKey> = {
  ssh_systemd: 'rs.source.ssh_systemd',
  ssh_docker: 'rs.source.ssh_docker',
  agent_snapshot: 'rs.source.agent_snapshot',
  oneshot_record: 'rs.source.oneshot_record',
  channel_unavailable: 'rs.source.channel_unavailable',
};

export function sourceLabel(source: string | null | undefined): string {
  if (!source) return '—';
  const key = SOURCE_KEY[source];
  return key ? libT(key) : source;
}

/** 对账行按实例 id 索引。 */
export function indexByInstance(rows: ReconcileStateRow[] | null | undefined): Map<number, ReconcileStateRow> {
  const m = new Map<number, ReconcileStateRow>();
  for (const r of rows ?? []) m.set(r.instance_id, r);
  return m;
}

/** Tracker 色（tremor 色名）。 */
export function trackerColor(state: StateKey): 'emerald' | 'amber' | 'red' | 'zinc' {
  switch (state) {
    case 'ok':
      return 'emerald';
    case 'warn':
      return 'amber';
    case 'down':
      return 'red';
    default:
      return 'zinc';
  }
}

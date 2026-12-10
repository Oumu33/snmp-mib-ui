// 件1 配置管理页纯逻辑：状态色口径（未知灰、警告黄、异常红、正常绿——没有真实来源的一律未知）、
// 清单汇总计数、清单筛选、版本可操作性判定、行级文本 diff（两份真实版本全文对比）。
import type { ConfigManagementRowOut } from '../api/client';
// 标签双语（ 面3 入字典）：文案一律走字典键（cm.*），libT 渲染/调用期取词。
import type { MsgKey } from '../i18n/zh';
import { libT } from '../i18n/libt.ts';

export type Tone = 'ok' | 'warn' | 'down' | 'unknown';

export interface StateMeta {
  tone: Tone;
  label: string;
}

// 色调口径表（tone 与语言无关）；文案在 driftMeta/healthMeta 内按字典键现取。
const DRIFT_TONE: Record<string, Tone> = {
  in_sync: 'ok',
  drifted: 'down',
  host_unreachable: 'warn',
  never_dispatched: 'unknown',
};

const DRIFT_KEY: Record<string, MsgKey> = {
  in_sync: 'cm.drift.in_sync',
  drifted: 'cm.drift.drifted',
  host_unreachable: 'cm.drift.host_unreachable',
  never_dispatched: 'cm.drift.never_dispatched',
};

/** 漂移状态：取 drift_status 原值映射；空串=该实例无受管文件（未纳管）；未识别值原样显示且灰。 */
export function driftMeta(status: string | null | undefined): StateMeta {
  if (!status) return { tone: 'unknown', label: libT('cm.drift.unmanaged') };
  const key = DRIFT_KEY[status];
  return { tone: DRIFT_TONE[status] ?? 'unknown', label: key ? libT(key) : status };
}

const HEALTH_TONE: Record<string, Tone> = {
  ok: 'ok',
  warn: 'warn',
  down: 'down',
  grey: 'unknown',
  unknown: 'unknown',
};

const HEALTH_KEY: Record<string, MsgKey> = {
  ok: 'cm.health.ok',
  warn: 'cm.health.warn',
  down: 'cm.health.down',
  grey: 'cm.health.grey',
  unknown: 'cm.health.unknown',
};

/** 实例健康：取健康合成原值；无记录（computedAt=null）一律未知，不论 state 为何。 */
export function healthMeta(state: string | null | undefined, computedAt: number | null | undefined): StateMeta {
  if (computedAt == null || !state) return { tone: 'unknown', label: libT('cm.fmt.unknown') };
  const key = HEALTH_KEY[state];
  return { tone: HEALTH_TONE[state] ?? 'unknown', label: key ? libT(key) : state };
}

export function toneClass(tone: Tone): string {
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

export function toneDot(tone: Tone): string {
  return tone === 'ok' ? 'var(--state-ok)' : tone === 'warn' ? 'var(--state-warn)' : tone === 'down' ? 'var(--state-down)' : 'var(--state-unknown)';
}

// 版本状态/来源标签：getter 形态保持 Record<string, string> 消费面（ConfigManagementPage 直接下标取用），
// 每次读取（渲染期）经 libT 按字典键现取——切语言即时生效。
export const VERSION_STATUS_LABEL: Record<string, string> = {
  get draft() { return libT('cm.verStatus.draft'); },
  get generated() { return libT('cm.verStatus.generated'); },
  get dispatched() { return libT('cm.verStatus.dispatched'); },
  get verifying() { return libT('cm.verStatus.verifying'); },
  get active() { return libT('cm.verStatus.active'); },
  get dispatch_failed() { return libT('cm.verStatus.dispatch_failed'); },
  get verify_failed() { return libT('cm.verStatus.verify_failed'); },
  get rolled_back() { return libT('cm.verStatus.rolled_back'); },
  get superseded() { return libT('cm.verStatus.superseded'); },
};

export const VERSION_ORIGIN_LABEL: Record<string, string> = {
  get generated() { return libT('cm.verOrigin.generated'); },
  get edited() { return libT('cm.verOrigin.edited'); },
  get imported_from_host() { return libT('cm.verOrigin.imported_from_host'); },
  get rollback() { return libT('cm.verOrigin.rollback'); },
};

export function versionStatusTone(status: string): Tone {
  if (status === 'active') return 'ok';
  if (status === 'dispatch_failed' || status === 'verify_failed') return 'down';
  if (status === 'dispatched' || status === 'verifying') return 'warn';
  return 'unknown';
}

// 变更动作 → 字典键（文案一律走字典； 面3）
const CHANGE_ACTION_KEY: Record<string, MsgKey> = {
  config_target_auto_manage: 'cm.chg.config_target_auto_manage',
  config_generate: 'cm.chg.config_generate',
  config_draft_create: 'cm.chg.config_draft_create',
  config_draft_edit: 'cm.chg.config_draft_edit',
  config_dispatch: 'cm.chg.config_dispatch',
  config_state_move: 'cm.chg.config_state_move',
  config_activate: 'cm.chg.config_activate',
  config_adopt: 'cm.chg.config_adopt',
  adopt: 'cm.chg.adopt',
  config_rollback: 'cm.chg.config_rollback',
};

export function changeActionLabel(action: string): string {
  const key = CHANGE_ACTION_KEY[action];
  return key ? libT(key) : action;
}

export interface ConfigVersionLite {
  id: number;
  origin: string;
  status: string;
}

/** 草稿/生成态可下发（闸与校验由后端判定，这里只决定是否给入口）。 */
export function canDispatch(v: ConfigVersionLite): boolean {
  return v.status === 'draft' || v.status === 'generated';
}

/** 曾生效后被替代/已回滚的历史版本才给「回滚到此版」入口。 */
export function canRollbackTo(v: ConfigVersionLite): boolean {
  return v.status === 'superseded' || v.status === 'rolled_back';
}

export function canEditDraft(v: ConfigVersionLite): boolean {
  return v.status === 'draft' && v.origin !== 'imported_from_host';
}

export function canAdoptConfirm(v: ConfigVersionLite): boolean {
  return v.status === 'draft' && v.origin === 'imported_from_host';
}

export interface ConfigManagementSummary {
  hosts: number;
  instances: number;
  targets: number;
  unmanaged: number;
  inSync: number;
  drifted: number;
  driftUnknown: number;
  unreachable: number;
  healthDown: number;
  healthUnknown: number;
}

/** 清单汇总（逐行实数；实例级计数按实例去重）。 */
export function summarizeRows(rows: ConfigManagementRowOut[]): ConfigManagementSummary {
  const hosts = new Set<number>();
  const inst = new Map<number, ConfigManagementRowOut>();
  const s: ConfigManagementSummary = {
    hosts: 0, instances: 0, targets: 0, unmanaged: 0, inSync: 0, drifted: 0, driftUnknown: 0, unreachable: 0, healthDown: 0, healthUnknown: 0,
  };
  for (const r of rows) {
    hosts.add(r.host_id);
    if (!inst.has(r.instance_id)) inst.set(r.instance_id, r);
    if (r.target_id == null) {
      s.unmanaged += 1;
      continue;
    }
    s.targets += 1;
    const t = driftMeta(r.drift_status);
    if (r.drift_status === 'in_sync') s.inSync += 1;
    else if (r.drift_status === 'drifted') s.drifted += 1;
    else if (r.drift_status === 'host_unreachable') s.unreachable += 1;
    else if (t.tone === 'unknown') s.driftUnknown += 1;
  }
  for (const r of inst.values()) {
    const h = healthMeta(r.health, r.health_computed_at);
    if (h.tone === 'down') s.healthDown += 1;
    if (h.tone === 'unknown') s.healthUnknown += 1;
  }
  s.hosts = hosts.size;
  s.instances = inst.size;
  return s;
}

export type RowFilter = 'all' | 'unmanaged' | 'drifted' | 'drift_unknown' | 'health_down';

export function filterRows(rows: ConfigManagementRowOut[], f: RowFilter): ConfigManagementRowOut[] {
  switch (f) {
    case 'unmanaged':
      return rows.filter((r) => r.target_id == null);
    case 'drifted':
      return rows.filter((r) => r.target_id != null && r.drift_status === 'drifted');
    case 'drift_unknown':
      return rows.filter((r) => r.target_id != null && driftMeta(r.drift_status).tone === 'unknown');
    case 'health_down':
      return rows.filter((r) => healthMeta(r.health, r.health_computed_at).tone === 'down');
    default:
      return rows;
  }
}

export interface DiffLine {
  kind: 'same' | 'add' | 'del';
  text: string;
}

/** 行级 diff（LCS；超大文件截断比对并如实返回 truncated，不假装完整）。 */
export function lineDiff(before: string, after: string, maxLines = 2000): { lines: DiffLine[]; truncated: boolean } {
  let a = before.split('\n');
  let b = after.split('\n');
  const truncated = a.length > maxLines || b.length > maxLines;
  a = a.slice(0, maxLines);
  b = b.slice(0, maxLines);
  const n = a.length;
  const m = b.length;
  const dp: Uint32Array[] = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      dp[i][j] = a[i] === b[j] ? dp[i + 1][j + 1] + 1 : Math.max(dp[i + 1][j], dp[i][j + 1]);
    }
  }
  const lines: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < n && j < m) {
    if (a[i] === b[j]) {
      lines.push({ kind: 'same', text: a[i] });
      i++;
      j++;
    } else if (dp[i + 1][j] >= dp[i][j + 1]) {
      lines.push({ kind: 'del', text: a[i++] });
    } else {
      lines.push({ kind: 'add', text: b[j++] });
    }
  }
  while (i < n) lines.push({ kind: 'del', text: a[i++] });
  while (j < m) lines.push({ kind: 'add', text: b[j++] });
  return { lines, truncated };
}

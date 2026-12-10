// 件7 平台自身备份：设置页备份分组的纯逻辑（类型标签、间隔选项、保留份数步进钳制、调度状态色口径）。
// 状态色口径：正常=绿、警告=黄、异常=红、未知/停用=灰；没有真实来源的一律「未知 / —」。
// 双语（ 件一·7； 面3/面6 入字典）：标签类输出走字典键（bs.*），libT 调用期取词；
// 未设语言恒为中文，既有 node:test 断言不变。
import type { MsgKey } from '../i18n/zh';
import { libT } from '../i18n/libt.ts';

export type BackupTone = 'ok' | 'warn' | 'down' | 'unknown';

// 备份类型 → 字典键（文案一律走字典； 面3）
const BACKUP_KIND_KEY: Record<string, MsgKey> = {
  manual: 'bs.kind.manual',
  scheduled: 'bs.kind.scheduled',
  pre_action: 'bs.kind.pre_action',
  pre_restore: 'bs.kind.pre_restore',
};

export function backupKindLabel(kind: string | null | undefined): string {
  if (!kind) return libT('bs.fmt.unknown');
  const key = BACKUP_KIND_KEY[kind];
  return key ? libT(key) : kind;
}

export interface IntervalOption {
  value: string;
  label: string;
  hours: number;
}

// [小时数, 字典键]——固定五档的显示名走字典；取词在函数内做（ 面3）
const BASE_INTERVALS: Array<[number, MsgKey]> = [
  [6, 'bs.intervalOpt.h6'],
  [12, 'bs.intervalOpt.h12'],
  [24, 'bs.intervalOpt.h24'],
  [48, 'bs.intervalOpt.h48'],
  [168, 'bs.intervalOpt.h168'],
];

/** 间隔选项卡：固定五档；当前值不在其中（库里存了别的值）时补一档，保证选中态如实。
 *  非五档值的「{n} 小时」为数字格式化兜底（数据面，非文案映射）。 */
export function intervalOptions(current?: number | null): IntervalOption[] {
  const opts = BASE_INTERVALS.map(([h, key]) => ({ value: String(h), label: libT(key), hours: h }));
  if (current != null && current > 0 && !opts.some((o) => o.hours === current)) {
    opts.push({ value: String(current), label: libT('bs.intervalOpt.hours', { n: current }), hours: current });
    opts.sort((a, b) => a.hours - b.hours);
  }
  return opts;
}

export function intervalLabel(hours: number | null | undefined): string {
  if (hours == null || hours <= 0) return '—';
  const hit = BASE_INTERVALS.find(([h]) => h === hours);
  return hit ? libT(hit[1]) : libT('bs.intervalOpt.hours', { n: hours });
}

/** 保留份数步进：取整并钳到 [min, max]；非数字回落到 min。 */
export function clampKeep(v: number, min: number, max: number): number {
  if (!Number.isFinite(v)) return min;
  return Math.min(max, Math.max(min, Math.round(v)));
}

export interface ScheduleStateInput {
  settings?: { enabled: boolean } | null;
  scheduler_running?: boolean;
  root_writable?: boolean;
  last_error?: string | null;
}

/** 计划备份状态：无数据=未知灰；目录不可写/最近失败=红；停用=灰；启用但调度器没在跑=黄；在跑=绿。 */
export function scheduleStateMeta(st: ScheduleStateInput | null | undefined): { tone: BackupTone; label: string } {
  if (!st || !st.settings) return { tone: 'unknown', label: libT('bs.state.unknown') };
  if (st.root_writable === false) return { tone: 'down', label: libT('bs.state.rootNotWritable') };
  if (!st.settings.enabled) return { tone: 'unknown', label: libT('bs.state.disabled') };
  if (st.last_error) return { tone: 'down', label: libT('bs.state.lastFailed') };
  if (!st.scheduler_running) return { tone: 'warn', label: libT('bs.state.schedulerNotRunning') };
  return { tone: 'ok', label: libT('bs.state.running') };
}

/** 上次一键恢复开机换库结果。 */
export function bootRestoreMeta(status: string | null | undefined): { tone: BackupTone; label: string } {
  switch (status) {
    case 'applied':
      return { tone: 'ok', label: libT('bs.restore.applied') };
    case 'already_swapped':
      return { tone: 'ok', label: libT('bs.restore.alreadySwapped') };
    case 'failed':
      return { tone: 'down', label: libT('bs.restore.failed') };
    default:
      return { tone: 'unknown', label: status ? libT('bs.restore.unknownWith', { s: status }) : libT('bs.state.unknown') };
  }
}

export function backupToneClass(tone: BackupTone): string {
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

export interface ScheduleDraft {
  enabled: boolean;
  interval_hours: number;
  keep_scheduled: number;
  pre_action_enabled: boolean;
  keep_pre_action: number;
}

/** 草稿与已存设置是否不同（决定「保存」是否可点）。 */
export function scheduleDirty(draft: ScheduleDraft | null | undefined, saved: ScheduleDraft | null | undefined): boolean {
  if (!draft || !saved) return false;
  return (
    draft.enabled !== saved.enabled ||
    draft.interval_hours !== saved.interval_hours ||
    draft.keep_scheduled !== saved.keep_scheduled ||
    draft.pre_action_enabled !== saved.pre_action_enabled ||
    draft.keep_pre_action !== saved.keep_pre_action
  );
}

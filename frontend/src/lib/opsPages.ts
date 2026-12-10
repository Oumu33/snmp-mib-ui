import type {
  LogSource,
  QualityDeviceRow,
  QualityOut,
} from '../api/client';
import { tr } from '../i18n/tr.ts';

export const LOG_WINDOW_MAX_MS = 90 * 24 * 3_600_000;
export const LOG_SOURCES: readonly LogSource[] = ['platform', 'deploy', 'task'];

export function formatOpsApiError(err: unknown, actionLabel: string): string {
  if (err && typeof err === 'object') {
    const maybe = err as {
      status?: unknown;
      body?: { code?: unknown; message?: unknown };
      message?: unknown;
    };
    const status = typeof maybe.status === 'number' ? maybe.status : null;
    const code = maybe.body && typeof maybe.body.code === 'string' ? maybe.body.code : null;
    const msg =
      maybe.body && typeof maybe.body.message === 'string' && maybe.body.message
        ? maybe.body.message
        : typeof maybe.message === 'string' && maybe.message
          ? maybe.message
          : tr('请求失败', 'Request failed');
    const meta = [status ? `HTTP ${status}` : null, code].filter(Boolean).join(' / ');
    return meta
      ? tr('{label}失败（{meta}）：{msg}', '{label} failed ({meta}): {msg}', { label: actionLabel, meta, msg })
      : tr('{label}失败：{msg}', '{label} failed: {msg}', { label: actionLabel, msg });
  }
  return tr('{label}失败：{msg}', '{label} failed: {msg}', { label: actionLabel, msg: String(err) });
}

// ---- LogsPage helpers ----

export type LogWindowValidation =
  | { ok: true; from: number; to: number }
  | { ok: false; error: string };

export function validateLogWindow(
  quickHours: number,
  fromInput: string,
  toInput: string,
  nowMs: number,
): LogWindowValidation {
  if (quickHours > 0) {
    return { ok: true, from: nowMs - quickHours * 3_600_000, to: nowMs };
  }
  const to = toInput.trim() ? new Date(toInput).getTime() : nowMs;
  const from = fromInput.trim() ? new Date(fromInput).getTime() : to - 24 * 3_600_000;
  if (!Number.isFinite(from) || !Number.isFinite(to)) {
    return { ok: false, error: tr('自定义时间格式非法，请重新选择起止时间', 'Invalid custom time format; reselect the start and end time') };
  }
  if (from > to) {
    return { ok: false, error: tr('时间窗非法：开始时间晚于结束时间', 'Invalid time window: start time is after end time') };
  }
  if (to - from > LOG_WINDOW_MAX_MS) {
    return { ok: false, error: tr('时间窗超过后端上限（≤90 天），请收窄起止范围', 'Time window exceeds the backend limit (≤ 90 days); narrow the start/end range') };
  }
  return { ok: true, from, to };
}

export function toggleLogSource(selected: LogSource[], target: LogSource): LogSource[] {
  if (selected.includes(target)) {
    return selected.filter((s) => s !== target);
  }
  return [...selected, target];
}

export function logLevelMeta(level: string | null | undefined): {
  label: string;
  badgeClass: string;
} {
  switch (level) {
    case 'info':
      return {
        label: 'info',
        badgeClass: 'border-primary/40 bg-primary/10 text-[var(--accent-text)]',
      };
    case 'warn':
      return {
        label: 'warn',
        badgeClass:
          'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
      };
    case 'error':
      return {
        label: 'error',
        badgeClass:
          'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
      };
    default:
      return {
        label: level ? tr('未知 ({level})', 'Unknown ({level})', { level }) : tr('未知', 'Unknown'),
        badgeClass:
          'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
      };
  }
}

// ---- QualityPage helpers ----

export function qualityStateMeta(state: string | null | undefined): {
  norm: 'ok' | 'warn' | 'down' | 'grey' | 'unknown';
  label: string;
  badgeClass: string;
} {
  switch (state) {
    case 'ok':
      return {
        norm: 'ok',
        label: tr('正常 (ok)', 'OK (ok)'),
        badgeClass:
          'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
      };
    case 'warn':
      return {
        norm: 'warn',
        label: tr('警告 (warn)', 'Warn (warn)'),
        badgeClass:
          'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
      };
    case 'down':
      return {
        norm: 'down',
        label: tr('异常 (down)', 'Down (down)'),
        badgeClass:
          'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
      };
    case 'grey':
      return {
        norm: 'grey',
        label: tr('置灰 (grey)', 'Grey (grey)'),
        badgeClass:
          'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
      };
    default:
      return {
        norm: 'unknown',
        label: state ? tr('未知 ({state})', 'Unknown ({state})', { state }) : tr('未知', 'Unknown'),
        badgeClass:
          'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
      };
  }
}

export interface QualitySummaryStats {
  available: boolean;
  totalNodes: number | string;
  silentDevices: number | string;
  silentInstances: number | string;
  missingSeries: number | string;
  vmReachableText: string;
  vmReachableClass: string;
}

// 无观测或出错时如实呈「未知 / —」，绝不返回「正常」或绿色
export function deriveQualitySummary(
  q: QualityOut | null,
  error: string | null,
): QualitySummaryStats {
  const unknownBadge =
    'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]';
  if (error || !q || !q.available) {
    const unknownText = tr('未知', 'Unknown');
    return {
      available: false,
      totalNodes: unknownText,
      silentDevices: unknownText,
      silentInstances: unknownText,
      missingSeries: unknownText,
      vmReachableText: tr('未知（无合成记录）', 'Unknown (no synthesis record)'),
      vmReachableClass: unknownBadge,
    };
  }
  const vmText =
    q.vm_reachable === true
      ? tr('VM 可达', 'VM reachable')
      : q.vm_reachable === false
        ? tr('VM 不可达（全场置灰）', 'VM unreachable (all greyed)')
        : tr('未知', 'Unknown');
  const vmClass =
    q.vm_reachable === true
      ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
      : q.vm_reachable === false
        ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'
        : unknownBadge;
  return {
    available: true,
    totalNodes: q.counts?.nodes ?? q.freshness.length,
    silentDevices: q.silent_devices.length,
    silentInstances: q.silent_instances.length,
    missingSeries: q.missing_series.length,
    vmReachableText: vmText,
    vmReachableClass: vmClass,
  };
}

export function filterFreshnessByState(
  rows: QualityDeviceRow[],
  stateFilter: string,
): QualityDeviceRow[] {
  if (!stateFilter || stateFilter === 'all') return rows;
  return rows.filter((r) => qualityStateMeta(r.state).norm === stateFilter);
}

// ---- SettingsPage helpers ----

export function fmtBytes(n: number | null | undefined): string {
  if (typeof n !== 'number' || !Number.isFinite(n) || n < 0) return '—';
  if (n < 1024) return `${n} B`;
  const units = ['KB', 'MB', 'GB', 'TB'];
  let v = n;
  let i = -1;
  do {
    v /= 1024;
    i += 1;
  } while (v >= 1024 && i < units.length - 1);
  return `${v.toFixed(1)} ${units[i]}`;
}

export function backupStatusMeta(status: string | null | undefined): {
  label: string;
  badgeClass: string;
} {
  switch (status) {
    case 'verified':
      return {
        label: tr('verified（已校验）', 'verified (checked)'),
        badgeClass:
          'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
      };
    case 'restored':
      return {
        label: tr('restored（已恢复）', 'restored (was restored)'),
        badgeClass:
          'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
      };
    case 'failed':
      return {
        label: tr('failed（失败）', 'failed (failed)'),
        badgeClass:
          'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
      };
    case 'created':
      return {
        label: tr('created（已创建）', 'created (created)'),
        badgeClass:
          'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
      };
    default:
      return {
        label: status ? tr('未知 ({status})', 'Unknown ({status})', { status }) : tr('未知', 'Unknown'),
        badgeClass:
          'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
      };
  }
}

export function parseBackupIncludes(raw: string | null | undefined): string {
  if (!raw) return '—';
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    if (parsed && typeof parsed === 'object') {
      const parts: string[] = [];
      if (parsed.db) parts.push(tr('平台库', 'Platform DB'));
      if (parsed.config) parts.push(tr('配置资产', 'Config assets'));
      if (parsed.mib_lib) parts.push(tr('MIB 库', 'MIB library'));
      parts.push(parsed.master_key ? tr('含主密钥', 'with master key') : tr('不含主密钥', 'without master key'));
      return parts.join(' / ');
    }
  } catch {
    // 非 JSON 字符串按原文返回
  }
  return raw;
}

export function userStatusMeta(status: string | null | undefined): {
  label: string;
  badgeClass: string;
} {
  if (status === 'active') {
    return {
      label: tr('启用 (active)', 'Enabled (active)'),
      badgeClass:
        'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
    };
  }
  if (status === 'disabled') {
    return {
      label: tr('停用 (disabled)', 'Disabled (disabled)'),
      badgeClass:
        'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
    };
  }
  return {
    label: status ? tr('未知 ({status})', 'Unknown ({status})', { status }) : tr('未知', 'Unknown'),
    badgeClass:
      'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
  };
}

export function validateCreateUserForm(
  username: string,
  password: string,
  role: string,
): string | null {
  if (!username.trim()) return tr('用户名不能为空', 'Username is required');
  if (password.length < 8) return tr('初始口令至少 8 位', 'Initial password must be at least 8 characters');
  if (!['admin', 'operator', 'viewer'].includes(role)) return tr('角色不合法', 'Invalid role');
  return null;
}

export function validateUpdateUserForm(
  targetId: number,
  currentUserId: number | null | undefined,
  patch: { role?: string; password?: string; status?: string },
): string | null {
  if (!patch.role && !patch.password && !patch.status) {
    return tr('至少填写或修改一项（角色 / 新口令 / 状态）', 'Fill in or change at least one of: role / new password / status');
  }
  if (patch.password !== undefined && patch.password !== '' && patch.password.length < 8) {
    return tr('新口令至少 8 位', 'New password must be at least 8 characters');
  }
  if (currentUserId != null && targetId === currentUserId) {
    if (patch.role && patch.role !== 'admin') {
      return tr('不允许降级自己的管理员角色（防自锁）', 'You cannot demote your own admin role (self-lockout protection)');
    }
    if (patch.status === 'disabled') {
      return tr('不允许停用当前登录账号（防自锁）', 'You cannot disable the currently signed-in account (self-lockout protection)');
    }
  }
  return null;
}

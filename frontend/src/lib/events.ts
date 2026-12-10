// 站内事件中心（SPEC B17 GET /api/events）纯逻辑层：
// 查询参数校验与序列化、事件行归一化、级别/状态语义映射（严格遵循未知灰、绝不用绿或「正常」）。
import type { PlatformEventOut } from '../api/client';
import { tr } from '../i18n/tr.ts';

export interface EventFilters {
  kind: string;
  severity: string;
  read: '' | 'true' | 'false';
  from: string; // datetime-local 或空串
  to: string;   // datetime-local 或空串
}

export const DEFAULT_EVENT_FILTERS: EventFilters = {
  kind: '',
  severity: '',
  read: '',
  from: '',
  to: '',
};

// 预置 kind 只存值，展示标签经 eventKindPresetLabel 渲染期取词（tr 不落模块顶层常量）
export const EVENT_KIND_PRESETS = [
  'deploy_failed',
  'backup_failed',
  'health_red',
] as const;

export function eventKindPresetLabel(value: string): string {
  switch (value) {
    case 'deploy_failed':
      return tr('deploy_failed（部署失败）', 'deploy_failed (deploy failed)');
    case 'backup_failed':
      return tr('backup_failed（备份失败）', 'backup_failed (backup failed)');
    case 'health_red':
      return tr('health_red（健康转红）', 'health_red (health turned red)');
    default:
      return value;
  }
}

export const EVENT_PAGE_SIZE_OPTIONS = [20, 50, 100, 200] as const;

export interface NormalizedPlatformEvent {
  id: number;
  kind: string;
  severity: string;
  title: string;
  detail: string;
  source: string;
  refType: string;
  refId: string;
  refDisplay: string;
  isRead: boolean;
  readAt: number | null;
  createdAt: number;
}

export function clampEventPageSize(size: number): number {
  if (!Number.isFinite(size) || size < 1 || size > 200) return 50;
  return Math.floor(size);
}

export function buildEventsQuery(
  filters: EventFilters,
  page: number,
  pageSize: number,
): { ok: true; query: string } | { ok: false; error: string } {
  const q = new URLSearchParams();
  const kind = filters.kind.trim();
  if (kind) {
    if (kind.length > 64) {
      return { ok: false, error: tr('事件类型（kind）过长，上限为 64 个字符', 'Event kind is too long; the limit is 64 characters') };
    }
    q.set('kind', kind);
  }

  if (filters.severity) {
    if (filters.severity !== 'info' && filters.severity !== 'warn' && filters.severity !== 'error') {
      return { ok: false, error: tr('级别（severity）仅支持 info / warn / error', 'Severity supports only info / warn / error') };
    }
    q.set('severity', filters.severity);
  }

  if (filters.read) {
    if (filters.read !== 'true' && filters.read !== 'false') {
      return { ok: false, error: tr('阅读状态（read）仅支持 true / false', 'Read state supports only true / false') };
    }
    q.set('read', filters.read);
  }

  let fromMs = 0;
  let toMs = 0;
  if (filters.from.trim()) {
    const parsed = new Date(filters.from).getTime();
    if (!Number.isFinite(parsed) || parsed < 0) {
      return { ok: false, error: tr('起始时间（from）格式无效', 'Invalid start time (from)') };
    }
    fromMs = Math.floor(parsed);
    q.set('from', String(fromMs));
  }
  if (filters.to.trim()) {
    const parsed = new Date(filters.to).getTime();
    if (!Number.isFinite(parsed) || parsed < 0) {
      return { ok: false, error: tr('结束时间（to）格式无效', 'Invalid end time (to)') };
    }
    toMs = Math.floor(parsed);
    q.set('to', String(toMs));
  }
  if (fromMs > 0 && toMs > 0 && fromMs > toMs) {
    return { ok: false, error: tr('起始时间（from）不得晚于结束时间（to）', 'Start time (from) must not be after end time (to)') };
  }

  const safePage = Number.isFinite(page) && page >= 1 ? Math.floor(page) : 1;
  const safeSize = clampEventPageSize(pageSize);
  q.set('page', String(safePage));
  q.set('page_size', String(safeSize));

  return { ok: true, query: q.toString() };
}

export function normalizePlatformEvent(ev: PlatformEventOut): NormalizedPlatformEvent {
  const detail = (ev.detail ?? ev.message ?? '').trim();
  const source = (ev.source ?? '').trim();
  const refType = (ev.ref_type ?? ev.ref_kind ?? '').trim();
  const refId = ev.ref_id != null && String(ev.ref_id).trim() !== '' ? String(ev.ref_id).trim() : '';
  const refDisplay = refType && refId ? `${refType}#${refId}` : refType || (refId ? `#${refId}` : '');
  const isRead = typeof ev.read === 'boolean' ? ev.read : ev.read_at != null;

  return {
    id: ev.id,
    kind: ev.kind,
    severity: ev.severity,
    title: ev.title,
    detail,
    source,
    refType,
    refId,
    refDisplay,
    isRead,
    readAt: ev.read_at ?? null,
    createdAt: ev.created_at,
  };
}

export interface SemanticChipMeta {
  key: string;
  label: string;
  chipClass: string;
  dotColor: string;
}

// 级别语义映射：error=红、warn=黄、info=克制青蓝；任何未知级别=灰「未知」，绝不用绿或「正常」。
export function severityMeta(severity: string | null | undefined): SemanticChipMeta {
  switch (severity) {
    case 'error':
      return {
        key: 'error',
        label: tr('异常 error', 'Error (error)'),
        chipClass: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
        dotColor: 'var(--state-down)',
      };
    case 'warn':
      return {
        key: 'warn',
        label: tr('警告 warn', 'Warn (warn)'),
        chipClass: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
        dotColor: 'var(--state-warn)',
      };
    case 'info':
      return {
        key: 'info',
        label: tr('信息 info', 'Info (info)'),
        chipClass: 'border-primary/35 bg-primary/12 text-[var(--accent-text)]',
        dotColor: 'var(--ring)',
      };
    default: {
      const trimmed = (severity ?? '').trim();
      return {
        key: 'unknown',
        label: trimmed ? tr('未知 ({v})', 'Unknown ({v})', { v: trimmed }) : tr('未知', 'Unknown'),
        chipClass: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
        dotColor: 'var(--state-unknown)',
      };
    }
  }
}

export function readStateMeta(isRead: boolean | null | undefined): SemanticChipMeta {
  if (isRead === true) {
    return {
      key: 'read',
      label: tr('已读', 'Read'),
      chipClass: 'border-border bg-secondary/70 text-muted-foreground',
      dotColor: 'var(--state-grey)',
    };
  }
  if (isRead === false) {
    return {
      key: 'unread',
      label: tr('未读', 'Unread'),
      chipClass: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
      dotColor: 'var(--state-warn)',
    };
  }
  return {
    key: 'unknown',
    label: tr('未知', 'Unknown'),
    chipClass: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
    dotColor: 'var(--state-unknown)',
  };
}

export interface EventSummaryStats {
  totalText: string;
  unreadText: string;
  pageErrorText: string;
  pageWarnText: string;
  totalDot: string;
  unreadDot: string;
  pageErrorDot: string;
  pageWarnDot: string;
  hasError: boolean;
}

export function deriveEventSummaryStats(input: {
  rows: NormalizedPlatformEvent[];
  total: number;
  unreadTotal: number;
  error: string | null;
  loaded: boolean;
}): EventSummaryStats {
  if (input.error || !input.loaded) {
    return {
      totalText: '—',
      unreadText: '—',
      pageErrorText: '—',
      pageWarnText: '—',
      totalDot: 'var(--state-unknown)',
      unreadDot: 'var(--state-unknown)',
      pageErrorDot: 'var(--state-unknown)',
      pageWarnDot: 'var(--state-unknown)',
      hasError: Boolean(input.error),
    };
  }

  const pageErrors = input.rows.filter((r) => r.severity === 'error').length;
  const pageWarns = input.rows.filter((r) => r.severity === 'warn').length;

  return {
    totalText: String(input.total),
    unreadText: String(input.unreadTotal),
    pageErrorText: String(pageErrors),
    pageWarnText: String(pageWarns),
    totalDot: input.total > 0 ? 'var(--ring)' : 'var(--state-unknown)',
    unreadDot: input.unreadTotal > 0 ? 'var(--state-warn)' : 'var(--state-unknown)',
    pageErrorDot: pageErrors > 0 ? 'var(--state-down)' : 'var(--state-unknown)',
    pageWarnDot: pageWarns > 0 ? 'var(--state-warn)' : 'var(--state-unknown)',
    hasError: false,
  };
}

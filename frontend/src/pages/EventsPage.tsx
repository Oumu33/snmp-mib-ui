// 事件中心（SPEC B17 GET /api/events）：
// 仅读 platform_events 平台事件（部署失败 / 备份失败 / 健康转红等），与 agent_events / task_events / SNMP Trap 严格分离；
// 按契约支持 kind / severity / read / from / to 筛选与 page / page_size 分页；
// 不自创标已读写端点；空数据、未知级别或接口报错时如实呈现空态 / 未知灰态，绝不用绿色或「正常」。
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Bell, RefreshCw, RotateCcw, Search } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import { ApiRequestError, fmtTime, listEvents } from '../api/client';
import { useI18n } from '@/i18n';
import { DataTable } from '../components/DataTable';
import { StatCard, StatCardGrid } from '../components/StatBlock';
import {
  buildEventsQuery,
  DEFAULT_EVENT_FILTERS,
  deriveEventSummaryStats,
  EVENT_KIND_PRESETS,
  eventKindPresetLabel,
  EVENT_PAGE_SIZE_OPTIONS,
  normalizePlatformEvent,
  readStateMeta,
  severityMeta,
  type EventFilters,
  type NormalizedPlatformEvent,
} from '../lib/events';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { cn } from '@/lib/utils';

export default function EventsPage() {
  const { t } = useI18n();
  // 草稿筛选条件（点「查询」才提交，避免每次键入发请求）
  const [draft, setDraft] = useState<EventFilters>(DEFAULT_EVENT_FILTERS);
  const [applied, setApplied] = useState<EventFilters>(DEFAULT_EVENT_FILTERS);
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState<number>(50);
  const [reloadTick, setReloadTick] = useState(0);

  const [rows, setRows] = useState<NormalizedPlatformEvent[]>([]);
  const [total, setTotal] = useState(0);
  const [unreadTotal, setUnreadTotal] = useState(0);
  const [dataTime, setDataTime] = useState<number | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [loading, setLoading] = useState(true);
  const [validationError, setValidationError] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);

  const fetchEvents = useCallback(async (filters: EventFilters, targetPage: number, targetPageSize: number, signal: { alive: boolean }) => {
    const built = buildEventsQuery(filters, targetPage, targetPageSize);
    if (!built.ok) {
      if (signal.alive) {
        setValidationError(built.error);
        setLoading(false);
      }
      return;
    }

    setValidationError(null);
    setLoading(true);
    setError(null);
    try {
      const resp = await listEvents(built.query);
      if (!signal.alive) return;
      const list = Array.isArray(resp.data) ? resp.data.map(normalizePlatformEvent) : [];
      setRows(list);
      setTotal(typeof resp.total === 'number' ? resp.total : list.length);
      setUnreadTotal(typeof resp.unread_total === 'number' ? resp.unread_total : 0);
      setDataTime(resp.data_time ?? null);
      setLoaded(true);
    } catch (e: unknown) {
      if (!signal.alive) return;
      setRows([]);
      setTotal(0);
      setUnreadTotal(0);
      setDataTime(null);
      setLoaded(false);
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      if (signal.alive) setLoading(false);
    }
  }, []);

  useEffect(() => {
    const signal = { alive: true };
    void fetchEvents(applied, page, pageSize, signal);
    return () => {
      signal.alive = false;
    };
  }, [applied, page, pageSize, reloadTick, fetchEvents]);

  const handleSubmit = () => {
    const check = buildEventsQuery(draft, 1, pageSize);
    if (!check.ok) {
      setValidationError(check.error);
      return;
    }
    setValidationError(null);
    setPage(1);
    setApplied({ ...draft });
    setReloadTick((n) => n + 1);
  };

  const handleReset = () => {
    setValidationError(null);
    setDraft(DEFAULT_EVENT_FILTERS);
    setApplied(DEFAULT_EVENT_FILTERS);
    setPage(1);
    setPageSize(50);
    setReloadTick((n) => n + 1);
  };

  const summary = useMemo(
    () => deriveEventSummaryStats({ rows, total, unreadTotal, error, loaded }),
    [rows, total, unreadTotal, error, loaded],
  );

  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  const columns: ColumnDef<NormalizedPlatformEvent, any>[] = useMemo(
    () => [
      {
        accessorKey: 'id',
        header: 'ID',
        cell: ({ getValue }) => <span className="font-mono text-xs tabular-nums text-muted-foreground">#{getValue<number>()}</span>,
      },
      {
        accessorKey: 'createdAt',
        header: t('ev.col.time'),
        cell: ({ getValue }) => <span className="font-mono text-xs tabular-nums">{fmtTime(getValue<number>())}</span>,
      },
      {
        accessorKey: 'severity',
        header: t('ev.col.severity'),
        cell: ({ getValue }) => {
          const meta = severityMeta(getValue<string>());
          return (
            <span
              className={cn(
                'inline-flex items-center gap-1.5 whitespace-nowrap rounded-2xl border px-2 py-0.5 text-[11px] font-medium tabular-nums',
                meta.chipClass,
              )}
            >
              <span className="size-1.5 rounded-full" style={{ background: meta.dotColor }} />
              {meta.label}
            </span>
          );
        },
      },
      {
        accessorKey: 'kind',
        header: t('ev.col.kind'),
        cell: ({ getValue }) => <code>{getValue<string>() || '—'}</code>,
      },
      {
        accessorKey: 'title',
        header: t('ev.col.title'),
        enableSorting: false,
        // 标题/详情列太窄会把长文本逐字换行（2026-12-01 实测缺陷）：给足 size/minSize 的同时
        // 改为单行截断 + title 属性悬浮看全文，保持标题＋详情两行结构，不挤坏其余列。
        size: 320,
        minSize: 220,
        cell: ({ row }) => (
          <div className="max-w-xl">
            <div className="truncate font-medium text-foreground" title={row.original.title || undefined}>
              {row.original.title || '—'}
            </div>
            {row.original.detail && (
              <div className="mt-0.5 truncate text-xs text-muted-foreground" title={row.original.detail}>
                {row.original.detail}
              </div>
            )}
          </div>
        ),
      },
      {
        accessorKey: 'source',
        header: t('ev.col.source'),
        cell: ({ getValue }) => {
          const v = getValue<string>();
          return v ? <code>{v}</code> : <span className="text-muted-foreground">—</span>;
        },
      },
      {
        accessorKey: 'refDisplay',
        header: t('ev.col.ref'),
        cell: ({ getValue }) => {
          const v = getValue<string>();
          return v ? <code>{v}</code> : <span className="text-muted-foreground">—</span>;
        },
      },
      {
        accessorKey: 'isRead',
        header: t('ev.col.read'),
        cell: ({ row }) => {
          const meta = readStateMeta(row.original.isRead);
          return (
            <div className="flex flex-col gap-0.5">
              <span
                className={cn(
                  'inline-flex w-fit items-center gap-1.5 whitespace-nowrap rounded-2xl border px-2 py-0.5 text-[11px] font-medium',
                  meta.chipClass,
                )}
              >
                <span className="size-1.5 rounded-full" style={{ background: meta.dotColor }} />
                {meta.label}
              </span>
              {row.original.readAt != null && (
                <span className="font-mono text-[10px] tabular-nums text-muted-foreground">
                  {fmtTime(row.original.readAt)}
                </span>
              )}
            </div>
          );
        },
      },
    ],
    [t],
  );

  const statusPill = error
    ? {
        label: t('ev.pill.readError'),
        cls: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
        dot: 'var(--state-down)',
      }
    : loaded && total === 0
      ? {
          label: t('ev.pill.empty'),
          cls: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
          dot: 'var(--state-unknown)',
        }
      : !loaded
        ? {
            label: t('ev.pill.unknown'),
            cls: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
            dot: 'var(--state-unknown)',
          }
        : null;

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2.5 text-sm text-muted-foreground">
          <Bell className="size-4 text-[var(--accent-text)]" />
          <span className="tabular-nums">
            {t('ev.dataTime')}{error ? t('ev.dataTimeFailed') : dataTime == null ? t('ev.dataTimeNone') : fmtTime(dataTime)}
          </span>
        </div>
        {statusPill && (
          <span
            className={cn(
              'inline-flex items-center gap-1.5 rounded-2xl border px-2 py-0.5 text-[11px] font-medium',
              statusPill.cls,
            )}
          >
            <span className="size-1.5 rounded-full" style={{ background: statusPill.dot }} />
            {statusPill.label}
          </span>
        )}
      </div>

      <StatCardGrid>
        <StatCard label={t('ev.stat.total')} value={summary.totalText} sub={error ? t('ev.stat.totalSubErr') : undefined} dot={summary.totalDot} />
        <StatCard
          label={t('ev.stat.unread')}
          value={summary.unreadText}
          sub={error ? t('ev.stat.unreadSubErr') : t('ev.stat.unreadSubOk')}
          dot={summary.unreadDot}
        />
        <StatCard
          label={t('ev.stat.pageError')}
          value={summary.pageErrorText}
          sub={error ? t('ev.stat.pageSubErr') : t('ev.stat.pageRows', { n: rows.length })}
          dot={summary.pageErrorDot}
        />
        <StatCard
          label={t('ev.stat.pageWarn')}
          value={summary.pageWarnText}
          sub={error ? t('ev.stat.pageSubErr') : t('ev.stat.pageSizeSub', { n: pageSize })}
          dot={summary.pageWarnDot}
        />
      </StatCardGrid>

      {validationError && (
        <Alert variant="destructive" className="mb-4">
          <AlertTitle>{t('ev.validationTitle')}</AlertTitle>
          <AlertDescription>{validationError}</AlertDescription>
        </Alert>
      )}

      {error && (
        <Alert variant="destructive" className="mb-4">
          <AlertTitle>{t('ev.errTitle')}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      <Card className="mb-4 rounded-2xl border border-border bg-card p-3.5 shadow-none">
        <div className="flex flex-wrap items-end gap-2.5">
          <div className="flex flex-col gap-1">
            <Label htmlFor="events-filter-kind" className="text-xs text-muted-foreground">
              {t('ev.filter.kind')}
            </Label>
            <Input
              id="events-filter-kind"
              list="event-kind-presets"
              maxLength={64}
              value={draft.kind}
              onChange={(e) => setDraft((d) => ({ ...d, kind: e.target.value }))}
              onKeyDown={(e) => {
                if (e.key === 'Enter') handleSubmit();
              }}
              placeholder={t('ev.filter.kindPlaceholder')}
              className="h-8 w-44"
            />
            <datalist id="event-kind-presets">
              {EVENT_KIND_PRESETS.map((k) => (
                <option key={k} value={k} label={eventKindPresetLabel(k)} />
              ))}
            </datalist>
          </div>

          <div className="flex flex-col gap-1">
            <Label className="text-xs text-muted-foreground">{t('ev.filter.severity')}</Label>
            <Select
              value={draft.severity || 'all'}
              onValueChange={(v) => setDraft((d) => ({ ...d, severity: v === 'all' ? '' : v }))}
            >
              <SelectTrigger size="sm" className="w-32" aria-label={t('ev.filter.severityAria')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('ev.filter.allSeverities')}</SelectItem>
                <SelectItem value="error">{t('ev.filter.sevError')}</SelectItem>
                <SelectItem value="warn">{t('ev.filter.sevWarn')}</SelectItem>
                <SelectItem value="info">{t('ev.filter.sevInfo')}</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-1">
            <Label className="text-xs text-muted-foreground">{t('ev.filter.read')}</Label>
            <Select
              value={draft.read || 'all'}
              onValueChange={(v) =>
                setDraft((d) => ({ ...d, read: v === 'all' ? '' : (v as 'true' | 'false') }))
              }
            >
              <SelectTrigger size="sm" className="w-28" aria-label={t('ev.filter.readAria')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('ev.filter.allRead')}</SelectItem>
                <SelectItem value="false">{t('ev.filter.unread')}</SelectItem>
                <SelectItem value="true">{t('ev.filter.readTrue')}</SelectItem>
              </SelectContent>
            </Select>
          </div>

          <div className="flex flex-col gap-1">
            <Label htmlFor="events-filter-from" className="text-xs text-muted-foreground">
              {t('ev.filter.from')}
            </Label>
            <Input
              id="events-filter-from"
              type="datetime-local"
              value={draft.from}
              onChange={(e) => setDraft((d) => ({ ...d, from: e.target.value }))}
              className="h-8 w-44"
            />
          </div>

          <div className="flex flex-col gap-1">
            <Label htmlFor="events-filter-to" className="text-xs text-muted-foreground">
              {t('ev.filter.to')}
            </Label>
            <Input
              id="events-filter-to"
              type="datetime-local"
              value={draft.to}
              onChange={(e) => setDraft((d) => ({ ...d, to: e.target.value }))}
              className="h-8 w-44"
            />
          </div>

          <div className="flex flex-col gap-1">
            <Label className="text-xs text-muted-foreground">{t('ev.filter.pageSize')}</Label>
            <Select
              value={String(pageSize)}
              onValueChange={(v) => {
                const nextSize = Number(v);
                setPage(1);
                setPageSize(nextSize);
              }}
            >
              <SelectTrigger size="sm" className="w-24" aria-label={t('ev.filter.pageSize')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {EVENT_PAGE_SIZE_OPTIONS.map((sz) => (
                  <SelectItem key={sz} value={String(sz)}>
                    {t('ev.pageSizeOpt', { n: sz })}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>

          <div className="ml-auto flex items-center gap-1.5">
            <Button size="sm" onClick={handleSubmit}>
              <Search /> {t('ev.query')}
            </Button>
            <Button variant="outline" size="sm" onClick={handleReset}>
              <RotateCcw /> {t('ev.reset')}
            </Button>
          </div>
        </div>
      </Card>

      <DataTable<NormalizedPlatformEvent>
        columns={columns}
        data={rows}
        loading={loading}
        error={null}
        getRowId={(r) => String(r.id)}
        searchPlaceholder={t('ev.search')}
        actions={
          <Button
            variant="outline"
            size="sm"
            onClick={() => setReloadTick((n) => n + 1)}
            disabled={loading}
          >
            <RefreshCw className={cn(loading && 'animate-spin')} /> {t('ev.refresh')}
          </Button>
        }
        manual={{
          pageIndex: page,
          pageCount,
          total,
          onPageChange: setPage,
        }}
        emptyMessage={
          error
            ? t('ev.empty.error')
            : t('ev.empty.none')
        }
      />

    </div>
  );
}

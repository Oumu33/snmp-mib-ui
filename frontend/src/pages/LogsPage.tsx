// 日志页（L1）：数据只来自 POST /api/logs/search——
// 平台自身日志（platform）+ 部署订单步骤日志（deploy）+ 任务事件/终态（task）三源投影。
// 支持：时间范围（快选 + 自定义 + 后端 ≤90 天校验）、级别（该级及以上）、多选来源、
// 关键字（空格分词 AND）、每页条数（50–500）、游标分页（keyset 禁 offset）、手动刷新与行详情展开。
// 设备 syslog 月分库全链（FTS5）归属 WP-08，本页如实列为缺口，不设假入口。
import { InfoTip } from '../components/InfoTip';
import { useCallback, useEffect, useState } from 'react';
import {
  Eye,
  EyeOff,
  RefreshCw,
  RotateCcw,
  ScrollText,
  Search } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  searchLogs,
  fmtTime,
  type LogRowOut,
  type LogsSearchIn,
  type LogsSearchOut,
  type LogSource,
} from '../api/client';
import { useI18n } from '@/i18n';
import { tr } from '../i18n/tr';
import type { MsgKey } from '../i18n/zh';
import { DataTable } from '../components/DataTable';
import { StatCard, StatCardGrid } from '../components/StatBlock';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  LOG_SOURCES,
  formatOpsApiError,
  logLevelMeta,
  toggleLogSource,
  validateLogWindow,
} from '../lib/opsPages';

// t() 函数形态（useI18n().t）
type TFn = (key: MsgKey, vars?: Record<string, string | number>) => string;

// 来源枚举顺序（展示标签渲染期取词）
const SOURCES: readonly LogSource[] = LOG_SOURCES;

function sourceLabel(src: LogSource | string, t: TFn): string {
  switch (src) {
    case 'platform': return t('logs.source.platform');
    case 'deploy': return t('logs.source.deploy');
    case 'task': return t('logs.source.task');
    default: return src;
  }
}

function sourceDesc(src: LogSource, t: TFn): string {
  switch (src) {
    case 'platform': return t('logs.srcDesc.platform');
    case 'deploy': return t('logs.srcDesc.deploy');
    case 'task': return t('logs.srcDesc.task');
  }
}

function levelLabel(level: '' | 'info' | 'warn' | 'error', t: TFn): string {
  switch (level) {
    case '': return t('logs.level.all');
    case 'info': return t('logs.level.infoUp');
    case 'warn': return t('logs.level.warnUp');
    case 'error': return t('logs.level.errorOnly');
  }
}

function quickRangeLabel(h: number, t: TFn): string {
  switch (h) {
    case 1: return t('logs.range.1h');
    case 24: return t('logs.range.24h');
    case 24 * 7: return t('logs.range.7d');
    default: return String(h);
  }
}

const QUICK_HOURS = [1, 24, 24 * 7];

const PAGE_SIZE_OPTIONS = [50, 100, 200, 500];

interface QuerySnapshot {
  from: number;
  to: number;
  level?: 'info' | 'warn' | 'error';
  keywords?: string[];
  sources?: LogSource[];
  page_size: number;
}

export default function LogsPage() {
  const { t } = useI18n();
  const [fLevel, setFLevel] = useState('');
  const [fKeywords, setFKeywords] = useState('');
  const [fSources, setFSources] = useState<LogSource[]>([]);
  const [fQuick, setFQuick] = useState(24);
  const [fFrom, setFFrom] = useState('');
  const [fTo, setFTo] = useState('');
  const [fPageSize, setFPageSize] = useState(100);

  const [snapshot, setSnapshot] = useState<QuerySnapshot | null>(null);
  const [rows, setRows] = useState<LogRowOut[]>([]);
  const [meta, setMeta] = useState<LogsSearchOut | null>(null);
  // 游标历史：history[i]=第 i 页起始游标（第 0 页=undefined）
  const [history, setHistory] = useState<(string | undefined)[]>([undefined]);
  const [pageIdx, setPageIdx] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [expandedKey, setExpandedKey] = useState<string | null>(null);

  const rowKey = (r: LogRowOut, i: number) =>
    `${r.ts}-${r.source}-${r.request_id ?? ''}-${r.ref_kind ?? ''}-${r.ref_id ?? ''}-${i}`;

  const fetchPage = useCallback(async (snap: QuerySnapshot, cursor?: string) => {
    setLoading(true);
    setError(null);
    try {
      const body: LogsSearchIn = {
        from: snap.from,
        to: snap.to,
        page_size: snap.page_size,
        level: snap.level,
        keywords: snap.keywords,
        sources: snap.sources,
      };
      if (cursor) body.cursor = cursor;
      const res = await searchLogs(body);
      setRows(res.data ?? []);
      setMeta(res);
      setExpandedKey(null);
    } catch (e) {
      setError(formatOpsApiError(e, tr('日志检索', 'Log search')));
    } finally {
      setLoading(false);
    }
  }, []);

  const runSearch = useCallback(
    (overrides?: {
      quick?: number;
      from?: string;
      to?: string;
      level?: string;
      keywords?: string;
      sources?: LogSource[];
      pageSize?: number;
    }) => {
      const quick = overrides?.quick ?? fQuick;
      const fromStr = overrides?.from ?? fFrom;
      const toStr = overrides?.to ?? fTo;
      const level = overrides?.level ?? fLevel;
      const keywords = overrides?.keywords ?? fKeywords;
      const sources = overrides?.sources ?? fSources;
      const pageSize = overrides?.pageSize ?? fPageSize;

      const win = validateLogWindow(quick, fromStr, toStr, Date.now());
      if (!win.ok) {
        setError(win.error);
        setLoading(false);
        return;
      }
      const kws = keywords.trim() ? keywords.trim().split(/\s+/) : undefined;
      const nextSnap: QuerySnapshot = {
        from: win.from,
        to: win.to,
        level: level === '' ? undefined : (level as 'info' | 'warn' | 'error'),
        keywords: kws,
        sources: sources.length > 0 ? [...sources] : undefined,
        page_size: pageSize,
      };
      setSnapshot(nextSnap);
      setHistory([undefined]);
      setPageIdx(0);
      void fetchPage(nextSnap, undefined);
    },
    [fQuick, fFrom, fTo, fLevel, fKeywords, fSources, fPageSize, fetchPage],
  );

  useEffect(() => {
    runSearch();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const resetFilters = () => {
    setFLevel('');
    setFKeywords('');
    setFSources([]);
    setFQuick(24);
    setFFrom('');
    setFTo('');
    setFPageSize(100);
    runSearch({
      quick: 24,
      from: '',
      to: '',
      level: '',
      keywords: '',
      sources: [],
      pageSize: 100,
    });
  };

  const columns: ColumnDef<LogRowOut>[] = [
    {
      accessorKey: 'ts',
      header: t('logs.col.time'),
      cell: ({ getValue }) => (
        <span className="font-mono text-xs tabular-nums text-foreground">
          {fmtTime(getValue<number>())}
        </span>
      ),
    },
    {
      accessorKey: 'level',
      header: t('logs.col.level'),
      cell: ({ row }) => {
        const badge = logLevelMeta(row.original.level);
        return (
          <Badge variant="outline" className={badge.badgeClass}>
            {badge.label}
          </Badge>
        );
      },
    },
    {
      accessorKey: 'source',
      header: t('logs.col.source'),
      cell: ({ row }) => (
        <span className="text-xs text-foreground">
          {sourceLabel(row.original.source, t)}
        </span>
      ),
    },
    {
      accessorKey: 'message',
      header: t('logs.col.content'),
      enableSorting: false,
      cell: ({ row }) => (
        <div className="max-w-3xl whitespace-normal">
          <span className="block break-all text-xs text-foreground">{row.original.message}</span>
          {(row.original.ref_kind || row.original.request_id) && (
            <span className="text-muted-foreground/80 mt-0.5 block break-all font-mono text-[10px]">
              {row.original.ref_kind && `${row.original.ref_kind}:${row.original.ref_id} `}
              {row.original.request_id && `req_id=${row.original.request_id}`}
            </span>
          )}
        </div>
      ),
    },
    {
      id: 'actions',
      header: t('logs.col.detail'),
      enableSorting: false,
      cell: ({ row }) => {
        const key = rowKey(row.original, row.index);
        const isOpen = expandedKey === key;
        return (
          <Button
            variant={isOpen ? 'secondary' : 'outline'}
            size="sm"
            className="h-7 gap-1 px-2 text-xs"
            onClick={() => setExpandedKey(isOpen ? null : key)}
          >
            {isOpen ? <EyeOff className="size-3" /> : <Eye className="size-3" />}
            {isOpen ? t('logs.collapse') : t('logs.view')}
          </Button>
        );
      },
    },
  ];

  const matched = meta?.matched;

  return (
    <div className="ledger-page flex-1 space-y-4 overflow-auto p-1">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <ScrollText className="size-5 text-[var(--accent-text)]" />
          <h1 className="text-lg font-semibold text-foreground">{t('logs.title')}</h1>
          <InfoTip>{t('logs.tip')}</InfoTip>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={loading}
          onClick={() => {
            if (snapshot && fQuick === 0) {
              void fetchPage(snapshot, history[pageIdx]);
            } else {
              runSearch();
            }
          }}
        >
          <RefreshCw className={`size-3.5 ${loading ? 'animate-spin' : ''}`} />
          {t('logs.f.refresh')}
        </Button>
      </div>

      <StatCardGrid>
        <StatCard
          label={t('logs.stat.platform')}
          value={error ? t('logs.unknown') : meta ? (matched?.platform ?? 0) : '—'}
          sub={sourceDesc('platform', t)}
        />
        <StatCard
          label={t('logs.stat.deploy')}
          value={error ? t('logs.unknown') : meta ? (matched?.deploy ?? 0) : '—'}
          sub={sourceDesc('deploy', t)}
        />
        <StatCard
          label={t('logs.stat.task')}
          value={error ? t('logs.unknown') : meta ? (matched?.task ?? 0) : '—'}
          sub={sourceDesc('task', t)}
        />
        <StatCard
          label={t('logs.stat.lastData')}
          value={
            error ? (
              t('logs.unknown')
            ) : meta?.data_time ? (
              <span className="text-base font-mono">{fmtTime(meta.data_time)}</span>
            ) : (
              t('logs.noData')
            )
          }
          sub={snapshot ? t('logs.stat.pageSub', { page: pageIdx + 1, size: snapshot.page_size }) : t('logs.stat.waiting')}
        />
      </StatCardGrid>

      {error && (
        <Alert variant="destructive">
          <AlertTitle>{t('logs.errTitle')}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {meta?.scan_truncated && (
        <Alert variant="warning">
          <AlertTitle>{t('logs.truncTitle')}</AlertTitle>
          <AlertDescription>
            {t('logs.truncBody')}
          </AlertDescription>
        </Alert>
      )}

      <Card className="gap-3 p-4">
        <div className="flex flex-wrap items-end gap-3">
          <div className="flex flex-col gap-1">
            <Label className="text-xs">{t('logs.f.timeRange')}</Label>
            <Select value={String(fQuick)} onValueChange={(v) => setFQuick(Number(v))}>
              <SelectTrigger size="sm" className="w-36" aria-label={t('logs.f.timeRange')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {QUICK_HOURS.map((h) => (
                  <SelectItem key={h} value={String(h)}>
                    {quickRangeLabel(h, t)}
                  </SelectItem>
                ))}
                <SelectItem value="0">{t('logs.range.custom')}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          {fQuick === 0 && (
            <>
              <div className="flex flex-col gap-1">
                <Label className="text-xs" htmlFor="logs-from">{t('logs.f.from')}</Label>
                <Input
                  id="logs-from"
                  type="datetime-local"
                  value={fFrom}
                  onChange={(e) => setFFrom(e.target.value)}
                  className="h-8 w-44"
                />
              </div>
              <div className="flex flex-col gap-1">
                <Label className="text-xs" htmlFor="logs-to">{t('logs.f.to')}</Label>
                <Input
                  id="logs-to"
                  type="datetime-local"
                  value={fTo}
                  onChange={(e) => setFTo(e.target.value)}
                  className="h-8 w-44"
                />
              </div>
            </>
          )}
          <div className="flex flex-col gap-1">
            <Label className="text-xs">{t('logs.f.level')}</Label>
            <Select value={fLevel || 'all'} onValueChange={(v) => setFLevel(v === 'all' ? '' : v)}>
              <SelectTrigger size="sm" className="w-36" aria-label={t('logs.f.levelAria')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{levelLabel('', t)}</SelectItem>
                <SelectItem value="info">{levelLabel('info', t)}</SelectItem>
                <SelectItem value="warn">{levelLabel('warn', t)}</SelectItem>
                <SelectItem value="error">{levelLabel('error', t)}</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="flex flex-col gap-1">
            <Label className="text-xs">{t('logs.f.sources')}</Label>
            <div className="flex items-center gap-1">
              <Button
                type="button"
                variant={fSources.length === 0 ? 'secondary' : 'outline'}
                size="sm"
                className="h-8 px-2.5 text-xs"
                onClick={() => setFSources([])}
              >
                {t('logs.f.all')}
              </Button>
              {SOURCES.map((src) => {
                const active = fSources.includes(src);
                return (
                  <Button
                    key={src}
                    type="button"
                    variant={active ? 'default' : 'outline'}
                    size="sm"
                    className="h-8 px-2.5 text-xs"
                    aria-pressed={active}
                    onClick={() => setFSources((prev) => toggleLogSource(prev, src))}
                  >
                    {sourceLabel(src, t)}
                  </Button>
                );
              })}
            </div>
          </div>
          <div className="flex flex-col gap-1">
            <Label className="text-xs">{t('logs.f.pageSize')}</Label>
            <Select value={String(fPageSize)} onValueChange={(v) => setFPageSize(Number(v))}>
              <SelectTrigger size="sm" className="w-24" aria-label={t('logs.f.pageSize')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {PAGE_SIZE_OPTIONS.map((sz) => (
                  <SelectItem key={sz} value={String(sz)}>
                    {t('logs.pageSizeOpt', { n: sz })}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="flex flex-col gap-1">
            <Label className="text-xs" htmlFor="logs-keywords">{t('logs.f.keywords')}</Label>
            <Input
              id="logs-keywords"
              value={fKeywords}
              onChange={(e) => setFKeywords(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') runSearch();
              }}
              placeholder={t('logs.f.keywordsPh')}
              className="h-8 w-52"
            />
          </div>
          <div className="flex items-center gap-2">
            <Button size="sm" disabled={loading} onClick={() => runSearch()}>
              <Search className="size-3.5" /> {t('logs.f.query')}
            </Button>
            <Button size="sm" variant="ghost" disabled={loading} onClick={resetFilters}>
              <RotateCcw className="size-3.5" /> {t('logs.f.reset')}
            </Button>
          </div>
        </div>

        <DataTable<LogRowOut>
          columns={columns}
          data={rows}
          loading={loading}
          error={null}
          pageSize={snapshot?.page_size ?? 100}
          getRowId={(r, i) => rowKey(r, i)}
          isExpanded={(r) => {
            const idx = rows.indexOf(r);
            return expandedKey === rowKey(r, idx >= 0 ? idx : 0);
          }}
          expandedContent={(r) => {
            const badge = logLevelMeta(r.level);
            return (
              <div className="space-y-2.5 whitespace-normal">
                <div className="flex flex-wrap items-center gap-x-6 gap-y-1.5 text-xs">
                  <div>
                    <span className="text-muted-foreground">{t('logs.d.exactTime')}</span>
                    <span className="font-mono text-foreground">{fmtTime(r.ts)} ({r.ts})</span>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <span className="text-muted-foreground">{t('logs.d.level')}</span>
                    <Badge variant="outline" className={badge.badgeClass}>{badge.label}</Badge>
                  </div>
                  <div>
                    <span className="text-muted-foreground">{t('logs.d.source')}</span>
                    <span className="text-foreground">{sourceLabel(r.source, t)} ({r.source})</span>
                  </div>
                  {r.ref_kind && (
                    <div>
                      <span className="text-muted-foreground">{t('logs.d.ref')}</span>
                      <code className="text-foreground">{r.ref_kind}:{r.ref_id ?? '—'}</code>
                    </div>
                  )}
                  {r.request_id && (
                    <div>
                      <span className="text-muted-foreground">{t('logs.d.reqId')}</span>
                      <code className="text-foreground">{r.request_id}</code>
                    </div>
                  )}
                </div>
                <pre className="bg-background border-border max-h-60 overflow-auto rounded-xl border p-3 font-mono text-xs leading-relaxed text-foreground">
                  {r.message}
                </pre>
              </div>
            );
          }}
          emptyMessage={t('logs.empty')}
        />

        <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
          <span className="text-muted-foreground text-xs tabular-nums">
            {t('logs.footer', { page: pageIdx + 1, n: rows.length })}
            {snapshot ? ` · ${t('logs.footerWindow', { from: fmtTime(snapshot.from), to: fmtTime(snapshot.to) })}` : ''}
          </span>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={loading || pageIdx === 0 || !snapshot}
              onClick={() => {
                if (!snapshot || pageIdx === 0) return;
                const idx = pageIdx - 1;
                setPageIdx(idx);
                void fetchPage(snapshot, history[idx]);
              }}
            >
              {t('logs.prev')}
            </Button>
            <Button
              variant="outline"
              size="sm"
              disabled={loading || !snapshot || !(meta?.has_more && meta?.next_cursor)}
              onClick={() => {
                if (!snapshot || !meta?.has_more || !meta?.next_cursor) return;
                const idx = pageIdx + 1;
                setHistory([...history.slice(0, idx), meta.next_cursor]);
                setPageIdx(idx);
                void fetchPage(snapshot, meta.next_cursor);
              }}
            >
              {t('logs.next')}
            </Button>
          </div>
        </div>
      </Card>

    </div>
  );
}

// 审计页（查询面）：数据只来自真 API（GET /api/audit-log）；
// 过滤三维度：按人（操作者）/ 对象（类型+ID）/ 时间窗；CSV 导出仅 admin（后端拦截为准）；
// 服务端分页（manual）；「结果集时间分布」柱状图基于当前查询结果行（Recharts，零新增 API）。
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Download, RefreshCw, RotateCcw, Search } from 'lucide-react';
import { BarChart, Bar, XAxis, YAxis, CartesianGrid, Tooltip as RTooltip, ResponsiveContainer } from 'recharts';
import type { ColumnDef } from '@tanstack/react-table';
import { getAuditLog, downloadAuditCsv, fmtTime, ApiRequestError } from '../api/client';
import type { AuditLogOut } from '../api/client';
import { useI18n } from '@/i18n';
import { tr } from '../i18n/tr';
import { validateAuditWindow } from '../lib/detailPages';
import { DataTable } from '../components/DataTable';
import { StatCardGrid, StatCard } from '../components/StatBlock';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

// target_type 候选（后端枚举 + 自由输入兜底）
const TARGET_TYPES = ['', 'user', 'host', 'platform', 'component', 'component_instance', 'device',
  'credential', 'deploy_order', 'config_target', 'config_version', 'agent', 'backup', 'exec_token',
  'job_template', 'variable_set', 'rack', 'ip_address', 'device_config_template', 'device_config_version'];

// 审计结果标签（渲染期取词）
function resultLabel(v: string): string {
  switch (v) {
    case 'success': return tr('成功', 'Success');
    case 'failed': return tr('失败', 'Failed');
    case 'partial': return tr('部分成功', 'Partially failed');
    default: return v;
  }
}

export default function AuditPage({ role }: { role: string | null }) {
  const { t, lang } = useI18n();
  const [rows, setRows] = useState<AuditLogOut[]>([]);
  const [total, setTotal] = useState(0);
  const [page, setPage] = useState(1);
  const [pageSize] = useState(50);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [dataTime, setDataTime] = useState<number | null>(null);

  // 过滤条件（点「查询」才生效，避免每键一查）
  const [fActor, setFActor] = useState('');
  const [fTargetType, setFTargetType] = useState('');
  const [fTargetID, setFTargetID] = useState('');
  const [fAction, setFAction] = useState('');
  const [fFrom, setFFrom] = useState(''); // datetime-local
  const [fTo, setFTo] = useState('');
  const [applied, setApplied] = useState('');
  const [exportBusy, setExportBusy] = useState(false);

  const buildQuery = useCallback(() => {
    const win = validateAuditWindow(fFrom, fTo);
    if (!win.ok) {
      return { ok: false as const, error: win.error };
    }
    const q = new URLSearchParams();
    if (fActor.trim()) q.set('actor', fActor.trim());
    if (fTargetType) q.set('target_type', fTargetType);
    if (fTargetID.trim()) q.set('target_id', fTargetID.trim());
    if (fAction.trim()) q.set('action', fAction.trim());
    if (win.fromMs !== undefined) q.set('from', String(win.fromMs));
    if (win.toMs !== undefined) q.set('to', String(win.toMs));
    return { ok: true as const, query: q };
  }, [fActor, fTargetType, fTargetID, fAction, fFrom, fTo]);

  useEffect(() => {
    const built = buildQuery();
    if (!built.ok) {
      setError(built.error);
      setLoading(false);
      return;
    }
    let alive = true;
    setLoading(true);
    setError(null);
    built.query.set('page', String(page));
    built.query.set('page_size', String(pageSize));
    getAuditLog(built.query.toString())
      .then((r) => {
        if (!alive) return;
        setRows(r.data);
        setTotal(r.total);
        setDataTime(r.data_time);
      })
      .catch((e: unknown) => {
        if (alive) setError(e instanceof ApiRequestError ? e.message : String(e));
      })
      .finally(() => alive && setLoading(false));
    return () => {
      alive = false;
    };
  }, [applied, page, pageSize, buildQuery]);

  const handleExport = async () => {
    const built = buildQuery();
    if (!built.ok) {
      setError(built.error);
      return;
    }
    setExportBusy(true);
    setError(null);
    try {
      await downloadAuditCsv(built.query.toString());
    } catch (e: unknown) {
      setError(tr('导出失败：{err}', 'Export failed: {err}', { err: e instanceof ApiRequestError ? e.message : String(e) }));
    } finally {
      setExportBusy(false);
    }
  };

  const resetFilters = () => {
    setFActor('');
    setFTargetType('');
    setFTargetID('');
    setFAction('');
    setFFrom('');
    setFTo('');
    setError(null);
    setPage(1);
    setApplied(Date.now().toString());
  };

  const pages = Math.max(1, Math.ceil(total / pageSize));

  // 结果集时间分布（当前查询结果行按小时分桶；仅呈现已加载页数据，如实标注）
  const distribution = useMemo(() => {
    const buckets = new Map<number, number>();
    for (const r of rows) {
      const d = new Date(r.created_at);
      const key = Math.floor(r.created_at / 3_600_000) * 3_600_000;
      buckets.set(key, (buckets.get(key) ?? 0) + 1);
      void d;
    }
    return [...buckets.entries()]
      .sort(([a], [b]) => a - b)
      .map(([k, v]) => {
        const opts: Intl.DateTimeFormatOptions = { month: '2-digit', day: '2-digit', hour: '2-digit' };
        if (lang !== 'en') opts.hour12 = false;
        const label = new Date(k).toLocaleString(lang === 'en' ? 'en-US' : 'zh-CN', opts);
        return {
          time: lang === 'en' ? label : `${label}时`,
          count: v,
        };
      });
  }, [rows, lang]);

  const columns: ColumnDef<AuditLogOut, any>[] = [
    { accessorKey: 'id', header: 'ID' },
    { accessorKey: 'created_at', header: t('audit.col.time'), cell: ({ getValue }) => fmtTime(getValue<number>()) },
    { accessorKey: 'actor_name', header: t('audit.col.actor') },
    { accessorKey: 'action', header: t('audit.col.action'), cell: ({ getValue }) => <code>{getValue<string>()}</code> },
    {
      id: 'target',
      accessorFn: (a) => `${a.target_type}${a.target_id ? `#${a.target_id}` : ''}`,
      header: t('audit.col.target'),
      cell: ({ getValue }) => <code>{getValue<string>()}</code>,
    },
    { accessorKey: 'result', header: t('audit.col.result'), cell: ({ getValue }) => resultLabel(getValue<string>() ?? '—') },
    { accessorKey: 'error_class', header: t('audit.col.errorClass'), cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
    {
      accessorKey: 'diff_summary',
      header: t('audit.col.diff'),
      enableSorting: false,
      cell: ({ row }) => <span className="text-muted-foreground block max-w-72 break-all text-xs">{row.original.diff_summary ? JSON.stringify(row.original.diff_summary) : '—'}</span>,
    },
    {
      accessorKey: 'detail',
      header: t('audit.col.detail'),
      enableSorting: false,
      cell: ({ row }) => <span className="text-muted-foreground block max-w-72 break-all text-xs">{row.original.detail ? JSON.stringify(row.original.detail) : '—'}</span>,
    },
  ];

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="text-muted-foreground text-sm">
          {t('audit.dataTime')}{dataTime == null ? t('audit.dataTimeNone') : fmtTime(dataTime)}
        </p>
      </div>

      <StatCardGrid>
        <StatCard label={t('audit.stat.total')} value={total} />
        <StatCard label={t('audit.stat.page')} value={rows.length} sub={t('audit.stat.pageSub', { n: pageSize })} />
        <StatCard label={t('audit.stat.success')} value={rows.filter((r) => r.result === 'success').length} dot="var(--state-ok)" />
        <StatCard label={t('audit.stat.failed')} value={rows.filter((r) => r.result && r.result !== 'success').length} dot="var(--state-warn)" />
      </StatCardGrid>

      {rows.length > 0 && distribution.length > 1 && (
        <div className="mb-4 rounded-2xl border border-border bg-card p-4">
          <div className="mb-2 flex items-baseline justify-between">
            <h4 className="text-sm font-semibold text-foreground">{t('audit.dist.title')}</h4>
            <span className="text-muted-foreground text-xs tabular-nums">{t('audit.dist.sub', { n: rows.length })}</span>
          </div>
          <div style={{ width: '100%', height: 132 }}>
            <ResponsiveContainer>
              <BarChart data={distribution} margin={{ top: 4, right: 8, bottom: 0, left: -20 }}>
                <CartesianGrid strokeDasharray="3 3" stroke="#ECE9F7" vertical={false} />
                <XAxis dataKey="time" tick={{ fontSize: 10, fill: '#6E6A86' }} stroke="#ECE9F7" interval="preserveStartEnd" />
                <YAxis tick={{ fontSize: 10, fill: '#6E6A86' }} stroke="#ECE9F7" allowDecimals={false} />
                <RTooltip
                  cursor={{ fill: 'rgba(234, 223, 203, 0.55)' }}
                  contentStyle={{ background: '#FFFFFF', border: '1px solid #D9D3F3', borderRadius: 12, fontSize: 12 }}
                  labelStyle={{ color: '#2B2A3D' }}
                />
                <Bar dataKey="count" name={t('audit.dist.series')} fill="#6C5CE7" radius={[3, 3, 0, 0]} maxBarSize={28} />
              </BarChart>
            </ResponsiveContainer>
          </div>
        </div>
      )}

      {error && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{t('audit.errPrefix', { err: error })}</AlertDescription>
        </Alert>
      )}

      <DataTable<AuditLogOut>
        columns={columns}
        data={rows}
        loading={loading}
        error={null}
        getRowId={(a) => String(a.id)}
        searchPlaceholder={t('audit.search')}
        filters={
          <div className="flex flex-wrap items-end gap-2.5">
            <div className="flex flex-col gap-1">
              <Label className="text-xs">{t('audit.f.actor')}</Label>
              <Input value={fActor} onChange={(e) => setFActor(e.target.value)} placeholder="actor_name" className="h-8 w-28" />
            </div>
            <div className="flex flex-col gap-1">
              <Label className="text-xs">{t('audit.f.targetType')}</Label>
              <Select value={fTargetType || 'all'} onValueChange={(v) => setFTargetType(v === 'all' ? '' : v)}>
                <SelectTrigger size="sm" className="w-40"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {TARGET_TYPES.map((tt) => (
                    <SelectItem key={tt || 'all'} value={tt || 'all'}>{tt || t('audit.f.all')}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1">
              <Label className="text-xs">{t('audit.f.targetId')}</Label>
              <Input value={fTargetID} onChange={(e) => setFTargetID(e.target.value)} placeholder="target_id" className="h-8 w-24" />
            </div>
            <div className="flex flex-col gap-1">
              <Label className="text-xs">{t('audit.f.action')}</Label>
              <Input value={fAction} onChange={(e) => setFAction(e.target.value)} placeholder={t('audit.f.actionPh')} className="h-8 w-32" />
            </div>
            <div className="flex flex-col gap-1">
              <Label className="text-xs">{t('audit.f.from')}</Label>
              <Input type="datetime-local" value={fFrom} onChange={(e) => setFFrom(e.target.value)} className="h-8 w-44" />
            </div>
            <div className="flex flex-col gap-1">
              <Label className="text-xs">{t('audit.f.to')}</Label>
              <Input type="datetime-local" value={fTo} onChange={(e) => setFTo(e.target.value)} className="h-8 w-44" />
            </div>
            <div className="flex items-center gap-1.5">
              <Button size="sm" onClick={() => { setPage(1); setApplied(Date.now().toString()); }}>
                <Search /> {t('audit.f.query')}
              </Button>
              <Button variant="ghost" size="sm" onClick={resetFilters}>
                <RotateCcw /> {t('audit.f.reset')}
              </Button>
            </div>
          </div>
        }
        actions={
          <div className="flex items-center gap-2">
            <Button variant="outline" size="sm" disabled={loading} onClick={() => setApplied(Date.now().toString())}>
              <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('audit.f.refresh')}
            </Button>
            {role === 'admin' && (
              <Button variant="outline" size="sm" disabled={exportBusy} onClick={() => void handleExport()} title={t('audit.exportTitle')}>
                <Download /> {exportBusy ? t('audit.exporting') : t('audit.export')}
              </Button>
            )}
          </div>
        }
        manual={{ pageIndex: page, pageCount: pages, total, onPageChange: setPage }}
        emptyMessage={t('audit.empty')}
      />

    </div>
  );
}

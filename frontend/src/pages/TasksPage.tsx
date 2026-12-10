// 任务中心列表页：五类长任务同列表可见——
// 当前已入表任务 = 部署订单（deploy）/ 配置下发订单（config_dispatch）/ 设备批量动作（device_batch）。
// 数据只来自真 API：GET /api/tasks；进度直播在详情页（SSE /api/tasks/:id/events），列表不做轮询全量
// （有在跑任务时仅做列表级低频刷新——SSE 禁令针对任务进度流，列表快照刷新如实标注）。
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { RefreshCw, ListChecks, Loader, CheckCheck, OctagonAlert } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import { listTasks, fmtTime, ApiRequestError, type TaskOut } from '../api/client';
import { useI18n } from '@/i18n';
import { tr } from '../i18n/tr';
import type { MsgKey } from '../i18n/zh';
import { EmptyState } from '../components/StateBadge';
import { DataTable } from '../components/DataTable';
import { TaskProgress, StatCard, StatCardGrid } from '../components/StatBlock';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { InfoTip } from '../components/InfoTip';

// t() 函数形态（useI18n().t）
type TFn = (key: MsgKey, vars?: Record<string, string | number>) => string;

// 任务类型 / 状态枚举（只存值；展示标签渲染期取词，切语言即时生效）
const KINDS = [
  'deploy',
  'config_dispatch',
  'snmp_test',
  'oid_batch_test',
  'backup',
  'restore',
  'profile_capture',
  'topology_import',
  'health_check',
  'device_batch',
  'host-docker-install',
] as const;

const STATUSES = ['queued', 'running', 'succeeded', 'partial_failed', 'failed', 'cancelled'] as const;

function kindLabel(kind: string, t: TFn): string {
  switch (kind) {
    case 'deploy': return t('task.kind.deploy');
    case 'config_dispatch': return t('task.kind.configDispatch');
    case 'snmp_test': return t('task.kind.snmpTest');
    case 'oid_batch_test': return t('task.kind.oidBatchTest');
    case 'backup': return t('task.kind.backup');
    case 'restore': return t('task.kind.restore');
    case 'profile_capture': return t('task.kind.profileCapture');
    case 'topology_import': return t('task.kind.topologyImport');
    case 'health_check': return t('task.kind.healthCheck');
    case 'device_batch': return t('task.kind.deviceBatch');
    case 'host-docker-install': return t('task.kind.hostDockerInstall');
    default: return kind;
  }
}

// 跨页共用（TaskDetailPage 也用）：渲染期调用 tr，切语言随路由重挂载即时生效
export function taskStatusLabel(s: string): string {
  switch (s) {
    case 'queued': return tr('排队中', 'Queued');
    case 'running': return tr('执行中', 'Running');
    case 'succeeded': return tr('成功', 'Succeeded');
    case 'partial_failed': return tr('部分成功', 'Partially failed');
    case 'failed': return tr('失败', 'Failed');
    case 'cancelled': return tr('已取消', 'Cancelled');
    default: return s;
  }
}

// 状态 → 徽标色（四态：成功绿 / 部分成功黄 / 失败红 / 排队与已取消灰；执行中用中性主色）
const STATUS_BADGE: Record<string, string> = {
  queued: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
  running: 'border-primary/30 bg-primary/10 text-[var(--accent-text)]', // 执行中=中性主色，不占四态
  succeeded: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
  partial_failed: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
  failed: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
  cancelled: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--subtle-foreground)]',
};

const ACTIVE_STATUSES = new Set(['queued', 'running']);
const TASKS_PAGE_SIZE = 20;

export function taskStatusBadge(s: string): string {
  return STATUS_BADGE[s] ?? STATUS_BADGE.queued;
}

export default function TasksPage() {
  const { t } = useI18n();
  const [tasks, setTasks] = useState<TaskOut[] | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [statusFilter, setStatusFilter] = useState('');
  const [kindFilter, setKindFilter] = useState('');
  const [loading, setLoading] = useState(true);
  const [tick, setTick] = useState(0);
  const [page, setPage] = useState(1);
  const [total, setTotal] = useState(0);
  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);

  const load = useCallback(() => {
    const q = new URLSearchParams();
    if (statusFilter) q.set('status', statusFilter);
    if (kindFilter) q.set('kind', kindFilter);
    q.set('page', String(page));
    q.set('page_size', String(TASKS_PAGE_SIZE));
    const qs = q.toString();
    setLoading(true);
    setErr(null);
    listTasks(qs)
      .then((r) => {
        setTasks(r.data);
        setTotal(r.total);
        setErr(null);
      })
      .catch((e) => setErr(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, [statusFilter, kindFilter, page]);

  useEffect(() => {
    setPage(1);
  }, [statusFilter, kindFilter]);

  useEffect(() => load(), [load, tick]);

  const hasActive = (tasks ?? []).some((t) => ACTIVE_STATUSES.has(t.status));
  useEffect(() => {
    // 列表级低频刷新：仅存在在跑任务时（5s）；进度本体走详情页 SSE（禁轮询全量）
    if (hasActive) {
      timerRef.current = setInterval(() => setTick((n) => n + 1), 5000);
    }
    return () => {
      if (timerRef.current) clearInterval(timerRef.current);
      timerRef.current = null;
    };
  }, [hasActive]);

  const columns = useMemo<ColumnDef<TaskOut, any>[]>(
    () => [
      { accessorKey: 'id', header: 'ID' },
      { accessorKey: 'kind', header: t('task.col.kind'), cell: ({ getValue }) => kindLabel(getValue<string>(), t) },
      { accessorKey: 'title', header: t('task.col.title'), cell: ({ getValue }) => <span className="font-medium">{getValue<string>()}</span> },
      {
        accessorKey: 'status',
        header: t('task.col.status'),
        cell: ({ row }) => (
          <span className="flex items-center gap-1.5">
            <Badge variant="outline" className={taskStatusBadge(row.original.status)}>
              {taskStatusLabel(row.original.status)}
            </Badge>
            {row.original.error_class === 'cancelled' && <span className="text-muted-foreground text-xs">{t('task.cancelledByUser')}</span>}
          </span>
        ),
      },
      {
        accessorKey: 'progress',
        header: t('task.col.progress'),
        cell: ({ row }) => <TaskProgress value={row.original.progress} status={row.original.status} />,
      },
      { accessorKey: 'created_by_name', header: t('task.col.createdBy'), cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
      { accessorKey: 'started_at', header: t('task.col.started'), cell: ({ getValue }) => fmtTime(getValue<number>()) },
      { accessorKey: 'finished_at', header: t('task.col.finished'), cell: ({ getValue }) => fmtTime(getValue<number>()) },
      {
        id: 'detail',
        header: '',
        enableSorting: false,
        cell: ({ row }) => (
          <Link to={`/tasks/${row.original.id}`} className="text-primary text-sm hover:underline">{t('task.detail')}</Link>
        ),
      },
    ],
    [t],
  );

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      {/* 第三轮 类型B 台账骨架：统计卡（数字取页面已加载列表计数，纯展示） */}
      <StatCardGrid>
        <StatCard icon={ListChecks} label={t('task.stat.total')} value={tasks == null ? '—' : tasks.length} sub={t('task.stat.totalSub')} />
        <StatCard icon={Loader} label={t('task.stat.active')} value={tasks == null ? '—' : tasks.filter((t) => t.status === 'queued' || t.status === 'running').length} />
        <StatCard icon={CheckCheck} label={t('task.stat.succeeded')} value={tasks == null ? '—' : tasks.filter((t) => t.status === 'succeeded').length} dot="var(--state-ok)" />
        <StatCard icon={OctagonAlert} label={t('task.stat.failed')} value={tasks == null ? '—' : tasks.filter((t) => t.status === 'failed' || t.status === 'partial_failed').length} dot="var(--state-down)" />
      </StatCardGrid>

      {err && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{err}</AlertDescription>
        </Alert>
      )}

      <DataTable<TaskOut>
        columns={columns}
        data={tasks ?? []}
        loading={loading && tasks == null}
        error={null}
        getRowId={(t) => String(t.id)}
        searchPlaceholder={t('task.search')}
        filters={
          <>
            <Select value={statusFilter || 'all'} onValueChange={(v) => setStatusFilter(v === 'all' ? '' : v)}>
              <SelectTrigger size="sm" className="w-32" aria-label={t('task.filter.statusAria')}><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('task.filter.allStatus')}</SelectItem>
                {STATUSES.map((v) => (
                  <SelectItem key={v} value={v}>{taskStatusLabel(v)}</SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Select value={kindFilter || 'all'} onValueChange={(v) => setKindFilter(v === 'all' ? '' : v)}>
              <SelectTrigger size="sm" className="w-36" aria-label={t('task.filter.kindAria')}><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('task.filter.allKind')}</SelectItem>
                {KINDS.map((v) => (
                  <SelectItem key={v} value={v}>{kindLabel(v, t)}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </>
        }
        actions={
          <>
            {hasActive && <InfoTip>{t('task.activeHint')}</InfoTip>}
            <Button variant="outline" size="sm" onClick={() => setTick((n) => n + 1)}>
              <RefreshCw /> {t('task.refresh')}
            </Button>
          </>
        }
        emptyMessage={
          tasks != null && tasks.length === 0 ? (
            <EmptyState
              variant="inline"
              reason={t('task.empty')}
              dataTime={null}
            />
          ) : (
            '—'
          )
        }
      />

      <div className="mt-4 flex items-center justify-end gap-3">
        <span className="text-muted-foreground text-xs">
          {t('task.pageInfo', { total, page, pages: Math.max(1, Math.ceil(total / TASKS_PAGE_SIZE)) })}
        </span>
        <Button variant="outline" size="sm" disabled={loading || page <= 1} onClick={() => setPage((p) => Math.max(1, p - 1))}>
          {t('task.prev')}
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={loading || page >= Math.ceil(total / TASKS_PAGE_SIZE)}
          onClick={() => setPage((p) => p + 1)}
        >
          {t('task.next')}
        </Button>
      </div>
    </div>
  );
}

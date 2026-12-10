// 任务详情页：任务档案 + SSE 进度直播（fetch 流式读取，断线按 last_seq 自动补拉重连）
// + 关联订单步骤视图（GET /api/deploy-orders/:id 复用点亮接口）。
// 取消（operator/admin）：真停语义——在途通道操作中止、未起跑步骤不执行、不触发自动回滚。
import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Link, useParams } from 'react-router-dom';
import { ArrowLeft, RefreshCw, XCircle } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  getTask, cancelTask, connectTaskStream, fmtTime,
  ApiRequestError, type TaskOut, type TaskEventOut, type DeployOrderOut,
} from '../api/client';
import { useI18n } from '@/i18n';
import { tr } from '../i18n/tr';
import type { MsgKey } from '../i18n/zh';
import { verifyVerdictMeta } from '../lib/detailPages';
import { EmptyState } from '../components/StateBadge';
import { DataTable } from '../components/DataTable';
import { TaskProgress } from '../components/StatBlock';
import { taskStatusLabel, taskStatusBadge } from './TasksPage';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

// t() 函数形态（useI18n().t）
type TFn = (key: MsgKey, vars?: Record<string, string | number>) => string;

// handleGetOrder 出参步骤视图（api/deploy_orders.go hosts 摘要）
interface OrderHostView {
  host_id: number;
  host_name: string;
  mgmt_ip: string;
  status: string;
  failure_class?: string;
  failure_msg?: string;
  preflight?: Array<{ check: string; result: string; detail: string }>;
  step_counts?: Record<string, number>;
  steps?: Array<{
    seq: number; stage: string; action: string; component_key: string; status: string;
    checkpoint?: boolean; error_class?: string; error?: string; detail?: unknown;
  }>;
}

// 事件 payload.kind → 展示标签（渲染期取词）
function eventKindLabel(kind: string, t: TFn): string {
  switch (kind) {
    case 'task': return t('td.kind.task');
    case 'host': return t('td.kind.host');
    case 'step': return t('td.kind.step');
    case 'progress': return t('td.kind.progress');
    case 'preflight': return t('td.kind.preflight');
    case 'verify': return t('td.kind.verify');
    case 'rollback': return t('td.kind.rollback');
    case 'rollback_finished': return t('td.kind.rollbackFinished');
    case 'double_fail': return t('td.kind.doubleFail');
    case 'config_version': return t('td.kind.configVersion');
    default: return kind;
  }
}

const STEP_BADGE: Record<string, string> = {
  pending: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
  running: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
  succeeded: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
  failed: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
  skipped: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--subtle-foreground)]',
};

function StepBadge({ status }: { status: string }) {
  return (
    <Badge variant="outline" className={STEP_BADGE[status] ?? STEP_BADGE.pending}>
      {status}
    </Badge>
  );
}

export default function TaskDetailPage({ role }: { role: string | null }) {
  const { t, lang } = useI18n();
  const { id } = useParams();
  const taskId = Number(id);
  const [task, setTask] = useState<TaskOut | null>(null);
  const [loadErr, setLoadErr] = useState<string | null>(null);
  const [events, setEvents] = useState<TaskEventOut[]>([]);
  const [connected, setConnected] = useState<boolean | null>(null);
  const [streamErr, setStreamErr] = useState<string | null>(null);
  const [cancelErr, setCancelErr] = useState<string | null>(null);
  const [cancelling, setCancelling] = useState(false);
  const [cancelOpen, setCancelOpen] = useState(false);
  const [cancelReason, setCancelReason] = useState('');
  const [refreshing, setRefreshing] = useState(false);
  const [order, setOrder] = useState<{ order: DeployOrderOut; hosts: OrderHostView[] } | null>(null);
  const [orderErr, setOrderErr] = useState<string | null>(null);
  // lastSeqRef：重连补拉锚点（服务端按 seq > last_seq 回放——断线不丢事件）
  const lastSeqRef = useRef(0);
  const orderID = task?.payload?.order_id ?? 0;

  const refreshOrder = useCallback(() => {
    if (!orderID) return Promise.resolve();
    return fetchOrderDetail(orderID).then((d) => {
      setOrder({ order: d.order, hosts: d.hosts });
      setOrderErr(null);
    }).catch((e) => setOrderErr(String(e)));
  }, [orderID]);

  const reloadTask = useCallback(() => {
    if (!Number.isFinite(taskId) || taskId <= 0) {
      setLoadErr(tr('任务 ID 非法', 'Invalid task ID'));
      return;
    }
    setRefreshing(true);
    setLoadErr(null);
    getTask(taskId)
      .then((r) => {
        setTask(r.data.task);
        lastSeqRef.current = r.data.last_seq;
        void refreshOrder();
      })
      .catch((e) => setLoadErr(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setRefreshing(false));
  }, [taskId, refreshOrder]);

  useEffect(() => {
    reloadTask();
  }, [reloadTask]);

  // SSE 进度直播：done 终局自停；断线自动重连补拉（connectTaskStream 内建退避）
  useEffect(() => {
    if (!task) return;
    setEvents([]);
    const stop = connectTaskStream(taskId, {
      onEvent: (ev) => {
        if (ev.seq > lastSeqRef.current) lastSeqRef.current = ev.seq;
        setEvents((prev) => [...prev, ev]);
        if (ev.type === 'done') {
          // 终局：任务行与订单视图各刷新一次（done 携终态，任务行 result 由引擎回写）
          getTask(taskId).then((r) => setTask(r.data.task)).catch(() => null);
          setTimeout(refreshOrder, 300);
        }
      },
      onStatus: setConnected,
      onError: (m) => setStreamErr(m),
    });
    return stop;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [task?.id, taskId, refreshOrder]);

  useEffect(() => {
    void refreshOrder();
  }, [refreshOrder]);

  const confirmCancel = async () => {
    if (!task) return;
    setCancelling(true);
    setCancelErr(null);
    try {
      const r = await cancelTask(task.id, cancelReason.trim());
      setTask(r.data);
      setCancelOpen(false);
      setCancelReason('');
    } catch (e) {
      setCancelErr(e instanceof ApiRequestError ? `${e.body.message}${tr('（code={code}）', ' (code={code})', { code: e.body.code })}` : String(e));
    } finally {
      setCancelling(false);
    }
  };

  // 时间线倒序（最新在上——直播观感）；同 seq 幂等
  const timeline = useMemo(() => {
    const seen = new Set<number>();
    const out: TaskEventOut[] = [];
    for (let i = events.length - 1; i >= 0; i--) {
      const e = events[i];
      if (seen.has(e.seq)) continue;
      seen.add(e.seq);
      out.push(e);
    }
    return out;
  }, [events]);

  const eventColumns = useMemo<ColumnDef<TaskEventOut, any>[]>(
    () => [
      { accessorKey: 'seq', header: 'seq' },
      {
        accessorKey: 'type',
        header: t('td.col.type'),
        cell: ({ row }) => {
          const p = row.original.payload as Record<string, unknown>;
          const kind = String(p['kind'] ?? '');
          return (
            <span className="flex items-center gap-1.5">
              <Badge variant="outline">{row.original.type}</Badge>
              <span className="text-muted-foreground text-xs">{eventKindLabel(kind, t)}</span>
            </span>
          );
        },
      },
      { accessorKey: 'created_at', header: t('td.col.time'), cell: ({ getValue }) => <span className="text-muted-foreground text-xs">{fmtTime(getValue<number>())}</span> },
      {
        id: 'content',
        header: t('td.col.content'),
        enableSorting: false,
        cell: ({ row }) => <EventContent ev={row.original} />,
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [],
  );

  if (loadErr) {
    return (
      <div className="flex-1 space-y-3 p-5">
        <Alert variant="destructive">
          <AlertDescription>{loadErr}</AlertDescription>
        </Alert>
        <Button variant="outline" size="sm" asChild>
          <Link to="/tasks"><ArrowLeft /> {t('td.back')}</Link>
        </Button>
      </div>
    );
  }
  if (!task) {
    return <div className="text-muted-foreground flex flex-1 items-center justify-center">{t('td.loading')}</div>;
  }

  const terminal = !['queued', 'running'].includes(task.status);
  const canCancel = !terminal && (role === 'admin' || role === 'operator');

  const orderHostColumns: ColumnDef<OrderHostView, any>[] = [
    {
      accessorKey: 'host_name',
      header: t('td.col.host'),
      cell: ({ row }) => (
        <>
          {row.original.host_name}
          <span className="text-muted-foreground block text-xs">{row.original.mgmt_ip}</span>
        </>
      ),
    },
    {
      accessorKey: 'status',
      header: t('td.col.status'),
      cell: ({ row }) => (
        <>
          <StepBadge status={row.original.status} />
          {row.original.failure_msg && <p className="text-muted-foreground mt-0.5 text-xs">{row.original.failure_msg}</p>}
        </>
      ),
    },
    {
      id: 'counts',
      header: t('td.col.stepCounts'),
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs">
          {row.original.step_counts && Object.entries(row.original.step_counts).filter(([, n]) => n > 0).map(([k, n]) => `${k}=${n}`).join(' ')}
        </span>
      ),
    },
    {
      id: 'steps',
      header: t('td.col.steps'),
      enableSorting: false,
      cell: ({ row }) => (
        <div className="space-y-0.5">
          {(row.original.steps ?? []).map((s) => (
            <p key={s.seq} className="text-muted-foreground text-xs">
              <StepBadge status={s.status} /> {s.seq} [{s.stage}]{s.component_key ? ` ${s.component_key}` : ''}{s.checkpoint ? ` ${t('td.step.checkpoint')}` : ''}
              {s.error ? ` — ${s.error}` : ''}
            </p>
          ))}
        </div>
      ),
    },
  ];

  const streamState = terminal
    ? t('td.stream.closed')
    : `${t('td.stream.live')}${connected == null ? '' : connected ? ` · ${t('td.stream.connected')}` : ` · ${t('td.stream.reconnecting')}`}`;

  return (
    <div className="workbench-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-base font-semibold">{t('td.title', { id: task.id, title: task.title })}</h2>
          <Badge variant="outline" className={taskStatusBadge(task.status)}>{taskStatusLabel(task.status)}</Badge>
        </div>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="outline" size="sm" disabled={refreshing} onClick={reloadTask}>
            <RefreshCw className={refreshing ? 'animate-spin' : ''} /> {t('td.refresh')}
          </Button>
          <Button variant="ghost" size="sm" asChild>
            <Link to="/tasks"><ArrowLeft /> {t('td.back')}</Link>
          </Button>
        </div>
      </div>

      <Card className="mb-4 gap-3 py-4">
        <CardContent className="space-y-3">
          <TaskProgress value={task.progress} status={task.status} />
          <p className="text-muted-foreground text-xs leading-relaxed">
            {t('td.meta.kind')} {task.kind} · {t('td.meta.createdBy')} {task.created_by_name || '—'} ·
            {' '}{t('td.meta.created')} {fmtTime(task.created_at)} · {t('td.meta.started')} {fmtTime(task.started_at)} · {t('td.meta.finished')} {fmtTime(task.finished_at)} · {t('td.meta.heartbeat')} {fmtTime(task.heartbeat_at)}
            {task.error_class && <> · error_class={task.error_class}</>}
            {task.error_msg && <> · {task.error_msg}</>}
          </p>
          {task.payload?.order_id && (
            <p className="text-muted-foreground text-xs">
              {t('td.relatedOrder')} <Link to="/deploy-center" className="text-primary hover:underline">#{task.payload.order_id}</Link>
              （{task.payload.order_type}
              {task.payload.exec_mode ? ` · ${task.payload.exec_mode}` : ''}
              {task.payload.config_version_id ? ` · ${t('td.cfgVersion', { id: task.payload.config_version_id })}` : ''}
              {task.payload.hosts && task.payload.hosts.length > 0 &&
                ` · ${t('td.hostsList', { hosts: task.payload.hosts.map((h) => h.name || h.id).join(lang === 'en' ? ', ' : '、') })}`}
              ）
            </p>
          )}
          {task.result != null && (
            <p className="text-muted-foreground break-all font-mono text-xs">{JSON.stringify(task.result)}</p>
          )}
          {canCancel && (
            <div className="space-y-2">
              {!cancelOpen ? (
                <Button variant="destructive" size="sm" onClick={() => { setCancelOpen(true); setCancelErr(null); }} disabled={cancelling}>
                  <XCircle /> {t('td.cancel.run')}
                </Button>
              ) : (
                <div className="flex flex-wrap items-center gap-2 rounded-xl border border-[var(--state-down-border)] bg-[var(--state-down-bg)] p-3">
                  <Input
                    value={cancelReason}
                    onChange={(e) => setCancelReason(e.target.value)}
                    placeholder={t('td.cancel.reasonPlaceholder')}
                    className="h-8 w-72 max-w-full"
                  />
                  <Button variant="destructive" size="sm" disabled={cancelling} onClick={() => void confirmCancel()}>
                    {cancelling ? t('td.cancel.doing') : t('td.cancel.confirm')}
                  </Button>
                  <Button variant="ghost" size="sm" disabled={cancelling} onClick={() => setCancelOpen(false)}>
                    {t('td.cancel.abort')}
                  </Button>
                </div>
              )}
              {cancelErr && <p className="text-destructive text-xs">{cancelErr}</p>}
            </div>
          )}
          {terminal && <p className="text-muted-foreground text-xs">{t('td.terminal', { status: taskStatusLabel(task.status) })}</p>}
        </CardContent>
      </Card>

      <Card className="mb-4 gap-3 py-4">
        <CardHeader className="flex-row items-center gap-2">
          <CardTitle className="text-sm">
            {`${t('td.stream.title')} · ${streamState}`}
          </CardTitle>
          {!terminal && (
            <span className="relative flex size-2">
              <span className={connected ? 'absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--state-ok)] opacity-60' : 'absolute inline-flex h-full w-full animate-ping rounded-full bg-[var(--state-warn)] opacity-60'} />
              <span className={connected ? 'relative inline-flex size-2 rounded-full bg-[var(--state-ok)]' : 'relative inline-flex size-2 rounded-full bg-[var(--state-warn)]'} />
            </span>
          )}
        </CardHeader>
        <CardContent>
          {streamErr && (
            <Alert variant="destructive" className="mb-3">
              <AlertDescription>{t('td.stream.err', { err: streamErr })}</AlertDescription>
            </Alert>
          )}
          {timeline.length === 0 ? (
            <EmptyState
              variant="inline"
              reason={connected ? t('td.stream.waitConnected') : t('td.stream.waitQueued')}
              dataTime={null}
            />
          ) : (
            <DataTable<TaskEventOut>
              columns={eventColumns}
              data={timeline}
              error={null}
              getRowId={(e) => String(e.seq)}
              pageSize={15}
              emptyMessage="—"
            />
          )}
        </CardContent>
      </Card>

      {orderID > 0 && (
        <Card className="gap-3 py-4">
          <CardHeader><CardTitle className="text-sm">{t('td.order.title', { id: orderID })}</CardTitle></CardHeader>
          <CardContent>
            {orderErr && (
              <Alert variant="destructive" className="mb-3">
                <AlertDescription>{orderErr}</AlertDescription>
              </Alert>
            )}
            {!orderErr && !order && <p className="text-muted-foreground text-sm">{t('td.order.loading')}</p>}
            {order && (
              <>
                <p className="text-muted-foreground mb-3 text-xs">
                  {t('td.order.status')} <Badge variant="outline">{order.order.status}</Badge> ·
                  {' '}{t('td.order.type')} {order.order.order_type} · {t('td.order.started')} {fmtTime(order.order.started_at)} · {t('td.order.finished')} {fmtTime(order.order.finished_at)}
                </p>
                <DataTable<OrderHostView>
                  columns={orderHostColumns}
                  data={order.hosts}
                  error={null}
                  getRowId={(h) => String(h.host_id)}
                  emptyMessage="—"
                />
              </>
            )}
          </CardContent>
        </Card>
      )}
    </div>
  );
}

// fetchOrderDetail 订单详情（GET /api/deploy-orders/:id —— data: {order, hosts}）。
async function fetchOrderDetail(id: number): Promise<{ order: DeployOrderOut; hosts: OrderHostView[] }> {
  const resp = await fetch(`/api/deploy-orders/${id}`);
  if (!resp.ok) throw new Error(tr('订单详情 HTTP {status}', 'Order detail HTTP {status}', { status: resp.status }));
  const body = (await resp.json()) as { data: { order: DeployOrderOut; hosts: OrderHostView[] } };
  return body.data;
}

// EventContent 单事件渲染（kind 分型；内容列给足语义，禁裸 JSON 一把梭）。
function EventContent({ ev }: { ev: TaskEventOut }) {
  const { t } = useI18n();
  const p = ev.payload as Record<string, unknown>;
  const kind = String(p['kind'] ?? '');
  let content: ReactNode;
  switch (kind) {
    case 'task': {
      const ts = p['task_status'] != null ? <Badge variant="outline" className={taskStatusBadge(String(p['task_status']))}>{taskStatusLabel(String(p['task_status']))}</Badge> : null;
      const cancel = p['cancel'] as { by?: string; reason?: string; executor_active?: boolean } | undefined;
      content = (
        <>
          {ts} {typeof p['note'] === 'string' && <span className="text-muted-foreground text-xs">{p['note'] as string}</span>}
          {cancel && (
            <span className="text-muted-foreground text-xs">
              {t('td.ev.cancelBy', { by: cancel.by ?? '—', active: String(cancel.executor_active) })}
              {cancel.reason ? t('td.ev.cancelReason', { reason: cancel.reason }) : ''}
            </span>
          )}
          {p['order_final'] != null && <span className="text-muted-foreground text-xs">{t('td.ev.orderFinal', { v: String(p['order_final']) })}</span>}
        </>
      );
      break;
    }
    case 'host':
      content = (
        <>
          <b>{String(p['host_name'] ?? p['host_id'] ?? '')}</b>{' '}
          {String(p['from'] ?? '')} → <StepBadge status={String(p['to'] ?? '')} />
          {p['failure_msg'] ? <span className="text-muted-foreground text-xs"> {p['failure_msg'] as string}</span> : null}
        </>
      );
      break;
    case 'step':
      content = (
        <>
          <b>{String(p['host_name'] ?? '')}</b> {t('td.ev.step', { seq: String(p['step_seq'] ?? '') })} [{String(p['stage'] ?? '')}
          {p['component_key'] ? ` · ${String(p['component_key'])}` : ''}]{' '}
          {String(p['from'] ?? '')} → <StepBadge status={String(p['to'] ?? '')} />
          {p['error'] ? <span className="text-muted-foreground text-xs"> {p['error'] as string}{p['error_class'] ? `（${String(p['error_class'])}）` : ''}</span> : null}
        </>
      );
      break;
    case 'progress': {
      const pct = Number(p['progress'] ?? 0);
      content = (
        <>
          <div className="w-56"><TaskProgress value={pct} status="running" /></div>
          <span className="text-muted-foreground text-xs"> {t('td.ev.progressSteps', { done: String(p['done_steps'] ?? ''), total: String(p['total_steps'] ?? '') })}</span>
        </>
      );
      break;
    }
    case 'preflight': {
      const items = (p['items'] as Array<{ check: string; result: string; detail: string }>) ?? [];
      content = (
        <>
          <b>{String(p['host_name'] ?? '')}</b> {t('td.ev.preflight', { n: items.length })}
          {items.map((it, i) => (
            <span key={i} className="text-muted-foreground ml-1 text-xs">
              {it.check}=
              <Badge
                variant="outline"
                className={it.result === 'pass'
                  ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                  : it.result === 'warn'
                    ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'
                    : 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]'}
              >
                {it.result}
              </Badge>
            </span>
          ))}
        </>
      );
      break;
    }
    case 'verify': {
      const v = String(p['verdict'] ?? '');
      const meta = verifyVerdictMeta(v);
      content = (
        <>
          <b>{String(p['host_name'] ?? '')}</b> {t('td.ev.verify')}
          <Badge variant="outline" className={meta.badgeClass}>
            {meta.label}
          </Badge>
          <span className="text-muted-foreground text-xs"> {String(p['summary'] ?? '')}</span>
        </>
      );
      break;
    }
    case 'rollback':
    case 'rollback_finished':
    case 'double_fail':
      content = (
        <>
          {p['rollback_triggered'] === true && <b>{t('td.ev.rollbackTriggered')}</b>}
          {p['rollback_order_id'] != null && <span className="text-muted-foreground text-xs"> {t('td.ev.rollbackOrder', { id: String(p['rollback_order_id']) })}</span>}
          {p['reason'] != null && <span className="text-muted-foreground text-xs"> {String(p['reason'])}</span>}
          {p['note'] != null && <span className="text-muted-foreground text-xs"> {String(p['note'])}</span>}
        </>
      );
      break;
    case 'config_version':
      content = (
        <>
          {t('td.ev.cfgVersion', { id: String(p['config_version_id'] ?? '') })}
          {p['from'] != null ? `${String(p['from'])} → ` : ''}
          <b>{String(p['to'] ?? '')}</b>
          {p['note'] != null && <span className="text-muted-foreground text-xs"> {String(p['note'])}</span>}
        </>
      );
      break;
    default:
      content = <span className="text-muted-foreground break-all font-mono text-xs">{JSON.stringify(p)}</span>;
  }
  return <div className="flex flex-wrap items-center gap-1">{content}</div>;
}

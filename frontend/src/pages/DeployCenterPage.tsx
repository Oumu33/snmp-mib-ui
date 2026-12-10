// 部署中心页（2026-12-09 瘦身改版，用户亲点）：只做「进度＋记录」——订单列表
// （订单号/类型/目标/实时进度条/状态/起止时间；行操作=步骤详情、重试失败步、
// 整单回滚），在途单 4 秒轮询刷新（与集群页共用 OrderProgressBar）。
// 建单入口已全部迁出：生命周期建单（升级/卸载/配置更新）走主机登记的实例级
// 操作；配置产物与漂移对账按主机归位到主机详情页；模板资产页已下线。
// 数据只来自真 API：GET /api/deploy-orders?summary=1（附现算 progress 与
// target_summary）；拦截原因由 API 原文明示，前端不预判不吞错。
// 整单回滚：订单行「整单回滚」→ 二次确认面板（GET rollback-preview 逐项列出
// 回到的版本/配置与不回滚原因）→ POST rollback 建回滚单。
import { useCallback, useEffect, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { ChevronDown, ChevronRight, Recycle, RefreshCw, Undo2, WandSparkles } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  listDeployOrders, fmtTime, ApiRequestError, getDeployOrder,
  type DeployOrderOut, type OrderHostSummaryOut,
} from '../api/client';
import { OrderStepList, ResumeOrderControl } from '../components/OrderSteps';
import { OrderProgressBar } from '../components/OrderProgressBar';
import { ORDER_TYPE_LABEL, canOfferRollback, summarizeRollback, versionMove, configMove } from '../lib/orderRollback';
import { getOrderRollbackPreview, rollbackDeployOrder, type OrderRollbackPreviewOut } from '../api/client';
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { InfoTip } from '../components/InfoTip';
import { toneClass } from '../lib/configManagement';
import { EmptyState } from '../components/StateBadge';
import { DataTable } from '../components/DataTable';
import { StatCardGrid, StatCard } from '../components/StatBlock';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { useI18n } from '@/i18n';

const ORDER_STATUS_KEYS: Record<string, 'host.order.succeeded' | 'host.order.failed' | 'host.order.partial' | 'host.order.running' | 'host.order.queued' | 'host.order.rolledBack'> = {
  succeeded: 'host.order.succeeded', failed: 'host.order.failed', partial_failed: 'host.order.partial',
  running: 'host.order.running', queued: 'host.order.queued', rolled_back: 'host.order.rolledBack',
};

export default function DeployCenterPage({ role }: { role: string | null }) {
  const { t, lang } = useI18n();
  const joinSep = lang === 'en' ? ', ' : '、';
  const canWrite = role === 'admin' || role === 'operator';
  const [orders, setOrders] = useState<DeployOrderOut[] | null>(null);
  const [ordersErr, setOrdersErr] = useState<{ status?: number; code: string; message: string; planned?: string } | null>(null);
  const [rbOrder, setRbOrder] = useState<DeployOrderOut | null>(null);
  const [loading, setLoading] = useState(true);
  const [expandedOrderId, setExpandedOrderId] = useState<number | null>(null);
  const [orderDetail, setOrderDetail] = useState<Record<number, { hosts: OrderHostSummaryOut[] } | { err: string }>>({});

  const toggleOrderSteps = (o: DeployOrderOut) => {
    if (expandedOrderId === o.id) {
      setExpandedOrderId(null);
      return;
    }
    setExpandedOrderId(o.id);
    if (!orderDetail[o.id]) {
      getDeployOrder(o.id)
        .then((d) => setOrderDetail((cur) => ({ ...cur, [o.id]: { hosts: d.data.hosts ?? [] } })))
        .catch((e) => setOrderDetail((cur) => ({ ...cur, [o.id]: { err: e instanceof ApiRequestError ? e.message : String(e) } })));
    }
  };
  // 顶部回收区（2026-11-28 用户定版）：默认收起；只留回滚类入口与跳转，
  // 建单入口已随生命周期表单迁出（2026-12-09 改版）。
  const [recycleOpen, setRecycleOpen] = useState(false);

  const load = useCallback(() => {
    setLoading(true);
    setOrdersErr(null);
    listDeployOrders()
      .then((r) => {
        setOrders(r.data ?? []);
        setOrdersErr(null);
      })
      .catch((e) => {
        setOrders(null);
        if (e instanceof ApiRequestError) {
          const d = (e.body.details ?? {}) as { planned?: string };
          setOrdersErr({ status: e.status, code: e.body.code, message: e.body.message, planned: d.planned });
        } else {
          setOrdersErr({ code: 'error', message: String(e) });
        }
      })
      .finally(() => setLoading(false));
  }, []);

  useEffect(() => load(), [load]);

  // 在途单实时刷新：任一单 queued/running 时 4 秒轮询，全部落定即停。
  const anyActiveOrder = (orders ?? []).some((o) => o.status === 'queued' || o.status === 'running');
  useEffect(() => {
    if (!anyActiveOrder) return;
    const iv = setInterval(load, 4000);
    return () => clearInterval(iv);
  }, [anyActiveOrder, load]);

  const orderStatusClass = (st: string) => {
    if (st === 'succeeded') return 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]';
    if (st === 'failed') return 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]';
    if (st === 'partial_failed' || st === 'running') return 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]';
    return 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]';
  };
  const statusLabel = (st: string) => {
    const k = ORDER_STATUS_KEYS[st];
    return k ? t(k) : st;
  };

  const orderColumns: ColumnDef<DeployOrderOut, any>[] = [
    { accessorKey: 'id', header: t('dc.col.orderId'), cell: ({ getValue }) => <span className="font-mono">#{getValue<number>()}</span> },
    { accessorKey: 'order_type', header: t('dc.col.type'), cell: ({ getValue }) => ORDER_TYPE_LABEL[getValue<string>()] ?? getValue<string>() },
    {
      id: 'target',
      header: t('dc.col.target'),
      enableSorting: false,
      cell: ({ row }) => {
        const ts = row.original.target_summary;
        if (!ts) return <span className="text-muted-foreground">—</span>;
        const hosts = (ts.host_names ?? []).join(joinSep) || '—';
        const comps = (ts.component_keys ?? []).join(joinSep);
        return (
          <span className="text-xs">
            {hosts}
            {comps && <span className="text-muted-foreground"> · {comps}</span>}
          </span>
        );
      },
    },
    {
      id: 'progress',
      header: t('dc.col.progress'),
      enableSorting: false,
      cell: ({ row }) => {
        const o = row.original;
        const pr = o.progress;
        return (
          <div className="flex min-w-44 items-center gap-2">
            <div className="flex-1">
              {pr ? (
                <OrderProgressBar
                  segments={[{ id: o.id, status: o.status, steps_total: pr.steps_total, steps_done: pr.steps_done, failed_step: pr.failed_step }]}
                  showText={false}
                />
              ) : (
                <span className="text-muted-foreground text-xs">—</span>
              )}
            </div>
            <span className="text-muted-foreground text-xs whitespace-nowrap">
              {pr ? `${pr.steps_done}/${pr.steps_total}` : ''}
            </span>
            <Button variant="ghost" size="sm" onClick={() => toggleOrderSteps(o)} aria-expanded={expandedOrderId === o.id}>
              {expandedOrderId === o.id ? <ChevronDown /> : <ChevronRight />} {t('dc.steps.detail')}
            </Button>
          </div>
        );
      },
    },
    {
      accessorKey: 'status',
      header: t('dc.col.status'),
      cell: ({ getValue }) => {
        const st = getValue<string>();
        return <Badge variant="outline" className={orderStatusClass(st)}>{statusLabel(st)}</Badge>;
      },
    },
    {
      id: 'span',
      header: t('dc.col.span'),
      enableSorting: false,
      cell: ({ row }) => (
        <span className="text-muted-foreground text-xs whitespace-nowrap">
          {row.original.started_at ? fmtTime(row.original.started_at) : fmtTime(row.original.created_at)}
          {' → '}
          {row.original.finished_at ? fmtTime(row.original.finished_at) : '—'}
        </span>
      ),
    },
    ...(canWrite ? [{
      id: 'actions',
      header: t('dc.col.actions'),
      enableSorting: false,
      cell: ({ row }: { row: { original: DeployOrderOut } }) => (
        <div className="flex flex-col items-start gap-1.5">
          {canOfferRollback(row.original) && (
            <Button variant="outline" size="sm" onClick={() => setRbOrder(row.original)}>
              <Undo2 /> {t('dc.rollback')}
            </Button>
          )}
          <ResumeOrderControl order={row.original} canWrite={canWrite} onResumed={load} />
          {!canOfferRollback(row.original) && row.original.status !== 'failed' && row.original.status !== 'partial_failed' && (
            <span className="text-muted-foreground text-xs">—</span>
          )}
        </div>
      ),
    }] : []),
  ];

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <span className="ml-auto flex gap-2">
          <Button variant="outline" size="sm" aria-expanded={recycleOpen} onClick={() => setRecycleOpen((v) => !v)}>
            <Recycle /> {t('dc.recycle.title')} <ChevronDown className={recycleOpen ? 'rotate-180 transition-transform' : 'transition-transform'} />
          </Button>
          <Button variant="outline" size="sm" disabled={loading} onClick={load}>
            <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('dc.refresh')}
          </Button>
        </span>
      </div>

      {recycleOpen && (
        <Card className="mb-4 gap-3 py-4">
          <CardHeader><CardTitle className="text-sm">{t('dc.recycle.title')}</CardTitle></CardHeader>
          <CardContent className="space-y-3">
            <div className="space-y-1">
              <div className="text-xs font-medium">{t('dc.recycle.orders')}</div>
              {(() => {
                const rb = (orders ?? []).filter((o) => canOfferRollback(o));
                if (rb.length === 0) return <div className="text-muted-foreground text-xs">{t('dc.recycle.ordersNone')}</div>;
                return rb.slice(0, 8).map((o) => (
                  <div key={o.id} className="flex flex-wrap items-center gap-2 text-xs">
                    <span className="font-mono">#{o.id}</span>
                    <span>{ORDER_TYPE_LABEL[o.order_type] ?? o.order_type}</span>
                    <Badge variant="outline" className={orderStatusClass(o.status)}>{statusLabel(o.status)}</Badge>
                    <span className="text-muted-foreground">{fmtTime(o.created_at)}</span>
                    {canWrite && (
                      <Button variant="outline" size="sm" onClick={() => setRbOrder(o)}>
                        <Undo2 /> {t('dc.rollback')}
                      </Button>
                    )}
                  </div>
                ));
              })()}
            </div>
            <div className="flex flex-wrap items-center gap-2 border-t pt-2 text-xs">
              <span className="font-medium">{t('dc.recycle.group')}</span>
              <Button variant="outline" size="sm" asChild className="ml-auto">
                <Link to="/cluster-deploy">{t('dc.recycle.go')}</Link>
              </Button>
            </div>
            <div className="flex flex-wrap items-center gap-2 border-t pt-2 text-xs">
              <span className="font-medium">{t('dc.recycle.config')}</span>
              <Button variant="outline" size="sm" asChild className="ml-auto">
                <Link to="/config">{t('dc.recycle.go')}</Link>
              </Button>
            </div>
          </CardContent>
        </Card>
      )}

      <StatCardGrid>
        <StatCard label={t('dc.stat.orders')} value={orders == null ? '—' : orders.length} />
        <StatCard label={t('dc.stat.running')} value={orders == null ? '—' : orders.filter((o) => o.status === 'queued' || o.status === 'running').length} dot="var(--state-unknown)" />
        <StatCard label={t('dc.stat.succeeded')} value={orders == null ? '—' : orders.filter((o) => o.status === 'succeeded').length} dot="var(--state-ok)" />
        <StatCard label={t('dc.stat.failed')} value={orders == null ? '—' : orders.filter((o) => o.status === 'failed' || o.status === 'partial_failed').length} dot="var(--state-down)" />
      </StatCardGrid>

      <Card className="mb-4 gap-3 py-4">
        <CardHeader><CardTitle className="text-sm">{t('dc.card.orders')}</CardTitle></CardHeader>
        <CardContent>
          {loading && <p className="text-muted-foreground text-sm">{t('dc.loading')}</p>}
          {!loading && orders == null && ordersErr && (
            ordersErr.status === 403 ? (
              <Alert variant="destructive">
                <AlertDescription>{t('dc.orders403', { m: ordersErr.message })}</AlertDescription>
              </Alert>
            ) : (
              <EmptyState
                variant="inline"
                reason={t('dc.ordersLoadFail', { c: ordersErr.code, m: ordersErr.message })}
                dataTime={null}
              />
            )
          )}
          {!loading && orders != null && orders.length === 0 && (
            <EmptyState
              variant="inline"
              reason={t('dc.noOrders')}
              dataTime={null}
            />
          )}
          {!loading && orders != null && orders.length > 0 && (
            <DataTable<DeployOrderOut>
              columns={orderColumns}
              data={orders}
              error={null}
              getRowId={(o) => String(o.id)}
              emptyMessage="—"
              isExpanded={(o) => expandedOrderId === o.id}
              expandedContent={(o) => {
                const d = orderDetail[o.id];
                if (!d) return <p className="text-muted-foreground text-xs">{t('dc.steps.loading')}</p>;
                if ('err' in d) return <p className="text-xs text-[var(--state-down-text)]">{t('dc.steps.loadFail', { m: d.err })}</p>;
                return (
                  <div className="space-y-2">
                    <OrderStepList hosts={d.hosts} />
                    <ResumeOrderControl order={o} canWrite={canWrite} onResumed={load} />
                  </div>
                );
              }}
            />
          )}
        </CardContent>
      </Card>

      <Card className="mb-4 gap-3 py-4">
        <CardHeader><CardTitle className="text-sm">{t('dc.card.plan')}</CardTitle></CardHeader>
        <CardContent className="space-y-3">
          <div className="flex items-center gap-3">
            <Button size="sm" asChild>
              <Link to="/deploy-wizard"><WandSparkles /> {t('dc.openWizard')}</Link>
            </Button>
            {role === 'viewer' && <span className="text-muted-foreground text-xs">{t('dc.viewerNoWizard')}</span>}
          </div>
        </CardContent>
      </Card>

      <Sheet open={rbOrder != null} onOpenChange={(o) => !o && setRbOrder(null)}>
        <SheetContent className="sm:max-w-3xl">
          {rbOrder && <RollbackPanel key={rbOrder.id} order={rbOrder} onDone={load} />}
        </SheetContent>
      </Sheet>
    </div>
  );
}
// ---- 整单回滚二次确认面板（件2；数据全部来自 rollback-preview，前端不预判）----

function RollbackPanel({ order, onDone }: { order: DeployOrderOut; onDone: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [pv, setPv] = useState<OrderRollbackPreviewOut | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);

  useEffect(() => {
    getOrderRollbackPreview(order.id)
      .then((r) => setPv(r.data))
      .catch((e) => setErr(e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e)));
  }, [order.id]);

  const sum = pv ? summarizeRollback(pv) : null;

  const confirm = async () => {
    setBusy(true);
    setMsg(null);
    try {
      const r = await rollbackDeployOrder(order.id);
      onDone();
      if (r.data.task_id) {
        navigate(`/tasks/${r.data.task_id}`);
        return;
      }
      setMsg({ ok: true, text: t('dc.rb.done', { head: r.data.replay ? t('dc.rb.replay') : t('dc.rb.created'), id: r.data.order_id }) });
    } catch (e) {
      setMsg({ ok: false, text: e instanceof ApiRequestError ? t('dc.rb.rejected', { c: e.body.code, m: e.body.message }) : String(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <SheetHeader>
        <SheetTitle>{t('dc.rb.title', { id: order.id, type: ORDER_TYPE_LABEL[order.order_type] ?? order.order_type })}</SheetTitle>
        <SheetDescription className="flex items-center gap-1">
          {t('dc.rb.desc')}
          <InfoTip>{t('dc.rb.tip')}</InfoTip>
        </SheetDescription>
      </SheetHeader>
      <div className="flex-1 space-y-3 overflow-auto px-6 py-4">
        {err && (
          <Alert variant="destructive"><AlertDescription>{t('dc.rb.loadFail', { m: err })}</AlertDescription></Alert>
        )}
        {!pv && !err && <p className="text-muted-foreground text-sm">{t('dc.loading')}</p>}
        {sum?.blocked && (
          <Alert variant="destructive"><AlertDescription>{t('dc.rb.blocked', { m: sum.blocked })}</AlertDescription></Alert>
        )}
        {sum?.inFlight && (
          <Alert variant="warning">
            <AlertDescription>
              {t('dc.rb.inFlight', { id: sum.inFlight })}
            </AlertDescription>
          </Alert>
        )}
        {pv && pv.items.length > 0 && (
          <div className="space-y-2">
            <p className="text-xs text-muted-foreground">{t('dc.rb.summary', { r: sum?.restore ?? 0, s: sum?.skip ?? 0 })}</p>
            {pv.items.map((it) => {
              const cfg = configMove(it.config);
              return (
                <div key={`${it.host_id}-${it.component_key}`} className="rounded-xl border px-3 py-2 text-sm">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{it.host_name}</span>
                    <span className="text-muted-foreground">/</span>
                    <span className="font-medium">{it.component_key}</span>
                    <Badge variant="outline" className={toneClass(it.action === 'restore' ? 'ok' : 'unknown')}>
                      {it.action === 'restore' ? t('dc.rb.restore') : t('dc.rb.skip')}
                    </Badge>
                  </div>
                  <div className="mt-1 grid gap-1 text-xs">
                    <span>{t('dc.rb.version', { v: versionMove(it) })}</span>
                    <span className="flex flex-wrap items-center gap-1">
                      {t('dc.rb.cfgPrefix')}<Badge variant="outline" className={toneClass(cfg.tone)}>{cfg.text}</Badge>
                      {it.config?.file_path && <code className="break-all text-muted-foreground">{it.config.file_path}</code>}
                    </span>
                    {it.action === 'skip' && it.reason && <span className="text-[var(--state-warn-text)]">{t('dc.rb.reason', { m: it.reason })}</span>}
                  </div>
                </div>
              );
            })}
          </div>
        )}
        {msg && (
          <Alert variant={msg.ok ? 'success' : 'destructive'}><AlertDescription>{msg.text}</AlertDescription></Alert>
        )}
        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="destructive" disabled={!sum?.canConfirm || busy} onClick={() => void confirm()}>
            {busy ? t('dc.submitting') : t('dc.rb.confirm')}
          </Button>
        </div>
      </div>
    </>
  );
}

// 件3 平台总览页：数据只来自 GET /api/overview（真库聚合：主机/Agent/组件实例/设备/配置漂移/最近部署/最近异常）。
// 纪律：块不可读显示「未知」灰并平铺原因（禁补 0）；健康无合成记录记未知不涂绿；演示数据单列打标不混入计数；
// 说明收进 ⓘ（InfoTip），报错与不可读原因照常平铺。
import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { Bell, Boxes, Layers, RefreshCw, Router, Server, SlidersHorizontal, Unplug } from 'lucide-react';
import { ApiRequestError, fmtTime } from '../api/client';
import { InfoTip } from '../components/InfoTip';
import { StatCard } from '../components/StatBlock';
import { useI18n } from '../i18n';
import { getOverview, type OverviewData } from '../lib/overviewApi';
import {
  agentSegments,
  anomalyLinks,
  blockValue,
  demoSummary,
  driftLabels,
  driftTone,
  healthSegments,
  mapSegments,
  orderTypeLabel,
  orderLink,
  orderStatusMeta,
  probeLabels,
  probeTone,
  severityTone,
  toneBadgeClass,
  toneVar,
  unavailableReasons,
  type OvSegment,
} from '../lib/overview';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { cn } from '@/lib/utils';

const RECENT_LIMIT = 10;

function Num({ n }: { n: number | null }) {
  const { t } = useI18n();
  if (n == null) return <span className="text-[var(--state-unknown-text)]">{t('ov.unknown')}</span>;
  return <>{n}</>;
}

function SegBar({ segments, onPick }: { segments: OvSegment[] | null; onPick?: (s: OvSegment) => string | null }) {
  const { t } = useI18n();
  if (!segments) return <div className="text-xs text-[var(--state-unknown-text)]">{t('ov.unknown')}</div>;
  const total = segments.reduce((a, s) => a + s.count, 0);
  // 四色口径不平铺（减负定版）：分布条只留色段本身，状态名与计数挂在色段悬浮上。
  return (
    <div className="space-y-2">
      <div className="flex h-2.5 w-full overflow-hidden rounded-full bg-[var(--state-unknown-bg)]">
        {total > 0 &&
          segments
            .filter((s) => s.count > 0)
            .map((s) => {
              const to = onPick ? onPick(s) : null;
              const seg = (
                <div
                  className="h-full w-full"
                  style={{ background: toneVar(s.tone) }}
                />
              );
              return (
                <Tooltip key={s.key}>
                  <TooltipTrigger asChild>
                    {to ? (
                      <Link to={to} className="block h-full" style={{ width: `${(s.count / total) * 100}%` }}>
                        {seg}
                      </Link>
                    ) : (
                      <div className="h-full" style={{ width: `${(s.count / total) * 100}%` }}>
                        {seg}
                      </div>
                    )}
                  </TooltipTrigger>
                  <TooltipContent>
                    <span className="flex items-center gap-1.5 text-xs">
                      <span className="size-2 rounded-full" style={{ background: toneVar(s.tone) }} />
                      {s.label}
                      <span className="font-medium tabular-nums">{s.count}</span>
                    </span>
                  </TooltipContent>
                </Tooltip>
              );
            })}
      </div>
      {total > 0 && (
        <div className="flex flex-wrap gap-x-3 gap-y-0.5 text-[11px] text-muted-foreground">
          {segments.filter((x) => x.count > 0).map((x) => (
            <span key={x.key} className="inline-flex items-center gap-1">
              <span className="size-2 rounded-full" style={{ background: toneVar(x.tone) }} />
              {x.label} {x.count}/{total}
            </span>
          ))}
        </div>
      )}
      {total === 0 && <div className="text-xs text-[var(--state-unknown-text)]">{t('ov.noObjects')}</div>}
    </div>
  );
}

function DistCard({ title, tip, children, foot }: { title: string; tip?: ReactNode; children: ReactNode; foot?: ReactNode }) {
  return (
    <Card className="gap-3 rounded-[20px] border border-border bg-card px-4 py-4 shadow-[var(--shadow-soft)]">
      <div className="flex items-center gap-1 text-[13px] font-semibold text-foreground">
        {title}
        {tip && <InfoTip>{tip}</InfoTip>}
      </div>
      {children}
      {foot && <div className="text-[11px] text-[var(--subtle-foreground)]">{foot}</div>}
    </Card>
  );
}

function DemoTag() {
  const { t } = useI18n();
  return (
    <Badge variant="outline" className="border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] px-1.5 py-0 text-[10px] text-[var(--state-unknown-text)]">
      {t('ov.demoTag')}
    </Badge>
  );
}

export default function OverviewPage() {
  const navigate = useNavigate();
  const { t, lang } = useI18n();
  const [ov, setOv] = useState<OverviewData | null>(null);
  const [dataTime, setDataTime] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback(() => {
    setLoading(true);
    getOverview(RECENT_LIMIT)
      .then((r) => {
        setOv(r.data);
        setDataTime(r.data_time);
        setError(null);
      })
      .catch((e) => setError(e instanceof ApiRequestError ? t('ov.loadFailed', { err: e.message }) : t('ov.loadFailed', { err: String(e) })))
      .finally(() => setLoading(false));
  }, [t]);

  useEffect(() => load(), [load]);

  const reasons = useMemo(() => unavailableReasons(ov), [ov]);
  const demos = useMemo(() => demoSummary(ov), [ov]);

  const hosts = ov ? blockValue(ov.hosts, (d) => d) : null;
  const agents = ov ? blockValue(ov.agents, (d) => d) : null;
  const comps = ov ? blockValue(ov.components, (d) => d) : null;
  const devs = ov ? blockValue(ov.devices, (d) => d) : null;
  const cfg = ov ? blockValue(ov.config_drift, (d) => d) : null;
  const orders = ov ? blockValue(ov.recent_orders, (d) => d.items) : null;
  const anomalies = ov ? blockValue(ov.recent_anomalies, (d) => d.items) : null;
  const errorCount = anomalies ? anomalies.filter((a) => a.severity === 'error').length : null;
  const dedupAnomalies = anomalies
    ? Object.values(anomalies.reduce<Record<string, { a: (typeof anomalies)[number]; n: number }>>((acc, a) => {
        const k = `${a.title}|${a.origin ?? ''}`;
        if (acc[k]) acc[k].n += 1; else acc[k] = { a, n: 1 };
        return acc;
      }, {}))
    : null;
  const hostSep = lang === 'en' ? ', ' : '、';

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs text-muted-foreground">
          {t('ov.dataTime')} <span className="font-mono tabular-nums">{fmtTime(dataTime)}</span>
        </span>
        <InfoTip>{t('ov.tip.blocks')}</InfoTip>
        {demos.length > 0 && (
          <span className="inline-flex items-center gap-1 text-xs text-[var(--state-unknown-text)]">
            <DemoTag />
            {demos.map((d) => `${d.label} ${d.count}`).join(' · ')}
            <InfoTip>{t('ov.tip.demo')}</InfoTip>
          </span>
        )}
        <div className="flex-1" />
        <Button variant="outline" size="sm" onClick={load} disabled={loading}>
          <RefreshCw className={cn('size-3.5', loading && 'animate-spin')} />
          {t('ov.refresh')}
        </Button>
      </div>

      {error && (
        <Alert variant="destructive">
          <AlertTitle>{t('ov.overviewUnavailable')}</AlertTitle>
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {reasons.length > 0 && (
        <Alert>
          <AlertTitle>{t('ov.partialUnreadable')}</AlertTitle>
          <AlertDescription>
            <ul className="list-disc space-y-0.5 pl-4 text-xs">
              {reasons.map((r) => (
                <li key={`${r.block}-${r.reason}`}>
                  {t('ov.reasonLine', { block: r.block, reason: r.reason })}
                </li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      )}

      {!ov && loading && !error && <div className="py-12 text-center text-sm text-muted-foreground">{t('ov.loading')}</div>}

      {ov && (
        <>
          <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
            <StatCard icon={Server} label={t('ov.stat.hosts')} value={<Num n={hosts?.total ?? null} />} onClick={() => navigate('/hosts')} />
            <StatCard icon={Boxes} label={t('ov.stat.componentsRegistered')} value={<Num n={comps?.registered ?? null} />} onClick={() => navigate('/components')} />
            <StatCard icon={Layers} label={t('ov.stat.deployedInstances')} value={<Num n={comps?.instances ?? null} />} onClick={() => navigate('/config-management')} />
            <StatCard icon={Router} label={t('ov.stat.devices')} value={<Num n={devs?.total ?? null} />} onClick={() => navigate('/devices')} />
            <StatCard
              icon={SlidersHorizontal}
              label={t('ov.stat.configDrift')}
              value={<Num n={cfg ? (cfg.drift.drifted ?? 0) : null} />}
              sub={cfg ? t('ov.managedFiles', { n: cfg.total }) : undefined}
              dot={cfg && (cfg.drift.drifted ?? 0) > 0 ? 'var(--state-down)' : undefined}
              onClick={() => navigate('/config-management')}
            />
            <StatCard
              icon={Unplug}
              label={t('ov.stat.agentsOffline')}
              value={<Num n={agents?.offline ?? null} />}
              sub={agents ? `在线 ${agents.online} / 共 ${agents.total}` : undefined}
              dot={agents && agents.offline > 0 ? 'var(--state-down)' : undefined}
              onClick={() => navigate('/hosts?agent_status=offline')}
            />
            <StatCard
              icon={Bell}
              label={t('ov.recentErrors', { n: RECENT_LIMIT })}
              value={<Num n={errorCount} />}
              dot={errorCount != null && errorCount > 0 ? 'var(--state-down)' : undefined}
              onClick={() => navigate('/events?severity=error')}
            />
          </div>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-4">
            <DistCard
              title={t('ov.card.hostHealth')}
              tip={t('ov.card.hostHealthTip')}
              foot={hosts?.health?.computed_at ? t('ov.synthesizedAt', { t: fmtTime(hosts.health.computed_at) }) : undefined}
            >
              <SegBar segments={healthSegments(hosts?.health)} />
            </DistCard>
            <DistCard
              title={t('ov.card.instanceHealth')}
              tip={t('ov.card.instanceHealthTip')}
              foot={comps?.health?.computed_at ? t('ov.synthesizedAt', { t: fmtTime(comps.health.computed_at) }) : undefined}
            >
              <SegBar segments={healthSegments(comps?.health)} />
            </DistCard>
            <DistCard
              title={t('ov.card.deviceHealth')}
              tip={t('ov.card.deviceHealthTip')}
              foot={devs?.health?.computed_at ? t('ov.synthesizedAt', { t: fmtTime(devs.health.computed_at) }) : undefined}
            >
              <SegBar segments={healthSegments(devs?.health)} />
            </DistCard>
            <DistCard title={t('ov.card.agentDist')} tip={t('ov.card.agentDistTip')}>
              <SegBar
                segments={agentSegments(agents)}
                onPick={(s) => {
                  const f = (s as OvSegment & { filter?: string | null }).filter;
                  return f ? `/hosts?agent_status=${f}` : null;
                }}
              />
            </DistCard>
          </div>

          <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
            <DistCard title={t('ov.card.probe')} tip={t('ov.card.probeTip')}>
              <SegBar segments={mapSegments(devs?.probe, probeLabels(), probeTone)} onPick={() => '/devices'} />
            </DistCard>
            <DistCard title={t('ov.card.drift')} tip={t('ov.card.driftTip')}>
              <SegBar segments={mapSegments(cfg?.drift, driftLabels(), driftTone)} onPick={() => '/config-management'} />
            </DistCard>
          </div>

          <div className="grid grid-cols-1 gap-4 xl:grid-cols-2">
            <Card className="gap-2 rounded-[20px] border border-border bg-card px-4 py-4 shadow-[var(--shadow-soft)]">
              <div className="flex items-center gap-1 text-[13px] font-semibold text-foreground">
                {t('ov.card.recentDeploys')}
                <InfoTip>{t('ov.tip.recentDeploys', { n: RECENT_LIMIT })}</InfoTip>
                <div className="flex-1" />
                <Link to="/deploy-center" className="text-xs font-normal text-[var(--accent-text)] hover:underline">
                  {t('ov.link.deployCenter')}
                </Link>
              </div>
              {orders == null ? (
                <div className="py-6 text-center text-xs text-[var(--state-unknown-text)]">{t('ov.unknown')}</div>
              ) : orders.length === 0 ? (
                <div className="py-6 text-center text-xs text-muted-foreground">{t('ov.empty.orders')}</div>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>{t('ov.col.orderNo')}</TableHead>
                      <TableHead>{t('ov.col.type')}</TableHead>
                      <TableHead>{t('ov.col.status')}</TableHead>
                      <TableHead>{t('ov.col.hosts')}</TableHead>
                      <TableHead>{t('ov.col.createdAt')}</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {orders.map((o) => {
                      const st = orderStatusMeta(o.status);
                      return (
                        <TableRow key={o.id}>
                          <TableCell>
                            <Link to={orderLink(o)} className="font-mono text-xs text-[var(--accent-text)] hover:underline">
                              #{o.id}
                            </Link>
                            {o.demo && <span className="ml-1"><DemoTag /></span>}
                          </TableCell>
                          <TableCell className="text-xs">{orderTypeLabel(o.order_type)}</TableCell>
                          <TableCell>
                            <Badge variant="outline" className={cn('px-1.5 py-0 text-[11px]', toneBadgeClass(st.tone))}>
                              {st.label}
                            </Badge>
                          </TableCell>
                          <TableCell className="max-w-48 truncate text-xs" title={o.host_names.filter(Boolean).join(hostSep)}>
                            {o.host_ids.length === 0
                              ? '—'
                              : o.host_ids.map((id, i) => o.host_names[i] || `#${id}`).join(hostSep)}
                          </TableCell>
                          <TableCell className="font-mono text-xs tabular-nums">{fmtTime(o.created_at)}</TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              )}
            </Card>

            <Card className="gap-2 rounded-[20px] border border-border bg-card px-4 py-4 shadow-[var(--shadow-soft)]">
              <div className="flex items-center gap-1 text-[13px] font-semibold text-foreground">
                {t('ov.card.recentAnomalies')}
                <InfoTip>{t('ov.tip.recentAnomalies', { n: RECENT_LIMIT })}</InfoTip>
                <div className="flex-1" />
                <Link to="/events" className="text-xs font-normal text-[var(--accent-text)] hover:underline">
                  {t('ov.link.eventCenter')}
                </Link>
                <Link to="/tasks?status=failed" className="ml-2 text-xs font-normal text-[var(--accent-text)] hover:underline">
                  {t('ov.link.failedTasks')}
                </Link>
              </div>
              {anomalies == null ? (
                <div className="py-6 text-center text-xs text-[var(--state-unknown-text)]">{t('ov.unknown')}</div>
              ) : anomalies.length === 0 ? (
                <div className="py-6 text-center text-xs text-muted-foreground">{t('ov.empty.anomalies')}</div>
              ) : (
                <ul className="divide-y divide-border">
                  {dedupAnomalies!.map(({ a, n }) => {
                    const links = anomalyLinks(a);
                    const tone = severityTone(a.severity);
                    return (
                      <li key={`${a.source}-${a.id}`} className="flex items-start gap-2 py-2">
                        <Badge variant="outline" className={cn('mt-0.5 shrink-0 px-1.5 py-0 text-[11px]', toneBadgeClass(tone))}>
                          {a.severity === 'error' ? t('ov.sev.error') : a.severity === 'warn' ? t('ov.sev.warn') : a.severity}
                        </Badge>
                        <div className="min-w-0 flex-1">
                          <Link to={links.primary} className="block truncate text-[13px] text-foreground hover:text-[var(--accent-text)] hover:underline" title={a.title}>
                            {a.title}{n > 1 ? ` ×${n}` : ''}
                          </Link>
                          <div className="flex flex-wrap items-center gap-x-2 text-[11px] text-muted-foreground">
                            <span>{a.source === 'task' ? t('ov.src.task') : t('ov.src.event')}{a.origin ? ` · ${a.origin}` : ''}</span>
                            <span className="font-mono tabular-nums">{fmtTime(a.at)}</span>
                            {links.secondary && (
                              <Link to={links.secondary.to} className="text-[var(--accent-text)] hover:underline">
                                {links.secondary.label}
                              </Link>
                            )}
                          </div>
                          {a.detail && (
                            <div className="truncate text-[11px] text-[var(--subtle-foreground)]" title={a.detail}>
                              {a.detail}
                            </div>
                          )}
                        </div>
                      </li>
                    );
                  })}
                </ul>
              )}
            </Card>
          </div>
        </>
      )}
    </div>
  );
}

import { useEffect, useMemo, useState } from 'react';
import { DragScrollDiv } from '@/components/DragScroll';
import {
  CheckCircle2,
  CircleDashed,
  FileCode2,
  GitFork,
  HelpCircle,
  Loader2,
  MinusCircle,
  Network,
  XCircle,
} from 'lucide-react';
import {
  ApiRequestError,
  fmtTime,
  getComponent,
  listEndpoints,
  type ComponentEffectMatrixOut,
  type ComponentHealthResultOut,
  type ComponentOut,
  type EndpointResolvedRow,
} from '../api/client';
import { designExtensionNote, isDesignExtensionEntry, type ComponentTableRow } from '../lib/componentsFilter';
import {
  buildComposeReferenceItems,
  buildConfigFileItems,
  buildPortExposureSummary,
  endpointSourceLabel,
} from '../lib/componentDetail';
import { normalizeComponentHealthView } from '../lib/componentHealth';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from '@/components/ui/sheet';
import { useI18n } from '@/i18n';

// 双语（ 件一·7）：TIER_LABEL 由模块级常量改为组件内 tierLabel 函数（渲染期按语言取词）。

interface ComponentDetailDrawerProps {
  row: ComponentTableRow | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  healthResult?: ComponentHealthResultOut;
  verifying?: boolean;
  onOpenVersions?: (key: string) => void;
  /** 健康核实触发（2026-12-09：核实入口随健康状态一起收进抽屉，主列表不再挂） */
  onVerifyHealth?: () => void;
}

export function ComponentDetailDrawer({
  row,
  open,
  onOpenChange,
  healthResult,
  verifying = false,
  onOpenVersions,
  onVerifyHealth,
}: ComponentDetailDrawerProps) {
  const { t } = useI18n();
  // 层级名（渲染期取词；未登记的层级原样显示）
  const tierLabel = (k: string) =>
    ({ core: t('comp.tier.core'), standard: t('comp.tier.standard'), optional: t('comp.tier.optional'), extension: t('comp.tier.extension') }[k] ?? k);
  const [detailComp, setDetailComp] = useState<ComponentOut | null>(null);
  const [effectMatrix, setEffectMatrix] = useState<ComponentEffectMatrixOut[]>([]);
  const [optionalNote, setOptionalNote] = useState('');
  const [endpoints, setEndpoints] = useState<EndpointResolvedRow[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [endpointsError, setEndpointsError] = useState<string | null>(null);

  const isDesign = row ? isDesignExtensionEntry(row) : false;

  useEffect(() => {
    if (!open || !row) {
      return;
    }
    if (isDesignExtensionEntry(row)) {
      setDetailComp(null);
      setEffectMatrix([]);
      setOptionalNote(row.note);
      setEndpoints([]);
      setError(null);
      setEndpointsError(null);
      setLoading(false);
      return;
    }

    let cancelled = false;
    setLoading(true);
    setError(null);
    setEndpointsError(null);
    setDetailComp(row);

    Promise.allSettled([getComponent(row.key), listEndpoints()]).then(([compRes, epRes]) => {
      if (cancelled) return;
      if (compRes.status === 'fulfilled') {
        setDetailComp(compRes.value.data.component);
        setEffectMatrix(compRes.value.data.effect_matrix ?? []);
        setOptionalNote(compRes.value.data.optional_note ?? '');
      } else {
        const msg =
          compRes.reason instanceof ApiRequestError
            ? compRes.reason.message
            : String(compRes.reason);
        setError(msg);
      }

      if (epRes.status === 'fulfilled') {
        setEndpoints(epRes.value.data ?? []);
      } else {
        const msg =
          epRes.reason instanceof ApiRequestError
            ? epRes.reason.message
            : String(epRes.reason);
        setEndpointsError(msg);
        setEndpoints([]);
      }
      setLoading(false);
    });

    return () => {
      cancelled = true;
    };
  }, [open, row]);

  const activeComp: ComponentOut | null = !isDesign ? detailComp ?? (row as ComponentOut | null) : null;

  const configFiles = useMemo(() => buildConfigFileItems(activeComp), [activeComp]);
  const composeRefs = useMemo(() => buildComposeReferenceItems(activeComp), [activeComp]);
  const portSummary = useMemo(
    () => buildPortExposureSummary(row, activeComp, endpoints),
    [row, activeComp, endpoints],
  );
  const healthView = useMemo(
    () => (row ? normalizeComponentHealthView(row, healthResult, verifying) : null),
    [row, healthResult, verifying],
  );

  const title = activeComp?.display_name || activeComp?.name || row?.display_name || row?.key || t('cdd.title');

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent
        side="right"
        className="sm:max-w-3xl"
        data-testid="component-detail-drawer"
      >
        <SheetHeader>
          <div className="flex flex-wrap items-center gap-2">
            <SheetTitle>{title}</SheetTitle>
            {row && <code className="text-xs">{row.key}</code>}
            {activeComp?.origin === 'platform_extension' && (
              <Badge
                variant="outline"
                className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]"
              >
                {t('cdd.badge.platformExt')}
              </Badge>
            )}
            {isDesign && (
              <Badge
                variant="outline"
                className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]"
              >
                {t('cdd.badge.designExt')}
              </Badge>
            )}
          </div>
          <SheetDescription
            className="line-clamp-1"
            title={
              row && isDesignExtensionEntry(row)
                ? designExtensionNote(row.note)
                : activeComp?.role || activeComp?.description || undefined
            }
          >
            {row && isDesignExtensionEntry(row)
              ? designExtensionNote(row.note)
              : activeComp?.role || activeComp?.description || t('cdd.desc')}
          </SheetDescription>
        </SheetHeader>

        <div className="flex-1 space-y-4 overflow-y-auto px-6 py-4">
          {error && (
            <Alert variant="destructive">
              <AlertDescription>{t('cdd.err.load', { err: error })}</AlertDescription>
            </Alert>
          )}

          {isDesign ? (
            <Alert>
              <AlertDescription>
                {t('cdd.designNote')}
              </AlertDescription>
            </Alert>
          ) : (
            <>
              {/* 基础元信息与当前探活状态 */}
              <section aria-labelledby="drawer-overview-heading" className="space-y-2.5">
                <h3 id="drawer-overview-heading" className="text-muted-foreground text-xs font-medium tracking-wide">
                  {t('cdd.overview')}
                </h3>
                {loading && !activeComp ? (
                  <div className="grid grid-cols-2 gap-3 rounded-xl border border-border bg-[var(--surface-input)] p-3">
                    <Skeleton className="h-4 w-32" />
                    <Skeleton className="h-4 w-28" />
                    <Skeleton className="h-4 w-40" />
                    <Skeleton className="h-4 w-24" />
                  </div>
                ) : (
                  <dl className="grid grid-cols-2 gap-x-4 gap-y-2.5 rounded-xl border border-border bg-[var(--surface-input)] p-3 text-xs sm:grid-cols-3">
                    <div>
                      <dt className="text-muted-foreground">{t('cdd.kv.tierCategory')}</dt>
                      <dd className="text-foreground mt-0.5 font-medium">
                        {tierLabel(activeComp?.tier ?? '') || '—'} · {activeComp?.category || '—'}
                        {activeComp?.optional === 1 && (
                          <span className="ml-1 text-[var(--state-warn-text)]">{t('comp.optionalSuffix')}</span>
                        )}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-muted-foreground">{t('cdd.kv.effectMode')}</dt>
                      <dd className="text-foreground mt-0.5 font-mono">{activeComp?.effect_mode || '—'}</dd>
                    </div>
                    {activeComp?.deploy_blocked && (
                      <div>
                        <dt className="text-muted-foreground">{t('comp.col.deployable')}</dt>
                        <dd className="mt-0.5 font-medium text-[var(--state-down-text)]">{t('comp.deployable.blocked')}</dd>
                        {activeComp.deploy_block_reason && <dd className="mt-0.5 text-muted-foreground">{activeComp.deploy_block_reason}</dd>}
                      </div>
                    )}
                    <div>
                      <dt className="text-muted-foreground">{t('cdd.kv.health')}</dt>
                      <dd className="mt-0.5 flex items-center gap-1.5">
                        {healthView?.state === 'healthy' ? (
                          <CheckCircle2 className="size-3.5 shrink-0 text-[var(--state-ok-text)]" aria-hidden="true" />
                        ) : healthView?.state === 'unhealthy' ? (
                          <XCircle className="size-3.5 shrink-0 text-[var(--state-down-text)]" aria-hidden="true" />
                        ) : healthView?.state === 'checking' ? (
                          <Loader2 className="size-3.5 shrink-0 animate-spin text-[var(--accent-text)]" aria-hidden="true" />
                        ) : healthView?.state === 'unsupported' ? (
                          <MinusCircle className="size-3.5 shrink-0 text-[var(--state-unknown-text)]" aria-hidden="true" />
                        ) : healthView?.verified ? (
                          <HelpCircle className="size-3.5 shrink-0 text-[var(--state-unknown-text)]" aria-hidden="true" />
                        ) : (
                          <CircleDashed className="size-3.5 shrink-0 text-[var(--state-unknown-text)]" aria-hidden="true" />
                        )}
                        <span
                          className={
                            healthView?.state === 'healthy'
                              ? 'font-medium text-[var(--state-ok-text)]'
                              : healthView?.state === 'unhealthy'
                                ? 'font-medium text-[var(--state-down-text)]'
                                : healthView?.state === 'checking'
                                  ? 'font-medium text-[var(--accent-text)]'
                                  : 'font-medium text-[var(--state-unknown-text)]'
                          }
                        >
                          {healthView?.label ?? t('cdd.kv.healthUnverified')}
                        </span>
                        {healthView?.detail && (
                          <span className="text-muted-foreground font-mono tabular-nums">({healthView.detail})</span>
                        )}
                        {onVerifyHealth && (
                          <Button variant="ghost" size="sm" className="h-6 px-1.5 text-[11px]" disabled={verifying} onClick={onVerifyHealth}>
                            {t('comp.verify.run')}
                          </Button>
                        )}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-muted-foreground">{t('cdd.kv.digest')}</dt>
                      <dd className="text-foreground mt-0.5">
                        {!activeComp?.image_ref ? '—' : activeComp.digest_pending === 1 ? t('comp.digest.pending') : t('comp.digest.locked')}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-muted-foreground">{t('cdd.kv.versions')}</dt>
                      <dd className="text-foreground mt-0.5 font-mono">
                        {(row as ComponentOut | null)?.default_version || '—'} / {(row as ComponentOut | null)?.latest_version || '—'}
                      </dd>
                    </div>
                    <div className="col-span-2 sm:col-span-2">
                      <dt className="text-muted-foreground">{t('cdd.kv.imageRef')}</dt>
                      <dd className="text-foreground mt-0.5 font-mono break-all">
                        {activeComp?.image_ref
                          ? `${activeComp.image_ref}:${activeComp.image_source_tag || 'latest'}`
                          : t('cdd.kv.noImage')}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-muted-foreground">{t('cdd.kv.depends')}</dt>
                      <dd className="text-foreground mt-0.5 font-mono">
                        {activeComp?.depends_on?.length ? activeComp.depends_on.join(', ') : '—'}
                      </dd>
                    </div>
                    {healthResult?.checked_at && (
                      <div className="col-span-2 sm:col-span-3">
                        <dt className="text-muted-foreground">{t('cdd.kv.lastProbe')}</dt>
                        <dd className="text-muted-foreground mt-0.5 font-mono tabular-nums">
                          {healthResult.target_url || healthView?.probePath || '—'} · {healthResult.message} ·{' '}
                          {fmtTime(healthResult.checked_at)}
                        </dd>
                      </div>
                    )}
                    {optionalNote && activeComp?.optional === 1 && (
                      <div className="col-span-2 text-[var(--state-warn-text)] sm:col-span-3">
                        {optionalNote}
                      </div>
                    )}
                  </dl>
                )}
              </section>

              {/* 1. 配置文件列表 */}
              <section aria-labelledby="drawer-configs-heading" className="space-y-2.5">
                <div className="flex items-center justify-between gap-2">
                  <h3 id="drawer-configs-heading" className="text-foreground flex items-center gap-1.5 text-sm font-medium">
                    <FileCode2 className="text-muted-foreground size-4" aria-hidden="true" />
                    {t('cdd.configs.title')}
                    <span className="text-muted-foreground font-mono text-xs tabular-nums">· {configFiles.length}</span>
                  </h3>
                  {activeComp?.scan_evidence?.config_dir && (
                    <span className="text-muted-foreground font-mono text-xs">
                      {t('cdd.configs.dir', { dir: activeComp.scan_evidence.config_dir })}
                    </span>
                  )}
                </div>

                {loading && !activeComp ? (
                  <Skeleton className="h-20 w-full" />
                ) : configFiles.length === 0 ? (
                  <div className="text-muted-foreground rounded-xl border border-dashed border-border bg-[var(--surface-input)] px-3 py-3 text-center text-xs">
                    {t('cdd.configs.empty')}
                  </div>
                ) : (
                  <DragScrollDiv className="overflow-x-auto rounded-xl border border-border">
                    <table className="w-full text-left text-xs">
                      <thead className="bg-muted/60 text-muted-foreground border-b border-border">
                        <tr>
                          <th className="px-3 py-1.5 font-medium">{t('cdd.configs.col.name')}</th>
                          <th className="px-3 py-1.5 font-medium">{t('cdd.configs.col.format')}</th>
                          <th className="px-3 py-1.5 font-medium">{t('cdd.configs.col.repoPath')}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border/80">
                        {configFiles.map((cf) => (
                          <tr key={cf.name} className="hover:bg-[var(--surface-active)]/40">
                            <td className="px-3 py-1.5 font-mono text-foreground whitespace-nowrap">{cf.name}</td>
                            <td className="px-3 py-1.5 font-mono text-muted-foreground whitespace-nowrap">{cf.format}</td>
                            <td className="px-3 py-1.5 font-mono text-muted-foreground whitespace-nowrap">{cf.relativePath}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </DragScrollDiv>
                )}

                {effectMatrix.length > 0 && (
                  <div className="space-y-1">
                    <div className="text-muted-foreground text-[11px]">{t('cdd.effect.title')}</div>
                    <div className="space-y-1">
                      {effectMatrix.map((em, idx) => (
                        <div
                          key={`${em.config_kind}-${idx}`}
                          className="flex flex-wrap items-center justify-between gap-2 rounded border border-border/80 bg-[var(--surface-input)] px-2.5 py-1.5 text-xs"
                        >
                          <span className="text-foreground font-medium">{em.config_kind}</span>
                          <span className="text-muted-foreground font-mono">
                            {em.effect_mode}
                            {em.effect_signal ? ` (${em.effect_signal})` : ''} ·{' '}
                            {em.verified ? t('cdd.effect.verified') : t('cdd.effect.pending')}
                          </span>
                        </div>
                      ))}
                    </div>
                  </div>
                )}
              </section>

              {/* 2. 关联的 Docker Compose 引用记录 */}
              <section aria-labelledby="drawer-compose-heading" className="space-y-2.5">
                <div className="flex items-center justify-between gap-2">
                  <h3 id="drawer-compose-heading" className="text-foreground flex items-center gap-1.5 text-sm font-medium">
                    <GitFork className="text-muted-foreground size-4" aria-hidden="true" />
                    {t('cdd.compose.title')}
                    <span className="text-muted-foreground font-mono text-xs tabular-nums">· {composeRefs.length}</span>
                  </h3>
                  {activeComp?.docker_channel_covered != null && (
                    <span className="text-muted-foreground text-xs">
                      {activeComp.docker_channel_covered ? t('cdd.compose.channelCovered') : t('cdd.compose.channelNot')}
                    </span>
                  )}
                </div>

                {loading && !activeComp ? (
                  <Skeleton className="h-20 w-full" />
                ) : composeRefs.length === 0 ? (
                  <div className="text-muted-foreground rounded-xl border border-dashed border-border bg-[var(--surface-input)] px-3 py-3 text-center text-xs">
                    {activeComp?.origin === 'platform_extension' ? t('cdd.compose.emptyExt') : t('cdd.compose.empty')}
                  </div>
                ) : (
                  <DragScrollDiv className="overflow-x-auto rounded-xl border border-border">
                    <table className="w-full text-left text-xs">
                      <thead className="bg-muted/60 text-muted-foreground border-b border-border">
                        <tr>
                          <th className="px-3 py-1.5 font-medium">{t('cdd.compose.col.kind')}</th>
                          <th className="px-3 py-1.5 font-medium">{t('cdd.compose.col.file')}</th>
                          <th className="px-3 py-1.5 font-medium">{t('cdd.compose.col.service')}</th>
                        </tr>
                      </thead>
                      <tbody className="divide-y divide-border/80">
                        {composeRefs.map((ref) => (
                          <tr key={`${ref.kind}-${ref.raw}`} className="hover:bg-[var(--surface-active)]/40">
                            <td className="px-3 py-1.5 whitespace-nowrap">
                              <span
                                className={
                                  ref.kind === 'primary'
                                    ? 'font-medium text-[var(--accent-text)]'
                                    : 'text-muted-foreground'
                                }
                              >
                                {ref.kind === 'primary' ? t('cdd.compose.primary') : t('cdd.compose.companion')}
                              </span>
                            </td>
                            <td className="px-3 py-1.5 font-mono text-foreground whitespace-nowrap">{ref.file}</td>
                            <td className="px-3 py-1.5 font-mono text-muted-foreground whitespace-nowrap">{ref.service || '—'}</td>
                          </tr>
                        ))}
                      </tbody>
                    </table>
                  </DragScrollDiv>
                )}
              </section>

              {/* 3. 当前端口暴露情况 */}
              <section aria-labelledby="drawer-ports-heading" className="space-y-2.5">
                <h3 id="drawer-ports-heading" className="text-foreground flex items-center gap-1.5 text-sm font-medium">
                  <Network className="text-muted-foreground size-4" aria-hidden="true" />
                  {t('cdd.ports.title')}
                </h3>

                <div className="space-y-3">
                  <div>
                    <div className="text-muted-foreground mb-1.5 text-[11px]">
                      {t('cdd.ports.declared', { n: portSummary.declaredPorts.length })}
                    </div>
                    {portSummary.declaredPorts.length === 0 ? (
                      <div className="text-muted-foreground rounded-xl border border-dashed border-border bg-[var(--surface-input)] px-3 py-3 text-center text-xs">
                        {t('cdd.ports.declaredEmpty')}
                      </div>
                    ) : (
                      <DragScrollDiv className="overflow-x-auto rounded-xl border border-border">
                        <table className="w-full text-left text-xs">
                          <thead className="bg-muted/60 text-muted-foreground border-b border-border">
                            <tr>
                              <th className="px-3 py-1.5 font-medium">{t('cdd.ports.col.portProto')}</th>
                              <th className="px-3 py-1.5 font-medium">{t('cdd.ports.col.exposure')}</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-border/80">
                            {portSummary.declaredPorts.map((p, idx) => (
                              <tr key={`${p.port}-${p.protocol}-${idx}`} className="hover:bg-[var(--surface-active)]/40">
                                <td className="px-3 py-1.5 font-mono font-medium text-foreground whitespace-nowrap tabular-nums">
                                  {p.port}/{p.protocol}
                                </td>
                                <td className="px-3 py-1.5 text-muted-foreground">
                                  {p.exposure || '—'}
                                  {p.note ? ` · ${p.note}` : ''}
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </DragScrollDiv>
                    )}
                  </div>

                  <div>
                    <div className="text-muted-foreground mb-1.5 text-[11px]">
                      {t('cdd.ports.active', { n: portSummary.activeEndpoints.length })}
                    </div>
                    {endpointsError ? (
                      <Alert variant="destructive">
                        <AlertDescription>{t('cdd.ports.errEndpoints', { err: endpointsError })}</AlertDescription>
                      </Alert>
                    ) : loading && portSummary.activeEndpoints.length === 0 ? (
                      <Skeleton className="h-14 w-full" />
                    ) : portSummary.activeEndpoints.length === 0 ? (
                      <div className="text-muted-foreground rounded-xl border border-dashed border-border bg-[var(--surface-input)] px-3 py-3 text-center text-xs">
                        {t('cdd.ports.activeEmpty')}
                      </div>
                    ) : (
                      <DragScrollDiv className="overflow-x-auto rounded-xl border border-border">
                        <table className="w-full text-left text-xs">
                          <thead className="bg-muted/60 text-muted-foreground border-b border-border">
                            <tr>
                              <th className="px-3 py-1.5 font-medium">{t('cdd.ports.col.hostInstance')}</th>
                              <th className="px-3 py-1.5 font-medium">{t('cdd.ports.col.endpoint')}</th>
                              <th className="px-3 py-1.5 font-medium">{t('cdd.ports.col.source')}</th>
                            </tr>
                          </thead>
                          <tbody className="divide-y divide-border/80">
                            {portSummary.activeEndpoints.map((ep) => (
                              <tr key={ep.instance_id} className="hover:bg-[var(--surface-active)]/40">
                                <td className="px-3 py-1.5 text-foreground">
                                  <div>{ep.host_name}</div>
                                  <div className="text-muted-foreground font-mono text-[11px]">{ep.instance_name}</div>
                                </td>
                                <td className="px-3 py-1.5 font-mono text-[var(--accent-text)] whitespace-nowrap tabular-nums">
                                  {ep.endpoint || t('cdd.ports.noEndpoint')}
                                </td>
                                <td className="px-3 py-1.5 text-muted-foreground whitespace-nowrap">
                                  {endpointSourceLabel(ep.source)}
                                </td>
                              </tr>
                            ))}
                          </tbody>
                        </table>
                      </DragScrollDiv>
                    )}
                  </div>
                </div>
              </section>
            </>
          )}
        </div>

        <SheetFooter>
          {!isDesign && row && onOpenVersions && (
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() => {
                onOpenVersions(row.key);
                onOpenChange(false);
              }}
            >
              {t('cdd.manageVersions')}
            </Button>
          )}
          <Button type="button" variant="secondary" size="sm" onClick={() => onOpenChange(false)}>
            {t('cdd.close')}
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}

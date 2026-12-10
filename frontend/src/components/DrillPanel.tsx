import { useEffect, useState } from 'react';
import { X } from 'lucide-react';
import {
  getGraphEdge,
  getGraphNode,
  type EdgeDetailOut,
  type NodeDetailOut,
  fmtTime,
} from '../api/client';
import { useI18n } from '../i18n';
import { StateBadge, AgentBadgeChip } from './StateBadge';

// 下钻面板：节点/边详情（数据只来自 /api/graph/nodes/:id 与 /api/graph/edges/:id）。
// 空值一律显「—」；禁拿别的对象垫数据。

function KV({ k, v }: { k: string; v: React.ReactNode }) {
  return (
    <div className="grid grid-cols-[104px_1fr] gap-2 py-1 text-sm">
      <span className="text-muted-foreground">{k}</span>
      <span className="break-all">{v == null || v === '' ? '—' : v}</span>
    </div>
  );
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="mt-4 first:mt-0">
      <h4 className="text-muted-foreground mb-1.5 text-xs font-medium tracking-wide">{title}</h4>
      {children}
    </div>
  );
}

function EffectMatrixList({ rows }: { rows: NonNullable<NodeDetailOut['effect_matrix']> }) {
  const { t } = useI18n();
  if (rows.length === 0) return <p className="text-muted-foreground text-sm">{t('drill.noEffectMatrix')}</p>;
  return (
    <div className="divide-border divide-y rounded-xl border">
      {rows.map((r, i) => (
        <KV
          key={i}
          k={r.config_kind}
          v={
            <>
              {r.effect_action}
              {r.verified === 1 ? t('drill.effectVerified') : t('drill.effectPending')}
            </>
          }
        />
      ))}
    </div>
  );
}

export function DrillPanel({
  anchorKind,
  anchorId,
  onClose,
}: {
  anchorKind: string;
  anchorId: number;
  onClose: () => void;
}) {
  const [node, setNode] = useState<NodeDetailOut | null>(null);
  const [edge, setEdge] = useState<EdgeDetailOut | null>(null);
  const [error, setError] = useState<string | null>(null);
  const { t, lang } = useI18n();
  const locale = lang === 'en' ? 'en-US' : 'zh-CN';

  useEffect(() => {
    let alive = true;
    setNode(null);
    setEdge(null);
    setError(null);
    if (anchorKind === 'edge') {
      getGraphEdge(anchorId)
        .then((d) => alive && setEdge(d))
        .catch((e) => alive && setError(String(e.message ?? e)));
    } else {
      getGraphNode(anchorId)
        .then((d) => alive && setNode(d))
        .catch((e) => alive && setError(String(e.message ?? e)));
    }
    return () => {
      alive = false;
    };
  }, [anchorKind, anchorId]);

  const title =
    anchorKind === 'edge'
      ? edge
        ? t('drill.edgeTitle', { rel: edge.edge.relation })
        : t('drill.edgeDetails')
      : node
        ? node.node.label
        : t('drill.nodeDetails');

  return (
    <aside className="bg-card relative z-10 flex w-[380px] flex-none flex-col border-l border-border">
      <div className="flex items-center gap-2 border-b border-border bg-muted/30 px-4 py-3">
        <span className="flex-1 break-all text-sm font-semibold text-foreground">{title}</span>
        {((node && node.demo) || (edge && edge.demo)) && (
          <span className="rounded-2xl border border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] px-2 py-0.5 text-[11px] font-medium text-[var(--state-warn-text)]">
            {t('drill.demoBadge')}
          </span>
        )}
        <button
          className="text-muted-foreground hover:bg-accent hover:text-foreground -mr-1 cursor-pointer rounded p-1 transition-colors"
          onClick={onClose}
          title={t('drill.close')}
        >
          <X className="size-4" />
        </button>
      </div>
      <div className="flex-1 space-y-1 overflow-auto px-4 py-3 tabular-nums">
        {error && (
          <div className="rounded-2xl border border-[var(--state-down-border)] bg-[var(--state-down-bg)] p-3 text-[13px] text-[var(--state-down-text)]">
            {t('drill.loadFailed')}
            <div className="mt-1 leading-relaxed">{error}</div>
          </div>
        )}
        {!error && !node && !edge && <p className="text-muted-foreground text-[13px]">{t('drill.loading')}</p>}

        {node && (
          <>
            <div className="flex items-center gap-2">
              <StateBadge state={node.health_state} />
              <span className="text-muted-foreground text-xs">{node.health_note}</span>
            </div>
            <Section title={t('drill.section.identity')}>
              <div className="divide-border divide-y rounded-xl border px-3 py-1">
                <KV k={t('drill.k.kind')} v={node.node.kind} />
                <KV k={t('drill.k.refId')} v={node.node.ref_id} />
                <KV k={t('drill.k.layer')} v={node.node.layer || '—'} />
                {node.instance && (
                  <>
                    <KV k={t('drill.k.instanceStatus')} v={<StateBadge state={node.instance.status} />} />
                    <KV k={t('drill.k.dataMode')} v={node.instance.data_mode} />
                    <KV k={t('drill.k.host')} v={node.instance.host_name} />
                    <KV k={t('drill.k.expectedVersion')} v={node.instance.expected_version || t('drill.noVersionLock')} />
                  </>
                )}
                {node.component && (
                  <>
                    <KV k={t('drill.k.component')} v={`${node.component.display_name}（${node.component.key}）`} />
                    <KV k={t('drill.k.tier')} v={node.component.tier} />
                    <KV k={t('drill.k.effectMode')} v={node.component.effect_mode} />
                    {node.optional_note && <KV k={t('drill.k.optionalNote')} v={node.optional_note} />}
                  </>
                )}
                {node.device && (
                  <>
                    <KV k={t('drill.k.mgmtIp')} v={node.device.mgmt_ip} />
                    <KV k={t('drill.k.vendorModel')} v={`${node.device.vendor} / ${node.device.model || '—'}`} />
                    <KV
                      k={t('drill.k.collectTier')}
                      v={`${node.device.collect_tier || '—'} / ${node.device.collect_interval_sec ?? '—'}s`}
                    />
                  </>
                )}
                {node.host && (
                  <>
                    <KV k={t('drill.k.mgmtIp')} v={node.host.mgmt_ip} />
                    <KV k={t('drill.k.hostStatus')} v={<StateBadge state={node.host.status} />} />
                    {node.agent && <KV k="Agent" v={<AgentBadgeChip state={node.agent.state} />} />}
                  </>
                )}
              </div>
            </Section>

            <Section title={t('drill.section.healthSources')}>
              <div className="divide-border divide-y rounded-xl border px-3 py-1">
                {Object.entries(node.health_sources).map(([k, v]) => (
                  <div key={k} className="grid grid-cols-[104px_1fr] gap-2 py-1.5 text-sm">
                    <span className="text-muted-foreground">{k}</span>
                    <span className="break-all">
                      <StateBadge state={v.state} />
                      {v.applicable === false && (
                        <span className="text-muted-foreground block text-xs">{t('drill.sourceNotApplicable')}</span>
                      )}
                      {v.note && <span className="text-muted-foreground block text-xs">{v.note}</span>}
                      {v.at && (
                        <span className="text-muted-foreground block text-xs">
                          {t('drill.observedAt', { t: new Date(v.at).toLocaleString(locale) })}
                        </span>
                      )}
                    </span>
                  </div>
                ))}
              </div>
              {node.health_computed_at && (
                <p className="text-muted-foreground mt-1.5 text-xs">
                  {t('drill.synthAt', { t: new Date(node.health_computed_at).toLocaleString(locale) })}
                </p>
              )}
            </Section>

            {node.component && (
              <Section title={t('drill.section.effectMatrix')}>
                <EffectMatrixList rows={node.effect_matrix ?? []} />
              </Section>
            )}

            <Section title={t('drill.section.relatedConfigs')}>
              {node.config_targets && node.config_targets.length > 0 ? (
                <div className="divide-border divide-y rounded-xl border px-3 py-1">
                  {node.config_targets.map((cfg) => (
                    <KV
                      key={cfg.id}
                      k={cfg.format}
                      v={
                        <>
                          {cfg.file_path}
                          <span className="text-muted-foreground">{t('drill.recon', { s: cfg.drift_status })}</span>
                        </>
                      }
                    />
                  ))}
                </div>
              ) : (
                <p className="text-muted-foreground text-sm">{t('drill.noDispatch')}</p>
              )}
            </Section>
          </>
        )}

        {edge && (
          <>
            <div className="flex items-center gap-2">
              <StateBadge state={edge.edge.state} />
              <span className="text-muted-foreground text-xs">{t('drill.edgeStateNote')}</span>
            </div>
            <Section title={t('drill.section.identity')}>
              <div className="divide-border divide-y rounded-xl border px-3 py-1">
                <KV k={t('drill.k.source')} v={edge.edge.origin} />
                <KV k={t('drill.k.relation')} v={edge.edge.relation} />
                <KV k={t('drill.k.lastSeen')} v={fmtTime(edge.edge.last_seen_at)} />
                {edge.demo && <KV k={t('drill.k.demoNote')} v={edge.demo_note} />}
              </div>
            </Section>
            <Section title={t('drill.section.primaryBasis')}>
              <p className="text-muted-foreground text-sm leading-relaxed">
                {edge.primary_basis.metric_key
                  ? t('drill.primaryMetric', { mk: edge.primary_basis.metric_key, st: String(edge.primary_basis.source_table), v: String(edge.primary_basis.verified) })
                  : ''}
                <br />
                {edge.primary_basis.note}
              </p>
            </Section>
            <Section title={t('drill.section.bindings')}>
              <div className="divide-border divide-y rounded-xl border px-3 py-1">
                {edge.bindings.map((b) => (
                  <KV
                    key={b.id}
                    k={b.role}
                    v={
                      <>
                        {b.metric_key}
                        {b.unit ? t('drill.unitWrap', { u: b.unit }) : ''}
                        {t('drill.bindingSource', { s: b.source_table })}
                        {b.verified === 0 ? t('drill.bindingPending') : ''}
                      </>
                    }
                  />
                ))}
              </div>
            </Section>
            <Section title={t('drill.section.configSource')}>
              <p className="text-muted-foreground text-sm leading-relaxed">{edge.config_source_note}</p>
            </Section>
          </>
        )}
      </div>
    </aside>
  );
}

export default DrillPanel;

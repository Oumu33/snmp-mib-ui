// MetricTree —— 指标三级折叠（第四包件一·2/3/4）：组件（MIB 模块 / 组件 job）→ 功能面 → 指标，默认全收起；
// 勾选粒度到单个指标。名字双轨：中文模式显语义名（无映射回退 MIB 原名，并标「MIB 原名」），英文模式显
// MIB 原名/英文名。每个指标带图型标记（单机形态预判；勾上后按真实对象基数再判）。未采集的 MIB 对象灰显。
import { useMemo, useState, type ReactNode } from 'react';
import {
  Activity, ArrowLeftRight, Box, ChevronRight, Cpu, Database, Fan, Gauge, Globe,
  Hash, LayoutGrid, Lightbulb, MemoryStick, Monitor, MoreHorizontal, Network,
  Server, Table, Thermometer, Timer, Zap,
} from 'lucide-react';
import type { PanelPick, PanelTreeComponent, PanelTreeMetric, PanelViz } from '../../api/client';
import { useI18n } from '@/i18n';
import type { MsgKey } from '@/i18n/zh';

export function pickKeyOf(p: { source: string; job?: string; module?: string; metric: string }): string {
  return `${p.source}|${p.job ?? ''}|${p.module ?? ''}|${p.metric}`;
}

export function toPick(m: PanelTreeMetric): PanelPick {
  return { source: m.source, metric: m.metric, job: m.job, module: m.module };
}

const VIZ_ICON: Record<PanelViz, typeof Activity> = {
  timeseries: Activity,
  gauge: Gauge,
  stat: Hash,
  state: LayoutGrid,
  table: Table,
};

export function VizMark({ viz }: { viz: PanelViz }) {
  const { t } = useI18n();
  const Icon = VIZ_ICON[viz] ?? Activity;
  const label = t(`pb.viz.${viz}` as MsgKey);
  return (
    <span className="inline-flex flex-none items-center gap-0.5 rounded border border-border px-1 text-[10px] text-muted-foreground" title={label}>
      <Icon className="size-3" />
      {label}
    </span>
  );
}

// 分类图标（构建器图形化整改）：功能面按 facet key 分派；组件按来源/键分派。
const FACET_ICON: Record<string, typeof Cpu> = {
  interface: ArrowLeftRight,
  optic: Lightbulb,
  power: Zap,
  fan: Fan,
  temperature: Thermometer,
  cpu: Cpu,
  memory: MemoryStick,
  system: Monitor,
  runtime: Timer,
  http: Globe,
  other: MoreHorizontal,
};

function componentIcon(c: PanelTreeComponent): typeof Box {
  const k = `${c.key} ${c.name_en}`.toLowerCase();
  if (c.source === 'snmp' || k.includes('snmp') || k.includes('mib')) return Network;
  if (k.includes('redis') || k.includes('mysql') || k.includes('victoria') || k.includes('vm')) return Database;
  if (k.includes('windows') || k.includes('linux') || k.includes('host') || k.includes('node')) return Server;
  return Box;
}

function Fold({ label, count, depth, open, onToggle, lead, children }: {
  label: string; count: number; depth: number; open: boolean; onToggle: () => void; lead?: ReactNode; children: ReactNode;
}) {
  const { t } = useI18n();
  return (
    <div>
      <button
        type="button"
        onClick={onToggle}
        aria-expanded={open}
        className="flex w-full cursor-pointer items-center gap-1 rounded-md py-1 text-left text-[12px] hover:bg-[var(--surface-active)]/60"
        style={{ paddingLeft: depth * 14 + 4 }}
      >
        <ChevronRight className={`size-3.5 flex-none transition-transform ${open ? 'rotate-90' : ''}`} />
        {lead}
        <span className={depth === 0 ? 'font-semibold' : 'font-medium'}>{label}</span>
        <span className="text-[11px] text-muted-foreground">{t('pb.metrics.count', { n: count })}</span>
      </button>
      {open && children}
    </div>
  );
}

export function MetricTree({ tree, picked, onToggle, filter }: {
  tree: PanelTreeComponent[];
  picked: Set<string>;
  onToggle: (m: PanelTreeMetric, on: boolean) => void;
  filter: string;
}) {
  const { t, lang, pick } = useI18n();
  const [open, setOpen] = useState<Set<string>>(new Set());
  // 分类 solo 过滤（点分类图标本身）：组件层 solo=组件键（只显该组件全部分面）、功能面层
  // solo=组件键/分面键（只显该面）；再点同一图标取消。两层图标都是独立开关（stopPropagation）。
  const [solo, setSolo] = useState<string | null>(null);
  const q = filter.trim().toLowerCase();
  const view = useMemo(() => {
    let v = tree;
    if (solo) {
      const [ck, fk] = solo.split('/');
      v = v.filter((c) => c.key === ck);
      if (fk) v = v.map((c) => ({ ...c, facets: c.facets.filter((f) => f.key === fk) }));
    }
    if (!q) return v;
    return v.map((c) => ({
      ...c,
      facets: c.facets.map((f) => ({
        ...f,
        metrics: f.metrics.filter((m) => m.metric.toLowerCase().includes(q) || m.name_zh.toLowerCase().includes(q) || m.name_en.toLowerCase().includes(q)),
      })).filter((f) => f.metrics.length > 0),
    })).filter((c) => c.facets.length > 0);
  }, [tree, q, solo]);
  const isOpen = (k: string) => (q || solo ? true : open.has(k));
  const flip = (k: string) => setOpen((s) => {
    const n = new Set(s);
    if (n.has(k)) n.delete(k); else n.add(k);
    return n;
  });
  return (
    <div className="space-y-0.5">
      {view.map((c) => {
        const ck = c.key;
        const total = c.facets.reduce((s, f) => s + f.metrics.length, 0);
        const CIcon = componentIcon(c);
        const compSoloOn = solo === ck;
        return (
          <Fold key={ck} label={pick(c.name_zh, c.name_en)} count={total} depth={0} open={isOpen(ck)} onToggle={() => flip(ck)}
            lead={(
              <span
                role="button"
                tabIndex={0}
                aria-pressed={compSoloOn}
                title={t(compSoloOn ? 'pb.metrics.soloOff' : 'pb.metrics.solo')}
                className={`flex-none rounded p-0.5 ${compSoloOn ? 'bg-[var(--accent-soft)] text-[var(--accent-text)]' : 'text-[var(--accent-text)] hover:bg-[var(--accent-soft)]'}`}
                onClick={(e) => { e.stopPropagation(); setSolo(compSoloOn ? null : ck); }}
                onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); e.stopPropagation(); setSolo(compSoloOn ? null : ck); } }}
              >
                <CIcon className="size-5" />
              </span>
            )}>
            {c.facets.map((f) => {
              const fk = `${ck}/${f.key}`;
              const FIcon = FACET_ICON[f.key] ?? MoreHorizontal;
              const soloOn = solo === fk;
              return (
                <Fold key={fk} label={pick(f.name_zh, f.name_en)} count={f.metrics.length} depth={1} open={isOpen(fk)} onToggle={() => flip(fk)}
                  lead={(
                    <span
                      role="button"
                      tabIndex={0}
                      aria-pressed={soloOn}
                      title={t(soloOn ? 'pb.metrics.soloOff' : 'pb.metrics.solo')}
                      className={`flex-none rounded p-0.5 ${soloOn ? 'bg-[var(--accent-soft)] text-[var(--accent-text)]' : 'text-muted-foreground hover:text-[var(--accent-text)]'}`}
                      onClick={(e) => { e.stopPropagation(); setSolo(soloOn ? null : fk); }}
                      onKeyDown={(e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); e.stopPropagation(); setSolo(soloOn ? null : fk); } }}
                    >
                      <FIcon className="size-5" />
                    </span>
                  )}>
                  {f.metrics.map((m) => {
                    const k = pickKeyOf(m);
                    const name = lang === 'en' ? m.name_en || m.metric : m.name_zh || m.metric;
                    const showRaw = lang === 'zh' && m.mapped && name !== m.metric;
                    return (
                      <label
                        key={k}
                        className={`flex cursor-pointer items-center gap-2 rounded-md py-1 pr-1 text-[12px] hover:bg-[var(--surface-active)]/60 ${m.has_data ? '' : 'text-muted-foreground'}`}
                        style={{ paddingLeft: 2 * 14 + 8 }}
                        title={m.description || m.metric}
                      >
                        <input type="checkbox" checked={picked.has(k)} onChange={(e) => onToggle(m, e.target.checked)} />
                        <span className="min-w-0 flex-1">
                          <span className="break-all">{name}</span>
                          {showRaw && <span className="ml-1 text-[10px] text-muted-foreground">{m.metric}</span>}
                          {lang === 'zh' && !m.mapped && m.source === 'snmp' && (
                            <span className="ml-1 rounded bg-secondary px-1 text-[10px] text-muted-foreground">{t('pb.metrics.unmapped')}</span>
                          )}
                          {!m.has_data && <span className="ml-1 rounded border border-dashed px-1 text-[10px]">{t('pb.metrics.notCollected')}</span>}
                        </span>
                        <VizMark viz={m.viz} />
                      </label>
                    );
                  })}
                </Fold>
              );
            })}
          </Fold>
        );
      })}
    </div>
  );
}

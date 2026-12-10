// PanelTile —— 面板构建器预览单张面板（第四包件一）：成品级、所见即所得，与下发 Grafana 同一份定义。
// 两行标题：第一行对象名（小灰字，只许中间省略），第二行语义名（永不截断，可换行）；标题区固定两行高，
// 同排面板基线对齐。图型五种：趋势 / 仪表 / 大数字 / 状态块 / 清单。查询语句不在这里出现。
import { useEffect, useMemo, useRef, useState } from 'react';
import type { ComposedPanel } from '../../api/client';
import { STATE_COLOR } from '@/lib/theme';
import { DragScrollDiv } from '@/components/DragScroll';
import { formatValue, middleEllipsis } from '@/lib/panelLayout';
import { useI18n } from '@/i18n';

// 定版配色（styles.css --chart-1..5 同源，后接补充色）
export const CHART_PALETTE = ['#6C5CE7', '#5B8DEF', '#3BA7B8', '#D16BA5', '#8E7CF0', '#3AA981', '#E08A3C', '#B0A13C', '#D95F76', '#4A90D9'];

const OK_WORDS = ['up', 'ok', 'normal', 'running', 'present', 'active', 'good', 'true', 'on'];

/** 状态值着色：正常绿、故障红、告警橙；未登记值与未判定值一律灰（不涂绿）。与后端 stateMappings 同口径。 */
export function stateColor(enumName: string | undefined, isOk: boolean): string {
  if (!enumName) return STATE_COLOR.unknown;
  const l = enumName.toLowerCase();
  if (isOk) return STATE_COLOR.ok;
  if (['down', 'fail', 'critical', 'error', 'notpresent', 'absent'].some((w) => l.includes(w))) return STATE_COLOR.down;
  if (['warn', 'degraded', 'testing'].some((w) => l.includes(w))) return STATE_COLOR.warn;
  return STATE_COLOR.unknown;
}

function okEnumKey(enumMap?: Record<string, string>): string | null {
  if (!enumMap) return null;
  const keys = Object.keys(enumMap).sort((a, b) => Number(a) - Number(b));
  for (const k of keys) if (OK_WORDS.includes(enumMap[k].toLowerCase())) return k;
  return null;
}

/** 图例模板 {{label}} → 序列标签值；空则回退可读标签串。 */
export function fmtLegend(tpl: string | undefined, labels: Record<string, string>): string {
  if (tpl) {
    const s = tpl.replace(/\{\{\s*([a-zA-Z_][a-zA-Z0-9_]*)\s*\}\}/g, (_, k: string) => labels[k] ?? '').trim();
    if (s) return s;
  }
  return Object.entries(labels).filter(([k]) => k !== '__name__').map(([k, v]) => `${k}=${v}`).join(', ');
}

export function TwoLineTitle({ object, semantic }: { object: string; semantic: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(240);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver((es) => setWidth(es[0].contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const cjk = /[\u3400-\u9fff]/.test(object);
  const maxChars = Math.max(6, Math.floor(width / (cjk ? 11 : 6.4)));
  return (
    <div ref={ref} className="min-h-[38px] min-w-0 leading-tight">
      <div className="h-[15px] overflow-hidden whitespace-nowrap text-[11px] text-muted-foreground" title={object}>
        {object ? middleEllipsis(object, maxChars) : '\u00a0'}
      </div>
      <div className="break-words text-[13px] font-semibold text-foreground">{semantic}</div>
    </div>
  );
}

function thresholdColor(v: number, ths?: Array<{ value: number; color: string }>): string {
  let c = STATE_COLOR.ok;
  for (const t of ths ?? []) if (v > t.value) c = t.color === 'red' ? STATE_COLOR.down : t.color === 'orange' ? STATE_COLOR.warn : t.color;
  return c;
}

function TimeseriesViz({ p }: { p: ComposedPanel }) {
  const series = p.series ?? [];
  const W = 600, H = 150, PAD = 4;
  const { paths, areas, min, max, thY } = useMemo(() => {
    let mn = Infinity, mx = -Infinity;
    for (const s of series) for (const [, v] of s.values) {
      const n = Number(v);
      if (Number.isFinite(n)) { mn = Math.min(mn, n); mx = Math.max(mx, n); }
    }
    for (const t of p.thresholds ?? []) { mn = Math.min(mn, t.value); mx = Math.max(mx, t.value); }
    if (!Number.isFinite(mn)) { mn = 0; mx = 1; }
    if (p.unit === 'percent') { mn = Math.min(mn, 0); }
    if (mx === mn) mx = mn + 1;
    let t0 = Infinity, t1 = -Infinity;
    for (const s of series) if (s.values.length) { t0 = Math.min(t0, s.values[0][0]); t1 = Math.max(t1, s.values[s.values.length - 1][0]); }
    const span = Math.max(1, t1 - t0);
    const y = (n: number) => H - PAD - ((n - mn) / (mx - mn)) * (H - 2 * PAD);
    const paths = series.map((s) => s.values.map(([t, v], i) => {
      const n = Number(v);
      const xx = PAD + ((t - t0) / span) * (W - 2 * PAD);
      return `${i === 0 ? 'M' : 'L'}${xx.toFixed(1)},${(Number.isFinite(n) ? y(n) : H - PAD).toFixed(1)}`;
    }).join(' '));
    // 面积形态：折线闭合到底边成填充面（与下发 Grafana fillOpacity 同口径）。
    const areas = p.graph_mode === 'area' ? paths.map((d) => (d ? `${d} L${W - PAD},${H - PAD} L${PAD},${H - PAD} Z` : d)) : [];
    const thY = (p.thresholds ?? []).map((t) => y(t.value));
    return { paths, areas, min: mn, max: mx, thY };
  }, [series, p.thresholds, p.unit, p.graph_mode]);
  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex min-h-0 flex-1 gap-1">
        <div className="flex w-14 flex-none flex-col justify-between text-right text-[10px] text-muted-foreground tabular-nums">
          <span>{formatValue(max, p.unit)}</span>
          <span>{formatValue(min, p.unit)}</span>
        </div>
        <svg viewBox={`0 0 ${W} ${H}`} preserveAspectRatio="none" className="h-full min-h-[60px] w-full" role="img">
          {thY.map((yy, i) => <line key={i} x1={0} x2={W} y1={yy} y2={yy} stroke={STATE_COLOR.down} strokeDasharray="6 4" strokeWidth={1} vectorEffect="non-scaling-stroke" />)}
          {areas.map((d, i) => <path key={`a${i}`} d={d} fill={CHART_PALETTE[i % CHART_PALETTE.length]} fillOpacity={0.3} stroke="none" />)}
          {paths.map((d, i) => <path key={i} d={d} fill="none" stroke={CHART_PALETTE[i % CHART_PALETTE.length]} strokeWidth={1.6} vectorEffect="non-scaling-stroke" />)}
        </svg>
      </div>
      <div className="mt-1 flex max-h-10 flex-wrap gap-x-3 gap-y-0.5 overflow-hidden text-[11px] text-muted-foreground">
        {series.map((s, i) => (
          <span key={i} className="whitespace-nowrap">
            <span style={{ color: CHART_PALETTE[i % CHART_PALETTE.length] }}>■</span> {fmtLegend(p.legend, s.metric)}
          </span>
        ))}
      </div>
    </div>
  );
}

function firstValue(p: ComposedPanel): number {
  const r = p.rows?.[0];
  if (r) return Number(r.value);
  const s = p.series?.[0];
  if (s && s.values.length) return Number(s.values[s.values.length - 1][1]);
  return Number.NaN;
}

function GaugeViz({ p }: { p: ComposedPanel }) {
  const v = firstValue(p);
  const pct = Math.max(0, Math.min(100, Number.isFinite(v) ? v : 0));
  const color = Number.isFinite(v) ? thresholdColor(v, p.thresholds) : STATE_COLOR.unknown;
  const R = 60, C = Math.PI * R;
  return (
    <div className="flex flex-1 flex-col items-center justify-center">
      <svg viewBox="0 0 140 80" className="h-full max-h-[120px] w-full">
        <path d="M10,72 A60,60 0 0 1 130,72" fill="none" style={{ stroke: 'var(--border)' }} strokeWidth={12} strokeLinecap="round" />
        <path d="M10,72 A60,60 0 0 1 130,72" fill="none" stroke={color} strokeWidth={12} strokeLinecap="round"
          strokeDasharray={`${(pct / 100) * C} ${C}`} />
        {(p.thresholds ?? []).map((t, i) => {
          const a = Math.PI * (1 - t.value / 100);
          return <line key={i} x1={70 + 52 * Math.cos(a)} y1={72 - 52 * Math.sin(a)} x2={70 + 68 * Math.cos(a)} y2={72 - 68 * Math.sin(a)} stroke={STATE_COLOR.down} strokeWidth={2} />;
        })}
        <text x={70} y={68} textAnchor="middle" className="fill-foreground" style={{ fontSize: 18, fontWeight: 700 }}>{formatValue(v, p.unit)}</text>
      </svg>
    </div>
  );
}

function StatViz({ p }: { p: ComposedPanel }) {
  const rows = p.rows ?? [];
  if (rows.length > 1) {
    return (
      <div className="grid flex-1 auto-rows-min grid-cols-[repeat(auto-fill,minmax(110px,1fr))] gap-1.5 overflow-auto">
        {rows.slice(0, 12).map((r, i) => (
          <div key={i} className="rounded-md bg-[var(--surface-muted,#f4f3fa)] px-2 py-1">
            <div className="truncate text-[10px] text-muted-foreground">{fmtLegend(p.legend, r.labels)}</div>
            <div className="text-base font-bold tabular-nums" style={{ color: thresholdColor(Number(r.value), p.thresholds) }}>{formatValue(Number(r.value), p.unit)}</div>
          </div>
        ))}
      </div>
    );
  }
  const v = firstValue(p);
  return (
    <div className="flex flex-1 items-center justify-center">
      <span className="text-3xl font-bold tabular-nums" style={{ color: Number.isFinite(v) ? thresholdColor(v, p.thresholds) : STATE_COLOR.unknown }}>
        {formatValue(v, p.unit)}
      </span>
    </div>
  );
}

function StateViz({ p }: { p: ComposedPanel }) {
  const okKey = okEnumKey(p.enum);
  const rows = p.rows ?? [];
  return (
    <div className="grid flex-1 auto-rows-min grid-cols-[repeat(auto-fill,minmax(96px,1fr))] gap-1.5 overflow-auto">
      {rows.slice(0, 48).map((r, i) => {
        const key = String(Math.round(Number(r.value)));
        const name = p.enum?.[key];
        const color = stateColor(name, key === okKey && name !== undefined);
        return (
          <div key={i} className="rounded-md px-2 py-1 text-white" style={{ background: color }}>
            <div className="truncate text-[10px] opacity-90">{fmtLegend(p.legend, r.labels)}</div>
            <div className="truncate text-[12px] font-semibold">{name ?? r.value}</div>
          </div>
        );
      })}
    </div>
  );
}

function TableViz({ p }: { p: ComposedPanel }) {
  const rows = [...(p.rows ?? [])].sort((a, b) => Number(b.value) - Number(a.value));
  return (
    <DragScrollDiv className="flex-1 overflow-auto text-[12px]">
      <table className="w-full">
        <tbody>
          {rows.map((r, i) => (
            <tr key={i} className="border-b border-border/60">
              <td className="truncate py-0.5 pr-2 text-muted-foreground">{fmtLegend(p.legend, r.labels)}</td>
              <td className="py-0.5 text-right font-medium tabular-nums">{formatValue(Number(r.value), p.unit)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </DragScrollDiv>
  );
}

// 迷你样图（图型选择器缩略，Grafana 式 visualization picker）：拿面板的真实序列/行渲小图，
// 点样图即定图型。无可用数据时退样例波形（只示意形状，不冒充数据）。
const SAMPLE_WAVE: number[] = Array.from({ length: 36 }, (_, i) => 0.5 + 0.28 * Math.sin(i / 4.6) + 0.12 * Math.sin(i / 1.7));

function miniPaths(p: ComposedPanel, area: boolean, W = 320, H = 190, PAD = 16): { lines: string[]; fills: string[]; dots: Array<{ x: number; y: number; c: string }> } {
  const raw = (p.series ?? []).filter((s) => s.values.length > 1).slice(0, 3);
  const sets: number[][] = raw.length
    ? raw.map((s) => {
        const vals = s.values.map(([, v]) => Number(v)).filter((n) => Number.isFinite(n));
        const step = Math.max(1, Math.floor(vals.length / 48));
        return vals.filter((_, i) => i % step === 0).slice(0, 56);
      }).filter((a) => a.length > 1)
    : [SAMPLE_WAVE];
  let mn = Infinity, mx = -Infinity;
  for (const a of sets) for (const n of a) { mn = Math.min(mn, n); mx = Math.max(mx, n); }
  if (!Number.isFinite(mn)) { mn = 0; mx = 1; }
  if (mx === mn) { const pad = Math.max(1, Math.abs(mn) * 0.05); mn -= pad; mx += pad; }
  const lines = sets.map((a) => a.map((n, i) => {
    const x = PAD + (i / Math.max(1, a.length - 1)) * (W - 2 * PAD);
    const y = H - PAD - ((n - mn) / (mx - mn)) * (H - 2 * PAD);
    return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`;
  }).join(' '));
  const fills = area ? lines.map((d) => `${d} L${W - PAD},${H - PAD} L${PAD},${H - PAD} Z`) : [];
  const dots = sets.map((a, si) => {
    const n = a[a.length - 1];
    return { x: W - PAD, y: H - PAD - ((n - mn) / (mx - mn)) * (H - 2 * PAD), c: CHART_PALETTE[si % CHART_PALETTE.length] };
  });
  return { lines, fills, dots };
}

export function MiniViz({ p, viz, gm }: { p: ComposedPanel; viz: string; gm?: string }) {
  if (viz === 'gauge') {
    const has = p.status === 'ok' && Number.isFinite(firstValue(p));
    const v = has ? firstValue(p) : 62;
    let frac: number;
    if (p.unit === 'percent') frac = Math.max(0, Math.min(1, v / 100));
    else if (has) {
      const vals: number[] = [];
      for (const s of p.series ?? []) for (const [, x] of s.values) { const n = Number(x); if (Number.isFinite(n)) vals.push(n); }
      for (const r of p.rows ?? []) { const n = Number(r.value); if (Number.isFinite(n)) vals.push(n); }
      const mn = Math.min(0, ...vals);
      const mx = Math.max(...vals, mn + 1e-9);
      frac = Math.max(0.02, Math.min(1, (v - mn) / (mx - mn)));
    } else frac = 0.62;
    const R = 118, C = Math.PI * R;
    const color = has ? thresholdColor(v, p.thresholds) : CHART_PALETTE[0];
    return (
      <svg viewBox="0 0 320 190" className="h-full w-full">
        <path d="M42,164 A118,118 0 0 1 278,164" fill="none" style={{ stroke: 'var(--border)' }} strokeWidth={20} strokeLinecap="round" />
        <path d="M42,164 A118,118 0 0 1 278,164" fill="none" stroke={color} strokeWidth={20} strokeLinecap="round" strokeDasharray={`${frac * C} ${C}`} />
        <text x={160} y={148} textAnchor="middle" className="fill-foreground" style={{ fontSize: 37, fontWeight: 700 }}>{has ? formatValue(v, p.unit) : '62%'}</text>
      </svg>
    );
  }
  if (viz === 'stat') {
    const has = p.status === 'ok' && Number.isFinite(firstValue(p));
    const label = has ? fmtLegend(p.legend, (p.series ?? [])[0]?.metric ?? (p.rows ?? [])[0]?.labels ?? {}) : '';
    return (
      <div className="flex h-full flex-col items-center justify-center gap-2 px-3">
        <span className="text-[52px] font-bold leading-none tabular-nums" style={has ? { color: thresholdColor(firstValue(p), p.thresholds) } : undefined}>
          {has ? formatValue(firstValue(p), p.unit) : '42.6'}
        </span>
        {label && <span className="max-w-full truncate text-xs text-muted-foreground">{label}</span>}
      </div>
    );
  }
  if (viz === 'state') {
    const rows = p.status === 'ok' ? (p.rows ?? []).slice(0, 8) : [];
    const okKey = okEnumKey(p.enum);
    let cells: Array<{ c: string; label: string }>;
    if (rows.length) {
      cells = rows.map((r) => {
        const key = String(Math.round(Number(r.value)));
        const name = p.enum?.[key];
        const lg = fmtLegend(p.legend, r.labels).trim().split(/[\s,]+/).filter(Boolean);
        return { c: stateColor(name, key === okKey && name !== undefined), label: name ?? (lg[lg.length - 1] ?? '') };
      });
    } else if (p.status === 'ok' && (p.series ?? []).length) {
      cells = (p.series ?? []).slice(0, 8).map((s) => {
        const last = s.values.length ? Number(s.values[s.values.length - 1][1]) : Number.NaN;
        const lg = fmtLegend(p.legend, s.metric).trim().split(/[\s,]+/).filter(Boolean);
        return { c: Number.isFinite(last) ? thresholdColor(last, p.thresholds) : '#6C5CE7', label: lg[lg.length - 1] ?? '' };
      });
    } else {
      cells = ['#6C5CE7', '#5B8DEF', '#3BA7B8', '#6C5CE7', '#3AA981', '#5B8DEF'].map((c) => ({ c, label: '' }));
    }
    return (
      <div className="grid h-full grid-cols-4 content-center gap-2 p-3">
        {cells.map((cell, i) => (
          <div key={i} className="flex h-[54px] items-center justify-center overflow-hidden rounded-lg px-1" style={{ background: cell.c }}>
            {cell.label && <span className="truncate text-[11px] font-semibold text-white">{cell.label}</span>}
          </div>
        ))}
      </div>
    );
  }
  if (viz === 'table') {
    const realRows = p.status === 'ok' ? [...(p.rows ?? [])].sort((a, b) => Number(b.value) - Number(a.value)).slice(0, 5) : [];
    const rows = realRows.length
      ? realRows.map((r) => ({ label: fmtLegend(p.legend, r.labels), value: Number(r.value) }))
      : p.status === 'ok'
        ? (p.series ?? []).slice(0, 5).map((s) => ({
            label: fmtLegend(p.legend, s.metric),
            value: s.values.length ? Number(s.values[s.values.length - 1][1]) : Number.NaN,
          })).filter((r) => Number.isFinite(r.value))
        : [];
    if (rows.length) {
      return (
        <div className="flex h-full flex-col justify-center px-3">
          {rows.map((r, i) => (
            <div key={i} className="flex items-center justify-between gap-3 border-b border-border/50 py-[9px] last:border-b-0">
              <span className="truncate text-[13px] text-muted-foreground">{r.label}</span>
              <span className="whitespace-nowrap text-[13px] font-semibold tabular-nums">{formatValue(r.value, p.unit)}</span>
            </div>
          ))}
        </div>
      );
    }
    return (
      <div className="flex h-full flex-col justify-center gap-3 px-3">
        {[0.9, 0.65, 0.45].map((w, i) => (
          <div key={i} className="flex items-center gap-1.5">
            <div className="h-2.5 rounded bg-muted-foreground/30" style={{ width: `${Math.round(w * 62)}%` }} />
            <div className="h-2.5 w-6 rounded" style={{ background: CHART_PALETTE[i] }} />
          </div>
        ))}
      </div>
    );
  }
  const { lines, fills, dots } = miniPaths(p, gm === 'area');
  return (
    <svg viewBox="0 0 320 190" className="h-full w-full">
      {[0.25, 0.5, 0.75].map((f) => (
        <line key={f} x1={16} x2={304} y1={190 * f} y2={190 * f} style={{ stroke: 'var(--border)' }} strokeWidth={0.7} strokeDasharray="3 4" />
      ))}
      {fills.map((d, i) => <path key={`f${i}`} d={d} fill={CHART_PALETTE[i % CHART_PALETTE.length]} fillOpacity={0.22} stroke="none" />)}
      {lines.map((d, i) => <path key={i} d={d} fill="none" stroke={CHART_PALETTE[i % CHART_PALETTE.length]} strokeWidth={2.4} strokeLinejoin="round" strokeLinecap="round" />)}
      {dots.map((d, i) => <circle key={`d${i}`} cx={d.x} cy={d.y} r={3.4} fill={d.c} />)}
    </svg>
  );
}

export function PanelBody({ p }: { p: ComposedPanel }) {
  const { t } = useI18n();
  if (p.status !== 'ok') {
    return (
      <div className="flex flex-1 flex-col items-center justify-center gap-1 text-center text-[12px]">
        <span className="font-medium" style={{ color: p.status === 'error' ? STATE_COLOR.down : STATE_COLOR.unknown }}>
          {p.status === 'error' ? t('pb.preview.error') : t('pb.preview.noData')}
        </span>
        {p.reason && <span className="text-muted-foreground">{p.reason}</span>}
      </div>
    );
  }
  switch (p.viz) {
    case 'gauge':
      return <GaugeViz p={p} />;
    case 'stat':
      return <StatViz p={p} />;
    case 'state':
      return <StateViz p={p} />;
    case 'table':
      return <TableViz p={p} />;
    default:
      return (
        <>
          <TimeseriesViz p={p} />
          {(p.series_total ?? 0) > (p.series?.length ?? 0) && (
            <div className="text-[10px] text-muted-foreground">{t('pb.preview.seriesCapped', { total: p.series_total ?? 0, n: p.series?.length ?? 0 })}</div>
          )}
        </>
      );
  }
}

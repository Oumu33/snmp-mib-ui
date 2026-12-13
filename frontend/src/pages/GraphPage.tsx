// 链路图页（视觉中心）：
// - 数据只来自真 API（GET /api/graph、/api/graph/nodes/:id、/api/graph/edges/:id），演示数据显式打标；
// - 节点状态取后端健康合成结果；无合成记录或数据源不可达一律灰，未知不许涂绿；
// - 节点按主机分组容器呈现（G6 combo）；Agent 只作主机徽标；
// - DrillContext 走 URL query（刷新不丢）；布局坐标来自 API（graph_layouts），状态刷新禁重排。
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Graph } from '@antv/g6';
import { FlaskConical, RefreshCw } from 'lucide-react';
import {
  getGraph,
  readDrillContext,
  type GraphOut,
  type GraphView,
} from '../api/client';
import { EmptyState } from '../components/StateBadge';
import DrillPanel from '../components/DrillPanel';
import { InfoTip } from '../components/InfoTip';
import { useI18n } from '../i18n';
import { tr } from '../i18n/tr';
import { STATE_COLOR, DEMO_COLOR, CANVAS } from '@/lib/theme';
import { Button } from '@/components/ui/button';
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface G6NodeDatum {
  [key: string]: unknown;
  id: string;
  combo?: string;
  label: string;
  state: string;
  kind: string;
  demo: boolean;
  style?: { x: number; y: number };
}

interface G6EdgeDatum {
  [key: string]: unknown;
  id: string;
  source: string;
  target: string;
  label: string;
  state: string;
  origin: string;
  demo: boolean;
}

interface G6ComboDatum {
  [key: string]: unknown;
  id: string;
  label: string;
  agent?: string;
}

export default function GraphPage() {
  const { t, lang } = useI18n();
  const [view, setView] = useState<GraphView>(() => {
    const v = new URLSearchParams(window.location.search).get('view');
    return v === 'topology' || v === 'overlay' ? v : 'component';
  });
  const [data, setData] = useState<GraphOut | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [drill, setDrill] = useState(() => readDrillContext(window.location.search));
  const [refreshTick, setRefreshTick] = useState(0);
  const [abnormalOnly, setAbnormalOnly] = useState(false);
  const containerRef = useRef<HTMLDivElement | null>(null);
  const graphRef = useRef<Graph | null>(null);
  // H19 加固：openDrill 随 drill 状态每次点击都换身份，若进渲染 effect 依赖，
  // 每次点节点都会整图销毁重建（churn 风险）；改经 ref 调用，effect 只随数据重建
  const openDrillRef = useRef<(kind: string, id: number) => void>(() => {});

  // 数据加载（真 API；view 切换或手动刷新重新拉取）
  useEffect(() => {
    let alive = true;
    setLoading(true);
    setError(null);
    getGraph(view)
      .then((g) => {
        if (alive) setData(g);
      })
      .catch((e) => {
        if (alive) setError(e.message ?? String(e));
      })
      .finally(() => alive && setLoading(false));
    return () => {
      alive = false;
    };
  }, [view, refreshTick]);

  // URL ↔ 视图/下钻同步（DrillContext 深链：刷新不丢）
  const syncUrl = useCallback(
    (v: GraphView, d: typeof drill) => {
      const q = new URLSearchParams();
      q.set('view', v);
      if (d.anchor_kind && d.anchor_id != null) {
        q.set('anchor_kind', d.anchor_kind);
        q.set('anchor_id', String(d.anchor_id));
      }
      q.set('window_preset', d.window_preset);
      if (d.from) q.set('from', d.from);
      if (d.to) q.set('to', d.to);
      window.history.replaceState(null, '', `/?${q.toString()}`);
    },
    [],
  );

  const openDrill = useCallback(
    (kind: string, id: number) => {
      const kindMap: Record<string, typeof drill.anchor_kind> = {
        component_instance: 'component_instance',
        host: 'host',
        device: 'device',
        device_port: 'port',
        edge: 'edge',
      };
      const mapped = kindMap[kind] ?? 'component_instance';
      const next = { ...drill, anchor_kind: mapped, anchor_id: id };
      setDrill(next);
      syncUrl(view, next);
    },
    [drill, view, syncUrl],
  );
  openDrillRef.current = openDrill;

  const closeDrill = useCallback(() => {
    const next = { ...drill, anchor_kind: null, anchor_id: null };
    setDrill(next);
    syncUrl(view, next);
  }, [drill, view, syncUrl]);

  const changeView = useCallback(
    (v: GraphView) => {
      if (v === view) return; // 点当前页签不触发任何动作（Quick 回执 #1 补修）
      setData(null); // 先清旧层数据，避免旧数据多重建一次（Quick 回执 #1 修法）
      setView(v);
      syncUrl(v, drill);
    },
    [drill, syncUrl, view],
  );

  const changeWindow = useCallback(
    (w: string) => {
      // 时间窗只换窗、不丢 anchor（互跳只换 anchor 与视图、永不丢时间窗——反向同理）
      const next = { ...drill, window_preset: w as typeof drill.window_preset };
      setDrill(next);
      syncUrl(view, next);
    },
    [drill, view, syncUrl],
  );

  // 画布尺寸跟随容器：下钻面板开/合会改变容器宽度，G6 画布按初始化时的像素
  // 尺寸绘制、不跟随就会溢出盖住面板（关闭下钻点不到的实因）。ResizeObserver
  // 监听容器，尺寸变了就让 graph 按新尺寸重绘。
  useEffect(() => {
    const el = containerRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    let raf = 0;
    const ro = new ResizeObserver(() => {
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        try {
          graphRef.current?.resize();
        } catch {
          /* graph 已销毁/未就绪：忽略，下一次尺寸变化或重建会补上 */
        }
      });
    });
    ro.observe(el);
    return () => {
      cancelAnimationFrame(raf);
      ro.disconnect();
    };
  }, []);

  // G6 渲染：结构变化才重建；坐标来自 API（graph_layouts），状态刷新禁重排。
  // ：available=false 时空态独占画布——不再渲染残图（拓扑层曾剩 1 个演示
  // 节点被 autoFit 放大成巨字标签、与空态文字重叠）。
  useEffect(() => {
    if (!data || !data.available || !containerRef.current) return;
    const el = containerRef.current;
    el.innerHTML = '';

    // host 节点 → 分组容器（combo）；组件实例/设备 → 容器内节点
    const hostNodeById = new Map<number, (typeof data.nodes)[number]>();
    for (const n of data.nodes) if (n.kind === 'host') hostNodeById.set(n.id, n);

    const combos: G6ComboDatum[] = [];

    // 无主机归属的节点：不进任何 combo、自由摆放（H19：此前塞进合成的
    // combo-default 容器，拓扑层（无 host 节点）切入即整页卡死；去掉合成容器，
    // 无主机分组时 combos 为空、节点直放——与本处原注释意图一致）

    // 布局（2026-12-11 链路图改进）：按主机分列泳道、列内按状态异常优先排序，
    // 无主机归属（设备等）单独成列在最左——链路分层一眼可读，不再无语义网格。
    const hostIds = data.nodes.filter((n) => n.kind === 'host').map((n) => n.id);
    const colOf = (n: (typeof data.nodes)[number]) => {
      const hid = n.host_id != null ? hostComboIdForHostId(data, n.host_id) : -1;
      const idx = hostIds.indexOf(hid);
      return idx >= 0 ? idx + 1 : 0;
    };
    const stateRank: Record<string, number> = { down: 0, warn: 1, unknown: 2, ok: 3 };
    const visible = data.nodes
      .filter((n) => n.kind !== 'host')
      .filter((n) => !abnormalOnly || n.state !== 'ok')
      .sort((a, b) => colOf(a) - colOf(b) || (stateRank[a.state] ?? 2) - (stateRank[b.state] ?? 2) || a.label.localeCompare(b.label));
    // 分组网格：每主机一组、组内 3 列换行，组间横向排布（combo 大圆已撤，太占画布）
    const groupSize = new Map<number, number>();
    for (const n of visible) groupSize.set(colOf(n), (groupSize.get(colOf(n)) ?? 0) + 1);
    const groupX = new Map<number, number>();
    let cursorX = 140;
    for (const g of [...groupSize.keys()].sort((a, b) => a - b)) {
      groupX.set(g, cursorX);
      cursorX += Math.min(3, Math.ceil((groupSize.get(g) ?? 1) / 9)) * 170 + 90;
    }
    const colCount = new Map<number, number>();
    const labelCount = new Map<string, number>();
    for (const n of visible) labelCount.set(n.label, (labelCount.get(n.label) ?? 0) + 1);
    const hostLabel = new Map(data.nodes.filter((n) => n.kind === 'host').map((n) => [n.id, n.label]));
    const nodes: G6NodeDatum[] = visible
      .map((n) => {
        const hostCombo = undefined;
        const col = colOf(n);
        const idx = colCount.get(col) ?? 0;
        colCount.set(col, idx + 1);
        const x = (groupX.get(col) ?? 140) + (idx % 3) * 170;
        const y = 210 + Math.floor(idx / 3) * 96;
        return {
          id: `n-${n.id}`,
          combo: hostCombo,
          label: `${/^SIM[-_]/.test(n.label) ? '◌ ' : ''}${n.label}${(labelCount.get(n.label) ?? 0) > 1 && n.host_id != null ? ` @${hostLabel.get(hostComboIdForHostId(data, n.host_id)) ?? n.host_id}` : ''}`,
          state: n.state,
          kind: n.kind,
          demo: n.demo,
          // G6 v5：节点坐标必须落在 datum.style（样式回调只管外观）
          style: { x, y },
        };
      });

    const nodeIdSet = new Set(nodes.map((n) => n.id));
    const edges: G6EdgeDatum[] = data.edges
      .filter((e) => nodeIdSet.has(`n-${e.src_node_id}`) && nodeIdSet.has(`n-${e.dst_node_id}`))
      .map((e) => ({
        id: `e-${e.id}`,
        source: `n-${e.src_node_id}`,
        target: `n-${e.dst_node_id}`,
        label: e.relation + (e.demo ? '' : ''),
        state: e.state,
        origin: e.origin,
        demo: e.demo,
      }));

    const graph = new Graph({
      container: el,
      animation: false,
      autoFit: 'view',
      // ：钳制缩放——节点稀少时 autoFit 无上限放大、标签字号被放成巨字。
      zoomRange: [0.3, 1.5],
      padding: [130, 40, 84, 40],
      data: { nodes, edges, combos },
      node: {
        style: (raw) => {
          const d = raw as unknown as G6NodeDatum;
          return ({
            size: 44,
            fill: STATE_COLOR[d.state] ?? STATE_COLOR.unknown,
            stroke: d.demo ? DEMO_COLOR : CANVAS.nodeStroke,
            lineWidth: d.demo ? 2 : 1.5,
            labelText: d.label,
            labelFontSize: 12,
            labelFill: CANVAS.label,
            labelPlacement: 'bottom',
            labelBackgroundFill: CANVAS.labelBg,
            labelBackgroundRadius: 4,
            labelBackgroundPadding: [2, 4, 2, 4],
          }) as Record<string, unknown>;
        },
      },
      edge: {
        style: (raw) => {
          const d = raw as unknown as G6EdgeDatum;
          return ({
            stroke: d.state === 'unknown' ? CANVAS.edgeUnknown : STATE_COLOR[d.state] ?? CANVAS.edgeUnknown,
            lineWidth: 1.5,
            labelText: d.label,
            labelFontSize: 10,
            labelFill: CANVAS.labelDim,
            labelBackgroundFill: CANVAS.labelBg,
            labelBackgroundRadius: 3,
            labelBackgroundPadding: [1, 3, 1, 3],
            endArrow: true,
            endArrowSize: 8,
          }) as Record<string, unknown>;
        },
      },
      combo: {
        style: (raw) => {
          const d = raw as unknown as G6ComboDatum;
          const agentText =
            d.agent === 'not_installed'
              ? tr(' · Agent未装', ' · Agent not installed')
              : d.agent === 'online'
                ? tr(' · Agent在线', ' · Agent online')
                : d.agent === 'offline'
                  ? tr(' · Agent失联', ' · Agent offline')
                  : '';
          return {
            fill: CANVAS.comboFill,
            stroke: CANVAS.nodeStroke,
            lineWidth: 1,
            labelText: d.label + agentText,
            labelFontSize: 11,
            labelFill: CANVAS.labelDim,
            labelPlacement: 'top-left',
            labelBackgroundFill: CANVAS.labelBg,
            labelBackgroundRadius: 4,
          };
        },
      },
      behaviors: ['drag-canvas', 'zoom-canvas', 'drag-element'],
    });

    graph.on('node:click', (evt: unknown) => {
      const id = (evt as { target?: { id?: string } }).target?.id ?? '';
      const num = Number(String(id).replace(/^n-/, ''));
      if (!Number.isNaN(num)) openDrillRef.current('node', num);
    });
    graph.on('combo:click', (evt: unknown) => {
      const id = (evt as { target?: { id?: string } }).target?.id ?? '';
      const num = Number(String(id).replace(/^combo-/, ''));
      if (!Number.isNaN(num) && hostNodeById.has(num)) openDrillRef.current('node', num);
    });
    graph.on('edge:click', (evt: unknown) => {
      const id = (evt as { target?: { id?: string } }).target?.id ?? '';
      const num = Number(String(id).replace(/^e-/, ''));
      if (!Number.isNaN(num)) openDrillRef.current('edge', num);
    });

    // render 是异步的：等它落定再 destroy，避免旧图渲染中被销毁与新图同容器叠加（Quick 回执 #1 修法）
    let renderSettled: Promise<unknown> = Promise.resolve();
    try {
      renderSettled = Promise.resolve(graph.render());
    } catch (e) {
      console.error('graph render failed', e);
    }
    graphRef.current = graph;
    // 测试/排障钩子：暴露实例供自动化验证与控制台排障使用（不属于业务契约）
    (window as unknown as Record<string, unknown>).__graph = graph;
    return () => {
      graphRef.current = null;
      void renderSettled
        .catch(() => {})
        .then(() => {
          try {
            graph.destroy();
          } catch {
            /* already gone */
          }
        });
    };
  }, [data, abnormalOnly]);

  const drillPanel = useMemo(() => {
    if (drill.anchor_kind && drill.anchor_id != null) {
      const kind = drill.anchor_kind === 'edge' ? 'edge' : 'node';
      return <DrillPanel anchorKind={kind} anchorId={drill.anchor_id} onClose={closeDrill} />;
    }
    return null;
  }, [drill, closeDrill]);

  const legendDot = (color: string) => (
    <span className="inline-block size-2.5 rounded-full" style={{ background: color }} />
  );

  return (
    <>
      {data?.demo_seeded && (
        <div className="flex-none border-b border-border bg-[var(--state-warn-bg)] px-4 py-2">
          <div className="flex items-center gap-2 text-xs text-[var(--state-warn-text)]">
            <FlaskConical className="size-3.5 shrink-0" />
            <span className="font-medium">{t('graph.demoMode')}</span>
            <span className="text-muted-foreground">{data.demo_note}</span>
          </div>
        </div>
      )}
      <div className="flex min-h-0 flex-1">
        <div className="relative min-w-0 flex-1 overflow-hidden">
          <div className="bg-sidebar/90 border-border absolute inset-x-0 top-0 z-20 flex flex-wrap items-center gap-3 border-b px-4 py-2 backdrop-blur">
            <Tabs value={view} onValueChange={(v) => changeView(v as GraphView)}>
              <TabsList className="h-8">
                {(['component', 'topology', 'overlay'] as GraphView[]).map((v) => (
                  <TabsTrigger key={v} value={v} className="px-3 text-xs">
                    {v === 'component' ? t('graph.tab.component') : v === 'topology' ? t('graph.tab.topology') : t('graph.tab.overlay')}
                  </TabsTrigger>
                ))}
              </TabsList>
            </Tabs>
            <Select value={drill.window_preset} onValueChange={changeWindow}>
              <SelectTrigger size="sm" className="w-28" title={t('graph.window.title')}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="1h">{t('graph.window.1h')}</SelectItem>
                <SelectItem value="6h">{t('graph.window.6h')}</SelectItem>
                <SelectItem value="24h">{t('graph.window.24h')}</SelectItem>
                <SelectItem value="7d">{t('graph.window.7d')}</SelectItem>
              </SelectContent>
            </Select>
            <div className="text-muted-foreground ml-auto flex flex-wrap items-center gap-4 text-xs">
              <span>
                {t('graph.scale.nodes')} <b className="text-foreground">{data?.scale.nodes ?? '—'}</b> · {t('graph.scale.edges')}{' '}
                <b className="text-foreground">{data?.scale.edges ?? '—'}</b>
                <span className="text-muted-foreground/60">
                  {t('graph.scale.guard', { a: data?.scale.node_guard ?? 280, b: data?.scale.edge_guard ?? 800 })}
                </span>
              </span>
              <span>
                {t('graph.dataTime')}
                <b className="text-foreground">
                  {data
                    ? data.data_time == null
                      ? t('graph.noData')
                      : new Date(data.data_time).toLocaleString(lang === 'en' ? 'en-US' : 'zh-CN', { hour12: false })
                    : '—'}
                </b>
              </span>
              {data?.data_time != null && Date.now() - data.data_time > 15 * 60 * 1000 && (
                <span className="font-medium text-[var(--state-down-text)]">
                  {tr('数据已陈旧，非实时', 'Stale data')}
                </span>
              )}
              <Button variant={abnormalOnly ? 'default' : 'outline'} size="sm" onClick={() => setAbnormalOnly((v) => !v)}>
                {tr('只看异常', 'Abnormal only')}
              </Button>
              <Button variant="outline" size="sm" disabled={loading} onClick={() => setRefreshTick((n) => n + 1)}>
                <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('graph.refresh')}
              </Button>
              <InfoTip>
                <span className="flex flex-col gap-1 text-xs">
                  <span className="flex items-center gap-2.5">
                    {legendDot(STATE_COLOR.ok)} {t('graph.legend.ok')}
                    {legendDot(STATE_COLOR.warn)} {t('graph.legend.warn')}
                    {legendDot(STATE_COLOR.down)} {t('graph.legend.down')}
                    {legendDot(STATE_COLOR.unknown)} {t('graph.legend.unknown')}
                  </span>
                  <span className="flex items-center gap-2 text-[11px]">
                    <span className="inline-block h-0 w-3 border-t-2 border-dashed" style={{ borderColor: DEMO_COLOR }} />
                    {t('graph.legend.demo')}
                  </span>
                </span>
              </InfoTip>
            </div>
          </div>

          <div className="absolute inset-0" ref={containerRef} />
          <div className="bg-sidebar/90 border-border absolute bottom-3 left-3 z-20 flex items-center gap-3 rounded-xl border px-3 py-1.5 text-xs backdrop-blur">
            <span className="flex items-center gap-1.5">{legendDot(STATE_COLOR.ok)}{t('graph.legend.ok')}</span>
            <span className="flex items-center gap-1.5">{legendDot(STATE_COLOR.warn)}{t('graph.legend.warn')}</span>
            <span className="flex items-center gap-1.5">{legendDot(STATE_COLOR.down)}{t('graph.legend.down')}</span>
            <span className="flex items-center gap-1.5">{legendDot(STATE_COLOR.unknown)}{t('graph.legend.unknown')}</span>
            <span className="text-muted-foreground">{tr('点节点下钻', 'Click node to drill down')}</span>
          </div>

          {loading && (
            <div className="text-muted-foreground pointer-events-none absolute inset-0 z-10 flex items-center justify-center">
              {t('graph.loading')}
            </div>
          )}
          {!loading && error && (
            <div className="absolute top-1/2 left-1/2 z-10 w-[520px] max-w-[90%] -translate-x-1/2 -translate-y-1/2">
              <div className="rounded-2xl border border-[var(--state-down-border)] bg-[var(--state-down-bg)] p-4 text-[13px]">
                {t('graph.loadFailed')}
                <div className="mt-1 leading-relaxed text-[var(--state-down-text)]">{error}</div>
              </div>
            </div>
          )}
          {!loading && !error && data && !data.available && (
            <EmptyState reason={data.reason} dataTime={data.data_time} />
          )}


        </div>
        {drillPanel}
      </div>
    </>
  );
}

// host_id → 同主机的 host 节点 id（combo 归属用）
function hostComboIdForHostId(data: GraphOut, hostId: number): number {
  for (const n of data.nodes) {
    if (n.kind === 'host' && n.host_id === hostId) return n.id;
  }
  return -1;
}

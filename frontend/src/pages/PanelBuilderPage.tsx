// 面板构建器页（第四包件一改版，2026-11-27 用户连环亲定）：
//   选数据源 → 勾对象（设备台账＋组件实例，名＋IP＋状态点，多选，两种模式统一）→ 指标三级折叠
//   （组件 → 功能面 → 指标，默认全收起，勾选粒度到单个指标，MIB 解析直出、映射只做增强）→ 勾上当场
//   出成品级预览（判型先看对象基数再看性质、两行标题、单位、阈值、定版配色）→ 预览区拖拽排版
//   （gridPos 随定义保存并原样下发）→ 下发 Grafana（不锁死，Grafana 里可继续拖；重下发覆盖手工排版
//   只在确认里提示一句）。查询语句全程不外露，只在「高级」折叠里可看。全页文案走中英词条。
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { BarChart3, ChevronDown, Plus, Rocket, Save, Trash2, X } from 'lucide-react';
import { createPortal } from 'react-dom';
import {
  getDatasources, listPanelBuilds, createPanelBuild, updatePanelBuild, deletePanelBuild,
  getGrafanaDatasources, dispatchPanelBuild, listHosts, getHost, listCredentials,
  getPanelBuilderObjects, getPanelBuilderTree, composePanels, panelNL,
  ApiRequestError,
  type ComposedPanel, type Datasource, type PanelBuild, type PanelBuilderObject, type PanelDef,
  type PanelObjectRef, type PanelPick, type PanelTreeComponent, type PanelTreeMetric, type PanelViz,
} from '../api/client';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useI18n } from '@/i18n';
import { appendPlace, resolveLayout, type GridPos } from '@/lib/panelLayout';
import { ObjectPicker, objKey } from '@/components/panel/ObjectPicker';
import { MetricTree, pickKeyOf, toPick } from '@/components/panel/MetricTree';
import { PanelGrid } from '@/components/panel/PanelGrid';
import { MiniViz, PanelBody, TwoLineTitle } from '@/components/panel/PanelTile';

const PREVIEW_ONLY = ['status', 'reason', 'series', 'series_total', 'rows'] as const;

function toDef(p: ComposedPanel): PanelDef {
  const out: Record<string, unknown> = { ...p };
  for (const k of PREVIEW_ONLY) delete out[k];
  return out as unknown as PanelDef;
}

function pickFromGroup(group: string): PanelPick | null {
  const [source, job, module, ...rest] = group.split('|');
  const metric = rest.join('|');
  if ((source !== 'snmp' && source !== 'component') || !metric) return null;
  return { source, metric, job: job || undefined, module: module || undefined };
}

/** 旧构建（改版前）面板 → 勾选项（旧 SNMP 面板带 device_id，可还原对象；旧组件面板需补选实例）。 */
function legacyPick(p: PanelDef): { pick: PanelPick; obj?: PanelObjectRef } | null {
  if (p.source === 'snmp' && p.symbol) return { pick: { source: 'snmp', metric: p.symbol }, obj: p.device_id ? { kind: 'device', id: p.device_id } : undefined };
  if (p.source === 'component' && p.metric) return { pick: { source: 'component', metric: p.metric, job: p.job } };
  return null;
}

const hasPos = (g?: GridPos): g is GridPos => !!g && g.w > 0 && g.h > 0;

// 图型选择器（Grafana 式 visualization picker，用户亲定重做）：样图网格——每格拿当前面板的
// 真实序列/行渲一张迷你样图＋图型名，看着图选；点样图即定图型（趋势/面积同为 timeseries、面积靠
// graph_mode 区分），选中态高亮，切换后主预览当场重渲、随构建保存并原样下发（后端认 viz＋graph_mode）。
const VIZ_KINDS: Array<{ viz: PanelViz; gm: string; key: 'pb.viz.timeseries' | 'pb.viz.area' | 'pb.viz.gauge' | 'pb.viz.stat' | 'pb.viz.state' | 'pb.viz.table' }> = [
  { viz: 'timeseries', gm: '', key: 'pb.viz.timeseries' },
  { viz: 'timeseries', gm: 'area', key: 'pb.viz.area' },
  { viz: 'gauge', gm: '', key: 'pb.viz.gauge' },
  { viz: 'stat', gm: '', key: 'pb.viz.stat' },
  { viz: 'state', gm: '', key: 'pb.viz.state' },
  { viz: 'table', gm: '', key: 'pb.viz.table' },
];

// 图型选择器（Grafana 式 visualization picker）：卡内只留一个 slim 触发钮（现图型名），点开
// 大浮层（portal 到 body，不受卡片/网格裁剪）——六种图型 3×2 全量同屏、每格大样图＋图型名：
// 样图拿当前面板的真实序列/行现渲（清单格是真行缩略、状态格是真色块），点格即定图型、浮层
// 不关可连换对比；点浮层外/Esc/再点触发钮关闭。切换后主预览当场重渲、随构建保存并原样下发。
let vizPickerSeq = 0;

function VizPicker({ p, onPick }: { p: ComposedPanel; onPick: (viz: PanelViz, gm: string) => void }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [pos, setPos] = useState<{ left: number; top: number; width: number } | null>(null);
  const btnRef = useRef<HTMLButtonElement>(null);
  const idRef = useRef<number>(0);
  if (!idRef.current) idRef.current = ++vizPickerSeq;
  const curViz = p.viz ?? 'timeseries';
  const curGm = p.graph_mode ?? '';
  const cur = VIZ_KINDS.find(({ viz, gm }) => viz === curViz && gm === curGm) ?? VIZ_KINDS[0];

  const toggle = () => {
    if (open) { setOpen(false); return; }
    const r = btnRef.current?.getBoundingClientRect();
    if (r) {
      const width = Math.min(1020, window.innerWidth - 32);
      const left = Math.max(8, Math.min(Math.round(r.left + r.width / 2 - width / 2), window.innerWidth - width - 8));
      const estH = 566;
      let top = r.bottom + 6 + estH <= window.innerHeight ? r.bottom + 6 : Math.max(12, r.top - estH - 6);
      if (top + estH > window.innerHeight - 8) top = Math.max(8, Math.round((window.innerHeight - estH) / 2));
      setPos({ left, top, width });
    }
    window.dispatchEvent(new CustomEvent('mibui-viz-open', { detail: idRef.current }));
    setOpen(true);
  };
  useEffect(() => {
    if (!open) return;
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') setOpen(false); };
    const onOtherOpen = (e: Event) => { if ((e as CustomEvent).detail !== idRef.current) setOpen(false); };
    window.addEventListener('keydown', onKey);
    window.addEventListener('mibui-viz-open', onOtherOpen);
    return () => { window.removeEventListener('keydown', onKey); window.removeEventListener('mibui-viz-open', onOtherOpen); };
  }, [open ]);

  return (
    <>
      <button
        ref={btnRef}
        type="button"
        aria-label={t('pb.viz.pick')}
        aria-expanded={open}
        onClick={toggle}
        className="flex w-full items-center justify-between rounded-md border border-border px-2 py-1 text-[12px] text-muted-foreground hover:border-[var(--accent-text)]/60 hover:text-foreground"
      >
        <span className="font-medium text-foreground">{t(cur.key)}</span>
        <ChevronDown className="size-3.5" />
      </button>
      {open && pos && createPortal(
        <>
          <div className="fixed inset-0 z-40" onClick={() => setOpen(false)} />
          <div
            className="fixed z-50 rounded-2xl border border-border bg-card p-5 shadow-2xl"
            style={{ left: pos.left, top: pos.top, width: pos.width }}
            role="group"
            aria-label={t('pb.viz.pick')}
          >
            <div className="grid grid-cols-3 gap-4">
              {VIZ_KINDS.map(({ viz, gm, key }) => {
                const on = curViz === viz && curGm === gm;
                return (
                  <button
                    key={key}
                    type="button"
                    aria-label={t(key)}
                    aria-pressed={on}
                    onClick={() => onPick(viz, gm)}
                    className={`overflow-hidden rounded-lg border text-left ${on ? 'border-[var(--accent-text)] bg-[var(--accent-soft)] ring-1 ring-[var(--accent-text)]' : 'border-border hover:border-[var(--accent-text)]/60'}`}
                  >
                    <div className="h-[190px] bg-muted/40">
                      <MiniViz p={p} viz={viz} gm={gm} />
                    </div>
                    <div className={`px-3 py-2 text-[13px] ${on ? 'font-semibold text-[var(--accent-text)]' : 'text-muted-foreground'}`}>{t(key)}</div>
                  </button>
                );
              })}
            </div>
          </div>
        </>,
        document.body,
      )}
    </>
  );
}

function defaultSize(viz?: string): { w: number; h: number } {
  if (viz === 'gauge' || viz === 'stat') return { w: 6, h: 7 };
  if (viz === 'state') return { w: 12, h: 7 };
  return { w: 12, h: 9 };
}

/** 合并：被替换组的新面板沿用原面板（同组同 part）的位置，全新的从底部顺排补位；组顺序保持。 */
function mergePanels(prev: ComposedPanel[], fresh: ComposedPanel[], replace: Set<string>): ComposedPanel[] {
  const oldPos = new Map<string, GridPos>();
  for (const p of prev) if (p.group_key && hasPos(p.grid_pos)) oldPos.set(`${p.group_key}#${p.part ?? 'main'}`, p.grid_pos);
  const byGroup = new Map<string, ComposedPanel[]>();
  for (const f of fresh) {
    const g = f.group_key ?? '';
    byGroup.set(g, [...(byGroup.get(g) ?? []), f]);
  }
  const out: ComposedPanel[] = [];
  const emitted = new Set<string>();
  const withPos = (g: string, f: ComposedPanel): ComposedPanel => {
    const pos = oldPos.get(`${g}#${f.part ?? 'main'}`);
    return { ...f, grid_pos: pos ? { ...pos } : undefined };
  };
  for (const p of prev) {
    const g = p.group_key ?? '';
    if (!replace.has(g)) { out.push(p); continue; }
    if (emitted.has(g)) continue;
    emitted.add(g);
    for (const f of byGroup.get(g) ?? []) out.push(withPos(g, f));
  }
  for (const [g, list] of byGroup) if (!emitted.has(g)) for (const f of list) out.push(withPos(g, f));
  const placed = out.filter((p) => hasPos(p.grid_pos)).map((p) => p.grid_pos as GridPos);
  const needIdx = out.map((p, i) => (hasPos(p.grid_pos) ? -1 : i)).filter((i) => i >= 0);
  const pos = appendPlace(placed, needIdx.map((i) => defaultSize(out[i].viz)));
  needIdx.forEach((i, k) => { out[i] = { ...out[i], grid_pos: pos[k] }; });
  return out;
}

export function PanelBuilderPage() {
  const [aiText, setAiText] = useState('');
  const [aiOpen, setAiOpen] = useState(false);
  const [aiBusy, setAiBusy] = useState(false);
  const [aiPanel, setAiPanel] = useState<string | null>(null);
  const aiApplyRef = useRef<((panel: { title: string; promql: string }) => void) | null>(null);
  const runAIPanel = async () => {
    setAiBusy(true); setAiPanel(null);
    try {
      const r = await panelNL({ text: aiText, context: '面板构建器' });
      setAiPanel(`${r.data.panel.title} · ${r.data.panel.panel_type} · ${r.data.panel.unit} · ${r.data.panel.promql}`); aiApplyRef.current?.(r.data.panel);
    } catch (e) { setAiPanel(e instanceof Error ? e.message : 'AI出图失败'); }
    finally { setAiBusy(false); }
  };
  const { t, lang, pick } = useI18n();
  const [builds, setBuilds] = useState<PanelBuild[]>([]);
  const [buildFilter, setBuildFilter] = useState('');
  const [datasources, setDatasources] = useState<Datasource[]>([]);
  const [devices, setDevices] = useState<PanelBuilderObject[]>([]);
  const [instances, setInstances] = useState<PanelBuilderObject[]>([]);
  const [msg, setMsg] = useState('');
  const [err, setErr] = useState('');

  const [buildId, setBuildId] = useState<number | null>(null);
  const [name, setName] = useState('');
  const [dsId, setDsId] = useState<number>(0);
  const [selected, setSelected] = useState<Set<string>>(new Set());

  const [tree, setTree] = useState<PanelTreeComponent[]>([]);
  const [treeNotes, setTreeNotes] = useState<string[]>([]);
  const [treeErr, setTreeErr] = useState('');
  const [treeLoading, setTreeLoading] = useState(false);
  const [includeUncollected, setIncludeUncollected] = useState(false);
  const [metricFilter, setMetricFilter] = useState('');

  const [picks, setPicks] = useState<PanelPick[]>([]);
  const [panels, setPanels] = useState<ComposedPanel[]>([]);
  const [rangeMin, setRangeMin] = useState(60);
  const [composing, setComposing] = useState(0);
  const [composeNonce, setComposeNonce] = useState(0);

  const [grafanaInstances, setGrafanaInstances] = useState<Array<{ id: number; label: string }>>([]);
  const [credentials, setCredentials] = useState<Array<{ id: number; name: string }>>([]);
  const [gInst, setGInst] = useState(0);
  const [gCred, setGCred] = useState(0);
  const [gDS, setGDS] = useState<Array<{ uid: string; name: string; type: string; url: string }>>([]);
  const [gDSUid, setGDSUid] = useState('');
  const [dispatchMsg, setDispatchMsg] = useState('');

  const picksRef = useRef(picks);
  picksRef.current = picks;
  const seq = useRef(0);

  const flash = (e: unknown) => setErr(e instanceof ApiRequestError ? e.message : String(e));

  const objectRefs = useMemo<PanelObjectRef[]>(() => [...selected].sort().map((k) => {
    const [kind, id] = k.split(':');
    return { kind: kind as PanelObjectRef['kind'], id: Number(id) };
  }), [selected]);
  const objSig = objectRefs.map((o) => `${o.kind}:${o.id}`).join(',');
  const pickedKeys = useMemo(() => new Set(picks.map(pickKeyOf)), [picks]);

  const loadBuilds = useCallback(() => {
    listPanelBuilds().then((r) => setBuilds(r.data)).catch(flash);
  }, []);

  useEffect(() => {
    loadBuilds();
    getDatasources().then((r) => setDatasources(r.data.filter((d) => (d.kind === 'victoriametrics' || d.kind === 'prometheus') && d.base_url))).catch(flash);
    getPanelBuilderObjects().then((r) => { setDevices(r.data.devices); setInstances(r.data.instances); }).catch(flash);
    listHosts().then(async (r) => {
      const out: Array<{ id: number; label: string }> = [];
      for (const h of r.data) {
        try {
          const d = await getHost(h.id);
          for (const inst of d.data.instances ?? []) {
            if (inst.component_key === 'grafana') out.push({ id: inst.id, label: `grafana @ ${h.name} (${inst.status})` });
          }
        } catch { /* 单台详情失败不拖垮整页 */ }
      }
      setGrafanaInstances(out);
    }).catch(() => {});
    listCredentials().then((r) => setCredentials(r.data.map((c) => ({ id: c.id, name: c.name })))).catch(() => {});
  }, [loadBuilds]);

  // 指标树：数据源＋对象变化后实查
  useEffect(() => {
    if (!dsId || objectRefs.length === 0) { setTree([]); setTreeNotes([]); setTreeErr(''); return; }
    const h = setTimeout(() => {
      setTreeLoading(true); setTreeErr('');
      getPanelBuilderTree({ datasource_id: dsId, objects: objectRefs, include_uncollected: includeUncollected })
        .then((r) => { setTree(r.data.components); setTreeNotes(r.data.notes ?? []); })
        .catch((e) => { setTree([]); setTreeErr(e instanceof ApiRequestError ? e.message : String(e)); })
        .finally(() => setTreeLoading(false));
    }, 250);
    return () => clearTimeout(h);
  }, [dsId, objSig, includeUncollected]); // eslint-disable-line react-hooks/exhaustive-deps

  const runCompose = useCallback(async (ps: PanelPick[], replace: Set<string>, whole: boolean) => {
    if (!dsId || ps.length === 0) return;
    const my = whole ? ++seq.current : seq.current;
    setComposing((n) => n + 1);
    try {
      const r = await composePanels({ datasource_id: dsId, objects: objectRefs, picks: ps, range_minutes: rangeMin });
      if (whole && my !== seq.current) return; // 过期的整批结果丢弃
      const still = new Set(picksRef.current.map(pickKeyOf));
      const fresh = r.data.panels.filter((p) => still.has(p.group_key ?? ''));
      setPanels((prev) => mergePanels(prev, fresh, replace));
    } catch (e) { flash(e); } finally { setComposing((n) => n - 1); }
  }, [dsId, objectRefs, rangeMin]);

  // 对象 / 时间窗 / 打开构建后：已勾指标整批重出图（位置按同组同 part 保留）。
  // 无对象时不重出图：compose 缺对象只会回 error 面板、把恢复的旧面板冲掉（同上真点验缺陷）。
  useEffect(() => {
    const ps = picksRef.current;
    if (!dsId || ps.length === 0 || objectRefs.length === 0) return;
    const h = setTimeout(() => { void runCompose(ps, new Set(ps.map(pickKeyOf)), true); }, 350);
    return () => clearTimeout(h);
  }, [dsId, objSig, rangeMin, composeNonce]); // eslint-disable-line react-hooks/exhaustive-deps

  const onToggleMetric = (m: PanelTreeMetric, on: boolean) => {
    setErr('');
    const k = pickKeyOf(m);
    if (on) {
      const p = toPick(m);
      picksRef.current = [...picksRef.current, p];
      setPicks(picksRef.current);
      void runCompose([p], new Set([k]), false);
    } else {
      picksRef.current = picksRef.current.filter((x) => pickKeyOf(x) !== k);
      setPicks(picksRef.current);
      setPanels((prev) => prev.filter((p) => p.group_key !== k));
    }
  };

  const removePanel = (i: number) => {
    setPanels((prev) => {
      const g = prev[i]?.group_key;
      const next = prev.filter((_, j) => j !== i);
      if (g && !next.some((p) => p.group_key === g)) {
        picksRef.current = picksRef.current.filter((x) => pickKeyOf(x) !== g);
        setPicks(picksRef.current);
      }
      return next;
    });
  };

  const setPanelViz = (i: number, viz: PanelViz, gm: string) => {
    setPanels((prev) => {
      const ps = prev.map((p) => (hasPos(p.grid_pos) ? p.grid_pos : { x: 0, y: 0, ...defaultSize(p.viz) }));
      const cur = ps[i];
      ps[i] = { ...cur, ...defaultSize(viz) };
      const solved = resolveLayout(ps, i);
      return prev.map((p, j) => (j === i ? { ...p, viz, graph_mode: gm || undefined, grid_pos: solved[j] } : { ...p, grid_pos: solved[j] }));
    });
  };

  const commitLayout = (i: number, pos: GridPos) => {
    setPanels((prev) => {
      const ps = prev.map((p) => (hasPos(p.grid_pos) ? p.grid_pos : { x: 0, y: 0, ...defaultSize(p.viz) }));
      ps[i] = pos;
      const solved = resolveLayout(ps, i);
      return prev.map((p, j) => ({ ...p, grid_pos: solved[j] }));
    });
  };

  const newBuild = () => {
    setBuildId(null); setName(''); setPanels([]); picksRef.current = []; setPicks([]);
    setDispatchMsg(''); setMsg(''); setErr('');
  };

  const openBuild = (b: PanelBuild) => {
    let defs: PanelDef[] = [];
    try { defs = (JSON.parse(b.definition) as { panels: PanelDef[] }).panels ?? []; } catch { defs = []; }
    const objs = new Set<string>();
    const ps: PanelPick[] = [];
    const seen = new Set<string>();
    const restored: ComposedPanel[] = [];
    for (const d of defs) {
      let p: PanelPick | null = null;
      if (d.group_key) {
        p = pickFromGroup(d.group_key);
        for (const o of d.objects ?? []) objs.add(objKey(o));
        restored.push({ ...d, status: 'no_data' });
      } else {
        const lp = legacyPick(d);
        if (lp) {
          p = lp.pick;
          if (lp.obj) objs.add(objKey(lp.obj));
          // 旧格式面板也要恢复进预览（带合成 group_key，重出图时按组替换）——否则打开旧构建
          // 预览恒空、保存/更新被「面板不能为空」误拦（2026-11-28 真点验缺陷）。
          restored.push({ ...d, group_key: pickKeyOf(p), status: 'no_data' });
        }
      }
      if (p && !seen.has(pickKeyOf(p))) { seen.add(pickKeyOf(p)); ps.push(p); }
    }
    setBuildId(b.id); setName(b.name); setDsId(b.datasource_id);
    setSelected(objs);
    picksRef.current = ps; setPicks(ps);
    setPanels(restored);
    setMsg(''); setErr('');
    setDispatchMsg(b.last_error ? t('pb.dispatch.lastFailed', { err: b.last_error }) : '');
    setComposeNonce((n) => n + 1);
  };

  const saveBuild = async (): Promise<number | null> => {
    const defs = panels.filter((p) => p.promql).map(toDef);
    if (!name.trim() || !dsId || defs.length === 0) { setErr(t('pb.needFields')); return null; }
    setErr(''); setMsg('');
    try {
      if (buildId) {
        const r = await updatePanelBuild(buildId, { name: name.trim(), datasource_id: dsId, panels: defs });
        setMsg(t('pb.updated', { id: r.data.id }));
        loadBuilds();
        return r.data.id;
      }
      const r = await createPanelBuild({ name: name.trim(), datasource_id: dsId, panels: defs });
      setBuildId(r.data.id);
      setMsg(t('pb.saved', { id: r.data.id }));
      loadBuilds();
      return r.data.id;
    } catch (e) { flash(e); return null; }
  };

  const removeBuild = async (b: PanelBuild) => {
    if (!window.confirm(t('pb.deleteConfirm', { name: b.name }))) return;
    try { await deletePanelBuild(b.id); if (buildId === b.id) newBuild(); loadBuilds(); } catch (e) { flash(e); }
  };

  const loadGrafanaDS = async () => {
    setErr(''); setGDS([]);
    try {
      const r = await getGrafanaDatasources(gInst, gCred);
      setGDS(r.data);
      if (r.data.length === 0) setErr(t('pb.dispatch.noGrafanaDS'));
    } catch (e) { flash(e); }
  };

  const doDispatch = async () => {
    if (!window.confirm(t('pb.dispatch.confirm'))) return;
    const id = await saveBuild(); // 先存当前排版，下发与预览同一份定义
    if (!id) return;
    setDispatchMsg('');
    try {
      const r = await dispatchPanelBuild(id, { grafana_instance_id: gInst, grafana_credential_id: gCred, grafana_datasource_uid: gDSUid, lang });
      setDispatchMsg(t('pb.dispatch.done', { n: r.data.panels, version: r.data.grafana_version, url: `${r.data.grafana_base}/d/${r.data.dashboard_uid}` }));
      loadBuilds();
    } catch (e) { flash(e); }
  };

  const positions = panels.map((p) => (hasPos(p.grid_pos) ? p.grid_pos : { x: 0, y: 0, ...defaultSize(p.viz) }));

  aiApplyRef.current = (panel) => {
    const ds = datasources.find((d) => /rocky/i.test(d.name)) ?? datasources[0]; if (ds) setDsId(ds.id);
    const dev = devices.find((d) => /AGG|CORE/.test(d.name)) ?? devices[0]; if (dev) setSelected(new Set([`device:${dev.id}`]));
    setName(panel.title);
    setMetricFilter(panel.promql.includes('ifHC') ? 'ifHC' : '');
    if (panel.promql.includes('ifHC')) {
      const ps = [{ source: 'snmp' as const, metric: 'ifHCInOctets' }, { source: 'snmp' as const, metric: 'ifHCOutOctets' }];
      picksRef.current = ps; setPicks(ps);
    }
  };
  return (
    <div className="ledger-page min-w-0 flex-1 overflow-auto p-1 transition-[margin] duration-200" style={{ marginRight: aiOpen ? 420 : 0 }}>
      <div className="mb-3 flex items-center gap-2">
        <BarChart3 className="size-4 text-[var(--accent-text)]" />
        <h1 className="text-base font-semibold">{t('pb.title')}</h1>
      </div>
      <Button className="fixed right-4 top-20 z-40" onClick={() => setAiOpen(!aiOpen)}>Mibcraft AI</Button>
      {aiOpen && (
      <div className="fixed right-0 top-0 z-50 h-full w-[420px] overflow-auto border-l bg-background p-4 shadow-2xl">
        <div className="mb-2 flex items-center justify-between"><span className="font-semibold">AI 出图</span><Button variant="ghost" size="sm" onClick={() => setAiOpen(false)}>关闭</Button></div>
        <div className="flex flex-col gap-2">
          <textarea rows={4} className="min-h-24 flex-1 resize-y rounded-md border px-3 py-2 text-base" placeholder="交换机接口流量趋势" value={aiText} onChange={(e) => setAiText(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && aiText.trim()) void runAIPanel(); }} />
          <Button size="lg" disabled={aiBusy || !aiText.trim()} onClick={() => void runAIPanel()}>{aiBusy ? '生成中…' : '生成'}</Button>
        </div>
        {aiPanel && <p className="text-muted-foreground mt-2 text-sm break-all">{aiPanel}</p>}
      </div>
      )}
      {err && <Alert variant="destructive" className="mb-3"><AlertDescription>{err}</AlertDescription></Alert>}
      {msg && <Alert className="mb-3"><AlertDescription>{msg}</AlertDescription></Alert>}

      <div className="grid gap-3 xl:grid-cols-[240px_340px_1fr]">
        <Card className="p-3">
          <div className="mb-2 flex items-center justify-between">
            <span className="text-sm font-medium">{t('pb.builds')}</span>
            <Button size="sm" variant="outline" onClick={newBuild}><Plus className="mr-1 size-3.5" />{t('pb.new')}</Button>
          </div>
          <Input value={buildFilter} onChange={(e) => setBuildFilter(e.target.value)} placeholder="搜索构建…" className="mb-2 h-8 text-[12px]" />
          <div className="max-h-[520px] space-y-1 overflow-auto">
            {builds.filter((b) => !buildFilter || b.name.toLowerCase().includes(buildFilter.toLowerCase())).map((b) => (
              <div key={b.id} className={`flex items-center justify-between rounded px-2 py-1.5 text-sm ${buildId === b.id ? 'bg-[var(--accent-soft)]' : ''}`}>
                <button className="min-w-0 flex-1 text-left" onClick={() => openBuild(b)}>
                  <div className="truncate">{b.name}{/验收|实测|test|verify|rerun/i.test(b.name) ? ' ·测试' : ''}</div>
                  <div className="text-[11px] text-muted-foreground">{b.uid} · {b.last_dispatched_at ? t('pb.dispatched') : '未下发'} · 点击编辑</div>
                </button>
                <button aria-label={t('pb.deleteBuild')} onClick={() => removeBuild(b)}><Trash2 className="size-3.5 text-muted-foreground" /></button>
              </div>
            ))}
            {builds.length === 0 && <div className="text-sm text-muted-foreground">{t('pb.noBuilds')}</div>}
          </div>
        </Card>

        <Card className="flex min-h-0 flex-col gap-3 p-3">
          <div>
            <Label>{t('pb.name')}</Label>
            <Input value={name} onChange={(e) => setName(e.target.value)} placeholder={t('pb.namePlaceholder')} />
          </div>
          <div>
            <Label>{t('pb.datasource')}</Label>
            <Select value={dsId ? String(dsId) : ''} onValueChange={(v) => setDsId(Number(v))}>
              <SelectTrigger><SelectValue placeholder={t('pb.datasourcePlaceholder')} /></SelectTrigger>
              <SelectContent>
                {datasources.map((d) => <SelectItem key={d.id} value={String(d.id)}>{d.name}</SelectItem>)}
              </SelectContent>
            </Select>
          </div>
          <div>
            <Label>{t('pb.objects')}</Label>
            <ObjectPicker devices={devices} instances={instances} selected={selected} onChange={setSelected} />
          </div>
          <div className="flex min-h-0 flex-col">
            <Label>{t('pb.metrics')}</Label>
            {(!dsId || selected.size === 0) && <div className="text-[12px] text-muted-foreground">{t('pb.metrics.pickObjectsShort')}</div>}
            {dsId > 0 && selected.size > 0 && (
              <>
                <div className="mb-1 flex items-center gap-2">
                  <Input value={metricFilter} onChange={(e) => setMetricFilter(e.target.value)} placeholder={t('pb.metrics.filter')} className="h-8 text-[12px]" />
                </div>
                <label className="mb-1 flex items-center gap-1.5 text-[11px] text-muted-foreground">
                  <input type="checkbox" checked={includeUncollected} onChange={(e) => setIncludeUncollected(e.target.checked)} />
                  {t('pb.metrics.uncollected')}
                </label>
                {treeErr && <Alert variant="destructive"><AlertDescription>{treeErr}</AlertDescription></Alert>}
                {treeNotes.map((n, i) => <div key={i} className="text-[11px] text-muted-foreground">{n}</div>)}
                {treeLoading && <div className="text-[12px] text-muted-foreground">{t('pb.metrics.loading')}</div>}
                {!treeLoading && !treeErr && tree.length === 0 && <div className="text-[12px] text-muted-foreground">{t('pb.metrics.empty')}</div>}
                <div className="max-h-[52vh] overflow-auto pr-1">
                  <MetricTree tree={tree} picked={pickedKeys} onToggle={onToggleMetric} filter={metricFilter} />
                </div>
              </>
            )}
          </div>
        </Card>

        <div className="min-w-0 space-y-3">
          <Card className="p-3">
            <div className="mb-2 flex flex-wrap items-center gap-2">
              <span className="text-sm font-medium">{t('pb.preview')}</span>
              <Select value={String(rangeMin)} onValueChange={(v) => setRangeMin(Number(v))}>
                <SelectTrigger className="w-32"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="30">{t('pb.preview.range30')}</SelectItem>
                  <SelectItem value="60">{t('pb.preview.range60')}</SelectItem>
                  <SelectItem value="180">{t('pb.preview.range180')}</SelectItem>
                  <SelectItem value="360">{t('pb.preview.range360')}</SelectItem>
                </SelectContent>
              </Select>
              {composing > 0 && <span className="text-[12px] text-muted-foreground">{t('pb.preview.loading')}</span>}
              <div className="flex-1" />
              <Button size="sm" variant="outline" onClick={() => void saveBuild()}><Save className="mr-1 size-3.5" />{buildId ? t('pb.update') : t('pb.save')}</Button>
            </div>
            {panels.length === 0 ? (
              <div className="py-10 text-center text-sm text-muted-foreground">{t('pb.preview.empty')}</div>
            ) : (
              <PanelGrid
                positions={positions}
                onCommit={commitLayout}
                dragHint={t('pb.preview.drag')}
                renderItem={(i, handle) => {
                  const p = panels[i];
                  return (
                    <div className="flex min-h-0 flex-1 flex-col p-2">
                      <div className="flex items-start gap-1">
                        {handle}
                        <div className="min-w-0 flex-1">
                          <TwoLineTitle object={pick(p.object_zh, p.object_en)} semantic={pick(p.semantic_zh, p.semantic_en, p.title)} />
                        </div>
                        <button type="button" aria-label={t('pb.panel.remove')} onClick={() => removePanel(i)} className="text-muted-foreground hover:text-foreground">
                          <X className="size-3.5" />
                        </button>
                      </div>
                      <div className="mt-1">
                        <VizPicker p={p} onPick={(viz, gm) => setPanelViz(i, viz, gm)} />
                      </div>
                      <div className="mt-1 flex min-h-0 flex-1 flex-col">
                        <PanelBody p={p} />
                      </div>
                    </div>
                  );
                }}
              />
            )}
            {panels.length > 0 && (
              <details className="mt-3 text-[12px]">
                <summary className="cursor-pointer text-muted-foreground">{t('pb.advanced')}</summary>
                <div className="mt-2 space-y-1.5">
                  {panels.map((p, i) => (
                    <div key={i}>
                      <div className="font-medium">{pick(p.semantic_zh, p.semantic_en, p.title)}</div>
                      <div className="text-[11px] text-muted-foreground">{t('pb.advanced.query')}</div>
                      <code className="block break-all rounded bg-secondary px-2 py-1 text-[11px]">{p.promql}</code>
                    </div>
                  ))}
                </div>
              </details>
            )}
          </Card>

          <Card className="p-3">
            <div className="mb-2 text-sm font-medium">{t('pb.dispatch.title')}</div>
            <div className="grid gap-3 md:grid-cols-3">
              <div>
                <Label>{t('pb.dispatch.instance')}</Label>
                <Select value={gInst ? String(gInst) : ''} onValueChange={(v) => setGInst(Number(v))}>
                  <SelectTrigger><SelectValue placeholder={t('pb.dispatch.instancePlaceholder')} /></SelectTrigger>
                  <SelectContent>
                    {grafanaInstances.map((g) => <SelectItem key={g.id} value={String(g.id)}>{g.label}</SelectItem>)}
                  </SelectContent>
                </Select>
              </div>
              <div>
                <Label>{t('pb.dispatch.credential')}</Label>
                <Select value={gCred ? String(gCred) : ''} onValueChange={(v) => setGCred(Number(v))}>
                  <SelectTrigger><SelectValue placeholder={t('pb.dispatch.credentialPlaceholder')} /></SelectTrigger>
                  <SelectContent>
                    {credentials.map((cr) => <SelectItem key={cr.id} value={String(cr.id)}>{cr.name}</SelectItem>)}
                  </SelectContent>
                </Select>
              </div>
              <div>
                <Label>{t('pb.dispatch.datasource')}</Label>
                {/* 第三个下拉选好后触发框显示被截断看不全（2026-12-01 实测缺陷）：
                    触发框 min-w-0 让它能在 flex 行里正常收缩/撑开，已选值 truncate 省略号，
                    title 看全文；不改前两个下拉和下发逻辑本身。 */}
                <div className="flex min-w-0 gap-2">
                  <Select value={gDSUid} onValueChange={setGDSUid}>
                    <SelectTrigger className="min-w-0 flex-1">
                      <SelectValue placeholder={t('pb.dispatch.datasourcePlaceholder')} />
                    </SelectTrigger>
                    <SelectContent>
                      {gDS.map((d) => (
                        <SelectItem key={d.uid} value={d.uid}>
                          <span className="truncate" title={`${d.name} (${d.type})`}>
                            {d.name} ({d.type})
                          </span>
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <Button size="sm" variant="outline" onClick={loadGrafanaDS} disabled={!gInst || !gCred}>{t('pb.dispatch.load')}</Button>
                </div>
              </div>
            </div>
            <div className="mt-3 flex items-center gap-3">
              <Button size="sm" onClick={doDispatch} disabled={panels.length === 0 || !gInst || !gCred || !gDSUid}><Rocket className="mr-1 size-3.5" />{t('pb.dispatch.go')}</Button>
              {dispatchMsg && <span className="text-xs">{dispatchMsg}</span>}
            </div>
          </Card>
        </div>
      </div>
    </div>
  );
}

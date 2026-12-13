// 件1 独立配置管理页（运维组 /config-management；与「配置生成」/config 分开）。
// 首屏：GET /api/config-management 全量清单（主机/组件/配置文件/生效版本/漂移/健康/最后变更），
// 各列只显后端真实来源——漂移=drift_status 原值、健康=健康合成原值（无记录灰）、最后变更=审计真值。
// 单组件管理（抽屉）复用既有链：版本列表 / 建草稿·改草稿 / 校验 / 下发 / diff / 回滚 / 漂移对账 / 收编。
// 闸与校验全部由后端判定，拦截原因原文平铺；界面不放说明文案，必要解释收进 InfoTip。
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useI18n } from '@/i18n';
import { tr } from '../i18n/tr';
import { ArrowRightLeft, ArrowUp, DatabaseBackup, RefreshCw, SlidersHorizontal } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  listConfigManagement, backfillConfigTargets, configGenNL, listConfigTargetVersions, getConfigVersion, configVersionDiff,
  createConfigDraft, updateConfigDraft, validateConfigVersion, dispatchConfigVersion, rollbackConfigVersion,
  runConfigDriftCheck, adoptConfigTarget, adoptConfirmConfigVersion, fmtTime, ApiRequestError,
  type ConfigManagementRowOut, type ConfigVersionMetaOut, type GenDiff,
} from '../api/client';
import {
  VERSION_ORIGIN_LABEL, VERSION_STATUS_LABEL, canAdoptConfirm, canDispatch, canEditDraft, canRollbackTo,
  changeActionLabel, driftMeta, filterRows, healthMeta, lineDiff, summarizeRows, toneClass, toneDot,
  versionStatusTone, type RowFilter,
} from '../lib/configManagement';
import { formatOpsApiError } from '../lib/opsPages';
import { DataTable } from '../components/DataTable';
import { EmptyState } from '../components/StateBadge';
import { InfoTip } from '../components/InfoTip';
import { UpgradeCarryPanel } from '../components/UpgradeCarryPanel';
import { StatCardGrid, StatCard } from '../components/StatBlock';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Textarea } from '@/components/ui/textarea';
import { CopyButton } from '../components/CopyButton';
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';

type Msg = { ok: boolean; text: string } | null;

function failedChecks(e: unknown): string[] {
  if (!(e instanceof ApiRequestError)) return [];
  const d = (e.body.details ?? {}) as { report?: { checks?: Array<{ code: string; result: string; detail?: string }> }; details?: unknown };
  const out = (d.report?.checks ?? []).filter((c) => c.result === 'fail').map((c) => `${c.code}${c.detail ? `${tr('：', ': ')}${c.detail}` : ''}`);
  if (Array.isArray(d.details)) {
    for (const x of d.details) out.push(typeof x === 'string' ? x : JSON.stringify(x));
  }
  return out;
}

export default function ConfigManagementPage({ role }: { role: string | null }) {
  const canWrite = role === 'admin' || role === 'operator';
  const { t, lang } = useI18n();
  const [rows, setRows] = useState<ConfigManagementRowOut[]>([]);
  const [undeployedCount, setUndeployedCount] = useState(0);
  const [dataTime, setDataTime] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [err, setErr] = useState<string | null>(null);
  const [msg, setMsg] = useState<Msg>(null);
  const [busy, setBusy] = useState(false);
  const [filter, setFilter] = useState<RowFilter>('all');
  const [selected, setSelected] = useState<ConfigManagementRowOut | null>(null);
  const [upgradeRow, setUpgradeRow] = useState<ConfigManagementRowOut | null>(null);
  const [nlText, setNlText] = useState('');
  const [nlBusy, setNlBusy] = useState(false);
  const [nlResult, setNlResult] = useState<string | null>(null);
  const runNL = async () => {
    setNlBusy(true); setNlResult(null);
    try {
      const r = await configGenNL({ text: nlText });
      setNlResult(JSON.stringify(r.data.intent));
      load();
    } catch (e) {
      setNlResult(formatOpsApiError(e, 'AI生成失败'));
    } finally { setNlBusy(false); }
  };

  const load = useCallback(() => {
    setLoading(true);
    setErr(null);
    listConfigManagement()
      .then((r) => {
        setRows(r.data ?? []);
        setDataTime(r.data_time);
        setUndeployedCount(r.counts?.undeployed_instances ?? 0);
      })
      .catch((e) => setErr(formatOpsApiError(e, t('cmgmt.err.load'))))
      .finally(() => setLoading(false));
  }, [t]);

  useEffect(() => load(), [load]);

  const summary = useMemo(() => summarizeRows(rows), [rows]);
  const shown = useMemo(() => filterRows(rows, filter), [rows, filter]);
  const toggle = (f: RowFilter) => setFilter((cur) => (cur === f ? 'all' : f));

  const runBackfill = async () => {
    setBusy(true);
    setMsg(null);
    try {
      const r = await backfillConfigTargets();
      const d = r.data;
      const errs = d.errors.length ? t('cmgmt.backfillErrors', { n: d.errors.length, list: d.errors.join(lang === 'en' ? '; ' : '；') }) : '';
      setMsg({
        ok: d.errors.length === 0,
        text: t('cmgmt.backfillDone', { a: d.scanned_instances, b: d.created_targets, c: d.already_managed, d: d.no_config_files, e: d.skipped_undeployed, f: d.skipped_demo, errs }),
      });
      load();
    } catch (e) {
      setMsg({ ok: false, text: formatOpsApiError(e, t('cmgmt.err.backfill')) });
    } finally {
      setBusy(false);
    }
  };

  const columns: ColumnDef<ConfigManagementRowOut, any>[] = [
    {
      accessorKey: 'host_name',
      header: t('cmgmt.col.host'),
      cell: ({ row }) => (
        <span className="flex flex-col">
          <span className="font-medium">{row.original.host_name}</span>
          <span className="text-muted-foreground text-xs">{row.original.host_mgmt_ip || '—'}</span>
        </span>
      ),
    },
    {
      accessorKey: 'component_key',
      header: t('cmgmt.col.component'),
      cell: ({ row }) => (
        <span className="flex flex-col">
          <span className="font-medium">{row.original.component_key}</span>
          <span className="text-muted-foreground text-xs">{row.original.instance_name}</span>
          {row.original.cluster_group_id != null && (
            <span className="mt-0.5"><Badge variant="outline">{t('cmgmt.clusterGroup', { id: row.original.cluster_group_id })}</Badge></span>
          )}
        </span>
      ),
    },
    {
      accessorKey: 'component_version',
      header: t('cmgmt.col.version'),
      cell: ({ getValue }) => getValue<string>() || <span className="text-muted-foreground">—</span>,
    },
    {
      accessorKey: 'file_path',
      header: t('cmgmt.col.file'),
      cell: ({ row }) => (
        <span className="flex flex-col gap-1 whitespace-normal">
          {row.original.target_id == null ? (
            <Badge variant="outline" className={toneClass('unknown')}>{t('cmgmt.unmanaged')}</Badge>
          ) : (
            <span className="flex flex-col whitespace-normal">
              <code className="text-xs break-all">{row.original.file_path}</code>
              <span className="text-muted-foreground text-xs">{row.original.format}</span>
            </span>
          )}
          {(row.original.linked_targets ?? []).map((lk) => (
            <button
              key={lk.target_id}
              type="button"
              className="text-left text-xs text-[var(--state-info-text)] underline decoration-dotted underline-offset-2"
              title={t('cmgmt.linkedTip')}
              onClick={() => setSelected({ ...row.original, target_id: lk.target_id, file_path: lk.file_path, format: lk.format, version_count: lk.version_count, active_version_no: lk.active_version_no })}
            >
              {t('cmgmt.linked')}：<code className="break-all">{lk.file_path}</code> · {t('cmgmt.linkedVersions', { n: lk.version_count })}
            </button>
          ))}
        </span>
      ),
    },
    {
      id: 'active',
      header: () => (
        <span className="inline-flex items-center gap-1">
          {t('cmgmt.col.active')}
          <InfoTip>{t('cmgmt.col.activeTip')}</InfoTip>
        </span>
      ),
      accessorFn: (r) => r.active_version_no ?? -1,
      cell: ({ row }) =>
        row.original.active_version_no == null ? (
          <span className="text-muted-foreground">—</span>
        ) : (
          <span className="flex flex-col">
            <span>v{row.original.active_version_no}</span>
            <code className="text-muted-foreground text-xs">{row.original.active_content_hash.slice(0, 12)}</code>
          </span>
        ),
    },
    {
      accessorKey: 'drift_status',
      header: () => (
        <span className="inline-flex items-center gap-1">
          {t('cmgmt.col.drift')}
          <InfoTip>{t('cmgmt.col.driftTip')}</InfoTip>
        </span>
      ),
      cell: ({ row }) => {
        const m = row.original.target_id == null ? driftMeta('') : driftMeta(row.original.drift_status);
        return (
          <span className="flex flex-col gap-0.5">
            <Badge variant="outline" className={toneClass(m.tone)}>{m.label}</Badge>
            {row.original.last_drift_check_at != null && (
              <span className="text-muted-foreground text-xs">{fmtTime(row.original.last_drift_check_at)}</span>
            )}
          </span>
        );
      },
    },
    {
      accessorKey: 'health',
      header: () => (
        <span className="inline-flex items-center gap-1">
          {t('cmgmt.col.health')}
          <InfoTip>{t('cmgmt.col.healthTip')}</InfoTip>
        </span>
      ),
      cell: ({ row }) => {
        const m = healthMeta(row.original.health, row.original.health_computed_at);
        return <Badge variant="outline" className={toneClass(m.tone)}>{m.label}</Badge>;
      },
    },
    {
      accessorKey: 'last_change_at',
      header: t('cmgmt.col.lastChange'),
      cell: ({ row }) =>
        row.original.last_change_at == null ? (
          <span className="text-muted-foreground">—</span>
        ) : (
          <span className="flex flex-col">
            <span className="text-xs">{fmtTime(row.original.last_change_at)}</span>
            <span className="text-muted-foreground text-xs">
              {row.original.last_change_by} · {changeActionLabel(row.original.last_change_action)}
            </span>
          </span>
        ),
    },
    {
      id: 'actions',
      header: t('cmgmt.col.actions'),
      enableSorting: false,
      cell: ({ row }) => (
        <span className="flex flex-wrap gap-1">
          <Button
            variant="outline"
            size="sm"
            disabled={row.original.target_id == null}
            title={row.original.target_id == null ? t('cmgmt.action.manageTip') : undefined}
            onClick={() => setSelected(row.original)}
          >
            <SlidersHorizontal /> {t('cmgmt.action.manage')}
          </Button>
          {canWrite && (
            <Button variant="outline" size="sm" onClick={() => setUpgradeRow(row.original)}>
              <ArrowUp /> {t('cmgmt.action.upgrade')}
            </Button>
          )}
        </span>
      ),
    },
  ];

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="text-muted-foreground flex items-center gap-1 text-sm">
          {t('cmgmt.dataTime', { t: fmtTime(dataTime) })}
          <InfoTip>{t('cmgmt.dataTimeTip')}</InfoTip>
        </p>
        <div className="ml-auto flex items-center gap-2">
          {canWrite && (
            <Button variant="outline" size="sm" disabled={busy} onClick={() => void runBackfill()}>
              <DatabaseBackup /> {busy ? t('cmgmt.action.backfilling') : t('cmgmt.action.backfill')}
            </Button>
          )}
          <Button variant="outline" size="sm" disabled={loading} onClick={load}>
            <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('cmgmt.refresh')}
          </Button>
        </div>
      </div>

      {msg && (
        <Alert variant={msg.ok ? 'success' : 'destructive'} className="mb-3">
          <AlertDescription>{msg.text}</AlertDescription>
        </Alert>
      )}

      {canWrite && (
        <div className="mb-3 flex items-center gap-2">
          <input className="h-9 flex-1 rounded-md border px-3 text-sm" placeholder={tr('一句话生成监控配置，如：监控交换机接口流量', 'Describe monitoring in one sentence')} value={nlText} onChange={(e) => setNlText(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter' && nlText.trim()) void runNL(); }} />
          <Button size="sm" disabled={nlBusy || !nlText.trim()} onClick={() => void runNL()}>{nlBusy ? tr('生成中…', 'Generating…') : tr('AI 生成', 'AI Generate')}</Button>
          {nlResult && <span className="text-muted-foreground max-w-md truncate text-xs">{nlResult}</span>}
        </div>
      )}
      <StatCardGrid className="lg:grid-cols-4">
        <StatCard label={t('cmgmt.stat.hosts')} value={loading ? '—' : summary.hosts} />
        <StatCard label={t('cmgmt.stat.instances')} value={loading ? '—' : summary.instances} sub={!loading && undeployedCount > 0 ? t('cmgmt.stat.retiredSub', { n: undeployedCount }) : undefined} />
        <StatCard label={t('cmgmt.stat.targets')} value={loading ? '—' : summary.targets} />
        <StatCard label={t('cmgmt.stat.unmanaged')} value={loading ? '—' : summary.unmanaged} dot={toneDot('unknown')} onClick={() => toggle('unmanaged')} active={filter === 'unmanaged'} />
        <StatCard label={t('cmgmt.stat.inSync')} value={loading ? '—' : summary.inSync} dot={toneDot('ok')} />
        <StatCard label={t('cmgmt.stat.drifted')} value={loading ? '—' : summary.drifted} dot={toneDot('down')} onClick={() => toggle('drifted')} active={filter === 'drifted'} />
        <StatCard label={t('cmgmt.stat.driftUnknown')} value={loading ? '—' : summary.driftUnknown} dot={toneDot('unknown')} onClick={() => toggle('drift_unknown')} active={filter === 'drift_unknown'} />
        <StatCard label={t('cmgmt.stat.healthDown')} value={loading ? '—' : summary.healthDown} dot={toneDot('down')} onClick={() => toggle('health_down')} active={filter === 'health_down'} />
      </StatCardGrid>

      {err && (
        <Alert variant="destructive" className="mb-3">
          <AlertDescription>{err}</AlertDescription>
        </Alert>
      )}
      {!err && !loading && rows.length === 0 && (
        <EmptyState variant="inline" reason={undeployedCount > 0 ? t('cmgmt.emptyWithRetired', { n: undeployedCount }) : t('cmgmt.empty')} dataTime={dataTime} />
      )}
      {rows.length > 0 && (
        <DataTable<ConfigManagementRowOut>
          columns={columns}
          data={shown}
          loading={loading}
          error={null}
          searchPlaceholder={t('cmgmt.search')}
          getRowId={(r) => `${r.instance_id}-${r.target_id ?? 'none'}`}
          emptyMessage={t('cmgmt.noMatch')}
          pageSize={50}
        />
      )}

      <Sheet open={upgradeRow != null} onOpenChange={(o) => !o && setUpgradeRow(null)}>
        <SheetContent className="sm:max-w-3xl">
          {upgradeRow && (
            <UpgradeCarryPanel key={`${upgradeRow.instance_id}-${upgradeRow.target_id ?? 'none'}`} row={upgradeRow} canWrite={canWrite} onDone={load} />
          )}
        </SheetContent>
      </Sheet>

      <Sheet open={selected != null} onOpenChange={(o) => !o && setSelected(null)}>
        <SheetContent className="w-full sm:max-w-[min(1180px,95vw)]">
          {selected && selected.target_id != null && (
            <ManagePanel key={selected.target_id} row={selected} canWrite={canWrite} onChanged={load} />
          )}
        </SheetContent>
      </Sheet>
    </div>
  );
}

// ---- 单组件管理抽屉（全部动作走既有 config-targets / config-versions 接口）----

type EditorMode = { kind: 'new'; baseId: number | null } | { kind: 'edit'; versionId: number } | null;
type ViewMode = { kind: 'content'; versionId: number } | { kind: 'diff'; versionId: number } | null;

// ：带行号的全文视图（长行不折行、容器内横向滚动；内容不截断）
function NumberedPre({ text }: { text: string }) {
  const lines = text.split('\n');
  return (
    <div className="h-[46vh] overflow-auto rounded-lg bg-[var(--surface-input)] p-2 font-mono text-xs leading-5">
      {lines.map((l, i) => (
        <div key={i} className="flex whitespace-pre">
          <span className="text-muted-foreground/70 w-10 shrink-0 pr-3 text-right select-none">{i + 1}</span>
          <span>{l === '' ? ' ' : l}</span>
        </div>
      ))}
    </div>
  );
}

function ManagePanel({ row, canWrite, onChanged }: { row: ConfigManagementRowOut; canWrite: boolean; onChanged: () => void }) {
  const targetId = row.target_id as number;
  const { t, lang } = useI18n();
  const [versions, setVersions] = useState<ConfigVersionMetaOut[]>([]);
  const [loading, setLoading] = useState(true);
  const [msg, setMsg] = useState<Msg>(null);
  const [msgList, setMsgList] = useState<string[]>([]);
  const [busy, setBusy] = useState<string | null>(null);
  const [editor, setEditor] = useState<EditorMode>(null);
  const [content, setContent] = useState('');
  const [view, setView] = useState<ViewMode>(null);
  const [viewText, setViewText] = useState<{ content?: string; before?: string; after?: string; modules?: GenDiff | null; noActive?: boolean } | null>(null);
  const [dispatchFor, setDispatchFor] = useState<ConfigVersionMetaOut | null>(null);
  const [gate4, setGate4] = useState(false);
  const [deletion, setDeletion] = useState(false);
  const [execMode, setExecMode] = useState<'execute' | 'dry_run'>('execute');
  // ：直开全文——生效版全文主视图
  const [activeText, setActiveText] = useState<string | null>(null);
  const [activeLoading, setActiveLoading] = useState(false);

  const active = versions.find((v) => v.status === 'active') ?? null;

  // 打开面板/生效版变化时拉全文（编辑态不打断）
  useEffect(() => {
    if (!active || editor) return;
    let cancelled = false;
    setActiveLoading(true);
    getConfigVersion(active.id)
      .then((r) => { if (!cancelled) setActiveText(r.data.content); })
      .catch(() => { if (!cancelled) setActiveText(null); })
      .finally(() => { if (!cancelled) setActiveLoading(false); });
    return () => { cancelled = true; };
  }, [active?.id, editor]); // eslint-disable-line react-hooks/exhaustive-deps

  const reload = useCallback(() => {
    setLoading(true);
    listConfigTargetVersions(targetId)
      .then((r) => setVersions(r.data ?? []))
      .catch((e) => setMsg({ ok: false, text: formatOpsApiError(e, t('cmgmt.err.versions')) }))
      .finally(() => setLoading(false));
  }, [targetId, t]);

  useEffect(() => reload(), [reload]);

  const act = async (key: string, label: string, fn: () => Promise<string>, refreshList = true) => {
    setBusy(key);
    setMsg(null);
    setMsgList([]);
    try {
      const text = await fn();
      setMsg({ ok: true, text });
      if (refreshList) reload();
      onChanged();
    } catch (e) {
      setMsg({ ok: false, text: formatOpsApiError(e, label) });
      const fc = failedChecks(e);
      if (fc.length > 0) setMsgList(fc);
    } finally {
      setBusy(null);
    }
  };

  const openEditor = async (mode: EditorMode) => {
    setEditor(mode);
    setView(null);
    setContent('');
    const srcId = mode?.kind === 'edit' ? mode.versionId : mode?.kind === 'new' ? mode.baseId : null;
    if (srcId != null) {
      try {
        const r = await getConfigVersion(srcId);
        setContent(r.data.content);
      } catch (e) {
        setMsg({ ok: false, text: formatOpsApiError(e, t('cmgmt.err.readContent')) });
      }
    }
  };

  const saveDraft = () =>
    act('save', t('cmgmt.err.saveDraft'), async () => {
      if (!editor) return '';
      if (editor.kind === 'edit') {
        const r = await updateConfigDraft(editor.versionId, content);
        return t('cmgmt.draftSaved', { n: r.data.version_no });
      }
      const r = await createConfigDraft(targetId, content, editor.baseId ?? undefined);
      setEditor({ kind: 'edit', versionId: r.data.id });
      return r.created ? t('cmgmt.draftCreated', { n: r.data.version_no }) : t('cmgmt.draftSame', { n: r.data.version_no });
    });

  // 「保存并生效」一键链：存草稿→自动校验（不过停住逐条显错）→差异对比
  // ＋下发确认块（gate4/删除确认/双哈希口径与逐版下发完全一致，不跳步）。
  const saveAndApply = async () => {
    if (!editor) return;
    setBusy('apply');
    setMsg(null);
    setMsgList([]);
    try {
      let savedId: number;
      if (editor.kind === 'edit') {
        const r = await updateConfigDraft(editor.versionId, content);
        savedId = r.data.id;
      } else {
        const r = await createConfigDraft(targetId, content, editor.baseId ?? undefined);
        savedId = r.data.id;
        setEditor({ kind: 'edit', versionId: savedId });
      }
      if (active && savedId === active.id) {
        setMsg({ ok: true, text: t('cmgmt.applySameAsActive') });
        return;
      }
      const vr = await validateConfigVersion(savedId);
      if (!vr.data.ok) {
        setMsgList(vr.data.errors.map((x) => `${x.line != null ? t('cmgmt.valErrLine', { n: x.line }) : ''}${x.field ? t('cmgmt.valErrField', { f: x.field }) : ''}${x.reason}${t('cmgmt.valErrCode', { c: x.code })}`));
        setMsg({ ok: false, text: t('cmgmt.applyValidateFailed', { c: vr.data.errors.length }) });
        return;
      }
      const lv = await listConfigTargetVersions(targetId);
      setVersions(lv.data ?? []);
      const meta = (lv.data ?? []).find((v) => v.id === savedId);
      if (!meta) throw new Error(t('cmgmt.applyMetaMissing'));
      await openView({ kind: 'diff', versionId: savedId });
      setGate4(false);
      setDeletion(false);
      setDispatchFor(meta);
      setMsg({ ok: true, text: t('cmgmt.applyReady', { n: meta.version_no }) });
    } catch (e) {
      setMsg({ ok: false, text: formatOpsApiError(e, t('cmgmt.err.saveDraft')) });
      const fc = failedChecks(e);
      if (fc.length > 0) setMsgList(fc);
    } finally {
      setBusy(null);
    }
  };

  const openView = async (mode: ViewMode) => {
    setView(mode);
    setEditor(null);
    setViewText(null);
    if (!mode) return;
    try {
      if (mode.kind === 'content') {
        const r = await getConfigVersion(mode.versionId);
        setViewText({ content: r.data.content });
        return;
      }
      const after = await getConfigVersion(mode.versionId);
      if (!active) {
        setViewText({ noActive: true, after: after.data.content });
        return;
      }
      const [before, mod] = await Promise.all([getConfigVersion(active.id), configVersionDiff(mode.versionId).catch(() => null)]);
      setViewText({ before: before.data.content, after: after.data.content, modules: mod?.data ?? null });
    } catch (e) {
      setMsg({ ok: false, text: formatOpsApiError(e, t('cmgmt.err.readContent')) });
    }
  };

  const doDispatch = (v: ConfigVersionMetaOut) =>
    act('dispatch', t('cmgmt.err.dispatch'), async () => {
      const r = await dispatchConfigVersion(v.id, {
        content_hash: v.content_hash,
        expected_active_hash: active?.content_hash ?? '',
        gate4_confirm: gate4,
        deletion_confirm: deletion,
        exec_mode: execMode,
      });
      setDispatchFor(null);
      setEditor(null);
      setView(null);
      return t('cmgmt.dispatchResult', { a: r.data.replay ? t('cmgmt.dispatchReplay') : t('cmgmt.dispatchCreated'), id: r.data.order_id, n: v.version_no, m: execMode });
    });

  const diffView = viewText?.before != null && viewText.after != null ? lineDiff(viewText.before, viewText.after) : null;

  return (
    <>
      <SheetHeader>
        <SheetTitle>
          {row.component_key} · {row.host_name}
        </SheetTitle>
        <SheetDescription>
          <code className="break-all">{row.file_path}</code>
        </SheetDescription>
      </SheetHeader>
      <div className="flex-1 space-y-4 overflow-auto px-6 py-4">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="outline" className={toneClass(driftMeta(row.drift_status).tone)}>{driftMeta(row.drift_status).label}</Badge>
          <Badge variant="outline" className={toneClass(healthMeta(row.health, row.health_computed_at).tone)}>
            {t('cmgmt.healthBadge', { s: healthMeta(row.health, row.health_computed_at).label })}
          </Badge>
          <span className="ml-auto flex flex-wrap gap-2">
            <Button size="sm" variant="outline" disabled={!canWrite || busy != null}
              onClick={() => void act('drift', t('cmgmt.err.drift'), async () => {
                const r = await runConfigDriftCheck(targetId);
                return t('cmgmt.driftDone', { s: driftMeta(r.data.result).label, n: r.data.note ? t('cmgmt.noteWrap', { n: r.data.note }) : '' });
              }, false)}>
              {busy === 'drift' ? t('cmgmt.action.reconciling') : t('cmgmt.action.drift')}
            </Button>
            <Button size="sm" variant="outline" disabled={!canWrite || busy != null}
              onClick={() => void act('adopt', t('cmgmt.err.adopt'), async () => {
                const r = await adoptConfigTarget(targetId);
                const no = r.data.version?.version_no;
                return r.data.created ? t('cmgmt.adoptCreated', { n: no ?? '—' }) : t('cmgmt.adoptSame', { n: no ?? '—' });
              })}>
              {busy === 'adopt' ? t('cmgmt.action.fetching') : t('cmgmt.action.adopt')}
            </Button>
            <InfoTip>{t('cmgmt.adoptTip')}</InfoTip>
          </span>
        </div>

        {msg && (
          <Alert variant={msg.ok ? 'success' : 'destructive'}>
            <AlertDescription>
              <span>{msg.text}</span>
              {msgList.length > 0 && (
                <span className="mt-1 flex flex-col text-xs">
                  {msgList.map((m) => <span key={m}>· {m}</span>)}
                </span>
              )}
            </AlertDescription>
          </Alert>
        )}

        {/*  主区：点开即生效版全文；编辑态在此切换，下方版本列表降为次级区 */}
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm font-semibold">{t('cmgmt.main.title')}</span>
            {active ? (
              <>
                <Badge variant="outline" className={toneClass(versionStatusTone(active.status))}>
                  {t('cmgmt.main.activeBadge', { n: active.version_no })}
                </Badge>
                <code className="text-muted-foreground text-xs">{active.content_hash.slice(0, 12)}</code>
              </>
            ) : (
              <span className="text-muted-foreground text-xs">{t('cmgmt.noActive')}</span>
            )}
            {canWrite && active && !editor && (
              <Button size="sm" className="ml-auto" disabled={busy != null}
                onClick={() => void openEditor({ kind: 'new', baseId: active.id })}>
                {t('cmgmt.action.edit')}
              </Button>
            )}
          </div>
          {editor ? (
            <div className="space-y-2 rounded-xl border p-3">
              <div className="flex items-center gap-2 text-sm font-semibold">
                {editor.kind === 'edit' ? t('cmgmt.editor.edit') : editor.baseId != null ? t('cmgmt.editor.newBase') : t('cmgmt.editor.new')}
                <CopyButton text={content} className="ml-auto" />
              </div>
              <Textarea className="min-h-[46vh] font-mono text-xs" value={content} onChange={(e) => setContent(e.target.value)} spellCheck={false} />
              <div className="flex flex-wrap gap-2">
                <Button size="sm" disabled={busy != null || !content.trim()} onClick={() => void saveAndApply()}>
                  {busy === 'apply' ? t('cmgmt.action.applying') : t('cmgmt.action.saveAndApply')}
                </Button>
                <Button size="sm" variant="outline" disabled={busy != null || !content.trim()} onClick={() => void saveDraft()}>
                  {busy === 'save' ? t('cmgmt.action.saving') : t('cmgmt.action.saveDraft')}
                </Button>
                <Button size="sm" variant="ghost" disabled={busy != null} onClick={() => setEditor(null)}>{t('cmgmt.action.close')}</Button>
              </div>
            </div>
          ) : activeLoading ? (
            <p className="text-muted-foreground text-xs">{t('cmgmt.loading')}</p>
          ) : activeText != null ? (
            <NumberedPre text={activeText} />
          ) : active ? (
            <p className="text-muted-foreground text-xs">{t('cmgmt.err.readContent')}</p>
          ) : null}
        </div>

        <div className="space-y-2">
          <div className="flex items-center gap-2">
            <span className="text-sm font-semibold">{t('cmgmt.section.versions')}</span>
            <span className="text-muted-foreground text-xs">{t('cmgmt.versionCount', { n: versions.length })}</span>
            {canWrite && (
              <Button size="sm" variant="outline" className="ml-auto" disabled={busy != null}
                onClick={() => void openEditor({ kind: 'new', baseId: active?.id ?? versions[0]?.id ?? null })}>
                {t('cmgmt.action.newDraft')}
              </Button>
            )}
          </div>
          {loading && <p className="text-muted-foreground text-xs">{t('cmgmt.loading')}</p>}
          {!loading && versions.length === 0 && (
            <EmptyState variant="inline" reason={t('cmgmt.emptyVersions')} dataTime={null} />
          )}
          <div className="divide-y rounded-xl border">
            {versions.map((v) => (
              <div key={v.id} className="flex flex-wrap items-center gap-2 px-3 py-2 text-xs">
                <span className="w-10 font-semibold">v{v.version_no}</span>
                <Badge variant="outline" className={toneClass(versionStatusTone(v.status))}>{VERSION_STATUS_LABEL[v.status] ?? v.status}</Badge>
                <span className="text-muted-foreground">{VERSION_ORIGIN_LABEL[v.origin] ?? v.origin}</span>
                <code className="text-muted-foreground">{v.content_hash.slice(0, 12)}</code>
                <span className="text-muted-foreground">{fmtTime(v.created_at)}</span>
                <span className="ml-auto flex flex-wrap gap-1">
                  <Button size="sm" variant="ghost" onClick={() => void openView({ kind: 'content', versionId: v.id })}>{t('cmgmt.action.view')}</Button>
                  {v.status !== 'active' && (
                    <Button size="sm" variant="ghost" onClick={() => void openView({ kind: 'diff', versionId: v.id })}>
                      <ArrowRightLeft /> {t('cmgmt.action.diffActive')}
                    </Button>
                  )}
                  {canWrite && canEditDraft(v) && (
                    <Button size="sm" variant="ghost" disabled={busy != null} onClick={() => void openEditor({ kind: 'edit', versionId: v.id })}>{t('cmgmt.action.edit')}</Button>
                  )}
                  {canWrite && canDispatch(v) && (
                    <Button size="sm" variant="ghost" disabled={busy != null}
                      onClick={() => void act('validate', t('cmgmt.err.validate'), async () => {
                        const r = await validateConfigVersion(v.id);
                        if (!r.data.ok) {
                          setMsgList(r.data.errors.map((x) => `${x.line != null ? t('cmgmt.valErrLine', { n: x.line }) : ''}${x.field ? t('cmgmt.valErrField', { f: x.field }) : ''}${x.reason}${t('cmgmt.valErrCode', { c: x.code })}`));
                          throw new Error(t('cmgmt.validateFailed', { n: v.version_no, c: r.data.errors.length }));
                        }
                        return t('cmgmt.validateOk', { n: v.version_no });
                      }, false)}>
                      {t('cmgmt.action.validate')}
                    </Button>
                  )}
                  {canWrite && canDispatch(v) && (
                    <Button size="sm" variant="outline" disabled={busy != null} onClick={() => { setDispatchFor(v); setGate4(false); setDeletion(false); }}>{t('cmgmt.action.dispatch')}</Button>
                  )}
                  {canWrite && canAdoptConfirm(v) && (
                    <Button size="sm" variant="outline" disabled={busy != null}
                      onClick={() => void act('adoptc', t('cmgmt.err.confirmAdopt'), async () => {
                        const r = await adoptConfirmConfigVersion(v.id);
                        return t('cmgmt.adoptConfirmed', { n: r.data.version?.version_no ?? v.version_no });
                      })}>
                      {t('cmgmt.action.confirmAdopt')}
                    </Button>
                  )}
                  {canWrite && canRollbackTo(v) && (
                    <Button size="sm" variant="outline" disabled={busy != null}
                      onClick={() => void act('rollback', t('cmgmt.err.rollback'), async () => {
                        const r = await rollbackConfigVersion(v.id);
                        return t('cmgmt.rollbackResult', { a: r.data.replay ? t('cmgmt.rollbackReplay') : t('cmgmt.rollbackCreated'), id: r.data.order_id, n: v.version_no });
                      })}>
                      {t('cmgmt.action.rollbackTo')}
                    </Button>
                  )}
                </span>
              </div>
            ))}
          </div>
        </div>

        {dispatchFor && (
          <div className="space-y-2 rounded-xl border p-3">
            <div className="flex items-center gap-1 text-sm font-semibold">
              {t('cmgmt.dispatchTitle', { n: dispatchFor.version_no })}
              <InfoTip>{t('cmgmt.dispatchTip')}</InfoTip>
            </div>
            <label className="flex items-center gap-2 text-xs">
              <Checkbox checked={gate4} onCheckedChange={(x) => setGate4(x === true)} /> {t('cmgmt.gate4')}
            </label>
            <label className="flex items-center gap-2 text-xs">
              <Checkbox checked={deletion} onCheckedChange={(x) => setDeletion(x === true)} /> {t('cmgmt.deletionConfirm')}
            </label>
            <label className="flex items-center gap-2 text-xs">
              {t('cmgmt.execMode')}
              <select className="border-input bg-background h-8 rounded-lg border px-2 text-xs" value={execMode}
                onChange={(e) => setExecMode(e.target.value as 'execute' | 'dry_run')}>
                <option value="execute">{t('cmgmt.execExecute')}</option>
                <option value="dry_run">{t('cmgmt.execDryRun')}</option>
              </select>
            </label>
            <div className="flex gap-2">
              <Button size="sm" disabled={busy != null} onClick={() => void doDispatch(dispatchFor)}>{busy === 'dispatch' ? t('cmgmt.action.submitting') : t('cmgmt.action.confirmDispatch')}</Button>
              <Button size="sm" variant="ghost" onClick={() => setDispatchFor(null)}>{t('cmgmt.action.cancel')}</Button>
            </div>
          </div>
        )}

        {view && (
          <div className="space-y-2 rounded-xl border p-3">
            <div className="flex items-center gap-2 text-sm font-semibold">
              {view.kind === 'content' ? t('cmgmt.view.content') : t('cmgmt.view.diff')}
              {viewText?.content != null && <CopyButton text={viewText.content} className="ml-auto" />}
              <Button size="sm" variant="ghost" className={viewText?.content != null ? '' : 'ml-auto'} onClick={() => setView(null)}>{t('cmgmt.action.close')}</Button>
            </div>
            {viewText == null && <p className="text-muted-foreground text-xs">{t('cmgmt.loading')}</p>}
            {viewText?.content != null && (
              <pre className="max-h-[60vh] overflow-auto rounded-lg bg-[var(--surface-input)] p-2 text-xs whitespace-pre-wrap">{viewText.content}</pre>
            )}
            {viewText?.noActive && <p className="text-muted-foreground text-xs">{t('cmgmt.noActive')}</p>}
            {viewText?.modules && (viewText.modules.added_modules.length + viewText.modules.removed_modules.length + viewText.modules.changed_modules.length > 0) && (
              <p className="text-xs">
                {t('cmgmt.modulesSummary', { a: viewText.modules.added_modules.join(lang === 'en' ? ', ' : '、') || '—', r: viewText.modules.removed_modules.join(lang === 'en' ? ', ' : '、') || '—', c: viewText.modules.changed_modules.map((m) => m.module).join(lang === 'en' ? ', ' : '、') || '—' })}
              </p>
            )}
            {diffView && (
              <div className="max-h-[60vh] overflow-auto rounded-lg border font-mono text-xs">
                {diffView.lines.map((l, i) => (
                  <div key={i}
                    className={l.kind === 'add' ? 'bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' : l.kind === 'del' ? 'bg-[var(--state-down-bg)] text-[var(--state-down-text)]' : ''}>
                    <span className="inline-block w-4 select-none">{l.kind === 'add' ? '+' : l.kind === 'del' ? '-' : ' '}</span>
                    {l.text}
                  </div>
                ))}
                {diffView.truncated && <div className="text-muted-foreground p-1">{t('cmgmt.diffTruncated')}</div>}
              </div>
            )}
          </div>
        )}
      </div>
    </>
  );
}

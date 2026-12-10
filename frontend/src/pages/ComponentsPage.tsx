// 组件库页：数据全走组件只读 API（/api/components）+ 版本唯一口径（/api/components/:key/versions）。
// 纪律：在库条目逐项与 API 一致（key/tier/optional/category 无自创值）；
// tempo 设计扩展条目显式标注（origin=platform_extension、不在种子清单）；
// pyroscope 已随组件注册升格为完整条目（origin=platform_extension），行内带「扩展」标；
// optional 件带「平台功能不依赖此组件」注记；版本空集如实显形；只呈现不部署。
// 第三轮：类型A 入口聚合页（胶囊标签＋按类别分组卡片网格；列表视图保留完整列与全部操作）。
// 版本管理（task-verstyle VS-1/VS-4）：行内「版本管理」展开 VersionPicker（全平台唯一选择组件），
// 看/改默认版（恰一翻转+审计），对照区随组件自带（官方 releases 比对+入库入口）。
import { useCallback, useEffect, useMemo, useState } from 'react';
import type { ColumnDef } from '@tanstack/react-table';
import { Boxes, LayoutGrid, List } from 'lucide-react';
import {
  listComponents,
  verifyComponentsHealth,
  fmtTime,
  ApiRequestError,
  type ComponentHealthResultOut,
  type ComponentOut,
} from '../api/client';
import { DataTable } from '../components/DataTable';
import { ComponentDetailDrawer } from '../components/ComponentDetailDrawer';
import { StatCardGrid, StatCard } from '../components/StatBlock';
import { VersionPicker } from '../components/VersionPicker';
import { EntryCard, EntryGroup, toneOf, useEntryPrefs } from '../components/EntryGrid';
import { Input } from '@/components/ui/input';
import {
  designExtensionNote,
  type ComponentTableRow,
  type DesignExtensionEntry,
} from '../lib/componentsFilter';
import { collectVerifiableComponentKeys } from '../lib/componentHealth';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useI18n } from '@/i18n';

// 设计扩展注记条目（DESIGN 登记，origin=platform_extension；不在 /api/components 返回中，
// 此处按登记口径静态呈现并显式打标，禁冒充在库条目）。note 为中文登记原文，渲染处经 designExtensionNote 取词。
const DESIGN_EXTENSION_ENTRIES: DesignExtensionEntry[] = [
  { key: 'tempo', display_name: 'Tempo', tier: 'extension', note: '暂未接入平台，部署模板定版后启用' },
];

// 双语（ 件一·7）：TIER_LABEL 由模块级常量改为组件内 tierLabel 函数（渲染期按语言取词）。
const CATEGORIES = ['', 'storage', 'scrape', 'snmp', 'alert', 'log', 'viz', 'probe', 'topology', 'agent_proxy', 'tracing', 'profile'];

export default function ComponentsPage() {
  const { t } = useI18n();
  // 层级名（渲染期取词；未登记的层级原样显示）
  const tierLabel = (k: string) =>
    ({ core: t('comp.tier.core'), standard: t('comp.tier.standard'), optional: t('comp.tier.optional'), extension: t('comp.tier.extension') }[k] ?? k);
  const [rows, setRows] = useState<ComponentOut[]>([]);
  const [total, setTotal] = useState(0);
  const [dataTime, setDataTime] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [category, setCategory] = useState('');
  const [applied, setApplied] = useState('');
  // 版本管理面板（VS-1 第三处：组件管理页看/改默认版；VS-4 改默认入审计）
  const [manageKey, setManageKey] = useState<string | null>(null);
  const [manageValue, setManageValue] = useState<number | null>(null);
  // 批量健康核实状态（调用各组件已定义的 /health / /ready 等探活端点）
  const [verifying, setVerifying] = useState(false);
  const [verifyingKeys, setVerifyingKeys] = useState<Set<string>>(() => new Set());
  const [healthResults, setHealthResults] = useState<Record<string, ComponentHealthResultOut>>({});
  const [verifyError, setVerifyError] = useState<string | null>(null);
  // 组件详情抽屉（点击组件行展开）
  const [detailRow, setDetailRow] = useState<ComponentTableRow | null>(null);
  const [drawerOpen, setDrawerOpen] = useState(false);
  // 类型A 入口聚合（第三轮）：胶囊标签 + 卡片网格 / 列表双视图；收藏与最近使用存 localStorage
  const [view, setView] = useState<'grid' | 'list'>('grid');
  const [gridQuery, setGridQuery] = useState('');
  const prefs = useEntryPrefs('components');

  const touchEntry = prefs.touch;
  const openComponentDrawer = useCallback((row: ComponentTableRow) => {
    setDetailRow(row);
    setDrawerOpen(true);
    touchEntry(row.key);
  }, [touchEntry]);

  const load = useCallback(() => {
    setLoading(true);
    setError(null);
    const q = new URLSearchParams();
    if (category) q.set('category', category);
    q.set('page_size', '50');
    listComponents(q.toString())
      .then((r) => {
        setRows(r.data);
        setTotal(r.total);
        setDataTime(r.data_time);
      })
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, [category, applied]);

  useEffect(() => load(), [load]);

  // 在库条目 + 设计扩展条目并表呈现（扩展条目带显式打标），并按顶部汇总卡选中口径联动过滤
  const allTableData = useMemo<ComponentTableRow[]>(
    () => [...rows, ...DESIGN_EXTENSION_ENTRIES],
    [rows],
  );
  const tableData = allTableData;
  const verifiableKeys = useMemo(
    () => collectVerifiableComponentKeys(tableData),
    [tableData],
  );

  const runBatchVerifyHealth = async () => {
    if (verifying || verifiableKeys.length === 0) return;
    setVerifying(true);
    setVerifyError(null);
    setVerifyingKeys(new Set(verifiableKeys));
    try {
      const resp = await verifyComponentsHealth(verifiableKeys);
      setHealthResults((prev) => {
        const next = { ...prev };
        for (const item of resp.data.results) {
          next[item.component_key] = item;
        }
        return next;
      });
    } catch (e) {
      setVerifyError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setVerifying(false);
      setVerifyingKeys(new Set());
    }
  };

  // 可部署状态（运维口径，由登记事实直算）：部署封锁（产物未登记、从未真部署，
  // 后端口径 deploy_blocked）最优先落「未登记 · 不可部署」；设计扩展=未入库；
  // 有默认版=可部署；有版本无默认=待设默认版；无版本=无版本。内部记账（生效
  // 方式/digest/健康/注记）已撤出主列表、收进详情抽屉（2026-12-09 瘦身补条）。
  const deployableOf = (r: ComponentTableRow): { label: string; cls: string } => {
    const c = r as ComponentOut;
    if (c.deploy_blocked) return { label: t('comp.deployable.blocked'), cls: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]' };
    if (c.origin === undefined) return { label: t('comp.deployable.notInLib'), cls: 'border-[var(--border)] bg-[var(--muted)] text-muted-foreground' };
    if (c.default_version) return { label: t('comp.deployable.ready'), cls: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]' };
    if (c.latest_version) return { label: t('comp.deployable.noDefault'), cls: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]' };
    return { label: t('comp.deployable.noVersion'), cls: 'border-[var(--border)] bg-[var(--muted)] text-muted-foreground' };
  };

  const columns = useMemo<ColumnDef<ComponentTableRow, any>[]>(
    () => [
      {
        id: 'key',
        accessorFn: (r) => r.key,
        header: 'key',
        cell: ({ row }) => (
          <span className="flex flex-wrap items-center gap-1 whitespace-normal">
            <button
              type="button"
              aria-label={t('comp.aria.viewDetail', { key: row.original.key })}
              className="cursor-pointer text-left focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring rounded"
              onClick={(e) => {
                e.stopPropagation();
                openComponentDrawer(row.original);
              }}
            >
              <code className="whitespace-nowrap hover:border-primary/60 transition-colors">{row.original.key}</code>
            </button>
            {row.original.origin === 'platform_extension' && (
              <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] px-1.5 py-0 text-[10px] text-[var(--state-warn-text)]">{t('comp.badge.extension')}</Badge>
            )}
          </span>
        ),
      },
      {
        id: 'display_name',
        accessorFn: (r) => (r as ComponentOut).display_name || (r as ComponentOut).name || r.display_name,
        header: t('comp.col.name'),
        cell: ({ getValue }) => <span className="block max-w-26 whitespace-normal leading-snug">{getValue<string>()}</span>,
      },
      {
        id: 'category',
        accessorFn: (r) => (r as ComponentOut).category ?? '—',
        header: t('comp.col.category'),
      },
      {
        id: 'tier',
        accessorFn: (r) => (r as ComponentOut).tier ?? r.tier,
        header: t('comp.col.tier'),
        cell: ({ row }) => {
          const r = row.original as ComponentOut;
          return (
            <span className="block max-w-16 whitespace-normal leading-snug">
              {tierLabel(r.tier)}
              {r.optional === 1 && <span className="block text-[11px] text-[var(--state-warn-text)]">{t('comp.optionalSuffix')}</span>}
            </span>
          );
        },
      },
      {
        id: 'ports',
        accessorFn: (r) => ((r as ComponentOut).ports ?? []).map((p) => `${p.port}/${p.protocol}`).join(', '),
        header: t('comp.col.ports'),
        cell: ({ getValue }) => (
          <span className="block max-w-24 whitespace-normal leading-snug font-mono text-xs tabular-nums">
            {(getValue<string>() || '') as string || '—'}
          </span>
        ),
      },
      {
        id: 'depends_on',
        accessorFn: (r) => ((r as ComponentOut).depends_on ?? []).join(', '),
        header: t('comp.col.depends'),
        cell: ({ getValue }) => (
          <span className="block max-w-24 whitespace-normal leading-snug text-xs">
            {(getValue<string>() || '') as string || '—'}
          </span>
        ),
      },
      {
        id: 'default_version',
        accessorFn: (r) => (r as ComponentOut).default_version ?? '',
        header: t('comp.col.defaultVersion'),
        cell: ({ row }) => {
          const v = (row.original as ComponentOut).default_version;
          return v ? <span className="font-mono text-xs">{v}</span> : <span className="text-muted-foreground">—</span>;
        },
      },
      {
        id: 'latest_version',
        accessorFn: (r) => (r as ComponentOut).latest_version ?? '',
        header: t('comp.col.latestVersion'),
        cell: ({ row }) => {
          const v = (row.original as ComponentOut).latest_version;
          return v ? <span className="font-mono text-xs">{v}</span> : <span className="text-muted-foreground">—</span>;
        },
      },
      {
        id: 'deployable',
        accessorFn: (r) => deployableOf(r).label,
        header: t('comp.col.deployable'),
        cell: ({ row }) => {
          const d = deployableOf(row.original);
          return <Badge variant="outline" className={d.cls}>{d.label}</Badge>;
        },
      },
      {
        id: 'ops',
        enableSorting: false,
        header: t('comp.col.versionMgmt'),
        cell: ({ row }) => {
          const r = row.original as ComponentOut;
          if (r.origin === undefined) return <span className="text-muted-foreground text-xs" title={t('comp.title.designEntry')}>—</span>;
          return (
            <Button
              variant="outline"
              size="sm"
              className="h-7 px-2 text-xs"
              title={t('comp.versionMgmtTip')}
              onClick={(e) => {
                e.stopPropagation();
                setManageKey(r.key);
                setManageValue(null);
              }}
            >
              {t('comp.versionMgmt')}
            </Button>
          );
        },
      },
    ],
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [openComponentDrawer, t],
  );

  return (
    <div className="flex-1 overflow-auto p-1" data-skeleton="entry-hub">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="text-muted-foreground text-sm">
          {t('comp.summary', { n: total, m: DESIGN_EXTENSION_ENTRIES.length })}
          {dataTime == null ? t('comp.dataTime.none') : fmtTime(dataTime)}
        </p>
        <Select value={category || 'all'} onValueChange={(v) => { setCategory(v === 'all' ? '' : v); setApplied(Date.now().toString()); }}>
          <SelectTrigger size="sm" className="ml-auto w-40"><SelectValue /></SelectTrigger>
          <SelectContent>
            {CATEGORIES.map((c) => (
              <SelectItem key={c || 'all'} value={c || 'all'}>{c || t('comp.category.all')}</SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      <StatCardGrid className="lg:grid-cols-4">
        <StatCard label={t('comp.stat.inLibrary')} value={total} sub={t('comp.stat.deployableSub', { ready: rows.filter((r) => !r.deploy_blocked).length, blocked: rows.filter((r) => r.deploy_blocked).length })} />
        <StatCard
          label={t('comp.stat.categories')}
          value={(() => {
            const counts = new Map<string, number>();
            for (const c of rows) counts.set(c.category || '—', (counts.get(c.category || '—') ?? 0) + 1);
            return counts.size;
          })()}
          sub={(() => {
            const counts = new Map<string, number>();
            for (const c of rows) counts.set(c.category || '—', (counts.get(c.category || '—') ?? 0) + 1);
            return [...counts.entries()].map(([k, n]) => `${k} ${n}`).join(' · ') || undefined;
          })()}
        />
      </StatCardGrid>

      {error && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {verifyError && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{t('comp.err.verify', { err: verifyError })}</AlertDescription>
        </Alert>
      )}
      {manageKey && (
        <Card className="mb-4 gap-3 py-4" data-testid="component-manage-panel">
          <CardHeader className="flex-row items-center justify-between px-6">
            <CardTitle className="text-sm">
              {t('comp.manage.title')}<code>{manageKey}</code>
            </CardTitle>
            <Button variant="ghost" size="sm" onClick={() => { setManageKey(null); setManageValue(null); }}>{t('comp.collapse')}</Button>
          </CardHeader>
          <CardContent className="px-6">
            <VersionPicker
              componentKey={manageKey}
              value={manageValue}
              onChange={(id) => setManageValue(id)}
              canManageDefault
            />
          </CardContent>
        </Card>
      )}

      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="ml-auto flex items-center gap-2">
          {view === 'grid' && (
            <Input
              value={gridQuery}
              onChange={(e) => setGridQuery(e.target.value)}
              placeholder={t('comp.search.placeholder')}
              className="h-9 w-56 rounded-xl"
            />
          )}
          <div className="seg" role="radiogroup" aria-label={t('comp.aria.view')}>
            <button type="button" role="radio" aria-checked={view === 'grid'} onClick={() => setView('grid')} title={t('comp.view.grid')}><LayoutGrid className="size-3.5" /></button>
            <button type="button" role="radio" aria-checked={view === 'list'} onClick={() => setView('list')} title={t('comp.view.list')}><List className="size-3.5" /></button>
          </div>
        </div>
      </div>

      {view === 'grid' && (() => {
        const q = gridQuery.trim().toLowerCase();
        const visible = tableData
          .filter((r) => !q || `${r.key} ${(r as ComponentOut).display_name ?? ''} ${(r as ComponentOut).name ?? ''} ${r.display_name ?? ''}`.toLowerCase().includes(q));
        const groups = new Map<string, ComponentTableRow[]>();
        for (const r of visible) {
          const g = (r as ComponentOut).category ?? (r.tier === 'extension' ? t('comp.group.design') : t('comp.group.other'));
          groups.set(g, [...(groups.get(g) ?? []), r]);
        }
        if (loading) return <p className="text-muted-foreground py-8 text-center text-sm">{t('comp.loading')}</p>;
        if (visible.length === 0) {
          return (
            <div className="module-card text-muted-foreground px-5 py-10 text-center text-sm">
              {t('comp.empty.none')}
            </div>
          );
        }
        return (
          <div className="mb-4 space-y-6" data-testid="components-entry-grid">
            {[...groups.entries()].map(([g, items]) => (
              <EntryGroup key={g} title={g} count={items.length}>
                {items.map((r) => {
                  const c = r as ComponentOut;
                  const isDesign = c.origin === undefined;
                  return (
                    <EntryCard
                      key={r.key}
                      testId={`component-card-${r.key}`}
                      icon={Boxes}
                      tone={toneOf(g)}
                      title={c.display_name || c.name || r.display_name || r.key}
                      badges={
                        <>
                          <span className="type-chip">{tierLabel(c.tier ?? r.tier)}</span>
                          {c.origin === 'platform_extension' && (
                            <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] px-1.5 py-0 text-[10px] text-[var(--state-warn-text)]">{t('comp.badge.extension')}</Badge>
                          )}
                        </>
                      }
                      desc={
                        isDesign
                          ? designExtensionNote((r as unknown as { note: string }).note)
                          : <><code className="text-[11px]">{r.key}</code>{c.optional === 1 ? ` · ${t('comp.note.optional')}` : ''}{c.default_version || c.latest_version ? ` · ${t('comp.card.versions', { d: c.default_version || '—', l: c.latest_version || '—' })}` : ''}</>
                      }
                      extra={(() => {
                        const d = deployableOf(r);
                        return <span className="text-[11px] font-medium text-muted-foreground">{t('comp.col.deployable')} · {d.label}</span>;
                      })()}
                      actions={
                        isDesign ? undefined : (
                          <Button
                            variant="outline"
                            size="sm"
                            className="h-7 px-2 text-xs"
                            title={t('comp.versionMgmtTip')}
                            onClick={() => {
                              setManageKey(r.key);
                              setManageValue(null);
                              prefs.touch(r.key);
                            }}
                          >
                            {t('comp.versionMgmt')}
                          </Button>
                        )
                      }
                      fav={false}
                      hideFav
                      onToggleFav={() => {}}
                      onOpen={() => openComponentDrawer(r)}
                      selected={drawerOpen && detailRow?.key === r.key}
                    />
                  );
                })}
              </EntryGroup>
            ))}
          </div>
        );
      })()}

      {view === 'list' && (
      <DataTable
          className="[&_th]:px-2 [&_td]:px-2"
          columns={columns}
          data={tableData}
          loading={loading}
          error={null}
          searchPlaceholder={t('comp.search.placeholder')}
          emptyMessage={t('comp.empty.none')}
          onRowClick={openComponentDrawer}
          isRowSelected={(r) => drawerOpen && detailRow?.key === r.key}
          getRowId={(r) => r.key}
        />
      )}

      <ComponentDetailDrawer
        row={detailRow}
        open={drawerOpen}
        onOpenChange={setDrawerOpen}
        healthResult={detailRow ? healthResults[detailRow.key] : undefined}
        verifying={detailRow ? verifyingKeys.has(detailRow.key) : false}
        onOpenVersions={(key) => {
          setManageKey(key);
          setManageValue(null);
        }}
        onVerifyHealth={() => void runBatchVerifyHealth()}
      />
    </div>
  );
}

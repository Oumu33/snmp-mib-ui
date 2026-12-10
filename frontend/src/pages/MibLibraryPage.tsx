// MIB 库一级页面（change-017 定版 1：四区同页——品牌分类树 / 包列表 / 文件与解析状态 / OID 树）。
// 品牌受控字典（归属以企业号段核验为准，禁自由文本新建）；两兜底类（标准 MIB / 未归类）固定显形；
// 扫描根登记制 + 两段式入库（扫描=预览+staging 登记，确认=编译入库）；zip 品牌包导入（坏包整包拒绝留痕）。
// 第三轮：类型A 入口聚合页——胶囊标签（全部/收藏/最近使用/常用）+ 品牌胶囊 + 按品牌分组的版本包卡片网格；
// 卡片点击=原「包详情」；启停按钮在卡内；详情/文件/OID 树面板与扫描、导入入口原样保留。
// 页面状态显形态（change-017 定版 1）：空库 / 未归类桶 / 校验未过（缺口明细逐条）/ 待核（文件级 failed）。
import { useCallback, useEffect, useRef, useState } from 'react';
import { DragScrollDiv } from '@/components/DragScroll';
import { CheckCircle2, FileCode2, FolderSearch, Loader2, RefreshCw, Search, Upload, FolderPlus, PackageOpen, XCircle, AlertTriangle } from 'lucide-react';
import {
  MibBrandOut, MibPackageOut, MibFileOut, MibScanRootOut, MibCandidate, MibIngestOutcome, OidTreeNode,
  listMibBrands, listMibPackages, getMibPackage, toggleMibPackage, importMibZip, uploadMibPackage,
  listMibScanRoots, createMibScanRoot, runMibScan, confirmMibScan, getOidTree, fmtTime, ApiRequestError,
} from '../api/client';
import {
  deriveLoosePackageName,
  deriveLooseVendor,
  isZipFileName,
  mapLooseUploadToResult,
  mapZipOutcomeToResult,
  summarizeMibImportBatch,
  type MibImportResultItem,
} from '../lib/mibImport';
import { EntryCard, EntryGroup, PillTabs, toneOf, useEntryPrefs, type EntryTab } from '../components/EntryGrid';
import { InfoTip } from '../components/InfoTip';
import { useI18n } from '../i18n';
import { tr } from '../i18n/tr';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';

// 兜底品牌名双语对照（渲染期经 tr() 求值；中英在调用时取值，不落死字符串）。
const BRAND_NAME_FALLBACK: Record<string, [string, string]> = { standard: ['标准 MIB', 'Standard MIB'], unclassified: ['未归类', 'Unclassified'] };

function brandLabel(key: string, name?: string): string {
  if (name && key !== 'standard' && key !== 'unclassified') return name;
  const pair = BRAND_NAME_FALLBACK[key];
  return pair ? tr(pair[0], pair[1]) : key;
}

function sizeHuman(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(2)} MB`;
}

type Writable = 'yes' | 'viewer';

export default function MibLibraryPage({ role }: { role: string | null }) {
  const { t } = useI18n();
  const writable: Writable = role === 'viewer' ? 'viewer' : 'yes';
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  // ---- 数据面 ----
  const [brands, setBrands] = useState<MibBrandOut[]>([]);
  const [selectedBrand, setSelectedBrand] = useState<string>('ALL');
  const [pkgs, setPkgs] = useState<MibPackageOut[]>([]);
  const [pkgsLoading, setPkgsLoading] = useState(true);
  const [query, setQuery] = useState('');
  const [detail, setDetail] = useState<{ pkg: MibPackageOut; files: MibFileOut[]; manifest_state: string } | null>(null);
  const [tree, setTree] = useState<{ module: string; nodes: OidTreeNode[] } | null>(null);
  const [treeBusy, setTreeBusy] = useState(false);
  const [entryTab, setEntryTab] = useState<EntryTab>('all');
  const prefs = useEntryPrefs('mib-library');

  const loadBrands = useCallback(async () => {
    try {
      const r = await listMibBrands();
      setBrands(r.data);
      setError(null);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    }
  }, []);

  const loadPackages = useCallback(async (brand: string, q: string) => {
    setPkgsLoading(true);
    try {
      const params = new URLSearchParams();
      if (brand !== 'ALL') params.set('brand_key', brand);
      if (q.trim()) params.set('q', q.trim());
      const r = await listMibPackages(params.toString());
      setPkgs(r.data);
      setError(null);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setPkgsLoading(false);
    }
  }, []);

  useEffect(() => { void loadBrands(); }, [loadBrands]);
  useEffect(() => { void loadPackages(selectedBrand, query); }, [selectedBrand, loadPackages]); // 搜索框回车/失焦触发，不逐键打后端

  const openDetail = useCallback(async (id: number) => {
    try {
      const r = await getMibPackage(id);
      setDetail({ pkg: r.data, files: r.files, manifest_state: r.manifest_state });
      setTree(null);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    }
  }, []);

  const openTree = useCallback(async (module: string) => {
    setTreeBusy(true);
    try {
      const r = await getOidTree(module);
      setTree({ module, nodes: r.data.nodes });
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
      setTree(null);
    } finally {
      setTreeBusy(false);
    }
  }, []);

  const doToggle = useCallback(async (p: MibPackageOut) => {
    try {
      await toggleMibPackage(p.id, p.enabled === 1 ? 0 : 1);
      setNotice(p.enabled === 1
        ? t('mib.pkgDisabled', { name: p.name })
        : t('mib.pkgEnabled', { name: p.name }));
      await loadPackages(selectedBrand, query);
      await loadBrands();
      if (detail?.pkg.id === p.id) await openDetail(p.id);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    }
  }, [detail, loadBrands, loadPackages, openDetail, query, selectedBrand]);

  const empty = !pkgsLoading && pkgs.length === 0 && selectedBrand === 'ALL' && !query.trim() && brands.every((b) => b.packages === 0);

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-1" data-skeleton="entry-hub">
      {error && <Alert variant="destructive"><AlertTitle>{t('mib.reqFailed')}</AlertTitle><AlertDescription>{error}</AlertDescription></Alert>}
      {notice && <Alert><AlertTitle>{t('mib.opDone')}</AlertTitle><AlertDescription>{notice}</AlertDescription></Alert>}
      {empty && (
        <Alert>
          <PackageOpen className="size-4" />
          <AlertTitle>{t('mib.empty.title')}</AlertTitle>
          <AlertDescription>
            {t('mib.empty.desc')}
          </AlertDescription>
        </Alert>
      )}

      <div className="flex flex-wrap items-end gap-2">
        <div className="min-w-64 flex-1">
          <Label htmlFor="mib-q">{t('mib.searchLabel')}</Label>
          <div className="flex gap-1">
            <Input id="mib-q" value={query} onChange={(e) => setQuery(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter') void loadPackages(selectedBrand, query); }}
              placeholder={t('mib.searchPh')} />
            <Button variant="outline" size="sm" onClick={() => void loadPackages(selectedBrand, query)}><Search className="size-4" />{t('mib.searchBtn')}</Button>
          </div>
        </div>
        <ScanPanel onDone={async (msg) => { setNotice(msg); await loadPackages(selectedBrand, query); await loadBrands(); }} writable={writable} onError={setError} />
        <MibImportPanel
          writable={writable}
          onRefresh={async () => {
            await loadPackages(selectedBrand, query);
            await loadBrands();
          }}
          onSuccess={(msg) => {
            setError(null);
            setNotice(msg);
          }}
          onFailure={(msg) => {
            setNotice(null);
            setError(msg);
          }}
        />
      </div>

      {/* 品牌分类（L1；两兜底类固定显形）→ 胶囊行 */}
      <div className="flex flex-wrap items-center gap-2">
        <div className="pill-bar" role="tablist" aria-label={t('mib.brandAria')}>
          <BrandRow label={t('mib.brand.all')} count={brands.reduce((s, b) => s + b.packages, 0)} active={selectedBrand === 'ALL'}
            onClick={() => setSelectedBrand('ALL')} />
          {brands.map((b) => (
            <BrandRow key={b.key} label={brandLabel(b.key, b.name)} count={b.packages} active={selectedBrand === b.key}
              onClick={() => setSelectedBrand(b.key)}
              badge={b.key === 'unclassified' ? <Badge variant="destructive" className="px-1 py-0 text-[10px]">{t('mib.brand.unclassified')}</Badge> : undefined}
              sub={b.key === 'standard' || b.fallback ? undefined : (b.enterprises ?? []).map((n) => `·${n}`).join(' ')} />
          ))}
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <PillTabs<EntryTab>
          value={entryTab}
          onChange={setEntryTab}
          options={(['all', 'fav', 'recent', 'frequent'] as EntryTab[]).map((k) => ({
            key: k,
            label: t(`mib.tab.${k}`),
            count: prefs.counts(pkgs.map((p) => String(p.id)))[k],
          }))}
        />
        <Button variant="outline" size="sm" className="ml-auto" onClick={() => void loadPackages(selectedBrand, query)}><RefreshCw className="size-4" />{t('mib.refresh')}</Button>
      </div>

      {/* 区二：版本包（L2）→ 按品牌分组卡片网格；状态与启停徽标 + 详情/启停 */}
      <div className="space-y-6" data-testid="mib-entry-grid">
        {pkgsLoading && <p className="text-muted-foreground p-2 text-sm">{t('mib.loading')}</p>}
        {!pkgsLoading && pkgs.length === 0 && <div className="module-card text-muted-foreground px-5 py-8 text-center text-sm">{t('mib.noneInBrand')}</div>}
        {!pkgsLoading && pkgs.length > 0 && (() => {
          const visible = prefs.filterByTab(pkgs, entryTab, (p) => String(p.id));
          if (visible.length === 0) {
            return <div className="module-card text-muted-foreground px-5 py-8 text-center text-sm">{entryTab === 'fav' ? t('mib.emptyFav') : entryTab === 'recent' ? t('mib.emptyRecent') : t('mib.emptyFrequent')}</div>;
          }
          const groups = new Map<string, MibPackageOut[]>();
          for (const p of visible) groups.set(p.brand_key, [...(groups.get(p.brand_key) ?? []), p]);
          return [...groups.entries()].map(([bk, items]) => (
            <EntryGroup key={bk} title={brandLabel(bk, brands.find((b) => b.key === bk)?.name)} count={items.length}>
              {items.map((p) => (
                <EntryCard
                  key={p.id}
                  testId={`mib-pkg-card-${p.id}`}
                  icon={FileCode2}
                  tone={toneOf(bk)}
                  title={p.name}
                  badges={
                    <>
                      {p.version && <span className="type-chip">{p.version}</span>}
                      {p.compile_status === 'verified'
                        ? <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] px-1 py-0 text-[10px] text-[var(--state-ok-text)]">{t('mib.state.ok')}</Badge>
                        : <Badge variant="destructive" className="px-1 py-0 text-[10px]">{t('mib.state.bad')}</Badge>}
                      {p.enabled === 0 && <Badge variant="outline" className="px-1 py-0 text-[10px]">{t('mib.state.disabled')}</Badge>}
                      {p.brand_key === 'unclassified' && <Badge variant="secondary" className="px-1 py-0 text-[10px]">{t('mib.brand.unclassified')}</Badge>}
                    </>
                  }
                  desc={<>{p.vendor} · {p.origin === 'scan' ? t('mib.origin.scan') : p.origin === 'preset' ? t('mib.origin.preset') : t('mib.origin.upload')} · {p.oid_count ?? 0} OID · {fmtTime(p.created_at)}</>}
                  actions={writable === 'yes' ? (
                    <Button variant="outline" size="sm" className="h-7 px-2 text-xs" onClick={() => void doToggle(p)}>
                      {p.enabled === 1 ? t('mib.action.disable') : t('mib.action.enable')}
                    </Button>
                  ) : undefined}
                  fav={prefs.isFav(String(p.id))}
                  onToggleFav={() => prefs.toggleFav(String(p.id))}
                  onOpen={() => { prefs.touch(String(p.id)); void openDetail(p.id); }}
                  selected={detail?.pkg.id === p.id}
                />
              ))}
            </EntryGroup>
          ));
        })()}
      </div>

      <div className="grid min-h-0 grid-cols-1 gap-3 lg:grid-cols-2">
        {/* 区三+四：文件与解析状态（L3）+ OID 树（L4） */}
        <div className="contents">
          <Card>
            <CardHeader className="pb-2"><CardTitle className="text-sm">{t('mib.detailTitle')}</CardTitle></CardHeader>
            <CardContent className="p-2 pt-0">
              {!detail && <p className="text-muted-foreground p-2 text-sm">{t('mib.noPkgSelected')}</p>}
              {detail && (
                <div className="space-y-2">
                  <div className="text-xs">
                    <span className="font-medium">{detail.pkg.name}</span>
                    {detail.pkg.version ? ` @${detail.pkg.version}` : ''} {t('mib.detailBrand', { b: brandLabel(detail.pkg.brand_key) })}
                    {detail.pkg.brand_key !== 'standard' && detail.pkg.brand_key !== 'unclassified' && t('mib.entVerified')}
                    · manifest{' '}
                    {detail.manifest_state === 'verified' ? <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] px-1 py-0 text-[10px] text-[var(--state-ok-text)]">{t('mib.manifest.ok')}</Badge>
                      : detail.manifest_state === 'mismatch' ? <Badge variant="destructive" className="px-1 py-0 text-[10px]">{t('mib.manifest.mismatch')}</Badge>
                      : <Badge variant="secondary" className="px-1 py-0 text-[10px]">{t('mib.manifest.none')}</Badge>}
                    {detail.pkg.content_hash && <span className="text-muted-foreground"> · sha256 {detail.pkg.content_hash.slice(0, 12)}…</span>}
                  </div>
                  {detail.pkg.compile_status !== 'verified' && detail.pkg.compile_error && (
                    <Alert variant="destructive">
                      <AlertTitle className="text-sm">{t('mib.compileFailTitle')}</AlertTitle>
                      <AlertDescription>
                        <ul className="max-h-40 space-y-1 overflow-y-auto text-[11px]">
                          {detail.pkg.compile_error.map((e, i) => (
                            <li key={i}>{e.file}:{e.line} {e.symbol ? t('mib.errSymbol', { s: e.symbol }) : ''} {e.module ? t('mib.errFrom', { m: e.module }) : ''} —— {e.message}</li>
                          ))}
                        </ul>
                      </AlertDescription>
                    </Alert>
                  )}
                  <div className="space-y-0.5">
                    {detail.files.map((f) => (
                      <div key={f.id} className="rounded border px-2 py-1 text-[11px]">
                        <div className="flex items-center gap-1.5">
                          <span className="font-medium">{f.file_name}</span>
                          {f.parse_status === 'verified' ? <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] px-1 py-0 text-[10px] text-[var(--state-ok-text)]">{t('mib.file.parsed')}</Badge> : <Badge variant="destructive" className="px-1 py-0 text-[10px]">{t('mib.file.pending')}</Badge>}
                          {f.module_name && <span className="text-muted-foreground">{f.module_name}</span>}
                          <span className="text-muted-foreground ml-auto tabular-nums">{sizeHuman(f.size_bytes)} · {f.sha256.slice(0, 8)}…</span>
                        </div>
                        {f.origin_path && <div className="text-muted-foreground mt-0.5">{t('mib.sourcePrefix', { p: f.origin_path })}</div>}
                        {f.error_detail && (
                          <ul className="mt-1 space-y-0.5 text-[var(--state-down-text)]">
                            {f.error_detail.map((e, i) => <li key={i}>{t('mib.errLine', { line: e.line })}{e.symbol ? `${e.symbol} ` : ''}{e.message}</li>)}
                          </ul>
                        )}
                      </div>
                    ))}
                  </div>
                  {detail.pkg.compile_status === 'verified' && detail.files.some((f) => f.module_name) && (
                    <div className="flex flex-wrap gap-1">
                      {detail.files.filter((f) => f.module_name).map((f) => (
                        <Button key={f.id} variant="outline" size="sm" className="h-6 px-2 text-[11px]"
                          onClick={() => void openTree(f.module_name!)}>
                          {t('mib.oidTreeBtn', { m: f.module_name! })}
                        </Button>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </CardContent>
          </Card>
          <Card>
            <CardHeader className="pb-2"><CardTitle className="flex items-center gap-1 text-sm">{t('mib.oidTree')}<InfoTip>{t('mib.treeHint')}</InfoTip></CardTitle></CardHeader>
            <CardContent className="p-2 pt-0">
              {treeBusy && <p className="text-muted-foreground p-2 text-sm">{t('mib.treeBuilding')}</p>}
              {tree && (
                <DragScrollDiv className="max-h-96 overflow-y-auto overflow-x-auto">
                  <table className="w-full text-[11px]">
                    <thead className="bg-card text-muted-foreground sticky top-0 border-b border-border">
                      <tr><th className="py-1 text-left font-medium">OID</th><th className="py-1 text-left font-medium">{t('mib.col.name')}</th><th className="py-1 text-left font-medium">{t('mib.col.type')}</th><th className="py-1 text-left font-medium">{t('mib.col.syntax')}</th><th className="py-1 text-left font-medium">INDEX</th></tr>
                    </thead>
                    <tbody>
                      {tree.nodes.map((n) => (
                        <tr key={n.oid} className="border-t">
                          <td className="font-mono py-0.5">{n.oid}</td>
                          <td className="py-0.5">{n.name}</td>
                          <td className="py-0.5">{n.kind}</td>
                          <td className="py-0.5">{n.syntax}</td>
                          <td className="py-0.5">{n.index?.join(', ')}{n.implied ? '（IMPLIED）' : ''}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </DragScrollDiv>
              )}
            </CardContent>
          </Card>
        </div>
      </div>
    </div>
  );
}

function BrandRow({ label, count, active, onClick, badge, sub }: {
  label: string; count: number; active: boolean; onClick: () => void; badge?: React.ReactNode; sub?: string;
}) {
  return (
    <button type="button" role="tab" aria-selected={active} data-active={active} onClick={onClick} className="pill">
      <span className="truncate">{label}</span>
      {sub && <span className="text-[10px]">{sub}</span>}
      {badge}
      <span className="pill-count">{count}</span>
    </button>
  );
}

// ---- 扫描面板（扫描根登记/列表 + 扫描预览 + 确认入库；两段式 UI 形态）----
function ScanPanel({ onDone, writable, onError }: {
  onDone: (msg: string) => Promise<void>;
  writable: Writable;
  onError: (msg: string | null) => void;
}) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const [roots, setRoots] = useState<MibScanRootOut[]>([]);
  const [path, setPath] = useState('');
  const [label, setLabel] = useState('');
  const [busy, setBusy] = useState(false);
  const [preview, setPreview] = useState<{ rootId: number; candidates: MibCandidate[] } | null>(null);
  const [outcomes, setOutcomes] = useState<MibIngestOutcome[] | null>(null);

  const reloadRoots = useCallback(async () => {
    try {
      const r = await listMibScanRoots();
      setRoots(r.data);
    } catch (e) {
      onError(e instanceof ApiRequestError ? e.message : String(e));
    }
  }, [onError]);

  useEffect(() => { if (open) void reloadRoots(); }, [open, reloadRoots]);

  const register = async () => {
    if (!path.trim() || !label.trim()) return;
    setBusy(true);
    try {
      await createMibScanRoot(path.trim(), label.trim());
      setPath(''); setLabel('');
      await reloadRoots();
      onError(null);
    } catch (e) {
      onError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const scan = async (id: number) => {
    setBusy(true); setOutcomes(null);
    try {
      const r = await runMibScan(id);
      setPreview({ rootId: id, candidates: r.data.candidates });
      onError(null);
    } catch (e) {
      onError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const confirm = async (rootId: number) => {
    setBusy(true);
    try {
      const r = await confirmMibScan(rootId);
      setOutcomes(r.data.outcomes);
      setPreview(null);
      // 终态三分（N-1 修复）：有结果=真实计数；空=明示无候选（不再假成功「0 入库」）；异常走 onError
      if (r.data.outcomes.length === 0) {
        await onDone(t('mib.scan.noneIngested'));
      } else {
        await onDone(t('mib.scan.confirmDone', {
          ok: r.data.outcomes.filter((o) => o.status === 'ingested').length,
          quar: r.data.outcomes.filter((o) => o.status === 'quarantined').length,
        }));
      }
      onError(null);
    } catch (e) {
      onError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  if (writable === 'viewer') return null;
  return (
    <>
      <Button variant="outline" size="sm" onClick={() => setOpen(!open)}><FolderSearch className="size-4" />{t('mib.scan.btn')}</Button>
      {open && (
        <Card className="w-full basis-full">
          <CardHeader className="pb-2"><CardTitle className="text-sm">{t('mib.scan.title')}</CardTitle></CardHeader>
          <CardContent className="space-y-2 text-sm">
            <div className="flex flex-wrap items-end gap-2">
              <div className="min-w-72 flex-1"><Label>{t('mib.scan.pathLabel')}</Label>
                <Input value={path} onChange={(e) => setPath(e.target.value)} placeholder="/data/mibs-library" /></div>
              <div className="min-w-40 flex-1"><Label>{t('mib.scan.nameLabel')}</Label>
                <Input value={label} onChange={(e) => setLabel(e.target.value)} placeholder={t('mib.scan.namePh')} /></div>
              <Button size="sm" disabled={busy} onClick={() => void register()}><FolderPlus className="size-4" />{t('mib.scan.register')}</Button>
            </div>
            <div className="space-y-1">
              {roots.map((r) => (
                <div key={r.id} className="flex items-center gap-2 rounded border px-2 py-1 text-xs">
                  <span className="font-medium">{r.label}</span>
                  <span className="text-muted-foreground flex-1 truncate">{r.path}</span>
                  <span className="text-muted-foreground">{t('mib.lastScan', { t: r.last_scan_at ? fmtTime(r.last_scan_at) : t('mib.neverScanned') })}</span>
                  <Button size="sm" variant="outline" className="h-6 px-2 text-[11px]" disabled={busy} onClick={() => void scan(r.id)}>{t('mib.scan.previewBtn')}</Button>
                  {preview?.rootId === r.id && (
                    <Button size="sm" className="h-6 px-2 text-[11px]" disabled={busy} onClick={() => void confirm(r.id)}>{t('mib.scan.confirmBtn')}</Button>
                  )}
                </div>
              ))}
              {roots.length === 0 && <p className="text-muted-foreground text-xs">{t('mib.scan.noRoots')}</p>}
            </div>
            {preview && (
              <div className="space-y-1">
                <p className="text-xs font-medium">{t('mib.scan.previewCount', { n: preview.candidates.length })}</p>
                <div className="max-h-48 space-y-0.5 overflow-y-auto">
                  {preview.candidates.map((c) => (
                    <div key={c.id} className="flex items-center gap-1.5 rounded border px-2 py-0.5 text-[11px]">
                      <Badge variant={c.diff === 'new' ? 'default' : c.diff === 'changed' ? 'secondary' : c.diff === 'conflict' ? 'destructive' : 'outline'} className="px-1 py-0 text-[10px]">{c.diff}</Badge>
                      <span className="font-medium">{c.name}</span>
                      {c.version && <span className="text-muted-foreground">@{c.version}</span>}
                      <span className="text-muted-foreground">{t('mib.scan.candBrand', { b: brandLabel(c.brand_key), n: c.files.length })}</span>
                      {c.diff_note && <span className="text-muted-foreground flex-1 truncate">{c.diff_note}</span>}
                    </div>
                  ))}
                </div>
              </div>
            )}
            {outcomes && (
              <div className="space-y-1">
                <p className="text-xs font-medium">{t('mib.scan.resultsTitle')}</p>
                <div className="max-h-48 space-y-0.5 overflow-y-auto">
                  {outcomes.map((o) => (
                    <div key={o.key} className="rounded border px-2 py-0.5 text-[11px]">
                      <Badge variant={o.status === 'ingested' ? 'default' : o.status === 'quarantined' ? 'destructive' : 'secondary'} className="mr-1 px-1 py-0 text-[10px]">{o.status}</Badge>
                      <span className="font-medium">{o.name}</span>{o.used_version ? ` @${o.used_version}` : ''}
                      {o.note && <span className="text-muted-foreground"> — {o.note}</span>}
                    </div>
                  ))}
                </div>
              </div>
            )}
          </CardContent>
        </Card>
      )}
    </>
  );
}

// ---- MIB 文件与 zip 品牌包批量导入面板（支持多选逐个提交 + 实时进度 + 逐文件结果明细） ----
function MibImportPanel({
  writable,
  onRefresh,
  onSuccess,
  onFailure,
}: {
  writable: Writable;
  onRefresh: () => Promise<void>;
  onSuccess: (msg: string) => void;
  onFailure: (msg: string) => void;
}) {
  const [files, setFiles] = useState<File[]>([]);
  const [name, setName] = useState('');
  const [version, setVersion] = useState('');
  const [brand, setBrand] = useState('');
  const [busy, setBusy] = useState(false);
  const [currentIdx, setCurrentIdx] = useState<number>(-1);
  const [results, setResults] = useState<MibImportResultItem[]>([]);
  const inputRef = useRef<HTMLInputElement>(null);
  const { t } = useI18n();

  if (writable === 'viewer') return null;

  const onSelectFiles = (fileList: FileList | null) => {
    const picked = fileList ? Array.from(fileList) : [];
    setFiles(picked);
    if (picked.length > 0) {
      setResults(
        picked.map((f, idx) => ({
          id: `${idx}-${f.name}-${f.size}`,
          fileName: f.name,
          fileSize: f.size,
          kind: isZipFileName(f.name) ? 'zip' : 'mib_file',
          status: 'pending',
        })),
      );
    } else {
      setResults([]);
    }
    setCurrentIdx(-1);
  };

  const submit = async () => {
    if (files.length === 0 || busy) return;
    setBusy(true);
    const items: MibImportResultItem[] = files.map((f, idx) => ({
      id: `${idx}-${f.name}-${f.size}`,
      fileName: f.name,
      fileSize: f.size,
      kind: isZipFileName(f.name) ? 'zip' : 'mib_file',
      status: 'pending',
    }));
    setResults([...items]);

    for (let i = 0; i < files.length; i++) {
      const f = files[i];
      setCurrentIdx(i);
      items[i] = { ...items[i], status: 'uploading', reason: undefined };
      setResults([...items]);

      try {
        if (isZipFileName(f.name)) {
          const resp = await importMibZip({
            file: f,
            name: files.length === 1 && name.trim() ? name.trim() : undefined,
            version: version.trim() || undefined,
            brand: brand.trim() || undefined,
          });
          items[i] = mapZipOutcomeToResult(items[i], resp.data);
        } else {
          const pkgName = deriveLoosePackageName(f.name, name, files.length);
          const vendor = deriveLooseVendor(brand);
          const resp = await uploadMibPackage({
            vendor,
            name: pkgName,
            version: version.trim() || undefined,
            files: [f],
          });
          items[i] = mapLooseUploadToResult(items[i], resp);
        }
      } catch (e: unknown) {
        const msg = e instanceof ApiRequestError ? e.message : e instanceof Error ? e.message : String(e);
        items[i] = {
          ...items[i],
          status: 'failed',
          reason: msg || t('mib.import.reqFailed'),
        };
      }
      setResults([...items]);
    }

    setCurrentIdx(-1);
    setBusy(false);
    setFiles([]);
    if (inputRef.current) inputRef.current.value = '';

    await onRefresh();

    const summary = summarizeMibImportBatch(items);
    if (summary.failed > 0) {
      onFailure(
        summary.succeeded > 0
          ? t('mib.import.partialFail', { total: summary.total, ok: summary.succeeded, skip: summary.skipped, fail: summary.failed })
          : summary.skipped > 0
            ? t('mib.import.allFailSkip', { total: summary.total, fail: summary.failed, skip: summary.skipped })
            : t('mib.import.allFail', { total: summary.total, fail: summary.failed }),
      );
    } else if (summary.succeeded > 0) {
      onSuccess(
        summary.skipped > 0
          ? t('mib.import.doneSkip', { total: summary.total, ok: summary.succeeded, skip: summary.skipped })
          : t('mib.import.done', { total: summary.total, ok: summary.succeeded }),
      );
    } else {
      onFailure(t('mib.import.nothing', { total: summary.total, skip: summary.skipped }));
    }
  };

  const summary = summarizeMibImportBatch(results);
  const currentFile = currentIdx >= 0 && currentIdx < results.length ? results[currentIdx] : null;

  return (
    <>
      <div className="flex flex-wrap items-end gap-2">
        <div className="flex flex-col gap-1">
          <Label htmlFor="mib-import-files" className="text-xs">
            {t('mib.import.filesLabel')}
          </Label>
          <Input
            ref={inputRef}
            id="mib-import-files"
            type="file"
            multiple
            accept=".mib,.my,.txt,.smi,.zip"
            disabled={busy}
            className="h-8 w-64 py-1 text-xs"
            onChange={(e) => onSelectFiles(e.target.files)}
          />
        </div>
        <div className="flex w-36 flex-col gap-1">
          <Label htmlFor="mib-import-name" className="text-xs">
            {files.length > 1 ? t('mib.import.nameLabelMulti') : t('mib.import.nameLabel')}
          </Label>
          <Input
            id="mib-import-name"
            className="h-8"
            value={name}
            disabled={busy || files.length > 1}
            placeholder={files.length > 1 ? t('mib.import.namePhMulti') : t('mib.import.namePh')}
            onChange={(e) => setName(e.target.value)}
          />
        </div>
        <div className="flex w-28 flex-col gap-1">
          <Label htmlFor="mib-import-version" className="text-xs">
            {t('mib.import.verLabel')}
          </Label>
          <Input
            id="mib-import-version"
            className="h-8"
            value={version}
            disabled={busy}
            placeholder={t('mib.import.verPh')}
            onChange={(e) => setVersion(e.target.value)}
          />
        </div>
        <div className="flex w-36 flex-col gap-1">
          <Label htmlFor="mib-import-brand" className="text-xs">
            {t('mib.import.brandLabel')}
          </Label>
          <Input
            id="mib-import-brand"
            className="h-8"
            value={brand}
            disabled={busy}
            placeholder={t('mib.import.brandPh')}
            onChange={(e) => setBrand(e.target.value)}
          />
        </div>
        <Button size="sm" disabled={busy || files.length === 0} onClick={() => void submit()}>
          {busy ? <Loader2 className="size-4 animate-spin" /> : <Upload className="size-4" />}
          {busy ? t('mib.import.busy', { done: summary.done, total: summary.total }) : files.length > 0 ? t('mib.import.btnN', { n: files.length }) : t('mib.import.btn')}
        </Button>
      </div>

      {results.length > 0 && (
        <Card className="w-full basis-full gap-2 py-3" data-testid="mib-import-results">
          <CardHeader className="flex-row flex-wrap items-center justify-between gap-2 pb-1">
            <CardTitle className="flex items-center gap-2 text-sm">
              <span>{busy ? t('mib.import.progressTitle') : t('mib.import.resultsTitle')}</span>
              <span className="text-muted-foreground text-xs font-normal tabular-nums">
                {t('mib.import.doneCount', { done: summary.done, total: summary.total, pct: summary.percent })}
                {summary.succeeded > 0 && t('mib.import.sumOk', { n: summary.succeeded })}
                {summary.skipped > 0 && t('mib.import.sumSkip', { n: summary.skipped })}
                {summary.failed > 0 && t('mib.import.sumFail', { n: summary.failed })}
              </span>
            </CardTitle>
            <div className="flex items-center gap-2 text-[11px] text-muted-foreground">
              {!busy && (
                <Button variant="ghost" size="sm" className="h-6 px-2 text-xs" onClick={() => setResults([])}>
                  {t('mib.import.collapse')}
                </Button>
              )}
            </div>
          </CardHeader>
          <CardContent className="space-y-2 pt-0">
            <div className="space-y-1">
              <div className="bg-muted h-1.5 w-full overflow-hidden rounded-full">
                <div
                  className={`h-full transition-all duration-200 ${summary.failed > 0 && !busy ? 'bg-[var(--state-down)]' : 'bg-primary'}`}
                  style={{
                    width: `${busy && summary.percent === 0 ? 5 : summary.percent}%`,
                  }}
                />
              </div>
              {busy && currentFile && (
                <p className="text-muted-foreground text-xs tabular-nums">
                  {t('mib.import.uploadingLine', { cur: currentIdx + 1, total: summary.total, name: currentFile.fileName })}
                </p>
              )}
            </div>

            <div className="max-h-56 space-y-1 overflow-y-auto">
              {results.map((item) => (
                <div
                  key={item.id}
                  className="border-border bg-background/40 flex flex-wrap items-center gap-2 rounded-xl border px-2.5 py-1.5 text-xs"
                >
                  {item.status === 'success' && <CheckCircle2 className="size-3.5 shrink-0 text-[var(--state-ok-text)]" />}
                  {item.status === 'failed' && <XCircle className="size-3.5 shrink-0 text-[var(--state-down-text)]" />}
                  {item.status === 'skipped' && <AlertTriangle className="size-3.5 shrink-0 text-[var(--state-warn-text)]" />}
                  {item.status === 'uploading' && <Loader2 className="size-3.5 shrink-0 animate-spin text-[var(--accent-text)]" />}
                  {item.status === 'pending' && <span className="bg-[var(--state-unknown)] size-2 shrink-0 rounded-full" />}

                  <span className="font-medium text-foreground">{item.fileName}</span>
                  <span className="text-muted-foreground tabular-nums">{sizeHuman(item.fileSize)}</span>
                  <Badge variant="outline" className="px-1.5 py-0 text-[10px]">
                    {item.kind === 'zip' ? t('mib.import.kindZip') : t('mib.import.kindMib')}
                  </Badge>

                  {item.status === 'success' && (
                    <Badge
                      variant="outline"
                      className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] px-1.5 py-0 text-[10px] text-[var(--state-ok-text)]"
                    >
                      {t('mib.import.stSuccess')}
                    </Badge>
                  )}
                  {item.status === 'failed' && (
                    <Badge
                      variant="outline"
                      className="border-[var(--state-down-border)] bg-[var(--state-down-bg)] px-1.5 py-0 text-[10px] text-[var(--state-down-text)]"
                    >
                      {t('mib.import.stFailed')}
                    </Badge>
                  )}
                  {item.status === 'skipped' && (
                    <Badge
                      variant="outline"
                      className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] px-1.5 py-0 text-[10px] text-[var(--state-warn-text)]"
                    >
                      {t('mib.import.stSkipped')}
                    </Badge>
                  )}
                  {item.status === 'uploading' && (
                    <Badge
                      variant="outline"
                      className="border-primary/40 bg-primary/15 px-1.5 py-0 text-[10px] text-[var(--accent-text)]"
                    >
                      {t('mib.import.stUploading')}
                    </Badge>
                  )}
                  {item.status === 'pending' && (
                    <Badge
                      variant="outline"
                      className="border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] px-1.5 py-0 text-[10px] text-[var(--state-unknown-text)]"
                    >
                      {t('mib.import.stPending')}
                    </Badge>
                  )}

                  {item.packageName && (
                    <span className="text-muted-foreground">
                      {t('mib.import.pkgPrefix')} <code>{item.packageName}</code>
                      {item.brandKey ? ` · ${brandLabel(item.brandKey)}` : ''}
                      {typeof item.oidCount === 'number' ? ` · ${item.oidCount} OID` : ''}
                    </span>
                  )}

                  {item.reason && (
                    <span
                      className={
                        item.status === 'failed'
                          ? 'min-w-48 flex-1 break-all text-[var(--state-down-text)]'
                          : item.status === 'skipped'
                            ? 'min-w-48 flex-1 break-all text-[var(--state-warn-text)]'
                            : 'text-muted-foreground min-w-48 flex-1 break-all'
                      }
                    >
                      {item.reason}
                    </span>
                  )}
                </div>
              ))}
            </div>
          </CardContent>
        </Card>
      )}
    </>
  );
}


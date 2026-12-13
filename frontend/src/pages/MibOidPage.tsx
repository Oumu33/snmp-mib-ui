// MIB 包管理 + OID 树浏览与单点实测。
// 数据只来自真 API；失败包如实呈现逐条编译明细（文件/行/缺哪个 IMPORTS/哪个 TC），失败包对树不可见；
// 树面黑名单标记=后端预言机投影；「实测」走设备档案凭据（禁手填），黑名单 OID 后端拦截。
import { InfoTip } from '../components/InfoTip';
import MibDeepPanel from '../components/MibDeepPanel';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { RefreshCw, Upload } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  MibPackageOut, OidModuleRow, OidTreeNode, OIDTestOut, DeviceOut,
  listMibPackages, uploadMibPackage, listOidModules, getOidTree, oidTest, listDevices, fmtTime, ApiRequestError,
} from '../api/client';
import { DataTable } from '../components/DataTable';
import { useI18n } from '../i18n';
import { tr } from '../i18n/tr';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

// 节点类型双语对照（渲染期经 tr() 求值，不落死字符串）；identity 本身语言中立，未命中原样返回。
const KIND_LABEL: Record<string, [string, string]> = {
  scalar: ['标量', 'scalar'], table: ['表', 'table'], row: ['行', 'row'], column: ['列', 'column'],
  notification: ['通知', 'notification'], group: ['组', 'group'], compliance: ['合规', 'compliance'],
  capabilities: ['能力', 'capabilities'], node: ['节点', 'node'],
};

function kindLabel(kind: string): string {
  const pair = KIND_LABEL[kind];
  return pair ? tr(pair[0], pair[1]) : kind;
}

export default function MibOidPage({ role }: { role: string | null }) {
  const { t, lang } = useI18n();
  const readOnly = role === 'viewer';
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [packages, setPackages] = useState<MibPackageOut[]>([]);
  const [pkgsLoading, setPkgsLoading] = useState(true);
  const [expandedPkgs, setExpandedPkgs] = useState<Set<number>>(new Set());

  const loadPackages = useCallback(async () => {
    setPkgsLoading(true);
    try {
      const r = await listMibPackages();
      setPackages(r.data);
      setError(null);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setPkgsLoading(false);
    }
  }, []);

  useEffect(() => { void loadPackages(); }, [loadPackages]);

  // ---- 上传表单 ----
  const [upForm, setUpForm] = useState<{ vendor: string; name: string; version: string; source: string; models: string; firmware: string; files: FileList | null }>(
    { vendor: '', name: '', version: '', source: '', models: '', firmware: '', files: null });
  const [fileInputKey, setFileInputKey] = useState(0);
  const [upBusy, setUpBusy] = useState(false);
  const [lastReport, setLastReport] = useState<{ name: string; verified: boolean; errors: MibPackageOut['compile_error']; modules: string[] } | null>(null);

  const submitUpload = async () => {
    if (!upForm.vendor.trim() || !upForm.name.trim() || !upForm.files?.length) return;
    setUpBusy(true);
    setError(null);
    setNotice(null);
    try {
      const out = await uploadMibPackage({
        vendor: upForm.vendor.trim(), name: upForm.name.trim(), version: upForm.version.trim() || undefined,
        source: upForm.source.trim() || undefined, applicable_models: upForm.models.trim() || undefined,
        applicable_firmware: upForm.firmware.trim() || undefined, files: upForm.files,
      });
      setLastReport({ name: out.data.name, verified: out.data.compile_status === 'verified', errors: out.data.compile_error, modules: out.compile?.modules ?? [] });
      setNotice(out.data.compile_status === 'verified'
        ? t('mibo.upOk', { name: out.data.name, n: String(out.data.oid_count) })
        : t('mibo.upFail', { name: out.data.name }));
      setUpForm({ vendor: '', name: '', version: '', source: '', models: '', firmware: '', files: null });
      setFileInputKey((k) => k + 1);
      await loadPackages();
    } catch (e) {
      setError(t('mibo.upErr', { msg: e instanceof ApiRequestError ? e.message : String(e) }));
    } finally {
      setUpBusy(false);
    }
  };

  // ---- OID 树 ----
  const [modules, setModules] = useState<OidModuleRow[]>([]);
  const [devices, setDevices] = useState<DeviceOut[]>([]);
  // 全局搜索深链入口（task-h2-search）：/mib?module=<名> 直达对应模块；无参数保持 IF-MIB 默认。
  const [searchParams] = useSearchParams();
  const [moduleName, setModuleName] = useState(() => searchParams.get('module') || 'IF-MIB');
  useEffect(() => {
    const m = searchParams.get('module');
    if (m) setModuleName(m);
  }, [searchParams]);
  const [treeDevice, setTreeDevice] = useState<number | null>(null);
  const [nodes, setNodes] = useState<OidTreeNode[] | null>(null);
  const [treeLoading, setTreeLoading] = useState(false);
  const [testResult, setTestResult] = useState<Record<string, { out: OIDTestOut; error?: string }>>({});
  const [testBusy, setTestBusy] = useState<string | null>(null);

  useEffect(() => {
    listOidModules()
      .then((r) => setModules(r.data.modules ?? []))
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)));
    listDevices().then((r) => {
      setDevices(r.data);
      const target = r.data.find((d) => d.credential_id != null);
      if (target) setTreeDevice(target.id);
    }).catch(() => null);
  }, []);

  const loadTree = useCallback(async () => {
    if (!moduleName) return;
    setTreeLoading(true);
    setTestResult({});
    try {
      const r = await getOidTree(moduleName, treeDevice ?? undefined);
      setNodes(r.data.nodes);
      setError(null);
    } catch (e) {
      setNodes(null);
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setTreeLoading(false);
    }
  }, [moduleName, treeDevice]);

  useEffect(() => { void loadTree(); }, [loadTree]);

  const doTest = async (node: OidTreeNode) => {
    if (treeDevice == null) return;
    const key = node.oid;
    setTestBusy(key);
    try {
      const walk = node.kind === 'table' || node.kind === 'row' || node.kind === 'column';
      const r = await oidTest(treeDevice, node.oid, walk, 20);
      setTestResult((m) => ({ ...m, [key]: { out: r.data } }));
    } catch (e) {
      setTestResult((m) => ({ ...m, [key]: { out: null as unknown as OIDTestOut, error: e instanceof ApiRequestError ? e.message : String(e) } }));
    } finally {
      setTestBusy(null);
    }
  };

  const dev = devices.find((d) => d.id === treeDevice);

  const pkgColumns: ColumnDef<MibPackageOut, any>[] = [
    { accessorKey: 'id', header: 'ID' },
    { accessorKey: 'name', header: 'name', cell: ({ getValue }) => <span className="block max-w-[140px] whitespace-normal break-words font-medium">{getValue<string>()}</span> },
    { accessorKey: 'vendor', header: 'vendor' },
    { accessorKey: 'version', header: 'version', cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
    {
      accessorKey: 'compile_status',
      header: t('mibo.col.compileStatus'),
      cell: ({ getValue }) =>
        getValue<string>() === 'verified' ? (
          <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">verified</Badge>
        ) : (
          <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">{t('mibo.col.compileBad')}</Badge>
        ),
    },
    { accessorKey: 'oid_count', header: t('mibo.col.objects'), cell: ({ getValue }) => (getValue<number>() == null ? '—' : getValue<number>()) },
    {
      accessorKey: 'source',
      header: t('mibo.col.source'),
      cell: ({ getValue }) => <span className="block max-w-[160px] whitespace-normal break-words text-xs">{(getValue<string>() || '') as string || '—'}</span>,
    },
    {
      accessorKey: 'applicable_models',
      header: t('mibo.col.models'),
      cell: ({ getValue }) => <span className="block max-w-[150px] whitespace-normal break-words text-xs">{(getValue<string>() || '') as string || '—'}</span>,
    },
    { accessorKey: 'created_at', header: t('mibo.col.registered'), cell: ({ getValue }) => <span className="whitespace-normal text-xs">{fmtTime(getValue<number>())}</span> },
    {
      id: 'detail',
      header: t('mibo.col.detail'),
      enableSorting: false,
      cell: ({ row }) =>
        row.original.compile_error ? (
          <Button
            variant="outline"
            size="sm"
            onClick={() =>
              setExpandedPkgs((prev) => {
                const next = new Set(prev);
                if (next.has(row.original.id)) next.delete(row.original.id);
                else next.add(row.original.id);
                return next;
              })
            }
          >
            {expandedPkgs.has(row.original.id) ? t('mibo.collapse') : t('mibo.failDetail', { n: row.original.compile_error.length })}
          </Button>
        ) : (
          '—'
        ),
    },
  ];

  const treeColumns = useMemo<ColumnDef<OidTreeNode, any>[]>(() => {
    const cols: ColumnDef<OidTreeNode, any>[] = [
      { accessorKey: 'oid', header: 'OID', cell: ({ getValue }) => <span className="text-muted-foreground block max-w-[150px] whitespace-normal break-all text-xs">{getValue<string>()}</span> },
      { accessorKey: 'name', header: t('mibo.col.name'), cell: ({ getValue }) => <span className="block max-w-[150px] whitespace-normal break-words font-medium">{getValue<string>()}</span> },
      { accessorKey: 'kind', header: t('mibo.col.type'), cell: ({ getValue }) => kindLabel(getValue<string>()) },
      {
        id: 'syntax',
        accessorFn: (n) => (n.syntax || '') + (n.unit ? `（${n.unit}）` : ''),
        header: t('mibo.col.syntax'),
        cell: ({ getValue }) => <span className="block max-w-[160px] whitespace-normal break-words text-xs">{(getValue<string>() || '') as string || '—'}</span>,
      },
      {
        id: 'index',
        accessorFn: (n) => (n.index ? n.index.join('，') + (n.implied ? '（IMPLIED）' : '') : ''),
        header: 'INDEX',
        cell: ({ getValue }) => <span className="block max-w-[130px] whitespace-normal break-words text-xs">{(getValue<string>() || '') as string || '—'}</span>,
      },
      {
        id: 'enum',
        accessorFn: (n) => (n.enum ? Object.entries(n.enum).map(([v, k]) => `${v}=${k}`).join('，') : (n.ranges || '')),
        header: t('mibo.col.enum'),
        cell: ({ getValue }) => <span className="block max-w-[160px] whitespace-normal break-words text-xs">{(getValue<string>() || '') as string || '—'}</span>,
      },
      {
        id: 'flags',
        header: t('mibo.col.flags'),
        enableSorting: false,
        cell: ({ row }) => (
          <span className="flex flex-wrap gap-1">
            {row.original.blacklist && (
              <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]" title={row.original.blacklist}>{t('mibo.flag.blacklist')}</Badge>
            )}
            {row.original.selected && (
              <Badge
                variant="outline"
                className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]"
                title={t('mibo.flag.selectedTitle', { src: row.original.selection_source ?? '—', verify: row.original.selection_verify ?? '—' })}
              >
                {t('mibo.flag.selected')}
              </Badge>
            )}
          </span>
        ),
      },
    ];
    if (treeDevice != null && !readOnly) {
      cols.push({
        id: 'test',
        header: t('mibo.col.test'),
        enableSorting: false,
        cell: ({ row }) => {
          const n = row.original;
          const tr = testResult[n.oid];
          return (
            <div className="flex items-start gap-2">
              <Button
                variant="outline"
                size="sm"
                disabled={testBusy === n.oid}
                onClick={() => doTest(n)}
              >
                {testBusy === n.oid ? t('mibo.testing') : n.kind === 'table' || n.kind === 'row' || n.kind === 'column' ? 'walk' : 'GET'}
              </Button>
              {tr && <TestNote tr={tr} />}
            </div>
          );
        },
      });
    }
    return cols;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [treeDevice, readOnly, testResult, testBusy]);

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      {readOnly && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{t('mibo.readonly')}</AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {notice && (
        <Alert variant="success" className="mb-4">
          <AlertTitle>{t('mibo.opOk')}</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}

      <MibDeepPanel />

      <Card className="mb-4 gap-3 py-4">
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="text-sm">{t('mibo.registryTitle')}</CardTitle>
          <Button variant="outline" size="sm" disabled={pkgsLoading} onClick={() => void loadPackages()}>
            <RefreshCw className={pkgsLoading ? 'animate-spin' : ''} /> {t('mib.refresh')}
          </Button>
        </CardHeader>
        <CardContent>
          <DataTable<MibPackageOut>
            columns={pkgColumns}
            data={packages}
            loading={pkgsLoading}
            error={null}
            getRowId={(p) => String(p.id)}
            searchPlaceholder={t('mibo.searchPkgs')}
            emptyMessage={t('mibo.emptyPkgs')}
            expandedContent={(p) =>
              p.compile_error ? (
                <DataTable
                  columns={[
                    { accessorKey: 'check', header: t('mibo.col.check') },
                    { accessorKey: 'file', header: t('mibo.col.file') },
                    { accessorKey: 'line', header: t('mibo.col.line'), cell: ({ getValue }) => (getValue<number>() || '—') as unknown as string },
                    { id: 'symbol', accessorFn: (e) => [e.symbol, e.module].filter(Boolean).join(' @ ') || '—', header: t('mibo.col.symbol') },
                    { accessorKey: 'message', header: t('mibo.col.message'), cell: ({ getValue }) => <span className="block max-w-lg whitespace-normal text-xs">{getValue<string>()}</span> },
                  ]}
                  data={p.compile_error}
                  error={null}
                  emptyMessage="—"
                />
              ) : (
                <span className="text-muted-foreground text-sm">{t('mibo.noCompileErr')}</span>
              )
            }
            isExpanded={(p) => expandedPkgs.has(p.id)}
          />
        </CardContent>
      </Card>

      {!readOnly && (
        <Card className="mb-4 gap-4 px-5 py-4">
          <CardTitle className="text-sm">{t('mibo.uploadTitle')}</CardTitle>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>vendor *</Label>
              <Input value={upForm.vendor} onChange={(e) => setUpForm({ ...upForm, vendor: e.target.value })} className="w-28" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>name *</Label>
              <Input value={upForm.name} onChange={(e) => setUpForm({ ...upForm, name: e.target.value })} className="w-40" placeholder={t('mibo.f.namePh')} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>version</Label>
              <Input value={upForm.version} onChange={(e) => setUpForm({ ...upForm, version: e.target.value })} className="w-24" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('mibo.f.source')}</Label>
              <Input value={upForm.source} onChange={(e) => setUpForm({ ...upForm, source: e.target.value })} className="w-44" placeholder={t('mibo.f.sourcePh')} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('mibo.col.models')}</Label>
              <Input value={upForm.models} onChange={(e) => setUpForm({ ...upForm, models: e.target.value })} className="w-28" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('mibo.f.firmware')}</Label>
              <Input value={upForm.firmware} onChange={(e) => setUpForm({ ...upForm, firmware: e.target.value })} className="w-28" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('mibo.f.files')}</Label>
              <Input
                key={fileInputKey}
                type="file"
                multiple
                accept=".txt,.mib,.my,.mi2"
                onChange={(e) => setUpForm({ ...upForm, files: e.target.files })}
                className="w-64"
              />
            </div>
            <Button disabled={upBusy || !upForm.vendor.trim() || !upForm.name.trim() || !upForm.files?.length} onClick={submitUpload}>
              <Upload /> {upBusy ? t('mibo.uploading') : t('mibo.uploadBtn')}
            </Button>
          </div>
          {lastReport && (
            <div className="text-muted-foreground space-y-1 text-xs">
              <p>
                {t('mibo.lastRun', { name: lastReport.name, result: lastReport.verified ? t('mibo.pass3') : t('mibo.failCheck') })}
                {lastReport.modules.length > 0 && <>{t('mibo.modulesOf', { m: lastReport.modules.join(lang === 'en' ? ', ' : '、') })}</>}
              </p>
              {lastReport.errors && lastReport.errors.length > 0 && (
                <ul className="list-disc pl-5">
                  {lastReport.errors.map((e, i) => (
                    <li key={i}>
                      [{e.check}] {e.file}:{e.line} {e.symbol ? t('mib.errSymbol', { s: e.symbol }) : ''}{e.module ? t('mibo.errShouldFrom', { m: e.module }) : ''}：{e.message}
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </Card>
      )}

      <Card className="gap-3 py-4">
        <CardHeader>
          <CardTitle className="text-sm">{t('mibo.treeTitle')}</CardTitle>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('mibo.f.module')}</Label>
              <Select value={moduleName} onValueChange={setModuleName}>
                <SelectTrigger className="w-64"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {modules.map((m) => (
                    <SelectItem key={m.name} value={m.name}>
                      {m.name}{m.source === 'package' ? t('mibo.modFromPkg', { v: `${m.vendor ?? ''}${m.version ?? ''}` }) : t('mibo.modPreset')}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('mibo.f.testDevice')}</Label>
              <Select value={treeDevice != null ? String(treeDevice) : 'none'} onValueChange={(v) => setTreeDevice(v === 'none' ? null : Number(v))}>
                <SelectTrigger className="w-56"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('mibo.noTest')}</SelectItem>
                  {devices.filter((d) => d.credential_id != null).map((d) => (
                    <SelectItem key={d.id} value={String(d.id)}>{d.name}（{d.mgmt_ip}）</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {dev && (
              <p className="text-muted-foreground text-xs">
                {t('mibo.testCred', { id: String(dev.credential_id) })}
              </p>
            )}
            <Button variant="outline" size="sm" className="ml-auto" disabled={treeLoading} onClick={() => void loadTree()}>
              <RefreshCw className={treeLoading ? 'animate-spin' : ''} /> {t('mibo.refreshTree')}
            </Button>
          </div>
        </CardHeader>
        <CardContent>
          {treeLoading ? (
            <p className="text-muted-foreground py-6 text-center text-sm">{t('mibo.treeLoading')}</p>
          ) : nodes ? (
            <DataTable<OidTreeNode>
              columns={treeColumns}
              data={nodes}
              error={null}
              getRowId={(n) => n.oid}
              searchPlaceholder={t('mibo.searchTree')}
              pageSize={25}
              emptyMessage={t('mibo.emptyTree')}
            />
          ) : null}
        </CardContent>
      </Card>

      <p className="text-muted-foreground mt-4 flex items-center gap-1 text-xs">
        {t('mibo.legend')}
        <InfoTip>{t('mibo.legendTip')}</InfoTip>
      </p>
    </div>
  );
}

function TestNote({ tr }: { tr: { out: OIDTestOut; error?: string } }) {
  const { t } = useI18n();
  if (tr.error) return <p className="text-destructive block max-w-80 whitespace-normal text-xs">{tr.error}</p>;
  return (
    <div className="text-muted-foreground block max-w-80 whitespace-normal text-xs">
      {tr.out.classification}（{tr.out.duration_ms}ms）
      {tr.out.values.slice(0, 3).map((v) => (
        <div key={v.oid}><code>{v.oid}</code>{'='}{v.type}:{v.value || '—'}</div>
      ))}
      {tr.out.truncated && <div>{t('mibo.truncated')}</div>}
    </div>
  );
}

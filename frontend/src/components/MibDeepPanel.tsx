// MIB/OID 深挖八项前端显形：覆盖/索引/漂移/代价/Trap/基线/编译定位/厂商识别。
import { useCallback, useEffect, useState } from 'react';
import { postJSON } from '../api/client';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

type AnyObj = Record<string, any>;

async function getJSON<T>(path: string): Promise<T> {
  const r = await fetch(path);
  if (!r.ok) throw new Error(`${path} ${r.status}`);
  return (await r.json()) as T;
}

export default function MibDeepPanel() {
  const [coverage, setCoverage] = useState<AnyObj | null>(null);
  const [traps, setTraps] = useState<any[]>([]);
  const [vendorOid, setVendorOid] = useState('1.3.6.1.4.1.674.10892.1');
  const [vendor, setVendor] = useState<AnyObj | null>(null);
  const [idxTable, setIdxTable] = useState('1.3.6.1.2.1.31.1.1');
  const [idxSuffix, setIdxSuffix] = useState('3');
  const [idxRes, setIdxRes] = useState<AnyObj | null>(null);
  const [costOids, setCostOids] = useState('1.3.6.1.2.1.1.3.0,1.3.6.1.2.1.2.2.1.10');
  const [cost, setCost] = useState<AnyObj | null>(null);
  const [mibText, setMibText] = useState('TEST-MIB DEFINITIONS ::= BEGIN\nfoo OBJECT-TYPE\n  MAX-ACCESS read-only\n');
  const [compile, setCompile] = useState<AnyObj | null>(null);
  const [drift, setDrift] = useState<AnyObj | null>(null);
  const [baseline, setBaseline] = useState<any[] | null>(null);
  const [err, setErr] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const c = await getJSON<{ data: AnyObj }>('/api/mib/semantic-coverage');
      setCoverage(c.data);
      const t = await getJSON<{ data: any[] }>('/api/mib/traps');
      setTraps(Array.isArray(t.data) ? t.data : []);
    } catch (e) {
      setErr(String(e));
    }
  }, []);
  useEffect(() => { void load(); }, [load]);

  const run = async (fn: () => Promise<void>) => {
    setErr(null);
    try { await fn(); } catch (e) { setErr(String(e)); }
  };

  const modules: any[] = coverage?.modules ?? coverage?.by_module ?? [];
  const uncovered: any[] = coverage?.gaps ?? [];

  return (
    <Card className="mb-4 gap-3 py-4" data-testid="mib-deep-panel">
      <CardHeader>
        <CardTitle className="text-sm">MIB/OID 深挖</CardTitle>
      </CardHeader>
      <CardContent className="space-y-4">
        {err && <p className="text-destructive text-xs">{err}</p>}

        <section>
          <h4 className="mb-1 text-xs font-semibold">① 语义覆盖</h4>
          {coverage ? (
            <div className="text-xs">
              <p>登记 OID {coverage.total?.total ?? '—'}，覆盖 {coverage.total?.covered ?? '—'}，缺口 {uncovered.length} 项</p>
              <div className="mt-1 flex flex-wrap gap-1">
                {modules.slice(0, 12).map((m: any, i: number) => (
                  <Badge key={i} variant="outline">
                    {m.module ?? m.name}: 缺Unit {m.missing_unit ?? 0} / 缺Help {m.missing_help ?? 0}
                  </Badge>
                ))}
              </div>
              {uncovered.length > 0 && (
                <p className="text-muted-foreground mt-1 break-all">
                  未覆盖：{uncovered.slice(0, 8).map((u: any) => u.name ?? u.oid ?? String(u)).join('、')}
                </p>
              )}
            </div>
          ) : <p className="text-muted-foreground text-xs">加载中…</p>}
        </section>

        <section className="flex flex-wrap items-end gap-2">
          <div className="flex flex-col gap-1">
            <Label>⑧ 私有 OID 厂商识别</Label>
            <Input value={vendorOid} onChange={(e) => setVendorOid(e.target.value)} className="w-72" />
          </div>
          <Button size="sm" variant="outline" onClick={() => run(async () => {
            const r = await postJSON<{ data: AnyObj }>('/api/mib/identify-vendor', { oid: vendorOid });
            setVendor(r.data);
          })}>识别</Button>
          {vendor && <span className="text-xs">{vendor.brand_name}（{vendor.brand}，企业号 {vendor.enterprise ?? '—'}，{vendor.kind}）</span>}
        </section>

        <section className="flex flex-wrap items-end gap-2">
          <div className="flex flex-col gap-1">
            <Label>② 表索引解析（表 OID）</Label>
            <Input value={idxTable} onChange={(e) => setIdxTable(e.target.value)} className="w-56" />
          </div>
          <div className="flex flex-col gap-1">
            <Label>索引后缀</Label>
            <Input value={idxSuffix} onChange={(e) => setIdxSuffix(e.target.value)} className="w-24" />
          </div>
          <Button size="sm" variant="outline" onClick={() => run(async () => {
            const suffix = idxSuffix.split(/[.,\s]+/).filter(Boolean).map(Number);
            const r = await postJSON<{ data: AnyObj }>('/api/mib/resolve-index', { table_oid: idxTable, index_suffix: suffix });
            setIdxRes(r.data);
          })}>解析</Button>
          {idxRes && <span className="max-w-xl break-all text-xs">{JSON.stringify(idxRes)}</span>}
        </section>

        <section className="flex flex-wrap items-end gap-2">
          <div className="flex flex-col gap-1">
            <Label>④ 勾选采集代价（OID 逗号分隔）</Label>
            <Input value={costOids} onChange={(e) => setCostOids(e.target.value)} className="w-96" />
          </div>
          <Button size="sm" variant="outline" onClick={() => run(async () => {
            const oids = costOids.split(',').map((s) => s.trim()).filter(Boolean);
            const r = await postJSON<{ data: AnyObj }>('/api/mib/selection-cost', { oids });
            setCost(r.data);
          })}>预估</Button>
          {cost && <span className="text-xs">每轮 PDU {cost.pdus_per_round ?? '—'}，压力 {cost.pressure ?? '—'}</span>}
        </section>

        <section>
          <Label>⑦ MIB 编译检查（粘贴全文）</Label>
          <textarea value={mibText} onChange={(e) => setMibText(e.target.value)} className="mt-1 h-24 w-full rounded border bg-transparent p-2 font-mono text-xs" />
          <Button size="sm" variant="outline" className="mt-1" onClick={() => run(async () => {
            const r = await postJSON<{ data: AnyObj }>('/api/mib/compile-check', { content: mibText });
            setCompile(r.data);
          })}>检查</Button>
          {compile && (
            <div className="mt-1 text-xs">
              {compile.ok ? <span>编译检查通过</span> : (
                <ul className="list-disc pl-5">
                  {(compile.errors ?? []).map((e: any, i: number) => (
                    <li key={i}>第 {e.line} 行：{e.message}{e.text ? `（${e.text}）` : ''}</li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </section>

        <section className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="outline" onClick={() => run(async () => {
            const r = await postJSON<{ data: AnyObj }>('/api/mib/drift-diff', {
              use_registry_before: true, label: 'frontend-check',
              after: [{ oid: '1.3.6.1.2.1.1.3.0', name: 'sysUpTime', type: 'TimeTicks' }],
            });
            setDrift(r.data);
          })}>③ 固件漂移对比（登记表 vs 示例快照）</Button>
          {drift && <span className="text-xs">变更 {(drift.changes ?? drift.diffs ?? []).length} 项，高危 {drift.high ?? drift.high_count ?? 0}</span>}
          <Button size="sm" variant="outline" onClick={() => run(async () => {
            const r = await postJSON<{ data: any[] }>('/api/mib/baseline-compare', {
              baseline: [{ oid: '1.3.6.1.2.1.1.3.0', name: 'sysUpTime', value: 100 }],
              current: [{ oid: '1.3.6.1.2.1.1.3.0', name: 'sysUpTime', value: 200 }],
            });
            setBaseline(r.data);
          })}>⑥ 基线对比示例</Button>
          {baseline && <span className="text-xs">{baseline.map((b) => `${b.name ?? b.oid}: ${b.status} Δ${b.delta ?? 0}`).join('；')}</span>}
        </section>

        <section>
          <h4 className="mb-1 text-xs font-semibold">⑤ Trap 事件（UDP 1162）</h4>
          {traps.length === 0 ? (
            <p className="text-muted-foreground text-xs">暂无 trap 事件</p>
          ) : (
            <ul className="list-disc pl-5 text-xs">
              {traps.slice(0, 10).map((t: any, i: number) => (
                <li key={i}>{t.title ?? t.kind ?? 'snmp_trap'} {t.detail ?? t.message ?? ''}</li>
              ))}
            </ul>
          )}
        </section>
      </CardContent>
    </Card>
  );
}

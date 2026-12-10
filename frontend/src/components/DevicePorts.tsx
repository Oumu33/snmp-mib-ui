// DevicePorts —— 端口级视图（B12，WP-03 遗留补完线 devicepage）：
// 数据只来自 snmp 直采或采集面 VM（B12 口径）；无数据如实空态，禁演示数据冒充端口行；
// ifLastChange 已由后端按 sysUpTime 换算真实时刻（不显 TimeTicks 原值）；按操作状态过滤。
// 双语（ 件一·7）：UI 文案经 t()；fmtFlow 流量口径注记经 tr()（渲染期调用）。
import { InfoTip } from './InfoTip';
import { DragScrollDiv } from './DragScroll';
import { useCallback, useEffect, useState } from 'react';
import { RefreshCw } from 'lucide-react';
import { listDevicePorts, fmtTime, ApiRequestError, type DevicePortOut, type PortsResultOut } from '../api/client';
import { useI18n, tr } from '@/i18n';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';

const PORT_STATUS_LABEL: Record<string, string> = {
  up: 'up', down: 'down', testing: 'testing', unknown: 'unknown',
  dormant: 'dormant', notPresent: 'notPresent', lowerLayerDown: 'lowerLayerDown',
};

function fmtBps(bps: number | null | undefined): string {
  if (bps == null) return '—';
  if (bps >= 1_000_000_000) return `${(bps / 1_000_000_000).toFixed(bps % 1_000_000_000 === 0 ? 0 : 1)} Gbps`;
  if (bps >= 1_000_000) return `${(bps / 1_000_000).toFixed(bps % 1_000_000 === 0 ? 0 : 1)} Mbps`;
  if (bps >= 1_000) return `${(bps / 1_000).toFixed(0)} Kbps`;
  return `${bps} bps`;
}

// 流量列：VM 速率优先（bit/s，octets/s×8 由后端差分所得按 octets/s 返回，此处 ×8）；
// 无 VM 速率时显示直采累计计数（octets），如实标注口径，不冒充速率。
function fmtFlow(p: DevicePortOut): string {
  const rate = (v: number | null) => (v == null ? null : v * 8);
  const inBps = rate(p.vm_rate_in_bps);
  const outBps = rate(p.vm_rate_out_bps);
  if (inBps != null || outBps != null) {
    const f = (v: number | null) => (v == null ? '—' : fmtBps(v));
    return tr('{a} ↑{b}（VM 速率）', '{a} ↑{b} (VM rate)', { a: f(inBps), b: f(outBps) });
  }
  if (p.in_octets != null || p.out_octets != null) {
    const f = (v: number | null) => (v == null ? '—' : v.toLocaleString());
    return tr('入 {i} / 出 {o} octets（累计计数）', 'In {i} / out {o} octets (cumulative counters)', { i: f(p.in_octets), o: f(p.out_octets) });
  }
  return '—';
}

export function DevicePorts({ deviceId, hasCredential }: { deviceId: number; hasCredential: boolean }) {
  const { t } = useI18n();
  const [status, setStatus] = useState('all');
  const [data, setData] = useState<PortsResultOut | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const load = useCallback((live: boolean) => {
    setLoading(true);
    setError(null);
    listDevicePorts(deviceId, status, live)
      .then((r) => setData(r.data))
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, [deviceId, status]);

  useEffect(() => { load(true); }, [load]);

  return (
    <div>
      <div className="mb-1.5 flex flex-wrap items-center gap-2">
        <h5 className="flex items-center gap-1 text-xs font-semibold">{t('dp.title')}<InfoTip>{t('dp.tip')}</InfoTip></h5>
        <Select value={status} onValueChange={setStatus}>
          <SelectTrigger className="h-7 w-32 text-xs"><SelectValue /></SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('dp.filter.all')}</SelectItem>
            <SelectItem value="up">up</SelectItem>
            <SelectItem value="down">down</SelectItem>
            <SelectItem value="testing">testing</SelectItem>
            <SelectItem value="other">{t('dp.filter.other')}</SelectItem>
          </SelectContent>
        </Select>
        <Button variant="outline" size="sm" disabled={loading} onClick={() => load(true)}>
          <RefreshCw /> {loading ? t('dp.refreshing') : t('dp.refresh')}
        </Button>
        {data && (
          <span className="text-muted-foreground text-xs">
            {t('dp.meta', { n: data.total, src: data.source === 'snmp_direct' ? t('dp.src.snmp') : t('dp.src.stored') })}
            {data.inspected_at ? t('dp.meta.inspectedAt', { t: fmtTime(data.inspected_at) }) : ''}
            {data.vm_flow_status === 'vm_rate_ok' && t('dp.meta.vmFlow')}
          </span>
        )}
      </div>
      {error && <p className="text-destructive text-xs">{error}</p>}
      {!error && data && data.rows.length === 0 && (
        <p className="text-muted-foreground text-xs leading-relaxed">
          {hasCredential ? t('dp.empty.withCred') : t('dp.empty.noCred')}
        </p>
      )}
      {data && data.rows.length > 0 && (
        <DragScrollDiv className="overflow-x-auto rounded border">
          <table className="w-full text-xs">
            <thead className="bg-muted/50 text-left">
              <tr>
                <th className="px-2 py-1.5 font-medium">ifIndex</th>
                <th className="px-2 py-1.5 font-medium">{t('dp.col.name')}</th>
                <th className="px-2 py-1.5 font-medium">{t('dp.col.descr')}</th>
                <th className="px-2 py-1.5 font-medium">{t('dp.col.operStatus')}</th>
                <th className="px-2 py-1.5 font-medium">{t('dp.col.adminStatus')}</th>
                <th className="px-2 py-1.5 font-medium">{t('dp.col.speed')}</th>
                <th className="px-2 py-1.5 font-medium">{t('dp.col.flow')}</th>
                <th className="px-2 py-1.5 font-medium">{t('dp.col.lastChange')}</th>
              </tr>
            </thead>
            <tbody>
              {data.rows.map((p) => (
                <tr key={p.if_index} className="border-t">
                  <td className="px-2 py-1.5">{p.if_index}</td>
                  <td className="px-2 py-1.5 font-medium">{p.if_name ?? <span className="text-muted-foreground">{t('dp.nameEmpty')}</span>}</td>
                  <td className="text-muted-foreground max-w-52 truncate px-2 py-1.5" title={p.if_descr ?? ''}>{p.if_descr ?? '—'}</td>
                  <td className="px-2 py-1.5">
                    {p.oper_status ? (
                      <Badge variant="outline" className={p.oper_status === 'up'
                        ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                        : p.oper_status === 'down'
                          ? 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]'
                          : 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]'}>
                        {PORT_STATUS_LABEL[p.oper_status] ?? p.oper_status}
                      </Badge>
                    ) : '—'}
                  </td>
                  <td className="text-muted-foreground px-2 py-1.5">{p.admin_status ?? '—'}</td>
                  <td className="px-2 py-1.5">{fmtBps(p.speed_bps)}</td>
                  <td className="px-2 py-1.5">{fmtFlow(p)}</td>
                  <td className="text-muted-foreground px-2 py-1.5" title={p.last_change_at == null ? t('dp.lastChangeUnknownTitle') : undefined}>
                    {p.last_change_at == null ? '—' : fmtTime(p.last_change_at)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </DragScrollDiv>
      )}
      {data?.notes && data.notes.length > 0 && (
        <ul className="text-muted-foreground mt-1 list-disc pl-4 text-xs leading-relaxed">
          {data.notes.map((n, i) => <li key={i}>{n}</li>)}
        </ul>
      )}
      {data?.truncated && <p className="text-[var(--state-warn-text)] text-xs">{t('dp.truncated')}</p>}
    </div>
  );
}

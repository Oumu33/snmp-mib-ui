import { useCallback, useEffect, useState } from 'react';
import {
  ApiRequestError, driftCheckConfigTarget, listConfigTargets, fmtTime,
  type ConfigTargetOut,
} from '../api/client';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { ShieldCheck } from 'lucide-react';
import { useI18n } from '../i18n';

// HostConfigTargets 主机配置产物卡（2026-12-09 改版：配置产物表从部署中心
// 按主机归位到主机详情）——本主机的配置文件、active 版本、对账状态，
// 并可逐行发起漂移对账（结果以 API 回执原文为准）。

const DRIFT_KEY: Record<string, 'dc.drift.inSync' | 'dc.drift.drifted' | 'dc.drift.unreachable' | 'dc.drift.neverDispatched'> = {
  in_sync: 'dc.drift.inSync',
  drifted: 'dc.drift.drifted',
  host_unreachable: 'dc.drift.unreachable',
  never_dispatched: 'dc.drift.neverDispatched',
};

export function HostConfigTargets({ hostId, canWrite }: { hostId: number; canWrite: boolean }) {
  const { t } = useI18n();
  const [targets, setTargets] = useState<ConfigTargetOut[] | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<number | null>(null);

  const load = useCallback(() => {
    listConfigTargets()
      .then((r) => setTargets((r.data ?? []).filter((x) => x.host_id === hostId)))
      .catch((e) => setErr(e instanceof ApiRequestError ? e.message : String(e)));
  }, [hostId]);
  useEffect(() => load(), [load]);

  const runDrift = async (tgt: ConfigTargetOut) => {
    setBusyId(tgt.id);
    setErr(null);
    setNotice(null);
    try {
      const r = await driftCheckConfigTarget(tgt.id);
      const lk = DRIFT_KEY[r.data.result];
      setNotice(t('dc.reconDone', { id: tgt.id, path: tgt.file_path, result: lk ? t(lk) : r.data.result }));
      load();
    } catch (e) {
      setErr(t('dc.reconFail', { m: e instanceof ApiRequestError ? e.message : String(e) }));
    } finally {
      setBusyId(null);
    }
  };

  const driftCls = (v: string) =>
    v === 'drifted' || v === 'host_unreachable'
      ? 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]'
      : v === 'in_sync'
        ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
        : v === 'never_dispatched'
          ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'
          : 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]';

  return (
    <Card className="mt-4 gap-3 py-4">
      <CardHeader>
        <CardTitle className="text-sm">{t('hd.cfgTargetsTitle', { n: targets?.length ?? 0 })}</CardTitle>
      </CardHeader>
      <CardContent>
        {notice && <p className="mb-2 text-xs text-[var(--state-ok-text)]">{notice}</p>}
        {err && <p className="mb-2 text-xs text-[var(--state-down-text)]">{err}</p>}
        {targets == null && !err && <p className="text-muted-foreground text-sm">{t('dc.loading')}</p>}
        {targets != null && targets.length === 0 && <p className="text-muted-foreground text-sm">{t('hd.cfgTargetsEmpty')}</p>}
        {targets != null && targets.length > 0 && (
          <div className="overflow-x-auto">
            <table className="w-full text-xs">
              <thead>
                <tr className="border-b text-left text-muted-foreground">
                  <th className="py-1.5 pr-3 font-medium">{t('dc.col.instance')}</th>
                  <th className="py-1.5 pr-3 font-medium">{t('dc.col.filePath')}</th>
                  <th className="py-1.5 pr-3 font-medium">{t('dc.col.format')}</th>
                  <th className="py-1.5 pr-3 font-medium">{t('dc.col.activeVersion')}</th>
                  <th className="py-1.5 pr-3 font-medium">{t('dc.col.driftStatus')}</th>
                  <th className="py-1.5 pr-3 font-medium">{t('dc.col.lastCheck')}</th>
                  {canWrite && <th className="py-1.5 font-medium">{t('dc.col.actions')}</th>}
                </tr>
              </thead>
              <tbody>
                {targets.map((x) => (
                  <tr key={x.id} className="border-b last:border-0">
                    <td className="py-1.5 pr-3">{x.carrier === 'external_generation_target' ? '—' : x.instance_name || x.component_key}</td>
                    <td className="py-1.5 pr-3"><code>{x.file_path}</code></td>
                    <td className="py-1.5 pr-3">{x.format}</td>
                    <td className="py-1.5 pr-3">{x.active_version_id == null ? <Badge variant="outline">{t('dc.noActive')}</Badge> : `#${x.active_version_id}`}</td>
                    <td className="py-1.5 pr-3">
                      <Badge variant="outline" className={driftCls(x.drift_status)}>
                        {DRIFT_KEY[x.drift_status] ? t(DRIFT_KEY[x.drift_status]) : x.drift_status}
                      </Badge>
                    </td>
                    <td className="py-1.5 pr-3 text-muted-foreground">{x.last_drift_check_at == null ? '—' : fmtTime(x.last_drift_check_at)}</td>
                    {canWrite && (
                      <td className="py-1.5">
                        <Button variant="outline" size="sm" disabled={busyId === x.id} onClick={() => void runDrift(x)} title={t('dc.reconTipTitle')}>
                          <ShieldCheck /> {busyId === x.id ? t('dc.reconing') : t('dc.reconBtn')}
                        </Button>
                      </td>
                    )}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </CardContent>
    </Card>
  );
}

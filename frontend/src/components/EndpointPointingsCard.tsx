// 端点指向卡片（endpoints 线）：主机维度展示解析视图（覆盖值/默认端点（随实例派生） + 来源标注），
// 行内编辑走 precheck→set 两步（预检不过 422 结构化原因显形）、清除恢复默认端点。
// 呈现最小面：不引入新布局/样式体系，全部复用既有 ui 组件与排版原语。
// 受影响产物提示（affected）只列不编排——重新生成与下发走既有配置生成/下发通道。
import { InfoTip } from './InfoTip';
import { useI18n } from '../i18n';
import { useCallback, useEffect, useState } from 'react';
import { RefreshCw, Undo2 } from 'lucide-react';
import {
  ApiRequestError,
  clearEndpoint,
  listEndpoints,
  precheckEndpoint,
  setEndpoint,
  type EndpointResolvedRow,
  type EndpointSetOutcome,
} from '../api/client';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';

// 来源标签词条键（渲染时经 t() 取词，切语言随路由重挂载生效）
const SOURCE_KEYS: Record<EndpointResolvedRow['source'], Parameters<ReturnType<typeof useI18n>['t']>[0]> = {
  derived: 'epc.src.derived',
  overridden: 'epc.src.host',
  overridden_deploy: 'epc.src.deploy',
};

export function EndpointPointingsCard({ hostId, canWrite }: { hostId: number; canWrite: boolean }) {
  const { t, lang } = useI18n();
  const [rows, setRows] = useState<EndpointResolvedRow[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [editing, setEditing] = useState<EndpointResolvedRow | null>(null);
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [feedback, setFeedback] = useState<{ row: EndpointResolvedRow; ok: boolean; text: string; outcome?: EndpointSetOutcome } | null>(null);

  const reload = useCallback(() => {
    setLoading(true);
    listEndpoints(hostId)
      .then((r) => setRows(r.data ?? []))
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, [hostId]);

  useEffect(reload, [reload]);

  const startEdit = (row: EndpointResolvedRow) => {
    setEditing(row);
    setDraft(row.override?.endpoint ?? row.endpoint ?? '');
    setFeedback(null);
  };

  const doPrecheck = async () => {
    if (!editing) return;
    setBusy(true);
    setFeedback(null);
    try {
      const r = await precheckEndpoint(draft);
      const d = r.data;
      setFeedback({ row: editing, ok: d.reachable, text: d.reachable ? t('epc.precheckOk', { code: d.http_code ?? '—' }) : t('epc.precheckFail', { err: d.error ?? d.err_kind ?? t('epc.unreachable') }) });
    } catch (e) {
      setFeedback({ row: editing, ok: false, text: e instanceof ApiRequestError ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const doSet = async () => {
    if (!editing) return;
    setBusy(true);
    setFeedback(null);
    try {
      const r = await setEndpoint({
        host_id: hostId,
        component_key: editing.component_key,
        instance_id: editing.instance_id,
        endpoint: draft,
      });
      setFeedback({ row: editing, ok: true, text: t('epc.saved'), outcome: r.data });
      setEditing(null);
      reload();
    } catch (e) {
      setFeedback({ row: editing, ok: false, text: e instanceof ApiRequestError ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const doClear = async (row: EndpointResolvedRow) => {
    if (!row.override) return;
    setBusy(true);
    setFeedback(null);
    try {
      await clearEndpoint(row.override.id);
      setFeedback({ row, ok: true, text: t('epc.cleared') });
      reload();
    } catch (e) {
      setFeedback({ row, ok: false, text: e instanceof ApiRequestError ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="mt-4 gap-3 py-4">
      <CardHeader className="flex-row items-center justify-between">
        <CardTitle className="flex items-center gap-1 text-sm">{t('epc.title')}<InfoTip>{t('epc.tip')}</InfoTip><InfoTip>{t('epc.scopeNote')}</InfoTip></CardTitle>
        <Button variant="ghost" size="sm" onClick={reload} disabled={loading}><RefreshCw /> {t('host.refresh')}</Button>
      </CardHeader>
      <CardContent>
        {error && <p className="text-destructive text-sm">{error}</p>}
        {!error && loading && <p className="text-muted-foreground text-sm">{t('epc.loading')}</p>}
        {!error && !loading && rows.length === 0 && (
          <p className="text-muted-foreground text-sm">{t('epc.empty')}</p>
        )}
        {!error && !loading && rows.length > 0 && (
          <div className="divide-border divide-y">
            {rows.map((row) => (
              <div key={`${row.component_key}-${row.instance_id ?? 'host'}`} className="py-2 text-sm">
                <div className="flex flex-wrap items-center gap-2">
                  <code>{row.component_key}</code>
                  {row.instance_name && <span className="text-muted-foreground text-xs">{row.instance_name}</span>}
                  <Badge
                    variant="outline"
                    className={row.source === 'derived'
                      ? 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]'
                      : 'border-primary/30 bg-primary/10 text-[var(--accent-text)]'}
                  >
                    {t(SOURCE_KEYS[row.source])}
                  </Badge>
                  <span className="min-w-0 break-all">{row.endpoint || t('epc.missing', { note: row.note ?? '' })}</span>
                  {canWrite && (
                    <span className="ml-auto flex gap-1">
                      <Button variant="outline" size="sm" onClick={() => startEdit(row)} disabled={busy}>{t('epc.edit')}</Button>
                      {row.override && (
                        <Button variant="outline" size="sm" onClick={() => doClear(row)} disabled={busy}><Undo2 /> {t('epc.clear')}</Button>
                      )}
                    </span>
                  )}
                </div>
                {editing && editing.component_key === row.component_key && editing.instance_id === row.instance_id && (
                  <div className="bg-muted/40 mt-2 space-y-2 rounded p-3">
                    <div className="flex flex-wrap items-center gap-2">
                      <Input
                        value={draft}
                        onChange={(e) => setDraft(e.target.value)}
                        placeholder={t('epc.ph')}
                        className="max-w-xs font-mono"
                        disabled={busy}
                      />
                      <Button variant="outline" size="sm" onClick={doPrecheck} disabled={busy || !draft}>{t('epc.precheck')}</Button>
                      <Button size="sm" onClick={doSet} disabled={busy || !draft}>{t('epc.save')}</Button>
                      <Button variant="ghost" size="sm" onClick={() => { setEditing(null); setFeedback(null); }} disabled={busy}>{t('host.cancel')}</Button>
                    </div>
                    <p className="text-muted-foreground flex items-center gap-1 text-xs">
                      {t('epc.flowShort')}<InfoTip>{t('epc.flow')}</InfoTip>
                    </p>
                  </div>
                )}
                {feedback?.row.component_key === row.component_key && feedback.row.instance_id === row.instance_id && (
                  <p className={feedback.ok ? 'mt-1 text-xs text-[var(--state-ok-text)]' : 'mt-1 text-xs text-destructive'}>
                    {feedback.text}
                    {feedback.outcome && feedback.outcome.affected.length > 0 && (
                      <>{t('epc.affected', { list: feedback.outcome.affected.map((a) => `#${a.config_target_id} ${a.component_key}/${a.file_path}`).join(lang === 'en' ? ', ' : '、') })}</>
                    )}
                  </p>
                )}
              </div>
            ))}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

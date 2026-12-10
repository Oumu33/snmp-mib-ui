// 件5 升级换版面板（2026-11-25；配置管理页组件行「升级」）：选目标版本（VersionPicker，降序）→
// 升级预览（新版模板重渲染＋与当前配置三方比对）→ 逐块确认带过去的人工改动 → 建升级单 → 跳任务中心。
// 差异块、原因、拦截全部来自后端；界面不放说明文案，解释收进 InfoTip。
import { useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  ApiRequestError, createDeployOrder, previewUpgrade,
  type ConfigManagementRowOut, type CreateOrderIn, type UpgradePreviewOut,
} from '../api/client';
import { conflictCount, defaultAccept, hunkMeta, toggleAccept } from '../lib/orderRollback';
import { toneClass } from '../lib/configManagement';
import { VersionPicker } from './VersionPicker';
import { InfoTip } from './InfoTip';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { useI18n } from '@/i18n';

function Lines({ title, lines }: { title: string; lines: string[] }) {
  const { t } = useI18n();
  return (
    <div className="min-w-0">
      <span className="text-muted-foreground text-xs">{title}</span>
      <pre className="bg-muted/40 mt-0.5 max-h-40 overflow-auto rounded-lg px-2 py-1 text-xs whitespace-pre-wrap break-all">
        {lines.length === 0 ? t('up.linesEmpty') : lines.join('\n')}
      </pre>
    </div>
  );
}

export function UpgradeCarryPanel({ row, canWrite, onDone }: { row: ConfigManagementRowOut; canWrite: boolean; onDone: () => void }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [versionId, setVersionId] = useState<number | null>(null);
  const [artifactPath, setArtifactPath] = useState('');
  const [execMode, setExecMode] = useState<'execute' | 'dry_run'>('execute');
  const [preview, setPreview] = useState<UpgradePreviewOut | null>(null);
  const [accept, setAccept] = useState<number[]>([]);
  const [noCarry, setNoCarry] = useState(false);
  const [busy, setBusy] = useState<string | null>(null);
  const [msg, setMsg] = useState<{ ok: boolean; text: string; list?: string[] } | null>(null);

  const errText = (e: unknown, label: string) => {
    if (e instanceof ApiRequestError) {
      const d = (e.body.details ?? {}) as { errors?: string[] };
      return { ok: false, text: t('up.rejected', { label, c: e.body.code, m: e.body.message }), list: Array.isArray(d.errors) ? d.errors : undefined };
    }
    return { ok: false, text: t('up.failed', { label, m: String(e) }) };
  };

  const doPreview = async () => {
    if (!versionId) return;
    setBusy('preview');
    setMsg(null);
    setPreview(null);
    try {
      const r = await previewUpgrade({ component_key: row.component_key, host_id: row.host_id, version_id: versionId });
      setPreview(r.data);
      setAccept(r.data.carry ? defaultAccept(r.data.carry.hunks) : []);
      setNoCarry(false);
    } catch (e) {
      setMsg(errText(e, t('up.previewLabel')));
    } finally {
      setBusy(null);
    }
  };

  const doSubmit = async () => {
    if (!preview || !versionId) return;
    if (execMode === 'execute' && !artifactPath.trim()) {
      setMsg({ ok: false, text: t('up.errArtifact') });
      return;
    }
    setBusy('submit');
    setMsg(null);
    try {
      const key = row.component_key;
      const body: CreateOrderIn = {
        component_keys: [key],
        versions: { [key]: versionId },
        host_ids: [row.host_id],
        order_type: 'upgrade',
        exec_mode: execMode,
      };
      if (artifactPath.trim()) body.artifacts = { [key]: { source: 'local_file', path: artifactPath.trim() } };
      if (preview.carry && !noCarry) {
        body.config_carry = { target_id: preview.carry.target_id, inputs_hash: preview.carry.inputs_hash, accept };
      }
      const r = await createDeployOrder(body);
      onDone();
      if (r.data.task_id) {
        navigate(`/tasks/${r.data.task_id}`);
        return;
      }
      setMsg({ ok: true, text: t('up.done', { head: r.idempotent_replay ? t('up.replay') : t('up.created'), id: r.data.id }) });
    } catch (e) {
      setMsg(errText(e, t('up.submitLabel')));
    } finally {
      setBusy(null);
    }
  };

  const carry = preview?.carry ?? null;

  return (
    <>
      <SheetHeader>
        <SheetTitle>{t('up.title', { k: row.component_key, h: row.host_name })}</SheetTitle>
        <SheetDescription className="flex items-center gap-1">
          {t('up.currentVersion', { v: row.component_version || t('up.unregistered') })}
          <InfoTip>{t('up.tip')}</InfoTip>
        </SheetDescription>
      </SheetHeader>
      <div className="flex-1 space-y-4 overflow-auto px-6 py-4">
        <div className="space-y-1">
          <span className="text-muted-foreground text-xs">{t('up.targetVersion')}</span>
          <VersionPicker
            componentKey={row.component_key}
            value={versionId}
            onChange={(id) => { setVersionId(id); setPreview(null); }}
            disabled={!canWrite}
          />
        </div>
        <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
          <label className="space-y-1">
            <span className="text-muted-foreground text-xs">{t('up.artifactPath')}</span>
            <Input value={artifactPath} onChange={(e) => setArtifactPath(e.target.value)} placeholder="data/deploy-artifacts/…" />
          </label>
          <label className="space-y-1">
            <span className="text-muted-foreground text-xs">{t('up.execMode')}</span>
            <select
              className="border-input bg-background h-9 w-full rounded-xl border px-3 text-sm"
              value={execMode}
              onChange={(e) => setExecMode(e.target.value as 'execute' | 'dry_run')}
            >
              <option value="execute">{t('up.optExecute')}</option>
              <option value="dry_run">{t('up.optDryRun')}</option>
            </select>
          </label>
        </div>
        <Button size="sm" variant="outline" disabled={!canWrite || !versionId || busy != null} onClick={() => void doPreview()}>
          {busy === 'preview' ? t('up.previewing') : t('up.previewBtn')}
        </Button>

        {preview && (
          <div className="space-y-3">
            <p className="text-sm">
              {preview.current_version || t('up.unregistered')} → <span className="font-medium">{preview.target_version}</span>
            </p>
            {!carry && (
              <Alert><AlertDescription>{t('up.cfg', { m: preview.carry_unavailable_reason ?? '' })}</AlertDescription></Alert>
            )}
            {carry && (
              <div className="space-y-2">
                <div className="flex flex-wrap items-center gap-2 text-xs">
                  <code className="break-all">{carry.file_path}</code>
                  <Badge variant="outline" className={toneClass(carry.mode === 'three_way' ? 'ok' : 'unknown')}>
                    {carry.mode === 'three_way' ? t('up.threeWay') : t('up.twoWay')}
                  </Badge>
                  <InfoTip>{t('up.hunksTip')}</InfoTip>
                  <span className="text-muted-foreground">
                    {t('up.current', { n: carry.current.version_no })}{carry.current.is_active ? t('up.active') : t('up.lastWritten')}
                    {carry.base.known ? t('up.base', { n: carry.base.version_no ?? '' }) : ''}
                  </span>
                </div>
                {carry.hunks.length === 0 && (
                  <Alert><AlertDescription>{t('up.noCarry')}</AlertDescription></Alert>
                )}
                {carry.hunks.map((h) => {
                  const m = hunkMeta(h);
                  return (
                    <div key={h.id} className="rounded-xl border px-3 py-2">
                      <label className="flex items-center gap-2 text-xs">
                        <Checkbox checked={accept.includes(h.id)} disabled={noCarry}
                          onCheckedChange={() => setAccept((cur) => toggleAccept(cur, h.id))} />
                        <span className="font-medium">{t('up.hunkAt', { n: h.base_start })}</span>
                        <Badge variant="outline" className={toneClass(m.tone)}>{m.label}</Badge>
                        <span className="text-muted-foreground">{accept.includes(h.id) ? t('up.carryYes') : t('up.carryNo')}</span>
                      </label>
                      <div className="mt-2 grid gap-2 md:grid-cols-3">
                        <Lines title={carry.mode === 'three_way' ? t('up.baseTpl') : t('up.newTpl')} lines={h.base_lines} />
                        <Lines title={t('up.currentCfg')} lines={h.mine_lines} />
                        <Lines title={t('up.newTpl')} lines={h.new_lines} />
                      </div>
                    </div>
                  );
                })}
                {carry.template_changes.length > 0 && (
                  <details className="rounded-xl border px-3 py-2 text-xs">
                    <summary className="cursor-pointer">{t('up.tplChanges', { n: carry.template_changes.length })}</summary>
                    <div className="mt-2 space-y-2">
                      {carry.template_changes.map((h) => (
                        <div key={h.id} className="grid gap-2 md:grid-cols-2">
                          <Lines title={t('up.baseTplAt', { n: h.base_start })} lines={h.base_lines} />
                          <Lines title={t('up.newTpl')} lines={h.new_lines} />
                        </div>
                      ))}
                    </div>
                  </details>
                )}
                <label className="flex items-center gap-2 text-xs">
                  <Checkbox checked={noCarry} onCheckedChange={(v) => setNoCarry(v === true)} />
                  {t('up.noCarryOpt')}
                </label>
                {!noCarry && conflictCount(carry.hunks) > 0 && (
                  <p className="text-xs text-[var(--state-warn-text)]">{t('up.conflictNote', { n: conflictCount(carry.hunks) })}</p>
                )}
              </div>
            )}
            <Button size="sm" disabled={!canWrite || busy != null} onClick={() => void doSubmit()}>
              {busy === 'submit' ? t('up.submitting') : t('up.confirmBtn')}
            </Button>
          </div>
        )}
        {msg && (
          <Alert variant={msg.ok ? 'success' : 'destructive'}>
            <AlertDescription>
              {msg.text}
              {msg.list && msg.list.length > 0 && (
                <ul className="mt-1 list-disc pl-5">{msg.list.map((x) => <li key={x}>{x}</li>)}</ul>
              )}
            </AlertDescription>
          </Alert>
        )}
      </div>
    </>
  );
}

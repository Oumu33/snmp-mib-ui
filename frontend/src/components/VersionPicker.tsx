// VersionPicker —— 全平台唯一版本选择组件（VS-1；task-verstyle 版本选择对齐老平台打法线）。
// 三处共用：部署向导版本步 / 配置生成六步链①（选组件后） / 组件管理页（看/改默认版）。
// 打法对齐老平台 snmp-mib-ui（ConfigGenerator.tsx 选采集器→版本下拉）三条精髓：
// ①版本是下拉「选」不是手填（全前端禁手填版本号输入框——评审 grep 抽查口径）；
// ②下拉数据=官方来源带离线兜底（新平台落法：可选项=versions 唯一口径已锁版；
//   官方对照独立接口呈现，拉不到显「官方对照不可用（离线）」、可选项不受影响）；
// ③选版与生成/下发同一条链（version_id 直接入参/落单）。
// 每行呈现：版本号、标记（默认/已锁定）、sha256 短指纹、时间（有则显示——锁定入库时刻）；
// 默认选中该组件默认版（VS-4）。对照区（VS-3）：15 tag 三类比对+抓取时刻+未锁新版
// 「入库」入口（三元组落库沿用版本线口径；入库完成前不进可选项——D1 锁版闸不放开）。
import { useCallback, useEffect, useRef, useState } from 'react';
import {
  ApiRequestError, fmtTime, listVersions, sortVersionsDesc, compareVersions, fetchVersionsUpstream, setDefaultVersion, importComponentVersion, syncComponentVersions, lockVersionDigest,
  type ComponentVersionOut, type UpstreamOut,
} from '../api/client';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { DragScrollDiv } from '@/components/DragScroll';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { useI18n } from '@/i18n';
import { InfoTip } from './InfoTip';
import { tr } from '../i18n/tr';

export interface VersionPickerProps {
  componentKey: string;
  value: number | null;
  onChange: (versionId: number | null, version: ComponentVersionOut | undefined) => void;
  /** 版本集加载/重载回调（向导 docker 判定、生成页头等父级派生消费同源数据；
   *  第二参=后端 Docker 部署推荐版（H17），无锁定版时为 null） */
  onVersionsLoaded?: (versions: ComponentVersionOut[], dockerRecommended?: { id: number; version: string } | null) => void;
  /** 组件管理页=true：显示「设为默认版」动作（恰一翻转+审计，operator/admin） */
  canManageDefault?: boolean;
  disabled?: boolean;
  /** 空集注记（缺省=如实显形文案） */
  emptyHint?: string;
}

export function VersionPicker({ componentKey, value, onChange, onVersionsLoaded, canManageDefault, disabled, emptyHint }: VersionPickerProps) {
  const { t } = useI18n();
  const [versions, setVersions] = useState<ComponentVersionOut[]>([]);
  const [dockerRec, setDockerRec] = useState<{ id: number; version: string } | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [syncBusy, setSyncBusy] = useState(false);
  const [lockBusy, setLockBusy] = useState(false);

  // 对照区状态（VS-3：独立接口，展开才拉；失败如实离线注记）
  const [upOpen, setUpOpen] = useState(false);
  const [up, setUp] = useState<UpstreamOut | null>(null);
  const [upLoading, setUpLoading] = useState(false);

  // 入库表单状态（对照区未锁新版 → 三元组落库；version 来自官方 tag 只读，禁手填）
  const [importTag, setImportTag] = useState<string | null>(null);
  const [importSha, setImportSha] = useState('');
  const [importNote, setImportNote] = useState('');
  const [importBusy, setImportBusy] = useState(false);

  const loadedKeyRef = useRef<string>('');

  const load = useCallback(async (key: string) => {
    setLoading(true);
    setError(null);
    try {
      const r = await listVersions(key);
      const sorted = sortVersionsDesc(r.data); // 最新在最上（H16，与后端同口径兜底）
      setVersions(sorted);
      setDockerRec(r.docker_recommended ?? null);
      onVersionsLoaded?.(sorted, r.docker_recommended ?? null);
      loadedKeyRef.current = key;
      return sorted;
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
      return [];
    } finally {
      setLoading(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (!componentKey) return;
    setUp(null);
    setUpOpen(false);
    setImportTag(null);
    void load(componentKey);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [componentKey]);

  // VS-4：打开时默认选默认版（组件此前无默认版则不选，用户显式选）
  useEffect(() => {
    if (loading || value != null || versions.length === 0) return;
    const def = versions.find((v) => v.is_default === 1);
    if (def) onChange(def.id, def);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading, versions, value]);

  const selected = versions.find((v) => v.id === value);
  const defaultId = versions.find((v) => v.is_default === 1)?.id ?? null;

  // ：对选中版本实拉锁定镜像摘要（管理面；成功后重拉版本集刷新标记）。
  const doLockDigest = async () => {
    if (!selected) return;
    setLockBusy(true);
    setError(null);
    try {
      const r = await lockVersionDigest(componentKey, selected.id);
      setNotice(t('vp.lockDigestDone', { tag: r.resolved_tag ?? selected.version }));
      await load(componentKey);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setLockBusy(false);
    }
  };

  const loadUpstream = async (force = false) => {
    if (upLoading) return;
    if (!force && up) return;
    setUpLoading(true);
    try {
      const r = await fetchVersionsUpstream(componentKey);
      setUp(r);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setUpLoading(false);
    }
  };

  const toggleUpstream = () => {
    const next = !upOpen;
    setUpOpen(next);
    if (next) void loadUpstream();
  };

  const doImport = async () => {
    if (!importTag || importBusy) return;
    setImportBusy(true);
    setError(null);
    try {
      await importComponentVersion(componentKey, { version: importTag, sha256: importSha.trim(), note: importNote.trim() });
      setNotice(tr('{tag} 已入库，现在可以选择', '{tag} imported and now selectable', { tag: importTag }));
      setImportTag(null);
      setImportSha('');
      setImportNote('');
      await load(componentKey);
      if (upOpen) await loadUpstream(true);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setImportBusy(false);
    }
  };

  const doSync = async () => {
    if (syncBusy) return;
    setSyncBusy(true);
    setError(null);
    setNotice(null);
    try {
      const r = await syncComponentVersions(componentKey);
      await load(componentKey);
      if (upOpen) await loadUpstream(true);
      if (!r.data.available) {
        setNotice(tr('GitHub 同步不可用：{reason}（既有版本不受影响）', 'GitHub sync unavailable: {reason} (existing versions unaffected)', { reason: r.data.reason || tr('官方源暂不可达', 'Upstream temporarily unreachable') }));
      } else {
        setNotice(r.data.added > 0
          ? tr('GitHub 同步完成：新增 {n} 个待锁版本（{list}）', 'GitHub sync finished: {n} new versions pending lock ({list})', { n: r.data.added, list: r.data.added_versions.join(', ') })
          : tr('GitHub 同步完成：扫描 {n} 个官方 release，没有新版本', 'GitHub sync finished: scanned {n} official releases, no new versions', { n: r.data.scanned }));
      }
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setSyncBusy(false);
    }
  };

  const doSetDefault = async () => {
    if (value == null || importBusy) return;
    setImportBusy(true);
    setError(null);
    try {
      await setDefaultVersion(componentKey, value);
      setNotice(tr('默认版已改为 {v}（已记入审计）', 'Default version changed to {v} (recorded in audit)', { v: selected?.version ?? `#${value}` }));
      await load(componentKey);
      if (upOpen) await loadUpstream(true);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setImportBusy(false);
    }
  };

  return (
    <div className="space-y-2">
      <Select
        value={value != null ? String(value) : ''}
        disabled={disabled || loading}
        onValueChange={(v) => {
          const id = Number(v);
          onChange(id, versions.find((x) => x.id === id));
        }}
      >
        <SelectTrigger className="w-full max-w-md" data-testid="version-picker-trigger">
          <SelectValue placeholder={loading ? t('vp.loading') : t('vp.placeholder')} />
        </SelectTrigger>
        <SelectContent data-testid="version-picker-options">
          {versions.length === 0 ? (
            <div className="text-muted-foreground px-3 py-2 text-xs">{emptyHint ?? t('vp.empty')}</div>
          ) : (
            versions.map((v) => (
              <SelectItem key={v.id} value={String(v.id)} data-testid={`version-option-${v.version}`}>
                <span className="flex items-center gap-2">
                  <span className="font-medium">{v.version}</span>
                  {v.is_default === 1 && <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">{t('vp.default')}</Badge>}
                  {v.image_digest_oci && v.digest_pending !== 1
                    ? <span className="text-xs text-[var(--accent-text)]">{t('vp.dockerOk')}</span>
                    : v.image_ref
                      ? <span className="text-xs text-[var(--state-warn-text)]">{t('vp.digestUnlocked')}</span>
                      : <span className="text-muted-foreground text-xs">{t('vp.systemdOnly')}</span>}
                </span>
              </SelectItem>
            ))
          )}
        </SelectContent>
      </Select>

      {selected && (
        <details className="text-muted-foreground text-xs" data-testid="version-picker-selected">
          <summary className="cursor-pointer select-none">{t('vp.details')}</summary>
          {t('vp.lockedAt', { t: fmtTime(selected.created_at) })}{t('vp.selectedPrefix')}<b>{selected.version}</b>
          {selected.is_default === 1 ? t('vp.defaultSuffix') : ''}
          {t('vp.sha256Prefix')}<code className="break-all">{selected.image_digest || '—'}</code>
          {selected.image_digest_oci ? <>{t('vp.imageManifest')}<code className="break-all">{selected.image_digest_oci.slice(0, 16)}…</code></> : t('vp.noImageDigest')}
          {t('vp.upstream')}<a className="text-primary hover:underline" href={selected.source_url || undefined} target="_blank" rel="noreferrer">{selected.source_url || t('vp.noSourceUrl')}</a>
        </details>
      )}

      {canManageDefault && selected && selected.image_ref && !selected.image_digest_oci && (
        <div className="flex items-center gap-2 text-xs" data-testid="lock-digest-row">
          <Button variant="outline" size="sm" onClick={doLockDigest} disabled={lockBusy || disabled}>
            {lockBusy ? t('vp.lockDigestBusy') : t('vp.lockDigestBtn')}
          </Button>
        </div>
      )}

      {selected && (!selected.image_digest_oci || selected.digest_pending === 1) && (
        dockerRec ? (
          <div className="flex flex-wrap items-center gap-2 text-xs" data-testid="docker-recommended">
            <span>{t('vp.dockerRec', { v: dockerRec.version })}</span>
            <Button
              variant="outline"
              size="sm"
              onClick={() => onChange(dockerRec.id, versions.find((v) => v.id === dockerRec.id))}
            >
              {t('vp.switchTo', { v: dockerRec.version })}
            </Button>
          </div>
        ) : (
          <p className="text-xs text-[var(--state-warn-text)]" data-testid="docker-unavailable">
            {t('vp.noDockerRec')}
          </p>
        )
      )}

      {canManageDefault && value != null && value !== defaultId && (
        <div>
          <Button variant="outline" size="sm" disabled={importBusy} onClick={doSetDefault}>{t('vp.setDefault')}</Button>
          
        </div>
      )}

      <div className="flex flex-wrap items-center gap-1">
        <Button variant="outline" size="sm" disabled={syncBusy || disabled} onClick={doSync} data-testid="sync-github-versions">
          {syncBusy ? t('vp.syncing') : t('vp.syncBtn')}
        </Button>
        <Button variant="ghost" size="sm" className="px-2" onClick={toggleUpstream} data-testid="upstream-toggle">
          {upOpen ? t('vp.upCollapse') : t('vp.upExpand')}
        </Button>
      </div>

      {upOpen && (
        <div className="mt-2 space-y-2 rounded-xl border p-3" data-testid="upstream-panel">
            {upLoading && <p className="text-muted-foreground text-xs">{t('vp.upFetching')}</p>}
            {!upLoading && up && (
              <>
                <p className="text-muted-foreground text-xs">
                  {t('vp.upRepo')}<code>{up.data.repo || t('vp.notRegistered')}</code>
                  {t('vp.upFetched')}{fmtTime(up.data.fetched_at)}{up.data.cached ? t('vp.cached') : ''}
                </p>
                {!up.data.available ? (
                  <Alert variant="destructive">
                    <AlertDescription data-testid="upstream-offline">
                      {t('vp.upOffline', { reason: up.data.reason ? up.data.reason.replace(/^官方对照不可用（离线）：/, '') : '' })}
                    </AlertDescription>
                  </Alert>
                ) : (
                  <>
                    <DragScrollDiv className="overflow-x-auto">
                      <table className="w-full text-xs">
                        <thead>
                          <tr className="text-muted-foreground border-b text-left">
                            <th className="py-1.5 pr-3">{t('vp.upTag')}</th>
                            <th className="py-1.5 pr-3">{t('vp.upPublished')}</th>
                            <th className="py-1.5 pr-3">{t('vp.upCompare')}</th>
                            <th className="py-1.5">{t('vp.upAction')}</th>
                          </tr>
                        </thead>
                        <tbody>
                          {[...up.data.upstream_versions].sort((a, b) => compareVersions(b.tag, a.tag)).map((r) => (
                            <tr key={r.tag} className="border-b" data-testid={`upstream-row-${r.tag}`}>
                              <td className="py-1.5 pr-3"><code>{r.tag}</code></td>
                              <td className="py-1.5 pr-3">{r.published_at ? fmtTime(r.published_at) : '—'}</td>
                              <td className="py-1.5 pr-3">
                                {r.locked ? (
                                  <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]">{t('vp.inLib')}</Badge>
                                ) : (
                                  <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">{t('vp.notInLib')}</Badge>
                                )}
                              </td>
                              <td className="py-1.5">
                                {!r.locked && (
                                  <Button variant="outline" size="sm" className="h-6 px-2 text-xs" onClick={() => setImportTag(r.tag)} data-testid={`import-entry-${r.tag}`}>
                                    {t('vp.importBtn')}
                                  </Button>
                                )}
                              </td>
                            </tr>
                          ))}
                        </tbody>
                      </table>
                    </DragScrollDiv>
                    {up.data.locked_versions.some((l) => l.in_upstream === false) && (
                      <p className="text-[var(--state-warn-text)] text-xs">
                        {t('vp.delisted', { v: up.data.locked_versions.filter((l) => l.in_upstream === false).map((l) => l.version).join(', ') })}
                      </p>
                    )}
                    <p className="text-muted-foreground text-xs">
                      {t('vp.needImport')}
                    </p>
                  </>
                )}
              </>
            )}
            {!upLoading && !up && (
              <Button variant="outline" size="sm" onClick={() => loadUpstream(true)}>{t('vp.fetchUpstream')}</Button>
            )}
            {importTag && (
              <div className="space-y-2 rounded-xl border border-primary/40 bg-primary/5 p-3" data-testid="import-form">
                <p className="text-sm font-medium">{t('vp.importTitle', { tag: importTag })}</p>
                <p className="text-muted-foreground text-xs">
                  {t('vp.importDesc')}
                </p>
                <div className="grid gap-2">
                  <div>
                    <Label className="text-xs">{t('vp.importShaLabel')} <InfoTip>{t('vp.importShaTip')}</InfoTip></Label>
                    <Input value={importSha} onChange={(e) => setImportSha(e.target.value)} placeholder={t('vp.importShaPlaceholder')} data-testid="import-sha256" />
                  </div>
                  <div>
                    <Label className="text-xs">{t('vp.importNoteLabel')} <InfoTip>{t('vp.importNoteTip')}</InfoTip></Label>
                    <Input value={importNote} onChange={(e) => setImportNote(e.target.value)} placeholder={t('vp.importNotePlaceholder')} data-testid="import-note" />
                  </div>
                </div>
                <div className="flex gap-2">
                  <Button size="sm" disabled={importBusy || importSha.trim() === ''} onClick={doImport} data-testid="import-submit">
                    {importBusy ? t('vp.importing') : t('vp.importSubmit')}
                  </Button>
                  <Button variant="outline" size="sm" disabled={importBusy} onClick={() => { setImportTag(null); setImportSha(''); setImportNote(''); }}>{t('vp.cancel')}</Button>
                </div>
              </div>
            )}
          <div className="flex justify-end border-t pt-2">
            <Button variant="ghost" size="sm" className="px-2" onClick={toggleUpstream} data-testid="upstream-collapse-bottom">
              {t('vp.upCollapse')}
            </Button>
          </div>
        </div>
      )}

      {error && (
        <Alert variant="destructive">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {notice && (
        <Alert variant="success">
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}
    </div>
  );
}

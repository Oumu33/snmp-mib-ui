import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  ApiRequestError, compareVersions, createDeployOrder, listConfigTargets, listConfigVersions,
  listVersions, sortVersionsDesc,
  type ComponentVersionOut, type ConfigTargetOut, type InstanceOut,
} from '../api/client';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { useI18n } from '../i18n';

// InstanceActions 实例级操作（2026-12-09 信息架构改版）：主机登记展开行与
// 主机详情实例表共用——每行「升级 / 配置更新 / 下线」，走既有订单引擎建
// 对应类型单（目标预填该实例），建单后跳部署中心看进度（部署中心已撤
// 生命周期建单表单，本组件是其唯一建单位）。拦截原因一律 API 原文明示。
// 升级：版本库无更高版本时按钮禁用并注明已是最新（compareVersions 对
// 实例 expected_version 现算）；产物路径选填（execute 需产物时 API 拦截
// 原文回显，不预判）。配置更新：该实例无配置产物时按钮禁用。

type Panel = 'upgrade' | 'config' | 'offline' | null;

export function InstanceActions({ instance, canWrite }: { instance: InstanceOut; canWrite: boolean }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [panel, setPanel] = useState<Panel>(null);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);

  // 升级版本面：挂载即拉（行数少，换「无更高版本禁用」的确定性）。
  const [versions, setVersions] = useState<ComponentVersionOut[] | null>(null);
  useEffect(() => {
    let dead = false;
    listVersions(instance.component_key)
      .then((r) => { if (!dead) setVersions(sortVersionsDesc(r.data ?? [])); })
      .catch(() => { if (!dead) setVersions([]); });
    return () => { dead = true; };
  }, [instance.component_key]);
  const cur = instance.expected_version ?? '';
  const higher = (versions ?? []).filter((v) => !cur || compareVersions(v.version, cur) > 0);
  const noHigher = versions != null && higher.length === 0;

  // 配置产物面：挂载即拉（判「无配置产物禁用」）。
  const [targets, setTargets] = useState<ConfigTargetOut[] | null>(null);
  useEffect(() => {
    let dead = false;
    listConfigTargets()
      .then((r) => { if (!dead) setTargets((r.data ?? []).filter((x) => x.instance_id === instance.id)); })
      .catch(() => { if (!dead) setTargets([]); });
    return () => { dead = true; };
  }, [instance.id]);
  const noTargets = targets != null && targets.length === 0;

  // 升级面板状态
  const [versionPick, setVersionPick] = useState<number | ''>('');
  const [artifact, setArtifact] = useState('');
  useEffect(() => {
    if (higher.length > 0 && versionPick === '') setVersionPick(higher[0].id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [higher.length]);

  // 配置面板状态
  const [cfgTargetID, setCfgTargetID] = useState<number | ''>('');
  const [cfgVersions, setCfgVersions] = useState<Array<{ id: number; version_no: number; status: string; content_hash: string }>>([]);
  const [cfgVersionID, setCfgVersionID] = useState('');
  const [contentHash, setContentHash] = useState('');
  const [gate4, setGate4] = useState(false);
  const [deletion, setDeletion] = useState(false);
  useEffect(() => {
    if (targets && targets.length > 0 && cfgTargetID === '') setCfgTargetID(targets[0].id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [targets]);
  useEffect(() => {
    setCfgVersions([]);
    setCfgVersionID('');
    setContentHash('');
    if (cfgTargetID === '') return;
    listConfigVersions(Number(cfgTargetID))
      .then((r) => setCfgVersions(r.data.versions ?? []))
      .catch(() => setCfgVersions([]));
  }, [cfgTargetID]);
  useEffect(() => {
    const v = cfgVersions.find((x) => String(x.id) === cfgVersionID);
    setContentHash(v?.content_hash ?? '');
  }, [cfgVersionID, cfgVersions]);

  // 下线面板状态
  const [purge, setPurge] = useState(false);
  const [confirmPurge, setConfirmPurge] = useState(false);

  const fail = (e: unknown) => {
    setErr(t('dc.lc.blocked', { m: e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e) }));
  };

  const submitUpgrade = async () => {
    setBusy(true);
    setErr(null);
    try {
      const r = await createDeployOrder({
        component_keys: [instance.component_key],
        versions: versionPick ? { [instance.component_key]: Number(versionPick) } : {},
        host_ids: [instance.host_id],
        order_type: 'upgrade',
        exec_mode: 'execute',
        ...(artifact.trim() ? { artifacts: { [instance.component_key]: { source: 'local_file', path: artifact.trim() } } } : {}),
      });
      navigate('/deploy-center');
      void r;
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };

  const submitConfig = async () => {
    if (!Number(cfgVersionID)) {
      setErr(t('dc.lc.errCfgVer'));
      return;
    }
    setBusy(true);
    setErr(null);
    try {
      await createDeployOrder({
        component_keys: [], versions: {}, host_ids: [],
        order_type: 'config_update', exec_mode: 'execute',
        config_version_id: Number(cfgVersionID), content_hash: contentHash,
        gate4_confirm: gate4, deletion_confirm: deletion,
      });
      navigate('/deploy-center');
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };

  const submitOffline = async () => {
    if (purge && !confirmPurge) {
      setConfirmPurge(true);
      return;
    }
    setBusy(true);
    setErr(null);
    try {
      await createDeployOrder({
        component_keys: [instance.component_key],
        versions: {},
        host_ids: [instance.host_id],
        order_type: 'uninstall',
        exec_mode: 'execute',
        purge_data: purge,
      });
      navigate('/deploy-center');
    } catch (e) {
      fail(e);
    } finally {
      setBusy(false);
    }
  };

  const sel = 'border-input bg-background h-8 rounded-xl border px-2 text-xs';
  if (!canWrite) return null;
  return (
    <span className="inline-flex flex-col items-start gap-1">
      <span className="inline-flex flex-wrap items-center gap-1.5">
        <Button
          size="sm" variant="outline" disabled={noHigher}
          title={noHigher ? t('host.inst.latestNote') : undefined}
          onClick={() => setPanel(panel === 'upgrade' ? null : 'upgrade')} aria-expanded={panel === 'upgrade'}
        >
          {t('host.inst.upgrade')}
        </Button>
        <Button
          size="sm" variant="outline" disabled={noTargets}
          title={noTargets ? t('host.inst.noCfgTarget') : undefined}
          onClick={() => setPanel(panel === 'config' ? null : 'config')} aria-expanded={panel === 'config'}
        >
          {t('host.inst.configUpdate')}
        </Button>
        <Button
          size="sm" variant="outline"
          onClick={() => setPanel(panel === 'offline' ? null : 'offline')} aria-expanded={panel === 'offline'}
        >
          {t('host.inst.offline')}
        </Button>
        {noHigher && <span className="text-muted-foreground text-xs">{t('host.inst.latest')}</span>}
      </span>

      {panel === 'upgrade' && (
        <span className="mt-1 flex w-full min-w-72 flex-col gap-2 rounded-xl border p-2">
          <span className="text-muted-foreground text-xs">{t('host.inst.currentVer', { v: cur || '—' })}</span>
          <label className="flex items-center gap-2 text-xs">
            <span className="text-muted-foreground">{t('dc.lc.targetVersion')}</span>
            <select className={sel} value={versionPick} onChange={(e) => setVersionPick(e.target.value ? Number(e.target.value) : '')}>
              {higher.map((v) => (
                <option key={v.id} value={v.id}>{v.version}{v.digest_pending ? t('dc.lc.unlocked') : ''}</option>
              ))}
            </select>
          </label>
          <label className="flex items-center gap-2 text-xs">
            <span className="text-muted-foreground">{t('dc.lc.artifactPath')}</span>
            <Input className="h-8 flex-1" value={artifact} onChange={(e) => setArtifact(e.target.value)} />
          </label>
          {err && <span className="text-xs text-[var(--state-down-text)]">{err}</span>}
          <span>
            <Button size="sm" disabled={busy || !versionPick} onClick={() => void submitUpgrade()}>{t('dc.lc.create')}</Button>
          </span>
        </span>
      )}

      {panel === 'config' && (
        <span className="mt-1 flex w-full min-w-72 flex-col gap-2 rounded-xl border p-2">
          {targets && targets.length > 1 && (
            <label className="flex items-center gap-2 text-xs">
              <span className="text-muted-foreground">{t('host.inst.cfgTarget')}</span>
              <select className={sel} value={cfgTargetID} onChange={(e) => setCfgTargetID(e.target.value ? Number(e.target.value) : '')}>
                {targets.map((x) => (
                  <option key={x.id} value={x.id}>{x.file_path}</option>
                ))}
              </select>
            </label>
          )}
          <label className="flex items-center gap-2 text-xs">
            <span className="text-muted-foreground">{t('host.inst.cfgVersion')}</span>
            <select className={sel} value={cfgVersionID} onChange={(e) => setCfgVersionID(e.target.value)}>
              <option value="">{t('dc.lc.pickVersion')}</option>
              {cfgVersions.map((v) => (
                <option key={v.id} value={v.id}>v{v.version_no} · {v.status}</option>
              ))}
            </select>
          </label>
          {contentHash && <span className="text-muted-foreground font-mono text-xs">{t('dc.lc.contentHash')}: {contentHash.slice(0, 16)}…</span>}
          <label className="flex items-start gap-2 text-xs">
            <Checkbox checked={gate4} onCheckedChange={(v) => setGate4(v === true)} />
            <span>{t('dc.lc.gate4')}</span>
          </label>
          <label className="flex items-start gap-2 text-xs">
            <Checkbox checked={deletion} onCheckedChange={(v) => setDeletion(v === true)} />
            <span>{t('dc.lc.deletion')}</span>
          </label>
          {err && <span className="text-xs text-[var(--state-down-text)]">{err}</span>}
          <span>
            <Button size="sm" disabled={busy || !cfgVersionID} onClick={() => void submitConfig()}>{t('dc.lc.create')}</Button>
          </span>
        </span>
      )}

      {panel === 'offline' && (
        <span className="mt-1 flex w-full min-w-72 flex-col gap-2 rounded-xl border p-2">
          <span className="text-xs">{t('host.inst.offlineConfirm')}</span>
          <label className="flex items-center gap-2 text-xs">
            <Checkbox checked={purge} onCheckedChange={(v) => { setPurge(v === true); setConfirmPurge(false); }} />
            <span>{t('dc.lc.purgeData')}</span>
          </label>
          {purge && confirmPurge && <span className="text-xs text-[var(--state-down-text)]">{t('dc.lc.purgeConfirm')}</span>}
          {err && <span className="text-xs text-[var(--state-down-text)]">{err}</span>}
          <span>
            <Button size="sm" variant="destructive" disabled={busy} onClick={() => void submitOffline()}>
              {purge && confirmPurge ? t('dc.lc.confirmPurge') : t('host.inst.offline')}
            </Button>
          </span>
        </span>
      )}
    </span>
  );
}

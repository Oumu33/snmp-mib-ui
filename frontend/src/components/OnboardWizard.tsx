// OnboardWizard —— 七步纳管向导（WP-03 遗留补完线 devicepage；SPEC 6.1.5 七步语义 × 任务步名）：
// 步1 基本信息 → 步2 凭据绑定 → 步3 连通与分类巡检 → 步4 采集模块选择 → 步5 采集计划
//   → 步6 归属主机/采集器 → 步7 确认落档。
// 纪律：每步可回退；步3 巡检不过原因显形且「下一步」禁用（不许跳过）；巡检结论不进前端提交报文
// （落档以服务端 onboard-commit 重验为准，无造假通道）；步间推进即 PUT 持久化（回退/中断不丢档）；
// 落档结果=服务端推导缺步清单（缺步→纳管未完成，与建档/CSV 导入口径一致）。
import { useMemo, useState } from 'react';
import { Loader2 } from 'lucide-react';
import {
  createDevice, updateDevice, onboardInspect, onboardCommit,
  listHosts, getHost, listComponents, ApiRequestError,
  type DeviceOut, type DeviceWriteIn, type CredentialOut, type DeviceGroupOut,
  type OnboardInspectOut,
} from '../api/client';
import { InfoTip } from '@/components/InfoTip';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { useI18n } from '@/i18n';
import type { MsgKey } from '@/i18n/zh';

// 双语（ 件一·7； 面1 入字典）：步骤名/档名/分档表/模块目录一律走字典键
// （ow.stepTitle.* / dev.tier.* / ow.intervals.* / ow.module.*），渲染期经 t() 取词，切语言即时生效。
const STEP_COUNT = 7;
const STEP_KEYS = ['core', 'aggregation', 'access'] as const;
const SNMP_KIND: Record<string, string> = { v2c: 'snmp_v2c', v3: 'snmp_v3' };
// 采集模块目录（DefaultSetModules 同源口径——对象清单由后端从 configgen 登记表落库，前端只呈现名称；
// 文案走字典 ow.module.*）
const MODULE_CATALOG: Array<{ key: string }> = [
  { key: 'system_poll' },
  { key: 'if_mib' },
  { key: 'entity_health' },
  { key: 'entity_assets' },
  { key: 'system_assets' },
  { key: 'ups' },
];
const stepTitleKey = (n: number): MsgKey => `ow.stepTitle.${n}` as MsgKey;
const moduleLabelKey = (k: string): MsgKey => `ow.module.${k}` as MsgKey;

interface WizardBasic {
  name: string; mgmt_ip: string; business_ip: string; vendor: string; model: string;
  firmware: string; device_type: string; site: string; group_id: number | null; port: number;
}

const EMPTY_BASIC: WizardBasic = {
  name: '', mgmt_ip: '', business_ip: '', vendor: '', model: '',
  firmware: '', device_type: '', site: '', group_id: null, port: 161,
};

export function OnboardWizard({ devices, creds, groups, seedDeviceId, onClose, onDone }: {
  devices: DeviceOut[];
  creds: CredentialOut[];
  groups: DeviceGroupOut[];
  seedDeviceId: number | null;
  onClose: () => void;
  onDone: (msg: string) => void;
}) {
  const { t } = useI18n();
  // 采集档名（渲染期经字典 dev.tier.* 取词）
  const tierLabel = (k: string) => (STEP_KEYS.includes(k as typeof STEP_KEYS[number]) ? t(`dev.tier.${k}` as MsgKey) : k);
  const [step, setStep] = useState(1);
  const [mode, setMode] = useState<'new' | 'resume'>(seedDeviceId ? 'resume' : 'new');
  const [deviceId, setDeviceId] = useState<number | null>(seedDeviceId);
  const [basic, setBasic] = useState<WizardBasic>(EMPTY_BASIC);
  const [snmpVersion, setSnmpVersion] = useState('');
  const [credentialId, setCredentialId] = useState<number | null>(null);
  const [inspect, setInspect] = useState<OnboardInspectOut | null>(null);
  const [inspecting, setInspecting] = useState(false);
  const [ifindex, setIfindex] = useState<'enabled' | 'disabled' | 'unconfirmed'>('unconfirmed');
  const [modules, setModules] = useState<string[]>([]);
  const [collectTier, setCollectTier] = useState('access');
  const [dataMode, setDataMode] = useState('pull');
  const [collectInterval, setCollectInterval] = useState<number | null>(null);
  const [hostId, setHostId] = useState<number | null>(null);
  const [collectorId, setCollectorId] = useState<number | null>(null);
  const [hosts, setHosts] = useState<Array<{ id: number; name: string }>>([]);
  const [insts, setInsts] = useState<Array<{ id: number; name: string; component_key: string; host_id: number }>>([]);
  const [refsLoaded, setRefsLoaded] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [commitResult, setCommitResult] = useState<{ status: string; missing: string[]; mibNote: string; verifyNote: string } | null>(null);

  const resumeCandidates = useMemo(() => devices.filter((d) => d.onboarding_status !== 'complete'), [devices]);
  const credChoices = useMemo(() => creds.filter((c) => {
    if (c.kind !== 'snmp_v2c' && c.kind !== 'snmp_v3') return false;
    const want = SNMP_KIND[snmpVersion];
    return !want || c.kind === want;
  }), [creds, snmpVersion]);
  const hostInsts = useMemo(() => insts.filter((i) => hostId == null || i.host_id === hostId), [insts, hostId]);

  const errMsg = (e: unknown) => (e instanceof ApiRequestError ? e.message : String(e));

  // 基本字段全量载荷（DeviceWriteIn 必填项齐；data_mode/collect_tier 空串=按 API 缺省，最小集语义不覆盖现值）
  const buildBasicPayload = (): DeviceWriteIn => ({
    name: basic.name.trim(), mgmt_ip: basic.mgmt_ip.trim(),
    business_ip: basic.business_ip.trim() ? basic.business_ip.trim() : null,
    vendor: basic.vendor.trim(), model: basic.model.trim(),
    firmware: basic.firmware.trim() ? basic.firmware.trim() : null,
    device_type: basic.device_type.trim(), site: basic.site.trim(),
    group_id: basic.group_id, port: basic.port || 161,
    data_mode: '', collect_tier: '',
  });

  const loadDeviceInto = (d: DeviceOut) => {
    setDeviceId(d.id);
    setBasic({
      name: d.name, mgmt_ip: d.mgmt_ip, business_ip: d.business_ip ?? '', vendor: d.vendor, model: d.model,
      firmware: d.firmware ?? '', device_type: d.device_type, site: d.site, group_id: d.group_id, port: d.port || 161,
    });
    setSnmpVersion(d.snmp_version ?? '');
    setCredentialId(d.credential_id);
    if (d.ifindex_persistent === 'enabled' || d.ifindex_persistent === 'disabled' || d.ifindex_persistent === 'unconfirmed') {
      setIfindex(d.ifindex_persistent);
    }
    // （ifindex_persistent 为后端字符串枚举；数值/其他值一律视为未确认）
    setCollectTier(d.collect_tier || 'access');
    setDataMode(d.data_mode || 'pull');
    setCollectInterval(d.collect_interval_sec ?? null);
    setHostId(d.host_id);
    setCollectorId(d.collector_instance_id);
  };

  // 步间推进即持久化（回退/中断不丢档；字段级校验权威在 API 层）
  const persistBasic = async () => {
    if (deviceId == null) {
      const r = await createDevice({ ...buildBasicPayload(), data_mode: '', collect_tier: '' });
      setDeviceId(r.data.id);
      return r.data.id;
    }
    await updateDevice(deviceId, buildBasicPayload());
    return deviceId;
  };

  const nextFrom1 = async () => {
    setError(null);
    if (mode === 'resume') {
      if (deviceId == null) { setError(t('ow.err.pickResume')); return; }
      setStep(2);
      return;
    }
    if (!basic.name.trim() || !basic.mgmt_ip.trim()) { setError(t('ow.err.nameIp')); return; }
    setBusy(true);
    try {
      await persistBasic();
      setStep(2);
    } catch (e) { setError(errMsg(e)); } finally { setBusy(false); }
  };

  const nextFrom2 = async () => {
    setError(null);
    if (!snmpVersion || credentialId == null) { setError(t('ow.err.snmpCred')); return; }
    if (deviceId == null) { setError(t('ow.err.noDevice')); return; }
    setBusy(true);
    try {
      await updateDevice(deviceId, { ...buildBasicPayload(), snmp_version: snmpVersion || null, credential_id: credentialId });
      setStep(3);
    } catch (e) { setError(errMsg(e)); } finally { setBusy(false); }
  };

  const runInspect = async () => {
    if (deviceId == null) return;
    setError(null);
    setInspecting(true);
    setInspect(null);
    try {
      const r = await onboardInspect(deviceId);
      setInspect(r.data);
    } catch (e) { setError(errMsg(e)); } finally { setInspecting(false); }
  };

  const nextFrom3 = () => {
    if (!inspect?.inspect_ok) { setError(t('ow.err.inspectFailed')); return; }
    setStep(4);
  };

  const loadRefs = async () => {
    if (refsLoaded) return;
    try {
      const [h, comps] = await Promise.all([listHosts('page_size=100'), listComponents('page_size=200')]);
      setHosts(h.data.map((x) => ({ id: x.id, name: x.name })));
      const collectClass = new Set(
        comps.data.filter((x) => x.category === 'snmp' || x.data_mode_applies === 1).map((x) => x.key),
      );
      const details = await Promise.all(h.data.map((x) => getHost(x.id).catch(() => null)));
      setInsts(
        details.flatMap((r) => (r ? (r.data.instances ?? []).map((i) => ({ id: i.id, name: i.name, component_key: i.component_key, host_id: 0 })) : []))
          .filter((i) => collectClass.has(i.component_key)),
      );
      setRefsLoaded(true);
    } catch (e) { setError(t('ow.err.refLoad', { err: errMsg(e) })); }
  };

  const goStep6 = async () => {
    if (modules.length === 0) { setError(t('ow.err.modulesRequired')); return; }
    setStep(6);
    void loadRefs();
  };

  const nextFrom6 = async () => {
    setError(null);
    if (hostId == null || collectorId == null) { setError(t('ow.err.hostCollector')); return; }
    if (deviceId == null) { setError(t('ow.err.noDevice')); return; }
    setBusy(true);
    try {
      await updateDevice(deviceId, {
        ...buildBasicPayload(),
        host_id: hostId, collector_instance_id: collectorId,
        collect_tier: collectTier, data_mode: dataMode,
        collect_interval_sec: collectInterval,
      });
      setStep(7);
    } catch (e) { setError(errMsg(e)); } finally { setBusy(false); }
  };

  const doCommit = async () => {
    if (deviceId == null) { setError(t('ow.err.noDevice')); return; }
    setError(null);
    setBusy(true);
    try {
      // 巡检结论不进报文：服务端重验连通/身份并推导缺步清单（客户端无法报“已通过”）
      const r = await onboardCommit(deviceId, {
        basic: {
          ...buildBasicPayload(),
          snmp_version: snmpVersion || null, credential_id: credentialId,
          collect_tier: collectTier, data_mode: dataMode, collect_interval_sec: collectInterval,
        },
        modules,
        ifindex_persistent: ifindex,
        identity_apply: true,
      });
      setCommitResult({
        status: r.data.onboarding_status,
        missing: r.data.missing_steps_detail ?? r.data.onboarding_missing_steps ?? [],
        mibNote: r.data.mib_match_note ?? '',
        verifyNote: r.data.verify_note ?? '',
      });
      onDone(r.data.onboarding_status === 'complete'
        ? t('ow.done.complete', { id: deviceId })
        : t('ow.done.incomplete', { id: deviceId, n: (r.data.missing_steps_detail ?? []).length }));
    } catch (e) { setError(errMsg(e)); } finally { setBusy(false); }
  };

  const goto = (n: number) => { setError(null); setStep(Math.min(7, Math.max(1, n))); };

  const stepHeader = (
    <div className="flex flex-wrap items-center gap-1.5">
      {Array.from({ length: STEP_COUNT }, (_, i) => {
        const n = i + 1;
        const active = n === step;
        const done = n < step;
        return (
          <button
            key={n}
            type="button"
            disabled={n >= step}
            onClick={() => goto(n)}
            className={`rounded-xl border px-2.5 py-0.5 text-xs ${
              active ? 'border-[var(--ring)] bg-primary/15 font-semibold text-[var(--accent-text)]'
                : done ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                  : 'border-border text-muted-foreground'}`}
          >
            {n}. {t(stepTitleKey(n))}{done ? ' ✓' : ''}
          </button>
        );
      })}
    </div>
  );

  return (
    <Card className="mb-4 max-w-5xl gap-4 px-5 py-4">
      <div className="flex items-center justify-between">
        <h4 className="text-sm font-semibold">{t('ow.title')}</h4>
        <Button variant="ghost" size="sm" onClick={onClose}>{t('ow.collapse')}</Button>
      </div>
      {stepHeader}

      {error && <Alert variant="destructive" className="py-2"><AlertDescription>{error}</AlertDescription></Alert>}

      {step === 1 && (
        <div className="space-y-3">
          <div className="flex gap-3">
            <Button size="sm" variant={mode === 'new' ? 'default' : 'outline'} onClick={() => { setMode('new'); setDeviceId(null); setBasic(EMPTY_BASIC); }}>{t('ow.step1.new')}</Button>
            <Button size="sm" variant={mode === 'resume' ? 'default' : 'outline'} onClick={() => setMode('resume')}>{t('ow.step1.resume')}</Button>
          </div>
          {mode === 'resume' ? (
            <div className="flex flex-col gap-1.5">
              <Label>{t('ow.step1.pickResume', { n: resumeCandidates.length })}</Label>
              <Select
                value={deviceId != null ? String(deviceId) : 'none'}
                onValueChange={(v) => {
                  const d = resumeCandidates.find((x) => x.id === Number(v));
                  if (d) { loadDeviceInto(d); }
                }}
              >
                <SelectTrigger className="w-96"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('ow.pleaseSelect')}</SelectItem>
                  {resumeCandidates.map((d) => (
                    <SelectItem key={d.id} value={String(d.id)}>
                      {t('ow.step1.candidate', { id: d.id, name: d.name, ip: d.mgmt_ip, n: (d.onboarding_missing_steps ?? []).length })}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
              {deviceId != null && <BasicFields basic={basic} setBasic={setBasic} groups={groups} />}
              <p className="text-muted-foreground text-xs">{t('ow.step1.resumeNote')}</p>
            </div>
          ) : (
            <BasicFields basic={basic} setBasic={setBasic} groups={groups} />
          )}
          <div className="flex items-center gap-3">
            <Button disabled={busy} onClick={nextFrom1}>{busy ? t('ow.saving') : t('ow.next.cred')}</Button>
            <span className="text-muted-foreground text-xs">{deviceId != null ? t('ow.step1.saved', { id: deviceId }) : t('ow.step1.willSave')}</span>
          </div>
        </div>
      )}

      {step === 2 && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.snmpVersion')}</Label>
              <Select value={snmpVersion || 'unset'} onValueChange={(v) => { setSnmpVersion(v === 'unset' ? '' : v); setCredentialId(null); }}>
                <SelectTrigger className="w-24"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="unset">{t('dev.unset')}</SelectItem>
                  <SelectItem value="v2c">v2c</SelectItem>
                  <SelectItem value="v3">v3</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('ow.step2.cred')}</Label>
              <Select value={credentialId != null ? String(credentialId) : 'none'} onValueChange={(v) => setCredentialId(v === 'none' ? null : Number(v))}>
                <SelectTrigger className="w-72"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('dev.noRef')}</SelectItem>
                  {credChoices.map((c) => (
                    <SelectItem key={c.id} value={String(c.id)}>{t('dev.credItem', { id: c.id, name: c.name, kind: c.kind, masked: c.secret_masked })}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.udpPort')}</Label>
              <Input type="number" className="w-24" value={basic.port} onChange={(e) => setBasic({ ...basic, port: Number(e.target.value) || 161 })} />
            </div>
          </div>
          {snmpVersion === 'v3' && (
            <p className="text-muted-foreground text-xs">{t('ow.step2.v3Note')}</p>
          )}
          <div className="flex items-center gap-3">
            <Button variant="outline" onClick={() => goto(1)}>{t('ow.prev')}</Button>
            <Button disabled={busy} onClick={nextFrom2}>{busy ? t('ow.saving') : t('ow.next.inspect')}</Button>
          </div>
        </div>
      )}

      {step === 3 && (
        <div className="space-y-3">
          <div className="flex items-center gap-3">
            <Button disabled={inspecting || deviceId == null} onClick={runInspect}>
              {inspecting ? <><Loader2 className="animate-spin" /> {t('ow.inspect.running')}</> : t('ow.inspect.run')}
            </Button>
            <span className="text-muted-foreground text-xs">{t('ow.inspect.note')}</span>
          </div>
          {inspect && (
            <div className="space-y-1.5">
              {inspect.steps.map((s) => (
                <div key={s.key} className="rounded border px-3 py-2 text-sm">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge variant="outline" className={s.ok ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                      : s.skipped ? 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]'
                        : 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]'}>
                      {s.skipped ? t('ow.inspect.skipped') : s.ok ? t('ow.inspect.pass') : t('ow.inspect.fail')}
                    </Badge>
                    <span className="font-medium">{s.label}</span>
                    {s.classification && <code className="text-muted-foreground text-xs">{s.classification}</code>}
                    {s.duration_ms != null && s.duration_ms > 0 && <span className="text-muted-foreground text-xs">{s.duration_ms}ms</span>}
                  </div>
                  {s.note && <p className="text-muted-foreground mt-1 text-xs leading-relaxed">{s.note}</p>}
                  {s.raw && (
                    <pre className="text-muted-foreground mt-1 overflow-x-auto text-xs">{JSON.stringify(s.raw, null, 1)}</pre>
                  )}
                </div>
              ))}
              <div className="flex flex-col gap-1.5">
                <Label>{t('ow.ifindex.label')}</Label>
                <Select value={ifindex} onValueChange={(v) => setIfindex(v as typeof ifindex)}>
                  <SelectTrigger className="w-48"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="enabled">{t('ow.ifindex.enabled')}</SelectItem>
                    <SelectItem value="disabled">{t('ow.ifindex.disabled')}</SelectItem>
                    <SelectItem value="unconfirmed">{t('ow.ifindex.unconfirmed')}</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              {!inspect.inspect_ok && (
                <Alert variant="destructive" className="py-2">
                  <AlertTitle>{t('ow.inspect.failedTitle')}</AlertTitle>
                  <AlertDescription>{t('ow.inspect.failedNote')}</AlertDescription>
                </Alert>
              )}
            </div>
          )}
          <div className="flex items-center gap-3">
            <Button variant="outline" onClick={() => goto(2)}>{t('ow.prev')}</Button>
            <Button disabled={!inspect?.inspect_ok} onClick={nextFrom3}>{t('ow.next.modules')}</Button>
          </div>
        </div>
      )}

      {step === 4 && (
        <div className="space-y-3">
          <p className="text-muted-foreground text-xs">{t('ow.modules.note')}</p>
          <div className="grid gap-2 md:grid-cols-2">
            {MODULE_CATALOG.map((m) => (
              <label key={m.key} className="flex items-start gap-2 rounded border px-3 py-2 text-sm">
                <Checkbox
                  checked={modules.includes(m.key)}
                  disabled={m.key === 'ups' && basic.device_type !== 'ups'}
                  onCheckedChange={(v) => setModules(v ? [...modules, m.key] : modules.filter((x) => x !== m.key))}
                />
                <span>{t(moduleLabelKey(m.key))}</span>
              </label>
            ))}
          </div>
          <div className="flex items-center gap-3">
            <Button variant="outline" onClick={() => goto(3)}>{t('ow.prev')}</Button>
            <Button disabled={modules.length === 0} onClick={() => { setError(null); goStep6(); }}>{t('ow.next.plan')}</Button>
          </div>
        </div>
      )}

      {step === 5 && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('ow.tier.label')}</Label>
              <Select value={collectTier} onValueChange={setCollectTier}>
                <SelectTrigger className="w-28"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="core">{t('dev.tier.core')}</SelectItem>
                  <SelectItem value="aggregation">{t('dev.tier.aggregation')}</SelectItem>
                  <SelectItem value="access">{t('dev.tier.access')}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('ow.dataMode.label')}</Label>
              <Select value={dataMode} onValueChange={setDataMode}>
                <SelectTrigger className="w-28"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="pull">pull</SelectItem>
                  <SelectItem value="push">push</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('ow.interval.label')}</Label>
              <Input type="number" className="w-28" value={collectInterval ?? ''} onChange={(e) => setCollectInterval(e.target.value ? Number(e.target.value) : null)} />
            </div>
          </div>
          <p className="text-muted-foreground text-xs">{t('ow.tierTable', { v: STEP_KEYS.includes(collectTier as typeof STEP_KEYS[number]) ? t(`ow.intervals.${collectTier}` as MsgKey) : t('ow.intervals.access') })}</p>
          <div className="flex items-center gap-3">
            <Button variant="outline" onClick={() => goto(4)}>{t('ow.prev')}</Button>
            <Button onClick={() => { setError(null); setStep(6); void loadRefs(); }}>{t('ow.next.host')}</Button>
          </div>
        </div>
      )}

      {step === 6 && (
        <div className="space-y-3">
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('ow.host.label')}</Label>
              <Select value={hostId != null ? String(hostId) : 'none'} onValueChange={(v) => { setHostId(v === 'none' ? null : Number(v)); setCollectorId(null); }}>
                <SelectTrigger className="w-56"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('dev.unset')}</SelectItem>
                  {hosts.map((h) => <SelectItem key={h.id} value={String(h.id)}>#{h.id} {h.name}</SelectItem>)}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('ow.collector.label')}</Label>
              <Select value={collectorId != null ? String(collectorId) : 'none'} onValueChange={(v) => setCollectorId(v === 'none' ? null : Number(v))}>
                <SelectTrigger className="w-72"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('dev.unset')}</SelectItem>
                  {hostInsts.map((i) => <SelectItem key={i.id} value={String(i.id)}>#{i.id} {i.name}（{i.component_key}）</SelectItem>)}
                </SelectContent>
              </Select>
            </div>
          </div>
          <p className="text-muted-foreground text-xs">{t('ow.oneCollector')}</p>
          <div className="flex items-center gap-3">
            <Button variant="outline" onClick={() => goto(5)}>{t('ow.prev')}</Button>
            <Button disabled={busy} onClick={nextFrom6}>{busy ? t('ow.saving') : t('ow.next.confirm')}</Button>
          </div>
        </div>
      )}

      {step === 7 && (
        <div className="space-y-3">
          <div className="grid gap-x-8 gap-y-1 text-sm md:grid-cols-2">
            <KV k={t('ow.kv.device')} v={deviceId != null ? `#${deviceId} ${basic.name}（${basic.mgmt_ip}:${basic.port}）` : '—'} />
            <KV k={t('ow.kv.credential')} v={t('ow.kv.credValue', { v: snmpVersion, cred: credentialId != null ? '#' + credentialId : '—' })} />
            <KV k={t('ow.kv.inspect')} v={inspect?.inspect_ok ? t('ow.kv.inspectOk') : t('ow.kv.inspectFail')} />
            <KV k={t('ow.kv.ifindex')} v={ifindex} />
            <KV k={t('ow.kv.modules')} v={modules.join(t('dev.joinSep')) || '—'} />
            <KV k={t('ow.kv.plan')} v={`${tierLabel(collectTier)} · ${dataMode}${collectInterval != null ? ` · ${collectInterval}s` : ''}`} />
            <KV k={t('ow.kv.ownership')} v={`${hostId != null ? t('ow.kv.hostN', { id: hostId }) : t('ow.kv.hostNone')} / ${collectorId != null ? t('ow.kv.instN', { id: collectorId }) : t('ow.kv.instNone')}`} />
          </div>
          <p className="text-muted-foreground flex items-center gap-1 text-xs leading-relaxed">
            {t('ow.commit.noteShort')}<InfoTip>{t('ow.commit.note')}</InfoTip>
          </p>
          {commitResult && (
            <Alert variant={commitResult.status === 'complete' ? 'success' : 'default'} className="py-2">
              <AlertTitle>{commitResult.status === 'complete' ? t('ow.commit.okTitle') : t('ow.commit.partialTitle')}</AlertTitle>
              <AlertDescription>
                {commitResult.status !== 'complete' && commitResult.missing.length > 0 && (
                  <ul className="mt-1 list-disc pl-4 text-xs">
                    {commitResult.missing.map((m, i) => <li key={i}>{m}</li>)}
                  </ul>
                )}
                {commitResult.mibNote && <p className="text-muted-foreground mt-1 text-xs">{t('ow.commit.mib', { note: commitResult.mibNote })}</p>}
                {commitResult.verifyNote && <p className="text-muted-foreground text-xs">{commitResult.verifyNote}</p>}
              </AlertDescription>
            </Alert>
          )}
          <div className="flex items-center gap-3">
            <Button variant="outline" onClick={() => goto(6)}>{t('ow.prev')}</Button>
            <Button disabled={busy || commitResult?.status === 'complete'} onClick={doCommit}>
              {busy ? t('ow.committing') : commitResult ? t('ow.commit.again') : t('ow.commit.run')}
            </Button>
            {commitResult && <Button variant="ghost" onClick={onClose}>{t('ow.close')}</Button>}
          </div>
        </div>
      )}
    </Card>
  );
}

function BasicFields({ basic, setBasic, groups }: { basic: WizardBasic; setBasic: (b: WizardBasic) => void; groups: DeviceGroupOut[] }) {
  const { t } = useI18n();
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap gap-3">
        <div className="flex min-w-52 flex-1 flex-col gap-1.5">
          <Label>{t('dev.form.name')}</Label>
          <Input value={basic.name} onChange={(e) => setBasic({ ...basic, name: e.target.value })} />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label>{t('ow.form.mgmtIp')}</Label>
          <Input value={basic.mgmt_ip} onChange={(e) => setBasic({ ...basic, mgmt_ip: e.target.value })} className="w-40" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label>{t('dev.form.businessIp')}</Label>
          <Input value={basic.business_ip} onChange={(e) => setBasic({ ...basic, business_ip: e.target.value })} className="w-36" />
        </div>
      </div>
      <div className="flex flex-wrap gap-3">
        <div className="flex flex-col gap-1.5">
          <Label>{t('ow.form.vendor')}</Label>
          <Input value={basic.vendor} onChange={(e) => setBasic({ ...basic, vendor: e.target.value })} className="w-28" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label>{t('ow.form.model')}</Label>
          <Input value={basic.model} onChange={(e) => setBasic({ ...basic, model: e.target.value })} className="w-28" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label>{t('dev.form.firmware')}</Label>
          <Input value={basic.firmware} onChange={(e) => setBasic({ ...basic, firmware: e.target.value })} className="w-28" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label>{t('ow.form.deviceType')}</Label>
          <Input value={basic.device_type} onChange={(e) => setBasic({ ...basic, device_type: e.target.value })} className="w-40" placeholder="switch" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label>{t('dev.form.site')}</Label>
          <Input value={basic.site} onChange={(e) => setBasic({ ...basic, site: e.target.value })} className="w-28" />
        </div>
        <div className="flex flex-col gap-1.5">
          <Label>{t('dev.form.group')}</Label>
          <Select value={basic.group_id != null ? String(basic.group_id) : 'none'} onValueChange={(v) => setBasic({ ...basic, group_id: v === 'none' ? null : Number(v) })}>
            <SelectTrigger className="w-44"><SelectValue /></SelectTrigger>
            <SelectContent>
              <SelectItem value="none">{t('dev.unset')}</SelectItem>
              {groups.map((g) => <SelectItem key={g.id} value={String(g.id)}>#{g.id} {g.name}</SelectItem>)}
            </SelectContent>
          </Select>
        </div>
      </div>
    </div>
  );
}

function KV({ k, v }: { k: string; v: React.ReactNode }) {
  return (
    <div className="flex gap-2">
      <span className="text-muted-foreground w-40 flex-none">{k}</span>
      <span className="min-w-0 break-all">{v == null || v === '' ? '—' : v}</span>
    </div>
  );
}

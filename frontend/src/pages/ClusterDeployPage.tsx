// 集群部署页：即选即部署——挑主机、逐台定角色、选版本（整群锁一版）直接下单；
// 下方组列表（在途组实时进度条为主位；已落定组默认一行摘要、展开才出明细，
// 终判与流程态合并为带时点小字；任一节点未知整组不涂绿）。
// 数据只来自真 API；拦截原因（扩容确认缺失/构成非法）由 API 422 原文明示，前端不预判不吞错。
import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  compareVersions, createClusterGroupDirect, fmtTime, getDeployOrder, getHost, listClusterDeployGroups,
  listHosts, listVersions, rollbackClusterGroup, rollbackClusterUpgrade, runClusterGroupVerdict, startClusterUpgrade, ApiRequestError,
  type ClusterGroupOut, type ClusterVerdictOut, type DeployOrderOut, type HostOut, type OrderHostSummaryOut,
} from '../api/client';
import { OrderStepSummaryLine, ResumeOrderControl, StepStatusBadge } from '../components/OrderSteps';
import { OrderProgressBar } from '../components/OrderProgressBar';
import { X } from 'lucide-react';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { useI18n } from '@/i18n';

// 角色/组状态 → 词条键（渲染期 t() 现取词，模块顶层不存放 tr 结果——纪律见 i18n/tr.ts）。
const ROLE_KEY: Record<'insert' | 'select' | 'storage' | 'auth', 'cl.role.insert' | 'cl.role.select' | 'cl.role.storage' | 'cl.role.auth'> = {
  insert: 'cl.role.insert',
  select: 'cl.role.select',
  storage: 'cl.role.storage',
  auth: 'cl.role.auth',
};
const STATUS_KEY: Record<string, 'cl.status.planning' | 'cl.status.failedPlanning' | 'cl.status.dispatched' | 'cl.status.verdictGreen' | 'cl.status.verdictNongreen' | 'cl.status.rolledBack' | 'cl.status.rollbackIncomplete'> = {
  planning: 'cl.status.planning',
  failed_planning: 'cl.status.failedPlanning',
  dispatched: 'cl.status.dispatched',
  verdict_green: 'cl.status.verdictGreen',
  verdict_nongreen: 'cl.status.verdictNongreen',
  rolled_back: 'cl.status.rolledBack',
  rollback_incomplete: 'cl.status.rollbackIncomplete',
};

// 角色 → 组件键/端口（冲突提示与版本交集用）。vmauth 必带：至少一台勾 auth 才许下单（API 同闸）。
const ROLES4 = [
  { role: 'storage', key: 'vmstorage', port: 8482 },
  { role: 'insert', key: 'vminsert', port: 8480 },
  { role: 'select', key: 'vmselect', port: 8481 },
  { role: 'auth', key: 'vmauth', port: 8427 },
] as const;
type Role4 = (typeof ROLES4)[number]['role'];
type Draft = { host_id: number; roles: Record<Role4, boolean> };

// ---- 即选即部署（一屏直选）：挑主机 → 逐台勾角色 → 定副本 → 选版本 → 下单 ----
function ClusterDirectPanel({ hosts, canWrite, onDone }: { hosts: HostOut[]; canWrite: boolean; onDone: () => void }) {
  const { t, lang } = useI18n();
  const joinSep = lang === 'en' ? ', ' : '、';
  const roleSep = lang === 'en' ? '+' : '＋';
  const roleEq = lang === 'en' ? '=' : '＝';
  const [name, setName] = useState('vm-cluster');
  const [drafts, setDrafts] = useState<Draft[]>([]);
  const [versionOpts, setVersionOpts] = useState<string[]>([]);
  const [version, setVersion] = useState('');
  const [authUser, setAuthUser] = useState('mibui');
  const [authPass, setAuthPass] = useState('');
  const [execMode, setExecMode] = useState<'dry_run' | 'execute'>('execute');
  const [deployMode, setDeployMode] = useState<'docker' | 'systemd'>('docker');
  const [scaleAck, setScaleAck] = useState(false);
  const [busy, setBusy] = useState(false);
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const [hostInst, setHostInst] = useState<Record<number, Array<{ component_key: string; status: string }>>>({});
  // 分步向导（选主机→配角色→确认下单）：step 只管呈现，全状态留在本组件、翻步不丢。
  const [step, setStep] = useState(1);

  const realHosts = useMemo(() => hosts.filter((h) => !h.demo), [hosts]);
  const hostById = useMemo(() => new Map(realHosts.map((h) => [h.id, h])), [realHosts]);

  // 整群锁一版：四组件版本号交集（去 v 前缀归一）。
  useEffect(() => {
    Promise.all(ROLES4.map((r) => listVersions(r.key).catch(() => null))).then((lists) => {
      const sets = lists.map((l) => new Set((l?.data ?? []).map((v) => v.version.replace(/^v/, ''))));
      if (sets.some((s) => s.size === 0)) return;
      const inter = [...sets[0]].filter((v) => sets.every((s) => s.has(v))).sort((a, b) => compareVersions(b, a));
      setVersionOpts(inter);
      if (inter.length > 0) setVersion((cur) => (cur && inter.includes(cur) ? cur : inter[0]));
    });
  }, []);

  // 已勾主机的既有实例（端口冲突当场提示用）。
  useEffect(() => {
    drafts.forEach((d) => {
      if (hostInst[d.host_id]) return;
      getHost(d.host_id).then((r) => setHostInst((cur) => ({ ...cur, [d.host_id]: (r.data.instances ?? []).filter((i) => i.status !== 'undeployed').map((i) => ({ component_key: i.component_key, status: i.status })) }))).catch(() => undefined);
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [drafts]);

  const toggleHost = (id: number) => {
    setDrafts((cur) => {
      if (cur.some((d) => d.host_id === id)) return cur.filter((d) => d.host_id !== id);
      const hasAuth = cur.some((d) => d.roles.auth);
      return [...cur, { host_id: id, roles: { storage: true, insert: true, select: true, auth: !hasAuth } }];
    });
  };
  const setRole = (id: number, role: Role4, v: boolean) => {
    setDrafts((cur) => cur.map((d) => (d.host_id === id ? { ...d, roles: { ...d.roles, [role]: v } } : d)));
  };

  const nodes = useMemo(
    () => drafts
      .map((d) => ({ host_id: d.host_id, roles: ROLES4.filter((r) => d.roles[r.role]).map((r) => r.role) }))
      .filter((n) => n.roles.length > 0),
    [drafts],
  );
  const shards = useMemo(() => drafts.filter((d) => d.roles.storage).length, [drafts]);
  // 分片/副本均由 storage 台数派生（明示、不用手填）：分片＝storage 台数，副本＝台数≥2 时 2、单台 1。
  const rf = shards >= 2 ? 2 : 1;
  const conflicts = useMemo(() => {
    const out: string[] = [];
    drafts.forEach((d) => {
      ROLES4.forEach(({ role, key, port }) => {
        if (d.roles[role] && (hostInst[d.host_id] ?? []).some((i) => i.component_key === key)) {
          out.push(t('cl.b.conflict', { name: String(hostById.get(d.host_id)?.name ?? d.host_id), key, port }));
        }
      });
    });
    return out;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [drafts, hostInst, hostById]);

  const submit = async () => {
    setMsg(null);
    if (nodes.length === 0) return setMsg({ ok: false, text: t('cl.direct.errNoNodes') });
    if (shards === 0) return setMsg({ ok: false, text: t('cl.direct.errNoStorage') });
    if (!nodes.some((n) => n.roles.includes('auth'))) return setMsg({ ok: false, text: t('cl.direct.errNoAuth') });
    if (!scaleAck) return setMsg({ ok: false, text: t('cl.b.errScaleAck') });
    if (!version) return setMsg({ ok: false, text: t('cl.b.errVersion') });
    if (!authPass) return setMsg({ ok: false, text: t('cl.b.errAuthPass') });
    setBusy(true);
    try {
      const r = await createClusterGroupDirect({
        name, tier: 'mixed', shards, replication_factor: rf, version,
        nodes,
        vmauth_username: authUser, vmauth_password: authPass,
        exec_mode: execMode, deploy_mode: deployMode, scale_ack: true,
      });
      setMsg({ ok: true, text: t('cl.b.created', { id: r.data.id, orders: r.orders.map((o) => `#${o}`).join(joinSep) }) });
      onDone();
    } catch (e) {
      setMsg({ ok: false, text: e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e) });
    } finally {
      setBusy(false);
    }
  };

  const sel = 'border-input bg-background h-9 w-full rounded-xl border px-3 text-sm';

  const conflictAlert = conflicts.length > 0 ? (
    <Alert variant="destructive"><AlertDescription className="text-xs">{conflicts.join(joinSep)}</AlertDescription></Alert>
  ) : null;

  const stepLabels = [t('cl.wiz.stepHosts'), t('cl.wiz.stepRoles'), t('cl.wiz.stepConfirm')];

  return (
    <Card>
      <CardHeader><CardTitle className="text-sm">{t('cl.direct.title')}</CardTitle></CardHeader>
      <CardContent className="space-y-3">
        {/* 分步向导头：当前步高亮；已走过的步可点回（状态不丢），未到的步不可跳 */}
        <div className="flex flex-wrap items-center gap-2">
          {stepLabels.map((label, idx) => {
            const n = idx + 1;
            const cls = n === step
              ? 'rounded-full bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground'
              : n < step
                ? 'cursor-pointer rounded-full border px-2.5 py-1 text-xs'
                : 'rounded-full border px-2.5 py-1 text-xs text-muted-foreground';
            return (
              <span key={label} className={cls} onClick={n < step ? () => setStep(n) : undefined}>
                {n}. {label}
              </span>
            );
          })}
        </div>

        {step === 1 && (
        <>
        {/* 第一步：只勾主机（紧凑清单，无角色控件） */}
        <div className="space-y-1">
          <div className="flex items-center gap-2">
            <span className="text-xs text-muted-foreground">{t('cl.direct.hostsLabel')}</span>
            <span className="text-xs text-muted-foreground">{t('cl.direct.pickedCount', { n: drafts.length })}</span>
          </div>
          <div className="rounded-xl border p-2">
            {realHosts.length === 0 && <div className="text-xs text-muted-foreground">{t('cl.tpl.noHosts')}</div>}
            {realHosts.map((h) => {
              const draft = drafts.find((d) => d.host_id === h.id);
              return (
                <div key={h.id} className="flex flex-wrap items-center gap-3 border-b py-1.5 text-xs last:border-b-0">
                  <label className="flex min-w-52 items-center gap-1">
                    <Checkbox checked={!!draft} onCheckedChange={() => toggleHost(h.id)} />
                    <span className="font-medium">{h.name}</span>
                    <span className="text-muted-foreground">({h.mgmt_ip})</span>
                    {h.agent?.status === 'online'
                      ? <span className="text-[var(--state-ok-text)]">{t('cl.direct.agentOnline')}</span>
                      : <span className="text-muted-foreground">{t('cl.direct.agentOffline')}</span>}
                  </label>
                </div>
              );
            })}
          </div>
        </div>
        <div className="flex items-center gap-3">
          <Button size="sm" onClick={() => setStep(2)} disabled={drafts.length === 0} title={drafts.length === 0 ? t('cl.wiz.needHosts') : undefined}>{t('cl.wiz.next')}</Button>
        </div>
        </>
        )}

        {step === 2 && (
        <>
        {/* 第二步：只对已选主机出角色选择（移除与第一步同一份状态） */}
        {drafts.length > 0 && (
          <div className="space-y-1">
            <span className="text-xs text-muted-foreground">{t('cl.direct.rolesLabel')}</span>
            <div className="rounded-xl border p-2">
              {drafts.map((d) => {
                const h = hostById.get(d.host_id);
                if (!h) return null;
                return (
                  <div key={d.host_id} className="flex flex-wrap items-center gap-3 border-b py-1.5 text-xs last:border-b-0">
                    <span className="min-w-52 font-medium">{h.name}<span className="text-muted-foreground"> ({h.mgmt_ip})</span></span>
                    {ROLES4.map(({ role }) => (
                      <label key={role} className="flex items-center gap-1">
                        <Checkbox checked={d.roles[role]} onCheckedChange={(v) => setRole(d.host_id, role, !!v)} />
                        {t(ROLE_KEY[role])}
                      </label>
                    ))}
                    <Button size="sm" variant="ghost" className="ml-auto" onClick={() => toggleHost(d.host_id)}>
                      <X /> {t('cl.direct.remove')}
                    </Button>
                  </div>
                );
              })}
            </div>
          </div>
        )}
        {conflictAlert}
        <div className="flex items-center gap-3">
          <Button size="sm" variant="outline" onClick={() => setStep(1)}>{t('cl.wiz.back')}</Button>
          <Button size="sm" onClick={() => setStep(3)} disabled={nodes.length === 0}>{t('cl.wiz.next')}</Button>
          {nodes.length === 0 && drafts.length > 0 && <span className="text-xs text-muted-foreground">{t('cl.wiz.needRoles')}</span>}
        </div>
        </>
        )}

        {step === 3 && (
        <>
        <div className="grid grid-cols-2 gap-3 md:grid-cols-4">
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t('cl.b.name')}</span>
            <Input value={name} onChange={(e) => setName(e.target.value)} />
          </label>
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t('cl.b.versionLabel')}</span>
            <select className={sel} value={version} onChange={(e) => setVersion(e.target.value)}>
              {versionOpts.length === 0 && <option value="">{t('cl.b.unselected')}</option>}
              {versionOpts.map((v) => <option key={v} value={v}>{v}</option>)}
            </select>
          </label>
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t('cl.b.deployMode')}</span>
            <select className={sel} value={deployMode} onChange={(e) => setDeployMode(e.target.value as typeof deployMode)}>
              <option value="docker">docker</option>
              <option value="systemd">systemd</option>
            </select>
          </label>
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t('cl.b.execMode')}</span>
            <select className={sel} value={execMode} onChange={(e) => setExecMode(e.target.value as typeof execMode)}>
              <option value="dry_run">{t('cl.b.optDryRun')}</option>
              <option value="execute">{t('cl.b.optExecute')}</option>
            </select>
          </label>
        </div>

        <div className="flex flex-wrap items-center gap-x-6 gap-y-2 text-xs">
          <span>{t('cl.direct.summary', { nodes: nodes.length, shards, rf })}</span>
        </div>
        {nodes.length > 0 && (
          <div className="text-xs text-muted-foreground">
            {nodes.map((n) => `${hostById.get(n.host_id)?.name ?? n.host_id}${roleEq}${n.roles.map((r) => t(ROLE_KEY[r])).join(roleSep)}`).join(joinSep)}
          </div>
        )}
        {conflictAlert}

        <div className="grid grid-cols-2 gap-3 md:grid-cols-3">
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t('cl.b.authUser')}</span>
            <Input value={authUser} onChange={(e) => setAuthUser(e.target.value)} />
          </label>
          <label className="space-y-1">
            <span className="text-xs text-muted-foreground">{t('cl.b.authPass')}</span>
            <Input type="password" value={authPass} onChange={(e) => setAuthPass(e.target.value)} />
          </label>
          <label className="flex items-end gap-2 pb-2">
            <Checkbox checked={scaleAck} onCheckedChange={(v) => setScaleAck(!!v)} />
            <span className="text-xs">{t('cl.b.scaleAck')}</span>
          </label>
        </div>

        <div className="flex flex-wrap items-center gap-3">
          <Button size="sm" variant="outline" onClick={() => setStep(2)}>{t('cl.wiz.back')}</Button>
          {canWrite ? (
            <Button size="sm" onClick={submit} disabled={busy}>{t('cl.direct.submit')}</Button>
          ) : (
            <div className="text-xs text-muted-foreground">{t('cl.dispatch.readonly')}</div>
          )}
          <span className="text-xs text-muted-foreground">{t('cl.direct.deploySummary', { n: nodes.length, s: shards, r: rf })}</span>
        </div>
        {msg && <Alert variant={msg.ok ? 'default' : 'destructive'}><AlertDescription className="text-xs">{msg.text}</AlertDescription></Alert>}
        </>
        )}
      </CardContent>
    </Card>
  );
}

export default function ClusterDeployPage({ role }: { role: string | null }) {
  const { t, lang } = useI18n();
  const joinSep = lang === 'en' ? ', ' : '、';
  const canWrite = role === 'admin' || role === 'operator';
  const [hosts, setHosts] = useState<HostOut[]>([]);
  const [groups, setGroups] = useState<ClusterGroupOut[]>([]);
  const [verdicts, setVerdicts] = useState<Record<number, ClusterVerdictOut>>({});
  const [openDetail, setOpenDetail] = useState<Record<number, boolean>>({});
  // 已落定组默认折叠：openHistory 记手动展开/收起的覆盖态。
  const [openHistory, setOpenHistory] = useState<Record<number, boolean>>({});
  const [openDanger, setOpenDanger] = useState<Record<number, boolean>>({});
  // ：组行内各单步进——展开态＋逐单详情缓存（order_id → 订单＋步进）。
  const [openSteps, setOpenSteps] = useState<Record<number, boolean>>({});
  // ：整群升级表单（展开态＋目标版本输入）。
  const [openUpgrade, setOpenUpgrade] = useState<Record<number, boolean>>({});
  const [upgradeVersion, setUpgradeVersion] = useState<Record<number, string>>({});
  const [orderSteps, setOrderSteps] = useState<Record<number, { order: DeployOrderOut; hosts: OrderHostSummaryOut[] } | { err: string }>>({});

  const loadGroupOrderSteps = (g: ClusterGroupOut) => {
    for (const oid of [...g.order_ids, ...(g.upgrade_state?.order_ids ?? [])]) {
      if (orderSteps[oid]) continue;
      getDeployOrder(oid)
        .then((d) => setOrderSteps((cur) => ({ ...cur, [oid]: { order: d.data.order, hosts: d.data.hosts ?? [] } })))
        .catch((e) => setOrderSteps((cur) => ({ ...cur, [oid]: { err: e instanceof ApiRequestError ? e.message : String(e) } })));
    }
  };

  const toggleGroupSteps = (g: ClusterGroupOut) => {
    const next = !openSteps[g.id];
    setOpenSteps((cur) => ({ ...cur, [g.id]: next }));
    if (next) loadGroupOrderSteps(g);
  };

  const refreshGroupOrder = (oid: number) => {
    getDeployOrder(oid)
      .then((d) => setOrderSteps((cur) => ({ ...cur, [oid]: { order: d.data.order, hosts: d.data.hosts ?? [] } })))
      .catch(() => undefined);
    load();
  };
  const [dispatchMsg, setDispatchMsg] = useState<{ ok: boolean; text: string } | null>(null);
  const hostById = useMemo(() => new Map(hosts.map((h) => [h.id, h])), [hosts]);

  const load = useCallback(() => {
    listHosts().then((r) => setHosts(r.data ?? [])).catch(() => setHosts([]));
    listClusterDeployGroups().then((r) => setGroups(r.data ?? [])).catch(() => setGroups([]));
  }, []);
  useEffect(() => load(), [load]);

  // 在途组实时刷新：任一组有在途单时 4 秒轮询（进度条自动推进），
  // 全部落定即停（主聊实测旧版 60 秒静置无刷新，本轮询补此缺口）。
  const anyActiveGroup = groups.some((g) => g.progress?.active);
  useEffect(() => {
    if (!anyActiveGroup) return;
    const iv = setInterval(load, 4000);
    return () => clearInterval(iv);
  }, [anyActiveGroup, load]);

  const runVerdict = async (id: number) => {
    try {
      const r = await runClusterGroupVerdict(id);
      setVerdicts((cur) => ({ ...cur, [id]: r.data }));
      load();
    } catch (e) {
      setDispatchMsg({ ok: false, text: e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e) });
    }
  };

  const rollback = async (id: number) => {
    if (!window.confirm(t('cl.confirmRollback', { id }))) return;
    try {
      const r = await rollbackClusterGroup(id);
      const fail = r.data.failures.length > 0
        ? t('cl.rbBlocked', { list: r.data.failures.map((f) => t('cl.rbBlockedItem', { k: f.component_key, id: f.host_id, reason: f.reason })).join(joinSep) })
        : '';
      setDispatchMsg({ ok: true, text: t('cl.rbDone', { id, orders: r.data.retire_order_ids.map((o) => `#${o}`).join(joinSep), fail }) });
      load();
    } catch (e) {
      setDispatchMsg({ ok: false, text: e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e) });
    }
  };

  const startUpgrade = async (id: number) => {
    const version = (upgradeVersion[id] ?? '').trim();
    if (!version) return;
    try {
      await startClusterUpgrade(id, version);
      setDispatchMsg({ ok: true, text: t('cl.upgrade.started', { id, v: version }) });
      setOpenUpgrade((cur) => ({ ...cur, [id]: false }));
      load();
    } catch (e) {
      setDispatchMsg({ ok: false, text: e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e) });
    }
  };

  const rollbackUpgrade = async (id: number) => {
    if (!window.confirm(t('cl.upgrade.confirmRollback', { id }))) return;
    try {
      await rollbackClusterUpgrade(id);
      setDispatchMsg({ ok: true, text: t('cl.upgrade.rbStarted', { id }) });
      load();
    } catch (e) {
      setDispatchMsg({ ok: false, text: e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e) });
    }
  };

  // 组分流（2026-12-10 终版，用户亲点）：历史组（已回滚/组建失败）在本页
  // 零呈现——无列表、无折叠入口；页面只呈现在途组（实时进度条主位）与
  // 在册活组（一行摘要、展开可操作）。
  const isHistorical = (g: ClusterGroupOut) => g.status === 'rolled_back' || g.status === 'failed_planning';
  const historicalGroups = groups.filter(isHistorical);
  const visibleGroups = [...groups].filter((g) => !isHistorical(g)).sort((a, b) => {
    const aa = a.progress?.active ? 1 : 0;
    const bb = b.progress?.active ? 1 : 0;
    if (aa !== bb) return bb - aa; // 在途组置顶
    return b.updated_at - a.updated_at;
  });
  const renderGroup = (g: ClusterGroupOut) => {
            const spec = g.spec_snapshot as { shards?: number; replication_factor?: number; nodes?: Array<{ host_id: number; roles: string[] }> } | null;
            const groupName = g.template_name.replace(/^集群-/, '');
            const authHost = (spec?.nodes ?? []).find((n) => n.roles.includes('auth'));
            const authAddr = authHost ? hostById.get(authHost.host_id)?.mgmt_ip : undefined;
            // 组状态改版（2026-12-09 用户亲点）：主元素=实时进度条（逐单分段、
            // 在途自动轮询刷新、落定满格定格）；终判降为带时点小字，与流程态
            // 合并一行（在途期间标「上次终判」不冒充现状）；已落定组默认折叠
            // 成一行摘要，点开才看明细。
            const persisted = (g.verdict as ClusterVerdictOut | null | undefined) ?? null;
            const v = verdicts[g.id] ?? persisted;
            const flowKey = (g.status === 'verdict_green' || g.status === 'verdict_nongreen') ? 'cl.status.dispatched' : STATUS_KEY[g.status];
            const p = g.progress;
            const settled = !(p?.active) && (g.status === 'rolled_back' || g.status === 'failed_planning' || g.status === 'rollback_incomplete' || v != null);
            const expanded = !settled || !!openHistory[g.id];
            const bar = p && p.orders.length > 0 ? (
              <div className="mt-2">
                <OrderProgressBar
                  segments={p.orders.map((o) => ({ id: o.order_id, kind: o.kind, status: o.status, steps_total: o.steps_total, steps_done: o.steps_done, failed_step: o.failed_step }))}
                  groupState={p.state}
                />
              </div>
            ) : null;
            // 合并小字行：流程 · 终判（带时点；在途标「上次」）· 回滚验空。
            const metaParts: string[] = [t('cl.groups.flowLabel', { s: flowKey ? t(flowKey) : g.status })];
            if (v && v.overall) {
              metaParts.push(t(p?.active ? 'cl.groups.verdictStalePart' : 'cl.groups.verdictPart', {
                r: v.overall === 'green' ? t('cl.groups.verdictPass') : t('cl.groups.verdictFail'),
                t: fmtTime(v.evaluated_at) + (v.trigger && v.trigger.startsWith('auto') ? ` · ${t('cl.groups.verdictAuto')}` : ''),
              }));
            } else {
              metaParts.push(t('cl.groups.verdictNonePart'));
            }
            if (v?.rollback_check) {
              metaParts.push(t(v.rollback_check.overall === 'clean' ? 'cl.groups.rollbackCleanPart' : 'cl.groups.rollbackDirtyPart', { t: fmtTime(v.rollback_check.evaluated_at) }));
            }
            const metaLine = metaParts.join(' · ');
            if (!expanded) {
              // 已落定组：一行摘要（组名＋流程/终判/验空合并小字），不渲染进度条与
              // 逐单明细、不挂状态徽标；点展开才出全量（2026-12-10 用户亲点返工）。
              const summaryLine = v && v.overall ? metaLine : `${metaLine} · ${fmtTime(g.updated_at)}`;
              return (
                <div key={g.id} className="rounded-xl border px-3 py-2 text-xs">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{t('cl.groups.groupTag', { id: g.id })}</span>
                    <span className="font-medium">{groupName}</span>
                    <span className="text-muted-foreground">{summaryLine}</span>
                    <span className="ml-auto">
                      <Button size="sm" variant="ghost" onClick={() => setOpenHistory((cur) => ({ ...cur, [g.id]: true }))} aria-expanded={false}>
                        {t('cl.groups.expand')}
                      </Button>
                    </span>
                  </div>
                </div>
              );
            }
            return (
              <div key={g.id} className="rounded-xl border p-3 text-xs">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">{t('cl.groups.groupTag', { id: g.id })}</span>
                  <span className="font-medium">{groupName}</span>
                  <span className="text-muted-foreground">{t('cl.groups.tplRef', { name: g.template_name, v: g.template_version, tier: g.tier })}</span>
                  {spec?.shards != null && <span className="text-muted-foreground">{t('cl.groups.shardsRf', { s: spec.shards ?? 0, rf: spec.replication_factor ?? 0 })}</span>}
                  {g.auth_credential_id != null && <Badge variant="outline">{t('cl.groups.credRef', { id: g.auth_credential_id })}</Badge>}
                  {authAddr && <span className="text-muted-foreground">{t('cl.groups.dataMouth', { addr: `${authAddr}:8427` })}</span>}
                  <span className="text-muted-foreground">{fmtTime(g.updated_at)}</span>
                  <span className="ml-auto flex gap-2">
                    {v && (v.overall || v.rollback_check) && (
                      <Button size="sm" variant="ghost" onClick={() => setOpenDetail((cur) => ({ ...cur, [g.id]: !cur[g.id] }))} aria-expanded={!!openDetail[g.id]}>
                        {t('cl.groups.verdictDetail')}
                      </Button>
                    )}
                    {(g.order_ids.length > 0 || (g.upgrade_state?.order_ids.length ?? 0) > 0) && (
                      <Button size="sm" variant="ghost" onClick={() => toggleGroupSteps(g)} aria-expanded={!!openSteps[g.id]}>
                        {t('cl.groups.stepProgress')}
                      </Button>
                    )}
                    <Button size="sm" variant="outline" onClick={() => runVerdict(g.id)} disabled={!canWrite || g.status === 'planning' || g.status === 'failed_planning' || g.status === 'rolled_back'}>
                      {t('cl.groups.runVerdict')}
                    </Button>
                    {(g.status === 'dispatched' || g.status === 'verdict_green' || g.status === 'verdict_nongreen') && g.upgrade_state?.status !== 'rolling' && g.upgrade_state?.status !== 'rolling_back' && (
                      <Button size="sm" variant="ghost" onClick={() => setOpenUpgrade((cur) => ({ ...cur, [g.id]: !cur[g.id] }))} aria-expanded={!!openUpgrade[g.id]}>
                        {t('cl.upgrade.toggle')}
                      </Button>
                    )}
                    {(g.status === 'dispatched' || g.status === 'verdict_green' || g.status === 'verdict_nongreen' || g.status === 'rollback_incomplete') && (
                      openDanger[g.id] ? (
                        <Button size="sm" variant="destructive" onClick={() => rollback(g.id)} disabled={!canWrite}>
                          {t('cl.groups.rollback')}
                        </Button>
                      ) : (
                        <Button size="sm" variant="ghost" onClick={() => setOpenDanger((cur) => ({ ...cur, [g.id]: true }))} aria-expanded={false}>
                          {t('cl.groups.rollbackToggle')}
                        </Button>
                      )
                    )}
                    {settled && (
                      <Button size="sm" variant="ghost" onClick={() => setOpenHistory((cur) => ({ ...cur, [g.id]: false }))} aria-expanded>
                        {t('cl.groups.collapse')}
                      </Button>
                    )}
                  </span>
                </div>
                {bar}
                <div className="mt-1 text-muted-foreground">{metaLine}</div>
                <div className="mt-1 text-muted-foreground">
                  {t('cl.groups.ordersLine', { orders: g.order_ids.length === 0 ? t('cl.groups.noOrders') : g.order_ids.map((o) => `#${o}`).join(joinSep) })}
                </div>
                {g.isolation_base > 0 && (
                  <p className="mt-1 text-muted-foreground">{t('cl.groups.isolationBase', { b: g.isolation_base, o: g.isolation_base * 100 })}</p>
                )}
                {g.upgrade_state && (
                  <p className="mt-1">
                    {g.upgrade_state.status === 'rolling' && <span>{t('cl.upgrade.rolling', { v: g.upgrade_state.target_version, cur: Math.min(g.upgrade_state.current + 1, g.upgrade_state.nodes.length), n: g.upgrade_state.nodes.length })}</span>}
                    {g.upgrade_state.status === 'rolling_back' && <span>{t('cl.upgrade.rollingBack', { cur: Math.min(g.upgrade_state.current + 1, g.upgrade_state.nodes.length), n: g.upgrade_state.nodes.length })}</span>}
                    {g.upgrade_state.status === 'done' && <span className="text-muted-foreground">{t('cl.upgrade.done', { v: g.upgrade_state.target_version })}</span>}
                    {g.upgrade_state.status === 'rolled_back' && <span className="text-muted-foreground">{t('cl.upgrade.rolledBack')}</span>}
                    {(g.upgrade_state.status === 'stopped' || g.upgrade_state.status === 'rollback_stopped') && (
                      <span className="text-[var(--state-down-text)]">{t('cl.upgrade.stopped', { m: g.upgrade_state.stop_reason ?? '' })}</span>
                    )}
                    {(g.upgrade_state.status === 'stopped' || g.upgrade_state.status === 'done' || g.upgrade_state.status === 'rollback_stopped') && g.upgrade_state.pre_versions && (
                      <Button size="sm" variant="ghost" onClick={() => rollbackUpgrade(g.id)} disabled={!canWrite}>
                        {t('cl.upgrade.rollbackBtn')}
                      </Button>
                    )}
                  </p>
                )}
                {openUpgrade[g.id] && (
                  <div className="mt-2 flex flex-wrap items-center gap-2 border-t pt-2">
                    <Input
                      className="h-8 w-44"
                      placeholder={t('cl.upgrade.versionPh')}
                      value={upgradeVersion[g.id] ?? ''}
                      onChange={(e) => setUpgradeVersion((cur) => ({ ...cur, [g.id]: e.target.value }))}
                    />
                    <Button size="sm" onClick={() => startUpgrade(g.id)} disabled={!canWrite || !(upgradeVersion[g.id] ?? '').trim()}>
                      {t('cl.upgrade.start')}
                    </Button>
                  </div>
                )}
                {!v && g.auto_verdict_error && (
                  <p className="mt-1 text-[var(--state-down-text)]">{t('cl.groups.autoVerdictFail', { m: g.auto_verdict_error })}</p>
                )}
                {openSteps[g.id] && (
                  <div className="mt-2 space-y-2 border-t pt-2">
                    {[...g.order_ids, ...(g.upgrade_state?.order_ids ?? [])].map((oid) => {
                      const d = orderSteps[oid];
                      if (!d) return <p key={oid} className="text-muted-foreground text-xs">#{oid} · {t('dc.steps.loading')}</p>;
                      if ('err' in d) return <p key={oid} className="text-xs text-[var(--state-down-text)]">#{oid} · {t('dc.steps.loadFail', { m: d.err })}</p>;
                      return (
                        <div key={oid} className="space-y-1">
                          <p className="text-xs">
                            <span className="font-medium">#{oid}</span>{' '}
                            <StepStatusBadge status={d.order.status} />
                          </p>
                          <OrderStepSummaryLine hosts={d.hosts} />
                          <ResumeOrderControl order={d.order} canWrite={canWrite} onResumed={() => refreshGroupOrder(oid)} />
                        </div>
                      );
                    })}
                  </div>
                )}
                {g.failure_detail && (
                  <Alert variant="destructive"><AlertDescription className="text-xs">{t('cl.groups.planFail', { m: g.failure_detail })}</AlertDescription></Alert>
                )}
                {v && openDetail[g.id] && (
                  <div className="mt-2 space-y-1 border-t pt-2">
                    {v.overall && (
                      <>
                        <div className="font-medium">{v.overall === 'green' ? t('cl.verdict.green') : t('cl.verdict.nongreen')}{t('cl.verdict.at', { t: fmtTime(v.evaluated_at) })}</div>
                        {Object.entries(v.conditions ?? {}).map(([k, c]) => (
                          <div key={k}>{t('cl.verdict.cond', { mark: c.ok ? '✓' : '✗', k, detail: c.detail })}</div>
                        ))}
                        {(v.unknown_nodes ?? []).length > 0 && (
                          <div className="font-medium text-[var(--state-unknown-text)]">{t('cl.verdict.unknownNodes', { list: (v.unknown_nodes ?? []).join(joinSep) })}</div>
                        )}
                        {(v.probes ?? []).length > 0 && (
                          <div className="text-muted-foreground">{t('cl.verdict.probes', { list: (v.probes ?? []).map((pr) => `${pr.component}(${pr.url.replace('http://', '')})=${pr.state}`).join(lang === 'en' ? '; ' : '；') })}</div>
                        )}
                        <div>{v.note}</div>
                      </>
                    )}
                    {v.rollback_check && (
                      <div>
                        <span className="font-medium">{v.rollback_check.overall === 'clean' ? t('cl.groups.rollbackCleanPart', { t: fmtTime(v.rollback_check.evaluated_at) }) : t('cl.groups.rollbackDirtyPart', { t: fmtTime(v.rollback_check.evaluated_at) })}</span>
                        <span className="text-muted-foreground"> · {v.rollback_check.detail}</span>
                      </div>
                    )}
                  </div>
                )}
              </div>
            );
  };

  return (
    <div className="ledger-page space-y-4 p-1">
      <div>
        <h1 className="flex items-center gap-1 text-lg font-semibold">
          {t('cl.title')}
        </h1>
      </div>

      <ClusterDirectPanel hosts={hosts} canWrite={canWrite} onDone={load} />

      {dispatchMsg && <Alert variant={dispatchMsg.ok ? 'default' : 'destructive'}><AlertDescription className="text-xs">{dispatchMsg.text}</AlertDescription></Alert>}

      {/* 组列表（2026-12-10 返工：撤「组状态呈现」成块标题——在途组进度条为主位，
          已落定组默认一行摘要，展开才出进度条与明细） */}
      <div className="space-y-3">
          {visibleGroups.length === 0 && historicalGroups.length === 0 && <div className="text-xs text-muted-foreground">{t('cl.groups.none')}</div>}
          {visibleGroups.map((g) => renderGroup(g))}
      </div>
    </div>
  );
}

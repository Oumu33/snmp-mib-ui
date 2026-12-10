// 主机详情页（/hosts/:id）：五区定版（task-hostdocker HM-3）——
// 区1 概览（档案+凭据绑定，只出名与指纹不出明文）｜区2 系统信息（HM-4 检测回写，只读这份不现探）｜
// 区3 Docker（三态徽标+版本+来源/时间+「重新检测」「安装 Docker」互斥呈现+最近检测失败提示）｜
// 区4 在装组件（部署模式/状态按 API 原样）｜区5 部署历史（单号可点跳任务中心）。
// 数据只来自真 API（GET /api/hosts/:id）；unknown 禁渲染成「无 Docker」；404/空态诚实呈现；
// 改档在主机列表页（?edit= 深链，表单实现只此一份）。
import { InfoTip } from '../components/InfoTip';
import { useI18n } from '../i18n';
import { useCallback, useEffect, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { ArrowLeft, Waypoints, PencilLine, ExternalLink, RefreshCw, ShieldCheck } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import { Tracker } from '@tremor/react';
import {
  getHost, detectHost, dockerInstallBatch, fmtTime, ApiRequestError, probeHostFingerprint, registerHostFingerprint,
  type HostOut, type InstanceOut, type HostOrderRef, type HostFingerprintProbeOut,
} from '../api/client';
import { HostStatusBadge, StateBadge, AgentBadgeChip } from '../components/StateBadge';
import { DockerBadge, dockerBadgeSubtext } from '../components/DockerBadge';
import { DataTable } from '../components/DataTable';
import { EndpointPointingsCard } from '../components/EndpointPointingsCard';
import { InstanceActions } from '../components/InstanceActions';
import { HostConfigTargets } from '../components/HostConfigTargets';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Alert, AlertDescription } from '@/components/ui/alert';

function DetailRow({ k, v }: { k: string; v: React.ReactNode }) {
  return (
    <div className="flex gap-3 py-1 text-sm">
      <span className="text-muted-foreground w-40 flex-none">{k}</span>
      <span className="min-w-0 break-all">{v == null || v === '' ? '—' : v}</span>
    </div>
  );
}

// 渲染时取词（切语言随路由重挂载生效）
const ORDER_STATUS_KEYS = {
  succeeded: 'host.order.succeeded', failed: 'host.order.failed', partial_failed: 'host.order.partial',
  running: 'host.order.running', queued: 'host.order.queued', rolled_back: 'host.order.rolledBack',
} as const;

const ORDER_TYPE_KEYS = {
  install: 'hd.orderType.install', upgrade: 'hd.orderType.upgrade', uninstall: 'hd.orderType.uninstall',
  config_update: 'hd.orderType.configUpdate', rollback: 'hd.orderType.rollback',
} as const;

export default function HostDetailPage({ role }: { role: string | null }) {
  const { t } = useI18n();
  const { id } = useParams();
  const navigate = useNavigate();
  const hostId = Number(id);
  const [host, setHost] = useState<HostOut | null>(null);
  const [dataTime, setDataTime] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [noticeTaskId, setNoticeTaskId] = useState<number | null>(null);
  const [detecting, setDetecting] = useState(false);
  const [confirming, setConfirming] = useState(false); // 安装二次确认面板
  const [installVia, setInstallVia] = useState<'ssh' | 'agent'>('ssh');
  const [installBusy, setInstallBusy] = useState(false);
  // SSH host key 指纹：探测（只回显）→ 人工确认登记（后端再实测比对一致才落库）
  const [fpProbe, setFpProbe] = useState<HostFingerprintProbeOut | null>(null);
  const [fpBusy, setFpBusy] = useState(false);
  const canWrite = role === 'admin' || role === 'operator' || role === null;
  // 登录已移除后 /api/auth/me 可能取不到角色（role=null）：不再因此隐藏「安装 Docker」，权限以后端判定为准
  const isAdmin = role === 'admin' || role === null;
  // 部署单状态/类型标签（渲染时取词）
  const orderStatusLabel = (s: string) => {
    const k = ORDER_STATUS_KEYS[s as keyof typeof ORDER_STATUS_KEYS];
    return k ? t(k) : s;
  };
  const orderTypeLabel = (s: string) => {
    const k = ORDER_TYPE_KEYS[s as keyof typeof ORDER_TYPE_KEYS];
    return k ? t(k) : s;
  };

  const load = useCallback(() => {
    if (Number.isNaN(hostId)) {
      setError(t('hd.badId'));
      setLoading(false);
      return;
    }
    setLoading(true);
    setError(null);
    getHost(hostId)
      .then((r) => {
        setHost(r.data);
        setDataTime(r.data_time);
      })
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, [hostId]);

  useEffect(() => load(), [load]);

  const detect = async () => {
    setDetecting(true);
    setError(null);
    setNotice(null);
    try {
      const r = await detectHost(hostId);
      setNotice(
        t('hd.notice.detected', {
          docker: r.docker.state === 'installed' ? t('host.detect.docker', { v: r.docker.version }) : r.docker.state === 'absent' ? t('db.absent') : t('db.unknown'),
        }),
      );
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setDetecting(false);
    }
  };

  const probeFp = async () => {
    setFpBusy(true);
    setError(null);
    try {
      const r = await probeHostFingerprint(hostId);
      setFpProbe(r.data);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setFpBusy(false);
    }
  };

  const registerFp = async () => {
    if (!fpProbe) return;
    setFpBusy(true);
    setError(null);
    try {
      await registerHostFingerprint(hostId, fpProbe.probed_fingerprint);
      setNotice(t('hd.notice.fpRegistered'));
      setFpProbe(null);
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setFpBusy(false);
    }
  };

  const install = async () => {
    setInstallBusy(true);
    setError(null);
    try {
      const r = await dockerInstallBatch([hostId], installVia);
      const blocked = (r.data.precheck ?? []).filter((p) => !p.eligible);
      setNotice(blocked.length > 0
        ? t('hd.notice.installBlocked', { id: r.data.task_id, reasons: blocked.map((p) => p.reason).join('；') })
        : t('hd.notice.installStarted', { id: r.data.task_id, via: installVia === 'agent' ? t('hd.installViaAgent') : '' }));
      setNoticeTaskId(r.data.task_id);
      setConfirming(false);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setInstallBusy(false);
    }
  };

  if (loading) {
    return <div className="text-muted-foreground flex flex-1 items-center justify-center">{t('hd.loading')}</div>;
  }

  if (error && !host) {
    return (
      <div className="flex-1 p-5">
        <Card className="mx-auto mt-10 max-w-md gap-3 px-6 py-6 text-center">
          <p className="text-destructive">{error}</p>
          <Button variant="outline" size="sm" asChild>
            <Link to="/hosts"><ArrowLeft /> {t('hd.backToList')}</Link>
          </Button>
        </Card>
      </div>
    );
  }
  if (!host) return null;

  const insts = host.instances ?? [];
  const liveInsts = insts.filter((i) => i.status !== 'undeployed');
  const retiredInsts = insts.filter((i) => i.status === 'undeployed');
  const history = host.deploy_history ?? [];
  const sysEmpty = host.sys_detected_at == null;
  const lastAudit = host.last_detect_audit;
  const lastFailed = lastAudit?.result === 'failed' ? lastAudit : null;

  const instanceColumns: ColumnDef<InstanceOut, any>[] = [
    { accessorKey: 'id', header: 'ID' },
    { accessorKey: 'name', header: t('hd.col.instName') },
    { accessorKey: 'component_key', header: t('hd.col.component'), cell: ({ getValue }) => <code>{getValue<string>()}</code> },
    {
      id: 'deploy_mode',
      header: t('hd.col.deployMode'),
      cell: ({ row }) => (row.original.container_name ? <Badge variant="outline" className="border-primary/30 bg-primary/10 text-[var(--accent-text)]">docker</Badge> : <Badge variant="outline">systemd</Badge>),
    },
    {
      id: 'probe',
      header: t('hd.col.probe'),
      cell: ({ row }) =>
        row.original.health_probe?.type
          ? `${row.original.health_probe.type}${row.original.health_probe.port != null ? ':' + row.original.health_probe.port : ''}`
          : '—',
    },
    { accessorKey: 'status', header: t('host.col.status'), cell: ({ getValue }) => <StateBadge state={getValue<string>()} /> },
    {
      id: 'inst_actions',
      header: t('hd.col.actions'),
      cell: ({ row }) =>
        row.original.status !== 'undeployed' ? <InstanceActions instance={row.original} canWrite={canWrite} /> : null,
    },
  ];

  const historyColumns: ColumnDef<HostOrderRef, any>[] = [
    {
      accessorKey: 'created_at', header: t('hd.col.time'),
      cell: ({ getValue }) => fmtTime(getValue<number>()),
    },
    { accessorKey: 'order_type', header: t('hd.col.type'), cell: ({ getValue }) => orderTypeLabel(getValue<string>()) },
    {
      accessorKey: 'component_keys', header: t('hd.col.component'),
      cell: ({ row }) => {
        const ks = row.original.component_keys ?? [];
        return ks.length ? <span className="text-xs"><code>{ks.join('、')}</code></span> : '—';
      },
    },
    {
      accessorKey: 'status', header: t('hd.col.result'),
      cell: ({ getValue }) => {
        const st = getValue<string>();
        return <span className={st === 'succeeded' ? 'text-[var(--state-ok-text)]' : st === 'failed' || st === 'partial_failed' ? 'text-[var(--state-warn-text)]' : ''}>{orderStatusLabel(st)}</span>;
      },
    },
    { accessorKey: 'operator', header: t('hd.col.operator'), cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
    {
      accessorKey: 'order_id', header: t('hd.col.orderId'),
      cell: ({ row }) => (
        row.original.task_id ? (
          <Link to={`/tasks/${row.original.task_id}`} className="text-primary text-xs underline">{t('hd.taskLink', { id: row.original.order_id })}</Link>
        ) : (
          <span className="text-xs">#{row.original.order_id}</span>
        )
      ),
    },
  ];

  return (
    <div className="workbench-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="flex flex-wrap items-center gap-2">
          <h2 className="text-base font-semibold">{t('hd.title', { name: host.name })}</h2>
          {host.demo && <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">{t('hd.demoData')}</Badge>}
          <HostStatusBadge state={host.status} />
          <DockerBadge state={host.docker_state} version={host.docker_version} composeVersion={host.compose_version} detectedAt={host.docker_detected_at} source={host.docker_detect_source} />
        </div>
        <div className="ml-auto flex gap-2">
          <Button variant="outline" size="sm" disabled={loading} onClick={load}>
            <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('host.refresh')}
          </Button>
          <Button variant="outline" size="sm" asChild>
            <Link to={`/?anchor_kind=host&anchor_id=${host.id}`}><Waypoints /> {t('hd.openInGraph')}</Link>
          </Button>
          {canWrite && (
            <Button variant="outline" size="sm" asChild>
              <Link to={`/hosts?edit=${host.id}`}><PencilLine /> {t('hd.editLink')}</Link>
            </Button>
          )}
        </div>
      </div>
      <p className="text-muted-foreground mb-4 text-xs">
        {t('hd.metaLine', {
          id: host.id,
          time: dataTime == null ? t('host.noDataTime') : fmtTime(dataTime),
          created: fmtTime(host.created_at),
          updated: fmtTime(host.updated_at),
        })}
      </p>

      {notice && (
        <Alert variant="success" className="mb-3">
          <AlertDescription>
            {notice}
            {noticeTaskId != null && (
              <>
                {' '}
                <Link to={`/tasks/${noticeTaskId}`} className="text-primary underline">{t('host.viewTask', { id: noticeTaskId })}</Link>
              </>
            )}
          </AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive" className="mb-3">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}

      {/* 区1 概览 */}
      <Card className="gap-3 py-4">
        <CardHeader><CardTitle className="text-sm">{t('hd.card.overview')}</CardTitle></CardHeader>
        <CardContent className="divide-border grid gap-x-8 divide-y sm:grid-cols-2 sm:divide-y-0">
          <div className="divide-border divide-y">
            <DetailRow k={t('host.f.mgmtIp')} v={host.mgmt_ip || '—'} />
            <DetailRow k={t('hd.row.ssh')} v={`${host.ssh_user || '—'}@${host.mgmt_ip || '—'}:${host.ssh_port}`} />
            <DetailRow k={t('hd.row.siteGroup')} v={`${host.site || '—'} / ${host.group_name || '—'}`} />
            <DetailRow k={t('hd.row.labels')} v={host.labels ? <span className="text-muted-foreground break-all text-xs">{JSON.stringify(host.labels)}</span> : t('hd.notRegistered')} />
            <DetailRow k={t('host.f.remark')} v={host.remark || '—'} />
          </div>
          <div className="divide-border divide-y">
            <DetailRow k={t('hd.row.credBinding')} v={
              host.credential ? (
                <span>
                  {host.credential.name}
                  <span className="text-muted-foreground ml-2 text-xs">{t('hd.credRef', { id: host.credential.id, kind: host.credential.kind })}</span>
                </span>
              ) : host.credential_id ? (
                `#${host.credential_id}`
              ) : (
                <span className="text-[var(--state-warn-text)]">{t('hd.noCredDetail')}</span>
              )
            } />
            <DetailRow k={t('hd.row.fp')} v={
              <span className="flex flex-col gap-1.5">
                <span className="flex flex-wrap items-center gap-2">
                  <code className="text-xs">{host.host_key_fingerprint ?? t('hd.notRegistered')}</code>
                  {!host.host_key_fingerprint && <span className="text-xs text-[var(--state-warn-text)]">{t('hd.fpWarn')}</span>}
                  {canWrite && (
                    <Button variant="outline" size="sm" disabled={fpBusy || !host.mgmt_ip} onClick={probeFp}>
                      {fpBusy && !fpProbe ? t('hd.fpProbing') : t('hd.fpProbe')}
                    </Button>
                  )}
                </span>
                {fpProbe && (
                  <span className="flex flex-wrap items-center gap-2 text-xs">
                    <span>{t('hd.fpProbed')}<code>{fpProbe.probed_fingerprint}</code>（{fpProbe.key_type}）</span>
                    {fpProbe.registered_fingerprint == null ? null : fpProbe.match
                      ? <span className="text-[var(--state-ok-text)]">{t('hd.fpMatch')}</span>
                      : <span className="text-[var(--state-down-text)]">{t('hd.fpMismatch')}</span>}
                    {!fpProbe.match && (
                      <Button size="sm" disabled={fpBusy} onClick={registerFp}>{fpBusy ? t('hd.fpRegistering') : t('hd.fpRegister')}</Button>
                    )}
                    <Button variant="ghost" size="sm" disabled={fpBusy} onClick={() => setFpProbe(null)}>{t('host.cancel')}</Button>
                  </span>
                )}
              </span>
            } />
            <DetailRow k={t('host.f.agentExpected')} v={host.agent_expected ? t('hd.yes') : t('hd.no')} />
            <DetailRow k={t('host.col.agent')} v={
              host.agent ? (
                <span className="flex items-center gap-2">
                  <AgentBadgeChip state={host.agent.status} />
                  {host.agent.agent_version && <span className="text-muted-foreground text-xs">{host.agent.agent_version}</span>}
                </span>
              ) : '—'
            } />
          </div>
        </CardContent>
      </Card>

      <div className="mt-4 grid gap-4 xl:grid-cols-2">
        {/* 区2 系统信息（HM-4：只读检测回写这份，不实时现探） */}
        <Card className="gap-3 py-4">
          <CardHeader><CardTitle className="text-sm">{t('hd.card.sys')}{sysEmpty && <span className="text-muted-foreground ml-2 text-xs font-normal">{t('hd.sysNotDetectedSuffix')}</span>}</CardTitle></CardHeader>
          <CardContent className="divide-border divide-y">
            <DetailRow k={t('hd.row.osVersion')} v={[host.os_name || host.os, host.os_version].filter(Boolean).join(' / ') || '—'} />
            <DetailRow k={t('hd.row.kernel')} v={host.kernel || '—'} />
            <DetailRow k={t('host.f.arch')} v={host.arch || '—'} />
            <DetailRow k={t('hd.row.cpuCores')} v={host.cpu_cores ?? '—'} />
            <DetailRow k={t('hd.row.mem')} v={host.mem_mb != null ? `${host.mem_mb} MB` : '—'} />
            <DetailRow k={t('hd.row.disk')} v={host.disk_gb != null ? `${host.disk_gb} GB` : '—'} />
            <DetailRow k={t('hd.row.detectSrc')} v={
              sysEmpty ? '—' : `${host.sys_detect_source === 'agent' ? t('db.src.agent') : host.sys_detect_source === 'ssh' ? t('db.src.ssh') : host.sys_detect_source} · ${fmtTime(host.sys_detected_at!)}`
            } />
          </CardContent>
        </Card>

        {/* 区3 Docker（三态徽标三处同源之二；互斥按钮 + 最近检测失败提示） */}
        <Card className="gap-3 py-4">
          <CardHeader className="flex-row items-center justify-between">
            <CardTitle className="text-sm">Docker</CardTitle>
            <div className="flex gap-2">
              <Button variant="outline" size="sm" disabled={!canWrite || detecting || !host.credential_id}
                title={!canWrite ? t('hd.detectDeniedTitle') : host.credential_id ? t('hd.detectTitle') : t('host.noCredential')}
                onClick={detect}>
                <RefreshCw className={detecting ? 'animate-spin' : ''} /> {detecting ? t('hd.detecting') : t('hd.detectAgain')}
              </Button>
              {isAdmin && host.docker_state !== 'installed' && (
                <Button variant="outline" size="sm" disabled={(!host.credential_id && host.agent?.status !== 'online') || confirming}
                  title={host.credential_id || host.agent?.status === 'online' ? t('hd.installBtnTitle') : t('hd.installDisabledTitle')}
                  onClick={() => { setInstallVia(host.credential_id ? 'ssh' : 'agent'); setConfirming(true); }}>
                  {t('host.installDocker')}
                </Button>
              )}
            </div>
          </CardHeader>
          <CardContent className="divide-border divide-y">
            <DetailRow k={t('host.col.status')} v={
              <span className="flex items-center gap-2">
                <DockerBadge state={host.docker_state} version={host.docker_version} composeVersion={host.compose_version} detectedAt={host.docker_detected_at} source={host.docker_detect_source} />
                {host.docker_state === 'unknown' && <span className="text-muted-foreground text-xs">{t('hd.unknownNotAbsent')}</span>}
              </span>
            } />
            <DetailRow k={t('hd.row.dockerVer')} v={host.docker_state === 'installed' ? (host.docker_version || '—') : '—'} />
            <DetailRow k={t('hd.row.composeVer')} v={host.compose_version || '—'} />
            <DetailRow k={t('hd.row.detectSrc')} v={dockerBadgeSubtext(host) || '—'} />
            {lastFailed && (
              <DetailRow k={t('hd.row.lastDetect')} v={
                <span className="text-destructive text-xs">
                  {t('hd.detectFailed', { time: fmtTime(lastFailed.created_at), actor: lastFailed.actor_name, err: lastFailed.error_class || t('hd.unknownReason') })}
                </span>
              } />
            )}
          </CardContent>
          {/* DK-5 二次确认面板（向导内不直接装——本页与列表页承载） */}
          {confirming && (
            <CardContent>
              <Card className="gap-3 border-[var(--state-warn-border)] px-4 py-3">
                <h4 className="flex items-center gap-2 text-sm font-semibold">
                  <ShieldCheck className="text-[var(--state-warn-text)]" /> {t('host.installTitle')}
                </h4>
                <div className="text-muted-foreground text-xs leading-relaxed">
                  <p>{t('hd.installTarget', { id: host.id, name: host.name, cur: host.docker_state === 'absent' ? t('db.absent') : t('db.unknown') })}</p>
                  <div className="my-1.5 flex items-center gap-2">
                    <span>{t('hd.installChannel')}</span>
                    <div className="seg" role="radiogroup" aria-label={t('hd.installChannelLabel')}>
                      <button type="button" role="radio" aria-checked={installVia === 'ssh'} disabled={!host.credential_id} onClick={() => setInstallVia('ssh')}>SSH</button>
                      <button type="button" role="radio" aria-checked={installVia === 'agent'} disabled={host.agent?.status !== 'online'} onClick={() => setInstallVia('agent')}>Agent</button>
                    </div>
                    {host.agent?.status !== 'online' && <span>{t('hd.agentOfflineOpt')}</span>}
                  </div>
                  <p>{t('hd.installMethod', { via: installVia === 'agent' ? t('hd.viaAgent') : t('hd.viaSsh'), src: host.os_name?.toLowerCase().includes('rocky') || /rhel|centos|alma/i.test(host.os_name ?? '') ? t('hd.srcDnf') : t('hd.srcAuto') })}</p>
                  <p className="flex items-center gap-1">{t('hd.installStepsShort')}<InfoTip>{t('hd.installSteps')}</InfoTip></p>
                </div>
                <div className="flex items-center gap-3">
                  <Button size="sm" disabled={installBusy} onClick={install}>{installBusy ? t('host.starting') : t('host.confirmInstall')}</Button>
                  <Button variant="ghost" size="sm" onClick={() => setConfirming(false)}>{t('host.cancel')}</Button>
                </div>
              </Card>
            </CardContent>
          )}
        </Card>
      </div>

      {/* 区4 在装组件（ 口径对齐：在装=status<>undeployed；已下线单列历史组，
          不再把 52 件已下线行计作在装与部署中心/配置管理互相打架） */}
      <Card className="mt-4 gap-3 py-4">
        <CardHeader className="flex-row items-center justify-between">
          <CardTitle className="text-sm">{t('hd.instTitle', { n: liveInsts.length })}</CardTitle>
          {liveInsts.length > 0 && (
            <Tracker
              data={liveInsts.map((i) => ({
                color: i.status === 'ok' ? 'emerald' : i.status === 'warn' ? 'amber' : i.status === 'down' ? 'red' : 'zinc',
                tooltip: `${i.name}：${i.status}`,
              }))}
              className="h-2 w-40"
            />
          )}
        </CardHeader>
        <CardContent>
          {liveInsts.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t('hd.noInsts')}</p>
          ) : (
            <DataTable<InstanceOut> columns={instanceColumns} data={liveInsts} emptyMessage="—" pageSize={10} />
          )}
          {retiredInsts.length > 0 && (
            <div className="mt-4">
              <p className="text-muted-foreground mb-2 text-xs font-medium">{t('hd.retiredTitle', { n: retiredInsts.length })}</p>
              <DataTable<InstanceOut> columns={instanceColumns} data={retiredInsts} emptyMessage="—" pageSize={10} />
            </div>
          )}
        </CardContent>
      </Card>

      {/* 区5 部署历史 */}
      <Card className="mt-4 gap-3 py-4">
        <CardHeader><CardTitle className="flex items-center gap-2 text-sm">{t('hd.histTitle', { n: history.length })}<Link to="/deploy-center" className="text-primary text-xs font-normal hover:underline">{t('nav.deploy-center')}</Link></CardTitle></CardHeader>
        <CardContent>
          {history.length === 0 ? (
            <p className="text-muted-foreground text-sm">{t('hd.noHistory')}</p>
          ) : (
            <DataTable<HostOrderRef> columns={historyColumns} data={history} emptyMessage="—" pageSize={10} />
          )}
          <p className="text-muted-foreground mt-3 flex items-center gap-1 text-xs">
            {t('hd.histFullPrefix')}<InfoTip>{t('hd.histFullTip')}</InfoTip>
          </p>
        </CardContent>
      </Card>

      <HostConfigTargets hostId={host.id} canWrite={canWrite} />

      <EndpointPointingsCard hostId={host.id} canWrite={canWrite} />

      <p className="text-muted-foreground mt-4 flex items-center gap-1 text-xs">
        {t('hd.auditNoteTitle')}
        <InfoTip>{t('hd.auditTip')}</InfoTip>
      </p>
      <Button variant="ghost" size="sm" className="mt-3" onClick={() => navigate('/hosts')}>
        <ExternalLink /> {t('hd.backToList')}
      </Button>
    </div>
  );
}

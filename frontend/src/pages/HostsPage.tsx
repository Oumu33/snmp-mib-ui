// 主机资产纳管页：列表 + 建档/改档/退役全链（task-hostdocker HM-2 增强版）。
// 列（HM-2 定版）：名称/管理 IP/系统（HM-4 回写）/Docker 三态徽标（DockerBadge 三处同源）/
// Agent 状态（WP-05 注册表）/在装组件数/最近部署结果/状态；筛选：分组/Docker 状态/Agent 状态 + 搜索。
// 行操作：详情/改档/检测 Docker（手动触发，hostinfo 唯一实现）/安装 Docker（无 Docker 才出现，仅 admin）/
// 退役。批量安装=多选后整单发起（逐台独立、单台失败不连坐），二次确认面板写明目标与预计动作。
// 纪律：status 默认 unknown 不涂绿；unknown 的 Docker 禁渲染成「无 Docker」；
// credential_id 只存引用；agent_expected=1 且无在线 Agent 显「应装未装」。
import { InfoTip } from '../components/InfoTip';
import { useI18n } from '../i18n';
import { useCallback, useEffect, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { CirclePlus, RefreshCw, ShieldCheck, ChevronDown, ChevronRight } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  listHosts, createHost, updateHost, retireHost, detectHost, dockerInstallBatch, fmtTime, listCredentials, getHost, batchRetireHosts,
  ApiRequestError, type HostOut, type HostWriteIn, type DockerInstallPrecheck, type CredentialOut, type InstanceOut, type BatchRetireItem,
  batchRetireInstances, type BatchInstanceRetireItem,
} from '../api/client';
import { HostStatusBadge, AgentBadgeChip, StateBadge } from '../components/StateBadge';
import { InstanceActions } from '../components/InstanceActions';
import { DockerBadge, dockerBadgeSubtext } from '../components/DockerBadge';
import { DataTable } from '../components/DataTable';
import { StatCardGrid, StatCard, StateTracker } from '../components/StatBlock';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Card } from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

interface FormState extends HostWriteIn { labels_text: string }

const EMPTY_FORM: FormState = {
  name: '', mgmt_ip: '', ssh_port: 22, ssh_user: '', os: '', arch: '', site: '',
  agent_expected: 0, remark: '', group_name: '', labels_text: '', credential_id: null,
};

// 主机可绑定的凭据：SSH 私钥 / SSH 口令两类（SNMP 凭据归设备，不在此列）
const SSH_CRED_KINDS = ['device_config_ssh', 'ssh_password'];

function toForm(h: HostOut): FormState {
  return {
    name: h.name, mgmt_ip: h.mgmt_ip, ssh_port: h.ssh_port, ssh_user: h.ssh_user,
    os: h.os, arch: h.arch, site: h.site, agent_expected: h.agent_expected,
    remark: h.remark, group_name: h.group_name,
    labels_text: h.labels ? JSON.stringify(h.labels) : '',
    // 后端 PUT 整行覆盖：凭据绑定与已登记指纹必须原样回传，否则改档会把它们清空
    credential_id: h.credential_id,
    host_key_fingerprint: h.host_key_fingerprint ?? null,
  };
}

export default function HostsPage({ role }: { role: string | null }) {
  const { t } = useI18n();
  const [searchParams, setSearchParams] = useSearchParams();
  const [rows, setRows] = useState<HostOut[]>([]);
  const [total, setTotal] = useState(0);
  const [dataTime, setDataTime] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [noticeTaskId, setNoticeTaskId] = useState<number | null>(null);
  const canWrite = role === 'admin' || role === 'operator' || role === null;
  // 登录已移除后 /api/auth/me 可能取不到角色（role=null）：不再因此隐藏「安装 Docker」，权限以后端判定为准
  const isAdmin = role === 'admin' || role === null;

  const [sshCreds, setSshCreds] = useState<CredentialOut[]>([]);
  useEffect(() => {
    listCredentials()
      .then((r) => setSshCreds(r.data.filter((c) => SSH_CRED_KINDS.includes(c.kind))))
      .catch(() => setSshCreds([]));
  }, []);
  const [editing, setEditing] = useState<HostOut | null>(null); // null=无表单，{}=新建
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [formError, setFormError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // HM-2 筛选（客户端过滤：列表一次拉全量 page_size=100）+ 检测/安装动作态
  const [dockerFilter, setDockerFilter] = useState('all');
  const [agentFilter, setAgentFilter] = useState('all');
  const [groupFilter, setGroupFilter] = useState('all');
  const [detecting, setDetecting] = useState<Set<number>>(new Set());
  const [selHosts, setSelHosts] = useState<Set<number>>(new Set());
  // ：组件级批量下线选择（实例 id 集，跨主机累计；展开区逐实例勾选）
  const [selInsts, setSelInsts] = useState<Set<number>>(new Set());
  const [confirmBatchInst, setConfirmBatchInst] = useState(false);
  const [batchInstResult, setBatchInstResult] = useState<{ ok: number; fails: { name: string; reason: string }[] } | null>(null);
  const [installPanel, setInstallPanel] = useState<{ hosts: HostOut[]; precheck?: DockerInstallPrecheck[] } | null>(null);
  const [installBusy, setInstallBusy] = useState(false);
  // ：「在装组件」列行内展开——展开态与按需详情缓存由页面持有（与设备页同路）
  const [expandedHostId, setExpandedHostId] = useState<number | null>(null);
  const [hostInstCache, setHostInstCache] = useState<Record<number, InstanceOut[]>>({});
  const [hostInstLoading, setHostInstLoading] = useState(false);
  const [hostInstError, setHostInstError] = useState<string | null>(null);
  const [confirmRetireHost, setConfirmRetireHost] = useState<HostOut | null>(null);
  // ：批量退役确认与结果汇总
  const [confirmBatchRetire, setConfirmBatchRetire] = useState(false);
  const [batchRetireResult, setBatchRetireResult] = useState<{ ok: number; fails: { name: string; error: string }[] } | null>(null);

  const load = useCallback(() => {
    setLoading(true);
    setError(null);
    listHosts('page_size=100')
      .then((r) => {
        setRows(r.data);
        setTotal(r.total);
        setDataTime(r.data_time);
      })
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, []);

  useEffect(() => load(), [load]);

  // ?edit=<id> 深链：列表就绪后回填改档表单并清参（主机详情页「改档」入口）
  useEffect(() => {
    const editId = searchParams.get('edit');
    if (!editId || rows.length === 0) return;
    const h = rows.find((r) => r.id === Number(editId));
    if (h) {
      setEditing(h);
      setForm(toForm(h));
      setFormError(null);
    }
    setSearchParams({}, { replace: true });
  }, [searchParams, rows, setSearchParams]);

  const openCreate = () => {
    setEditing({} as HostOut);
    setForm(EMPTY_FORM);
    setFormError(null);
  };
  const openEdit = (h: HostOut) => {
    setEditing(h);
    setForm(toForm(h));
    setFormError(null);
  };

  const submit = async () => {
    setBusy(true);
    setFormError(null);
    let labels: Record<string, string> | null = null;
    if (form.labels_text.trim()) {
      try {
        labels = JSON.parse(form.labels_text);
      } catch {
        setFormError(t('host.labelsJsonError'));
        setBusy(false);
        return;
      }
    }
    const payload: HostWriteIn = { ...form, labels };
    delete (payload as Partial<FormState>).labels_text;
    try {
      if (editing?.id) {
        await updateHost(editing.id, payload);
        setNotice(t('host.notice.updated', { id: editing.id }));
      } else {
        const r = await createHost(payload);
        setNotice(t('host.notice.created', { id: r.data.id }));
      }
      setEditing(null);
      load();
    } catch (e) {
      setFormError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const confirmRetire = async (h: HostOut) => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const r = await retireHost(h.id);
      setNotice(r.data.warning ? t('host.notice.retiredWarn', { id: h.id, warning: r.data.warning }) : t('host.notice.retired', { id: h.id }));
      setConfirmRetireHost(null);
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // ：表头全选——勾选＝选中当前筛选全集（filteredRows），取消＝清空（与 selHosts 同一状态）
  const toggleSelAll = (checked: boolean) => {
    setSelHosts(checked ? new Set(filteredRows.map((h) => h.id)) : new Set());
  };

  // ：批量退役执行——结果汇总呈现（成功数＋失败逐台原因），完成清空选择并刷新
  const runBatchRetire = async () => {
    const targets = rows.filter((h) => selHosts.has(h.id));
    if (targets.length === 0) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const r = await batchRetireHosts(targets.map((h) => h.id));
      const nameById = new Map(targets.map((h) => [h.id, h.name]));
      const fails = r.data.results
        .filter((x: BatchRetireItem) => !x.ok)
        .map((x: BatchRetireItem) => ({ name: nameById.get(x.id) ?? `#${x.id}`, error: x.error ?? '' }));
      setBatchRetireResult({ ok: r.data.ok_count, fails });
      setConfirmBatchRetire(false);
      setSelHosts(new Set());
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // ：已选实例明细（从各主机展开缓存里按 id 捞；确认框逐件列清单用）
  const selectedInstDetails = useMemo(() => {
    const out: InstanceOut[] = [];
    for (const list of Object.values(hostInstCache)) {
      for (const inst of list) {
        if (selInsts.has(inst.id)) out.push(inst);
      }
    }
    return out.sort((a, b) => a.id - b.id);
  }, [hostInstCache, selInsts]);

  // ：批量下线执行——逐件结果呈现（成功数＋失败逐件原因），完成清选择、清展开缓存并刷新
  const runBatchInstRetire = async () => {
    const targets = selectedInstDetails;
    if (targets.length === 0) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const r = await batchRetireInstances(targets.map((i) => i.id));
      const nameById = new Map(targets.map((i) => [i.id, `${i.component_key} @ ${i.host_name || rows.find((h) => h.id === i.host_id)?.name || '#' + i.host_id}`]));
      const fails = r.data.results
        .filter((x: BatchInstanceRetireItem) => !x.ok)
        .map((x: BatchInstanceRetireItem) => ({ name: nameById.get(x.instance_id) ?? `#${x.instance_id}`, reason: x.reason ?? '' }));
      setBatchInstResult({ ok: r.data.ok_count, fails });
      setConfirmBatchInst(false);
      setSelInsts(new Set());
      setHostInstCache({});
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  // 手动「重新检测」（DK-3 触发面 2）：docker 三态+系统信息一次实测，失败原因如实呈现。
  const detect = async (h: HostOut) => {
    setDetecting((s) => new Set(s).add(h.id));
    setError(null);
    setNotice(null);
    try {
      const r = await detectHost(h.id);
      setNotice(
        t('host.notice.detected', {
          name: h.name,
          docker: r.docker.state === 'installed' ? t('host.detect.docker', { v: r.docker.version }) : r.docker.state === 'absent' ? t('db.absent') : t('db.unknown'),
          os: r.sys.os_name ?? '—',
        }),
      );
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setDetecting((s) => {
        const n = new Set(s);
        n.delete(h.id);
        return n;
      });
    }
  };

  // 安装面板打开（单台行操作 / 多选批量）：面板内二次确认后才真正发起（DK-5 交互定版）。
  const openInstall = (hosts: HostOut[]) => {
    setNotice(null);
    setNoticeTaskId(null);
    setInstallPanel({ hosts });
  };

  const confirmInstall = async () => {
    if (!installPanel) return;
    setInstallBusy(true);
    setError(null);
    try {
      const r = await dockerInstallBatch(installPanel.hosts.map((h) => h.id));
      const skipped = r.data.precheck.filter((p) => !p.eligible);
      setNotice(
        t('host.notice.installBatch', {
          id: r.data.task_id,
          n: r.data.host_ids.length,
          skipped: skipped.length ? t('host.notice.installSkipped', { n: skipped.length }) : '',
        }),
      );
      setNoticeTaskId(r.data.task_id);
      setInstallPanel(null);
      setSelHosts(new Set());
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setInstallBusy(false);
    }
  };

  const toggleSel = (id: number, on: boolean) => {
    const next = new Set(selHosts);
    if (on) next.add(id);
    else next.delete(id);
    setSelHosts(next);
  };

  // ：点「在装组件」数字展开本机组件清单；数据按需单台调详情端点（与详情页同源）
  const toggleHostComponents = (id: number) => {
    setHostInstError(null);
    if (expandedHostId === id) {
      setExpandedHostId(null);
      return;
    }
    setExpandedHostId(id);
    if (!hostInstCache[id]) {
      setHostInstLoading(true);
      getHost(id)
        .then((r) => setHostInstCache((m) => ({ ...m, [id]: r.data.instances ?? [] })))
        .catch((e) => setHostInstError(e instanceof ApiRequestError ? e.message : String(e)))
        .finally(() => setHostInstLoading(false));
    }
  };

  // 筛选后的行（客户端过滤：分组/Docker 状态/Agent 状态；搜索由 DataTable 全局搜索承担）
  const filteredRows = useMemo(() => rows.filter((h) => {
    if (dockerFilter !== 'all' && h.docker_state !== dockerFilter) return false;
    if (agentFilter !== 'all') {
      const st = h.agent?.status ?? 'not_installed';
      if (st !== agentFilter) return false;
    }
    if (groupFilter !== 'all' && (h.group_name || '') !== groupFilter) return false;
    return true;
  }), [rows, dockerFilter, agentFilter, groupFilter]);

  const groups = useMemo(() => [...new Set(rows.map((h) => h.group_name).filter(Boolean))], [rows]);

  const stats = useMemo(() => {
    const agentExpectedMissing = rows.filter((h) => h.agent_expected_note).length;
    const agentOnline = rows.filter((h) => h.agent?.status === 'online').length;
    return {
      agentExpectedMissing, agentOnline,
      dockerInstalled: rows.filter((h) => h.docker_state === 'installed').length,
      dockerAbsent: rows.filter((h) => h.docker_state === 'absent').length,
      dockerUnknown: rows.filter((h) => h.docker_state === 'unknown').length,
    };
  }, [rows]);

  // 部署单状态标签（渲染时取词，切语言随路由重挂载生效）
  const orderStatusLabel = (s: string) => ({
    succeeded: t('host.order.succeeded'), failed: t('host.order.failed'), partial_failed: t('host.order.partial'),
    running: t('host.order.running'), queued: t('host.order.queued'), rolled_back: t('host.order.rolledBack'),
  }[s] ?? s);

  const columns = useMemo<ColumnDef<HostOut, any>[]>(() => {
    const cols: ColumnDef<HostOut, any>[] = [];
    if (isAdmin) {
      cols.push({
        id: 'sel',
        header: () => {
          const total = filteredRows.length;
          const selCount = filteredRows.filter((h) => selHosts.has(h.id)).length;
          return (
            <Checkbox
              checked={total > 0 && selCount === total ? true : selCount > 0 ? 'indeterminate' : false}
              onCheckedChange={(v) => toggleSelAll(Boolean(v))}
              aria-label={t('host.selAll')}
              title={t('host.selAll')}
            />
          );
        },
        enableSorting: false,
        meta: { label: t('host.sel') },
        cell: ({ row }) => (
          <Checkbox
            checked={selHosts.has(row.original.id)}
            onCheckedChange={(v) => toggleSel(row.original.id, Boolean(v))}
            aria-label={t('host.selRow', { name: row.original.name })}
          />
        ),
      });
    }
    cols.push(
      { accessorKey: 'id', header: 'ID', meta: { label: 'ID' } },
      {
        accessorKey: 'name',
        header: t('host.col.name'),
        meta: { label: t('host.col.name') },
        cell: ({ row }) => (
          <span className="block whitespace-normal">
            <span className="flex items-center gap-1.5 font-medium">
              {row.original.name}
              {row.original.demo && <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">{t('host.demo')}</Badge>}
            </span>
            {row.original.group_name && <span className="text-muted-foreground block text-xs">{t('host.col.groupPrefix', { g: row.original.group_name })}</span>}
          </span>
        ),
      },
      { accessorKey: 'mgmt_ip', header: t('host.f.mgmtIp'), meta: { label: t('host.f.mgmtIp') }, cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
      {
        id: 'sys',
        header: t('host.col.sys'),
        meta: { label: t('host.col.sysShort') },
        cell: ({ row }) => {
          const h = row.original;
          const main = [h.os_name || h.os, h.arch].filter(Boolean).join(' / ');
          if (!main) return <span className="text-muted-foreground">{t('db.unknown')}</span>;
          return (
            <span className="block whitespace-normal">
              {main}
              {h.kernel && <span className="text-muted-foreground block text-xs">{h.kernel}</span>}
            </span>
          );
        },
      },
      {
        id: 'docker',
        header: 'Docker',
        meta: { label: 'Docker' },
        cell: ({ row }) => {
          const h = row.original;
          const sub = dockerBadgeSubtext(h);
          return (
            <span className="block whitespace-normal">
              <DockerBadge state={h.docker_state} version={h.docker_version} composeVersion={h.compose_version} detectedAt={h.docker_detected_at} source={h.docker_detect_source} />
              {sub && <span className="text-muted-foreground block text-xs">{sub}</span>}
            </span>
          );
        },
      },
      {
        id: 'agent',
        header: 'Agent',
        meta: { label: 'Agent' },
        cell: ({ row }) => (
          <>
            <AgentBadgeChip state={row.original.agent?.status ?? 'not_installed'} />
            {row.original.agent_expected_note && <div className="mt-0.5 text-xs text-[var(--state-warn-text)]">{t('host.stat.agentMissing')}</div>}
          </>
        ),
      },
      {
        id: 'inst_count',
        header: t('host.col.instCount'),
        meta: { label: t('host.col.instCount') },
        cell: ({ row }) => {
          const n = row.original.instances_count ?? 0;
          if (n <= 0) return <span className="text-muted-foreground">—</span>;
          const open = expandedHostId === row.original.id;
          return (
            <button
              type="button"
              className="inline-flex cursor-pointer items-center gap-0.5 hover:text-foreground hover:underline"
              aria-expanded={open}
              title={t('host.inst.viewTitle')}
              onClick={() => toggleHostComponents(row.original.id)}
            >
              {t('host.instCountN', { n })}
              {open ? <ChevronDown className="size-3" /> : <ChevronRight className="size-3" />}
            </button>
          );
        },
      },
      {
        id: 'last_order',
        header: t('host.col.lastDeploy'),
        meta: { label: t('host.col.lastDeploy') },
        cell: ({ row }) => {
          const lo = row.original.last_order;
          if (!lo) return <span className="text-muted-foreground">—</span>;
          return (
            <span className="block whitespace-normal">
              <span className={lo.status === 'succeeded' ? 'text-[var(--state-ok-text)]' : lo.status === 'failed' || lo.status === 'partial_failed' ? 'text-[var(--state-warn-text)]' : ''}>
                {orderStatusLabel(lo.status)}
              </span>
              <span className="text-muted-foreground block text-xs">
                #{lo.order_id} · {lo.order_type} · {fmtTime(lo.created_at)}
              </span>
            </span>
          );
        },
      },
      // ：status 为心跳派生态（reachable/unreachable/unknown），状态位悬浮提示明示派生口径
      { accessorKey: 'status', header: t('host.col.status'), meta: { label: t('host.col.status') }, cell: ({ getValue }) => <HostStatusBadge state={getValue<string>()} /> },
    );
    if (canWrite) {
      cols.push({
        id: 'actions',
        header: t('host.col.actions'),
        enableSorting: false,
        meta: { label: t('host.col.actions') },
        cell: ({ row }) => {
          const h = row.original;
          const dbusy = detecting.has(h.id);
          return (
            <span className="flex flex-wrap gap-1.5">
              <Button variant="outline" size="sm" asChild><Link to={`/hosts/${h.id}`}>{t('host.details')}</Link></Button>
              <Button variant="outline" size="sm" onClick={() => openEdit(h)}>{t('host.edit')}</Button>
              <Button variant="outline" size="sm" disabled={dbusy || !h.credential_id}
                title={h.credential_id ? t('host.detectTitle') : t('host.noCredential')}
                onClick={() => detect(h)}>
                <RefreshCw className={dbusy ? 'animate-spin' : ''} /> {dbusy ? t('host.detecting') : t('host.detect')}
              </Button>
              {isAdmin && h.docker_state !== 'installed' && (
                <Button variant="outline" size="sm" disabled={!h.credential_id}
                  title={h.credential_id ? t('host.installDockerTitle') : t('host.noCredential')}
                  onClick={() => openInstall([h])}>
                  {t('host.installDocker')}
                </Button>
              )}
              <Button variant="destructive" size="sm" disabled={busy} onClick={() => setConfirmRetireHost(h)}>{t('host.retire')}</Button>
            </span>
          );
        },
      });
    }
    return cols;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [canWrite, isAdmin, busy, detecting, selHosts, expandedHostId, filteredRows]);

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="text-muted-foreground text-sm">
          {t('host.totalLine', { n: total, time: dataTime == null ? t('host.noDataTime') : fmtTime(dataTime) })}
        </p>
        {canWrite && (
          <Button size="sm" className="ml-auto" onClick={openCreate}>
            <CirclePlus /> {t('host.createBtn')}
          </Button>
        )}
      </div>

      <StatCardGrid>
        <StatCard label={t('host.stat.total')} value={total} />
        <StatCard label={t('host.stat.agentOnline')} value={stats.agentOnline} dot="var(--state-ok)" />
        <StatCard label={t('host.stat.dockerInstalled')} value={stats.dockerInstalled} dot="var(--state-ok)" />
        <StatCard label={t('db.absent')} value={stats.dockerAbsent} dot="var(--state-down)" />
        <StatCard label={t('db.unknown')} value={stats.dockerUnknown} dot="var(--state-unknown)" />
        <StatCard label={t('host.stat.agentMissing')} value={stats.agentExpectedMissing} dot="var(--state-warn)" />
      </StatCardGrid>
      <Card className="mb-4 gap-2 px-4 py-3">
        <p className="text-muted-foreground text-xs font-medium">{t('host.statDistTitle')}</p>
        <StateTracker
          total={rows.length}
          segments={[
            { label: t('host.state.reachable'), count: rows.filter((h) => h.status === 'reachable').length, color: 'emerald' },
            { label: t('host.state.unreachable'), count: rows.filter((h) => h.status === 'unreachable').length, color: 'red' },
            { label: t('host.state.unknown'), count: rows.filter((h) => h.status === 'unknown').length, color: 'zinc' },
          ]}
        />
      </Card>

      {notice && (
        <Alert variant="success" className="mb-3">
          <AlertTitle>{t('host.opOk')}</AlertTitle>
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

      {confirmRetireHost && (
        <Alert variant="destructive" className="mb-3">
          <AlertTitle>{t('host.retireConfirmTitle', { name: confirmRetireHost.name, id: confirmRetireHost.id })}</AlertTitle>
          <AlertDescription className="mt-2 flex flex-wrap items-center gap-3">
            <span>{t('host.retireConfirmDesc')}</span>
            <div className="flex gap-2">
              <Button size="sm" variant="destructive" disabled={busy} onClick={() => confirmRetire(confirmRetireHost)}>
                {busy ? t('host.retiring') : t('host.retireConfirm')}
              </Button>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => setConfirmRetireHost(null)}>
                {t('host.cancel')}
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      {confirmBatchRetire && (
        <Alert variant="destructive" className="mb-3">
          <AlertTitle>{t('host.batchRetireConfirmTitle', { n: selHosts.size })}</AlertTitle>
          <AlertDescription className="mt-2">
            <p>{t('host.batchRetireConfirmDesc')}</p>
            <ul className="mt-2 space-y-1">
              {rows.filter((h) => selHosts.has(h.id)).map((h) => (
                <li key={h.id} className="flex flex-wrap items-center gap-2">
                  <span>{h.name}</span>
                  <span className="text-muted-foreground text-xs">{h.mgmt_ip}</span>
                  {(h.instances_count ?? 0) > 0 && (
                    <span className="text-[var(--state-warn-text)] text-xs">⚠ {t('host.batchRetireWarnInstances', { n: h.instances_count ?? 0 })}</span>
                  )}
                </li>
              ))}
            </ul>
            <div className="mt-3 flex gap-2">
              <Button size="sm" variant="destructive" disabled={busy} onClick={() => void runBatchRetire()}>
                {busy ? t('host.retiring') : t('host.batchRetireConfirm')}
              </Button>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => setConfirmBatchRetire(false)}>
                {t('host.cancel')}
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      {batchRetireResult && (
        <Alert className="mb-3">
          <AlertTitle>{t('host.batchRetireResult', { ok: batchRetireResult.ok, fail: batchRetireResult.fails.length })}</AlertTitle>
          <AlertDescription className="mt-2">
            {batchRetireResult.fails.length > 0 && (
              <ul className="space-y-1">
                {batchRetireResult.fails.map((f) => (
                  <li key={f.name} className="text-destructive text-xs">{f.name}：{f.error}</li>
                ))}
              </ul>
            )}
            <div className="mt-2">
              <Button size="sm" variant="ghost" onClick={() => setBatchRetireResult(null)}>{t('host.batchRetireDismiss')}</Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      {confirmBatchInst && (
        <Alert variant="destructive" className="mb-3">
          <AlertTitle>{t('host.instBatchRetireTitle', { n: selInsts.size })}</AlertTitle>
          <AlertDescription className="mt-2">
            <p>{t('host.instBatchRetireDesc')}</p>
            <ul className="mt-2 space-y-1">
              {selectedInstDetails.map((inst) => (
                <li key={inst.id} className="flex flex-wrap items-center gap-2">
                  <span>{inst.component_key}</span>
                  <span className="text-muted-foreground text-xs">@ {inst.host_name || rows.find((h) => h.id === inst.host_id)?.name || '#' + inst.host_id}</span>
                </li>
              ))}
            </ul>
            <div className="mt-3 flex gap-2">
              <Button size="sm" variant="destructive" disabled={busy} onClick={() => void runBatchInstRetire()}>
                {busy ? t('host.retiring') : t('host.instBatchRetireConfirm')}
              </Button>
              <Button size="sm" variant="ghost" disabled={busy} onClick={() => setConfirmBatchInst(false)}>
                {t('host.cancel')}
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      {batchInstResult && (
        <Alert className="mb-3">
          <AlertTitle>{t('host.instBatchRetireResult', { ok: batchInstResult.ok, fail: batchInstResult.fails.length })}</AlertTitle>
          <AlertDescription className="mt-2">
            {batchInstResult.fails.length > 0 && (
              <ul className="space-y-1">
                {batchInstResult.fails.map((f) => (
                  <li key={f.name} className="text-destructive text-xs">{f.name}：{f.reason}</li>
                ))}
              </ul>
            )}
            <div className="mt-2">
              <Button size="sm" variant="ghost" onClick={() => setBatchInstResult(null)}>{t('host.batchRetireDismiss')}</Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      {/* DK-5 安装确认面板：目标主机/安装方式/预计动作全显形，二次确认后才发起 */}
      {installPanel && (
        <Card className="mb-4 max-w-3xl gap-3 border-[var(--state-warn-border)] px-5 py-4">
          <h4 className="flex items-center gap-2 text-sm font-semibold">
            <ShieldCheck className="text-[var(--state-warn-text)]" /> {t('host.installTitle')}
          </h4>
          <div className="text-sm">
            <p className="mb-1 font-medium">{t('host.installTargets', { n: installPanel.hosts.length })}</p>
            <ul className="text-muted-foreground list-inside list-disc text-xs">
              {installPanel.hosts.map((h) => (
                <li key={h.id}>#{h.id} {h.name}（{t('host.installCur')}{h.docker_state === 'absent' ? t('db.absent') : t('db.unknown')}{h.credential_id ? '' : t('host.installSkipNoCred')}）</li>
              ))}
            </ul>
          </div>
          <div className="text-muted-foreground text-xs leading-relaxed">
            <p className="flex items-center gap-1">{t('host.installDesc')}
              <InfoTip>{t('host.installTip')}</InfoTip></p>
          </div>
          <div className="flex items-center gap-3">
            <Button disabled={installBusy} onClick={confirmInstall}>
              {installBusy ? t('host.starting') : t('host.confirmInstall')}
            </Button>
            <Button variant="ghost" onClick={() => setInstallPanel(null)}>{t('host.cancel')}</Button>
            <span className="text-muted-foreground text-xs">{t('host.installOnlySelected')}</span>
          </div>
        </Card>
      )}

      {editing && (
        <Card className="mb-4 max-w-3xl gap-4 px-5 py-4">
          <h4 className="text-sm font-semibold">{editing?.id ? t('host.editTitle', { name: editing.name }) : t('host.createTitle')}</h4>
          <div className="flex flex-wrap gap-3">
            <div className="flex flex-1 flex-col gap-1.5 min-w-56">
              <Label>{t('host.f.name')}</Label>
              <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.mgmtIp')}</Label>
              <Input value={form.mgmt_ip} onChange={(e) => setForm({ ...form, mgmt_ip: e.target.value })} className="w-40" />
            </div>
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.sshPort')}</Label>
              <Input type="number" className="w-20" value={form.ssh_port} onChange={(e) => setForm({ ...form, ssh_port: Number(e.target.value) || 22 })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.sshUser')}</Label>
              <Input className="w-28" value={form.ssh_user} onChange={(e) => setForm({ ...form, ssh_user: e.target.value })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.sshCred')}</Label>
              <Select
                value={form.credential_id != null ? String(form.credential_id) : 'none'}
                onValueChange={(v) => setForm({ ...form, credential_id: v === 'none' ? null : Number(v) })}
              >
                <SelectTrigger className="w-56"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('host.f.noCred')}</SelectItem>
                  {sshCreds.map((c) => (
                    <SelectItem key={c.id} value={String(c.id)}>
                      #{c.id} {c.name}（{c.kind === 'ssh_password' ? t('host.credKind.password') : t('host.credKind.key')}）
                    </SelectItem>
                  ))}
                  {form.credential_id != null && !sshCreds.some((c) => c.id === form.credential_id) && (
                    <SelectItem value={String(form.credential_id)}>{t('host.credCurrent', { id: form.credential_id })}</SelectItem>
                  )}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.agentExpected')}</Label>
              <Select value={String(form.agent_expected)} onValueChange={(v) => setForm({ ...form, agent_expected: Number(v) })}>
                <SelectTrigger className="w-20"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="0">0</SelectItem>
                  <SelectItem value="1">1</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.os')}</Label>
              <Input className="w-32" value={form.os} onChange={(e) => setForm({ ...form, os: e.target.value })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.arch')}</Label>
              <Input className="w-24" value={form.arch} onChange={(e) => setForm({ ...form, arch: e.target.value })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.site')}</Label>
              <Input className="w-32" value={form.site} onChange={(e) => setForm({ ...form, site: e.target.value })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('host.f.group')}</Label>
              <Input className="w-28" value={form.group_name} onChange={(e) => setForm({ ...form, group_name: e.target.value })} />
            </div>
          </div>
          <div className="flex flex-col gap-1.5">
            <Label>{t('host.f.labels')}</Label>
            <Textarea value={form.labels_text} onChange={(e) => setForm({ ...form, labels_text: e.target.value })} placeholder='{"env":"prod"}' />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label>{t('host.f.remark')}</Label>
            <Input value={form.remark} onChange={(e) => setForm({ ...form, remark: e.target.value })} />
          </div>
          <div className="flex items-center gap-3">
            <InfoTip>{t('host.formAutoNote')}</InfoTip>
            <Button disabled={busy || !form.name.trim()} onClick={submit}>
              {busy ? t('host.submitting') : editing?.id ? t('host.saveEdit') : t('host.createSubmit')}
            </Button>
            <Button variant="ghost" onClick={() => setEditing(null)}>{t('host.cancel')}</Button>
            <InfoTip>{editing?.id ? t('host.editAuditNote') : t('host.createStatusNote')}</InfoTip>
          </div>
          {formError && <p className="text-destructive text-sm whitespace-pre-wrap">{formError}</p>}
        </Card>
      )}

      <DataTable<HostOut>
        columns={columns}
        data={filteredRows}
        loading={loading}
        error={error}
        getRowId={(h) => String(h.id)}
        isExpanded={(h) => expandedHostId === h.id}
        expandedContent={(h) => (
          <div>
            {hostInstLoading && expandedHostId === h.id && !hostInstCache[h.id] && (
              <p className="text-muted-foreground text-sm">{t('host.inst.loading')}</p>
            )}
            {hostInstError && expandedHostId === h.id && !hostInstCache[h.id] && (
              <p className="text-destructive text-sm">{hostInstError}</p>
            )}
            {hostInstCache[h.id] &&
              (hostInstCache[h.id].length === 0 ? (
                <p className="text-muted-foreground text-sm">{t('host.inst.empty')}</p>
              ) : (
                <ul className="grid gap-x-10 gap-y-1.5 md:grid-cols-2">
                  {hostInstCache[h.id].map((inst) => (
                    <li key={inst.id} className="flex items-center gap-2 text-sm">
                      {canWrite && inst.status !== 'undeployed' && (
                        <Checkbox
                          checked={selInsts.has(inst.id)}
                          onCheckedChange={(v) => {
                            const next = new Set(selInsts);
                            if (v === true) next.add(inst.id); else next.delete(inst.id);
                            setSelInsts(next);
                          }}
                          aria-label={inst.component_key}
                        />
                      )}
                      <span className="text-foreground">{inst.name}</span>
                      <code className="text-muted-foreground text-xs">{inst.component_key}</code>
                      <StateBadge state={inst.status} />
                      {inst.status !== 'undeployed' && (
                        <span className="ml-auto">
                          <InstanceActions instance={inst} canWrite={canWrite} />
                        </span>
                      )}
                    </li>
                  ))}
                </ul>
              ))}
            {selInsts.size > 0 && (
              <div className="mt-3 flex flex-wrap items-center gap-2">
                <span className="text-muted-foreground text-xs">{t('host.instBatchSelected', { n: selInsts.size })}</span>
                <Button size="sm" variant="destructive" disabled={!canWrite || busy} onClick={() => setConfirmBatchInst(true)}>
                  {t('host.instBatchRetire')}
                </Button>
                <Button size="sm" variant="ghost" disabled={busy} onClick={() => setSelInsts(new Set())}>
                  {t('host.cancel')}
                </Button>
              </div>
            )}
          </div>
        )}
        searchPlaceholder={t('host.searchPh')}
        emptyMessage={t('host.empty')}
        filters={
          <div className="flex flex-wrap items-center gap-2">
            <Select value={dockerFilter} onValueChange={setDockerFilter}>
              <SelectTrigger className="w-36"><SelectValue placeholder={t('host.filter.dockerPh')} /></SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('host.filter.dockerAll')}</SelectItem>
                <SelectItem value="installed">{t('host.filter.installed')}</SelectItem>
                <SelectItem value="absent">{t('db.absent')}</SelectItem>
                <SelectItem value="unknown">{t('db.unknown')}</SelectItem>
              </SelectContent>
            </Select>
            <Select value={agentFilter} onValueChange={setAgentFilter}>
              <SelectTrigger className="w-36"><SelectValue placeholder={t('host.filter.agentPh')} /></SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('host.filter.agentAll')}</SelectItem>
                <SelectItem value="online">{t('host.filter.online')}</SelectItem>
                <SelectItem value="late">{t('host.filter.late')}</SelectItem>
                <SelectItem value="offline">{t('host.filter.offline')}</SelectItem>
                <SelectItem value="not_installed">{t('host.filter.notInstalled')}</SelectItem>
              </SelectContent>
            </Select>
            <Select value={groupFilter} onValueChange={setGroupFilter}>
              <SelectTrigger className="w-36"><SelectValue placeholder={t('host.f.group')} /></SelectTrigger>
              <SelectContent>
                <SelectItem value="all">{t('host.filter.groupAll')}</SelectItem>
                {groups.map((g) => <SelectItem key={g} value={g}>{g}</SelectItem>)}
              </SelectContent>
            </Select>
          </div>
        }
        actions={
          <div className="flex flex-wrap items-center gap-2">
            <Button size="sm" variant="outline" disabled={loading} onClick={load}>
              <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('host.refresh')}
            </Button>
            {isAdmin && (
              <Button size="sm" variant="outline" disabled={selHosts.size === 0 || Boolean(installPanel)}
                title={selHosts.size === 0 ? t('host.batchSelTitle') : t('host.batchTitle')}
                onClick={() => openInstall(rows.filter((h) => selHosts.has(h.id)))}>
                {t('host.batchInstall', { n: selHosts.size })}
              </Button>
            )}
            {canWrite && selHosts.size > 0 && (
              <Button size="sm" variant="destructive" disabled={busy || confirmBatchRetire}
                onClick={() => { setBatchRetireResult(null); setConfirmBatchRetire(true); }}>
                {t('host.batchRetire', { n: selHosts.size })}
              </Button>
            )}
          </div>
        }
      />

      {!canWrite && <p className="mt-4 flex items-center gap-1"><InfoTip>{t('host.readOnlyNote')}</InfoTip></p>}
      {canWrite && !isAdmin && <p className="mt-4 flex items-center gap-1"><InfoTip>{t('host.adminOnlyNote')}</InfoTip></p>}
    </div>
  );
}

// 设备管理页：列表 + 详情展开（OID 勾选集）+ 建档/改档 + 删除 + 分组管理 + CSV 导入导出。
// 数据只来自真 API（GET/POST/PUT/DELETE /api/devices、GET/POST/PUT /api/device-groups、CSV import/export、
// GET /api/credentials、GET /api/hosts、GET /api/components）；
// 演示设备 [演示] 双打标（琥珀描边 chip）；status=unknown 一律灰显不涂绿；
// 归属校验在 API 层（主机已纳管/实例采集类/凭据 kind 匹配），本页仅做联动过滤与提示，不复制判定权威。
import { useCallback, useEffect, useMemo, useState } from 'react';
import { CirclePlus, Download, FileUp, Layers, ListPlus, RefreshCw } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  listDevices, getDevice, createDevice, updateDevice, deleteDevice, probeDevice,
  listCredentials, listHosts, listComponents, getHost, fmtTime, ApiRequestError,
  listDeviceGroups, createDeviceGroup, updateDeviceGroup, importDevicesCsv, downloadDevicesCsv, batchDevices,
  type DeviceOut, type DeviceDetailOut, type DeviceWriteIn, type CredentialOut,
  type InstanceOut, type HostOut, type DeviceGroupOut,
} from '../api/client';
import { StateBadge } from '../components/StateBadge';
import { OnboardWizard } from '../components/OnboardWizard';
import { SshSnmpDrawer } from '../components/SshSnmpDrawer';
import { DevicePorts } from '../components/DevicePorts';
import { DataTable } from '../components/DataTable';
import { InfoTip } from '../components/InfoTip';
import { StatCardGrid, StatCard, StateTracker } from '../components/StatBlock';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import {
  Select, SelectContent, SelectGroup, SelectItem, SelectLabel, SelectTrigger, SelectValue,
} from '@/components/ui/select';
import { useI18n } from '@/i18n';

// 双语（ 件一·7）：TIER_LABEL 由模块级常量改为组件内 tierLabel 函数（渲染期按语言取词）。
const SNMP_KIND: Record<string, string> = { v1: 'snmp_v2c', v2c: 'snmp_v2c', v3: 'snmp_v3' };

interface FormState {
  name: string; mgmt_ip: string; vendor: string; model: string; firmware: string;
  device_type: string; site: string; business_ip: string;
  snmp_version: string; credential_id: number | null; port: number;
  group_id: number | null; host_id: number | null; collector_instance_id: number | null;
  data_mode: string; collect_tier: string; collect_interval_sec: number | null;
}

const EMPTY_FORM: FormState = {
  name: '', mgmt_ip: '', vendor: '', model: '', firmware: '', device_type: '', site: '', business_ip: '',
  snmp_version: '', credential_id: null, port: 161, group_id: null, host_id: null,
  collector_instance_id: null, data_mode: '', collect_tier: '', collect_interval_sec: null,
};

// groupCollectorsByHost 采集器下拉按主机分组：组键=实例 host_name
// （空/空白归未归属组、排最后）；组按主机名字典序，组内按实例 id 升序。
// 只决定呈现顺序，分组不改 item 的 value/文案与选中提交逻辑。
function groupCollectorsByHost(insts: InstanceOut[]): { host: string | null; items: InstanceOut[] }[] {
  const byHost = new Map<string | null, InstanceOut[]>();
  for (const i of insts) {
    const h = i.host_name != null && i.host_name.trim() !== '' ? i.host_name : null;
    const arr = byHost.get(h);
    if (arr) arr.push(i);
    else byHost.set(h, [i]);
  }
  const groups = [...byHost.entries()].map(([host, items]) => ({
    host,
    items: [...items].sort((a, b) => a.id - b.id),
  }));
  groups.sort((a, b) => {
    if (a.host == null) return 1;
    if (b.host == null) return -1;
    return a.host.localeCompare(b.host);
  });
  return groups;
}

function toForm(d: DeviceOut): FormState {
  return {
    name: d.name, mgmt_ip: d.mgmt_ip, vendor: d.vendor, model: d.model,
    firmware: d.firmware ?? '', device_type: d.device_type, site: d.site, business_ip: d.business_ip ?? '',
    snmp_version: d.snmp_version ?? '', credential_id: d.credential_id, port: d.port || 161,
    group_id: d.group_id, host_id: d.host_id, collector_instance_id: d.collector_instance_id,
    data_mode: d.data_mode ?? '', collect_tier: d.collect_tier ?? '', collect_interval_sec: d.collect_interval_sec,
  };
}

export default function DevicesPage({ role }: { role: string | null }) {
  const { t } = useI18n();
  // 采集档名（渲染期取词；未登记的档名原样显示）
  const tierLabel = (k: string) =>
    ({ core: t('dev.tier.core'), aggregation: t('dev.tier.aggregation'), access: t('dev.tier.access') }[k] ?? k);
  const [rows, setRows] = useState<DeviceOut[]>([]);
  const [total, setTotal] = useState(0);
  const [dataTime, setDataTime] = useState<number | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const canWrite = role === 'admin' || role === 'operator';

  // 详情展开（GET /api/devices/:id 懒加载，含 oid_selections）
  const [expandedId, setExpandedId] = useState<number | null>(null);
  const [detail, setDetail] = useState<Record<number, DeviceDetailOut>>({});
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState<string | null>(null);

  // 表单与其引用数据（凭据/主机/采集类实例；实例清单懒加载——打开表单才拉）
  const [editing, setEditing] = useState<DeviceOut | null>(null); // null=无表单，{}=新建
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [formError, setFormError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [creds, setCreds] = useState<CredentialOut[]>([]);
  const [selectedIds, setSelectedIds] = useState<number[]>([]);
  const [batchBusy, setBatchBusy] = useState(false);
  const [batchOid, setBatchOid] = useState('');
  // OID 测试未填提示就地显示在工具条输入框旁（原先走页面顶部 notice，
  // 用户滚到测试区看不见、还得往上拉——2026-12-09 用户亲点改就地）。
  const [batchHint, setBatchHint] = useState<string | null>(null);
  const [batchGroupId, setBatchGroupId] = useState('');
  const [batchCredId, setBatchCredId] = useState('');
  const [hosts, setHosts] = useState<HostOut[]>([]);
  const [collectorInsts, setCollectorInsts] = useState<InstanceOut[] | null>(null);
  const collectorGroups = useMemo(() => groupCollectorsByHost(collectorInsts ?? []), [collectorInsts]);

  // 分组与 CSV
  const [groups, setGroups] = useState<DeviceGroupOut[]>([]);
  const [showGroups, setShowGroups] = useState(false);
  const [groupForm, setGroupForm] = useState<{ id: number | null; name: string; remark: string }>({ id: null, name: '', remark: '' });
  const [csvResult, setCsvResult] = useState<{ imported: number; failed: number; errors: Array<{ row: number; reason: string }> } | null>(null);
  // 纳管向导（七步）与入口状态（devicepage 线）
  const [wizardOpen, setWizardOpen] = useState(false);
  const [sshDevice, setSshDevice] = useState<DeviceOut | null>(null);
  const [wizardSeed, setWizardSeed] = useState<number | null>(null);
  const [confirmDeleteDevice, setConfirmDeleteDevice] = useState<DeviceOut | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [probeBusyId, setProbeBusyId] = useState<number | null>(null);

  const load = useCallback(() => {
    setLoading(true);
    setError(null);
    // 凭据清单随列表一并加载（列表「凭据」列显示档案名；403/失败不阻塞设备列表本身）
    Promise.all([listDevices(), listCredentials().catch(() => null), listDeviceGroups().catch(() => null)])
      .then(([r, c, g]) => {
        setRows(r.data);
        setTotal(r.total);
        setDataTime(r.data_time);
        if (c) setCreds(c.data);
        if (g) setGroups(g.data);
      })
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setLoading(false));
  }, []);

  useEffect(() => load(), [load]);

  // 立即探活（H15）：结果落证据表后整表重载呈现；探活不改变设备状态列。
  const doProbe = (id: number) => {
    setProbeBusyId(id);
    probeDevice(id)
      .then(() => load())
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)))
      .finally(() => setProbeBusyId(null));
  };

  const toggleDetail = (id: number) => {
    setDetailError(null);
    if (expandedId === id) {
      setExpandedId(null);
      return;
    }
    setExpandedId(id);
    if (!detail[id]) {
      setDetailLoading(true);
      getDevice(id)
        .then((r) => setDetail((m) => ({ ...m, [id]: r.data })))
        .catch((e) => setDetailError(e instanceof ApiRequestError ? e.message : String(e)))
        .finally(() => setDetailLoading(false));
    }
  };

  // 打开表单时懒加载引用数据；采集类实例清单按口径前端过滤（category=snmp 或双模 data_mode_applies=1）
  const openForm = async (d: DeviceOut | null) => {
    setEditing(d ?? ({} as DeviceOut));
    setForm(d ? toForm(d) : EMPTY_FORM);
    setFormError(null);
    setCollectorInsts(null);
    try {
      const [c, h, compsR] = await Promise.all([
        listCredentials(),
        listHosts('page_size=100'),
        listComponents('page_size=200'),
      ]);
      setCreds(c.data);
      setHosts(h.data);
      const collectClass = new Set(
        compsR.data.filter((x) => x.category === 'snmp' || x.data_mode_applies === 1).map((x) => x.key),
      );
      const insts = await Promise.all(h.data.map((x) => getHost(x.id).catch(() => null)));
      setCollectorInsts(
        insts.flatMap((r) => (r ? r.data.instances ?? [] : [])).filter((i) => collectClass.has(i.component_key)),
      );
    } catch (e) {
      setFormError(t('dev.err.refLoad', { err: e instanceof ApiRequestError ? e.message : String(e) }));
    }
  };

  const submit = async () => {
    if (!form.name.trim() || !form.mgmt_ip.trim()) {
      setFormError(t('dev.err.nameIpRequired'));
      return;
    }
    setBusy(true);
    setFormError(null);
    const payload: DeviceWriteIn = {
      name: form.name.trim(), mgmt_ip: form.mgmt_ip.trim(),
      vendor: form.vendor.trim(), model: form.model.trim(),
      firmware: form.firmware.trim() ? form.firmware.trim() : null,
      device_type: form.device_type.trim(), site: form.site.trim(),
      business_ip: form.business_ip.trim() ? form.business_ip.trim() : null,
      snmp_version: form.snmp_version || null,
      credential_id: form.credential_id,
      port: form.port,
      group_id: form.group_id, host_id: form.host_id, collector_instance_id: form.collector_instance_id,
      data_mode: form.data_mode, collect_tier: form.collect_tier,
      collect_interval_sec: form.collect_interval_sec,
    };
    try {
      if (editing?.id) {
        await updateDevice(editing.id, payload);
        setNotice(t('dev.notice.updated', { id: editing.id }));
      } else {
        const r = await createDevice(payload);
        setNotice(t('dev.notice.created', { id: r.data.id }));
      }
      setEditing(null);
      load();
    } catch (e) {
      setFormError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const confirmDoDeleteDevice = async (d: DeviceOut) => {
    setDeleteBusy(true);
    setError(null);
    setNotice(null);
    try {
      await deleteDevice(d.id);
      setNotice(t('dev.notice.deleted', { id: d.id, name: d.name }));
      setConfirmDeleteDevice(null);
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setDeleteBusy(false);
    }
  };

  const submitGroup = async () => {
    if (!groupForm.name.trim()) return;
    try {
      if (groupForm.id == null) {
        await createDeviceGroup(groupForm.name.trim(), groupForm.remark.trim() || undefined);
        setNotice(t('dev.notice.groupCreated', { name: groupForm.name.trim() }));
      } else {
        await updateDeviceGroup(groupForm.id, { name: groupForm.name.trim(), remark: groupForm.remark.trim() });
        setNotice(t('dev.notice.groupUpdated', { id: groupForm.id }));
      }
      setGroupForm({ id: null, name: '', remark: '' });
      load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    }
  };

  const doImportCsv = async (f: File) => {
    setError(null);
    try {
      const r = await importDevicesCsv(f);
      setCsvResult(r.data);
      setNotice(t('dev.notice.csvImported', { n: r.data.imported, f: r.data.failed }));
      load();
    } catch (e) {
      setError(t('dev.err.csvImport', { err: e instanceof ApiRequestError ? e.message : String(e) }));
    }
  };

  const doExportCsv = async (template: boolean) => {
    try {
      await downloadDevicesCsv(template);
    } catch (e) {
      setError(t('dev.err.csvExport', { err: e instanceof ApiRequestError ? e.message : String(e) }));
    }
  };

  const credOf = (id: number | null) => (id == null ? null : creds.find((c) => c.id === id) ?? null);
  const instOf = (id: number | null) => (id == null ? null : collectorInsts?.find((i) => i.id === id) ?? null);
  // SNMP 版本变化时联动过滤凭据 kind（后端权威校验 kind 匹配，本页只做提示过滤）
  const credChoices = creds.filter((c) => {
    if (c.kind !== 'snmp_v2c' && c.kind !== 'snmp_v3') return false;
    const want = SNMP_KIND[form.snmp_version];
    return !want || c.kind === want;
  });

  // 统计块（Tremor）
  const stats = useMemo(() => {
    const onboarded = rows.filter((d) => d.onboarding_status === 'complete').length;
    const v3Pending = rows.filter((d) => d.snmp_version === 'v3' && d.v3_verify_status !== 'verified').length;
    return { onboarded, pending: rows.length - onboarded, v3Pending };
  }, [rows]);

  const toggleOne = (id: number) =>
    setSelectedIds((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  const toggleAll = () =>
    setSelectedIds((prev) => {
      const pageIds = rows.map((r) => r.id);
      return pageIds.every((id) => prev.includes(id))
        ? prev.filter((id) => !pageIds.includes(id))
        : Array.from(new Set([...prev, ...pageIds]));
    });

  const BATCH_LABEL: Record<string, string> = {
    connect: t('dev.batch.connect'), check_credential: t('dev.batch.checkCred'), oid_test: t('dev.batch.oidTest'),
    set_group: t('dev.batchAction.setGroup'), set_credential: t('dev.batchAction.setCred'),
  };
  const runBatch = async (action: string) => {
    if (selectedIds.length === 0 || batchBusy) return;
    const body: { action: string; device_ids: number[]; oid?: string; group_id?: number; credential_id?: number } = {
      action, device_ids: selectedIds,
    };
    if (action === 'oid_test') {
      if (!batchOid.trim()) { setBatchHint(t('dev.notice.oidRequired')); return; }
      body.oid = batchOid.trim();
    }
    if (action === 'set_group') {
      if (!batchGroupId) { setNotice(t('dev.notice.groupRequired')); return; }
      body.group_id = Number(batchGroupId);
    }
    if (action === 'set_credential') {
      if (!batchCredId) { setNotice(t('dev.notice.credRequired')); return; }
      body.credential_id = Number(batchCredId);
    }
    setBatchBusy(true);
    try {
      const r = await batchDevices(body);
      const sum = Object.entries(r.data.summary ?? {}).map(([k, v]) => `${k} ${v}`).join(' · ');
      setNotice(t('dev.notice.batchDone', { action: BATCH_LABEL[action] ?? action, id: r.data.task_id, status: r.data.status, sum: sum ? ` · ${sum}` : '' }));
      if (action === 'set_group' || action === 'set_credential') {
        setSelectedIds([]);
        load();
      }
    } catch (e) {
      setNotice(t('dev.notice.batchFailed', { action: BATCH_LABEL[action] ?? action, err: e instanceof ApiRequestError ? e.message : String(e) }));
    } finally {
      setBatchBusy(false);
    }
  };

  const columns = useMemo<ColumnDef<DeviceOut, any>[]>(() => {
    const cols: ColumnDef<DeviceOut, any>[] = [
      {
        id: 'select',
        header: () => (
          <Checkbox
            checked={rows.length > 0 && rows.every((r) => selectedIds.includes(r.id))}
            onCheckedChange={() => toggleAll()}
            aria-label={t('dev.aria.selectAll')}
          />
        ),
        meta: { label: t('dev.col.select') },
        enableSorting: false,
        cell: ({ row }) => (
          <Checkbox
            checked={selectedIds.includes(row.original.id)}
            onCheckedChange={() => toggleOne(row.original.id)}
            aria-label={t('dev.aria.selectDevice', { id: row.original.id })}
          />
        ),
      },
      { accessorKey: 'id', header: t('dev.col.id'), meta: { label: t('dev.col.id') } },
      {
        accessorKey: 'name',
        header: t('dev.col.name'),
        meta: { label: t('dev.col.name') },
        cell: ({ row }) => (
          <span className="flex max-w-[160px] flex-wrap items-center gap-1 whitespace-normal font-medium">
            {row.original.name}
            {row.original.demo && <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">{t('dev.demoTag')}</Badge>}
          </span>
        ),
      },
      {
        accessorKey: 'mgmt_ip',
        header: t('dev.col.mgmtIp'),
        meta: { label: t('dev.col.mgmtIp') },
        cell: ({ row }) => <span className="font-mono text-xs">{row.original.mgmt_ip}:{row.original.port}</span>,
      },
      {
        accessorKey: 'device_type',
        header: t('dev.col.type'),
        meta: { label: t('dev.col.type') },
        cell: ({ getValue }) => (getValue<string>() || '—') as string,
      },
      {
        id: 'vendor_model',
        header: t('dev.col.vendorModel'),
        meta: { label: t('dev.col.vendorModel') },
        cell: ({ row }) => (
          <span className="block max-w-[140px] whitespace-normal">
            {[row.original.vendor, row.original.model].filter(Boolean).join(' / ') || '—'}
          </span>
        ),
      },
      {
        accessorKey: 'snmp_version',
        header: t('dev.col.snmp'),
        meta: { label: t('dev.col.snmp') },
        cell: ({ getValue }) => (getValue<string>() || '—') as string,
      },
      {
        id: 'credential',
        header: t('dev.col.credential'),
        meta: { label: t('dev.col.credential') },
        cell: ({ row }) => {
          const cred = credOf(row.original.credential_id);
          return <span className="block max-w-[120px] whitespace-normal">{cred ? `#${cred.id} ${cred.name}` : '—'}</span>;
        },
      },
      {
        accessorKey: 'status',
        header: t('dev.col.status'),
        meta: { label: t('dev.col.status') },
        cell: ({ getValue }) => <StateBadge state={getValue<string>()} />,
      },
      {
        id: 'probe',
        header: t('dev.col.lastProbe'),
        meta: { label: t('dev.col.lastProbe') },
        cell: ({ row }) => {
          const p = row.original.probe;
          if (!p) return <span className="text-xs">{t('dev.probe.never')}</span>;
          const label: Record<string, string> = {
            ok: t('dev.probe.ok'), auth_failed: t('dev.probe.authFailed'), timeout_unreachable: t('dev.probe.timeout'),
            view_no_data: t('dev.probe.noData'), unsupported: t('dev.probe.unsupported'),
          };
          return (
            <span className="block max-w-[150px] whitespace-normal text-xs" title={p.last_note || undefined}>
              <Badge
                variant="outline"
                className={p.last_result === 'ok'
                  ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                  : p.last_result === 'unsupported'
                    ? 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]'
                    : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}
              >
                {p.method === 'snmp' ? 'SNMP' : 'ICMP'} · {label[p.last_result] ?? p.last_result}
              </Badge>
              <span className="mt-0.5 block">{fmtTime(row.original.last_seen_at)}</span>
              {p.consecutive_failures > 1 && <span className="block">{t('dev.probe.failures', { n: p.consecutive_failures })}</span>}
            </span>
          );
        },
      },
      {
        accessorKey: 'onboarding_status',
        header: t('dev.col.onboarding'),
        meta: { label: t('dev.col.onboarding') },
        cell: ({ getValue }) => (
          <Badge
            variant="outline"
            className={getValue<string>() === 'complete'
              ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
              : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}
          >
            {getValue<string>() === 'complete' ? t('dev.onboard.done') : t('dev.onboard.notDone')}
          </Badge>
        ),
      },
      {
        id: 'collect',
        header: t('dev.col.collect'),
        meta: { label: t('dev.col.collect') },
        cell: ({ row }) => {
          const d = row.original;
          return (
            <span className="block max-w-[120px] whitespace-normal text-xs">
              {tierLabel(d.collect_tier) || '—'}
              {d.data_mode ? ` · ${d.data_mode}` : ''}
              {d.collect_interval_sec != null ? ` · ${d.collect_interval_sec}s` : ''}
            </span>
          );
        },
      },
      {
        id: 'v3',
        header: t('dev.col.v3'),
        meta: { label: t('dev.col.v3') },
        cell: ({ row }) =>
          row.original.snmp_version === 'v3' ? (
            <Badge
              variant="outline"
              className={row.original.v3_verify_status === 'verified'
                ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}
            >
              v3 {row.original.v3_verify_status ?? 'pending'}
            </Badge>
          ) : (
            '—'
          ),
      },
      {
        id: 'actions',
        header: t('dev.col.actions'),
        enableSorting: false,
        meta: { label: t('dev.col.actions') },
        cell: ({ row }) => (
          <span className="flex flex-wrap gap-1">
            <Button variant="outline" size="sm" onClick={() => toggleDetail(row.original.id)}>
              {expandedId === row.original.id ? t('dev.collapse') : t('dev.detail')}
            </Button>
            {canWrite && (
              <Button variant="outline" size="sm" disabled={probeBusyId === row.original.id} onClick={() => doProbe(row.original.id)}>
                {probeBusyId === row.original.id ? t('dev.probe.running') : t('dev.probe.run')}
              </Button>
            )}
            {canWrite && row.original.onboarding_status !== 'complete' && (
              <Button variant="outline" size="sm" onClick={() => { setWizardSeed(row.original.id); setWizardOpen(true); }}>{t('dev.onboard.button')}</Button>
            )}
            {canWrite && (
              <Button variant="outline" size="sm" onClick={() => setSshDevice(row.original)}>{t('dev.ssh.entry')}</Button>
            )}
            {canWrite && (
              <Button variant="outline" size="sm" onClick={() => openForm(row.original)}>{t('dev.edit')}</Button>
            )}
            {canWrite && (
              <Button variant="destructive" size="sm" disabled={deleteBusy} onClick={() => setConfirmDeleteDevice(row.original)}>{t('dev.delete')}</Button>
            )}
          </span>
        ),
      },
    ];
    return cols;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [canWrite, creds, expandedId, collectorInsts, rows, selectedIds, deleteBusy]);

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      <div className="mb-4 flex flex-wrap items-center gap-3">
        <p className="text-muted-foreground text-sm">
          {t('dev.summary', { n: total })}{dataTime == null ? t('dev.dataTime.none') : fmtTime(dataTime)}
        </p>
        {canWrite && (
          <div className="ml-auto flex flex-wrap gap-2">
            <Button size="sm" variant="outline" disabled={loading} onClick={load}>
              <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('dev.refresh')}
            </Button>
            <Button size="sm" onClick={() => { setWizardSeed(null); setWizardOpen(true); }}>
              <ListPlus /> {t('dev.wizard.open')}
            </Button>
            <Button size="sm" onClick={() => openForm(null)}>
              <CirclePlus /> {t('dev.device.add')}
            </Button>
            <Button size="sm" variant="outline" onClick={() => setShowGroups((v) => !v)}>
              <Layers /> {t('dev.groups.manage')}
            </Button>
            <Button size="sm" variant="outline" onClick={() => doExportCsv(true)}>{t('dev.csv.template')}</Button>
            <Button size="sm" variant="outline" onClick={() => doExportCsv(false)}>
              <Download /> {t('dev.csv.export')}
            </Button>
            <label>
              <Button size="sm" variant="outline" asChild>
                <span className="cursor-pointer">
                  <FileUp /> {t('dev.csv.import')}
                  <input
                    type="file"
                    accept=".csv,text/csv"
                    className="hidden"
                    onChange={(e) => { const f = e.target.files?.[0]; if (f) void doImportCsv(f); e.target.value = ''; }}
                  />
                </span>
              </Button>
            </label>
          </div>
        )}
        {!canWrite && (
          <Button size="sm" variant="outline" className="ml-auto" disabled={loading} onClick={load}>
            <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('dev.refresh')}
          </Button>
        )}
      </div>

      <StatCardGrid>
        <StatCard label={t('dev.stat.total')} value={total} />
        <StatCard label={t('dev.stat.onboarded')} value={stats.onboarded} dot="var(--state-ok)" />
        <StatCard label={t('dev.stat.pending')} value={stats.pending} dot="var(--state-warn)" />
        <StatCard label={t('dev.stat.v3Pending')} value={stats.v3Pending} dot="var(--state-demo)" />
      </StatCardGrid>
      <Card className="mb-4 gap-2 px-4 py-3">
        <p className="text-muted-foreground text-xs font-medium">{t('dev.dist.title')}</p>
        <StateTracker
          total={rows.length}
          segments={[
            { label: t('state.ok'), count: rows.filter((d) => d.status === 'ok').length, color: 'emerald' },
            { label: t('state.warn'), count: rows.filter((d) => d.status === 'warn').length, color: 'amber' },
            { label: t('state.down'), count: rows.filter((d) => d.status === 'down').length, color: 'red' },
            { label: t('state.unknown'), count: rows.filter((d) => d.status !== 'ok' && d.status !== 'warn' && d.status !== 'down').length, color: 'zinc' },
          ]}
        />
      </Card>

      {notice && (
        <Alert variant="success" className="mb-3">
          <AlertTitle>{t('dev.notice.ok')}</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive" className="mb-3">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {confirmDeleteDevice && (
        <Alert variant="destructive" className="mb-3">
          <AlertTitle>{t('dev.delete.confirmTitle', { name: confirmDeleteDevice.name, id: confirmDeleteDevice.id })}</AlertTitle>
          <AlertDescription className="mt-2 flex flex-wrap items-center gap-3">
            <span>{t('dev.delete.confirmNote')}</span>
            <div className="flex gap-2">
              <Button size="sm" variant="destructive" disabled={deleteBusy} onClick={() => confirmDoDeleteDevice(confirmDeleteDevice)}>
                {deleteBusy ? t('dev.deleting') : t('dev.delete.confirm')}
              </Button>
              <Button size="sm" variant="ghost" disabled={deleteBusy} onClick={() => setConfirmDeleteDevice(null)}>
                {t('dev.cancel')}
              </Button>
            </div>
          </AlertDescription>
        </Alert>
      )}

      {canWrite && showGroups && (
        <Card className="mb-4 gap-3 px-5 py-4">
          <h4 className="flex items-center gap-1 text-sm font-semibold">{t('dev.groups.title')}<InfoTip>{t('dev.groups.tip')}</InfoTip></h4>
          <DataTable<DeviceGroupOut>
            columns={[
              { accessorKey: 'id', header: t('dev.col.id') },
              { accessorKey: 'name', header: t('dev.col.name') },
              { accessorKey: 'remark', header: t('dev.col.remark'), cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
              { accessorKey: 'member_main_count', header: t('dev.groups.col.mainMembers') },
              { accessorKey: 'member_count', header: t('dev.groups.col.multiMembers') },
              { accessorKey: 'created_at', header: t('dev.groups.col.createdAt'), cell: ({ getValue }) => fmtTime(getValue<number>()) },
              {
                id: 'actions',
                header: '',
                enableSorting: false,
                cell: ({ row }) =>
                  canWrite && (
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setGroupForm({ id: row.original.id, name: row.original.name, remark: row.original.remark ?? '' })}
                    >
                      {t('dev.groups.edit')}
                    </Button>
                  ),
              },
            ]}
            data={groups}
            emptyMessage={t('dev.groups.empty')}
            className="[&_[data-slot=table-container]]:border-0 [&_[data-slot=table-container]]:rounded-none"
          />
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{groupForm.id == null ? t('dev.groups.newName') : t('dev.groups.renameN', { id: groupForm.id })}</Label>
              <Input value={groupForm.name} onChange={(e) => setGroupForm({ ...groupForm, name: e.target.value })} className="w-48" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.col.remark')}</Label>
              <Input value={groupForm.remark} onChange={(e) => setGroupForm({ ...groupForm, remark: e.target.value })} className="w-56" />
            </div>
            <Button size="sm" disabled={!groupForm.name.trim()} onClick={submitGroup}>
              {groupForm.id == null ? t('dev.groups.create') : t('dev.save')}
            </Button>
            {groupForm.id != null && (
              <Button size="sm" variant="ghost" onClick={() => setGroupForm({ id: null, name: '', remark: '' })}>{t('dev.cancel')}</Button>
            )}
          </div>
          <p className="flex items-center gap-1"><InfoTip>{t('dev.groups.note')}</InfoTip></p>
        </Card>
      )}

      {csvResult && (
        <Card className="mb-4 gap-3 px-5 py-4">
          <h4 className="text-sm font-semibold">{t('dev.csv.reportTitle')}</h4>
          <p className="text-muted-foreground text-xs">{t('dev.csv.reportLine', { n: csvResult.imported, m: csvResult.failed })}</p>
          {csvResult.errors.length > 0 && (
            <DataTable<{ row: number; reason: string }>
              columns={[
                { accessorKey: 'row', header: t('dev.csv.colRow') },
                { accessorKey: 'reason', header: t('dev.csv.colReason') },
              ]}
              data={csvResult.errors}
              emptyMessage="—"
            />
          )}
        </Card>
      )}

      {editing && (
        <Card className="mb-4 max-w-4xl gap-4 px-5 py-4">
          <h4 className="text-sm font-semibold">{editing?.id ? t('dev.form.editTitle', { name: editing.name }) : t('dev.form.newTitle')}</h4>
          <div className="flex flex-wrap gap-3">
            <div className="flex flex-1 flex-col gap-1.5 min-w-52">
              <Label className="flex items-center gap-1">{t('dev.form.name')}<InfoTip>{t('dev.form.nameTip')}</InfoTip></Label>
              <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.mgmtIp')}</Label>
              <Input value={form.mgmt_ip} onChange={(e) => setForm({ ...form, mgmt_ip: e.target.value })} className="w-40" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.businessIp')}</Label>
              <Input value={form.business_ip} onChange={(e) => setForm({ ...form, business_ip: e.target.value })} className="w-36" />
            </div>
          </div>
          <div className="flex flex-wrap gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.vendor')}</Label>
              <Input value={form.vendor} onChange={(e) => setForm({ ...form, vendor: e.target.value })} className="w-28" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.model')}</Label>
              <Input value={form.model} onChange={(e) => setForm({ ...form, model: e.target.value })} className="w-28" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.firmware')}</Label>
              <Input value={form.firmware} onChange={(e) => setForm({ ...form, firmware: e.target.value })} className="w-28" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.deviceType')}</Label>
              <Input value={form.device_type} onChange={(e) => setForm({ ...form, device_type: e.target.value })} className="w-24" placeholder="switch/router/…" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.site')}</Label>
              <Input value={form.site} onChange={(e) => setForm({ ...form, site: e.target.value })} className="w-28" />
            </div>
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label className="flex items-center gap-1">{t('dev.form.snmpVersion')}<InfoTip>{form.snmp_version === 'v3' ? t('dev.form.v3Note') : t('dev.form.kindNote')}</InfoTip></Label>
              <Select
                value={form.snmp_version || 'unset'}
                onValueChange={(v) => setForm({ ...form, snmp_version: v === 'unset' ? '' : v, credential_id: null })}
              >
                <SelectTrigger className="w-24"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="unset">{t('dev.unset')}</SelectItem>
                  <SelectItem value="v2c">v2c</SelectItem>
                  <SelectItem value="v3">v3</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.credential')}</Label>
              <Select
                value={form.credential_id != null ? String(form.credential_id) : 'none'}
                onValueChange={(v) => setForm({ ...form, credential_id: v === 'none' ? null : Number(v) })}
              >
                <SelectTrigger className="w-60"><SelectValue /></SelectTrigger>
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
              <Input type="number" className="w-20" value={form.port} onChange={(e) => setForm({ ...form, port: Number(e.target.value) || 161 })} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.group')}</Label>
              <Select
                value={form.group_id != null ? String(form.group_id) : 'none'}
                onValueChange={(v) => setForm({ ...form, group_id: v === 'none' ? null : Number(v) })}
              >
                <SelectTrigger className="w-44"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('dev.unset')}</SelectItem>
                  {groups.map((g) => <SelectItem key={g.id} value={String(g.id)}>#{g.id} {g.name}</SelectItem>)}
                </SelectContent>
              </Select>
            </div>
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.collectTier')}</Label>
              <Select value={form.collect_tier || 'default'} onValueChange={(v) => setForm({ ...form, collect_tier: v === 'default' ? '' : v })}>
                <SelectTrigger className="w-28"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="default">{t('dev.form.tierDefault')}</SelectItem>
                  <SelectItem value="core">{t('dev.tier.core')}</SelectItem>
                  <SelectItem value="aggregation">{t('dev.tier.aggregation')}</SelectItem>
                  <SelectItem value="access">{t('dev.tier.access')}</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.dataMode')}</Label>
              <Select value={form.data_mode || 'default'} onValueChange={(v) => setForm({ ...form, data_mode: v === 'default' ? '' : v })}>
                <SelectTrigger className="w-28"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="default">{t('dev.form.modeDefault')}</SelectItem>
                  <SelectItem value="pull">pull</SelectItem>
                  <SelectItem value="push">push</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.interval')}</Label>
              <Input
                type="number"
                className="w-24"
                value={form.collect_interval_sec ?? ''}
                onChange={(e) => setForm({ ...form, collect_interval_sec: e.target.value ? Number(e.target.value) : null })}
              />
            </div>
          </div>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.host')}</Label>
              <Select
                value={form.host_id != null ? String(form.host_id) : 'none'}
                onValueChange={(v) => setForm({ ...form, host_id: v === 'none' ? null : Number(v) })}
              >
                <SelectTrigger className="w-52"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('dev.unset')}</SelectItem>
                  {hosts.map((h) => <SelectItem key={h.id} value={String(h.id)}>#{h.id} {h.name}</SelectItem>)}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('dev.form.collector')}</Label>
              <Select
                value={form.collector_instance_id != null ? String(form.collector_instance_id) : 'none'}
                onValueChange={(v) => setForm({ ...form, collector_instance_id: v === 'none' ? null : Number(v) })}
              >
                <SelectTrigger className="w-64"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">{t('dev.unset')}</SelectItem>
                  {collectorGroups.map((g) => (
                    <SelectGroup key={g.host ?? '__nohost'}>
                      <SelectLabel>{g.host ?? t('dev.collectorNoHost')}</SelectLabel>
                      {g.items.map((i) => (
                        <SelectItem key={i.id} value={String(i.id)}>{t('dev.collectorItem', { id: i.id, name: i.name, key: i.component_key, host: i.host_name })}</SelectItem>
                      ))}
                    </SelectGroup>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
          <p className="text-muted-foreground flex items-center gap-1 text-xs">
            {collectorInsts == null ? t('dev.form.instLoading') : t('dev.form.instCount', { n: collectorInsts.length })}
            <InfoTip>{t('dev.form.refNote')}</InfoTip>
          </p>
          <div className="flex items-center gap-3">
            <Button disabled={busy || !form.name.trim() || !form.mgmt_ip.trim()} onClick={submit}>
              {busy ? t('dev.form.submitting') : editing?.id ? t('dev.form.saveEdit') : t('dev.form.create')}
            </Button>
            <Button variant="ghost" onClick={() => setEditing(null)}>{t('dev.cancel')}</Button>
            <InfoTip>{editing?.id ? t('dev.form.editAuditNote') : t('dev.form.createNote')}</InfoTip>
          </div>
          {formError && <p className="text-destructive text-sm whitespace-pre-wrap">{formError}</p>}
        </Card>
      )}

      <SshSnmpDrawer device={sshDevice} open={sshDevice != null}
        onOpenChange={(v) => { if (!v) setSshDevice(null); }} onBound={() => void load()} />
      {wizardOpen && (
        <OnboardWizard
          devices={rows}
          creds={creds}
          groups={groups}
          seedDeviceId={wizardSeed}
          onClose={() => { setWizardOpen(false); setWizardSeed(null); }}
          onDone={(msg) => { setNotice(msg); load(); }}
        />
      )}

      {canWrite && selectedIds.length > 0 && (
        <Card className="mb-3 flex flex-wrap items-center gap-2 p-3">
          <span className="text-sm font-medium">{t('dev.batch.selected', { n: selectedIds.length })}</span>
          <Button size="sm" variant="outline" disabled={batchBusy} onClick={() => void runBatch('connect')}>{t('dev.batch.connect')}</Button>
          <Button size="sm" variant="outline" disabled={batchBusy} onClick={() => void runBatch('check_credential')}>{t('dev.batch.checkCred')}</Button>
          <Input value={batchOid} onChange={(e) => { setBatchOid(e.target.value); setBatchHint(null); }} placeholder={t('dev.batch.oidPlaceholder')} className="w-64" />
          <InfoTip>{t('dev.notice.oidRequired')}</InfoTip>
          <Button size="sm" variant="outline" disabled={batchBusy} onClick={() => void runBatch('oid_test')}>{t('dev.batch.oidTest')}</Button>
          {batchHint && <span className="text-xs text-[var(--state-down-text)]">{batchHint}</span>}
          <Select value={batchGroupId} onValueChange={setBatchGroupId}>
            <SelectTrigger className="w-40"><SelectValue placeholder={t('dev.batch.targetGroup')} /></SelectTrigger>
            <SelectContent>
              {groups.map((g) => (
                <SelectItem key={g.id} value={String(g.id)}>{g.name}</SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button size="sm" variant="outline" disabled={batchBusy} onClick={() => void runBatch('set_group')}>{t('dev.batch.setGroup')}</Button>
          <Select value={batchCredId} onValueChange={setBatchCredId}>
            <SelectTrigger className="w-44"><SelectValue placeholder={t('dev.batch.targetCred')} /></SelectTrigger>
            <SelectContent>
              {creds.filter((c) => c.kind === 'snmp_v2c' || c.kind === 'snmp_v3').map((c) => (
                <SelectItem key={c.id} value={String(c.id)}>{c.name}</SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Button size="sm" variant="outline" disabled={batchBusy} onClick={() => void runBatch('set_credential')}>{t('dev.batch.setCred')}</Button>
          <Button size="sm" variant="ghost" disabled={batchBusy} onClick={() => setSelectedIds([])}>{t('dev.batch.clear')}</Button>
        </Card>
      )}

      <DataTable<DeviceOut>
        columns={columns}
        data={rows}
        loading={loading}
        error={error}
        getRowId={(d) => String(d.id)}
        searchPlaceholder={t('dev.search.placeholder')}
        emptyMessage={rows.length === 0 ? t('dev.empty.none') : t('dev.empty.filtered')}
        expandedContent={(d) => (
          <div>
            {detailLoading && expandedId === d.id && <p className="text-muted-foreground text-sm">{t('dev.detail.loading')}</p>}
            {detailError && <p className="text-destructive text-sm">{detailError}</p>}
            {detail[d.id] && (() => {
              const det = detail[d.id];
              return (
                <div className="space-y-3">
                  <div className="grid gap-x-8 gap-y-1 text-sm md:grid-cols-2">
                    <KV k="sysObjectID" v={det.sys_object_id ?? t('dev.kv.sysObjectNone')} />
                    <KV k="sysDescr" v={det.sys_descr ?? '—'} />
                    <KV k={t('dev.kv.serial')} v={det.serial_number ?? '—'} />
                    <KV k={t('dev.kv.group')} v={det.group_ids?.length ? t('dev.kv.groupValue', { main: det.group_id ?? '—', all: det.group_ids.join(', ') }) : '—'} />
                    <KV k="Trap" v={det.trap_enabled ? t('dev.kv.trapOn', { v: det.trap_target ?? '—' }) : t('dev.kv.trapOff')} />
                    <KV k={t('dev.kv.mibIfindex')} v={`${det.mib_match_status ?? '—'} / ${det.ifindex_persistent ?? '—'}`} />
                    <KV k={t('dev.kv.missingSteps')} v={det.onboarding_missing_steps?.length ? det.onboarding_missing_steps.join(t('dev.joinSep')) : t('dev.kv.missingNone')} />
                    {det.snmp_version === 'v3' && (
                      <KV
                        k={t('dev.kv.v3Status')}
                        v={
                          <>
                            <Badge
                              variant="outline"
                              className={det.v3_verify_status === 'verified'
                                ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                                : 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'}
                            >
                              {det.v3_verify_status ?? 'pending'}
                            </Badge>
                            {det.v3_pending_note && <span className="text-muted-foreground mt-1 block text-xs">{det.v3_pending_note}</span>}
                          </>
                        }
                      />
                    )}
                    <KV k={t('dev.kv.registeredAt')} v={`${fmtTime(det.created_at)} / ${t('dev.kv.updatedAt', { t: fmtTime(det.updated_at) })}`} />
                  </div>
                  <DevicePorts deviceId={d.id} hasCredential={!!det.credential_id} />
                  <div>
                    <h5 className="mb-1.5 text-xs font-semibold">{t('dev.oid.title')}</h5>
                    {(det.oid_selections?.length ?? 0) === 0 ? (
                      <p className="text-muted-foreground text-xs">{t('dev.oid.empty')}</p>
                    ) : (
                      <DataTable
                        columns={[
                          { accessorKey: 'module', header: t('dev.oid.col.module'), cell: ({ getValue }) => <code>{getValue<string>()}</code> },
                          { accessorKey: 'oid', header: 'OID', cell: ({ getValue }) => <span className="text-muted-foreground break-all">{getValue<string>()}</span> },
                          { accessorKey: 'oid_name', header: t('dev.oid.col.name'), cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
                          { accessorKey: 'enabled', header: t('dev.oid.col.enabled'), cell: ({ getValue }) => (getValue<number>() ? t('dev.yes') : t('dev.no')) },
                          { accessorKey: 'source', header: t('dev.oid.col.source'), cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
                          { accessorKey: 'source_ref', header: t('dev.oid.col.ref'), cell: ({ getValue }) => (getValue<string>() || '') as string || '—' },
                          {
                            accessorKey: 'verify_status',
                            header: t('dev.oid.col.verify'),
                            cell: ({ getValue }) => {
                              const v = getValue<string>();
                              const cls = v === 'verified'
                                ? 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]'
                                : v === 'pending'
                                  ? 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]'
                                  : 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]';
                              return (
                                <Badge variant="outline" className={cls}>{v || t('dev.unknown')}</Badge>
                              );
                            },
                          },
                        ]}
                        data={det.oid_selections}
                        emptyMessage="—"
                      />
                    )}
                  </div>
                </div>
              );
            })()}
          </div>
        )}
        isExpanded={(d) => expandedId === d.id}
      />

      <div className="text-muted-foreground mt-4 space-y-1 text-xs">
        <p>
          {collectorInsts != null && editing?.id != null && form.collector_instance_id != null && !instOf(form.collector_instance_id) && (
            <>{' '}{t('dev.footer.instNotListed', { id: form.collector_instance_id })}</>
          )}
        </p>
        {!canWrite && <p>{t('dev.footer.readonly')}</p>}
      </div>
    </div>
  );
}

function KV({ k, v }: { k: string; v: React.ReactNode }) {
  return (
    <div className="flex gap-2">
      <span className="text-muted-foreground w-44 flex-none">{k}</span>
      <span className="min-w-0 break-all">{v == null || v === '' ? '—' : v}</span>
    </div>
  );
}

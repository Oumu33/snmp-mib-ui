// 凭据档案页：命名档案制，设备只存档案引用，禁逐台散存。
// 红线：SNMP 凭据全平台只读（写社区/写权限禁建档，后端权威）；明文只经建档请求一次性内存，
// 出参即掩码永不回显；巡检（H14）：SNMP=单 GET sysUpTime.0、SSH=引用主机密钥认证尝试，
// 未绑档案可对指定目标检活，另有定时自动巡检；四类分类如实呈现（v2c 静默丢弃注记随行）；
// api_token 无目标端点语义不支持巡检，页面如实标注不做假入口；
// 状态化轮换（6.1.2 第 4 条）：行内「轮换」入口——新值草稿→实测（复用巡检）→切换
// 生效→确认删旧，切换后 24h 窗口内可回退；未实测/实测未过后端硬门拒切换。
// api_token 无法实测，状态化轮换不支持（后端如实拒，走改档）。
import { InfoTip } from '../components/InfoTip';
import { useI18n } from '../i18n';
import { useCallback, useEffect, useState } from 'react';
import { ShieldCheck, PencilLine, RefreshCw, KeyRound, Layers, CalendarClock, Repeat } from 'lucide-react';
import type { ColumnDef } from '@tanstack/react-table';
import {
  CredentialOut, CredentialWriteIn, CredentialCheckResultEntry, CredentialRotationOut,
  listCredentials, createCredential, updateCredential, checkCredential, fmtTime, ApiRequestError,
  listCredentialRotations, startCredentialRotation, testCredentialRotation,
  switchCredentialRotation, rollbackCredentialRotation, completeCredentialRotation, cancelCredentialRotation,
} from '../api/client';
import { canInspectCredential } from '../lib/detailPages';
import { DataTable } from '../components/DataTable';
import { Button } from '@/components/ui/button';
import { Badge } from '@/components/ui/badge';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { StatCard, StatCardGrid } from '../components/StatBlock';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';

// 词条键映射（渲染时经 t() 取词，切语言随路由重挂载生效）
const KIND_KEYS: Record<string, string> = {
  snmp_v2c: 'cred.kind.snmpV2c',
  snmp_v3: 'cred.kind.snmpV3',
  device_config_ssh: 'cred.kind.sshKey',
  ssh_password: 'cred.kind.sshPassword',
  api_token: 'cred.kind.apiToken',
};

const SEC_LEVELS = ['noAuthNoPriv', 'authNoPriv', 'authPriv'];
const AUTH_PROTOS = ['MD5', 'SHA', 'SHA-224', 'SHA-256', 'SHA-384', 'SHA-512'];
const PRIV_PROTOS = ['DES', 'AES-128', 'AES-192', 'AES-256'];

const ROTATION_STATUS_KEYS: Record<string, string> = {
  pending_test: 'cred.rot.st.pendingTest',
  test_failed: 'cred.rot.st.testFailed',
  tested: 'cred.rot.st.tested',
  switched: 'cred.rot.st.switched',
  completed: 'cred.rot.st.completed',
  rolled_back: 'cred.rot.st.rolledBack',
  cancelled: 'cred.rot.st.cancelled',
};

const ROTATION_TERMINAL = ['completed', 'rolled_back', 'cancelled'];

const CLASS_VARIANT: Record<string, string> = {
  ok: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
  auth_failed: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
  timeout_unreachable: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
  view_no_data: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
};

function ClassBadge({ cls }: { cls: string }) {
  return (
    <Badge variant="outline" className={CLASS_VARIANT[cls] ?? 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]'}>
      {cls}
    </Badge>
  );
}

type FormState = {
  id: number | null; name: string; kind: CredentialWriteIn['kind']; secret: string; ssh_user: string;
  v3_username: string; v3_security_level: string; v3_auth_protocol: string; v3_auth_passphrase: string;
  v3_priv_protocol: string; v3_priv_passphrase: string; v3_context: string;
};

const EMPTY_FORM: FormState = {
  id: null, name: '', kind: 'snmp_v2c', secret: '', ssh_user: 'root',
  v3_username: '', v3_security_level: 'authPriv', v3_auth_protocol: 'SHA', v3_auth_passphrase: '',
  v3_priv_protocol: 'AES-128', v3_priv_passphrase: '', v3_context: '',
};

export default function CredentialsPage({ role }: { role: string | null }) {
  const { t } = useI18n();
  const readOnly = role === 'viewer';
  type MsgKey = Parameters<typeof t>[0];
  // 类型/轮换状态标签（渲染时取词）
  const kindLabel = (k: string) => {
    const key = KIND_KEYS[k] as MsgKey | undefined;
    return key ? t(key) : k;
  };
  const rotStatusLabel = (s: string) => {
    const key = ROTATION_STATUS_KEYS[s] as MsgKey | undefined;
    return key ? t(key) : s;
  };
  const [rows, setRows] = useState<CredentialOut[]>([]);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);
  const [form, setForm] = useState<FormState>(EMPTY_FORM);
  const [busy, setBusy] = useState(false);
  const [checkResult, setCheckResult] = useState<Record<number, { worst: string; results: CredentialCheckResultEntry[] }>>({});
  const [checkBusy, setCheckBusy] = useState<number | null>(null);
  // 指定目标巡检（H14）：未绑档案/建档时对指定目标检活
  const [adhoc, setAdhoc] = useState<{ credId: number | null; host: string; port: string; sshUser: string }>({ credId: null, host: '', port: '', sshUser: '' });
  const [adhocBusy, setAdhocBusy] = useState(false);
  // 状态化轮换（6.1.2 第 4 条）：选中档案的轮换单面板
  const [rotCred, setRotCred] = useState<CredentialOut | null>(null);
  const [rotations, setRotations] = useState<CredentialRotationOut[]>([]);
  const [rotBusy, setRotBusy] = useState(false);
  const [rotSecret, setRotSecret] = useState('');
  const [rotAuthPw, setRotAuthPw] = useState('');
  const [rotPrivPw, setRotPrivPw] = useState('');

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const r = await listCredentials();
      setRows(r.data);
      setError(null);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const submit = async () => {
    if (!form.name.trim()) return;
    setBusy(true);
    setError(null);
    setNotice(null);
    const payload: CredentialWriteIn = {
      name: form.name.trim(), kind: form.kind,
      secret: form.secret || undefined,
      ssh_user: form.kind === 'ssh_password' ? form.ssh_user.trim() || undefined : undefined,
      v3_username: form.v3_username || undefined,
      v3_security_level: form.kind === 'snmp_v3' ? form.v3_security_level : undefined,
      v3_auth_protocol: form.kind === 'snmp_v3' ? form.v3_auth_protocol : undefined,
      v3_auth_passphrase: form.v3_auth_passphrase || undefined,
      v3_priv_protocol: form.kind === 'snmp_v3' ? form.v3_priv_protocol : undefined,
      v3_priv_passphrase: form.v3_priv_passphrase || undefined,
      v3_context: form.v3_context || undefined,
    };
    try {
      if (form.id == null) {
        const r = await createCredential(payload);
        setNotice(t('cred.notice.created', { id: r.data.id, name: r.data.name }));
      } else {
        const r = await updateCredential(form.id, payload);
        setNotice(t('cred.notice.updated', { id: r.data.id, name: r.data.name }));
      }
      setForm(EMPTY_FORM);
      await load();
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const doCheck = async (c: CredentialOut) => {
    setCheckBusy(c.id);
    setError(null);
    setNotice(null);
    try {
      const r = await checkCredential(c.id);
      setCheckResult((m) => ({ ...m, [c.id]: r.data }));
    } catch (e) {
      setError(t('cred.checkFailed', { msg: e instanceof ApiRequestError ? e.message : String(e) }));
    } finally {
      setCheckBusy(null);
    }
  };

  const doAdhocCheck = async () => {
    const cred = rows.find((r) => r.id === adhoc.credId);
    if (!cred || !adhoc.host.trim()) return;
    setAdhocBusy(true);
    setError(null);
    setNotice(null);
    try {
      const port = adhoc.port.trim() ? Number(adhoc.port.trim()) : undefined;
      const r = await checkCredential(cred.id, {
        target: { host: adhoc.host.trim(), port, ssh_user: cred.kind === 'device_config_ssh' || cred.kind === 'ssh_password' ? adhoc.sshUser.trim() || undefined : undefined },
      });
      setCheckResult((m) => ({ ...m, [cred.id]: r.data }));
      setNotice(t('cred.adhocDone', { name: cred.name, host: adhoc.host.trim() }));
    } catch (e) {
      setError(t('cred.adhocFailed', { msg: e instanceof ApiRequestError ? e.message : String(e) }));
    } finally {
      setAdhocBusy(false);
    }
  };

  const reloadRotations = useCallback(async (credId: number) => {
    const r = await listCredentialRotations(credId);
    setRotations(r.data);
  }, []);

  const openRotations = async (c: CredentialOut) => {
    setError(null);
    setNotice(null);
    setRotCred(c);
    setRotSecret('');
    setRotAuthPw('');
    setRotPrivPw('');
    try {
      await reloadRotations(c.id);
    } catch (e) {
      setError(t('cred.rotLoadFailed', { msg: e instanceof ApiRequestError ? e.message : String(e) }));
    }
  };

  const rotAct = async (fn: () => Promise<unknown>, okMsg: string) => {
    if (!rotCred) return;
    setRotBusy(true);
    setError(null);
    setNotice(null);
    try {
      await fn();
      setNotice(okMsg);
      await reloadRotations(rotCred.id);
      await load();
    } catch (e) {
      setError(t('cred.rotOpFailed', { msg: e instanceof ApiRequestError ? e.message : String(e) }));
    } finally {
      setRotBusy(false);
    }
  };

  const startRotation = async () => {
    if (!rotCred) return;
    const payload: CredentialWriteIn = rotCred.kind === 'snmp_v3'
      ? { name: rotCred.name, kind: 'snmp_v3', v3_auth_passphrase: rotAuthPw, v3_priv_passphrase: rotPrivPw }
      : { name: rotCred.name, kind: rotCred.kind as CredentialWriteIn['kind'], secret: rotSecret };
    await rotAct(
      () => startCredentialRotation(rotCred.id, payload),
      t('cred.rotStarted', { name: rotCred.name }),
    );
    setRotSecret('');
    setRotAuthPw('');
    setRotPrivPw('');
  };

  const openEdit = (c: CredentialOut) => {
    setError(null);
    setNotice(null);
    setForm({
      id: c.id, name: c.name, kind: c.kind as FormState['kind'], secret: '', ssh_user: 'root',
      v3_username: c.v3_username ?? '', v3_security_level: c.v3_security_level ?? 'authPriv',
      v3_auth_protocol: c.v3_auth_protocol ?? 'SHA', v3_auth_passphrase: '',
      v3_priv_protocol: c.v3_priv_protocol ?? 'AES-128', v3_priv_passphrase: '', v3_context: c.v3_context ?? '',
    });
  };

  const columns: ColumnDef<CredentialOut, any>[] = [
    { accessorKey: 'id', header: 'ID' },
    { accessorKey: 'name', header: t('host.col.name'), cell: ({ getValue }) => <span className="font-medium">{getValue<string>()}</span> },
    { accessorKey: 'kind', header: t('cred.col.kind'), cell: ({ getValue }) => kindLabel(getValue<string>()) },
    { accessorKey: 'secret_masked', header: t('cred.col.secretMasked'), enableSorting: false, cell: ({ getValue }) => <code>{getValue<string>()}</code> },
    {
      accessorKey: 'read_only',
      header: t('cred.col.readOnly'),
      cell: ({ row }) =>
        row.original.read_only ? (
          <Badge variant="outline" className="border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]" title={row.original.read_only_note}>{t('cred.col.readOnly')}</Badge>
        ) : (
          <Badge variant="outline" title={row.original.read_only_note}>{t('cred.badge.channelMaterial')}</Badge>
        ),
    },
    {
      id: 'v3_params',
      header: t('cred.col.v3Params'),
      enableSorting: false,
      cell: ({ row }) =>
        row.original.kind === 'snmp_v3'
          ? `${row.original.v3_security_level ?? '—'} / ${row.original.v3_auth_protocol ?? '—'} / ${row.original.v3_priv_protocol ?? '—'} · ${row.original.v3_username ?? '—'}`
          : '—',
    },
    {
      id: 'last_check',
      header: t('cred.col.lastCheck'),
      enableSorting: false,
      cell: ({ row }) => {
        const c = row.original;
        const cr = checkResult[c.id];
        return (
          <div className="max-w-md whitespace-normal">
            {c.last_check_at == null ? t('cred.neverChecked') : `${fmtTime(c.last_check_at)} · ${c.last_check_result ?? '—'}`}
            {cr && (
              <div className="text-muted-foreground mt-1 space-y-1 text-xs">
                <div>
                  {t('cred.worstClass')}<ClassBadge cls={cr.worst} />
                </div>
                {cr.results.map((r) => (
                  <div key={`${r.target_type}-${r.device_id ?? r.host_id ?? r.mgmt_ip}`}>
                    {r.target_type === 'host' ? t('cred.targetHost', { id: r.host_id ?? 0 }) : r.target_type === 'adhoc' ? t('cred.targetAdhoc') : t('cred.targetDevice', { id: r.device_id ?? 0 })} {r.name}：<ClassBadge cls={r.classification} />
                    {' '}{r.sys_uptime_ticks != null ? `uptime=${r.sys_uptime_ticks} ticks，` : ''}{r.duration_ms}ms
                    {r.note && <div>{r.note}</div>}
                  </div>
                ))}
              </div>
            )}
          </div>
        );
      },
    },
    {
      id: 'actions',
      header: t('host.col.actions'),
      enableSorting: false,
      cell: ({ row }) => {
        const c = row.original;
        const insp = canInspectCredential(c.kind, role);
        return (
          <span className="flex gap-1.5">
            <Button
              variant="outline"
              size="sm"
              disabled={!insp.allowed || checkBusy === c.id}
              title={insp.reason ?? (c.kind === 'device_config_ssh' || c.kind === 'ssh_password' ? t('cred.checkSshTitle') : t('cred.checkSnmpTitle'))}
              onClick={() => doCheck(c)}
            >
              <ShieldCheck /> {checkBusy === c.id ? t('cred.checking') : t('cred.checkBtn')}
            </Button>
            {!readOnly && (
              <Button variant="ghost" size="sm" onClick={() => openEdit(c)}>
                <PencilLine /> {t('host.edit')}
              </Button>
            )}
            {!readOnly && (
              <Button
                variant="ghost"
                size="sm"
                title={c.kind === 'api_token' ? t('cred.rotateApiTokenTitle') : t('cred.rotateTitle')}
                onClick={() => void openRotations(c)}
              >
                <Repeat /> {t('cred.rotate')}
              </Button>
            )}
          </span>
        );
      },
    },
  ];

  return (
    <div className="ledger-page flex-1 overflow-auto p-1">
      {/* 第三轮 类型B 台账骨架：统计卡（数字取页面已加载列表计数，纯展示） */}
      <StatCardGrid>
        <StatCard icon={KeyRound} label={t('cred.stat.profiles')} value={rows.length} sub={t('cred.stat.profilesSub')} />
        <StatCard icon={Layers} label={t('cred.stat.kinds')} value={new Set(rows.map((c) => c.kind)).size} sub={t('cred.stat.kindsSub')} />
        <StatCard icon={ShieldCheck} label={t('cred.stat.readOnly')} value={rows.filter((c) => c.read_only).length} sub={t('cred.stat.readOnlySub')} />
        <StatCard icon={CalendarClock} label={t('cred.stat.expiry')} value={rows.filter((c) => c.valid_until != null).length} sub={t('cred.stat.expirySub')} />
      </StatCardGrid>
      {readOnly && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{t('cred.readOnlyNote')}</AlertDescription>
        </Alert>
      )}
      {error && (
        <Alert variant="destructive" className="mb-4">
          <AlertDescription>{error}</AlertDescription>
        </Alert>
      )}
      {notice && (
        <Alert variant="success" className="mb-4">
          <AlertTitle>{t('host.opOk')}</AlertTitle>
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}

      <DataTable<CredentialOut>
        columns={columns}
        data={rows}
        loading={loading}
        error={null}
        getRowId={(c) => String(c.id)}
        searchPlaceholder={t('cred.searchPh')}
        actions={
          <Button variant="outline" size="sm" disabled={loading} onClick={() => void load()}>
            <RefreshCw className={loading ? 'animate-spin' : ''} /> {t('host.refresh')}
          </Button>
        }
        emptyMessage={t('cred.empty')}
      />

      {!readOnly && (
        <Card className="mt-5 max-w-4xl gap-4 px-5 py-4">
          <h4 className="flex items-center gap-1 text-sm font-semibold">{t('cred.adhoc.title')}<InfoTip>{t('cred.adhoc.tip')}</InfoTip></h4>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('cred.adhoc.credLabel')}</Label>
              <Select
                value={adhoc.credId == null ? '' : String(adhoc.credId)}
                onValueChange={(v) => setAdhoc({ ...adhoc, credId: Number(v) })}
              >
                <SelectTrigger className="w-60"><SelectValue placeholder={t('cred.adhoc.credPh')} /></SelectTrigger>
                <SelectContent>
                  {rows.filter((c) => canInspectCredential(c.kind, role).allowed).map((c) => (
                    <SelectItem key={c.id} value={String(c.id)}>#{c.id} {c.name}（{kindLabel(c.kind)}）</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('cred.adhoc.hostLabel')}</Label>
              <Input value={adhoc.host} onChange={(e) => setAdhoc({ ...adhoc, host: e.target.value })} className="w-48" placeholder={t('cred.adhoc.hostPh')} />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('cred.adhoc.portLabel')}</Label>
              <Input value={adhoc.port} onChange={(e) => setAdhoc({ ...adhoc, port: e.target.value })} className="w-24" placeholder={['device_config_ssh', 'ssh_password'].includes(rows.find((r) => r.id === adhoc.credId)?.kind ?? '') ? t('cred.adhoc.portSshPh') : t('cred.adhoc.portSnmpPh')} />
            </div>
            {['device_config_ssh', 'ssh_password'].includes(rows.find((r) => r.id === adhoc.credId)?.kind ?? '') && (
              <div className="flex flex-col gap-1.5">
                <Label>{t('cred.adhoc.sshUserLabel')}</Label>
                <Input value={adhoc.sshUser} onChange={(e) => setAdhoc({ ...adhoc, sshUser: e.target.value })} className="w-36" placeholder={t('cred.adhoc.sshUserPh')} />
              </div>
            )}
            <Button
              variant="outline"
              size="sm"
              disabled={adhocBusy || adhoc.credId == null || !adhoc.host.trim()}
              onClick={() => void doAdhocCheck()}
            >
              <ShieldCheck /> {adhocBusy ? t('cred.checking') : t('cred.adhoc.checkBtn')}
            </Button>
          </div>
        </Card>
      )}

      {!readOnly && rotCred && (
        <Card className="mt-5 max-w-4xl gap-4 px-5 py-4">
          <h4 className="text-sm font-semibold">
            {t('cred.rotPanelTitle', { name: rotCred.name, id: rotCred.id })}
            <Button variant="ghost" size="sm" className="ml-2" onClick={() => setRotCred(null)}>{t('cred.collapse')}</Button>
          </h4>
          {(() => {
            const open = rotations.find((r) => !ROTATION_TERMINAL.includes(r.status));
            const history = rotations.filter((r) => ROTATION_TERMINAL.includes(r.status));
            return (
              <>
                {open ? (
                  <div className="space-y-2">
                    <div className="text-sm">
                      {t('cred.rotLine', { id: open.id })}<Badge variant="outline">{rotStatusLabel(open.status)}</Badge>
                      {' '}{t('cred.rotNewVal')} <code>{open.new_secret_masked}</code>
                      {open.test_result && <> · {t('cred.rotLastTest')}<ClassBadge cls={open.test_result} />{open.tested_at != null && t('cred.rotTestedAt', { t: fmtTime(open.tested_at) })}</>}
                      {open.status === 'switched' && open.rollback_deadline != null && <>{t('cred.rotRollbackDeadline')}{fmtTime(open.rollback_deadline)}</>}
                    </div>
                    {open.test_detail && (
                      <div className="text-muted-foreground space-y-1 text-xs">
                        {open.test_detail.results.map((r) => (
                          <div key={`${r.target_type}-${r.device_id ?? r.host_id ?? r.mgmt_ip}`}>
                            {r.target_type === 'host' ? t('cred.targetHost', { id: r.host_id ?? 0 }) : r.target_type === 'adhoc' ? t('cred.targetAdhoc') : t('cred.targetDevice', { id: r.device_id ?? 0 })} {r.name}：<ClassBadge cls={r.classification} /> {r.duration_ms}ms
                            {r.note && <div>{r.note}</div>}
                          </div>
                        ))}
                      </div>
                    )}
                    <div className="flex flex-wrap gap-2">
                      {(open.status === 'pending_test' || open.status === 'test_failed' || open.status === 'tested') && (
                        <Button variant="outline" size="sm" disabled={rotBusy}
                          onClick={() => void rotAct(() => testCredentialRotation(open.id), t('cred.rotTested', { id: open.id }))}>
                          <ShieldCheck /> {rotBusy ? t('cred.rotRunning') : t('cred.rotRunBtn')}
                        </Button>
                      )}
                      {open.status === 'tested' && (
                        <Button size="sm" disabled={rotBusy}
                          onClick={() => void rotAct(() => switchCredentialRotation(open.id), t('cred.rotSwitched', { id: open.id }))}>
                          {t('cred.rotSwitchBtn')}
                        </Button>
                      )}
                      {open.status === 'switched' && (
                        <>
                          <Button variant="outline" size="sm" disabled={rotBusy}
                            onClick={() => void rotAct(() => rollbackCredentialRotation(open.id), t('cred.rotRolledBack', { id: open.id }))}>
                            {t('cred.rotRollbackBtn')}
                          </Button>
                          <Button size="sm" disabled={rotBusy}
                            onClick={() => void rotAct(() => completeCredentialRotation(open.id), t('cred.rotCompleted', { id: open.id }))}>
                            {t('cred.rotCompleteBtn')}
                          </Button>
                        </>
                      )}
                      {(open.status === 'pending_test' || open.status === 'test_failed' || open.status === 'tested') && (
                        <Button variant="ghost" size="sm" disabled={rotBusy}
                          onClick={() => void rotAct(() => cancelCredentialRotation(open.id), t('cred.rotCancelled', { id: open.id }))}>
                          {t('cred.rotCancelBtn')}
                        </Button>
                      )}
                    </div>
                  </div>
                ) : rotCred.kind === 'api_token' ? (
                  <p className="text-sm">{t('cred.rotUnsupported')}</p>
                ) : (
                  <div className="flex flex-wrap items-end gap-3">
                    {rotCred.kind === 'snmp_v3' ? (
                      <>
                        <div className="flex flex-col gap-1.5">
                          <Label>{t('cred.rot.newAuth')}</Label>
                          <Input type="password" value={rotAuthPw} onChange={(e) => setRotAuthPw(e.target.value)} className="w-52" />
                        </div>
                        <div className="flex flex-col gap-1.5">
                          <Label>{t('cred.rot.newPriv')}</Label>
                          <Input type="password" value={rotPrivPw} onChange={(e) => setRotPrivPw(e.target.value)} className="w-52" />
                        </div>
                      </>
                    ) : rotCred.kind === 'device_config_ssh' ? (
                      <div className="flex w-full max-w-[480px] flex-col gap-1.5">
                        <Label>{t('cred.rot.newKey')}</Label>
                        <Textarea rows={4} value={rotSecret} onChange={(e) => setRotSecret(e.target.value)} className="w-full font-mono" />
                      </div>
                    ) : (
                      <div className="flex flex-col gap-1.5">
                        <Label>{t('cred.rot.newCommunity')}</Label>
                        <Input type="password" value={rotSecret} onChange={(e) => setRotSecret(e.target.value)} className="w-60 font-mono" />
                      </div>
                    )}
                    <Button
                      size="sm"
                      disabled={rotBusy || (rotCred.kind === 'snmp_v3' ? !rotAuthPw || !rotPrivPw : !rotSecret)}
                      onClick={() => void startRotation()}
                    >
                      <Repeat /> {rotBusy ? t('host.submitting') : t('cred.rot.startBtn')}
                    </Button>
                  </div>
                )}
                {history.length > 0 && (
                  <div className="text-muted-foreground space-y-1 text-xs">
                    {history.map((r) => (
                      <div key={r.id}>
                        {t('cred.rotLine', { id: r.id })}{rotStatusLabel(r.status)} · {t('cred.rotNewVal')} <code>{r.new_secret_masked}</code>
                        {r.completed_at != null && t('cred.rotDoneAt', { t: fmtTime(r.completed_at) })}
                      </div>
                    ))}
                  </div>
                )}
              </>
            );
          })()}
        </Card>
      )}

      {!readOnly && (
        <Card className="mt-5 max-w-4xl gap-4 px-5 py-4">
          <h4 className="text-sm font-semibold">
            {form.id == null ? t('host.createSubmit') : t('cred.formEdit', { name: form.name })}
          </h4>
          <div className="flex flex-wrap items-end gap-3">
            <div className="flex flex-col gap-1.5">
              <Label>{t('cred.f.name')}</Label>
              <Input value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} className="w-48" />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label>{t('cred.f.kind')}</Label>
              <Select
                value={form.kind}
                onValueChange={(v) => setForm({ ...form, kind: v as FormState['kind'] })}
                disabled={form.id != null}
              >
                <SelectTrigger className="w-60"><SelectValue /></SelectTrigger>
                <SelectContent>
                  <SelectItem value="snmp_v2c">{t('cred.kind.snmpV2c')}</SelectItem>
                  <SelectItem value="snmp_v3">{t('cred.kind.snmpV3')}</SelectItem>
                  <SelectItem value="device_config_ssh">{t('cred.kind.sshKey')}</SelectItem>
                  <SelectItem value="ssh_password">{t('cred.f.kindSshPassword')}</SelectItem>
                </SelectContent>
              </Select>
            </div>
          </div>
          {form.kind === 'snmp_v2c' && (
            <div className="flex flex-wrap items-center gap-3">
              <div className="flex flex-col gap-1.5">
                <Label>{t('cred.f.community')}</Label>
                <Input
                  type="password"
                  value={form.secret}
                  onChange={(e) => setForm({ ...form, secret: e.target.value })}
                  className="w-60 font-mono"
                  placeholder={form.id != null ? t('cred.ph.keep') : t('cred.ph.communityEx')}
                />
              </div>
            </div>
          )}
          {form.kind === 'snmp_v3' && (
            <>
              <div className="flex flex-wrap items-end gap-3">
                <div className="flex flex-col gap-1.5">
                  <Label>{t('cred.f.username')}</Label>
                  <Input value={form.v3_username} onChange={(e) => setForm({ ...form, v3_username: e.target.value })} className="w-36" />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label>{t('cred.f.securityLevel')}</Label>
                  <Select value={form.v3_security_level} onValueChange={(v) => setForm({ ...form, v3_security_level: v })}>
                    <SelectTrigger className="w-40"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {SEC_LEVELS.map((s) => <SelectItem key={s} value={s}>{s}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label>{t('cred.f.authProto')}</Label>
                  <Select value={form.v3_auth_protocol} onValueChange={(v) => setForm({ ...form, v3_auth_protocol: v })}>
                    <SelectTrigger className="w-32"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {AUTH_PROTOS.map((s) => <SelectItem key={s} value={s}>{s}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label>{t('cred.f.privProto')}</Label>
                  <Select value={form.v3_priv_protocol} onValueChange={(v) => setForm({ ...form, v3_priv_protocol: v })}>
                    <SelectTrigger className="w-32"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {PRIV_PROTOS.map((s) => <SelectItem key={s} value={s}>{s}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label>{t('cred.f.context')}</Label>
                  <Input value={form.v3_context} onChange={(e) => setForm({ ...form, v3_context: e.target.value })} className="w-28" />
                </div>
              </div>
              <div className="flex flex-wrap items-end gap-3">
                <div className="flex flex-col gap-1.5">
                  <Label>{t('cred.f.authPw')}</Label>
                  <Input type="password" value={form.v3_auth_passphrase} onChange={(e) => setForm({ ...form, v3_auth_passphrase: e.target.value })} className="w-52" placeholder={form.id != null ? t('cred.ph.keep') : ''} />
                </div>
                <div className="flex flex-col gap-1.5">
                  <Label>{t('cred.f.privPw')}</Label>
                  <Input type="password" value={form.v3_priv_passphrase} onChange={(e) => setForm({ ...form, v3_priv_passphrase: e.target.value })} className="w-52" placeholder={form.id != null ? t('cred.ph.keep') : ''} />
                </div>
              </div>
              <p className="text-xs text-[var(--state-warn-text)]">{t('cred.v3Warn')}</p>
            </>
          )}
          {form.kind === 'device_config_ssh' && (
            <div className="flex flex-wrap items-start gap-3">
              <div className="flex w-full max-w-[480px] flex-col gap-1.5">
                <Label>{t('cred.f.keyPem')}</Label>
                <Textarea
                  rows={4}
                  value={form.secret}
                  onChange={(e) => setForm({ ...form, secret: e.target.value })}
                  className="w-full font-mono"
                  placeholder={form.id != null ? t('cred.ph.keyKeep') : '-----BEGIN OPENSSH PRIVATE KEY-----'}
                />
              </div>
              <p className="text-muted-foreground max-w-xs text-xs">{t('cred.sshNote')}</p>
            </div>
          )}
          {form.kind === 'ssh_password' && (
            <div className="flex flex-wrap items-start gap-3">
              <div className="flex w-40 flex-col gap-1.5">
                <Label>{t('cred.f.loginUser')}</Label>
                <Input value={form.ssh_user} onChange={(e) => setForm({ ...form, ssh_user: e.target.value })} placeholder="root" />
              </div>
              <div className="flex w-64 flex-col gap-1.5">
                <Label>{t('cred.f.loginPwd')}</Label>
                <Input
                  type="password"
                  autoComplete="new-password"
                  value={form.secret}
                  onChange={(e) => setForm({ ...form, secret: e.target.value })}
                  placeholder={form.id != null ? t('cred.ph.keep') : t('cred.ph.pwdNew')}
                />
              </div>
              <p className="max-w-xs text-xs text-[var(--state-warn-text)]">{t('cred.pwdNote')}</p>
            </div>
          )}
          <div className="flex items-center gap-3">
            <Button disabled={busy || !form.name.trim()} onClick={submit}>
              {busy ? t('host.submitting') : form.id == null ? t('host.createSubmit') : t('host.saveEdit')}
            </Button>
            {form.id != null && (
              <Button variant="ghost" onClick={() => setForm(EMPTY_FORM)}>{t('host.cancel')}</Button>
            )}
          </div>
        </Card>
      )}
    </div>
  );
}

import { useCallback, useEffect, useState } from 'react';
import { KeyRound, Radar, Play, Eye } from 'lucide-react';
import {
  listCredentials, listSSHBrands, sshSNMPDetect, sshSNMPPlan, sshSNMPExecute,
  putDeviceSSHBinding,
  type CredentialOut, type DeviceOut, type SSHBrandOut, type SSHDetectOut,
  type SSHExecuteOut, type SSHParamsIn, type SSHPlanOut,
} from '../api/client';
import { useI18n } from '@/i18n';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Badge } from '@/components/ui/badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Sheet, SheetContent, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import {
  Select, SelectContent, SelectItem, SelectTrigger, SelectValue,
} from '@/components/ui/select';

// SshSnmpDrawer —— SSH 一键启用设备 SNMP（2026-12-10 原项目功能补齐）。
// 流程：选/绑 SSH 凭据 → 检测品牌与 SNMP 状态 → 填参数 → 预览命令全文 →
// 一键启用（高危确认码由 client 自动带头）→ 逐条回显 + GET 验证结果。
// 无真机验证品牌如实标「待生产校准」；失败原始回显不涂绿。
export function SshSnmpDrawer({ device, open, onOpenChange, onBound }: {
  device: DeviceOut | null;
  open: boolean;
  onOpenChange: (v: boolean) => void;
  onBound?: () => void;
}) {
  const { t, lang } = useI18n();
  const [creds, setCreds] = useState<CredentialOut[]>([]);
  const [brands, setBrands] = useState<SSHBrandOut[]>([]);
  const [credId, setCredId] = useState<string>('');
  const [sshUser, setSshUser] = useState('');
  const [sshPort, setSshPort] = useState('22');
  const [brand, setBrand] = useState('');
  const [detect, setDetect] = useState<SSHDetectOut | null>(null);
  const [version, setVersion] = useState<'v2c' | 'v3'>('v2c');
  const [community, setCommunity] = useState('');
  const [v3User, setV3User] = useState('');
  const [v3AuthProto, setV3AuthProto] = useState('SHA');
  const [v3AuthPass, setV3AuthPass] = useState('');
  const [v3PrivProto, setV3PrivProto] = useState('AES');
  const [v3PrivPass, setV3PrivPass] = useState('');
  const [sysName, setSysName] = useState('');
  const [sysLocation, setSysLocation] = useState('');
  const [sysContact, setSysContact] = useState('');
  const [plan, setPlan] = useState<SSHPlanOut | null>(null);
  const [planSource, setPlanSource] = useState('');
  const [result, setResult] = useState<SSHExecuteOut | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [bound, setBound] = useState(false);

  useEffect(() => {
    if (!open || !device) return;
    setError(null); setDetect(null); setPlan(null); setResult(null); setBound(false);
    setCredId(device.ssh_credential_id ? String(device.ssh_credential_id) : '');
    setSshPort(String(device.ssh_port ?? 22));
    setSysName(''); setSysLocation(''); setSysContact('');
    void (async () => {
      try {
        const [c, b] = await Promise.all([listCredentials(), listSSHBrands()]);
        setCreds(c.data.filter((x) => x.kind === 'device_config_ssh' || x.kind === 'ssh_password'));
        setBrands(b.data);
      } catch (e) {
        setError(e instanceof Error ? e.message : String(e));
      }
    })();
  }, [open, device]);

  const params = useCallback((): SSHParamsIn => ({
    version,
    community: version === 'v2c' ? community : undefined,
    v3_user: version === 'v3' ? v3User : undefined,
    v3_auth_proto: version === 'v3' ? v3AuthProto : undefined,
    v3_auth_pass: version === 'v3' ? v3AuthPass : undefined,
    v3_priv_proto: version === 'v3' ? v3PrivProto : undefined,
    v3_priv_pass: version === 'v3' ? v3PrivPass : undefined,
    sys_name: sysName || undefined,
    sys_location: sysLocation || undefined,
    sys_contact: sysContact || undefined,
  }), [version, community, v3User, v3AuthProto, v3AuthPass, v3PrivProto, v3PrivPass, sysName, sysLocation, sysContact]);

  // 参数变化即作废已预览计划（与后端 plan 哈希口径一致）
  useEffect(() => { setPlan(null); }, [params, brand]);

  if (!device) return null;
  const target = () => ({
    credential_id: credId ? Number(credId) : null,
    ssh_user: sshUser || undefined,
    ssh_port: Number(sshPort) || 22,
  });
  const brandInfo = brands.find((b) => b.key === brand);

  const run = async (kind: string, fn: () => Promise<void>) => {
    setBusy(kind); setError(null);
    try { await fn(); } catch (e) {
      setError(e instanceof Error ? e.message : String(e));
    } finally { setBusy(null); }
  };

  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="flex w-full flex-col overflow-y-auto sm:max-w-xl">
        <SheetHeader>
          <SheetTitle>{t('dev.ssh.title')} · {device.name}（{device.mgmt_ip}）</SheetTitle>
        </SheetHeader>
        <div className="space-y-4 px-4 pb-6">
          {error && (
            <Alert variant="destructive"><AlertDescription className="break-all">{error}</AlertDescription></Alert>
          )}

          {/* 凭据与连接 */}
          <div className="space-y-2">
            <Label>{t('dev.ssh.cred')}</Label>
            {creds.length === 0 ? (
              <p className="text-muted-foreground text-xs">{t('dev.ssh.credNone')}</p>
            ) : (
              <Select value={credId} onValueChange={setCredId}>
                <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                <SelectContent>
                  {creds.map((c) => (
                    <SelectItem key={c.id} value={String(c.id)}>
                      {c.name}（{c.kind}{c.ssh_user ? ` · ${c.ssh_user}` : ''}）
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            )}
            <div className="grid grid-cols-2 gap-2">
              <div className="space-y-1">
                <Label>{t('dev.ssh.user')}</Label>
                <Input value={sshUser} onChange={(e) => setSshUser(e.target.value)} placeholder="admin" />
              </div>
              <div className="space-y-1">
                <Label>{t('dev.ssh.port')}</Label>
                <Input value={sshPort} onChange={(e) => setSshPort(e.target.value)} inputMode="numeric" />
              </div>
            </div>
            <div className="flex gap-2">
              <Button size="sm" variant="outline" disabled={!credId || busy != null}
                onClick={() => void run('bind', async () => {
                  await putDeviceSSHBinding(device.id, Number(credId), Number(sshPort) || 22);
                  setBound(true); onBound?.();
                })}>
                <KeyRound /> {bound ? t('dev.ssh.bound') : t('dev.ssh.bind')}
              </Button>
              <Button size="sm" disabled={!credId || busy != null}
                onClick={() => void run('detect', async () => {
                  const r = await sshSNMPDetect(device.id, target());
                  setDetect(r.data);
                  if (r.data.brand) setBrand(r.data.brand);
                })}>
                <Radar /> {busy === 'detect' ? t('dev.ssh.detecting') : t('dev.ssh.detect')}
              </Button>
            </div>
            {detect && (
              <div className="space-y-1 rounded-xl border p-3 text-xs">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="font-medium">
                    {detect.brand ? (lang === 'en' ? detect.brand : detect.brand_name) : t('dev.ssh.brandUnknown')}
                  </span>
                  {detect.brand && !detect.verified && (
                    <Badge variant="outline" className="border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]">
                      {t('dev.ssh.unverified')}
                    </Badge>
                  )}
                  <Badge variant="outline">
                    {detect.snmp_enabled === true ? t('dev.ssh.snmpOn')
                      : detect.snmp_enabled === false ? t('dev.ssh.snmpOff') : t('dev.ssh.snmpUnknown')}
                  </Badge>
                </div>
                {detect.fingerprint && (
                  <p className="text-muted-foreground break-all">{t('dev.ssh.fingerprint')}：{detect.fingerprint}</p>
                )}
                {detect.status_raw && (
                  <pre className="bg-background max-h-32 overflow-auto rounded-lg border p-2">{detect.status_raw}</pre>
                )}
              </div>
            )}
          </div>

          {/* 品牌与参数 */}
          <div className="space-y-2">
            <Label>{t('dev.ssh.brand')}</Label>
            <Select value={brand} onValueChange={setBrand}>
              <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
              <SelectContent>
                {brands.map((b) => (
                  <SelectItem key={b.key} value={b.key}>
                    {lang === 'en' ? b.name_en : b.name_cn}{b.verified ? '' : `（${t('dev.ssh.unverified')}）`}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            {brandInfo && (
              <p className="text-muted-foreground text-xs">{t('dev.ssh.source')}：{brandInfo.source}</p>
            )}
            <Label>{t('dev.ssh.version')}</Label>
            <div className="flex gap-2">
              {(['v2c', 'v3'] as const).map((v) => (
                <Button key={v} size="sm" variant={version === v ? 'default' : 'outline'} onClick={() => setVersion(v)}>
                  SNMP{v}
                </Button>
              ))}
            </div>
            {version === 'v2c' ? (
              <div className="space-y-1">
                <Label>{t('dev.ssh.community')}</Label>
                <Input value={community} onChange={(e) => setCommunity(e.target.value)} placeholder="mibui_ro" />
              </div>
            ) : (
              <div className="grid grid-cols-2 gap-2">
                <div className="space-y-1">
                  <Label>{t('dev.ssh.v3user')}</Label>
                  <Input value={v3User} onChange={(e) => setV3User(e.target.value)} />
                </div>
                <div className="space-y-1">
                  <Label>{t('dev.ssh.v3authProto')}</Label>
                  <Select value={v3AuthProto} onValueChange={setV3AuthProto}>
                    <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {['MD5', 'SHA', 'SHA256', 'SHA512'].map((p) => <SelectItem key={p} value={p}>{p}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1">
                  <Label>{t('dev.ssh.v3authPass')}</Label>
                  <Input type="password" value={v3AuthPass} onChange={(e) => setV3AuthPass(e.target.value)} />
                </div>
                <div className="space-y-1">
                  <Label>{t('dev.ssh.v3privProto')}</Label>
                  <Select value={v3PrivProto} onValueChange={setV3PrivProto}>
                    <SelectTrigger className="w-full"><SelectValue /></SelectTrigger>
                    <SelectContent>
                      {['DES', 'AES', 'AES192', 'AES256'].map((p) => <SelectItem key={p} value={p}>{p}</SelectItem>)}
                    </SelectContent>
                  </Select>
                </div>
                <div className="space-y-1">
                  <Label>{t('dev.ssh.v3privPass')}</Label>
                  <Input type="password" value={v3PrivPass} onChange={(e) => setV3PrivPass(e.target.value)} />
                </div>
              </div>
            )}
            <div className="grid grid-cols-3 gap-2">
              <div className="space-y-1">
                <Label>{t('dev.ssh.sysName')}</Label>
                <Input value={sysName} onChange={(e) => setSysName(e.target.value)} />
              </div>
              <div className="space-y-1">
                <Label>{t('dev.ssh.sysLocation')}</Label>
                <Input value={sysLocation} onChange={(e) => setSysLocation(e.target.value)} />
              </div>
              <div className="space-y-1">
                <Label>{t('dev.ssh.sysContact')}</Label>
                <Input value={sysContact} onChange={(e) => setSysContact(e.target.value)} />
              </div>
            </div>
          </div>

          {/* 预览与执行 */}
          <div className="space-y-2">
            <div className="flex gap-2">
              <Button size="sm" variant="outline" disabled={!brand || busy != null}
                onClick={() => void run('plan', async () => {
                  const r = await sshSNMPPlan(device.id, brand, params());
                  setPlan(r.data.plan); setPlanSource(r.data.source);
                })}>
                <Eye /> {busy === 'plan' ? t('dev.ssh.previewing') : t('dev.ssh.preview')}
              </Button>
              <Button size="sm" disabled={!plan || !credId || busy != null}
                title={!plan ? t('dev.ssh.needPreview') : undefined}
                onClick={() => void run('execute', async () => {
                  if (!plan) return;
                  const r = await sshSNMPExecute(device.id, {
                    ...target(), brand, params: params(), plan_hash: plan.hash,
                  });
                  setResult(r.data);
                })}>
                <Play /> {busy === 'execute' ? t('dev.ssh.executing') : t('dev.ssh.execute')}
              </Button>
            </div>
            {plan && (
              <div className="space-y-1">
                <p className="text-muted-foreground text-xs">
                  {t('dev.ssh.planNote')}{planSource ? `｜${t('dev.ssh.source')}：${planSource}` : ''}
                  {!plan.verified && `｜${t('dev.ssh.unverified')}`}
                </p>
                <pre className="bg-background max-h-64 overflow-auto rounded-xl border p-3 text-xs leading-relaxed">
                  {plan.commands.join('\n')}
                </pre>
              </div>
            )}
            {result && (
              <div className="space-y-2">
                <Alert variant={result.verify_ok ? 'default' : 'destructive'}>
                  <AlertDescription>
                    {result.verify_ok ? t('dev.ssh.verifyOk') : t('dev.ssh.verifyFail')}：{result.verify_detail}
                    {result.sys_descr ? `｜sysDescr: ${result.sys_descr}` : ''}
                  </AlertDescription>
                </Alert>
                {result.steps.map((st) => (
                  <div key={st.seq} className="rounded-xl border p-2 text-xs">
                    <div className="flex items-center gap-2">
                      <code className="break-all font-medium">{st.seq}. {st.command}</code>
                      <Badge variant="outline" className={st.ok ? '' : 'border-[var(--state-danger-border)] bg-[var(--state-danger-bg)] text-[var(--state-danger-text)]'}>
                        {st.ok ? t('dev.ssh.stepOk') : t('dev.ssh.stepFail')}
                      </Badge>
                    </div>
                    {st.output && <pre className="mt-1 max-h-32 overflow-auto whitespace-pre-wrap">{st.output}</pre>}
                    {st.error && <p className="mt-1">{st.error}</p>}
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>
      </SheetContent>
    </Sheet>
  );
}

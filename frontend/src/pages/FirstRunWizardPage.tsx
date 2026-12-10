// 首启向导：设主密钥 + 建管理员两步强制；两步完成前业务面全部 403 setup_required。
// 主密钥：可平台生成（明文只展示一次供导出）或用户导入（base64 32 字节）。
import { InfoTip } from '../components/InfoTip';
import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Network, ShieldCheck, KeyRound, UserRound } from 'lucide-react';
import { getSetupStatus, postJSON, ApiRequestError } from '../api/client';
import { useI18n } from '../i18n';
import { Button } from '@/components/ui/button';
import { Card } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Textarea } from '@/components/ui/textarea';
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@/components/ui/select';
import { Badge } from '@/components/ui/badge';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { cn } from '@/lib/utils';

interface SetupStatus {
  setup_required: boolean;
  master_key_done: boolean;
  admin_needed: boolean;
  master_key_fingerprint?: string | null;
}

interface MasterKeyOut {
  fingerprint: string;
  plaintext_b64?: string;
  note?: string;
  generated_at: number;
}

function StepHeader({ step, title, icon }: { step: 1 | 2; title: React.ReactNode; icon: React.ReactNode }) {
  return (
    <div className="flex items-center gap-3">
      <span
        className={cn(
          'flex size-7 items-center justify-center rounded-full text-xs font-semibold',
          'bg-primary/15 text-primary',
        )}
      >
        {step}
      </span>
      <span className="text-primary">{icon}</span>
      <h4 className="text-sm font-semibold">{title}</h4>
    </div>
  );
}

export default function FirstRunWizardPage() {
  const navigate = useNavigate();
  const { t } = useI18n();
  const [status, setStatus] = useState<SetupStatus | null>(null);
  const [step, setStep] = useState<1 | 2>(1);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  // 第一步状态
  const [mode, setMode] = useState<'generate' | 'import'>('generate');
  const [importKey, setImportKey] = useState('');
  const [plainOnce, setPlainOnce] = useState<string | null>(null);
  const [fingerprint, setFingerprint] = useState<string | null>(null);
  const [saved, setSaved] = useState(false);

  // 第二步状态
  const [adminName, setAdminName] = useState('');
  const [adminPass, setAdminPass] = useState('');
  const [adminPass2, setAdminPass2] = useState('');

  useEffect(() => {
    getSetupStatus()
      .then((s) => {
        if (!s.setup_required) {
          navigate('/', { replace: true }); // 两步完成后向导入口永久关闭
          return;
        }
        setStatus(s);
        if (s.master_key_done) setStep(2);
      })
      .catch((e) => setError(e instanceof ApiRequestError ? e.message : String(e)));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const submitMasterKey = async () => {
    setBusy(true);
    setError(null);
    try {
      const body = mode === 'generate' ? { mode: 'generate' } : { mode: 'import', key_b64: importKey.trim() };
      const out = await postJSON<MasterKeyOut>('/api/setup/master-key', body);
      setFingerprint(out.fingerprint);
      setPlainOnce(out.plaintext_b64 ?? null);
      setStep(2);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const submitAdmin = async () => {
    if (adminPass !== adminPass2) {
      setError(t('setup.passMismatch'));
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await postJSON('/api/setup/admin', { username: adminName, password: adminPass });
      // 两步完成：setup 入口永久关闭，直接进入总览控制台（前端已无登录页）
      navigate('/', { replace: true });
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex h-full items-start justify-center overflow-auto p-6">
      <div className="w-full max-w-xl space-y-4 py-8">
        <div className="flex flex-col items-center gap-2 text-center">
          <div className="bg-primary text-primary-foreground flex size-10 items-center justify-center rounded-xl">
            <Network className="size-5" />
          </div>
          <h3 className="text-lg font-semibold">{t('setup.title')}</h3>
        </div>

        <Card className="gap-4 px-6 py-6">
          <StepHeader
            step={1}
            icon={<KeyRound className="size-4" />}
            title={
              <span className="flex items-center gap-2">
                {t('setup.step1.title')}
                {fingerprint && <Badge variant="secondary">{t('setup.fingerprint', { f: `${fingerprint.slice(0, 16)}…` })}</Badge>}
              </span>
            }
          />
          {step === 1 && (
            <>
              <p className="flex items-center gap-1 text-xs font-medium text-[var(--state-warn-text)]">
                {t('setup.step1.warning')}
                <InfoTip>{t('setup.step1.tip')}</InfoTip>
              </p>
              <div className="flex flex-col gap-2">
                <Label>{t('setup.keySource')}</Label>
                <Select value={mode} onValueChange={(v) => setMode(v as 'generate' | 'import')}>
                  <SelectTrigger className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="generate">{t('setup.mode.generate')}</SelectItem>
                    <SelectItem value="import">{t('setup.mode.import')}</SelectItem>
                  </SelectContent>
                </Select>
              </div>
              {mode === 'import' && (
                <div className="flex flex-col gap-2">
                  <Label>{t('setup.keyLabel')}</Label>
                  <Textarea
                    value={importKey}
                    onChange={(e) => setImportKey(e.target.value)}
                    placeholder={t('setup.keyPlaceholder')}
                  />
                </div>
              )}
              <div>
                <Button disabled={busy || (mode === 'import' && !importKey.trim())} onClick={submitMasterKey}>
                  {busy ? t('setup.busy') : t('setup.step1.submit')}
                </Button>
              </div>
            </>
          )}
          {step === 2 && (
            <>
              <p className="text-muted-foreground text-xs leading-relaxed">
                {t('setup.step2.keyWritten')}
                {plainOnce && (
                  <b className="text-[var(--state-warn-text)]"> {t('setup.step2.plainOnce')}</b>
                )}
              </p>
              {plainOnce && (
                <div className="flex flex-col gap-2">
                  <Label>{t('setup.plainLabel')}</Label>
                  <Textarea readOnly value={plainOnce} onFocus={(e) => e.currentTarget.select()} className="font-mono" />
                </div>
              )}
              {plainOnce && (
                <label className="flex cursor-pointer items-center gap-2 text-sm">
                  <input
                    type="checkbox"
                    checked={saved}
                    onChange={(e) => setSaved(e.target.checked)}
                    className="accent-blue-500"
                  />
                  {t('setup.savedConfirm')}
                </label>
              )}
            </>
          )}
        </Card>

        <Card className="gap-4 px-6 py-6">
          <StepHeader step={2} icon={<UserRound className="size-4" />} title={t('setup.step2.title')} />
          <div className="grid gap-4">
            <div className="flex flex-col gap-2">
              <Label htmlFor="setup-admin">{t('setup.adminName')}</Label>
              <Input id="setup-admin" value={adminName} onChange={(e) => setAdminName(e.target.value)} autoComplete="username" />
            </div>
            <div className="grid grid-cols-2 gap-4">
              <div className="flex flex-col gap-2">
                <Label htmlFor="setup-pass">{t('setup.adminPass')}</Label>
                <Input
                  id="setup-pass"
                  type="password"
                  value={adminPass}
                  onChange={(e) => setAdminPass(e.target.value)}
                  autoComplete="new-password"
                />
              </div>
              <div className="flex flex-col gap-2">
                <Label htmlFor="setup-pass2">{t('setup.adminPass2')}</Label>
                <Input
                  id="setup-pass2"
                  type="password"
                  value={adminPass2}
                  onChange={(e) => setAdminPass2(e.target.value)}
                  autoComplete="new-password"
                />
              </div>
            </div>
          </div>
          <div className="flex items-center gap-3">
            <Button
              disabled={busy || !adminName || adminPass.length < 8 || (plainOnce != null && !saved)}
              onClick={submitAdmin}
            >
              <ShieldCheck />
              {busy ? t('setup.creating') : t('setup.step2.submit')}
            </Button>
            <span className="text-muted-foreground text-xs">{t('setup.step2.note')}</span>
          </div>
        </Card>

        {error && (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        )}
        {status && !status.admin_needed && (
          <Alert>
            <AlertDescription>{t('setup.adminExists')}</AlertDescription>
          </Alert>
        )}
      </div>
    </div>
  );
}

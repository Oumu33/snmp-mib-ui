// 镜像拉取加速前缀卡（2026-12-10）：挂在设置页运维区。数据来自
// GET/PUT /api/settings/registry-mirror；仅 admin 可改。官方源永远默认——
// 前缀留空即直连官方；填写后部署拉取先走前缀、摘要核验、失败回退官方。
import { useCallback, useEffect, useState } from 'react';
import { Rocket, Save } from 'lucide-react';
import { ApiRequestError, putJSON, type ApiError } from '../api/client';
import { useI18n } from '../i18n';
import { InfoTip } from './InfoTip';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

// client.ts 的 request 未导出：GET 按 backupApi 同口径在此实现。
async function getJSON<T>(path: string): Promise<T> {
  const resp = await fetch(path);
  const text = await resp.text();
  let body: unknown = null;
  try {
    body = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiRequestError(resp.status, { code: 'bad_json', message: `HTTP ${resp.status}` });
  }
  if (!resp.ok) {
    const b = body as ApiError | null;
    throw new ApiRequestError(resp.status, {
      code: b?.code ?? 'http_error',
      message: b?.message ?? `HTTP ${resp.status}`,
      details: b?.details,
    });
  }
  return body as T;
}

interface RegistryMirrorOut {
  prefix: string;
  is_set: boolean;
  note?: string;
}

export default function RegistryMirrorCard({ isAdmin }: { isAdmin: boolean }) {
  const { t } = useI18n();
  const [saved, setSaved] = useState('');
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [notice, setNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const r = await getJSON<{ data: RegistryMirrorOut }>('/api/settings/registry-mirror');
      setSaved(r.data.prefix);
      setDraft(r.data.prefix);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    }
  }, []);
  useEffect(() => { void load(); }, [load]);

  const save = async () => {
    setBusy(true);
    setError(null);
    setNotice(null);
    try {
      const r = await putJSON<{ data: RegistryMirrorOut; message: string }>('/api/settings/registry-mirror', { prefix: draft });
      setSaved(r.data.prefix);
      setDraft(r.data.prefix);
      setNotice(r.message);
    } catch (e) {
      setError(e instanceof ApiRequestError ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Card className="gap-3 p-5">
      <CardHeader className="flex-row flex-wrap items-center justify-between gap-2 p-0">
        <CardTitle className="flex items-center gap-2 text-sm">
          <Rocket className="size-4 text-[var(--accent-text)]" />
          {t('set.mirror.title')}
          <InfoTip>{t('set.mirror.tip')}</InfoTip>
        </CardTitle>
      </CardHeader>
      <CardContent className="space-y-3 p-0">
        {error && (
          <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>
        )}
        {notice && (
          <Alert><AlertDescription>{notice}</AlertDescription></Alert>
        )}
        <div className="flex flex-wrap items-end gap-3">
          <div className="min-w-72 flex-1 space-y-1.5">
            <Label htmlFor="registry-mirror-prefix">{t('set.mirror.label')}</Label>
            <Input
              id="registry-mirror-prefix"
              value={draft}
              disabled={!isAdmin || busy}
              onChange={(e) => setDraft(e.target.value)}
              placeholder={t('set.mirror.placeholder')}
            />
          </div>
          <Button disabled={!isAdmin || busy || draft === saved} onClick={() => void save()}>
            <Save className="mr-1.5 size-3.5" />
            {t('set.mirror.save')}
          </Button>
        </div>
        <p className="text-xs text-muted-foreground">
          {saved ? t('set.mirror.currentSet', { prefix: saved }) : t('set.mirror.currentEmpty')}
        </p>
      </CardContent>
    </Card>
  );
}

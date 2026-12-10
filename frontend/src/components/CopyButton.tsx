import { useState } from 'react';
import { Check, Copy } from 'lucide-react';
import { Button } from '@/components/ui/button';
import { useI18n } from '../i18n';

// CopyButton 配置全文一键复制（2026-12-10 原项目功能补齐）。
// 平台常跑在局域网 http（非安全上下文），navigator.clipboard 不可用，
// 故先试 clipboard API、失败回退 textarea + execCommand('copy')。
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    /* 落到兜底 */
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export function CopyButton({ text, className }: { text: string; className?: string }) {
  const { t } = useI18n();
  const [state, setState] = useState<'idle' | 'ok' | 'fail'>('idle');
  return (
    <Button
      size="sm"
      variant="outline"
      className={className}
      disabled={!text}
      onClick={() => {
        void copyText(text).then((ok) => {
          setState(ok ? 'ok' : 'fail');
          window.setTimeout(() => setState('idle'), 2000);
        });
      }}
    >
      {state === 'ok' ? <Check /> : <Copy />}
      {state === 'ok' ? t('cp.copied') : state === 'fail' ? t('cp.failed') : t('cp.copy')}
    </Button>
  );
}

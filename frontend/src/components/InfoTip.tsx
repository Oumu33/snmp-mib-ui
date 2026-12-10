// 界面减负（TASK-20261124 #9）：说明句 / 字段解释 / 置灰理由收进 ⓘ，点开看（再点或点外部收起）。
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Info } from 'lucide-react';
import { useI18n } from '@/i18n';

export function InfoTip({ children, label }: { children: ReactNode; label?: string }) {
  const { t } = useI18n();
  const shown = label ?? t('it.tip');
  const [open, setOpen] = useState(false);
  const ref = useRef<HTMLSpanElement | null>(null);
  useEffect(() => {
    if (!open) return;
    const onDoc = (e: MouseEvent) => {
      if (ref.current && !ref.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => e.key === 'Escape' && setOpen(false);
    document.addEventListener('mousedown', onDoc);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDoc);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);
  return (
    <span ref={ref} className="relative inline-flex align-middle">
      <button
        type="button"
        aria-label={shown}
        aria-expanded={open}
        onClick={(e) => {
          e.stopPropagation();
          setOpen((o) => !o);
        }}
        className="inline-flex size-5 cursor-pointer items-center justify-center rounded-full text-[var(--subtle-foreground)] hover:bg-[var(--surface-active)] hover:text-primary"
      >
        <Info className="size-3.5" />
      </button>
      {open && (
        <span
          role="note"
          className="absolute top-6 left-0 z-50 w-80 max-w-[80vw] rounded-2xl border border-border bg-card p-3 text-xs leading-relaxed font-normal whitespace-normal text-muted-foreground shadow-[var(--shadow-pop)]"
        >
          {children}
        </span>
      )}
    </span>
  );
}

// H10 部署向导配置步右侧功能面板（第三轮）：按 kind 分组展示 config-preview 下发的 fields。
// nexthop / target 带三态徽章：in_plan=紫色实心「在本单」/ existing=描边「已有实例」/ missing=琥珀警告「不在本单」。
// editable=true 出输入框：回车或失焦提交 → 父组件调 applyDeployPlanConfigField（当前编辑器全文）→ 返回全文写回编辑器；
// 提交期间该输入禁用并显示进行中；失败在面板顶部红字显示。editable=false 纯展示。
import { useEffect, useState } from 'react';
import { ArrowRightLeft, Crosshair, FileText, Info, Loader2, Radio, SlidersHorizontal } from 'lucide-react';
import type { WizardConfigField, WizardConfigFieldKind } from '../api/client';
import { Input } from '@/components/ui/input';
import { useI18n } from '@/i18n';
import { cn } from '@/lib/utils';
import { InfoTip } from './InfoTip';
import { LinkPicker } from './LinkPicker';

const KIND_META: Record<WizardConfigFieldKind, { labelKey: 'cf.kind.nexthop' | 'cf.kind.target' | 'cf.kind.listen' | 'cf.kind.path' | 'cf.kind.param' | 'cf.kind.info'; icon: typeof Info }> = {
  nexthop: { labelKey: 'cf.kind.nexthop', icon: ArrowRightLeft },
  target: { labelKey: 'cf.kind.target', icon: Crosshair },
  listen: { labelKey: 'cf.kind.listen', icon: Radio },
  path: { labelKey: 'cf.kind.path', icon: FileText },
  param: { labelKey: 'cf.kind.param', icon: SlidersHorizontal },
  info: { labelKey: 'cf.kind.info', icon: Info },
};
const KIND_ORDER: WizardConfigFieldKind[] = ['nexthop', 'target', 'listen', 'path', 'param', 'info'];

export function TargetStatusBadge({ status }: { status?: WizardConfigField['target_status'] }) {
  const { t } = useI18n();
  if (status === 'in_plan') {
    return <span className="inline-flex items-center rounded-full bg-primary px-2 py-0.5 text-[10px] font-semibold text-primary-foreground">{t('cf.inPlan')}</span>;
  }
  if (status === 'existing') {
    return <span className="inline-flex items-center rounded-full border border-primary/50 px-2 py-0.5 text-[10px] font-semibold text-[var(--accent-text)]">{t('cf.existing')}</span>;
  }
  if (status === 'missing') {
    return (
      <span className="inline-flex items-center rounded-full border border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] px-2 py-0.5 text-[10px] font-semibold text-[var(--state-warn-text)]">
        {t('cf.missing')}
      </span>
    );
  }
  return null;
}

function FieldInput({ field, busy, onCommit }: { field: WizardConfigField; busy: boolean; onCommit: (v: string) => void }) {
  const { t } = useI18n();
  const [v, setV] = useState(field.value);
  useEffect(() => setV(field.value), [field.value]);
  const commit = () => {
    if (busy || v === field.value) return;
    onCommit(v);
  };
  return (
    <div className="relative">
      <Input
        value={v}
        disabled={busy}
        aria-label={field.label}
        aria-busy={busy}
        data-testid={`cfg-field-input-${field.id}`}
        onChange={(e) => setV(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            commit();
          }
        }}
        className={cn('h-8 font-mono text-xs', busy && 'pr-8')}
      />
      {busy && <Loader2 className="absolute top-1/2 right-2.5 size-3.5 -translate-y-1/2 animate-spin text-primary" aria-label={t('cf.submitting')} />}
    </div>
  );
}

export function ConfigFieldsPanel({
  fields,
  busyFieldId,
  error,
  onApply,
  linkSource,
}: {
  fields: WizardConfigField[];
  busyFieldId: string | null;
  error: string | null;
  onApply: (fieldId: string, value: string) => void;
  // 一键关联上下文（可选）：源组件+单主机+当前编辑器全文+回写回调
  linkSource?: {
    componentKey: string;
    hostId: number | null;
    content: string;
    onContent: (next: string) => void;
  };
}) {
  const { t } = useI18n();
  const groups = KIND_ORDER.map((k) => ({ kind: k, items: fields.filter((f) => f.kind === k) })).filter((g) => g.items.length > 0);
  return (
    <aside
      className="w-full flex-none space-y-3 rounded-[20px] border border-border bg-card p-3.5 shadow-[var(--shadow-soft)] lg:w-[300px]"
      data-testid="cfg-fields-panel"
      aria-label={t('cf.panelAria')}
    >
      <div className="flex items-center gap-2">
        <span className="size-2 rounded-full bg-primary" />
        <h5 className="flex items-center gap-1 text-[13px] font-bold text-foreground">{t('cf.panelTitle')}<InfoTip>{t('cf.hint')}</InfoTip></h5>
        <span className="ml-auto text-[11px] text-muted-foreground tabular-nums">{t('cf.itemCount', { n: fields.length })}</span>
      </div>
      {error && (
        <p className="rounded-xl border border-[var(--state-down-border)] bg-[var(--state-down-bg)] px-2.5 py-1.5 text-xs text-[var(--state-down-text)]" role="alert">
          {error}
        </p>
      )}
      {groups.map(({ kind, items }) => {
        const M = KIND_META[kind];
        return (
          <section key={kind} className="space-y-1.5">
            <p className="flex items-center gap-1.5 text-[11px] font-semibold tracking-wide text-[var(--subtle-foreground)]">
              <M.icon className="size-3.5 text-primary" />
              {t(M.labelKey)}
              <span className="tabular-nums">· {items.length}</span>
            </p>
            {items.map((f) => (
              <div key={f.id} className="space-y-1.5 rounded-2xl border border-border bg-[var(--secondary)] px-2.5 py-2" data-testid={`cfg-field-${f.id}`}>
                <div className="flex flex-wrap items-center gap-1.5">
                  <span className="text-xs font-medium text-foreground">{f.label}</span>
                  {kind === 'info' && f.value && <InfoTip>{f.value}</InfoTip>}
                  {(kind === 'nexthop' || kind === 'target') && <TargetStatusBadge status={f.target_status} />}
                </div>
                {(kind === 'nexthop' || kind === 'target') && f.target_key && (
                  <p className="text-[11px] text-muted-foreground">
                    {t('cf.targetKey')}<code className="text-[11px]">{f.target_key}</code>
                  </p>
                )}
                {kind === 'info' ? null : f.editable && !(f.linkable && !f.value) ? (
                  <FieldInput field={f} busy={busyFieldId === f.id} onCommit={(v) => onApply(f.id, v)} />
                ) : f.linkable && !f.value ? (
                  <p className="text-xs text-muted-foreground">{t('cf.notSet')}</p>
                ) : (
                  <p className="text-xs font-mono break-all text-foreground">{f.value || '—'}</p>
                )}
                {f.linkable && linkSource && (
                  <LinkPicker
                    sourceComponentKey={linkSource.componentKey}
                    field={f}
                    hostId={linkSource.hostId}
                    content={linkSource.content}
                    onContent={linkSource.onContent}
                  />
                )}
              </div>
            ))}
          </section>
        );
      })}
    </aside>
  );
}

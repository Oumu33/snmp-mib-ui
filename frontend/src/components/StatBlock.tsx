// KPI 统计块与状态分布（Tremor Card / Tracker / ProgressBar 封装；统计块一律 Tremor）。
import type { ReactNode } from 'react';
import type { LucideIcon } from 'lucide-react';
import { Card, ProgressBar, Tracker } from '@tremor/react';
import { useI18n } from '@/i18n';
import { cn } from '@/lib/utils';

export function StatCardGrid({ children, className }: { children: ReactNode; className?: string }) {
  return <div className={cn('mb-4 grid grid-cols-2 gap-4 lg:grid-cols-4', className)}>{children}</div>;
}

export function StatCard({
  label,
  value,
  sub,
  dot,
  onClick,
  active = false,
  icon: Icon,
}: {
  label: string;
  value: ReactNode;
  sub?: ReactNode;
  /** 状态点色值（可选） */
  dot?: string;
  /** 可选点击联动：传入后卡片具备按钮语义、指针光标与 hover 反馈 */
  onClick?: () => void;
  /** 是否处于筛选选中态（主色描边与微弱底色） */
  active?: boolean;
  /** 台账统计卡左侧图标块（可选，紫色渐变底） */
  icon?: LucideIcon;
}) {
  const { t } = useI18n();
  const card = (
    <Card
      className={cn(
        'gap-1 rounded-[20px] border px-4 py-4 shadow-[var(--shadow-soft)] ring-0 transition-colors',
        onClick && 'cursor-pointer select-none',
        active
          ? 'border-primary bg-primary/10 ring-1 ring-primary/40'
          : cn(
              'border-border bg-card',
              onClick && 'hover:border-[var(--border-strong)] hover:bg-[var(--surface-active)]/45',
            ),
      )}
    >
      <div className="flex items-start gap-3">
      {Icon && (
        <span className="stat-icon" aria-hidden="true">
          <Icon className="size-5" />
        </span>
      )}
      <div className="min-w-0 flex-1">
      <div className="flex items-center justify-between gap-2">
        <p className={cn('text-[11px] font-medium tracking-wide', active ? 'text-[var(--accent-text)]' : 'text-muted-foreground')}>
          {label}
        </p>
        {active && (
          <span className="border-primary/40 bg-primary/15 text-[var(--accent-text)] rounded-full border px-1.5 py-0 text-[10px] leading-4 font-medium">
            {t('stat.filtering')}
          </span>
        )}
      </div>
      <div className="flex items-baseline gap-2">
        <span className="text-[26px] leading-tight font-bold tabular-nums text-foreground">{value}</span>
        {sub && <span className="text-xs text-muted-foreground tabular-nums">{sub}</span>}
        {dot && <span className="size-2 self-center rounded-full" style={{ background: dot }} />}
      </div>
      </div>
      </div>
    </Card>
  );

  if (!onClick) return card;

  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      className="block w-full cursor-pointer rounded-2xl text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      {card}
    </button>
  );
}

// 状态分布条（Tremor Tracker）：segments = [{ label, count, color: tremor 命名色 }]
export function StateTracker({
  segments,
  total,
}: {
  segments: Array<{ label: string; count: number; color: string }>;
  total: number;
}) {
  const { t } = useI18n();
  const data = total > 0 ? segments.filter((s) => s.count > 0).map((s) => ({ color: s.color, tooltip: `${s.label} ${s.count}` })) : [];
  if (data.length === 0) {
    return <div className="text-muted-foreground text-xs">{t('stat.noStateData')}</div>;
  }
  return <Tracker data={data} className="h-2" />;
}

// 任务进度条（Tremor ProgressBar；四态口径：失败红、成功绿、部分成功黄、已取消灰；执行中用中性青色，不占四态）
export function TaskProgress({ value, status }: { value: number; status: string }) {
  const pct = Math.max(0, Math.min(100, value));
  return (
    <div className="flex w-full min-w-28 items-center gap-2">
      <ProgressBar
        value={pct}
        color={status === 'failed' ? 'red' : status === 'cancelled' ? 'zinc' : status === 'succeeded' ? 'emerald' : status === 'partial_failed' ? 'amber' : 'cyan'}
        className="h-2 flex-1"
      />
      <span className="text-muted-foreground w-9 text-right text-xs tabular-nums">{value}%</span>
    </div>
  );
}

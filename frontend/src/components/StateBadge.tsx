// StateBadge —— 健康徽标唯一渲染处：状态语义四色（正常/警告/异常/未知/置灰）+ 状态点。
// 色值与 styles.css 状态令牌、lib/theme.ts（G6 侧）同源。
// 四色图例不平铺（2026-11-25 定版，原侧栏底部图例块已撤）：挂在本徽标的悬浮说明里，鼠标停在状态上即见。
import { cn } from '@/lib/utils';
import { STATE_COLOR } from '@/lib/theme';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { useI18n } from '@/i18n';
import type { MsgKey } from '@/i18n/zh';

// 健康状态四色图例（悬浮说明专用，不在任何页面平铺）
export function StateLegend() {
  const { t } = useI18n();
  return (
    <span className="flex items-center gap-2 whitespace-nowrap">
      <span>{t('state.legend')}</span>
      <span style={{ color: STATE_COLOR.ok }}>● {t('state.ok')}</span>
      <span style={{ color: STATE_COLOR.warn }}>▲ {t('state.warn')}</span>
      <span style={{ color: STATE_COLOR.down }}>■ {t('state.down')}</span>
      <span style={{ color: STATE_COLOR.unknown }}>◌ {t('state.unknown')}</span>
    </span>
  );
}

// 状态五态登记键表（ 面2：原中文值硬编码映射已收进字典 state.*，此处仅作登记键存在判定）
const STATE_LABEL: ReadonlySet<string> = new Set(['ok', 'warn', 'down', 'unknown', 'grey']);

const STATE_CHIP: Record<string, string> = {
  ok: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
  warn: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
  down: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
  unknown: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
  grey: 'border-border bg-secondary/70 text-muted-foreground',
};

// 形状冗余（色弱可辨）：ok ● / warn ▲ / down ■ / unknown ◌（虚线描边）/ grey ○
const STATE_SHAPE: Record<string, string> = {
  ok: '●',
  warn: '▲',
  down: '■',
  unknown: '◌',
  grey: '○',
};

export function StateBadge({ state }: { state: string }) {
  const { t } = useI18n();
  const s = STATE_LABEL.has(state) ? t(`state.${state}` as MsgKey) : state;
  // 未登记的状态值一律按 unknown 呈现（灰、虚线），绝不落到绿色
  const known = Object.prototype.hasOwnProperty.call(STATE_CHIP, state);
  const key = known ? state : 'unknown';
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          className={cn(
            'inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[11px] font-medium tabular-nums',
            STATE_CHIP[key],
            key === 'unknown' && 'border-dashed',
          )}
        >
          <span aria-hidden className="text-[9px] leading-none" style={{ color: STATE_COLOR[key] }}>
            {STATE_SHAPE[key]}
          </span>
          {s}
        </span>
      </TooltipTrigger>
      <TooltipContent>
        <StateLegend />
      </TooltipContent>
    </Tooltip>
  );
}

// Agent 五态登记键表（ 面2：原中文值硬编码映射已收进字典 state.agent.*，此处仅作登记键存在判定）
const AGENT_LABEL: ReadonlySet<string> = new Set(['online', 'late', 'offline', 'not_installed', 'unknown']);

const AGENT_CHIP: Record<string, { chip: string; dot: string }> = {
  online: { chip: STATE_CHIP.ok, dot: STATE_COLOR.ok },
  late: { chip: STATE_CHIP.warn, dot: STATE_COLOR.warn },
  offline: { chip: STATE_CHIP.down, dot: STATE_COLOR.down },
  not_installed: { chip: STATE_CHIP.grey, dot: STATE_COLOR.grey },
  unknown: { chip: STATE_CHIP.unknown, dot: STATE_COLOR.unknown },
};

export function AgentBadgeChip({ state }: { state: string }) {
  const { t } = useI18n();
  const st = AGENT_CHIP[state] ?? AGENT_CHIP.unknown;
  // AGENT_LABEL 仅作登记键存在性判定；文案一律走词条（四色状态同款纪律）
  const known = AGENT_LABEL.has(state);
  const label = known ? t(`state.agent.${state}` as MsgKey) : state;
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          className={cn(
            'inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[11px] font-medium tabular-nums',
            st.chip,
          )}
        >
          <span className="size-1.5 rounded-full" style={{ background: st.dot }} />
          {label}
        </span>
      </TooltipTrigger>
      <TooltipContent>
        <StateLegend />
      </TooltipContent>
    </Tooltip>
  );
}

// 主机状态词表（ 心跳派生；hosts.status 设计词表 unknown|reachable|unreachable，
// 与后端 model.HostUnknown/HostReachable/HostUnreachable 同源）
const HOST_STATE_CHIP: Record<string, string> = {
  reachable: STATE_CHIP.ok,
  unreachable: STATE_CHIP.down,
  unknown: STATE_CHIP.unknown,
};

// HostStatusBadge —— 主机状态位唯一渲染处：reachable/unreachable/unknown 三态，
// 色义复用四色状态令牌（可达=ok、不可达=down、未知=虚线灰）。悬浮提示明示「由 Agent 心跳派生」
// 与失联阈值（不放列头平铺说明段落——定版口径）。
export function HostStatusBadge({ state }: { state: string }) {
  const { t } = useI18n();
  const key = Object.prototype.hasOwnProperty.call(HOST_STATE_CHIP, state) ? state : 'unknown';
  // 未登记的状态值一律按 unknown 呈现（灰、虚线），绝不落到绿色
  const labelKey =
    key === 'reachable' ? 'host.state.reachable' : key === 'unreachable' ? 'host.state.unreachable' : 'host.state.unknown';
  return (
    <Tooltip>
      <TooltipTrigger asChild>
        <span
          className={cn(
            'inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[11px] font-medium tabular-nums',
            HOST_STATE_CHIP[key],
            key === 'unknown' && 'border-dashed',
          )}
        >
          <span aria-hidden className="text-[9px] leading-none" style={{ color: STATE_COLOR[key === 'reachable' ? 'ok' : key === 'unreachable' ? 'down' : 'unknown'] }}>
            {key === 'reachable' ? '●' : key === 'unreachable' ? '■' : '◌'}
          </span>
          {t(labelKey as MsgKey)}
        </span>
      </TooltipTrigger>
      <TooltipContent className="max-w-xs">
        <span className="block">{t('host.state.derived')}</span>
        <span className="text-muted-foreground mt-1 block text-xs">{t('host.state.derivedNote')}</span>
        <span className="mt-1.5 block border-t pt-1.5">
          <StateLegend />
        </span>
      </TooltipContent>
    </Tooltip>
  );
}

// EmptyState —— available/reason/数据时间三件套。overlay=画布覆盖态，inline=卡片内嵌态。
export function EmptyState({
  reason,
  dataTime,
  variant = 'overlay',
}: {
  reason: string;
  dataTime: number | null;
  variant?: 'overlay' | 'inline';
}) {
  const { t, lang } = useI18n();
  return (
    <div
      className={cn(
        'flex flex-col items-center justify-center gap-2 rounded-2xl text-muted-foreground',
        variant === 'overlay' ? 'absolute inset-0 z-10' : 'min-h-32 py-10',
      )}
    >
      <NetworkIcon />
      <div className="text-[14px] font-medium text-foreground">{t('es.empty')}</div>
      <div className="max-w-lg text-center text-[13px] leading-relaxed">{reason}</div>
      <div className="text-xs tabular-nums">
        {t('es.dataTime')}{dataTime == null ? t('es.noData') : new Date(dataTime).toLocaleString(lang === 'en' ? 'en-US' : 'zh-CN', { hour12: false })}
      </div>
    </div>
  );
}

function NetworkIcon() {
  return (
    <svg
      className="mb-1 size-9 text-[var(--border-strong)]"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.5"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <rect x="9" y="2" width="6" height="6" rx="1" />
      <rect x="2" y="16" width="6" height="6" rx="1" />
      <rect x="16" y="16" width="6" height="6" rx="1" />
      <path d="M12 8v4M5 16v-2a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2v2" />
    </svg>
  );
}

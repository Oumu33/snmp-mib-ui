// DockerBadge —— Docker 三态徽标唯一渲染处（task-hostdocker DK-2 三处同源）：
// 主机列表、主机详情区3、部署向导选主机步全部引用本组件，禁任何一处自绘第二套。
// 文案定版：`Docker 27.3.1`（绿）/ `无 Docker`（红）/ `未检测`（灰）；
// 悬停副文本带检测时间与来源。unknown 永不渲染成「无 Docker」（DK-2 硬规矩）。
import { cn } from '@/lib/utils';
import { fmtTime } from '../api/client';
import { useI18n } from '@/i18n';
import { tr } from '../i18n/tr';

// 来源取词按当前语言即时求值（dockerBadgeSubtext 是渲染期被页面调用的纯函数，tr 即时生效）
const sourceLabel = (source: string): string =>
  source === 'agent' ? tr('agent 盘点', 'Agent inventory')
    : source === 'ssh' ? tr('SSH 实测', 'SSH probe')
      : source === 'manual-install' ? tr('平台安装回验', 'Platform install verified')
        : source;

export interface DockerBadgeProps {
  state: string; // installed | absent | unknown
  version?: string | null;
  composeVersion?: string | null;
  detectedAt?: number | null;
  source?: string;
  className?: string;
}

const CHIP: Record<string, string> = {
  installed: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
  absent: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
  unknown: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
};

export function DockerBadge({ state, version, composeVersion, detectedAt, source, className }: DockerBadgeProps) {
  const { t } = useI18n();
  const label =
    state === 'installed' ? `Docker ${version || ''}`.trim() : state === 'absent' ? t('db.absent') : t('db.unknown');
  // unknown 禁在任何一处渲染成「无 Docker」——副文本与徽标色都按「未检测」口径
  const sub: string[] = [];
  if (state === 'installed' && composeVersion) sub.push(`compose ${composeVersion}`);
  if (detectedAt != null) sub.push(t('db.detectedAt', { t: fmtTime(detectedAt) }));
  if (source) sub.push(sourceLabel(source));
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1.5 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-[11px] font-medium tabular-nums',
        CHIP[state] ?? CHIP.unknown,
        className,
      )}
      title={sub.length > 0 ? sub.join(' · ') : undefined}
    >
      {label}
    </span>
  );
}

// dockerBadgeSubtext 徽标副文本（列表行尾注因/详情区3 副行共用取词口径）。
export function dockerBadgeSubtext(h: {
  docker_state: string;
  compose_version?: string | null;
  docker_detected_at?: number | null;
  docker_detect_source?: string;
}): string {
  const parts: string[] = [];
  if (h.docker_state === 'installed' && h.compose_version) parts.push(`compose ${h.compose_version}`);
  if (h.docker_detected_at != null) parts.push(tr('检测于 {t}', 'Detected at {t}', { t: fmtTime(h.docker_detected_at) }));
  if (h.docker_detect_source) parts.push(sourceLabel(h.docker_detect_source));
  return parts.join(' · ');
}

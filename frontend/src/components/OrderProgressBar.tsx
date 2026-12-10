import { useI18n } from '../i18n';

// OrderProgressBar 实时进度条（集群页组进度与部署中心订单进度共用同一组件）：
// 逐单分段（段宽按步数占比），段内填充=该单完成步数；落定满格定格——
// 全成绿、失败红（填充停在失败步前）、已回滚整条灰、在途段脉冲。
// 数据面为后端现算的步骤计数（steps 展平），前端不猜状态。

export interface ProgressSegment {
  id: number | string;
  kind?: 'install' | 'retire' | 'upgrade' | 'order';
  status: string;
  steps_total: number;
  steps_done: number;
  failed_step: number;
}

const KIND_KEY = {
  install: 'cl.groups.kindInstall',
  retire: 'cl.groups.kindRetire',
  upgrade: 'cl.groups.kindUpgrade',
  order: 'cl.groups.kindInstall',
} as const;

export function OrderProgressBar({
  segments,
  groupState,
  showText = true,
}: {
  segments: ProgressSegment[];
  groupState?: 'in_flight' | 'succeeded' | 'failed' | 'rolled_back' | 'other';
  showText?: boolean;
}) {
  const { t } = useI18n();
  if (segments.length === 0) return null;
  const total = segments.reduce((a, s) => a + s.steps_total, 0);
  const done = segments.reduce((a, s) => a + s.steps_done, 0);
  const segColor = (o: ProgressSegment) => {
    if (groupState === 'rolled_back') return 'bg-[var(--muted-foreground)]';
    if (o.status === 'failed' || o.status === 'partial_failed') return 'bg-[var(--state-down)]';
    if (o.status === 'running') return 'bg-[var(--state-unknown)]';
    return 'bg-[var(--state-ok)]';
  };
  return (
    <div>
      <div className="flex h-2.5 w-full gap-0.5 overflow-hidden rounded-full">
        {segments.map((o) => (
          <div
            key={o.id}
            className="relative h-full overflow-hidden rounded-full bg-[var(--muted)]"
            style={{ flexGrow: Math.max(o.steps_total, 1), flexBasis: 0 }}
            title={t('cl.groups.progressOrderTip', {
              id: o.id,
              kind: t(KIND_KEY[o.kind ?? 'order']),
              status: o.status,
              done: o.steps_done,
              total: o.steps_total,
            })}
          >
            <div
              className={`h-full rounded-full ${segColor(o)} ${o.status === 'running' ? 'animate-pulse' : ''}`}
              style={{
                width: `${o.steps_total > 0 ? Math.round((o.steps_done / o.steps_total) * 100) : o.status === 'succeeded' || o.status === 'rolled_back' ? 100 : 0}%`,
              }}
            />
          </div>
        ))}
      </div>
      {showText && (
        <div className="mt-1 text-muted-foreground">
          {t('cl.groups.progressSteps', { done, total })}
          {segments.length > 1 &&
            segments.map((o) => (
              <span key={o.id}> · #{o.id} {o.steps_done}/{o.steps_total}</span>
            ))}
        </div>
      )}
    </div>
  );
}

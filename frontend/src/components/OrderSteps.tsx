// OrderSteps.tsx ——  共享件：订单分步进度展示＋失败步重试（检查点续装）。
// 步进数据只来自 GET /api/deploy-orders/:id 的真实 steps（禁订单级状态推测）；
// 重试只调既有 POST /api/deploy-orders/:id/resume（检查点续装，引擎语义不动）。
import { useState } from 'react';
import { RotateCcw } from 'lucide-react';
import {
  getDeployOrder, resumeDeployOrder, ApiRequestError,
  type DeployOrderOut, type OrderHostSummaryOut, type OrderStepOut,
} from '../api/client';
import { useI18n } from '@/i18n';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';

const STEP_BADGE: Record<string, string> = {
  pending: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--state-unknown-text)]',
  running: 'border-[var(--state-warn-border)] bg-[var(--state-warn-bg)] text-[var(--state-warn-text)]',
  succeeded: 'border-[var(--state-ok-border)] bg-[var(--state-ok-bg)] text-[var(--state-ok-text)]',
  failed: 'border-[var(--state-down-border)] bg-[var(--state-down-bg)] text-[var(--state-down-text)]',
  skipped: 'border-[var(--state-unknown-border)] bg-[var(--state-unknown-bg)] text-[var(--subtle-foreground)]',
};

export function StepStatusBadge({ status }: { status: string }) {
  return (
    <Badge variant="outline" className={STEP_BADGE[status] ?? STEP_BADGE.pending}>
      {status}
    </Badge>
  );
}

export function firstFailedStep(hosts: OrderHostSummaryOut[]): { host: OrderHostSummaryOut; step: OrderStepOut } | null {
  for (const h of hosts) {
    for (const s of h.steps ?? []) {
      if (s.status === 'failed') return { host: h, step: s };
    }
  }
  return null;
}

// resumePoint 续跑起点：首个失败步；预检级失败（无失败步、主机级 failed）时
// 起点为该主机首步（引擎 Resume 对预检失败台从预检重跑，口径一致）。
export function resumePoint(hosts: OrderHostSummaryOut[]): { host: OrderHostSummaryOut; step: OrderStepOut } | null {
  const f = firstFailedStep(hosts);
  if (f) return f;
  for (const h of hosts) {
    if (h.status === 'failed' && (h.steps ?? []).length > 0) {
      return { host: h, step: h.steps[0] };
    }
  }
  return null;
}

function StepLine({ s }: { s: OrderStepOut }) {
  const { t } = useI18n();
  return (
    <p className="text-xs">
      <StepStatusBadge status={s.status} />{' '}
      <span className="font-medium">#{s.seq} {s.action}</span>
      {s.component_key ? <span className="text-muted-foreground"> · {s.component_key}</span> : null}
      <span className="text-muted-foreground"> [{s.stage}]</span>
      {s.checkpoint ? <span className="text-muted-foreground"> · {t('dc.steps.checkpoint')}</span> : null}
      {s.error ? (
        <span className="text-[var(--state-down-text)]">
          {' '}—{s.error_class ? ` [${s.error_class}]` : ''} {s.error}
        </span>
      ) : null}
    </p>
  );
}

// OrderStepList 逐主机全步列表（部署中心行展开/任务详情共用形态）。
export function OrderStepList({ hosts }: { hosts: OrderHostSummaryOut[] }) {
  return (
    <div className="space-y-3">
      {hosts.map((h) => (
        <div key={h.host_id}>
          <p className="mb-1 text-xs">
            <span className="font-medium">{h.host_name}</span>
            <span className="text-muted-foreground"> {h.mgmt_ip}</span>{' '}
            <StepStatusBadge status={h.status} />
            {h.failure_msg ? <span className="text-[var(--state-down-text)]"> — {h.failure_msg}</span> : null}
          </p>
          <div className="space-y-0.5 pl-2">
            {(h.steps ?? []).map((s) => <StepLine key={s.seq} s={s} />)}
          </div>
        </div>
      ))}
    </div>
  );
}

// OrderStepSummaryLine 紧凑汇总（集群组行内）：逐主机步数计数＋失败步定位与错误摘要。
export function OrderStepSummaryLine({ hosts }: { hosts: OrderHostSummaryOut[] }) {
  const { t } = useI18n();
  const failed = firstFailedStep(hosts);
  return (
    <div className="space-y-0.5 text-xs">
      {hosts.map((h) => {
        const counts = h.step_counts ?? {};
        const txt = Object.entries(counts).filter(([, n]) => n > 0).map(([k, n]) => `${k}=${n}`).join(' ');
        return (
          <p key={h.host_id} className="text-muted-foreground">
            {h.host_name}: {txt || '—'}
            {h.failure_msg ? <span className="text-[var(--state-down-text)]"> — {h.failure_msg}</span> : null}
          </p>
        );
      })}
      {failed && (
        <p className="text-[var(--state-down-text)]">
          {t('dc.steps.failedStep', { seq: failed.step.seq, action: failed.step.action })}
          {failed.step.error ? ` — ${failed.step.error}` : ''}
        </p>
      )}
    </div>
  );
}

// ResumeOrderControl 失败步重试入口：仅 failed/partial_failed 出；点击先拉详情定位
// 首个失败步 → 内联确认（说明续跑起点）→ 调 resume → 回调刷新。终态成功/在跑不出。
export function ResumeOrderControl({ order, canWrite, onResumed }: {
  order: DeployOrderOut;
  canWrite: boolean;
  onResumed?: () => void;
}) {
  const { t } = useI18n();
  const [phase, setPhase] = useState<'idle' | 'confirm' | 'busy' | 'done'>('idle');
  const [failInfo, setFailInfo] = useState<{ host: string; seq: number; action: string } | null>(null);
  const [err, setErr] = useState<string | null>(null);

  if (!canWrite || (order.status !== 'failed' && order.status !== 'partial_failed')) return null;

  const prepare = async () => {
    setErr(null);
    try {
      const d = await getDeployOrder(order.id);
      const f = resumePoint(d.data.hosts ?? []);
      if (!f) {
        setErr(t('dc.resume.none'));
        return;
      }
      setFailInfo({ host: f.host.host_name, seq: f.step.seq, action: f.step.action });
      setPhase('confirm');
    } catch (e) {
      setErr(e instanceof ApiRequestError ? e.message : String(e));
    }
  };

  const doResume = async () => {
    setPhase('busy');
    setErr(null);
    try {
      await resumeDeployOrder(order.id);
      setPhase('done');
      onResumed?.();
    } catch (e) {
      setPhase('confirm');
      setErr(t('dc.resume.fail', { m: e instanceof ApiRequestError ? e.message : String(e) }));
    }
  };

  if (phase === 'done') {
    return <span className="text-xs text-[var(--state-ok-text)]">{t('dc.resume.done', { id: order.id })}</span>;
  }
  if (phase === 'confirm' && failInfo) {
    return (
      <span className="block space-y-2">
        <Alert>
          <AlertDescription className="text-xs">
            {t('dc.resume.confirm', { seq: failInfo.seq, action: failInfo.action, host: failInfo.host })}
          </AlertDescription>
        </Alert>
        {err && <span className="block text-xs text-[var(--state-down-text)]">{err}</span>}
        <span className="flex gap-2">
          <Button size="sm" onClick={doResume}>
            <RotateCcw /> {t('dc.resume.confirmBtn')}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => setPhase('idle')}>{t('dc.cancel')}</Button>
        </span>
      </span>
    );
  }
  return (
    <span className="block space-y-1">
      <Button variant="outline" size="sm" disabled={phase === 'busy'} onClick={prepare}>
        <RotateCcw /> {t('dc.resume')}
      </Button>
      {err && <span className="block text-xs text-[var(--state-down-text)]">{err}</span>}
    </span>
  );
}

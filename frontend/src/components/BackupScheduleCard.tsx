// 计划备份与备份目录卡（件7，2026-11-25 总包收回）：自带状态，挂在设置页「平台备份与恢复」区。
// 数据来自 GET/PUT /api/backup-schedule（lib/backupApi.ts）；口径与主设置页一致：仅 admin 可改。
import { useCallback, useEffect, useState } from 'react';
import { CalendarClock, Minus, Plus, Save } from 'lucide-react';
import { ApiRequestError, fmtTime } from '../api/client';
import { getBackupSchedule, saveBackupSchedule, type BackupScheduleLimits, type BackupScheduleStatus } from '../lib/backupApi';
import { backupToneClass, bootRestoreMeta, clampKeep, intervalOptions, scheduleDirty, scheduleStateMeta, type ScheduleDraft } from '../lib/backupSchedule';
import { useI18n } from '../i18n';
import { InfoTip } from './InfoTip';
import { Alert, AlertDescription } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card';
import { Label } from '@/components/ui/label';

function SegRadio<V extends string>({ value, onChange, options, label, disabled }: {
  value: V;
  onChange: (v: V) => void;
  options: Array<{ value: V; label: string }>;
  label: string;
  disabled?: boolean;
}) {
  return (
    <div className="seg flex-wrap" role="radiogroup" aria-label={label}>
      {options.map((o) => (
        <button key={o.value} type="button" role="radio" aria-checked={value === o.value} disabled={disabled} onClick={() => onChange(o.value)}>
          {o.label}
        </button>
      ))}
    </div>
  );
}

// 紫色 toggle（布尔设置）
function Toggle({ checked, onChange, label, disabled }: { checked: boolean; onChange: (v: boolean) => void; label: string; disabled?: boolean }) {
  return (
    <button type="button" role="switch" aria-checked={checked} aria-label={label} disabled={disabled} className="toggle" onClick={() => onChange(!checked)} />
  );
}

// 步进器（保留份数等整数设置）
function KeepStepper({ value, onChange, min, max, label, disabled }: {
  value: number;
  onChange: (v: number) => void;
  min: number;
  max: number;
  label: string;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="inline-flex h-8 items-center rounded-xl border border-border" role="group" aria-label={label}>
      <button
        type="button"
        aria-label={t('bs.stepperDec', { label })}
        disabled={disabled || value <= min}
        onClick={() => onChange(clampKeep(value - 1, min, max))}
        className="flex size-8 cursor-pointer items-center justify-center text-muted-foreground hover:text-foreground disabled:cursor-not-allowed disabled:opacity-40"
      >
        <Minus className="size-3.5" />
      </button>
      <span className="min-w-10 text-center font-mono text-sm tabular-nums text-foreground">{value}</span>
      <button
        type="button"
        aria-label={t('bs.stepperInc', { label })}
        disabled={disabled || value >= max}
        onClick={() => onChange(clampKeep(value + 1, min, max))}
        className="flex size-8 cursor-pointer items-center justify-center text-muted-foreground hover:text-foreground disabled:cursor-not-allowed disabled:opacity-40"
      >
        <Plus className="size-3.5" />
      </button>
    </div>
  );
}

const DEFAULT_SCHEDULE_LIMITS: BackupScheduleLimits = {
  interval_hours: { min: 1, max: 720 },
  keep_scheduled: { min: 1, max: 100 },
  keep_pre_action: { min: 1, max: 200 },
};


export default function BackupScheduleCard({ isAdmin }: { isAdmin: boolean }) {
  const { t } = useI18n();
  const [schedule, setSchedule] = useState<BackupScheduleStatus | null>(null);
  const [scheduleLimits, setScheduleLimits] = useState<BackupScheduleLimits>(DEFAULT_SCHEDULE_LIMITS);
  const [scheduleError, setScheduleError] = useState<string | null>(null);
  const [schedDraft, setSchedDraft] = useState<ScheduleDraft | null>(null);
  const [schedBusy, setSchedBusy] = useState(false);
  const [notice, setNotice] = useState<string | null>(null);

  const load = useCallback(async () => {
    try {
      const r = await getBackupSchedule();
      setSchedule(r.data);
      setScheduleLimits(r.limits ?? DEFAULT_SCHEDULE_LIMITS);
      setSchedDraft({ ...r.data.settings });
      setScheduleError(null);
    } catch (e) {
      setSchedule(null);
      setSchedDraft(null);
      setScheduleError(e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e));
    }
  }, []);

  useEffect(() => { void load(); }, [load]);

  const doSaveSchedule = async () => {
    if (!schedDraft) return;
    setSchedBusy(true);
    setNotice(null);
    try {
      const r = await saveBackupSchedule(schedDraft);
      setNotice(r.message);
      await load();
    } catch (e) {
      setScheduleError(e instanceof ApiRequestError ? `${e.body.code}: ${e.body.message}` : String(e));
    } finally {
      setSchedBusy(false);
    }
  };

  const schedMeta = scheduleStateMeta(schedule);
  const schedIsDirty = scheduleDirty(schedDraft, schedule?.settings);
  const lastBoot = schedule?.last_boot_restore ?? null;
  const lastBootMeta = bootRestoreMeta(lastBoot?.status);

  return (
    <>
      {notice && (
        <Alert variant="success" className="mb-4">
          <AlertDescription>{notice}</AlertDescription>
        </Alert>
      )}
      <Card className="gap-3 p-5">
        <CardHeader className="flex-row flex-wrap items-center justify-between gap-2 p-0">
          <CardTitle className="flex items-center gap-2 text-sm">
            <CalendarClock className="size-4 text-[var(--accent-text)]" />
            {t('bs.title')}
            <InfoTip label={t('bs.tipLabel')}>{t('bs.tip')}</InfoTip>
          </CardTitle>
          <Badge variant="outline" className={backupToneClass(schedMeta.tone)}>
            {schedMeta.label}
          </Badge>
        </CardHeader>
        <CardContent className="space-y-4 p-0">
          {scheduleError && (
            <Alert variant="destructive">
              <AlertDescription>{scheduleError}</AlertDescription>
            </Alert>
          )}
          {schedule && schedDraft ? (
            <>
              <div className="grid gap-4 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <Label className="text-xs">{t('bs.schedToggle')}</Label>
                  <div className="flex h-8 items-center gap-2">
                    <Toggle
                      label={t('bs.schedToggle')}
                      checked={schedDraft.enabled}
                      disabled={!isAdmin || schedBusy}
                      onChange={(v) => setSchedDraft({ ...schedDraft, enabled: v })}
                    />
                    <span className="text-xs text-muted-foreground">{schedDraft.enabled ? t('bs.enabled') : t('bs.disabled')}</span>
                  </div>
                </div>
                <div className="space-y-1.5">
                  <Label className="text-xs">{t('bs.keepScheduled')}</Label>
                  <KeepStepper
                    label={t('bs.keepScheduled')}
                    value={schedDraft.keep_scheduled}
                    min={scheduleLimits.keep_scheduled.min}
                    max={scheduleLimits.keep_scheduled.max}
                    disabled={!isAdmin || schedBusy}
                    onChange={(v) => setSchedDraft({ ...schedDraft, keep_scheduled: v })}
                  />
                </div>
                <div className="space-y-1.5 sm:col-span-2">
                  <Label className="text-xs">{t('bs.interval')}</Label>
                  <SegRadio
                    label={t('bs.interval')}
                    value={String(schedDraft.interval_hours)}
                    onChange={(v) => setSchedDraft({ ...schedDraft, interval_hours: Number(v) })}
                    options={intervalOptions(schedDraft.interval_hours)}
                    disabled={!isAdmin || schedBusy}
                  />
                </div>
                <div className="space-y-1.5">
                  <Label className="text-xs">{t('bs.preActionToggle')}</Label>
                  <div className="flex h-8 items-center gap-2">
                    <Toggle
                      label={t('bs.preActionToggle')}
                      checked={schedDraft.pre_action_enabled}
                      disabled={!isAdmin || schedBusy}
                      onChange={(v) => setSchedDraft({ ...schedDraft, pre_action_enabled: v })}
                    />
                    <span className="text-xs text-muted-foreground">{schedDraft.pre_action_enabled ? t('bs.enabled') : t('bs.disabled')}</span>
                  </div>
                </div>
                <div className="space-y-1.5">
                  <Label className="text-xs">{t('bs.keepPreAction')}</Label>
                  <KeepStepper
                    label={t('bs.keepPreAction')}
                    value={schedDraft.keep_pre_action}
                    min={scheduleLimits.keep_pre_action.min}
                    max={scheduleLimits.keep_pre_action.max}
                    disabled={!isAdmin || schedBusy}
                    onChange={(v) => setSchedDraft({ ...schedDraft, keep_pre_action: v })}
                  />
                </div>
              </div>

              <div className="grid gap-x-6 gap-y-1.5 text-xs sm:grid-cols-2">
                <div>
                  <span className="text-muted-foreground">{t('bs.nextRun')}</span>
                  <span className="font-mono text-foreground tabular-nums">
                    {schedule.next_run_at ? fmtTime(schedule.next_run_at) : '—'}
                  </span>
                  {!schedule.next_run_at && (
                    <span className="text-muted-foreground">
                      {t('bs.nextRunNote', { reason: schedule.settings.enabled ? t('bs.schedNotRunning') : t('bs.stopped') })}
                    </span>
                  )}
                </div>
                <div>
                  <span className="text-muted-foreground">{t('bs.lastRun')}</span>
                  <span className="font-mono text-foreground tabular-nums">
                    {schedule.last_scheduled_at ? fmtTime(schedule.last_scheduled_at) : '—'}
                  </span>
                </div>
                <div>
                  <span className="text-muted-foreground">{t('bs.counts')}</span>
                  <span className="text-foreground tabular-nums">
                    {schedule.scheduled_count} / {schedule.pre_action_count}
                  </span>
                </div>
                <div>
                  <span className="text-muted-foreground">{t('bs.source')}</span>
                  <span className="text-foreground">
                    {schedule.source === 'db'
                      ? t('bs.sourceSaved', { by: schedule.updated_by || '—', t: fmtTime(schedule.updated_at) })
                      : t('bs.sourceDefault')}
                  </span>
                </div>
                <div className="sm:col-span-2">
                  <span className="text-muted-foreground">{t('bs.rootDir')}</span>
                  <code className="break-all text-foreground">{schedule.backups_root || '—'}</code>{' '}
                  <Badge
                    variant="outline"
                    className={backupToneClass(schedule.root_writable ? 'ok' : 'down')}
                  >
                    {schedule.root_writable ? t('bs.writable') : t('bs.notWritable')}
                  </Badge>
                </div>
                <div className="sm:col-span-2">
                  <span className="text-muted-foreground">{t('bs.dbPath')}</span>
                  <code className="break-all text-foreground">{schedule.db_path || '—'}</code>
                </div>
              </div>

              {schedule.root_error && (
                <Alert variant="destructive">
                  <AlertDescription>{t('bs.rootError', { err: schedule.root_error })}</AlertDescription>
                </Alert>
              )}
              {schedule.last_error && (
                <Alert variant="destructive">
                  <AlertDescription>
                    {t('bs.lastError', { t: fmtTime(schedule.last_error_at), err: schedule.last_error })}
                  </AlertDescription>
                </Alert>
              )}
              {lastBoot && (
                <div className="flex flex-wrap items-center gap-2 text-xs">
                  <span className="text-muted-foreground">{t('bs.lastBoot')}</span>
                  <Badge variant="outline" className={backupToneClass(lastBootMeta.tone)}>
                    {lastBootMeta.label}
                  </Badge>
                  <span className="text-foreground">
                    {t('bs.bootRef', { id: lastBoot.marker?.backup_id ?? '—', t: fmtTime(lastBoot.finished_at) })}
                  </span>
                  {lastBoot.error && <span className="text-[var(--state-down-text)]">{lastBoot.error}</span>}
                </div>
              )}
              {isAdmin && (
                <div className="flex items-center gap-2">
                  <Button size="sm" disabled={schedBusy || !schedIsDirty} onClick={() => void doSaveSchedule()}>
                    <Save className="size-3.5" />
                    {schedBusy ? t('bs.saving') : t('bs.saveBtn')}
                  </Button>
                  {schedIsDirty && (
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={schedBusy}
                      onClick={() => setSchedDraft({ ...schedule.settings })}
                    >
                      {t('bs.revertBtn')}
                    </Button>
                  )}
                </div>
              )}
            </>
          ) : (
            !scheduleError && <p className="text-xs text-muted-foreground">{t('bs.loading')}</p>
          )}
        </CardContent>
      </Card>
    </>
  );
}

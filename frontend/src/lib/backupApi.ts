// 件7 平台自身备份：计划备份调度 / 一键恢复 / 撤销恢复 的前端接口（不改 api/client.ts，复用其导出的请求封装）。
import { libT } from '../i18n/libt';

import { ApiRequestError, del, postJSON, putJSON, type ApiError, type BackupRow, type RestorePlanOut } from '../api/client';
import type { ScheduleDraft } from './backupSchedule';

// client.ts 的 request 未导出：GET 在此按同一错误口径（{code,message,details}）实现。
async function getJSON<T>(path: string): Promise<T> {
  const resp = await fetch(path);
  const text = await resp.text();
  let body: unknown = null;
  try {
    body = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiRequestError(resp.status, { code: 'bad_json', message: libT('api.err.badJson', { s: resp.status }) });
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

export type BackupScheduleSettings = ScheduleDraft;

/** GET /api/backups 行：件7 起大动作前备份带触发原因（client.ts 的 BackupRow 未含该字段，此处补充）。 */
export type BackupRowWithReason = BackupRow & { reason?: string };

export interface BootRestoreMarker {
  backup_id: number;
  backup_file: string;
  sha256: string;
  db_path: string;
  mib_archive?: string;
  mib_sha256?: string;
  mibs_root: string;
  pre_restore_backup_id: number;
  pre_restore_backup_file: string;
  armed_by: string;
  armed_at: number;
}

export interface BootRestoreResult {
  marker: BootRestoreMarker;
  status: 'applied' | 'already_swapped' | 'failed' | string;
  error?: string;
  swap_copy?: string;
  mib_restored: boolean;
  finished_at: number;
}

export interface BackupScheduleStatus {
  settings: BackupScheduleSettings;
  source: 'db' | 'config_default' | string;
  updated_by?: string;
  updated_at?: number;
  scheduler_running: boolean;
  next_run_at: number | null;
  last_scheduled_at: number | null;
  scheduled_count: number;
  pre_action_count: number;
  last_error?: string;
  last_error_at?: number | null;
  backups_root: string;
  root_writable: boolean;
  root_error?: string;
  db_path: string;
  self_restart_enabled: boolean;
  boot_restore_pending: BootRestoreMarker | null;
  last_boot_restore: BootRestoreResult | null;
}

export interface BackupScheduleLimits {
  interval_hours: { min: number; max: number };
  keep_scheduled: { min: number; max: number };
  keep_pre_action: { min: number; max: number };
}

export interface BackupScheduleOut {
  data: BackupScheduleStatus;
  limits?: BackupScheduleLimits;
  generated_at: number;
}

export interface OneClickRestorePlanOut extends RestorePlanOut {
  one_click_mode: string;
  boot_marker: string;
  restart_requested: boolean;
  restart_scheduled: boolean;
  restart_note: string;
}

export function getBackupSchedule(): Promise<BackupScheduleOut> {
  return getJSON('/api/backup-schedule');
}

export function saveBackupSchedule(
  patch: Partial<BackupScheduleSettings>,
): Promise<{ data: BackupScheduleStatus; message: string; generated_at: number }> {
  return putJSON('/api/backup-schedule', patch);
}

export function restoreBackupOnBoot(
  id: number,
  restartNow: boolean,
): Promise<{ data: OneClickRestorePlanOut; message: string; generated_at: number }> {
  return postJSON(`/api/backups/${id}/restore-on-boot`, { restart_now: restartNow });
}

export function disarmRestore(): Promise<{ data: { disarmed: unknown }; message: string; generated_at: number }> {
  return del('/api/backup-restore/pending');
}

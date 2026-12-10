// 件13 实例状态复探：前端接口（不改 api/client.ts，复用其导出的请求封装与错误类型）。
import { libT } from '../i18n/libt';

import { ApiRequestError, postJSON, type ApiError } from '../api/client';
import type { ReconcileStateRow } from './reconcileStatus';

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

export interface ReconcileRunRow {
  id: number;
  trigger: 'schedule' | 'manual' | string;
  actor: string;
  host_id: number | null;
  started_at: number;
  finished_at: number;
  total: number;
  mismatched: number;
  flipped: number;
  unknown: number;
  skipped: number;
  note?: string;
}

export interface ReconcileLastOut {
  data: { run: ReconcileRunRow | null; states: ReconcileStateRow[]; interval_sec: number };
  data_time: number | null;
  generated_at: number;
}

export interface ReconcileResultRow extends ReconcileStateRow {
  host_name: string;
  instance_name: string;
  flipped: boolean;
  skipped: boolean;
  skip_note?: string;
}

export interface ReconcileRunOut {
  data: {
    run_id: number;
    trigger: string;
    host_id: number | null;
    started_at: number;
    finished_at: number;
    total: number;
    mismatched: number;
    flipped: number;
    unknown: number;
    skipped: number;
    results: ReconcileResultRow[];
    note?: string;
  };
  generated_at: number;
}

/** GET /api/reconcile/last（hostId 省略=全量）。 */
export function getReconcileLast(hostId?: number): Promise<ReconcileLastOut> {
  return getJSON(`/api/reconcile/last${hostId ? `?host_id=${hostId}` : ''}`);
}

/** POST /api/reconcile/run：手动触发一轮（hostId 省略=全量）。 */
export function runReconcile(hostId?: number): Promise<ReconcileRunOut> {
  return postJSON('/api/reconcile/run', hostId ? { host_id: hostId } : {});
}

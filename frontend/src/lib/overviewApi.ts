// 件3 平台总览接口（GET /api/overview）：类型与请求函数。
// 每块独立 available；available=false 时 data=null + reason（数据源不可读），前端显示「未知」灰，禁补 0。
import { libT } from '../i18n/libt';

import { ApiRequestError, type ApiError } from '../api/client';

export interface OverviewHealth {
  ok: number;
  warn: number;
  down: number;
  unknown: number;
  grey: number;
  no_record: number;
  computed_at: number | null;
}

export interface OverviewBlock<T> {
  available: boolean;
  reason?: string;
  health_available?: boolean;
  health_reason?: string;
  data_time: number | null;
  data: T | null;
}

export interface OverviewHostsData {
  total: number;
  demo: number;
  health: OverviewHealth | null;
  docker: Record<string, number>;
}

export interface OverviewAgentsData {
  total: number;
  online: number;
  late: number;
  offline: number;
  not_installed: number;
  other: number;
  demo: number;
}

export interface OverviewComponentsData {
  registered: number;
  instances: number;
  demo_instances: number;
  status: Record<string, number>;
  health: OverviewHealth | null;
}

export interface OverviewDevicesData {
  total: number;
  demo: number;
  probe: Record<string, number>;
  health: OverviewHealth | null;
}

export interface OverviewConfigData {
  total: number;
  demo: number;
  drift: Record<string, number>;
}

export interface OverviewOrderItem {
  id: number;
  task_id: number | null;
  order_type: string;
  status: string;
  host_ids: number[];
  host_names: string[];
  component_keys: string[];
  created_at: number;
  started_at: number | null;
  finished_at: number | null;
  demo: boolean;
}

export interface OverviewOrdersData {
  limit: number;
  items: OverviewOrderItem[];
}

export interface OverviewAnomaly {
  source: 'event' | 'task';
  id: number;
  severity: string;
  kind: string;
  title: string;
  detail?: string;
  origin?: string;
  at: number;
  ref_type?: string;
  ref_id?: number | null;
  task_id?: number | null;
}

export interface OverviewSourceState {
  available: boolean;
  reason?: string;
}

export interface OverviewAnomaliesData {
  limit: number;
  partial: boolean;
  sources: Record<string, OverviewSourceState>;
  items: OverviewAnomaly[];
}

export interface OverviewData {
  demo_seeded: boolean;
  hosts: OverviewBlock<OverviewHostsData>;
  agents: OverviewBlock<OverviewAgentsData>;
  components: OverviewBlock<OverviewComponentsData>;
  devices: OverviewBlock<OverviewDevicesData>;
  config_drift: OverviewBlock<OverviewConfigData>;
  recent_orders: OverviewBlock<OverviewOrdersData>;
  recent_anomalies: OverviewBlock<OverviewAnomaliesData>;
}

export interface OverviewOut {
  data: OverviewData;
  generated_at: number;
  data_time: number | null;
}

// client.ts 的 request 未导出：此处按同一错误结构（ApiRequestError {code, message, details}）实现只读 GET。
export async function getOverview(limit = 10): Promise<OverviewOut> {
  const resp = await fetch(`/api/overview?limit=${encodeURIComponent(String(limit))}`);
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
  return body as OverviewOut;
}

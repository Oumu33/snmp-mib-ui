// 组件列表页健康核实纯逻辑：解析探活端点路径、规范化状态（未知/未核实/无实例绝不标绿）、汇总核实统计。
// 双语（ 件一·7； 面3/面6 入字典）：用户可见 label/detail/tooltip 走字典键（ch.*）经 libT 渲染期取词（缺省中文，断言不变）。
import type { ComponentHealthResultOut, ComponentOut } from '../api/client';
import { libT } from '../i18n/libt.ts';
import { isDesignExtensionEntry, type ComponentTableRow } from './componentsFilter.ts';

export type ComponentHealthUiState = 'checking' | 'healthy' | 'unhealthy' | 'unknown' | 'unsupported';

export interface ComponentHealthView {
  state: ComponentHealthUiState;
  label: string;
  probePath: string | null;
  detail: string;
  tooltip: string;
  verified: boolean;
}

/**
 * 解析组件定义的可探测 HTTP 端点路径（如 /health、/ready、/-/healthy、/-/ready、/api/health、/metrics）。
 * 设计扩展条目与 process / none 类无 HTTP 端点的组件返回 null。
 */
export function resolveComponentProbePath(row: ComponentTableRow): string | null {
  if (isDesignExtensionEntry(row)) return null;
  const hp = row.health_probe;
  if (!hp || hp.type === 'process' || hp.type === 'none') return null;
  const raw = (hp.endpoint ?? '').trim();
  if (raw) return raw.startsWith('/') ? raw : `/${raw}`;
  return hp.type === 'metrics_up' ? '/metrics' : '/health';
}

export function collectVerifiableComponentKeys(rows: ComponentTableRow[]): string[] {
  return rows.filter((r): r is ComponentOut => !isDesignExtensionEntry(r)).map((r) => r.key);
}

export function normalizeComponentHealthView(
  row: ComponentTableRow,
  result: ComponentHealthResultOut | undefined,
  isChecking: boolean,
): ComponentHealthView {
  const probePath = resolveComponentProbePath(row);

  if (isDesignExtensionEntry(row)) {
    return {
      state: 'unsupported',
      label: libT('ch.state.notInLib'),
      probePath: null,
      detail: libT('ch.state.designExt'),
      tooltip: libT('ch.tooltip.noProbe'),
      verified: false,
    };
  }

  if (isChecking) {
    return {
      state: 'checking',
      label: libT('ch.state.checking'),
      probePath,
      detail: probePath ? `GET ${probePath}` : libT('ch.state.pending'),
      tooltip: probePath ? libT('ch.tooltip.probing', { p: probePath }) : libT('ch.tooltip.verifying'),
      verified: false,
    };
  }

  if (!probePath && (!result || result.status === 'unsupported')) {
    const typeLabel = row.health_probe?.type === 'process'
      ? libT('ch.state.processProbe')
      : libT('ch.state.noHttp');
    const note = result?.message
      || row.health_probe?.note
      || (row.health_probe?.type === 'process'
        ? libT('ch.note.processNoEndpoint')
        : libT('ch.note.noHttpNoEndpoint'));
    return {
      state: 'unsupported',
      label: libT('ch.state.noHttp'),
      probePath: null,
      detail: typeLabel,
      tooltip: note,
      verified: Boolean(result),
    };
  }

  if (!result) {
    return {
      state: 'unknown',
      label: libT('ch.state.pendingVerify'),
      probePath,
      detail: probePath ?? '—',
      tooltip: probePath
        ? libT('ch.tooltip.pendingProbe', { p: probePath })
        : libT('ch.tooltip.pending'),
      verified: false,
    };
  }

  if (result.status === 'healthy') {
    const codePart = result.http_code != null ? `${result.http_code}` : '200';
    const latPart = result.latency_ms != null ? `${result.latency_ms}ms` : '';
    const detail = [codePart, latPart].filter(Boolean).join(' · ');
    return {
      state: 'healthy',
      label: libT('ch.state.healthy'),
      probePath: result.endpoint_path || probePath,
      detail,
      tooltip: `${result.message}${result.target_url ? libT('ch.tooltip.urlWrap', { u: result.target_url }) : ''}`,
      verified: true,
    };
  }

  if (result.status === 'unhealthy') {
    const codePart = result.http_code != null ? `HTTP ${result.http_code}` : libT('ch.state.unreachable');
    return {
      state: 'unhealthy',
      label: libT('ch.state.unhealthy'),
      probePath: result.endpoint_path || probePath,
      detail: codePart,
      tooltip: `${result.message}${result.target_url ? libT('ch.tooltip.urlWrap', { u: result.target_url }) : ''}`,
      verified: true,
    };
  }

  if (result.status === 'unsupported') {
    return {
      state: 'unsupported',
      label: libT('ch.state.noHttp'),
      probePath: null,
      detail: result.probe_type || libT('ch.state.na'),
      tooltip: result.message || libT('ch.tooltip.noHttpProbe'),
      verified: true,
    };
  }

  // unknown（例如暂无部署实例，严禁涂绿或标「正常」）
  return {
    state: 'unknown',
    label: libT('ch.state.noInstances'),
    probePath: result.endpoint_path || probePath,
    detail: probePath ?? libT('ch.state.notProbed'),
    tooltip: result.message || libT('ch.tooltip.noInstances'),
    verified: true,
  };
}

export interface ComponentHealthSummary {
  total: number;
  healthy: number;
  unhealthy: number;
  unknown: number;
  unsupported: number;
}

export function summarizeComponentHealth(
  rows: ComponentTableRow[],
  resultsByKey: Record<string, ComponentHealthResultOut>,
): ComponentHealthSummary {
  const summary: ComponentHealthSummary = {
    total: 0,
    healthy: 0,
    unhealthy: 0,
    unknown: 0,
    unsupported: 0,
  };
  for (const row of rows) {
    if (isDesignExtensionEntry(row)) continue;
    const res = resultsByKey[row.key];
    if (!res) continue;
    summary.total += 1;
    if (res.status === 'healthy') summary.healthy += 1;
    else if (res.status === 'unhealthy') summary.unhealthy += 1;
    else if (res.status === 'unsupported') summary.unsupported += 1;
    else summary.unknown += 1;
  }
  return summary;
}

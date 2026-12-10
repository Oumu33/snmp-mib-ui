import type { ComponentOut, EndpointResolvedRow, PortEntryOut } from '../api/client';
import { tr } from '../i18n/tr.ts';
import type { ComponentTableRow } from './componentsFilter.ts';

export interface ComponentConfigFileItem {
  name: string;
  format: string;
  relativePath: string;
  fromScanOnly: boolean;
}

export interface ComposeReferenceItem {
  raw: string;
  file: string;
  service: string;
  kind: 'primary' | 'companion';
}

export interface PortExposureSummary {
  declaredPorts: PortEntryOut[];
  activeEndpoints: EndpointResolvedRow[];
}

function normalizeConfigDir(dir: string | undefined): string {
  return (dir ?? '').trim().replace(/\/+$/, '');
}

function inferFormatFromFileName(name: string): string {
  const lower = name.toLowerCase();
  if (lower.endsWith('.yml') || lower.endsWith('.yaml')) return 'yaml';
  if (lower.endsWith('.alloy')) return 'alloy';
  if (lower.endsWith('.conf')) return 'conf';
  if (lower.endsWith('.json')) return 'json';
  if (lower.endsWith('.toml')) return 'toml';
  return '—';
}

export function buildConfigFileItems(
  component: Pick<ComponentOut, 'config_files' | 'scan_evidence'> | null | undefined,
): ComponentConfigFileItem[] {
  if (!component) return [];
  const dir = normalizeConfigDir(component.scan_evidence?.config_dir);
  const byName = new Map<string, ComponentConfigFileItem>();

  for (const f of component.config_files ?? []) {
    const name = (f.name ?? '').trim();
    if (!name) continue;
    byName.set(name, {
      name,
      format: (f.format ?? '').trim() || inferFormatFromFileName(name),
      relativePath: dir ? `${dir}/${name}` : name,
      fromScanOnly: false,
    });
  }

  for (const rawName of component.scan_evidence?.files ?? []) {
    const name = rawName.trim();
    if (!name || byName.has(name)) continue;
    byName.set(name, {
      name,
      format: inferFormatFromFileName(name),
      relativePath: dir ? `${dir}/${name}` : name,
      fromScanOnly: true,
    });
  }

  return Array.from(byName.values());
}

export function parseComposeRef(rawRef: string, kind: 'primary' | 'companion'): ComposeReferenceItem {
  const raw = rawRef.trim();
  const hashIdx = raw.indexOf('#');
  if (hashIdx < 0) {
    return { raw, file: raw, service: '', kind };
  }
  return {
    raw,
    file: raw.slice(0, hashIdx),
    service: raw.slice(hashIdx + 1),
    kind,
  };
}

export function buildComposeReferenceItems(
  component: Pick<ComponentOut, 'scan_evidence'> | null | undefined,
): ComposeReferenceItem[] {
  if (!component?.scan_evidence) return [];
  const items: ComposeReferenceItem[] = [];
  const seen = new Set<string>();

  for (const ref of component.scan_evidence.primary_compose_refs ?? []) {
    const trimmed = ref.trim();
    if (!trimmed) continue;
    const key = `primary:${trimmed}`;
    if (seen.has(key)) continue;
    seen.add(key);
    items.push(parseComposeRef(trimmed, 'primary'));
  }

  for (const ref of component.scan_evidence.companion_compose_refs ?? []) {
    const trimmed = ref.trim();
    if (!trimmed) continue;
    const key = `companion:${trimmed}`;
    if (seen.has(key)) continue;
    seen.add(key);
    items.push(parseComposeRef(trimmed, 'companion'));
  }

  return items;
}

export function buildPortExposureSummary(
  row: ComponentTableRow | null | undefined,
  component: ComponentOut | null | undefined,
  endpoints: EndpointResolvedRow[],
): PortExposureSummary {
  const key = component?.key ?? row?.key ?? '';
  const declaredPorts = component?.ports ?? (row && 'ports' in row ? row.ports : []) ?? [];
  const activeEndpoints = key
    ? endpoints.filter((ep) => ep.component_key === key)
    : [];
  return { declaredPorts, activeEndpoints };
}

export function endpointSourceLabel(source: EndpointResolvedRow['source'] | string): string {
  if (source === 'overridden') return tr('主机覆盖', 'Host override');
  if (source === 'overridden_deploy') return tr('部署覆盖', 'Deploy override');
  if (source === 'derived') return tr('默认端点，随实例派生', 'Default endpoint, derived per instance');
  return source || tr('未知', 'Unknown');
}

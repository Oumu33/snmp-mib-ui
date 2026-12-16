// API 客户端：类型从 DESIGN.md §4 契约长出（禁满屏 any，SPEC 5.4）。
// 统一错误结构 {code, message, details}；出参含 generated_at / data_time。
// 认证：redesign 第二阶段已移除前端登录（无登录页、无令牌存储、无 Authorization 注入、无 401 跳登录）；
// 鉴权放开由后端另行处理。API 路径与请求体形状保持原样。

import { libT } from '../i18n/libt';

export interface ApiError {
  code: string;
  message: string;
  details?: unknown;
}

export class ApiRequestError extends Error {
  status: number;
  body: ApiError;
  constructor(status: number, body: ApiError) {
    super(body.message || `HTTP ${status}`);
    this.status = status;
    this.body = body;
  }
}

//  高危口二次确认码：操作者在系统设置页填写、只存 sessionStorage
// （关页即清），高危口请求自动带头 X-Mibui-Confirm-Code。后端免登录模式下
// 无此头的高危调用一律 403（danger_confirm_required）。
const DANGER_CODE_KEY = 'mibui.dangerCode';

export function getDangerCode(): string {
  try {
    return sessionStorage.getItem(DANGER_CODE_KEY) ?? '';
  } catch {
    return '';
  }
}

export function setDangerCode(code: string): void {
  try {
    if (code) sessionStorage.setItem(DANGER_CODE_KEY, code);
    else sessionStorage.removeItem(DANGER_CODE_KEY);
  } catch {
    /* 存储不可用时静默：高危调用会被后端闸拦下并给出提示 */
  }
}

// 与后端 isDangerPath 同口径的高危面（退役/回滚/恢复类写口）。
function isDangerRequest(path: string, method: string): boolean {
  const p = path.split('?')[0];
  if (method === 'POST') {
    if (p === '/api/hosts/batch-retire' || p === '/api/component-instances/batch-retire' || p === '/api/deploy-orders/retire' || p === '/api/agent-orders') return true;
  }
  const seg = p.split('/').filter(Boolean);
  if (seg.length === 3 && seg[0] === 'api' && seg[1] === 'hosts' && method === 'DELETE') return true;
  if (seg.length === 5 && seg[0] === 'api' && seg[1] === 'devices' && seg[3] === 'ssh-snmp' && seg[4] === 'execute') return method === 'POST';
  if (seg.length !== 4 || seg[0] !== 'api') return false;
  if (seg[1] === 'deploy-orders') return method === 'POST' && seg[3] === 'rollback';
  if (seg[1] === 'cluster-deploy-groups') return method === 'POST' && (seg[3] === 'rollback' || seg[3] === 'upgrade-rollback' || seg[3] === 'upgrade');
  if (seg[1] === 'config-versions') return method === 'POST' && seg[3] === 'rollback';
  if (seg[1] === 'backups') return method === 'POST' && (seg[3] === 'restore' || seg[3] === 'restore-on-boot');
  return false;
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const headers = new Headers(init?.headers);
  const method = (init?.method ?? 'GET').toUpperCase();
  if (isDangerRequest(path, method)) {
    const code = getDangerCode();
    if (code) headers.set('X-Mibui-Confirm-Code', code);
  }
  // GET 遇 502/503（后端重启窗口代理回 HTML）自动重试，不整页空白。
  let resp = await fetch(path, { ...init, headers });
  for (let attempt = 0; method === 'GET' && (resp.status === 502 || resp.status === 503) && attempt < 3; attempt++) {
    await new Promise((r) => setTimeout(r, 800 * (attempt + 1)));
    resp = await fetch(path, { ...init, headers });
  }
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

export function postJSON<T>(path: string, payload: unknown): Promise<T> {
  return request<T>(path, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

export function putJSON<T>(path: string, payload: unknown): Promise<T> {
  return request<T>(path, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

export function del<T>(path: string): Promise<T> {
  return request<T>(path, { method: 'DELETE' });
}

// ---- 认证与账号契约（B1/B2，WP-02）----

export interface CurrentUserOut {
  id: number;
  username: string;
  role: 'admin' | 'operator' | 'viewer';
  status: string;
  last_login_at?: number | null;
}

export interface MeOut { data: CurrentUserOut; generated_at: number }

export function getMe(): Promise<MeOut> {
  return request<MeOut>('/api/auth/me');
}

// 用户管理（admin）
export interface UserOut {
  id: number;
  username: string;
  role: 'admin' | 'operator' | 'viewer';
  status: string;
  last_login_at: number | null;
  created_at: number;
  updated_at: number;
}

export interface UserListOut { data: UserOut[]; page: number; page_size: number; total: number; generated_at: number; note?: string }

export function listUsers(query = ''): Promise<UserListOut> {
  return request<UserListOut>(`/api/users${query ? `?${query}` : ''}`);
}

export function createUser(username: string, password: string, role: string): Promise<{ data: UserOut }> {
  return postJSON('/api/users', { username, password, role });
}

export function updateUser(id: number, patch: { role?: string; password?: string; status?: string }): Promise<{ data: string }> {
  return putJSON(`/api/users/${id}`, patch);
}

export function disableUser(id: number): Promise<{ data: { id: number; status: string }; note?: string }> {
  return del(`/api/users/${id}`);
}

// setup 状态（首启向导 T5；两步未完时业务 API 一律 403 setup_required）
export interface SetupStatusOut {
  setup_required: boolean;
  master_key_done: boolean;
  admin_needed: boolean;
  master_key_fingerprint?: string | null;
  generated_at: number;
}

export function getSetupStatus(): Promise<SetupStatusOut> {
  return request<SetupStatusOut>('/api/setup/status');
}

export interface PlatformHealthOut {
  status: string;
  schema_version: number;
  seed_checksum?: string;
  seed_loaded?: boolean;
  demo_seeded?: boolean;
  generated_at: number;
  data_time?: number | null;
}

export function getPlatformHealth(): Promise<PlatformHealthOut> {
  return request<PlatformHealthOut>('/api/health');
}

// ---- 图契约（DESIGN §4.1 #6） ----

export interface LayoutOut { x: number; y: number; collapsed: boolean }

export interface AgentBadgeOut {
  state: 'online' | 'late' | 'offline' | 'not_installed' | 'unknown';
  last_seen_at: number | null;
  note: string;
}

export interface GraphNodeOut {
  id: number;
  kind: 'component_instance' | 'host' | 'device' | 'device_port';
  ref_id: string;
  label: string;
  layer: string;
  host_id: number | null;
  host_name: string;
  state: 'ok' | 'warn' | 'down' | 'unknown' | 'grey';
  state_computed_at: number | null;
  demo: boolean;
  layout: LayoutOut | null;
  agent_badge: AgentBadgeOut | null;
  data_time: number | null;
}

export interface GraphEdgeOut {
  id: number;
  src_node_id: number;
  dst_node_id: number;
  origin: 'config_ref' | 'discovery' | 'deploy';
  relation: string;
  state: string;
  last_seen_at: number | null;
  primary_metric_key: string | null;
  unit: string | null;
  demo: boolean;
}

export interface GraphOut {
  view: string;
  generated_at: number;
  data_time: number | null;
  demo_seeded: boolean;
  demo_note: string;
  available: boolean;
  reason: string;
  scale: { nodes: number; edges: number; node_guard: number; edge_guard: number; overlay_display_max: number; truncated: boolean };
  nodes: GraphNodeOut[];
  edges: GraphEdgeOut[];
}

export type GraphView = 'component' | 'topology' | 'overlay';

export async function getGraph(view: GraphView): Promise<GraphOut> {
  return request<GraphOut>(`/api/graph?view=${encodeURIComponent(view)}`);
}

// ---- 下钻契约（#7/#8） ----

export interface HealthSourceOut {
  state: string; at: number | null; note: string;
  applicable?: boolean; detail?: Record<string, unknown>;
}

export interface NodeDetailOut {
  node: { id: number; kind: string; ref_id: string; label: string; layer: string };
  demo: boolean;
  demo_note?: string;
  generated_at: number;
  health_state: string;
  health_note: string;
  health_sources: Record<string, HealthSourceOut>;
  health_basis?: Record<string, unknown>;
  health_computed_at?: number;
  instance?: {
    id: number; name: string; status: string; data_mode: string;
    expected_version: string; container_name: string; host_name: string;
  };
  component?: {
    key: string; display_name: string; role: string; tier: string;
    optional: number; effect_mode: string; category: string;
  };
  optional_note?: string;
  effect_matrix?: Array<{
    config_kind: string; effect_action: string; effect_mode: string;
    effect_signal: string; verified: number; note: string;
  }>;
  config_targets: Array<{ id: number; file_path: string; format: string; drift_status: string }> | null;
  host?: { id: number; name: string; mgmt_ip: string; status: string; os: string; site: string };
  agent?: AgentBadgeOut;
  instances?: Array<{ id: number; name: string; status: string; data_mode: string; component_key: string }>;
  device?: { id: number; name: string; mgmt_ip: string; vendor: string; model: string; device_type: string; status: string; collect_tier: string; collect_interval_sec: number | null };
}

export interface EdgeDetailOut {
  edge: GraphEdgeOut;
  bindings: Array<{
    id: number; metric_key: string; role: 'primary' | 'aux'; unit: string;
    source_table: string; derived_formula: string; verified: number;
  }>;
  generated_at: number;
  primary_basis: { metric_key?: string; source_table?: string; verified?: number; note: string };
  config_source: unknown;
  config_source_note: string;
  demo: boolean;
  demo_note?: string;
}

export async function getGraphNode(id: number): Promise<NodeDetailOut> {
  return request<NodeDetailOut>(`/api/graph/nodes/${id}`);
}

export async function getGraphEdge(id: number): Promise<EdgeDetailOut> {
  return request<EdgeDetailOut>(`/api/graph/edges/${id}`);
}

// ---- DrillContext（DESIGN §4.3；URL query 承载，store 只做镜像） ----

export interface DrillContext {
  anchor_kind: 'component_instance' | 'host' | 'device' | 'port' | 'edge' | 'alert' | 'topology_node' | null;
  anchor_id: number | null;
  window_preset: '1h' | '6h' | '24h' | '7d' | 'custom';
  from: string | null;
  to: string | null;
}

export function readDrillContext(search: string): DrillContext {
  const q = new URLSearchParams(search);
  const kinds = ['component_instance', 'host', 'device', 'port', 'edge', 'alert', 'topology_node'];
  const kind = q.get('anchor_kind');
  const idRaw = q.get('anchor_id');
  return {
    anchor_kind: kind && kinds.includes(kind) ? (kind as DrillContext['anchor_kind']) : null,
    anchor_id: idRaw && !Number.isNaN(Number(idRaw)) ? Number(idRaw) : null,
    window_preset: (q.get('window_preset') as DrillContext['window_preset']) || '1h',
    from: q.get('from'),
    to: q.get('to'),
  };
}

// ---- 部署计划预览（T8；只到计划生成，建单归 WP-04）----

// 组件可选版本（GET /api/components/:key/versions；VS-2 唯一口径：三处前端只调这一个取可选集——
// 版本库=有据锁定版本（版本号+官方来源+sha256），空集=真无可选）
export interface ComponentVersionOut {
  id: number;
  component_id: number;
  version: string;
  // 官方来源（VS-2 字段口径：官方仓库映射推导 release 页 URL）
  source_url: string;
  // sha256 短指纹（12 位；全值见 image_digest）
  sha256_short: string;
  image_digest: string;
  // 镜像 manifest 摘要锁定（混合部署线 0009 列；空=未锁定镜像——docker 模式置灰原因）
  image_digest_oci: string;
  // 组件镜像引用（；空=该组件真无镜像、仅 systemd——与「有镜像未锁摘要」分开显形）
  image_ref: string;
  digest_pending: number;
  ports: PortEntryOut[] | null;
  depends_on: string[] | null;
  config_templates: unknown;
  effect_mode: string;
  min_agent_version: string;
  // 默认版标记（VS-4：每组件恰一；新锁版不自动抢默认，改默认走组件管理页）
  is_default: number;
  created_at: number;
}

export interface VersionListOut {
  data: ComponentVersionOut[];
  page: number;
  page_size: number;
  total: number;
  // Docker 部署推荐版（H17，后端按全量口径算）：已锁定镜像的最新版；null=暂无锁定版。
  docker_recommended?: { id: number; version: string } | null;
  generated_at: number;
  data_time: number | null;
  note?: string;
}

export function listVersions(key: string): Promise<VersionListOut> {
  return request<VersionListOut>(`/api/components/${encodeURIComponent(key)}/versions?page_size=200`);
}

// 版本号比较/降序排序（H16；TASK-20261124 #4）：实现在 lib/versionSort.ts（供回归测试直接引用），此处原名再导出。
export { compareVersions, sortVersionsDesc } from '../lib/versionSort';

// ---- 官方对照（VS-3；独立接口不混可选项——老平台 github 拉取打法的对照呈现）----

export interface UpstreamReleaseItem {
  tag: string;
  published_at: number;
  url: string;
  locked: boolean;
  locked_version_id: number | null;
}

export interface UpstreamLockedItem {
  version_id: number;
  version: string;
  is_default: number;
  // 官方是否仍有此版：true=已锁对照在；false=已下线（照常可选注「官方已无此版」）；null=对照不可用未知
  in_upstream: boolean | null;
}

export interface UpstreamOut {
  data: {
    component_key: string;
    repo: string;
    available: boolean;
    reason?: string;
    fetched_at: number;
    cached: boolean;
    upstream_versions: UpstreamReleaseItem[];
    locked_versions: UpstreamLockedItem[];
    unlocked_new_count: number;
  };
  generated_at: number;
  note?: string;
}

export function fetchVersionsUpstream(key: string): Promise<UpstreamOut> {
  return request<UpstreamOut>(`/api/components/${encodeURIComponent(key)}/versions/upstream`);
}

// GitHub 官方 release 手动同步：新增未见稳定版为 pending_verify（不覆盖已锁版本）
export interface SyncVersionResult {
  component_key: string;
  repo: string;
  available: boolean;
  reason?: string;
  scanned: number;
  added: number;
  added_versions: string[];
  // ：本轮新增行镜像摘要锁定成功/失败数
  digest_locked?: number;
  digest_failed?: number;
}

export function syncComponentVersions(key: string): Promise<{ data: SyncVersionResult; generated_at: number; note?: string }> {
  return request(`/api/components/${encodeURIComponent(key)}/versions/sync`, { method: 'POST' });
}

// 改默认版（VS-4：组件管理页入口；恰一翻转+审计）
export function setDefaultVersion(key: string, versionId: number): Promise<{ data: ComponentVersionOut; note?: string }> {
  return putJSON(`/api/components/${encodeURIComponent(key)}/versions/default`, { version_id: versionId });
}

// 补登镜像摘要（：到组件镜像仓库实拉 manifest 摘要落行；失败 502 原行不动）
export function lockVersionDigest(key: string, versionId: number): Promise<{ data: ComponentVersionOut; resolved_tag?: string; note?: string }> {
  return postJSON(`/api/components/${encodeURIComponent(key)}/versions/lock-digest`, { version_id: versionId });
}

// 版本入库（VS-3 对照区「入库」动作：版本号+官方来源+sha256 三元组落库——官方 checksums 原值携证据）
export function importComponentVersion(
  key: string,
  p: { version: string; sha256: string; note?: string },
): Promise<{ data: ComponentVersionOut; note?: string }> {
  return postJSON(`/api/components/${encodeURIComponent(key)}/versions/import`, p);
}

// 版本钉定视图（preview version_plan.components / 建单 targets.versions 同构）
export interface VersionPinOut {
  version_id: number;
  version: string;
  image_digest: string;
  digest_pending: number;
}

export interface DeployPlanOut {
  plan_hash: string;
  requested_component_keys: string[];
  resolved_component_keys: string[];
  auto_added: Array<{ key: string; reason: string }>;
  version_plan: { available: boolean; note: string; components?: Record<string, VersionPinOut> };
  digest_pending: boolean;
  hosts: Array<{ id: number; name: string }>;
  matrix: Array<{
    host_id: number;
    host_name: string;
    steps: Array<{ seq: number; component_key: string; effect_mode: string; digest_pending: boolean; version_id?: number; version?: string; image_digest?: string; actions: string[] }>;
  }>;
  notes: string[];
  generated_at: number;
}

export function previewDeployPlan(
  componentKeys: string[],
  versions: Record<string, number>,
  hostIds: number[],
  modes?: { deploy_mode?: 'systemd' | 'docker'; deploy_modes?: Record<string, 'systemd' | 'docker'> },
): Promise<DeployPlanOut> {
  return postJSON('/api/deploy-plans/preview', {
    component_keys: componentKeys, versions, host_ids: hostIds,
    deploy_mode: modes?.deploy_mode, deploy_modes: modes?.deploy_modes,
  });
}

// ---- 部署向导配置步契约（wizardcfg 线 2026-10-31：选完组件与主机展示将要下发的配置文件全文）----
// 同源口径：pinned 项展示的版本即建单 configs 钉定的 config_version_id（同一 config_versions 行，
// 引擎逐字落盘）；编辑只走 WP-06 草稿通道并经 validate，前端不另拼内容。

export interface WizardConfigVersionOut {
  id: number;
  version_no: number;
  origin: string; // generated | edited | imported_from_host | rollback
  status: string; // draft | generated | active | ...
  content: string; // cred:// 引用记法，无凭据明文
  content_hash: string;
  validation_result: unknown;
  validated_at: number | null;
  created_at: number;
}

export interface WizardConfigHostPath { host_id: number; host_name: string; remote_path: string }

// H10 向导配置步右侧功能面板：config-preview 每条 pinned 配置附带的可视化字段（后端已上线）
export type WizardConfigFieldKind = 'nexthop' | 'target' | 'listen' | 'path' | 'param' | 'info';

export interface WizardConfigField {
  id: string;
  kind: WizardConfigFieldKind;
  label: string;
  value: string;
  target_key?: string;
  target_status?: 'in_plan' | 'existing' | 'missing';
  editable: boolean;
  linkable?: boolean;
  link_multi?: boolean;
  link_flag?: boolean;
}

// ---- 组件一键关联（2026-11-25）：nexthop 字段从已部署组件勾选对端 ----
export interface LinkOption {
  instance_id: number;
  component_key: string;
  host_id: number;
  host_name: string;
  endpoint: string;
  rendered_url: string;
  status: string;
  selectable: boolean;
  recommended?: boolean;
  reason?: string;
  // 数据源选项（0027）：datasource_id 非空即数据源行；origin=platform/manual
  datasource_id?: number;
  origin?: string;
  name?: string;
  // 带 source_host_id 查询时，后端按该源主机现行关联给命中项打标（向导第⑥步
  // 默认勾选的唯一依据，QUICK-CONTRACT-ADDENDUM 契约 1；不带参时缺省）。
  selected?: boolean;
}

export interface ComponentLink {
  id: number;
  source_host_id: number;
  source_component_key: string;
  field_id: string;
  target_kind: 'instance' | 'datasource';
  target_datasource_id?: number;
  target_instance_id: number;
  target_host_id: number;
  target_component_key: string;
  target_endpoint: string;
  rendered_url: string;
  status: 'active' | 'stale' | 'broken';
  stale_reason?: string;
  target_name?: string;
  target_host_name?: string;
  current_endpoint?: string;
  target_instance_up: boolean;
}

export function getLinkOptions(
  sourceComponentKey: string,
  fieldId: string,
  sourceHostId?: number,
): Promise<{ data: LinkOption[]; multi: boolean; ds_role?: string }> {
  const sh = sourceHostId != null ? `&source_host_id=${sourceHostId}` : '';
  return request(`/api/component-links/options?source_component_key=${encodeURIComponent(sourceComponentKey)}&field_id=${encodeURIComponent(fieldId)}${sh}`);
}

export function getComponentLinks(sourceHostId: number, sourceComponentKey: string): Promise<{ data: ComponentLink[] }> {
  return request(`/api/component-links?source_host_id=${sourceHostId}&source_component_key=${encodeURIComponent(sourceComponentKey)}`);
}

export function applyComponentLinks(body: {
  source_host_id: number;
  source_component_key: string;
  field_id: string;
  content: string;
  target_instance_ids: number[];
  target_datasource_ids?: number[];
}): Promise<{ content: string; links: ComponentLink[] }> {
  return postJSON('/api/component-links/apply', body);
}

// ---- 数据源（0027 一等实体：手动登记外部已有 + 平台部署自动登记）----
export interface Datasource {
  id: number;
  name: string;
  kind: 'victoriametrics' | 'prometheus' | 'victoria-logs' | 'loki';
  base_url: string;
  write_url: string;
  auth_type: string;
  credential_id?: number;
  note: string;
  origin: 'manual' | 'platform';
  instance_id?: number;
  status: 'unknown' | 'up' | 'down';
  last_probe_at: number;
  last_error?: string;
  instance_host_name?: string;
  instance_status?: string;
}

export function getDatasources(): Promise<{ data: Datasource[] }> {
  return request('/api/datasources');
}

export function createDatasource(body: {
  name: string;
  kind: string;
  base_url: string;
  write_url?: string;
  auth_type?: string;
  credential_id?: number;
  note?: string;
}): Promise<{ data: Datasource }> {
  return postJSON('/api/datasources', body);
}

export function updateDatasource(
  id: number,
  body: { name: string; kind: string; base_url: string; write_url?: string; auth_type?: string; credential_id?: number; note?: string },
): Promise<{ data: Datasource }> {
  return putJSON(`/api/datasources/${id}`, body);
}

export function deleteDatasource(id: number): Promise<{ data: { deleted: number } }> {
  return del(`/api/datasources/${id}`);
}

export function probeDatasource(id: number): Promise<{ data: Datasource }> {
  return postJSON(`/api/datasources/${id}/probe`, {});
}

export function syncDatasources(): Promise<{ data: Datasource[] }> {
  return postJSON('/api/datasource-sync', {});
}

export function unbindComponentLink(linkId: number, content: string): Promise<{ content: string; links: ComponentLink[] }> {
  return postJSON('/api/component-links/unbind', { link_id: linkId, content });
}

export interface WizardConfigEntry {
  component_key: string;
  engine?: string;
  file_name?: string;
  format?: string;
  coverage: 'pinned' | 'no_engine' | 'no_target' | 'no_version';
  target_id?: number;
  note?: string;
  version?: WizardConfigVersionOut;
  hosts: WizardConfigHostPath[];
  fields?: WizardConfigField[];
  template_mode?: boolean; // H13：模板版·未绑主机
  // TASK-20261124 #8 第 5 步双视图：模板原文（只读对照）与模板标记；后端补字段前缺省=不提供
  template_source?: string;
  template_flags?: string[];
}

export interface WizardConfigPreviewOut {
  plan_hash: string;
  configs: WizardConfigEntry[];
  generated_at: number;
  note?: string;
  template_mode?: boolean; // H13：本次预览为模板模式（未绑主机）
  template_note?: string;
}

export function previewDeployPlanConfigs(componentKeys: string[], versions: Record<string, number>, hostIds: number[], templateMode = false): Promise<WizardConfigPreviewOut> {
  return postJSON('/api/deploy-plans/config-preview', { component_keys: componentKeys, versions, host_ids: hostIds, template_mode: templateMode });
}

// 配置步左右同步：编辑器当前全文重解析面板字段（与 config-preview 同一提取器，纯读）。
export function parseDeployPlanConfigFields(componentKey: string, content: string, planKeys: string[]): Promise<{ data: { fields: WizardConfigField[] } }> {
  return postJSON('/api/deploy-plans/config-fields', { component_key: componentKey, content, plan_keys: planKeys });
}

// H10：按字段回写编辑器全文（content=当前编辑器全文），返回回写后的全文；不落版（落版仍走草稿通道）
export function applyDeployPlanConfigField(componentKey: string, content: string, fieldId: string, value: string): Promise<string> {
  return postJSON<{ content: string }>('/api/deploy-plans/config-apply-field', {
    component_key: componentKey,
    content,
    field_id: fieldId,
    value,
  }).then((r) => r.content);
}

// WP-06 草稿通道：建草稿（同哈希幂等）/ 改草稿（仅 draft）/ 校验（结构化 errors）
export function createConfigDraft(targetId: number, content: string, baseVersionId?: number): Promise<{ data: ConfigVersionMetaLikeOut; created: boolean; generated_at: number; note?: string }> {
  return postJSON(`/api/config-targets/${targetId}/drafts`, { content, base_version_id: baseVersionId });
}

export interface ConfigVersionMetaLikeOut {
  id: number;
  version_no: number;
  origin: string;
  status: string;
  content_hash: string;
  created_at: number;
}

export function updateConfigDraft(versionId: number, content: string): Promise<{ data: ConfigVersionMetaLikeOut; generated_at: number; note?: string }> {
  return putJSON(`/api/config-versions/${versionId}`, { content });
}

export interface ValidateItemOut { code: string; line?: number; field?: string; reason: string }

export interface ValidateReportOut {
  version_id: number;
  target_id: number;
  version_no: number;
  origin: string;
  status: string;
  engine: string;
  ok: boolean;
  errors: ValidateItemOut[];
  checked_at: number;
  content_hash?: string;
}

export function validateConfigVersion(versionId: number): Promise<{ data: ValidateReportOut; generated_at: number; note?: string }> {
  return postJSON(`/api/config-versions/${versionId}/validate`, {});
}

// 建单（install；configs=组件→config_version_id 钉定——wizardcfg 落单贯通；execute 须逐组件产物）
export interface ArtifactRefIn { source: 'local_file'; path: string; sha256?: string; size_bytes?: number; note?: string }

export interface CreateOrderIn {
  component_keys: string[];
  versions: Record<string, number>;
  host_ids: number[];
  order_type?: string; // 缺省 install；upgrade/uninstall/config_update 随生命周期线点亮（2026-11-01）
  exec_mode: 'dry_run' | 'execute';
  // 部署通道模式（混合部署线）：deploy_mode=整单缺省（空=systemd）、deploy_modes=逐组件覆盖；
  // 模式进计划哈希——同组件同主机不同模式=不同计划，幂等回放不串单
  deploy_mode?: 'systemd' | 'docker';
  deploy_modes?: Record<string, 'systemd' | 'docker'>;
  artifacts?: Record<string, ArtifactRefIn>;
  configs?: Record<string, { config_version_id: number; credential_bearing?: boolean }>;
  // 卸载单数据目录口径（生命周期线）：默认保留；true=连数据一并清（前端二次确认后传入）
  purge_data?: boolean;
  // config_update 路由位（生命周期线）：建单复用既有 dispatch 配置下发链（同一建单实现）
  config_version_id?: number;
  content_hash?: string;
  expected_active_hash?: string;
  gate4_confirm?: boolean;
  deletion_confirm?: boolean;
  // 件5 升级带配置（2026-11-25 总包收回）：升级预览确认后的取舍；省略=只换二进制
  config_carry?: { target_id: number; inputs_hash: string; accept: number[] };
}

export interface NightingaleGroupIn {
  host_id: number;
  version_id: number;
  admin_password: string;
  mysql_password?: string;
  exec_mode: string;
  deploy_mode: 'docker' | 'systemd';
  mysql_addr?: string;
  mysql_user?: string;
  mysql_db?: string;
  redis_addr?: string;
  redis_password?: string;
  companion?: boolean;
}

export function createNightingaleGroup(p: NightingaleGroupIn): Promise<{ data: { order_id: number }; note?: string }> {
  return postJSON('/api/nightingale-deploy-groups', p);
}

export function createDeployOrder(p: CreateOrderIn): Promise<{ data: DeployOrderOut; idempotent_replay: boolean; generated_at: number; note?: string }> {
  // ：uninstall/upgrade 型建单与退役口等效、后端按型立闸（路径判不了
  // 请求体分型）——这两型显式带确认码头，其余型不带。
  if (p.order_type === 'uninstall' || p.order_type === 'upgrade') {
    const code = getDangerCode();
    return request('/api/deploy-orders', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', ...(code ? { 'X-Mibui-Confirm-Code': code } : {}) },
      body: JSON.stringify(p),
    });
  }
  return postJSON('/api/deploy-orders', p);
}

// 主机 docker 能力探测（混合部署线：SSH 实测回写 hosts.docker_version；null=未探测/
// absent=命令缺席/unavailable=daemon 不可用/其余=版本串）。向导模式步「检测」按钮入口。
export function probeHostDocker(id: number): Promise<{ data: { host_id: number; docker_version: string; state: string; note: string }; generated_at: number; note?: string }> {
  return postJSON(`/api/hosts/${id}/probe-docker`, {});
}

// 订单详情（轮询；hosts=结构化步骤摘要，deploy_time_config 步回执含 content_sha256/remote_sha256）
export interface OrderStepOut {
  seq: number;
  component_key: string;
  stage: string;
  action: string;
  status: string;
  detail?: unknown;
  error_class?: string;
  error?: string;
  checkpoint?: boolean;
}

export interface OrderHostSummaryOut {
  host_id: number;
  host_name: string;
  mgmt_ip: string;
  status: string;
  failure_class?: string;
  failure_msg?: string;
  step_counts?: Record<string, number>;
  steps: OrderStepOut[];
}

export function getDeployOrder(id: number): Promise<{ data: { order: DeployOrderOut; hosts?: OrderHostSummaryOut[] }; generated_at: number }> {
  return request(`/api/deploy-orders/${id}`);
}

// ---- 组件库契约（DESIGN §4.1 #1-#3；结构化 JSON 出参，WP-01 复审批注后口径）----

export interface PortEntryOut { port: number; protocol: string; exposure: string; note?: string }

export interface ComponentOut {
  id: number;
  key: string;
  name: string;
  display_name: string;
  role: string;
  origin: string;
  optional: number;
  tier: string;
  category: string;
  description: string;
  image_ref: string;
  image_source_tag: string;
  digest_pending: number;
  data_mode_applies: number;
  health_probe: { type: string; endpoint?: string; verified?: boolean; note?: string };
  ports: PortEntryOut[];
  depends_on: string[];
  config_files: Array<{ name: string; format: string }>;
  effect_mode: string;
  scan_evidence: { config_dir: string; files: string[]; primary_compose_refs: string[]; companion_compose_refs: string[] };
  created_at: number;
  version_count?: number;
  instances_count?: number;
  // 列表直示（后端现算）：平台默认版与最新版版本号，无版本行为空/缺席。
  default_version?: string;
  latest_version?: string;
  deploy_blocked?: boolean;
  deploy_block_reason?: string;
  optional_note?: string;
  // docker 通道容器定版模板覆盖（混合部署线；向导模式步置灰依据之一）
  docker_channel_covered?: boolean;
}

export interface ComponentListOut {
  data: ComponentOut[];
  page: number;
  page_size: number;
  total: number;
  generated_at: number;
  data_time: number | null;
  note?: string;
}

export function listComponents(query = ''): Promise<ComponentListOut> {
  return request<ComponentListOut>(`/api/components${query ? `?${query}` : ''}`);
}

export interface ComponentEffectMatrixOut {
  component_id: number;
  config_kind: string;
  effect_action: string;
  effect_mode: string;
  effect_signal: string;
  verified: number;
  note: string;
  updated_at: number;
}

export interface ComponentDetailOut {
  data: {
    component: ComponentOut;
    versions: unknown[];
    effect_matrix: ComponentEffectMatrixOut[];
    optional_note: string;
  };
  generated_at: number;
  data_time: number | null;
}

export function getComponent(key: string): Promise<ComponentDetailOut> {
  return request<ComponentDetailOut>(`/api/components/${encodeURIComponent(key)}`);
}

export type ComponentHealthStatus = 'healthy' | 'unhealthy' | 'unknown' | 'unsupported';

export interface ComponentHealthInstanceOut {
  instance_id: number;
  instance_name: string;
  host_name: string;
  target_url: string;
  reachable: boolean;
  http_code: number | null;
  latency_ms: number;
  error?: string;
}

export interface ComponentHealthResultOut {
  component_key: string;
  status: ComponentHealthStatus;
  probe_type: string;
  endpoint_path: string;
  http_code: number | null;
  latency_ms: number | null;
  target_url: string;
  message: string;
  instances: ComponentHealthInstanceOut[];
  checked_at: number;
}

export interface ComponentsHealthVerifyOut {
  data: {
    results: ComponentHealthResultOut[];
    summary: {
      total: number;
      healthy: number;
      unhealthy: number;
      unknown: number;
      unsupported: number;
    };
    checked_at: number;
  };
  generated_at: number;
}

export function verifyComponentsHealth(componentKeys?: string[]): Promise<ComponentsHealthVerifyOut> {
  return postJSON<ComponentsHealthVerifyOut>(
    '/api/components/verify-health',
    componentKeys && componentKeys.length > 0 ? { component_keys: componentKeys } : {},
  );
}

// ---- 主机契约（DESIGN §4.1 #4/#5 读 + B5 写路径，WP-02）----

// 组件实例（GET /api/hosts/:id instances 全字段；model.ComponentInstance 出参口径）
export interface InstanceOut {
  id: number;
  component_id: number;
  component_key: string;
  version_id: number | null;
  host_id: number;
  host_name: string;
  name: string;
  data_mode: string;
  expected_version: string;
  agent_managed: number;
  unit_name: string;
  container_name: string;
  health_probe: { type: string; port?: string | number; endpoint?: string; verified?: boolean; note?: string };
  status: string;
  created_at: number;
  updated_at: number;
}

export interface HostOut {
  id: number;
  name: string;
  mgmt_ip: string;
  ssh_port: number;
  ssh_user: string;
  credential_id: number | null;
  os: string;
  arch: string;
  site: string;
  agent_expected: number;
  status: 'unknown' | 'reachable' | 'unreachable';
  last_probe_at: number | null;
  remark: string;
  docker_version: string | null;
  disk_summary: string | null;
  labels: Record<string, string> | null;
  group_name: string;
  host_key_fingerprint?: string | null;
  created_at: number;
  updated_at: number;
  demo: boolean;
  agent?: { status: string; agent_version?: string; last_seen_at?: number | null; note?: string };
  agent_expected_note?: string;
  instances?: InstanceOut[];
  // Docker 三态事实源与系统信息（task-hostdocker：0011 补列；unknown 禁渲染成「无 Docker」）
  docker_state: 'installed' | 'absent' | 'unknown';
  compose_version: string | null;
  docker_detected_at: number | null;
  docker_detect_source: string;
  os_name: string | null;
  os_version: string | null;
  kernel: string | null;
  cpu_cores: number | null;
  mem_mb: number | null;
  disk_gb: number | null;
  sys_detected_at: number | null;
  sys_detect_source: string;
  // 列表投影 / 详情附加（HM-2/HM-3）
  instances_count?: number;
  installed_components?: string[];
  last_order?: HostOrderRef;
  deploy_history?: HostOrderRef[];
  last_detect_audit?: { created_at: number; actor_name: string; result: string; error_class?: string; detail?: unknown } | null;
  credential?: { id: number; name: string; kind: string };
}

export interface HostOrderRef {
  order_id: number;
  task_id?: number;
  order_type: string;
  status: string;
  component_keys?: string[];
  operator?: string;
  created_at: number;
}

export interface HostListOut {
  data: HostOut[];
  page: number;
  page_size: number;
  total: number;
  generated_at: number;
  data_time: number | null;
}

export function listHosts(query = ''): Promise<HostListOut> {
  return request<HostListOut>(`/api/hosts${query ? `?${query}` : ''}`);
}

export function getHost(id: number): Promise<{ data: HostOut; generated_at: number; data_time: number | null }> {
  return request(`/api/hosts/${id}`);
}

export interface HostWriteIn {
  name: string;
  mgmt_ip?: string;
  ssh_port?: number;
  ssh_user?: string;
  credential_id?: number | null;
  os?: string;
  arch?: string;
  site?: string;
  agent_expected?: number;
  remark?: string;
  docker_version?: string | null;
  disk_summary?: string | null;
  labels?: Record<string, string> | null;
  group_name?: string;
  // 后端 PUT 为整行覆盖：改档必须回传既有指纹，否则会被清空（round3 修复）
  host_key_fingerprint?: string | null;
}

// SSH host key 指纹：探测只回显不落库；登记时后端会再实测一次，与提交值逐字一致才落库（审计留痕）
export interface HostFingerprintProbeOut {
  host_id: number;
  mgmt_ip: string;
  ssh_port: number;
  probed_fingerprint: string;
  key_type: string;
  registered_fingerprint: string | null;
  match: boolean;
}

export function probeHostFingerprint(id: number): Promise<{ data: HostFingerprintProbeOut; note?: string }> {
  return postJSON(`/api/hosts/${id}/fingerprint/probe`, {});
}

export function registerHostFingerprint(id: number, fingerprint: string): Promise<{ data: HostOut; note?: string }> {
  return postJSON(`/api/hosts/${id}/fingerprint`, { fingerprint });
}

export function createHost(p: HostWriteIn): Promise<{ data: HostOut; note?: string }> {
  return postJSON('/api/hosts', p);
}

export function updateHost(id: number, p: HostWriteIn): Promise<{ data: HostOut }> {
  return putJSON(`/api/hosts/${id}`, p);
}

export function retireHost(id: number): Promise<{ data: { instances: number; warning?: string }; note?: string }> {
  return del(`/api/hosts/${id}`);
}

//  批量退役：逐项结果（部分成功不回滚，失败逐项带原因）
export interface BatchRetireItem {
  id: number;
  ok: boolean;
  error?: string;
  instances?: number;
  warning?: string;
}

export function batchRetireHosts(ids: number[]): Promise<{ data: { results: BatchRetireItem[]; ok_count: number; total: number }; note?: string }> {
  return postJSON('/api/hosts/batch-retire', { ids });
}

//  批量组件下线（按实例 id；逐件独立建单、逐项回结果）。
export interface BatchInstanceRetireItem {
  instance_id: number;
  component_key?: string;
  host_id?: number;
  host_name?: string;
  ok: boolean;
  order_id?: number;
  reason?: string;
}

export function batchRetireInstances(ids: number[]): Promise<{ data: { results: BatchInstanceRetireItem[]; ok_count: number; total: number }; note?: string }> {
  return postJSON('/api/component-instances/batch-retire', { instance_ids: ids });
}

// ---- 主机 Docker 检测与可选安装（task-hostdocker DK-3/DK-5）----

// 统一检测（POST /api/hosts/:id/detect）：docker 三态+系统信息一次实测（hostinfo 唯一实现）。
export function detectHost(id: number): Promise<{
  data: HostOut;
  docker: { state: string; version: string; compose_version: string };
  sys: { os_name?: string | null; os_version?: string | null; kernel?: string | null; arch?: string | null; cpu_cores?: number | null; mem_mb?: number | null; disk_gb?: number | null };
  parse_note?: string;
  note?: string;
}> {
  return postJSON(`/api/hosts/${id}/detect`, {});
}

// 可选安装（POST /api/hosts/docker-install）：仅 admin；多选批量逐台独立；202 落 host-docker-install 任务。
export interface DockerInstallPrecheck {
  host_id: number;
  name: string;
  eligible: boolean;
  reason?: string;
}

// 安装通道：ssh=平台经 SSH 分步装（既有）；agent=下发给主机上在线的 agent 本地执行（后端待实现，见 BACKEND-CONTRACT-20261124.md）。
// 不传 via 时请求体与既有完全一致（后端未支持 via 前行为不变）。
export type DockerInstallVia = 'ssh' | 'agent';

export function dockerInstallBatch(hostIds: number[], via?: DockerInstallVia): Promise<{
  data: { task_id: number; host_ids: number[]; precheck: DockerInstallPrecheck[] };
  note?: string;
}> {
  return postJSON('/api/hosts/docker-install', via && via !== 'ssh' ? { host_ids: hostIds, via } : { host_ids: hostIds });
}

// ---- 审计契约（B3；WP-02）----

export interface AuditLogOut {
  id: number;
  actor_id: number | null;
  actor_name: string;
  action: string;
  target_type: string;
  target_id: string;
  config_version_from: number | null;
  config_version_to: number | null;
  diff_summary: Record<string, unknown> | null;
  result: string;
  error_class: string;
  task_id: number | null;
  detail: Record<string, unknown> | null;
  created_at: number;
}

export interface AuditListOut {
  data: AuditLogOut[];
  page: number;
  page_size: number;
  total: number;
  generated_at: number;
  data_time: number | null;
  note?: string;
}

export function getAuditLog(query: string): Promise<AuditListOut> {
  return request<AuditListOut>(`/api/audit-log?${query}`);
}

export async function downloadAuditCsv(query: string): Promise<void> {
  const headers = new Headers();
  const qs = query ? `?${query}` : '';
  const resp = await fetch(`/api/audit-log/export${qs}`, { headers });
  if (!resp.ok) {
    const body = (await resp.json().catch(() => null)) as ApiError | null;
    throw new ApiRequestError(
      resp.status,
      body ?? { code: 'http_error', message: libT('api.err.exportFailed', { s: resp.status }) },
    );
  }
  const blob = await resp.blob();
  const cd = resp.headers.get('Content-Disposition') ?? '';
  const m = /filename=([^;]+)/.exec(cd);
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = m ? m[1].trim() : 'audit-log.csv';
  a.click();
  URL.revokeObjectURL(a.href);
}

// 时间展示辅助（UTC 毫秒 → 本地字符串；null 显「—」不显 0）
export function fmtTime(ts: number | null | undefined): string {
  if (ts == null) return '—';
  const d = new Date(ts);
  return d.toLocaleString('zh-CN', { hour12: false });
}

// ---- 设备域与配置生成契约（WP-03 生成链批次；DESIGN §4.5 采集配置组）----

// 设备全档案出参（GET /api/devices 与 GET /api/devices/:id 的 deviceOut 口径；6.1.1 三组字段）
export interface DeviceOut {
  id: number;
  name: string;
  mgmt_ip: string;
  business_ip: string | null;
  sys_object_id: string | null;
  sys_descr: string | null;
  vendor: string;
  model: string;
  firmware: string | null;
  serial_number: string | null;
  device_type: string;
  group_id: number | null;
  group_ids: number[] | null;
  site: string;
  snmp_version: string | null;
  credential_id: number | null;
  ssh_credential_id?: number | null;
  ssh_port?: number;
  ssh_host_fingerprint?: string | null;
  port: number;
  host_id: number | null;
  collector_instance_id: number | null;
  data_mode: string;
  collect_interval_sec: number | null;
  collect_tier: string;
  mib_match_status: string | null;
  ifindex_persistent: string | null;
  onboarding_status: string;
  onboarding_missing_steps: string[] | null;
  status: string;
  trap_target: string | null;
  trap_enabled: number;
  created_at: number;
  updated_at: number;
  demo: boolean;
  // 最近一次探活 ok 的时刻（F-D2 口径：与 status 回填同源，devices.last_seen_at；
  // 从未探活 ok=null，与探活失败严格区分；probe.last_probe_at=最近一次探活时刻含失败轮次）。
  last_seen_at: number | null;
  v3_verify_status: string | null;
  v3_pending_note?: string;
  // 最近探活证据（H15）：null=从未探活（与探活失败严格区分）；探活按 F-D2 口径回填 status/last_seen_at。
  probe: DeviceProbeState | null;
}

// 设备最近探活状态（GET /api/devices 出参 probe / POST /api/devices/:id/probe 回出）。
export interface DeviceProbeState {
  device_id: number;
  method: string; // snmp|icmp
  last_probe_at: number;
  last_result: string; // ok|auth_failed|timeout_unreachable|view_no_data|unsupported
  last_note: string;
  sys_uptime_ticks?: number;
  consecutive_failures: number;
  updated_at: number;
}

// OID 勾选集行（GET /api/devices/:id 随详情返回；出处三列=0002 迁移口径）
export interface OIDSelectionOut {
  id: number;
  device_id: number;
  module: string;
  oid: string;
  oid_name: string | null;
  metric_key: string | null;
  enabled: number;
  source: string | null;
  source_ref: string | null;
  verify_status: string | null;
  created_at: number;
}

export interface DeviceDetailOut extends DeviceOut { oid_selections: OIDSelectionOut[] }

// 勾选集读写（GET/POST /api/oid-selections；device+module 整组替换语义——保存层只校验枚举，
// pending 不进生成集的硬闸在生成校验层 6.2.3.2）。
export interface OIDSelectionWriteIn {
  oid: string;
  oid_name?: string;
  enabled?: number;
  source?: string; // vendor_mib | rfc | measured
  source_ref?: string;
  verify_status?: string; // verified | pending
}

export function listOIDSelections(deviceId: number, module?: string): Promise<{ data: OIDSelectionOut[]; total: number; generated_at: number; note?: string }> {
  const q = new URLSearchParams({ device_id: String(deviceId) });
  if (module) q.set('module', module);
  return request(`/api/oid-selections?${q.toString()}`);
}

export function saveOIDSelections(p: { device_id: number; module: string; selections: OIDSelectionWriteIn[] }): Promise<{ data: OIDSelectionOut[]; total: number; generated_at: number }> {
  return postJSON('/api/oid-selections', p);
}

// 设备写路径入参（deviceWriteRequest JSON 口径；改档为最小集语义：空串/未传字段不覆盖现值）
export interface DeviceWriteIn {
  name: string;
  mgmt_ip: string;
  business_ip?: string | null;
  vendor: string;
  model: string;
  firmware?: string | null;
  device_type: string;
  site: string;
  group_id?: number | null;
  snmp_version?: string | null;
  credential_id?: number | null;
  port?: number;
  host_id?: number | null;
  collector_instance_id?: number | null;
  data_mode: string;
  collect_tier: string;
  collect_interval_sec?: number | null;
}

export function listDevices(): Promise<{ data: DeviceOut[]; total: number; generated_at: number; data_time: number | null; note?: string }> {
  return request('/api/devices');
}

export function deleteDevice(id: number): Promise<{ data: { deleted: boolean; id: number }; note?: string }> {
  return del(`/api/devices/${id}`);
}

// CSV 导入（A11）：multipart 字段 file；返回导入计数与逐行错误报告（禁整批静默失败）
export async function importDevicesCsv(file: File): Promise<{ data: { imported: number; failed: number; errors: Array<{ row: number; reason: string }> }; note?: string }> {
  const headers = new Headers();
  const fd = new FormData();
  fd.append('file', file);
  const resp = await fetch('/api/devices/import', { method: 'POST', headers, body: fd });
  const body = await resp.json();
  if (!resp.ok) throw new ApiRequestError(resp.status, body as ApiError);
  return body;
}

// CSV 导出/模板下载（带 token 的 blob 下载；Content-Disposition 文件名）
export async function downloadDevicesCsv(template: boolean): Promise<void> {
  const headers = new Headers();
  const resp = await fetch(`/api/devices/export${template ? '?template=1' : ''}`, { headers });
  if (!resp.ok) throw new ApiRequestError(resp.status, { code: 'http_error', message: `HTTP ${resp.status}` });
  const blob = await resp.blob();
  const cd = resp.headers.get('Content-Disposition') ?? '';
  const m = /filename=([^;]+)/.exec(cd);
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = m ? m[1] : template ? 'devices-template.csv' : 'devices-export.csv';
  a.click();
  URL.revokeObjectURL(a.href);
}

// ---- 分组（6.1.3；单设备可入多组，group_ids 权威在设备档案）----

export interface DeviceGroupOut {
  id: number;
  name: string;
  remark: string | null;
  created_at: number;
  member_main_count: number; // 以本组为主组（group_id）的活跃设备数
  member_count: number;      // group_ids 含本组的活跃设备数（多组口径权威数）
}

export interface BatchDevicesResultOut {
  task_id: number;
  action: string;
  status: string;
  scope: { total: number; device_ids: number[] };
  summary: Record<string, number>;
  per_device: Array<{
    device_id: number; name: string; mgmt_ip: string; classification: string;
    note?: string; error?: string; changed?: boolean; duration_ms: number;
  }>;
  duration_ms: number;
}

export function batchDevices(body: {
  action: string; device_ids: number[]; oid?: string; group_id?: number; credential_id?: number;
}): Promise<{ data: BatchDevicesResultOut; note?: string }> {
  return postJSON(`/api/devices/batch`, body);
}

export function listDeviceGroups(): Promise<{ data: DeviceGroupOut[]; total: number; generated_at: number; data_time: number | null; note?: string }> {
  return request('/api/device-groups');
}

export function createDeviceGroup(name: string, remark?: string): Promise<{ data: DeviceGroupOut }> {
  return postJSON('/api/device-groups', { name, remark: remark || undefined });
}

export function updateDeviceGroup(id: number, patch: { name?: string; remark?: string }): Promise<{ data: DeviceGroupOut; note?: string }> {
  return putJSON(`/api/device-groups/${id}`, patch);
}

export function getDevice(id: number): Promise<{ data: DeviceDetailOut; generated_at: number; data_time: number | null }> {
  return request(`/api/devices/${id}`);
}

export function createDevice(p: DeviceWriteIn): Promise<{ data: DeviceOut; generated_at: number }> {
  return postJSON('/api/devices', p);
}

export function updateDevice(id: number, p: DeviceWriteIn): Promise<{ data: DeviceOut; generated_at: number; data_time: number | null }> {
  return putJSON(`/api/devices/${id}`, p);
}

export interface CredentialOut {
  id: number;
  name: string;
  kind: string;
  secret_masked: string;
  owner_scope: string | null;
  valid_until: number | null;
  status: string;
  read_only: boolean;
  read_only_note?: string;
  v3_security_level: string | null;
  v3_auth_protocol: string | null;
  v3_auth_passphrase_ref: string | null;
  v3_priv_protocol: string | null;
  v3_priv_passphrase_ref: string | null;
  v3_username: string | null;
  v3_context: string | null;
  ssh_user?: string | null;
  last_check_at: number | null;
  last_check_result: string | null;
}

export function listCredentials(): Promise<{ data: CredentialOut[]; total: number; generated_at: number; data_time: number | null }> {
  return request('/api/credentials');
}

// 凭据建档/改档（B10 命名档案制；明文入参即加密，出参即掩码，13.2 红线：明文不落盘不回显不进日志）
export interface CredentialWriteIn {
  name: string;
  kind: 'snmp_v2c' | 'snmp_v3' | 'device_config_ssh' | 'ssh_password';
  secret?: string;                    // v2c=community；ssh=OpenSSH PEM；ssh_password=登录口令；v3 忽略
  ssh_user?: string;                  // ssh_password 登录用户（如 root）；后端需新增该 kind（见 redesign/BACKEND-CONTRACT-20261124.md）
  owner_scope?: string | null;
  valid_until?: number | null;
  v3_username?: string;
  v3_security_level?: string;         // noAuthNoPriv|authNoPriv|authPriv
  v3_auth_protocol?: string;          // MD5|SHA|SHA-224|SHA-256|SHA-384|SHA-512
  v3_auth_passphrase?: string;        // 明文入参 → 加密槽位（禁回显）
  v3_priv_protocol?: string;          // DES|AES-128|AES-192|AES-256
  v3_priv_passphrase?: string;
  v3_context?: string;
}

export function createCredential(p: CredentialWriteIn): Promise<{ data: CredentialOut; note?: string }> {
  return postJSON('/api/credentials', p);
}

export function updateCredential(id: number, p: CredentialWriteIn): Promise<{ data: CredentialOut; note?: string }> {
  return putJSON(`/api/credentials/${id}`, p);
}

// 配置生成（四引擎；生成永远只产新 draft，不直达 active）
export type GenEngine = 'snmp_yml' | 'vmagent' | 'telegraf' | 'categraf';

export interface GenRequest {
  engine: GenEngine;
  device_ids: number[];
  target_instance_id?: number | null;
  external_target?: { file_path: string; format: string };
  // VS-5 选版即生效：生成入参带所用组件版本（VersionPicker 选定，禁手填版本号）。
  // 组件有锁版时必填（生成层硬闸）；零锁版组件（浮动 tag 口径）缺省。
  version_id?: number;
  exporter_version?: string;
  modules?: string[];
  dry_run?: boolean;
}

export interface GenModuleMeta {
  name: string;
  interval_sec: number;
  tier: string;
  walk_roots: string[] | null;
  get_oids: string[] | null;
  oids: string[] | null;
  hash: string;
  note?: string;
}

export interface GenArtifact {
  engine: string;
  exporter_version: string;
  generated_at: number;
  modules: GenModuleMeta[];
  auths: Array<{ name: string; credential_id: number; version: string; community_ref?: string; username?: string; security_level?: string; auth_protocol?: string; priv_protocol?: string; v3_status?: string }>;
  devices: Array<{ device_id: number; name: string; offset_sec: number; poll_sec: number; modules: string[] }>;
  credential_bearing: boolean;
  tag_contract: string;
}

export interface GenDiff {
  base_version_no?: number;
  added_modules: string[];
  removed_modules: string[];
  changed_modules: Array<{ module: string; added_oids: string[]; removed_oids: string[] }>;
  stopped_note?: string;
  expected_sample_delta: Record<string, number>;
}

export interface GenResult {
  engine: GenEngine;
  dry_run: boolean;
  target?: { id: number; carrier: string; component_key?: string; instance_name?: string; file_path: string; format: string } | null;
  version?: { id: number; version_no: number; status: string; content_hash: string } | null;
  // 所用组件版本全表（VS-5 页头呈现：版本号/官方来源/sha256 短指纹/默认标/入库时刻——后端落账真值）
  component_version?: {
    version_id: number; component_key: string; version: string; source_url: string;
    sha256_short: string; is_default: number; created_at: number;
  } | null;
  content: string;
  content_hash: string;
  artifact: { checks: Array<{ code: string; result: string; note: string }>; artifact: GenArtifact } | null;
  diff: GenDiff | null;
  overhead: { object_defs: number; est_instances: number; packets_per_round: number; poll_interval_sec: number; over_budget: boolean; budget_notes: string; assumption_note: string } | null;
  created: boolean;
  notes: string[];
  // write_dest REWORK-ASSOC.md 口径二：engine=vmagent 时同批产出的写入指向旗标版本
  // （remoteWrite.url；非 vmagent 引擎时后端不带此字段，故可选）。
  write_dest?: {
    target?: { id: number; carrier: string; component_key?: string; instance_name?: string; file_path: string; format: string } | null;
    version?: { id: number; version_no: number; status: string; content_hash: string } | null;
    content: string;
    remote_write_urls: string[];
    missing: boolean;
    created: boolean;
  } | null;
  // writer_dest 向导改造包契约 2：engine=categraf 时同批产出的第二产物（本体
  // config.toml，含按第⑥步写入关联渲染的 [[writer]] 段）；形状与 write_dest 同构。
  writer_dest?: {
    target?: { id: number; carrier: string; component_key?: string; instance_name?: string; file_path: string; format: string } | null;
    version?: { id: number; version_no: number; status: string; content_hash: string } | null;
    content: string;
    remote_write_urls: string[];
    missing: boolean;
    created: boolean;
  } | null;
}

export function generateConfig(p: GenRequest): Promise<{ data: GenResult; generated_at: number; note?: string }> {
  return postJSON('/api/configgen', p);
}

//  入库验证：回查 VM 业务样本的四态证据（fresh/stale/absent/unknown）
export interface IngestDeviceOut {
  device_id: number;
  device_name: string;
  verdict: 'fresh' | 'stale' | 'absent' | 'unknown';
  window_samples: number;
  fresh_samples: number;
  modules: { module: string; samples: number }[];
  collector_deployed: boolean | null;
  collector_status?: string;
}
export interface IngestCheckOut {
  vm_reachable: boolean;
  vm_endpoint: string;
  window_sec: number;
  fresh_sec: number;
  devices: IngestDeviceOut[];
  checked_at: number;
}
export function checkIngestion(p: { device_ids: number[]; modules?: string[] }): Promise<{ data: IngestCheckOut; generated_at: number; note?: string }> {
  return postJSON('/api/configgen/ingest-check', p);
}

export interface ConfigTargetOut {
  id: number;
  instance_id: number | null;
  carrier: string;
  component_key: string;
  instance_name: string;
  file_path: string;
  format: string;
  active_version_id: number | null;
  drift_status: string;
  last_drift_check_at: number | null;
  host_id?: number;
  cluster_group_id?: number | null;
}

export function listConfigTargets(): Promise<{ data: ConfigTargetOut[]; total: number; generated_at: number; data_time: number | null; note?: string }> {
  return request('/api/config-targets');
}

export function driftCheckConfigTarget(targetId: number): Promise<{ data: ConfigDriftCheckOut; generated_at: number; note?: string }> {
  return postJSON(`/api/config-targets/${targetId}/drift-check`, {});
}

export function listConfigVersions(targetId: number): Promise<{ data: { target: ConfigTargetOut; versions: Array<{ id: number; version_no: number; origin: string; status: string; content_hash: string; engine?: string; created_at: number; artifact: GenArtifact | null }> }; generated_at: number }> {
  return request(`/api/config-targets/${targetId}`);
}

// 配置版本全文（GET /api/config-versions/:id；content 为 cred:// 引用记法，无凭据明文）。
export interface ConfigVersionFull {
  id: number;
  target_id: number;
  version_no: number;
  origin: string;
  base_version_id: number | null;
  content: string;
  content_hash: string;
  status: string;
  created_at: number;
}

export function getConfigVersion(id: number): Promise<{ data: ConfigVersionFull; generated_at: number }> {
  return request(`/api/config-versions/${id}`);
}

// 与生效版本 diff（GET /api/config-versions/:id/diff?against=active；module 粒度 + expected_sample_delta）。
export function configVersionDiff(id: number): Promise<{ data: GenDiff; generated_at: number; note?: string }> {
  return request(`/api/config-versions/${id}/diff?against=active`);
}

// 巡检（B10 最小集）
export interface CredentialCheckResultEntry {
  target_type: string; // device|host|adhoc
  device_id?: number;
  host_id?: number;
  name: string;
  mgmt_ip: string;
  classification: string;
  note: string;
  sys_uptime_ticks?: number;
  duration_ms: number;
}

export function checkCredential(
  id: number,
  opts?: { deviceId?: number; target?: { host: string; port?: number; ssh_user?: string } },
): Promise<{ data: { credential_id: number; worst: string; results: CredentialCheckResultEntry[] }; generated_at: number }> {
  const body: Record<string, unknown> = {};
  if (opts?.deviceId) body.device_id = opts.deviceId;
  if (opts?.target) body.target = opts.target;
  return postJSON(`/api/credentials/${id}/check`, body);
}

// 凭据状态化轮换（SPEC 6.1.2 第 4 条四步：发起草稿→实测→切换→确认删旧；窗口内可回退）
export interface CredentialRotationOut {
  id: number;
  credential_id: number;
  status: string; // pending_test|test_failed|tested|switched|completed|rolled_back|cancelled
  new_secret_masked: string;
  old_secret_masked: string;
  test_result: string | null;
  test_detail?: { worst: string; results: CredentialCheckResultEntry[] };
  tested_at: number | null;
  switched_at: number | null;
  rollback_deadline: number | null;
  completed_at: number | null;
  created_by: string;
  created_at: number;
  updated_at: number;
}

export function listCredentialRotations(credId: number): Promise<{ data: CredentialRotationOut[]; total: number; generated_at: number }> {
  return request(`/api/credentials/${credId}/rotations`);
}

export function startCredentialRotation(credId: number, p: CredentialWriteIn): Promise<{ data: CredentialRotationOut; note?: string }> {
  return postJSON(`/api/credentials/${credId}/rotations`, p);
}

export function testCredentialRotation(
  rid: number,
  opts?: { deviceId?: number; target?: { host: string; port?: number; ssh_user?: string } },
): Promise<{ data: CredentialRotationOut; note?: string }> {
  const body: Record<string, unknown> = {};
  if (opts?.deviceId) body.device_id = opts.deviceId;
  if (opts?.target) body.target = opts.target;
  return postJSON(`/api/credential-rotations/${rid}/test`, body);
}

export function switchCredentialRotation(rid: number): Promise<{ data: CredentialRotationOut; note?: string }> {
  return postJSON(`/api/credential-rotations/${rid}/switch`, {});
}

export function rollbackCredentialRotation(rid: number): Promise<{ data: CredentialRotationOut; note?: string }> {
  return postJSON(`/api/credential-rotations/${rid}/rollback`, {});
}

export function completeCredentialRotation(rid: number): Promise<{ data: CredentialRotationOut; note?: string }> {
  return postJSON(`/api/credential-rotations/${rid}/complete`, {});
}

export function cancelCredentialRotation(rid: number): Promise<{ data: CredentialRotationOut; note?: string }> {
  return postJSON(`/api/credential-rotations/${rid}/cancel`, {});
}

// 立即探活一次（POST /api/devices/:id/probe；H15：SNMP sysUpTime / ICMP echo，落证据表）。
export function probeDevice(id: number): Promise<{ data: DeviceProbeState; generated_at: number; note?: string }> {
  return postJSON(`/api/devices/${id}/probe`, {});
}

// ---- 设备配置模板资产（T15，014.2/014.3；模板只登记不渲染，渲染管线归 WP-11）----

export type TplKind = 'snmp_enable' | 'trap_target' | 'syslog' | 'ntp' | 'mgmt_network';
export type TplScope = 'global' | 'group' | 'host' | 'device' | 'target';

export interface DeviceConfigTemplateOut {
  id: number;
  name: string;
  kind: TplKind;
  vendor: string | null;
  applicable_models: string | null;
  body: string;
  engine: string;
  version: number;
  enabled: boolean;
  description: string | null;
  created_by: number | null;
  created_at: number;
  updated_at: number;
  note?: string;
}

export interface TemplateVariableOut {
  id: number;
  scope: TplScope;
  ref_kind: string | null;
  ref_id: number;
  var_key: string;
  var_value: string | null; // is_secret=1 时后端即掩码（明文永不回显）
  credential_id: number | null;
  is_secret: boolean;
  description: string | null;
  created_by: number | null;
  created_at: number;
  updated_at: number;
}

export interface TemplateWriteIn {
  name: string;
  kind: TplKind;
  vendor?: string | null;
  applicable_models?: string | null;
  body: string;
  engine?: string;
  enabled?: number;
  description?: string | null;
}

export function listTemplates(query = ''): Promise<{ data: DeviceConfigTemplateOut[]; total: number; generated_at: number; data_time: number | null; kinds: TplKind[]; note?: string }> {
  return request(`/api/device-config-templates${query ? `?${query}` : ''}`);
}

export function createTemplate(p: TemplateWriteIn): Promise<{ data: DeviceConfigTemplateOut; generated_at: number; note?: string }> {
  return postJSON('/api/device-config-templates', p);
}

// 改版语义：落新版本行（版本单调递增，旧行保留可回查）；enabled 允许只翻位
export function updateTemplate(id: number, p: Partial<TemplateWriteIn>): Promise<{ data: DeviceConfigTemplateOut; generated_at?: number; data_time?: number | null; note?: string }> {
  return putJSON(`/api/device-config-templates/${id}`, p);
}

export function deleteTemplate(id: number): Promise<{ data: { deleted: boolean; id: number }; note?: string }> {
  return del(`/api/device-config-templates/${id}`);
}

export interface VariableWriteIn {
  scope: TplScope;
  ref_kind?: string | null;
  ref_id?: number | null;
  var_key: string;
  var_value?: string | null;
  credential_id?: number | null;
  is_secret?: number;
  description?: string | null;
}

export function listVariables(query = ''): Promise<{ data: TemplateVariableOut[]; total: number; generated_at: number; data_time: number | null; scopes: TplScope[]; note?: string }> {
  return request(`/api/template-variables${query ? `?${query}` : ''}`);
}

export function createVariable(p: VariableWriteIn): Promise<{ data: TemplateVariableOut; note?: string }> {
  return postJSON('/api/template-variables', p);
}

export function updateVariable(id: number, p: Partial<VariableWriteIn>): Promise<{ data: TemplateVariableOut }> {
  return putJSON(`/api/template-variables/${id}`, p);
}

export function deleteVariable(id: number): Promise<{ data: { deleted: boolean; id: number } }> {
  return del(`/api/template-variables/${id}`);
}

// ---- MIB 包管理与 OID 树（WP-03；A1 三项编译校验 + A2 编译结果建树）----

export interface MibPackageOut {
  id: number;
  vendor: string;
  name: string;
  version: string | null;
  file_path: string | null;
  compile_status: 'verified' | 'failed';
  compile_error: Array<{ file: string; line: number; symbol?: string; module?: string; check: string; message: string }> | null;
  oid_count: number | null;
  source: string | null;
  applicable_models: string | null;
  applicable_firmware: string | null;
  uploaded_by: number | null;
  created_at: number;
  enabled: number;                 // change-017 五列：1=启用 0=停用
  origin: 'upload' | 'scan' | 'preset';
  brand_key: string;               // 受控字典归一键（standard/unclassified 兜底）
  folder_path: string | null;      // 受管库版本目录（入库即冻结）
  content_hash: string | null;     // 整包 SHA-256（与 manifest 一致对账）
}

export function listMibPackages(query = ''): Promise<{ data: MibPackageOut[]; total: number; generated_at: number; data_time: number | null; note?: string }> {
  return request(`/api/mib-packages${query ? `?${query}` : ''}`);
}

export interface MibCompileReport {
  verified: boolean;
  modules: string[];
  oid_count: number;
  errors?: Array<{ file: string; line: number; symbol?: string; module?: string; check: string; message: string }>;
}

// MIB 包上传（multipart：vendor/name/version/source/applicable_models/applicable_firmware + files[]）
export async function uploadMibPackage(form: {
  vendor: string; name: string; version?: string; source?: string; applicable_models?: string; applicable_firmware?: string; files: FileList | File[];
}): Promise<{ data: MibPackageOut; compile: MibCompileReport; saved_files: string[]; note?: string }> {
  const headers = new Headers();
  const fd = new FormData();
  fd.append('vendor', form.vendor);
  fd.append('name', form.name);
  if (form.version) fd.append('version', form.version);
  if (form.source) fd.append('source', form.source);
  if (form.applicable_models) fd.append('applicable_models', form.applicable_models);
  if (form.applicable_firmware) fd.append('applicable_firmware', form.applicable_firmware);
  for (const f of Array.from(form.files)) fd.append('files', f);
  const resp = await fetch('/api/mib-packages', { method: 'POST', headers, body: fd });
  const text = await resp.text();
  let body: any = null;
  try {
    body = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiRequestError(resp.status, { code: 'bad_json', message: libT('api.err.badJson', { s: resp.status }) });
  }
  const hasCompileReport = resp.status === 422 && body?.data && body?.compile;
  if (!resp.ok && !hasCompileReport && body?.code !== 'invalid_package') {
    throw new ApiRequestError(resp.status, (body ?? { code: 'http_error', message: `HTTP ${resp.status}` }) as ApiError);
  }
  return body; // 422（带病包）也回 compile 明细——如实呈现
}

export interface OidModuleRow {
  name: string;
  source: 'preset' | 'package';
  package_id?: number;
  vendor?: string;
  version?: string;
}

export interface OidTreeNode {
  oid: string;
  name: string;
  kind: string;
  access: string;
  syntax: string;
  unit?: string;
  index?: string[];
  implied?: boolean;
  enum?: Record<string, string>;
  description?: string;
  ranges?: string;
  blacklist?: string;
  selected?: boolean;
  selection_source?: string | null;
  selection_verify?: string | null;
}

export function listOidModules(): Promise<{ data: { modules: OidModuleRow[] }; generated_at: number; note?: string }> {
  return request('/api/oid-tree');
}

export function getOidTree(module: string, deviceId?: number): Promise<{ data: { module: string; nodes: OidTreeNode[] }; generated_at: number; note?: string }> {
  const q = new URLSearchParams({ module });
  if (deviceId) q.set('device_id', String(deviceId));
  return request(`/api/oid-tree?${q.toString()}`);
}

// 单设备 OID 实测（B13）
export interface OIDTestOut {
  device_id: number;
  device_name: string;
  mgmt_ip: string;
  oid: string;
  walk: boolean;
  classification: string;
  note?: string;
  duration_ms: number;
  values: Array<{ oid: string; type: string; value: string; value_raw: string }>;
  truncated?: boolean;
}

export function oidTest(deviceId: number, oid: string, walk = false, walkRows?: number): Promise<{ data: OIDTestOut; note?: string }> {
  return postJSON(`/api/devices/${deviceId}/oid-test`, { oid, walk, walk_rows: walkRows });
}

// ---- 部署中心契约（deploy_orders；DESIGN §3.4 双状态机之二。当前 GET /api/deploy-orders 为 501 占位归 WP-04，
// 类型按 DDL 定版先行——接口点亮后本页即渲染真订单，不伪造数据）----
export interface DeployOrderOut {
  id: number;
  task_id: number | null;
  order_type: string;
  plan_hash: string;
  status: string;
  targets: unknown;
  steps: unknown;
  reconciliation: unknown;
  idempotency_key: string | null;
  created_by: number | null;
  started_at: number | null;
  finished_at: number | null;
  created_at: number;
  // 摘要列表现算小字段（进度条/目标列）：全量行不在列表透出。
  progress?: { steps_total: number; steps_done: number; failed_step: number };
  target_summary?: { host_names: string[]; component_keys: string[] };
}

export function listDeployOrders(): Promise<{ data: DeployOrderOut[]; generated_at: number; data_time?: number | null }> {
  // 摘要投影：列表只用轻字段，targets/steps 全量走详情接口（首屏载荷治理）。
  return request('/api/deploy-orders?summary=1');
}

// ---- 统一任务中心契约（B4；DESIGN §3.1 tasks/task_events + §4.4 SSE 协议）----

export type TaskKind = 'deploy' | 'config_dispatch' | 'snmp_test' | 'oid_batch_test' | 'backup' | 'restore' | 'profile_capture' | 'topology_import' | 'health_check';

export interface TaskHostRef {
  id: number;
  name: string;
}

// 订单型任务 payload（后端 model.TaskOrderPayload；详情页据此关联部署/下发订单）
export interface TaskOrderPayload {
  order_id?: number;
  order_type?: string;
  exec_mode?: string;
  plan_hash?: string;
  config_version_id?: number;
  component_keys?: string[];
  hosts?: TaskHostRef[];
  slices?: number;
}

export interface TaskOut {
  id: number;
  kind: TaskKind | string;
  title: string;
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'partial_failed' | 'cancelled';
  progress: number;
  idempotency_key: string;
  payload: TaskOrderPayload | null;
  result: Record<string, unknown> | null;
  error_class?: string;
  error_msg?: string;
  created_by: number | null;
  created_by_name: string;
  started_at: number | null;
  finished_at: number | null;
  heartbeat_at: number | null;
  created_at: number;
}

export interface TaskEventOut {
  seq: number;
  type: 'progress' | 'log' | 'state' | 'done';
  payload: Record<string, unknown>;
  created_at: number;
}

export interface TaskListOut {
  data: TaskOut[];
  page: number;
  page_size: number;
  total: number;
  generated_at: number;
  data_time: number | null;
  note?: string;
}

export interface TaskDetailOut {
  data: { task: TaskOut; last_seq: number; event_count: number };
  generated_at: number;
}

export function listTasks(query = ''): Promise<TaskListOut> {
  return request<TaskListOut>(`/api/tasks${query ? `?${query}` : ''}`);
}

export function getTask(id: number): Promise<TaskDetailOut> {
  return request<TaskDetailOut>(`/api/tasks/${id}`);
}

export function cancelTask(id: number, reason = ''): Promise<{ data: TaskOut; note?: string }> {
  return postJSON(`/api/tasks/${id}/cancel`, reason ? { reason } : {});
}

// ---- SSE 进度流（DESIGN §4.4；fetch 流式读取（保留 Last-Event-ID 自定义头，EventSource 不支持）。断线重连按 last_seq 补拉：服务端回放 seq > last_seq 后续推；
// 收到 done 事件即终局自停。返回停止函数（组件卸载调用，防泄漏）。
export interface TaskStreamHandlers {
  onEvent: (ev: TaskEventOut) => void;
  // 流错误（重连前回调；可据此更新连接状态展示）
  onError?: (message: string) => void;
  // 连接状态变化（connected=true 建流成功 / false 断线重连中）
  onStatus?: (connected: boolean) => void;
}

export function connectTaskStream(taskId: number, handlers: TaskStreamHandlers): () => void {
  let stopped = false;
  let lastSeq = 0;
  let retryTimer: ReturnType<typeof setTimeout> | null = null;

  const run = async () => {
    while (!stopped) {
      try {
        const headers: Record<string, string> = {};
        if (lastSeq > 0) headers['Last-Event-ID'] = String(lastSeq);
        const resp = await fetch(`/api/tasks/${taskId}/events${lastSeq > 0 ? `?last_seq=${lastSeq}` : ''}`, { headers });
        if (!resp.ok || !resp.body) {
          const b = await resp.json().catch(() => null);
          throw new ApiRequestError(resp.status, {
            code: b?.code ?? 'http_error',
            message: b?.message ?? `HTTP ${resp.status}`,
          });
        }
        handlers.onStatus?.(true);
        const reader = resp.body.getReader();
        const decoder = new TextDecoder();
        let buf = '';
        let disConnected = false;
        while (!stopped) {
          const { done, value } = await reader.read();
          if (done) break;
          buf += decoder.decode(value, { stream: true });
          // SSE 事件以空行分隔；注释行（: ping）跳过
          let idx: number;
          while ((idx = buf.indexOf('\n\n')) >= 0) {
            const raw = buf.slice(0, idx);
            buf = buf.slice(idx + 2);
            let evType = 'message';
            const dataLines: string[] = [];
            for (const line of raw.split('\n')) {
              if (line.startsWith(':')) continue; // 心跳注释
              if (line.startsWith('event:')) evType = line.slice(6).trim();
              else if (line.startsWith('data:')) dataLines.push(line.slice(5).trim());
              else if (line.startsWith('id:')) {
                const n = Number(line.slice(3).trim());
                if (Number.isFinite(n) && n > lastSeq) lastSeq = n;
              }
            }
            if (dataLines.length === 0) continue;
            try {
              const body = JSON.parse(dataLines.join('\n')) as TaskEventOut;
              handlers.onEvent({ ...body, type: evType as TaskEventOut['type'] });
              if (evType === 'done') {
                stopped = true; // 终局自停（done 后无新事件）
              }
            } catch {
              // 单事件 JSON 解析失败不致命（下一事件续传；seq 锚点已前移）
            }
          }
        }
        disConnected = !stopped;
        if (disConnected) handlers.onStatus?.(false);
      } catch (e) {
        if (stopped) break;
        handlers.onStatus?.(false);
        handlers.onError?.(e instanceof Error ? e.message : String(e));
      }
      if (stopped) break;
      // 指数退避重连（1s 起、5s 封顶）；重连由服务端按 last_seq 补拉缺口
      if (retryTimer) clearTimeout(retryTimer);
      await new Promise<void>((resolve) => {
        retryTimer = setTimeout(resolve, lastSeq === 0 ? 1000 : 2000);
      });
    }
  };
  void run();
  return () => {
    stopped = true;
    if (retryTimer) clearTimeout(retryTimer);
  };
}

// ---- 纳管向导（devicepage 线：SPEC 6.1.5 七步 × 任务步名；巡检结论服务端实测，客户端不承载）----

export interface OnboardStepOut {
  key: string;
  label: string;
  ok: boolean;
  skipped?: boolean;
  classification?: string;
  note?: string;
  duration_ms?: number;
  raw?: Record<string, unknown>;
}

export interface OnboardInspectOut {
  device_id: number;
  inspect_ok: boolean;
  steps: OnboardStepOut[];
}

export function onboardInspect(deviceId: number): Promise<{ data: OnboardInspectOut; generated_at: number; note?: string }> {
  return postJSON(`/api/devices/${deviceId}/onboard-inspect`, {});
}

export interface OnboardCommitIn {
  basic?: DeviceWriteIn;
  modules?: string[];
  ifindex_persistent: 'enabled' | 'disabled' | 'unconfirmed';
  identity_apply?: boolean;
}

export function onboardCommit(deviceId: number, p: OnboardCommitIn): Promise<{ data: DeviceOut & { missing_steps_detail?: string[]; mib_match_note?: string; verify_note?: string }; generated_at: number; note?: string }> {
  return postJSON(`/api/devices/${deviceId}/onboard-commit`, p);
}

// ---- 端口级视图（B12；数据只来自 snmp 直采或采集面 VM，无数据如实空态）----

export interface DevicePortOut {
  if_index: number;
  if_name: string | null;
  if_descr: string | null;
  oper_status: string | null;
  admin_status: string | null;
  speed_bps: number | null;
  last_change_at: number | null;
  in_octets: number | null;
  out_octets: number | null;
  counter64: boolean;
  vm_rate_in_bps: number | null;
  vm_rate_out_bps: number | null;
  updated_at: number;
}

export interface PortsResultOut {
  rows: DevicePortOut[];
  total: number;
  source: string; // snmp_direct | stored
  inspected_at?: number;
  truncated?: boolean;
  notes?: string[];
  vm_flow_status?: string;
}

export function listDevicePorts(deviceId: number, status = 'all', live = true): Promise<{ data: PortsResultOut; generated_at: number; data_time: number | null; note?: string }> {
  const q = new URLSearchParams({ status, live: live ? '1' : '0' });
  return request(`/api/devices/${deviceId}/ports?${q.toString()}`);
}

// ---- 端点指向（endpoints 线：平台侧可编辑的部署后地址指向）----

export interface EndpointPointing {
  id: number;
  host_id: number;
  instance_id: number | null;
  component_key: string;
  endpoint: string;
  precheck_result: Record<string, unknown> | null;
  note: string;
  created_by: number | null;
  created_at: number;
  updated_at: number;
}

export interface EndpointResolvedRow {
  host_id: number;
  host_name: string;
  component_key: string;
  instance_id?: number;
  instance_name?: string;
  endpoint: string; // 解析结果（覆盖值或派生值）；缺位为空串（如实显形）
  source: 'derived' | 'overridden' | 'overridden_deploy';
  override?: EndpointPointing;
  note?: string;
}

export interface EndpointAffectedTarget {
  config_target_id: number;
  component_key: string;
  file_path: string;
  instance_id?: number;
  reason: string;
}

export interface EndpointSetOutcome {
  pointing: EndpointPointing;
  created: boolean;
  precheck: { reachable: boolean; http_code?: number; err_kind?: string; err_msg?: string };
  affected: EndpointAffectedTarget[];
  note: string;
}

export function listEndpoints(hostId?: number): Promise<{ data: EndpointResolvedRow[]; overrides: EndpointPointing[]; total: number; generated_at: number; note: string }> {
  const q = hostId != null ? `?host_id=${hostId}` : '';
  return request(`/api/endpoints${q}`);
}

export function precheckEndpoint(endpoint: string): Promise<{ data: { format_ok: boolean; reachable: boolean; endpoint?: string; http_code?: number; err_kind?: string; error?: string } }> {
  return request('/api/endpoints/precheck', { method: 'POST', body: JSON.stringify({ endpoint }) });
}

export function setEndpoint(p: { host_id: number; component_key: string; instance_id?: number; endpoint: string; note?: string }): Promise<{ data: EndpointSetOutcome }> {
  return request('/api/endpoints', { method: 'PUT', body: JSON.stringify(p) });
}

export function clearEndpoint(id: number): Promise<{ data: EndpointPointing }> {
  return request(`/api/endpoints/${id}`, { method: 'DELETE' });
}

// ---- 平台备份/恢复（B8，task-fix-backups；恢复=停服换文件口径）----

export interface BackupRow {
  id: number;
  kind: string;
  file_path: string;
  size_bytes: number;
  sha256: string;
  includes: string;
  status: string;
  created_at: number;
  file_name: string;
  sha256_short: string;
  key_included: boolean;
  created_by_name?: string;
}

export interface PendingRestoreInfo {
  backup_id: number;
  backup_file: string;
  sha256: string;
  pre_restore_backup_id: number;
  pre_restore_backup_file: string;
  restore_script: string;
  restore_mode: string;
  armed_by: string;
  armed_at: number;
}

export interface BackupsOut {
  data: BackupRow[];
  pending_restore: PendingRestoreInfo | null;
  restore_policy: { mode: string; min_role: string; key_included: boolean; note: string };
  generated_at: number;
}

export interface RestorePlanOut {
  restore_mode: string;
  backup_id: number;
  backup_file: string;
  sha256: string;
  pre_restore_backup_id: number;
  pre_restore_backup_file: string;
  restore_script: string;
  script_usage: string;
  steps: string[];
  note: string;
}

export function listBackups(): Promise<BackupsOut> {
  return request('/api/backups');
}

export function createBackup(): Promise<{ data: BackupRow; note: string; generated_at: number }> {
  return request('/api/backups', { method: 'POST', body: '{}' });
}

export function restoreBackup(id: number): Promise<{ data: RestorePlanOut; message: string; generated_at: number }> {
  return request(`/api/backups/${id}/restore`, { method: 'POST', body: '{}' });
}

// ---- 全局搜索一口（SPEC B14，task-h1-search 后端 + task-h2-search 前端消费）----

export interface GlobalSearchDeviceHit {
  id: number;
  name: string;
  mgmt_ip: string;
  vendor?: string;
  model?: string;
  device_type?: string;
  site?: string;
  status: string;
}

export interface GlobalSearchHostHit {
  id: number;
  name: string;
  mgmt_ip?: string;
  os?: string;
  site?: string;
  status: string;
}

export interface GlobalSearchComponentHit {
  id: number;
  key: string;
  name: string;
  display_name?: string;
  category: string;
  role?: string;
}

export interface GlobalSearchOIDHit {
  module: string;
  name: string;
  oid: string;
  kind: string;
}

export interface GlobalSearchOut {
  data: {
    query: string;
    limit: number;
    groups: {
      devices?: GlobalSearchDeviceHit[];
      hosts?: GlobalSearchHostHit[];
      components?: GlobalSearchComponentHit[];
      oids?: GlobalSearchOIDHit[];
    };
    counts: Record<string, number>;
    oid_scan?: { modules_scanned: number; truncated: boolean; unavailable?: string };
  };
  generated_at: number;
  data_time?: number;
  note?: string;
}

export function globalSearch(q: string, limit?: number): Promise<GlobalSearchOut> {
  const p = new URLSearchParams({ q });
  if (limit) p.set('limit', String(limit));
  return request(`/api/search?${p.toString()}`);
}

// ---- 采集质量查询（B11 L1，task-fix-placeholders：消费四源合成最近一轮投影）----

export interface QualityDeviceRow {
  device_id: number;
  device_name?: string;
  node_id: number;
  state: string;
  collect_cycle_sec?: number | null;
  last_sample_at?: number | null;
  evidence: string;
}

export interface QualityInstanceRow {
  instance_id: number;
  component_key?: string;
  host_id?: number;
  state: string;
  last_sample_at?: number | null;
  evidence: string;
}

export interface QualityMissingSeries {
  node_ref: string;
  selector: string;
  reason: string;
}

export interface QualityOut {
  available: boolean;
  unavailable_reason?: string;
  computed_at?: number | null;
  vm_reachable?: boolean | null;
  grey_all: boolean;
  silent_devices: QualityDeviceRow[];
  silent_instances: QualityInstanceRow[];
  freshness: QualityDeviceRow[];
  missing_series: QualityMissingSeries[];
  counts: Record<string, number>;
}

export interface QualitySilentDevicesOut {
  data: QualityOut;
  generated_at: number;
  data_time: number | null;
  note: string;
}

export function getQualitySilentDevices(): Promise<QualitySilentDevicesOut> {
  return request('/api/quality/silent-devices');
}

// 运行一轮四源合成（admin/operator；采集质量页/链路图共用既有接口）
export function runHealthSynthesis(): Promise<{ data: { computed_at: number; vm_reachable: boolean; grey_all: boolean; counts: Record<string, number> }; generated_at: number }> {
  return postJSON('/api/health/synthesis/run', {});
}

// ---- 原生日志检索 L1（返工书 6 日志页点亮：平台自身日志+部署/任务日志）----

export type LogSource = 'platform' | 'deploy' | 'task';

export interface LogRowOut {
  ts: number;
  level: 'info' | 'warn' | 'error';
  source: LogSource;
  message: string;
  ref_kind?: string;
  ref_id?: string;
  request_id?: string;
}

export interface LogsSearchIn {
  from?: number;
  to?: number;
  level?: '' | 'info' | 'warn' | 'error';
  keywords?: string[];
  sources?: LogSource[];
  cursor?: string;
  page_size?: number;
}

export interface LogsSearchOut {
  data: LogRowOut[];
  next_cursor: string;
  has_more: boolean;
  matched: Partial<Record<LogSource, number>>;
  scan_truncated: boolean;
  from: number;
  to: number;
  generated_at: number;
  data_time: number | null;
  note: string;
}

export function searchLogs(body: LogsSearchIn): Promise<LogsSearchOut> {
  return postJSON('/api/logs/search', body);
}

// ===== MIB 库域（change-017：品牌→版本包→文件→OID 四层 + 扫描根登记制 + zip 品牌包导入）=====

export interface MibBrandOut {
  key: string;
  name: string;
  fallback: boolean;
  enterprises?: number[];
  brand_key?: string;
  packages: number;
  verified: number;
  files: number;
  oids: number;
  unparsed_oids: number;
}

export function listMibBrands(): Promise<{ data: MibBrandOut[]; generated_at: number; note?: string }> {
  return request('/api/mib/brands');
}

export interface MibScanRootOut {
  id: number;
  path: string;
  label: string;
  enabled: number;
  registered_by: number | null;
  last_scan_at: number | null;
  created_at: number;
}

export function listMibScanRoots(): Promise<{ data: MibScanRootOut[]; total: number; note?: string }> {
  return request('/api/mib/scan-roots');
}

export function createMibScanRoot(path: string, label: string): Promise<{ data: MibScanRootOut; note?: string }> {
  return request('/api/mib/scan-roots', { method: 'POST', body: JSON.stringify({ path, label }) });
}

export interface MibCandidateFile {
  file_name: string;
  origin_path: string;
  sha256: string;
  size_bytes: number;
  module_name?: string;
  parse_ok: boolean;
  enterprise?: number[];
  under_mib2?: boolean;
}

export interface MibCandidate {
  id: string;
  brand_key: string;
  brand_clue?: string;
  clue_key?: string;
  name: string;
  version?: string;
  kind: 'files' | 'zip' | 'single';
  source_path: string;
  staging_dir?: string;
  files: MibCandidateFile[];
  diff: 'new' | 'changed' | 'unchanged' | 'conflict';
  diff_note?: string;
  warnings?: string[];
  is_zip?: boolean;
  zip_size?: number;
  enterprises?: number[];
  under_mib2?: boolean;
}

export interface MibScanCounts {
  root_files: number;
  skipped: number;
  candidates: number;
  staged_files: number;
  diff: Record<string, number>;
}

export interface MibScanResult {
  scan_root_id: number;
  root: string;
  staging_run_dir: string;
  candidates: MibCandidate[];
  counts: MibScanCounts;
  warnings?: string[];
}

export interface MibIngestOutcome {
  key: string;
  brand_key: string;
  name: string;
  version: string;
  status: 'ingested' | 'quarantined' | 'skipped_unchanged' | 'skipped_conflict' | 'failed_conflict';
  package_id?: number;
  used_version?: string;
  oid_count?: number;
  files: number;
  compile?: MibCompileReport;
  note?: string;
}

export function runMibScan(scanRootId: number): Promise<{ data: MibScanResult; task_id: number; note?: string }> {
  return request('/api/mib-scans', { method: 'POST', body: JSON.stringify({ scan_root_id: scanRootId }) });
}

export function confirmMibScan(scanRootId: number, only?: string[], versionOverrides?: Record<string, string>): Promise<{ data: { outcomes: MibIngestOutcome[]; scan: MibScanResult }; task_id: number; note?: string }> {
  return request('/api/mib-scans/confirm', {
    method: 'POST',
    body: JSON.stringify({
      scan_root_id: scanRootId,
      ...(only ? { only } : {}), // 未传 only 不伪造空数组：后端契约「only 白名单空=全部」（N-1 修复）
      version_overrides: versionOverrides ?? {},
    }),
  });
}

export interface MibFileOut {
  id: number;
  package_id: number;
  file_name: string;
  module_name: string | null;
  sha256: string;
  size_bytes: number;
  parse_status: 'verified' | 'failed';
  error_detail: Array<{ file: string; line: number; symbol?: string; module?: string; check: string; message: string }> | null;
  origin_path: string | null;
  created_at: number;
}

export function getMibPackage(id: number): Promise<{ data: MibPackageOut; files: MibFileOut[]; manifest_state: string; note?: string }> {
  return request(`/api/mib-packages/${id}`);
}

export function toggleMibPackage(id: number, enabled: 0 | 1): Promise<{ data: MibPackageOut; note?: string }> {
  return request(`/api/mib-packages/${id}`, { method: 'PATCH', body: JSON.stringify({ enabled }) });
}

export interface MibZipImportOutcome extends MibIngestOutcome {}

// zip 品牌包导入（multipart；坏包/冲突/校验未过 422 如实回 outcome）
export async function importMibZip(form: { file: File; name?: string; version?: string; brand?: string }): Promise<{ data: MibZipImportOutcome; note?: string }> {
  const headers = new Headers();
  const fd = new FormData();
  fd.append('file', form.file);
  if (form.name) fd.append('name', form.name);
  if (form.version) fd.append('version', form.version);
  if (form.brand) fd.append('brand', form.brand);
  const resp = await fetch('/api/mib-packages/import', { method: 'POST', headers, body: fd });
  const text = await resp.text();
  let body: any = null;
  try {
    body = text ? JSON.parse(text) : null;
  } catch {
    throw new ApiRequestError(resp.status, { code: 'bad_json', message: libT('api.err.badJson', { s: resp.status }) });
  }
  const hasOutcome = resp.status === 422 && body?.data && typeof body.data === 'object';
  if (!resp.ok && !hasOutcome) {
    throw new ApiRequestError(resp.status, (body ?? { code: 'http_error', message: `HTTP ${resp.status}` }) as ApiError);
  }
  return body; // 422（坏包整包拒绝）也回 outcome——如实呈现
}

// ---- 集群部署模板层契约（M-03 缺口批；0019 迁移：模板档位/按组下发/集群级终判）----

export interface ClusterTierPresetOut {
  key: string;
  kind: 'mixed' | 'tiered';
  name: string;
  shards: number | null;
  replication_factor: number | null;
  nodes_hint: string;
  note: string;
}

export interface ClusterNodeSpecIO {
  host_id: number;
  roles: ('insert' | 'select' | 'storage' | 'auth')[];
}

export interface ClusterSpecIO {
  tier: 'mixed' | 'tiered';
  shards: number;
  replication_factor: number;
  nodes: ClusterNodeSpecIO[];
  scale_note?: string;
}

export interface DeployPlanTemplateOut {
  id: number;
  name: string;
  plan_skeleton: string | null;
  step_manifest: string | null;
  version: number;
  enabled: boolean;
  description: string | null;
  created_at: number;
  updated_at: number;
  cluster_spec?: string | null;
}

export function listDeployPlanTemplates(name = ''): Promise<{ data: DeployPlanTemplateOut[]; total: number; generated_at: number; note?: string }> {
  return request(`/api/deploy-plan-templates${name ? `?name=${encodeURIComponent(name)}` : ''}`);
}

export function createDeployPlanTemplate(p: { name: string; cluster_spec?: string; description?: string; enabled?: number }): Promise<{ data: DeployPlanTemplateOut; generated_at: number }> {
  return postJSON('/api/deploy-plan-templates', p);
}

export function updateDeployPlanTemplate(id: number, p: { cluster_spec?: string; enabled?: number; description?: string }): Promise<{ data: DeployPlanTemplateOut; generated_at: number }> {
  return putJSON(`/api/deploy-plan-templates/${id}`, p);
}

export interface ClusterGroupOut {
  id: number;
  template_id: number;
  template_name: string;
  template_version: number;
  tier: string;
  spec_snapshot: unknown;
  order_ids: number[];
  status: 'planning' | 'failed_planning' | 'dispatched' | 'verdict_green' | 'verdict_nongreen' | 'rolled_back' | 'rollback_incomplete';
  failure_detail?: string;
  verdict?: unknown;
  scale_note?: string;
  auth_credential_id?: number | null;
  auto_verdict_at?: number | null;
  auto_verdict_error?: string;
  rollback_order_ids?: number[];
  isolation_base: number;
  upgrade_state?: ClusterUpgradeStateOut;
  progress?: ClusterGroupProgressOut;
  created_at: number;
  updated_at: number;
}

// 组内订单步骤进度（实时进度条数据面；后端现算透出）。
export interface ClusterOrderProgressOut {
  order_id: number;
  kind: 'install' | 'retire' | 'upgrade';
  status: string;
  steps_total: number;
  steps_done: number;
  failed_step: number; // -1=无失败步
}

export interface ClusterGroupProgressOut {
  orders: ClusterOrderProgressOut[];
  steps_total: number;
  steps_done: number;
  active: boolean;
  state: 'in_flight' | 'succeeded' | 'failed' | 'rolled_back' | 'other';
}

//  整群滚动升级状态（组行 upgrade_state 原样透传）。
export interface ClusterUpgradeStateOut {
  status: 'rolling' | 'stopped' | 'done' | 'rolling_back' | 'rolled_back' | 'rollback_stopped';
  direction: 'upgrade' | 'rollback';
  target_version: string;
  nodes: Array<{ host_id: number; order_id?: number }>;
  current: number;
  order_ids: number[];
  pre_versions?: Record<string, Record<string, { version_id: number; version: string }>>;
  stop_reason?: string;
  started_at: number;
  finished_at?: number;
}

export interface ClusterEndpointProbeOut {
  node_index: number;
  host_id: number;
  role: string;
  component: string;
  url: string;
  state: 'up' | 'down' | 'unknown';
  http_status?: number;
  err?: string;
  elapsed_ms: number;
}

export interface ClusterVerdictOut {
  overall: 'green' | 'nongreen' | '';
  conditions: Record<string, { ok: boolean; detail: string }>;
  unknown_nodes: number[];
  probes: ClusterEndpointProbeOut[];
  evaluated_at: number;
  note: string;
  trigger?: string; // manual|auto_deploy（回滚批次不再生成部署式终判）
  rollback_check?: ClusterRollbackCheckOut;
}

// 回滚验空结论（与部署终判分开记账：判净空不判健康）。
export interface ClusterRollbackCheckOut {
  overall: 'clean' | 'not_clean';
  detail: string;
  evaluated_at: number;
  trigger?: string;
}

export function listClusterTierPresets(): Promise<{ data: ClusterTierPresetOut[]; total: number; generated_at: number; note?: string }> {
  return request('/api/cluster-tier-presets');
}

export function createClusterDeployGroup(p: {
  template_id: number;
  exec_mode: 'dry_run' | 'execute';
  artifacts?: Record<string, { source: 'local_file'; path: string }>;
  versions?: Record<string, number>;
  scale_ack: boolean;
}): Promise<{ data: ClusterGroupOut; orders: number[]; generated_at: number; note?: string }> {
  return postJSON('/api/cluster-deploy-groups', p);
}

export function listClusterDeployGroups(templateId?: number): Promise<{ data: ClusterGroupOut[]; total: number; generated_at: number }> {
  return request(`/api/cluster-deploy-groups${templateId ? `?template_id=${templateId}` : ''}`);
}

export function getClusterDeployGroup(id: number): Promise<{ data: ClusterGroupOut; generated_at: number }> {
  return request(`/api/cluster-deploy-groups/${id}`);
}

export function runClusterGroupVerdict(id: number): Promise<{ data: ClusterVerdictOut; group: ClusterGroupOut; generated_at: number; note?: string }> {
  return postJSON(`/api/cluster-deploy-groups/${id}/verdict`, {});
}

// 方案 B 组合下单（五步成组）：构成含 vmauth 必带、整群锁一版、整组同通道。
export function createClusterGroupDirect(p: {
  name: string;
  tier: 'mixed' | 'tiered';
  shards: number;
  replication_factor: number;
  version: string;
  nodes: ClusterNodeSpecIO[];
  vmauth_username: string;
  vmauth_password: string;
  exec_mode: 'dry_run' | 'execute';
  deploy_mode: 'docker' | 'systemd';
  scale_ack: boolean;
}): Promise<{ data: ClusterGroupOut; orders: number[]; generated_at: number; note?: string }> {
  return postJSON('/api/cluster-deploy-groups/direct', p);
}

export function startClusterUpgrade(id: number, version: string): Promise<{ data: { group_id: number; upgrade_state: ClusterUpgradeStateOut }; generated_at: number; note?: string }> {
  return postJSON(`/api/cluster-deploy-groups/${id}/upgrade`, { version });
}

export function rollbackClusterUpgrade(id: number): Promise<{ data: { group_id: number; upgrade_state: ClusterUpgradeStateOut }; generated_at: number; note?: string }> {
  return postJSON(`/api/cluster-deploy-groups/${id}/upgrade-rollback`, {});
}

export function rollbackClusterGroup(id: number): Promise<{ data: { group_id: number; retire_order_ids: number[]; failures: Array<{ host_id: number; component_key: string; reason: string }> }; generated_at: number; note?: string }> {
  return postJSON(`/api/cluster-deploy-groups/${id}/rollback`, {});
}
// ---- 站内事件中心（B17：GET /api/events） ----

export type EventSeverity = 'info' | 'warn' | 'error';

export interface PlatformEventOut {
  id: number;
  kind: string;
  severity: string;
  title: string;
  detail?: string;
  source?: string;
  ref_type?: string;
  ref_id?: number | string | null;
  read?: boolean;
  read_at?: number | null;
  created_at: number;
  // 兼容本地开发垫片字段（Go 后端 B17 以 detail / ref_type / read 为准）
  message?: string;
  ref_kind?: string;
}

export interface PlatformEventListOut {
  data: PlatformEventOut[];
  page: number;
  page_size: number;
  total: number;
  unread_total: number;
  generated_at: number;
  data_time: number | null;
  note?: string;
}

export function listEvents(query = ''): Promise<PlatformEventListOut> {
  return request(`/api/events${query ? `?${query}` : ''}`);
}


// ===== 总包收回（2026-11-25）：①配置管理 / ②整单回滚 / ⑤升级预览 API =====
export interface RollbackPreviewConfigOut {
  target_id?: number;
  file_path?: string;
  from_version_id?: number;
  to_version_id?: number;
  to_version_no?: number;
  promote_active: boolean;
  action: 'restore' | 'keep';
  reason?: string;
}

export interface RollbackPreviewItemOut {
  host_id: number;
  host_name: string;
  component_key: string;
  action: 'restore' | 'skip';
  reason?: string;
  from_version?: string;
  to_version?: string;
  to_version_id?: number;
  prev_order_id?: number;
  config?: RollbackPreviewConfigOut | null;
}

export interface OrderRollbackPreviewOut {
  order_id: number;
  order_type: string;
  order_status: string;
  mode?: 'deploy_order' | 'config_version';
  blocked?: string;
  in_flight_order_id?: number;
  items: RollbackPreviewItemOut[];
  restorable: number;
  config_rollback?: { target_id: number; component_key: string; from_version_id: number; to_version_id: number; to_version_no: number } | null;
}

export interface OrderRollbackResultOut {
  order_id: number;
  task_id: number | null;
  replay: boolean;
  mode: string;
  preview: OrderRollbackPreviewOut;
}

export function getOrderRollbackPreview(id: number): Promise<{ data: OrderRollbackPreviewOut; generated_at: number }> {
  return request(`/api/deploy-orders/${id}/rollback-preview`);
}

export function rollbackDeployOrder(id: number): Promise<{ data: OrderRollbackResultOut; generated_at: number; note?: string }> {
  return postJSON(`/api/deploy-orders/${id}/rollback`, {});
}

// ：失败步重试（检查点续装——POST /api/deploy-orders/:id/resume；
// 失败步复位 pending、已成功检查点保留，同订单续跑，不新建订单）。
export function resumeDeployOrder(id: number): Promise<{ data: DeployOrderOut; generated_at: number; note?: string }> {
  return postJSON(`/api/deploy-orders/${id}/resume`, {});
}

export interface CarryHunkOut {
  id: number;
  kind: 'manual' | 'difference' | 'template';
  status?: 'clean' | 'conflict';
  base_start: number;
  base_lines: string[];
  mine_lines: string[];
  new_lines: string[];
  default_carry: boolean;
}

export interface UpgradeCarryOut {
  target_id: number;
  file_path: string;
  format: string;
  current: { version_id: number; version_no: number; status: string; origin: string; is_active: boolean; content: string };
  base: { known: boolean; version_id?: number; version_no?: number; content?: string };
  render: string;
  mode: 'three_way' | 'two_way';
  hunks: CarryHunkOut[];
  template_changes: CarryHunkOut[];
  inputs_hash: string;
  default_content: string;
}

export interface UpgradePreviewOut {
  component_key: string;
  host_id: number;
  host_name: string;
  instance_id: number;
  current_version: string;
  target_version: string;
  target_version_id: number;
  carry: UpgradeCarryOut | null;
  carry_unavailable_reason?: string;
}

export function previewUpgrade(p: { component_key: string; host_id: number; version_id: number }): Promise<{ data: UpgradePreviewOut; generated_at: number }> {
  return postJSON('/api/deploy-plans/upgrade-preview', p);
}

export interface LinkedConfigTargetOut {
  target_id: number;
  carrier: string;
  file_path: string;
  format: string;
  version_count: number;
  active_version_no: number | null;
  link_basis: string; // anchor_instance | deploy_plan_name
}

export interface ConfigManagementRowOut {
  instance_id: number;
  instance_name: string;
  instance_status: string;
  host_id: number;
  host_name: string;
  host_mgmt_ip: string;
  component_key: string;
  component_name: string;
  component_version: string; // 实例登记版本；空=未登记
  target_id: number | null; // null=该实例无受管配置文件
  file_path: string;
  format: string;
  active_version_id: number | null;
  active_version_no: number | null;
  active_content_hash: string;
  version_count: number;
  latest_version_id: number | null;
  latest_version_no: number | null;
  latest_version_status: string;
  drift_status: string; // drift_status 原值；未纳管=空串
  last_drift_check_at: number | null;
  health: string; // 健康合成原值；无记录=unknown
  health_computed_at: number | null;
  last_change_at: number | null;
  last_change_by: string;
  last_change_action: string;
  demo: boolean;
  cluster_group_id?: number | null;
  linked_targets: LinkedConfigTargetOut[]; // ：真版本所在载体目标的显式关联
}

export interface ConfigManagementCountsOut {
  hosts: number;
  instances: number;
  targets: number;
  unmanaged_instances: number;
  drift: Record<string, number>;
  health: Record<string, number>;
  // ：已下线实例数（本页只列在装——0 须与「无历史」区分的口径注解）
  undeployed_instances: number;
}

export function getAIModel(): Promise<{ data: { base_url: string; model: string; key_set: boolean } }> {
  return request('/api/settings/ai-model');
}
export function putAIModel(body: { base_url: string; model: string; key?: string }): Promise<{ data: { base_url: string; model: string; key_set: boolean } }> {
  return putJSON('/api/settings/ai-model', body);
}
export function panelNL(body: { text: string; context?: string }): Promise<{ data: { panel: { title: string; promql: string; unit: string; panel_type: string }; metrics_sampled: boolean } }> {
  return postJSON('/api/panel-builder/nl', body);
}
export function configGenNL(body: { text: string; device_ids?: number[]; target_instance_id?: number; version_id?: number; context?: string; external_target?: { file_path: string; format: string } }): Promise<{ data: { intent: { engine: string; metrics: string[] }; result: unknown }; generated_at: number }> {
  return postJSON('/api/configgen/nl', body);
}

export function listConfigManagement(): Promise<{ data: ConfigManagementRowOut[]; counts: ConfigManagementCountsOut; total: number; generated_at: number; data_time: number | null }> {
  return request('/api/config-management');
}

export interface ConfigBackfillReportOut {
  trigger: string;
  scanned_instances: number;
  skipped_undeployed: number;
  skipped_demo: number;
  no_config_files: number;
  already_managed: number;
  created_targets: number;
  created: Array<{ instance_id: number; target_id: number; host_name: string; component_key: string; file_path: string; source: string }>;
  errors: string[];
}

export function backfillConfigTargets(): Promise<{ data: ConfigBackfillReportOut; generated_at: number }> {
  return postJSON('/api/config-management/backfill', {});
}

export interface ConfigVersionMetaOut {
  id: number;
  version_no: number;
  origin: string;
  status: string;
  content_hash: string;
  engine: string;
  created_at: number;
  artifact: unknown;
}

export function listConfigTargetVersions(targetId: number): Promise<{ data: ConfigVersionMetaOut[]; total: number; generated_at: number; data_time: number | null }> {
  return request(`/api/config-targets/${targetId}/versions`);
}

export interface ConfigDispatchIn {
  content_hash: string;
  expected_active_hash?: string;
  gate4_confirm?: boolean;
  deletion_confirm?: boolean;
  exec_mode?: 'dry_run' | 'execute';
}

export function dispatchConfigVersion(versionId: number, p: ConfigDispatchIn): Promise<{ data: { order_id: number; replay: boolean; note?: string }; generated_at: number; note?: string }> {
  return postJSON(`/api/config-versions/${versionId}/dispatch`, p);
}

// 分组下发（缺口① C 案）：配对/三件套版本同单——全员落地后联合终判、判败整组回滚。
export interface GroupDispatchMemberIn extends ConfigDispatchIn {
  version_id: number;
}

export function dispatchConfigGroup(p: { exec_mode?: 'dry_run' | 'execute'; members: GroupDispatchMemberIn[] }): Promise<{ data: { order_id: number; replay: boolean; note?: string }; generated_at: number; note?: string }> {
  return postJSON('/api/configgen/dispatch-group', p);
}

export function rollbackConfigVersion(versionId: number): Promise<{ data: { order_id: number; replay: boolean; note?: string }; generated_at: number; note?: string }> {
  return postJSON(`/api/config-versions/${versionId}/rollback`, {});
}

// 漂移对账（后端 DriftCheckResult 实际返回结构；driftCheckConfigTarget 与
// runConfigDriftCheck 共用此类型——对齐前旧类型写的 drift_status 字段后端从不返回）

export interface ConfigDriftCheckOut {
  target_id: number;
  check_via: string;
  result: string; // in_sync|drifted|host_unreachable|never_dispatched
  platform_active_hash: string | null;
  host_observed_hash: string | null;
  diff_summary?: unknown;
  checked_at: number;
  note?: string;
}

export function runConfigDriftCheck(targetId: number): Promise<{ data: ConfigDriftCheckOut; generated_at: number }> {
  return postJSON(`/api/config-targets/${targetId}/drift-check`, {});
}

export function adoptConfigTarget(targetId: number): Promise<{ data: { version: ConfigVersionFull | null; created: boolean; cred_refs_mapped: number; note?: string }; generated_at: number }> {
  return postJSON(`/api/config-targets/${targetId}/adopt`, {});
}

export function adoptConfirmConfigVersion(versionId: number): Promise<{ data: { version: ConfigVersionFull | null; previous_active_version_id: number }; generated_at: number }> {
  return postJSON(`/api/config-versions/${versionId}/adopt-confirm`, {});
}

// 巡检（B10 最小集）

// ---------- 面板构建器（优先2） ----------
export interface PanelDef {
  title: string;
  source: 'component' | 'snmp';
  promql: string;
  unit?: string;
  kind?: string;
  metric?: string;
  job?: string;
  device_id?: number;
  symbol?: string;
  oid?: string;
  // 第四包件一（构建器改版）新增，全部可选；旧构建不带
  viz?: PanelViz;
  graph_mode?: string;
  layout?: 'single' | 'multi' | 'aggregate';
  part?: 'main' | 'agg' | 'topn' | 'list';
  group_key?: string;
  nature?: 'percent' | 'counter' | 'capacity' | 'status' | 'gauge';
  instant?: boolean;
  legend?: string;
  enum?: Record<string, string>;
  thresholds?: Array<{ value: number; color: string }>;
  grid_pos?: GridPos;
  object_zh?: string;
  object_en?: string;
  semantic_zh?: string;
  semantic_en?: string;
  module?: string;
  facet?: string;
  objects?: PanelObjectRef[];
  series_count?: number;
  //  状态集形态（snmp_exporter 状态集：状态名在同名标签里、当前状态行值=1）。
  // 标记随定义落库往返（legacyPick 恢复旧构建靠对象展开携带，不丢标记），构建器
  // 前端不按它分流渲染——语义全在后端 builder 链。
  state_set?: boolean;
}

export interface PanelBuild {
  id: number;
  name: string;
  uid: string;
  datasource_id: number;
  definition: string;
  last_grafana_instance_id?: number;
  last_grafana_ds_uid: string;
  last_dispatched_at?: number;
  last_error: string;
  created_by: string;
  created_at: number;
  updated_at: number;
}

export interface PanelCatalogGroup {
  job: string;
  metrics: string[];
  truncated: boolean;
}

export interface PanelPreviewRow {
  title: string;
  promql: string;
  status: 'ok' | 'no_data' | 'error';
  reason?: string;
  series_total?: number;
  series?: Array<{ metric: Record<string, string>; values: Array<[number, string]> }>;
}

export function getPanelCatalog(datasourceId: number): Promise<{ data: { datasource_id: number; groups: PanelCatalogGroup[] } }> {
  return request(`/api/panel-builder/catalog?datasource_id=${datasourceId}`);
}

export function assemblePanels(items: Array<{ source: string; job?: string; metric?: string; device_id?: number; symbol?: string }>): Promise<{ data: { panels: PanelDef[] } }> {
  return postJSON('/api/panel-builder/assemble', { items });
}

export function previewPanels(body: { datasource_id: number; panels: Array<{ title: string; promql: string }>; range_minutes: number }): Promise<{ data: { panels: PanelPreviewRow[]; start: number; end: number; step: number } }> {
  return postJSON('/api/panel-builder/preview', body);
}

export function listPanelBuilds(): Promise<{ data: PanelBuild[] }> {
  return request('/api/panel-builds');
}

export function createPanelBuild(body: { name: string; datasource_id: number; panels: PanelDef[] }): Promise<{ data: PanelBuild }> {
  return postJSON('/api/panel-builds', body);
}

export function updatePanelBuild(id: number, body: { name: string; datasource_id: number; panels: PanelDef[] }): Promise<{ data: PanelBuild }> {
  return putJSON(`/api/panel-builds/${id}`, body);
}

export function deletePanelBuild(id: number): Promise<{ data: { deleted: number } }> {
  return del(`/api/panel-builds/${id}`);
}

export function getGrafanaDatasources(instanceId: number, credentialId: number): Promise<{ data: Array<{ uid: string; name: string; type: string; url: string }> }> {
  return request(`/api/panel-builder/grafana-datasources?instance_id=${instanceId}&credential_id=${credentialId}`);
}

export function dispatchPanelBuild(id: number, body: { grafana_instance_id: number; grafana_credential_id: number; grafana_datasource_uid: string; lang?: 'zh' | 'en' }): Promise<{ data: { dashboard_uid: string; grafana_base: string; grafana_version: string; panels: number } }> {
  return postJSON(`/api/panel-builds/${id}/dispatch`, body);
}

export interface PanelMapping {
  symbol: string;
  oid: string;
  mib: string;
  kind: string;
  title: string;
  unit: string;
  verified: boolean;
}

export function getPanelMappings(): Promise<{ data: PanelMapping[] }> {
  return request('/api/mib/panel-mappings');
}

// ---- 第四包件一：面板构建器改版（对象清单 / 指标三级树 / 勾选即出图）＋ 全站语言偏好 ----

export type PanelViz = 'timeseries' | 'gauge' | 'stat' | 'state' | 'table';

export interface GridPos { x: number; y: number; w: number; h: number }

export interface PanelObjectRef { kind: 'device' | 'instance'; id: number }

export interface PanelBuilderObject {
  kind: 'device' | 'instance';
  id: number;
  name: string;
  ip: string;
  status: string;
  component_key?: string;
  host_name?: string;
  vendor?: string;
  model?: string;
  device_type?: string;
}

export function getPanelBuilderObjects(): Promise<{ data: { devices: PanelBuilderObject[]; instances: PanelBuilderObject[] } }> {
  return request('/api/panel-builder/objects');
}

export interface PanelTreeMetric {
  source: 'snmp' | 'component';
  metric: string;
  job?: string;
  module?: string;
  name_zh: string;
  name_en: string;
  syntax?: string;
  unit?: string;
  description?: string;
  mapped: boolean;
  has_data: boolean;
  viz: PanelViz;
  nature: string;
}

export interface PanelTreeFacet { key: string; name_zh: string; name_en: string; metrics: PanelTreeMetric[] }

export interface PanelTreeComponent { key: string; source: 'snmp' | 'component'; name_zh: string; name_en: string; facets: PanelTreeFacet[] }

export function getPanelBuilderTree(body: { datasource_id: number; objects: PanelObjectRef[]; include_uncollected?: boolean }): Promise<{ data: { components: PanelTreeComponent[]; notes: string[] } }> {
  return postJSON('/api/panel-builder/tree', body);
}

export interface PanelPick { source: 'snmp' | 'component'; metric: string; job?: string; module?: string }

export interface ComposedPanel extends PanelDef {
  status: 'ok' | 'no_data' | 'error';
  reason?: string;
  series?: Array<{ metric: Record<string, string>; values: Array<[number, string]> }>;
  series_total?: number;
  rows?: Array<{ labels: Record<string, string>; value: string }>;
}

export function composePanels(body: { datasource_id: number; objects: PanelObjectRef[]; picks: PanelPick[]; range_minutes: number }): Promise<{ data: { panels: ComposedPanel[]; start: number; end: number; step: number } }> {
  return postJSON('/api/panel-builder/compose', body);
}

export function getMyPreferences(): Promise<{ data: { lang?: string }; persisted: boolean }> {
  return request('/api/me/preferences');
}

export function putMyPreferences(body: { lang: 'zh' | 'en' }): Promise<{ data: { lang?: string }; persisted: boolean }> {
  return putJSON('/api/me/preferences', body);
}

// ---- SSH 一键启用设备 SNMP（2026-12-10 原项目功能补齐）----
export interface SSHBrandOut {
  key: string; name_cn: string; name_en: string; verified: boolean; source: string;
}
export interface SSHDetectOut {
  brand: string; brand_name: string; verified: boolean; fingerprint: string;
  snmp_enabled: boolean | null; status_raw: string; detect_raw: string;
}
export interface SSHParamsIn {
  version: 'v2c' | 'v3'; community?: string;
  v3_user?: string; v3_auth_proto?: string; v3_auth_pass?: string;
  v3_priv_proto?: string; v3_priv_pass?: string;
  sys_name?: string; sys_location?: string; sys_contact?: string;
}
export interface SSHPlanOut {
  brand: string; brand_name: string; verified: boolean; commands: string[]; hash: string;
}
export interface SSHStepOut { seq: number; command: string; output: string; ok: boolean; error?: string }
export interface SSHExecuteOut {
  brand: string; verified: boolean; fingerprint: string; steps: SSHStepOut[];
  verify_ok: boolean; verify_detail: string; sys_descr?: string;
}
export interface SSHTargetIn { credential_id?: number | null; ssh_user?: string; ssh_port?: number }

export function listSSHBrands(): Promise<{ data: SSHBrandOut[] }> {
  return request('/api/ssh-snmp/brands');
}
export function sshSNMPDetect(deviceId: number, p: SSHTargetIn): Promise<{ data: SSHDetectOut }> {
  return postJSON(`/api/devices/${deviceId}/ssh-snmp/detect`, p);
}
export function sshSNMPPlan(deviceId: number, brand: string, params: SSHParamsIn): Promise<{ data: { plan: SSHPlanOut; source: string; note: string } }> {
  return postJSON(`/api/devices/${deviceId}/ssh-snmp/plan`, { brand, params });
}
export function sshSNMPExecute(deviceId: number, p: SSHTargetIn & { brand: string; params: SSHParamsIn; plan_hash: string }): Promise<{ data: SSHExecuteOut }> {
  return postJSON(`/api/devices/${deviceId}/ssh-snmp/execute`, p);
}
export function putDeviceSSHBinding(deviceId: number, credentialId: number | null, sshPort: number): Promise<{ data: DeviceOut }> {
  return putJSON(`/api/devices/${deviceId}/ssh-binding`, { credential_id: credentialId, ssh_port: sshPort });
}

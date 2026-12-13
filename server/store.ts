import crypto from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import * as yaml from 'js-yaml';

export type UserRole = 'admin' | 'operator' | 'viewer';

export interface UserRecord {
  id: number;
  username: string;
  password_hash: string;
  role: UserRole;
  status: string;
  failed_attempts: number;
  locked_until: number | null;
  last_login_at: number | null;
  created_at: number;
  updated_at: number;
}

export interface SessionRecord {
  token: string;
  user_id: number;
  expires_at: number;
  created_at: number;
}

export interface PortEntry {
  port: number;
  protocol: string;
  exposure: string;
  note?: string;
}

export interface ComponentRecord {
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
  ports: PortEntry[];
  depends_on: string[];
  config_files: Array<{ name: string; format: string }>;
  effect_mode: string;
  scan_evidence: {
    config_dir: string;
    files: string[];
    primary_compose_refs: string[];
    companion_compose_refs: string[];
  };
  created_at: number;
}

export interface ComponentVersionRecord {
  id: number;
  component_id: number;
  version: string;
  image_digest: string;
  image_digest_oci: string;
  digest_pending: number;
  verify_status: string;
  ports: PortEntry[] | null;
  depends_on: string[] | null;
  config_templates: unknown;
  effect_mode: string;
  min_agent_version: string;
  is_default: number;
  note: string;
  created_at: number;
}

export interface EffectMatrixRecord {
  component_id: number;
  config_kind: string;
  effect_action: string;
  effect_mode: string;
  effect_signal: string;
  verified: number;
  note: string;
  updated_at: number;
}

export interface HostRecord {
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
  host_key_fingerprint: string | null;
  created_at: number;
  updated_at: number;
  retired_at: number | null;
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
}

export interface ComponentInstanceRecord {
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

export interface AgentStateRecord {
  host_id: number;
  status: 'online' | 'late' | 'offline' | 'not_installed' | 'unknown';
  agent_version: string;
  agent_token?: string;
  last_seen_at: number | null;
  note: string;
}

export interface DeviceGroupRecord {
  id: number;
  name: string;
  remark: string | null;
  created_at: number;
}

export interface DeviceRecord {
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
}

export interface OIDSelectionRecord {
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

export interface DevicePortRecord {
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

export interface CredentialRecord {
  id: number;
  name: string;
  kind: 'snmp_v2c' | 'snmp_v3' | 'device_config_ssh';
  secret_encrypted: string;
  secret_masked: string;
  owner_scope: string | null;
  valid_until: number | null;
  status: string;
  v3_security_level: string | null;
  v3_auth_protocol: string | null;
  v3_auth_passphrase_ref: string | null;
  v3_priv_protocol: string | null;
  v3_priv_passphrase_ref: string | null;
  v3_username: string | null;
  v3_context: string | null;
  last_check_at: number | null;
  last_check_result: string | null;
  created_at: number;
  updated_at: number;
}

export interface V3VerificationRecord {
  id: number;
  model: string;
  firmware: string;
  exporter_version: string;
  tested_params: unknown;
  result: string;
  evidence_ref: string;
  created_at: number;
}

export interface ConfigTargetRecord {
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
  created_at: number;
  updated_at: number;
}

export interface ConfigVersionRecord {
  id: number;
  target_id: number;
  version_no: number;
  origin: string;
  base_version_id: number | null;
  content: string;
  content_hash: string;
  status: string;
  engine: string;
  artifact: unknown;
  validation_result: unknown;
  validated_at: number | null;
  created_by: number | null;
  created_at: number;
}

export interface MetricDictionaryRecord {
  id: number;
  metric_key: string;
  source: string;
  unit: string;
  description: string;
  created_by: number | null;
  created_at: number;
}

export interface DeviceConfigTemplateRecord {
  id: number;
  name: string;
  kind: string;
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
}

export interface TemplateVariableRecord {
  id: number;
  scope: string;
  ref_kind: string | null;
  ref_id: number;
  var_key: string;
  var_value: string | null;
  secret_raw: string | null;
  credential_id: number | null;
  is_secret: boolean;
  description: string | null;
  created_by: number | null;
  created_at: number;
  updated_at: number;
}

export interface MibPackageRecord {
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
  enabled: number;
  origin: 'upload' | 'scan' | 'preset';
  brand_key: string;
  folder_path: string | null;
  content_hash: string | null;
  modules: string[];
}

export interface MibFileRecord {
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

export interface MibScanRootRecord {
  id: number;
  path: string;
  label: string;
  enabled: number;
  registered_by: number | null;
  last_scan_at: number | null;
  created_at: number;
}

export interface OidTreeNodeRecord {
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
}

export interface DeployOrderRecord {
  id: number;
  task_id: number | null;
  order_type: string;
  plan_hash: string;
  status: string;
  targets: unknown;
  steps: {
    hosts: Array<{
      host_id: number;
      host_name: string;
      mgmt_ip: string;
      status: string;
      failure_class?: string;
      failure_msg?: string;
      preflight?: unknown;
      steps: Array<{
        seq: number;
        component_key: string;
        stage: string;
        action: string;
        status: string;
        detail?: unknown;
        error_class?: string;
        error?: string;
        checkpoint?: boolean;
      }>;
    }>;
  };
  reconciliation: unknown;
  idempotency_key: string | null;
  created_by: number | null;
  started_at: number | null;
  finished_at: number | null;
  created_at: number;
}

export interface TaskEventRecord {
  seq: number;
  type: 'progress' | 'log' | 'state' | 'done';
  payload: Record<string, unknown>;
  created_at: number;
}

export interface TaskRecord {
  id: number;
  kind: string;
  title: string;
  status: 'queued' | 'running' | 'succeeded' | 'failed' | 'partial_failed' | 'cancelled';
  progress: number;
  idempotency_key: string;
  payload: Record<string, unknown> | null;
  result: Record<string, unknown> | null;
  error_class?: string;
  error_msg?: string;
  created_by: number | null;
  created_by_name: string;
  started_at: number | null;
  finished_at: number | null;
  heartbeat_at: number | null;
  created_at: number;
  events: TaskEventRecord[];
  cancelled: boolean;
}

export interface EndpointPointingRecord {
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

export interface BackupRecord {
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

export interface PendingRestoreRecord {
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

export interface AuditLogRecord {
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

export interface PlatformLogRecord {
  id: number;
  ts: number;
  level: 'info' | 'warn' | 'error';
  source: 'platform' | 'deploy' | 'task';
  message: string;
  ref_kind?: string;
  ref_id?: string;
  request_id?: string;
}

export interface PlatformEventRecord {
  id: number;
  kind: string;
  severity: 'info' | 'warn' | 'error';
  title: string;
  message: string;
  ref_kind?: string;
  ref_id?: string;
  read_at: number | null;
  created_at: number;
}

export interface GraphNodeRecord {
  id: number;
  kind: 'component_instance' | 'host' | 'device' | 'device_port';
  ref_id: string;
  label: string;
  layer: string;
  host_id: number | null;
  state: 'ok' | 'warn' | 'down' | 'unknown' | 'grey';
  state_computed_at: number | null;
  data_time: number | null;
  created_at: number;
  updated_at: number;
}

export interface GraphEdgeRecord {
  id: number;
  src_node_id: number;
  dst_node_id: number;
  origin: 'config_ref' | 'discovery' | 'deploy';
  relation: string;
  state: string;
  last_seen_at: number | null;
  created_at: number;
  updated_at: number;
}

export interface EdgeBindingRecord {
  id: number;
  edge_id: number;
  metric_key: string;
  role: 'primary' | 'aux';
  unit: string;
  source_table: string;
  derived_formula: string;
  verified: number;
  created_at: number;
}

export interface HealthSynthesisRecord {
  computed_at: number;
  vm_reachable: boolean;
  grey_all: boolean;
  counts: Record<string, number>;
}

const UPSTREAM_REPOS: Record<string, string> = {
  'snmp-exporter': 'prometheus/snmp_exporter',
  telegraf: 'influxdata/telegraf',
  categraf: 'flashcatcloud/categraf',
  'victoria-metrics': 'VictoriaMetrics/VictoriaMetrics',
  vmagent: 'VictoriaMetrics/VictoriaMetrics',
  vmalert: 'VictoriaMetrics/VictoriaMetrics',
  alertmanager: 'prometheus/alertmanager',
  'blackbox-exporter': 'prometheus/blackbox_exporter',
  alloy: 'grafana/alloy',
  grafana: 'grafana/grafana',
  'ipmi-exporter': 'prometheus-community/ipmi_exporter',
  loki: 'grafana/loki',
  'redfish-exporter': 'jenningsloy318/redfish_exporter',
  'syslog-ng': 'syslog-ng/syslog-ng',
  promtail: 'grafana/promtail',
  pyroscope: 'grafana/pyroscope',
  tempo: 'grafana/tempo',
};

const DOCKER_TEMPLATES = new Set(['victoria-metrics', 'blackbox-exporter']);

export const BRAND_DICT: Array<{ key: string; name: string; enterprises: number[]; aliases: string[]; fallback: boolean }> = [
  { key: 'standard', name: '标准 MIB', enterprises: [], aliases: ['ietf', 'iana', 'rfc', 'standard'], fallback: true },
  { key: 'unclassified', name: '未归类', enterprises: [], aliases: ['unclassified'], fallback: true },
  { key: 'huawei', name: '华为', enterprises: [2011], aliases: ['huawei', '华为'], fallback: false },
  { key: 'h3c', name: '华三', enterprises: [25506], aliases: ['h3c', '华三', '新华三'], fallback: false },
  { key: 'cisco', name: '思科', enterprises: [9], aliases: ['cisco', '思科'], fallback: false },
  { key: 'juniper', name: 'Juniper', enterprises: [2636], aliases: ['juniper', '瞻博'], fallback: false },
  { key: 'arista', name: 'Arista', enterprises: [30065], aliases: ['arista'], fallback: false },
  { key: 'dell', name: '戴尔', enterprises: [674], aliases: ['dell', '戴尔'], fallback: false },
  { key: 'hp', name: '惠普', enterprises: [11], aliases: ['hp', 'hpe', '惠普'], fallback: false },
  { key: 'vmware', name: 'VMware', enterprises: [6876], aliases: ['vmware'], fallback: false },
  { key: 'lenovo', name: '联想', enterprises: [19046], aliases: ['lenovo', '联想'], fallback: false },
  { key: 'net-snmp', name: 'Net-SNMP', enterprises: [8072, 2021], aliases: ['net-snmp', 'netsnmp', 'ucd-snmp', 'ucd'], fallback: false },
];

export const CONFIG_KIND_BY_COMPONENT: Record<string, string> = {
  'victoria-metrics': '自身参数',
  vmagent: '抓取配置',
  'snmp-exporter': 'snmp.yml',
  vmalert: '告警规则',
  alertmanager: '路由配置',
  grafana: 'provisioning/各自配置',
  loki: '各自配置',
};

export const EFFECT_SIGNAL_BY_COMPONENT: Record<string, string> = {
  'victoria-metrics': '进程重启后 GET /health 返回 OK（官方端点）',
  'snmp-exporter': '进程起来 + 9116 /metrics 可读（TCP 双条件）',
};

export const EFFECT_OVERRIDE_BY_COMPONENT: Record<string, { action: string; mode: string; signal: string; verified: number }> = {
  'victoria-metrics': {
    action: 'restart',
    mode: 'restart',
    signal: '进程重启后 GET /health 返回 OK（官方端点）',
    verified: 0,
  },
  vmalert: {
    action: 'signal',
    mode: 'reload',
    signal: '规则先校验（validate）通过、再发 SIGHUP 热重载；生效证据=校验通过 + SIGHUP 发出且进程存活',
    verified: 1,
  },
};

export const OID_BLACKLIST: Record<string, string> = {
  '1.3.6.1.2.1.4.21': 'RFC 1213 ipRouteTable（大型路由表高基数与阻塞风险）',
  '1.3.6.1.2.1.4.22': 'RFC 1213 ipNetToMediaTable（ARP 表高基数风险）',
  '1.3.6.1.2.1.4.24': 'IP-FORWARD-MIB inetCidrRouteTable（BGP 全表百万行风险）',
  '1.3.6.1.2.1.17.4.3': 'BRIDGE-MIB dot1dTpFdbTable（MAC 转发表高基数风险）',
  '1.3.6.1.2.1.2.2.1.5': 'ifSpeed（32 位速率上限 4.29Gbps，请用 ifHighSpeed 1.3.6.1.2.1.31.1.1.1.15）',
};

export const PRESET_OID_TREES: Record<string, OidTreeNodeRecord[]> = {
  'SNMPv2-MIB': [
    { oid: '1.3.6.1.2.1.1', name: 'system', kind: 'node', access: 'not-accessible', syntax: 'OBJECT IDENTIFIER', description: 'RFC 3418 system 组根' },
    { oid: '1.3.6.1.2.1.1.1', name: 'sysDescr', kind: 'scalar', access: 'read-only', syntax: 'DisplayString', description: '系统描述原文' },
    { oid: '1.3.6.1.2.1.1.2', name: 'sysObjectID', kind: 'scalar', access: 'read-only', syntax: 'OBJECT IDENTIFIER', description: '厂商识别企业 OID' },
    { oid: '1.3.6.1.2.1.1.3', name: 'sysUpTime', kind: 'scalar', access: 'read-only', syntax: 'TimeTicks', unit: '10ms ticks', description: '设备运行时长（32 位约 497 天回绕）' },
    { oid: '1.3.6.1.2.1.1.4', name: 'sysContact', kind: 'scalar', access: 'read-write', syntax: 'DisplayString', description: '系统联系人' },
    { oid: '1.3.6.1.2.1.1.5', name: 'sysName', kind: 'scalar', access: 'read-write', syntax: 'DisplayString', description: '系统主机名' },
    { oid: '1.3.6.1.2.1.1.6', name: 'sysLocation', kind: 'scalar', access: 'read-write', syntax: 'DisplayString', description: '设备物理位置' },
    { oid: '1.3.6.1.2.1.1.7', name: 'sysServices', kind: 'scalar', access: 'read-only', syntax: 'Integer32', description: '服务层级位图' },
  ],
  'IF-MIB': [
    { oid: '1.3.6.1.2.1.2.2.1', name: 'ifTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF IfEntry', index: ['ifIndex'], description: '接口基础表（RFC 2863）' },
    { oid: '1.3.6.1.2.1.2.2.1.2', name: 'ifDescr', kind: 'column', access: 'read-only', syntax: 'DisplayString', index: ['ifIndex'], description: '接口描述' },
    { oid: '1.3.6.1.2.1.2.2.1.5', name: 'ifSpeed', kind: 'column', access: 'read-only', syntax: 'Gauge32', unit: 'bps', index: ['ifIndex'], blacklist: OID_BLACKLIST['1.3.6.1.2.1.2.2.1.5'], description: '32 位接口速率（已列黑名单，请用 ifHighSpeed）' },
    { oid: '1.3.6.1.2.1.2.2.1.7', name: 'ifAdminStatus', kind: 'column', access: 'read-write', syntax: 'INTEGER', enum: { '1': 'up', '2': 'down', '3': 'testing' }, index: ['ifIndex'], description: '接口管理状态' },
    { oid: '1.3.6.1.2.1.2.2.1.8', name: 'ifOperStatus', kind: 'column', access: 'read-only', syntax: 'INTEGER', enum: { '1': 'up', '2': 'down', '3': 'testing', '4': 'unknown', '5': 'dormant', '6': 'notPresent', '7': 'lowerLayerDown' }, index: ['ifIndex'], description: '接口运行状态' },
    { oid: '1.3.6.1.2.1.2.2.1.9', name: 'ifLastChange', kind: 'column', access: 'read-only', syntax: 'TimeTicks', unit: '10ms ticks', index: ['ifIndex'], description: '状态最后变化 sysUpTime' },
    { oid: '1.3.6.1.2.1.2.2.1.13', name: 'ifInDiscards', kind: 'column', access: 'read-only', syntax: 'Counter32', unit: 'packets', index: ['ifIndex'], description: '入向丢包计数' },
    { oid: '1.3.6.1.2.1.2.2.1.14', name: 'ifInErrors', kind: 'column', access: 'read-only', syntax: 'Counter32', unit: 'packets', index: ['ifIndex'], description: '入向错包计数' },
    { oid: '1.3.6.1.2.1.2.2.1.19', name: 'ifOutDiscards', kind: 'column', access: 'read-only', syntax: 'Counter32', unit: 'packets', index: ['ifIndex'], description: '出向丢包计数' },
    { oid: '1.3.6.1.2.1.2.2.1.20', name: 'ifOutErrors', kind: 'column', access: 'read-only', syntax: 'Counter32', unit: 'packets', index: ['ifIndex'], description: '出向错包计数' },
    { oid: '1.3.6.1.2.1.31.1.1', name: 'ifXTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF IfXEntry', index: ['ifName'], description: '接口扩展 64 位计数器表' },
    { oid: '1.3.6.1.2.1.31.1.1.1.1', name: 'ifName', kind: 'column', access: 'read-only', syntax: 'DisplayString', index: ['ifIndex'], description: '接口名称（关联键 lookup）' },
    { oid: '1.3.6.1.2.1.31.1.1.1.6', name: 'ifHCInOctets', kind: 'column', access: 'read-only', syntax: 'Counter64', unit: 'octets', index: ['ifIndex'], description: '64 位入流量字节数' },
    { oid: '1.3.6.1.2.1.31.1.1.1.7', name: 'ifHCInUcastPkts', kind: 'column', access: 'read-only', syntax: 'Counter64', unit: 'packets', index: ['ifIndex'], description: '64 位入单播包数' },
    { oid: '1.3.6.1.2.1.31.1.1.1.10', name: 'ifHCOutOctets', kind: 'column', access: 'read-only', syntax: 'Counter64', unit: 'octets', index: ['ifIndex'], description: '64 位出流量字节数' },
    { oid: '1.3.6.1.2.1.31.1.1.1.11', name: 'ifHCOutUcastPkts', kind: 'column', access: 'read-only', syntax: 'Counter64', unit: 'packets', index: ['ifIndex'], description: '64 位出单播包数' },
    { oid: '1.3.6.1.2.1.31.1.1.1.15', name: 'ifHighSpeed', kind: 'column', access: 'read-only', syntax: 'Gauge32', unit: 'Mbps', index: ['ifIndex'], description: '接口标称速率（Mbps，利用率合法分母）' },
  ],
  'ENTITY-MIB': [
    { oid: '1.3.6.1.2.1.47.1.1.1', name: 'entPhysicalTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF EntPhysicalEntry', index: ['entPhysicalIndex'], description: '物理实体部件表' },
    { oid: '1.3.6.1.2.1.47.1.1.1.1.2', name: 'entPhysicalDescr', kind: 'column', access: 'read-only', syntax: 'SnmpAdminString', index: ['entPhysicalIndex'], description: '部件描述' },
    { oid: '1.3.6.1.2.1.47.1.1.1.1.4', name: 'entPhysicalContainedIn', kind: 'column', access: 'read-only', syntax: 'PhysicalIndexOrZero', index: ['entPhysicalIndex'], description: '父部件索引' },
    { oid: '1.3.6.1.2.1.47.1.1.1.1.5', name: 'entPhysicalClass', kind: 'column', access: 'read-only', syntax: 'PhysicalClass', enum: { '1': 'other', '3': 'chassis', '5': 'container', '6': 'powerSupply', '7': 'fan', '8': 'sensor', '9': 'module', '10': 'port' }, index: ['entPhysicalIndex'], description: '部件类别' },
    { oid: '1.3.6.1.2.1.47.1.1.1.1.7', name: 'entPhysicalName', kind: 'column', access: 'read-only', syntax: 'SnmpAdminString', index: ['entPhysicalIndex'], description: '部件名称' },
    { oid: '1.3.6.1.2.1.47.1.1.1.1.11', name: 'entPhysicalSerialNum', kind: 'column', access: 'read-only', syntax: 'SnmpAdminString', index: ['entPhysicalIndex'], description: '部件序列号' },
  ],
  'ENTITY-SENSOR-MIB': [
    { oid: '1.3.6.1.2.1.99.1.1.1', name: 'entPhySensorTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF EntPhySensorEntry', index: ['entPhysicalIndex'], description: '物理传感器读数表' },
    { oid: '1.3.6.1.2.1.99.1.1.1.1.1', name: 'entPhySensorType', kind: 'column', access: 'read-only', syntax: 'EntitySensorDataType', enum: { '8': 'celsius', '10': 'rpm', '5': 'watts', '4': 'amperes', '3': 'voltsAC' }, index: ['entPhysicalIndex'], description: '传感器读数类型' },
    { oid: '1.3.6.1.2.1.99.1.1.1.1.4', name: 'entPhySensorValue', kind: 'column', access: 'read-only', syntax: 'EntitySensorValue', index: ['entPhysicalIndex'], description: '传感器数值' },
    { oid: '1.3.6.1.2.1.99.1.1.1.1.5', name: 'entPhySensorOperStatus', kind: 'column', access: 'read-only', syntax: 'EntitySensorStatus', enum: { '1': 'ok', '2': 'unavailable', '3': 'nonoperational' }, index: ['entPhysicalIndex'], description: '传感器运行状态' },
  ],
  'HOST-RESOURCES-MIB': [
    { oid: '1.3.6.1.2.1.25.3.3.1.2', name: 'hrProcessorLoad', kind: 'column', access: 'read-only', syntax: 'Integer32', unit: 'percent', index: ['hrDeviceIndex'], ranges: '0..100', description: '处理器过去一分钟负载百分比' },
    { oid: '1.3.6.1.2.1.25.2.2', name: 'hrMemorySize', kind: 'scalar', access: 'read-only', syntax: 'KBytes', unit: 'KBytes', description: '物理内存总容量' },
  ],
  'UPS-MIB': [
    { oid: '1.3.6.1.2.1.33.1.2.1', name: 'upsBatteryStatus', kind: 'scalar', access: 'read-only', syntax: 'INTEGER', enum: { '1': 'unknown', '2': 'batteryNormal', '3': 'batteryLow', '4': 'batteryDepleted' }, description: 'UPS 电池状态' },
    { oid: '1.3.6.1.2.1.33.1.2.2', name: 'upsSecondsOnBattery', kind: 'scalar', access: 'read-only', syntax: 'NonNegativeInteger', unit: 'seconds', description: '电池供电持续秒数' },
    { oid: '1.3.6.1.2.1.33.1.2.3', name: 'upsEstimatedMinutesRemaining', kind: 'scalar', access: 'read-only', syntax: 'PositiveInteger', unit: 'minutes', description: '预计剩余供电分钟' },
    { oid: '1.3.6.1.2.1.33.1.2.4', name: 'upsEstimatedChargeRemaining', kind: 'scalar', access: 'read-only', syntax: 'Integer32', unit: 'percent', ranges: '0..100', description: '预计剩余电量百分比' },
    { oid: '1.3.6.1.2.1.33.1.4.1', name: 'upsOutputSource', kind: 'scalar', access: 'read-only', syntax: 'INTEGER', enum: { '1': 'other', '2': 'none', '3': 'normal', '4': 'bypass', '5': 'battery', '6': 'booster', '7': 'reducer' }, description: 'UPS 输出来源' },
    { oid: '1.3.6.1.2.1.33.1.6.1', name: 'upsAlarmsPresent', kind: 'scalar', access: 'read-only', syntax: 'Gauge32', description: '当前活动告警数量' },
  ],
  'LLDP-MIB': [
    { oid: '1.0.8802.1.1.2.1.4.1.1', name: 'lldpRemTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF LldpRemEntry', index: ['lldpRemTimeMark', 'lldpRemLocalPortNum', 'lldpRemIndex'], description: 'LLDP 远端邻居表' },
    { oid: '1.0.8802.1.1.2.1.4.1.1.4', name: 'lldpRemChassisIdSubtype', kind: 'column', access: 'read-only', syntax: 'LldpChassisIdSubtype', index: ['lldpRemTimeMark', 'lldpRemLocalPortNum', 'lldpRemIndex'], description: '邻居机箱 ID 类型' },
    { oid: '1.0.8802.1.1.2.1.4.1.1.5', name: 'lldpRemChassisId', kind: 'column', access: 'read-only', syntax: 'LldpChassisId', index: ['lldpRemTimeMark', 'lldpRemLocalPortNum', 'lldpRemIndex'], description: '邻居机箱 ID' },
    { oid: '1.0.8802.1.1.2.1.4.1.1.6', name: 'lldpRemPortIdSubtype', kind: 'column', access: 'read-only', syntax: 'LldpPortIdSubtype', index: ['lldpRemTimeMark', 'lldpRemLocalPortNum', 'lldpRemIndex'], description: '邻居端口 ID 类型' },
    { oid: '1.0.8802.1.1.2.1.4.1.1.7', name: 'lldpRemPortId', kind: 'column', access: 'read-only', syntax: 'LldpPortId', index: ['lldpRemTimeMark', 'lldpRemLocalPortNum', 'lldpRemIndex'], description: '邻居端口 ID' },
    { oid: '1.0.8802.1.1.2.1.4.1.1.9', name: 'lldpRemSysName', kind: 'column', access: 'read-only', syntax: 'SnmpAdminString', index: ['lldpRemTimeMark', 'lldpRemLocalPortNum', 'lldpRemIndex'], description: '邻居系统名' },
    { oid: '1.0.8802.1.1.2.1.4.1.1.10', name: 'lldpRemSysDesc', kind: 'column', access: 'read-only', syntax: 'SnmpAdminString', index: ['lldpRemTimeMark', 'lldpRemLocalPortNum', 'lldpRemIndex'], description: '邻居系统描述' },
  ],
  'BRIDGE-MIB': [
    { oid: '1.3.6.1.2.1.17.1.1', name: 'dot1dBaseBridgeAddress', kind: 'scalar', access: 'read-only', syntax: 'MacAddress', description: '网桥 MAC 地址' },
    { oid: '1.3.6.1.2.1.17.1.2', name: 'dot1dBaseNumPorts', kind: 'scalar', access: 'read-only', syntax: 'Integer32', description: '网桥端口数' },
    { oid: '1.3.6.1.2.1.17.4.3', name: 'dot1dTpFdbTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF Dot1dTpFdbEntry', blacklist: OID_BLACKLIST['1.3.6.1.2.1.17.4.3'], description: 'MAC 转发表（高基数黑名单）' },
  ],
  'RFC1213-MIB': [
    { oid: '1.3.6.1.2.1.4.1', name: 'ipForwarding', kind: 'scalar', access: 'read-write', syntax: 'INTEGER', enum: { '1': 'forwarding', '2': 'not-forwarding' }, description: 'IP 转发开关' },
    { oid: '1.3.6.1.2.1.4.21', name: 'ipRouteTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF IpRouteEntry', blacklist: OID_BLACKLIST['1.3.6.1.2.1.4.21'], description: 'IP 路由表（黑名单）' },
  ],
  'ENTITY-STATE-MIB': [
    { oid: '1.3.6.1.2.1.131.1.1.1', name: 'entStateTable', kind: 'table', access: 'not-accessible', syntax: 'SEQUENCE OF EntStateEntry', index: ['entPhysicalIndex'], description: '实体管理/运行/告警状态表' },
    { oid: '1.3.6.1.2.1.131.1.1.1.2', name: 'entStateAdmin', kind: 'column', access: 'read-write', syntax: 'EntityAdminState', index: ['entPhysicalIndex'], description: '实体管理状态' },
    { oid: '1.3.6.1.2.1.131.1.1.1.3', name: 'entStateOper', kind: 'column', access: 'read-only', syntax: 'EntityOperState', index: ['entPhysicalIndex'], description: '实体运行状态' },
  ],
  'SNMP-FRAMEWORK-MIB': [
    { oid: '1.3.6.1.6.3.10.2.1.1', name: 'snmpEngineID', kind: 'scalar', access: 'read-only', syntax: 'SnmpEngineID', description: 'SNMP 引擎唯一标识' },
    { oid: '1.3.6.1.6.3.10.2.1.2', name: 'snmpEngineBoots', kind: 'scalar', access: 'read-only', syntax: 'Integer32', description: 'SNMP 引擎重启次数' },
    { oid: '1.3.6.1.6.3.10.2.1.3', name: 'snmpEngineTime', kind: 'scalar', access: 'read-only', syntax: 'Integer32', unit: 'seconds', description: 'SNMP 引擎运行时长' },
  ],
};

export function nowMs(): number {
  return Date.now();
}

export function sha256Hex(input: string | Buffer): string {
  return crypto.createHash('sha256').update(input).digest('hex');
}

export function shortFp(sha: string): string {
  return sha.length > 12 ? sha.slice(0, 12) : sha;
}

export function canonicalVersion(v: string): string {
  const s = v.trim();
  if ((s.startsWith('v') || s.startsWith('V')) && s.length > 1 && s[1] >= '0' && s[1] <= '9') {
    return s.slice(1);
  }
  return s;
}

export function compareVersions(a: string, b: string): number {
  const pa = canonicalVersion(a).split(/[^0-9]+/).filter(Boolean).map((n) => parseInt(n, 10));
  const pb = canonicalVersion(b).split(/[^0-9]+/).filter(Boolean).map((n) => parseInt(n, 10));
  const len = Math.max(pa.length, pb.length);
  for (let i = 0; i < len; i++) {
    const va = pa[i] ?? 0;
    const vb = pb[i] ?? 0;
    if (va !== vb) return va - vb;
  }
  return a.localeCompare(b);
}

export function upstreamRepoFor(componentKey: string): string | null {
  return UPSTREAM_REPOS[componentKey] ?? null;
}

export function releaseUrlFor(componentKey: string, version: string): string {
  const repo = upstreamRepoFor(componentKey);
  if (!repo || !version) return '';
  return `https://github.com/${repo}/releases/tag/${version}`;
}

export function dockerChannelCovered(key: string): boolean {
  return DOCKER_TEMPLATES.has(key);
}

export function layerOf(key: string): string {
  if (key === 'victoria-metrics') return 'store';
  if (key === 'grafana') return 'present';
  if (key === 'vmalert' || key === 'alertmanager') return 'ingest';
  return 'collect';
}

export function isDemoLabel(name: string): boolean {
  return name.startsWith('[演示]');
}

export function normalizeBrandKey(clue: string): string {
  const lower = clue.trim().toLowerCase();
  for (const b of BRAND_DICT) {
    if (b.key === lower || b.aliases.some((a) => a.toLowerCase() === lower)) {
      return b.key;
    }
  }
  return '';
}

export function brandByEnterprise(ent: number): string | null {
  for (const b of BRAND_DICT) {
    if (b.enterprises.includes(ent)) return b.key;
  }
  return null;
}

export function hashPassword(password: string): string {
  const salt = crypto.randomBytes(16).toString('hex');
  const derived = crypto.scryptSync(password, salt, 32).toString('hex');
  return `${salt}:${derived}`;
}

export function verifyPassword(password: string, stored: string): boolean {
  const [salt, hash] = stored.split(':');
  if (!salt || !hash) return false;
  const derived = crypto.scryptSync(password, salt, 32).toString('hex');
  return crypto.timingSafeEqual(Buffer.from(hash, 'hex'), Buffer.from(derived, 'hex'));
}

export function maskSecret(raw: string): string {
  if (!raw) return '****';
  if (raw.length <= 4) return '****';
  return `${raw.slice(0, 2)}***${raw.slice(-2)}`;
}

export function isHex64(s: string): boolean {
  return /^[0-9a-f]{64}$/.test(s);
}

export function createStore(rootDir: string) {
  const seq: Record<string, number> = {};
  const nextId = (table: string): number => {
    seq[table] = (seq[table] ?? 0) + 1;
    return seq[table];
  };

  const state = {
    schemaVersion: 17,
    seedChecksum: '',
    seedLoaded: false,
    demoSeeded: false,
    registryDataTime: nowMs(),
    masterKeyDone: false,
    masterKeyFingerprint: null as string | null,
    masterKeyBytes: null as Buffer | null,
    users: [] as UserRecord[],
    sessions: new Map<string, SessionRecord>(),
    components: [] as ComponentRecord[],
    componentVersions: [] as ComponentVersionRecord[],
    effectMatrix: [] as EffectMatrixRecord[],
    hosts: [] as HostRecord[],
    instances: [] as ComponentInstanceRecord[],
    agentStates: new Map<number, AgentStateRecord>(),
    agentRegCodes: new Map<string, { hostId: number; code: string; expiresAt: number }>(),
    deviceGroups: [] as DeviceGroupRecord[],
    devices: [] as DeviceRecord[],
    oidSelections: [] as OIDSelectionRecord[],
    devicePorts: new Map<number, DevicePortRecord[]>(),
    credentials: [] as CredentialRecord[],
    v3Verifications: [] as V3VerificationRecord[],
    configTargets: [] as ConfigTargetRecord[],
    configVersions: [] as ConfigVersionRecord[],
    metricDictionary: [] as MetricDictionaryRecord[],
    templates: [] as DeviceConfigTemplateRecord[],
    templateVariables: [] as TemplateVariableRecord[],
    mibPackages: [] as MibPackageRecord[],
    mibFiles: [] as MibFileRecord[],
    mibScanRoots: [] as MibScanRootRecord[],
    lastScanResults: new Map<number, unknown>(),
    oidTreesByModule: new Map<string, OidTreeNodeRecord[]>(),
    presetModuleNames: [] as string[],
    deployOrders: [] as DeployOrderRecord[],
    tasks: [] as TaskRecord[],
    taskListeners: new Map<number, Set<(ev: TaskEventRecord) => void>>(),
    endpoints: [] as EndpointPointingRecord[],
    backups: [] as BackupRecord[],
    pendingRestore: null as PendingRestoreRecord | null,
    auditLogs: [] as AuditLogRecord[],
    platformLogs: [] as PlatformLogRecord[],
    platformEvents: [] as PlatformEventRecord[],
    graphNodes: [] as GraphNodeRecord[],
    graphEdges: [] as GraphEdgeRecord[],
    edgeBindings: [] as EdgeBindingRecord[],
    graphLayouts: new Map<string, { view: string; node_id: string; x: number; y: number; collapsed: boolean; updated_at: number }>(),
    healthSynthesis: null as HealthSynthesisRecord | null,
  };

  function appendPlatformLog(level: 'info' | 'warn' | 'error', source: 'platform' | 'deploy' | 'task', message: string, extra?: { ref_kind?: string; ref_id?: string; request_id?: string }) {
    state.platformLogs.unshift({
      id: nextId('platform_logs'),
      ts: nowMs(),
      level,
      source,
      message,
      ref_kind: extra?.ref_kind,
      ref_id: extra?.ref_id,
      request_id: extra?.request_id,
    });
    if (state.platformLogs.length > 2000) {
      state.platformLogs.length = 2000;
    }
  }

  function appendAudit(entry: Omit<AuditLogRecord, 'id' | 'created_at'> & { created_at?: number }) {
    const row: AuditLogRecord = {
      id: nextId('audit_log'),
      actor_id: entry.actor_id,
      actor_name: entry.actor_name,
      action: entry.action,
      target_type: entry.target_type,
      target_id: entry.target_id,
      config_version_from: entry.config_version_from,
      config_version_to: entry.config_version_to,
      diff_summary: entry.diff_summary,
      result: entry.result,
      error_class: entry.error_class,
      task_id: entry.task_id,
      detail: entry.detail,
      created_at: entry.created_at ?? nowMs(),
    };
    state.auditLogs.unshift(row);
    return row;
  }

  function appendPlatformEvent(ev: Omit<PlatformEventRecord, 'id' | 'created_at'>) {
    const row: PlatformEventRecord = {
      id: nextId('platform_events'),
      ...ev,
      created_at: nowMs(),
    };
    state.platformEvents.unshift(row);
    return row;
  }

  function appendTaskEvent(task: TaskRecord, type: TaskEventRecord['type'], payload: Record<string, unknown>) {
    const seqNo = (task.events[task.events.length - 1]?.seq ?? 0) + 1;
    const ev: TaskEventRecord = { seq: seqNo, type, payload, created_at: nowMs() };
    task.events.push(ev);
    task.heartbeat_at = ev.created_at;
    const listeners = state.taskListeners.get(task.id);
    if (listeners) {
      for (const fn of listeners) {
        try {
          fn(ev);
        } catch {
          // ignore closed listener
        }
      }
    }
    return ev;
  }

  function createTask(params: {
    kind: string;
    title: string;
    idempotency_key: string;
    payload: Record<string, unknown> | null;
    created_by: number | null;
    created_by_name: string;
  }): TaskRecord {
    const ts = nowMs();
    const t: TaskRecord = {
      id: nextId('tasks'),
      kind: params.kind,
      title: params.title,
      status: 'queued',
      progress: 0,
      idempotency_key: params.idempotency_key,
      payload: params.payload,
      result: null,
      created_by: params.created_by,
      created_by_name: params.created_by_name,
      started_at: null,
      finished_at: null,
      heartbeat_at: ts,
      created_at: ts,
      events: [],
      cancelled: false,
    };
    state.tasks.unshift(t);
    appendTaskEvent(t, 'state', { status: 'queued', progress: 0 });
    appendPlatformLog('info', 'task', `任务 #${t.id} 已入队: ${t.title}`, { ref_kind: 'task', ref_id: String(t.id) });
    return t;
  }

  // ---- Load seeds from backend/seed/components.yaml ----
  function loadComponentsYaml() {
    const yamlPath = path.join(rootDir, 'backend', 'seed', 'components.yaml');
    if (!fs.existsSync(yamlPath)) {
      appendPlatformLog('warn', 'platform', 'components.yaml 未找到，跳过组件种子');
      return;
    }
    const raw = fs.readFileSync(yamlPath);
    state.seedChecksum = sha256Hex(raw);
    const doc = yaml.load(raw.toString('utf8')) as {
      schema_version: number;
      components: Array<{
        key: string;
        name: string;
        display_name: string;
        role: string;
        origin: string;
        tier: string;
        optional: boolean;
        category: string;
        data_mode_applies: boolean;
        image?: { ref: string; source_tag: string; digest_pending: boolean };
        ports?: PortEntry[];
        depends_on?: string[];
        health_probe?: { type: string; endpoint?: string; verified?: boolean; note?: string };
        config_files?: Array<{ name: string; format: string }>;
        effect_mode: string;
        effect_note?: string;
        versions?: Array<{
          version: string;
          image_digest?: string;
          image_digest_oci?: string;
          digest_pending?: boolean;
          verify_status?: string;
          note?: string;
        }>;
        scan_evidence?: {
          config_dir: string;
          files: string[];
          primary_compose_refs: string[];
          companion_compose_refs: string[];
        };
      }>;
    };
    const ts = nowMs();
    for (const c of doc.components ?? []) {
      const comp: ComponentRecord = {
        id: nextId('components'),
        key: c.key,
        name: c.name,
        display_name: c.display_name,
        role: c.role,
        origin: c.origin,
        optional: c.optional ? 1 : 0,
        tier: c.tier,
        category: c.category,
        description: c.role,
        image_ref: c.image?.ref ?? '',
        image_source_tag: c.image?.source_tag ?? '',
        digest_pending: 1,
        data_mode_applies: c.data_mode_applies ? 1 : 0,
        health_probe: c.health_probe ?? { type: 'none' },
        ports: c.ports ?? [],
        depends_on: c.depends_on ?? [],
        config_files: c.config_files ?? [],
        effect_mode: c.effect_mode,
        scan_evidence: {
          config_dir: c.scan_evidence?.config_dir ?? '',
          files: c.scan_evidence?.files ?? [],
          primary_compose_refs: c.scan_evidence?.primary_compose_refs ?? [],
          companion_compose_refs: c.scan_evidence?.companion_compose_refs ?? [],
        },
        created_at: ts,
      };
      state.components.push(comp);

      // Effect matrix
      const kind = CONFIG_KIND_BY_COMPONENT[c.key] ?? '各自配置';
      const ov = EFFECT_OVERRIDE_BY_COMPONENT[c.key];
      let effectAction = c.effect_mode === 'restart' ? 'restart' : 'pending_verify';
      let effectMode = 'restart';
      let signal = EFFECT_SIGNAL_BY_COMPONENT[c.key] ?? '';
      let verified = c.effect_mode === 'restart' ? 1 : 0;
      let note = c.effect_note ?? '';
      if (ov) {
        effectAction = ov.action;
        effectMode = ov.mode;
        signal = ov.signal;
        verified = ov.verified;
      }
      if (!signal && verified === 0) {
        note = `待核实，按重启处理、下发锁定（SPEC 8.5）${note ? '；' + note : ''}`;
      }
      state.effectMatrix.push({
        component_id: comp.id,
        config_kind: kind,
        effect_action: effectAction,
        effect_mode: effectMode,
        effect_signal: signal,
        verified,
        note,
        updated_at: ts,
      });

      // Component versions
      const compVers: ComponentVersionRecord[] = [];
      const seenCanonical = new Set<string>();
      for (const v of c.versions ?? []) {
        const canon = canonicalVersion(v.version);
        if (seenCanonical.has(canon)) continue;
        seenCanonical.add(canon);
        const cv: ComponentVersionRecord = {
          id: nextId('component_versions'),
          component_id: comp.id,
          version: canon,
          image_digest: v.image_digest ?? '',
          image_digest_oci: v.image_digest_oci ?? '',
          digest_pending: v.digest_pending ? 1 : 0,
          verify_status: v.verify_status === 'verified' ? 'verified' : 'pending_verify',
          ports: comp.ports,
          depends_on: comp.depends_on,
          config_templates: comp.config_files,
          effect_mode: comp.effect_mode,
          min_agent_version: '',
          is_default: 0,
          note: v.note ?? '',
          created_at: ts,
        };
        compVers.push(cv);
        state.componentVersions.push(cv);
      }

      // Assign exactly one default per component (prefer verified + digest_pending === 0)
      if (compVers.length > 0) {
        const verifiedPool = compVers.filter((v) => v.verify_status === 'verified' && v.digest_pending === 0);
        const pool = verifiedPool.length > 0 ? verifiedPool : compVers;
        let best = pool[0];
        for (const cand of pool.slice(1)) {
          const cmp = compareVersions(cand.version, best.version);
          if (cmp > 0 || (cmp === 0 && cand.id > best.id)) {
            best = cand;
          }
        }
        best.is_default = 1;
      }
    }
    state.seedLoaded = true;
    state.registryDataTime = ts;
  }

  function loadPresetMibs() {
    for (const [mod, nodes] of Object.entries(PRESET_OID_TREES)) {
      state.oidTreesByModule.set(mod, nodes);
      state.presetModuleNames.push(mod);
    }
    // Also read /backend/seed/mibs/*.txt to record files under standard preset package
    const mibDir = path.join(rootDir, 'backend', 'seed', 'mibs');
    if (fs.existsSync(mibDir)) {
      const files = fs.readdirSync(mibDir).filter((f) => f.endsWith('.txt'));
      if (files.length > 0) {
        const ts = nowMs();
        const pkgId = nextId('mib_packages');
        const modNames = files.map((f) => f.replace(/\.txt$/, ''));
        const pkg: MibPackageRecord = {
          id: pkgId,
          vendor: 'IETF / RFC 标准库',
          name: 'ietf-standard-seed',
          version: '2026.1',
          file_path: mibDir,
          compile_status: 'verified',
          compile_error: null,
          oid_count: Object.values(PRESET_OID_TREES).reduce((acc, arr) => acc + arr.length, 0),
          source: '平台内置种子（backend/seed/mibs）',
          applicable_models: '通用标准 MIB（SNMPv2/IF/ENTITY/HOST-RESOURCES/UPS）',
          applicable_firmware: null,
          uploaded_by: null,
          created_at: ts,
          enabled: 1,
          origin: 'preset',
          brand_key: 'standard',
          folder_path: mibDir,
          content_hash: sha256Hex(files.join(',')),
          modules: Array.from(new Set([...state.presetModuleNames, ...modNames])),
        };
        state.mibPackages.push(pkg);
        for (const f of files) {
          const full = path.join(mibDir, f);
          const buf = fs.readFileSync(full);
          const modName = f.replace(/\.txt$/, '');
          if (!state.oidTreesByModule.has(modName)) {
            state.oidTreesByModule.set(modName, []);
            state.presetModuleNames.push(modName);
          }
          state.mibFiles.push({
            id: nextId('mib_files'),
            package_id: pkgId,
            file_name: f,
            module_name: modName,
            sha256: sha256Hex(buf),
            size_bytes: buf.length,
            parse_status: 'verified',
            error_detail: null,
            origin_path: full,
            created_at: ts,
          });
        }
      }
    }
  }

  function seedDemoData() {
    const seedDemoFlag = (process.env.MIBUI_SEED_DEMO ?? '1').trim() || '1';
    if (seedDemoFlag === '0') return;
    const ts = nowMs();
    const demoHost: HostRecord = {
      id: nextId('hosts'),
      name: '[演示] demo-host-01',
      mgmt_ip: '10.255.0.10',
      ssh_port: 22,
      ssh_user: 'demo',
      credential_id: null,
      os: 'Ubuntu 22.04',
      arch: 'amd64',
      site: '[演示] 演示机房',
      agent_expected: 0,
      status: 'unknown',
      last_probe_at: null,
      remark: '演示数据主机：用于链路图单页验证，非真实资产',
      docker_version: null,
      disk_summary: null,
      labels: null,
      group_name: '',
      host_key_fingerprint: null,
      created_at: ts,
      updated_at: ts,
      retired_at: null,
      docker_state: 'unknown',
      compose_version: null,
      docker_detected_at: null,
      docker_detect_source: 'unprobed',
      os_name: 'Ubuntu',
      os_version: '22.04',
      kernel: null,
      cpu_cores: null,
      mem_mb: null,
      disk_gb: null,
      sys_detected_at: null,
      sys_detect_source: 'unprobed',
    };
    state.hosts.push(demoHost);
    state.agentStates.set(demoHost.id, {
      host_id: demoHost.id,
      status: 'not_installed',
      agent_version: '',
      last_seen_at: null,
      note: 'agent_expected=0，演示主机未安装 Agent',
    });

    const instKeys = ['victoria-metrics', 'vmagent', 'snmp-exporter', 'vmalert', 'alertmanager', 'telegraf'];
    const dataModes: Record<string, string> = {
      'snmp-exporter': 'pull',
      'victoria-metrics': 'na',
      vmagent: 'na',
      vmalert: 'na',
      alertmanager: 'na',
      telegraf: 'pull',
    };
    const portsByComp: Record<string, string> = {
      'victoria-metrics': '8428',
      vmagent: '8429',
      'snmp-exporter': '9116',
      vmalert: '8880',
      alertmanager: '9093',
      telegraf: '9273',
    };

    const instByKey = new Map<string, ComponentInstanceRecord>();
    for (const key of instKeys) {
      const comp = state.components.find((c) => c.key === key);
      if (!comp) continue;
      const inst: ComponentInstanceRecord = {
        id: nextId('component_instances'),
        component_id: comp.id,
        component_key: key,
        version_id: null,
        host_id: demoHost.id,
        host_name: demoHost.name,
        name: `[演示] ${key}`,
        data_mode: dataModes[key] ?? 'na',
        expected_version: '',
        agent_managed: 0,
        unit_name: '',
        container_name: `[演示] container-${key}`,
        health_probe: { type: 'http', port: portsByComp[key] ?? '' },
        status: 'unknown',
        created_at: ts,
        updated_at: ts,
      };
      state.instances.push(inst);
      instByKey.set(key, inst);
    }

    const demoGroup: DeviceGroupRecord = {
      id: nextId('device_groups'),
      name: '[演示] 演示分组',
      remark: '演示数据分组',
      created_at: ts,
    };
    state.deviceGroups.push(demoGroup);

    const demoDevice: DeviceRecord = {
      id: nextId('devices'),
      name: '[演示] demo-switch-01',
      mgmt_ip: '10.255.1.10',
      business_ip: null,
      sys_object_id: null,
      sys_descr: null,
      vendor: '[演示] demo-vendor',
      model: 'DEMO-48G',
      firmware: null,
      serial_number: null,
      device_type: 'switch',
      group_id: demoGroup.id,
      group_ids: [demoGroup.id],
      site: '[演示] 演示机房',
      snmp_version: 'v2c',
      credential_id: null,
      port: 161,
      host_id: demoHost.id,
      collector_instance_id: instByKey.get('snmp-exporter')?.id ?? null,
      data_mode: 'pull',
      collect_interval_sec: 300,
      collect_tier: 'access',
      mib_match_status: null,
      ifindex_persistent: null,
      onboarding_status: 'incomplete',
      onboarding_missing_steps: ['cred_verify', 'oid_select'],
      status: 'unknown',
      trap_target: null,
      trap_enabled: 0,
      created_at: ts,
      updated_at: ts,
    };
    state.devices.push(demoDevice);

    // Graph nodes
    const nodes: Record<string, GraphNodeRecord> = {};
    const addNode = (kind: GraphNodeRecord['kind'], refId: string, label: string, layer: string): GraphNodeRecord => {
      const n: GraphNodeRecord = {
        id: nextId('graph_nodes'),
        kind,
        ref_id: refId,
        label,
        layer,
        host_id: demoHost.id,
        state: 'unknown',
        state_computed_at: null,
        data_time: null,
        created_at: ts,
        updated_at: ts,
      };
      state.graphNodes.push(n);
      return n;
    };

    nodes.host = addNode('host', `host:${demoHost.id}`, demoHost.name, '');
    for (const key of instKeys) {
      const inst = instByKey.get(key);
      if (inst) {
        nodes[key] = addNode('component_instance', `component_instance:${inst.id}`, inst.name, layerOf(key));
      }
    }
    nodes.device = addNode('device', `device:${demoDevice.id}`, demoDevice.name, 'collect');

    const addEdge = (srcKey: string, dstKey: string, relation: string): GraphEdgeRecord | null => {
      const src = nodes[srcKey];
      const dst = nodes[dstKey];
      if (!src || !dst) return null;
      const e: GraphEdgeRecord = {
        id: nextId('graph_edges'),
        src_node_id: src.id,
        dst_node_id: dst.id,
        origin: 'config_ref',
        relation,
        state: 'unknown',
        last_seen_at: null,
        created_at: ts,
        updated_at: ts,
      };
      state.graphEdges.push(e);
      return e;
    };

    const addBinding = (edgeId: number, metric_key: string, role: 'primary' | 'aux', unit: string, source_table: string, verified: number) => {
      state.edgeBindings.push({
        id: nextId('edge_metric_bindings'),
        edge_id: edgeId,
        metric_key,
        role,
        unit,
        source_table,
        derived_formula: '',
        verified,
        created_at: ts,
      });
    };

    const e1 = addEdge('vmagent', 'victoria-metrics', 'remote_write');
    if (e1) {
      addBinding(e1.id, 'a3-1.sender_alive', 'aux', '', 'platform_db', 1);
      addBinding(e1.id, 'a3-2.vm_freshness', 'primary', '', 'vm', 0);
    }
    const e2 = addEdge('vmagent', 'snmp-exporter', 'scrape');
    if (e2) {
      addBinding(e2.id, 'up', 'primary', '', 'vmagent', 1);
      addBinding(e2.id, 'scrape_samples_scraped', 'aux', 'samples', 'vmagent', 1);
      addBinding(e2.id, 'scrape_duration_seconds', 'aux', 'seconds', 'vmagent', 1);
    }
    const e3 = addEdge('device', 'snmp-exporter', 'scrape');
    if (e3) {
      addBinding(e3.id, 'a1-1.last_scrape_result', 'primary', '', 'vmagent+exporter', 0);
      addBinding(e3.id, 'snmp_scrape_pdus_returned', 'aux', 'pdus', 'exporter', 0);
      addBinding(e3.id, 'snmp_scrape_duration_seconds', 'aux', 'seconds', 'exporter', 0);
    }
    const e4 = addEdge('vmalert', 'victoria-metrics', 'query');
    if (e4) {
      addBinding(e4.id, 'a4-4.rule_eval_state', 'primary', '', 'exporter', 0);
    }
    const e5 = addEdge('vmalert', 'alertmanager', 'dispatch');
    if (e5) {
      addBinding(e5.id, 'a4-6.alert_delivery', 'primary', '', 'exporter', 0);
    }

    const coords: Record<string, [number, number]> = {
      'victoria-metrics': [640, 420],
      vmagent: [460, 250],
      'snmp-exporter': [280, 250],
      vmalert: [460, 90],
      alertmanager: [640, 90],
      device: [100, 250],
      host: [370, 420],
    };
    for (const [k, [x, y]] of Object.entries(coords)) {
      const n = nodes[k];
      if (!n) continue;
      state.graphLayouts.set(`component:${n.ref_id}`, {
        view: 'component',
        node_id: n.ref_id,
        x,
        y,
        collapsed: false,
        updated_at: ts,
      });
    }

    state.demoSeeded = true;
  }

  function seedDefaultMetricsAndPlaceholders() {
    const ts = nowMs();
    const defaults: Array<[string, string, string, string]> = [
      ['up', 'vmagent', '', '目标抓存活指标 (0/1)'],
      ['scrape_samples_scraped', 'vmagent', 'samples', '单次抓取样本数'],
      ['scrape_duration_seconds', 'vmagent', 'seconds', '单次抓取耗时'],
      ['snmp_scrape_pdus_returned', 'exporter', 'pdus', 'SNMP Exporter 返回 PDU 数'],
      ['snmp_scrape_duration_seconds', 'exporter', 'seconds', 'SNMP 采集耗时'],
      ['ifHCInOctets', 'if_mib', 'octets', '64 位接口入向字节计数'],
      ['ifHCOutOctets', 'if_mib', 'octets', '64 位接口出向字节计数'],
    ];
    for (const [metric_key, source, unit, description] of defaults) {
      state.metricDictionary.push({
        id: nextId('metric_dictionary'),
        metric_key,
        source,
        unit,
        description,
        created_by: null,
        created_at: ts,
      });
    }
  }

  function seedDefaultAdminAndKey() {
    const ts = nowMs();
    if (!state.masterKeyDone) {
      const keyBuf = crypto.randomBytes(32);
      state.masterKeyBytes = keyBuf;
      state.masterKeyFingerprint = sha256Hex(keyBuf);
      state.masterKeyDone = true;
    }
    if (state.users.length === 0) {
      state.users.push({
        id: nextId('users'),
        username: 'admin',
        password_hash: hashPassword('admin12345'),
        role: 'admin',
        status: 'active',
        failed_attempts: 0,
        locked_until: null,
        last_login_at: ts,
        created_at: ts,
        updated_at: ts,
      });
    }
  }

  seedDefaultAdminAndKey();
  loadComponentsYaml();
  loadPresetMibs();
  seedDemoData();
  seedDefaultMetricsAndPlaceholders();

  appendPlatformLog('info', 'platform', '平台启动完成（免密直进模式，Node.js 内存存储引擎已就绪）');

  return {
    state,
    nextId,
    appendAudit,
    appendPlatformLog,
    appendPlatformEvent,
    appendTaskEvent,
    createTask,
  };
}

export type AppStore = ReturnType<typeof createStore>;

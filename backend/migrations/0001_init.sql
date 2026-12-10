-- 0001_init.sql —— WP-01 全量表结构（对应 DESIGN.md §3，DDL 级定版）
-- 纪律：迁移编号递增、只进不改；JSON 列以 TEXT 亲和存储（SQLite，内容恒为 JSON 文档）。
-- 时间一律 UTC 毫秒整数；布尔 0/1；枚举 TEXT，取值在 internal/model 集中定义。

-- ===== 基础设施表 =====
CREATE TABLE IF NOT EXISTS schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS seed_meta (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

-- ===== 3.1 账号、会话、审计、任务 =====
CREATE TABLE IF NOT EXISTS users (
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'viewer',
  status TEXT NOT NULL DEFAULT 'active',
  last_login_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_users_username ON users(username);

CREATE TABLE IF NOT EXISTS sessions (
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id),
  token_hash TEXT NOT NULL UNIQUE,
  expires_at INTEGER NOT NULL,
  ip TEXT,
  user_agent TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_log (
  id INTEGER PRIMARY KEY,
  actor_id INTEGER,
  actor_name TEXT NOT NULL,
  action TEXT NOT NULL,
  target_type TEXT NOT NULL,
  target_id TEXT,
  config_version_from INTEGER,
  config_version_to INTEGER,
  diff_summary TEXT,
  result TEXT,
  error_class TEXT,
  task_id INTEGER,
  detail JSON,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_audit_target ON audit_log(target_type, target_id);
CREATE INDEX IF NOT EXISTS idx_audit_created ON audit_log(created_at);
CREATE INDEX IF NOT EXISTS idx_audit_actor ON audit_log(actor_id);

CREATE TABLE IF NOT EXISTS tasks (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'queued',
  progress INTEGER NOT NULL DEFAULT 0,
  idempotency_key TEXT UNIQUE,
  payload JSON,
  result JSON,
  error_class TEXT,
  error_msg TEXT,
  created_by INTEGER,
  started_at INTEGER,
  finished_at INTEGER,
  heartbeat_at INTEGER,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_status ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_tasks_kind_created ON tasks(kind, created_at);

CREATE TABLE IF NOT EXISTS task_events (
  id INTEGER PRIMARY KEY,
  task_id INTEGER NOT NULL REFERENCES tasks(id),
  seq INTEGER NOT NULL,
  type TEXT NOT NULL,
  payload JSON,
  created_at INTEGER NOT NULL,
  UNIQUE(task_id, seq)
);

-- ===== 3.2 主机、Agent、凭据 =====
CREATE TABLE IF NOT EXISTS credentials (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,
  secret_enc BLOB,
  secret_fingerprint TEXT,
  owner_scope TEXT,
  valid_until INTEGER,
  status TEXT NOT NULL DEFAULT 'active',
  revoked_at INTEGER,
  last_check_at INTEGER,
  last_check_result TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS hosts (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  mgmt_ip TEXT,
  ssh_port INTEGER DEFAULT 22,
  ssh_user TEXT,
  credential_id INTEGER REFERENCES credentials(id),
  os TEXT,
  arch TEXT,
  site TEXT,
  agent_expected INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL DEFAULT 'unknown',
  last_probe_at INTEGER,
  remark TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_hosts_status ON hosts(status);

CREATE TABLE IF NOT EXISTS agents (
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL UNIQUE REFERENCES hosts(id),
  agent_version TEXT,
  token_hash TEXT,
  status TEXT NOT NULL DEFAULT 'not_installed',
  boot_id TEXT,
  last_seq INTEGER,
  last_seen_at INTEGER,
  capabilities JSON,
  self_cpu_pct REAL,
  self_mem_bytes INTEGER,
  registered_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS exec_tokens (
  host_id INTEGER PRIMARY KEY,
  holder TEXT NOT NULL,
  epoch INTEGER NOT NULL,
  order_id INTEGER,
  issued_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  granted_by TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'active',
  revoked_by TEXT,
  revoked_at INTEGER,
  revoke_reason TEXT
);

-- ===== 3.3 设备域 =====
CREATE TABLE IF NOT EXISTS device_groups (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  remark TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS devices (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  mgmt_ip TEXT NOT NULL,
  business_ip TEXT,
  sys_object_id TEXT,
  sys_descr TEXT,
  vendor TEXT,
  model TEXT,
  firmware TEXT,
  serial_number TEXT,
  device_type TEXT,
  group_id INTEGER REFERENCES device_groups(id),
  group_ids JSON,
  site TEXT,
  snmp_version TEXT,
  credential_id INTEGER REFERENCES credentials(id),
  host_id INTEGER REFERENCES hosts(id),
  collector_instance_id INTEGER REFERENCES component_instances(id),
  data_mode TEXT,
  collect_interval_sec INTEGER,
  collect_tier TEXT,
  mib_match_status TEXT,
  v3_verify_status TEXT,
  ifindex_persistent TEXT,
  maintenance_start_at INTEGER,
  maintenance_end_at INTEGER,
  maintenance_reason TEXT,
  trap_target TEXT,
  trap_enabled INTEGER DEFAULT 0,
  syslog_transport TEXT,
  syslog_configured INTEGER DEFAULT 0,
  last_log_received_at INTEGER,
  onboarding_status TEXT NOT NULL DEFAULT 'incomplete',
  onboarding_missing_steps JSON,
  onboarding_baseline_ref TEXT,
  last_walk_ref TEXT,
  config_backup_ref TEXT,
  port INTEGER NOT NULL DEFAULT 161,
  status TEXT NOT NULL DEFAULT 'unknown',
  first_seen_at INTEGER,
  last_seen_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_devices_host ON devices(host_id);
CREATE INDEX IF NOT EXISTS idx_devices_group ON devices(group_id);
CREATE INDEX IF NOT EXISTS idx_devices_status ON devices(status);
CREATE UNIQUE INDEX IF NOT EXISTS idx_devices_mgmt_ip ON devices(mgmt_ip) WHERE deleted_at IS NULL;

CREATE TABLE IF NOT EXISTS device_ports (
  id INTEGER PRIMARY KEY,
  device_id INTEGER NOT NULL REFERENCES devices(id),
  if_index INTEGER NOT NULL,
  if_name TEXT,
  if_descr TEXT,
  oper_status TEXT,
  admin_status TEXT,
  speed_bps INTEGER,
  last_change_at INTEGER,
  updated_at INTEGER NOT NULL,
  UNIQUE(device_id, if_index)
);

CREATE TABLE IF NOT EXISTS mib_packages (
  id INTEGER PRIMARY KEY,
  vendor TEXT NOT NULL,
  name TEXT NOT NULL,
  version TEXT,
  file_path TEXT,
  compile_status TEXT NOT NULL,
  compile_error TEXT,
  oid_count INTEGER,
  source TEXT,
  applicable_models TEXT,
  applicable_firmware TEXT,
  uploaded_by INTEGER,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS oid_selections (
  id INTEGER PRIMARY KEY,
  device_id INTEGER NOT NULL REFERENCES devices(id),
  module TEXT NOT NULL,
  oid TEXT NOT NULL,
  oid_name TEXT,
  metric_key TEXT,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  UNIQUE(device_id, module, oid)
);

-- ===== 3.4 组件与实例 =====
CREATE TABLE IF NOT EXISTS components (
  id INTEGER PRIMARY KEY,
  key TEXT NOT NULL UNIQUE,
  name TEXT NOT NULL,
  display_name TEXT,
  role TEXT,
  origin TEXT NOT NULL DEFAULT 'seed',
  optional INTEGER NOT NULL DEFAULT 0,
  tier TEXT NOT NULL DEFAULT 'standard',
  category TEXT NOT NULL,
  description TEXT,
  image_ref TEXT,
  image_source_tag TEXT,
  digest_pending INTEGER NOT NULL DEFAULT 1,
  data_mode_applies INTEGER NOT NULL DEFAULT 0,
  health_probe JSON,
  ports JSON,
  depends_on JSON,
  config_files JSON,
  effect_mode TEXT NOT NULL DEFAULT 'pending_verify',
  scan_evidence JSON,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS component_versions (
  id INTEGER PRIMARY KEY,
  component_id INTEGER NOT NULL REFERENCES components(id),
  version TEXT NOT NULL,
  image_digest TEXT,
  digest_pending INTEGER NOT NULL DEFAULT 1,
  ports JSON,
  depends_on JSON,
  config_templates JSON,
  effect_mode TEXT NOT NULL DEFAULT 'pending_verify',
  min_agent_version TEXT,
  created_at INTEGER NOT NULL,
  UNIQUE(component_id, version)
);

CREATE TABLE IF NOT EXISTS component_instances (
  id INTEGER PRIMARY KEY,
  component_id INTEGER NOT NULL REFERENCES components(id),
  version_id INTEGER REFERENCES component_versions(id),
  host_id INTEGER NOT NULL REFERENCES hosts(id),
  name TEXT,
  data_mode TEXT,
  expected_version TEXT,
  agent_managed INTEGER NOT NULL DEFAULT 0,
  unit_name TEXT,
  container_name TEXT,
  health_probe JSON,
  status TEXT NOT NULL DEFAULT 'unknown',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_instances_host ON component_instances(host_id);
CREATE INDEX IF NOT EXISTS idx_instances_component ON component_instances(component_id);

CREATE TABLE IF NOT EXISTS deploy_orders (
  id INTEGER PRIMARY KEY,
  task_id INTEGER REFERENCES tasks(id),
  order_type TEXT NOT NULL,
  plan_hash TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'draft',
  targets JSON,
  steps JSON,
  reconciliation JSON,
  idempotency_key TEXT UNIQUE,
  created_by INTEGER,
  started_at INTEGER,
  finished_at INTEGER,
  created_at INTEGER NOT NULL
);

-- ===== 3.5 配置域 =====
CREATE TABLE IF NOT EXISTS config_targets (
  id INTEGER PRIMARY KEY,
  instance_id INTEGER NOT NULL REFERENCES component_instances(id),
  file_path TEXT NOT NULL,
  format TEXT NOT NULL,
  active_version_id INTEGER,
  drift_status TEXT NOT NULL DEFAULT 'never_dispatched',
  last_drift_check_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS config_versions (
  id INTEGER PRIMARY KEY,
  target_id INTEGER NOT NULL REFERENCES config_targets(id),
  version_no INTEGER NOT NULL,
  origin TEXT NOT NULL,
  base_version_id INTEGER,
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  diff_summary TEXT,
  validation_result JSON,
  validated_at INTEGER,
  status TEXT NOT NULL DEFAULT 'draft',
  deploy_order_id INTEGER,
  expected_sample_delta JSON,
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  UNIQUE(target_id, version_no),
  UNIQUE(target_id, content_hash)
);

CREATE TABLE IF NOT EXISTS config_drift_checks (
  id INTEGER PRIMARY KEY,
  target_id INTEGER NOT NULL REFERENCES config_targets(id),
  checked_at INTEGER NOT NULL,
  check_via TEXT NOT NULL,
  platform_active_hash TEXT,
  host_observed_hash TEXT,
  result TEXT NOT NULL,
  diff_summary TEXT,
  triggered_by TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS effect_matrix (
  id INTEGER PRIMARY KEY,
  component_id INTEGER NOT NULL REFERENCES components(id),
  config_kind TEXT NOT NULL,
  effect_action TEXT NOT NULL,
  effect_mode TEXT NOT NULL,
  effect_signal TEXT,
  verified INTEGER NOT NULL DEFAULT 0,
  note TEXT,
  updated_at INTEGER NOT NULL
);

-- ===== 3.6 关系图与健康 =====
CREATE TABLE IF NOT EXISTS graph_nodes (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,
  ref_id TEXT NOT NULL,
  label TEXT NOT NULL,
  layer TEXT,
  host_id INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE(kind, ref_id)
);

CREATE TABLE IF NOT EXISTS graph_edges (
  id INTEGER PRIMARY KEY,
  src_node_id INTEGER NOT NULL REFERENCES graph_nodes(id),
  dst_node_id INTEGER NOT NULL REFERENCES graph_nodes(id),
  origin TEXT NOT NULL,
  relation TEXT NOT NULL,
  primary_binding_id INTEGER,
  last_seen_at INTEGER,
  expires_at INTEGER,
  state TEXT NOT NULL DEFAULT 'unknown',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS edge_metric_bindings (
  id INTEGER PRIMARY KEY,
  edge_id INTEGER NOT NULL REFERENCES graph_edges(id),
  metric_key TEXT NOT NULL,
  promql_template TEXT,
  role TEXT NOT NULL,
  unit TEXT,
  source_table TEXT,
  derived_formula TEXT,
  verified INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS metric_dictionary (
  id INTEGER PRIMARY KEY,
  metric_key TEXT NOT NULL UNIQUE,
  name TEXT,
  source_oid TEXT,
  type TEXT NOT NULL,
  unit TEXT NOT NULL,
  wrap_bits INTEGER,
  collect_tier TEXT,
  source_component TEXT,
  description TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS health_observations (
  id INTEGER PRIMARY KEY,
  node_kind TEXT NOT NULL,
  node_id TEXT NOT NULL,
  state TEXT NOT NULL,
  sources JSON,
  probe_conflict INTEGER NOT NULL DEFAULT 0,
  basis JSON,
  computed_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_health_obs ON health_observations(node_kind, node_id, computed_at);

CREATE TABLE IF NOT EXISTS health_policies (
  id INTEGER PRIMARY KEY,
  scope TEXT NOT NULL,
  scope_key TEXT,
  down_cycles INTEGER NOT NULL DEFAULT 3,
  warn_cycles INTEGER NOT NULL DEFAULT 2,
  freshness_sec INTEGER,
  vm_unreachable_grey INTEGER NOT NULL DEFAULT 1,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS graph_layouts (
  id INTEGER PRIMARY KEY,
  view TEXT NOT NULL,
  node_id TEXT NOT NULL,
  x REAL NOT NULL,
  y REAL NOT NULL,
  collapsed INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  UNIQUE(view, node_id)
);

CREATE TABLE IF NOT EXISTS component_status_observations (
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL,
  instance_id INTEGER,
  source TEXT NOT NULL,
  process_state TEXT,
  port_state TEXT,
  health_state TEXT,
  version_observed TEXT,
  started_at INTEGER,
  restart_count INTEGER,
  cpu_pct REAL,
  mem_bytes INTEGER,
  config_hashes JSON,
  ts_agent INTEGER,
  ts_recv INTEGER NOT NULL,
  seq INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS topology_snapshots (
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL,
  batch_id TEXT NOT NULL,
  received_at INTEGER NOT NULL,
  payload JSON NOT NULL,
  edge_count INTEGER,
  status TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

-- ===== 3.7 日志存储登记表（月分库内 log_entries/log_meta 由摄入器按月建库时创建，DDL 见 DESIGN §3.7） =====
CREATE TABLE IF NOT EXISTS log_shards (
  id INTEGER PRIMARY KEY,
  month TEXT NOT NULL UNIQUE,
  file_path TEXT NOT NULL,
  min_ts_recv INTEGER,
  max_ts_recv INTEGER,
  row_count INTEGER,
  status TEXT NOT NULL DEFAULT 'active',
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS log_ingest_offsets (
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL,
  file_id TEXT NOT NULL,
  byte_offset INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS log_drop_counters (
  id INTEGER PRIMARY KEY,
  device_key TEXT NOT NULL,
  window_start INTEGER NOT NULL,
  dropped_count INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS log_recon_daily (
  id INTEGER PRIMARY KEY,
  day TEXT NOT NULL,
  device_key TEXT NOT NULL,
  filed_count INTEGER NOT NULL,
  ingested_count INTEGER NOT NULL,
  dropped_count INTEGER NOT NULL,
  diff INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

-- ===== 3.8 其余登记表 =====
CREATE TABLE IF NOT EXISTS platform_backups (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,
  file_path TEXT NOT NULL,
  size_bytes INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  includes TEXT NOT NULL,
  status TEXT NOT NULL,
  created_by INTEGER,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS evidence_refs (
  id INTEGER PRIMARY KEY,
  type TEXT NOT NULL,
  ref TEXT NOT NULL,
  from_at INTEGER,
  to_at INTEGER,
  summary TEXT,
  grade TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS placeholder_apis (
  id INTEGER PRIMARY KEY,
  method TEXT NOT NULL,
  path TEXT NOT NULL,
  reason TEXT NOT NULL,
  planned TEXT NOT NULL,
  created_at INTEGER NOT NULL
);

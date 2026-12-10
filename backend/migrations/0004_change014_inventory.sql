-- 0004_change014_inventory.sql —— 变更 014：NetBox 式单一资产台账五表 + 既有三表补列
-- 内容 = DESIGN.md §014.3 DDL 原文（禁改动 DDL；014.4 落库登记纪律同 §3.0：编号递增、只进不改、schema_migrations 记账）。
-- 编号让位注记（WP-02 T1 定版、014.4 对齐）：014.4 原预留编号 0003 已被 WP-02 的 0003_wp02_base.sql
-- （B5 hosts 补列四字段，先落先得）占用，本迁移改号 0004，内容不变。
-- 表计数连带（014.4 注记）：全平台业务表计数 41 → 46。

CREATE TABLE ip_addresses (                   -- IPAM 一本账（全平台唯一 IP 登记正册）
  id INTEGER PRIMARY KEY,
  address TEXT NOT NULL,                      -- CIDR 记法；主机位/掩码校验在导入侧，失败显形禁静默
  family INTEGER NOT NULL,                    -- 4|6
  status TEXT NOT NULL DEFAULT 'active',      -- active|reserved|deprecated
  role TEXT,                                  -- mgmt|business|loopback|vip|other（可空）
  dns_name TEXT,
  description TEXT,
  assigned_kind TEXT,                         -- host|device|device_port|component_instance|NULL（NULL=未分配池内地址）
  assigned_id INTEGER,                        -- 引用对象 id；与 graph_nodes/审计同一 ID 体系
  is_primary INTEGER NOT NULL DEFAULT 0,      -- 对象主地址标记（对应 hosts.mgmt_ip / devices.mgmt_ip/business_ip 的登记行）
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE UNIQUE INDEX idx_ip_addr_address ON ip_addresses(address) WHERE deleted_at IS NULL;
CREATE INDEX idx_ip_addr_assigned ON ip_addresses(assigned_kind, assigned_id);

CREATE TABLE racks (                          -- 机架登记（物理位置面）
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  site TEXT,                                  -- 与 hosts.site/devices.site 同一 B39 文本口径（禁新增 sites 表）
  u_height INTEGER,                           -- 可用 U 数（可空）
  status TEXT NOT NULL DEFAULT 'active',      -- active|planned|retired
  remark TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE UNIQUE INDEX idx_racks_name_site ON racks(name, site) WHERE deleted_at IS NULL;

CREATE TABLE template_variables (             -- 模板变量一本账（014.1 变量集 + 014.2 四级作用域共用，禁另立变量表）
  id INTEGER PRIMARY KEY,
  scope TEXT NOT NULL,                        -- global|group|host|device|target（四级作用域；host/device 同层两值）
  ref_kind TEXT,                              -- group|host|device|job_template|device_config_template（scope 对应引用类型；global 置空）
                                              -- job_template 引用 deploy_plan_templates（§3.9 草案，启库后有效；软引用不设 FK）
  ref_id INTEGER NOT NULL DEFAULT 0,          -- 引用对象 id（0=无引用，global 用；SQLite UNIQUE 对 NULL 不去重，故用 0 哨兵）
  var_key TEXT NOT NULL,
  var_value TEXT,                             -- 明文业务值；凭据值禁入本列（凭据一律 credential_id 引用）
  credential_id INTEGER REFERENCES credentials(id), -- 凭据按引用；值在通道层回填（§10.4.2）
  is_secret INTEGER NOT NULL DEFAULT 0,       -- 敏感键标记：渲染输出/日志/审计一律掩码
  description TEXT,
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE UNIQUE INDEX idx_tv_unique ON template_variables(scope, ref_kind, ref_id, var_key) WHERE deleted_at IS NULL;
CREATE INDEX idx_tv_lookup ON template_variables(scope, ref_kind, ref_id);

CREATE TABLE device_config_templates (        -- 设备配置片段模板（014.2 封顶五类；A9/B33 模板库落此，禁另立模板账）
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,                         -- snmp_enable|trap_target|syslog|ntp|mgmt_network（片段封顶枚举，禁自由类别）
  vendor TEXT,                                -- 厂商（空=通用）；厂商组合按登记（014.2）
  applicable_models TEXT,                     -- 适用型号范围（可空）
  body TEXT NOT NULL,                         -- Go text/template 正文（白名单 FuncMap，014.2）
  engine TEXT NOT NULL DEFAULT 'go_text_template', -- 引擎枚举一期只此一值（禁自由脚本引擎）
  version INTEGER NOT NULL DEFAULT 1,         -- 模板版本单调递增
  enabled INTEGER NOT NULL DEFAULT 0,
  description TEXT,
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE UNIQUE INDEX idx_dct_name_ver ON device_config_templates(name, version) WHERE deleted_at IS NULL;
CREATE INDEX idx_dct_kind ON device_config_templates(kind, vendor);

CREATE TABLE device_config_versions (         -- 平台侧片段渲染产物版本账（非第二备份账，边界见 014.2）
  id INTEGER PRIMARY KEY,
  device_id INTEGER NOT NULL REFERENCES devices(id),
  template_set_hash TEXT NOT NULL,            -- 渲染所用模板集+变量快照的联合哈希
  content_hash TEXT NOT NULL,
  content_ref TEXT NOT NULL,                  -- 渲染产物留底引用（引用制口径同 B26，正文禁散存多处）
  rendered_at INTEGER NOT NULL,
  rendered_by INTEGER,                        -- tasks.id（可空=手动渲染）
  diff_summary TEXT,                          -- 与上一版去噪 diff 摘要（变更 002 口径，生成当时落库）
  status TEXT NOT NULL DEFAULT 'rendered',    -- rendered 一期唯一态；pending_push|pushed|verified|failed|superseded 为 WP-11 启用后扩展位
  pushed_order_id INTEGER,                    -- WP-11：推送订单引用（二期启用）
  created_at INTEGER NOT NULL,
  UNIQUE(device_id, content_hash)
);
CREATE INDEX idx_dcv_device ON device_config_versions(device_id, rendered_at);

-- 既有表补列（「按需」清单，逐列注明用途）
ALTER TABLE hosts ADD COLUMN rack_id INTEGER REFERENCES racks(id);        -- 主机机架位
ALTER TABLE hosts ADD COLUMN rack_unit INTEGER;                           -- U 位（可空）
ALTER TABLE devices ADD COLUMN rack_id INTEGER REFERENCES racks(id);      -- 设备机架位
ALTER TABLE devices ADD COLUMN rack_unit INTEGER;                         -- U 位（可空）
ALTER TABLE device_ports ADD COLUMN mgmt_only INTEGER NOT NULL DEFAULT 0; -- 管理口标记（mgmt_network 片段与 IPAM 管理地址判定依据）

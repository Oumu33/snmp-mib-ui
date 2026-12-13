# DESIGN.md — 新平台设计定版（WP-01 产出，DDL 级）

> 定位：本文件是 WP-01（地基与设计）的设计产出，数据模型与 API 契约达到 DDL 级（字段级、可直接建表）。
> 口径来源：全部设计口径出自《SNMP 监控融合平台二开总提示词（MASTER-SPEC）》（SPEC.md）；本文件与之冲突时以 SPEC.md 为准。
> 本文所有「待定」「待核」标记按 SPEC 纪律保留，默认值不写成已定事实；未核实的指标名、端点、生效方式一律标 `待核实` 且不许写进判定链。

---

## 目录

1. 总体架构与技术选型
2. 两层规则定版段
3. 数据模型（DDL 级，全量表结构）
4. API 契约（只读八条、取数口、日志口、路径骨架、DrillContext、SSE、写类预留、边—指标来源表）
5. 健康与判定口径落库
6. 生效矩阵（框架 + 首批条目）
7. 生效验证与下发护栏（设计落点摘要）
8. 配置直改与事实源（draft 模型）
9. 采集口径设计落点（原生采集类 / 抓取类、双模、标签契约）
10. 部署引擎设计落点（状态机、失败策略、HostChannel）
11. 原生功能条目组（日志 / 剖析 / 路径）
12. 容量模型框架
13. 主机 Agent 设计落点（第十一章全量）
14. 老平台功能对账清单（A 组 / C 组 / 功能补全 43 条）
15. 能力边界声明（8 条原文）
16. 待定项与待核实项汇总
17. 种子与对账（components.yaml 口径）

---

## 1. 总体架构与技术选型

选型按 SPEC 3.1 定版：后端 Go + Gin；平台存储 SQLite（WAL）；指标存储 VictoriaMetrics（组件）；日志存储 SQLite 月分库 + FTS5（平台原生，非 Loki 代理）；前端 React 18 + TypeScript + Vite（构建产物自包含，禁公网 CDN/在线字体）；图渲染 AntV G6（Canvas）；曲线图 uPlot；代码编辑 CodeMirror 6；火焰图 speedscope 嵌入。

工程结构按 SPEC 3.2 定死（`backend/cmd/server`、`internal/{api,service,repo,model,migrate,seed,worker,sshx,vmclient}`、`configs/`、`frontend/`、`deploy/`）。种子脚本产物加载在 `internal/seed`（components.yaml → DB）；组件清单生成器在 `backend/cmd/seedgen`（扫描源仓库实物生成 components.yaml，禁止手敲清单）。

全局铁律（SPEC 第三章，违反即返工）：
①状态必须真实——拿不到显「未知」置灰，不许默认值涂绿；②缺失值填 NULL，禁止填 0 冒充；③一切时间排序、判活、新鲜度以平台接收时间 `ts_recv` 为权威，设备/Agent 本地时间只作参考列；④前端永不传原生查询语言（MetricsQL/LogQL/FTS 原始语法一律后端模板拼装）；⑤长操作一律任务化，POST 只建任务返 ID，进度走 SSE，禁止 HTTP 同步等长活；⑥写库走单写通道串行化，事务短小；⑦所有外部调用（SSH/SNMP/HTTP）必须带 context 超时。

## 2. 两层规则定版段（SPEC 1.4 全文口径，设计总纲）

**第一层 · 组件库层：可部署组件都可以留。**
- Monitoring-deployment 的 15 个组件配置目录加 VictoriaMetrics 本体，共 16 件实物组件全数进平台组件库，UI 全部展示，一个不砍；每件标清版本、端口、依赖、来源（见本文件 §17 与 backend/seed/components.yaml）。另有平台扩展条目 pyroscope 以完整注册条目在册（origin=platform_extension），注册表共 17 件（2026-11-03 冻结口径：注册表 17 件；tempo 仅为设计注记条目不在 components 表、categraf 仅为配置生成目标不在注册表——统一见 内部台账）。 2026-11-18 用户拍板扩容（VM 全家桶补缺）：新增 VictoriaMetrics 集群三件套 vminsert/vmselect/vmstorage 与 vmauth 四件平台扩展完整注册条目（origin=platform_extension、optional、tier=extension），注册表共 21 件；四件版本集与 victoria-metrics 锁版同集（同仓同 release），digest 逐行实算回填前 digest_pending 不进部署通道。 同日续补：VictoriaLogs（日志后端，独立仓 VictoriaMetrics/VictoriaLogs、独立版本线，官方 releases 实查 40 个 tag）与 vmbackup/vmrestore/vmctl（vmutils 包内备份/恢复/迁移工具，一次性任务型）四件，注册表共 25 件、台账 1050 行。
- Grafana、Loki 在册并标 `optional`：不进必需组件集、不进默认部署组合、没装不扣平台健康分。
- Tempo、Pyroscope 以「平台扩展组件」条目登记在册（`origin=platform_extension`、标 optional），仅表示「可经平台部署引擎部署」，平台不接入其数据、不开发其消费面。
- 组件库层定位一句话：有人想部署就能部署，平台提供部署与纳管能力，仅此而已。

**第二层 · 平台功能层：平台自身依赖的功能必须原生实现。**
- 日志检索原生：设备 syslog 经 syslog-ng 接入、平台摄入器落自有存储（独立 SQLite 按月分库 + FTS5 全文索引）、平台原生检索页查询；不依赖 Loki 在场。
- 链路定位原生：由 LLDP 拓扑 + 路径追踪承担，不依赖 Tempo；应用/平台侧 span（分布式追踪）不保留——不留接入位、不留数据模型字段。
- 剖析原生：按需抓取目标进程 pprof + speedscope 渲染，不依赖 Pyroscope；仅服务平台自身与被监控主机上的应用进程，对 SNMP 设备零用途。
- 看图原生为默认消费面：下钻曲线（L1）与预置监控盘（L2）平台原生实现，后端代理查 VictoriaMetrics；Grafana 在场只是多一个看板工具。
- 指标存储为 VictoriaMetrics：平台自选核心存储，必需组件、MVP 核心件。

**两层关系红线**：平台任何 Must 功能不得以「某可选组件已部署」为成立前提；文档与 UI 不许把可选组件的存在表述成平台功能；可选组件在组件页与对账清单统一带 optional 标记与「平台功能不依赖此组件」注记。组件对账验「在册条目与源仓库实物逐项对得上」，功能对账验「每项功能有新实现落点」，两本账分开记。

## 3. 数据模型（DDL 级）

### 3.0 通用约定（SPEC 3.5 定版）

- 主键 `id INTEGER PRIMARY KEY`（自增）；时间一律 UTC 毫秒整数 `*_at INTEGER` / `ts_* INTEGER`；布尔存 INTEGER 0/1；枚举以 TEXT 存、取值在 model 层集中定义，禁在业务代码散写字面量；所有表带 `created_at`，业务表带 `updated_at`；凡「删除」默认软删 `deleted_at`，仅日志原始观测类按保留期硬清。
- 方言：SQLite。启用 `PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`。
- 迁移纪律（SPEC 3.4）：编号递增、只进不改，已执行迁移禁回头编辑；`schema_migrations` 版本表记录；种子脚本扫源仓库生成 components 数据；启动校验 schema 版本与种子版本（`seed_meta` 表存 components.yaml 内容 SHA-256），不一致拒绝启动并报错显形。

### 3.1 账号、会话、审计、任务（SPEC 3.6）

```sql
CREATE TABLE users (
  id INTEGER PRIMARY KEY,
  username TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,              -- bcrypt/argon2，禁明文与可逆加密
  role TEXT NOT NULL DEFAULT 'viewer',      -- admin|operator|viewer（预留三级位）
  status TEXT NOT NULL DEFAULT 'active',    -- active|disabled
  last_login_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX idx_users_username ON users(username);

CREATE TABLE sessions (
  id INTEGER PRIMARY KEY,
  user_id INTEGER NOT NULL REFERENCES users(id),
  token_hash TEXT NOT NULL UNIQUE,
  expires_at INTEGER NOT NULL,
  ip TEXT,
  user_agent TEXT,
  created_at INTEGER NOT NULL
  -- 登出与改密即吊销（删除行或置过期）
);

CREATE TABLE audit_log (                     -- 只增不改，业务路径禁 UPDATE/DELETE
  id INTEGER PRIMARY KEY,
  actor_id INTEGER,
  actor_name TEXT NOT NULL,
  action TEXT NOT NULL,                      -- 如 login|deploy|dispatch|rollback|restore|credential_decrypt|backup_view|adopt|firmware_change
  target_type TEXT NOT NULL,                 -- component|component_instance|host|device|credential|deploy_order|config_target|config_version|agent|backup|user|exec_token
  target_id TEXT,
  config_version_from INTEGER,
  config_version_to INTEGER,
  diff_summary TEXT,                         -- 下发当时必须生成落库，事后补不回历史——硬要求
  result TEXT,                               -- success|failed|partial
  error_class TEXT,
  task_id INTEGER,
  detail JSON,
  created_at INTEGER NOT NULL
);
CREATE INDEX idx_audit_target ON audit_log(target_type, target_id);
CREATE INDEX idx_audit_created ON audit_log(created_at);
CREATE INDEX idx_audit_actor ON audit_log(actor_id);

CREATE TABLE tasks (                         -- 统一任务中心，一切长操作入此表
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,                        -- deploy|config_dispatch|snmp_test|oid_batch_test|backup|restore|profile_capture|topology_import|health_check
  title TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'queued',     -- queued|running|succeeded|failed|partial_failed|cancelled
  progress INTEGER NOT NULL DEFAULT 0,       -- 0-100
  idempotency_key TEXT UNIQUE,
  payload JSON,
  result JSON,
  error_class TEXT,
  error_msg TEXT,
  created_by INTEGER,
  started_at INTEGER,
  finished_at INTEGER,
  heartbeat_at INTEGER,                      -- 执行器自证存活；超阈值无心跳由巡检置 failed（终态兜底，禁永久「执行中」）
  created_at INTEGER NOT NULL
);
CREATE INDEX idx_tasks_status ON tasks(status);
CREATE INDEX idx_tasks_kind_created ON tasks(kind, created_at);

CREATE TABLE task_events (                   -- SSE 事件源，带序号可补拉
  id INTEGER PRIMARY KEY,
  task_id INTEGER NOT NULL REFERENCES tasks(id),
  seq INTEGER NOT NULL,                      -- 单任务内单调递增
  type TEXT NOT NULL,                        -- progress|log|state|done
  payload JSON,
  created_at INTEGER NOT NULL,
  UNIQUE(task_id, seq)
  -- SSE 断线重连按 last_seq 补拉，禁前端轮询全量
);
```

### 3.2 主机、Agent、凭据（SPEC 3.7 + B25 凭据有效期预留 + B39 站点字段）

```sql
CREATE TABLE hosts (                         -- 监控主机资产
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  mgmt_ip TEXT,
  ssh_port INTEGER DEFAULT 22,
  ssh_user TEXT,
  credential_id INTEGER REFERENCES credentials(id),
  os TEXT, arch TEXT,
  site TEXT,                                 -- 预留（B39 多站点：一期只留字段）
  agent_expected INTEGER NOT NULL DEFAULT 0, -- 1 而无在线 Agent 时档案必须显形「应装未装」
  status TEXT NOT NULL DEFAULT 'unknown',    -- unknown|reachable|unreachable
  last_probe_at INTEGER,
  remark TEXT,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE INDEX idx_hosts_status ON hosts(status);

CREATE TABLE agents (                        -- 预留表（WP-05 启用，结构一次落定）
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL UNIQUE REFERENCES hosts(id),
  agent_version TEXT,
  token_hash TEXT,                           -- 平台只存哈希；同 token 换 machine-id 出现即拒绝并告警
  status TEXT NOT NULL DEFAULT 'not_installed', -- online|offline|unknown|not_installed
  boot_id TEXT,
  last_seq INTEGER,
  last_seen_at INTEGER,                      -- ts_recv 口径
  capabilities JSON,                         -- 协议协商结果落此（proto_min/proto_max 两键，WP-05/10 承接），不另加列
  self_cpu_pct REAL,                         -- 取不到填 NULL 禁 0
  self_mem_bytes INTEGER,
  registered_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE credentials (                   -- 凭据档案（命名档案制，SPEC 6.1.2）
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL,
  kind TEXT NOT NULL,                        -- snmp_v2c|snmp_v3|ssh_key|ssh_password|device_config_ssh
  secret_enc BLOB,                           -- 平台主密钥加密；主密钥只驻内存/独立密钥文件，禁与库同处一文件
  secret_fingerprint TEXT,                   -- 明文永不回显前端，只回指纹与掩码
  -- ===== SNMPv3 参数组（复审新增：仅 kind=snmp_v3 填写，其余凭据类型留空）=====
  v3_security_level TEXT,                    -- noAuthNoPriv|authNoPriv|authPriv
  v3_auth_protocol TEXT,                     -- 认证协议（MD5|SHA|SHA-256，以 v3_verifications 实测登记为准）
  v3_auth_passphrase_ref TEXT,               -- 认证口令引用（指向密文条目键位），禁存明文
  v3_priv_protocol TEXT,                     -- 隐私协议（DES|AES-128|AES-256）
  v3_priv_passphrase_ref TEXT,               -- 隐私口令引用（指向密文条目键位），禁存明文
  v3_username TEXT,                          -- USM 用户名
  v3_context TEXT,                           -- SNMPv3 context（可空）
  owner_scope TEXT,
  valid_until INTEGER,                       -- 预留（B25 凭据有效期：到期提醒清单）
  status TEXT NOT NULL DEFAULT 'active',     -- 预留（B25）：active|expiring|expired|revoked
  revoked_at INTEGER,                        -- 预留（B25 一键吊销）
  last_check_at INTEGER,
  last_check_result TEXT,                    -- ok|auth_failed|unreachable|unknown
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE v3_verifications (              -- SNMPv3 按型号实测登记（复审新增；devices.v3_verify_status 的事实来源）
  id INTEGER PRIMARY KEY,
  model TEXT NOT NULL,                       -- 设备型号
  firmware TEXT NOT NULL,                    -- 固件版本
  exporter_version TEXT NOT NULL,            -- snmp-exporter 版本（v3 支持面随版本变，逐版本登记）
  tested_params JSON NOT NULL,               -- 实测参数组合（security_level/auth_protocol/priv_protocol/context 等）
  result TEXT NOT NULL,                      -- verified|failed（实测结论；仅 verified 型号许生成 v3 下发配置）
  tested_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE TABLE exec_tokens (                   -- 预留表（WP-10 建表启用，结构 WP-01 预留；SPEC 3.7/11.8）
  host_id INTEGER PRIMARY KEY,
  holder TEXT NOT NULL,                      -- agent|ssh_fallback（scope 默认 host，粒度整机）
  epoch INTEGER NOT NULL,                    -- 单调递增、永不复用（纪元围栏）
  order_id INTEGER,
  issued_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  granted_by TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'active',     -- active|revoked
  revoked_by TEXT,
  revoked_at INTEGER,
  revoke_reason TEXT
);
```

### 3.3 设备域（SPEC 3.8 + 6.1.1 档案字段一次落全）

> 6.1.1 为设备档案的完整字段口径（身份组/采集组/留底组），建表须一次落全，缺字段后补即返工；3.8 所列为最小集。维护窗口字段（B34）、Trap 留口字段（B42 一期只存不消费）、站点字段（B39）在本表落位。
> 分组口径注记：3.8 为 `group_id`（单组），6.1.3 为「单设备可入多组」——本 DDL 以 `group_id`（主组，承载 3.8 契约）+ `group_ids`（JSON 全量所属组、含主组，承载 6.1.3 多组）并落，不新增表；引用分组即引用其当前成员（按 group_ids 展开）。已记 PROGRESS.md。

```sql
CREATE TABLE device_groups (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL UNIQUE,
  remark TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE devices (
  id INTEGER PRIMARY KEY,
  -- ===== 身份组（6.1.1）=====
  name TEXT NOT NULL,
  mgmt_ip TEXT NOT NULL,                     -- SNMP 实际走的管理面地址（采集依据）
  business_ip TEXT,                          -- 业务口 IP（与管理面不同时两个都记）
  sys_object_id TEXT,                        -- 纳管实测回填，企业号段据此定厂商
  sys_descr TEXT,                            -- 实测回填原文
  vendor TEXT,                               -- 据企业号段+sysDescr 判定（2011 华为、25506 华三、9 思科、2636 Juniper、30065 Arista、674 Dell、11 HP、6876 VMware，其余按号段登记后扩展）
  model TEXT,
  firmware TEXT,                             -- 实测回填；变更时刻是漂移检测与根因定位触发证据（变更经 audit_log(action=firmware_change) 留历史）
  serial_number TEXT,                        -- entPhysicalSerialNum 实测回填，兼资产台账
  device_type TEXT,                          -- switch|router|firewall|storage|server_bmc|ups|wlan_controller|other
  group_id INTEGER REFERENCES device_groups(id),   -- 主组
  group_ids JSON,                            -- 全量所属组（含主组；单设备可入多组，6.1.3）
  site TEXT,                                 -- 所在站点/机房（文本可空；B39 预留）
  -- ===== 采集组（6.1.1）=====
  snmp_version TEXT,                         -- v1|v2c|v3（逐台记）
  credential_id INTEGER REFERENCES credentials(id), -- 只存引用 ID，不存凭据值本体
  host_id INTEGER REFERENCES hosts(id),      -- 采集归属主机（一台设备唯一归属，防双采）
  collector_instance_id INTEGER REFERENCES component_instances(id), -- 采集器实例（可空，与 host_id 合成完整采集归属）
  data_mode TEXT,                            -- pull|push（Telegraf/Categraf 类采集器实例必填、设备侧可空；双模裁决）
  collect_interval_sec INTEGER,              -- 60|120|300 三档；复审修订：只作设备级默认值，实际采集周期按四档（traffic/status/health/neighbor）在勾选集与模块层落定（§9 轮询分档）
  collect_tier TEXT,                         -- core|aggregation|access（采集档次，决定轮询分档）
  mib_match_status TEXT,                     -- matched|unmatched|recheck（按型号+固件查 MIB—固件基线登记表）
  v3_verify_status TEXT,                     -- verified|pending（无实测登记的型号只许生成「待验证」配置并标红，不许下发）
  ifindex_persistent TEXT,                   -- enabled|disabled|unconfirmed（未开/未确认走 ifName 关联）
  maintenance_start_at INTEGER,              -- 维护窗口（B34：起止+事由）
  maintenance_end_at INTEGER,
  maintenance_reason TEXT,
  trap_target TEXT,                          -- Trap 留口（B42：一期只存不消费，不进判定链）
  trap_enabled INTEGER DEFAULT 0,
  syslog_transport TEXT,                     -- tcp|udp|none（日志接入方式标记，功能本体在日志域）
  syslog_configured INTEGER DEFAULT 0,
  last_log_received_at INTEGER,
  onboarding_status TEXT NOT NULL DEFAULT 'incomplete', -- completed|incomplete（七步向导，B9）
  onboarding_missing_steps JSON,             -- 缺步清单（缺任一步只进「纳管未完成」清单）
  -- ===== 留底组（6.1.1：存引用不存正文）=====
  onboarding_baseline_ref TEXT,              -- 第七步关键子树抽查留底引用（严禁整树 walk）
  last_walk_ref TEXT,                        -- 最近一次原始 snmpwalk 留底引用（排障与对账底账）
  config_backup_ref TEXT,                    -- 设备配置备份主链产物引用（10.7）
  -- ===== 状态与通用 =====
  port INTEGER NOT NULL DEFAULT 161,
  status TEXT NOT NULL DEFAULT 'unknown',    -- unknown|collecting|silent|auth_failed|unreachable
  first_seen_at INTEGER,
  last_seen_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
CREATE INDEX idx_devices_host ON devices(host_id);
CREATE INDEX idx_devices_group ON devices(group_id);
CREATE INDEX idx_devices_status ON devices(status);
CREATE UNIQUE INDEX idx_devices_mgmt_ip ON devices(mgmt_ip) WHERE deleted_at IS NULL;

CREATE TABLE device_ports (                  -- 端口级视图（B12；状态变化时刻为真实时间）
  id INTEGER PRIMARY KEY,
  device_id INTEGER NOT NULL REFERENCES devices(id),
  if_index INTEGER NOT NULL,
  if_name TEXT,                              -- 归一化后；归一化在平台导入侧执行，失败留痕不许静默改名
  if_descr TEXT,
  oper_status TEXT,
  admin_status TEXT,
  speed_bps INTEGER,                         -- NULL 允许；缺失禁 0
  last_change_at INTEGER,                    -- ifLastChange 结合 sysUpTime 换算真实时刻，禁显 TimeTicks 原值
  updated_at INTEGER NOT NULL,
  UNIQUE(device_id, if_index)
);

CREATE TABLE mib_packages (                  -- MIB 资产（编译失败必须显形，禁残缺 MIB 静默放行）
  id INTEGER PRIMARY KEY,
  vendor TEXT NOT NULL,
  name TEXT NOT NULL,
  version TEXT,
  file_path TEXT,
  compile_status TEXT NOT NULL,              -- ok|failed|partial（三项全过才许「可用」）
  compile_error TEXT,                        -- 失败明细精确到文件/行/原因/缺哪个 IMPORTS/哪个 TC
  oid_count INTEGER,
  source TEXT,                               -- 来源：厂商发布渠道/随固件版本（6.2.1）
  applicable_models TEXT,                    -- 适用型号范围
  applicable_firmware TEXT,                  -- 适用固件范围（MIB—固件基线联动）
  uploaded_by INTEGER,
  created_at INTEGER NOT NULL
);

CREATE TABLE oid_selections (                -- 勾选集
  id INTEGER PRIMARY KEY,
  device_id INTEGER NOT NULL REFERENCES devices(id),
  module TEXT NOT NULL,
  oid TEXT NOT NULL,
  oid_name TEXT,
  metric_key TEXT,
  enabled INTEGER NOT NULL DEFAULT 1,
  source TEXT,                               -- 出处三选一（6.2.3 硬门槛，复审新增）：vendor_mib|rfc|measured
  source_ref TEXT,                           -- 出处证据引用（厂商 MIB 文件名与版本 / RFC 编号 / 实测设备型号与固件版本）
  verify_status TEXT,                        -- verified|pending（待核 OID 不许进默认集，只许可选集并明示状态）
  created_at INTEGER NOT NULL,
  UNIQUE(device_id, module, oid)
);
```

MIB—固件基线登记表（6.2.4，设计预留草案，WP-03 启用编号迁移）：`mib_firmware_baselines(id, vendor, model, firmware_range, mib_package_id FK, source_level TEXT(doc|measured), doc_evidence TEXT, measured_evidence TEXT, measured_filled INTEGER DEFAULT 0, created_at)`——登记分两列记账：文档核对列与实测列，实测列没核过的留空标「待真机回填」，不许拿文档列冒充实测列。

### 3.4 组件与实例（SPEC 3.9 + 10.1.0 注册表全字段口径）

> components 表 = 3.9 最小集 ∪ 10.1.0「每条组件记录必须有、缺字段不许入库」的字段（display_name/role/tier/image/ports/depends_on/health_probe/config_files/effect_mode/data_mode_applies），一次落全。ports/depends_on/config_files 在版本层（component_versions）另有逐版本值；组件层登记注册表口径值（来自 SPEC 10.1 与源仓库扫描实物）。

```sql
CREATE TABLE components (                    -- 注册表，种子生成（seedgen → components.yaml → DB，禁手敲）
  id INTEGER PRIMARY KEY,
  key TEXT NOT NULL UNIQUE,                  -- 与源仓库 config/ 目录名一致（snmp-exporter 等），禁自创别名
  name TEXT NOT NULL,
  display_name TEXT,                         -- 中文展示名
  role TEXT,                                 -- 角色一句话，写功能不写营销词
  origin TEXT NOT NULL DEFAULT 'seed',       -- seed|platform_extension（两值枚举，禁第三值）
  optional INTEGER NOT NULL DEFAULT 0,       -- grafana/loki=1；tempo/pyroscope（扩展条目）=1
  tier TEXT NOT NULL DEFAULT 'standard',     -- core|standard|optional|extension
  category TEXT NOT NULL,                    -- storage|scrape|snmp|alert|log|tracing|profile|viz|probe|topology|agent_proxy
  description TEXT,
  image_ref TEXT,                            -- 镜像名；正式部署必须锁 digest；种子阶段 digest 未知留空
  image_source_tag TEXT,                     -- 源仓库观察到的 tag（仅实物证据记录，不作锁定）
  digest_pending INTEGER NOT NULL DEFAULT 1, -- 1=未锁 digest；正式部署前必须拦截（禁浮动 tag 部署）
  data_mode_applies INTEGER NOT NULL DEFAULT 0, -- 仅采集类组件（telegraf/telegraf-gnmi/categraf 目标）为真
  health_probe JSON,                         -- {type: http_endpoint|tcp_port|process|metrics_up|none, endpoint, verified, note}
  ports JSON,                                -- 注册表口径端口清单 [{port, protocol, exposure, note}]
  depends_on JSON,                           -- 注册表口径依赖清单；部署排序按依赖拓扑自动排序
  config_files JSON,                         -- 受管配置文件清单（相对名，下发前归一化为目标机绝对路径并校验存在）
  data_dirs JSON,                            -- 数据目录清单 [{path:目标机绝对路径, owner:"UID:GID", init_action:create|adopt|none}]（复审新增：部署预检建目录与属主授权依据；compose 证据未见处 pending，回填台账见 §17）
  effect_mode TEXT NOT NULL DEFAULT 'pending_verify', -- reload|restart|pending_verify（未核实一律 pending_verify 且按重启处理）
  scan_evidence JSON,                        -- 源仓库扫描实物证据（config 目录、文件清单、compose 主/伴生服务引用）
  created_at INTEGER NOT NULL
);

CREATE TABLE component_versions (
  id INTEGER PRIMARY KEY,
  component_id INTEGER NOT NULL REFERENCES components(id),
  version TEXT NOT NULL,
  image_digest TEXT,                         -- 锁 digest 禁只记 tag；未知留空并 digest_pending
  digest_pending INTEGER NOT NULL DEFAULT 1,
  ports JSON,
  depends_on JSON,
  config_templates JSON,
  effect_mode TEXT NOT NULL DEFAULT 'pending_verify', -- reload|restart|unknown（未核实=unknown 且按 restart 处理）
  min_agent_version TEXT,
  created_at INTEGER NOT NULL,
  UNIQUE(component_id, version)
  -- 种子阶段：源仓库镜像 tag 全为浮动 latest，不入版本库；本表空集为如实呈现
);

CREATE TABLE component_instances (
  id INTEGER PRIMARY KEY,
  component_id INTEGER NOT NULL REFERENCES components(id),
  version_id INTEGER REFERENCES component_versions(id),
  host_id INTEGER NOT NULL REFERENCES hosts(id),
  name TEXT,
  data_mode TEXT,                            -- pull|push|na（Telegraf/Categraf 双模二选一，部署时写定，模式变更走配置版本管理禁无痕切换）
  expected_version TEXT,
  agent_managed INTEGER NOT NULL DEFAULT 0,
  unit_name TEXT,
  container_name TEXT,
  health_probe JSON,                         -- 类型 http|tcp|process + 端点/端口
  status TEXT NOT NULL DEFAULT 'unknown',    -- unknown|deploying|running|degraded|down|undeployed（拿不到显 unknown，禁涂绿）
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX idx_instances_host ON component_instances(host_id);
CREATE INDEX idx_instances_component ON component_instances(component_id);

CREATE TABLE deploy_orders (                 -- 部署订单（双状态机之一）
  id INTEGER PRIMARY KEY,
  task_id INTEGER REFERENCES tasks(id),
  order_type TEXT NOT NULL,                  -- install|upgrade|uninstall|config_update
  plan_hash TEXT NOT NULL,                   -- 计划哈希幂等：同一计划重复提交只认同一订单
  status TEXT NOT NULL DEFAULT 'draft',      -- draft|queued|running|succeeded|partial_failed|failed|rolled_back（另任务级 cancelled 记于 tasks；预检/执行五阶段是 running 内阶段标记，不作订单状态名）
  targets JSON,                              -- 组件×版本×主机矩阵
  steps JSON,                                -- 每台执行步骤序列（步骤级状态 pending|running|succeeded|failed|skipped + 检查点）
  reconciliation JSON,                       -- 预留（B21 收尾对账结果：实际版本/文件哈希/探活 vs 计划）
  idempotency_key TEXT UNIQUE,
  created_by INTEGER,
  started_at INTEGER,
  finished_at INTEGER,
  created_at INTEGER NOT NULL
  -- 失败策略定版：单台停、余机续、整单记 partial_failed，不自动回滚已成功主机，失败台从检查点续装同订单
);
```

### 3.5 配置域（SPEC 3.10，双状态机之二）

```sql
CREATE TABLE config_targets (
  id INTEGER PRIMARY KEY,
  instance_id INTEGER NOT NULL REFERENCES component_instances(id),
  file_path TEXT NOT NULL,                   -- 下发前归一化为目标机绝对路径并校验存在
  format TEXT NOT NULL,                      -- yaml|toml|ini|conf|text
  active_version_id INTEGER,                 -- 每目标至多一条 active
  drift_status TEXT NOT NULL DEFAULT 'never_dispatched', -- in_sync|drifted|host_unreachable|never_dispatched（B21/D2 对账字段）
  last_drift_check_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE config_versions (               -- 配置版本状态机（双状态机之二）
  id INTEGER PRIMARY KEY,
  target_id INTEGER NOT NULL REFERENCES config_targets(id),
  version_no INTEGER NOT NULL,               -- 单调递增，旧版本不许覆盖新版本（唯一例外：rollback 订单显式指向历史版本）
  origin TEXT NOT NULL,                      -- generated|edited|imported_from_host|rollback（edited/imported 跳过 generated）
  base_version_id INTEGER,
  content TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  diff_summary TEXT,                         -- 下发当时生成落库
  validation_result JSON,                    -- 五项 P0 校验结果（8.3）
  validated_at INTEGER,
  status TEXT NOT NULL DEFAULT 'draft',      -- draft|generated|dispatched|verifying|active|dispatch_failed|verify_failed|superseded|rolled_back
  deploy_order_id INTEGER,
  expected_sample_delta JSON,                -- 下发前由 diff 算出的期望样本变化（8.2 步三数据级对账依据）
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  UNIQUE(target_id, version_no),
  UNIQUE(target_id, content_hash)
  -- 状态机：draft→generated→dispatched→verifying→active；失败进 verify_failed；
  -- verifying 超时判败按 8.2 周期制（超 2 个完整周期无新样本判败），180s 只作无周期信息时兜底；
  -- active 推进只许验活通过或收编采纳特例（仅 imported 来源、全程审计）
);

CREATE TABLE config_drift_checks (
  id INTEGER PRIMARY KEY,
  target_id INTEGER NOT NULL REFERENCES config_targets(id),
  checked_at INTEGER NOT NULL,
  check_via TEXT NOT NULL,                   -- agent_hash|ssh_fetch
  platform_active_hash TEXT,
  host_observed_hash TEXT,
  result TEXT NOT NULL,                      -- in_sync|drifted|host_unreachable|never_dispatched
  diff_summary TEXT,                         -- 常态对账只比哈希、看差异才拉全文（算完即弃只留 diff 摘要）
  triggered_by TEXT,
  created_at INTEGER NOT NULL
);

CREATE TABLE effect_matrix (                 -- 生效矩阵：数据落表不写死代码；门禁表（见本文件 §6）
  id INTEGER PRIMARY KEY,
  component_id INTEGER NOT NULL REFERENCES components(id),
  config_kind TEXT NOT NULL,
  effect_action TEXT NOT NULL,               -- reload_endpoint|signal|restart|pending_verify
  effect_mode TEXT NOT NULL,                 -- reload|restart（未核实按 restart）
  effect_signal TEXT,                        -- 生效成功的证据信号（未核实的为空并注明）
  verified INTEGER NOT NULL DEFAULT 0,       -- 0=未核实且下发锁定；1=已核实（如 snmp-exporter snmp.yml 重启=定版）
  note TEXT,
  updated_at INTEGER NOT NULL
);
```

### 3.6 关系图与健康（SPEC 3.11）

```sql
CREATE TABLE graph_nodes (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,                        -- 枚举落字：component_instance|host|device|device_port|agent
                                             -- agent 取值只预留不启用：Agent 不成图节点、不进着色、不画边（7.2）
  ref_id TEXT NOT NULL,                      -- 与 6.3.2 标签契约、审计 target_id 同一 ID 体系
  label TEXT NOT NULL,                       -- 演示数据以「[演示] 」前缀显式打标（前端与代码双重标记）
  layer TEXT,                                -- collect|ingest|store|present
  host_id INTEGER,                           -- 按监控主机分组
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE(kind, ref_id)
);

CREATE TABLE graph_edges (                   -- 组件边与拓扑边同表、按 origin 分权（定版）
  id INTEGER PRIMARY KEY,
  src_node_id INTEGER NOT NULL REFERENCES graph_nodes(id),
  dst_node_id INTEGER NOT NULL REFERENCES graph_nodes(id),
  origin TEXT NOT NULL,                      -- config_ref|discovery|deploy
                                             -- config_ref/deploy 边由平台配置与部署记录决定；
                                             -- discovery 边由拓扑快照决定，带 last_seen/expires 衰减
  relation TEXT NOT NULL,                    -- scrape|remote_write|query|dispatch|lldp|ndp|lnp|depends
  primary_binding_id INTEGER,                -- 边状态只由唯一 primary 绑定决定
  last_seen_at INTEGER,
  expires_at INTEGER,
  state TEXT NOT NULL DEFAULT 'unknown',     -- confirmed|unilateral|stale|expired|unknown
                                             -- 拓扑边四态：单边待确认=unilateral 虚线；缺失 1 轮=stale；
                                             -- 连续缺失 2 轮=expired 移出图面保留记录；来源断供 >3 轮整体置灰
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
  -- 拓扑唯一事实源=导入 API 落库（POST /api/topology/ingest 主路径；/api/topology/snapshots 为同一入口别名），禁「写 VM 靠标签查」
);

CREATE TABLE edge_metric_bindings (
  id INTEGER PRIMARY KEY,
  edge_id INTEGER NOT NULL REFERENCES graph_edges(id),
  metric_key TEXT NOT NULL,
  promql_template TEXT,                      -- 后端模板拼装，前端禁传原生查询语言
  role TEXT NOT NULL,                        -- primary|aux（每边至多一条 primary；auxiliary 永不参与判定）
  unit TEXT,
  source_table TEXT,                         -- 信号来源标注：vmagent|exporter|platform_db|derived|vm（A5 类边来源是平台库，不是 MetricsQL，必须明标）
  derived_formula TEXT,                      -- 派生指标须标 derived+公式（A2-4/A3-3）
  verified INTEGER NOT NULL DEFAULT 0,       -- 0=待核（基准版本 /metrics 原文对齐前禁入判定链，只许作 aux 展示）
  created_at INTEGER NOT NULL
);

CREATE TABLE metric_dictionary (             -- 指标字典（V12：先于可视化；无字典条目不许上图、不许进判定模板）
  id INTEGER PRIMARY KEY,
  metric_key TEXT NOT NULL UNIQUE,
  name TEXT,
  source_oid TEXT,                           -- 来源 OID（6.2.5）
  type TEXT NOT NULL,                        -- counter|gauge|enum|discrete-count（6.2.5 四值扩展；新指标缺 type 不许上图）
  unit TEXT NOT NULL,                        -- 字节/比特禁混（V7 由 unit 驱动换算）
  wrap_bits INTEGER,                         -- 计数器回绕位数 32|64（V2 后端按此补偿回绕；非计数器为 NULL）
  collect_tier TEXT,                         -- 所属采集档
  source_component TEXT,
  description TEXT,
  created_at INTEGER NOT NULL
);

-- metric_dictionary 首条登记（复审新增，随种子入库；格式照 SPEC 6.2.5 示例）：
--   metric_key=sysUpTime，source_oid=1.3.6.1.2.1.1.3，type=gauge（TimeTicks），unit=10ms ticks，
--   wrap_bits=32（约 497 天回绕），description=设备运行时长：ifLastChange 换算（§3.3 device_ports）、
--   静默分类重启事件（§5）与重启判定/清零兜底（§9）共用。
--   gauge-with-wrap 例外注记：wrap_bits 默认只给 counter（非计数器为 NULL），sysUpTime 是 gauge/TimeTicks
--   但 32 位回绕——此例外成立，V2 回绕补偿对其同样生效；重启判定须区分「回绕」与「真实回退」（SPEC 6.2.5）。

CREATE TABLE health_observations (           -- 合成结果历史，保留 ≥30 天
  id INTEGER PRIMARY KEY,
  node_kind TEXT NOT NULL,
  node_id TEXT NOT NULL,
  state TEXT NOT NULL,                       -- ok|warn|down|unknown|grey（VM 不可达全场 grey；未知禁涂绿）
  sources JSON,                              -- 四源各自结论与时间
  probe_conflict INTEGER NOT NULL DEFAULT 0, -- 双通道观测冲突打标留痕
  basis JSON,                                -- 探活来源/时刻留痕
  computed_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE INDEX idx_health_obs ON health_observations(node_kind, node_id, computed_at);

CREATE TABLE health_policies (               -- 合成口径落表
  id INTEGER PRIMARY KEY,
  scope TEXT NOT NULL,                       -- global|component|device
  scope_key TEXT,
  down_cycles INTEGER NOT NULL DEFAULT 3,    -- 数据面 ≥3 周期缺失判红
  warn_cycles INTEGER NOT NULL DEFAULT 2,    -- 1–2 判黄
  freshness_sec INTEGER,
  vm_unreachable_grey INTEGER NOT NULL DEFAULT 1, -- VM 不可达全场置灰
  updated_at INTEGER NOT NULL
  -- 裁决注记：本表不设 probe_precedence（探活优先级）取值位——双通道合成采 7.2 确定性合成表，
  -- 优先级机制已驳回，不许实现
);

CREATE TABLE graph_layouts (                 -- 布局只在结构变化时重算，状态刷新禁重排（坐标持久化）
  id INTEGER PRIMARY KEY,
  view TEXT NOT NULL,                        -- component|topology|overlay
  node_id TEXT NOT NULL,
  x REAL NOT NULL,
  y REAL NOT NULL,
  collapsed INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL,
  UNIQUE(view, node_id)
);

CREATE TABLE component_status_observations ( -- 双路原始探活（Agent 本地 + 平台侧），保留 7 天滚动清
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL,
  instance_id INTEGER,
  source TEXT NOT NULL,                      -- agent_local|platform_probe（两路分开存、永不互覆）
  process_state TEXT,
  port_state TEXT,
  health_state TEXT,
  version_observed TEXT,
  started_at INTEGER,
  restart_count INTEGER,
  cpu_pct REAL,
  mem_bytes INTEGER,
  config_hashes JSON,
  ts_agent INTEGER,                          -- Agent 本地时间（只作参考列）
  ts_recv INTEGER NOT NULL,                  -- 平台接收时间（权威）
  seq INTEGER NOT NULL,
  created_at INTEGER NOT NULL
  -- 映射不上 instance 的进待认领，不静默丢
);

CREATE TABLE topology_snapshots (            -- 拓扑唯一事实源=平台落库快照
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL,
  batch_id TEXT NOT NULL,
  received_at INTEGER NOT NULL,              -- ts_recv
  payload JSON NOT NULL,                     -- 全量邻居快照 JSON（快照头含采集主机、轮起止时间戳、schema 版本）
  edge_count INTEGER,
  status TEXT NOT NULL,                      -- applied|rejected
  created_at INTEGER NOT NULL
  -- 同批次重投幂等；平台按来源整轮替换其 discovery 边集；原始快照整包留档
);
```

### 3.7 日志存储（月分库，与主库分离；SPEC 3.12 + 9.1 日志四条 P0 落 DDL）

每文件 `logs-YYYYMM.db`，按 `ts_recv` 的月份切分（**禁按设备时间切**），文件内两表：

```sql
-- ==== 月分库内表 ====
CREATE TABLE log_entries (
  id INTEGER PRIMARY KEY,
  ts_recv INTEGER NOT NULL,                  -- P0-1 双时间戳之一：syslog-ng 模板带出的接收时间；分片键/排序/索引键/权威时间
  ts_dev INTEGER,                         -- P0-1 双时间戳之二：设备时间（可空，只展示并标注「设备时间」，不参与排序）
  ts_ingest INTEGER,                         -- 摄入时间（仅排障）
  device_id INTEGER,                         -- NULL=未归属（raw_host 保留，设入口可事后补归属）
  raw_host TEXT,
  facility INTEGER,
  severity INTEGER,                          -- 0-7 原始整数
  program TEXT,
  raw TEXT NOT NULL,                         -- P0-2 原文保真：取自 syslog-ng 落盘的未加工原始报文段，禁字段重组
  parse_state TEXT NOT NULL,                 -- parsed|unstructured（解析失败整条入 unstructured 不许丢）
  idem_key TEXT UNIQUE                       -- （来源主机+落盘文件标识+字节偏移）哈希；冲突跳过并计入对账
);
CREATE INDEX idx_log_entries_device ON log_entries(device_id, ts_recv);
CREATE INDEX idx_log_entries_recv ON log_entries(ts_recv);
CREATE VIRTUAL TABLE log_entries_fts USING fts5(raw, program);  -- 与主表同步（FTS5 短语查询由后端拼装）

CREATE TABLE log_meta (                      -- 库内自描述
  key TEXT PRIMARY KEY,
  value TEXT                                 -- schema 版本与本库起止 ts_recv
);

-- ==== 主库登记表 ====
CREATE TABLE log_shards (
  id INTEGER PRIMARY KEY,
  month TEXT NOT NULL UNIQUE,                -- YYYYMM
  file_path TEXT NOT NULL,
  min_ts_recv INTEGER,
  max_ts_recv INTEGER,
  row_count INTEGER,
  status TEXT NOT NULL DEFAULT 'active',     -- active|sealed
  created_at INTEGER NOT NULL
  -- P0-3 月库删除判据（落清理任务设计）：整月条目 ts_recv 全部超 90 天才可删文件；
  -- 在线窗实际 90–120 天；禁「只留最近 3 个整月文件」写法（月初会无声缩到约 60 天）
);

CREATE TABLE log_ingest_offsets (
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL,
  file_id TEXT NOT NULL,
  byte_offset INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
  -- 写成功才推进偏移；摄入器检出轮转/截断报红留痕
);

CREATE TABLE log_drop_counters (             -- P0-4：限速丢弃按设备计数落库
  id INTEGER PRIMARY KEY,
  device_key TEXT NOT NULL,
  window_start INTEGER NOT NULL,
  dropped_count INTEGER NOT NULL,
  created_at INTEGER NOT NULL
  -- 检索结果必须显形「本窗 N 条因限速未入库」；护栏参考值每设备 200 条/秒，超限采样丢弃但可数可查
);

CREATE TABLE log_recon_daily (               -- 三方对账：落盘=入库+丢弃，diff≠0 进采集质量中心
  id INTEGER PRIMARY KEY,
  day TEXT NOT NULL,
  device_key TEXT NOT NULL,
  filed_count INTEGER NOT NULL,
  ingested_count INTEGER NOT NULL,
  dropped_count INTEGER NOT NULL,
  diff INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
```

**日志四条 P0（落 DDL 与清理任务设计，未清零不许在功能对账打勾）**：P0-1 双时间戳（上表 `ts_recv` + `ts_dev`，排序/分片/索引一律 ts_recv）；P0-2 原文保真链（`raw` 取自 syslog-ng 落盘原始报文段禁字段重组；syslog-ng 接收长度上限写进部署口径，长报文截断须可察）；P0-3 月库删除判据（整月 ts_recv 全超 90 天才许删，落 log_shards 状态机与清理 worker 设计）；P0-4 限速丢弃按设备计数落 `log_drop_counters`、检索结果显形。

### 3.8 其余登记表（SPEC 3.13）

```sql
CREATE TABLE platform_backups (
  id INTEGER PRIMARY KEY,
  kind TEXT NOT NULL,                        -- scheduled|manual|pre_restore
  file_path TEXT NOT NULL,
  size_bytes INTEGER NOT NULL,
  sha256 TEXT NOT NULL,
  includes TEXT NOT NULL,                    -- 平台库/配置/密钥文件分开标注；密钥文件只记有无不记内容
  status TEXT NOT NULL,                      -- created|verified|restored|failed
  created_by INTEGER,
  created_at INTEGER NOT NULL
  -- 恢复后五项自动核对：管理员可登录、注册表条数对账、配置版本历史可查、主机档案与部署记录可查、凭据密文抽验可解
);

CREATE TABLE evidence_refs (                 -- 根因/下钻统一引用结构（五类证据共用；禁百分比置信）
  id INTEGER PRIMARY KEY,
  type TEXT NOT NULL,                        -- metric|log|graph|audit|version
  ref TEXT NOT NULL,
  from_at INTEGER,
  to_at INTEGER,
  summary TEXT,
  grade TEXT,                                -- verified|strong_suspect|time_only（已证实/强嫌疑/仅时间相关；二期根因启用）
  created_at INTEGER NOT NULL
);

CREATE TABLE placeholder_apis (              -- 占位登记：未实现接口返 501 并在此登记，禁空接口返成功装实现
  id INTEGER PRIMARY KEY,
  method TEXT NOT NULL,
  path TEXT NOT NULL,
  reason TEXT NOT NULL,
  planned TEXT NOT NULL,                     -- 归属工作包
  created_at INTEGER NOT NULL
);
```

### 3.9 表计数与差异注记

- 本章实际建表 **41 张**（3.1 五张 + 3.2 五张〔含复审批注新增的 v3_verifications〕 + 3.3 五张 + 3.4 四张 + 3.5 四张 + 3.6 九张 + 3.7 六张〔月分库内 2 张逻辑表 + 主库登记 4 张〕 + 3.8 三张），另有基础设施表 `schema_migrations`、`seed_meta` 两张（迁移/种子版本校验用，SPEC 3.4 要求，不计入业务表）。复审新增的 credentials v3 参数组各列、v3_verifications 表、oid_selections 出处三列、components.data_dirs 均不回改已落库的 0001 迁移，按 §3.0 迁移纪律以 0002 编号迁移补齐（WP-03 开工前）。
- **差异注记（按 SPEC §0.9 纪律上报，不自行改判）**：SPEC 3.13 表计数小结写「32 张」，与其 3.6–3.13 逐节枚举的 40 张不一致。本设计按逐节枚举全量落（「一项不许少」口径优先），已记录于 PROGRESS.md 待裁决。
- 另有设计预留草案（不进 0001 迁移、启用时以编号迁移另加）：`mib_firmware_baselines`（§3.3 末）、`deploy_plan_templates`（B23 部署方案模板版本化，二期实现、版本字段先行）。

### 3.10 预留字段清单（一期只落字段不实现功能）

| 预留项 | 出处 | 落点 |
|---|---|---|
| 维护窗口（起止+事由+标记） | B34/6.1.6 附注 | devices.maintenance_start_at/end_at/reason |
| Trap 目标与开关（一期只存不消费，不进判定链） | B42/7.6 | devices.trap_target / trap_enabled |
| 站点字段 | B39/6.1.1 | devices.site、hosts.site |
| 凭据有效期与吊销 | B25 | credentials.valid_until/status/revoked_at |
| 期望—实际对账 | B21/10.2.1 第 6 条 | deploy_orders.reconciliation JSON；config_targets.drift_status |
| 部署方案模板版本化 | B23 | deploy_plan_templates 草案（§3.9） |
| Agent 能力协商 | 11.5/11.6 | agents.capabilities JSON（proto_min/proto_max 两键） |
| 执行令牌 | 11.8 | exec_tokens 表（结构全量预留） |
| 双模数据面 | 6.3.1/10.1.5 | component_instances.data_mode、devices.data_mode |
| 固件变更历史 | 6.1.1 | devices.firmware 现值 + audit_log(action=firmware_change) 留历史 |

## 4. API 契约

统一约定（SPEC 第四章）：前缀 `/api`；统一错误结构 `{code, message, details}`；列表接口统一 `page/page_size`（日志走游标）+ 明确排序；写操作进 audit_log；**未实现一律 501 + 进 placeholder_apis 登记，禁写壳返成功**。所有只读出参携带 `generated_at`（响应生成时刻）与 `data_time`（底层数据最新时刻；无数据时为 null 并配 available/reason 空态，禁拿旧数据续命、禁白屏）。

### 4.1 三组只读 API（首批必实现，WP-01 落地）

| # | 方法与路径 | 入参 | 出参要点 |
|---|---|---|---|
| 1 | `GET /api/components` | category/optional 过滤、分页 | 组件注册表行：key/name/display_name/origin/tier/optional/category/effect_mode/版本数；出参含 optional 组件注记「平台功能不依赖此组件」 |
| 2 | `GET /api/components/:key` | — | 组件详情 + 版本列表 + 生效矩阵条目 + 扫描实物证据（config 文件清单、compose 主/伴生服务） |
| 3 | `GET /api/components/:key/versions` | 分页 | version/digest/digest_pending/ports/depends_on/effect_mode；种子阶段空集（浮动 tag 不入版本库）如实呈现 |
| 4 | `GET /api/hosts` | status 过滤、分页 | 主机行 + agent 三态呈现（未装/在线/失联；agent_expected=1 且无在线 Agent 显「应装未装」） |
| 5 | `GET /api/hosts/:id` | — | 主机详情 + 实例清单 + Agent 状态 |
| 6 | `GET /api/graph` | view=component\|topology\|overlay | nodes[]+edges[]：含 state、host 分组、布局坐标、数据时间；规模护栏：节点 ≈280/边 <800，叠加全显上限 ≤150，超限聚合折叠 |
| 7 | `GET /api/graph/nodes/:id` | — | 节点下钻：关联配置（哪个文件的哪个参数）、实例状态与四源依据 |
| 8 | `GET /api/graph/edges/:id` | — | 边详情：绑定指标、primary 判定依据、配置文件来源行 |

**#6 GET /api/graph 出参契约（字段级）**：

```jsonc
{
  "view": "component|topology|overlay",
  "generated_at": 0, "data_time": null,          // 毫秒 UTC；无数据时 null
  "demo_seeded": true,                            // 演示数据在库时为 true，前端必须渲染演示横幅
  "demo_note": "图中含演示数据（[演示] 前缀与 demo 标记），非真实部署状态",
  "scale": {"nodes": 0, "edges": 0, "node_guard": 280, "edge_guard": 800, "overlay_display_max": 150, "truncated": false},
  "nodes": [{
    "id": 0, "kind": "component_instance|host|device|device_port", "ref_id": "",
    "label": "", "layer": "collect|ingest|store|present|null", "host_id": 0, "host_name": "",
    "state": "unknown",                           // 只读平台库最近一次 health_observations；无记录一律 unknown，禁涂绿
    "state_computed_at": null,                    // 合成结果时刻；null=从未合成
    "demo": false,                                // 服务端按「[演示] 」前缀计算，前端不自行判断
    "layout": {"x": 0.0, "y": 0.0, "collapsed": false},  // 来自 graph_layouts；无坐标时 null（前端布局但不回写？——WP-01 只读，回写接口 501）
    "agent_badge": null                           // 仅 host 节点：{state: online|late|offline|not_installed, last_seen_at}；Agent 永不成节点
  }],
  "edges": [{
    "id": 0, "src_node_id": 0, "dst_node_id": 0, "origin": "config_ref|discovery|deploy",
    "relation": "scrape|remote_write|query|dispatch|lldp|ndp|lnp|depends",
    "state": "unknown",                           // confirmed|unilateral|stale|expired|unknown
    "last_seen_at": null, "primary_metric_key": null, "unit": null, "demo": false
  }]
}
```

- `view=topology`：只取 device/device_port 节点与 origin=discovery 的边；无拓扑快照时返回 `available:false + reason:"拓扑快照未接入（导入 API 未运行）"` 空态。
- `view=overlay`：组件层+拓扑层合计仍受 280/800 护栏，超限同主机同类实例折叠为组节点并返回 `truncated:true`。

**#7/#8 下钻契约**：节点详情按 kind 分支出参——`component_instance`：实例行（status/version/data_mode/health_probe）+ 所属组件 + 生效矩阵条目 + 四源依据 `{deploy_record, probe_ext, probe_local, data_plane, freshness}`（各源 `{state, at, note}`，无数据一律 `"unknown"`）+ 关联配置 `config_targets[]`（file_path/format/active_version/drift_status）；`device`：设备档案摘要 + 采集归属（host+实例+data_mode）+ 状态；`host`：主机行 + 实例清单 + Agent 徽标。边详情：边行 + `bindings[]`（metric_key/role/unit/source_table/derived_formula/verified/promql_template 不下发原文，只下发模板标识）+ primary 判定依据（为何它决定边态）+ 配置文件来源行（config_ref 边才有可能非空）。

### 4.2 取数口（后端代理，前端禁传原生查询语言；契约先行，WP-01 实现占位 501）

| # | 方法与路径 | 入参 | 出参/护栏 |
|---|---|---|---|
| 9 | `POST /api/metrics/series` | 指标目录 key 或边绑定 id、anchor、from/to、step 档位 | 序列点集；护栏：单查点数上限 ≈11000、单用户并发 ≤4/全局 ≤16、超时 30s 熔断、超 500 序列强制聚合；计数器后端差分出速率（V1）、按 wrap_bits 处理回绕（V2）、缺口禁补 0（V4/V5） |
| 10 | `GET /api/graph/edges/:id/series` | from/to | 该边 primary 指标曲线（走同一取数内核） |
| 11 | `POST /api/logs/search` | device_id 或 group_id、from/to（按 ts_recv）、keywords[]（AND，后端转 FTS5 短语查询）、severity_max、facility/program、cursor | 倒序结果 + 原文高亮片段 + 本窗限速丢弃数（log_drop_counters 显形）+ 空态四态（未配置/已配置零到达/摄入积压/真无数据）；游标分页禁 offset。**裁决注记：本口数据源为平台原生日志月分库（§3.7），不是 Loki 代理——早期「后端代理查 Loki」口径已被原生化定版取代，接口签名不变。** |
| 12 | `GET /api/graph/path` | from_kind/from_id/to_kind/to_id、max_hops（默认 16、硬上限 32、超限 400）、include_unconfirmed（默认 false） | `path_state: found\|broken\|no_path\|endpoint_unmanaged\|trial`、hops[]（进出端口 ifName、edge_state、source_proto、evidence_grade、last_seen_at）、path_freshness_at（沿途最小值）、weakest_grade、degraded{at_seq,kind,last_seen_at}、固定 note「拓扑连通路径，非流量转发路径」；只许标断不许拼假路（分级与呈现红线见 §11.3 与 SPEC 7.6） |

四个取数口在 WP-01 **一律 501 占位**并登记 placeholder_apis（实现归 WP-08/WP-11，与 placeholder_apis 登记一致——2026-10-31 副线A 对账更正：原「WP-04/WP-08/WP-11」中的 WP-04 名下无取数口条目，#9/#10/#11 归 WP-08、#12 归 WP-11）；本节为契约定版，实现时不得改签名。

### 4.3 DrillContext 契约（SPEC 4.3 全文口径）

```text
DrillContext（URL query 可承载，前端 store 只做镜像）：
  anchor_kind : component_instance | host | device | port | edge | alert | topology_node
  anchor_id   : 与 graph/审计同一 ID 体系
  from / to   : UTC 时间窗；window_preset: 1h|6h|24h|7d|custom
  via_evidence: 可选 evidence_id
```

规则：任何视图必须可由 DrillContext 深链打开（刷新不丢）；互跳只换 anchor 与视图、永不丢时间窗；目标视图无数据返回 `available:false + reason` 空态，禁白屏、禁拿别的对象垫数据。

### 4.4 SSE 事件协议（长任务进度）

- 端点：`GET /api/tasks/:id/events`（SSE；WP-01 占位 501，WP-04 点亮）。
- 事件源为 `task_events` 表：`{id, task_id, seq, type: progress|log|state|done, payload, created_at}`，唯一约束 `(task_id, seq)`。
- 客户端带 `Last-Event-ID`（= last_seq）重连补拉，服务端按 seq 续推；禁前端轮询全量。
- 连接建立即回放 `seq > last_seq` 的事件；心跳注释行 `: ping` 维持连接；服务端 30s 无事件发 ping。

### 4.5 写类 API 预留清单（契约先行、按工作包点亮，未点亮 501）

- 认证与账号：`POST /api/auth/login|logout`、`GET /api/auth/me`、用户管理 CRUD（admin）——WP-02。
- 设备域：设备 CRUD、分组 CRUD、CSV 批量导入/导出、批量动作（连通/凭据校验/OID 实测/改分组，全部任务化）、`POST /api/devices/:id/oid-test`（单 OID GET 实测，任务化回结果，大表黑名单拦截全量 walk）——WP-03。
- 采集配置：勾选集保存、配置生成（四引擎：snmp.yml/telegraf/categraf/vmagent scrape）、生成前校验、diff 预览——走 config_versions 状态机——WP-03/04。
- 部署：`POST /api/deploy-orders`（带 idempotency_key）、`GET /api/deploy-orders/:id`、回滚、SSE `GET /api/tasks/:id/events`——WP-04。
- 配置在线编辑 12 条（9.3 契约级，逐条照录）：`GET /api/config-targets?instance_id=`、`GET /api/config-targets/:id`、`GET /api/config-targets/:id/versions`、`GET /api/config-versions/:id`、`POST /api/config-targets/:id/drafts`（base_version_id+content）、`PUT /api/config-versions/:id`（仅 draft 可改，非 draft 返 409）、`POST /api/config-versions/:id/validate`（结构化 errors 行号/字段/原因）、`GET /api/config-versions/:id/diff?against=active`、`POST /api/config-versions/:id/dispatch`（expected_active_hash，过三闸建单）、`POST /api/config-targets/:id/drift-check`、`POST /api/config-targets/:id/adopt` + `POST /api/config-versions/:id/adopt-confirm`、`POST /api/config-versions/:id/rollback`——WP-06。
- Agent 监控面 4 条 + 执行面 3 条（§13.3/13.4 端点表）——WP-05/WP-10。
- 运维：平台备份/恢复、凭据巡检、拓扑快照导入 `POST /api/topology/ingest`（复审定版主路径；全量快照、origin=discovery 落 graph_edges；路径别名 `/api/topology/snapshots` 同一入口同一 schema，不许两套实现）、采集质量查询（静默清单/对账差额/未归属日志）——WP-04/08。
- 全局搜索一口（B14）：设备/OID/主机/组件四类分组返回，契约先行实现二期——占位 501。

### 4.6 边—指标来源表（7.3 五类 23 条，冻结全量；落 edge_metric_bindings 注册与 DESIGN 双处）

总则：每类边必须同时具备「状态、量、耗时/时延」三类信号，缺一类该边只能显未知；边态四种——正常/异常/未知（无样本或样本龄 <2 周期）/不可判定（VM 不可达，全图置灰）；判定窗口用周期数不用绝对秒数；边的「量」语义是「每轮样本数」，禁止拿物理链路带宽冒充、禁止缺失轮次记 0；每条边至多一条 primary（唯一决定边状态），auxiliary 永不参与判定；无 primary 的边不渲染状态色、恒显未知；**待核指标在基准版本 /metrics 原文对齐冻结前，禁止被健康判定、边状态合成与任何验收条件引用**，只许进下钻详情可选展示。按模式分行：snmp_exporter 恒 pull 走 A1+A2；Telegraf/Categraf 的 pull 实例走 A2、push 实例走 A3。

**A1. SNMP 采集边（设备 → snmp_exporter），5 条**

| # | 指标 | 来源与口径 | primary | 待核 | 缺失时 |
|---|---|---|---|---|---|
| A1-1 | 最近一轮采集成功与否 | vmagent 侧该设备抓取目标 up 与 exporter 侧采集结果复合判定，单看任何一侧不许定色 | ✔ | 否 | 两侧皆无样本 → 未知 |
| A1-2 | 每轮返回 PDU 数 `snmp_scrape_pdus_returned` | exporter 自暴露指标（待核） | — | ✔ | 无 → 该项显「—」，量由 A1-3 撑，不许编造 |
| A1-3 | 每轮样本数 `scrape_samples_scraped` | vmagent 按设备目标维度 | — | 否 | 无样本 → 未知 |
| A1-4 | 每轮采集耗时 `snmp_scrape_duration_seconds` | exporter 自暴露指标（待核）；>0.8×周期判黄、超时判红 | — | ✔ | 无 → 耗时位未知，禁拿抓取耗时顶替 |
| A1-5 | 设备数据新鲜度 | 当前时间 − 该设备 ifHCInOctets 任一实例最近样本时间戳；>2 周期无新点判数据层断 | — | 否 | 从未出过样本 → 未知（新设备不许一上来判死） |

注：exporter 进程整体不在时，组件节点判红、此边随源置灰并注记「源组件不可用」。

**A2. 抓取边（vmagent → 各 exporter），4 条**：A2-1 `up`（primary，≥3 周期为 0 判红、1–2 判黄；未配置/无样本 → 未知）；A2-2 `scrape_samples_scraped`（无 → 未知）；A2-3 `scrape_duration_seconds`（端到端主口径；逼近 scrape_timeout 判黄；无 → 耗时位未知）；A2-4 样本数突变率（derived，>30% 边黄挂事件；不足两轮 → 显「积累中」）。注：A2-3 是 vmagent 侧端到端耗时（主），A1-4 是 exporter 侧内部采集耗时（辅），不许混用。

**A3. Remote write 边（Telegraf/Categraf → VM，push 模式），4 条**（双侧对账：发送端活着 + VM 侧真有新数据到）：A3-1 发送端存活（平台探活，归源二；无结果 → 未知）；A3-2 VM 侧数据到达新鲜度（primary；来源标签未定型前边只许显未知）；A3-3 样本到达速率（derived，突降按 A2-4 口径挂事件）；A3-4 发送端写入失败计数（各版本口径不一，以部署版本实测原文为准；核不到 → 该项不设，禁用 A3-2 反推冒充）。

**A4. 查询边（VM → Grafana / vmalert），6 条（两子向各 3）**：VM→Grafana：A4-1 Grafana 存活与数据源健康（探活+健康接口，部署形态定后核，待核）；A4-2 查询请求速率（VM 自暴露计数类，待核；无 → 量位未知，禁拿「面板能打开」冒充边有流量）；A4-3 查询耗时分位 p95（待核）。VM→vmalert：A4-4 规则评估状态（待核；vmalert 没在评估 = 此边实质已断，禁显绿）；A4-5 规则评估耗时（待核）；A4-6 告警产出与投递（待核；发送失败 → 边红并进站内事件中心）。

**A5. 平台下发边（平台 → 监控主机；平台 → 设备配置通道），4 条**——此边在 VM 里没有任何现成指标，**来源是平台库（订单与版本状态机），不是 MetricsQL，source_table=platform_db 必须明标**：A5-1 最近一次下发终态 + 生效验证结果（从未下发 → 「未下发」中性态不绿不红；已下发未验活 → 黄标「未验活」）；A5-2 近 24h 下发次数与成功率（成功率以验活通过计，不以文件送达计）；A5-3 最近一次端到端时延（发起 → 生效验证完成；未验活 → 显「未闭环」）；A5-4 版本差（期望 vs 生效；对账未跑 → 显「未对账」，禁默认「无漂移」）。

## 5. 健康与判定口径落库（SPEC 第七章定版口径的落表说明）

- **四源合成**：源一部署记录、源二平台探活（含 Agent 本地一路，双通道）、源三 up/scrape 数据面、源四设备数据新鲜度；节点颜色取适用源中最差一源；任何适用源无数据该源记「未知」禁默认绿；VM 不可达时数据面相关源整体「不可判定」，全图置灰标「健康数据不可用」。阈值一律周期制：连续 ≥3 周期异常判红、1–2 判黄；「周期」= 该对象自己的采集间隔，按错峰后应到时间算。落表：`health_observations`（结果历史，≥30 天）、`health_policies`（阈值落表；**不设 probe_precedence 位**）。
- **源二双通道合成表（7.2 定版）**：本地判死→异常（平台不许翻案）；本地活+外部通→正常；本地活+外部不通→异常（注记「本地存活、外部不可达」）；本地未知→按 probe_ext 单通道（注记「Agent 失联」）；外部无结果→按 probe_local（注记「平台探活缺失」）。两路原始观测分开落 `component_status_observations`（source=agent_local / platform_probe），冲突打 `probe_conflict` 标记。Agent 心跳 30s：迟到 1–2 周期只作注记与徽标变黄；连续 ≥3 周期（≥90s）判失联——probe_local 强制置未知、源二切单通道、失联事件进站内事件中心；失联 >30 分钟走平台自运维告警，不进任何组件的图颜色。Agent 本地结果超 2 个心跳周期未更新降为未知参与合成。**两种冲突终判**：Agent 说活但数据面没数 → 按数据面判红（注记「进程存活、数据面断流」）；Agent 失联但数据面正常 → 组件不许判红。
- **组件自报指标归类**：/metrics「取不取得到」归源二；取到的数值内容一律归源三。拓扑边新鲜度不并入四源；图上着色来源只有四源合成一处，事件类数据禁止参与着色；Agent 状态不参与任何节点着色。
- **静默设备**（7.4）：超 2 个自身轮询周期无新样本判静默、自动进静默清单；清单条目带分岔证据（凭据巡检分类/最近 scrape 分类/维护窗口/sysUpTime 重启事件）；失败分类枚举 timeout/noSuchObject/认证失败/视图拦截/tooBig/计数器异常全平台共用；样本数突降 >30% 出事件；采集耗时拖尾榜处置先于定位。
- **拓扑边四态**（7.5）：confirmed 实线 / unilateral 虚线待确认（不进断链判定与告警输入）/ stale 灰虚线（缺 1 轮）/ expired（连续缺 2 轮移出图面保留记录）；来源断供 >1 轮标「数据过期」、>3 轮该来源整体置灰；边详情必含 last_seen、来源协议、确认状态、连续缺失轮数；拓扑边新鲜度不并入四源、拓扑陈旧不许染红设备节点与采集边。拓扑喂入：topology 组件按轮产出全量邻居快照 JSON 推平台导入 API 落库为唯一事实源；合并在平台侧（接口键 ifName、LLDP 优先、冲突留痕；映射失败进待认领清单）。
- **路径追踪**（7.6）：设备侧只有邻居图上的路径重建，对外文案统一「路径追踪（基于拓扑的逐跳路径重建）」，禁止 trace/链路追踪字样；A 级（一期图模型能做：设备级路径重建、逐跳健康叠加、断链点显形、新鲜度=沿途 last_seen 最小值）；B 级（端口级路径、L2 MAC 追踪按需点查、聚合组区分）；C 级做不到不许吹（流量转发路径、历史回放、秒级 trace、跨未纳管透传）。呈现红线四种断法分开标；每跳带证据等级，整条路径等级=最弱一跳。
- **WP-01 边界**：今晚只落数据模型与契约，不实现合成逻辑（TASK 关键裁决）。

## 6. 生效矩阵（框架 + 首批条目；SPEC 8.5 定版）

生效矩阵是配置下发的门禁表（数据落 `effect_matrix` 表）：每个组件登记其配置变更后的生效方式。**未逐项核实的条目一律按「重启生效」处理（effect_mode=restart + verified=0 + 下发锁定），对应下发功能在核实关闭前锁定**——宁可慢，不许假装热加载。`effect_action` 枚举：`reload_endpoint | signal | restart | pending_verify`。

**首批条目（MVP 五件 + optional/extension 四条；设计期即登记，数据随种子入库——tempo/pyroscope 在 DB 无组件行，仅本表登记设计口径，其 effect_matrix 行随扩展条目启用批次入库）**：

| 组件 | 配置类别 | effect_action | effect_mode | 生效信号（effect_signal） | verified | 备注 |
|---|---|---|---|---|---|---|
| victoria-metrics | 自身参数 | restart | restart | 进程重启后 GET /health 返回 OK（官方端点） | 0 | 参数类变更默认重启，不许假定热加载 |
| vmagent | 抓取配置 | pending_verify | restart（未回填前） | 待核实：以官方重载行为原文为准 | 0 | 抓取配置频繁变更，核实优先级最高；未核实前不许写「热重载」进验收 |
| snmp-exporter | snmp.yml | restart | restart | 进程起来 + 9116 /metrics 可读（TCP 双条件） | **1（定版）** | 生成与版本 diff 以 module 为粒度，下发与回滚以整文件为粒度（两处不许混） |
| vmalert | 告警规则 | signal | reload | 规则先校验（validate）通过、再发 SIGHUP 热重载；生效证据=校验通过 + SIGHUP 发出且进程存活 | **1（定版）** | 复审改判定版：validate → SIGHUP，不再 pending_verify 也不按重启；规则改动验证走 8.2 vmalert 变体 |
| alertmanager | 路由配置 | pending_verify | restart（未回填前） | 待核实：按重启处理至回填 | 0 | — |
| loki | 各自配置 | pending_verify | restart（未回填前） | 待核实 | 0 | optional；下发锁定 |
| grafana | provisioning/各配置 | pending_verify | restart（未回填前） | 待核实 | 0 | optional；下发锁定 |
| tempo（扩展条目） | 各自配置 | pending_verify | restart（未回填前） | 待核实（/ready 待核） | 0 | 平台不接入其数据、不开发消费面 |
| pyroscope（扩展条目） | 各自配置 | pending_verify | restart（未回填前） | 待核实（/status 待核） | 0 | 平台剖析为原生 pprof，与此组件无关 |

其余组件（telegraf/telegraf-gnmi/alloy/blackbox/ipmi/redfish/topology/syslog-ng/promtail）逐件核实后解锁，未核实一律 `pending_verify` + 按重启 + 下发锁定（矩阵条目随对应部署批次回填）。

## 7. 生效验证与下发护栏（设计落点摘要；权威口径 SPEC 8.2–8.4）

- **三步终判**（8.2，第三步是采集侧终判）：步一进程级（按生效矩阵生效成功）；步二抓取级（生效后第一个完整采集周期内 vmagent 对受影响目标 up=1、无新增错误）；步三数据级（第二个完整周期结束前 VM 查到新样本且样本数与期望对账，非预期突降 >30% 判败）。终判状态只能由平台侧写；观察窗按受影响设备自己的采集周期档计，超 2 个完整周期无新样本判败（180s 只作无周期信息兜底）。判败默认自动回滚一次，双败挂起叫人；多实例滚动验活（H3 过了才滚下一片）；灰度不许跳。
- **下发前校验链五项 P0**（8.3）：①语法与加载校验（目标机实际 exporter 版本试加载，只许解析校验、禁真抓取任何设备）；②module 引用闭合；③module 内容完整性（删 OID 必须显形为「将停止采集的 OID 清单+受影响设备数」）；④新增 OID 出处校验（未核 OID 默认拦死，一期不开「知情强制下发」活口）；⑤walk 范围护栏（大表黑名单直接拦截）。外加下发前抽验（每个 module×型号/固件组合至少 1 台、只 GET 改动 OID）。
- **三闸 + 闸四**：闸一校验针对当前 content_hash；闸二 expected_active_hash 乐观锁；闸三建单前探目标可达；闸四生成覆盖确认（新生成 draft 的 base 非现行 active 时逐项确认差异才许建单）。
- **高危四类门禁**（8.4）：凭据类（全量预验 + 强制灰度 + 掩码/独立权限/审计）；采样周期改动（开销账复核 + timeout/周期配比 + 联动重算新鲜度窗口）；大表开关（默认拒绝 + 低频上限 600s 量级 + 采集质量观察标记）；删 module/改 module 名/删 auth（影响面清单 + 二次确认 + 强制灰度）。
- 回执三级信号（landed / component_ack / verified）只作审计证据字段，不作状态名。

## 8. 配置直改与事实源（D2/9.3 定版）

- **平台为唯一事实源**：编辑对象永远是平台侧 `config_versions` 的 draft（origin=edited）；主机现存配置只读拉取、只作对账与收编素材，永不直接成为事实源。
- 生成与直改相撞处置：不锁定、不回写、不许任何一路无声覆盖——新生成只产新 draft，与现行人工版本的差异强制显形，下发前逐项人工确认（闸四）。直改留痕二选一：改动回写生成源，或文件显式标「手工维护」且生成入口告警；无标记并存判 P0。
- 编辑器一期封顶形态：CodeMirror 6 文本编辑 + 校验标红 + diff 双栏 + 版本列表；不做字段表单化。编辑页必显当前 active 版本号与 hash、编辑 base、漂移红条。
- 三闸后端硬拦（闸一 content_hash、闸二 expected_active_hash、闸三目标可达）；校验内容=回读解析+字段断言+SNMP 类五项校验与高危门禁。
- 生效验证走 8.2 三步终判；下发写文件三步：备份现文件（留最近 5 份）→ 写临时文件 → 原子 rename。
- 收编：SSH 拉全文建 origin=imported_from_host 的 draft，与 active 出 diff，人确认后 adopt 特例直置 active 并记审计（action=adopt）；仅 imported 来源可用。收编全链可后置，不挡编辑主链。
- 漂移对账：常态只比哈希、看差异才拉全文（算完即弃只留 diff 摘要），只标不自动覆盖；处置二选一（收编为平台 draft 经人确认生效，或一键按当前版本重下发收敛）。
- 表结构落点：§3.5 config_targets / config_versions / config_drift_checks。

## 9. 采集口径设计落点（SPEC 6.3/6.4 定版）

- **vmagent 无原生 SNMP 语义（裁决进 DESIGN）**：全平台合法数据路径只有两条——路径甲（pull）：采集器以 SNMP 采设备 → 暴露指标端点 → vmagent 以 HTTP scrape 抓取 → VM；路径乙（push）：采集器以 SNMP 采设备 → remote write 直推 VM（或经 vmagent 转发）。snmp_exporter 恒为 pull。**配置生成因此分两类，代码与数据模型上分开**：原生采集类（snmp.yml → snmp_exporter；采集配置 → Telegraf/Categraf）与抓取类（vmagent 只生成 scrape 配置，目标指向已选 exporter 实例、带 module/auth 参数，缺 exporter 实例时校验拦截，不许生成悬空配置）。谁生成第三条路径（vmagent scrape 配置里塞 SNMP 参数、或把 exporter 当 push 用）当场打回；任何文档/代码不许写「vmagent 采集 SNMP」。
- **Telegraf/Categraf 双模（裁决进 DESIGN）**：既可 push（remote write 直写 VM）也可 pull（自身指标端点被 vmagent 抓取；Telegraf 的 pull 输出端点为 outputs.prometheus_client 缺省 :9273——待核实、以部署模板定版为准，部署前按实际部署回填〔2026-10-31 副线A 补注，与 SPEC 6.3.1/10.1 注册表行、§16 待核实表及生成引擎注记同口径〕），部署二选一；平台为每个采集实例记 `data_mode`（component_instances.data_mode / devices.data_mode），模式变更走配置版本管理，禁运行时无痕切换。配置生成、边指标选取（A2/A3 分行）、健康判定全部以 data_mode 为准选口径。
- **标签契约（6.3.2，pull/push 分别定死无活口）**：pull 模式每设备一个抓取 target，`device_id`（=设备档案 ID）、`module`、采集实例标识三标签固定落位，up/scrape_* 以 device_id 映射回设备与设备边；push 模式采集器侧 tag/label 透传同名键。边表全部 MetricsQL 模板以此为前提，契约变更必须同步修订边表，不许写「以实际 relabel 为准」。push 模式来源标签未定型落库前，对应 remote write 边只许显未知。
- **采集归属与防双采**：一台设备只许归属一个采集实例（devices.host_id + collector_instance_id 唯一归属）；部署计划生成时按归属拦截重复采集；单 exporter 实例承载设备数一期上限 200 台（经验值待 MVP 后复核）。
- **轮询分档**（6.3.4 定版表；复审修订：采集周期不再由设备单一字段承载，下移到勾选集与模块层按四档落定——traffic 接口流量计数器 60/120/300s（核心/汇聚/接入）、status 接口状态 120/120/300s、health 设备健康 300s、neighbor 邻居表 600s 拓扑专项；`devices.collect_interval_sec` 仅作设备级默认值，勾选与模块生成以四档周期为准）：资产描述类不进轮询集；任何对象不许快于 60s。GETBULK max-repetitions 核心约 50/接入约 25（文档级默认值，实测修订留痕）；timeout 显著小于周期（scrape 耗时 >0.8×周期判黄）。
- **大表黑名单**：路由表、ARP 表、FDB 表（dot1dTpFdbTable/dot1qTpFdbTable）、整树 walk、DESCRIPTION 大文本轮询化，禁入默认集与常规轮询集；只许拓扑专项 600s 低频与按需诊断定点查。
- **错峰**：设备按哈希/分组在轮询周期内均匀错峰，偏移量进部署计划；新鲜度判定按各设备错峰后应到时间算。
- **默认集构成**：单设备默认集对象定义数上限 60；厂商私有指标每家首批 ≤15 且过基线登记；必采 OID 集 v1 共 41 个对象定义（A 系统 7 + B 接口 13 + C 健康/实体 9 + D 拓扑源表 6 + E UPS 条件 6，出处全部为标准 MIB/RFC，详见 SPEC 6.3.5，WP-03 实现时照录）。
- **计数器口径**：流量默认只用 64 位 ifHC*（32 位 ifInOctets 在 10G 满速约 3.4s 回绕，禁静默用 32 位冒充；降级三选一并标注）；rate 计算结合 sysUpTime 做重启判定与清零兜底，归平台侧负责；接口一律以 ifName 为关联键；索引拼接按 MIB INDEX 定义实现并为多段复合索引表留自检样例。

## 10. 部署引擎设计落点（SPEC 第十章定版摘要）

- **流程**：选组件（depends_on 自动补齐依赖，依赖缺失且拒绝连带勾选不许进下一步）→ 选版本（从平台版本库选定、锁 digest；digest_pending 版本正式部署必须拦截）→ 选主机（未纳管主机不许被部署计划引用；逐台部署预检）→ 生成计划订单（组件×版本×主机矩阵+步骤序列+配置包+计划哈希；幂等键=计划哈希）→ 执行回报（SSE 订阅进度；结果回写链路图，失败如实标失败态）→ 收尾对账（实际版本/文件哈希/探活 vs 计划，对不上进事件中心）。
- **部署预检**（一期必备）：主机可达与通道就绪；host key 指纹比对（不一致立即停、最高级告警、禁一键放行）；磁盘水位 <80% 告警线/90% 红线且预留 ≥ 计划估算；端口占用（已知冲突对：alloy OTLP 4317/4318 与 tempo 扩展条目同机互斥；alloy 与 syslog-ng 的 514 tcp+udp syslog 接收口同机互斥——复审新增对，预检必查）；时钟偏差 ≤5s 经验值（>60s 停该台）；容器运行时就绪。
- **订单—步骤两级状态机**：订单级以 deploy_orders 枚举为唯一权威（draft/queued/running/succeeded/partial_failed/failed/rolled_back + 任务级 cancelled）；步骤级 pending/running/succeeded/failed/skipped 带检查点。失败分类五类（环境预检失败/镜像获取失败/容器启动失败/健康检查失败/数据验证失败），每类有既定处置。**单台停、余机续、整单 partial_failed，不自动回滚已成功主机；失败台从检查点续装同一订单**。全新部署失败停+保留现场，不自动清文件。
- **并发与退避（数字写死）**：主机级并发初始 3/硬顶 5；SSH 连接池复用；步骤重试 5s→15s→45s 三档用尽判失败（不可重试失败不重试）；主机间启动梯度错峰。
- **升级与卸载**：升级灰度一台先行（观察 ≥2 个完整采集周期再推其余），失败回退=按旧版本整单回滚；卸载两档（保留数据/清数据二次确认），卸载后图节点移除、部署记录保留可查。
- **配置下发总则**：全部配置与组件部署共用同一通道（一期 SSH HostChannel），共用同一订单/状态机/回执体系，禁另开第二套；平台唯一事实源；版本单调递增 + content_hash + 全量版本历史。下发顺序：生成/编辑出 draft → 五项校验 → diff 预览（含删除显形列）→ 抽验 → 三闸（+闸四）建单 → 灰度先行 → 通道落地 → 三步终判 → active 推进。
- **HostChannel 抽象（10.4.1，接口定版）**：能力面至少包含连通性探测、文件投递（临时文件+原子改名语义）、命令执行（带超时与输出上限）、文件拉取（只读）、远端哈希计算；一期实现 SSH，阶段二增加 Agent 实现，两实现并存按主机与阶段选用，上层零改动；任何新通道必须全量实现能力面才许接入。凭据与连接纪律：专用部署账户 + sudo 命令级白名单（两通道共用同一份定义）；host key 指纹强制比对、禁「本次信任」；凭据引用注入不进包体明文；连接池复用；SSH 侧失败一律映射失败五分类回执。
- Agent 一期只监控上报、部署下发走 SSH（裁决）；Agent 轻量硬顶（§13.2）只进 DESIGN 约束，Agent 本体 WP-05 才开工。

## 11. 原生功能条目组（功能条目登记，均平台原生实现）

### 11.1 原生日志（L 位；WP-08 实现全链）

链路：设备 syslog → 监控主机 syslog-ng（接收+按模板落盘，模板并列输出未加工原始报文段与结构化字段、带接收时间）→ 平台摄入器（按 log_ingest_offsets 续读、写成功才推进偏移）→ SQLite 月分库/FTS5 → 原生检索页 + 取数口（§4.2 #11）。验收线四条：①保留 ≥90 天且在线可查；②原始报文全文落库、解析字段只作索引、解析失败整条入 unstructured 不丢；③双时间戳、以 ts_recv 排序检索与对齐一切外部时间线；④按设备/时间窗/关键字 AND/severity 可检索且「设备未转发进来」显形（空态四态）。P0 四条见 §3.7。规模基线：200 台 × 约 2000 条/天 ≈ 40 万条/天，90 天预留 20 GB（推导值，接真设备后复核）。明确不做：日志告警、聚合图/报表、LogQL 式自由查询、日志编辑删除。promtail 写入目标悬空（10.1.4）随本功能设计同批二选一关闭。

### 11.2 按需剖析（P 位；WP-11 实现）

只做按需剖析不做连续剖析：对象页点「抓取剖析」→ 建 tasks(kind=profile_capture) → 经回环/SSH 隧道拉目标 Go 进程 pprof（端点严禁暴露业务网）→ 产物落盘 speedscope 渲染，支持两次采样对比。前端只留标签位与渲染容器，渲染器用现成件。明确放弃：连续剖析、时序回溯、非 Go 进程、span 级关联——四项写入能力边界（§15）。对 SNMP 设备零用途，不进任何 SNMP 验收。

### 11.3 路径追踪（T 位功能层；WP-11 实现，与 tempo 组件无关）

基于拓扑的逐跳路径重建（禁 trace 字样）；分级与红线见 §5 与 SPEC 7.6；接口契约 §4.2 #12（WP-01 占位 501）。L2 MAC 追踪：FDB 永不进周期轮询集，唯一合规形态按需诊断逐台定点 GET；结论只能是「执行时刻现查的现行路径」。

## 12. 容量模型框架（仅框架 + 基线数；SPEC 1.6/10.8）

- **规模基线 v1（定版）**：监控主机 ≤5 台、被监控设备 ≤200 台、采样间隔三档 60/120/300s、指标保留期默认 90 天、日志保留 ≥90 天在线可查。一切容量估算以这组输入推导，基线变更时重算。
- **VictoriaMetrics 磁盘估算方法**：日增量 ≈ 活跃时间序列数 ×（86400 ÷ 采样间隔）× 每样本压缩字节数（压缩后经验区间，以靶机实测回填为准）；保留期总占用 = 日增量 × 90。估算表进部署预检输入。设计期参考假设（标注待复核）：网络设备约 500 条时间线/台、其他 SNMP 设备约 150 条/台（48 口算例见 SPEC 6.3.4）。
- **日志容量**：200 台 × 2000 条/天 ≈ 40 万条/天，90 天预留 20 GB（推导值待复核）。
- **数据盘红线（写死）**：80% 告警线（进站内事件+巡检报告）、90% 红线（停新部署与新下发）；日志类数据各自设上限，与指标保留分开计账。
- **平台侧观测历史保留**：健康观测、审计、下发与部署记录 ≥30 天在线可查；原生日志 ≥90 天。
- **平台存储到顶线**（SQLite→迁移立项触发线）：并发写持续排队 >200ms、平台库 >10GB、或出现跨机高可用需求——任一触发另行立项；此前不许提前引入外部数据库。日志库独立月分库不占主库配额。
- **单机承载上限**：越基线（设备 >500 或全量 60s 以下）必须先重评单机/集群形态再扩容。

## 13. 主机 Agent 设计落点（SPEC 第十一章全量；一期只监控，本体 WP-05 开工，今晚不写 Agent 代码）

### 13.1 分期与准入（PM 复核定版）

| 阶段 | Agent 职责 | 部署/下发执行通道 | 落点 |
|---|---|---|---|
| 阶段一（一期） | 只监控：本地三路探活（只报原始事实禁自合成健康结论）、心跳与状态上报、资源占用采集、受管配置文件哈希清单上报、版本漂移比对上报。不执行部署/下发/任何改变主机状态的指令 | SSH HostChannel；协议层预留执行能力位 | WP-05 |
| 阶段二（执行化） | 兼任执行：部署执行与配置落地切稳态主通道（五步本地事务 + 令牌仲裁），SSH 退为首装引导与兜底、永久保留；同一主机同一时刻单执行者 | Agent 主、SSH 兜底 | WP-10（过 11.2 准入四条才许开工） |

立论口径（写死，不许改）：Agent 的价值是**执行与状态的归属在主机本地**；**不许以「SSH 不可靠」为 Agent 立论**——SSH 在一期就是执行主通道、阶段二仍是永久兜底，是同级备选不是被淘汰者。健康口径衔接：Agent 本地探活是四源合成中「平台探活」源的本地观察点（双通道同源合成），不新增第五源；Agent 在图上只作主机容器状态徽标（在线/迟到/失联+最近心跳时刻），不作组件节点、不进着色、不画边。执行化四准入（监控线稳定 + 失联降级演练过堂；令牌仲裁与双通道对账定版过安全评审；靶机实测回填资源账与生效信号清单；失败注入演练过堂）。

### 13.2 轻量硬指标（PM 统一一口价，全文唯一权威表；**一期只进 DESIGN 约束**）

| 指标 | 目标值 | 硬顶（超即不合格） |
|---|---|---|
| 形态 | 单个 Go 二进制，CGO_ENABLED=0 静态编译，linux/amd64+arm64 双架构 | 零动态依赖；零重型依赖（禁消息队列客户端/独立 KV 锁服务/脚本解释器/常驻子进程） |
| 第三方依赖 | go.mod 依赖数 = 0（纯标准库，仅在册签名库例外须另立变更说明） | 0 |
| 二进制体积 | ≤12MB（-ldflags "-s -w" -trimpath） | 15MB |
| 常驻内存 RSS（空闲） | ≤30MB | 50MB |
| 常驻内存 RSS（执行峰值） | ≤80MB | 128MB（systemd MemoryMax 强制封顶） |
| CPU（空闲） | ≤0.1%（5 分钟均值） | 0.5% |
| CPU（稳态含检查轮） | ≤2% 单核均值 | 检查轮峰值 <5% 单核秒级回落（CPUQuota 限幅，检查轮错峰） |
| CPU（执行峰值） | ≤50% 单核（CPUQuota=50%），单次大动作 ≤60s，同时只许一个大动作 | 50% 单核 / 60s |
| 状态目录 | ≤50MB | 100MB |
| 工作目录总量 | ≤150MB | **200MB 总账**（子配额：journal ≤80MB 按日轮转留 14 天；待发事件缓冲 ≤40MB；受管文件备份最近 5 份 ≤30MB〔回滚槽永不动〕；暂存包 ≤30MB；快照/epoch 元数据 ≤20MB；到顶先丢最旧状态缓冲保事件，仍超顶停收新单并告警） |
| 文件句柄 | — | ≤1024（LimitNOFILE 软硬同值） |
| 进程形态 | 单进程单二进制；常驻线程数 ≤ 探活并发上限+2 | 不许拆多进程/多二进制分发 |
| 本地状态存储 | 只用文件：追加式 journal + 状态快照，原子改名落盘 | 不上任何嵌入式数据库；不嵌 SQLite |
| 网络 | 只出站 HTTPS 连平台一个目的地；单报载荷 ≤256KB | 对外零监听、零入站端口；本地检查并发同一时刻 ≤4 路 |
| IO/优先级 | nice 与 IO 优先级低于全部采集组件（ionice idle）；批量写合并 | — |

实测超硬顶即不合格，不许反过来调高指标迁就实现；设计值挂靶机实测回填（准入 3），回填后以实测值替换转定版。令牌仲裁最轻实现：令牌=平台库 exec_tokens 一行 + 单调纪元号，正确性靠「单一发放方+纪元围栏」，不设独立锁服务。

### 13.3 监控面协议（阶段一定版；WP-01 只登记契约，WP-05 实现）

端点前缀 `/api/agent/v1`，HTTPS 主动 POST 上报，平台零入站连接，不上 gRPC/长连接：

| 方法与路径 | 用途 | 频率 |
|---|---|---|
| `POST /api/agent/v1/register` | 一次性注册码换 agent_id+token，注册码即焚 | 首装一次 |
| `POST /api/agent/v1/heartbeat` | 心跳与自身状态（agent_version/uptime_sec/self_cpu_pct/self_mem_bytes/dropped_count/本地时钟偏差，偏差 >5s 经验值触发时钟告警） | 30s |
| `POST /api/agent/v1/reports` | 实例状态全量快照（每实例 instance_key/component_key/process_state/port_state/health_state/version_observed/pid/started_at/restart_count/cpu_pct/mem_bytes/config_files[{path,sha256}]） | 60s + 启动即报 |
| `POST /api/agent/v1/events` | 状态变化增量（合并 5s 窗；启停/漂移/执行结果） | 事件触发 |

上报纪律：通用头 agent_id/seq（全通道单调递增）/sent_at/boot_id；资源取不到填 NULL 禁 0；三路探活分开报原始事实，Agent 禁自合成健康结论；每报带 ts_agent（参考）与平台 ts_recv（权威）。**状态是快照语义**（只报最新，断连恢复先报全量收敛，历史状态点不补报——补旧点制造假绿）；**事件是审计语义**（环形缓冲，断连恢复按时序补报不许丢）。配置漂移哈希比对 300s 一轮；状态变化即时增量上报。平台侧：`(agent_id,seq)` 去重、响应回 acked_seq；响应体只许只读指令位 `{server_time, acked_seq, want_full_report}`，阶段一禁任何改变主机状态的指令；落库进 component_status_observations（source=agent_local）。失联判定：last_seen_at 超 3 个心跳周期（90s）置 offline，其观测按缺失处理——Agent 永不是任何状态的唯一来源。

协议版本兼容：传输协议 `/api/agent/v1`（主版本）+ 报文次版本 proto.minor + 订单结构 order_schema 三层分开；平台必须同时接受当前与前一次版本；未知字段一律忽略；未知枚举值不许猜（整单回执 rejected_proto）；主版本 N-1 兼容**降为预留**（一期无存量包袱，不许现在实现也不许默默删条款）。升级顺序铁律：先升平台再滚动升 Agent。

### 13.4 执行面协议与五步本地事务（阶段二，WP-10 启用；WP-01 只落契约）

- 订单不由平台「推」：Agent 在既有出站通道上主动拉取（`POST /api/agent/v1/orders/pull`，一次至多 1 单），回执批量上报（`POST /api/agent/v1/orders/receipts`），执行日志分片回传（`POST /api/agent/v1/orders/logs`，分片 ≤64KB、每单上限 5MB、超限尾部保留置 truncated）。heartbeat/reports 响应增补 `pending_orders` 与 `min_proto_required`。
- 订单包（平台 Ed25519 签名，Agent 验签不过整单拒绝）：order_schema / order_id / order_type（四值：deploy|config_update|agent_upgrade|probe_only）/ plan_hash / issued_at+expires_at（过期单以 server_time 锚点+本地单调时钟判，过期回执 expired_not_executed）/ execution_token{token_id, epoch} / manifest_version / steps[]（action 六值：write_file|service_action|run_validate|http_probe|sleep|capture_hash；参数只许结构化字段，禁自由 shell 文本）/ signature（覆盖除 signature 外全包 canonical JSON；载荷含 order_id‖host_id‖epoch‖目标版本‖内容哈希‖expires_at）。
- Agent 侧状态机：FETCHED→VERIFIED（验签/版本单调/令牌纪元/未过期/manifest 一致四验）→STAGED（五步事务）→LANDED→VERIFYING→DONE；分支 REJECTED / ROLLED_BACK / STUCK / VERIFY_FAILED。映射纪律：Agent 侧状态是订单执行细节，不许冒充平台版本状态（dispatched→verifying→active/verify_failed 一套）。
- 五步本地事务：①验包（任一不过零落盘 REJECTED）→②暂存校验（写临时文件+组件校验；失败删临时文件零改动）→③原子替换（备份留最近 5 份→rename）→④生效动作（按生效矩阵，取组件认账信号；失败自动恢复上一版→ROLLED_BACK 或 STUCK）→⑤落地自查（哈希对不上任何已知版本=重大漂移事件+恢复+执行面冻结）。幂等与断点续行以 journal 为准；一次订单只许自动回滚一次；rollback_failed 后停一切自动动作保留现场；回滚走同一套五步事务。
- 回执报文：{order_id, state, step_id, ts_agent, evidence{landed_hash, ack_signal, local_probe}, error_class（枚举与采集质量中心共用）, error_detail（截断 1024B）}；执行原文先做凭据模式擦除。**Agent 只许报 landed+component_ack 两级；平台侧 verified 由平台在 VM 数据面裁决，Agent 无权自签 verified。**
- 验活钩子 H1/H2/H3（生效后验活门、数据级终判门、滚动下一片门）嵌执行状态机，判据与超时归 8.2；超时口径按受影响设备采集周期数计，Agent 本地禁用固定秒数倒计时判败。
- 大动作错峰：同一主机同一时刻只许一个大动作（串行排队）；新装采集组件首启错开整点与周期对齐时刻（stagger 随机 0–30s）；试加载只许解析校验禁真抓取；重活避开采集整周期对齐点前后 5s。
- 断连语义（11.9）：断连不改变已接订单命运，只冻结新订单进入；执行中断连继续走完（平台只显「执行中、回执未达」，禁超时判死）；LANDED 后断连就地等判；断连 >30 分钟冻结新单+运维事件；恢复对账五步顺序不许换（全量快照→未决订单清单→逐单对账以 journal 为准→事件补报→全清才交付新单）；对账三情形+interrupted 裁决归人（probe_only 单核查）。
- 令牌仲裁（11.8）：同一主机同一时刻只许一个执行者；整机一枚令牌；租约与订单绑定发放、回执即续租；epoch 单调围栏防僵尸持有者；SSH 通道无旁路（执行前同查令牌行）；人工强制接管入口只在任务中心、必填原因、二次确认、旧令牌行不删、独立审计事件；未过期前另一通道只许只读核查。
- 安全规格（11.10）：Ed25519 平台签名；验签之外四验（版本单调/纪元围栏/未过期/内容哈希自洽）；防重放四件套；验签失败连续 ≥3 次自动冻结执行面；Agent 令牌 0600、双令牌轮换窗口 24h 设计值；业务凭据不经 Agent 留存；平台被攻破时的防线实话（Agent 不是保险丝；凭据类订单双人复核标记由第二把复核密钥签发）；速率与幅度熔断；双份留痕不可抹。
- 首装与自升级（11.12）：首装 SSH bootstrap（校验环境→传二进制 SHA-256 校验→落 systemd 单元带资源封顶→一次性注册码注册→首轮自检）；首装失败不阻塞该主机 SSH 部署（降级显式写进订单结果）。自升级双槽随 WP-10；阶段一 Agent 升级走平台 SSH 推送与普通组件同路。
- 红线清单（11.13，20 条，逐条进 DESIGN 与代码评审清单）：①不许改受管清单外任何文件；②不许自签 verified；③不许动设备侧任何东西；④不许持有超订单所需凭据、凭据禁落日志/回执/状态库；⑤不许无令动作；⑥不许超授权回滚、双败续试；⑦不许对悬空订单自行裁决；⑧不许试加载时真抓取；⑨不许双采与代采；⑩不许伪造删改回执与审计；⑪不许改自身约束；⑫不许屏蔽漂移；⑬不许跨主机横向动作；⑭不许验活观察窗内并发第二个变更；⑮不许降低校验强度赶进度；⑯不许动 VM 与历史数据；⑰不许监听业务入站端口、不许接受未签名内容为指令；⑱不许无限重试；⑲不许超资源硬顶硬撑；⑳不许贬损兜底通道。第 2、5、8、12 条须配负面测试用例。

## 14. 老平台功能对账清单（逐项保留对账，一项不许少）

对账基线出处：SPEC 2.1（A 组 = snmp-mib-ui 侧 12 项；C 组 = Monitoring-deployment 侧 7 项）与 2.2/2.3（功能补全 43 条 + 用户变更单）。保留方式口径：功能保留、实现重写——老代码只作参照与素材，不做搬运式迁移。本节逐项点名落点；「设计已备」指本 DESIGN 已落表结构/契约，「实现 WP」指归属工作包。

### 14.1 A 组（snmp-mib-ui 侧，12 项）

| # | 老平台功能 | 新平台落点 | 数据模型/契约落点 | 实现 WP |
|---|---|---|---|---|
| A1 | MIB 厂商包管理（上传/解析/入库/按厂商组织/启停） | MIB 包管理页（按厂商建包，IMPORTS 依赖链显形，编译校验三项全过才可用） | mib_packages 表（§3.3）；mib_firmware_baselines 草案 | WP-03 |
| A2 | OID 树浏览与勾选 | OID 树页（虚拟树+懒加载；表对象展示 INDEX 定义；标量实例 .0 恒在；勾选带开销预估） | oid_selections 表；出处三选一硬门槛（6.2.3） | WP-03 |
| A3 | 多引擎配置生成（snmp.yml/Telegraf/Categraf/vmagent） | 生成引擎四目标，语义分开：原生采集类 ×3 + 抓取类 ×1（vmagent 只产 scrape）；snmp.yml module 粒度版本、整文件下发 | config_versions 状态机；配置生成分两类口径（§9） | WP-03（生成）/WP-04（下发） |
| A4 | OID 智能推荐 | 按设备类型/厂商推荐常用 OID 集；厂商私有进推荐集门槛高一档（双型号/双固件核过） | oid_selections；推荐集宁缺毋滥口径（6.2.3） | WP-03 |
| A5 | OID 全局搜索 | 全局搜索一口（B14 产品化）：设备/OID/主机/组件四类分组返回 | 契约预留（§4.5） | 二期初段 |
| A6 | 预设数据（内置常用厂商/设备预设 MIB 与 OID 集） | 预置 MIB 包与默认集随平台版本管理；没核过的 OID 不进默认集 | mib_packages；默认采集集口径（6.3.4/6.3.5） | WP-03 |
| A7 | 使用向导 | 新用户上手引导内容与流程（空库首启向导 B18 承接首启部分） | 首启向导（WP-02）；引导内容随 UI | WP-02 起 |
| A8 | 实时 SNMP 测试 | 设备级 OID 实测（B13 产品化）：默认 GET 级、限并发、单设备超时、大表黑名单拦 walk、全程留痕进审计 | tasks(kind=snmp_test)；audit_log | WP-03 |
| A9 | SSH 远程开启设备 SNMP | SSH 开通模板库 + 开通后自动验收（B33 升级版）：模板按厂商入库、未验过不许标「可用」、开通后自动 GET 验收留底、安全基线五条 | 设备域；tasks | 一期后段（WP-03 尾） |
| A10 | 设备资产管理（档案/分组/凭据字段） | 设备管理页按新模型重写：档案字段一次落全（§3.3），凭据命名档案制 | devices/device_groups/credentials 表 | WP-03 |
| A11 | 设备批量导入导出（CSV） | 老资产随设备管理页重写：逐行校验、错误行单独出报告、导入一律进「纳管未完成」 | devices.onboarding_status；导入模板 | WP-03 |
| A12 | 配置模板素材 | 老平台配置模板内容作为新平台模板素材与口径参照（功能保留、实现重写） | 素材引用，不搬代码 | WP-03 |

### 14.2 C 组（Monitoring-deployment 侧，7 项）

| # | 老仓库资产 | 新平台落点 | 数据模型/契约落点 | 实现 WP |
|---|---|---|---|---|
| C1 | 组件库全集（17 件在册可部署可纳管，版本/端口/依赖/探活逐件登记） | 组件库页全量展示（含 optional/extension 标记与「平台功能不依赖此组件」注记）；注册表 17 条口径（15 目录实物 + VM 本体 + pyroscope 平台扩展；tempo 仅为设计注记条目不在 components 表、categraf 仅为配置生成目标不在注册表——2026-11-03 冻结，见 内部台账） | components/component_versions；components.yaml 种子（§17） | WP-01（在册）/WP-02（页面）/WP-04（部署） |
| C2 | 六套 compose 表达的成套部署组合 | 部署方案模板素材：组合与参数口径作素材，新平台以自有部署引擎与数据模型重写，不搬 compose 文件 | deploy_orders；deploy_plan_templates 草案（B23） | WP-04 |
| C3 | VictoriaMetrics 指标链（vmagent→VM→vmalert→Alertmanager） | 完整指标链路为 MVP 五件套核心；链路图边自动生成 | graph_edges（origin=config_ref/deploy）；A2/A4 边指标 | WP-04（部署）/WP-07（MVP 验收） |
| C4 | 日志链素材（syslog-ng/promtail/Loki 部署口径） | syslog-ng 为原生日志接入主通道在册；promtail 写入目标悬空风险登记（关闭前不许画成在用）；Loki optional 在册 | 组件注册表条目；log_* 表（原生日志链 §3.7） | WP-08（原生日志） |
| C5 | 拓扑发现（LLDP/NDP/LNP） | topology 组件独立采集、全量快照推平台导入 API 落库为唯一事实源；合并在平台侧 | topology_snapshots；graph_edges(origin=discovery) 四态 | WP-04 起（导入 API）；拓扑专项 |
| C6 | 专项采集器在册（blackbox/ipmi/redfish/telegraf-gnmi/alloy） | 全部在册可按需部署；gNMI 遥测、带外硬件、拨测各归其位 | components 表种子条目 | WP-02 起 |
| C7 | Grafana 在册（optional） | 可部署、锁版本、状态回写图；预置看板「仪表盘即代码」逐张验收；平台默认看图不依赖它 | components(optional=1)；provisioning 下发口径（10.1.2） | WP-02 起 |

### 14.3 功能补全清单 43 条落点（Must 13 / Should 21 / Could 7 / Won't 2；今晚只做设计层吸收）

**Must（13）**：B1 登录账号（users/sessions 表已备；WP-02）｜B2 角色权限（users.role 三级位、API 层 403；WP-02）｜B3 统一审计（audit_log 全字段已备，只增不改；WP-02 起随功能接入）｜B4 统一任务中心（tasks/task_events 已备；WP-04）｜B5 主机纳管（hosts 表已备；WP-02）｜B6 组件全生命周期（deploy_orders 状态机 upgrade/uninstall；WP-04）｜B7 告警通知通道（邮件+Webhook 封顶，平台自告警独立最小通道；WP-04）｜B8 平台备份恢复验证（platform_backups 表已备，三级分类+恢复五项核对；WP-07 前最小闭环）｜B9 纳管验收向导（devices.onboarding_status/missing_steps + 七步流水线；WP-03）｜B10 凭据档案与巡检（credentials 表 + 四类失败枚举共用；WP-03）｜B11 采集质量中心（静默清单/突变检测/sysUpTime 回退，消费四源合成不另起判定；WP-04）｜B12 端口级视图（device_ports 表，真实时间换算；WP-03）｜B13 设备级 OID 实测（护栏五条；WP-03）。

**Should（21）**：B14 全局搜索（契约预留；二期初段）｜B15 全局设置页（配置项清单入设计；二期）｜B16 平台自检页（执行器心跳表先行；MVP 前最小版）｜B17 站内事件中心（事件表；WP-04）｜B18 首启向导（两步强制；WP-02）｜B19 计划任务管理（全部定时行为登记一张表；一期最小版列表+启停）｜B20 数据导出报表（审计导出随 B3 MVP 前先行；其余二期）｜B21 期望—实际对账（deploy_orders.reconciliation + drift_status 已备；二期初段）｜B22 定时巡检报告（巡检项清单先行；二期）｜B23 部署方案模板版本化（deploy_plan_templates 草案；二期）｜B24 离线交付工具链（只做设计；二期）｜B25 凭据生命周期（credentials.valid_until/status/revoked_at 已备；MVP 前基础版）｜B26 设备配置备份主链（devices.config_backup_ref；WP-09，恢复下发 B43 禁做）｜B27 网段自动发现（候选池留痕；二期）｜B28 可达性矩阵（探针结果表预留采集主机维度；二期）｜B29 硬件部件视图（ENTITY-MIB；二期）｜B30 固件升级采集复核（存在性抽查口径 7.7；二期初段）｜B31 错峰与负载视图（错峰口径 MVP 前入部署计划生成规则）｜B32 SNMP 安全基线巡检（只读分析备份文本；二期）｜B33 SSH 开通模板库（A9 升级版；一期后段）｜B34 维护窗口（devices.maintenance_* 字段已备；最小联动一期后段）。

**Could（7）**：B35 API 令牌与 OpenAPI（二期）｜B36 标签体系与保存视图（二期）｜B37 示例数据集载入/清除（二期；**WP-01 的演示数据种子是打标的链路图验证数据，不属于本条的「示例数据集功能」**）｜B38 变更窗口与部署静默（二期）｜B39 高可用多站点（站点字段已留；二期）｜B40 残留清理与退场（二期）｜B41 跨主机迁移（实例与主机引用关系不焊死的前提已写入设计；二期）。

**Won't（2）**：B42 Trap 事件中心（一期不进判定链/不上图/不呈现事件标记；设备档案已留 trap_target/trap_enabled 留口字段，设计中写明二期口径与三条铁律）｜B43 设备配置恢复下发（一期出现实现即越界打回）。

**用户变更单新增（去重单列）**：D1 设备批量动作（护栏五条；WP-03，锁死在 B13 之后）｜D2 配置直改（§8 全链；WP-06）｜D3 配置备份两层（=B8+B26，出处索引）｜D4 主机 Agent（=§13；WP-05/10）｜D5 生效验证统一口径（=8.2 三步终判；§7）｜D6 健康合成与 Agent 关系（=7.1/7.2；§5）。

## 15. 能力边界声明（8 条原文落字，SPEC 13.5，写入产品口径不许吹）

1. 流量的实际转发路径不可得（SNMP 域无转发面数据），平台只能给拓扑连通路径。
2. 历史路径回放不可得（无历史拓扑快照回放口径之外的数据）。
3. 请求级/秒级 trace 语义不可得；应用 span 不保留（见 SPEC 1.4）。
4. 跨未纳管透传设备的连续路径不可得，路径到未纳管处如实断开。
5. 火焰图剖析对 SNMP 设备零用途（无数据源），只服务平台与主机应用进程。
6. 指标存储与 Mimir 有两项不兼容：规则引擎（ruler）无对应物（由 vmalert 承担）、多租户模型不同，不许按 Mimir 的预期套用；且查询语义有真差异，从别处搬来的查询与阈值必须在 VM 上逐条复验。
7. 设备业务面损坏但管理面正常时，SNMP 无证据——根因定位只能输出「超出 SNMP 证据范围」。
8. 光功率（DOM）劣化在一期未点亮的厂商上不可判，不许拿错包曲线反推光功率结论。

## 16. 待定项与待核实项汇总

**待定项（按「待定（默认值 X）」格式，默认值不许写成已定事实）**：

| 项 | 状态 | 默认值 | 关闭时点 |
|---|---|---|---|
| 主密钥托管方式 | **待定（默认值：主密钥单独导出为密钥文件、与备份分开保管）** | 另一选项为用户口令派生（口令丢失则凭据密文全废，不推荐） | 平台备份恢复演练（WP-07 先行段）开始前必须关闭 |
| MVP 验收靶机 | **待定（默认值：先用一台普通 Ubuntu 主机兼任，含 net-snmp 靶机用途）** | 用户若给出独立靶机则切换并留痕 | WP-07 |

**待核实项（未核实不写死进判定链与验收条件；执行者禁自行猜测补齐）**：

| 类 | 项 | 保守口径 |
|---|---|---|
| 探活端点 | snmp-exporter /-healthy、vmalert /-healthy 及规则状态面接口、alloy /-/ready、blackbox /-/healthy、promtail /ready、tempo /ready、pyroscope /status | 未对齐官方文档原文前按 TCP 端口 + /metrics 可读双条件或 process 探活 |
| 端口 | vmalert 8880 状态面、telegraf 9273、alloy 12345、ipmi 9290、redfish 9610、promtail 9080、tempo/pyroscope 各端口 | 以部署模板定版为准，登记时标待核实 |
| 指标名 | A1-2/A1-4（exporter 自暴露）、A4-2/3（VM 查询类）、A4-4/5/6（vmalert 自暴露）、A3-4（发送端失败计数） | 基准版本 /metrics 原文对齐冻结前禁入判定链，只许 aux 展示（edge_metric_bindings.verified=0） |
| 生效方式 | vmagent 抓取配置重载、alertmanager 路由、loki/grafana/tempo/pyroscope | pending_verify、按重启处理、下发锁定（§6 矩阵）；vmalert 规则重载已复审定版（validate → SIGHUP），移出本表 |
| 容量数字 | VM 每样本压缩字节数、日志量推导、Agent 资源账 | 推导值/设计值标注，靶机实测回填后转定版 |
| 经验值 | 单 exporter 承载 200 台、max-repetitions 50/25、时钟偏差 5s、Agent 心跳 30s/失联 90s | 标注经验值/设计值，复核后留痕更新 |

**WP-02 T9 回填指引（2026-10-29 追加；只登记指引，不改上表任何判定口径）**：可选组件 grafana/loki（在册 optional）与扩展条目 tempo/pyroscope 的字段级定版底稿落 `docs/deploy-templates-optional.md`（每字段出处三选一：compose 实物/官方文档/待核实）。其中 tempo 3200、pyroscope 4040 已取得官方文档出处，但在部署实测（基线版本 /metrics 原文对齐）通过前不进入判定链（本表总则不变）；回填动作随 WP-04 部署模板定版执行（实测留痕→注册表回填→本表对应行收敛），口径细节见该文件「回填指引」节。

## 17. 种子与对账（components.yaml 口径）

- 生成器：`backend/cmd/seedgen` 扫描 `/root/zcode-run/src/Monitoring-deployment/config/`（15 实物目录）与 8 个 compose 文件交叉取证，产出 `backend/seed/components.yaml`；**组件清单来自目录扫描（SPEC 3.4 禁手敲清单），元数据按 SPEC 10.1 定版口径逐件登记**。
- 对账口径：`scanned_config_dirs=15 = registered_from_config_dirs=15`（全数入册一件不少）；`seed_components_total=17`（15 目录实物 + VictoriaMetrics 本体经 compose 在册 + pyroscope 平台扩展完整注册条目 origin=platform_extension；2026-11-03 冻结口径，见 内部台账）；2026-11-18 扩容后 `seed_components_total=25`（新增 vminsert/vmselect/vmstorage/vmauth 与 victoria-logs/vmbackup/vmrestore/vmctl 共八件平台扩展完整注册条目，见本节首段附注）；grafana/loki `optional=true`；tempo 只在 `design_extension_entries`（登记于本文件 §2/§3.4，无 components 行）；categraf 只在 `config_generation_targets` 单列（SPEC 10.1.3，无组件记录）。清单无任何「排除」表述。
- 版本口径：源 compose 镜像 tag 全为浮动 latest → 全部 16 件 `digest_pending=true`、`versions=[]`（浮动 tag 不入版本库，禁写 latest）；正式部署前必须补锁 digest 并拦截 digest_pending。（上句为种子初版时点口径；version-locks.yaml 台账后续锁定 15 条，2026-11-03 冷启动实测：锁定件 digest_pending=0 且默认版各恰 1，redfish-exporter/topology 空集如实有登记。）
- 加载链：`internal/seed` 读 components.yaml → components 表（幂等，含 seed_meta 校验和；启动时校验 schema 版本与种子版本，不一致拒绝启动）。
- 与注册表逐项对账：17 条注册行（16 条实物条目与 SPEC 10.1 一一对应 + pyroscope 平台扩展完整注册条目）的 key/name/origin/tier/optional/category/effect_mode 逐条在案，扫描实物证据（config 文件清单、compose 主/伴生服务、端口、依赖）随 scan_evidence JSON 入库可查。
- **data_dirs 回填台账（复审新增：components.data_dirs 结构化字段的 16 件逐件回填；证据=源仓库 compose 卷挂载交叉取证；owner UID:GID 因 compose 全部无 user: 指令证据，一律 pending 待真机部署口径回填；init_action 有数据卷证据者为 create，无证据 pending）**：

| 组件 | data_dirs（compose 证据） | owner | init_action |
|---|---|---|---|
| victoria-metrics | /storage（vmdata 卷 + --storageDataPath=/storage） | pending | create |
| vmagent | /vmagentdata（vmagentdata 卷，remote write 缓冲存储） | pending | create |
| vmalert | pending（compose 仅规则文件挂载，无数据卷） | pending | pending |
| alertmanager | /alertmanager（alertmanager-data 卷） | pending | create |
| grafana | /var/lib/grafana（grafana-data 卷；dashboards 子路径为只读素材挂载，非数据目录） | pending | create |
| loki | /loki（lokidata 卷） | pending | create |
| syslog-ng | pending（compose 仅配置挂载；原生日志链落盘目录随 WP-08 部署口径回填） | pending | pending |
| promtail | pending（compose 仅配置与只读日志挂载；positions 目录无证据） | pending | pending |
| snmp-exporter | pending（无状态，compose 无数据卷） | pending | pending |
| blackbox-exporter | pending（无状态） | pending | pending |
| ipmi-exporter | pending | pending | pending |
| redfish-exporter | pending | pending | pending |
| telegraf | pending（/data/topology 为只读挂载，非数据目录） | pending | pending |
| telegraf-gnmi | pending | pending | pending |
| topology | /data/topology（可写 bind 挂载，topology.json 快照输出） | pending | create |
| alloy | pending（compose 仅配置只读挂载） | pending | pending |

---

## 014 automation trio reimplementation supplement（变更 014 设计补遗）

> 性质与范围（2026-10-29 追加）：本节为变更 014 的设计补遗，按指令以**末尾追加**方式落盘——既有 §1–§17（含目录）一字不改，冲突时以既有定版为准；SPEC.md 与 backend/frontend 不在本次变更内。主题：按「功能保留、实现重写」总纲（§1.3 同款口径）吸收 Semaphore 式部署控制台 / Nornir 式设备配置自动化 / NetBox 式单一资产台账三件套的**作业方式**——只参照三者公开形态，不引入其代码、运行时或任何新依赖；不新增引擎、不另立第二套账。

### 014.0 三件套落点对照（先立全局，细则见各小节）

| 三件套 | 吸收方式 | 数据模型落点 | 归属 |
|---|---|---|---|
| Semaphore 式部署控制台 | 既有部署引擎（§10）的操作面组合：作业模板+变量集+定时触发，禁第二执行器 | deploy_plan_templates 族扩展（禁新表族）+ template_variables + B19 计划任务表到点生成订单 | 设计本轮定版；实现随消费工作包（部署向导页 WP-02 到计划生成、执行面 WP-04，SPEC §12 范围不变） |
| Nornir 式设备配置自动化 | 备份/版本/diff 仍归变更 002；模板引擎 WP-03 设计预留；生成+推送主体登记二期 | template_variables + device_config_templates + device_config_versions | WP-03 设计预留（禁提前实现）；生成+推送登记二期 WP-11 |
| NetBox 式单一资产台账 | 卫星五表挂既有主档（hosts/devices/device_ports），禁第二资产账 | ip_addresses + racks + 014.1/014.2 共用两表 + 既有三表补列 + graph_edges 枚举扩值 | 0003 迁移落库（014.4）；消费面随对应包 |

### 014.1 Semaphore 式部署控制台（既有部署引擎的操作面，不新增引擎）

- **定位**：控制台=部署引擎之上的操作面组合，不是第二套执行器。执行、订单、状态机、幂等、SSE 进度全部沿用 §10 与 §3.4 既有定版；控制台只提供作业模板、变量集、定时触发三个组合位。
- **作业模板（禁新表族）**：在既有模板模型 `deploy_plan_templates`（§3.9 草案，B23 部署方案模板版本化）一族上扩展，禁另立 job_templates 新表族。扩展字段口径：`plan_skeleton`（组件×版本×目标选择器的计划骨架 JSON，生成订单时展开为 targets/steps 矩阵）、`step_manifest`（步骤编排——只许部署引擎既有步骤原语的结构化字段，与 Agent 订单 action 六值同纪律（§13.4），禁自由 shell 文本）；版本字段先行（B23 既有口径）。该表落库仍按 §3.9 草案纪律（启用时以编号迁移另加），不并入 0003 五表清单。控制台页面的实现归属随其消费工作包（组件库部署向导页 WP-02 只到计划生成、执行面 WP-04，SPEC §12 范围不变）。
- **变量集（凭据只按引用，参与计划哈希）**：变量集=挂到作业模板的一组 template_variables 行（scope=target、ref_kind=job_template；global 级变量同表）。计划生成时按 014.2 合并规则解析，**解析结果（含凭据引用 ID、不含凭据值本体）序列化进计划原文并参与 plan_hash**——变量集内容一变即计划一变、幂等键随之变，同计划重复提交仍只认同一订单（§3.4 deploy_orders.plan_hash 既有纪律）；凭据值本体永不入计划原文、哈希原文、订单与日志（§10.4.2 同款）。
- **定时触发（只经既有计划任务表，检查零豁免）**：定时触发一律经既有计划任务登记表（B19 定版口径：「全部定时行为登记一张表」；一期最小版列表+启停）登记，到点动作只有一件——生成部署订单（计划哈希幂等天然防重复触发）；该表 DDL 随 B19 实现包落定，本补遗只定两条约束：①禁为本功能另设调度器/调度表/cron 内嵌代码；②定时生成的订单与人工下单**同链过全部检查**（部署预检、五项 P0 校验、三闸+闸四、高危四类门禁、8.2 三步终判），**不设任何豁免位**，「定时单免检」属禁写项。到点未能生成订单（前置不满足/计划哈希冲突）必须显形进任务中心，禁静默跳过。
- **禁任意脚本执行（封顶红线）**：控制台不提供任意脚本/自由 shell 作业类型；作业能力=模板+变量+既有原语的组合表达。组合表达不了的需求如实声明做不到（§15 能力边界同款纪律），禁以「临时脚本」口子破封顶。

### 014.2 Nornir 式设备配置自动化（备份/版本/diff 仍归变更 002；引擎设计预留；生成+推送登记二期 WP-11）

- **口径切分（先钉边界）**：设备配置的**备份、版本留存、diff 全链口径不变**，仍归变更 002（B8 平台备份 + B26 设备配置备份主链 / §10.7：devices.config_backup_ref 留底引用链、双份对账、完整性校验、去噪 diff、漂移事件；B43 恢复下发一期禁做，定性不变）。本补遗不建第二备份账、不改 §10.7 一字。
- **模板引擎（WP-03 设计预留，本条即预留定版；一期禁实现渲染代码）**：
  - 引擎=**Go text/template + 白名单 FuncMap**（纯标准库，零新依赖，禁引入 Ansible/Nornir/NetBox 本体或其运行时）。FuncMap 函数登记制：只许纯函数（字符串/数值/默认值类），禁 IO、禁 exec、禁网络访问、禁类型逃逸；函数清单随登记评审扩充，禁匿名注册。
  - **四级变量作用域**：global（平台全局）/ group（device_groups）/ host 或 device（单主机或单设备，两值同层）/ target（单次渲染目标=片段×设备或作业模板）。解析优先级 target > host/device > group > global，同键就近覆盖；变量账落 template_variables 一张表（014.3），禁另立变量表。
  - **凭据按引用、通道层回填**：模板正文与变量只持 credentials.id 引用，真实值仅在下发通道层注入（§10.4.2「凭据引用注入不进包体明文」同款），禁入模板正文、渲染产物、订单、任务、日志与审计明文；设备通道凭据 kind=device_config_ssh（§3.2 credentials.kind 既有枚举，已预留）。
- **生成+推送主体登记二期 WP-11**（SPEC §12 WP-11 立项清单口径：只登记不排细则）：片段渲染管线、设备侧推送通道、推送后验收（对齐 A9「开通后自动验收」口径）整链随 WP-11 立项定版；一期只落表结构（0003）与模板资产登记（CRUD），禁提前实现渲染/推送代码。推送预登记两条硬约束：推送必须任务化+走检查链（无豁免）+全程审计。登记载体=本补遗与 PROGRESS.md；SPEC §12 WP-11 清单按追加纪律本轮不改，下一轮 SPEC 修订并入。
- **片段级封顶（只许五类，禁整配置）**：模板 kind 枚举封顶五类——SNMP 开通（snmp_enable）、Trap 目标（trap_target）、syslog（syslog）、NTP（ntp）、管理面网段（mgmt_network）；禁整配置生成/替换/回灌（B43 定性不变），超封顶诉求一律打回。五类备注：snmp_enable=A9/B33 SSH 开通模板库落本表统一管理（禁另立模板账），其实现时点仍按 §14.1 对账清单口径（一期后段），本条引擎纪律对其同样适用；trap_target=只涉设备侧 trap_target 字段的生成口径，Trap 事件中心一期不做、不进判定链（§14.3 B42 Won't 不变）；syslog=对应 devices.syslog_transport/syslog_configured 的设备侧落地口径，日志功能本体在 §11.1/WP-08，互不替代；mgmt_network=与 ip_addresses 及 device_ports.mgmt_only（014.3）联动。**厂商组合按登记**：型号×固件×模板组合逐条登记（实测证据列，v3_verifications 同款纪律）后才可渲染该组合，未登记组合渲染即拦截。

### 014.3 NetBox 式单一资产台账（五张新表 + 既有三表补列；禁第二资产账）

- **定位**：平台库即唯一资产台账（单一事实源红线，§8 同源纪律）。NetBox 式三面（IPAM/机架/连接期望账）以**卫星表**补齐，全部引用挂回既有 hosts/devices/device_ports/device_groups/credentials；**禁第二套资产主数据**——禁新设备主表、禁 site/tenant/role 主数据表（site 仍用 B39 文本字段口径；标签体系 B36 二期再议）。
- DDL（=0003 迁移内容定版，落库纪律见 014.4）：

```sql
-- ===== 变更 014：NetBox 式单一资产台账五表 + 既有三表补列（0003 迁移内容定版；纪律同 §3.0，不回改 0001/0002）=====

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
```

- **单账纪律三条**：
  1. **IP 一本账**：ip_addresses 为全平台唯一 IP 登记正册。hosts.mgmt_ip / devices.mgmt_ip / devices.business_ip 仍为采集与档案口径的权威字段（§3.2/§3.3 不变），但其值须在 ip_addresses 有对应登记行（assigned_kind/assigned_id + is_primary 对应）；一致性由纳管与巡检对账链路核对、差异显形，禁两账各自维护。B27 网段自动发现（二期）候选池禁直写正册，人工确认后入账。
  2. **连接期望账与事实账分权**：人工登记的期望连接复用 graph_edges（origin 枚举扩值 `manual`、relation 枚举扩值 `connected`——TEXT 值层面扩展，无 DDL 变更，internal/model 集中登记；端口↔端口用 device_port 节点、设备↔设备用 device 节点，均既有 graph_nodes kind，不扩节点枚举）。origin=manual 边是**期望台账（expected ledger）**：discovery 边（lldp/ndp/lnp）仍是唯一事实源，manual 边**永不覆盖、禁改写、禁合并进 discovery 边集**；两者只作「期望 vs 实测」对账呈现，不一致进对账差异清单显形，禁双向自动改写。manual 边不参与拓扑四态衰减（§5）、断链判定与图着色——任何判定链与既有三视图（§4.1）禁读 manual 边；其 last_seen/expires 恒空（无衰减喂入）。
  3. **台账面只在资产域**：机架/IP/连接卫星表禁反向长成第二设备主档——设备身份、采集归属、凭据、档案字段仍只在 devices/hosts（§3.2/§3.3）；卫星表只持引用，禁复制主档字段。
- **写类操作纪律**：本节五表与作业模板/变量/定时触发的全部写操作进 audit_log（B3）；audit_log.target_type 扩值登记（model 层集中定义）：`job_template|variable_set|rack|ip_address|device_config_template|device_config_version`。未随消费包点亮的 API 一律 501+占位登记（§4.5 机制，禁空壳返成功）。

### 014.4 迁移 0003（变更 014 新表/补列的落库登记）

- 编号 `0003_change014_inventory.sql`（命名沿 0002 先例），内容=014.3 五张新表 + 既有表补列（hosts.rack_id/rack_unit、devices.rack_id/rack_unit、device_ports.mgmt_only）；origin=manual / relation=connected 为 TEXT 值层面扩展，无 DDL 变更。
- 纪律（§3.0 逐条适用）：编号递增、只进不改；已执行迁移（0001/0002）禁回头编辑；schema_migrations 记账；启动校验 schema 版本，不符拒绝启动。
- 落库时点：随首个消费工作包开工前执行（0002 先例同口径），落库后在 PROGRESS.md 登记实测结果。**本轮按变更指令只定设计、不落 backend/（本轮禁改），0003 文件未创建——此为如实状态，非遗漏。**
- 表计数连带注记：本补遗新增 5 张业务表，全平台业务表计数 41（§3.9）→ **46**；§3.9 既有小节按追加纪律不回改，以本注记为准（差异登记 PROGRESS.md）。

## 18. WP-03 配置生成接缝注记（追加式，2026-10-29；既有 §1–§17 与 014 补遗零改动）

> 本节为 内部台账 定版点 7（「引用记法是与 WP-04 的接缝契约，落 DESIGN 注记」）与 0006 迁移差异上报的落点，
> 按追加式纪律落盘（WP-02 T9 先例：既有判定口径零改动，git diff 仅追加行）；冲突时以既有定版为准，待对齐项以本节注记为 interim 口径。

### 18.1 生成产物凭据引用记法（定版点 7，与 WP-04 的接缝契约）

- 平台侧 `config_versions.content` **一律不含凭据明文**（SPEC 13.2），凭据以引用记法 `cred://<credentials_id>[#<keyslot>]` 出现：
  - v2c：`community: cred://<id>`（credentials.secret_enc = AES-GCM(community 串)）；
  - v3：`password: cred://<id>#auth`、`priv_password: cred://<id>#priv`（secret_enc = AES-GCM(JSON{"auth","priv"})；
    credentials.v3_auth_passphrase_ref / v3_priv_passphrase_ref 列只记槽位键位 `secret_enc#auth|priv`，禁存明文）。
- 真实值注入时机＝**WP-04 下发通道层落盘前**（内存回填，禁入任何日志/审计/导出）；平台库、界面、导出、本文档只见引用记法。
- auth 段存在的产物，其 `config_versions.validation_result.artifact.credential_bearing=true` → 监控主机落盘权限一律 **0600**
  （WP-03 交付口径与标记，落盘实现归 WP-04；selfcheck 物化文件已按 0600 实测，见 docs/CONFIGGEN-TESTBED.md）。

### 18.2 config_targets 载体形态差异上报（0006_wp03_configgen_target.sql，待 PM/DESIGN 对齐）

- 差异：§3.5 config_targets 以 component_instances.id 为唯一载体（instance_id NOT NULL），而变更 014 定版 categraf
  「只生成、本体不在组件注册表」（components.yaml config_generation_targets）→ categraf 生成产物无合法 instance 可挂。
- interim 口径（0006 迁移，schema 事实源）：carrier 两值——`component_instance`（既有形态）|
  `external_generation_target`（生成专用载体，instance_id 必空，file_path 为唯一目标口径，如 conf/input.snmp/snmp.toml）。
  config_versions 状态机不受影响；WP-04 下发链按 carrier 分派。
- 对齐动作：待 PM 裁决后修订 §3.5 DDL 注记或回改 0006；在裁决前以本节为 interim 事实源（PROGRESS.md T2 同步登记）。

### 18.3 导出器记法映射（v0.31.0 实测核对，T14 结构校验留证）

- 平台字典 type（6.2.5 四值）→ snmp_exporter v0.31.0 metric type：counter/gauge 直映；**enum → EnumAsStateSet**
  （状态带语义；导出器无 enum 类型——collector switch 源码核对）。
- 协议记法：平台 SHA-256→SHA256、SHA-224→SHA224（等去连字符）、AES-128→AES、AES-192→AES192、AES-256→AES256
  （Blumenthal 扩展；AES192C/AES256C=Reeder——实测可用变体记 v3_verifications.tested_params）。
- lookups 用导出器最终格式（labels=源索引标签列表 / labelname=结果标签 / oid / OctetString 关联键标 type: DisplayString）；
  source_indexes/lookup 为 generator 输入语法，直接写 snmp.yml 会被静默丢弃（T14 实测发现即修）。

### 18.4 R1 修复注记：标量 GET 段实例后缀（WP-04 批次二，2026-10-29；追加式）

- **缺陷（WP-04 T7 上报，v0.31.0 源码实证）**：生成 snmp.yml 标量段 `get:` 曾按对象 OID 原文逐字写出
  （如 `1.3.6.1.2.1.1.3`），而 snmp_exporter v0.31.0 按 get 段 OID **原文逐字 GET**（collector.go:149
  `snmp.Get(getOids)` 无实例后缀拼补）→ 对象级 GET 返回 noSuchInstance，`snmp_scrape_pdus_returned{module="system_poll"}`
  为 0（if_mib walk 段不受影响）。原 ScalarDef 注记「实例后缀由导出器/实测层补」的假设作废。
- **修复**：生成层发射 get 段时补实例后缀 `.0`（`scalarInstanceOID`：已带 `.0` 不重复补）；**只动标量 GET 段**，
  walk/metrics 段与 artifact 元数据（module hash、diff 对账键、get_oids 均按对象 OID）不动。mibsem ScalarDef
  实例化规则注记同步更正（对象实例 = 对象 OID + ".0"，由生成层补齐）。
- **复验（T14 链，backend/cmd/wp04r1verify 执行器）**：修复后生成版本（config_versions id=3，hash fea2205d9ad23106…，
  载体=snmp-exporter 实例 7）→ cred:// 通道层解析器回填（DecryptWithAudit 审计）→ 0600 物化 → v0.31.0 源码构建产物
  （go1.26.0/linux-amd64）试加载 → 真实抓取 127.0.0.1 snmpd：**system_poll pdus=1（修复前 0，sysUpTime 真值在）、
  if_mib pdus=108 / 17 样本行（仍正常）**。金样（testdata/golden）随修复回写：diff 评审仅 get 段 7 行补 `.0`，其余逐字节不变。

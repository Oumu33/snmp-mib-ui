-- 0020_agent_orders.sql —— WP-10 缺口清单 A-1 点亮第一段：执行面订单三端点的数据层（原 evn 分支编号 0017，2026-11-21 三分支合并时与 main 的 0017_platform_events 撞号，顺号为 0020）
-- （pull 拉单 / receipts 回执落库与订单状态投影 / logs 日志分片接收；SPEC 11.7、DESIGN §13.4）。
-- 结构演进循 §3.0 迁移纪律：不回改 0001（exec_tokens DDL 预留位原样保留、零改动），以编号迁移补齐。
-- 边界登记：本迁移只落 A-1 端点必需的三表；ledger 对账（A-5）、令牌吊销/仲裁完备面（A-4 残余）、
-- 响应体扩展位（A-2）不在本迁移内，缺口账面不变。

-- ===== 执行面订单队列（平台签发的自包含工单；Agent 经 orders/pull 主动拉取，一次至多 1 单）=====
-- 与 WP-04 deploy_orders（SSH 通道订单/状态机，已验收产出）分表共存：
--   deploy_orders   = WP-04 下发/部署链自有账（本线零触碰）；
--   agent_orders    = WP-10 Agent 执行面订单账（本线新增；后续批次做 deploy_orders→agent_orders 桥接）。
CREATE TABLE IF NOT EXISTS agent_orders (
  id INTEGER PRIMARY KEY,
  order_uid TEXT NOT NULL UNIQUE,            -- 对 Agent 的订单号（ao-<id>；SPEC 11.7 order_id，string）
  host_id INTEGER NOT NULL REFERENCES hosts(id),
  agent_id INTEGER,                          -- 交付对象（pull 时刻回填；发单时可为空）
  order_type TEXT NOT NULL,                  -- 四值定版：deploy|config_update|agent_upgrade|probe_only（SPEC 11.7）
  order_schema INTEGER NOT NULL DEFAULT 1,   -- 订单结构版本（与协议版本独立，SPEC 11.6/11.7）
  plan_hash TEXT NOT NULL,                   -- 平台计划哈希（同 order 同 plan_hash 重复 pull 返回同包）
  manifest_version INTEGER NOT NULL DEFAULT 0,
  target_version TEXT NOT NULL DEFAULT '',   -- 目标版本（签名载荷字段；probe_only 为空串）
  content_hash TEXT NOT NULL DEFAULT '',     -- 内容哈希（签名载荷字段；probe_only 为空串）
  steps JSON NOT NULL,                       -- 步骤序列（action 六值；参数只许结构化字段，禁自由 shell 文本）
  signature TEXT NOT NULL,                   -- Ed25519 签名（覆盖除 signature 外全包 canonical JSON）
  issued_at INTEGER NOT NULL,                -- 平台签发时刻（unix ms；包内 RFC3339 由封包层换算）
  expires_at INTEGER NOT NULL,               -- 过期时刻：过期单不交付（作废 sweep 归 A-5 对账线）
  status TEXT NOT NULL DEFAULT 'pending',    -- 平台侧投影状态（词表见 model/agent_orders.go；Agent 侧执行
                                             -- 状态只存于回执行，不回写本列——映射纪律：Agent 状态不许冒充平台状态）
  pulled_at INTEGER,                         -- 已交付时刻（pull ACK 分界，SPEC 11.7）
  finished_at INTEGER,                       -- 终态时刻（done/rolled_back/verify_failed/plan_conflict/expired）
  created_by TEXT NOT NULL DEFAULT '',       -- 发单操作者（审计口径）
  idempotency_key TEXT UNIQUE,               -- 发单幂等键（缺省=plan_hash：同计划重发返回既有单，不另立新单）
  remark TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_orders_host_status ON agent_orders(host_id, status);
CREATE INDEX IF NOT EXISTS idx_agent_orders_expires ON agent_orders(expires_at);

-- ===== 执行回执（一条 = 一次状态迁移；批量上报，SPEC 11.7 回执报文段）=====
CREATE TABLE IF NOT EXISTS agent_order_receipts (
  id INTEGER PRIMARY KEY,
  order_uid TEXT NOT NULL,
  agent_id INTEGER NOT NULL,
  state TEXT NOT NULL,                       -- Agent 侧状态原文（词表含四分支/plan_conflict/expired_not_executed）
  step_id TEXT NOT NULL DEFAULT '',
  ts_agent INTEGER,                          -- Agent 侧时刻（unix ms；取不到如实 NULL）
  evidence JSON,                             -- {landed_hash, ack_signal(≤512B 截断), local_probe}
  error_class TEXT NOT NULL DEFAULT '',      -- 失败时必填（枚举与采集质量中心共用词表）
  error_detail TEXT NOT NULL DEFAULT '',     -- ≤1024B（平台侧兜底截断）
  received_at INTEGER NOT NULL,
  seq INTEGER,                               -- 通道 seq（回执所附 X-Agent-Seq；审计对账用）
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_order_receipts_order ON agent_order_receipts(order_uid, received_at);

-- ===== 执行日志分片（分片 ≤64KB、每单总量上限 5MB，超限 413 由平台侧护栏兜底；
-- 单行 ≤4KB 本地按行截断属 Agent 侧 journal 行为，B 线落码）=====
CREATE TABLE IF NOT EXISTS order_log_shards (
  id INTEGER PRIMARY KEY,
  order_uid TEXT NOT NULL,
  agent_id INTEGER NOT NULL,
  shard_seq INTEGER NOT NULL,                -- 单内分片序号（0 起；重复上送=幂等去重）
  content TEXT NOT NULL,                     -- 命令 stdout/stderr、步骤流水原文
  byte_size INTEGER NOT NULL,
  truncated INTEGER NOT NULL DEFAULT 0,      -- Agent 侧已置尾部保留显形位（透传落库）
  ts_agent INTEGER,
  received_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL,
  UNIQUE(order_uid, shard_seq)
);
CREATE INDEX IF NOT EXISTS idx_order_log_shards_order ON order_log_shards(order_uid, shard_seq);

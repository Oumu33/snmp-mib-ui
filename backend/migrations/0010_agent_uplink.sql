-- 0010_agent_uplink.sql —— WP-05 Agent 上报面点亮（监控面四接口；执行面随 WP-10 维持 501）
-- 结构演进循 §3.0 迁移纪律：不回改 0001，以编号迁移补齐。

-- agents 补列（0001 预留表 WP-05 启用）：
--   machine_id      同 token 换 machine-id 出现即拒绝并告警（DESIGN §3.2 token_hash 注记的判定依据）
--   last_report_at  最近全量快照接收时刻（ts_recv 口径；want_full_report 缺快照判定依据）
--   dropped_count   心跳自报事件丢弃累计数（取不到填 NULL 禁 0；DESIGN §13.3 心跳载荷落位）
ALTER TABLE agents ADD COLUMN machine_id TEXT;
ALTER TABLE agents ADD COLUMN last_report_at INTEGER;
ALTER TABLE agents ADD COLUMN dropped_count INTEGER;

-- component_status_observations 补列：
--   instance_key  Agent 侧实例键原文（unit/container 名）；平台无匹配受管实例时仍如实落行（instance_id 为 NULL），
--                 不许因「平台不认识」丢弃真实观测（禁涂绿/禁假空的对称纪律）
--   pid           快照载荷 pid 位（DESIGN §13.3 reports 行；0001 DDL 无此列，随 WP-05 补齐）
ALTER TABLE component_status_observations ADD COLUMN instance_key TEXT;
ALTER TABLE component_status_observations ADD COLUMN pid INTEGER;

-- 一次性注册码（生命周期：发放→使用即焚 / 过期 / 吊销；平台只存哈希——与 token 同纪律）
CREATE TABLE IF NOT EXISTS agent_registration_codes (
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL REFERENCES hosts(id),
  code_hash TEXT NOT NULL,                   -- sha256 hex；明文只在发放响应中出现一次
  issued_by TEXT NOT NULL,                   -- 操作者（审计口径）
  issued_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,               -- 一次性 + 限时（设计值 24h）
  used_at INTEGER,                           -- 即焚标记（注册成功时刻）
  used_agent_id INTEGER,                     -- 消费该码的 agent 行
  status TEXT NOT NULL DEFAULT 'active',     -- active|used|expired|revoked
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_reg_codes_host ON agent_registration_codes(host_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_reg_codes_hash ON agent_registration_codes(code_hash);

-- Agent 事件（审计语义：环形缓冲、断连恢复按时序补报不许丢——DESIGN §13.3）。
-- 幂等去重：event_uid 由 Agent 生成（重传不重计）；seq 为传输序号（重传以新 seq 补报），仅留痕不判重。
CREATE TABLE IF NOT EXISTS agent_events (
  id INTEGER PRIMARY KEY,
  agent_id INTEGER NOT NULL,
  host_id INTEGER NOT NULL,
  event_uid TEXT NOT NULL,
  kind TEXT NOT NULL,                        -- 枚举落字见 internal/model（未知枚举整单回执 rejected_proto）
  instance_key TEXT,
  detail JSON,
  seq INTEGER NOT NULL,
  ts_agent INTEGER,
  ts_recv INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_agent_events_uid ON agent_events(agent_id, event_uid);
CREATE INDEX IF NOT EXISTS idx_agent_events_host ON agent_events(host_id, created_at);

-- 0008_endpoint_pointings —— 端点指向平台可配（endpoints 线；用户 2026-10-31 亲定需求）。
-- 语义：一条指向 = 某主机上某组件数据面地址（host:port）的平台侧覆盖值。
--   粒度两级：主机级（host_id+component_key，该主机上该组件全部实例的指向）
--           ／部署级（instance_id 非空，单部署单元覆盖，压过主机级）。
--   默认值 = 既有派生口径（主机 mgmt_ip + 注册表端口；各消费面现口径逐面不变——
--   覆盖为纯增量：无覆盖行时四处消费面（configgen 生成/健康探活/边 series 取数/图关系）
--   行为与派生结果与上线前逐字节一致）。
-- 平台是唯一事实源：指向只许经平台 API 改（格式校验+可达性预检+审计），不留主机侧手改后门。
CREATE TABLE IF NOT EXISTS endpoint_pointings (
  id INTEGER PRIMARY KEY,
  host_id INTEGER NOT NULL REFERENCES hosts(id),
  instance_id INTEGER REFERENCES component_instances(id),
  component_key TEXT NOT NULL,
  endpoint TEXT NOT NULL,
  precheck_result TEXT NOT NULL DEFAULT '{}',  -- 设值时的格式/可达性预检回执（结构化 JSON）
  note TEXT,
  created_by INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  deleted_at INTEGER
);
-- 同一作用域（主机×[实例]×组件）至多一条生效指向；软删行不占位。
-- instance_id NULL 在 SQLite UNIQUE 下互不冲突，故用 IFNULL 归一为 0 哨兵（与 template_variables 同法）。
CREATE UNIQUE INDEX IF NOT EXISTS idx_endpoint_pointings_scope
  ON endpoint_pointings(host_id, IFNULL(instance_id, 0), component_key)
  WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_endpoint_pointings_host ON endpoint_pointings(host_id) WHERE deleted_at IS NULL;

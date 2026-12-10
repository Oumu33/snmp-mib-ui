-- 0025_instance_reconcile.sql —— 件13 实例状态复探对账（收口统一编号 0025，承接主线 0001–0024；
-- 迁移执行器按文件名排序、只认未应用编号）。
-- 结构演进循 §3.0 迁移纪律：不回改既有迁移，以编号迁移补齐。
--
-- 口径：
--   - component_instances.status 不再只在部署时写回：复探服务（service/reconcile）定期拿真机
--     （SSH systemctl/docker inspect，或 Agent 快照）对账，不一致即改标，原因落本表 reason。
--   - 一次性任务型组件（vmbackup/vmrestore/vmctl 等）不按常驻服务建模：实例状态只取
--     oneshot_succeeded / oneshot_failed / oneshot_never_run（另加通道不可用 unknown），
--     永不出现 running；判定只看「最近一次运行退出码记录」（oneshot_runs + 主机侧退出记录）。
--   - 每个实例一行最新对账结论（instance_reconcile_state）；每轮一行运行账（instance_reconcile_runs）；
--     状态翻转另落 audit_log + platform_events 各一条（未翻转不落，防刷屏）。

CREATE TABLE IF NOT EXISTS instance_reconcile_state (
  instance_id INTEGER PRIMARY KEY REFERENCES component_instances(id),
  host_id INTEGER NOT NULL,
  component_key TEXT NOT NULL,
  kind TEXT NOT NULL,                 -- service（常驻）| oneshot（一次性任务型）
  channel TEXT NOT NULL,              -- systemd | docker
  source TEXT NOT NULL,               -- ssh_systemd | ssh_docker | agent_snapshot | oneshot_record | channel_unavailable
  observed TEXT NOT NULL,             -- 真机观测：running|exited|failed|absent|restart_loop|transitional|unknown|succeeded|never_run
  registered_status TEXT NOT NULL,    -- 本轮开始时平台登记的 component_instances.status
  final_status TEXT NOT NULL,         -- 本轮对账后写回的状态
  mismatch INTEGER NOT NULL DEFAULT 0,-- 1=真机与平台登记不一致（final_status<>registered_status）
  reason TEXT,                        -- 人话原因（不一致/未知时必填）
  evidence JSON,                      -- 原始事实（systemctl show 键值 / inspect 字段 / Agent 快照行）
  restart_count INTEGER,              -- 本轮读到的重启计数（NRestarts / RestartCount / Agent restart_count；同源才比差值）
  exit_code INTEGER,                  -- 最近退出码（ExecMainStatus / State.ExitCode / 一次性运行记录）
  since_at INTEGER,                   -- 观测态起始时刻（ms；取不到为 NULL，禁编造）
  checked_at INTEGER NOT NULL,        -- 本轮复探时刻（ms）
  flipped_at INTEGER                  -- 最近一次由复探改标的时刻（ms；从未改标为 NULL）
);
CREATE INDEX IF NOT EXISTS idx_reconcile_state_host ON instance_reconcile_state(host_id);

CREATE TABLE IF NOT EXISTS instance_reconcile_runs (
  id INTEGER PRIMARY KEY,
  trigger_kind TEXT NOT NULL,         -- schedule | manual（避开 SQL 关键字 trigger）
  actor TEXT NOT NULL,                -- system:reconcile | 操作者用户名
  host_id INTEGER,                    -- 手动按主机触发时的范围（NULL=全量）
  started_at INTEGER NOT NULL,
  finished_at INTEGER NOT NULL,
  total INTEGER NOT NULL DEFAULT 0,
  mismatched INTEGER NOT NULL DEFAULT 0,
  flipped INTEGER NOT NULL DEFAULT 0,
  unknown INTEGER NOT NULL DEFAULT 0,
  skipped INTEGER NOT NULL DEFAULT 0,
  note TEXT
);
CREATE INDEX IF NOT EXISTS idx_reconcile_runs_started ON instance_reconcile_runs(started_at DESC);

-- 一次性任务型组件的运行记录（平台侧权威记录：部署自检/任务触发的每次运行一行，退出码如实）。
-- 无记录=未运行（灰）。复探不改写本表，只读取最近一行。
CREATE TABLE IF NOT EXISTS oneshot_runs (
  id INTEGER PRIMARY KEY,
  instance_id INTEGER NOT NULL REFERENCES component_instances(id),
  host_id INTEGER NOT NULL,
  component_key TEXT NOT NULL,
  started_at INTEGER,
  finished_at INTEGER NOT NULL,
  exit_code INTEGER NOT NULL,
  source TEXT NOT NULL,               -- task | manual | deploy（产生方登记）
  order_id INTEGER,
  note TEXT,
  created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oneshot_runs_instance ON oneshot_runs(instance_id, finished_at DESC, id DESC);

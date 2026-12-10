-- 0014_platform_logs.sql —— 平台自身日志 L1 落库表（task-fix-placeholders）。
-- 编号注记：本迁移原名 0013，因并线 task-fix-mibmodule（worktree mibui-mibmodule-wt）同批
-- 已用 0013_mib_module.sql 且其先在共享交付库记账版本 13，按「版本号=事实源、后到永不补跑」
-- 的迁移语义改号 0014 避让（撞号后果实证：版本 13 已记而 platform_logs 未建，见
-- 内部台账 §迁移撞号）。
-- 依据：返工书 6「日志页 /logs 点亮：原生日志检索 L1——平台自身日志与部署/任务日志按时间、
-- 级别、关键字检索」。平台自身日志（HTTP 访问、启动/退出等应用日志）由服务运行时写入本表；
-- 部署/任务日志检索时从 deploy_orders.steps / tasks / task_events 现表投影（不复制、不双账）。
-- 设备 syslog 月分库（DESIGN §3.7，独立 SQLite + FTS5）仍归 WP-08 全链，不在本表。
-- 只进不改（§3.0 迁移纪律）：仅新增。

CREATE TABLE IF NOT EXISTS platform_logs (
  id INTEGER PRIMARY KEY,
  ts INTEGER NOT NULL,              -- UTC 毫秒（日志时刻；检索排序键）
  level TEXT NOT NULL,              -- info|warn|error（枚举在 model 层集中定义）
  source TEXT NOT NULL,             -- http|app（平台自身日志来源）
  message TEXT NOT NULL,
  request_id TEXT,                  -- HTTP 访问日志携带，应用日志可空
  created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_platform_logs_ts ON platform_logs(ts);
CREATE INDEX IF NOT EXISTS idx_platform_logs_level_ts ON platform_logs(level, ts);
CREATE INDEX IF NOT EXISTS idx_platform_logs_source_ts ON platform_logs(source, ts);

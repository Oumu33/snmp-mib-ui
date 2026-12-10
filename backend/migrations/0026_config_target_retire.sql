-- 0026_config_target_retire.sql —— 件4 卸载下线（2026-11-25）：配置纳管退出标记。
-- 一键退役成功后，该实例的 config_targets 行退出纳管：不物理删（历史版本 config_versions 与审计全部保留），
-- 只打退出标记；配置管理清单 / 总览漂移计数按 retired_at IS NULL 过滤。重装同实例时由自动纳管
-- （repo.AutoManageConfigTargets）把同文件的退出行复位为在管，不重建新行。
-- 编号说明：收口统一编号 0026，承接 0025。

ALTER TABLE config_targets ADD COLUMN retired_at INTEGER;                     -- 退出纳管时刻（epoch ms）；NULL=在管
ALTER TABLE config_targets ADD COLUMN retired_reason TEXT NOT NULL DEFAULT '';  -- 退出原因（人话）
ALTER TABLE config_targets ADD COLUMN retired_order_id INTEGER;               -- 触发退出的卸载订单号

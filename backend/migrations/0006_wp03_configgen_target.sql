-- 0006_wp03_configgen_target.sql —— WP-03 配置生成主链：config_targets 载体形态补齐（差异上报 §0.9，WP-02 0003 先例：以迁移为 schema 事实源 + 差异注记待 DESIGN 对齐）
--
-- 差异上报（不自行改判，待 PM/DESIGN 对齐）：DESIGN §3.5 config_targets 以 component_instances.id 为唯一载体
-- （instance_id NOT NULL）。变更 014 与 components.yaml config_generation_targets 定版 categraf 为「只生成采集配置、
-- 本体不在组件注册表、部署本体由部署者自备」⇒ categraf 生成产物不存在合法 instance 可挂（component_instances.component_id
-- FK 指向注册表）。两者相交形成载体缺口。本迁移将 config_targets 重建为：
--   carrier 两值：component_instance（既有形态，instance_id 必填）| external_generation_target（生成专用载体，
--                 instance_id 必空，file_path 为唯一目标口径——如 categraf conf/input.snmp/snmp.toml）。
-- config_versions 状态机不受影响（target_id 引用不变；WP-04 下发链按 carrier 分派）。
-- 重建安全前提：config_targets 在本迁移执行时为空表（生成链首用前无历史行）；FK 语义经重建后保持
-- （config_versions.target_id 按表名引用，重建后同名生效）。

CREATE TABLE config_targets_v2 (
  id INTEGER PRIMARY KEY,
  instance_id INTEGER REFERENCES component_instances(id), -- 既有形态载体实例；external_generation_target 必空
  carrier TEXT NOT NULL DEFAULT 'component_instance',      -- component_instance|external_generation_target（WP-03 0006）
  file_path TEXT NOT NULL,                   -- 下发前归一化为目标机绝对路径并校验存在（DESIGN §3.5 原口径）
  format TEXT NOT NULL,                      -- yaml|toml|ini|conf|text
  active_version_id INTEGER,                 -- 每目标至多一条 active
  drift_status TEXT NOT NULL DEFAULT 'never_dispatched', -- in_sync|drifted|host_unreachable|never_dispatched（B21/D2 对账字段）
  last_drift_check_at INTEGER,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);
INSERT INTO config_targets_v2(id,instance_id,carrier,file_path,format,active_version_id,drift_status,last_drift_check_at,created_at,updated_at)
  SELECT id,instance_id,'component_instance',file_path,format,active_version_id,drift_status,last_drift_check_at,created_at,updated_at FROM config_targets;
DROP TABLE config_targets;
ALTER TABLE config_targets_v2 RENAME TO config_targets;

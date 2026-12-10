-- 0016_oid_selections_group.sql —— 勾选集 group_id 维度（change-017 P1；SPEC 6.2.9；change017-leftover-20261104）：
--   oid_selections 表重建：device_id 放宽可空 + 增 group_id 列（REFERENCES device_groups(id)）；
--   行级「恰一维度非空」CHECK（(device_id IS NOT NULL) != (group_id IS NOT NULL)）+
--   两个部分唯一索引（device/group 维度各自 UNIQUE(module,oid)，NULL 维度不入索引）。
--   存量行 device_id 保留原值、group_id 记 NULL——设备维度行为不变（生成链 plan.go 聚合与树面叠加零影响）。

CREATE TABLE oid_selections_0016 (
  id INTEGER PRIMARY KEY,
  device_id INTEGER REFERENCES devices(id),
  group_id INTEGER REFERENCES device_groups(id),
  module TEXT NOT NULL,
  oid TEXT NOT NULL,
  oid_name TEXT,
  metric_key TEXT,
  enabled INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  source TEXT,
  source_ref TEXT,
  verify_status TEXT,
  CHECK ((device_id IS NOT NULL) != (group_id IS NOT NULL))
);

INSERT INTO oid_selections_0016(id,device_id,group_id,module,oid,oid_name,metric_key,enabled,created_at,source,source_ref,verify_status)
  SELECT id,device_id,NULL,module,oid,oid_name,metric_key,enabled,created_at,source,source_ref,verify_status FROM oid_selections;

DROP TABLE oid_selections;
ALTER TABLE oid_selections_0016 RENAME TO oid_selections;

CREATE UNIQUE INDEX IF NOT EXISTS idx_oids_sel_device ON oid_selections(device_id,module,oid) WHERE device_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS idx_oids_sel_group ON oid_selections(group_id,module,oid) WHERE group_id IS NOT NULL;

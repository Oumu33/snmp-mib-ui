-- 0012 —— 组件默认版（VS-4；版本选择对齐老平台打法线，task-verstyle）
-- 每组件恰有一个默认版：is_default 部分唯一索引（UNIQUE(component_id) WHERE is_default=1），
-- 数据库层钉死「恰一」，改默认只能在两行间翻转（同事务清旧设新）。
-- 回填口径：既有锁版每组件取版本号最大一行（ORDER BY version DESC, id DESC——与版本列表
-- 排序同尺）；无锁版组件不设默认（空集如实；导入首版自动成为默认版——组件此前无默认可让，
-- 后续导入不自动抢默认，见版本入库接口）。
ALTER TABLE component_versions ADD COLUMN is_default INTEGER NOT NULL DEFAULT 0;

UPDATE component_versions SET is_default = 1
WHERE id IN (
  SELECT id FROM (
    SELECT id, ROW_NUMBER() OVER (
      PARTITION BY component_id ORDER BY version DESC, id DESC
    ) AS rn FROM component_versions
  ) WHERE rn = 1
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_component_versions_is_default
  ON component_versions(component_id) WHERE is_default = 1;

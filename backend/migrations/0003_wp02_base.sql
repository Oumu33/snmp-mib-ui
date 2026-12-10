-- 0003_wp02_base.sql —— WP-02 平台底座：B5 主机档案补列（TASK.md 定版点 1 裁决）
-- 差异依据（SPEC §0.9 上报）：SPEC B5 所列档案字段「Docker 版本、磁盘、分组、标签」在 DESIGN §3.2
-- hosts DDL 中无对应列；B5 归属「档案字段先行，N2 实现」。一期无探测通道，Docker 版本与磁盘
-- 不实探（null，界面显「未探测」，实探归 WP-04 部署预检）；分组一期单组走文本字段不建组表。
-- 迁移纪律（DESIGN §3.0）：编号递增、只进不改，schema_migrations 记账。
-- 注：变更 014 补遗（DESIGN §014.4）预留的 0003 号让位于本迁移，其五表+补列落库时改号
-- 0004_change014_inventory.sql（内容不变；PROGRESS.md WP-02 T1 登记注记）。

ALTER TABLE hosts ADD COLUMN docker_version TEXT;
ALTER TABLE hosts ADD COLUMN disk_summary TEXT;
ALTER TABLE hosts ADD COLUMN labels TEXT;      -- JSON 键值对对象（{k:v}；未登记为 null）
ALTER TABLE hosts ADD COLUMN group_name TEXT;  -- 一期单组文本字段

-- 0028：Grafana 面板构建器（2026-11-25 用户拍板优先2，重点件）。
-- 构建定义存平台：选一个已登记数据源 + 一组面板（组件指标 / SNMP 设备
-- 指标），平台底层拼 PromQL 存进 definition；预览走数据源 query_range；
-- 下发＝按稳定 uid 覆盖写目标 Grafana（幂等），绑目标 Grafana 里的数据源
-- UID。last_* 记最近一次下发结果（实例/仪表盘 UID/时刻/错误）。
CREATE TABLE IF NOT EXISTS panel_builds (
    id                       INTEGER PRIMARY KEY,
    name                     TEXT    NOT NULL UNIQUE,
    uid                      TEXT    NOT NULL UNIQUE,  -- Grafana 仪表盘 UID（mibui-build-<id>，重下发覆盖同一张）
    datasource_id            INTEGER NOT NULL,         -- 平台数据源 id（预览与数据检查走它）
    definition               TEXT    NOT NULL DEFAULT '{"panels":[]}', -- {panels:[{title,source,promql,...}]}
    last_grafana_instance_id INTEGER,
    last_grafana_ds_uid      TEXT    NOT NULL DEFAULT '',
    last_dispatched_at       INTEGER,
    last_error               TEXT    NOT NULL DEFAULT '',
    created_by               TEXT    NOT NULL DEFAULT '',
    created_at               INTEGER NOT NULL,
    updated_at               INTEGER NOT NULL
);

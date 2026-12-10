-- 0030：双配置联动下发单（P0-1，2026-11-27）：选集后一次点击，平台同生
-- snmp.yml＋vmagent 两份配置并按定时序下发——先 vmagent 生效、后 snmp.yml。
-- 联动单只记编排状态（生成/下发仍走 configgen 与 dispatch 既有链，禁第二套）；
-- 状态机：vmagent_dispatched → vmagent_active → snmp_dispatched → done/failed。
CREATE TABLE IF NOT EXISTS linked_dispatch_jobs (
    id                       INTEGER PRIMARY KEY,
    device_ids               TEXT    NOT NULL DEFAULT '[]', -- 本次联动覆盖设备集（JSON 数组）
    target_instance_id       INTEGER NOT NULL,                -- 采集载体实例（snmp-exporter）
    snmp_component_version   INTEGER NOT NULL,                -- configgen 钉版（snmp-exporter 组件版本 id）
    vmagent_component_version INTEGER NOT NULL,               -- configgen 钉版（vmagent 组件版本 id）
    snmp_config_version_id   INTEGER,                         -- 生成产出：snmp.yml 配置版本
    vmagent_config_version_id INTEGER,                        -- 生成产出：vmagent 配置版本
    vmagent_order_id         INTEGER,                         -- vmagent 下发订单
    snmp_order_id            INTEGER,                         -- snmp.yml 下发订单
    state                    TEXT    NOT NULL DEFAULT 'vmagent_dispatched',
    detail                   TEXT    NOT NULL DEFAULT '',     -- 当前步说明/失败原因原文
    created_by               TEXT    NOT NULL DEFAULT '',
    created_at               INTEGER NOT NULL,
    updated_at               INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_linked_jobs_state ON linked_dispatch_jobs(state);

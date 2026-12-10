-- 0024：组件一键关联（2026-11-25 用户亲点立项）。
-- 配置里填对端地址的字段（向导 nexthop 类）改为从已部署组件勾选：关联关系落库，
-- 喂链路图（origin=association 边）；rendered_url 与 target_endpoint 为关联时刻快照，
-- 读时与现行端点派生比对判过期——对端换主机/换端口/重部署不许静默指旧地址。
-- prior_value 记关联前该字段的原值，全部解绑时配置回写到它。
CREATE TABLE IF NOT EXISTS component_links (
    id                   INTEGER PRIMARY KEY,
    source_host_id       INTEGER NOT NULL,
    source_component_key TEXT    NOT NULL,
    source_instance_id   INTEGER,
    field_id             TEXT    NOT NULL,
    target_instance_id   INTEGER NOT NULL,
    target_host_id       INTEGER NOT NULL,
    target_component_key TEXT    NOT NULL,
    target_endpoint      TEXT    NOT NULL,
    rendered_url         TEXT    NOT NULL,
    prior_value          TEXT    NOT NULL DEFAULT '',
    created_at           INTEGER NOT NULL,
    updated_at           INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_component_links_source ON component_links(source_host_id, source_component_key, field_id);
CREATE INDEX IF NOT EXISTS idx_component_links_target ON component_links(target_instance_id);

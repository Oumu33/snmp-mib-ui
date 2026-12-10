-- 0027：数据源统一（2026-11-25 用户拍板优先1）。
-- 数据源做成一等实体：名称/类型/地址/认证/备注，可手动登记外部已有，
-- 平台部署的 vmauth/VM 单机/vmselect/vminsert/Prometheus/victoria-logs/loki
-- 部署完自动登记（origin=platform，instance_id 回指实例，行由同步器维护、
-- 不许手改）。vmagent remote_write、vmalert、grafana 三处选择器统一从
-- 数据源列表选——component_links 加 target_kind/target_datasource_id，
-- 目标既可是实例（旧）也可是数据源（新）。状态由探活派生：unknown=未探
-- （留灰不许涂绿）/up/down。
CREATE TABLE IF NOT EXISTS datasources (
    id            INTEGER PRIMARY KEY,
    name          TEXT    NOT NULL UNIQUE,
    kind          TEXT    NOT NULL,             -- victoriametrics|prometheus|victoria-logs|loki
    base_url      TEXT    NOT NULL,             -- 查询面规范地址（grafana/vmalert 选它）
    write_url     TEXT    NOT NULL DEFAULT '',  -- 写入面地址（vmagent remote_write 选它；日志类为空）
    auth_type     TEXT    NOT NULL DEFAULT 'none', -- none|basic|bearer
    credential_id INTEGER,
    note          TEXT    NOT NULL DEFAULT '',
    origin        TEXT    NOT NULL DEFAULT 'manual', -- manual|platform
    instance_id   INTEGER,                      -- origin=platform 时回指 component_instances
    status        TEXT    NOT NULL DEFAULT 'unknown', -- unknown|up|down（探活派生，不手填）
    last_probe_at INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT    NOT NULL DEFAULT '',
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_datasources_instance ON datasources(instance_id);
CREATE INDEX IF NOT EXISTS idx_datasources_kind ON datasources(kind);

ALTER TABLE component_links ADD COLUMN target_kind TEXT NOT NULL DEFAULT 'instance';
ALTER TABLE component_links ADD COLUMN target_datasource_id INTEGER;

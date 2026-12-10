-- 0031：OID 点测台账（P0-2，2026-11-27）：oid-test 每次实测除 audit 留痕外
-- 再落结构化台账行——(设备, OID) → 分类的结论/首值/行数/耗时/时刻可查可闸。
-- 选集闸：verify_status=verified 的设备级勾选必须有本台账的通过记录
-- （classification=ok 且 value_count>0），无记录/未通过一律 422 点名。
CREATE TABLE IF NOT EXISTS oid_test_records (
    id             INTEGER PRIMARY KEY,
    device_id      INTEGER NOT NULL,
    oid            TEXT    NOT NULL,
    walk           INTEGER NOT NULL DEFAULT 0,
    classification TEXT    NOT NULL DEFAULT '',  -- snmpx 采集六分类（ok=出值正常）
    value_sample   TEXT    NOT NULL DEFAULT '',  -- 首行原值（截断 256）
    value_count    INTEGER NOT NULL DEFAULT 0,
    duration_ms    INTEGER NOT NULL DEFAULT 0,
    tested_by      TEXT    NOT NULL DEFAULT '',
    tested_at      INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_oid_test_dev_oid ON oid_test_records(device_id, oid, tested_at);

-- 0002_review_alignment.sql —— 复审批注（2026-10-29）新增列/表补齐（DESIGN §3.9 注记：不回改 0001，以 0002 编号迁移补齐）
-- 内容对应 DESIGN.md 复审修订第 1/3/7/9 项：
--   1. credentials SNMPv3 参数组七列 + v3_verifications 表（v3 按型号实测登记，devices.v3_verify_status 的事实来源）
--   3. oid_selections 出处三列（6.2.3 出处三选一硬门槛）
--   7. metric_dictionary 首条登记 sysUpTime（含 gauge-with-wrap 例外注记，照 SPEC 6.2.5 示例格式）
--   9. components.data_dirs 结构化（部署预检建目录与属主授权依据）

-- 1) credentials SNMPv3 参数组（仅 kind=snmp_v3 填写，其余凭据类型留空；口令只存引用禁存明文）
ALTER TABLE credentials ADD COLUMN v3_security_level TEXT;      -- noAuthNoPriv|authNoPriv|authPriv
ALTER TABLE credentials ADD COLUMN v3_auth_protocol TEXT;       -- MD5|SHA|SHA-256（以 v3_verifications 实测登记为准）
ALTER TABLE credentials ADD COLUMN v3_auth_passphrase_ref TEXT; -- 认证口令引用（指向密文条目键位），禁存明文
ALTER TABLE credentials ADD COLUMN v3_priv_protocol TEXT;       -- DES|AES-128|AES-256
ALTER TABLE credentials ADD COLUMN v3_priv_passphrase_ref TEXT; -- 隐私口令引用，禁存明文
ALTER TABLE credentials ADD COLUMN v3_username TEXT;            -- USM 用户名
ALTER TABLE credentials ADD COLUMN v3_context TEXT;             -- SNMPv3 context（可空）

CREATE TABLE IF NOT EXISTS v3_verifications (
  id INTEGER PRIMARY KEY,
  model TEXT NOT NULL,                       -- 设备型号
  firmware TEXT NOT NULL,                    -- 固件版本
  exporter_version TEXT NOT NULL,            -- snmp-exporter 版本（v3 支持面随版本变，逐版本登记）
  tested_params JSON NOT NULL,               -- 实测参数组合（security_level/auth_protocol/priv_protocol/context 等）
  result TEXT NOT NULL,                      -- verified|failed（实测结论；仅 verified 型号许生成 v3 下发配置）
  tested_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

-- 3) oid_selections 出处三列
ALTER TABLE oid_selections ADD COLUMN source TEXT;        -- vendor_mib|rfc|measured（6.2.3 出处三选一）
ALTER TABLE oid_selections ADD COLUMN source_ref TEXT;    -- 出处证据引用（厂商 MIB 文件名与版本 / RFC 编号 / 实测设备型号与固件版本）
ALTER TABLE oid_selections ADD COLUMN verify_status TEXT; -- verified|pending（待核 OID 不许进默认集，只许可选集并明示状态）

-- 9) components.data_dirs（[{path 目标机绝对路径, owner "UID:GID", init_action create|adopt|none}]）
ALTER TABLE components ADD COLUMN data_dirs JSON;

-- 7) metric_dictionary 首条登记（sysUpTime；gauge-with-wrap 例外：非计数器但 32 位回绕，V2 回绕补偿同样生效）
INSERT INTO metric_dictionary(metric_key,name,source_oid,type,unit,wrap_bits,collect_tier,source_component,description,created_at)
SELECT 'sysUpTime','sysUpTime','1.3.6.1.2.1.1.3','gauge','10ms ticks',32,NULL,'snmp-exporter',
       '设备运行时长：ifLastChange 换算（device_ports）、静默分类重启事件与重启判定/清零兜底共用；' ||
       'gauge-with-wrap 例外：wrap_bits=32（约 497 天回绕），重启判定须区分「回绕」与「真实回退」（SPEC 6.2.5）',
       CAST(strftime('%s','now') AS INTEGER) * 1000
WHERE NOT EXISTS (SELECT 1 FROM metric_dictionary WHERE metric_key='sysUpTime');

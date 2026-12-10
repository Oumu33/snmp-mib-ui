-- 0007_wp04_deploy.sql —— WP-04 部署引擎主链补列
-- 依据：SPEC 10.4.2「每台纳管主机在纳管时登记其 SSH host key 指纹；每次连接强制比对」。
-- 差异上报（§0.9，0003 先例）：DESIGN §3.2 hosts DDL 无 host_key_fingerprint 列，
-- SPEC 10.4.2 为最高口径 → 以迁移为 schema 事实源补列，DESIGN 对齐待复审（PROGRESS WP-04 T2 登记）。
-- 只进不改（§3.0 迁移纪律）：仅补列，无重建。

ALTER TABLE hosts ADD COLUMN host_key_fingerprint TEXT;

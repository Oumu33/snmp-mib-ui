-- 0038 —— SSH 一键启用设备 SNMP（2026-12-10 原项目功能补齐）：设备 SSH 绑定三列。
--   ssh_credential_id     设备绑定的 SSH 凭据档案（credentials.id；device_config_ssh/ssh_password 类）
--   ssh_port              SSH 端口（默认 22）
--   ssh_host_fingerprint  首次连接登记的主机指纹（TOFU；非空时强制比对，不符拒绝执行）
ALTER TABLE devices ADD COLUMN ssh_credential_id INTEGER;
ALTER TABLE devices ADD COLUMN ssh_port INTEGER NOT NULL DEFAULT 22;
ALTER TABLE devices ADD COLUMN ssh_host_fingerprint TEXT;

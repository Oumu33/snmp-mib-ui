-- 0011_host_docker_state.sql —— 主机管理 + Docker 全链（task-hostdocker 2026-11-01）：
-- DK-1 唯一事实源：hosts 补 docker_state 三态（installed/absent/unknown，unknown=未检测）
-- + compose_version + docker_detected_at/docker_detect_source（agent|ssh|manual-install）。
-- 老字段 docker_version 保留回写兼容：installed→版本串、absent→'absent'、unknown→NULL；
-- 并存时以 docker_state 为准。老值 'unavailable'（daemon 不可用，hybrid 探测历史产物）新检测
-- 不再产生——重检测一次即被本口径收编。
-- HM-4 系统信息采集落库（agent 盘点为正道、SSH 兜底，详情区2 只读这份）：os_name/os_version/
-- kernel/cpu_cores/mem_mb/disk_gb + sys_detected_at/sys_detect_source；arch 复用既有 hosts.arch
-- 列回写（不加列）。
ALTER TABLE hosts ADD COLUMN docker_state TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE hosts ADD COLUMN compose_version TEXT;
ALTER TABLE hosts ADD COLUMN docker_detected_at INTEGER;
ALTER TABLE hosts ADD COLUMN docker_detect_source TEXT;
ALTER TABLE hosts ADD COLUMN os_name TEXT;
ALTER TABLE hosts ADD COLUMN os_version TEXT;
ALTER TABLE hosts ADD COLUMN kernel TEXT;
ALTER TABLE hosts ADD COLUMN cpu_cores INTEGER;
ALTER TABLE hosts ADD COLUMN mem_mb INTEGER;
ALTER TABLE hosts ADD COLUMN disk_gb INTEGER;
ALTER TABLE hosts ADD COLUMN sys_detected_at INTEGER;
ALTER TABLE hosts ADD COLUMN sys_detect_source TEXT;

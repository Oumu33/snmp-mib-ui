-- 0021_device_probe.sql —— H15 设备周期性主动探活（2026-11-24 用户亲令第 4 件）。
-- 背景：设备状态此前只靠采集数据回流合成（healthsynth），没部署采集的设备永远
-- 「未知」。平台侧补一条主动探活证据线：按设备采集周期（缺省全局档）周期探活
-- （有 SNMP 凭据=GET sysUpTime、无=ICMP echo），结果落本表并经设备出参呈现为
-- 「最近探活」。边界：探活只是证据线，不写 devices.status、健康合成仍是状态
-- 权威（未知不涂绿口径不变）；探活 ok 只表示该探法此刻通，不等于设备健康。

CREATE TABLE IF NOT EXISTS device_probe_states (
  device_id INTEGER PRIMARY KEY REFERENCES devices(id),
  method TEXT NOT NULL,                          -- snmp|icmp
  last_probe_at INTEGER NOT NULL,                -- epoch ms（最近一次探活时刻）
  last_result TEXT NOT NULL,                     -- ok|auth_failed|timeout_unreachable|view_no_data|unsupported
  last_note TEXT NOT NULL DEFAULT '',            -- 分类注记（只记形态不记值，凭据巡检同口径）
  sys_uptime_ticks INTEGER,                      -- SNMP ok 时的 sysUpTime 原始 ticks（证据值）
  consecutive_failures INTEGER NOT NULL DEFAULT 0,
  updated_at INTEGER NOT NULL
);

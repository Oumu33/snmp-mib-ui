-- 0032 —— 设备级 gNMI 订阅档案（原编号 0030 与 v1 线 0030_linked_dispatch 撞号，2026-11-28 合并修复改号 0032）（ZV392 包件三，2026-11-27；configgen telegraf 引擎
-- inputs.gnmi 生成依据，正式生成器结构：设备档案 → 生成计划 → 装配 → 回读校验 → 落版本）。
-- 三列全可空：任一为空 = 该设备无 gNMI 订阅，SNMP 生成链与既有设备读写链零回归。
--   gnmi_address       gNMI 目标 host:port（如 10.0.0.1:9339；空=不生成 inputs.gnmi）。
--                      生成层缺省补位规则：地址不带端口时按官方缺省 9339 补。
--   gnmi_encoding      订阅编码 proto|json|json_gpb|json_ietf|ascii（telegraf inputs.gnmi
--                      encoding 合法值域；空=缺省 proto）。
--   gnmi_subscriptions JSON 数组（元素定版，configgen 写闸逐条校验）：
--     name                订阅名（telegraf inputs.gnmi.subscription name；非空 1..64）
--     path                gNMI path（斜杠起头 1..256，如 /interfaces/interface/state/counters）
--     subscription_mode   sample|on_change|target_defined（telegraf 记法，禁 free 样本期）
--     sample_interval_sec 采样周期秒（1..86400；mode=sample 时必填，其余 mode 忽略）
ALTER TABLE devices ADD COLUMN gnmi_address TEXT;
ALTER TABLE devices ADD COLUMN gnmi_encoding TEXT;
ALTER TABLE devices ADD COLUMN gnmi_subscriptions JSON;

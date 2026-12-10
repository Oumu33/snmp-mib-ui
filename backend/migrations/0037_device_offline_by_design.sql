-- 0037 —— （B.10）：设备「设计下线」登记——按设计周期下线的设备（flap 靶/
-- 周期离线测试设备）在链路/三步终判判败闸的豁免依据。豁免以本登记为唯一事实源：
-- 未登记者照常零容错判败，禁临场放水（B.10 批复口径）。
--   offline_by_design  1=该设备按设计周期下线（终判步二 up=0/缺席不判败、步三样本面剔除）
--   offline_cycle_sec  设计下线周期秒（登记留痕/审计面；0=未登记周期）
ALTER TABLE devices ADD COLUMN offline_by_design INTEGER NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN offline_cycle_sec INTEGER NOT NULL DEFAULT 0;

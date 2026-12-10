-- 0034 ——  集群部署后自动终判落标：自动触发记账 + 回滚批次单号落组行。
--   auto_verdict_key   已自动触发的批次键（deploy:<订单集>|rollback:<退役单集>）；
--                      与当前批次键相同即不再触发（幂等：同批终态只自动跑一次）。
--   auto_verdict_at    最近一次自动触发时刻（成功落判或失败显形都记）。
--   auto_verdict_error 最近一次自动终判失败原因（终判服务异常时落此列显形，
--                      组行呈「未评估＋原因」；下一次自动成功即清空）。
--   rollback_order_ids 最近一次整群回滚的退役单集（JSON 数组；此前只随审计
--                      detail 落账，自动终判需要按组行直查批次终态，故落组行）。
ALTER TABLE cluster_deploy_groups ADD COLUMN auto_verdict_key TEXT;
ALTER TABLE cluster_deploy_groups ADD COLUMN auto_verdict_at INTEGER;
ALTER TABLE cluster_deploy_groups ADD COLUMN auto_verdict_error TEXT;
ALTER TABLE cluster_deploy_groups ADD COLUMN rollback_order_ids TEXT;
